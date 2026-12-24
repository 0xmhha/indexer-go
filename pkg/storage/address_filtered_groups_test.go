package storage

import (
	"context"
	"math/big"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/0xmhha/indexer-go/pkg/core/model"
	"github.com/0xmhha/indexer-go/pkg/core/port"
)

// TestFilteredAddressListAcrossGroups pages a selective filter over a list
// longer than several read groups, by offset and by cursor.
func TestFilteredAddressListAcrossGroups(t *testing.T) {
	const entries, every, limit = 1500, 7, 40
	ctx := context.Background()
	s, cleanup := setupTestStorage(t)
	defer cleanup()
	owner, other := common.Address{1}, common.Address{2}

	b := &model.Block{Number: 1, Hash: common.Hash{1}}
	var want []common.Hash
	for i := 0; i < entries; i++ {
		tx := &model.Transaction{
			Hash: common.BigToHash(big.NewInt(int64(i + 1))), From: owner, To: &other, Value: new(big.Int),
			BlockHash: b.Hash, BlockNumber: 1, Index: uint(i),
			Signature: model.Signature{V: big.NewInt(27), R: big.NewInt(1), S: big.NewInt(1)},
		}
		if i%every == 0 {
			tx.From, tx.To = other, &owner
			want = append(want, tx.Hash)
		}
		b.Transactions = append(b.Transactions, tx)
	}
	require.NoError(t, s.SetBlock(ctx, b))
	for _, tx := range b.Transactions {
		require.NoError(t, s.AddTransactionToAddressIndex(ctx, owner, tx.Hash))
	}

	filter := port.DefaultTransactionFilter()
	filter.TxType = port.TxTypeReceived
	list := func(page port.Page) ([]common.Hash, string) {
		got, next, err := s.GetTransactionsByAddressFiltered(ctx, owner, filter, page)
		require.NoError(t, err)
		hashes := []common.Hash{}
		for _, m := range got {
			hashes = append(hashes, m.Transaction.Hash)
		}
		return hashes, next
	}

	var byCursor []common.Hash
	page := port.FirstPage(limit)
	for {
		got, next := list(page)
		byCursor = append(byCursor, got...)
		if next == "" {
			break
		}
		page = port.Page{After: next, Limit: limit}
	}
	assert.Equal(t, want, byCursor)

	got, next := list(port.Page{Limit: limit, Offset: 100})
	assert.Equal(t, want[100:100+limit], got)
	rest, _ := list(port.Page{After: next, Limit: limit, Offset: 100}) // a cursor ignores the offset
	assert.Equal(t, want[100+limit:100+2*limit], rest)

	for _, offset := range []int{-1, -limit, -10 * limit} { // a negative offset skips nothing
		got, _ = list(port.Page{Limit: limit, Offset: offset})
		assert.Equal(t, want[:limit], got, "offset %d", offset)
	}

	got, next = list(port.Page{Limit: limit, Offset: len(want) - 3})
	assert.Equal(t, want[len(want)-3:], got)
	assert.Empty(t, next)
}
