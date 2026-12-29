package stream

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/internal/recovered"
	"github.com/0xmhha/indexer-go/internal/urlredact"
	"github.com/0xmhha/indexer-go/pkg/core/port"
	"github.com/0xmhha/indexer-go/pkg/events"
)

// Resynchronization (refactoring plan R3-4). A client that lost its
// connection, or was disconnected as too slow, subscribes again from the
// sequence after the last event it received. The engine reads the events
// from there that are still in the outbox, then continues with live events,
// so the client sees every sequence once: live events that arrive while the
// outbox is read wait in the subscription, and events the outbox already
// gave are dropped by sequence.
//
// A client without a position starts from a snapshot: it reads the
// stream's position (the GraphQL streamSequence query), then the state it
// needs, and subscribes from the position after. Changes committed between
// the two reads may arrive again as events; clients apply events by block
// number and hash, so applying one twice changes nothing.

// Outbox is what subscriptions resume from: the outbox of the chain whose
// events the engine publishes (port.Outbox provides it).
type Outbox interface {
	ReadOutbox(ctx context.Context, after uint64, limit int) ([]port.OutboxEntry, error)
	LastOutboxSeq(ctx context.Context) (uint64, error)
}

// SetOutbox sets the outbox subscriptions resume from. Without one,
// SubscribeFrom returns ErrNoOutbox.
func (e *Engine) SetOutbox(ob Outbox) {
	if ob == nil {
		e.outbox.Store(nil)
		return
	}
	e.outbox.Store(&outboxSource{Outbox: ob, flights: make(map[uint64]*flight)})
}

// ErrNoOutbox is returned by SubscribeFrom when the engine has no outbox.
var ErrNoOutbox = errors.New("stream: events are not kept; resuming from a sequence is not supported")

// TooOldError is returned by SubscribeFrom when the events from the
// requested sequence were pruned. Oldest is the oldest sequence kept (0 if
// none is); the client starts again from a snapshot.
type TooOldError struct {
	From, Oldest uint64
}

func (e *TooOldError) Error() string {
	return fmt.Sprintf("stream: events from sequence %d are no longer kept (oldest kept: %d)", e.From, e.Oldest)
}

// errStoredPanic is what a subscription gets when reading, filtering or
// encoding a stored event panicked. The panic value is only logged.
var errStoredPanic = errors.New("stream: reading stored events failed")

// logPanic logs a recovered panic with its stack.
func (e *Engine) logPanic(message string, err error, fields ...zap.Field) {
	e.cfg.Logger.Error(message, append(fields, zap.Error(urlredact.Error(err)), recovered.Stack(err))...)
}

// resumeBatch is how many outbox entries a resuming subscription reads at
// a time.
const resumeBatch = 256

// SubscribeFrom subscribes like Subscribe, delivering the events from
// sequence from: first those in the outbox, then live ones, each sequence
// once and in order. A from beyond the last event starts there.
//
// It returns once the subscription is registered and never waits for the
// outbox, so a caller that reads the client's messages goes on serving them.
// The outbox is read in the background; ctx, Unsubscribe and the end of the
// connection end that reading. A failure of it ends the subscription alone,
// with a Frame that carries the error: *TooOldError when the outbox no longer
// holds the events from from, *RetryLaterError when its turn to read did not
// come in time.
func (c *Conn) SubscribeFrom(ctx context.Context, id, topicName string, sel Selector, from uint64) error {
	e := c.engine
	src := e.outbox.Load()
	if src == nil {
		return ErrNoOutbox
	}
	if from == 0 {
		from = 1
	}
	e.mu.Lock()
	t, ok := e.topics[topicName]
	e.mu.Unlock()
	if !ok {
		return fmt.Errorf("%w: %q", ErrUnknownTopic, topicName)
	}

	// Register first, so no live event is missed while the outbox is
	// checked and read; live events wait in pending.
	ctx, cancel := context.WithCancel(ctx)
	s := &subscription{conn: c, id: id, topic: topicName, match: sel.Match, tag: sel.Tag, keys: indexKeys(sel.Keys), next: from, catching: true, cancel: cancel}
	c.mu.Lock()
	if c.err != nil {
		err := c.err
		c.mu.Unlock()
		cancel()
		return err
	}
	if _, dup := c.subs[id]; dup {
		c.mu.Unlock()
		cancel()
		return fmt.Errorf("%w: %q", ErrDuplicateSub, id)
	}
	c.subs[id] = s
	c.mu.Unlock()
	e.register(s, t)

	go c.catchUp(ctx, src, s, t, from)
	return nil
}

// checkKept fails when the outbox no longer holds the events from from, and
// returns the entries it read from there.
func (e *Engine) checkKept(ctx context.Context, src *outboxSource, from uint64) (storedBatch, error) {
	b, err := e.readAfter(ctx, src, from-1)
	if err != nil {
		return b, fmt.Errorf("stream: read outbox: %w", err)
	}
	if len(b.entries) == 0 {
		last, err := e.lastSeqOf(ctx, src)
		if err != nil {
			return b, fmt.Errorf("stream: read outbox: %w", err)
		}
		if from > last {
			return b, nil
		}
		// from was committed, possibly after the read above: only a read that
		// starts now tells whether it is kept.
		if b, err = e.readAfter(ctx, src, from-1); err != nil {
			return b, fmt.Errorf("stream: read outbox: %w", err)
		}
		if len(b.entries) == 0 {
			return b, &TooOldError{From: from}
		}
	}
	if oldest := b.entries[0].Seq; oldest > from {
		return b, &TooOldError{From: from, Oldest: oldest}
	}
	return b, nil
}

