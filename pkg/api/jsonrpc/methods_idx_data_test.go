package jsonrpc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/0xmhha/indexer-go/internal/features/address"
	"github.com/0xmhha/indexer-go/internal/features/balance"
	"github.com/0xmhha/indexer-go/pkg/core/model"
	"github.com/0xmhha/indexer-go/pkg/core/port"
	"github.com/0xmhha/indexer-go/pkg/storage"
)

var (
	dataAddress = common.HexToAddress("0x00000000000000000000000000000000000000a1")
	dataCreator = common.HexToAddress("0x00000000000000000000000000000000000000c1")
)

// dataStore holds blocks 1 to 5 at the times 100 to 500, block 2 with a
// transaction, five balance snapshots of dataAddress and three contracts of
// dataCreator, with the features that write them complete.
func dataStore(t *testing.T) *storage.PebbleStorage {
	t.Helper()
	st, err := storage.NewPebbleStorage(storage.DefaultConfig(t.TempDir()))
	require.NoError(t, err)
	t.Cleanup(func() { _ = st.Close() })
	ctx := context.Background()
	for n := uint64(1); n <= 5; n++ {
		b := &model.Block{Number: n, Hash: common.Hash{byte(n)}, ParentHash: common.Hash{byte(n - 1)}, Time: n * 100}
		if n == 2 {
			b.Transactions = []*model.Transaction{{Hash: common.Hash{0xaa}, From: dataAddress, To: &dataCreator,
				Value: big.NewInt(1), BlockNumber: n, BlockHash: b.Hash}}
		}
		require.NoError(t, st.SetBlock(ctx, b))
		require.NoError(t, st.SetLatestHeight(ctx, n))
	}
	require.NoError(t, st.SetBalance(ctx, dataAddress, 1, big.NewInt(100)))
	for n, delta := range []int64{-40, 0, 7, -67} {
		require.NoError(t, st.UpdateBalance(ctx, dataAddress, uint64(n+2), big.NewInt(delta), common.Hash{byte(n + 2)}))
	}
	for n := uint64(2); n <= 4; n++ {
		require.NoError(t, st.SaveContractCreation(ctx, &port.ContractCreation{
			ContractAddress: common.Address{byte(n)}, Creator: dataCreator, TransactionHash: common.Hash{byte(n)},
			BlockNumber: n, Timestamp: n * 100, BytecodeSize: int(n) * 16}))
	}
	for _, name := range []string{address.Name, balance.Name} {
		require.NoError(t, st.SetFeatureState(ctx, name, port.FeatureState{Active: true}))
	}
	return st
}

// idxPages follows the pages of a list to the end and returns its elements.
func idxPages(t *testing.T, s *Server, method, member, params string, limit int) []map[string]any {
	t.Helper()
	var all []map[string]any
	after := "null"
	for range 1000 {
		var page map[string]json.RawMessage
		require.NoError(t, json.Unmarshal([]byte(idxResult(t, s, method,
			fmt.Sprintf(`{%s,"limit":%d,"after":%s}`, params, limit, after))), &page))
		require.Len(t, page, 2)
		var items []map[string]any
		require.NoError(t, json.Unmarshal(page[member], &items), "%s", page[member])
		require.NotNil(t, items)
		require.LessOrEqual(t, len(items), limit)
		all = append(all, items...)
		after = string(page["nextCursor"])
		if after == "null" {
			return all
		}
	}
	t.Fatal("the list does not end")
	return nil
}

func column(items []map[string]any, name string) []any {
	out := make([]any, len(items))
	for i, item := range items {
		out[i] = item[name]
	}
	return out
}

func TestIdxCountTransactions(t *testing.T) {
	s := idxServer(t, dataStore(t))
	assert.JSONEq(t, `"0x1"`, idxResult(t, s, "idx_countTransactions", ""))
	assert.True(t, s.Statistics(ProtocolV2)["idx_countTransactions"])
}

