package anomaly_test

import (
	"math/big"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/0xmhha/indexer-go/pkg/anomaly"
	"github.com/0xmhha/indexer-go/pkg/core/model"
)

func blockInput() anomaly.BlockInput {
	to := account
	return anomaly.BlockInput{
		ChainID: 8283,
		Block: &model.Block{Hash: blockHash, Number: 7, ParentHash: common.HexToHash("0x06"), Time: 100,
			Transactions: []*model.Transaction{{Hash: txHash, From: account, To: &to, Value: big.NewInt(5)}}},
		Receipts: []*model.Receipt{{TxHash: txHash, BlockHash: blockHash, Status: model.ReceiptStatusSuccessful,
			Logs: []*model.Log{{Address: account, Topics: []common.Hash{txHash}, Data: []byte{1}, Index: 3}}}},
		ReorgDepth: 4,
		Consensus:  &anomaly.Consensus{Round: 1, Validators: []common.Address{account}, Signers: []common.Address{account}},
	}
}

func TestNewBlockAnalysisViewRefusals(t *testing.T) {
	tests := []struct {
		name   string
		change func(*anomaly.BlockInput)
		want   error
	}{
		{"no chain id", func(in *anomaly.BlockInput) { in.ChainID = 0 }, anomaly.ErrMissingChainID},
		{"no block", func(in *anomaly.BlockInput) { in.Block = nil }, anomaly.ErrBlockData},
		{"no block hash", func(in *anomaly.BlockInput) { in.Block.Hash = common.Hash{} }, anomaly.ErrMissingBlockHash},
		{"receipt missing", func(in *anomaly.BlockInput) { in.Receipts = nil }, anomaly.ErrBlockData},
		{"nil transaction", func(in *anomaly.BlockInput) { in.Block.Transactions[0] = nil }, anomaly.ErrBlockData},
		{"nil receipt", func(in *anomaly.BlockInput) { in.Receipts[0] = nil }, anomaly.ErrBlockData},
		{"receipt of another transaction", func(in *anomaly.BlockInput) { in.Receipts[0].TxHash = blockHash }, anomaly.ErrBlockData},
		{"receipt of another block", func(in *anomaly.BlockInput) { in.Receipts[0].BlockHash = txHash }, anomaly.ErrBlockData},
		{"log of another block", func(in *anomaly.BlockInput) { in.Receipts[0].Logs[0].BlockHash = txHash }, anomaly.ErrBlockData},
		{"log of another transaction", func(in *anomaly.BlockInput) { in.Receipts[0].Logs[0].TxHash = blockHash }, anomaly.ErrBlockData},
		{"removed log", func(in *anomaly.BlockInput) { in.Receipts[0].Logs[0].Removed = true }, anomaly.ErrBlockData},
		{"log index repeated", func(in *anomaly.BlockInput) {
			r := in.Receipts[0]
			r.Logs = append(r.Logs, &model.Log{Index: 3})
		}, anomaly.ErrBlockData},
		{"log index falls in the next transaction", func(in *anomaly.BlockInput) {
			in.Block.Transactions = append(in.Block.Transactions, &model.Transaction{Hash: blockHash, Value: big.NewInt(0)})
			in.Receipts = append(in.Receipts, &model.Receipt{TxHash: blockHash, Logs: []*model.Log{{Index: 2}}})
		}, anomaly.ErrBlockData},
		{"no value", func(in *anomaly.BlockInput) { in.Block.Transactions[0].Value = nil }, anomaly.ErrBlockData},
		{"nil log", func(in *anomaly.BlockInput) { in.Receipts[0].Logs[0] = nil }, anomaly.ErrBlockData},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			in := blockInput()
			tt.change(&in)
			_, err := anomaly.NewBlockAnalysisView(in)
			require.ErrorIs(t, err, tt.want)
		})
	}
}

// Logs that name their block and transaction, and gaps between indexes, are
// accepted.
func TestBlockAnalysisViewTransactionFields(t *testing.T) {
	in := blockInput()
	in.Block.Transactions[0].Type, in.Block.Transactions[0].Opaque = 0x7e, true
	in.Block.Transactions[0].Value = nil // the node reported none
	log := in.Receipts[0].Logs[0]
	log.BlockHash, log.TxHash = blockHash, txHash
	in.Receipts[0].Logs = append(in.Receipts[0].Logs, &model.Log{Index: 9})
	v, err := anomaly.NewBlockAnalysisView(in)
	require.NoError(t, err)
	tx := v.Transactions()[0]
	assert.EqualValues(t, 0x7e, tx.Type)
	assert.True(t, tx.Opaque)
	assert.Nil(t, tx.Value)
	assert.Len(t, tx.Logs, 2)
}

// Neither the caller's input nor what a detector reads can change the view.
func TestBlockAnalysisViewIsReadOnly(t *testing.T) {
	in := blockInput()
	v, err := anomaly.NewBlockAnalysisView(in)
	require.NoError(t, err)
	want, _ := anomaly.NewBlockAnalysisView(blockInput())

	scribble := func(txs []anomaly.Transaction, c anomaly.Consensus) {
		txs[0].To[0] ^= 0xff
		txs[0].Value.SetInt64(99)
		txs[0].Logs[0].Topics[0] = common.Hash{}
		txs[0].Logs[0].Data[0] = 9
		c.Validators[0], c.Signers[0] = common.Address{}, common.Address{}
	}
	c, ok := v.Consensus()
	require.True(t, ok)
	scribble(v.Transactions(), c)

	in.Block.Transactions[0].Value.SetInt64(42)
	*in.Block.Transactions[0].To = common.Address{}
	in.Receipts[0].Logs[0].Data[0] = 8
	in.Receipts[0].Logs[0].Topics[0] = common.Hash{}
	in.Consensus.Validators[0], in.Consensus.Signers[0] = common.Address{}, common.Address{}

	assert.Equal(t, want, v)
	assert.EqualValues(t, 7, v.Number())
	assert.EqualValues(t, 100, v.Time())
	assert.EqualValues(t, 4, v.ReorgDepth())
	assert.Equal(t, blockHash, v.Hash())
	assert.Equal(t, common.HexToHash("0x06"), v.ParentHash())
	assert.EqualValues(t, 8283, v.ChainID())
	tx := v.Transactions()[0]
	assert.True(t, tx.Succeeded)
	assert.EqualValues(t, 3, tx.Logs[0].Index)
}
