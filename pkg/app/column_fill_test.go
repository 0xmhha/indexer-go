package app

import (
	"context"
	"math/big"
	"path/filepath"
	"testing"
	"time"

	"github.com/ethereum/go-ethereum/core/types"
	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/0xmhha/indexer-go/pkg/testchain"
)

// columnFillApp is an App about to index the chain of a PostgreSQL database
// whose first blocks were stored without the filter columns.
type columnFillApp struct {
	*App
	chain *testchain.Chain
	conn  *pgx.Conn
}

// newColumnFillApp calls beforeStart, unless it is nil, between the forgetting
// of the columns and the start of the App.
func newColumnFillApp(t *testing.T, beforeStart func(*testchain.Chain)) *columnFillApp {
	t.Helper()
	if !testOnPostgres() {
		t.Skip("runs with INDEXER_TEST_DRIVER=postgres")
	}
	sc := testchain.BuildDefault()
	srv := testchain.NewServer(sc.Chain)
	t.Cleanup(srv.Close)
	head := sc.Chain.Head()
	old := head - 2
	dir := filepath.Join(t.TempDir(), "db")
	sc.Chain.SetHead(old)
	runSession(t, srv, dir, 0, old)

	ctx := context.Background()
	conn, err := pgx.Connect(ctx, testPostgresDSN(t))
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close(ctx) })
	_, err = conn.Exec(ctx, "SET search_path TO "+pgx.Identifier{testSchema(dir)}.Sanitize())
	require.NoError(t, err)
	for _, q := range []string{
		"UPDATE transactions SET tx_type = NULL, value = NULL, method_selector = NULL",
		"UPDATE receipts SET gas_used = NULL",
	} {
		_, err = conn.Exec(ctx, q)
		require.NoError(t, err)
	}
	_, err = conn.Exec(ctx, "INSERT INTO meta (name, value) VALUES ('filter_columns_pending', int8send($1))", int64(old))
	require.NoError(t, err)

	sc.Chain.SetHead(head)
	if beforeStart != nil {
		beforeStart(sc.Chain)
	}
	app := startApp(t, srv, dir)
	t.Cleanup(app.Shutdown)
	return &columnFillApp{App: app, chain: sc.Chain, conn: conn}
}

func (a *columnFillApp) count(t *testing.T, query string) (n int) {
	t.Helper()
	require.NoError(t, a.conn.QueryRow(context.Background(), query).Scan(&n))
	return n
}

// waitFilled waits until the chain's head is indexed and the columns are
// filled. It polls here, not with Eventually, whose condition may still use
// the connection when it gives up.
func (a *columnFillApp) waitFilled(t *testing.T) {
	t.Helper()
	head := a.chain.Head()
	for deadline := time.Now().Add(30 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		latest, err := a.storage.GetLatestHeight(context.Background())
		require.NoError(t, err)
		block, err := a.storage.GetBlock(context.Background(), head)
		if latest == head && err == nil && block.Hash == a.chain.Block(head).Block.Hash() &&
			a.count(t, "SELECT count(*) FROM meta WHERE name LIKE 'filter_columns_%'") == 0 {
			return
		}
		require.True(t, time.Now().Before(deadline), "height %d of %d, or the columns are not filled", latest, head)
	}
}

// start runs the App until the test ends or stop is called.
func (a *columnFillApp) start(t *testing.T) (stop func()) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	var err error
	done := make(chan struct{})
	go func() {
		defer close(done)
		err = a.Run(ctx)
	}()
	wait := func() {
		cancel()
		<-done
	}
	t.Cleanup(wait) // before the App's shutdown, also when the test fails
	return func() {
		wait()
		require.ErrorIs(t, err, context.Canceled)
	}
}

func (a *columnFillApp) assertFilled(t *testing.T) {
	t.Helper()
	assert.Positive(t, a.count(t, "SELECT count(*) FROM transactions"))
	assert.Zero(t, a.count(t, "SELECT count(*) FROM transactions WHERE tx_type IS NULL OR value IS NULL"))
	assert.Zero(t, a.count(t, "SELECT count(*) FROM receipts WHERE gas_used IS NULL"))
}

// TestColumnFillRunsBesideIngest: a process that indexes a PostgreSQL
// database holding rows without the filter columns fills them while the live
// loop indexes on.
func TestColumnFillRunsBesideIngest(t *testing.T) {
	app := newColumnFillApp(t, nil)
	stop := app.start(t)
	app.waitFilled(t)
	stop()
	app.assertFilled(t)
}

// TestColumnFillAndReorg: the chain reorganizes below rows that lack the
// filter columns, or that were just filled. The fill and the rollback are
// commands of one writer, so these are the two orders. Rows below the fork
// keep their columns, rows above it are gone, and the fork's rows are
// complete.
func TestColumnFillAndReorg(t *testing.T) {
	const keep = 2
	fork := func(chain *testchain.Chain) {
		head := chain.Head()
		chain.Reorg(keep)
		from, to := testchain.NewAccount(0), testchain.NewAccount(1).Address
		for range head {
			chain.AddBlockWithExtra([]byte("fork"), testchain.TxSpec{From: from,
				Tx: &types.LegacyTx{To: &to, Value: big.NewInt(1), Gas: 21000, GasPrice: big.NewInt(2_000_000_000)}})
		}
	}
	check := func(t *testing.T, app *columnFillApp) {
		t.Helper()
		app.assertFilled(t)
		assert.Positive(t, app.count(t, "SELECT count(*) FROM transactions WHERE block_number BETWEEN 1 AND 2"), "rows below the fork")
		assert.Equal(t, app.chain.TxCount(), app.count(t, "SELECT count(*) FROM transactions"))
		assert.Equal(t, app.chain.TxCount(), app.count(t, "SELECT count(*) FROM receipts"))
		assert.Zero(t, app.count(t, "SELECT count(*) FROM transactions WHERE undo_height IS DISTINCT FROM block_number"))
		assert.Zero(t, app.count(t, "SELECT count(*) FROM receipts WHERE undo_height IS DISTINCT FROM block_number"))
	}
	t.Run("before the fill", func(t *testing.T) {
		// Starting the App rolls back; only running it fills.
		app := newColumnFillApp(t, fork)
		latest, err := app.storage.GetLatestHeight(context.Background())
		require.NoError(t, err)
		require.Equal(t, uint64(keep), latest, "rolled back")
		require.Positive(t, app.count(t, "SELECT count(*) FROM transactions"))
		require.Zero(t, app.count(t, "SELECT count(*) FROM transactions WHERE tx_type IS NOT NULL"), "not filled yet")
		stop := app.start(t)
		app.waitFilled(t)
		stop()
		check(t, app)
	})
	t.Run("after the fill", func(t *testing.T) {
		app := newColumnFillApp(t, nil)
		stop := app.start(t)
		app.waitFilled(t)
		fork(app.chain)
		app.waitFilled(t)
		stop()
		check(t, app)
	})
}
