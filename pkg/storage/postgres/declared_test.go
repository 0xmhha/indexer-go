package postgres

import (
	"context"
	"math/big"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/0xmhha/indexer-go/pkg/core/port"
	"github.com/0xmhha/indexer-go/pkg/core/port/porttest"
	"github.com/0xmhha/indexer-go/pkg/declared"
	"github.com/0xmhha/indexer-go/pkg/query"
)

// declaredOptions are the options of a store on schema with the table of
// porttest.DeclaredSpec.
func declaredOptions(t *testing.T, schema string) Options {
	t.Helper()
	plan, err := declared.Compile(porttest.DeclaredSpec())
	require.NoError(t, err)
	table, err := plan.Tables[0].Schema()
	require.NoError(t, err)
	ddl, err := table.DDL()
	require.NoError(t, err)
	column := func(name string, kind query.Kind, opaque bool) query.Column {
		return query.Column{Name: name, Kind: kind, Opaque: opaque}
	}
	core, err := query.CoreCatalog()
	require.NoError(t, err)
	catalog, err := core.Extend([]query.Table{{Name: table.Name, UniqueKeys: [][]string{table.PrimaryKey}, Columns: []query.Column{
		column("block_number", query.KindBigint, false), column("log_index", query.KindBigint, false),
		column("tx_hash", query.KindBytes, false), column("address", query.KindBytes, false),
		column("block_time", query.KindBigint, false), column("id", query.KindNumeric, false),
		column("owner", query.KindBytes, false), column("open", query.KindBool, false),
		column("data", query.KindBytes, true), column("note", query.KindText, true), column("tags", query.KindJSON, true),
	}}}, nil)
	require.NoError(t, err)
	return Options{DSN: testDSN(t), Schema: schema, MaxConns: 4, Catalog: catalog, Extensions: []Extension{{
		Namespace: table.Name, Migrations: []ExtensionMigration{{Version: 1, Name: "table", Statements: []string{ddl}}},
	}}}
}

