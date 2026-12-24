package graphql

import (
	"context"
	"encoding/json"
	"math/big"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"

	"github.com/0xmhha/indexer-go/pkg/core/model"
	"github.com/0xmhha/indexer-go/pkg/core/port"
	"github.com/0xmhha/indexer-go/pkg/events"
)

func newTestSubscriptionHandler(t testing.TB) *Handler {
	t.Helper()
	handler, err := NewHandler(&mockStorage{}, zap.NewNop())
	require.NoError(t, err)
	return handler
}

// blockStore holds one block and counts its reads.
type blockStore struct {
	*mockStorage
	block *model.Block
	reads atomic.Int64
}

func (s *blockStore) GetBlockByHash(_ context.Context, hash common.Hash) (*model.Block, error) {
	s.reads.Add(1)
	if s.block != nil && hash == s.block.Hash {
		return s.block, nil
	}
	return nil, port.ErrNotFound
}

var storedBlock = &model.Block{Number: 9, Hash: common.Hash{9}, ParentHash: common.Hash{8}, Time: 1_699_999_999,
	Miner: common.Address{7}, GasLimit: 100, GasUsed: 50, Size: 600}

func storedBlockEvent(seq uint64) *events.BlockEvent {
	ev := &events.BlockEvent{Number: 9, Hash: common.Hash{9}, TxCount: 0, CreatedAt: time.Unix(1_700_000_000, 0),
		Block: types.NewBlockWithHeader(&types.Header{Number: big.NewInt(9), Time: 1_699_999_999, GasLimit: 100})}
	ev.SetSequence(seq)
	return ev
}

type formatServer struct {
	bus   *events.EventBus
	sub   *SubscriptionServer
	store *blockStore
	url   string
}

func newFormatServer(t testing.TB, direct bool, logger *zap.Logger) formatServer {
	t.Helper()
	store := &blockStore{mockStorage: &mockStorage{}, block: storedBlock}
	handler, err := NewHandler(store, zap.NewNop())
	require.NoError(t, err)
	bus := events.NewEventBus(1<<16, 1<<12)
	go bus.Run()
	t.Cleanup(bus.Stop)
	sub := NewSubscriptionServer(nil, logger, true)
	sub.SetHandler(handler)
	sub.SetDirect(direct)
	sub.SetEventBus(bus)
	t.Cleanup(sub.Close)
	srv := httptest.NewServer(sub)
	t.Cleanup(srv.Close)
	return formatServer{bus: bus, sub: sub, store: store, url: srv.URL}
}

var formatInit = map[string]any{"payloadFormat": "graphql"}

func dialFormat(t *testing.T, url string) *websocket.Conn {
	t.Helper()
	conn, ack := dialBatch(t, url, formatInit)
	require.JSONEq(t, `{"type":"connection_ack","payload":{"payloadFormat":"graphql"}}`, string(ack))
	return conn
}

// handled waits until the server handled the messages sent before.
func handled(t *testing.T, conn *websocket.Conn) {
	t.Helper()
	require.NoError(t, conn.WriteJSON(map[string]any{"type": "ping"}))
	require.JSONEq(t, `{"type":"pong"}`, string(readRaw(t, conn)))
}

func TestPayloadFormatNegotiation(t *testing.T) {
	refused := `payloadFormat must be "graphql"`
	for _, tt := range []struct {
		name    string
		direct  bool
		payload string
		ack     string // "" when the connection is closed
		reason  string
	}{
		{name: "none", payload: `{}`, ack: `{"type":"connection_ack"}`},
		{name: "graphql", payload: `{"payloadFormat":"graphql"}`, ack: `{"type":"connection_ack","payload":{"payloadFormat":"graphql"}}`},
		{name: "with batching", payload: `{"payloadFormat":"graphql","batchIntervalMs":5}`,
			ack: `{"type":"connection_ack","payload":{"batchIntervalMs":5,"maxBatchSize":200,"payloadFormat":"graphql"}}`},
		{name: "direct delivery", direct: true, payload: `{"payloadFormat":"graphql","batchIntervalMs":5}`,
			ack: `{"type":"connection_ack","payload":{"payloadFormat":"graphql"}}`},
		{name: "another value", payload: `{"payloadFormat":"json"}`, reason: refused},
		{name: "a number", payload: `{"payloadFormat":1}`, reason: refused},
		{name: "null", payload: `{"payloadFormat":null}`, reason: refused},
		{name: "empty", payload: `{"payloadFormat":""}`, reason: refused},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s := newFormatServer(t, tt.direct, zap.NewNop())
			conn := dialWS(t, s.url)
			require.NoError(t, conn.WriteJSON(map[string]any{"type": "connection_init", "payload": json.RawMessage(tt.payload)}))
			if tt.ack != "" {
				require.JSONEq(t, tt.ack, string(readRaw(t, conn)))
				return
			}
			requireClosed(t, conn, closeInvalidMessage, tt.reason)
		})
	}
	t.Run("a server without a schema", func(t *testing.T) {
		_, _, srv := newEngineServer(t, 16)
		conn := dialWS(t, srv.URL)
		require.NoError(t, conn.WriteJSON(map[string]any{"type": "connection_init", "payload": formatInit}))
		requireClosed(t, conn, closeInvalidMessage, errPayloadFormatUnavailable.Error())
	})
}

