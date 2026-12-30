package jsonrpc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"strings"
	"testing"
	"time"

	"github.com/ethereum/go-ethereum/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/0xmhha/indexer-go/internal/api/middleware"
	"github.com/0xmhha/indexer-go/internal/features/aa"
	"github.com/0xmhha/indexer-go/internal/features/token"
	"github.com/0xmhha/indexer-go/pkg/core/model"
	"github.com/0xmhha/indexer-go/pkg/core/port"
	"github.com/0xmhha/indexer-go/pkg/storage"
)

var (
	assetToken  = common.HexToAddress("0x00000000000000000000000000000000000000e2")
	assetNFT    = common.HexToAddress("0x00000000000000000000000000000000000000e7")
	assetAlice  = common.HexToAddress("0x00000000000000000000000000000000000000a1")
	assetBob    = common.HexToAddress("0x00000000000000000000000000000000000000b2")
	assetTarget = common.HexToAddress("0x00000000000000000000000000000000000000d3")
	// assetBig does not fit 64 bits.
	assetBig, _ = new(big.Int).SetString("123456789012345678901234567890", 10)
)

// assetSetCodeTx is the hash of set code transaction i of block 3.
func assetSetCodeTx(i int) common.Hash { return common.Hash{0x70, byte(i)} }

// assetStore holds blocks 1 to 3. Block 3 has a plain transaction and three
// set code transactions of two authorizations each. assetToken and assetNFT
// have transfers; token 1 ends at assetBob and token 2 is burned.
func assetStore(t *testing.T) *storage.PebbleStorage {
	t.Helper()
	st, err := storage.NewPebbleStorage(storage.DefaultConfig(t.TempDir()))
	require.NoError(t, err)
	t.Cleanup(func() { _ = st.Close() })
	ctx := context.Background()
	for n := uint64(1); n <= 3; n++ {
		b := &model.Block{Number: n, Hash: common.Hash{byte(n)}, ParentHash: common.Hash{byte(n - 1)}, Time: n * 100}
		if n == 3 {
			b.Transactions = []*model.Transaction{{Hash: common.Hash{0x60}, From: assetAlice, To: &assetBob,
				Value: big.NewInt(1), BlockNumber: n, BlockHash: b.Hash}}
			for i := range 3 {
				auth := model.SetCodeAuthorization{ChainID: big.NewInt(1), Address: assetTarget, Nonce: uint64(i),
					R: big.NewInt(1), S: big.NewInt(2)}
				b.Transactions = append(b.Transactions, &model.Transaction{Type: 4, Hash: assetSetCodeTx(i), From: assetAlice,
					To: &assetBob, Value: new(big.Int), BlockNumber: n, BlockHash: b.Hash,
					AuthList: []model.SetCodeAuthorization{auth, auth}})
				for j := range 2 {
					record := &port.SetCodeAuthorizationRecord{TxHash: assetSetCodeTx(i), BlockNumber: n, BlockHash: b.Hash,
						TxIndex: uint64(i + 1), AuthIndex: j, TargetAddress: assetTarget, AuthorityAddress: assetBob,
						ChainID: big.NewInt(1), Nonce: uint64(i), YParity: 1, R: big.NewInt(1), S: big.NewInt(2),
						Applied: true, Timestamp: time.Unix(300, 0).UTC()}
					if j == 1 {
						record.AuthorityAddress, record.Applied, record.Error = common.Address{}, false, port.SetCodeErrRecoveryFailed
					}
					require.NoError(t, st.SaveSetCodeAuthorization(ctx, record))
				}
			}
		}
		require.NoError(t, st.SetBlock(ctx, b))
		require.NoError(t, st.SetLatestHeight(ctx, n))
	}
	target := assetTarget
	require.NoError(t, st.UpdateAddressDelegationState(ctx, &port.AddressDelegationState{Address: assetBob,
		HasDelegation: true, DelegationTarget: &target, LastUpdatedBlock: 3}))
	require.NoError(t, st.IncrementSetCodeStats(ctx, assetBob, false, true, 3))
	for i := range uint(3) {
		require.NoError(t, st.SaveERC20Transfer(ctx, &port.ERC20Transfer{ContractAddress: assetToken, From: assetAlice, To: assetBob,
			Value: assetBig, TransactionHash: common.Hash{0x20, byte(i)}, BlockNumber: uint64(i) + 1, LogIndex: i, Timestamp: (uint64(i) + 1) * 100}))
	}
	for i, tr := range []struct {
		from, to common.Address
		id       int64
	}{{common.Address{}, assetAlice, 1}, {assetAlice, assetBob, 1}, {common.Address{}, assetAlice, 2}, {assetAlice, common.Address{}, 2}} {
		require.NoError(t, st.SaveERC721Transfer(ctx, &port.ERC721Transfer{ContractAddress: assetNFT, From: tr.from, To: tr.to,
			TokenId: big.NewInt(tr.id), TransactionHash: common.Hash{0x72, byte(i)}, BlockNumber: 2, LogIndex: uint(i), Timestamp: 200}))
	}
	for _, name := range []string{token.TransfersName, aa.EIP7702} {
		require.NoError(t, st.SetFeatureState(ctx, name, port.FeatureState{Active: true}))
	}
	return st
}

