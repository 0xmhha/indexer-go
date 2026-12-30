package fetch

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/ethereum/go-ethereum/core/types"
	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/pkg/core/port"
	"github.com/0xmhha/indexer-go/pkg/events"
	"github.com/0xmhha/indexer-go/pkg/stream"
)

// Events of indexed blocks go through the storage's outbox (refactoring
// plan R3-1, defect D8): the writer records them in the block's transaction,
// so they exist exactly when the block does, and a relay delivers them to
// the event bus in sequence order after the commit. A storage without an
// outbox gets the events published directly after the commit, as before.
//
// The relay consumes the outbox as this node's consumer group (R3-2), and
// Stream gives the outbox to other consumers, each with its own group.

// outboxState is the fetcher's outbox and relay.
type outboxState struct {
	store port.Outbox
	bus   *stream.OutboxBus
	relay *stream.Relay
	// joinErr is the relay's failure to join the change stream at start;
	// Recover tries again and stops startup when it fails.
	joinErr error
	once    sync.Once
	cancel  context.CancelFunc
	done    chan struct{}
}

// initOutbox uses the storage's outbox when it has one and blocks are
// indexed in transactions. retain is how many delivered entries the outbox
// keeps (0 keeps all); group is the relay's consumer group.
func (f *Fetcher) initOutbox(retain uint64, group string) {
	ob, ok := f.storage.(port.Outbox)
	if !ok || f.txr == nil {
		return
	}
	f.outbox = &outboxState{store: ob, bus: stream.NewOutboxBus(ob, stream.OutboxBusConfig{Retain: retain}, f.logger)}
	if f.eventBus == nil {
		return
	}
	f.outbox.relay = stream.NewRelay(f.outbox.bus, group, f.eventBus.Publish, f.logger)
	// Join before anything is indexed: the relay starts on the first
	// commit and must deliver that block's events too. A group that has a
	// position (this node ran before) resumes there.
	if _, err := f.outbox.bus.Join(context.Background(), f.outbox.relay.Group(), stream.StartLatest); err != nil {
		f.outbox.joinErr = err
		f.logger.Error("Event relay could not join the change stream", zap.String("group", f.outbox.relay.Group()), zap.Error(err))
	}
}

// joinRelay retries a failed join of the relay. Without it the relay
// would fail on every start of its loop while indexing went on, and no
// event would reach the bus.
func (f *Fetcher) joinRelay(ctx context.Context) error {
	if f.outbox == nil || f.outbox.relay == nil || f.outbox.joinErr == nil {
		return nil
	}
	if _, err := f.outbox.bus.Join(ctx, f.outbox.relay.Group(), stream.StartLatest); err != nil {
		return fmt.Errorf("event relay %q cannot join the change stream: %w", f.outbox.relay.Group(), err)
	}
	f.outbox.joinErr = nil
	return nil
}

// Stream returns the change stream of the indexed blocks for consumers
// besides the relay, each consuming as its own group, or nil when events
// are not recorded in an outbox.
func (f *Fetcher) Stream() stream.Bus {
	if f.outbox == nil {
		return nil
	}
	return f.outbox.bus
}

// recordEvents adds the events of the block being written to the outbox in
// its transaction (txCtx). An event that cannot be encoded is logged and
// left out; it does not stop the block.
func (f *Fetcher) recordEvents(txCtx context.Context, evs []events.Event) error {
	entries := make([]port.OutboxEntry, 0, len(evs))
	for _, ev := range evs {
		data, err := events.MarshalEvent(ev)
		if err != nil {
			f.logger.Error("Event left out of the outbox", zap.String("type", string(ev.Type())), zap.Error(err))
			continue
		}
		entries = append(entries, port.OutboxEntry{Type: string(ev.Type()), Data: data})
	}
	return f.outbox.store.AppendOutbox(txCtx, entries)
}

