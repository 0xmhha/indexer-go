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

// TestColumnFillRunsBesideIngest: a process that indexes a PostgreSQL
// database holding rows without the filter columns fills them while the live
// loop indexes on.
func TestColumnFillRunsBesideIngest(t *testing.T) {
	if !testOnPostgres() {
		t.Skip("runs with INDEXER_TEST_DRIVER=postgres")
	}
	sc := testchain.BuildDefault()
	srv := testchain.NewServer(sc.Chain)
	defer srv.Close()
	head := sc.Chain.Head()
	old := head - 2
	dir := filepath.Join(t.TempDir(), "db")
	sc.Chain.SetHead(old)
	runSession(t, srv, dir, 0, old)

	ctx := context.Background()
	conn, err := pgx.Connect(ctx, testPostgresDSN(t))
	require.NoError(t, err)
	defer func() { _ = conn.Close(ctx) }()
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
	defer app.Shutdown()
	run, cancel := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() { done <- app.Run(run) }()
	count := func(query string) (n int) {
		require.NoError(t, conn.QueryRow(ctx, query).Scan(&n))
		return n
	}
	assert.Eventually(t, func() bool {
		latest, err := app.storage.GetLatestHeight(ctx)
		return err == nil && latest == head && count("SELECT count(*) FROM meta WHERE name LIKE 'filter_columns_%'") == 0
	}, 20*time.Second, 50*time.Millisecond)
	cancel()
	require.ErrorIs(t, <-done, context.Canceled)

	assert.Positive(t, count("SELECT count(*) FROM transactions"))
	assert.Zero(t, count("SELECT count(*) FROM transactions WHERE tx_type IS NULL OR value IS NULL"))
	assert.Zero(t, count("SELECT count(*) FROM receipts WHERE gas_used IS NULL"))
}