func TestIdxTransfers(t *testing.T) {
	s := idxServer(t, assetStore(t))
	got := idxResult(t, s, "idx_getERC20Transfer", fmt.Sprintf(`{"txHash":%q,"logIndex":"0x1"}`, common.Hash{0x20, 1}.Hex()))
	assert.JSONEq(t, fmt.Sprintf(`{"token":%q,"from":%q,"to":%q,"value":"0x%x","transactionHash":%q,
		"blockNumber":"0x2","logIndex":"0x1","timestamp":"0xc8"}`,
		LowerAddress(assetToken), LowerAddress(assetAlice), LowerAddress(assetBob), assetBig, common.Hash{0x20, 1}.Hex()), got)
	got = idxResult(t, s, "idx_getERC721Transfer", fmt.Sprintf(`{"txHash":%q,"logIndex":"0x1"}`, common.Hash{0x72, 1}.Hex()))
	assert.JSONEq(t, fmt.Sprintf(`{"token":%q,"from":%q,"to":%q,"tokenId":"0x1","transactionHash":%q,
		"blockNumber":"0x2","logIndex":"0x1","timestamp":"0xc8"}`,
		LowerAddress(assetNFT), LowerAddress(assetAlice), LowerAddress(assetBob), common.Hash{0x72, 1}.Hex()), got)
	for _, method := range []string{"idx_getERC20Transfer", "idx_getERC721Transfer"} {
		for _, logIndex := range []string{"0x9", "0xffffffffffffffff"} {
			assert.Equal(t, "null", idxResult(t, s, method,
				fmt.Sprintf(`{"txHash":%q,"logIndex":%q}`, common.Hash{0x20, 1}.Hex(), logIndex)), method)
		}
	}

	for _, limit := range []int{1, 2, 100} {
		for _, selector := range []string{
			fmt.Sprintf(`"token":%q`, assetToken), fmt.Sprintf(`"from":%q`, assetAlice), fmt.Sprintf(`"to":%q`, assetBob),
		} {
			items := idxPages(t, s, "idx_listERC20Transfers", "transfers", selector, limit)
			assert.Equal(t, []any{"0x1", "0x2", "0x3"}, column(items, "blockNumber"), "%s %d", selector, limit)
		}
		items := idxPages(t, s, "idx_listERC721Transfers", "transfers", fmt.Sprintf(`"token":%q`, assetNFT), limit)
		assert.Equal(t, []any{"0x0", "0x1", "0x2", "0x3"}, column(items, "logIndex"))
		items = idxPages(t, s, "idx_listERC721Transfers", "transfers", fmt.Sprintf(`"from":%q`, assetAlice), limit)
		assert.Equal(t, []any{"0x1", "0x3"}, column(items, "logIndex"))
		items = idxPages(t, s, "idx_listERC721Transfers", "transfers", fmt.Sprintf(`"to":%q`, assetBob), limit)
		assert.Equal(t, []any{"0x1"}, column(items, "logIndex"))
	}
	assert.Empty(t, idxPages(t, s, "idx_listERC20Transfers", "transfers", fmt.Sprintf(`"token":%q`, assetNFT), 2))

	owner := func(tokenID string) string {
		return idxResult(t, s, "idx_getERC721Owner", fmt.Sprintf(`{"token":%q,"tokenId":%q}`, assetNFT, tokenID))
	}
	assert.Equal(t, `"`+LowerAddress(assetBob)+`"`, owner("0x1"))
	assert.Equal(t, `"0x0000000000000000000000000000000000000000"`, owner("0x2"), "a burned token")
	assert.Equal(t, "null", owner("0x3"), "a token never transferred")
	assert.Equal(t, "null", owner("0x"+strings.Repeat("f", 64)), "the largest id")
}

