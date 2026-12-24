package postgres

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Many callers all finish, never more than the slots at a time, and leave no
// slot taken.
func TestRelationalGateBound(t *testing.T) {
	const slots, callers = 2, 12
	g := make(relationalGate, slots)
	var running, most atomic.Int32
	var wg sync.WaitGroup
	for range callers {
		wg.Go(func() {
			leave, err := g.enter(t.Context())
			if !assert.NoError(t, err) {
				return
			}
			defer leave()
			n := running.Add(1)
			for m := most.Load(); n > m && !most.CompareAndSwap(m, n); m = most.Load() {
			}
			running.Add(-1)
		})
	}
	wg.Wait()
	assert.LessOrEqual(t, int(most.Load()), slots)
	assert.Empty(t, g)
}

// Waiting ends with the caller's context, and a caller that gave up has no slot.
func TestRelationalGateWaitEndsWithContext(t *testing.T) {
	g := make(relationalGate, 1)
	leave, err := g.enter(t.Context())
	require.NoError(t, err)

	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { _, err := g.enter(ctx); done <- err }()
	cancel()
	require.ErrorIs(t, <-done, context.Canceled)
	leave()
	assert.Empty(t, g)

	_, err = g.enter(ctx) // ended before it starts, with a slot free
	require.ErrorIs(t, err, context.Canceled)
	assert.Empty(t, g)
}
