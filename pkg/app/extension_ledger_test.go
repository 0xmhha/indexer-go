package app

import (
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"

	"github.com/0xmhha/indexer-go/internal/config"
	"github.com/0xmhha/indexer-go/pkg/storage/postgres"
)

// TestEngineOwnsDeclaredNamespaces: a database with a declared_ extension
// this process did not register opens for indexing, for an API process and
// for a reindex, which removes the table's rows and keeps the ledger.
func TestEngineOwnsDeclaredNamespaces(t *testing.T) {
	if !testOnPostgres() {
		t.Skip("checks the extension ledger of the PostgreSQL store")
	}
	cfg := config.NewConfig()
	setTestDatabase(t, cfg, t.TempDir())
	db := &cfg.Database
	s, err := postgres.Open(t.Context(), postgres.Options{DSN: db.Postgres.DSN, Schema: db.Postgres.Schema, MaxConns: 2,
		Extensions: []postgres.Extension{{Namespace: "declared_x", Migrations: []postgres.ExtensionMigration{{
			Version: 1, Name: "table", Statements: []string{"CREATE TABLE declared_x (n bigint PRIMARY KEY); SELECT undo_by_height_track('declared_x')"},
		}}}}})
	require.NoError(t, err)
	require.NoError(t, s.Close())
	conn, err := pgx.Connect(t.Context(), db.Postgres.DSN)
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close(t.Context()) })
	table := pgx.Identifier{db.Postgres.Schema, "declared_x"}.Sanitize()
	_, err = conn.Exec(t.Context(), "INSERT INTO "+table+" (n) VALUES (1)")
	require.NoError(t, err)

	for _, readOnly := range []bool{false, true} {
		core, logs := observer.New(zapcore.WarnLevel)
		store, err := openStore(t.Context(), db, readOnly, nil, zap.New(core))
		require.NoError(t, err, "read-only %v", readOnly)
		require.NoError(t, store.Close())
		assert.Equal(t, 1, logs.FilterMessageSnippet("dormant").Len(), "the warning of Open reaches the logger")
	}

	require.NoError(t, reindexDatabases(cfg, zap.NewNop()))
	var rows, recorded int
	require.NoError(t, conn.QueryRow(t.Context(), "SELECT count(*) FROM "+table).Scan(&rows))
	require.NoError(t, conn.QueryRow(t.Context(), "SELECT count(*) FROM "+
		pgx.Identifier{db.Postgres.Schema, "schema_extension_migrations"}.Sanitize()).Scan(&recorded))
	assert.Zero(t, rows)
	assert.Equal(t, 1, recorded)
	require.NoError(t, clearDatabases(cfg, zap.NewNop()))
}
