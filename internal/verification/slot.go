package verification

import (
	"context"
	"sync"

	"github.com/ethereum/go-ethereum/common"
)

// Slot is the pending place of one address. One goroutine at a time uses it.
// The methods of a nil slot that do not start it do nothing.
type Slot struct {
	service *Service
	address common.Address

	ctx    context.Context // set by Start
	cancel context.CancelFunc
	stop   func() bool // ends the watch on the service's context
	worker bool        // holds one of the service's workers

	released sync.Once
}

// Start waits for a worker and returns the context to verify with, which ends
// with ctx, with Release or when the service is cancelled. It returns ErrClosed
// or the error of ctx when no worker was taken.
func (sl *Slot) Start(ctx context.Context) (context.Context, error) {
	s := sl.service
	// A free worker and an ended context would both be ready below, so a
	// caller that already gave up is turned away first.
	if s.ctx.Err() != nil {
		return nil, ErrClosed
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	select {
	case s.workers <- struct{}{}:
		sl.worker = true
	case <-s.ctx.Done():
		return nil, ErrClosed
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	sl.ctx, sl.cancel = context.WithCancel(ctx)
	sl.stop = context.AfterFunc(s.ctx, sl.cancel)
	return sl.ctx, nil
}

// Context is what Start returned, or the background context before it.
func (sl *Slot) Context() context.Context {
	if sl == nil || sl.ctx == nil {
		return context.Background()
	}
	return sl.ctx
}

// Release frees the worker and the pending place. It is safe to call more than
// once.
func (sl *Slot) Release() {
	if sl == nil {
		return
	}
	sl.released.Do(func() {
		s := sl.service
		if sl.cancel != nil {
			sl.stop()
			sl.cancel()
		}
		if sl.worker {
			<-s.workers
		}
		s.mu.Lock()
		delete(s.pending, sl.address)
		s.mu.Unlock()
		s.wg.Done()
	})
}
