package stream

import (
	"context"
	"runtime"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/0xmhha/indexer-go/pkg/core/port"
	"github.com/0xmhha/indexer-go/pkg/events"
)

const (
	byNumber = 1 // the block's number
	byParity = 2 // its number modulo 2
)

func numberKey(n uint64) Key { return Key{Field: byNumber, Value: strconv.FormatUint(n, 10)} }
func parityKey(n uint64) Key { return Key{Field: byParity, Value: strconv.FormatUint(n%2, 10)} }

func blockKeys(ev events.Event) ([]Key, bool) {
	b, ok := ev.(*events.BlockEvent)
	if !ok {
		return nil, false
	}
	return []Key{numberKey(b.Number), parityKey(b.Number)}, true
}

func newKeyedEngine(t testing.TB, buffer int) *Engine {
	t.Helper()
	e := NewEngine(EngineConfig{Buffer: buffer})
	e.AddTopic("blocks", events.EventTypeBlock, numberEncoder(nil))
	e.SetKeys(events.EventTypeBlock, blockKeys)
	return e
}

// wants selects block n, counting the events it is asked about.
func wants(n uint64, calls *atomic.Int64) Selector {
	return Selector{Keys: []Key{numberKey(n)}, Match: func(ev events.Event) bool {
		if calls != nil {
			calls.Add(1)
		}
		return ev.(*events.BlockEvent).Number == n
	}}
}

func subs(t *testing.T, c *Conn) []string {
	t.Helper()
	frames, err := c.Take()
	require.NoError(t, err)
	var out []string
	for _, f := range frames {
		out = append(out, f.Sub)
	}
	return out
}

func requireEmptyIndex(t *testing.T, e *Engine) {
	t.Helper()
	for eventType, x := range *e.index.Load() {
		x.mu.RLock()
		require.Empty(t, *x.plain.Load(), eventType)
		require.Empty(t, x.byKey, "%s: a bucket is left", eventType)
		x.mu.RUnlock()
		require.Zero(t, x.keyed.Load(), eventType)
	}
	require.Zero(t, e.Stats().Subscriptions)
	require.Zero(t, e.Stats().Keyed)
}

func TestPublishTriesOnlySubscriptionsSharingAKey(t *testing.T) {
	var calls atomic.Int64
	e := newKeyedEngine(t, 0)
	c := e.Connect()
	for i := range uint64(10_000) {
		require.NoError(t, c.Subscribe(strconv.FormatUint(i, 10), "blocks", wants(i, &calls), 0))
	}
	require.NoError(t, c.Subscribe("again", "blocks", wants(7, &calls), 0))

	e.Publish(blockEvent(42, 0))
	require.Equal(t, int64(1), calls.Swap(0))
	require.Equal(t, []string{"42"}, subs(t, c))

	e.Publish(blockEvent(7, 0))
	require.Equal(t, int64(2), calls.Swap(0))
	require.Equal(t, []string{"7", "again"}, subs(t, c))

	e.Publish(blockEvent(20_000, 0))
	require.Zero(t, calls.Load())
	require.Empty(t, subs(t, c))
}