func requireClosed(t *testing.T, conn *websocket.Conn, code int, reason string) {
	t.Helper()
	_, _, err := conn.ReadMessage()
	var closed *websocket.CloseError
	require.ErrorAs(t, err, &closed)
	assert.Equal(t, code, closed.Code)
	assert.Equal(t, reason, closed.Text)
}

// TestSubscriptionDocumentErrors: a refused document answers its id with the
// protocol's error message and leaves the connection open.
func TestSubscriptionDocumentErrors(t *testing.T) {
	const one = "a subscription must select exactly one root field"
	for _, tt := range []struct {
		name, query, operation string
		variables              map[string]any
		want                   string // part of the first error's message
	}{
		{name: "not GraphQL", query: `subscription { newBlock`, want: "Syntax Error"},
		{name: "a type that is missing", query: `subscription($a:!) { newBlock { number } }`, want: "could not be validated"},
		{name: "unknown field", query: `subscription { nothing }`, want: `Cannot query field "nothing"`},
		{name: "unknown nested field", query: `subscription { newBlock { nothing } }`, want: `Cannot query field "nothing"`},
		{name: "no operation keyword", query: `{ newBlock { number } }`, want: "Cannot query field"},
		{name: "a query", query: `query { latestHeight }`, want: "must be a subscription"},
		{name: "two root fields", query: `subscription { newBlock { number } reorg { id } }`, want: one},
		{name: "two aliases", query: `subscription { a: newBlock { number } b: newBlock { hash } }`, want: one},
		{name: "typename", query: `subscription { __typename }`, want: one},
		{name: "cyclic fragments", query: `subscription { ...A } fragment A on Subscription { ...A newBlock { number } }`, want: "Cannot spread fragment"},
		{name: "two operations", query: `subscription A { newBlock { number } } subscription B { reorg { id } }`, want: "operationName"},
		{name: "unknown operation name", query: `subscription A { newBlock { number } }`, operation: "B", want: "operationName"},
		{name: "missing filter", query: `subscription { logs { address } }`, want: `argument "filter"`},
		{name: "missing variable", query: `subscription($f: LogFilter!) { logs(filter: $f) { address } }`, want: `"$f"`},
		{name: "wrong variable", query: `subscription($f: LogFilter!) { logs(filter: $f) { address } }`,
			variables: map[string]any{"f": map[string]any{"addresses": []any{}}}, want: `"$f"`},
		{name: "invalid address", query: `subscription { newTransaction(filter: {from: "x"}) { hash } }`, want: "invalid address"},
		{name: "invalid sequence", query: `subscription { newBlock(fromSequence: "x") { number } }`, want: "invalid fromSequence"},
		{name: "too deep a request", query: `subscription { newBlock { transactions { receipt { logs { decoded { params { name } } } } } } }`,
			want: "depth"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s := newFormatServer(t, false, zap.NewNop())
			s.sub.handler.limits = Limits{MaxDepth: 5}
			conn := dialFormat(t, s.url)
			require.NoError(t, conn.WriteJSON(map[string]any{"id": "x", "type": "subscribe",
				"payload": map[string]any{"query": tt.query, "operationName": tt.operation, "variables": tt.variables}}))
			var m wsMsg
			require.NoError(t, conn.ReadJSON(&m))
			require.Equal(t, "error", m.Type)
			require.Equal(t, "x", m.ID)
			var errs []struct {
				Message string `json:"message"`
			}
			require.NoError(t, json.Unmarshal(m.Payload, &errs), "%s", m.Payload)
			require.NotEmpty(t, errs)
			assert.Contains(t, errs[0].Message, tt.want)
			handled(t, conn) // still open
		})
	}
}

