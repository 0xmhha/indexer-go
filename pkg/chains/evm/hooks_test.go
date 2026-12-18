package evm

import (
	"encoding/json"
	"fmt"
	"math/big"
	"sync/atomic"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/ethereum/go-ethereum/params"
	"github.com/ethereum/go-ethereum/rlp"
	"github.com/ethereum/go-ethereum/trie"
	"github.com/holiman/uint256"
	"github.com/stretchr/testify/require"

	"github.com/0xmhha/indexer-go/pkg/core/model"
	"github.com/0xmhha/indexer-go/pkg/testchain"
)

// TestHooksDefaultEquivalence requires that naming the default of every hook
// explicitly yields the same models as leaving the hooks unset.
func TestHooksDefaultEquivalence(t *testing.T) {
	sc := testchain.BuildDefault()
	srv := testchain.NewServer(sc.Chain)
	defer srv.Close()

	plain := New("test")
	ref := New("ref")
	explicit := New("test",
		WithHeaderDecoder(ref.defaultHeaderDecoder),
		WithBodyDecoder(ref.defaultBodyDecoder),
		WithReceiptDecoder(defaultReceiptDecoder),
		WithBinaryReceiptDecoder(defaultBinaryReceiptDecoder),
		WithBlobSchedule(nil),
	)
	for n := 0; n < sc.Chain.Len(); n++ {
		blk := sc.Chain.Block(uint64(n))
		header, err := rlp.EncodeToBytes(blk.Block.Header())
		require.NoError(t, err)
		body, err := rlp.EncodeToBytes(blk.Block.Body())
		require.NoError(t, err)
		receipts, err := rlp.EncodeToBytes(blk.Receipts)
		require.NoError(t, err)

		want, err := plain.DecodeBlockRLP(header, body)
		require.NoError(t, err)
		got, err := explicit.DecodeBlockRLP(header, body)
		require.NoError(t, err)
		require.Equal(t, want, got, "block %d", n)

		wantHead, err := plain.DecodeHeaderRLP(header)
		require.NoError(t, err)
		gotHead, err := explicit.DecodeHeaderRLP(header)
		require.NoError(t, err)
		require.Equal(t, wantHead, gotHead, "header %d", n)

		wantR, err := plain.DeriveReceipts(want, receipts)
		require.NoError(t, err)
		gotR, err := explicit.DeriveReceipts(got, receipts)
		require.NoError(t, err)
		require.Equal(t, wantR, gotR, "receipts %d", n)

		raw := rpcResult(t, srv.URL(), "eth_getBlockReceipts", fmt.Sprintf("%#x", n))
		wantJ, err := plain.DecodeReceipts(raw)
		require.NoError(t, err)
		gotJ, err := explicit.DecodeReceipts(raw)
		require.NoError(t, err)
		require.Equal(t, wantJ, gotJ, "json receipts %d", n)
	}
}

// TestHeaderAndBodyDecoderHooks calls the replacement decoders and uses what
// they return.
func TestHeaderAndBodyDecoderHooks(t *testing.T) {
	sc := testchain.BuildDefault()
	blk := sc.Chain.Block(1)
	header, err := rlp.EncodeToBytes(blk.Block.Header())
	require.NoError(t, err)
	body, err := rlp.EncodeToBytes(blk.Block.Body())
	require.NoError(t, err)

	sentinel := common.Hash{0xAB}
	var headerCalls, bodyCalls atomic.Int32
	p := New("test",
		WithHeaderDecoder(func(raw []byte) (*model.Block, error) {
			headerCalls.Add(1)
			require.Equal(t, header, raw)
			return &model.Block{Number: 42, Hash: sentinel}, nil
		}),
		WithBodyDecoder(func(b *model.Block, h, bd []byte) error {
			bodyCalls.Add(1)
			require.Equal(t, uint64(42), b.Number)
			require.Equal(t, header, h)
			require.Equal(t, body, bd)
			b.Size = 7
			return nil
		}),
	)
	got, err := p.DecodeBlockRLP(header, body)
	require.NoError(t, err)
	require.Equal(t, sentinel, got.Hash)
	require.EqualValues(t, 7, got.Size)
	require.EqualValues(t, 1, headerCalls.Load())
	require.EqualValues(t, 1, bodyCalls.Load())

	got, err = p.DecodeHeaderRLP(header)
	require.NoError(t, err)
	require.Equal(t, sentinel, got.Hash)
	require.EqualValues(t, 2, headerCalls.Load())
	require.EqualValues(t, 1, bodyCalls.Load(), "a header alone does not decode a body")

	fail := fmt.Errorf("hook failure")
	p = New("test", WithHeaderDecoder(func([]byte) (*model.Block, error) { return nil, fail }))
	_, err = p.DecodeBlockRLP(header, body)
	require.ErrorIs(t, err, fail)
	p = New("test", WithBodyDecoder(func(*model.Block, []byte, []byte) error { return fail }))
	_, err = p.DecodeBlockRLP(header, body)
	require.ErrorIs(t, err, fail)
}