// TestIndexedDeliveryKeepsRegistrationOrder covers subscriptions with and
// without keys, several keys for one event, and repeated keys.
func TestIndexedDeliveryKeepsRegistrationOrder(t *testing.T) {
	e := newKeyedEngine(t, 0)
	c := e.Connect()
	var calls atomic.Int64
	all := func(keys ...Key) Selector {
		return Selector{Keys: keys, Match: func(events.Event) bool { calls.Add(1); return true }}
	}
	require.NoError(t, c.Subscribe("a", "blocks", all(parityKey(1)), 0))
	require.NoError(t, c.Subscribe("b", "blocks", Selector{}, 0))
	require.NoError(t, c.Subscribe("c", "blocks", all(numberKey(3), parityKey(3), numberKey(3)), 0))
	require.NoError(t, c.Subscribe("d", "blocks", all(numberKey(3)), 0))
	require.NoError(t, c.Subscribe("e", "blocks", Selector{}, 0))
	require.NoError(t, c.Subscribe("f", "blocks", all(numberKey(5), numberKey(3)), 0))

	e.Publish(blockEvent(3, 0))
	require.Equal(t, []string{"a", "b", "c", "d", "e", "f"}, subs(t, c))
	require.Equal(t, int64(4), calls.Load(), "a subscription is asked once")
	require.Equal(t, 6, e.Stats().Subscriptions, "a subscription counts once")
	require.Equal(t, 4, e.Stats().Keyed)

	c.Unsubscribe("c")
	c.Unsubscribe("b")
	require.NoError(t, c.Subscribe("b", "blocks", Selector{}, 0))
	e.Publish(blockEvent(3, 0))
	require.Equal(t, []string{"a", "d", "e", "f", "b"}, subs(t, c))
}

func TestEventWithUnknownKeysTriesEverySubscription(t *testing.T) {
	e := newKeyedEngine(t, 0)
	e.SetKeys(events.EventTypeBlock, func(events.Event) ([]Key, bool) { return nil, false })
	c := e.Connect()
	require.NoError(t, c.Subscribe("a", "blocks", wants(1, nil), 0))
	require.NoError(t, c.Subscribe("b", "blocks", Selector{}, 0))
	require.NoError(t, c.Subscribe("c", "blocks", Selector{Keys: []Key{numberKey(1), parityKey(1)}}, 0))
	require.NoError(t, c.Subscribe("d", "blocks", wants(2, nil), 0))

	e.Publish(blockEvent(1, 0))
	require.Equal(t, []string{"a", "b", "c"}, subs(t, c))
}

func TestKeysWithoutKeyFunctionAreIgnored(t *testing.T) {
	e := NewEngine(EngineConfig{})
	e.AddTopic("blocks", events.EventTypeBlock, numberEncoder(nil))
	c := e.Connect()
	var calls atomic.Int64
	require.NoError(t, c.Subscribe("a", "blocks", wants(1, &calls), 0))
	e.Publish(blockEvent(2, 0))
	require.Equal(t, int64(1), calls.Load())
	require.Equal(t, 1, e.Stats().Subscriptions)
	require.Zero(t, e.Stats().Keyed)
	c.Close()
	requireEmptyIndex(t, e)
}

// TestIndexChangesCostTheirBuckets counts the bytes allocated, which grow
// with the square of the subscriptions if every change rebuilds the index.
func TestIndexChangesCostTheirBuckets(t *testing.T) {
	const n = 10_000
	e := newKeyedEngine(t, 0)
	c := e.Connect()
	allocated := func(f func()) uint64 {
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		f()
		runtime.ReadMemStats(&after)
		return after.TotalAlloc - before.TotalAlloc
	}
	ids := make([]string, n)
	for i := range ids {
		ids[i] = strconv.Itoa(i)
	}

	require.NoError(t, c.Subscribe("kept", "blocks", wants(n, nil), 0))
	x := (*e.index.Load())[events.EventTypeBlock]
	kept := &x.byKey[numberKey(n)][0]

	added := allocated(func() {
		for i, id := range ids {
			require.NoError(t, c.Subscribe(id, "blocks", wants(uint64(i), nil), 0))
		}
	})
	removed := allocated(func() {
		for _, id := range ids {
			c.Unsubscribe(id)
		}
	})
	require.Less(t, added, uint64(50<<20), "adding rebuilt more than the new buckets")
	require.Less(t, removed, uint64(50<<20), "removing rebuilt more than the affected buckets")
	require.Same(t, kept, &x.byKey[numberKey(n)][0], "another key's bucket was rebuilt")
	require.Len(t, x.byKey, 1, "empty buckets are deleted")
}