func TestIdxListBlocks(t *testing.T) {
	s := idxServer(t, dataStore(t))
	for _, limit := range []int{1, 2, 3, 100} {
		blocks := idxPages(t, s, "idx_listBlocks", "blocks", `"fromTimestamp":"0xc8","toTimestamp":"0x190"`, limit)
		assert.Equal(t, []any{"0x2", "0x3", "0x4"}, column(blocks, "number"), "limit %d", limit)
		assert.Equal(t, []any{common.Hash{0xaa}.Hex()}, blocks[0]["transactions"])
	}
	assert.Empty(t, idxPages(t, s, "idx_listBlocks", "blocks", `"fromTimestamp":"0x1f5","toTimestamp":"0x200"`, 2))
}

// A block indexed before the time index existed has no entry in it: a range
// that may hold such a block is not answered.
func TestIdxListBlocksWithoutTimeEntries(t *testing.T) {
	st := dataStore(t)
	ctx := context.Background()
	for n := uint64(1); n <= 2; n++ {
		require.NoError(t, st.Delete(ctx, storage.BlockTimestampKey(n*100, n)))
	}
	s := idxServer(t, st)
	for _, from := range []uint64{0, 100, 299} {
		_, rpcErr := idxCall(t, s, "idx_listBlocks", fmt.Sprintf(`{"fromTimestamp":"0x%x","toTimestamp":"0x1f4"}`, from))
		require.NotNil(t, rpcErr, "from %d", from)
		assert.Equal(t, IndexIncomplete, rpcErr.Code)
		assert.Equal(t, map[string]interface{}{"feature": "time.index"}, rpcErr.Data)
	}
	blocks := idxPages(t, s, "idx_listBlocks", "blocks", `"fromTimestamp":"0x12c","toTimestamp":"0x1f4"`, 2)
	assert.Equal(t, []any{"0x3", "0x4", "0x5"}, column(blocks, "number"))
}

func TestIdxListBalanceHistory(t *testing.T) {
	s := idxServer(t, dataStore(t))
	addr := fmt.Sprintf(`"address":%q`, dataAddress.Hex())
	for _, limit := range []int{1, 2, 100} {
		entries := idxPages(t, s, "idx_listBalanceHistory", "entries", addr, limit)
		assert.Equal(t, []any{"0x1", "0x2", "0x3", "0x4", "0x5"}, column(entries, "blockNumber"), "limit %d", limit)
		assert.Equal(t, []any{"0x64", "0x3c", "0x3c", "0x43", "0x0"}, column(entries, "balance"))
		assert.Equal(t, []any{"0x64", "-0x28", "0x0", "0x7", "-0x43"}, column(entries, "delta"))
		assert.Equal(t, []any{nil, common.Hash{2}.Hex(), common.Hash{3}.Hex(), common.Hash{4}.Hex(), common.Hash{5}.Hex()},
			column(entries, "transactionHash"))
	}
	entries := idxPages(t, s, "idx_listBalanceHistory", "entries", addr+`,"fromBlock":"0x2","toBlock":"0x3"`, 1)
	assert.Equal(t, []any{"0x2", "0x3"}, column(entries, "blockNumber"))
}

func TestIdxGetContractCreation(t *testing.T) {
	s := idxServer(t, dataStore(t))
	got := idxResult(t, s, "idx_getContractCreation", fmt.Sprintf(`{"address":%q}`, common.Address{2}.Hex()))
	assert.JSONEq(t, fmt.Sprintf(`{"contractAddress":"0x0200000000000000000000000000000000000000",
		"creator":"0x00000000000000000000000000000000000000c1","transactionHash":%q,
		"blockNumber":"0x2","timestamp":"0xc8","initCodeSize":"0x20"}`, common.Hash{2}.Hex()), got)
	assert.Equal(t, "null", idxResult(t, s, "idx_getContractCreation", fmt.Sprintf(`{"address":%q}`, common.Address{9}.Hex())))
}

