package postgres

import (
	"context"
	"encoding/binary"
	"errors"
	"math"
	"math/big"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ethereum/go-ethereum/common"
	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/0xmhha/indexer-go/pkg/core/model"
	"github.com/0xmhha/indexer-go/pkg/core/port"
)

// filterSchemaVersion is the migration that adds the filter columns.
const filterSchemaVersion = 26

// filterDownMarker precedes the documented down SQL, so the tests run the
// text an operator is given.
const filterDownMarker = "<!-- filter-columns-down -->"

// filterDownSQL returns the down SQL of the PostgreSQL documentation.
func filterDownSQL(t testing.TB) string {
	t.Helper()
	doc, err := os.ReadFile("../../../docs/CONFIG.md")
	require.NoError(t, err)
	_, rest, ok := strings.Cut(string(doc), filterDownMarker)
	require.True(t, ok, "docs/CONFIG.md has no %s", filterDownMarker)
	_, rest, ok = strings.Cut(rest, "```sql\n")
	require.True(t, ok)
	sql, _, ok := strings.Cut(rest, "```")
	require.True(t, ok)
	return sql
}

// schemaConn connects with search_path set to schema, as the operator does
// to run the down SQL.
func schemaConn(t *testing.T, schema string) *pgx.Conn {
	t.Helper()
	conn, err := pgx.Connect(t.Context(), testDSN(t))
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close(context.Background()) })
	_, err = conn.Exec(t.Context(), "SET search_path TO "+pgx.Identifier{schema}.Sanitize())
	require.NoError(t, err)
	return conn
}

// migrateTo builds schema as a build whose last migration is version did.
func migrateTo(t *testing.T, schema string, version int) *pgx.Conn {
	t.Helper()
	conn := schemaConn(t, schema)
	_, err := conn.Exec(t.Context(), "CREATE SCHEMA "+pgx.Identifier{schema}.Sanitize())
	require.NoError(t, err)
	_, err = conn.Exec(t.Context(), `CREATE TABLE schema_migrations (
		version integer PRIMARY KEY, name text NOT NULL, applied_at timestamptz NOT NULL DEFAULT now())`)
	require.NoError(t, err)
	ms, err := migrations()
	require.NoError(t, err)
	for _, m := range ms[:version] {
		require.NoError(t, pgx.BeginFunc(t.Context(), conn, func(tx pgx.Tx) error {
			if _, err := tx.Exec(t.Context(), m.sql); err != nil {
				return err
			}
			_, err := tx.Exec(t.Context(), "INSERT INTO schema_migrations (version, name) VALUES ($1, $2)", m.version, m.name)
			return err
		}), m.name)
	}
	return conn
}

// describeSchema lists what the catalog and the bookkeeping tables hold for
// schema, with the schema name replaced, so two schemas compare.
func describeSchema(t *testing.T, conn *pgx.Conn, schema string) []string {
	t.Helper()
	const catalog = `
	WITH rel AS (SELECT c.oid, c.relname, c.relkind FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace WHERE n.nspname = $1)
	SELECT 'relation ' || relname || ' ' || relkind::text FROM rel
	UNION ALL SELECT 'column ' || r.relname || ' ' || row_number() OVER (PARTITION BY r.oid ORDER BY a.attnum) || ' ' || a.attname || ' ' ||
			format_type(a.atttypid, a.atttypmod) || ' ' || a.attnotnull || ' ' || COALESCE(pg_get_expr(d.adbin, d.adrelid), '')
		FROM rel r JOIN pg_attribute a ON a.attrelid = r.oid AND a.attnum > 0 AND NOT a.attisdropped
		LEFT JOIN pg_attrdef d ON d.adrelid = r.oid AND d.adnum = a.attnum
	UNION ALL SELECT 'view ' || relname || ' ' || pg_get_viewdef(oid) FROM rel WHERE relkind = 'v'
	UNION ALL SELECT 'index ' || pg_get_indexdef(oid) FROM rel WHERE relkind IN ('i', 'I')
	UNION ALL SELECT 'trigger ' || pg_get_triggerdef(g.oid) FROM rel r JOIN pg_trigger g ON g.tgrelid = r.oid AND NOT g.tgisinternal
	UNION ALL SELECT 'constraint ' || r.relname || ' ' || pg_get_constraintdef(k.oid) FROM rel r JOIN pg_constraint k ON k.conrelid = r.oid
	UNION ALL SELECT 'function ' || pg_get_functiondef(p.oid) FROM pg_proc p JOIN pg_namespace n ON n.oid = p.pronamespace WHERE n.nspname = $1`
	var out []string
	collect := func(sql string, args ...any) {
		rows, err := conn.Query(t.Context(), sql, args...)
		require.NoError(t, err)
		lines, err := pgx.CollectRows(rows, pgx.RowTo[string])
		require.NoError(t, err)
		out = append(out, lines...)
	}
	collect(catalog, schema)
	collect("SELECT 'migration ' || version || ' ' || name FROM schema_migrations")
	collect("SELECT 'meta ' || name || ' ' || encode(value, 'hex') FROM meta")
	for i := range out {
		out[i] = strings.ReplaceAll(out[i], schema, "SCHEMA")
	}
	slices.Sort(out)
	return out
}

