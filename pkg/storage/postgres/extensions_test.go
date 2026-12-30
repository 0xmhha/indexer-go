package postgres

import (
	"context"
	"math/rand/v2"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"

	"github.com/0xmhha/indexer-go/pkg/core/model"
	"github.com/0xmhha/indexer-go/pkg/core/port"
)

// testMigration creates one table of the namespace, undone by height.
func testMigration(version int, table string) ExtensionMigration {
	return ExtensionMigration{Version: version, Name: "create " + table, Statements: []string{
		"CREATE TABLE " + table + " (n bigint PRIMARY KEY)",
		"SELECT undo_by_height_track('" + table + "')",
	}}
}

// testExtension has two migrations: ns, then ns_more.
func testExtension(ns string) Extension {
	return Extension{Namespace: ns, Migrations: []ExtensionMigration{testMigration(1, ns), testMigration(2, ns+"_more")}}
}

func extensionOptions(t *testing.T, schema string, exts ...Extension) Options {
	t.Helper()
	return Options{DSN: testDSN(t), Schema: schema, MaxConns: 4, Extensions: exts}
}

// openClose opens with opts, closes again and returns the error of Open.
func openClose(t *testing.T, opts Options) error {
	t.Helper()
	s, err := Open(t.Context(), opts)
	if err == nil {
		require.NoError(t, s.Close())
	}
	return err
}

// ledger returns "namespace version name" of every recorded migration, in
// the order they were applied.
func ledger(t *testing.T, schema string) []string {
	t.Helper()
	conn := schemaConn(t, schema)
	rows, err := conn.Query(t.Context(), `SELECT namespace || ' ' || version || ' ' || name
		FROM schema_extension_migrations ORDER BY applied_at, namespace, version`)
	require.NoError(t, err)
	out, err := pgx.CollectRows(rows, pgx.RowTo[string])
	require.NoError(t, err)
	return out
}

func tableExists(t *testing.T, schema, table string) bool {
	t.Helper()
	var ok bool
	require.NoError(t, schemaConn(t, schema).QueryRow(t.Context(), "SELECT to_regclass($1) IS NOT NULL", table).Scan(&ok))
	return ok
}

// TestExtensionMigrationsApplyOnce: extensions are applied after the core
// schema by namespace and version, and opening again changes nothing.
func TestExtensionMigrationsApplyOnce(t *testing.T) {
	schema := newTestSchema(t)
	b, a := testExtension("ext_b"), testExtension("ext_a")
	opts := extensionOptions(t, schema, b, a)
	opts.MaxConns = 1 // no step may need a second connection
	require.NoError(t, openClose(t, opts))

	want := []string{
		"ext_a 1 create ext_a", "ext_a 2 create ext_a_more",
		"ext_b 1 create ext_b", "ext_b 2 create ext_b_more",
	}
	require.Equal(t, want, ledger(t, schema))
	assert.Equal(t, []Extension{b, a}, opts.Extensions, "the caller's slice keeps its order")

	require.NoError(t, openClose(t, opts))
	assert.Equal(t, want, ledger(t, schema))
	opts.ReadOnly = true
	assert.NoError(t, openClose(t, opts))
}

// TestExtensionMigrationsResume: a longer list applies only what is new.
func TestExtensionMigrationsResume(t *testing.T) {
	schema := newTestSchema(t)
	full := testExtension("ext_a")
	first := Extension{Namespace: "ext_a", Migrations: full.Migrations[:1]}
	require.NoError(t, openClose(t, extensionOptions(t, schema, first)))
	require.Equal(t, []string{"ext_a 1 create ext_a"}, ledger(t, schema))
	require.False(t, tableExists(t, schema, "ext_a_more"))

	require.NoError(t, openClose(t, extensionOptions(t, schema, full)))
	assert.Equal(t, []string{"ext_a 1 create ext_a", "ext_a 2 create ext_a_more"}, ledger(t, schema))
	assert.True(t, tableExists(t, schema, "ext_a_more"))
}

// TestExtensionMigrationFailureRollsBack: each migration is a transaction.
func TestExtensionMigrationFailureRollsBack(t *testing.T) {
	schema := newTestSchema(t)
	ext := testExtension("ext_a")
	good := ext.Migrations[1]
	ext.Migrations[1].Statements = append(slices.Clone(good.Statements), "SELECT 1/0")

	err := openClose(t, extensionOptions(t, schema, ext))
	require.ErrorContains(t, err, "ext_a migration 2")
	assert.Equal(t, []string{"ext_a 1 create ext_a"}, ledger(t, schema))
	assert.False(t, tableExists(t, schema, "ext_a_more"), "the first statement is rolled back")

	ext.Migrations[1] = good
	require.NoError(t, openClose(t, extensionOptions(t, schema, ext)))
	assert.Len(t, ledger(t, schema), 2)
}

