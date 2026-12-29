package chains_test

import (
	"bytes"
	"math/big"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/rlp"
	"github.com/stretchr/testify/require"

	"github.com/0xmhha/indexer-go/pkg/chains"
	"github.com/0xmhha/indexer-go/pkg/chains/evm"
	"github.com/0xmhha/indexer-go/pkg/core/gethconv"
	"github.com/0xmhha/indexer-go/pkg/core/model"
	"github.com/0xmhha/indexer-go/pkg/testchain"
)

// honestBlock returns block 1 of a test chain with three transactions and
// their receipts, decoded from the consensus encodings.
func honestBlock(t *testing.T) (*model.Block, []*model.Receipt) {
	t.Helper()
	a, to := testchain.NewAccount(1), testchain.NewAccount(2).Address
	c := testchain.NewChain(1, map[common.Address]*big.Int{a.Address: big.NewInt(1_000_000_000_000_000_000)})
	spec := testchain.TxSpec{From: a, Tx: &types.DynamicFeeTx{To: &to, Gas: 21000, GasFeeCap: big.NewInt(2_000_000_000), GasTipCap: big.NewInt(1_000_000_000), Value: big.NewInt(0)}, GasUsed: 21000}
	logged := spec
	logged.Logs = []*types.Log{{Address: to, Topics: []common.Hash{{1}}, Data: []byte{2}}}
	failed := spec
	failed.Failed = true
	return decodeConsensus(t, c.AddBlock(spec, logged, failed))
}

func decodeConsensus(t *testing.T, built *testchain.Block) (*model.Block, []*model.Receipt) {
	t.Helper()
	header, err := rlp.EncodeToBytes(built.Block.Header())
	require.NoError(t, err)
	body, err := rlp.EncodeToBytes(built.Block.Body())
	require.NoError(t, err)
	encoded, err := rlp.EncodeToBytes(built.Receipts)
	require.NoError(t, err)
	p := evm.New("evm")
	b, err := p.DecodeBlockRLP(header, body)
	require.NoError(t, err)
	rs, err := p.DeriveReceipts(b, encoded)
	require.NoError(t, err)
	return b, rs
}

func TestVerifyCommitmentsAcceptsHonestBlock(t *testing.T) {
	b, rs := honestBlock(t)
	wantB, wantRs := honestBlock(t)
	report, err := chains.VerifyCommitments(b, rs, chains.CommitmentRules{RefuseUnknownTxTypes: true})
	require.NoError(t, err)
	require.Equal(t, chains.CommitmentReport{}, report)
	require.Equal(t, wantB, b, "the caller's block is not modified")
	require.Equal(t, wantRs, rs, "the caller's receipts are not modified")
}

