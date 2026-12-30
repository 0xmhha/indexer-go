package jsonrpc

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/internal/features/address"
	"github.com/0xmhha/indexer-go/pkg/core/model"
	"github.com/0xmhha/indexer-go/pkg/core/port"
	"github.com/0xmhha/indexer-go/pkg/storage"
)

// idxStore is the StableNet block of stableNetStore with its time and the
// address index of the sender of its first transaction, newest first: the
// second transaction, then the first.
func idxStore(t *testing.T) (*storage.PebbleStorage, *model.Block, common.Address) {
	t.Helper()
	st, b, _ := stableNetStore(t)
	ctx := context.Background()
	require.NoError(t, st.SetBlockTimestamp(ctx, b.Time, b.Number))
	addr := b.Transactions[0].From
	for _, tx := range b.Transactions {
		require.NoError(t, st.AddTransactionToAddressIndex(ctx, addr, tx.Hash))
	}
	require.NoError(t, st.SetFeatureState(ctx, address.Name, port.FeatureState{Active: true}))
	return st, b, addr
}

// idxStoreView is a store whose address index reads can be changed.
type idxStoreView struct {
	*faultyStore
	index    *storage.PebbleStorage
	states   map[string]port.FeatureState
	stateErr error
	indexErr error
	listErr  error
	extra    int // index reads that also name a transaction the store lacks
	// spoil changes the first transactions read, once.
	spoil     func(txs []*model.Transaction, locations []*port.TxLocation)
	indexRead int
}

func (s *idxStoreView) GetTransactions(ctx context.Context, hashes []common.Hash) ([]*model.Transaction, []*port.TxLocation, error) {
	if s.listErr != nil {
		return make([]*model.Transaction, len(hashes)), make([]*port.TxLocation, len(hashes)), s.listErr
	}
	txs, locations, err := s.faultyStore.GetTransactions(ctx, hashes)
	if s.spoil != nil {
		s.spoil(txs, locations)
		s.spoil = nil
	}
	return txs, locations, err
}

func (s *idxStoreView) FeatureStates(ctx context.Context) (map[string]port.FeatureState, error) {
	if s.stateErr != nil {
		return nil, s.stateErr
	}
	if s.states != nil {
		return s.states, nil
	}
	return s.index.FeatureStates(ctx)
}

func (s *idxStoreView) GetTransactionsByAddressNewestFirst(ctx context.Context, addr common.Address, page port.Page) ([]common.Hash, string, error) {
	s.indexRead++
	if s.indexErr != nil {
		return nil, "", s.indexErr
	}
	hashes, next, err := s.index.GetTransactionsByAddressNewestFirst(ctx, addr, page)
	if s.extra > 0 {
		s.extra--
		hashes = append(hashes, common.Hash{9})
	}
	return hashes, next, err
}

func idxView(st *storage.PebbleStorage) *idxStoreView {
	return &idxStoreView{faultyStore: &faultyStore{QueryStore: st}, index: st}
}

func idxServer(t *testing.T, store port.QueryStore) *Server {
	t.Helper()
	s := NewServer(store, zap.NewNop())
	t.Cleanup(s.Close)
	return s
}