// TestExtensionMigrationsOpenedTogether: processes starting at once on a new
// schema apply each migration once.
func TestExtensionMigrationsOpenedTogether(t *testing.T) {
	schema := newTestSchema(t)
	opts := extensionOptions(t, schema, testExtension("ext_a"), testExtension("ext_b"))
	opts.MaxConns = 1
	errs := make([]error, 4)
	var wg sync.WaitGroup
	for i := range errs {
		wg.Go(func() {
			s, err := Open(context.Background(), opts)
			if err == nil {
				err = s.Close()
			}
			errs[i] = err
		})
	}
	wg.Wait()
	for _, err := range errs {
		require.NoError(t, err)
	}
	assert.Len(t, ledger(t, schema), 4)
}

// repeatableReadDSN is the test database as one whose sessions read a
// snapshot of the whole transaction by default.
func repeatableReadDSN(t *testing.T) string {
	t.Helper()
	dsn, err := url.Parse(testDSN(t))
	require.NoError(t, err)
	q := dsn.Query()
	q.Set("default_transaction_isolation", "repeatable read")
	dsn.RawQuery = strings.ReplaceAll(q.Encode(), "+", "%20")
	return dsn.String()
}

// awaitMigrateLock returns when n sessions wait for the migration lock.
func awaitMigrateLock(t *testing.T, watch *pgx.Conn, n int) {
	t.Helper()
	require.Eventually(t, func() bool {
		var waiting int
		err := watch.QueryRow(t.Context(), `SELECT count(*) FROM pg_locks WHERE locktype = 'advisory' AND NOT granted
			AND objid = $1 AND database = (SELECT oid FROM pg_database WHERE datname = current_database())`, migrateLock).Scan(&waiting)
		return err == nil && waiting >= n
	}, testWait, testTick)
}

// TestMigrateReadsVersionUnderLock: a process that waited for the migration
// lock sees the version its holder recorded.
func TestMigrateReadsVersionUnderLock(t *testing.T) {
	schema := newTestSchema(t)
	s, err := Open(t.Context(), Options{DSN: repeatableReadDSN(t), Schema: schema, MaxConns: 1})
	require.NoError(t, err)
	t.Cleanup(func() { _ = s.Close() })
	watch := schemaConn(t, schema)
	held, err := schemaConn(t, schema).Begin(t.Context())
	require.NoError(t, err)
	defer func() { _ = held.Rollback(context.Background()) }()
	_, err = held.Exec(t.Context(), "SELECT pg_advisory_xact_lock($1)", migrateLock)
	require.NoError(t, err)

	done := make(chan error, 1)
	go func() { done <- s.Migrate(context.Background()) }()
	awaitMigrateLock(t, watch, 1)
	_, err = held.Exec(t.Context(), "INSERT INTO schema_migrations (version, name) VALUES ($1, 'newer')", SchemaVersion()+1)
	require.NoError(t, err)
	require.NoError(t, held.Commit(t.Context()))
	require.ErrorContains(t, <-done, "is newer than this build")
}

