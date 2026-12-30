package projection_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/0xmhha/indexer-go/pkg/projection"
)

// woken reports how a Wait that only a signal can end in time returns.
func woken(t *testing.T, w *projection.Waker) error {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	return w.Wait(ctx, time.Hour)
}

// quiet reports that w holds no signal.
func quiet(t *testing.T, w *projection.Waker) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), time.Millisecond)
	defer cancel()
	require.ErrorIs(t, w.Wait(ctx, time.Hour), context.DeadlineExceeded)
}

func TestSignalBeforeWaitIsKept(t *testing.T) {
	var s projection.Signal
	w := s.Subscribe()
	s.Notify()
	require.NoError(t, woken(t, w))
}

func TestSignalWakesAWaitingWorker(t *testing.T) {
	var s projection.Signal
	w := s.Subscribe()
	done := make(chan error, 1)
	go func() { done <- w.Wait(t.Context(), time.Hour) }()
	s.Notify()
	select {
	case e := <-done:
		require.NoError(t, e)
	case <-time.After(5 * time.Second):
		t.Fatal("not woken")
	}
}

func TestSignalsBecomeOne(t *testing.T) {
	var s projection.Signal
	s.Notify() // no waker yet
	w := s.Subscribe()
	quiet(t, w)
	for range 3 { // the second and third find the buffer full
		s.Notify()
	}
	require.NoError(t, woken(t, w))
	quiet(t, w)
}

func TestSignalWakesEveryWaker(t *testing.T) {
	var s projection.Signal
	first, second := s.Subscribe(), s.Subscribe()
	s.Notify()
	require.NoError(t, woken(t, first))
	require.NoError(t, woken(t, second))
}

func TestWakerEndedContext(t *testing.T) {
	var s projection.Signal
	w := s.Subscribe()
	s.Notify()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	require.ErrorIs(t, w.Wait(ctx, time.Hour), context.Canceled)
	var none *projection.Waker
	require.ErrorIs(t, none.Wait(ctx, time.Hour), context.Canceled)
}

func TestWakerWaitsForMaxWithoutASignal(t *testing.T) {
	var s projection.Signal
	for _, w := range []*projection.Waker{s.Subscribe(), nil} {
		start := time.Now()
		require.NoError(t, w.Wait(t.Context(), 5*time.Millisecond))
		require.GreaterOrEqual(t, time.Since(start), 5*time.Millisecond)
	}
}
