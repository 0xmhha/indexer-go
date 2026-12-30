package jsonrpc

import (
	"context"
	"encoding/json"
	"fmt"
	"math/big"
	"strings"
	"testing"
	"time"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/0xmhha/indexer-go/pkg/core/model"
	"github.com/0xmhha/indexer-go/pkg/core/port"
	"github.com/0xmhha/indexer-go/pkg/storage"
)

// Version 1 stores any text whose first JSON value is an ABI.
func TestIdxStoredABIFirstValue(t *testing.T) {
	st := assetStore(t)
	s := idxServer(t, st)
	const event = `[{"type":"event","name":"E","inputs":[]}]`
	for text, want := range map[string]string{
		`[] trailing`: `[]`,
		`null`:        `[]`,
		"  null x":    `[]`,
		event + `x`:   event,
		event + event: event,
	} {
		require.NoError(t, st.SetABI(context.Background(), assetToken, []byte(text)))
		var got struct {
			ABI    json.RawMessage `json:"abi"`
			Events []struct{ Signature, Topic string }
		}
		require.NoError(t, json.Unmarshal([]byte(idxResult(t, s, "idx_getContractABI",
			fmt.Sprintf(`{"address":%q}`, assetToken))), &got), text)
		assert.JSONEq(t, want, string(got.ABI), text)
		decode := fmt.Sprintf(`{"address":%q,"topics":[%q]}`, assetToken, common.Hash{1}.Hex())
		if len(got.Events) > 0 {
			decode = fmt.Sprintf(`{"address":%q,"topics":[%q]}`, assetToken, got.Events[0].Topic)
			assert.Contains(t, idxResult(t, s, "idx_decodeLog", decode), `"E()"`, text)
		} else {
			assert.Equal(t, "null", idxResult(t, s, "idx_decodeLog", decode), text)
		}
	}
}

func TestIdxZeroAuthority(t *testing.T) {
	st := assetStore(t)
	ctx := context.Background()
	// An authorization of the zero address as target clears a delegation.
	require.NoError(t, st.SaveSetCodeAuthorization(ctx, &port.SetCodeAuthorizationRecord{TxHash: common.Hash{0x71},
		BlockNumber: 2, BlockHash: common.Hash{2}, AuthorityAddress: assetAlice, ChainID: big.NewInt(1), R: big.NewInt(1), S: big.NewInt(1), Timestamp: time.Unix(200, 0)}))
	require.NoError(t, st.IncrementSetCodeStats(ctx, common.Address{}, true, false, 2))
	s := idxServer(t, st)
	zero := common.Address{}
	assert.Empty(t, idxPages(t, s, "idx_listSetCodeAuthorizations", "authorizations", fmt.Sprintf(`"authority":%q`, zero), 2))
	assert.Len(t, idxPages(t, s, "idx_listSetCodeAuthorizations", "authorizations", fmt.Sprintf(`"target":%q`, zero), 2), 1)
	assert.JSONEq(t, fmt.Sprintf(`{"address":%q,"asTargetCount":1,"asAuthorityCount":0,"lastActivityBlock":"0x2"}`, LowerAddress(zero)),
		idxResult(t, s, "idx_getSetCodeInfo", fmt.Sprintf(`{"address":%q}`, zero)))
}

func TestIdxArgumentNamesDocumented(t *testing.T) {
	s := idxServer(t, assetStore(t))
	assert.Contains(t, idxResult(t, s, discoverMethod, ""), "arg\\u003cposition\\u003e")

	setAssetABI(t, s, assetToken, `[{"type":"event","name":"E","inputs":[{"name":"arg1","type":"uint8"},{"name":"","type":"uint8"}]}]`)
	got := decodeEvent(t, s, `"data":"0x`+strings.Repeat("0", 127)+`1"`, "E(uint8,uint8)")
	assert.Equal(t, []any{"arg1", "arg1"}, column(got, "name"))
}

// decodeEvent decodes a log of the event with the signature, whose other
// params are rest, and returns its arguments.
func decodeEvent(t *testing.T, s *Server, rest, signature string, indexed ...common.Hash) []map[string]any {
	t.Helper()
	topics := []common.Hash{eventTopic(signature)}
	raw, err := json.Marshal(append(topics, indexed...))
	require.NoError(t, err)
	var out struct{ Args []map[string]any }
	got := idxResult(t, s, "idx_decodeLog", fmt.Sprintf(`{"address":%q,"topics":%s,%s}`, assetToken, raw, rest))
	require.NoError(t, json.Unmarshal([]byte(got), &out), got)
	return out.Args
}

func eventTopic(signature string) common.Hash {
	return crypto.Keccak256Hash([]byte(signature))
}