// TestReceiptDecoderHooks calls the JSON and binary receipt decoders once per
// receipt and uses what they return.
func TestReceiptDecoderHooks(t *testing.T) {
	sc := testchain.BuildDefault()
	srv := testchain.NewServer(sc.Chain)
	defer srv.Close()

	var jsonCalls, binCalls atomic.Int32
	p := New("test",
		WithReceiptDecoder(func(raw json.RawMessage) (*model.Receipt, error) {
			jsonCalls.Add(1)
			return &model.Receipt{Status: 9}, nil
		}),
		WithBinaryReceiptDecoder(func(enc []byte) (*model.Receipt, error) {
			binCalls.Add(1)
			return &model.Receipt{Status: 5, CumulativeGasUsed: 100, Logs: []*model.Log{{Data: []byte{1}}}}, nil
		}),
	)

	for n := 0; n < sc.Chain.Len(); n++ {
		raw := rpcResult(t, srv.URL(), "eth_getBlockReceipts", fmt.Sprintf("%#x", n))
		var items []json.RawMessage
		require.NoError(t, json.Unmarshal(raw, &items))
		jsonCalls.Store(0)
		got, err := p.DecodeReceipts(raw)
		require.NoError(t, err)
		require.Len(t, got, len(items))
		require.EqualValues(t, len(items), jsonCalls.Load())
		for _, r := range got {
			require.EqualValues(t, 9, r.Status)
		}
	}

	// One block with transactions: the binary hook runs per receipt and
	// DeriveReceipts adds the positions.
	for n := 0; n < sc.Chain.Len(); n++ {
		blk := sc.Chain.Block(uint64(n))
		if len(blk.Receipts) < 2 {
			continue
		}
		header, err := rlp.EncodeToBytes(blk.Block.Header())
		require.NoError(t, err)
		body, err := rlp.EncodeToBytes(blk.Block.Body())
		require.NoError(t, err)
		receipts, err := rlp.EncodeToBytes(blk.Receipts)
		require.NoError(t, err)
		b, err := New("test").DecodeBlockRLP(header, body)
		require.NoError(t, err)
		binCalls.Store(0)
		got, err := p.DeriveReceipts(b, receipts)
		require.NoError(t, err)
		require.EqualValues(t, len(blk.Receipts), binCalls.Load())
		for i, r := range got {
			require.EqualValues(t, 5, r.Status)
			require.Equal(t, b.Hash, r.BlockHash)
			require.Equal(t, uint(i), r.TxIndex)
			require.Equal(t, b.Transactions[i].Hash, r.TxHash)
			require.Equal(t, b.Transactions[i].Hash, r.Logs[0].TxHash)
			require.Equal(t, uint(i), r.Logs[0].Index, "log index counts across the block")
		}
		return
	}
	t.Fatal("scenario has no block with two receipts")
}

// TestBlobScheduleHook sets the blob gas price of binary receipts only when
// the schedule knows the block.
func TestBlobScheduleHook(t *testing.T) {
	key, err := crypto.GenerateKey()
	require.NoError(t, err)
	chainID := big.NewInt(7777)
	tx := types.MustSignNewTx(key, types.LatestSignerForChainID(chainID), &types.BlobTx{
		ChainID: uint256.MustFromBig(chainID), GasTipCap: uint256.NewInt(2), GasFeeCap: uint256.NewInt(100),
		Gas: 21000, To: common.Address{9}, BlobFeeCap: uint256.NewInt(1), BlobHashes: []common.Hash{{1}},
	})
	excess, used := uint64(0), uint64(params.BlobTxBlobGasPerBlob)
	header := &types.Header{
		Number: big.NewInt(1), Difficulty: big.NewInt(0), GasLimit: 30_000_000, GasUsed: 21000,
		BaseFee: big.NewInt(10), ExcessBlobGas: &excess, BlobGasUsed: &used, ParentBeaconRoot: &common.Hash{},
	}
	receipts := types.Receipts{{Type: types.BlobTxType, Status: 1, CumulativeGasUsed: 21000, Logs: []*types.Log{}}}
	blk := types.NewBlock(header, &types.Body{Transactions: types.Transactions{tx}, Withdrawals: []*types.Withdrawal{}}, receipts, trie.NewStackTrie(nil))
	h, err := rlp.EncodeToBytes(blk.Header())
	require.NoError(t, err)
	body, err := rlp.EncodeToBytes(blk.Body())
	require.NoError(t, err)
	rs, err := rlp.EncodeToBytes(receipts)
	require.NoError(t, err)

	for _, tc := range []struct {
		name  string
		sched BlobSchedule
		want  *big.Int
	}{
		{"unset", nil, nil},
		{"known", func(*model.Block) (*big.Int, bool) { return big.NewInt(3), true }, big.NewInt(3)},
		{"unknown fork", func(*model.Block) (*big.Int, bool) { return big.NewInt(3), false }, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := New("test", WithBlobSchedule(tc.sched))
			b, err := p.DecodeBlockRLP(h, body)
			require.NoError(t, err)
			got, err := p.DeriveReceipts(b, rs)
			require.NoError(t, err)
			require.Equal(t, tc.want, got[0].BlobGasPrice)
			require.Equal(t, used, got[0].BlobGasUsed)
		})
	}
}