// TestExtensionMigrationReadsLedgerUnderLock: processes that all saw an
// empty ledger wait for the migration lock. What its holder recorded
// meanwhile counts: one of them applies, and none after another build.
func TestExtensionMigrationReadsLedgerUnderLock(t *testing.T) {
	const processes = 3
	for name, c := range map[string]struct {
		record string // what the lock's holder writes to the ledger
		want   string // every process's error
		rows   int
	}{
		"nothing":       {rows: 2},
		"another build": {record: `INSERT INTO schema_extension_migrations VALUES ('ext_a', 1, 'other', '\x00')`, want: "ext_a migration 1 differs", rows: 1},
	} {
		t.Run(name, func(t *testing.T) {
			schema := newTestSchema(t)
			openTestStore(t, schema, false)
			// The ledger must be read as of the lock, whatever the
			// database's default isolation is.
			dsn := repeatableReadDSN(t)
			var err error
			stores := make([]*Store, processes)
			for i := range stores {
				stores[i], err = Open(t.Context(), Options{DSN: testDSN(t), Schema: schema, MaxConns: 1})
				require.NoError(t, err)
				require.NoError(t, stores[i].Close())
				stores[i], err = Open(t.Context(), Options{DSN: dsn, Schema: schema, MaxConns: 1})
				require.NoError(t, err)
				t.Cleanup(func() { _ = stores[i].Close() })
				stores[i].extensions = []Extension{testExtension("ext_a")}
			}
			holder, watch := schemaConn(t, schema), schemaConn(t, schema)
			held, err := holder.Begin(t.Context())
			require.NoError(t, err)
			defer func() { _ = held.Rollback(context.Background()) }()
			_, err = held.Exec(t.Context(), "SELECT pg_advisory_xact_lock($1)", migrateLock)
			require.NoError(t, err)

			errs := make(chan error, processes)
			for _, s := range stores {
				go func() { errs <- s.migrateExtensions(context.Background()) }()
			}
			awaitMigrateLock(t, watch, processes)
			if c.record != "" {
				_, err = held.Exec(t.Context(), c.record)
				require.NoError(t, err)
			}
			require.NoError(t, held.Commit(t.Context()))
			for range processes {
				if err := <-errs; c.want == "" {
					require.NoError(t, err)
				} else {
					require.ErrorContains(t, err, c.want)
				}
			}
			assert.Len(t, ledger(t, schema), c.rows)
		})
	}
}

// TestExtensionLedgerChecks: what a writer and a read-only store do when
// the ledger and the registered extensions differ. Before each case the
// ledger holds both migrations of ext_old.
func TestExtensionLedgerChecks(t *testing.T) {
	old := testExtension("ext_old")
	changed := testExtension("ext_old")
	changed.Migrations[1].Statements = []string{"SELECT 1"}
	renamed := testExtension("ext_old")
	renamed.Migrations[0].Name = "another name"
	shorter := Extension{Namespace: "ext_old", Migrations: old.Migrations[:1]}
	longer := testExtension("ext_old")
	longer.Migrations = append(longer.Migrations, testMigration(3, "ext_old_third"))
	// ext_new sorts before ext_old: a refusal must still leave it unapplied.
	added := testExtension("ext_new")

	const starting = "start an ingest process to migrate"
	for name, c := range map[string]struct {
		exts    []Extension
		owned   []string
		writer  string // the writer's error, "" for success
		reader  string
		warning bool // one warning names ext_old
	}{
		"same":                 {exts: []Extension{old}},
		"changed statements":   {exts: []Extension{added, changed}, writer: "ext_old migration 2", reader: "ext_old migration 2"},
		"changed name":         {exts: []Extension{added, renamed}, writer: "ext_old migration 1", reader: "ext_old migration 1"},
		"ledger is newer":      {exts: []Extension{added, shorter}, writer: "ext_old has migration 2", reader: "ext_old has migration 2"},
		"pending":              {exts: []Extension{longer}, reader: starting},
		"not registered":       {exts: []Extension{added}, writer: `"ext_old"`, reader: starting, warning: false},
		"not registered alone": {writer: `"ext_old"`, warning: true},
		"dormant":              {owned: []string{"ext_"}, warning: true},
		"owned by another":     {owned: []string{"declared_"}, writer: `"ext_old"`, warning: true},
	} {
		t.Run(name, func(t *testing.T) {
			schema := newTestSchema(t)
			require.NoError(t, openClose(t, extensionOptions(t, schema, old)))
			before := ledger(t, schema)

			for _, readOnly := range []bool{true, false} { // the reader first: it changes nothing
				core, logs := observer.New(zapcore.WarnLevel)
				opts := extensionOptions(t, schema, c.exts...)
				opts.ReadOnly, opts.OwnedPrefixes, opts.Logger = readOnly, c.owned, zap.New(core)
				want := c.writer
				if readOnly {
					want = c.reader
				}
				err := openClose(t, opts)
				if want == "" {
					require.NoError(t, err, "read-only %v", readOnly)
				} else {
					require.ErrorContains(t, err, want, "read-only %v", readOnly)
					assert.Equal(t, before, ledger(t, schema), "a refusal changes nothing")
					assert.False(t, tableExists(t, schema, "ext_new"))
				}
				if c.warning && want == "" {
					require.Equal(t, 1, logs.Len(), "read-only %v", readOnly)
					assert.Contains(t, logs.All()[0].ContextMap()["namespaces"], "ext_old")
				} else if want == "" {
					assert.Zero(t, logs.Len(), "read-only %v", readOnly)
				}
			}
			assert.True(t, tableExists(t, schema, "ext_old"), "an unregistered table is left alone")
		})
	}
}

