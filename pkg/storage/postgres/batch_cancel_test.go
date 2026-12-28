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

// TestCanceledBatchLeavesNoGoroutine cancels a block's queued writes while
// their answer is awaited, as a shutdown does. pgx before 5.9 kept the
// goroutine that watched the context.
func TestCanceledBatchLeavesNoGoroutine(t *testing.T) {
	s := newTestStore(t)
	require.NoError(t, s.pool.Ping(t.Context()))
	before := goleak.IgnoreCurrent()

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	_, tx, err := s.BeginBlock(ctx)
	require.NoError(t, err)
	bt, ok := tx.(*blockTx)
	require.True(t, ok)
	bt.queue("SELECT pg_sleep(30)")
	time.AfterFunc(50*time.Millisecond, cancel)
	require.ErrorIs(t, bt.flush(ctx), context.Canceled)
	tx.Rollback()

	// The pool ends the broken connection in the background.
	require.Eventually(t, func() bool { return s.pool.Stat().TotalConns() == 0 },
		20*time.Second, 10*time.Millisecond)
	require.NoError(t, goleak.Find(before))
	require.NoError(t, s.pool.Ping(t.Context()), "the pool opens another connection")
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