// TestManyKeysAreNotIndexed limits what registering and removing one
// subscription costs: past maxKeys it is tried for every event instead.
func TestManyKeysAreNotIndexed(t *testing.T) {
	e := newKeyedEngine(t, 0)
	c := e.Connect()
	keys := make([]Key, 0, maxKeys+2)
	for i := range uint64(maxKeys) {
		keys = append(keys, numberKey(i))
	}
	keys = append(keys, numberKey(0)) // a repeat does not count
	require.NoError(t, c.Subscribe("most", "blocks", Selector{Keys: keys}, 0))
	require.Equal(t, 1, e.Stats().Keyed)
	keys = append(keys, numberKey(maxKeys))
	require.NoError(t, c.Subscribe("more", "blocks", Selector{Keys: keys}, 0))
	require.Equal(t, 1, e.Stats().Keyed)
	require.Equal(t, 2, e.Stats().Subscriptions)

	e.Publish(blockEvent(maxKeys, 0))
	require.Equal(t, []string{"more"}, subs(t, c))
	e.Publish(blockEvent(maxKeys-1, 0))
	require.Equal(t, []string{"most", "more"}, subs(t, c))
	c.Close()
	requireEmptyIndex(t, e)
}

// TestCandidatesAreStable holds a publisher's candidates while subscriptions
// of the same bucket and of the list without keys come and go.
func TestCandidatesAreStable(t *testing.T) {
	for name, sel := range map[string]Selector{"keyed": {Keys: []Key{numberKey(1)}}, "plain": {}} {
		t.Run(name, func(t *testing.T) {
			e := newKeyedEngine(t, 0)
			c := e.Connect()
			for i := range 5 {
				require.NoError(t, c.Subscribe(strconv.Itoa(i), "blocks", sel, 0))
			}
			got, err := (*e.index.Load())[events.EventTypeBlock].candidates(blockEvent(1, 0))
			require.NoError(t, err)
			require.Len(t, got, 5)
			want := append([]*subscription(nil), got...)
			c.Unsubscribe("1")
			for i := range 20 {
				require.NoError(t, c.Subscribe("new"+strconv.Itoa(i), "blocks", sel, 0))
				c.Unsubscribe(strconv.Itoa(i))
			}
			require.Equal(t, want, got)
		})
	}
}

func TestIndexIsEmptyAfterEveryEnd(t *testing.T) {
	subscribe := func(t *testing.T, c *Conn) {
		require.NoError(t, c.Subscribe("plain", "blocks", Selector{}, 0))
		require.NoError(t, c.Subscribe("one", "blocks", wants(1, nil), 0))
		require.NoError(t, c.Subscribe("two", "blocks", Selector{Keys: []Key{numberKey(1), parityKey(0), numberKey(2)}}, 0))
		require.NoError(t, c.Subscribe("same", "blocks", wants(1, nil), 0))
	}
	ends := map[string]func(e *Engine, c *Conn){
		"unsubscribe": func(_ *Engine, c *Conn) {
			for _, id := range []string{"two", "plain", "same", "one", "one"} {
				c.Unsubscribe(id)
			}
		},
		"connection close": func(_ *Engine, c *Conn) { c.Close() },
		"engine close":     func(e *Engine, _ *Conn) { e.Close() },
		"slow": func(e *Engine, c *Conn) {
			for range 3 {
				e.Publish(blockEvent(1, 0))
			}
			<-c.Done()
		},
	}
	for name, end := range ends {
		t.Run(name, func(t *testing.T) {
			e := newKeyedEngine(t, 4)
			c, other := e.Connect(), e.Connect()
			subscribe(t, c)
			require.NoError(t, other.Subscribe("one", "blocks", wants(1, nil), 0))
			other.Unsubscribe("one")
			end(e, c)
			requireEmptyIndex(t, e)
		})
	}
}

