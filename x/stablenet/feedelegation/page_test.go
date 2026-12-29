package feedelegation

import (
	"context"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/stretchr/testify/require"

	"github.com/0xmhha/indexer-go/pkg/core/port"
)

// Pages by cursor and pages by offset both cover the whole list, and the
// offset is ignored when a cursor is given (port.Page).
func TestFeePayerTxsPages(t *testing.T) {
	m, _ := newMetaStore(t)
	ctx := context.Background()
	payer := common.Address{1}
	var want []PayerTx
	for i := range 7 {
		tx := PayerTx{TxHash: common.Hash{byte(i + 1)}, BlockNumber: uint64(i / 2)}
		require.NoError(t, m.SetTxMeta(ctx, &TxMeta{TxHash: tx.TxHash, BlockNumber: tx.BlockNumber, FeePayer: payer}))
		want = append(want, tx)
	}

	for limit := 1; limit <= len(want)+1; limit++ {
		var byOffset []PayerTx
		for offset := 0; offset < len(want); offset += limit {
			txs, next, err := m.FeePayerTxs(ctx, payer, port.Page{Limit: limit, Offset: offset})
			require.NoError(t, err)
			require.Equal(t, offset+limit < len(want), next != "", "limit %d offset %d", limit, offset)
			byOffset = append(byOffset, txs...)
		}
		require.Equal(t, want, byOffset, "by offset, limit %d", limit)

		for _, offset := range []int{0, 2} {
			// The first page starts at the offset; the cursor pages that
			// follow keep sending it.
			var byCursor []PayerTx
			after := ""
			for {
				txs, next, err := m.FeePayerTxs(ctx, payer, port.Page{Limit: limit, Offset: offset, After: after})
				require.NoError(t, err)
				byCursor = append(byCursor, txs...)
				if next == "" {
					break
				}
				after = next
			}
			require.Equal(t, want[offset:], byCursor, "by cursor, limit %d offset %d", limit, offset)
		}
	}

	txs, next, err := m.FeePayerTxs(ctx, payer, port.Page{Offset: len(want)})
	require.NoError(t, err)
	require.Empty(t, txs)
	require.Empty(t, next)
}