// TestExtensionLedgerGap: a ledger that lost a version is not filled in.
func TestExtensionLedgerGap(t *testing.T) {
	schema := newTestSchema(t)
	ext := testExtension("ext_a")
	require.NoError(t, openClose(t, extensionOptions(t, schema, ext)))
	_, err := schemaConn(t, schema).Exec(t.Context(), "DELETE FROM schema_extension_migrations WHERE version = 1")
	require.NoError(t, err)
	require.ErrorContains(t, openClose(t, extensionOptions(t, schema, ext)), "ext_a skips migration 1")
}

// TestExtensionOptionsRefused: a wrong registration is refused before the
// database is reached (the DSN leads nowhere).
func TestExtensionOptionsRefused(t *testing.T) {
	ext := func(ns string, versions ...int) Extension {
		e := Extension{Namespace: ns}
		for _, v := range versions {
			e.Migrations = append(e.Migrations, testMigration(v, ns))
		}
		return e
	}
	for name, c := range map[string]struct {
		opts Options
		want string
	}{
		"upper case":       {Options{Extensions: []Extension{ext("Ext")}}, `namespace "Ext"`},
		"quote":            {Options{Extensions: []Extension{ext(`a"b`)}}, "namespace"},
		"empty namespace":  {Options{Extensions: []Extension{ext("")}}, "namespace"},
		"long":             {Options{Extensions: []Extension{ext(strings.Repeat("a", 64))}}, "namespace"},
		"core table":       {Options{Extensions: []Extension{ext("blocks")}}, "core table"},
		"ledger":           {Options{Extensions: []Extension{ext("schema_extension_migrations")}}, "core table"},
		"core view":        {Options{Extensions: []Extension{ext("exec_visible_receipts")}}, "core table"},
		"twice":            {Options{Extensions: []Extension{ext("a", 1), ext("a", 1)}}, "registered twice"},
		"same version":     {Options{Extensions: []Extension{ext("a", 1, 1)}}, "must be 1, 2"},
		"starts at two":    {Options{Extensions: []Extension{ext("a", 2)}}, "must be 1, 2"},
		"out of order":     {Options{Extensions: []Extension{ext("a", 2, 1)}}, "must be 1, 2"},
		"gap":              {Options{Extensions: []Extension{ext("a", 1, 3)}}, "must be 1, 2"},
		"empty owned name": {Options{OwnedPrefixes: []string{"declared_", ""}}, "owned prefix"},
	} {
		for _, readOnly := range []bool{false, true} {
			t.Run(name+" "+strconv.FormatBool(readOnly), func(t *testing.T) {
				opts := c.opts
				opts.DSN, opts.ReadOnly = "postgres://127.0.0.1:1/none?connect_timeout=2", readOnly
				_, err := Open(t.Context(), opts)
				require.ErrorContains(t, err, c.want)
			})
		}
	}
}

// TestCoreTableNamesRefused: every table and view of the core schema is
// refused as a namespace.
func TestCoreTableNamesRefused(t *testing.T) {
	s := newTestStore(t)
	rows, err := s.pool.Query(t.Context(), `SELECT c.relname FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
		WHERE n.nspname = current_schema() AND c.relkind IN ('r', 'p', 'v') AND NOT c.relispartition`)
	require.NoError(t, err)
	names, err := pgx.CollectRows(rows, pgx.RowTo[string])
	require.NoError(t, err)
	require.Contains(t, names, "schema_extension_migrations")
	for _, name := range names {
		assert.ErrorContains(t, checkExtensionOptions(Options{Extensions: []Extension{{Namespace: name}}}), "core table", name)
	}
}

// TestExtensionChecksumSeparatesStatements: two different lists of
// statements never give the same checksum.
func TestExtensionChecksumSeparatesStatements(t *testing.T) {
	lists := [][]string{nil, {""}, {"", ""}, {"ab"}, {"a", "b"}, {"ab", ""}, {"", "ab"}, {"a;b"}, {"a;", "b"}, {"a\x00b"}, {"a\x00", "b"}}
	seen := map[string]int{}
	for i, l := range lists {
		sum := string(checksum(l))
		j, dup := seen[sum]
		assert.False(t, dup, "%q and %q", l, lists[j])
		seen[sum] = i
	}
}

