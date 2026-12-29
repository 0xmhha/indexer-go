package evmdata_test

import (
	"bytes"
	"context"
	"errors"
	"math/big"
	"path/filepath"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/ethereum/go-ethereum/rlp"
	"github.com/ethereum/go-ethereum/trie"
	"github.com/stretchr/testify/require"

	"github.com/0xmhha/indexer-go/pkg/capture"
	"github.com/0xmhha/indexer-go/pkg/chainfeed"
	"github.com/0xmhha/indexer-go/pkg/chainfeed/evmdata"
	"github.com/0xmhha/indexer-go/pkg/chains"
	"github.com/0xmhha/indexer-go/pkg/chains/evm"
	"github.com/0xmhha/indexer-go/pkg/core/model"
	"github.com/0xmhha/indexer-go/pkg/testchain"
	"github.com/0xmhha/indexer-go/pkg/window"
)

func TestBoundedConsensusLists(t *testing.T) {
	root, err := evmdata.Root([]byte{0xc0}, true)
	require.NoError(t, err)
	require.Equal(t, types.EmptyReceiptsHash, root)
	_, err = evmdata.Items([]byte{0xc0, 0x80}, 2)
	require.Error(t, err)
	_, err = evmdata.Items([]byte{0xc3, 0x80, 0x80, 0x80}, 2)
	require.Error(t, err)
	_, err = evmdata.Root([]byte{0xc1, 0x80}, true)
	require.Error(t, err)
	_, err = evmdata.Items(bytes.Repeat([]byte{0xff}, 65536), 16)
	require.Error(t, err)
}

func assemble(t *testing.T, p chains.BinaryProfile, header, body, receipts []byte) error {
	t.Helper()
	ch := model.FeedChain{ID: "1", GenesisHash: common.Hash{1}}
	id := model.FeedBlock{Chain: ch, Number: 1, Hash: crypto.Keccak256Hash(header)}
	v := window.VolumeSpec{Root: t.TempDir(), ID: "malformed-input", AllowDirectory: true}
	require.NoError(t, window.InitializeVolume(v))
	raw, err := window.Create(window.Options{Volume: v, Path: filepath.Join(v.Root, "raw"), Chain: ch, MaxBytes: 2 << 20, SegmentBytes: 256 << 10, MaxPayloadBytes: 128 << 10, MaxSegmentRecords: 8})
	require.NoError(t, err)
	defer func() { require.NoError(t, raw.Close()) }()
	var refs []window.Reference
	for i, k := range []model.DatasetKind{model.DatasetHeaders, model.DatasetBodies, model.DatasetReceipts} {
		r, err := raw.Append(context.Background(), chainfeed.Envelope{Block: id, Kind: k, Codec: evmdata.Codec(k), Payload: [][]byte{header, body, receipts}[i]})
		require.NoError(t, err)
		refs = append(refs, r)
	}
	_, err = (evmdata.Verifier{Profile: p, Provenance: "negative-fixture"}).Assemble(context.Background(), raw, capture.State{Generation: 1, Plan: evmdata.BasePlan(), Anchor: model.FeedBlock{Chain: ch, Hash: ch.GenesisHash}}, refs)
	return err
}

type guardedDecoder struct {
	chains.BinaryProfile
	called bool
}

func (p *guardedDecoder) DecodeBlockRLP(_, _ []byte) (*model.Block, error) {
	p.called = true
	return nil, errors.New("profile decoder must not be reached")
}

func TestWithdrawalLimitPrecedesProfileAllocation(t *testing.T) {
	withdrawals := make([]rlp.RawValue, evmdata.MaxItems+1)
	for i := range withdrawals {
		withdrawals[i] = rlp.RawValue{0xc0}
	}
	w, err := rlp.EncodeToBytes(withdrawals)
	require.NoError(t, err)
	body, err := rlp.EncodeToBytes([]rlp.RawValue{{0xc0}, {0xc0}, w})
	require.NoError(t, err)
	p := &guardedDecoder{}
	require.Error(t, assemble(t, p, []byte{0xc0}, body, []byte{0xc0}))
	require.False(t, p.called, "oversized nested lists are rejected before profile allocation")
}

func TestTypedTransactionRejectsLegacyReceipt(t *testing.T) {
	a, to := testchain.NewAccount(1), testchain.NewAccount(2).Address
	c := testchain.NewChain(1, map[common.Address]*big.Int{a.Address: big.NewInt(1_000_000_000_000_000_000)})
	b := c.AddBlock(testchain.TxSpec{From: a, Tx: &types.DynamicFeeTx{To: &to, Gas: 21000, GasFeeCap: big.NewInt(2_000_000_000), GasTipCap: big.NewInt(1_000_000_000), Value: big.NewInt(0)}, GasUsed: 21000})
	bad := *b.Receipts[0]
	bad.Type = types.LegacyTxType
	header := b.Block.Header()
	header.ReceiptHash = types.DeriveSha(types.Receipts{&bad}, trie.NewStackTrie(nil))
	h, err := rlp.EncodeToBytes(header)
	require.NoError(t, err)
	body, err := rlp.EncodeToBytes(b.Block.Body())
	require.NoError(t, err)
	receipts, err := rlp.EncodeToBytes(types.Receipts{&bad})
	require.NoError(t, err)
	err = assemble(t, evm.New("evm"), h, body, receipts)
	require.ErrorContains(t, err, "receipt type mismatch", "even matching commitments cannot change receipt type")
}

