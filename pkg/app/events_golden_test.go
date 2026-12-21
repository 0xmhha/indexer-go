package app

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/internal/config"
	"github.com/0xmhha/indexer-go/pkg/chains"
	"github.com/0xmhha/indexer-go/pkg/core/port"
	"github.com/0xmhha/indexer-go/pkg/events"
	"github.com/0xmhha/indexer-go/pkg/feature"
	"github.com/0xmhha/indexer-go/pkg/testchain"
)

// The event goldens pin every form in which the indexer hands a block's
// events to a consumer: the outbox entries (/outbox/<seq>, the PostgreSQL
// outbox table), the decoded events durable notifications serialize, the
// events the fast path of notifications serializes before the commit, the
// events published without the outbox, and the GraphQL subscription
// payloads with and without the outbox. Wall-clock times are replaced;
// everything else is compared byte for byte.
// Regenerate with: go test ./pkg/app -run TestGoldenEventEncodings -update
const goldenEventsDir = "testdata/golden"

// eventScenario is one chain indexed for the event goldens.
type eventScenario struct {
	name string
	// build returns the chain, the heights to index and the features to
	// turn on or off (nil keeps the test chain defaults).
	build func(t *testing.T) (chain *testchain.Chain, from, to uint64, features map[string]bool)
	// after runs once the range is indexed (a reorganization); nil for none.
	after func(t *testing.T, ctx context.Context, a *App, chain *testchain.Chain)
}

func eventScenarios() []eventScenario {
	var evm *testchain.Scenario
	return []eventScenario{
		{
			name: "evm",
			build: func(*testing.T) (*testchain.Chain, uint64, uint64, map[string]bool) {
				evm = testchain.BuildDefault()
				return evm.Chain, 0, evm.Chain.Head(), nil
			},
			after: func(t *testing.T, ctx context.Context, a *App, chain *testchain.Chain) {
				reorgChain(evm, chain.Head()-3, 5)
				runUntilStored(t, ctx, a, chain.Head())
			},
		},
		{
			name: "stablenet",
			build: func(*testing.T) (*testchain.Chain, uint64, uint64, map[string]bool) {
				sc := testchain.BuildStableNet()
				return sc.Chain, 0, sc.Chain.Head(), nil
			},
		},
		{
			// A block recorded from a go-stablenet network: a WBFT header
			// and a fee delegation transaction (0x16), whose hashes the
			// go-ethereum rules do not reproduce.
			name: "stablenet-fee-delegation",
			build: func(t *testing.T) (*testchain.Chain, uint64, uint64, map[string]bool) {
				sc := testchain.BuildStableNet()
				for sc.Chain.Head() < feeDelegationBlock {
					sc.Chain.AddBlock()
				}
				blocks, receipts := stableNetLiveVectors(t)
				n := fmt.Sprint(feeDelegationBlock)
				sc.Chain.SetRawBlock(feeDelegationBlock, testchain.RawBlock{Block: blocks[n], Receipts: receipts[n]})
				// Only the fee delegation feature: the others would ask the
				// test chain about the recorded block's accounts.
				profile, ok := chains.Lookup("stablenet")
				require.True(t, ok)
				features := map[string]bool{}
				for _, name := range append(feature.Defaults(), profile.Features()...) {
					features[name] = false
				}
				features["stablenet.fee_delegation"] = true
				return sc.Chain, feeDelegationBlock, feeDelegationBlock, features
			},
		},
	}
}

// feeDelegationBlock is the recorded block holding a fee delegation
// transaction (x/stablenet/testdata/live_vectors.json).
const feeDelegationBlock = 33

func stableNetLiveVectors(t *testing.T) (blocks, receipts map[string]json.RawMessage) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "..", "x", "stablenet", "testdata", "live_vectors.json"))
	require.NoError(t, err)
	var v struct {
		Blocks   map[string]json.RawMessage `json:"blocks"`
		Receipts map[string]json.RawMessage `json:"receipts"`
	}
	require.NoError(t, json.Unmarshal(raw, &v))
	return v.Blocks, v.Receipts
}

