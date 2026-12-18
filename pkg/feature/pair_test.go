package feature_test

import (
	"testing"

	"github.com/ethereum/go-ethereum/common"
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

// Transactions pair by hash from the model alone.
func TestTransactionsPairByHash(t *testing.T) {
	got := pairBlock().Transactions()
	require.Len(t, got, 2)
	require.Equal(t, 0, got[0].Index)
	require.Equal(t, common.Hash{1}, got[0].Tx.Hash)
	require.Equal(t, uint64(0), got[0].Receipt.Status)
	require.Equal(t, 2, got[1].Index)
	require.Equal(t, common.Hash{3}, got[1].Tx.Hash)
	require.Equal(t, uint64(1), got[1].Receipt.Status)
}

// Two transactions with the same hash both pair with the receipt of that
// hash that comes last,.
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
