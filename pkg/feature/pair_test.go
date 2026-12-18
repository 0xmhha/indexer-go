package feature_test

import (
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/stretchr/testify/require"

	"github.com/0xmhha/indexer-go/pkg/core/model"
	"github.com/0xmhha/indexer-go/pkg/feature"
)

func pairBlock() *feature.Block {
	h := []common.Hash{{1}, {2}, {3}}
	return &feature.Block{
		Model: &model.Block{Transactions: []*model.Transaction{{Hash: h[0]}, {Hash: h[1]}, {Hash: h[2]}}},
		// receipts in another order than the transactions; none for h[1]
		Receipts: []*model.Receipt{{TxHash: h[2], Status: 1}, {TxHash: h[0], Status: 0}},
	}
}

// Transactions pair by hash from the model alone: a block without the
// go-ethereum view still gives its pairs.
func TestTransactionsWithoutGethView(t *testing.T) {
	got := pairBlock().Transactions()
	require.Len(t, got, 2)
	require.Equal(t, 0, got[0].Index)
	require.Equal(t, common.Hash{1}, got[0].Tx.Hash)
	require.Equal(t, uint64(0), got[0].Receipt.Status)
	require.Equal(t, 2, got[1].Index)
	require.Equal(t, common.Hash{3}, got[1].Tx.Hash)
	require.Equal(t, uint64(1), got[1].Receipt.Status)
	for _, p := range got {
		require.Nil(t, p.GethTx)
		require.Nil(t, p.GethReceipt)
	}
}

// With the view present, the go-ethereum values keep the model's indexes.
func TestTransactionsKeepGethViewWhenPresent(t *testing.T) {
	b := pairBlock()
	txs := make(types.Transactions, 3)
	for i := range txs {
		txs[i] = types.NewTx(&types.LegacyTx{Nonce: uint64(i)})
	}
	b.Geth = types.NewBlockWithHeader(&types.Header{}).WithBody(types.Body{Transactions: txs})
	b.GethReceipts = types.Receipts{{Status: 1}, {Status: 0}}

	got := b.Transactions()
	require.Len(t, got, 2)
	require.Equal(t, uint64(0), got[0].GethTx.Nonce())
	require.Equal(t, b.GethReceipts[1], got[0].GethReceipt)
	require.Equal(t, uint64(2), got[1].GethTx.Nonce())
	require.Equal(t, b.GethReceipts[0], got[1].GethReceipt)
}

// Two transactions with the same hash both pair with the receipt of that
// hash that comes last, as before the go-ethereum view was optional.
func TestTransactionsDuplicateHashPairWithLastReceipt(t *testing.T) {
	h := common.Hash{7}
	b := &feature.Block{
		Model:    &model.Block{Transactions: []*model.Transaction{{Hash: h}, {Hash: h}}},
		Receipts: []*model.Receipt{{TxHash: h, Status: 0}, {TxHash: h, Status: 1}},
	}
	got := b.Transactions()
	require.Len(t, got, 2)
	require.Equal(t, uint64(1), got[0].Receipt.Status)
	require.Equal(t, uint64(1), got[1].Receipt.Status)
}