func TestIdxAnonymousEvent(t *testing.T) {
	s := idxServer(t, assetStore(t))
	setAssetABI(t, s, assetToken, `[{"type":"event","name":"A","anonymous":true,"inputs":[]}]`)
	var got struct{ Events []map[string]any }
	require.NoError(t, json.Unmarshal([]byte(idxResult(t, s, "idx_getContractABI",
		fmt.Sprintf(`{"address":%q}`, assetToken))), &got))
	require.Len(t, got.Events, 1)
	assert.NotContains(t, got.Events[0], "topic")
	assert.Equal(t, "null", idxResult(t, s, "idx_decodeLog",
		fmt.Sprintf(`{"address":%q,"topics":[%q]}`, assetToken, eventTopic("A()").Hex())))
}

// Two events with one signature differ in what is indexed.
func TestIdxDecodeLogByIndexedCount(t *testing.T) {
	s := idxServer(t, assetStore(t))
	setAssetABI(t, s, assetToken, `[
	 {"type":"event","name":"E","inputs":[{"name":"a","type":"uint8","indexed":true},{"name":"b","type":"uint8"}]},
	 {"type":"event","name":"E","inputs":[{"name":"c","type":"uint8","indexed":true},{"name":"d","type":"uint8","indexed":true}]}]`)
	one, two := common.BigToHash(big.NewInt(1)), common.BigToHash(big.NewInt(2))
	got := decodeEvent(t, s, `"data":"`+two.Hex()+`"`, "E(uint8,uint8)", one)
	assert.Equal(t, []any{"a", "b"}, column(got, "name"))
	got = decodeEvent(t, s, `"data":"0x"`, "E(uint8,uint8)", one, two)
	assert.Equal(t, []any{"c", "d"}, column(got, "name"))
	assert.Equal(t, []any{"0x1", "0x2"}, column(got, "value"))
}

func TestIdxDecodeLogUnsignedWidths(t *testing.T) {
	s := idxServer(t, assetStore(t))
	setAssetABI(t, s, assetToken, `[{"type":"event","name":"U","inputs":[{"name":"a","type":"uint16"},
	 {"name":"b","type":"uint32"},{"name":"c","type":"uint64"},{"name":"d","type":"uint256"}]}]`)
	values := []string{"0xfedc", "0xfedcba98", "0xfedcba9876543210", "0x" + strings.Repeat("f", 64)}
	data := "0x"
	for _, v := range values {
		data += strings.Repeat("0", 66-len(v)) + v[2:]
	}
	got := decodeEvent(t, s, `"data":"`+data+`"`, "U(uint16,uint32,uint64,uint256)")
	assert.Equal(t, []any{values[0], values[1], values[2], values[3]}, column(got, "value"))
}

// A position in a key cursor is below maxStoredIndex, so the next one is an
// int also where int has 32 bits.
func TestIdxKeyCursorBound(t *testing.T) {
	s := idxServer(t, assetStore(t))
	for method, list := range map[string]struct{ params, scope string }{
		"idx_listSetCodeAuthorizations": {fmt.Sprintf(`"txHash":%q`, assetSetCodeTx(0).Hex()), "setcode-tx:" + assetSetCodeTx(0).Hex()},
		"idx_listSetCodeTransactions":   {`"blockNumber":"0x3"`, "setcode-block:" + common.Hash{3}.Hex()},
	} {
		idxResult(t, s, method, fmt.Sprintf(`{%s,"after":%q}`, list.params, encodeKeyCursor(list.scope, maxStoredIndex-1)))
		_, rpcErr := idxCall(t, s, method, fmt.Sprintf(`{%s,"after":%q}`, list.params, encodeKeyCursor(list.scope, maxStoredIndex)))
		if assert.NotNil(t, rpcErr, method) {
			assert.Equal(t, InvalidParams, rpcErr.Code, method)
		}
	}
}

// movedTransferStore puts a transfer of other parties in the first wrong
// pages, as a store does whose records change after it read their index.
type movedTransferStore struct {
	*storage.PebbleStorage
	wrong *int
}

func (s movedTransferStore) moved() bool {
	*s.wrong--
	return *s.wrong >= 0
}

var movedParty = common.HexToAddress("0x00000000000000000000000000000000000000ff")

func (s movedTransferStore) erc20(items []*port.ERC20Transfer, next string, err error) ([]*port.ERC20Transfer, string, error) {
	if err == nil && s.moved() {
		other := *items[0]
		other.ContractAddress, other.From, other.To = movedParty, movedParty, movedParty
		items[0] = &other
	}
	return items, next, err
}

func (s movedTransferStore) erc721(items []*port.ERC721Transfer, next string, err error) ([]*port.ERC721Transfer, string, error) {
	if err == nil && s.moved() {
		other := *items[0]
		other.ContractAddress, other.From, other.To = movedParty, movedParty, movedParty
		items[0] = &other
	}
	return items, next, err
}