func openDeclared(t *testing.T, opts Options) *Store {
	t.Helper()
	s, err := Open(t.Context(), opts)
	require.NoError(t, err)
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func TestDeclaredTableContract(t *testing.T) {
	testDSN(t)
	porttest.DeclaredTables(t, func(t *testing.T) any { return openDeclared(t, declaredOptions(t, newTestSchema(t))) })
}

// TestDeclaredTableUndo: a declared table is tracked for undo; a row written
// again by a backfill, which has no height, leaves the live row alone, and a
// reset in a block transaction that rolls back changes nothing.
func TestDeclaredTableUndo(t *testing.T) {
	s := openDeclared(t, declaredOptions(t, newTestSchema(t)))
	ctx := context.Background()
	tracked := trackedTables(t, s)
	assert.True(t, tracked["declared_items"])

	row := &port.DeclaredRow{Table: "items", BlockNumber: 5, Fields: []port.DeclaredField{
		{Column: "id", Kind: query.KindNumeric}, {Column: "owner", Kind: query.KindBytes}}}
	require.ErrorIs(t, s.SaveDeclaredRow(ctx, row), port.ErrInvalidData, "no number")
	write := func(height *uint64, fn func(ctx context.Context) error) {
		t.Helper()
		txCtx, tx, err := s.BeginBlock(ctx)
		require.NoError(t, err)
		if height != nil {
			tx.SetHeight(*height)
		}
		require.NoError(t, fn(txCtx))
		require.NoError(t, tx.Commit())
	}
	count := func() (n int) {
		require.NoError(t, s.pool.QueryRow(ctx, "SELECT count(*) FROM declared_items WHERE undo_height = 5").Scan(&n))
		return n
	}
	insert := func(ctx context.Context) error {
		_, err := s.q(ctx).Exec(ctx, `INSERT INTO declared_items (block_number, log_index, tx_hash, address, block_time, id, owner, open, data, note, tags)
			VALUES (5, 0, decode(repeat('00', 32), 'hex'), decode(repeat('00', 20), 'hex'), 0, 1, decode(repeat('00', 20), 'hex'), true, '', '', '[]')
			ON CONFLICT (block_number, log_index) DO NOTHING`)
		return err
	}
	height := uint64(5)
	write(&height, insert)
	write(nil, insert)
	assert.Equal(t, 1, count())

	txCtx, tx, err := s.BeginBlock(ctx)
	require.NoError(t, err)
	require.NoError(t, s.ResetDeclaredTable(txCtx, "items"))
	tx.Rollback()
	assert.Equal(t, 1, count(), "the old table is left")
	write(nil, func(ctx context.Context) error { return s.ResetDeclaredTable(ctx, "items") })
	assert.Zero(t, count())
	assert.True(t, trackedTables(t, s)["declared_items"])
}

// TestDeclaredTableOfAnotherDefinition: a table with rows is refused when its
// definition differs; a rebuildable one opens and serves nothing until it is
// reset; an empty one is created again.
func TestDeclaredTableOfAnotherDefinition(t *testing.T) {
	schema := newTestSchema(t)
	opts := declaredOptions(t, schema)
	opts.Extensions[0].SingleTable = true
	s := openDeclared(t, opts)
	row := &port.DeclaredRow{Table: "items", BlockNumber: 5, Fields: []port.DeclaredField{
		{Column: "id", Kind: query.KindNumeric, Value: port.RelationalValue{Numeric: big.NewInt(1)}},
		{Column: "owner", Kind: query.KindBytes, Value: port.RelationalValue{Bytes: make([]byte, 20)}},
		{Column: "open", Kind: query.KindBool}, {Column: "data", Kind: query.KindBytes},
		{Column: "note", Kind: query.KindText}, {Column: "tags", Kind: query.KindJSON, Value: port.RelationalValue{Text: "[]"}}}}
	require.NoError(t, s.SaveDeclaredRow(t.Context(), row))

	changed := declaredOptions(t, schema)
	e := &changed.Extensions[0]
	e.SingleTable = true
	e.Migrations[0].Statements = append(e.Migrations[0].Statements, "COMMENT ON TABLE declared_items IS 'changed'")
	_, err := Open(t.Context(), changed)
	require.ErrorContains(t, err, "declared_items migration 1 differs")

	e.Rebuildable = true
	s = openDeclared(t, changed)
	q := port.DeclaredQuery{Table: "items", OrderBy: []string{"block_number"}, Limit: 5}
	_, _, err = s.ListDeclaredRows(t.Context(), q)
	require.ErrorIs(t, err, port.ErrInvalidData)
	require.ErrorIs(t, s.SaveDeclaredRow(t.Context(), row), port.ErrInvalidData)
	require.NoError(t, s.ResetDeclaredTable(t.Context(), "items"))
	require.NoError(t, s.SaveDeclaredRow(t.Context(), row))
	rows, _, err := s.ListDeclaredRows(t.Context(), q)
	require.NoError(t, err)
	assert.Len(t, rows, 1)

	_, err = s.pool.Exec(t.Context(), "DELETE FROM declared_items")
	require.NoError(t, err)
	readOnly := opts
	readOnly.ReadOnly = true
	_, err = Open(t.Context(), readOnly)
	require.ErrorContains(t, err, "start an ingest process")
	s = openDeclared(t, opts)
	require.NoError(t, s.SaveDeclaredRow(t.Context(), row))
}

// TestDeclaredTableRefusedInExecutionMode: execution mode rewinds past the
// undo of extension tables, so its database takes none.
func TestDeclaredTableRefusedInExecutionMode(t *testing.T) {
	schema := newTestSchema(t)
	s := openTestStore(t, schema, false)
	zero := "decode('" + strings.Repeat("00", 32) + "', 'hex')"
	_, err := s.pool.Exec(t.Context(), "INSERT INTO exec_rewinds VALUES (true, 1, 1, 1, "+zero+", "+zero+", 2, 0, "+zero+", "+zero+")")
	require.NoError(t, err)
	_, err = Open(t.Context(), declaredOptions(t, schema))
	require.ErrorContains(t, err, "execution mode takes no extension tables")
	assert.False(t, tableExists(t, schema, "declared_items"))
}