func TestVerifyCommitmentsRefusesMismatch(t *testing.T) {
	cases := []struct {
		name  string
		alter func(*model.Block, []*model.Receipt) []*model.Receipt
		want  chains.Commitment
		cause error
	}{
		{"transaction and receipt removed", func(b *model.Block, rs []*model.Receipt) []*model.Receipt {
			b.Transactions = b.Transactions[:2]
			return rs[:2]
		}, chains.CommitmentTxRoot, nil},
		{"missing transaction", func(b *model.Block, rs []*model.Receipt) []*model.Receipt {
			b.Transactions[1] = nil
			return rs
		}, chains.CommitmentTxRoot, nil},
		{"last cumulative gas", func(_ *model.Block, rs []*model.Receipt) []*model.Receipt {
			rs[2].CumulativeGasUsed++
			return rs
		}, chains.CommitmentGasUsed, chains.ErrGasUsedTotal},
		{"decreasing cumulative gas", func(_ *model.Block, rs []*model.Receipt) []*model.Receipt {
			rs[1].CumulativeGasUsed = 1
			return rs
		}, chains.CommitmentGasUsed, chains.ErrDecreasingGas},
		{"nil receipt", func(_ *model.Block, rs []*model.Receipt) []*model.Receipt {
			rs[1] = nil
			return rs
		}, chains.CommitmentGasUsed, nil},
		{"receipt bloom", func(_ *model.Block, rs []*model.Receipt) []*model.Receipt {
			rs[0].Bloom = bytes.Repeat([]byte{0xff}, types.BloomByteLength)
			return rs
		}, chains.CommitmentBloom, nil},
		{"short bloom", func(_ *model.Block, rs []*model.Receipt) []*model.Receipt {
			rs[0].Bloom = rs[0].Bloom[:8]
			return rs
		}, chains.CommitmentBloom, nil},
		{"log data", func(_ *model.Block, rs []*model.Receipt) []*model.Receipt {
			rs[1].Logs[0].Data = []byte{3}
			return rs
		}, chains.CommitmentReceiptRoot, nil},
		{"nil log", func(_ *model.Block, rs []*model.Receipt) []*model.Receipt {
			rs[1].Logs[0] = nil
			return rs
		}, chains.CommitmentReceiptRoot, nil},
		{"receipt type", func(b *model.Block, rs []*model.Receipt) []*model.Receipt {
			rs[0].Type = types.AccessListTxType
			// The header agrees with the altered receipt: only the
			// transaction's type tells.
			encoded := make([][]byte, len(rs))
			for i, r := range rs {
				encoded[i], _ = chains.EncodeReceipt(r.Type, r)
			}
			b.ReceiptRoot = chains.ListRoot(encoded)
			return rs
		}, chains.CommitmentReceiptRoot, nil},
		{"receipt status", func(_ *model.Block, rs []*model.Receipt) []*model.Receipt {
			rs[0].Status = 2
			return rs
		}, chains.CommitmentReceiptRoot, nil},
		{"missing receipt", func(_ *model.Block, rs []*model.Receipt) []*model.Receipt {
			return rs[:2]
		}, chains.CommitmentReceiptRoot, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			b, rs := honestBlock(t)
			rs = tc.alter(b, rs)
			_, err := chains.VerifyCommitments(b, rs, chains.CommitmentRules{})
			require.ErrorIs(t, err, chains.ErrCommitmentMismatch)
			require.NotErrorIs(t, err, chains.ErrUnsupportedTxType)
			var mismatch *chains.CommitmentError
			require.ErrorAs(t, err, &mismatch)
			require.Equal(t, tc.want, mismatch.Commitment)
			require.Equal(t, b.Number, mismatch.Number)
			require.Contains(t, err.Error(), string(tc.want))
			if tc.cause != nil {
				require.ErrorIs(t, err, tc.cause)
			} else {
				require.NoError(t, mismatch.Cause)
			}
		})
	}
	_, err := chains.VerifyCommitments(nil, nil, chains.CommitmentRules{})
	require.Error(t, err)
}