// committed delivers the events of a committed write: it wakes the relay,
// or publishes them directly when the storage has no outbox.
func (f *Fetcher) committed(evs []events.Event, height uint64) {
	if f.outbox != nil {
		f.notifyRelay()
		return
	}
	for _, ev := range evs {
		if !f.publish(ev) {
			f.logger.Warn("Failed to publish event (channel full)",
				zap.Uint64("height", height),
				zap.String("type", string(ev.Type())),
			)
		}
	}
}

// notifyRelay starts the relay on first use and wakes the stream's
// consumers.
func (f *Fetcher) notifyRelay() {
	o := f.outbox
	if o == nil {
		return
	}
	defer o.bus.Notify()
	if o.relay == nil {
		return
	}
	o.once.Do(func() {
		ctx, cancel := context.WithCancel(context.Background())
		o.cancel, o.done = cancel, make(chan struct{})
		go func() {
			defer close(o.done)
			for {
				err := o.relay.Run(ctx)
				if ctx.Err() != nil {
					return
				}
				f.logger.Error("Event relay stopped; restarting", zap.Error(err))
				if sleepCtx(ctx, time.Second) != nil {
					return
				}
			}
		}()
	})
}

// StartRelay starts delivering the outbox, including entries committed
// before this process started. Indexing starts it on the first commit.
func (f *Fetcher) StartRelay() { f.notifyRelay() }

// stopRelay stops the relay and waits for it. Entries it did not deliver
// stay in the outbox for the next start.
func (f *Fetcher) stopRelay() {
	o := f.outbox
	if o == nil {
		return
	}
	o.once.Do(func() {}) // never start a relay just to stop it
	if o.cancel != nil {
		o.cancel()
		<-o.done
	}
}

// rollbackHook returns the undo hook of a rollback. For each rolled-back
// block it runs the features' rollback handlers, which read the block's
// records before they are undone, lowers the feature states that claim the
// block (rollbackFeatureStates), and records the reorganization's events
// and theirs in the outbox with the block. Without an outbox the handlers'
// events are kept in withdrawn by height for publishReorg.
func (f *Fetcher) rollbackHook(withdrawn map[uint64][]events.Event) port.UndoHook {
	return func(txCtx context.Context, r *port.Reorg, ob *port.OrphanedBlock, first bool) error {
		evs, err := f.features.HandleRollback(txCtx, ob)
		if err != nil {
			return err
		}
		if err := f.rollbackFeatureStates(txCtx, ob.Block.Number); err != nil {
			return err
		}
		if f.outbox == nil {
			withdrawn[ob.Block.Number] = evs
			return nil
		}
		return f.recordEvents(txCtx, append(reorgEvents(r, ob, first), evs...))
	}
}

// reorgEvents returns the events announcing that block ob was rolled back
// in reorganization r: the reorganization first (with the newest block),
// then every log of the block with Removed set, in reverse order, as
// go-ethereum's log subscriptions report them.
func reorgEvents(r *port.Reorg, ob *port.OrphanedBlock, first bool) []events.Event {
	var out []events.Event
	if first {
		ev := &events.ReorgEvent{
			Seq: r.Seq, ForkNumber: r.ForkNumber, ForkHash: r.ForkHash, OldHead: r.OldHead, CreatedAt: time.Now(),
		}
		for _, b := range r.Removed {
			ev.Removed = append(ev.Removed, events.BlockRef{Number: b.Number, Hash: b.Hash})
		}
		out = append(out, ev)
	}
	for i := len(ob.Receipts) - 1; i >= 0; i-- {
		logs := ob.Receipts[i].Logs
		for j := len(logs) - 1; j >= 0; j-- {
			l := logs[j]
			out = append(out, events.NewLogEvent(&types.Log{
				Address: l.Address, Topics: l.Topics, Data: l.Data,
				BlockNumber: l.BlockNumber, BlockHash: l.BlockHash, TxHash: l.TxHash,
				TxIndex: l.TxIndex, Index: l.Index, Removed: true,
			}))
		}
	}
	return out
}
