package graphql

import (
	"context"
	"math/rand/v2"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/pkg/core/port"
	"github.com/0xmhha/indexer-go/pkg/events"
	"github.com/0xmhha/indexer-go/pkg/stream"
)

// Small pools, so that random filters and events often meet.
var (
	addressPool = []common.Address{{}, {0xaa, 0xbb}, {0xcc}, common.HexToAddress("0x52908400098527886E0F7030069857D2E4169EE7")}
	topicPool   = []common.Hash{{}, {0x01}, {0xfe}}
	namePool    = []string{"Mint", "Burn", ""}
)

func pick[T any](r *rand.Rand, pool []T) T { return pool[r.IntN(len(pool))] }

// hexAddress writes an address in one of the spellings a client may use.
func hexAddress(r *rand.Rand) string {
	s := pick(r, addressPool).Hex()
	switch r.IntN(3) {
	case 0:
		return strings.ToLower(s)
	case 1:
		return "0x" + strings.ToUpper(s[2:])
	default:
		return s
	}
}

func addressList(r *rand.Rand) []interface{} {
	out := make([]interface{}, 1+r.IntN(3))
	for i := range out {
		out[i] = hexAddress(r)
	}
	return out
}

func blockRange(r *rand.Rand, filter map[string]interface{}) {
	if r.IntN(5) == 0 {
		filter["fromBlock"] = strconv.Itoa(1 + r.IntN(3))
	}
	if r.IntN(5) == 0 {
		filter["toBlock"] = strconv.Itoa(3 + r.IntN(3))
	}
}

var subscriptionKinds = []string{"logs", "newTransaction", "newPendingTransactions", sourcedKind}

// sourcedKind is an extension's subscription. The builders of the real
// extensions are tested in their packages.
const sourcedKind = "sourced"

type sourced struct {
	events.Stream
	contract common.Address
	name     string
	block    uint64
}

func (*sourced) Type() events.EventType                     { return sourcedKind }
func (*sourced) Timestamp() time.Time                       { return time.Time{} }
func (e *sourced) Source() (common.Address, string, uint64) { return e.contract, e.name, e.block }

// randomSubscription builds a subscription's filter with the builders the
// server uses.
func randomSubscription(t *testing.T, r *rand.Rand) (string, events.EventType, *events.Filter) {
	kind := pick(r, subscriptionKinds)
	f := map[string]interface{}{}
	var (
		filter    *events.Filter
		eventType events.EventType
		err       error
	)
	switch kind {
	case "logs":
		if r.IntN(3) == 0 {
			f["address"] = hexAddress(r)
		}
		if r.IntN(5) == 0 {
			f["addresses"] = addressList(r)
		}
		if r.IntN(2) == 0 {
			topics := make([]interface{}, r.IntN(5))
			for i := range topics {
				switch r.IntN(4) {
				case 0: // wildcard
				case 1:
					topics[i] = []interface{}{}
				case 2:
					topics[i] = pick(r, topicPool).Hex()
				default:
					topics[i] = []interface{}{pick(r, topicPool).Hex(), pick(r, topicPool).Hex()}
				}
			}
			f["topics"] = topics
		}
		blockRange(r, f)
		filter, err = buildLogFilter(f)
		eventType = events.EventTypeLog
	case "newTransaction":
		for _, clause := range []string{"from", "to"} {
			if r.IntN(3) == 0 {
				f[clause] = addressList(r)
			}
		}
		blockRange(r, f)
		filter, err = buildTransactionFilter(f)
		eventType = events.EventTypeTransaction
		// No client filter sets Addresses today; the engine still honors it.
		if r.IntN(3) == 0 {
			if filter == nil {
				filter = events.NewFilter()
			}
			filter.Addresses = []common.Address{pick(r, addressPool), pick(r, addressPool)}
		}
	case "newPendingTransactions":
		eventType = events.EventTypeTransaction
	default:
		eventType = sourcedKind
		filter = events.NewFilter()
		if r.IntN(2) == 0 {
			filter.Addresses = []common.Address{pick(r, addressPool), pick(r, addressPool)}
		}
		if r.IntN(2) == 0 {
			filter.CustomData = map[string]interface{}{"eventTypes": []string{pick(r, namePool), pick(r, namePool)}}
		}
	}
	if err != nil { // an empty range, say: the server refuses it too
		filter = nil
	}
	return kind, eventType, filter
}