func TestIdxListContracts(t *testing.T) {
	s := idxServer(t, dataStore(t))
	for _, limit := range []int{1, 2, 3, 100} {
		contracts := idxPages(t, s, "idx_listContracts", "contracts", fmt.Sprintf(`"creator":%q`, dataCreator.Hex()), limit)
		assert.Equal(t, []any{"0x2", "0x3", "0x4"}, column(contracts, "blockNumber"), "limit %d", limit)
		assert.Equal(t, []any{"0x20", "0x30", "0x40"}, column(contracts, "initCodeSize"))
	}
	assert.Empty(t, idxPages(t, s, "idx_listContracts", "contracts", fmt.Sprintf(`"creator":%q`, common.Address{9}.Hex()), 2))
}

// recordStore is a store whose contract records cannot be read.
type recordStore struct {
	*storage.PebbleStorage
	err error
}

func (s recordStore) GetContractCreation(context.Context, common.Address) (*port.ContractCreation, error) {
	return nil, s.err
}

// A contract is never left out of a page: a record that cannot be read fails
// the page.
func TestIdxListContractsWithAnUnreadableRecord(t *testing.T) {
	params := fmt.Sprintf(`{"creator":%q}`, dataCreator.Hex())
	for name, err := range map[string]error{"missing": port.ErrNotFound, "failing": errors.New("disk")} {
		s := idxServer(t, recordStore{dataStore(t), err})
		result, rpcErr := idxCall(t, s, "idx_listContracts", params)
		require.NotNil(t, rpcErr, "%s: %s", name, result)
		assert.Equal(t, InternalError, rpcErr.Code, name)
	}
}

func TestIdxDataRefusals(t *testing.T) {
	st := dataStore(t)
	s := idxServer(t, st)
	addr := fmt.Sprintf(`"address":%q`, dataAddress.Hex())
	creator := fmt.Sprintf(`"creator":%q`, dataCreator.Hex())
	for _, tc := range []struct{ method, params string }{
		{"idx_listBlocks", `{}`},
		{"idx_listBlocks", `{"fromTimestamp":"0x1"}`},
		{"idx_listBlocks", `{"toTimestamp":"0x1"}`},
		{"idx_listBlocks", `{"fromTimestamp":"0x2","toTimestamp":"0x1"}`},
		{"idx_listBlocks", `{"fromTimestamp":100,"toTimestamp":"0x1"}`},
		{"idx_listBlocks", `{"fromTimestamp":"0x1","toTimestamp":"0x2","limit":0}`},
		{"idx_listBlocks", `{"fromTimestamp":"0x1","toTimestamp":"0x2","limit":101}`},
		{"idx_listBlocks", `{"fromTimestamp":"0x1","toTimestamp":"0x2","after":""}`},
		{"idx_listBlocks", `{"fromTimestamp":"0x1","toTimestamp":"0x2","after":"!"}`},
		{"idx_listBalanceHistory", `{}`},
		{"idx_listBalanceHistory", `{` + addr + `,"fromBlock":"0x3","toBlock":"0x2"}`},
		{"idx_listBalanceHistory", `{` + addr + `,"fromBlock":3}`},
		{"idx_listBalanceHistory", `{` + addr + `,"toBlock":"latest"}`},
		{"idx_listBalanceHistory", `{` + addr + `,"limit":101}`},
		{"idx_listBalanceHistory", `{` + addr + `,"after":"!"}`},
		{"idx_getContractCreation", `{}`},
		{"idx_getContractCreation", `{"address":"0x1"}`},
		{"idx_listContracts", `{}`},
		{"idx_listContracts", `{` + creator + `,"limit":101}`},
		{"idx_listContracts", `{` + creator + `,"after":"!"}`},
	} {
		_, rpcErr := idxCall(t, s, tc.method, tc.params)
		if assert.NotNil(t, rpcErr, "%s %s", tc.method, tc.params) {
			assert.Equal(t, InvalidParams, rpcErr.Code, "%s %s: %s", tc.method, tc.params, rpcErr.Message)
		}
	}

	ctx := context.Background()
	require.NoError(t, st.SetFeatureState(ctx, balance.Name, port.FeatureState{Active: true, Gap: &port.BlockRange{To: 2}}))
	require.NoError(t, st.SetFeatureState(ctx, address.Name, port.FeatureState{}))
	for _, tc := range []struct{ method, params, feature string }{
		{"idx_listBalanceHistory", `{` + addr + `}`, balance.Name},
		{"idx_getContractCreation", `{` + addr + `}`, address.Name},
		{"idx_listContracts", `{` + creator + `}`, address.Name},
	} {
		_, rpcErr := idxCall(t, s, tc.method, tc.params)
		if assert.NotNil(t, rpcErr, tc.method) {
			assert.Equal(t, IndexIncomplete, rpcErr.Code, tc.method)
			assert.Equal(t, map[string]interface{}{"feature": tc.feature}, rpcErr.Data, tc.method)
		}
	}
}

