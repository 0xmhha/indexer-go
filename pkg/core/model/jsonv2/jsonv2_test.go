package jsonv2_test

import (
	"bytes"
	"encoding/json"
	"flag"
	"math/big"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/0xmhha/indexer-go/pkg/chains/evm"
	"github.com/0xmhha/indexer-go/pkg/core/model"
	"github.com/0xmhha/indexer-go/pkg/core/model/jsonv2"
	"github.com/0xmhha/indexer-go/x/arc"
	"github.com/0xmhha/indexer-go/x/stablenet"
)

var update = flag.Bool("update", false, "rewrite the golden files")

// golden compares raw with testdata/golden/<name>.json, keeping field order.
func golden(t *testing.T, name string, raw json.RawMessage) {
	t.Helper()
	require.True(t, json.Valid(raw), "invalid JSON: %s", raw)
	var out bytes.Buffer
	require.NoError(t, json.Indent(&out, raw, "", "  "))
	out.WriteByte('\n')
	path := filepath.Join("testdata", "golden", name+".json")
	if *update {
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o750))
		require.NoError(t, os.WriteFile(path, out.Bytes(), 0o600))
		return
	}
	want, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, string(want), out.String())
}

func at(tx *model.Transaction) *jsonv2.Location {
	return &jsonv2.Location{BlockHash: tx.BlockHash, BlockNumber: tx.BlockNumber, Index: tx.Index}
}

func mustTx(t *testing.T, tx *model.Transaction, loc *jsonv2.Location, r *model.Receipt) json.RawMessage {
	t.Helper()
	raw, err := jsonv2.Transaction(tx, loc, r)
	require.NoError(t, err)
	return raw
}

func mustReceipt(t *testing.T, r *model.Receipt, tx *model.Transaction) json.RawMessage {
	t.Helper()
	raw, err := jsonv2.Receipt(r, tx)
	require.NoError(t, err)
	return raw
}

func mustBlock(t *testing.T, b *model.Block, o jsonv2.BlockOptions) json.RawMessage {
	t.Helper()
	raw, err := jsonv2.Block(b, o)
	require.NoError(t, err)
	return raw
}

func keys(t *testing.T, raw json.RawMessage) map[string]json.RawMessage {
	t.Helper()
	m := map[string]json.RawMessage{}
	require.NoError(t, json.Unmarshal(raw, &m))
	return m
}

func TestGoldenTransactionsAndReceipts(t *testing.T) {
	fx := fixtures(t)
	for _, f := range txFixtures(t) {
		t.Run(f.name, func(t *testing.T) {
			x := fx[f.name]
			golden(t, f.name+".tx", mustTx(t, x.tx, at(x.tx), x.receipt))
			golden(t, f.name+".receipt", mustReceipt(t, x.receipt, x.tx))
		})
	}
}

// TestGethParsesOurJSON: go-ethereum reads types 0 to 4 back to the same
// transaction hash and the same consensus receipt.
func TestGethParsesOurJSON(t *testing.T) {
	fx := fixtures(t)
	for _, f := range txFixtures(t) {
		t.Run(f.name, func(t *testing.T) {
			x := fx[f.name]
			var tx types.Transaction
			require.NoError(t, tx.UnmarshalJSON(mustTx(t, x.tx, at(x.tx), x.receipt)))
			assert.Equal(t, x.geth.Hash(), tx.Hash())

			var r types.Receipt
			require.NoError(t, r.UnmarshalJSON(mustReceipt(t, x.receipt, x.tx)))
			want, err := gethReceipt(x.receipt).MarshalBinary()
			require.NoError(t, err)
			got, err := r.MarshalBinary()
			require.NoError(t, err)
			assert.Equal(t, want, got)
			assert.Equal(t, x.tx.Hash, r.TxHash)
		})
	}
}