// TestSubscriptionProjection: the data is what the document selects, in the
// schema's scalar forms.
func TestSubscriptionProjection(t *testing.T) {
	hash9, miner := common.Hash{9}.Hex(), common.Address{7}.Hex()
	unstored := &events.BlockEvent{Number: 10, Hash: common.Hash{10}, TxCount: 1}
	config := events.NewChainConfigEvent(9, common.Hash{9}, "gasLimit", "1", "2")
	validator := events.NewValidatorSetEvent(9, common.Hash{9}, "added", common.Address{7}, "", 4)
	reorg := &events.ReorgEvent{Seq: 2, ForkNumber: 7, OldHead: 9, CreatedAt: time.Unix(5, 0),
		Removed: []events.BlockRef{{Number: 9, Hash: common.Hash{9}}}}
	for _, tt := range []struct {
		name, query string
		variables   map[string]any
		event       events.Event
		want        string // of the next message's payload
	}{
		{name: "selected fields only, aliases, __typename, fragments",
			query: `subscription { b: newBlock { __typename n: number ...F ... on Block { miner } } } fragment F on Block { hash txCount }`,
			event: storedBlockEvent(0),
			want:  `{"data":{"b":{"__typename":"Block","n":"9","hash":"` + hash9 + `","txCount":0,"miner":"` + miner + `"}}}`},
		{name: "include and skip",
			query:     `subscription($all: Boolean!) { newBlock { number hash @include(if: $all) timestamp @skip(if: $all) } }`,
			variables: map[string]any{"all": true}, event: storedBlockEvent(0),
			want: `{"data":{"newBlock":{"number":"9","hash":"` + hash9 + `"}}}`},
		{name: "the block's time and nested lists",
			query: `subscription { newBlock { timestamp size transactions { hash } baseFeePerGas } }`, event: storedBlockEvent(3),
			want: `{"data":{"newBlock":{"timestamp":"1699999999","size":"600","transactions":[],"baseFeePerGas":null}},"extensions":{"sequence":3}}`},
		{name: "a block the store lacks: what the event carries",
			query: `subscription { newBlock { number transactionCount totalDifficulty } }`, event: unstored,
			want: `{"data":{"newBlock":{"number":"10","transactionCount":1,"totalDifficulty":null}}}`},
		{name: "chain config", query: `subscription { chainConfig { blockNumber parameter newValue } }`, event: config,
			want: `{"data":{"chainConfig":{"blockNumber":"9","parameter":"gasLimit","newValue":"2"}}}`},
		{name: "validator set", query: `subscription { validatorSet { blockNumber validatorSetSize validatorInfo } }`, event: validator,
			want: `{"data":{"validatorSet":{"blockNumber":"9","validatorSetSize":4,"validatorInfo":null}}}`},
		{name: "reorg", query: `subscription { reorg { id depth removedBlocks { number } } }`, event: reorg,
			want: `{"data":{"reorg":{"id":"2","depth":1,"removedBlocks":[{"number":"9"}]}}}`},
	} {
		for _, direct := range []bool{false, true} {
			t.Run(tt.name+map[bool]string{true: ", direct"}[direct], func(t *testing.T) {
				s := newFormatServer(t, direct, zap.NewNop())
				conn := dialFormat(t, s.url)
				subscribeOnBatch(t, conn, "s", tt.query, tt.variables)
				handled(t, conn)
				require.True(t, s.bus.Publish(tt.event))
				require.JSONEq(t, `{"id":"s","type":"next","payload":`+tt.want+`}`, string(readRaw(t, conn)))
			})
		}
	}
}