// TestExtensionMigrationEffects: a migration that leaves a table outside
// its namespace, or one a rollback would not restore, is rolled back.
func TestExtensionMigrationEffects(t *testing.T) {
	track := func(table string) string { return "SELECT undo_by_height_track('" + table + "')" }
	create := func(table string) string { return "CREATE TABLE " + table + " (n bigint PRIMARY KEY)" }
	first := []string{create("ext_a"), track("ext_a"), create("ext_a_log"), "SELECT undo_track('ext_a_log')"}
	for name, c := range map[string]struct {
		statements []string
		want       string
	}{
		"untracked":              {[]string{create("ext_a_x")}, "ext_a_x is not tracked for undo"},
		"other name":             {[]string{create("other"), track("other")}, "created table other"},
		"longer word":            {[]string{create("ext_ab"), track("ext_ab")}, "created table ext_ab"},
		"materialized view":      {[]string{"CREATE MATERIALIZED VIEW ext_a_mv AS SELECT 1 AS n"}, "ext_a_mv is not tracked"},
		"untracks its own":       {[]string{"DROP TRIGGER undo_record ON ext_a_log"}, "ext_a_log is not tracked"},
		"drops a core table":     {[]string{"DROP TABLE abis"}, "removed table abis"},
		"drops another's":        {[]string{"DROP TABLE ext_b"}, "removed table ext_b"},
		"renames out":            {[]string{"ALTER TABLE ext_a_log RENAME TO moved"}, "removed table|created table moved"},
		"leaves undo_by_height":  {[]string{"DROP TABLE ext_a"}, "undo records of ext_a"},
		"leaves undo_log":        {[]string{"INSERT INTO undo_log (height, tbl, op, pk) VALUES (1, 'ext_a_log', 'I', '{}')", "DROP TABLE ext_a_log"}, "undo records of ext_a_log"},
		"ends the transaction":   {[]string{"COMMIT", "BEGIN"}, "ends its transaction"},
		"drops and forgets rows": {[]string{"DROP TABLE ext_a", "DELETE FROM undo_by_height WHERE tbl = 'ext_a'"}, ""},
		"tracked by trigger":     {[]string{create("ext_a_y"), "SELECT undo_track('ext_a_y')"}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			schema := newTestSchema(t)
			a := Extension{Namespace: "ext_a", Migrations: []ExtensionMigration{{Version: 1, Name: "one", Statements: first}}}
			b := Extension{Namespace: "ext_b", Migrations: []ExtensionMigration{testMigration(1, "ext_b")}}
			require.NoError(t, openClose(t, extensionOptions(t, schema, a, b)))
			a.Migrations = append(a.Migrations, ExtensionMigration{Version: 2, Name: "two", Statements: c.statements})

			err := openClose(t, extensionOptions(t, schema, a, b))
			if c.want == "" {
				require.NoError(t, err)
				assert.Len(t, ledger(t, schema), 3)
				return
			}
			require.Error(t, err)
			assert.Regexp(t, c.want, err.Error())
			assert.Len(t, ledger(t, schema), 2)
			for _, table := range []string{"abis", "ext_a", "ext_a_log", "ext_b"} {
				assert.True(t, tableExists(t, schema, table), table)
			}
			assert.False(t, tableExists(t, schema, "other"))
		})
	}
}

// TestExtensionMigrationBesideNewPartition: a partition another process
// adds to a core table while a migration runs is not the migration's.
func TestExtensionMigrationBesideNewPartition(t *testing.T) {
	schema := newTestSchema(t)
	openTestStore(t, schema, false)
	holder, other := schemaConn(t, schema), schemaConn(t, schema)
	key := int64(rand.Uint32()) + 1<<32
	_, err := holder.Exec(t.Context(), "SELECT pg_advisory_lock($1)", key)
	require.NoError(t, err)

	ext := Extension{Namespace: "ext_a", Migrations: []ExtensionMigration{testMigration(1, "ext_a")}}
	ext.Migrations[0].Statements = append(ext.Migrations[0].Statements, "SELECT pg_advisory_xact_lock("+strconv.FormatInt(key, 10)+")")
	done := make(chan error, 1)
	opts := extensionOptions(t, schema, ext)
	go func() {
		s, err := Open(context.Background(), opts)
		if err == nil {
			err = s.Close()
		}
		done <- err
	}()
	require.Eventually(t, func() bool {
		var waiting bool
		err := other.QueryRow(t.Context(), `SELECT EXISTS (SELECT 1 FROM pg_locks WHERE locktype = 'advisory' AND NOT granted
			AND classid = $1 AND objid = $2)`, key>>32, key&0xffffffff).Scan(&waiting)
		return err == nil && waiting
	}, testWait, testTick)
	_, err = other.Exec(t.Context(), "CREATE TABLE state_storage_changes_late PARTITION OF state_storage_changes FOR VALUES FROM (7000000) TO (8000000)")
	require.NoError(t, err)
	_, err = holder.Exec(t.Context(), "SELECT pg_advisory_unlock($1)", key)
	require.NoError(t, err)
	require.NoError(t, <-done)
}

