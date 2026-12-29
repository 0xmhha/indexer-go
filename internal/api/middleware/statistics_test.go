package middleware

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	// shortWait is a wait that is meant to run out.
	shortWait = 10 * time.Millisecond
	// longWait is a wait that is meant not to.
	longWait = 10 * time.Second
)

func takeSlot(t *testing.T, g *StatisticGate) func() {
	t.Helper()
	release, err := g.Acquire(context.Background())
	require.NoError(t, err)
	return release
}

func TestAFullStatisticGateRefusesAfterTheWait(t *testing.T) {
	g := NewStatisticGate(2, shortWait)
	first, second := takeSlot(t, g), takeSlot(t, g)
	release, err := g.Acquire(context.Background())
	var busy *StatisticsBusyError
	require.ErrorAs(t, err, &busy)
	assert.Equal(t, map[string]interface{}{"code": "RETRY_LATER", "retryAfterMs": int64(2000)}, busy.Extensions())
	assert.Nil(t, release)
	first()
	second()
	takeSlot(t, g)()
}

func TestAStatisticSlotFreedWithinTheWaitIsTaken(t *testing.T) {
	g := NewStatisticGate(1, longWait)
	held := takeSlot(t, g)
	got := make(chan error, 1)
	go func() {
		release, err := g.Acquire(context.Background())
		if err == nil {
			release()
		}
		got <- err
	}()
	held()
	require.NoError(t, <-got)
}

func TestAContextThatEndsStopsTheStatisticWait(t *testing.T) {
	g := NewStatisticGate(1, longWait)
	held := takeSlot(t, g)
	ctx, cancel := context.WithCancel(context.Background())
	got := make(chan error, 1)
	go func() {
		_, err := g.Acquire(ctx)
		got <- err
	}()
	cancel()
	require.ErrorIs(t, <-got, context.Canceled)
	held()
	// The caller that left took no slot with it.
	takeSlot(t, g)()
}

func TestAFreeStatisticSlotIsAlwaysTaken(t *testing.T) {
	g := NewStatisticGate(1, 0)
	ended, cancel := context.WithCancel(context.Background())
	cancel()
	for range 100 {
		release, err := g.Acquire(ended)
		require.NoError(t, err)
		release()
	}
}

func TestNoStatisticGate(t *testing.T) {
	g := NewStatisticGate(0, shortWait)
	assert.Nil(t, g)
	for range 3 {
		takeSlot(t, g)
	}
}
