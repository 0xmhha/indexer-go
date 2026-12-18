package postgres

import (
	"context"
	"math/big"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/stretchr/testify/require"

	"github.com/0xmhha/indexer-go/internal/userop"
	"github.com/0xmhha/indexer-go/pkg/core/model"
	"github.com/0xmhha/indexer-go/pkg/core/port"
)

// seedTransactions stores a block of n transactions, each with a receipt,
// and returns their hashes in block order.
func seedTransactions(t *testing.T, s *Store, height uint64, n int) []common.Hash {
	t.Helper()
	ctx := context.Background()
	b := &model.Block{Number: height, Hash: common.Hash{0xb1, byte(height)}}
	hashes := make([]common.Hash, n)
	for i := range hashes {
		hashes[i] = common.Hash{0xee, byte(height), byte(i >> 8), byte(i)}
		b.Transactions = append(b.Transactions, &model.Transaction{Hash: hashes[i], Nonce: uint64(i)})
	}
	bctx, tx, err := s.BeginBlock(ctx)
	require.NoError(t, err)
	tx.SetHeight(height)
	require.NoError(t, s.SetBlock(bctx, b))
	for i, h := range hashes {
		require.NoError(t, s.SetReceipt(bctx, &model.Receipt{TxHash: h, BlockNumber: height, BlockHash: b.Hash, TxIndex: uint(i), Logs: []*model.Log{}}))
	}
	require.NoError(t, s.SetLatestHeight(bctx, height))
	require.NoError(t, tx.Commit())
	return hashes
}

// batchSize is how many hashes the round trip tests read at once.
const batchSize = 100

// TestGetTransactionsOneRoundTrip: reading batchSize transactions is one
// query, not one per hash.
func TestGetTransactionsOneRoundTrip(t *testing.T) {
	seed := newTestStore(t)
	hashes := seedTransactions(t, seed, 1, batchSize)
	s, tracer := openCountingStore(t, seed)

	before := tracer.snapshot()
	txs, locs, err := s.GetTransactions(context.Background(), hashes)
	got := tracer.since(before)
	require.NoError(t, err)
	require.Len(t, txs, batchSize)
	require.Len(t, locs, batchSize)
	require.Equal(t, int64(1), got.RoundTrips, "round trips for %d hashes", batchSize)
	require.Equal(t, int64(1), got.Statements)
}

// TestGetReceiptsOneRoundTrip is the same for receipts.
func TestGetReceiptsOneRoundTrip(t *testing.T) {
	seed := newTestStore(t)
	hashes := seedTransactions(t, seed, 1, batchSize)
	s, tracer := openCountingStore(t, seed)

	before := tracer.snapshot()
	receipts, err := s.GetReceipts(context.Background(), hashes)
	got := tracer.since(before)
	require.NoError(t, err)
	require.Len(t, receipts, batchSize)
	require.Equal(t, int64(1), got.RoundTrips, "round trips for %d hashes", batchSize)
	require.Equal(t, int64(1), got.Statements)
}

// TestSingleWritesShareOneBatch: inside a block transaction the single
// writes of the user operation, set-code, internal transaction and ERC-721
// indexes are queued with the transaction's other writes. Calling them
// costs no round trip; the commit sends them as one batch, followed by the
// undo batch.
func TestSingleWritesShareOneBatch(t *testing.T) {
	seed := newTestStore(t)
	s, tracer := openCountingStore(t, seed)
	ctx := context.Background()

	var ops []*userop.UserOperation
	var auths []*port.SetCodeAuthorizationRecord
	for i := 0; i < 10; i++ {
		ops = append(ops, &userop.UserOperation{Hash: common.Hash{0x10, byte(i)}, Sender: common.Address{0x01}, BlockNumber: 1})
		auths = append(auths, &port.SetCodeAuthorizationRecord{TxHash: common.Hash{0x20}, AuthIndex: i, BlockNumber: 1, ChainID: big.NewInt(1)})
	}
	internals := []*port.InternalTransaction{{BlockNumber: 1, Index: 0, Type: "CALL", Value: big.NewInt(1)}}

	bctx, tx, err := s.BeginBlock(ctx)
	require.NoError(t, err)
	t.Cleanup(tx.Rollback) // a failed assertion must not leave the connection held
	before := tracer.snapshot()
	require.NoError(t, s.SaveUserOps(bctx, ops))
	require.NoError(t, s.SaveSetCodeAuthorizations(bctx, auths))
	require.NoError(t, s.SaveInternalTransactions(bctx, common.Hash{0x30}, internals))
	for i := 0; i < 5; i++ {
		require.NoError(t, s.SaveERC721Transfer(bctx, &port.ERC721Transfer{
			ContractAddress: common.Address{0x40}, TokenId: big.NewInt(int64(i)), TransactionHash: common.Hash{0x50}, LogIndex: uint(i), BlockNumber: 1,
		}))
	}
	calls := tracer.since(before)
	require.Equal(t, int64(0), calls.RoundTrips, "queued writes cost no round trip until the commit")
	tx.SetHeight(1)
	require.NoError(t, tx.Commit())
	total := tracer.since(before)
	require.Equal(t, int64(2), total.RoundTrips, "one batch of queued writes and one undo batch")
}