func TestIdxSetCode(t *testing.T) {
	s := idxServer(t, assetStore(t))
	tx := assetSetCodeTx(0).Hex()
	record := func(index, authority, reason string) string {
		return fmt.Sprintf(`{"transactionHash":%q,"blockNumber":"0x3","blockHash":%q,"transactionIndex":"0x1",
			"authorizationIndex":%q,"chainId":"0x1","address":%q,"nonce":"0x0","yParity":"0x1","r":"0x1","s":"0x2",
			"authority":%s,"error":%s,"timestamp":"0x12c"}`,
			tx, common.Hash{3}.Hex(), index, LowerAddress(assetTarget), authority, reason)
	}
	assert.JSONEq(t, record("0x0", `"`+LowerAddress(assetBob)+`"`, "null"),
		idxResult(t, s, "idx_getSetCodeAuthorization", fmt.Sprintf(`{"txHash":%q,"authorizationIndex":"0x0"}`, tx)))
	assert.JSONEq(t, record("0x1", "null", `"recovery_failed"`),
		idxResult(t, s, "idx_getSetCodeAuthorization", fmt.Sprintf(`{"txHash":%q,"authorizationIndex":"0x1"}`, tx)))
	for _, index := range []string{"0x2", "0xffffffffffffffff"} {
		assert.Equal(t, "null", idxResult(t, s, "idx_getSetCodeAuthorization",
			fmt.Sprintf(`{"txHash":%q,"authorizationIndex":%q}`, tx, index)))
	}

	for _, limit := range []int{1, 2, 100} {
		items := idxPages(t, s, "idx_listSetCodeAuthorizations", "authorizations", fmt.Sprintf(`"txHash":%q`, tx), limit)
		assert.Equal(t, []any{"0x0", "0x1"}, column(items, "authorizationIndex"), "limit %d", limit)
		items = idxPages(t, s, "idx_listSetCodeAuthorizations", "authorizations", fmt.Sprintf(`"target":%q`, assetTarget), limit)
		assert.Equal(t, []any{"0x3", "0x3", "0x2", "0x2", "0x1", "0x1"}, column(items, "transactionIndex"), "newest first")
		items = idxPages(t, s, "idx_listSetCodeAuthorizations", "authorizations", fmt.Sprintf(`"authority":%q`, assetBob), limit)
		assert.Equal(t, []any{"0x3", "0x2", "0x1"}, column(items, "transactionIndex"))
		items = idxPages(t, s, "idx_listSetCodeTransactions", "transactions", `"blockNumber":"0x3"`, limit)
		assert.Equal(t, []any{assetSetCodeTx(0).Hex(), assetSetCodeTx(1).Hex(), assetSetCodeTx(2).Hex()}, column(items, "hash"))
		assert.Equal(t, []any{"0x1", "0x2", "0x3"}, column(items, "transactionIndex"))
	}
	// A transaction without authorizations and an unknown one have none.
	for _, hash := range []common.Hash{{0x60}, {0xde, 0xad}} {
		assert.Empty(t, idxPages(t, s, "idx_listSetCodeAuthorizations", "authorizations",
			fmt.Sprintf(`"txHash":%q`, hash.Hex()), 2))
	}
	assert.Empty(t, idxPages(t, s, "idx_listSetCodeTransactions", "transactions", `"blockNumber":"0x1"`, 2))

	assert.JSONEq(t, fmt.Sprintf(`{"address":%q,"asTargetCount":0,"asAuthorityCount":1,
		"lastActivityBlock":"0x3"}`, LowerAddress(assetBob)),
		idxResult(t, s, "idx_getSetCodeInfo", fmt.Sprintf(`{"address":%q}`, assetBob)))
	assert.JSONEq(t, fmt.Sprintf(`{"address":%q,"asTargetCount":0,"asAuthorityCount":0,
		"lastActivityBlock":null}`, LowerAddress(assetNFT)),
		idxResult(t, s, "idx_getSetCodeInfo", fmt.Sprintf(`{"address":%q}`, assetNFT)))
}

const assetABI = `[
 {"type":"event","name":"Transfer","inputs":[{"name":"from","type":"address","indexed":true},
  {"name":"to","type":"address","indexed":true},{"name":"value","type":"uint256","indexed":false}]},
 {"type":"event","name":"Note","inputs":[{"name":"label","type":"string","indexed":true},
  {"name":"pair","type":"tuple","indexed":true,"components":[{"name":"a","type":"uint8"}]},
  {"name":"delta","type":"int64","indexed":false},{"name":"tag","type":"bytes4","indexed":false},
  {"name":"blob","type":"bytes","indexed":false},{"name":"ok","type":"bool","indexed":false},
  {"name":"list","type":"tuple[]","indexed":false,"components":[{"name":"who","type":"address"},{"name":"n","type":"uint8"}]}]},
 {"type":"function","name":"transfer","stateMutability":"nonpayable",
  "inputs":[{"name":"to","type":"address"},{"name":"value","type":"uint256"}],"outputs":[]}]`

