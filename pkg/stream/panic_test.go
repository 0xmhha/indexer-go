package stream

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"

	"github.com/0xmhha/indexer-go/pkg/events"
)

// requireFailed reads c until subscription id has failed, and checks that the
// error does not carry the panic value.
func requireFailed(t *testing.T, c *Conn, id string) {
	t.Helper()
	before, failed := takeError(t, c)
	assert.Empty(t, before)
	assert.Equal(t, id, failed.Sub)
	assert.NotContains(t, failed.Err.Error(), "secret")
}

// requireOnePanicLog checks that one error was logged, with a stack.
func requireOnePanicLog(t *testing.T, logs *observer.ObservedLogs) {
	t.Helper()
	entries := logs.All()
	require.Len(t, entries, 1)
	assert.NotEmpty(t, entries[0].ContextMap()["stack"])
}

// TestCatchUpPanicFailsTheSubscription: a panic while a resuming subscription
// filters stored events fails that subscription; another one of the same
// connection receives the events.
func TestCatchUpPanicFailsTheSubscription(t *testing.T) {
	core, logs := observer.New(zap.ErrorLevel)
	ob := &fakeOutbox{}
	ob.commit(t, 3)
	e := newCatchUpEngine(t, EngineConfig{Logger: zap.New(core)}, ob)
	c := e.Connect()
	defer c.Close()

	broken := Selector{Match: func(events.Event) bool { panic("secret filter value") }}
	require.NoError(t, c.SubscribeFrom(context.Background(), "a", "blocks", broken, 1))
	requireFailed(t, c, "a")
	requireOnePanicLog(t, logs)

	require.NoError(t, c.SubscribeFrom(context.Background(), "b", "blocks", Selector{}, 1))
	got, err := readUpTo(t, c, 3)
	require.NoError(t, err)
	requireRange(t, got, 1, 3)
}

// TestOutboxReadPanicFailsItsWaiters: a panic in a shared outbox read is the
// read's error for the subscriptions waiting for it, and frees the read's
// turn.
func TestOutboxReadPanicFailsItsWaiters(t *testing.T) {
	core, logs := observer.New(zap.ErrorLevel)
	ob := &fakeOutbox{}
	ob.commit(t, 3)
	ob.onRead = func(_ context.Context, n int, _ uint64) error {
		if n == 1 {
			panic("secret store value")
		}
		return nil
	}
	e := newCatchUpEngine(t, EngineConfig{MaxCatchUpReads: 1, ReadWait: time.Second, Logger: zap.New(core)}, ob)
	c := e.Connect()
	defer c.Close()

	require.NoError(t, c.SubscribeFrom(context.Background(), "a", "blocks", Selector{}, 1))
	requireFailed(t, c, "a")
	requireOnePanicLog(t, logs)

	require.NoError(t, c.SubscribeFrom(context.Background(), "b", "blocks", Selector{}, 1))
	got, err := readUpTo(t, c, 3)
	require.NoError(t, err)
	requireRange(t, got, 1, 3)
}