func TestGoldenBlocks(t *testing.T) {
	fx := fixtures(t)
	var body types.Body
	var receipts []*model.Receipt
	for i, f := range txFixtures(t) {
		body.Transactions = append(body.Transactions, f.tx)
		r := fx[f.name].receipt
		require.Equal(t, uint(i), r.TxIndex)
		receipts = append(receipts, r)
	}
	body.Withdrawals = []*types.Withdrawal{{Index: 1, Validator: 2, Address: fixtureRecipient, Amount: 3}}

	pre := headerBlock(t, preLondonHeader(), types.Body{})
	prague := headerBlock(t, postPragueHeader(), body)
	prague.Uncles = nil

	golden(t, "block-pre-london", mustBlock(t, pre, jsonv2.BlockOptions{}))
	golden(t, "block-post-prague-hashes", mustBlock(t, prague, jsonv2.BlockOptions{}))
	for i, r := range receipts {
		r.TxHash, r.BlockHash = prague.Transactions[i].Hash, prague.Hash
	}
	golden(t, "block-post-prague-full", mustBlock(t, prague, jsonv2.BlockOptions{FullTransactions: true, Receipts: receipts}))

	for _, b := range []*model.Block{pre, prague} {
		var h types.Header
		require.NoError(t, h.UnmarshalJSON(mustBlock(t, b, jsonv2.BlockOptions{})))
		assert.Equal(t, b.Hash, h.Hash())
	}
}

// TestGoldenEIP7928Block uses a recorded header with the two newer fields.
// The generic profile checks the block hash, so decoding our JSON proves the
// fields are all there.
func TestGoldenEIP7928Block(t *testing.T) {
	node, err := os.ReadFile("../../../chains/evm/testdata/sepolia-header-11901474.json")
	require.NoError(t, err)
	p := evm.New("test")
	b, err := p.DecodeBlock(withoutTransactions(t, node))
	require.NoError(t, err)
	raw := mustBlock(t, b, jsonv2.BlockOptions{})
	assert.Contains(t, keys(t, raw), "blockAccessListHash")
	assert.Contains(t, keys(t, raw), "slotNumber")
	assert.NotContains(t, keys(t, raw), "extensions")
	again, err := p.DecodeBlock(raw)
	require.NoError(t, err)
	assert.Equal(t, b.Hash, again.Hash)

	// The golden file has a plain value here: secret scanners take the name
	// with a recorded hash for an API key.
	fields, ok := evm.HeaderFieldsOf(b)
	require.True(t, ok)
	plain := common.HexToHash("0x7928")
	fields.BlockAccessListHash = &plain
	golden(t, "block-eip7928", mustBlock(t, b, jsonv2.BlockOptions{}))
}

func TestGoldenStableNetFeeDelegation(t *testing.T) {
	v := stableNetVectors(t)
	b, rs := v.decode(t, stablenet.New(), "33")
	tx, r := b.Transactions[1], rs[1]
	require.EqualValues(t, stablenet.FeeDelegationTxType, tx.Type)
	raw := mustTx(t, tx, at(tx), r)
	golden(t, "stablenet-0x16.tx", raw)
	golden(t, "stablenet-0x16.receipt", mustReceipt(t, r, tx))
	m := keys(t, raw)
	assert.JSONEq(t, `"0x16"`, string(m["type"]))
	assert.JSONEq(t, `"`+tx.Hash.Hex()+`"`, string(m["hash"]))
	for _, k := range []string{"feePayer", "fv", "fr", "fs"} {
		assert.Contains(t, m, k)
	}
}

func TestGoldenArcBlockWithNativeTransferLogs(t *testing.T) {
	b, rs := arcRecording(t, arc.New(), "67018549")
	golden(t, "arc-block", mustBlock(t, b, jsonv2.BlockOptions{FullTransactions: true, Receipts: rs}))
	emitter, ok := arc.New().NativeCoinContract()
	require.True(t, ok)
	found := false
	for i, r := range rs {
		for _, l := range r.Logs {
			if l.Address == emitter {
				golden(t, "arc-receipt-native-transfer", mustReceipt(t, r, b.Transactions[i]))
				found = true
				break
			}
		}
		if found {
			break
		}
	}
	require.True(t, found, "the recording has no native transfer log")
}