// Blocks of one second are ordered by height, so the first second of the time
// index is complete only when the block below its first one is older.
func TestIdxListBlocksOfASecondPartlyIndexed(t *testing.T) {
	st := dataStore(t)
	ctx := context.Background()
	require.NoError(t, st.SetBlock(ctx, &model.Block{Number: 6, Hash: common.Hash{6}, Time: 600}))
	require.NoError(t, st.SetBlock(ctx, &model.Block{Number: 7, Hash: common.Hash{7}, Time: 600}))
	require.NoError(t, st.SetLatestHeight(ctx, 7))
	for n := uint64(1); n <= 6; n++ {
		require.NoError(t, st.Delete(ctx, storage.BlockTimestampKey(n*100, n)))
	}
	s := idxServer(t, st)
	_, rpcErr := idxCall(t, s, "idx_listBlocks", `{"fromTimestamp":"0x258","toTimestamp":"0x258"}`)
	require.NotNil(t, rpcErr)
	assert.Equal(t, IndexIncomplete, rpcErr.Code)
	assert.Empty(t, idxPages(t, s, "idx_listBlocks", "blocks", `"fromTimestamp":"0x259","toTimestamp":"0x300"`, 2))
}

// A cursor is good only for the params that select the list it was made for.
func TestIdxCursorOfAnotherList(t *testing.T) {
	s := idxServer(t, dataStore(t))
	next := func(method, params string) string {
		var page map[string]json.RawMessage
		require.NoError(t, json.Unmarshal([]byte(idxResult(t, s, method, "{"+params+`,"limit":1}`)), &page))
		require.NotEqual(t, "null", string(page["nextCursor"]), method)
		return string(page["nextCursor"])
	}
	addr := fmt.Sprintf(`"address":%q`, dataAddress.Hex())
	creator := fmt.Sprintf(`"creator":%q`, dataCreator.Hex())
	blocks := `"fromTimestamp":"0xc8","toTimestamp":"0x190"`
	for _, tc := range []struct {
		method, made string
		others       []string
	}{
		{"idx_listBlocks", blocks, []string{`"fromTimestamp":"0x64","toTimestamp":"0x190"`, `"fromTimestamp":"0xc8","toTimestamp":"0x1f4"`}},
		{"idx_listBalanceHistory", addr, []string{fmt.Sprintf(`"address":%q`, dataCreator.Hex()), addr + `,"fromBlock":"0x3"`, addr + `,"toBlock":"0x4"`}},
		{"idx_listContracts", creator, []string{fmt.Sprintf(`"creator":%q`, dataAddress.Hex())}},
	} {
		after := next(tc.method, tc.made)
		// The limit does not select the list.
		idxResult(t, s, tc.method, "{"+tc.made+`,"limit":2,"after":`+after+"}")
		for _, other := range tc.others {
			result, rpcErr := idxCall(t, s, tc.method, "{"+other+`,"after":`+after+"}")
			if assert.NotNil(t, rpcErr, "%s %s answered %s", tc.method, other, result) {
				assert.Equal(t, InvalidParams, rpcErr.Code, "%s %s", tc.method, other)
			}
		}
	}
}
