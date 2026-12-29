package stream

import (
	"context"
	"slices"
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

// secretEvents panics for the events of the given sequences.
func secretEvents(seqs ...uint64) func(events.Event) bool {
	return func(ev events.Event) bool {
		if slices.Contains(seqs, events.SequenceOf(ev)) {
			panic("secret event value")
		}
		return true
	}
}

// newPanicEngine returns an engine with the topics blocks and shared, which
// the given functions guard.
func newPanicEngine(t *testing.T, buffer int, blocks, shared func(events.Event) bool) (*Engine, *observer.ObservedLogs) {
	t.Helper()
	core, logs := observer.New(zap.ErrorLevel)
	e := NewEngine(EngineConfig{Buffer: buffer, Logger: zap.New(core)})
	t.Cleanup(e.Close)
	encode := numberEncoder(nil)
	e.AddTopic("blocks", events.EventTypeBlock, func(ev events.Event) ([]byte, bool) { blocks(ev); return encode(ev) })
	e.AddSharedTopic("shared", events.EventTypeBlock, func(ev events.Event) (any, bool) { shared(ev); return ev, true })
	return e, logs
}

// seqsOf are the sequences of the queued frames, 0 for one with an error.
func seqsOf(t *testing.T, c *Conn) []uint64 {
	t.Helper()
	frames, err := c.Take()
	require.NoError(t, err)
	out := []uint64{}
	for _, f := range frames {
		if f.Err != nil {
			require.ErrorIs(t, f.Err, ErrDelivery)
			require.NotContains(t, f.Err.Error(), "secret")
			out = append(out, 0)
			continue
		}
		out = append(out, f.Seq)
	}
	return out
}

// TestLiveFilterPanicEndsTheSubscription: a panic of a subscription's filter
// ends that subscription, once, and no other.
func TestLiveFilterPanicEndsTheSubscription(t *testing.T) {
	e, logs := newPanicEngine(t, 0, secretEvents(), secretEvents())
	c, other := e.Connect(), e.Connect()
	require.NoError(t, c.Subscribe("broken", "blocks", Selector{Match: secretEvents(2, 3), Tag: "tag"}, 0))
	require.NoError(t, other.Subscribe("a", "blocks", Selector{}, 0))
	for n := uint64(1); n <= 3; n++ {
		e.Publish(blockEvent(n, n))
	}
	require.ErrorIs(t, c.Subscribe("broken", "blocks", Selector{}, 0), ErrDuplicateSub, "the client was not told yet")
	before, failed := takeError(t, c)
	require.Len(t, before, 1)
	require.Equal(t, "broken", failed.Sub)
	require.Equal(t, "tag", failed.Tag)
	require.Equal(t, []uint64{1, 2, 3}, seqsOf(t, other))
	requireOnePanicLog(t, logs)
	require.Equal(t, 1, e.Stats().Subscriptions)

	require.NoError(t, c.Subscribe("broken", "blocks", Selector{}, 0))
	e.Publish(blockEvent(4, 4))
	require.Equal(t, []uint64{4}, seqsOf(t, c))
}

// TestLiveEncoderPanicEndsTheTopicsSubscriptions: a panic of an encoder ends
// every subscription of the topic that selects the event, and is logged once.
func TestLiveEncoderPanicEndsTheTopicsSubscriptions(t *testing.T) {
	for _, broken := range []string{"blocks", "shared"} {
		t.Run(broken, func(t *testing.T) {
			guards := map[string]func(events.Event) bool{"blocks": secretEvents(), "shared": secretEvents()}
			guards[broken] = secretEvents(2)
			e, logs := newPanicEngine(t, 0, guards["blocks"], guards["shared"])
			odd := Selector{Match: func(ev events.Event) bool { return events.SequenceOf(ev)%2 == 1 }}
			conns := make(map[string]*Conn)
			for name, sub := range map[string]struct {
				topic string
				sel   Selector
			}{"first": {broken, Selector{}}, "second": {broken, Selector{}}, "odd": {broken, odd}, "blocks": {"blocks", odd}, "shared": {"shared", odd}} {
				conns[name] = e.Connect()
				require.NoError(t, conns[name].Subscribe("a", sub.topic, sub.sel, 0))
			}
			for n := uint64(1); n <= 3; n++ {
				e.Publish(blockEvent(n, n))
			}
			for name, want := range map[string][]uint64{"first": {1, 0}, "second": {1, 0}, "odd": {1, 3}, "blocks": {1, 3}, "shared": {1, 3}} {
				require.Equal(t, want, seqsOf(t, conns[name]), name)
			}
			requireOnePanicLog(t, logs)
		})
	}
}

// TestKeyFunctionPanicTriesEverySubscription: events whose keys are not known
// still reach those they match, in the order of registration.
func TestKeyFunctionPanicTriesEverySubscription(t *testing.T) {
	e, logs := newPanicEngine(t, 0, secretEvents(), secretEvents())
	e.SetKeys(events.EventTypeBlock, func(events.Event) ([]Key, bool) { panic("secret key") })
	c := e.Connect()
	require.NoError(t, c.Subscribe("a", "blocks", Selector{Keys: []Key{{Value: "x"}}}, 0))
	require.NoError(t, c.Subscribe("b", "blocks", Selector{}, 0))
	require.NoError(t, c.Subscribe("c", "blocks", Selector{Keys: []Key{{Value: "y"}}, Match: func(events.Event) bool { return false }}, 0))
	for n := uint64(1); n <= 9; n++ {
		e.Publish(blockEvent(n, n))
	}
	frames, err := c.Take()
	require.NoError(t, err)
	require.Len(t, frames, 18)
	for i, f := range frames {
		require.Equal(t, []string{"a", "b"}[i%2], f.Sub)
		require.Equal(t, uint64(i/2+1), f.Seq)
	}
	require.Len(t, logs.All(), 4, "the 1st, 2nd, 4th and 8th")
}

// TestLivePanicEndsACatchUp: a live event that cannot be delivered to a
// subscription reading the outbox ends that reading, and the client is told
// once.
func TestLivePanicEndsACatchUp(t *testing.T) {
	ob := &fakeOutbox{}
	ob.commit(t, 3)
	reading, ended := make(chan struct{}), make(chan struct{})
	ob.onRead = func(ctx context.Context, _ int, _ uint64) error {
		close(reading)
		<-ctx.Done()
		close(ended)
		return ctx.Err()
	}
	e := newCatchUpEngine(t, EngineConfig{ReadWait: time.Minute}, ob)
	c := e.Connect()
	require.NoError(t, c.SubscribeFrom(t.Context(), "a", "blocks", Selector{Match: secretEvents(4)}, 1))
	<-reading
	e.Publish(blockEvent(4, 4))
	select {
	case <-ended:
	case <-time.After(5 * time.Second):
		t.Fatal("the reading goes on")
	}
	require.Equal(t, []uint64{0}, seqsOf(t, c))
	require.Empty(t, seqsOf(t, c))
}

// TestCatchUpStopsAfterALivePanic takes each step of a catch-up after a live
// event ended its subscription: none queues anything or ends it again.
func TestCatchUpStopsAfterALivePanic(t *testing.T) {
	ob := &fakeOutbox{}
	ob.commit(t, 3)
	ob.onRead = func(ctx context.Context, _ int, _ uint64) error { <-ctx.Done(); return ctx.Err() }
	e := newCatchUpEngine(t, EngineConfig{ReadWait: time.Minute}, ob)
	c := e.Connect()
	require.NoError(t, c.SubscribeFrom(t.Context(), "a", "blocks", Selector{Match: secretEvents(4)}, 1))
	c.mu.Lock()
	s := c.subs["a"]
	c.mu.Unlock()
	e.Publish(blockEvent(4, 4))

	ctx := t.Context()
	require.False(t, c.backfill(ctx, s, Frame{Sub: "a", Seq: 1}))
	require.Zero(t, c.deliverStored(ctx, s, topic{}, nil))
	held, done := c.goLive(s, 3)
	require.Empty(t, held)
	require.True(t, done)
	c.failSubscription(s, errStoredPanic)
	require.Equal(t, []uint64{0}, seqsOf(t, c))
}

// TestLivePanicAndCatchUpTellOnce runs a catch-up against the live copy of its
// last event, which cannot be delivered. A catch-up that gave the event before
// goes on; else the subscription ends, once. The events are in order without
// gaps either way.
func TestLivePanicAndCatchUpTellOnce(t *testing.T) {
	for range 50 {
		ob := &fakeOutbox{}
		ob.commit(t, 3)
		e := newCatchUpEngine(t, EngineConfig{}, ob)
		c := e.Connect()
		live := blockEvent(4, 4)
		require.NoError(t, c.SubscribeFrom(t.Context(), "a", "blocks", Selector{Match: func(ev events.Event) bool {
			if ev == live {
				panic("secret event value")
			}
			return true
		}}, 1))
		ob.commit(t, 1)
		e.Publish(live)
		var got []uint64
		require.Eventually(t, func() bool {
			got = append(got, seqsOf(t, c)...)
			return len(got) > 0 && (got[len(got)-1] == 0 || got[len(got)-1] == 4)
		}, 5*time.Second, 50*time.Microsecond)
		want := []uint64{1, 2, 3, 4}
		if ended := got[len(got)-1] == 0; ended {
			want = append(slices.Clone(want[:len(got)-1]), 0)
			require.Zero(t, e.Stats().Subscriptions)
		} else {
			require.Equal(t, 1, e.Stats().Subscriptions)
		}
		require.Equal(t, want, got)
		require.Empty(t, seqsOf(t, c))
		c.Close()
	}
}

// TestLivePanicKeepsTheResumePosition: a client disconnected before it was
// told resumes from the event that failed, not from the subscription's last
// one.
func TestLivePanicKeepsTheResumePosition(t *testing.T) {
	const buffer = 2
	e, _ := newPanicEngine(t, buffer, secretEvents(), secretEvents())
	c := e.Connect()
	require.NoError(t, c.Subscribe("quiet", "blocks", Selector{Match: func(ev events.Event) bool {
		return events.SequenceOf(ev) == 1 || secretEvents(1000)(ev) && false
	}}, 0))
	e.Publish(blockEvent(1, 1))
	require.Equal(t, []uint64{1}, seqsOf(t, c))
	for n := uint64(2); n < 999; n++ {
		e.Publish(blockEvent(n, n))
	}
	require.NoError(t, c.Subscribe("busy", "shared", Selector{Match: func(ev events.Event) bool { return events.SequenceOf(ev) != 1000 }}, 0))
	e.Publish(blockEvent(999, 999))
	require.Equal(t, []uint64{999}, seqsOf(t, c))
	e.Publish(blockEvent(1000, 1000)) // "quiet" ends
	e.Publish(blockEvent(1001, 1001)) // the queue is full
	e.Publish(blockEvent(1002, 1002))
	_, err := c.Take()
	var slow *SlowError
	require.ErrorAs(t, err, &slow)
	require.EqualValues(t, 1000, slow.ResumeFrom)
}

// TestLivePanicOfAnEventNotOwed: a subscription does not end for an event
// before its position, and a full queue still takes the error of one that is
// owed.
func TestLivePanicOfAnEventNotOwed(t *testing.T) {
	const buffer = 2
	ob := &fakeOutbox{}
	ob.commit(t, 3)
	e := newCatchUpEngine(t, EngineConfig{Buffer: buffer}, ob)
	c := e.Connect()
	require.NoError(t, c.SubscribeFrom(t.Context(), "a", "blocks", Selector{Match: secretEvents(4, 7)}, 5))
	require.Eventually(t, func() bool {
		c.mu.Lock()
		defer c.mu.Unlock()
		return !c.subs["a"].catching
	}, 5*time.Second, time.Millisecond)
	for n := uint64(4); n <= 7; n++ {
		e.Publish(blockEvent(n, n))
	}
	require.Equal(t, []uint64{5, 6, 0}, seqsOf(t, c))
}

// TestFilterPanicsOfOneEventAreLoggedOnce whatever the number of subscriptions.
func TestFilterPanicsOfOneEventAreLoggedOnce(t *testing.T) {
	e, logs := newPanicEngine(t, 0, secretEvents(), secretEvents())
	for range 3 {
		require.NoError(t, e.Connect().Subscribe("a", "blocks", Selector{Match: secretEvents(1)}, 0))
	}
	e.Publish(blockEvent(1, 1))
	requireOnePanicLog(t, logs)
	require.EqualValues(t, 3, logs.All()[0].ContextMap()["subscriptions"])
	require.Zero(t, e.Stats().Subscriptions)
}

// brokenEvent panics in the engine's own use of it.
type brokenEvent struct{ events.BlockEvent }

func (*brokenEvent) Type() events.EventType { panic("engine") }

// TestEnginePanicIsNotRecovered: a panic outside a subscription's functions
// reaches the caller of Publish.
func TestEnginePanicIsNotRecovered(t *testing.T) {
	e, _ := newPanicEngine(t, 0, secretEvents(), secretEvents())
	require.PanicsWithValue(t, "engine", func() { e.Publish(&brokenEvent{}) })
}

// BenchmarkPublishFiltered publishes to 1,000 filtered subscriptions.
func BenchmarkPublishFiltered(b *testing.B) {
	e := NewEngine(EngineConfig{})
	defer e.Close()
	e.AddTopic("blocks", events.EventTypeBlock, numberEncoder(nil))
	for range 1000 {
		if err := e.Connect().Subscribe("a", "blocks", Selector{Match: func(ev events.Event) bool { return ev == nil }}, 0); err != nil {
			b.Fatal(err)
		}
	}
	ev := blockEvent(1, 0)
	b.ReportAllocs()
	for b.Loop() {
		e.Publish(ev)
	}
}