// writeExtensionRows indexes heights 1 to 4, writing a row per block into
// the extension's table undone by height and changing one in its table
// undone by trigger.
func writeExtensionRows(t *testing.T, s *Store) {
	t.Helper()
	for h := range uint64(4) {
		height := h + 1
		ctx, tx, err := s.BeginBlock(t.Context())
		require.NoError(t, err)
		// A failed assertion must not leave the transaction open: Close
		// waits for its connection. Rollback after Commit does nothing.
		defer tx.Rollback()
		tx.SetHeight(height)
		_, err = s.q(ctx).Exec(ctx, "INSERT INTO ext_a (n) VALUES ($1)", int64(height))
		require.NoError(t, err)
		_, err = s.q(ctx).Exec(ctx, `INSERT INTO ext_a_log (n, last) VALUES (0, $1)
			ON CONFLICT (n) DO UPDATE SET last = excluded.last`, int64(height))
		require.NoError(t, err)
		require.NoError(t, s.SetBlock(ctx, &model.Block{Number: height, Hash: common.Hash{byte(height)}}))
		require.NoError(t, s.SetLatestHeight(ctx, height))
		require.NoError(t, tx.Commit())
	}
}

// bothTracked is an extension with a table of each kind of undo.
func bothTracked() Extension {
	return Extension{Namespace: "ext_a", Migrations: []ExtensionMigration{{Version: 1, Name: "tables", Statements: []string{
		"CREATE TABLE ext_a (n bigint PRIMARY KEY); SELECT undo_by_height_track('ext_a')",
		"CREATE TABLE ext_a_log (n bigint PRIMARY KEY, last bigint NOT NULL); SELECT undo_track('ext_a_log')",
	}}}}
}

func extensionRows(t *testing.T, schema string) (heights []int64, last int64) {
	t.Helper()
	conn := schemaConn(t, schema)
	rows, err := conn.Query(t.Context(), "SELECT n FROM ext_a ORDER BY n")
	require.NoError(t, err)
	heights, err = pgx.CollectRows(rows, pgx.RowTo[int64])
	require.NoError(t, err)
	require.NoError(t, conn.QueryRow(t.Context(), "SELECT COALESCE(max(last), 0) FROM ext_a_log").Scan(&last))
	return heights, last
}

// TestExtensionTablesRollBack: a reorganization of 3 blocks restores the
// extension's tables, and they pass the check every core table passes.
func TestExtensionTablesRollBack(t *testing.T) {
	schema := newTestSchema(t)
	s, err := Open(t.Context(), extensionOptions(t, schema, bothTracked()))
	require.NoError(t, err)
	t.Cleanup(func() { _ = s.Close() })
	tables := trackedTables(t, s)
	require.Contains(t, tables, "ext_a")
	require.Contains(t, tables, "ext_a_log")
	for name, tracked := range tables {
		assert.True(t, tracked, name)
	}

	writeExtensionRows(t, s)
	_, err = s.RollbackTo(t.Context(), 1, nil)
	require.NoError(t, err)
	heights, last := extensionRows(t, schema)
	assert.Equal(t, []int64{1}, heights)
	assert.Equal(t, int64(1), last)
}