// filterFixture is a block whose transactions cover the transaction types
// and the edges of the filter columns, with their receipts.
func filterFixture(number uint64, hash byte, gas uint64) (*model.Block, []*model.Receipt) {
	to := common.Address{2}
	maxUint256 := new(big.Int).Sub(new(big.Int).Lsh(big.NewInt(1), 256), big.NewInt(1))
	cases := []struct {
		kind  uint8
		to    *common.Address
		value *big.Int
		input []byte
		gas   uint64
	}{
		{0, &to, maxUint256, nil, math.MaxUint64},
		{1, &to, big.NewInt(0), []byte{1, 2, 3}, 0},
		{2, &to, big.NewInt(7), []byte{0xa9, 0x05, 0x9c, 0xbb}, math.MaxInt64 + 1},
		{3, &to, nil, []byte{0xa9, 0x05, 0x9c, 0xbb, 1, 2}, gas},
		{4, &to, big.NewInt(1), []byte{}, 21000},
		{0x16, &to, big.NewInt(1), []byte{0, 0, 0, 0}, 1},
		{0x7f, nil, big.NewInt(1), []byte{0x60, 0x80, 0x60, 0x40, 0x52}, 53000},
		// No chain has such a value; a source that returns one must not stop
		// the indexer, since data holds it.
		{0, &to, new(big.Int).Exp(big.NewInt(10), big.NewInt(80), nil), nil, 1},
	}
	b := &model.Block{Number: number, Hash: common.Hash{hash}}
	var receipts []*model.Receipt
	for i, c := range cases {
		tx := &model.Transaction{Hash: common.Hash{0xaa, byte(i)}, Type: c.kind, To: c.to, Value: c.value, Input: c.input,
			BlockNumber: number, BlockHash: b.Hash, Index: uint(i)}
		b.Transactions = append(b.Transactions, tx)
		receipts = append(receipts, &model.Receipt{TxHash: tx.Hash, Type: c.kind, GasUsed: c.gas, Status: 1,
			BlockNumber: number, BlockHash: b.Hash, TxIndex: uint(i)})
	}
	return b, receipts
}

// requireFilterColumns checks the filter columns of want rows of each
// relation against their encoded models.
func requireFilterColumns(t *testing.T, s *Store, transactions, receipts string, want int) {
	t.Helper()
	rows, err := s.pool.Query(t.Context(), "SELECT data, tx_type, value::text, method_selector FROM "+transactions)
	require.NoError(t, err)
	defer rows.Close()
	n := 0
	for rows.Next() {
		var (
			data, selector []byte
			kind           *int32
			value          *string
		)
		require.NoError(t, rows.Scan(&data, &kind, &value, &selector))
		tx, err := model.DecodeTransaction(data)
		require.NoError(t, err)
		require.NotNil(t, kind, "tx_type of %s", tx.Hash)
		require.NotNil(t, value, "value of %s", tx.Hash)
		assert.Equal(t, int32(tx.Type), *kind)
		expected := "0"
		if tx.Value != nil {
			expected = tx.Value.String()
		}
		assert.Equal(t, expected, *value)
		if len(tx.Input) < 4 {
			assert.Nil(t, selector, "input %x", tx.Input)
		} else {
			assert.Equal(t, tx.Input[:4], selector)
		}
		n++
	}
	require.NoError(t, rows.Err())
	require.Equal(t, want, n)

	rows, err = s.pool.Query(t.Context(), "SELECT data, gas_used::text FROM "+receipts)
	require.NoError(t, err)
	defer rows.Close()
	n = 0
	for rows.Next() {
		var (
			data []byte
			gas  *string
		)
		require.NoError(t, rows.Scan(&data, &gas))
		r, err := model.DecodeReceipt(data)
		require.NoError(t, err)
		require.NotNil(t, gas, "gas_used of %s", r.TxHash)
		assert.Equal(t, new(big.Int).SetUint64(r.GasUsed).String(), *gas)
		n++
	}
	require.NoError(t, rows.Err())
	require.Equal(t, want, n)
}