// runUntilStored runs the live loop until block head is stored.
func runUntilStored(t *testing.T, ctx context.Context, a *App, head uint64) {
	t.Helper()
	loopCtx, stop := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() { done <- a.fetcher.Run(loopCtx) }()
	require.Eventually(t, func() bool {
		b, err := a.storage.GetBlock(ctx, head)
		return err == nil && b.Extra != nil
	}, time.Minute, 20*time.Millisecond)
	stop()
	<-done
}

// TestGoldenEventEncodings pins the events of each scenario in every form a
// consumer reads them (see goldenEventsDir), and requires the published
// block and transaction hashes to be the ones the chain reports.
func TestGoldenEventEncodings(t *testing.T) {
	for _, sc := range eventScenarios() {
		t.Run(sc.name, func(t *testing.T) {
			var got strings.Builder
			for _, outbox := range []bool{true, false} {
				for _, line := range captureEvents(t, sc, outbox) {
					got.WriteString(line)
					got.WriteByte('\n')
				}
			}
			path := filepath.Join(goldenEventsDir, "events-"+sc.name+".txt")
			if *updateGolden {
				require.NoError(t, os.WriteFile(path, []byte(got.String()), 0o644))
				return
			}
			want, err := os.ReadFile(path)
			require.NoError(t, err, "missing golden file; run with -update")
			require.Equal(t, string(want), got.String())
		})
	}
}

// wallClock matches the JSON values that hold the time an event was
// created instead of chain data.
var wallClock = regexp.MustCompile(`"(created_at|CreatedAt|detected_at|DetectedAt)":"[^"]*"|"timestamp":[0-9]+`)

func normalizeEventJSON(data []byte) string {
	return wallClock.ReplaceAllStringFunc(string(data), func(m string) string {
		if strings.HasPrefix(m, `"timestamp"`) {
			return `"timestamp":0`
		}
		return m[:strings.Index(m, ":")+1] + `"<time>"`
	})
}

// recordingTap is a fetch.BlockTap that keeps the JSON of every event
// offered, as the fast path of notifications serializes it.
type recordingTap struct {
	mu    sync.Mutex
	lines []string
}

func (r *recordingTap) Active() bool { return true }

func (r *recordingTap) OfferBlock(height uint64, evs []events.Event) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, ev := range evs {
		data, err := json.Marshal(ev)
		if err != nil {
			data = []byte("error: " + err.Error())
		}
		r.lines = append(r.lines, fmt.Sprintf("fast %d %s %s", height, ev.Type(), normalizeEventJSON(data)))
	}
}

func (r *recordingTap) recorded() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.lines...)
}