// TestExtensionTableRebuilt: a migration may drop a table and create it
// again when it leaves no undo record that no longer fits: a rollback over
// it then succeeds, and only the new rows are undone.
func TestExtensionTableRebuilt(t *testing.T) {
	const (
		forgetLog    = "DELETE FROM undo_log WHERE tbl = 'ext_a_log'"
		forgetHeight = "DELETE FROM undo_by_height WHERE tbl = 'ext_a'"
	)
	for name, c := range map[string]struct {
		statements []string
		want       string
	}{
		"by height, then by trigger": {[]string{"DROP TABLE ext_a", "CREATE TABLE ext_a (n bigint PRIMARY KEY)", "SELECT undo_track('ext_a')"}, "undo records of ext_a"},
		"by trigger, same shape":     {[]string{"DROP TABLE ext_a_log", "CREATE TABLE ext_a_log (n bigint PRIMARY KEY)", "SELECT undo_track('ext_a_log')"}, "undo records of ext_a_log"},
		"by trigger, other key":      {[]string{"DROP TABLE ext_a_log", "CREATE TABLE ext_a_log (m bigint PRIMARY KEY)", "SELECT undo_track('ext_a_log')"}, "undo records of ext_a_log"},
		"by height, record left":     {[]string{"DROP TABLE ext_a", "CREATE TABLE ext_a (n bigint PRIMARY KEY, undo_height bigint)"}, "ext_a is not tracked for undo"},
		"by height":                  {[]string{"DROP TABLE ext_a", forgetHeight, "CREATE TABLE ext_a (n bigint PRIMARY KEY)", "SELECT undo_by_height_track('ext_a')"}, ""},
		"by trigger":                 {[]string{"DROP TABLE ext_a_log", forgetLog, "CREATE TABLE ext_a_log (m bigint PRIMARY KEY)", "SELECT undo_track('ext_a_log')"}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			schema := newTestSchema(t)
			ext := bothTracked()
			s, err := Open(t.Context(), extensionOptions(t, schema, ext))
			require.NoError(t, err)
			writeExtensionRows(t, s)
			require.NoError(t, s.Close())

			ext.Migrations = append(ext.Migrations, ExtensionMigration{Version: len(ext.Migrations) + 1, Name: "rebuild", Statements: c.statements})
			s, err = Open(t.Context(), extensionOptions(t, schema, ext))
			if c.want != "" {
				require.ErrorContains(t, err, c.want)
				return
			}
			require.NoError(t, err)
			t.Cleanup(func() { _ = s.Close() })
			_, err = s.RollbackTo(t.Context(), 1, nil)
			require.NoError(t, err)
		})
	}
}

// TestClearChainDataWithExtensions: a reindex removes the rows of extension
// tables, dormant ones too, and keeps the tables and the ledger.
func TestClearChainDataWithExtensions(t *testing.T) {
	for _, all := range []bool{false, true} {
		schema := newTestSchema(t)
		s, err := Open(t.Context(), extensionOptions(t, schema, bothTracked()))
		require.NoError(t, err)
		writeExtensionRows(t, s)
		require.NoError(t, s.Close())

		opts := extensionOptions(t, schema)
		opts.OwnedPrefixes = []string{"ext_"}
		s, err = Open(t.Context(), opts)
		require.NoError(t, err)
		tables, err := s.ClearChainData(t.Context(), nil, all)
		require.NoError(t, err)
		require.NoError(t, s.Close())
		assert.Subset(t, tables, []string{"ext_a", "ext_a_log"})
		assert.NotContains(t, tables, "schema_extension_migrations")
		heights, last := extensionRows(t, schema)
		assert.Empty(t, heights)
		assert.Zero(t, last)
		assert.Equal(t, []string{"ext_a 1 tables"}, ledger(t, schema))
		require.NoError(t, openClose(t, extensionOptions(t, schema, bothTracked())))
	}
}

// TestExecutionBootstrapWithExtensions: the ledger is not data; the rows of
// an extension table are.
func TestExecutionBootstrapWithExtensions(t *testing.T) {
	schema := newTestSchema(t)
	s, err := Open(t.Context(), extensionOptions(t, schema, bothTracked()))
	require.NoError(t, err)
	t.Cleanup(func() { _ = s.Close() })
	empty := func() error {
		return pgx.BeginFunc(t.Context(), s.pool, func(tx pgx.Tx) error { return emptyExecutionBootstrap(t.Context(), tx) })
	}
	require.NoError(t, empty())
	writeExtensionRows(t, s)
	_, err = s.pool.Exec(t.Context(), "TRUNCATE blocks, meta, undo_log, undo_blocks")
	require.NoError(t, err)
	err = empty()
	require.ErrorIs(t, err, port.ErrExecutionConflict)
	assert.ErrorContains(t, err, "ext_a")
}