func abiCall(t *testing.T, s *Server, method, params string) (json.RawMessage, *Error) {
	t.Helper()
	w := serve(s.V2(), keyContext("abi", middleware.ScopeAdminABI), rpcCall(method, params))
	var resp struct {
		Result json.RawMessage `json:"result"`
		Error  *Error          `json:"error"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp), w.Body.String())
	return resp.Result, resp.Error
}

func setAssetABI(t *testing.T, s *Server, address common.Address, text string) {
	t.Helper()
	quoted, err := json.Marshal(text)
	require.NoError(t, err)
	result, rpcErr := abiCall(t, s, "idx_setContractABI", fmt.Sprintf(`{"address":%q,"abi":%s}`, address, quoted))
	require.Nil(t, rpcErr)
	require.JSONEq(t, "true", string(result))
}

func TestIdxContractABI(t *testing.T) {
	s := idxServer(t, assetStore(t))
	get := fmt.Sprintf(`{"address":%q}`, assetToken)
	assert.Equal(t, "null", idxResult(t, s, "idx_getContractABI", get))

	setAssetABI(t, s, assetToken, `[]`)
	setAssetABI(t, s, assetToken, assetABI) // replaces
	var got struct {
		Address   string           `json:"address"`
		ABI       []map[string]any `json:"abi"`
		Events    []map[string]any `json:"events"`
		Functions []map[string]any `json:"functions"`
	}
	require.NoError(t, json.Unmarshal([]byte(idxResult(t, s, "idx_getContractABI", get)), &got))
	assert.Equal(t, LowerAddress(assetToken), got.Address)
	assert.Len(t, got.ABI, 3)
	assert.Equal(t, []any{"Note(string,(uint8),int64,bytes4,bytes,bool,(address,uint8)[])",
		"Transfer(address,address,uint256)"}, column(got.Events, "signature"))
	assert.Equal(t, port.ERC20TransferTopic, got.Events[1]["topic"])
	assert.Equal(t, []map[string]any{{"name": "transfer", "signature": "transfer(address,uint256)", "selector": "0xa9059cbb"}},
		got.Functions)

	for range 2 { // deleting an absent ABI is not an error
		result, rpcErr := abiCall(t, s, "idx_deleteContractABI", get)
		require.Nil(t, rpcErr)
		assert.JSONEq(t, "true", string(result))
	}
	assert.Equal(t, "null", idxResult(t, s, "idx_getContractABI", get))
}

func TestIdxDecodeLog(t *testing.T) {
	s := idxServer(t, assetStore(t))
	word := func(n int64) string { return fmt.Sprintf("%064x", n) }
	topicOf := func(a common.Address) string { return common.BytesToHash(a.Bytes()).Hex() }
	transfer := fmt.Sprintf(`{"address":%q,"topics":[%q,%q,%q],"data":"0x%064x"}`,
		assetToken, port.ERC20TransferTopic, topicOf(assetAlice), topicOf(assetBob), assetBig)
	assert.Equal(t, "null", idxResult(t, s, "idx_decodeLog", transfer), "no ABI")

	setAssetABI(t, s, assetToken, assetABI)
	assert.JSONEq(t, fmt.Sprintf(`{"name":"Transfer","signature":"Transfer(address,address,uint256)","args":[
		{"name":"from","type":"address","indexed":true,"hashed":false,"value":%q},
		{"name":"to","type":"address","indexed":true,"hashed":false,"value":%q},
		{"name":"value","type":"uint256","indexed":false,"hashed":false,"value":"0x%x"}]}`,
		LowerAddress(assetAlice), LowerAddress(assetBob), assetBig), idxResult(t, s, "idx_decodeLog", transfer))

	var note struct {
		Events []struct{ Signature, Topic string }
	}
	require.NoError(t, json.Unmarshal([]byte(idxResult(t, s, "idx_getContractABI",
		fmt.Sprintf(`{"address":%q}`, assetToken))), &note))
	label, pair := common.Hash{0x11}, common.Hash{0x22}
	// delta -5, tag 0xdeadbeef, blob at 0xa0, ok, list at 0xe0; blob "ab"; list [(alice, 7)].
	data := "0x" + strings.Repeat("f", 62) + "fb" + "deadbeef" + strings.Repeat("0", 56) + word(0xa0) + word(1) + word(0xe0) +
		word(2) + "6162" + strings.Repeat("0", 60) + word(1) + strings.TrimPrefix(topicOf(assetAlice), "0x") + word(7)
	got := idxResult(t, s, "idx_decodeLog", fmt.Sprintf(`{"address":%q,"topics":[%q,%q,%q],"data":%q}`,
		assetToken, note.Events[0].Topic, label.Hex(), pair.Hex(), data))
	assert.JSONEq(t, fmt.Sprintf(`{"name":"Note","signature":%q,"args":[
		{"name":"label","type":"string","indexed":true,"hashed":true,"value":%q},
		{"name":"pair","type":"(uint8)","indexed":true,"hashed":true,"value":%q},
		{"name":"delta","type":"int64","indexed":false,"hashed":false,"value":"-0x5"},
		{"name":"tag","type":"bytes4","indexed":false,"hashed":false,"value":"0xdeadbeef"},
		{"name":"blob","type":"bytes","indexed":false,"hashed":false,"value":"0x6162"},
		{"name":"ok","type":"bool","indexed":false,"hashed":false,"value":true},
		{"name":"list","type":"(address,uint8)[]","indexed":false,"hashed":false,"value":[[%q,"0x7"]]}]}`,
		note.Events[0].Signature, label.Hex(), pair.Hex(), LowerAddress(assetAlice)), got)

	for name, params := range map[string]string{
		"unknown event": fmt.Sprintf(`{"address":%q,"topics":[%q]}`, assetToken, common.Hash{9}.Hex()),
		"no topic":      fmt.Sprintf(`{"address":%q,"topics":[]}`, assetToken),
	} {
		assert.Equal(t, "null", idxResult(t, s, "idx_decodeLog", params), name)
	}
	for name, params := range map[string]string{
		"a topic too few": fmt.Sprintf(`{"address":%q,"topics":[%q,%q],"data":"0x%s"}`,
			assetToken, port.ERC20TransferTopic, topicOf(assetAlice), word(1)),
		"short data": fmt.Sprintf(`{"address":%q,"topics":[%q,%q,%q],"data":"0x01"}`,
			assetToken, port.ERC20TransferTopic, topicOf(assetAlice), topicOf(assetBob)),
		"no data": fmt.Sprintf(`{"address":%q,"topics":[%q,%q,%q]}`,
			assetToken, port.ERC20TransferTopic, topicOf(assetAlice), topicOf(assetBob)),
	} {
		_, rpcErr := idxCall(t, s, "idx_decodeLog", params)
		require.NotNil(t, rpcErr, name)
		assert.Equal(t, InvalidParams, rpcErr.Code, name)
	}
}

func TestIdxAssetRefusals(t *testing.T) {
	s := idxServer(t, assetStore(t))
	hash := fmt.Sprintf(`"txHash":%q`, common.Hash{0x20}.Hex())
	addr := fmt.Sprintf(`"token":%q`, assetToken)
	for _, tc := range []struct{ method, params string }{
		{"idx_getERC20Transfer", `{}`},
		{"idx_getERC20Transfer", `{` + hash + `}`},
		{"idx_getERC721Transfer", `{` + hash + `,"logIndex":1}`},
		{"idx_listERC20Transfers", `{}`},
		{"idx_listERC20Transfers", fmt.Sprintf(`{%s,"from":%q}`, addr, assetBob)},
		{"idx_listERC721Transfers", `{` + addr + `,"limit":0}`},
		{"idx_listERC721Transfers", `{` + addr + `,"limit":101}`},
		{"idx_listERC20Transfers", `{` + addr + `,"after":"!"}`},
		{"idx_listERC20Transfers", `{` + addr + `,"offset":1}`},
		{"idx_getERC721Owner", `{` + addr + `}`},
		{"idx_getERC721Owner", `{` + addr + `,"tokenId":"1"}`},
		{"idx_getERC721Owner", `{` + addr + `,"tokenId":"0x1` + strings.Repeat("0", 64) + `"}`},
		{"idx_getSetCodeAuthorization", `{` + hash + `}`},
		{"idx_listSetCodeAuthorizations", `{}`},
		{"idx_listSetCodeAuthorizations", fmt.Sprintf(`{%s,"target":%q}`, hash, assetBob)},
		{"idx_listSetCodeAuthorizations", `{` + hash + `,"after":"!"}`},
		{"idx_listSetCodeAuthorizations", fmt.Sprintf(`{"target":%q,"after":"!"}`, assetBob)},
		{"idx_getSetCodeInfo", `{}`},
		{"idx_listSetCodeTransactions", `{}`},
		{"idx_listSetCodeTransactions", `{"blockNumber":"latest"}`},
		{"idx_listSetCodeTransactions", `{"blockNumber":"0x3","after":"!"}`},
		{"idx_getContractABI", `{}`},
		{"idx_setContractABI", `{` + addr + `}`},
		{"idx_setContractABI", `{"address":"0x00000000000000000000000000000000000000e2"}`},
		{"idx_setContractABI", `{"address":"0x0000000000000000000000000000000000000000","abi":"[]"}`},
		{"idx_setContractABI", `{"address":"0x00000000000000000000000000000000000000e2","abi":"null"}`},
		{"idx_setContractABI", `{"address":"0x00000000000000000000000000000000000000e2","abi":"[] x"}`},
		{"idx_setContractABI", `{"address":"0x00000000000000000000000000000000000000e2","abi":"[{\"type\":\"event\",\"name\":\"E\",\"inputs\":[{\"name\":\"a\",\"type\":\"nope\"}]}]"}`},
		{"idx_setContractABI", `{"address":"0x00000000000000000000000000000000000000e2","abi":"[]` + strings.Repeat(" ", 1<<20) + `"}`},
		{"idx_deleteContractABI", `{}`},
		{"idx_decodeLog", `{"topics":[]}`},
		{"idx_decodeLog", `{"address":"0x00000000000000000000000000000000000000e2"}`},
		{"idx_decodeLog", `{"address":"0x00000000000000000000000000000000000000e2","topics":["0x1"]}`},
		{"idx_decodeLog", `{"address":"0x00000000000000000000000000000000000000e2","topics":[],"data":"12"}`},
	} {
		_, rpcErr := abiCall(t, s, tc.method, tc.params)
		if assert.NotNil(t, rpcErr, "%s %.200s", tc.method, tc.params) {
			assert.Equal(t, InvalidParams, rpcErr.Code, "%s %.200s", tc.method, tc.params)
		}
	}
	// A cursor of one list is refused by another.
	var page struct {
		NextCursor string `json:"nextCursor"`
	}
	require.NoError(t, json.Unmarshal([]byte(idxResult(t, s, "idx_listSetCodeAuthorizations",
		fmt.Sprintf(`{"txHash":%q,"limit":1}`, assetSetCodeTx(0).Hex()))), &page))
	require.NotEmpty(t, page.NextCursor)
	for _, params := range []string{
		fmt.Sprintf(`{"txHash":%q,"after":%q}`, assetSetCodeTx(1).Hex(), page.NextCursor),
		fmt.Sprintf(`{"target":%q,"after":%q}`, assetTarget, page.NextCursor),
	} {
		_, rpcErr := idxCall(t, s, "idx_listSetCodeAuthorizations", params)
		require.NotNil(t, rpcErr, params)
		assert.Equal(t, InvalidParams, rpcErr.Code, params)
	}
	// A block above the latest one is not found.
	_, rpcErr := idxCall(t, s, "idx_listSetCodeTransactions", `{"blockNumber":"0x4"}`)
	require.NotNil(t, rpcErr)
	assert.Equal(t, BlockNotFound, rpcErr.Code)
	// Setting and deleting need a key with the admin_abi scope.
	for _, method := range []string{"idx_setContractABI", "idx_deleteContractABI"} {
		_, rpcErr := idxCall(t, s, method, `{"address":"0x00000000000000000000000000000000000000e2","abi":"[]"}`)
		require.NotNil(t, rpcErr, method)
		assert.NotEqual(t, MethodNotFound, rpcErr.Code, method)
	}
}

// assetCalls is one call of every method that reads what a feature or the
// store holds.
func assetCalls() map[string]string {
	hash := fmt.Sprintf(`"txHash":%q`, assetSetCodeTx(0).Hex())
	return map[string]string{
		"idx_getERC20Transfer":          fmt.Sprintf(`{"txHash":%q,"logIndex":"0x0"}`, common.Hash{0x20}.Hex()),
		"idx_listERC20Transfers":        fmt.Sprintf(`{"token":%q}`, assetToken),
		"idx_getERC721Transfer":         fmt.Sprintf(`{"txHash":%q,"logIndex":"0x0"}`, common.Hash{0x72}.Hex()),
		"idx_listERC721Transfers":       fmt.Sprintf(`{"token":%q}`, assetNFT),
		"idx_getERC721Owner":            fmt.Sprintf(`{"token":%q,"tokenId":"0x1"}`, assetNFT),
		"idx_getSetCodeAuthorization":   `{` + hash + `,"authorizationIndex":"0x0"}`,
		"idx_listSetCodeAuthorizations": fmt.Sprintf(`{"target":%q}`, assetTarget),
		"idx_getSetCodeInfo":            fmt.Sprintf(`{"address":%q}`, assetBob),
	}
}

func TestIdxAssetFeaturesOff(t *testing.T) {
	st := assetStore(t)
	for _, name := range []string{token.TransfersName, aa.EIP7702} {
		require.NoError(t, st.SetFeatureState(context.Background(), name, port.FeatureState{}))
	}
	s := idxServer(t, st)
	for method, params := range assetCalls() {
		want := token.TransfersName
		if strings.Contains(method, "SetCode") {
			want = aa.EIP7702
		}
		_, rpcErr := idxCall(t, s, method, params)
		if assert.NotNil(t, rpcErr, method) {
			assert.Equal(t, IndexIncomplete, rpcErr.Code, method)
			assert.Equal(t, map[string]interface{}{"feature": want}, rpcErr.Data, method)
		}
	}
	// The set code transactions of a block are read from the block.
	assert.Len(t, idxPages(t, s, "idx_listSetCodeTransactions", "transactions", `"blockNumber":"0x3"`, 100), 3)
}

// brokenAssetStore fails every read the methods of these files make.
type brokenAssetStore struct{ *storage.PebbleStorage }

var errAssetRead = &port.StoreError{Cause: errors.New("secret disk path")}

func (brokenAssetStore) GetERC20Transfer(context.Context, common.Hash, uint) (*port.ERC20Transfer, error) {
	return nil, errAssetRead
}
func (brokenAssetStore) GetERC20TransfersByToken(context.Context, common.Address, port.Page) ([]*port.ERC20Transfer, string, error) {
	return nil, "", errAssetRead
}
func (brokenAssetStore) GetERC721Transfer(context.Context, common.Hash, uint) (*port.ERC721Transfer, error) {
	return nil, errAssetRead
}
func (brokenAssetStore) GetERC721TransfersByToken(context.Context, common.Address, port.Page) ([]*port.ERC721Transfer, string, error) {
	return nil, "", errAssetRead
}
func (brokenAssetStore) GetERC721Owner(context.Context, common.Address, *big.Int) (common.Address, error) {
	return common.Address{}, errAssetRead
}
func (brokenAssetStore) GetSetCodeAuthorization(context.Context, common.Hash, int) (*port.SetCodeAuthorizationRecord, error) {
	return nil, errAssetRead
}
func (brokenAssetStore) GetSetCodeAuthorizationsByTarget(context.Context, common.Address, port.Page) ([]*port.SetCodeAuthorizationRecord, string, error) {
	return nil, "", errAssetRead
}
func (brokenAssetStore) GetSetCodeAuthorizationsByTx(context.Context, common.Hash) ([]*port.SetCodeAuthorizationRecord, error) {
	return nil, errAssetRead
}
func (brokenAssetStore) GetAddressSetCodeStats(context.Context, common.Address) (*port.AddressSetCodeStats, error) {
	return nil, errAssetRead
}
func (brokenAssetStore) GetBlock(context.Context, uint64) (*model.Block, error) {
	return nil, errAssetRead
}
func (brokenAssetStore) GetABI(context.Context, common.Address) ([]byte, error) {
	return nil, errAssetRead
}
func (brokenAssetStore) SetABI(context.Context, common.Address, []byte) error { return errAssetRead }
func (brokenAssetStore) DeleteABI(context.Context, common.Address) error      { return errAssetRead }

// lossyAssetStore leaves elements out of its pages, as a store does with an
// element it cannot read.
type lossyAssetStore struct{ *storage.PebbleStorage }

func (s lossyAssetStore) GetERC20TransfersByToken(ctx context.Context, a common.Address, page port.Page) ([]*port.ERC20Transfer, string, error) {
	items, next, err := s.PebbleStorage.GetERC20TransfersByToken(ctx, a, page)
	return items[1:], next, err
}
func (s lossyAssetStore) GetSetCodeAuthorizationsByTx(ctx context.Context, h common.Hash) ([]*port.SetCodeAuthorizationRecord, error) {
	items, err := s.PebbleStorage.GetSetCodeAuthorizationsByTx(ctx, h)
	return items[:len(items)-1], err
}

func TestIdxAssetStoreFailures(t *testing.T) {
	st := assetStore(t)
	s := idxServer(t, brokenAssetStore{st})
	calls := assetCalls()
	calls["idx_listSetCodeTransactions"] = `{"blockNumber":"0x3"}`
	calls["idx_getContractABI"] = fmt.Sprintf(`{"address":%q}`, assetToken)
	calls["idx_setContractABI"] = fmt.Sprintf(`{"address":%q,"abi":"[]"}`, assetToken)
	calls["idx_deleteContractABI"] = fmt.Sprintf(`{"address":%q}`, assetToken)
	calls["idx_decodeLog"] = fmt.Sprintf(`{"address":%q,"topics":[]}`, assetToken)
	calls["idx_listSetCodeAuthorizations/tx"] = fmt.Sprintf(`{"txHash":%q}`, assetSetCodeTx(0).Hex())
	lossy := idxServer(t, lossyAssetStore{st})
	for name, server := range map[string]*Server{"failing": s, "lossy": lossy} {
		methods := calls
		if name == "lossy" {
			methods = map[string]string{
				"idx_listERC20Transfers":           fmt.Sprintf(`{"token":%q,"limit":2}`, assetToken),
				"idx_listSetCodeAuthorizations/tx": calls["idx_listSetCodeAuthorizations/tx"],
			}
		}
		for method, params := range methods {
			method, _, _ = strings.Cut(method, "/")
			result, rpcErr := abiCall(t, server, method, params)
			if assert.NotNil(t, rpcErr, "%s %s: %s", name, method, result) {
				assert.Equal(t, InternalError, rpcErr.Code, "%s %s", name, method)
				assert.NotContains(t, fmt.Sprint(rpcErr.Message, rpcErr.Data), "secret", "%s %s", name, method)
			}
		}
	}
}

// laxCursorStore takes any cursor for any list, as a store may whose cursor is
// only a position.
type laxCursorStore struct{ *storage.PebbleStorage }

func lax[T any](items []T, next string, err error) ([]T, string, error) {
	if next != "" {
		next = "k"
	}
	return items, next, err
}

func (s laxCursorStore) GetERC20TransfersByToken(ctx context.Context, a common.Address, p port.Page) ([]*port.ERC20Transfer, string, error) {
	return lax(s.PebbleStorage.GetERC20TransfersByToken(ctx, a, port.FirstPage(p.Limit)))
}
func (s laxCursorStore) GetERC20TransfersByAddress(ctx context.Context, a common.Address, from bool, p port.Page) ([]*port.ERC20Transfer, string, error) {
	return lax(s.PebbleStorage.GetERC20TransfersByAddress(ctx, a, from, port.FirstPage(p.Limit)))
}
func (s laxCursorStore) GetERC721TransfersByToken(ctx context.Context, a common.Address, p port.Page) ([]*port.ERC721Transfer, string, error) {
	return lax(s.PebbleStorage.GetERC721TransfersByToken(ctx, a, port.FirstPage(p.Limit)))
}
func (s laxCursorStore) GetERC721TransfersByAddress(ctx context.Context, a common.Address, from bool, p port.Page) ([]*port.ERC721Transfer, string, error) {
	return lax(s.PebbleStorage.GetERC721TransfersByAddress(ctx, a, from, port.FirstPage(p.Limit)))
}
func (s laxCursorStore) GetSetCodeAuthorizationsByTarget(ctx context.Context, a common.Address, p port.Page) ([]*port.SetCodeAuthorizationRecord, string, error) {
	return lax(s.PebbleStorage.GetSetCodeAuthorizationsByTarget(ctx, a, port.FirstPage(p.Limit)))
}
func (s laxCursorStore) GetSetCodeAuthorizationsByAuthority(ctx context.Context, a common.Address, p port.Page) ([]*port.SetCodeAuthorizationRecord, string, error) {
	return lax(s.PebbleStorage.GetSetCodeAuthorizationsByAuthority(ctx, a, port.FirstPage(p.Limit)))
}

// A cursor is good only with the params that made it, whatever the store takes.
func TestIdxAssetCursorsNameTheirList(t *testing.T) {
	st := assetStore(t)
	ctx := context.Background()
	// Alice also receives, and Bob sends, at the keys of the other transfers.
	for i := range uint(3) {
		require.NoError(t, st.SaveERC20Transfer(ctx, &port.ERC20Transfer{ContractAddress: assetNFT, From: assetBob, To: assetAlice,
			Value: assetBig, TransactionHash: common.Hash{0x21, byte(i)}, BlockNumber: uint64(i) + 1, LogIndex: i + 10, Timestamp: 100}))
		require.NoError(t, st.SaveERC721Transfer(ctx, &port.ERC721Transfer{ContractAddress: assetToken, From: assetBob, To: assetAlice,
			TokenId: big.NewInt(int64(i)), TransactionHash: common.Hash{0x73, byte(i)}, BlockNumber: 2, LogIndex: i + 10, Timestamp: 200}))
	}
	s := idxServer(t, laxCursorStore{st})
	cursor := func(method, params string) string {
		t.Helper()
		var page struct {
			NextCursor string `json:"nextCursor"`
		}
		require.NoError(t, json.Unmarshal([]byte(idxResult(t, s, method, "{"+params+`,"limit":1}`)), &page))
		require.NotEmpty(t, page.NextCursor, "%s %s", method, params)
		return page.NextCursor
	}
	param := func(name string, a common.Address) string { return fmt.Sprintf(`%q:%q`, name, a) }
	for method, lists := range map[string][]string{
		"idx_listERC20Transfers": {param("token", assetToken), param("token", assetNFT),
			param("from", assetAlice), param("from", assetBob), param("to", assetAlice), param("to", assetBob)},
		"idx_listERC721Transfers": {param("token", assetNFT), param("token", assetToken),
			param("from", assetAlice), param("from", assetBob), param("to", assetAlice)},
		"idx_listSetCodeAuthorizations": {param("target", assetTarget), param("authority", assetBob)},
	} {
		for _, made := range lists {
			after := cursor(method, made)
			idxResult(t, s, method, fmt.Sprintf(`{%s,"after":%q}`, made, after))
			for _, other := range append([]string{param("target", assetBob)}, lists...) {
				if other == made || (method != "idx_listSetCodeAuthorizations" && strings.HasPrefix(other, `"target"`)) {
					continue
				}
				_, rpcErr := idxCall(t, s, method, fmt.Sprintf(`{%s,"after":%q}`, other, after))
				if assert.NotNil(t, rpcErr, "%s: the cursor of %s with %s", method, made, other) {
					assert.Equal(t, InvalidParams, rpcErr.Code, "%s: the cursor of %s with %s", method, made, other)
				}
			}
		}
	}
}
