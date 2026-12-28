package postgres

import (
	"context"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/require"
	"go.uber.org/goleak"

	"github.com/0xmhha/indexer-go/pkg/core/port"
)

// TestCanceledBatchLeavesNoGoroutine cancels a batch while its answer is
// awaited, as a shutdown does to a block's queued writes. pgx before 5.9
// kept the goroutine that watched the context.
func TestCanceledBatchLeavesNoGoroutine(t *testing.T) {
	s := newTestStore(t)
	// Open the connection first: only the batch may start goroutines.
	require.NoError(t, s.pool.Ping(t.Context()))
	before := goleak.IgnoreCurrent()

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	b := &pgx.Batch{}
	b.Queue("SELECT pg_sleep(30)")
	res := s.pool.SendBatch(ctx, b)
	time.AfterFunc(50*time.Millisecond, cancel)
	_, err := res.Exec()
	require.ErrorIs(t, err, context.Canceled)
	_ = res.Close()

	require.NoError(t, goleak.Find(before))
	require.NoError(t, s.pool.Ping(t.Context()), "the pool replaces the connection")
}

// TestBatchTransactionFailuresAreMarked: the transaction a batch began marks
// its failures as every other transaction of the pool does.
func TestBatchTransactionFailuresAreMarked(t *testing.T) {
	s := newTestStore(t)
	ctx := t.Context()

	plain := &pgx.Batch{}
	plain.Queue("SELECT 1")
	res := s.pool.SendBatch(ctx, plain)
	require.Nil(t, res.Tx(), "a batch that began no transaction")
	require.NoError(t, res.Close())

	b := &pgx.Batch{}
	b.BeginTx(pgx.TxOptions{})
	res = s.pool.SendBatch(ctx, b)
	_, err := res.Exec()
	require.NoError(t, err)
	tx := res.Tx()
	require.NotNil(t, tx)
	require.NoError(t, res.Close())
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	_, err = tx.Exec(ctx, "SELECT * FROM no_such_table")
	var marked *port.StoreError
	require.ErrorAs(t, err, &marked)
}
