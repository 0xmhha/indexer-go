package stream

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/0xmhha/indexer-go/internal/constants"
	"github.com/0xmhha/indexer-go/internal/recovered"
	"github.com/0xmhha/indexer-go/pkg/core/port"
)

// Many clients resume at once after a restart or a network fault, and on
// PostgreSQL every outbox read takes a connection of a small pool that the
// API and ingestion share. So the engine runs a bounded number of reads at a
// time, and resumes from nearby positions share one.
//
// The bound is on reads, not on whole catch-ups: a catch-up waits while its
// client reads slowly, and must not hold others back meanwhile.

// Defaults of the catch-up bounds of EngineConfig.
const (
	DefaultMaxCatchUpReads = constants.DefaultSubscriptionMaxCatchUpReads
	DefaultReadWait        = 10 * time.Second
	// DefaultRetryAfter is how long a subscription that gave up waiting for a
	// read is told to wait before it resumes.
	DefaultRetryAfter = 5 * time.Second
)

// RetryLaterError fails a resuming subscription that waited too long for an
// outbox read. After is how long the client should wait before it resumes.
type RetryLaterError struct {
	After time.Duration
}

func (e *RetryLaterError) Error() string {
	return fmt.Sprintf("stream: busy reading stored events; resume after %s", e.After)
}

// SetMaxCatchUpReads bounds the outbox reads that resuming subscriptions run
// at a time (0: DefaultMaxCatchUpReads). Reads running under the former bound
// are not counted against the new one.
func (e *Engine) SetMaxCatchUpReads(n int) {
	if n <= 0 {
		n = DefaultMaxCatchUpReads
	}
	slots := make(chan struct{}, n)
	e.readSlots.Store(&slots)
}

// flight is one outbox read that its waiters share. It takes waiters until
// its read starts, so what it returns is at least as new as each call that
// joined it. entries and err are set before done is closed.
type flight struct {
	done    chan struct{}
	cancel  context.CancelFunc
	waiters int // guarded by outboxSource.mu
	entries []port.OutboxEntry
	err     error
}

// storedBatch is what a read gave of the entries above a position. more is
// set when the read was full: entries may follow. Without it, none followed
// when the read ran.
type storedBatch struct {
	entries []port.OutboxEntry
	more    bool
}

// readAfter returns outbox entries above pos, up to the end of pos's block of
// resumeBatch sequences; none means no event above pos was kept when the read
// ran. The read starts after the call. The entries are shared with other
// subscriptions and must not be modified.
func (e *Engine) readAfter(ctx context.Context, src *outboxSource, pos uint64) (storedBatch, error) {
	entries, err := e.sharedRead(ctx, src, pos-pos%resumeBatch)
	if err != nil {
		return storedBatch{}, err
	}
	b := storedBatch{more: len(entries) == resumeBatch}
	if above := slices.IndexFunc(entries, func(entry port.OutboxEntry) bool { return entry.Seq > pos }); above >= 0 {
		b.entries = entries[above:]
	}
	return b, nil
}

// sharedRead reads the resumeBatch entries after after, joining the read of
// the same position that waits to start, if any. ctx and the read wait bound
// only this caller's wait: the read goes on while another caller waits.
func (e *Engine) sharedRead(ctx context.Context, src *outboxSource, after uint64) ([]port.OutboxEntry, error) {
	src.mu.Lock()
	f := src.flights[after]
	if f == nil {
		readCtx, cancel := context.WithCancel(context.WithoutCancel(ctx))
		f = &flight{done: make(chan struct{}), cancel: cancel}
		src.flights[after] = f
		go e.fly(readCtx, src, after, f)
	}
	f.waiters++
	src.mu.Unlock()
	defer src.leave(after, f)

	wait := time.NewTimer(e.readWait)
	defer wait.Stop()
	select {
	case <-f.done:
		return f.entries, f.err
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-wait.C:
		return nil, &RetryLaterError{After: DefaultRetryAfter}
	}
}

// fly runs the read of a flight once a slot is free; ctx ends when the last
// waiter left.
func (e *Engine) fly(ctx context.Context, src *outboxSource, after uint64, f *flight) {
	defer close(f.done)
	defer f.cancel()
	slots := *e.readSlots.Load()
	select {
	case slots <- struct{}{}:
	case <-ctx.Done():
		f.err = ctx.Err()
		return
	}
	defer func() { <-slots }()
	// The read starts now: later callers may not see what it returns, so they
	// share the next one.
	src.mu.Lock()
	if src.flights[after] == f {
		delete(src.flights, after)
	}
	src.mu.Unlock()
	if f.err = ctx.Err(); f.err != nil {
		return
	}
	// The waiters are other goroutines: a panic is the read's error for them.
	err := recovered.Call(func() (err error) {
		f.entries, err = src.ReadOutbox(ctx, after, resumeBatch)
		return err
	})
	f.err = err
	var panicked *recovered.PanicError
	if errors.As(err, &panicked) {
		f.entries, f.err = nil, errStoredPanic
		e.logPanic("outbox read panicked", err)
	}
}

// leave ends a caller's wait; the last one cancels the read.
func (src *outboxSource) leave(after uint64, f *flight) {
	src.mu.Lock()
	defer src.mu.Unlock()
	f.waiters--
	if f.waiters > 0 {
		return
	}
	f.cancel()
	if src.flights[after] == f {
		delete(src.flights, after)
	}
}

// lastSeqOf reads the outbox's last sequence within the same bounds as the
// reads: their number, and the read wait.
func (e *Engine) lastSeqOf(ctx context.Context, src *outboxSource) (uint64, error) {
	bounded, cancel := context.WithTimeout(ctx, e.readWait)
	defer cancel()
	slots := *e.readSlots.Load()
	select {
	case slots <- struct{}{}:
	case <-bounded.Done():
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		return 0, &RetryLaterError{After: DefaultRetryAfter}
	}
	defer func() { <-slots }()
	last, err := src.LastOutboxSeq(bounded)
	if err != nil && ctx.Err() == nil && bounded.Err() != nil {
		return 0, &RetryLaterError{After: DefaultRetryAfter}
	}
	return last, err
}

// outboxSource is the outbox subscriptions resume from and the reads of it
// that wait to start.
type outboxSource struct {
	Outbox
	mu      sync.Mutex
	flights map[uint64]*flight // by the sequence the read is after
}
