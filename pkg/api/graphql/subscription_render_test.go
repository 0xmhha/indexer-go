package graphql

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/gorilla/websocket"
	"github.com/graphql-go/graphql"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/goleak"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"

	"github.com/0xmhha/indexer-go/pkg/core/model"
	"github.com/0xmhha/indexer-go/pkg/core/port"
	"github.com/0xmhha/indexer-go/pkg/events"
)

// renderStore is a store whose reads of an event's data are observed and can
// be slowed, failed or replaced.
type renderStore struct {
	*blockStore
	blockRead func(ctx context.Context) error // before GetBlockByHash answers
	receipts  func(ctx context.Context) error // before GetReceipts answers
	txBlock   common.Hash                     // the block of the stored transaction
	snapshots atomic.Int64
	unbound   atomic.Int64 // reads outside a snapshot
}

type snapshotKey struct{}

func (s *renderStore) ReadSnapshot(ctx context.Context, read func(context.Context) error) error {
	s.snapshots.Add(1)
	return read(context.WithValue(ctx, snapshotKey{}, true))
}

func (s *renderStore) observe(ctx context.Context) {
	if ctx.Value(snapshotKey{}) == nil {
		s.unbound.Add(1)
	}
}

func (s *renderStore) GetBlockByHash(ctx context.Context, hash common.Hash) (*model.Block, error) {
	s.observe(ctx)
	if s.blockRead != nil {
		if err := s.blockRead(ctx); err != nil {
			s.reads.Add(1)
			return nil, err
		}
	}
	return s.blockStore.GetBlockByHash(ctx, hash)
}

func (s *renderStore) GetReceipts(ctx context.Context, hashes []common.Hash) ([]*model.Receipt, error) {
	s.observe(ctx)
	if s.receipts != nil {
		if err := s.receipts(ctx); err != nil {
			return nil, err
		}
	}
	return make([]*model.Receipt, len(hashes)), nil
}

func (s *renderStore) GetTransaction(ctx context.Context, hash common.Hash) (*model.Transaction, *port.TxLocation, error) {
	s.observe(ctx)
	return &model.Transaction{Hash: hash, From: common.Address{1}, Nonce: 77},
		&port.TxLocation{BlockHeight: 9, BlockHash: s.txBlock}, nil
}

func newRenderServer(t testing.TB, store *renderStore, direct bool, logger *zap.Logger, limits Limits) formatServer {
	t.Helper()
	if store.blockStore == nil {
		store.blockStore = &blockStore{mockStorage: &mockStorage{}, block: storedBlock}
	}
	handler, err := NewHandler(store, zap.NewNop())
	require.NoError(t, err)
	handler.limits = limits
	bus := events.NewEventBus(1<<16, 1<<12)
	go bus.Run()
	t.Cleanup(bus.Stop)
	sub := NewSubscriptionServer(nil, logger, true)
	sub.SetHandler(handler)
	sub.SetDirect(direct)
	sub.SetEventBus(bus)
	t.Cleanup(sub.Close)
	srv := newHTTPServer(t, sub)
	return formatServer{bus: bus, sub: sub, store: store.blockStore, url: srv}
}

var formatDeliveries = map[string]bool{"engine": false, "direct": true}

// gate is a read that waits until released; its first arrival is reported.
type gate struct {
	arrived, release chan struct{}
	once             sync.Once
}

func newGate() *gate { return &gate{arrived: make(chan struct{}), release: make(chan struct{})} }

