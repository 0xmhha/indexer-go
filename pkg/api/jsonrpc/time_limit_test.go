package jsonrpc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"

	"github.com/0xmhha/indexer-go/internal/api/middleware"
	"github.com/0xmhha/indexer-go/pkg/core/model"
	"github.com/0xmhha/indexer-go/pkg/core/port"
)

// shortTime is the execution time limit of the tests: long enough for the
// calls before the one that waits, which read memory only.
const shortTime = 100 * time.Millisecond

// uncut is how long a read waits for the end of its context before it gives up,
// so that a test of a limit that is missing fails instead of hanging.
const uncut = 3 * time.Second

var errUncut = errors.New("the read was not cut")

// awaitEnd waits for ctx to end and returns the failure a store would.
func awaitEnd(ctx context.Context) error {
	select {
	case <-ctx.Done():
		return &port.StoreError{Cause: fmt.Errorf("placeholder-host: %w", ctx.Err())}
	case <-time.After(uncut):
		return errUncut
	}
}

// slowStore is a store whose reads can be told to wait for the end of their
// context. A test sets the fields it needs before the request.
type slowStore struct {
	*mockStorage

	heightWaits atomic.Bool   // GetLatestHeight fails once its context ended
	heightLate  atomic.Bool   // GetLatestHeight succeeds, but only then
	blockWaits  atomic.Bool   // GetBlock fails once its context ended
	logsLate    atomic.Bool   // GetLogs succeeds once its context ended
	lateAbove   atomic.Uint64 // GetBlock above it succeeds once its context ended (0: none)
	lateSkip    atomic.Int32  // how many of those reads are not late

	heights atomic.Int32
	abiSets atomic.Int32
	abiTime atomic.Bool // SetABI got a context with a deadline
	abiHold time.Duration

	entered chan struct{} // receives when a waiting read begins
}

func newSlowStore() *slowStore {
	return &slowStore{
		mockStorage: &mockStorage{latestHeight: 3, blocks: map[uint64]*types.Block{}},
		entered:     make(chan struct{}, 8),
	}
}

func (s *slowStore) addBlock(height uint64) {
	s.blocks[height] = types.NewBlockWithHeader(&types.Header{Number: new(big.Int).SetUint64(height), Difficulty: big.NewInt(1)})
}

func (s *slowStore) wait(ctx context.Context) error {
	select {
	case s.entered <- struct{}{}:
	default:
	}
	return awaitEnd(ctx)
}

func (s *slowStore) GetLatestHeight(ctx context.Context) (uint64, error) {
	s.heights.Add(1)
	if s.heightWaits.Load() {
		return 0, s.wait(ctx)
	}
	if s.heightLate.Load() {
		if err := s.wait(ctx); errors.Is(err, errUncut) {
			return 0, err
		}
	}
	return s.latestHeight, nil
}

func (s *slowStore) GetBlock(ctx context.Context, height uint64) (*model.Block, error) {
	if s.blockWaits.Load() {
		return nil, s.wait(ctx)
	}
	if above := s.lateAbove.Load(); above > 0 && height > above && s.lateSkip.Add(-1) < 0 {
		if err := s.wait(ctx); errors.Is(err, errUncut) {
			return nil, err
		}
	}
	return s.mockStorage.GetBlock(ctx, height)
}

func (s *slowStore) GetLogs(ctx context.Context, f *port.LogFilter) ([]*model.Log, error) {
	if s.logsLate.Load() {
		if err := s.wait(ctx); errors.Is(err, errUncut) {
			return nil, err
		}
	}
	var out []*model.Log
	for n := f.FromBlock; n <= f.ToBlock; n++ {
		out = append(out, &model.Log{BlockNumber: n})
	}
	return out, nil
}

func (s *slowStore) SetABI(ctx context.Context, _ common.Address, _ []byte) error {
	s.abiSets.Add(1)
	_, has := ctx.Deadline()
	s.abiTime.Store(has)
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(s.abiHold):
		return nil
	}
}

func timedServer(t *testing.T, store port.QueryStore, limit time.Duration) (*Server, *observer.ObservedLogs) {
	t.Helper()
	core, logs := observer.New(zap.DebugLevel)
	server := NewServer(store, zap.New(core))
	t.Cleanup(server.Close)
	server.SetMaxExecutionTime(limit)
	return server, logs
}