func randomEvent(r *rand.Rand) events.Event {
	block := uint64(1 + r.IntN(5))
	switch r.IntN(3) {
	case 0:
		if r.IntN(20) == 0 {
			return &events.LogEvent{}
		}
		log := &types.Log{Address: pick(r, addressPool), BlockNumber: block, Removed: r.IntN(3) == 0}
		for range r.IntN(5) {
			log.Topics = append(log.Topics, pick(r, topicPool))
		}
		return events.NewLogEvent(log)
	case 1:
		ev := &events.TransactionEvent{From: pick(r, addressPool), BlockNumber: block, Value: "1"}
		switch r.IntN(4) {
		case 0: // contract creation
		case 1:
			to := ev.From
			ev.To = &to
		default:
			to := pick(r, addressPool)
			ev.To = &to
		}
		return ev
	default:
		return &sourced{contract: pick(r, addressPool), name: pick(r, namePool), block: block}
	}
}

// FuzzSubscriptionIndex compares the deliveries of the server's engine to
// one connection with those of trying every subscription in the order
// registered, over random filters and events.
func FuzzSubscriptionIndex(f *testing.F) {
	for seed := range uint64(40) {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, seed uint64) {
		r := rand.New(rand.NewPCG(seed, 1))
		bus := events.NewEventBus(16, 1<<12)
		go bus.Run()
		defer bus.Stop()
		server := NewSubscriptionServer(bus, zap.NewNop(), false)
		defer server.Close()
		engine := server.subscriptionEngine()
		encodeSourced := func(events.Event) ([]byte, bool) { return []byte("{}"), true }
		engine.AddTopic(sourcedKind, sourcedKind, encodeSourced)
		engine.SetKeys(sourcedKind, eventKeys(sourcedKind))
		conn := engine.Connect()
		defer conn.Close()

		type reference struct {
			id, kind  string
			eventType events.EventType
			filter    *events.Filter
		}
		var all []reference // in registration order
		subscribe := func() {
			kind, eventType, filter := randomSubscription(t, r)
			id := strconv.Itoa(r.Int())
			require.NoError(t, conn.Subscribe(id, kind, subscriptionSelector(eventType, filter), 0))
			all = append(all, reference{id: id, kind: kind, eventType: eventType, filter: filter})
		}
		for range 1 + r.IntN(30) {
			subscribe()
		}
		for range 60 {
			switch r.IntN(8) {
			case 0:
				subscribe()
			case 1:
				if len(all) > 0 {
					i := r.IntN(len(all))
					conn.Unsubscribe(all[i].id)
					all = append(all[:i], all[i+1:]...)
				}
			}
			ev := randomEvent(r)
			var want []string
			for _, s := range all {
				if s.eventType != ev.Type() || (s.filter != nil && !s.filter.Match(ev)) {
					continue
				}
				encode := subscriptionEncoder(s.kind)
				if s.kind == sourcedKind {
					encode = encodeSourced
				}
				if _, ok := encode(ev); ok {
					want = append(want, s.id)
				}
			}
			engine.Publish(ev)
			frames, err := conn.Take()
			require.NoError(t, err)
			var got []string
			for _, frame := range frames {
				got = append(got, frame.Sub)
			}
			require.Equal(t, want, got, "event %T %+v", ev, ev)
		}
		require.Equal(t, len(all), engine.Stats().Subscriptions)
	})
}

// TestSubscriptionFiltersAreKeyed pins the condition each filter is indexed
// by: one of those that must hold.
func TestSubscriptionFiltersAreKeyed(t *testing.T) {
	a, b := addressPool[1], addressPool[2]
	topic := topicPool[1]
	logs := func(f map[string]interface{}) (events.EventType, *events.Filter) {
		filter, err := buildLogFilter(f)
		require.NoError(t, err)
		return events.EventTypeLog, filter
	}
	txs := func(f map[string]interface{}) (events.EventType, *events.Filter) {
		filter, err := buildTransactionFilter(f)
		require.NoError(t, err)
		return events.EventTypeTransaction, filter
	}
	for name, tc := range map[string]struct {
		filter func() (events.EventType, *events.Filter)
		keys   int
	}{
		"log addresses before topics": {func() (events.EventType, *events.Filter) {
			return logs(map[string]interface{}{"address": a.Hex(), "topics": []interface{}{[]interface{}{topic.Hex(), topicPool[2].Hex()}}})
		}, 1},
		"log topic after a wildcard": {func() (events.EventType, *events.Filter) {
			return logs(map[string]interface{}{"topics": []interface{}{nil, []interface{}{topic.Hex(), topicPool[2].Hex()}, topic.Hex()}})
		}, 2},
		"log wildcards only": {func() (events.EventType, *events.Filter) {
			return logs(map[string]interface{}{"topics": []interface{}{nil, []interface{}{}}, "fromBlock": "1"})
		}, 0},
		"sender before recipient": {func() (events.EventType, *events.Filter) {
			return txs(map[string]interface{}{"from": a.Hex(), "to": []interface{}{a.Hex(), b.Hex()}})
		}, 1},
		"recipients": {func() (events.EventType, *events.Filter) {
			return txs(map[string]interface{}{"to": []interface{}{a.Hex(), b.Hex()}})
		}, 2},
		"block range only": {func() (events.EventType, *events.Filter) {
			return txs(map[string]interface{}{"fromBlock": "1"})
		}, 0},
	} {
		eventType, filter := tc.filter()
		require.Len(t, subscriptionSelector(eventType, filter).Keys, tc.keys, name)
	}
}