// TestResumedSubscriptionIsKeyed resumes with keys: the outbox is filtered
// by Match, and the live events are found through the keys.
func TestResumedSubscriptionIsKeyed(t *testing.T) {
	lc := newLiveChain(t, 0)
	lc.engine.SetKeys(events.EventTypeBlock, blockKeys)
	lc.commit(10)
	lc.waitPublished()

	var calls atomic.Int64
	odd := Selector{Keys: []Key{parityKey(1)}, Match: func(ev events.Event) bool {
		calls.Add(1)
		return ev.(*events.BlockEvent).Number%2 == 1
	}}
	c := lc.engine.Connect()
	require.NoError(t, c.SubscribeFrom(context.Background(), "odd", "blocks", odd, 1))
	require.Equal(t, 1, lc.engine.Stats().Keyed)
	got, err := readUpTo(t, c, 9)
	require.NoError(t, err)
	require.Equal(t, []uint64{1, 3, 5, 7, 9}, got)

	lc.commit(10)
	lc.waitPublished()
	got, err = readUpTo(t, c, 19)
	require.NoError(t, err)
	require.Equal(t, []uint64{11, 13, 15, 17, 19}, got)
	require.Equal(t, int64(15), calls.Load(), "10 from the outbox and the 5 live ones of its key")
	c.Close()
	requireEmptyIndex(t, lc.engine)
}

// TestIndexConcurrentChanges publishes while connections subscribe,
// resume, unsubscribe and close. A subscription registered throughout
// receives every event of its key in order, and nothing is left indexed.
func TestIndexConcurrentChanges(t *testing.T) {
	const published = 400
	e := newKeyedEngine(t, 4*published)
	e.SetOutbox(emptyOutbox{})
	stable := e.Connect()
	require.NoError(t, stable.Subscribe("odd", "blocks", Selector{Keys: []Key{parityKey(1)}}, 0))

	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := range uint64(published) {
			e.Publish(blockEvent(i, 0))
		}
	}()
	for w := range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range 50 {
				c := e.Connect()
				var inner sync.WaitGroup
				inner.Add(2)
				closeEarly := (i+w)%2 == 0
				go func() {
					defer inner.Done()
					// Errors: the connection may have been closed meanwhile.
					_ = c.Subscribe("k", "blocks", wants(uint64(i), nil), i%3)
					_ = c.Subscribe("p", "blocks", Selector{}, 0)
					_ = c.SubscribeFrom(context.Background(), "r", "blocks", wants(uint64(w), nil), 1)
					c.Unsubscribe("k")
				}()
				go func() {
					defer inner.Done()
					if closeEarly {
						c.Close()
					}
				}()
				inner.Wait()
				c.Close()
			}
		}()
	}
	wg.Wait()

	frames, err := stable.Take()
	require.NoError(t, err)
	require.Len(t, frames, published/2)
	for i, f := range frames {
		require.Equal(t, strconv.Itoa(2*i+1), string(f.Payload))
	}
	stable.Close()
	requireEmptyIndex(t, e)
}

// emptyOutbox holds nothing, so resuming subscriptions go live at once.
type emptyOutbox struct{}

func (emptyOutbox) ReadOutbox(context.Context, uint64, int) ([]port.OutboxEntry, error) {
	return nil, nil
}
func (emptyOutbox) LastOutboxSeq(context.Context) (uint64, error) { return 0, nil }

// TestSubscriptionEndedWhileSubscribingIsNotIndexed ends the subscription
// from its Match during the history replay, which runs before registration.
func TestSubscriptionEndedWhileSubscribingIsNotIndexed(t *testing.T) {
	ends := map[string]func(c *Conn){
		"unsubscribe": func(c *Conn) { c.Unsubscribe("1") },
		"close":       func(c *Conn) { c.Close() },
	}
	for name, end := range ends {
		t.Run(name, func(t *testing.T) {
			e := newKeyedEngine(t, 0)
			e.Publish(blockEvent(1, 0))
			c := e.Connect()
			sel := Selector{Keys: []Key{numberKey(1)}, Match: func(events.Event) bool { end(c); return true }}
			require.NoError(t, c.Subscribe("1", "blocks", sel, 1))
			requireEmptyIndex(t, e)
		})
	}
}