// idxCall answers one version 2 call.
func idxCall(t *testing.T, s *Server, method, params string) (json.RawMessage, *Error) {
	t.Helper()
	w := serve(s.V2(), context.Background(), rpcCall(method, params))
	var resp struct {
		Result json.RawMessage `json:"result"`
		Error  *Error          `json:"error"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp), w.Body.String())
	if resp.Error == nil {
		require.NotNil(t, resp.Result, "no result and no error: %s", w.Body.String())
	}
	return resp.Result, resp.Error
}

func idxResult(t *testing.T, s *Server, method, params string) string {
	t.Helper()
	result, rpcErr := idxCall(t, s, method, params)
	require.Nil(t, rpcErr, "%s %s", method, params)
	return string(result)
}

func TestIdxGetLatestHeight(t *testing.T) {
	st, _, _ := idxStore(t)
	assert.JSONEq(t, `"0x21"`, idxResult(t, idxServer(t, st), "idx_getLatestHeight", ""))

	empty, err := storage.NewPebbleStorage(storage.DefaultConfig(t.TempDir()))
	require.NoError(t, err)
	t.Cleanup(func() { _ = empty.Close() })
	assert.JSONEq(t, `"0x0"`, idxResult(t, idxServer(t, empty), "idx_getLatestHeight", ""))
}

// The idx_* methods answer what the readers of the eth_* methods write, so
// one form is served under both names.
func TestIdxResults(t *testing.T) {
	st, b, _ := idxStore(t)
	s := idxServer(t, st)
	ctx := context.Background()
	want := func(raw json.RawMessage, rpcErr *Error) string {
		require.Nil(t, rpcErr)
		return string(raw)
	}
	read := func(ctx context.Context) (*model.Block, error) { return st.GetBlock(ctx, b.Number) }
	short := want(s.handler.blockResult(ctx, read, false))
	full := want(s.handler.blockResult(ctx, read, true))
	require.NotEqual(t, short, full)

	for _, selector := range []string{
		`"number":"0x21"`,
		fmt.Sprintf(`"hash":%q`, b.Hash.Hex()),
		fmt.Sprintf(`"timestamp":"0x%x"`, b.Time),
		// The first block at or after the time, or the last one.
		`"timestamp":"0x0"`,
		`"timestamp":"0xffffffffffff"`,
		`"number":"0x21","hash":null`,
	} {
		assert.JSONEq(t, short, idxResult(t, s, "idx_getBlock", "{"+selector+"}"), selector)
		assert.JSONEq(t, full, idxResult(t, s, "idx_getBlock", "{"+selector+`,"fullTransactions":true}`), selector)
	}
	for _, none := range []string{`{"number":"0x22"}`, `{"hash":"0x` + fmt.Sprintf("%064x", 1) + `"}`} {
		assert.Equal(t, "null", idxResult(t, s, "idx_getBlock", none), none)
	}

	tx := b.Transactions[1]
	require.EqualValues(t, 0x16, tx.Type, "the fee delegation transaction")
	params := fmt.Sprintf(`{"hash":%q}`, tx.Hash.Hex())
	got := idxResult(t, s, "idx_getTransaction", params)
	assert.JSONEq(t, want(s.handler.transactionResult(ctx, tx.Hash)), got)
	assert.Contains(t, got, `"type":"0x16"`)
	assert.Contains(t, got, `"feePayer"`)
	assert.JSONEq(t, want(s.handler.receiptResult(ctx, tx.Hash)), idxResult(t, s, "idx_getReceipt", params))

	unknown := fmt.Sprintf(`{"hash":"0x%064x"}`, 1)
	assert.Equal(t, "null", idxResult(t, s, "idx_getTransaction", unknown))
	assert.Equal(t, "null", idxResult(t, s, "idx_getReceipt", unknown))
}

type idxPage struct {
	Transactions []map[string]any `json:"transactions"`
	NextCursor   *string          `json:"nextCursor"`
}

func idxList(t *testing.T, s *Server, params string) idxPage {
	t.Helper()
	raw := idxResult(t, s, "idx_listTransactions", params)
	var members map[string]json.RawMessage
	require.NoError(t, json.Unmarshal([]byte(raw), &members))
	require.Len(t, members, 2, raw)
	var page idxPage
	require.NoError(t, json.Unmarshal([]byte(raw), &page))
	require.NotNil(t, page.Transactions, raw)
	return page
}

func TestIdxListTransactions(t *testing.T) {
	st, b, addr := idxStore(t)
	s := idxServer(t, st)
	object := func(hash common.Hash) map[string]any {
		var out map[string]any
		require.NoError(t, json.Unmarshal([]byte(idxResult(t, s, "idx_getTransaction", fmt.Sprintf(`{"hash":%q}`, hash.Hex()))), &out))
		return out
	}
	newest, oldest := object(b.Transactions[1].Hash), object(b.Transactions[0].Hash)

	all := idxList(t, s, fmt.Sprintf(`{"address":%q}`, addr.Hex()))
	assert.Equal(t, []map[string]any{newest, oldest}, all.Transactions)
	assert.Nil(t, all.NextCursor)

	first := idxList(t, s, fmt.Sprintf(`{"address":%q,"limit":1,"after":null}`, addr.Hex()))
	assert.Equal(t, []map[string]any{newest}, first.Transactions)
	require.NotNil(t, first.NextCursor)
	second := idxList(t, s, fmt.Sprintf(`{"address":%q,"limit":100,"after":%q}`, addr.Hex(), *first.NextCursor))
	assert.Equal(t, []map[string]any{oldest}, second.Transactions)
	assert.Nil(t, second.NextCursor)

	none := idxList(t, s, fmt.Sprintf(`{"address":%q}`, common.Address{7}.Hex()))
	assert.Empty(t, none.Transactions)
	assert.Nil(t, none.NextCursor)

	// A cursor of another address's list.
	_, rpcErr := idxCall(t, s, "idx_listTransactions",
		fmt.Sprintf(`{"address":%q,"after":%q}`, common.Address{7}.Hex(), *first.NextCursor))
	require.NotNil(t, rpcErr)
	assert.Equal(t, InvalidParams, rpcErr.Code)
	assert.Equal(t, "after is not a cursor of this list", rpcErr.Data)
}

func TestIdxListTransactionsDefaultLimit(t *testing.T) {
	st, b, _ := idxStore(t)
	ctx := context.Background()
	addr := common.Address{5}
	for range defaultPageLimit + 1 {
		require.NoError(t, st.AddTransactionToAddressIndex(ctx, addr, b.Transactions[0].Hash))
	}
	page := idxList(t, idxServer(t, st), fmt.Sprintf(`{"address":%q}`, addr.Hex()))
	assert.Len(t, page.Transactions, 20)
	assert.NotNil(t, page.NextCursor)
}

func TestIdxInvalidParams(t *testing.T) {
	st, _, addr := idxStore(t)
	s := idxServer(t, st)
	const oneOf = "exactly one of number, hash and timestamp"
	address := fmt.Sprintf(`"address":%q`, addr.Hex())
	for _, tc := range []struct{ method, params, reason string }{
		{"idx_getLatestHeight", `{"x":1}`, "the method takes no params"},
		{"idx_getBlock", ``, oneOf},
		{"idx_getBlock", `{}`, oneOf},
		{"idx_getBlock", `{"number":null}`, oneOf},
		{"idx_getBlock", `{"number":"0x1","timestamp":"0x1"}`, oneOf},
		{"idx_getBlock", `{"number":"0x1","hash":"0x1"}`, oneOf},
		{"idx_getBlock", `{"number":33}`, "number must be a string"},
		{"idx_getBlock", `{"number":"33"}`, `number must be a hex quantity such as "0x1a", without leading zeros`},
		{"idx_getBlock", `{"number":"latest"}`, `number must be a hex quantity such as "0x1a", without leading zeros`},
		{"idx_getBlock", `{"timestamp":"0x01"}`, `timestamp must be a hex quantity such as "0x1a", without leading zeros`},
		{"idx_getBlock", `{"hash":"0x12"}`, "hash must be 32 bytes in hex with 0x"},
		{"idx_getBlock", `{"number":"0x1","fullTransactions":"true"}`, "fullTransactions must be a boolean"},
		{"idx_getBlock", `["0x1"]`, "params must be an object"},
		{"idx_getTransaction", `{}`, "missing hash"},
		{"idx_getTransaction", `{"hash":null}`, "missing hash"},
		{"idx_getTransaction", `{"hash":"0x12"}`, "hash must be 32 bytes in hex with 0x"},
		{"idx_getReceipt", `{}`, "missing hash"},
		{"idx_getReceipt", `{"hash":1}`, "hash must be a string"},
		{"idx_listTransactions", `{}`, "missing address"},
		{"idx_listTransactions", `{"address":"0x12"}`, "address must be 20 bytes in hex with 0x"},
		{"idx_listTransactions", `{` + address + `,"limit":0}`, "limit must be an integer from 1 to 100"},
		{"idx_listTransactions", `{` + address + `,"limit":101}`, "limit must be an integer from 1 to 100"},
		{"idx_listTransactions", `{` + address + `,"limit":-1}`, "limit must be an integer from 1 to 100"},
		{"idx_listTransactions", `{` + address + `,"limit":1.5}`, "limit must be an integer from 1 to 100"},
		{"idx_listTransactions", `{` + address + `,"limit":"1"}`, "limit must be an integer from 1 to 100"},
		{"idx_listTransactions", `{` + address + `,"after":""}`, "after is not a cursor of this list"},
		{"idx_listTransactions", `{` + address + `,"after":"!"}`, "after is not a cursor of this list"},
		{"idx_listTransactions", `{` + address + `,"after":1}`, "after must be a string"},
	} {
		t.Run(tc.method+" "+tc.params, func(t *testing.T) {
			_, rpcErr := idxCall(t, s, tc.method, tc.params)
			require.NotNil(t, rpcErr)
			assert.Equal(t, InvalidParams, rpcErr.Code)
			assert.Equal(t, tc.reason, rpcErr.Data)
		})
	}
}

func TestIdxMethodsAreOnVersion2Only(t *testing.T) {
	st, _, _ := idxStore(t)
	s := idxServer(t, st)
	for _, method := range []string{"idx_getLatestHeight", "idx_getBlock", "idx_getTransaction", "idx_getReceipt", "idx_listTransactions"} {
		w := serve(s, context.Background(), rpcCall(method, ""))
		assert.Contains(t, w.Body.String(), `"code":-32601`, method)
	}
}

func TestIdxAddressIndexNotComplete(t *testing.T) {
	// The check names the feature without linking it.
	require.Equal(t, address.Name, addressIndexFeature)
	st, _, addr := idxStore(t)
	params := fmt.Sprintf(`{"address":%q}`, addr.Hex())
	for name, states := range map[string]map[string]port.FeatureState{
		"never on": {},
		"off":      {address.Name: {Through: 33}},
		"gap":      {address.Name: {Active: true, Gap: &port.BlockRange{From: 0, To: 2}}},
	} {
		t.Run(name, func(t *testing.T) {
			view := idxView(st)
			view.states = states
			_, rpcErr := idxCall(t, idxServer(t, view), "idx_listTransactions", params)
			require.NotNil(t, rpcErr)
			assert.Equal(t, AddressIndexIncomplete, rpcErr.Code)
			assert.Equal(t, "address index is not complete", rpcErr.Message)
			assert.Zero(t, view.indexRead)
		})
	}
}

func TestIdxStoreFailures(t *testing.T) {
	st, b, addr := idxStore(t)
	hash := fmt.Sprintf(`{"hash":%q}`, b.Transactions[0].Hash.Hex())
	list := fmt.Sprintf(`{"address":%q}`, addr.Hex())
	for _, tc := range []struct {
		name, method, params string
		fail                 func(*idxStoreView)
	}{
		{"height", "idx_getLatestHeight", "", func(s *idxStoreView) { s.heightErr = storeFailure() }},
		{"block", "idx_getBlock", `{"number":"0x21"}`, func(s *idxStoreView) { s.blockErr = storeFailure() }},
		{"transaction", "idx_getTransaction", hash, func(s *idxStoreView) { s.txErr = storeFailure() }},
		{"receipt", "idx_getReceipt", hash, func(s *idxStoreView) { s.receiptErr = storeFailure() }},
		{"states", "idx_listTransactions", list, func(s *idxStoreView) { s.stateErr = storeFailure() }},
		{"index", "idx_listTransactions", list, func(s *idxStoreView) { s.indexErr = storeFailure() }},
		{"transactions", "idx_listTransactions", list, func(s *idxStoreView) { s.listErr = storeFailure() }},
		{"receipts", "idx_listTransactions", list, func(s *idxStoreView) { s.receiptErr = storeFailure() }},
		{"transaction lost", "idx_listTransactions", list, func(s *idxStoreView) { s.extra = 2 }},
		{"block moved", "idx_listTransactions", list, func(s *idxStoreView) { s.moved = 2 }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			view := idxView(st)
			tc.fail(view)
			_, rpcErr := idxCall(t, idxServer(t, view), tc.method, tc.params)
			require.NotNil(t, rpcErr)
			assert.Equal(t, InternalError, rpcErr.Code)
			answer, err := json.Marshal(rpcErr)
			require.NoError(t, err)
			assert.NotContains(t, string(answer), privateCause)
		})
	}
}

// A reorganization between two reads is read again once.
func TestIdxListReadsAgain(t *testing.T) {
	st, _, addr := idxStore(t)
	params := fmt.Sprintf(`{"address":%q}`, addr.Hex())
	want := idxResult(t, idxServer(t, st), "idx_listTransactions", params)
	for name, change := range map[string]func(*idxStoreView){
		"transaction lost": func(s *idxStoreView) { s.extra = 1 },
		"block moved":      func(s *idxStoreView) { s.moved = 1 },
		"transaction replaced": func(s *idxStoreView) {
			s.spoil = func(txs []*model.Transaction, _ []*port.TxLocation) {
				other := *txs[0]
				other.Hash = common.Hash{2}
				txs[0] = &other
			}
		},
		"no transaction": func(s *idxStoreView) {
			s.spoil = func(txs []*model.Transaction, _ []*port.TxLocation) { txs[0] = nil }
		},
		"no location": func(s *idxStoreView) {
			s.spoil = func(_ []*model.Transaction, locations []*port.TxLocation) { locations[0] = nil }
		},
	} {
		t.Run(name, func(t *testing.T) {
			view := idxView(st)
			change(view)
			assert.JSONEq(t, want, idxResult(t, idxServer(t, view), "idx_listTransactions", params))
			assert.Equal(t, 2, view.indexRead)
		})
	}
}

// A missing receipt leaves the price paid out of its transaction only.
func TestIdxListWithoutReceipts(t *testing.T) {
	st, _, addr := idxStore(t)
	view := idxView(st)
	view.receiptErr = port.ErrNotFound
	page := idxList(t, idxServer(t, view), fmt.Sprintf(`{"address":%q}`, addr.Hex()))
	require.Len(t, page.Transactions, 2)
	assert.NotContains(t, page.Transactions[0], "gasPrice")
}

func TestIdxDocument(t *testing.T) {
	st, _, _ := idxStore(t)
	raw := idxResult(t, idxServer(t, st), discoverMethod, "")
	assert.Empty(t, checkDocument([]byte(raw)))
	var doc readDocument
	require.NoError(t, json.Unmarshal([]byte(raw), &doc))
	params := map[string][]string{}
	for _, m := range doc.Methods {
		if len(m.Name) < 4 || m.Name[:4] != "idx_" {
			continue
		}
		params[m.Name] = []string{}
		for _, p := range m.Params {
			params[m.Name] = append(params[m.Name], p.Name)
			// A null optional param counts as left out.
			if !p.Required {
				assert.Contains(t, p.Schema["anyOf"], map[string]any{"type": "null"}, "%s %s", m.Name, p.Name)
			}
		}
	}
	assert.Equal(t, map[string][]string{
		"idx_getLatestHeight":  {},
		"idx_getBlock":         {"number", "hash", "timestamp", "fullTransactions"},
		"idx_getTransaction":   {"hash"},
		"idx_getReceipt":       {"hash"},
		"idx_listTransactions": {"address", "after", "limit"},

		"idx_countTransactions":        {},
		"idx_getBalance":               {"address", "block"},
		"idx_listBlocks":               {"fromTimestamp", "toTimestamp", "after", "limit"},
		"idx_listBalanceHistory":       {"address", "fromBlock", "toBlock", "after", "limit"},
		"idx_getContractCreation":      {"address"},
		"idx_listContracts":            {"creator", "after", "limit"},
		"idx_listInternalTransactions": {"txHash", "after", "limit"},
		"idx_listExecutionCalls":       {"address", "fromBlock", "toBlock", "after", "limit"},
		"idx_getExecutionAccount":      {"address"},
		"idx_getExecutionStorage":      {"address", "slot"},
		"idx_getExecutionCode":         {"address"},

		"idx_getERC20Transfer":          {"txHash", "logIndex"},
		"idx_listERC20Transfers":        {"token", "from", "to", "after", "limit"},
		"idx_getERC721Transfer":         {"txHash", "logIndex"},
		"idx_listERC721Transfers":       {"token", "from", "to", "after", "limit"},
		"idx_getERC721Owner":            {"token", "tokenId"},
		"idx_getSetCodeAuthorization":   {"txHash", "authorizationIndex"},
		"idx_listSetCodeAuthorizations": {"txHash", "target", "authority", "after", "limit"},
		"idx_getSetCodeInfo":            {"address"},
		"idx_listSetCodeTransactions":   {"blockNumber", "after", "limit"},
		"idx_setContractABI":            {"address", "abi"},
		"idx_getContractABI":            {"address"},
		"idx_deleteContractABI":         {"address"},
		"idx_decodeLog":                 {"address", "topics", "data"},
	}, params)
}