// catchUp runs replayStored for s. A panic there, in the store, a filter or
// an encoder, fails s alone.
func (c *Conn) catchUp(ctx context.Context, src *outboxSource, s *subscription, t topic, from uint64) {
	defer s.cancel()
	if err := recovered.Call(func() error {
		c.replayStored(ctx, src, s, t, from)
		return nil
	}); err != nil {
		c.engine.logPanic("resuming subscription panicked", err)
		c.failSubscription(s, errStoredPanic)
	}
}

// replayStored checks that the events from from are kept, delivers the outbox
// entries from there, then the live events that waited, and switches s to
// live delivery.
func (c *Conn) replayStored(ctx context.Context, src *outboxSource, s *subscription, t topic, from uint64) {
	batch, err := c.engine.checkKept(ctx, src, from)
	if err != nil {
		if ctx.Err() == nil {
			c.failSubscription(s, err)
		}
		return
	}
	pos := from - 1
	// behind is set when live events showed that events after pos were
	// committed. The next read starts after that, so it finds them unless
	// they were pruned: the loop cannot spin.
	behind := false
	for {
		switch {
		case len(batch.entries) == 0:
			if behind {
				c.failSubscription(s, &TooOldError{From: pos + 1})
				return
			}
		case batch.entries[0].Seq != pos+1:
			// Pruned while being read: the client must start again.
			c.failSubscription(s, &TooOldError{From: pos + 1, Oldest: batch.entries[0].Seq})
			return
		default:
			behind = false
			if pos = c.deliverStored(ctx, s, t, batch.entries); pos == 0 {
				return
			}
		}
		if !batch.more {
			var done bool
			if pos, done = c.switchToLive(ctx, s, pos); done {
				return
			}
			behind = true
		}

		if batch, err = c.engine.readAfter(ctx, src, pos); err != nil {
			var busy *RetryLaterError
			switch {
			case ctx.Err() != nil:
			case errors.As(err, &busy):
				c.failSubscription(s, busy)
			default:
				c.fail(fmt.Errorf("stream: read outbox after %d: %w", pos, err))
			}
			return
		}
	}
}

