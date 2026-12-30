package projection

import (
	"context"
	"sync"
	"time"
)

// Signal tells the workers that what they read may have changed. The zero
// value is ready to use. A signal only shortens a wait: a worker reads its
// state again after the longest wait in any case.
type Signal struct {
	mu     sync.Mutex
	wakers []chan struct{}
}

// Subscribe returns a new Waker. Each worker takes its own.
func (s *Signal) Subscribe() *Waker {
	c := make(chan struct{}, 1)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.wakers = append(s.wakers, c)
	return &Waker{signals: c}
}

// Notify wakes every Waker without blocking. A Waker that is not waiting
// keeps one signal for its next Wait.
func (s *Signal) Notify() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, c := range s.wakers {
		select {
		case c <- struct{}{}:
		default:
		}
	}
}

// Waker is one worker's end of a Signal. A nil Waker gets no signal.
type Waker struct{ signals chan struct{} }

// Wait returns after a signal, after max, or when ctx ends. It returns
// ctx.Err(), so nil unless ctx has ended.
func (w *Waker) Wait(ctx context.Context, max time.Duration) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	var signals <-chan struct{}
	if w != nil {
		signals = w.signals
	}
	t := time.NewTimer(max)
	defer t.Stop()
	select {
	case <-ctx.Done():
	case <-signals:
	case <-t.C:
	}
	return ctx.Err()
}