// writeFilterBlock stores a block the way ingest does.
func writeFilterBlock(t *testing.T, s *Store, b *model.Block, receipts []*model.Receipt) {
	t.Helper()
	ctx, tx, err := s.BeginBlock(t.Context())
	require.NoError(t, err)
	defer tx.Rollback()
	tx.SetHeight(b.Number)
	require.NoError(t, s.SetBlock(ctx, b))
	for _, r := range receipts {
		require.NoError(t, s.SetReceipt(ctx, r))
	}
	require.NoError(t, s.SetLatestHeight(ctx, b.Number))
	require.NoError(t, tx.Commit())
}

// TestFilterColumnsMatchData: every write path fills the filter columns
// with what the encoded model holds.
func TestFilterColumnsMatchData(t *testing.T) {
	const views, receiptViews = "exec_visible_transactions", "exec_visible_receipts"

	t.Run("block transaction and overwrite", func(t *testing.T) {
		s := newTestStore(t)
		b, rs := filterFixture(1, 1, 5)
		writeFilterBlock(t, s, b, rs)
		requireFilterColumns(t, s, views, receiptViews, len(rs))

		// Rows of an older build have no columns; writing them again fills
		// them (ON CONFLICT DO UPDATE).
		_, err := s.pool.Exec(t.Context(), "UPDATE transactions SET tx_type = NULL, value = NULL, method_selector = NULL")
		require.NoError(t, err)
		_, err = s.pool.Exec(t.Context(), "UPDATE receipts SET gas_used = NULL")
		require.NoError(t, err)
		require.NoError(t, s.SetBlock(t.Context(), b))
		for _, r := range rs {
			require.NoError(t, s.SetReceipt(t.Context(), r))
		}
		requireFilterColumns(t, s, views, receiptViews, len(rs))
	})

	t.Run("included again after a reorg", func(t *testing.T) {
		s := newTestStore(t)
		writeFilterBlock(t, s, &model.Block{Number: 1, Hash: common.Hash{1}}, nil)
		b, rs := filterFixture(2, 2, 5)
		writeFilterBlock(t, s, b, rs)
		_, err := s.RollbackTo(t.Context(), 1, nil)
		require.NoError(t, err)
		b, rs = filterFixture(2, 3, 9)
		writeFilterBlock(t, s, b, rs)
		requireFilterColumns(t, s, views, receiptViews, len(rs))
	})

	t.Run("without prepared statements", func(t *testing.T) {
		dsn := testDSN(t)
		sep := "?"
		if strings.Contains(dsn, "?") {
			sep = "&"
		}
		s, err := Open(t.Context(), Options{DSN: dsn + sep + "default_query_exec_mode=exec", Schema: newTestSchema(t), MaxConns: 4})
		require.NoError(t, err)
		t.Cleanup(func() { _ = s.Close() })
		b, rs := filterFixture(1, 1, 5)
		writeFilterBlock(t, s, b, rs)
		requireFilterColumns(t, s, views, receiptViews, len(rs))
	})

	t.Run("execution writers", func(t *testing.T) {
		s, cfg, b, rs := executionCoreFixture(t)
		b.Transactions[0].Type, b.Transactions[0].Input = 2, []byte{1, 2, 3, 4, 5}
		rs[0].GasUsed = math.MaxUint64
		for _, w := range []port.ExecutionWriter{port.ExecutionTransactions, port.ExecutionReceipts} {
			p := firstExecutionPart(w, cfg)
			require.NoError(t, s.WriteExecutionPart(t.Context(), p, func(ctx context.Context) error {
				return s.ApplyExecutionCore(ctx, w, b, rs)
			}))
		}
		// Unpublished rows are not in the visible views.
		requireFilterColumns(t, s, "transactions", "receipts", 1)
	})
}

// pendingHeight returns the highest height whose rows may lack the filter
// columns, or false when no row needs filling.
func pendingHeight(t *testing.T, conn *pgx.Conn) (uint64, bool) {
	t.Helper()
	var v []byte
	err := conn.QueryRow(t.Context(), "SELECT value FROM meta WHERE name = 'filter_columns_pending'").Scan(&v)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, false
	}
	require.NoError(t, err)
	require.Len(t, v, 8)
	return binary.BigEndian.Uint64(v), true
}