// documentedSQL returns the SQL block that follows marker in the PostgreSQL
// documentation, so the tests run the text an operator is given.
func documentedSQL(t *testing.T, marker string) string {
	t.Helper()
	doc, err := os.ReadFile("../../../docs/CONFIG.md")
	require.NoError(t, err)
	_, rest, ok := strings.Cut(string(doc), marker)
	require.True(t, ok, "docs/CONFIG.md has no %s", marker)
	_, rest, ok = strings.Cut(rest, "```sql\n")
	require.True(t, ok)
	sql, _, ok := strings.Cut(rest, "```")
	require.True(t, ok)
	return sql
}

const (
	extensionDownMarker = "<!-- extension-down -->"
	ledgerDownMarker    = "<!-- extension-ledger-down -->"
	ledgerVersion       = 27
)

// TestExtensionDownScripts: the documented SQL removes one extension, and
// the ledger once no extension is left.
func TestExtensionDownScripts(t *testing.T) {
	old, schema := newTestSchema(t), newTestSchema(t)
	reference := migrateTo(t, old, ledgerVersion-1)
	s, err := Open(t.Context(), extensionOptions(t, schema, bothTracked(), testExtension("ext_b")))
	require.NoError(t, err)
	writeExtensionRows(t, s) // leaves undo records of ext_a_log
	require.NoError(t, s.Close())
	conn := schemaConn(t, schema)

	// The ledger does not go while an extension is recorded.
	_, err = conn.Exec(t.Context(), documentedSQL(t, ledgerDownMarker))
	require.ErrorContains(t, err, "remove every extension first")
	_, err = conn.Exec(t.Context(), "ROLLBACK")
	require.NoError(t, err)

	remove := func(ns string, tables ...string) {
		t.Helper()
		script := documentedSQL(t, extensionDownMarker)
		script = strings.ReplaceAll(script, "<namespace>", ns)
		script = strings.ReplaceAll(script, "<tables>", strings.Join(tables, ", "))
		script = strings.ReplaceAll(script, "<table list>", "'"+strings.Join(tables, "', '")+"'")
		_, err := conn.Exec(t.Context(), script)
		require.NoError(t, err)
	}
	remove("ext_a", "ext_a", "ext_a_log")
	assert.False(t, tableExists(t, schema, "ext_a"))
	assert.Equal(t, []string{"ext_b 1 create ext_b", "ext_b 2 create ext_b_more"}, ledger(t, schema))
	// The database works without it: rolling back its heights included.
	opts := extensionOptions(t, schema, testExtension("ext_b"))
	s, err = Open(t.Context(), opts)
	require.NoError(t, err)
	_, err = s.RollbackTo(t.Context(), 1, nil)
	require.NoError(t, err)
	require.NoError(t, s.Close())

	remove("ext_b", "ext_b", "ext_b_more")
	_, err = conn.Exec(t.Context(), documentedSQL(t, ledgerDownMarker))
	require.NoError(t, err)
	assert.False(t, tableExists(t, schema, "schema_extension_migrations"))
	var version int
	require.NoError(t, conn.QueryRow(t.Context(), "SELECT max(version) FROM schema_migrations").Scan(&version))
	assert.Equal(t, ledgerVersion-1, version)
	// What is left of the schema is that of the previous version (the
	// blocks' rows aside), and it upgrades again.
	structure := func(c *pgx.Conn, name string) []string {
		return slices.DeleteFunc(describeSchema(t, c, name), func(l string) bool { return strings.HasPrefix(l, "meta ") })
	}
	assert.Equal(t, structure(reference, old), structure(conn, schema))
	require.NoError(t, openClose(t, extensionOptions(t, schema, testExtension("ext_b"))))
}

// TestExtensionNamespaceBesideCoreTables: a namespace that core table names
// begin with does not own those tables.
func TestExtensionNamespaceBesideCoreTables(t *testing.T) {
	schema := newTestSchema(t)
	ext := Extension{Namespace: "capture", Migrations: []ExtensionMigration{testMigration(1, "capture_more")}}
	require.NoError(t, openClose(t, extensionOptions(t, schema, ext)))

	ext.Migrations = append(ext.Migrations, ExtensionMigration{Version: 2, Name: "two", Statements: []string{"DROP TABLE capture_records"}})
	require.ErrorContains(t, openClose(t, extensionOptions(t, schema, ext)), "removed table capture_records")
	assert.True(t, tableExists(t, schema, "capture_records"))
}