func TestVerifyCommitmentsUnknownTxType(t *testing.T) {
	unknown := func(t *testing.T) (*model.Block, []*model.Receipt) {
		b, rs := honestBlock(t)
		// Two transactions of one unknown type: an opaque one and one with no
		// canonical encoding.
		b.Transactions[0].Type, b.Transactions[0].Opaque = 0x77, true
		b.Transactions[1].Type, b.Transactions[1].Raw = 0x77, nil
		rs[0].Type, rs[1].Type = 0x77, 0x77
		return b, rs
	}

	t.Run("refused", func(t *testing.T) {
		b, rs := unknown(t)
		_, err := chains.VerifyCommitments(b, rs, chains.CommitmentRules{RefuseUnknownTxTypes: true})
		require.ErrorIs(t, err, chains.ErrUnsupportedTxType)
		require.NotErrorIs(t, err, chains.ErrCommitmentMismatch)
		var refused *chains.UnsupportedTxTypeError
		require.ErrorAs(t, err, &refused)
		require.Equal(t, &chains.UnsupportedTxTypeError{Number: 1, Type: 0x77, TxHash: b.Transactions[0].Hash}, refused)
		require.Contains(t, err.Error(), "block 1")
		require.Contains(t, err.Error(), "transaction type 0x77")
		require.Contains(t, err.Error(), b.Transactions[0].Hash.Hex())
	})
	t.Run("roots skipped", func(t *testing.T) {
		b, rs := unknown(t)
		report, err := chains.VerifyCommitments(b, rs, chains.CommitmentRules{})
		require.NoError(t, err)
		require.Equal(t, chains.CommitmentReport{
			Skipped:      []chains.Commitment{chains.CommitmentTxRoot, chains.CommitmentReceiptRoot},
			UnknownTypes: []uint8{0x77},
		}, report)
	})
	for name, tc := range map[string]struct {
		alter func([]*model.Receipt)
		want  chains.Commitment
	}{
		"gas still compared":   {func(rs []*model.Receipt) { rs[2].CumulativeGasUsed++ }, chains.CommitmentGasUsed},
		"bloom still compared": {func(rs []*model.Receipt) { rs[0].Bloom = make([]byte, 1) }, chains.CommitmentBloom},
		"log address against the receipt bloom": {func(rs []*model.Receipt) {
			rs[1].Logs[0].Address = common.Address{0xaa}
		}, chains.CommitmentBloom},
		"nil log": {func(rs []*model.Receipt) { rs[1].Logs[0] = nil }, chains.CommitmentBloom},
		"receipt of another number": {func(rs []*model.Receipt) {
			rs[1].BlockNumber, rs[1].Logs[0].Address = 99, common.Address{0xaa}
		}, chains.CommitmentBloom},
	} {
		t.Run(name, func(t *testing.T) {
			b, rs := unknown(t)
			tc.alter(rs)
			_, err := chains.VerifyCommitments(b, rs, chains.CommitmentRules{})
			var mismatch *chains.CommitmentError
			require.ErrorAs(t, err, &mismatch)
			require.Equal(t, tc.want, mismatch.Commitment)
			require.Equal(t, b.Number, mismatch.Number)
		})
	}
}

func TestVerifyCommitmentsEmptyBlock(t *testing.T) {
	empty := func(number uint64) *model.Block {
		return &model.Block{Number: number, TxRoot: types.EmptyTxsHash, ReceiptRoot: types.EmptyReceiptsHash, Bloom: make([]byte, types.BloomByteLength)}
	}
	_, err := chains.VerifyCommitments(empty(1), nil, chains.CommitmentRules{})
	require.NoError(t, err)

	// A genesis file may set gasUsed: it is not the result of an execution.
	genesis := empty(0)
	genesis.GasUsed = 5
	_, err = chains.VerifyCommitments(genesis, nil, chains.CommitmentRules{})
	require.NoError(t, err)

	// With transactions, block 0 is checked like any other.
	first, rs := honestBlock(t)
	first.Number = 0
	first.GasUsed++
	_, err = chains.VerifyCommitments(first, rs, chains.CommitmentRules{})
	require.ErrorIs(t, err, chains.ErrGasUsedTotal)

	cases := map[chains.Commitment]func(*model.Block){
		chains.CommitmentTxRoot:      func(b *model.Block) { b.TxRoot = common.Hash{1} },
		chains.CommitmentGasUsed:     func(b *model.Block) { b.GasUsed = 5 },
		chains.CommitmentBloom:       func(b *model.Block) { b.Bloom[0] = 1 },
		chains.CommitmentReceiptRoot: func(b *model.Block) { b.ReceiptRoot = common.Hash{1} },
	}
	for want, alter := range cases {
		b := empty(1)
		alter(b)
		_, err := chains.VerifyCommitments(b, nil, chains.CommitmentRules{})
		var mismatch *chains.CommitmentError
		require.ErrorAs(t, err, &mismatch, want)
		require.Equal(t, want, mismatch.Commitment)
	}
}