// refusalParts holds the encoded datasets of a two transaction block, open to
// one alteration before decoding.
type refusalParts struct {
	header      *types.Header
	txs         types.Transactions
	uncles      []*types.Header
	withdrawals types.Withdrawals // nil leaves the list out of the body
	receipts    types.Receipts
}

func newRefusalParts(t *testing.T) *refusalParts {
	t.Helper()
	a, to := testchain.NewAccount(1), testchain.NewAccount(2).Address
	c := testchain.NewChain(1, map[common.Address]*big.Int{a.Address: big.NewInt(1_000_000_000_000_000_000)})
	spec := testchain.TxSpec{From: a, Tx: &types.DynamicFeeTx{To: &to, Gas: 21000, GasFeeCap: big.NewInt(2_000_000_000), GasTipCap: big.NewInt(1_000_000_000), Value: big.NewInt(0)}, GasUsed: 21000}
	b := c.AddBlock(spec, spec)
	p := &refusalParts{header: b.Block.Header(), txs: b.Block.Transactions(), withdrawals: b.Block.Withdrawals()}
	for _, r := range b.Receipts {
		receipt := *r
		p.receipts = append(p.receipts, &receipt)
	}
	return p
}

// recommit makes the header's receipt root match altered receipts, so that
// the alteration is the only defect.
func (p *refusalParts) recommit() {
	p.header.ReceiptHash = types.DeriveSha(p.receipts, trie.NewStackTrie(nil))
}

func (p *refusalParts) decode(t *testing.T, profile chains.BinaryProfile) error {
	t.Helper()
	header, err := rlp.EncodeToBytes(p.header)
	require.NoError(t, err)
	parts := []any{p.txs, p.uncles}
	if p.withdrawals != nil {
		parts = append(parts, p.withdrawals)
	}
	body, err := rlp.EncodeToBytes(parts)
	require.NoError(t, err)
	receipts, err := rlp.EncodeToBytes(p.receipts)
	require.NoError(t, err)
	id := model.FeedBlock{Chain: model.FeedChain{ID: "1", GenesisHash: common.Hash{1}}, Number: 1, Hash: p.header.Hash()}
	_, _, err = evmdata.Decode(profile, id, header, body, receipts)
	return err
}

// alteredReceipts changes the derived receipts of a profile, for defects the
// consensus encoding cannot carry.
type alteredReceipts struct {
	chains.BinaryProfile
	alter func([]*model.Receipt)
}

func (p alteredReceipts) DeriveReceipts(b *model.Block, raw []byte) ([]*model.Receipt, error) {
	rs, err := p.BinaryProfile.DeriveReceipts(b, raw)
	if err != nil {
		return nil, err
	}
	p.alter(rs)
	return rs, nil
}

// TestDecodeRefusalMessages pins the error of each single defect.
func TestDecodeRefusalMessages(t *testing.T) {
	profile := evm.New("evm")
	require.NoError(t, newRefusalParts(t).decode(t, profile), "the unaltered fixture decodes")

	cases := []struct {
		name  string
		alter func(*refusalParts)
		want  string
	}{
		{"transaction root", func(p *refusalParts) { p.header.TxHash = common.Hash{1} }, "evmdata: body commitment mismatch"},
		{"uncle hash", func(p *refusalParts) { p.header.UncleHash = common.Hash{1} }, "evmdata: body commitment mismatch"},
		{"withdrawals root", func(p *refusalParts) {
			p.withdrawals, p.header.WithdrawalsHash = types.Withdrawals{}, &common.Hash{1}
		}, "evmdata: withdrawals commitment mismatch"},
		{"withdrawals left out", func(p *refusalParts) {
			p.withdrawals, p.header.WithdrawalsHash = nil, &types.EmptyWithdrawalsHash
		}, "evmdata: missing withdrawals"},
		{"receipt root", func(p *refusalParts) { p.header.ReceiptHash = common.Hash{1} }, "evmdata: receipt commitment mismatch"},
		{"receipt type", func(p *refusalParts) {
			p.receipts[0].Type = types.LegacyTxType
			p.recommit()
		}, "evmdata: receipt type mismatch"},
		{"decreasing gas", func(p *refusalParts) {
			p.receipts[1].CumulativeGasUsed = 20000
			p.header.GasUsed = 20000
			p.recommit()
		}, "evmdata: decreasing receipt gas"},
		{"gas total", func(p *refusalParts) { p.header.GasUsed++ }, "evmdata: gas/bloom mismatch"},
		{"header bloom", func(p *refusalParts) { p.header.Bloom[0] ^= 1 }, "evmdata: gas/bloom mismatch"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := newRefusalParts(t)
			tc.alter(p)
			require.EqualError(t, p.decode(t, profile), tc.want)
		})
	}

	derived := []struct {
		name  string
		alter func([]*model.Receipt)
		want  error
	}{
		{"nil receipt", func(rs []*model.Receipt) { rs[1] = nil }, model.ErrCaptureIncomplete},
		{"short bloom", func(rs []*model.Receipt) { rs[1].Bloom = rs[1].Bloom[:8] }, model.ErrCaptureInvalid},
	}
	for _, tc := range derived {
		t.Run(tc.name, func(t *testing.T) {
			err := newRefusalParts(t).decode(t, alteredReceipts{BinaryProfile: profile, alter: tc.alter})
			require.EqualError(t, err, tc.want.Error())
			require.ErrorIs(t, err, tc.want)
		})
	}
}