// TestAbsentFieldsAnswerErrors: a field the event does not carry is an error,
// never a made up value.
func TestAbsentFieldsAnswerErrors(t *testing.T) {
	to := common.Address{2}
	tx := &events.TransactionEvent{Hash: common.Hash{1}, BlockNumber: 9, BlockHash: common.Hash{9}, From: common.Address{1}, To: &to, Value: "5"}
	block := &events.BlockEvent{Number: 10, Hash: common.Hash{10}}
	for _, tt := range []struct {
		name, query string
		event       events.Event
		data, error string
	}{
		{"non-null", `subscription { newBlock { number size } }`, block, `null`, "Cannot return null for non-nullable field Block.size."},
		{"nullable list", `subscription { newBlock { number transactions { hash } } }`, block,
			`{"newBlock":{"number":"10","transactions":null}}`, "the event does not carry transactions; query it"},
		{"nullable of a transaction", `subscription { newTransaction { value gasPrice } }`, tx,
			`{"newTransaction":{"value":"5","gasPrice":null}}`, "the event does not carry gasPrice; query it"},
		{"nullable without a header", `subscription { newBlock { number baseFeePerGas } }`, block,
			`{"newBlock":{"number":"10","baseFeePerGas":null}}`, "the event does not carry baseFeePerGas; query it"},
		{"non-null of a transaction", `subscription { newTransaction { value gas } }`, tx, `null`,
			"the event does not carry gas; query it"},
		{"a field of some chains only", `subscription { newTransaction { value feePayer } }`, tx,
			`{"newTransaction":{"value":"5","feePayer":null}}`, "the event does not carry feePayer; query it"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s := newFormatServer(t, false, zap.NewNop())
			conn := dialFormat(t, s.url)
			subscribeOnBatch(t, conn, "s", tt.query, nil)
			handled(t, conn)
			require.True(t, s.bus.Publish(tt.event))
			var m wsMsg
			require.NoError(t, conn.ReadJSON(&m))
			require.Equal(t, "next", m.Type)
			var payload struct {
				Data   json.RawMessage `json:"data"`
				Errors []struct {
					Message string `json:"message"`
				} `json:"errors"`
			}
			require.NoError(t, json.Unmarshal(m.Payload, &payload))
			assert.JSONEq(t, tt.data, string(payload.Data))
			require.Len(t, payload.Errors, 1, "%s", m.Payload)
			assert.Equal(t, tt.error, payload.Errors[0].Message)
		})
	}
}

// TestSubscriptionArguments: filters come from arguments, literal or
// variable, and from the variables of the same names as before. A plain
// connection reads variables only.
func TestSubscriptionArguments(t *testing.T) {
	wanted, other := common.Address{1}, common.Address{2}
	for _, tt := range []struct {
		name, query string
		variables   map[string]any
		plain       bool
		filtered    bool
	}{
		{name: "literal", query: `subscription { newTransaction(filter: {from: "` + wanted.Hex() + `"}) { from } }`, filtered: true},
		{name: "variable of another name",
			query:     `subscription($f: TransactionSubscriptionFilter) { newTransaction(filter: $f) { from } }`,
			variables: map[string]any{"f": map[string]any{"from": []any{wanted.Hex()}}}, filtered: true},
		{name: "variable alone", query: `subscription { newTransaction { from } }`,
			variables: map[string]any{"filter": map[string]any{"from": wanted.Hex()}}, filtered: true},
		{name: "plain connection, variable", plain: true, query: `subscription { newTransaction { from } }`,
			variables: map[string]any{"filter": map[string]any{"from": wanted.Hex()}}, filtered: true},
		{name: "plain connection, literal ignored as before", plain: true,
			query: `subscription { newTransaction(filter: {from: "` + wanted.Hex() + `"}) { from } }`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s := newFormatServer(t, false, zap.NewNop())
			var conn *websocket.Conn
			if tt.plain {
				conn, _ = dialBatch(t, s.url, nil)
			} else {
				conn = dialFormat(t, s.url)
			}
			subscribeOnBatch(t, conn, "s", tt.query, tt.variables)
			handled(t, conn)
			for _, from := range []common.Address{other, wanted} {
				require.True(t, s.bus.Publish(&events.TransactionEvent{Hash: common.Hash{1}, From: from, Value: "1"}))
			}
			got := string(readRaw(t, conn))
			want := other
			if tt.filtered {
				want = wanted
			}
			assert.Contains(t, strings.ToLower(got), strings.ToLower(want.Hex()))
		})
	}
}

// TestLogFilterMembers: the block range of the schema's LogFilter filters.
func TestLogFilterMembers(t *testing.T) {
	s := newFormatServer(t, false, zap.NewNop())
	conn := dialFormat(t, s.url)
	subscribeOnBatch(t, conn, "s", `subscription { logs(filter: {blockNumberFrom: "5"}) { blockNumber } }`, nil)
	handled(t, conn)
	for _, n := range []uint64{4, 5} {
		require.True(t, s.bus.Publish(events.NewLogEvent(&types.Log{BlockNumber: n})))
	}
	require.JSONEq(t, `{"id":"s","type":"next","payload":{"data":{"logs":{"blockNumber":"5"}}}}`, string(readRaw(t, conn)))
}