// captureEvents indexes the scenario once, with the outbox on or off, and
// returns the lines of its golden section.
func captureEvents(t *testing.T, sc eventScenario, outbox bool) []string {
	t.Helper()
	chain, from, to, features := sc.build(t)
	srv := testchain.NewServer(chain)
	defer srv.Close()

	cfg := config.NewConfig()
	cfg.RPC.Endpoint = srv.URL()
	cfg.RPC.Timeout = 5 * time.Second
	setTestDatabase(t, cfg, filepath.Join(t.TempDir(), "db"))
	cfg.Indexer.PollInterval = 10 * time.Millisecond
	cfg.EventBus.Outbox = outbox
	cfg.API.Enabled = true
	cfg.API.Host = "127.0.0.1"
	cfg.API.Port = freeAPIPort(t)
	cfg.API.EnableGraphQL = true
	cfg.API.EnableJSONRPC = false
	cfg.API.EnableWebSocket = false
	enableTestChainFeatures(cfg)
	for name, on := range features {
		cfg.Features[name] = config.FeatureConfig{Enabled: &on}
	}
	a, err := NewApp(cfg, zap.NewNop(), false, "")
	require.NoError(t, err)
	defer a.Shutdown()
	base := fmt.Sprintf("http://127.0.0.1:%d", cfg.API.Port)
	require.Eventually(t, func() bool {
		resp, err := http.Get(base + "/health")
		if err == nil {
			_ = resp.Body.Close()
		}
		return err == nil
	}, 10*time.Second, 10*time.Millisecond)

	tap := &recordingTap{}
	a.fetcher.SetBlockTap(tap)
	bus := a.eventBus.Subscribe("golden", allEventTypes(), nil, 1<<16)

	var ws *subscriptionRecorder
	if !outbox {
		// Without the outbox the subscriptions receive live events only:
		// subscribe before indexing.
		ws = dialSubscriptions(t, base, false)
		ws.sync(a.eventBus)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	require.NoError(t, a.fetcher.FetchRange(ctx, from, to))
	if sc.after != nil {
		sc.after(t, ctx, a, chain)
	}

	mode := "direct"
	if outbox {
		mode = "outbox"
		waitRelayed(t, a)
	}
	published := withoutSentinels(drain(t, bus))
	require.NotEmpty(t, published)
	requirePublishedHashesAreModelHashes(t, ctx, a, sc.name, published)

	lines := []string{"# " + mode}
	counts := map[string]int{}
	for _, ev := range published {
		switch ev.Type() {
		case events.EventTypeBlock:
			counts[subNewBlock]++
		case events.EventTypeTransaction:
			counts[subNewTransaction]++
			counts[subNewPending]++
		case events.EventTypeLog:
			counts[subLogs]++
		}
	}
	if outbox {
		entries, err := a.storage.(port.Outbox).ReadOutbox(ctx, 0, 0)
		require.NoError(t, err)
		require.Len(t, entries, len(published))
		for _, e := range entries {
			lines = append(lines, fmt.Sprintf("outbox %d %s %s", e.Seq, e.Type, normalizeEventJSON(e.Data)))
		}
		// Durable notifications serialize the events decoded from the
		// outbox (NotificationService.createPayload).
		for _, e := range entries {
			ev, err := events.UnmarshalEvent(events.EventType(e.Type), e.Data)
			require.NoError(t, err)
			data, err := json.Marshal(ev)
			require.NoError(t, err)
			lines = append(lines, fmt.Sprintf("durable %d %s %s", e.Seq, e.Type, normalizeEventJSON(data)))
		}
		ws = dialSubscriptions(t, base, true)
	} else {
		for _, ev := range published {
			encoded, err := events.MarshalEvent(ev)
			require.NoError(t, err)
			lines = append(lines, fmt.Sprintf("encoded %s %s", ev.Type(), normalizeEventJSON(encoded)))
		}
		for _, ev := range published {
			data, err := json.Marshal(ev)
			require.NoError(t, err)
			lines = append(lines, fmt.Sprintf("published %s %s", ev.Type(), normalizeEventJSON(data)))
		}
	}
	lines = append(lines, tap.recorded()...)
	ws.readUntil(counts)
	lines = append(lines, ws.lines()...)
	ws.close()
	return lines
}

// requirePublishedHashesAreModelHashes requires the hash of every published
// block and transaction event to be the one the chain reports: the stored
// block's, not one go-ethereum recomputes.
func requirePublishedHashesAreModelHashes(t *testing.T, ctx context.Context, a *App, name string, published []events.Event) {
	t.Helper()
	removed := map[common.Hash]bool{}
	reorgs := 0
	for _, ev := range published {
		if r, ok := ev.(*events.ReorgEvent); ok {
			reorgs++
			for _, b := range r.Removed {
				removed[b.Hash] = true
			}
		}
	}
	var blocks, txs int
	for _, ev := range published {
		switch e := ev.(type) {
		case *events.BlockEvent:
			if removed[e.Hash] {
				continue
			}
			b, err := a.storage.GetBlock(ctx, e.Number)
			require.NoError(t, err)
			require.Equal(t, b.Hash, e.Hash, "block event %d carries the chain's block hash", e.Number)
			blocks++
		case *events.TransactionEvent:
			if removed[e.BlockHash] {
				continue
			}
			b, err := a.storage.GetBlock(ctx, e.BlockNumber)
			require.NoError(t, err)
			require.Equal(t, b.Hash, e.BlockHash)
			require.Less(t, int(e.Index), len(b.Transactions))
			require.Equal(t, b.Transactions[e.Index].Hash, e.Hash, "transaction event %d/%d carries the chain's hash", e.BlockNumber, e.Index)
			txs++
		}
	}
	require.NotZero(t, blocks)
	require.NotZero(t, txs)
	if name == "evm" {
		require.Equal(t, 1, reorgs)
	}
	if name == "stablenet-fee-delegation" {
		blocks, _ := stableNetLiveVectors(t)
		var recorded struct {
			Hash         common.Hash `json:"hash"`
			Transactions []struct {
				Hash common.Hash `json:"hash"`
				Type string      `json:"type"`
			} `json:"transactions"`
		}
		require.NoError(t, json.Unmarshal(blocks[fmt.Sprint(feeDelegationBlock)], &recorded))
		var sawBlock, sawFeeDelegation bool
		for _, ev := range published {
			switch e := ev.(type) {
			case *events.BlockEvent:
				require.Equal(t, recorded.Hash, e.Hash)
				// The go-ethereum header the block event carries hashes
				// differently: identity must come from the event's Hash.
				if e.Block != nil {
					require.NotEqual(t, recorded.Hash, e.Block.Hash())
				}
				sawBlock = true
			case *events.TransactionEvent:
				for _, tx := range recorded.Transactions {
					if tx.Type == "0x16" && tx.Hash == e.Hash {
						sawFeeDelegation = true
					}
				}
			}
		}
		require.True(t, sawBlock)
		require.True(t, sawFeeDelegation, "the fee delegation transaction is published under its own hash")
	}
}

// The subscriptions the event goldens record, by id.
const (
	subNewBlock       = "newBlock"
	subNewTransaction = "newTransaction"
	subNewPending     = "newPendingTransactions"
	subLogs           = "logs"
)

var subscriptionQueries = map[string]string{
	subNewBlock:       `subscription { newBlock { number hash } }`,
	subNewTransaction: `subscription { newTransaction { hash } }`,
	subNewPending:     `subscription { newPendingTransactions { hash } }`,
	subLogs:           `subscription { logs(filter: {}) { blockNumber logIndex } }`,
}

// sentinelHash marks the events dialSubscriptions publishes to learn that
// the subscriptions are active; their payloads are not recorded.
var sentinelHash = common.HexToHash("0x5e5e5e5e5e5e5e5e5e5e5e5e5e5e5e5e5e5e5e5e5e5e5e5e5e5e5e5e5e5e5e5e")

// withoutSentinels drops the events dialSubscriptions published.
func withoutSentinels(evs []events.Event) []events.Event {
	out := evs[:0]
	for _, ev := range evs {
		switch e := ev.(type) {
		case *events.BlockEvent:
			if e.Hash == sentinelHash {
				continue
			}
		case *events.TransactionEvent:
			if e.Hash == sentinelHash {
				continue
			}
		case *events.LogEvent:
			if e.Log != nil && e.Log.TxHash == sentinelHash {
				continue
			}
		}
		out = append(out, ev)
	}
	return out
}

// subscriptionRecorder is a GraphQL WebSocket client recording the payload
// of every "next" message per subscription.
type subscriptionRecorder struct {
	t    *testing.T
	conn *websocket.Conn
	msgs chan wsMessage // read by one goroutine until the connection closes
	got  map[string][]string
}

type wsMessage struct {
	ID      string          `json:"id"`
	Type    string          `json:"type"`
	Payload json.RawMessage `json:"payload"`
}

// dialSubscriptions subscribes to every subscription of
// subscriptionQueries; fromStart replays the outbox from its first event.
func dialSubscriptions(t *testing.T, base string, fromStart bool) *subscriptionRecorder {
	t.Helper()
	header := http.Header{}
	header.Add("Sec-WebSocket-Protocol", "graphql-transport-ws")
	conn, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(base, "http")+"/graphql/ws", header)
	require.NoError(t, err)
	require.NoError(t, conn.WriteJSON(map[string]any{"type": "connection_init"}))
	var ack map[string]any
	require.NoError(t, conn.ReadJSON(&ack))
	require.Equal(t, "connection_ack", ack["type"])
	ids := make([]string, 0, len(subscriptionQueries))
	for id := range subscriptionQueries {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		payload := map[string]any{"query": subscriptionQueries[id]}
		if fromStart {
			payload["variables"] = map[string]any{"fromSequence": 1}
		}
		require.NoError(t, conn.WriteJSON(map[string]any{"id": id, "type": "subscribe", "payload": payload}))
	}
	r := &subscriptionRecorder{t: t, conn: conn, msgs: make(chan wsMessage, 1<<12), got: map[string][]string{}}
	go func() {
		defer close(r.msgs)
		for {
			var m wsMessage
			if err := conn.ReadJSON(&m); err != nil {
				return
			}
			r.msgs <- m
		}
	}()
	return r
}