// TestTopicKeysAreByPosition: a topic asked for at one position is not found
// in a log that has it at another.
// TestUnexpectedKindsAreNotKeyed: what the key functions do not know is left
// to Match.
func TestUnexpectedKindsAreNotKeyed(t *testing.T) {
	for _, eventType := range []events.EventType{events.EventTypeLog, events.EventTypeTransaction, sourcedKind} {
		for name, ev := range map[string]events.Event{
			"another kind": &events.BlockEvent{},
			"no log":       &events.LogEvent{},
			"typed nil":    (*sourced)(nil),
		} {
			keys, known := eventKeys(eventType)(ev)
			require.False(t, known, "%s: %s", eventType, name)
			require.Empty(t, keys)
		}
	}
	sel := subscriptionSelector(sourcedKind, &events.Filter{CustomData: map[string]interface{}{"eventTypes": "Mint"}})
	require.Empty(t, sel.Keys)
}

func TestTopicKeysAreByPosition(t *testing.T) {
	topic, other := topicPool[1], topicPool[2]
	filter, err := buildLogFilter(map[string]interface{}{"topics": []interface{}{nil, topic.Hex()}})
	require.NoError(t, err)
	want := subscriptionSelector(events.EventTypeLog, filter).Keys
	require.Len(t, want, 1)
	keys := func(topics ...common.Hash) []stream.Key {
		got, ok := logKeys(events.NewLogEvent(&types.Log{Topics: topics}))
		require.True(t, ok)
		return got
	}
	require.Contains(t, keys(other, topic), want[0])
	require.NotContains(t, keys(topic, other), want[0])
}

// TestSubscribeMessagesAreIndexed checks that the server indexes what its
// clients subscribe to, resumed subscriptions included.
func TestSubscribeMessagesAreIndexed(t *testing.T) {
	bus := events.NewEventBus(16, 1<<12)
	go bus.Run()
	defer bus.Stop()
	server := NewSubscriptionServer(bus, zap.NewNop(), false)
	server.SetOutbox(emptyOutbox{})
	defer server.Close()
	srv := httptest.NewServer(server)
	defer srv.Close()

	ws, _, err := (&websocket.Dialer{Subprotocols: []string{"graphql-transport-ws"}}).Dial("ws"+strings.TrimPrefix(srv.URL, "http"), nil)
	require.NoError(t, err)
	defer func() { _ = ws.Close() }()
	require.NoError(t, ws.WriteJSON(map[string]interface{}{"type": "connection_init"}))
	address := addressPool[1].Hex()
	for i, sub := range []struct {
		query     string
		variables map[string]interface{}
	}{
		{"subscription { logs { address } }", map[string]interface{}{"filter": map[string]interface{}{"address": address}}},
		{"subscription { logs { address } }", map[string]interface{}{"filter": map[string]interface{}{"address": address}, "fromSequence": "1"}},
		{"subscription { newTransaction { hash } }", map[string]interface{}{"filter": map[string]interface{}{"from": address}}},
		{"subscription { newBlock { number } }", nil},
	} {
		require.NoError(t, ws.WriteJSON(map[string]interface{}{"id": strconv.Itoa(i), "type": "subscribe",
			"payload": map[string]interface{}{"query": sub.query, "variables": sub.variables}}))
	}
	engine := server.subscriptionEngine()
	require.Eventually(t, func() bool { return engine.Stats().Subscriptions == 4 }, 5*time.Second, time.Millisecond)
	require.Equal(t, 3, engine.Stats().Keyed)
}

// emptyOutbox holds nothing.
type emptyOutbox struct{}

func (emptyOutbox) ReadOutbox(context.Context, uint64, int) ([]port.OutboxEntry, error) {
	return nil, nil
}
func (emptyOutbox) LastOutboxSeq(context.Context) (uint64, error) { return 0, nil }
