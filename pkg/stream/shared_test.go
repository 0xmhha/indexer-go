package stream

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/0xmhha/indexer-go/pkg/events"
)

func numberSharer(ev events.Event) (any, bool) {
	b, ok := ev.(*events.BlockEvent)
	if !ok {
		return nil, false
	}
	return &b.Number, true
}

// TestEngineSharedTopic: every frame of one published event carries the same
// value and no payload, live and replayed.
func TestEngineSharedTopic(t *testing.T) {
	e := NewEngine(EngineConfig{History: 5})
	e.AddSharedTopic("shared", events.EventTypeBlock, numberSharer)
	a, b := e.Connect(), e.Connect()
	require.NoError(t, a.Subscribe("1", "shared", Selector{}, 0))
	require.NoError(t, b.Subscribe("1", "shared", Selector{}, 0))
	e.Publish(blockEvent(7, 1))
	fa, fb := takeAll(t, a, 1), takeAll(t, b, 1)
	require.Same(t, fa[0].Shared, fb[0].Shared)
	require.Nil(t, fa[0].Payload)
	require.EqualValues(t, 1, fa[0].Seq)

	c := e.Connect()
	require.NoError(t, c.Subscribe("r", "shared", Selector{}, 1))
	replayed := takeAll(t, c, 1)
	require.EqualValues(t, 7, *replayed[0].Shared.(*uint64))
}

// TestResumeSharedTopic: frames read from the outbox carry the value too.
func TestResumeSharedTopic(t *testing.T) {
	lc := newLiveChain(t, 64)
	lc.engine.AddSharedTopic("shared", events.EventTypeBlock, numberSharer)
	lc.commit(3)
	lc.waitPublished()
	c := lc.engine.Connect()
	require.NoError(t, c.SubscribeFrom(context.Background(), "1", "shared", Selector{}, 1))
	for i, f := range takeAll(t, c, 3) {
		require.EqualValues(t, i+1, f.Seq)
		require.NotNil(t, f.Shared)
		require.Equal(t, "1", f.Sub)
	}
}