// postRPC serves body on the protocol p and returns the status and the body.
func postRPC(ctx context.Context, s *Server, p Protocol, body string) (int, string) {
	var handler http.Handler = s
	if p == ProtocolV2 {
		handler = s.V2()
	}
	r := httptest.NewRequest(http.MethodPost, "/rpc", strings.NewReader(body)).WithContext(ctx)
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, r)
	return w.Code, w.Body.String()
}

func rpcRequest(id int, method, params string) string {
	return fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"method":%q,"params":%s}`, id, method, params)
}

type reply struct {
	ID     json.RawMessage `json:"id"`
	Result json.RawMessage `json:"result"`
	Error  *Error          `json:"error"`
}

func oneReply(t *testing.T, body string) reply {
	t.Helper()
	var r reply
	require.NoError(t, json.Unmarshal([]byte(body), &r), body)
	return r
}

func requireTimedOut(t *testing.T, r reply, limit time.Duration, body string) {
	t.Helper()
	require.NotNil(t, r.Error, body)
	assert.Equal(t, RequestTimeout, r.Error.Code, body)
	assert.Equal(t, "request exceeded the execution time limit of "+limit.String(), r.Error.Message)
	assert.Nil(t, r.Error.Data)
	assert.Empty(t, r.Result)
}

// requireOneWarning checks the log of one call ended by the limit: one
// warning with the method and the limit, and no error.
func requireOneWarning(t *testing.T, logs *observer.ObservedLogs, method string) {
	t.Helper()
	assert.Empty(t, logs.FilterLevelExact(zap.ErrorLevel).All())
	warnings := logs.FilterLevelExact(zap.WarnLevel).All()
	require.Len(t, warnings, 1)
	assert.Equal(t, map[string]interface{}{"method": method, "limit": shortTime}, warnings[0].ContextMap())
}

func TestExecutionTimeOfOneCall(t *testing.T) {
	for _, c := range []struct {
		protocol Protocol
		method   string
	}{{ProtocolV1, "getLatestHeight"}, {ProtocolV2, "eth_blockNumber"}} {
		t.Run(string(c.protocol), func(t *testing.T) {
			store := newSlowStore()
			store.heightWaits.Store(true)
			server, logs := timedServer(t, store, shortTime)
			status, body := postRPC(t.Context(), server, c.protocol, rpcRequest(7, c.method, "[]"))
			assert.Equal(t, http.StatusOK, status)
			r := oneReply(t, body)
			requireTimedOut(t, r, shortTime, body)
			assert.Equal(t, "7", string(r.ID))
			assert.NotContains(t, body, "placeholder-host")
			requireOneWarning(t, logs, c.method)
		})
	}
}

// A batch shares one time: the answers finished before stay, the call it ends
// in and every later one get the error, and a later one does not run.
func TestExecutionTimeIsSharedByABatch(t *testing.T) {
	batch := `[` + rpcRequest(1, "rpc_modules", "[]") + `,` + rpcRequest(2, "eth_blockNumber", "[]") + `,` +
		rpcRequest(3, "rpc_modules", "[]") + `,{"jsonrpc":"2.0","method":"eth_blockNumber"},5]`
	for _, p := range Protocols() {
		t.Run(string(p), func(t *testing.T) {
			store := newSlowStore()
			store.heightWaits.Store(true)
			server, _ := timedServer(t, store, shortTime)
			// Version 1 reads a batch of request objects only.
			body := batch
			if p == ProtocolV1 {
				body = strings.Replace(batch, ",5]", "]", 1)
			}
			status, answer := postRPC(t.Context(), server, p, body)
			assert.Equal(t, http.StatusOK, status)
			var replies []reply
			require.NoError(t, json.Unmarshal([]byte(answer), &replies), answer)
			require.Len(t, replies, 4, answer) // v1 answers the notification, v2 the element that is no object
			assert.Nil(t, replies[0].Error, answer)
			assert.NotEmpty(t, replies[0].Result, answer)
			requireTimedOut(t, replies[1], shortTime, answer)
			requireTimedOut(t, replies[2], shortTime, answer)
			requireTimedOut(t, replies[3], shortTime, answer)
			assert.EqualValues(t, 1, store.heights.Load(), "a call after the end ran")
		})
	}
}

// The client leaving ends a batch without an answer, as before; the limit
// ending it answers what it has.
func TestClientGoneIsNotTheTimeLimit(t *testing.T) {
	store := newSlowStore()
	store.heightWaits.Store(true)
	server, logs := timedServer(t, store, time.Hour)
	ctx, leave := context.WithCancel(t.Context())
	defer leave()
	go func() {
		<-store.entered
		leave()
	}()
	_, body := postRPC(ctx, server, ProtocolV1, `[`+rpcRequest(1, "getLatestHeight", "[]")+`,`+rpcRequest(2, "rpc_modules", "[]")+`]`)
	assert.Empty(t, body)
	assert.Empty(t, logs.FilterLevelExact(zap.WarnLevel).All())
}

// lateMethod gives server a method that succeeds only after its context ended.
func lateMethod(server *Server, name string, keeps bool) {
	server.handler.registry[name] = &Spec{Name: name, Access: AccessRead, keepsLateAnswer: keeps,
		builtin: func(_ *Handler, ctx context.Context, _ json.RawMessage) (interface{}, *Error) {
			if err := awaitEnd(ctx); errors.Is(err, errUncut) {
				return "uncut", nil
			}
			return "late", nil
		}}
}

func TestLateAnswerIsDiscarded(t *testing.T) {
	server, logs := timedServer(t, newSlowStore(), shortTime)
	lateMethod(server, "test_late", false)
	_, body := postRPC(t.Context(), server, ProtocolV1, rpcRequest(1, "test_late", "[]"))
	requireTimedOut(t, oneReply(t, body), shortTime, body)
	requireOneWarning(t, logs, "test_late")
}

// A method that has changed its state answers, however late.
func TestLateAnswerAfterAChangeIsSent(t *testing.T) {
	server, logs := timedServer(t, newSlowStore(), shortTime)
	lateMethod(server, "test_kept", true)
	_, body := postRPC(t.Context(), server, ProtocolV1, rpcRequest(1, "test_kept", "[]"))
	assert.JSONEq(t, `{"jsonrpc":"2.0","id":1,"result":"late"}`, body)
	assert.Empty(t, logs.FilterLevelExact(zap.WarnLevel).All())
}

func TestFilterMethodsKeepLateAnswers(t *testing.T) {
	server, _ := timedServer(t, newSlowStore(), shortTime)
	for _, p := range Protocols() {
		for name, spec := range server.handler.methods(p).registry {
			changes := name == "eth_newFilter" || name == "eth_newBlockFilter" || name == "eth_newPendingTransactionFilter" ||
				name == "eth_getFilterChanges" || name == "eth_uninstallFilter"
			assert.Equal(t, changes, spec.keepsLateAnswer, "%s %s", p, name)
		}
	}
}

func setABIRequest(id int) string {
	return rpcRequest(id, "setContractABI",
		`[{"address":"0x0000000000000000000000000000000000000001","name":"n","abi":"[]"}]`)
}

func serveAsAdmin(server *Server, body string) string {
	const key = "test-key"
	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodPost, "/rpc", strings.NewReader(body))
	r.Header.Set("X-API-Key", key)
	middleware.APIKeyIdentifyScoped(map[string]string{key: "test"},
		map[string][]middleware.Scope{"test": {middleware.ScopeAdminABI}}, zap.NewNop())(server).ServeHTTP(w, r)
	return w.Body.String()
}

// A method that changes data runs on the request's own context: the client
// must not read "timed out" for a change that was stored.
func TestMutationIsNotCutOnceStarted(t *testing.T) {
	store := newSlowStore()
	store.abiHold = 3 * shortTime
	server, _ := timedServer(t, store, shortTime)
	body := serveAsAdmin(server, setABIRequest(1))
	assert.Nil(t, oneReply(t, body).Error, body)
	assert.False(t, store.abiTime.Load(), "the mutation got a deadline")
}

func TestMutationIsNotStartedAfterTheEnd(t *testing.T) {
	store := newSlowStore()
	store.heightWaits.Store(true)
	server, _ := timedServer(t, store, shortTime)
	body := serveAsAdmin(server, `[`+rpcRequest(1, "getLatestHeight", "[]")+`,`+setABIRequest(2)+`]`)
	var replies []reply
	require.NoError(t, json.Unmarshal([]byte(body), &replies), body)
	require.Len(t, replies, 2, body)
	requireTimedOut(t, replies[1], shortTime, body)
	assert.EqualValues(t, 0, store.abiSets.Load())
}

// A filter whose id is not answered does not stay.
func TestNoFilterIsLeftByACallThatTimedOut(t *testing.T) {
	for name, c := range map[string]struct {
		method, params string
		slow           func(*slowStore)
	}{
		"log filter":     {"eth_newFilter", "[{}]", func(s *slowStore) { s.blockWaits.Store(true) }},
		"block filter":   {"eth_newBlockFilter", "[]", func(s *slowStore) { s.blockWaits.Store(true) }},
		"pending filter": {"eth_newPendingTransactionFilter", "[]", func(s *slowStore) { s.heightLate.Store(true) }},
	} {
		for _, p := range Protocols() {
			t.Run(name+" "+string(p), func(t *testing.T) {
				store := newSlowStore()
				store.addBlock(3)
				c.slow(store)
				server, _ := timedServer(t, store, shortTime)
				_, body := postRPC(t.Context(), server, p, rpcRequest(1, c.method, c.params))
				requireTimedOut(t, oneReply(t, body), shortTime, body)
				assert.Equal(t, 0, server.handler.filterManager.FilterCount())
			})
		}
	}
}

// A poll whose changes are not answered does not move the poll point.
func TestPollPointStaysWhenChangesAreNotAnswered(t *testing.T) {
	for name, c := range map[string]struct {
		newFilter, params string
		slow              func(*slowStore, bool)
	}{
		"logs": {"eth_newFilter", `[{"fromBlock":"0x1"}]`, func(s *slowStore, on bool) { s.logsLate.Store(on) }},
		"blocks": {"eth_newBlockFilter", "[]", func(s *slowStore, on bool) {
			if on {
				s.lateAbove.Store(3)
			} else {
				s.lateAbove.Store(0)
			}
		}},
		// A poll of one new block reads its hash, the block and its hash
		// again: only the last read is late, after every other check.
		"blocks, the last read": {"eth_newBlockFilter", "[]", func(s *slowStore, on bool) {
			if on {
				s.lateSkip.Store(2)
				s.lateAbove.Store(3)
			} else {
				s.lateAbove.Store(0)
			}
		}},
	} {
		for _, p := range Protocols() {
			t.Run(name+" "+string(p), func(t *testing.T) {
				store := newSlowStore()
				store.addBlock(3)
				server, _ := timedServer(t, store, shortTime)
				_, body := postRPC(t.Context(), server, p, rpcRequest(1, c.newFilter, c.params))
				var id string
				require.NoError(t, json.Unmarshal(oneReply(t, body).Result, &id), body)

				store.latestHeight = 4
				store.addBlock(4)
				c.slow(store, true)
				poll := rpcRequest(2, "eth_getFilterChanges", `["`+id+`"]`)
				_, body = postRPC(t.Context(), server, p, poll)
				requireTimedOut(t, oneReply(t, body), shortTime, body)
				filter, ok := server.handler.filterManager.GetFilter(id)
				require.True(t, ok)
				assert.EqualValues(t, 3, filter.LastPollBlock)

				c.slow(store, false)
				_, body = postRPC(t.Context(), server, p, poll)
				var changes []json.RawMessage
				require.NoError(t, json.Unmarshal(oneReply(t, body).Result, &changes), body)
				assert.Len(t, changes, 1, "the changes of the poll that timed out")
			})
		}
	}
}

// deadlineStore records whether the reads it serves had a deadline.
type deadlineStore struct {
	*mockStorage
	unbounded atomic.Value // the name of a read without one
	reads     atomic.Int32
}

func (s *deadlineStore) saw(ctx context.Context, read string) {
	s.reads.Add(1)
	if _, ok := ctx.Deadline(); !ok {
		s.unbounded.Store(read)
	}
}

func (s *deadlineStore) GetLatestHeight(ctx context.Context) (uint64, error) {
	s.saw(ctx, "GetLatestHeight")
	return 3, nil
}

func (s *deadlineStore) creation() *model.Transaction {
	return &model.Transaction{Hash: common.Hash{1}, Type: types.DynamicFeeTxType}
}

func (s *deadlineStore) GetTransaction(ctx context.Context, _ common.Hash) (*model.Transaction, *port.TxLocation, error) {
	s.saw(ctx, "GetTransaction")
	return s.creation(), &port.TxLocation{BlockHash: common.Hash{2}}, nil
}

func (s *deadlineStore) GetReceipt(ctx context.Context, _ common.Hash) (*model.Receipt, error) {
	s.saw(ctx, "GetReceipt")
	return nil, port.ErrNotFound
}

func (s *deadlineStore) GetLogs(ctx context.Context, _ *port.LogFilter) ([]*model.Log, error) {
	s.saw(ctx, "GetLogs")
	return nil, nil
}

func (s *deadlineStore) GetBlock(ctx context.Context, _ uint64) (*model.Block, error) {
	s.saw(ctx, "GetBlock")
	return nil, port.ErrNotFound
}

func (s *deadlineStore) GetTransactionsByAddressFiltered(ctx context.Context, _ common.Address, _ *port.TransactionFilter, _ port.Page) ([]*port.TransactionWithReceipt, string, error) {
	s.saw(ctx, "GetTransactionsByAddressFiltered")
	return []*port.TransactionWithReceipt{{Transaction: s.creation(), Location: &port.TxLocation{BlockHash: common.Hash{2}}}}, "", nil
}

func (s *deadlineStore) GetSetCodeAuthorizationsByBlock(ctx context.Context, _ uint64) ([]*port.SetCodeAuthorizationRecord, error) {
	s.saw(ctx, "GetSetCodeAuthorizationsByBlock")
	return []*port.SetCodeAuthorizationRecord{{TxHash: common.Hash{1}}}, nil
}

func (s *deadlineStore) GetRecentSetCodeAuthorizations(ctx context.Context, _ int) ([]*port.SetCodeAuthorizationRecord, error) {
	s.saw(ctx, "GetRecentSetCodeAuthorizations")
	return []*port.SetCodeAuthorizationRecord{{TxHash: common.Hash{1}}}, nil
}

func TestEveryReadHasTheDeadline(t *testing.T) {
	for method, params := range map[string]string{
		"getTxResult":                      `{"hash":"0x01"}`,
		"eth_getLogs":                      `[{"fromBlock":"latest","toBlock":"pending"}]`,
		"eth_newFilter":                    `[{"fromBlock":"latest","toBlock":"pending"}]`,
		"getTransactionsByAddressFiltered": `{"address":"0x01","filter":{"fromBlock":0,"toBlock":1}}`,
		"getSetCodeTransactionsInBlock":    `{"blockNumber":1}`,
		"getRecentSetCodeTransactions":     `{}`,
	} {
		store := &deadlineStore{mockStorage: &mockStorage{}}
		server, _ := timedServer(t, store, time.Hour)
		_, body := postRPC(t.Context(), server, ProtocolV1, rpcRequest(1, method, params))
		assert.Nil(t, oneReply(t, body).Error, "%s: %s", method, body)
		assert.Positive(t, store.reads.Load(), method)
		assert.Nil(t, store.unbounded.Load(), "%s read without the deadline", method)
		store.reads.Store(0)
	}
}

// leavingStore fails the second kind of read of a list once the caller left in
// the first one, and counts those reads.
type leavingStore struct {
	*mockStorage
	port.AddressIndexReader
	leave context.CancelFunc
	reads atomic.Int32
}

func (s *leavingStore) gone(ctx context.Context) error {
	s.reads.Add(1)
	s.leave()
	return ctx.Err()
}

func (s *leavingStore) records() []*port.SetCodeAuthorizationRecord {
	return []*port.SetCodeAuthorizationRecord{{TxHash: common.Hash{1}}, {TxHash: common.Hash{2}}, {TxHash: common.Hash{3}}}
}

func (s *leavingStore) GetSetCodeAuthorizationsByBlock(context.Context, uint64) ([]*port.SetCodeAuthorizationRecord, error) {
	return s.records(), nil
}

func (s *leavingStore) GetRecentSetCodeAuthorizations(context.Context, int) ([]*port.SetCodeAuthorizationRecord, error) {
	return s.records(), nil
}

func (s *leavingStore) GetTransaction(ctx context.Context, _ common.Hash) (*model.Transaction, *port.TxLocation, error) {
	return nil, nil, s.gone(ctx)
}

func (s *leavingStore) GetContractsByCreator(context.Context, common.Address, port.Page) ([]common.Address, string, error) {
	return []common.Address{{1}, {2}, {3}}, "", nil
}

func (s *leavingStore) GetContractCreation(ctx context.Context, _ common.Address) (*port.ContractCreation, error) {
	return nil, s.gone(ctx)
}

func (s *leavingStore) GetTransactionsByAddressFiltered(context.Context, common.Address, *port.TransactionFilter, port.Page) ([]*port.TransactionWithReceipt, string, error) {
	creation := &model.Transaction{Hash: common.Hash{1}}
	return []*port.TransactionWithReceipt{{Transaction: creation}, {Transaction: creation}}, "", nil
}

func (s *leavingStore) GetReceipt(ctx context.Context, _ common.Hash) (*model.Receipt, error) {
	return nil, s.gone(ctx)
}

func (s *leavingStore) GetAddressDelegationState(ctx context.Context, _ common.Address) (*port.AddressDelegationState, error) {
	return nil, s.gone(ctx)
}

func (s *leavingStore) GetAddressSetCodeStats(ctx context.Context, _ common.Address) (*port.AddressSetCodeStats, error) {
	return nil, s.gone(ctx)
}

// Methods that go on after a failed read stop at the first one that fails
// because the context ended, and leave the log to the dispatcher.
func TestListReadsStopWhenTheContextEnded(t *testing.T) {
	for method, params := range map[string]string{
		"getSetCodeTransactionsInBlock":    `{"blockNumber":1}`,
		"getRecentSetCodeTransactions":     `{}`,
		"getContractsByCreator":            `{"creator":"0x01"}`,
		"getAddressSetCodeInfo":            `{"address":"0x01"}`,
		"getTransactionsByAddressFiltered": `{"address":"0x01","filter":{"fromBlock":0,"toBlock":3}}`,
	} {
		ctx, cancel := context.WithCancel(t.Context())
		store := &leavingStore{mockStorage: &mockStorage{}, leave: cancel}
		core, logs := observer.New(zap.WarnLevel)
		h := NewHandler(store, zap.New(core))
		result, rpcErr := h.HandleMethod(ctx, method, json.RawMessage(params))
		assert.NotNil(t, rpcErr, method)
		assert.Nil(t, result, "%s answered in part", method)
		assert.Empty(t, logs.All(), method)
		assert.EqualValues(t, 1, store.reads.Load(), method)
		h.Close()
		cancel()
	}
}

// gapStore has a height and none of its blocks; the caller leaves at the first
// read of one.
type gapStore struct{ *leavingStore }

func (gapStore) GetLatestHeight(context.Context) (uint64, error) { return 1000, nil }

func (s gapStore) GetBlock(ctx context.Context, _ uint64) (*model.Block, error) {
	_ = s.gone(ctx)
	return nil, port.ErrNotFound
}

// A block poll skips blocks that are missing, but not once the context ended.
func TestBlockPollStopsWhenTheContextEnded(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	store := gapStore{&leavingStore{mockStorage: &mockStorage{}, leave: cancel}}
	fm := NewFilterManager(t.Context(), time.Minute)
	defer fm.Close()
	id, err := fm.NewFilterForClient("client", BlockFilterType, nil, 1, false)
	require.NoError(t, err)
	_, _, _, err = fm.GetBlockHashesSinceLastPoll(ctx, store, id)
	require.ErrorIs(t, err, context.Canceled)
	assert.LessOrEqual(t, store.reads.Load(), int32(2))
}

// snapshotStore serves reads inside a view bound to the call's context, as the
// execution mode of PostgreSQL does.
type snapshotStore struct {
	*slowStore
	acquireWaits bool
}

func (s snapshotStore) ReadSnapshot(ctx context.Context, read func(context.Context) error) error {
	if s.acquireWaits {
		return awaitEnd(ctx)
	}
	view, cancel := context.WithCancel(ctx)
	defer cancel()
	return read(view)
}

func TestExecutionTimeInASnapshot(t *testing.T) {
	for name, acquire := range map[string]bool{"waiting for the snapshot": true, "reading in it": false} {
		t.Run(name, func(t *testing.T) {
			slow := newSlowStore()
			slow.heightWaits.Store(true)
			server, logs := timedServer(t, snapshotStore{slow, acquire}, shortTime)
			_, body := postRPC(t.Context(), server, ProtocolV1, rpcRequest(1, "getLatestHeight", "[]"))
			requireTimedOut(t, oneReply(t, body), shortTime, body)
			requireOneWarning(t, logs, "getLatestHeight")
		})
	}
}

func TestExecutionTimeZeroIsNoLimit(t *testing.T) {
	store := &deadlineStore{mockStorage: &mockStorage{}}
	server, _ := timedServer(t, store, 0)
	_, body := postRPC(t.Context(), server, ProtocolV1, rpcRequest(1, "getLatestHeight", "[]"))
	assert.Nil(t, oneReply(t, body).Error, body)
	assert.Equal(t, "GetLatestHeight", store.unbounded.Load())
}