// insertOldRow stores a row as a build without the filter columns did.
func insertOldRow(t *testing.T, conn *pgx.Conn, table string, height int) {
	t.Helper()
	q := `INSERT INTO transactions(hash,block_number,tx_index,block_hash,from_addr,data) VALUES('\x01',$1,0,'\x02','\x03','\x04')`
	if table == "receipts" {
		q = `INSERT INTO receipts(tx_hash,block_number,tx_index,block_hash,status,data) VALUES('\x01',$1,0,'\x02',1,'\x04')`
	}
	_, err := conn.Exec(t.Context(), q, height)
	require.NoError(t, err)
}

// TestFilterColumnsPendingHeight: only a database that had rows before the
// migration records heights to fill.
func TestFilterColumnsPendingHeight(t *testing.T) {
	t.Run("new database", func(t *testing.T) {
		schema := newTestSchema(t)
		openTestStore(t, schema, false)
		_, pending := pendingHeight(t, schemaConn(t, schema))
		assert.False(t, pending)
	})
	for _, table := range []string{"transactions", "receipts"} {
		t.Run("rows in "+table, func(t *testing.T) {
			schema := newTestSchema(t)
			conn := migrateTo(t, schema, filterSchemaVersion-1)
			insertOldRow(t, conn, table, 41)
			openTestStore(t, schema, false)
			height, pending := pendingHeight(t, conn)
			assert.True(t, pending)
			assert.Equal(t, uint64(41), height)
		})
	}
}

// waitForLock waits until the backend pid waits for a lock.
func waitForLock(t *testing.T, conn *pgx.Conn, pid uint32) {
	t.Helper()
	require.Eventually(t, func() bool {
		var waiting bool
		err := conn.QueryRow(t.Context(), "SELECT EXISTS (SELECT 1 FROM pg_locks WHERE pid = $1 AND NOT granted)", int64(pid)).Scan(&waiting)
		return err == nil && waiting
	}, 10*time.Second, 5*time.Millisecond)
}

// TestFilterColumnsMigrationWithReaders: a reader locks a view before its
// table. A migration that locked them the other way round would deadlock with
// a reader that starts while it waits for another one.
func TestFilterColumnsMigrationWithReaders(t *testing.T) {
	schema := newTestSchema(t)
	migrating := migrateTo(t, schema, filterSchemaVersion-1)
	first, second, watch := schemaConn(t, schema), schemaConn(t, schema), schemaConn(t, schema)
	ms, err := migrations()
	require.NoError(t, err)

	held, err := first.Begin(t.Context())
	require.NoError(t, err)
	defer func() { _ = held.Rollback(context.Background()) }()
	_, err = held.Exec(t.Context(), "SELECT count(*) FROM exec_visible_receipts")
	require.NoError(t, err)

	migrated, read := make(chan error, 1), make(chan error, 1)
	go func() {
		migrated <- pgx.BeginFunc(t.Context(), migrating, func(tx pgx.Tx) error {
			_, err := tx.Exec(t.Context(), ms[filterSchemaVersion-1].sql)
			return err
		})
	}()
	waitForLock(t, watch, migrating.PgConn().PID())
	go func() {
		_, err := second.Exec(t.Context(), "SELECT count(*) FROM exec_visible_transactions")
		read <- err
	}()
	waitForLock(t, watch, second.PgConn().PID())
	require.NoError(t, held.Commit(t.Context()))
	require.NoError(t, <-migrated)
	require.NoError(t, <-read)
}

// TestFilterColumnsDownScript: the documented SQL leaves the schema of the
// previous migration, and the database upgrades again.
func TestFilterColumnsDownScript(t *testing.T) {
	old, schema := newTestSchema(t), newTestSchema(t)
	reference := migrateTo(t, old, filterSchemaVersion-1)
	insertOldRow(t, reference, "transactions", 3)
	conn := migrateTo(t, schema, filterSchemaVersion-1)
	insertOldRow(t, conn, "transactions", 3)
	before := describeSchema(t, reference, old)
	require.Equal(t, before, describeSchema(t, conn, schema))

	for range 2 { // upgrade, down, upgrade again, down again
		s, err := Open(t.Context(), Options{DSN: testDSN(t), Schema: schema, MaxConns: 2})
		require.NoError(t, err)
		require.NoError(t, s.Close())
		require.NotEqual(t, before, describeSchema(t, conn, schema))
		// The progress of the filling goes too, or an upgrade would skip rows.
		_, err = conn.Exec(t.Context(), "INSERT INTO meta (name, value) VALUES ('filter_columns_filled', '\\x00')")
		require.NoError(t, err)
		_, err = conn.Exec(t.Context(), filterDownSQL(t))
		require.NoError(t, err)
		require.Equal(t, before, describeSchema(t, conn, schema))
	}
}