func TestGoldenRemovedLog(t *testing.T) {
	l := *fixtures(t)["type2"].receipt.Logs[0]
	l.Removed = true
	raw, err := jsonv2.Log(&l)
	require.NoError(t, err)
	golden(t, "log-removed", raw)
}

func TestAbsentData(t *testing.T) {
	tx := &model.Transaction{Type: types.DynamicFeeTxType}
	m := keys(t, mustTx(t, tx, nil, nil))
	assert.JSONEq(t, `null`, string(m["to"]))
	assert.JSONEq(t, `[]`, string(m["accessList"]))
	for _, k := range []string{"value", "gasPrice", "maxFeePerGas", "maxPriorityFeePerGas", "maxFeePerBlobGas",
		"blobVersionedHashes", "authorizationList", "chainId", "v", "r", "s", "yParity", "extensions"} {
		assert.NotContains(t, m, k)
	}

	legacy := keys(t, mustTx(t, fixtures(t)["legacy-unprotected"].tx, nil, nil))
	for _, k := range []string{"accessList", "chainId", "yParity", "maxFeePerGas", "maxPriorityFeePerGas"} {
		assert.NotContains(t, legacy, k)
	}

	opaque := keys(t, mustTx(t, &model.Transaction{Type: 0x7e, Opaque: true}, nil, nil))
	assert.NotContains(t, opaque, "accessList")
	assert.NotContains(t, opaque, "yParity")

	r := keys(t, mustReceipt(t, &model.Receipt{}, &model.Transaction{}))
	assert.JSONEq(t, `null`, string(r["contractAddress"]))
	assert.JSONEq(t, `null`, string(r["to"]))
	assert.JSONEq(t, `[]`, string(r["logs"]))
	for _, k := range []string{"effectiveGasPrice", "blobGasUsed", "blobGasPrice", "logsBloom"} {
		assert.NotContains(t, r, k)
	}

	b := keys(t, mustBlock(t, &model.Block{}, jsonv2.BlockOptions{}))
	assert.JSONEq(t, `[]`, string(b["transactions"]))
	assert.JSONEq(t, `[]`, string(b["uncles"]))
	for _, k := range []string{"size", "totalDifficulty", "difficulty", "baseFeePerGas", "withdrawals", "withdrawalsRoot",
		"blobGasUsed", "excessBlobGas", "parentBeaconBlockRoot", "requestsHash", "logsBloom"} {
		assert.NotContains(t, b, k)
	}
	empty := keys(t, mustBlock(t, &model.Block{Withdrawals: []model.Withdrawal{}}, jsonv2.BlockOptions{}))
	assert.JSONEq(t, `[]`, string(empty["withdrawals"]))

	l, err := jsonv2.Log(&model.Log{})
	require.NoError(t, err)
	assert.JSONEq(t, `[]`, string(keys(t, l)["topics"]))
}

// TestGasPrice: a mined fee market transaction has the receipt's effective
// price, and none when the price paid is unknown. A pending one has the fee
// cap. Types 0 and 1 keep the signed price, whatever the chain charged.
func TestGasPrice(t *testing.T) {
	all := fixtures(t)
	for name, signedPrice := range map[string]string{"legacy": `"0x3b9aca00"`, "type1": `"0xa"`} {
		f, r := all[name], *all[name].receipt
		r.EffectiveGasPrice = big.NewInt(3)
		assert.JSONEq(t, signedPrice, string(keys(t, mustTx(t, f.tx, at(f.tx), &r))["gasPrice"]), name)
	}
	f := all["type2"]
	assert.JSONEq(t, `"0xc"`, string(keys(t, mustTx(t, f.tx, at(f.tx), f.receipt))["gasPrice"]))
	assert.NotContains(t, keys(t, mustTx(t, f.tx, at(f.tx), nil)), "gasPrice")
	noPrice := *f.receipt
	noPrice.EffectiveGasPrice = nil
	assert.NotContains(t, keys(t, mustTx(t, f.tx, at(f.tx), &noPrice)), "gasPrice")
	assert.JSONEq(t, `"0x64"`, string(keys(t, mustTx(t, f.tx, nil, nil))["gasPrice"]))

	// A block written without receipts does not know what was paid either.
	b := &model.Block{Transactions: []*model.Transaction{f.tx, all["legacy"].tx}}
	var out struct {
		Transactions []map[string]any `json:"transactions"`
	}
	require.NoError(t, json.Unmarshal(mustBlock(t, b, jsonv2.BlockOptions{FullTransactions: true}), &out))
	assert.NotContains(t, out.Transactions[0], "gasPrice")
	assert.Equal(t, "0x3b9aca00", out.Transactions[1]["gasPrice"])
}

