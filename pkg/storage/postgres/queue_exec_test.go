package postgres

import (
	"context"
	"errors"
	"math/big"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/stretchr/testify/require"

	"github.com/0xmhha/indexer-go/pkg/core/port"
)

func erc721Transfer(i int) *port.ERC721Transfer {
	return &port.ERC721Transfer{
		ContractAddress: common.Address{0x40}, From: common.Address{0x01}, To: common.Address{0x02}, TokenId: big.NewInt(int64(i)),
		TransactionHash: common.Hash{0x50}, LogIndex: uint(i), BlockNumber: 1, Timestamp: 10,
	}
}

// TestQueueExecReadsOwnWrites: a write queued by queueExec is seen by the
// next read of the same block transaction, which sends the queue first.
func TestQueueExecReadsOwnWrites(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	bctx, tx, err := s.BeginBlock(ctx)
	require.NoError(t, err)
	t.Cleanup(tx.Rollback)

	require.NoError(t, s.SaveERC721Transfer(bctx, erc721Transfer(1)))
	require.NotNil(t, s.boundTx(bctx).pending, "the writes are queued")
	got, err := s.GetERC721Transfer(bctx, common.Hash{0x50}, 1)
	require.NoError(t, err)
	require.Equal(t, uint64(1), got.BlockNumber)
	owner, err := s.GetERC721Owner(bctx, common.Address{0x40}, big.NewInt(1))
	require.NoError(t, err)
	require.Equal(t, common.Address{0x02}, owner)
	require.NoError(t, tx.Commit())
}

// breakSecondStatement drops the table SaveERC721Transfer writes second, so
// its first statement succeeds and its second fails.
func breakSecondStatement(t *testing.T, s *Store) {
	t.Helper()
	_, err := s.pool.Exec(context.Background(), "DROP TABLE nft_owners")
	require.NoError(t, err)
}

// TestQueueExecOutsideBlockTxIsAtomic: without a block transaction the
// method's own transaction holds both statements, so a failing second one
// leaves no trace of the first.
func TestQueueExecOutsideBlockTxIsAtomic(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	breakSecondStatement(t, s)

	err := s.SaveERC721Transfer(ctx, erc721Transfer(1))
	require.Error(t, err)
	var n int
	require.NoError(t, s.pool.QueryRow(ctx, "SELECT count(*) FROM erc721_transfers").Scan(&n))
	require.Zero(t, n, "the first statement was rolled back with the second")
}

// TestQueueExecErrorFailsCommit: inside a block transaction a failing queued
// write surfaces at the commit, which fails and stores nothing. The
// database error stays reachable for classification.
func TestQueueExecErrorFailsCommit(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	breakSecondStatement(t, s)

	bctx, tx, err := s.BeginBlock(ctx)
	require.NoError(t, err)
	t.Cleanup(tx.Rollback)
	require.NoError(t, s.SaveERC721Transfer(bctx, erc721Transfer(1)), "the failure is deferred to the commit")
	err = tx.Commit()
	require.Error(t, err)
	var pgErr *pgconn.PgError
	require.True(t, errors.As(err, &pgErr), "SQLSTATE stays visible: %v", err)
	require.Equal(t, "42P01", pgErr.Code)
	var n int
	require.NoError(t, s.pool.QueryRow(ctx, "SELECT count(*) FROM erc721_transfers").Scan(&n))
	require.Zero(t, n)
}
