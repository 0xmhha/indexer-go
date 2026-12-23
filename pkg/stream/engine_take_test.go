package stream

import (
	"runtime"
	"testing"
	"weak"

	"github.com/stretchr/testify/require"

	"github.com/0xmhha/indexer-go/pkg/events"
)

// takenPayloadSize keeps each payload in an allocation of its own, so a
// weak pointer to it tells whether it is still referenced.
const takenPayloadSize = 4 << 10

// publishTracked queues one frame for c and returns a weak pointer to its
// payload.
func publishTracked(e *Engine, seq uint64, last *weak.Pointer[byte]) {
	e.AddTopic("big", events.EventTypeBlock, func(events.Event) ([]byte, bool) {
		b := make([]byte, takenPayloadSize)
		*last = weak.Make(&b[0])
		return b, true
	})
	e.Publish(blockEvent(seq, seq))
}

// TestTakeReleasesTakenFrames: once the writer is done with a batch, the
// connection's queue does not keep the batch's payloads alive.
func TestTakeReleasesTakenFrames(t *testing.T) {
	tests := []struct {
		name        string
		unsubscribe bool // before Take, so Take drops the frame
		wantFrames  int
	}{
		{"delivered frame", false, 1},
		{"frame of an ended subscription", true, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := NewEngine(EngineConfig{})
			defer e.Close()
			e.AddTopic("big", events.EventTypeBlock, numberEncoder(nil))
			c := e.Connect()
			defer c.Close()
			require.NoError(t, c.Subscribe("s", "big", Selector{}, 0))

			var payload weak.Pointer[byte]
			publishTracked(e, 1, &payload)
			if tt.unsubscribe {
				c.Unsubscribe("s")
			}
			frames, err := c.Take()
			require.NoError(t, err)
			require.Len(t, frames, tt.wantFrames)
			runtime.GC()
			require.Nil(t, payload.Value(), "the queue still references a taken frame")
			runtime.KeepAlive(c)
		})
	}
}

// TestTakenFramesStayIntact: a batch the writer is still reading is not
// changed by Take's clearing of the queue or by the frames queued after it.
func TestTakenFramesStayIntact(t *testing.T) {
	e := NewEngine(EngineConfig{})
	defer e.Close()
	e.AddTopic("blocks", events.EventTypeBlock, numberEncoder(nil))
	c := e.Connect()
	defer c.Close()
	require.NoError(t, c.Subscribe("s", "blocks", Selector{}, 0))

	for n := uint64(1); n <= 3; n++ {
		e.Publish(blockEvent(n, n))
	}
	first, err := c.Take()
	require.NoError(t, err)
	for n := uint64(4); n <= 6; n++ {
		e.Publish(blockEvent(n, n))
	}
	second, err := c.Take()
	require.NoError(t, err)

	require.Equal(t, []string{"s:1", "s:2", "s:3"}, payloads(first))
	require.Equal(t, []string{"s:4", "s:5", "s:6"}, payloads(second))
}

// TestTakeTagsFramesWithTheirSubscription: a frame carries the Tag of the
// subscription it was queued for, so a writer that holds it can tell that
// subscription from a later one of the same id.
func TestTakeTagsFramesWithTheirSubscription(t *testing.T) {
	e := NewEngine(EngineConfig{})
	defer e.Close()
	e.AddTopic("t", events.EventTypeBlock, func(events.Event) ([]byte, bool) { return []byte("{}"), true })
	c := e.Connect()
	defer c.Close()
	require.NoError(t, c.Subscribe("a", "t", Selector{Tag: "first"}, 0))
	e.Publish(&events.BlockEvent{Number: 1})
	frames, err := c.Take()
	require.NoError(t, err)
	require.Len(t, frames, 1)
	require.Equal(t, "first", frames[0].Tag)
}