// TestPendingTransaction: a transaction that is in no block has null block
// members.
func TestPendingTransaction(t *testing.T) {
	m := keys(t, mustTx(t, fixtures(t)["type2"].tx, nil, nil))
	for _, k := range []string{"blockHash", "blockNumber", "transactionIndex"} {
		require.Contains(t, m, k)
		assert.JSONEq(t, `null`, string(m[k]), k)
	}
}

// TestPresenceEdges pins the rules that no other fixture reaches.
func TestPresenceEdges(t *testing.T) {
	opaque := keys(t, mustTx(t, &model.Transaction{Type: 0x7e, Opaque: true, Signature: model.Signature{V: big.NewInt(1)}}, nil, nil))
	assert.Contains(t, opaque, "v")
	assert.NotContains(t, opaque, "yParity")

	blob := keys(t, mustTx(t, &model.Transaction{Type: types.BlobTxType, BlobFeeCap: big.NewInt(1)}, nil, nil))
	require.Contains(t, blob, "blobVersionedHashes")
	assert.JSONEq(t, `[]`, string(blob["blobVersionedHashes"]))

	auth := keys(t, mustTx(t, &model.Transaction{Type: types.SetCodeTxType, AuthList: []model.SetCodeAuthorization{}}, nil, nil))
	assert.NotContains(t, auth, "authorizationList")

	short := keys(t, mustBlock(t, &model.Block{Bloom: []byte{0xab}}, jsonv2.BlockOptions{}))
	assert.JSONEq(t, `"0x`+strings.Repeat("0", 510)+`ab"`, string(short["logsBloom"]))
}

func TestErrors(t *testing.T) {
	tx := &model.Transaction{Hash: common.HexToHash("0x1")}
	other := &model.Receipt{TxHash: common.HexToHash("0x2")}
	neg := big.NewInt(-1)
	tests := map[string]struct {
		run  func() (json.RawMessage, error)
		want error
	}{
		"nil block": {func() (json.RawMessage, error) { return jsonv2.Block(nil, jsonv2.BlockOptions{}) }, jsonv2.ErrNilValue},
		"nil block tx": {func() (json.RawMessage, error) {
			return jsonv2.Block(&model.Block{Transactions: []*model.Transaction{nil}}, jsonv2.BlockOptions{})
		}, jsonv2.ErrNilValue},
		"nil tx":  {func() (json.RawMessage, error) { return jsonv2.Transaction(nil, nil, nil) }, jsonv2.ErrNilValue},
		"nil log": {func() (json.RawMessage, error) { return jsonv2.Log(nil) }, jsonv2.ErrNilValue},
		"nil receipt log": {func() (json.RawMessage, error) {
			return jsonv2.Receipt(&model.Receipt{Logs: []*model.Log{nil}}, &model.Transaction{})
		}, jsonv2.ErrNilValue},
		"nil receipt":           {func() (json.RawMessage, error) { return jsonv2.Receipt(nil, tx) }, jsonv2.ErrNilValue},
		"receipt without tx":    {func() (json.RawMessage, error) { return jsonv2.Receipt(other, nil) }, jsonv2.ErrNilValue},
		"receipt of another tx": {func() (json.RawMessage, error) { return jsonv2.Receipt(other, tx) }, jsonv2.ErrReceiptMismatch},
		"tx with another receipt": {func() (json.RawMessage, error) {
			return jsonv2.Transaction(tx, nil, other)
		}, jsonv2.ErrReceiptMismatch},
		"block receipt count": {func() (json.RawMessage, error) {
			return jsonv2.Block(&model.Block{Transactions: []*model.Transaction{tx}},
				jsonv2.BlockOptions{FullTransactions: true, Receipts: []*model.Receipt{other, other}})
		}, jsonv2.ErrReceiptMismatch},
		"negative number": {func() (json.RawMessage, error) {
			return jsonv2.Transaction(&model.Transaction{Value: neg}, nil, nil)
		}, jsonv2.ErrNegative},
		"long bloom": {func() (json.RawMessage, error) {
			return jsonv2.Block(&model.Block{Bloom: make([]byte, 257)}, jsonv2.BlockOptions{})
		}, jsonv2.ErrBloomSize},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			raw, err := tc.run()
			assert.ErrorIs(t, err, tc.want)
			assert.Nil(t, raw)
		})
	}
}