// TestFromSequenceArgument: the argument resumes like the variable.
func TestFromSequenceArgument(t *testing.T) {
	_, _, srv := newEngineServer(t, 16) // no outbox
	sub, ok := srv.Config.Handler.(*SubscriptionServer)
	require.True(t, ok)
	sub.SetHandler(newTestSubscriptionHandler(t))
	for name, query := range map[string]string{
		"literal":  `subscription { newBlock(fromSequence: "1") { number } }`,
		"variable": `subscription($from: String) { newBlock(fromSequence: $from) { number } }`,
	} {
		conn := dialFormat(t, srv.URL)
		subscribeOnBatch(t, conn, "s", query, map[string]any{"from": "1"})
		assert.Contains(t, string(readRaw(t, conn)), "RESUME_UNSUPPORTED", name)
	}
}

// TestSharedExecution: connections that sent the same document share one
// execution; other documents share the event's one read.
func TestSharedExecution(t *testing.T) {
	s := newFormatServer(t, false, zap.NewNop())
	queries := []string{`subscription { newBlock { number } }`, `subscription { newBlock { number } }`,
		`subscription { newBlock { hash } }`}
	conns := make([]*websocket.Conn, len(queries))
	for i, q := range queries {
		conns[i] = dialFormat(t, s.url)
		subscribeOnBatch(t, conns[i], "s", q, nil)
		handled(t, conns[i])
	}
	require.True(t, s.bus.Publish(storedBlockEvent(1)))
	for _, conn := range conns {
		assert.Contains(t, string(readRaw(t, conn)), `"sequence":1`)
	}
	assert.EqualValues(t, 1, s.store.reads.Load())
}

// TestPlainDocumentWarnings: each case is logged once per connection and
// without the document.
func TestPlainDocumentWarnings(t *testing.T) {
	core, logs := observer.New(zap.WarnLevel)
	s := newFormatServer(t, false, zap.New(core))
	conn, _ := dialBatch(t, s.url, nil)
	for i, q := range []string{`{ newBlock }`, `{ newBlock }`, `subscription { logs newBlock }`, `subscription { logs reorg }`} {
		subscribeOnBatch(t, conn, string(rune('a'+i)), q, nil)
	}
	handled(t, conn)
	entries := logs.All()
	require.Len(t, entries, 2)
	for _, e := range entries {
		for _, v := range e.ContextMap() {
			assert.NotContains(t, v, "{")
		}
	}
}

func TestSubprotocols(t *testing.T) {
	s := newFormatServer(t, false, zap.NewNop())
	for offered, chosen := range map[string]string{"graphql-transport-ws": "graphql-transport-ws", "graphql-ws": ""} {
		conn, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(s.url, "http"),
			http.Header{"Sec-WebSocket-Protocol": {offered}})
		require.NoError(t, err)
		assert.Equal(t, chosen, conn.Subprotocol(), offered)
		require.NoError(t, conn.Close())
	}
}

// TestSharedExecutionConcurrent: many connections execute the same and
// different documents while events are published and connections leave.
func TestSharedExecutionConcurrent(t *testing.T) {
	const connections, published = 8, 20
	for _, direct := range []bool{false, true} {
		s := newFormatServer(t, direct, zap.NewNop())
		conns := make([]*websocket.Conn, connections)
		for i := range conns {
			conns[i] = dialFormat(t, s.url)
			query := `subscription { newBlock { number size transactions { hash } } }`
			if i%2 == 1 {
				query = `subscription { newBlock { hash miner } }`
			}
			subscribeOnBatch(t, conns[i], "s", query, nil)
			handled(t, conns[i])
		}
		var wg sync.WaitGroup
		got := make([][]string, connections)
		for i, conn := range conns {
			wg.Add(1)
			go func() {
				defer wg.Done()
				want := published
				if i == 0 {
					want = 1 // leaves while the others go on
					defer func() { _ = conn.Close() }()
				}
				for range want {
					_, data, err := conn.ReadMessage()
					if err != nil {
						return
					}
					got[i] = append(got[i], string(data))
				}
			}()
		}
		for seq := range published {
			require.True(t, s.bus.Publish(storedBlockEvent(uint64(seq+1))))
		}
		wg.Wait()
		for i := 1; i < connections; i++ {
			require.Len(t, got[i], published, "direct %v, connection %d", direct, i)
			if i > 2 {
				require.Equal(t, got[i-2], got[i])
			}
		}
		s.sub.Close()
	}
}
