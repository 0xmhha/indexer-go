package fetch

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

const (
	writerCloseWithin = 10 * time.Second
	writerCloseProbe  = 50 * time.Millisecond
	writerCloseBudget = time.Second
)

// blockedWriter returns a writer whose loop is held by a command until
// release is closed, and whose queue is then full. It returns once the
// loop is inside the held command and the queue holds writerQueue commands.
func blockedWriter(t *testing.T) (w *writer, release func()) {
	t.Helper()
	w = newWriter(zap.NewNop())
	gate := make(chan struct{})
	started := make(chan struct{})
	var once sync.Once
	release = func() { once.Do(func() { close(gate) }) }
	t.Cleanup(func() { release() })

	go func() {
		_ = w.do(t.Context(), "hold", func(context.Context) error {
			close(started)
			<-gate
			return nil
		})
	}()
	<-started
	for range writerQueue {
		go func() {
			_ = w.do(context.Background(), "fill", func(context.Context) error { return nil })
		}()
	}
	require.Eventually(t, func() bool { return len(w.cmds) == writerQueue }, writerCloseWithin, time.Millisecond)
	return w, release
}

// doneSignalCtx reports through entered the first time its Done channel is
// requested, which do does as it starts waiting to send.
type doneSignalCtx struct {
	context.Context
	entered chan struct{}
	once    sync.Once
	// anyEntered, when set, also receives a token on the first request.
	anyEntered chan<- struct{}
}

func (c *doneSignalCtx) Done() <-chan struct{} {
	c.once.Do(func() {
		close(c.entered)
		if c.anyEntered != nil {
			c.anyEntered <- struct{}{} // buffered by the caller for every sender
		}
	})
	return c.Context.Done()
}

// TestWriterDoAfterCloseBeganReturnsClosedImmediately: a do that starts
// after close began gets ErrWriterClosed at once, even while another do
// waits for room in the full queue.
func TestWriterDoAfterCloseBeganReturnsClosedImmediately(t *testing.T) {
	w, release := blockedWriter(t)

	waiter := &doneSignalCtx{Context: context.Background(), entered: make(chan struct{})}
	waiterDone := make(chan error, 1)
	go func() {
		waiterDone <- w.do(waiter, "waiter", func(context.Context) error { return nil })
	}()
	<-waiter.entered // the waiter is about to block sending to the full queue

	closeDone := make(chan struct{})
	go func() { w.close(); close(closeDone) }()

	// Probe until close has marked the writer closed; each probe is bounded
	// by its own context and by the overall budget.
	deadline := time.After(writerCloseBudget)
	for {
		result := make(chan error, 1)
		ctx, cancel := context.WithTimeout(context.Background(), writerCloseProbe)
		go func() { result <- w.do(ctx, "probe", func(context.Context) error { return nil }) }()
		select {
		case err := <-result:
			cancel()
			if errors.Is(err, ErrWriterClosed) {
				release()
				<-closeDone
				require.NoError(t, <-waiterDone)
				return
			}
		case <-time.After(writerCloseProbe * 2):
			cancel()
			release()
			t.Fatal("do blocked after close began")
		case <-deadline:
			cancel()
			release()
			t.Fatal("do did not return ErrWriterClosed within the budget")
		}
	}
}

// TestWriterCloseDrainsQueuedCommands: commands queued before close run, in
// order, and close returns after them.
func TestWriterCloseDrainsQueuedCommands(t *testing.T) {
	w := newWriter(zap.NewNop())
	gate, started := make(chan struct{}), make(chan struct{})
	var mu sync.Mutex
	var order []int
	var wg sync.WaitGroup
	wg.Go(func() {
		_ = w.do(context.Background(), "hold", func(context.Context) error {
			close(started)
			<-gate
			return nil
		})
	})
	<-started

	const queued = 5
	for i := range queued {
		sent := len(w.cmds)
		wg.Go(func() {
			_ = w.do(context.Background(), "queued", func(context.Context) error {
				mu.Lock()
				order = append(order, i)
				mu.Unlock()
				return nil
			})
		})
		// Keep the queue order equal to i: wait for this command to enter.
		require.Eventually(t, func() bool { return len(w.cmds) > sent }, writerCloseWithin, time.Millisecond)
	}

	closeDone := make(chan struct{})
	go func() { w.close(); close(closeDone) }()
	close(gate)
	<-closeDone
	wg.Wait()

	mu.Lock()
	defer mu.Unlock()
	require.Equal(t, []int{0, 1, 2, 3, 4}, order)
}

// TestWriterNoSendOnClosedChannel: close with several senders waiting for
// room neither panics nor loses the senders' results.
func TestWriterNoSendOnClosedChannel(t *testing.T) {
	w, release := blockedWriter(t)

	const senders = 8
	var closedErrs, ran atomic.Int32
	var wg sync.WaitGroup
	anyEntered := make(chan struct{}, senders)
	for range senders {
		c := &doneSignalCtx{Context: context.Background(), entered: make(chan struct{}), anyEntered: anyEntered}
		wg.Go(func() {
			err := w.do(c, "sender", func(context.Context) error { ran.Add(1); return nil })
			if errors.Is(err, ErrWriterClosed) {
				closedErrs.Add(1)
			}
		})
	}
	// At least one sender waits for room; the others may still wait for
	// the writer's lock, which is the behaviour being replaced.
	<-anyEntered
	closeDone := make(chan struct{})
	go func() { w.close(); close(closeDone) }()
	release()
	<-closeDone
	wg.Wait()
	// Each sender either ran (it was in or entered the queue before close
	// marked the writer closed) or was refused; none panicked or hung.
	require.EqualValues(t, senders, ran.Load()+closedErrs.Load())
}

// TestWriterDoHonorsContextWhileQueueFull: a do that waits for room returns
// its context's error when the context ends.
func TestWriterDoHonorsContextWhileQueueFull(t *testing.T) {
	w, release := blockedWriter(t)
	defer func() { release(); w.close() }()

	ctx, cancel := context.WithCancel(context.Background())
	waiter := &doneSignalCtx{Context: ctx, entered: make(chan struct{})}
	result := make(chan error, 1)
	go func() {
		result <- w.do(waiter, "waiter", func(context.Context) error { return nil })
	}()
	<-waiter.entered
	cancel()
	select {
	case err := <-result:
		require.ErrorIs(t, err, context.Canceled)
	case <-time.After(writerCloseWithin):
		t.Fatal("do ignored its context while the queue was full")
	}
}