func (g *gate) read(ctx context.Context) error {
	g.once.Do(func() { close(g.arrived) })
	select {
	case <-g.release:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func subscribeSync(t *testing.T, conn *websocket.Conn, id, query string, variables map[string]any) {
	t.Helper()
	subscribeOnBatch(t, conn, id, query, variables)
	handled(t, conn)
}

type nextPayload struct {
	Data   json.RawMessage `json:"data"`
	Errors []struct {
		Message    string         `json:"message"`
		Extensions map[string]any `json:"extensions"`
		Locations  []struct {
			Line   int `json:"line"`
			Column int `json:"column"`
		} `json:"locations"`
	} `json:"errors"`
}

func readExecution(t *testing.T, conn *websocket.Conn) nextPayload {
	t.Helper()
	var m wsMsg
	require.NoError(t, conn.ReadJSON(&m))
	require.Equal(t, "next", m.Type, "%s", m.Payload)
	var p nextPayload
	require.NoError(t, json.Unmarshal(m.Payload, &p))
	return p
}

const numberSubscription = `subscription { newBlock { number } }`

// TestNoRenderAfterTheEnd: once the client closes, completes, or the server
// closes, nothing more is read or executed for the queued events.
func TestNoRenderAfterTheEnd(t *testing.T) {
	ends := map[string]func(*testing.T, formatServer, *websocket.Conn){
		"client close": func(_ *testing.T, _ formatServer, c *websocket.Conn) { _ = c.Close() },
		"complete": func(t *testing.T, _ formatServer, c *websocket.Conn) {
			require.NoError(t, c.WriteJSON(map[string]any{"id": "s", "type": "complete"}))
		},
		"server close": func(_ *testing.T, s formatServer, _ *websocket.Conn) { s.sub.Close() },
	}
	for delivery, direct := range formatDeliveries {
		for name, end := range ends {
			t.Run(delivery+", "+name, func(t *testing.T) {
				// Registered first, so it runs after the server is closed.
				running := goleak.IgnoreCurrent()
				t.Cleanup(func() { goleak.VerifyNone(t, running) })
				var reads atomic.Int64
				store := &renderStore{blockRead: func(ctx context.Context) error {
					reads.Add(1)
					select {
					case <-time.After(10 * time.Millisecond):
					case <-ctx.Done():
					}
					return nil
				}}
				s := newRenderServer(t, store, direct, zap.NewNop(), Limits{})
				conn := dialFormat(t, s.url)
				subscribeSync(t, conn, "s", numberSubscription, nil)
				for i := range 100 {
					require.True(t, s.bus.Publish(storedBlockEvent(uint64(i+1))))
				}
				readExecution(t, conn)
				end(t, s, conn)
				// What was running ends; then no further read starts.
				time.Sleep(100 * time.Millisecond)
				after := reads.Load()
				time.Sleep(100 * time.Millisecond)
				assert.Equal(t, after, reads.Load())
				assert.Less(t, after, int64(60))
				_ = conn.Close()
			})
		}
	}
}

// TestSharedRenderOutlivesItsStarter: the connection that started a shared
// execution leaving does not fail it for the others.
func TestSharedRenderOutlivesItsStarter(t *testing.T) {
	for delivery, direct := range map[string]bool{"engine": false} {
		t.Run(delivery, func(t *testing.T) {
			g := newGate()
			s := newRenderServer(t, &renderStore{blockRead: g.read}, direct, zap.NewNop(), Limits{})
			first, second := dialFormat(t, s.url), dialFormat(t, s.url)
			subscribeSync(t, first, "s", numberSubscription, nil)
			subscribeSync(t, second, "s", numberSubscription, nil)
			require.True(t, s.bus.Publish(storedBlockEvent(1)))
			<-g.arrived
			require.NoError(t, first.Close())
			time.Sleep(50 * time.Millisecond)
			close(g.release)
			p := readExecution(t, second)
			assert.Empty(t, p.Errors)
			assert.JSONEq(t, `{"newBlock":{"number":"9"}}`, string(p.Data))
		})
	}
}

// TestControlMessagesDuringRenders: pong, complete and refusals wait for no
// more than the execution under way, and finished messages are not held.
func TestControlMessagesDuringRenders(t *testing.T) {
	var reads atomic.Int64
	gates := []*gate{newGate(), newGate()}
	store := &renderStore{blockRead: func(ctx context.Context) error {
		if n := reads.Add(1); n >= 2 {
			return gates[min(int(n)-2, 1)].read(ctx)
		}
		return nil
	}}
	s := newRenderServer(t, store, false, zap.NewNop(), Limits{})
	conn := dialFormat(t, s.url)
	subscribeSync(t, conn, "s", numberSubscription, nil)
	for i := range 3 {
		require.True(t, s.bus.Publish(storedBlockEvent(uint64(i+1))))
	}
	require.NoError(t, conn.SetReadDeadline(time.Now().Add(5*time.Second)))
	readExecution(t, conn) // the first does not wait for the second
	<-gates[0].arrived
	require.NoError(t, conn.WriteJSON(map[string]any{"type": "ping"}))
	require.NoError(t, conn.WriteJSON(map[string]any{"id": "bad", "type": "subscribe", "payload": map[string]any{"query": "{"}}))
	time.Sleep(50 * time.Millisecond)
	close(gates[0].release)
	readExecution(t, conn)
	require.JSONEq(t, `{"type":"pong"}`, string(readRaw(t, conn)))
	assert.Contains(t, string(readRaw(t, conn)), `"type":"error"`)
	close(gates[1].release)
	readExecution(t, conn)
}

func TestFormatSubscriptionLimit(t *testing.T) {
	s := newRenderServer(t, &renderStore{}, false, zap.NewNop(), Limits{})
	conn := dialFormat(t, s.url)
	for i := range maxFormatSubscriptions {
		subscribeOnBatch(t, conn, fmt.Sprint(i), numberSubscription, nil)
	}
	handled(t, conn)
	subscribeOnBatch(t, conn, "more", numberSubscription, nil)
	got := string(readRaw(t, conn))
	assert.Contains(t, got, `"TOO_MANY_SUBSCRIPTIONS"`)
	assert.Contains(t, got, `"limit":32`)
	require.NoError(t, conn.WriteJSON(map[string]any{"id": "0", "type": "complete"}))
	subscribeSync(t, conn, "more", numberSubscription, nil) // answered with no error
	plain, _ := dialBatch(t, s.url, nil)
	for i := range maxFormatSubscriptions + 1 {
		subscribeOnBatch(t, plain, fmt.Sprint(i), numberSubscription, nil)
	}
	handled(t, plain)
}

// TestRenderPanic: a panic while reading or encoding ends that subscription
// with the fixed internal error and is logged once with its stack.
func TestRenderPanic(t *testing.T) {
	for delivery, direct := range formatDeliveries {
		t.Run(delivery, func(t *testing.T) {
			core, logs := observer.New(zap.ErrorLevel)
			handlerStore := &renderStore{blockRead: func(context.Context) error { panic("boom") }}
			s := newRenderServer(t, handlerStore, direct, zap.NewNop(), Limits{})
			s.sub.handler.logger = zap.New(core)
			conns := []*websocket.Conn{dialFormat(t, s.url), dialFormat(t, s.url)}
			for _, conn := range conns {
				subscribeSync(t, conn, "s", numberSubscription, nil)
			}
			require.True(t, s.bus.Publish(storedBlockEvent(1)))
			for _, conn := range conns {
				require.JSONEq(t, `{"id":"s","type":"error","payload":[{"message":"internal error"}]}`, string(readRaw(t, conn)))
				handled(t, conn)
				subscribeSync(t, conn, "s", `subscription { reorg { id } }`, nil) // the id is free
			}
			if !direct {
				require.Equal(t, 1, logs.Len(), "%v", logs.All())
				assert.Contains(t, logs.All()[0].ContextMap(), "stack")
			}
		})
	}
}

// TestSourceFailureIsRetried: a failed read answers that event with an error
// of the store, not with "not carried", and is not kept for later documents.
func TestSourceFailureIsRetried(t *testing.T) {
	var reads atomic.Int64
	store := &renderStore{blockRead: func(context.Context) error {
		if reads.Add(1) == 1 {
			return &port.StoreError{Cause: errors.New("disk of host x")}
		}
		return nil
	}}
	s := newRenderServer(t, store, false, zap.NewNop(), Limits{})
	conn := dialFormat(t, s.url)
	subscribeSync(t, conn, "s", numberSubscription, nil)
	require.True(t, s.bus.Publish(storedBlockEvent(0)))
	p := readExecution(t, conn)
	require.Len(t, p.Errors, 1)
	assert.Equal(t, "internal error", p.Errors[0].Message)
	assert.JSONEq(t, `null`, string(p.Data))
	require.True(t, s.bus.Publish(storedBlockEvent(0)))
	assert.JSONEq(t, `{"newBlock":{"number":"9"}}`, string(readExecution(t, conn).Data))
}

// TestRenderTimeLimit: reading or executing over the limit answers
// QUERY_TIMEOUT without data.
func TestRenderTimeLimit(t *testing.T) {
	slow := func(ctx context.Context) error {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(3 * time.Second):
			return nil
		}
	}
	// Ignores the context, so the execution ends with a whole result.
	late := func(context.Context) error { time.Sleep(200 * time.Millisecond); return nil }
	for name, store := range map[string]*renderStore{
		"reading":   {blockRead: slow},
		"executing": {receipts: late, txBlock: common.Hash{9}},
	} {
		t.Run(name, func(t *testing.T) {
			s := newRenderServer(t, store, false, zap.NewNop(), Limits{MaxExecutionTime: 50 * time.Millisecond})
			conn := dialFormat(t, s.url)
			query := numberSubscription
			var ev events.Event = storedBlockEvent(1)
			if name == "executing" {
				query = `subscription { newTransaction { hash receipt { status } } }`
				ev = &events.TransactionEvent{Hash: common.Hash{1}, BlockHash: common.Hash{9}, BlockNumber: 9, Value: "1"}
			}
			subscribeSync(t, conn, "s", query, nil)
			require.True(t, s.bus.Publish(ev))
			p := readExecution(t, conn)
			require.Len(t, p.Errors, 1)
			assert.Equal(t, "QUERY_TIMEOUT", p.Errors[0].Extensions["code"])
			assert.Contains(t, []string{"null", ""}, string(p.Data))
		})
	}
}

// TestRenderReadsInSnapshots: every read of an execution goes through the
// store's query snapshot.
func TestRenderReadsInSnapshots(t *testing.T) {
	store := &renderStore{txBlock: common.Hash{9}}
	s := newRenderServer(t, store, false, zap.NewNop(), Limits{})
	conn := dialFormat(t, s.url)
	subscribeSync(t, conn, "s", `subscription { newTransaction { nonce receipt { status } } }`, nil)
	require.True(t, s.bus.Publish(&events.TransactionEvent{Hash: common.Hash{1}, BlockHash: common.Hash{9}, BlockNumber: 9, Value: "1"}))
	assert.JSONEq(t, `{"newTransaction":{"nonce":"77","receipt":null}}`, string(readExecution(t, conn).Data))
	assert.Zero(t, store.unbound.Load())
	assert.EqualValues(t, 2, store.snapshots.Load(), "one to load, one to execute")
}

// TestStoredTransactionOfAnotherBlock: after a reorganization the stored
// transaction is not the event's.
func TestStoredTransactionOfAnotherBlock(t *testing.T) {
	s := newRenderServer(t, &renderStore{txBlock: common.Hash{8}}, false, zap.NewNop(), Limits{})
	conn := dialFormat(t, s.url)
	subscribeSync(t, conn, "s", `subscription { newTransaction { blockHash from } }`, nil)
	require.True(t, s.bus.Publish(&events.TransactionEvent{Hash: common.Hash{1}, BlockHash: common.Hash{9},
		BlockNumber: 9, From: common.Address{2}, Value: "1"}))
	assert.JSONEq(t, fmt.Sprintf(`{"newTransaction":{"blockHash":%q,"from":%q}}`, common.Hash{9}.Hex(), common.Address{2}.Hex()),
		string(readExecution(t, conn).Data))
}

// TestExecutionErrorsArePublic: a store failure during execution reads as
// the fixed text.
func TestExecutionErrorsArePublic(t *testing.T) {
	store := &renderStore{txBlock: common.Hash{9}}
	registerFailingField()
	s := newRenderServer(t, store, false, zap.NewNop(), Limits{})
	conn := dialFormat(t, s.url)
	subscribeSync(t, conn, "s", `subscription { newTransaction { hash zzFailing } }`, nil)
	require.True(t, s.bus.Publish(&events.TransactionEvent{Hash: common.Hash{1}, BlockHash: common.Hash{9}, BlockNumber: 9, Value: "1"}))
	p := readExecution(t, conn)
	require.NotEmpty(t, p.Errors)
	assert.Equal(t, "internal error", p.Errors[0].Message)
}

var registerFailingField = sync.OnceFunc(func() {
	RegisterExtension("zzFailingField", func(e *Extension) {
		e.AddTypeField("Transaction", "zzFailing", &graphql.Field{Type: graphql.String,
			Resolve: func(graphql.ResolveParams) (interface{}, error) {
				return nil, &port.StoreError{Cause: errors.New("disk of host x")}
			}})
	})
})

// TestDistinctRendersPerEvent: documents and variables that differ are
// executed apart; equal ones once.
func TestDistinctRendersPerEvent(t *testing.T) {
	s := newRenderServer(t, &renderStore{}, false, zap.NewNop(), Limits{})
	query := `subscription($h: Boolean!) { newBlock { number hash @include(if: $h) } }`
	var got []string
	conns := []*websocket.Conn{}
	for _, h := range []bool{true, false, true} {
		conn := dialFormat(t, s.url)
		subscribeSync(t, conn, "s", query, map[string]any{"h": h})
		conns = append(conns, conn)
	}
	require.True(t, s.bus.Publish(storedBlockEvent(1)))
	for _, conn := range conns {
		got = append(got, string(readExecution(t, conn).Data))
	}
	assert.Contains(t, got[0], "hash")
	assert.NotContains(t, got[1], "hash")
	assert.Equal(t, got[0], got[2])
}

// TestArgumentsOverVariables, and the upper bound of a logs filter.
func TestArgumentsOverVariables(t *testing.T) {
	s := newRenderServer(t, &renderStore{}, false, zap.NewNop(), Limits{})
	conn := dialFormat(t, s.url)
	subscribeSync(t, conn, "s", `subscription { logs(filter: {blockNumberTo: "5"}) { blockNumber } }`,
		map[string]any{"filter": map[string]any{"fromBlock": "7"}})
	for _, n := range []uint64{7, 5} {
		require.True(t, s.bus.Publish(events.NewLogEvent(logAt(n))))
	}
	assert.JSONEq(t, `{"logs":{"blockNumber":"5"}}`, string(readExecution(t, conn).Data))
}

// TestSlowRenderThenWrite: the time of the execution does not count against
// the time of the write.
func TestSlowRenderThenWrite(t *testing.T) {
	store := &renderStore{blockRead: func(context.Context) error { time.Sleep(300 * time.Millisecond); return nil }}
	s := newRenderServer(t, store, false, zap.NewNop(), Limits{})
	s.sub.frameWait = 100 * time.Millisecond
	conn := dialFormat(t, s.url)
	subscribeSync(t, conn, "s", numberSubscription, nil)
	require.True(t, s.bus.Publish(storedBlockEvent(1)))
	readExecution(t, conn)
}

func TestValidationErrorLocations(t *testing.T) {
	s := newRenderServer(t, &renderStore{}, false, zap.NewNop(), Limits{MaxComplexity: 2})
	conn := dialFormat(t, s.url)
	for query, want := range map[string]string{
		"subscription {\n  newBlock { nothing }\n}":                  `"locations":[{"line":2,"column":14}]`,
		`subscription { newBlock { number hash miner parentHash } }`: `QUERY_TOO_COMPLEX`,
	} {
		subscribeOnBatch(t, conn, "s", query, nil)
		assert.Contains(t, string(readRaw(t, conn)), want)
	}
}

func TestRegisteredSubscriptionPrecedence(t *testing.T) {
	registerPrecedenceSpecs()
	for query, want := range map[string]string{
		`subscription { newBlock zzSpec }`:                  "zzSpec",
		`subscription { zzSpec zzSpecLonger newBlock }`:     "zzSpecLonger",
		`subscription { zzSpecLonger reorg { id } zzSpec }`: "zzSpecLonger",
	} {
		assert.Equal(t, want, SubscriptionKind(query), query)
	}
}

var registerPrecedenceSpecs = sync.OnceFunc(func() {
	for _, name := range []string{"zzSpec", "zzSpecLonger"} {
		RegisterSubscription(name, SubscriptionSpec{EventType: events.EventTypeReorg,
			Payload: func(events.Event) (interface{}, bool) { return nil, false }})
	}
})

func newHTTPServer(t testing.TB, h http.Handler) string {
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return srv.URL
}

func logAt(n uint64) *types.Log { return &types.Log{BlockNumber: n} }
