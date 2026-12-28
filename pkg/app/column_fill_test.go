package app

import (
	"context"
	"path/filepath"
	"testing"
	"time"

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

func newColumnFillApp(t *testing.T) *columnFillApp {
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
	app := startApp(t, srv, dir)
	t.Cleanup(app.Shutdown)
	return &columnFillApp{App: app, chain: sc.Chain, conn: conn}
}

func (a *columnFillApp) count(t *testing.T, query string) (n int) {
	t.Helper()
	require.NoError(t, a.conn.QueryRow(context.Background(), query).Scan(&n))
	return n
}

// runUntilFilled runs the App, calls during once it runs, and stops it when
// the chain's head is indexed and the columns are filled.
func (a *columnFillApp) runUntilFilled(t *testing.T, during func()) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- a.Run(ctx) }()
	during()
	head := a.chain.Head()
	assert.Eventually(t, func() bool {
		latest, err := a.storage.GetLatestHeight(ctx)
		return err == nil && latest == head && a.count(t, "SELECT count(*) FROM meta WHERE name LIKE 'filter_columns_%'") == 0
	}, 20*time.Second, 50*time.Millisecond)
	cancel()
	require.ErrorIs(t, <-done, context.Canceled)

	assert.Positive(t, a.count(t, "SELECT count(*) FROM transactions"))
	assert.Zero(t, a.count(t, "SELECT count(*) FROM transactions WHERE tx_type IS NULL OR value IS NULL"))
	assert.Zero(t, a.count(t, "SELECT count(*) FROM receipts WHERE gas_used IS NULL"))
}

// TestColumnFillRunsBesideIngest: a process that indexes a PostgreSQL
// database holding rows without the filter columns fills them while the live
// loop indexes on.
func TestColumnFillRunsBesideIngest(t *testing.T) {
	newColumnFillApp(t).runUntilFilled(t, func() {})
}

// TestColumnFillRunsBesideReorg: the chain reorganizes below the rows that
// are being filled. Every row that is left holds its columns and is undone
// with its own block.
func TestColumnFillRunsBesideReorg(t *testing.T) {
	app := newColumnFillApp(t)
	app.runUntilFilled(t, func() {
		head := app.chain.Head()
		app.chain.Reorg(2)
		for range head {
			app.chain.AddBlockWithExtra([]byte("fork"))
		}
	})
	stored, err := app.storage.GetBlock(context.Background(), 3)
	require.NoError(t, err)
	assert.Equal(t, app.chain.Block(3).Block.Hash(), stored.Hash, "the fork is stored")
	assert.Zero(t, app.count(t, "SELECT count(*) FROM transactions WHERE undo_height IS DISTINCT FROM block_number"))
	assert.Zero(t, app.count(t, "SELECT count(*) FROM receipts WHERE undo_height IS DISTINCT FROM block_number"))
}