func (s movedTransferStore) GetERC20TransfersByToken(ctx context.Context, a common.Address, p port.Page) ([]*port.ERC20Transfer, string, error) {
	return s.erc20(s.PebbleStorage.GetERC20TransfersByToken(ctx, a, p))
}
func (s movedTransferStore) GetERC20TransfersByAddress(ctx context.Context, a common.Address, from bool, p port.Page) ([]*port.ERC20Transfer, string, error) {
	return s.erc20(s.PebbleStorage.GetERC20TransfersByAddress(ctx, a, from, p))
}
func (s movedTransferStore) GetERC721TransfersByToken(ctx context.Context, a common.Address, p port.Page) ([]*port.ERC721Transfer, string, error) {
	return s.erc721(s.PebbleStorage.GetERC721TransfersByToken(ctx, a, p))
}
func (s movedTransferStore) GetERC721TransfersByAddress(ctx context.Context, a common.Address, from bool, p port.Page) ([]*port.ERC721Transfer, string, error) {
	return s.erc721(s.PebbleStorage.GetERC721TransfersByAddress(ctx, a, from, p))
}

func TestIdxTransferPageKeepsItsSelector(t *testing.T) {
	st := assetStore(t)
	wrong := 0
	s := idxServer(t, movedTransferStore{PebbleStorage: st, wrong: &wrong})
	for method, selectors := range map[string][]string{
		"idx_listERC20Transfers": {fmt.Sprintf(`"token":%q`, assetToken),
			fmt.Sprintf(`"from":%q`, assetAlice), fmt.Sprintf(`"to":%q`, assetBob)},
		"idx_listERC721Transfers": {fmt.Sprintf(`"token":%q`, assetNFT),
			fmt.Sprintf(`"from":%q`, assetAlice), fmt.Sprintf(`"to":%q`, assetBob)},
	} {
		for _, selector := range selectors {
			wrong = 0
			want := idxResult(t, s, method, "{"+selector+"}")
			wrong = 1
			assert.Equal(t, want, idxResult(t, s, method, "{"+selector+"}"), "%s %s: read again", method, selector)
			wrong = 100
			_, rpcErr := idxCall(t, s, method, "{"+selector+"}")
			if assert.NotNil(t, rpcErr, "%s %s", method, selector) {
				assert.Equal(t, InternalError, rpcErr.Code, "%s %s", method, selector)
			}
		}
	}
}

// otherBlockRecords answers the records of a transaction as of another block.
type otherBlockRecords struct{ *storage.PebbleStorage }

func (s otherBlockRecords) GetSetCodeAuthorizationsByTx(ctx context.Context, h common.Hash) ([]*port.SetCodeAuthorizationRecord, error) {
	records, err := s.PebbleStorage.GetSetCodeAuthorizationsByTx(ctx, h)
	for _, r := range records {
		r.BlockHash = common.Hash{0xbb}
	}
	return records, err
}

// otherBlockReceipts answers receipts of another block for the first wrong
// reads.
type otherBlockReceipts struct {
	*storage.PebbleStorage
	wrong *int
}

func (s otherBlockReceipts) GetReceipts(_ context.Context, hashes []common.Hash) ([]*model.Receipt, error) {
	*s.wrong--
	block := common.Hash{3}
	if *s.wrong >= 0 {
		block = common.Hash{0xbb}
	}
	out := make([]*model.Receipt, len(hashes))
	for i, h := range hashes {
		out[i] = &model.Receipt{TxHash: h, BlockHash: block, BlockNumber: 3, Status: 1}
	}
	return out, nil
}

func TestIdxSetCodeReadsOfAnotherBlock(t *testing.T) {
	st := assetStore(t)
	_, rpcErr := idxCall(t, idxServer(t, otherBlockRecords{st}), "idx_listSetCodeAuthorizations",
		fmt.Sprintf(`{"txHash":%q}`, assetSetCodeTx(0).Hex()))
	require.NotNil(t, rpcErr)
	assert.Equal(t, InternalError, rpcErr.Code)

	wrong := 1
	s := idxServer(t, otherBlockReceipts{PebbleStorage: st, wrong: &wrong})
	assert.Len(t, idxPages(t, s, "idx_listSetCodeTransactions", "transactions", `"blockNumber":"0x3"`, 100), 3)
	assert.Negative(t, wrong, "read again")
	wrong = 100
	_, rpcErr = idxCall(t, s, "idx_listSetCodeTransactions", `{"blockNumber":"0x3"}`)
	require.NotNil(t, rpcErr)
	assert.Equal(t, InternalError, rpcErr.Code)
}