// deliverStored queues the events of batch that s selects and returns the
// last sequence of batch, or 0 when s ended meanwhile.
func (c *Conn) deliverStored(ctx context.Context, s *subscription, t topic, batch []port.OutboxEntry) uint64 {
	var pos uint64
	for _, entry := range batch {
		if ctx.Err() != nil {
			return 0
		}
		pos = entry.Seq
		if events.EventType(entry.Type) != t.eventType {
			continue
		}
		ev, err := events.UnmarshalEvent(t.eventType, entry.Data)
		if err != nil {
			continue // written by a build that knows more types; the relay logs it
		}
		if sq, ok := ev.(events.Sequenced); ok {
			sq.SetSequence(entry.Seq)
		}
		if s.match != nil && !s.match(ev) {
			continue
		}
		f, ok := t.frame(ev)
		if !ok {
			continue
		}
		f.Sub, f.Seq = s.id, entry.Seq
		if !c.backfill(ctx, s, f) {
			return 0
		}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.gone(s) {
		return 0
	}
	if s.next <= pos {
		s.next = pos + 1
	}
	return pos
}

// gone reports whether s ended: with its connection, unsubscribed or failed.
// c.mu is held.
func (c *Conn) gone(s *subscription) bool { return c.err != nil || c.subs[s.id] != s || s.failed }

// failSubscription ends s alone with err: a Frame carrying err follows the
// frames already queued for it, and the connection and its other
// subscriptions go on. The id stays in use until Take returns that frame.
// s.next stays: if the connection fails before that, the client resumes from
// there and is told again (lowestUndelivered).
func (c *Conn) failSubscription(s *subscription, err error) {
	c.mu.Lock()
	ended := !c.gone(s)
	if ended {
		c.failLocked(s, err)
	}
	c.mu.Unlock()
	if ended {
		c.release(s)
	}
}

// failLive ends s, which the live event seq could not be delivered to, unless
// s has that event already. One that is reading the outbox stops there; the
// position of any other becomes seq, its last one being that of an event it
// received, however long ago.
func (c *Conn) failLive(s *subscription, seq uint64) {
	c.mu.Lock()
	ended := !c.gone(s) && (seq == 0 || seq >= s.next)
	if ended {
		if !s.catching {
			s.next = seq
		}
		c.failLocked(s, ErrDelivery)
	}
	c.mu.Unlock()
	if ended {
		c.release(s)
	}
}

// failLocked marks s failed and queues the frame that says so. c.mu is held;
// the caller calls release without it.
func (c *Conn) failLocked(s *subscription, err error) {
	s.failed, s.catching, s.pending = true, false, nil
	c.queue = append(c.queue, Frame{Sub: s.id, Err: err, Tag: s.tag, sub: s})
}

// release stops what works for a failed subscription and wakes the writer.
func (c *Conn) release(s *subscription) {
	if s.cancel != nil {
		s.cancel()
	}
	c.engine.unregister(s)
	select {
	case c.ready <- struct{}{}:
	default:
	}
}

// switchToLive makes s live once what it holds fits the queue, queueing at
// the client's pace what does not, without holding a turn to read. done is
// false when events are missing: the caller reads them from pos on.
func (c *Conn) switchToLive(ctx context.Context, s *subscription, pos uint64) (uint64, bool) {
	for {
		held, live := c.goLive(s, pos)
		if live {
			return pos, true
		}
		if len(held) == 0 {
			return pos, false
		}
		for _, f := range held {
			if !c.backfill(ctx, s, f) {
				return pos, true
			}
			pos = max(pos, f.Seq)
		}
	}
}

// goLive ends the catch-up of s when its pending live events continue the
// entries read (up to pos) and fit in the queue: it queues them, dropping the
// ones the outbox gave, and lets later events through, all under the
// connection's lock so that no live event overtakes them. They fit when they
// leave the queue no fuller than a catch-up does (backfillRoom), so that going
// live does not by itself leave a reading client without room.
//
// Otherwise the subscription goes on catching up. goLive then returns the
// pending events, which the caller queues as room appears, or none when
// events committed after pos are missing: pending events were dropped, or
// start beyond pos+1.
func (c *Conn) goLive(s *subscription, pos uint64) (held []Frame, live bool) {
	c.mu.Lock()
	if c.gone(s) {
		c.mu.Unlock()
		return nil, true
	}
	if s.next <= pos {
		s.next = pos + 1
	}
	if s.dropped >= s.next {
		c.mu.Unlock()
		return nil, false
	}
	for _, f := range s.pending {
		if f.Seq == 0 {
			continue
		}
		if f.Seq > s.next {
			c.mu.Unlock()
			return nil, false
		}
		break
	}
	// Those below next were delivered from the outbox.
	rest := slices.DeleteFunc(s.pending, func(f Frame) bool { return f.Seq != 0 && f.Seq < s.next })
	s.pending = nil
	if len(rest) > 0 && len(c.queue)+len(rest) > c.backfillRoom() {
		c.mu.Unlock()
		return rest, false
	}
	for _, f := range rest {
		c.queue = append(c.queue, f)
		if f.Seq != 0 {
			s.next = f.Seq + 1
		}
	}
	s.catching = false
	c.mu.Unlock()
	select {
	case c.ready <- struct{}{}:
	default:
	}
	return nil, true
}

// backfillRoom is how full a catch-up leaves the queue: the rest is for live
// events.
func (c *Conn) backfillRoom() int { return c.engine.cfg.Buffer/2 + 1 }

// backfill queues a frame read from the outbox, waiting for the writer to
// make room instead of failing the connection: reading the outbox is not
// the client falling behind. It returns false when the connection ended.
func (c *Conn) backfill(ctx context.Context, s *subscription, f Frame) bool {
	for {
		c.mu.Lock()
		if c.gone(s) {
			c.mu.Unlock()
			return false
		}
		if len(c.queue) < c.backfillRoom() {
			if f.Seq == 0 || f.Seq >= s.next {
				f.sub = s
				c.queue = append(c.queue, f)
				if f.Seq != 0 {
					s.next = f.Seq + 1
				}
			}
			c.mu.Unlock()
			select {
			case c.ready <- struct{}{}:
			default:
			}
			return true
		}
		if c.space == nil {
			c.space = make(chan struct{})
		}
		space := c.space
		c.mu.Unlock()
		select {
		case <-space:
		case <-c.done:
			return false
		case <-ctx.Done():
			return false
		}
	}
}

// deliver queues a live frame for s: it waits in s.pending while s reads
// the outbox (at most a queue's worth; beyond that the catch-up reads them
// from the outbox too), is dropped when the outbox gave it already, and
// otherwise goes to the queue (push).
func (c *Conn) deliver(s *subscription, f Frame) bool {
	f.sub = s
	c.mu.Lock()
	if s.failed || (f.Seq != 0 && f.Seq < s.next) {
		c.mu.Unlock()
		return false // ended, or delivered from the outbox
	}
	if s.catching {
		if len(s.pending) >= c.engine.cfg.Buffer {
			// Live events are committed before they are published, so the
			// catch-up reads the dropped ones from the outbox.
			for _, held := range s.pending {
				s.dropped = max(s.dropped, held.Seq)
			}
			s.pending, s.dropped = nil, max(s.dropped, f.Seq)
			c.mu.Unlock()
			return false
		}
		s.pending = append(s.pending, f)
		c.mu.Unlock()
		return true
	}
	if f.Seq != 0 {
		s.next = f.Seq + 1
	}
	c.mu.Unlock()
	return c.push(f)
}