func TestSharedCommitmentRules(t *testing.T) {
	require.Equal(t, types.EmptyTxsHash, chains.ListRoot(nil))
	b, rs := honestBlock(t)
	var txs, receipts [][]byte
	for i, tx := range b.Transactions {
		txs = append(txs, tx.Raw)
		enc, err := chains.EncodeReceipt(rs[i].Type, rs[i])
		require.NoError(t, err)
		receipts = append(receipts, enc)
	}
	require.NoError(t, chains.CheckTxRoot(b, txs))
	require.NoError(t, chains.CheckReceiptRoot(b, receipts))
	require.NoError(t, chains.CheckGasUsed(b, rs))
	require.NoError(t, chains.CheckBloom(b, rs))
	require.NoError(t, chains.CheckLogsBloom(rs))
	require.ErrorIs(t, chains.CheckTxRoot(b, txs[:1]), chains.ErrCommitmentMismatch)
	require.ErrorIs(t, chains.CheckReceiptRoot(b, receipts[:1]), chains.ErrCommitmentMismatch)
	require.ErrorIs(t, chains.CheckGasUsed(b, rs[:1]), chains.ErrGasUsedTotal)
	require.ErrorIs(t, chains.CheckBloom(b, rs[:1]), chains.ErrCommitmentMismatch)
	require.ErrorIs(t, chains.CheckLogsBloom([]*model.Receipt{nil}), chains.ErrCommitmentMismatch)
}

// The encoding built from the model is byte for byte the consensus encoding.
func TestEncodeReceiptMatchesConsensusEncoding(t *testing.T) {
	logs := []*types.Log{
		{Address: common.Address{1}, Topics: []common.Hash{{2}, {3}}, Data: []byte{4}},
		{Address: common.Address{5}},
	}
	for _, typ := range []uint8{0, 1, 2, 3, 4, 0x16} {
		for _, status := range []uint64{types.ReceiptStatusFailed, types.ReceiptStatusSuccessful} {
			r := &types.Receipt{Type: typ, Status: status, CumulativeGasUsed: 70_000, Logs: logs}
			r.Bloom = types.CreateBloom(r)
			// go-ethereum writes only the type byte of a type it does not
			// know; such a chain uses the fee market receipt layout.
			known := *r
			if typ > types.SetCodeTxType {
				known.Type = types.DynamicFeeTxType
			}
			var want bytes.Buffer
			types.Receipts{&known}.EncodeIndex(0, &want)
			wantBytes := want.Bytes()
			if typ > types.SetCodeTxType {
				wantBytes[0] = typ
			}

			got, err := chains.EncodeReceipt(typ, gethconv.ReceiptFromGeth(r))
			require.NoError(t, err)
			require.Equal(t, wantBytes, got, "type %#x status %d", typ, status)
		}
	}
}

func TestEncodeReceiptRefuses(t *testing.T) {
	valid := func() *model.Receipt {
		return &model.Receipt{Status: 1, Bloom: make([]byte, types.BloomByteLength), Logs: []*model.Log{{}}}
	}
	_, err := chains.EncodeReceipt(0x7f, valid())
	require.NoError(t, err)
	_, err = chains.EncodeReceipt(0x80, valid())
	require.Error(t, err)
	_, err = chains.EncodeReceipt(0, nil)
	require.Error(t, err)
	for name, alter := range map[string]func(*model.Receipt){
		"status":     func(r *model.Receipt) { r.Status = 2 },
		"no bloom":   func(r *model.Receipt) { r.Bloom = nil },
		"long bloom": func(r *model.Receipt) { r.Bloom = make([]byte, types.BloomByteLength+1) },
		"nil log":    func(r *model.Receipt) { r.Logs = []*model.Log{nil} },
	} {
		r := valid()
		alter(r)
		_, err := chains.EncodeReceipt(0, r)
		require.Error(t, err, name)
	}
}