// close closes the connection, which ends the reading goroutine.
func (r *subscriptionRecorder) close() {
	_ = r.conn.Close()
	for range r.msgs {
	}
}

// sync publishes marked events until every subscription received one, so
// that events published afterwards reach all of them.
func (r *subscriptionRecorder) sync(bus *events.EventBus) {
	r.t.Helper()
	synced := map[string]bool{}
	deadline := time.Now().Add(30 * time.Second)
	for len(synced) < len(subscriptionQueries) {
		require.True(r.t, time.Now().Before(deadline), "subscriptions did not become active: %v", synced)
		bus.Publish(&events.BlockEvent{Hash: sentinelHash})
		bus.Publish(&events.TransactionEvent{Hash: sentinelHash, Value: "0"})
		bus.Publish(&events.LogEvent{Log: &types.Log{TxHash: sentinelHash}})
		for {
			id, payload, ok := r.next(200 * time.Millisecond)
			if !ok {
				break
			}
			require.Contains(r.t, payload, sentinelHash.Hex())
			synced[id] = true
		}
	}
}

// next returns the next "next" message; ok is false when none arrived
// within wait.
func (r *subscriptionRecorder) next(wait time.Duration) (id, payload string, ok bool) {
	r.t.Helper()
	select {
	case m, open := <-r.msgs:
		require.True(r.t, open, "the subscription connection closed")
		require.Equal(r.t, "next", m.Type, "%s", m.Payload)
		return m.ID, string(m.Payload), true
	case <-time.After(wait):
		return "", "", false
	}
}

// readUntil reads until every subscription received want[id] payloads
// that are not sentinels.
func (r *subscriptionRecorder) readUntil(want map[string]int) {
	r.t.Helper()
	done := func() bool {
		for id := range subscriptionQueries {
			if len(r.got[id]) < want[id] {
				return false
			}
		}
		return true
	}
	for !done() {
		id, payload, ok := r.next(30 * time.Second)
		require.True(r.t, ok, "subscriptions received %v of %v", r.counts(), want)
		if strings.Contains(payload, sentinelHash.Hex()) {
			continue
		}
		r.got[id] = append(r.got[id], payload)
	}
}

func (r *subscriptionRecorder) counts() map[string]int {
	out := map[string]int{}
	for id, g := range r.got {
		out[id] = len(g)
	}
	return out
}

// lines returns the recorded payloads, grouped by subscription in id order.
func (r *subscriptionRecorder) lines() []string {
	ids := make([]string, 0, len(r.got))
	for id := range r.got {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	var out []string
	for _, id := range ids {
		for _, p := range r.got[id] {
			out = append(out, fmt.Sprintf("graphql %s %s", id, normalizeEventJSON([]byte(p))))
		}
	}
	return out
}