// FuzzEncode: no combination of missing and odd model values panics, and what
// is encoded is valid JSON.
func FuzzEncode(f *testing.F) {
	f.Add(uint16(0), uint8(0), []byte(nil), int64(0))
	f.Add(uint16(0xffff), uint8(2), []byte{1, 2, 3}, int64(1))
	f.Add(uint16(0x5555), uint8(3), make([]byte, 300), int64(-1))
	f.Add(uint16(0xaaaa), uint8(4), make([]byte, 256), int64(1<<62))
	f.Fuzz(func(t *testing.T, mask uint16, typ uint8, data []byte, n int64) {
		num := func(bit int) *big.Int {
			if mask&(1<<bit) == 0 {
				return nil
			}
			return big.NewInt(n)
		}
		on := func(bit int) bool { return mask&(1<<bit) != 0 }
		tx := &model.Transaction{
			Type: typ, ChainID: num(0), Value: num(1), GasPrice: num(2), GasTipCap: num(3), GasFeeCap: num(4),
			Input: data, BlobFeeCap: num(5), Signature: model.Signature{V: num(6), R: num(7), S: num(8)}, Opaque: on(9),
		}
		r := &model.Receipt{Type: typ, EffectiveGasPrice: num(10), BlobGasPrice: num(11), Bloom: data}
		b := &model.Block{Difficulty: num(12), BaseFee: num(13), Bloom: data, Extra: data, Transactions: []*model.Transaction{tx}}
		if on(14) {
			tx.To, r.ContractAddress = &common.Address{}, &common.Address{}
			tx.AccessList = []model.AccessTuple{{}}
			tx.AuthList = []model.SetCodeAuthorization{{ChainID: num(1), R: num(2), S: num(3)}}
			b.WithdrawalsRoot, b.BlobGasUsed, b.Withdrawals = &common.Hash{}, new(uint64), []model.Withdrawal{{}}
		}
		if on(15) {
			r.Logs = []*model.Log{{Data: data}, nil}
			b.Uncles = []common.Hash{{}}
		}
		for _, out := range []func() (json.RawMessage, error){
			func() (json.RawMessage, error) { return jsonv2.Transaction(tx, nil, r) },
			func() (json.RawMessage, error) { return jsonv2.Transaction(tx, &jsonv2.Location{}, r) },
			func() (json.RawMessage, error) { return jsonv2.Receipt(r, tx) },
			func() (json.RawMessage, error) {
				return jsonv2.Block(b, jsonv2.BlockOptions{FullTransactions: true, Receipts: []*model.Receipt{r}})
			},
		} {
			if raw, err := out(); err == nil && !json.Valid(raw) {
				t.Fatalf("invalid JSON: %s", raw)
			}
		}
	})
}
