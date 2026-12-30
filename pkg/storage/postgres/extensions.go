package postgres

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"sync"

	"github.com/jackc/pgx/v5"
	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/pkg/query"
)

// Extensions own tables whose shape changes apart from the core releases.
// Their migrations are recorded per namespace in
// schema_extension_migrations (migration 0027) and are applied after the
// core ones, by namespace and version, each in a transaction of its own
// under migrateLock. A recorded migration is never edited; a change is a
// new version.
//
// A migration may create, change and drop the tables of its namespace only:
// the namespace itself and names that begin with "<namespace>_". Every one
// of them is tracked for undo (undo_track or undo_by_height_track). One that
// drops a table deletes the table's rows of undo_log and undo_by_height
// first, also when it creates the table again. A namespace that begins with
// another and "_" shares its tables with that one. Only which tables exist,
// whether they are tracked and the undo records of dropped ones are checked
// after a migration. What its statements do to the rows or columns of other tables,
// to views, functions, other schemas or session settings is not.

// Extension is a set of tables whose shape changes apart from the core
// releases: the namespace their names begin with, and its migrations.
type Extension struct {
	// Namespace is a lower case identifier that is no core table's name.
	Namespace  string
	Migrations []ExtensionMigration
	// Rebuildable, for a table that can be filled again: a recorded
	// migration that differs is left as it is when the store opens, for
	// ResetDeclaredTable to replace. A read-only store refuses it.
	Rebuildable bool
	// SingleTable says the extension is one table named as its namespace.
	// While it holds no rows, a changed definition is no reason to refuse:
	// Open creates the table again.
	SingleTable bool
}

// ExtensionMigration is one change of an extension's tables.
type ExtensionMigration struct {
	// Version is 1, 2, ... in the order given.
	Version int
	Name    string
	// Statements run in order in one transaction; they neither commit nor
	// roll back.
	Statements []string
}

var coreTableStatement = regexp.MustCompile(`(?im)^\s*CREATE\s+(?:OR\s+REPLACE\s+)?(?:TABLE|VIEW)\s+(?:IF\s+NOT\s+EXISTS\s+)?([a-z_][a-z0-9_]*)`)

// coreTables returns the names of the tables and views of the core schema,
// read from the migrations so they are known without a database.
var coreTables = sync.OnceValues(func() (map[string]bool, error) {
	ms, err := migrations()
	if err != nil {
		return nil, err
	}
	names := map[string]bool{"schema_migrations": true} // created by Migrate
	for _, m := range ms {
		for _, match := range coreTableStatement.FindAllStringSubmatch(m.sql, -1) {
			names[match[1]] = true
		}
	}
	return names, nil
})

// checkExtensionOptions refuses a wrong registration before the database is
// reached.
func checkExtensionOptions(opts Options) error {
	if slices.Contains(opts.OwnedPrefixes, "") {
		return fmt.Errorf("postgres: an owned prefix is empty, which would own every namespace")
	}
	core, err := coreTables()
	if err != nil {
		return err
	}
	seen := map[string]bool{}
	for _, e := range opts.Extensions {
		if _, err := query.QuoteIdentifier(e.Namespace); err != nil {
			return fmt.Errorf("postgres: extension namespace %q: %w", e.Namespace, err)
		}
		if core[e.Namespace] {
			return fmt.Errorf("postgres: extension namespace %q is the name of a core table", e.Namespace)
		}
		if seen[e.Namespace] {
			return fmt.Errorf("postgres: extension %s is registered twice", e.Namespace)
		}
		seen[e.Namespace] = true
		for i, m := range e.Migrations {
			if m.Version != i+1 {
				return fmt.Errorf("postgres: extension %s: migration versions must be 1, 2, ...; found %d at position %d", e.Namespace, m.Version, i+1)
			}
		}
	}
	return nil
}

// checksum identifies the statements of a migration. Each is preceded by
// its length, so different lists never hash the same bytes.
func checksum(statements []string) []byte {
	h := sha256.New()
	var length [8]byte
	for _, s := range statements {
		binary.BigEndian.PutUint64(length[:], uint64(len(s)))
		h.Write(length[:])
		h.Write([]byte(s))
	}
	return h.Sum(nil)
}

// recordedMigration is a row of the ledger.
type recordedMigration struct {
	version  int
	name     string
	checksum []byte
}

// readLedger returns the recorded migrations of each namespace in version
// order.
func readLedger(ctx context.Context, q querier) (map[string][]recordedMigration, error) {
	rows, err := q.Query(ctx, "SELECT namespace, version, name, checksum FROM schema_extension_migrations ORDER BY namespace, version")
	if err != nil {
		return nil, fmt.Errorf("postgres: read extension ledger: %w", err)
	}
	ledger := map[string][]recordedMigration{}
	var namespace string
	var m recordedMigration
	_, err = pgx.ForEachRow(rows, []any{&namespace, &m.version, &m.name, &m.checksum}, func() error {
		ledger[namespace] = append(ledger[namespace], recordedMigration{version: m.version, name: m.name, checksum: bytes.Clone(m.checksum)})
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("postgres: read extension ledger: %w", err)
	}
	return ledger, nil
}

// ledgerCheck is what a tolerated ledger asks of the store that opens it.
type ledgerCheck struct {
	unregistered []string    // recorded, not registered: left alone
	stale        []string    // to be rebuilt by ResetDeclaredTable
	empty        []Extension // differ and hold no rows: to be created again
}

// checkLedger compares every registered and every recorded namespace. It
// asks q whether a table of another definition holds rows.
func (s *Pool4Coordinator) checkLedger(ctx context.Context, q querier, ledger map[string][]recordedMigration) (check ledgerCheck, err error) {
	var unregistered, stale []string
	var empty []Extension
	registered := map[string]bool{}
	// A pending migration is reported after every namespace's ledger has
	// been compared: a difference says more.
	var pending error
	for _, e := range s.extensions {
		registered[e.Namespace] = true
		recorded := ledger[e.Namespace]
		for i, r := range recorded {
			switch {
			case r.version > len(e.Migrations):
				return check, fmt.Errorf("postgres: extension %s has migration %d, this build has %d: the schema is newer than this build", e.Namespace, r.version, len(e.Migrations))
			case r.version != i+1:
				return check, fmt.Errorf("postgres: the ledger of extension %s skips migration %d", e.Namespace, i+1)
			}
			m := e.Migrations[i]
			if r.name == m.Name && bytes.Equal(r.checksum, checksum(m.Statements)) {
				continue
			}
			differs := fmt.Errorf("postgres: extension %s migration %d differs from the applied one (%q)", e.Namespace, r.version, r.name)
			recreate := false
			if e.SingleTable {
				if recreate, err = tableEmpty(ctx, q, e.Namespace); err != nil {
					return check, err
				}
			}
			switch {
			case !recreate && !e.Rebuildable:
				return check, differs
			case s.readOnly:
				return check, fmt.Errorf("%w: it is to be rebuilt (start an ingest process)", differs)
			}
			if recreate {
				empty = append(empty, e)
			} else {
				stale = append(stale, e.Namespace)
			}
			break
		}
		if s.readOnly && len(recorded) < len(e.Migrations) && pending == nil {
			pending = fmt.Errorf("postgres: extension %s migration %d is not applied (start an ingest process to migrate)", e.Namespace, len(recorded)+1)
		}
	}
	if pending != nil {
		return check, pending
	}
	for _, namespace := range slices.Sorted(maps.Keys(ledger)) {
		if registered[namespace] {
			continue
		}
		owned := slices.ContainsFunc(s.owned, func(p string) bool { return strings.HasPrefix(namespace, p) })
		if !owned && !s.readOnly {
			return check, fmt.Errorf("postgres: the database has extension %q, which this process does not know", namespace)
		}
		unregistered = append(unregistered, namespace)
	}
	return ledgerCheck{unregistered: unregistered, stale: stale, empty: empty}, nil
}

// migrateExtensions checks the whole ledger and then, unless the store is
// read-only, applies what it lacks. Nothing is applied while any namespace
// is refused.
func (s *Pool4Coordinator) migrateExtensions(ctx context.Context) error {
	ledger, err := readLedger(ctx, s.pool)
	if err != nil {
		return err
	}
	check, err := s.checkLedger(ctx, s.pool, ledger)
	if err != nil {
		return err
	}
	for _, namespace := range check.stale {
		s.stale.Store(namespace, true)
	}
	// An empty table has nothing to keep: it is created again at once, as it
	// is registered now.
	for _, e := range check.empty {
		if err := s.inDDLTx(ctx, func(tx pgx.Tx) error { return s.recreateEmpty(ctx, tx, e) }); err != nil {
			return fmt.Errorf("postgres: create %s again: %w", e.Namespace, err)
		}
	}
	if !s.readOnly {
		ordered := slices.SortedFunc(slices.Values(s.extensions), func(a, b Extension) int {
			return strings.Compare(a.Namespace, b.Namespace)
		})
		for _, e := range ordered {
			for _, m := range e.Migrations[len(ledger[e.Namespace]):] {
				if err := s.applyExtensionMigration(ctx, e.Namespace, m); err != nil {
					return fmt.Errorf("postgres: extension %s migration %d (%s): %w", e.Namespace, m.Version, m.Name, err)
				}
			}
		}
	}
	if len(check.unregistered) > 0 {
		s.logger.Warn("Extension tables in the database are dormant: they are not registered and are left alone",
			zap.Strings("namespaces", check.unregistered))
	}
	return nil
}

// tableEmpty reports whether a table holds no rows.
func tableEmpty(ctx context.Context, q querier, name string) (empty bool, err error) {
	table, err := query.QuoteIdentifier(name)
	if err != nil {
		return false, err
	}
	if err := q.QueryRow(ctx, "SELECT NOT EXISTS (SELECT 1 FROM "+table+")").Scan(&empty); err != nil {
		return false, fmt.Errorf("postgres: look for rows of %s: %w", name, err)
	}
	return empty, nil
}

// recreateEmpty creates an empty table again. It fails if rows were written
// since the table was found empty; the next Open then compares again.
func (s *Pool4Coordinator) recreateEmpty(ctx context.Context, tx pgx.Tx, e Extension) error {
	table, err := query.QuoteIdentifier(e.Namespace)
	if err != nil {
		return err
	}
	if err := lockForDDL(ctx, tx); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, "LOCK TABLE "+table+" IN ACCESS EXCLUSIVE MODE"); err != nil {
		return err
	}
	empty, err := tableEmpty(ctx, tx, e.Namespace)
	if err != nil {
		return err
	}
	if !empty {
		return fmt.Errorf("another process writes its rows")
	}
	return s.recreateExtension(ctx, tx, e)
}

// lockForDDL takes the migration lock for the rest of tx, which then waits
// for the readers of a table at most declaredResetLockTimeout.
func lockForDDL(ctx context.Context, tx pgx.Tx) error {
	if _, err := tx.Exec(ctx, "SELECT set_config('lock_timeout', $1, true)", declaredResetLockTimeout); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock($1)", migrateLock); err != nil {
		return fmt.Errorf("lock migrations: %w", err)
	}
	return nil
}

// applyExtensionMigration applies m in a transaction of its own, unless
// another process has applied it.
func (s *Pool4Coordinator) applyExtensionMigration(ctx context.Context, namespace string, m ExtensionMigration) error {
	// Read committed whatever the database's default: the ledger is read
	// after the lock is granted and must show what its last holder wrote.
	return pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.ReadCommitted}, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock($1)", migrateLock); err != nil {
			return fmt.Errorf("lock migrations: %w", err)
		}
		ledger, err := readLedger(ctx, tx)
		if err != nil {
			return err
		}
		if _, err := s.checkLedger(ctx, tx, ledger); err != nil {
			return err
		}
		if len(ledger[namespace]) >= m.Version {
			return nil
		}
		before, err := schemaRelations(ctx, tx)
		if err != nil {
			return err
		}
		id, err := transactionID(ctx, tx)
		if err != nil {
			return err
		}
		for _, statement := range m.Statements {
			if _, err := tx.Exec(ctx, statement); err != nil {
				return err
			}
		}
		if now, err := transactionID(ctx, tx); err != nil {
			return err
		} else if now != id {
			return fmt.Errorf("a statement ends its transaction; what it committed stays")
		}
		if err := checkExtensionEffects(ctx, tx, namespace, before); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, "INSERT INTO schema_extension_migrations (namespace, version, name, checksum) VALUES ($1, $2, $3, $4)",
			namespace, m.Version, m.Name, checksum(m.Statements))
		return err
	})
}

func transactionID(ctx context.Context, tx pgx.Tx) (id string, err error) {
	err = tx.QueryRow(ctx, "SELECT pg_current_xact_id()::text").Scan(&id)
	return id, err
}

// relation is a table of the store's schema that holds rows.
type relation struct {
	oid     uint32
	name    string
	parent  string // the table it is a partition of
	tracked bool   // undone by the undo trigger or by height
}

// schemaRelations returns the tables of the schema by object id.
func schemaRelations(ctx context.Context, tx pgx.Tx) (map[uint32]relation, error) {
	rows, err := tx.Query(ctx, `SELECT c.oid, c.relname,
			COALESCE((SELECT p.relname FROM pg_inherits i JOIN pg_class p ON p.oid = i.inhparent
				WHERE i.inhrelid = c.oid AND c.relispartition), ''),
			EXISTS (SELECT 1 FROM pg_trigger g WHERE g.tgrelid = c.oid AND g.tgname = 'undo_record')
			OR (EXISTS (SELECT 1 FROM undo_by_height u WHERE u.tbl = c.relname)
				AND EXISTS (SELECT 1 FROM pg_trigger g WHERE g.tgrelid = c.oid AND g.tgname = 'undo_height_guard'))
		FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
		WHERE n.nspname = current_schema() AND c.relkind IN ('r', 'p', 'm', 'f')`)
	if err != nil {
		return nil, err
	}
	out := map[uint32]relation{}
	var r relation
	_, err = pgx.ForEachRow(rows, []any{&r.oid, &r.name, &r.parent, &r.tracked}, func() error {
		out[r.oid] = r
		return nil
	})
	return out, err
}

// checkExtensionEffects compares the tables with those before the
// migration of namespace.
func checkExtensionEffects(ctx context.Context, tx pgx.Tx, namespace string, before map[uint32]relation) error {
	core, err := coreTables()
	if err != nil {
		return err
	}
	after, err := schemaRelations(ctx, tx)
	if err != nil {
		return err
	}
	// Partitions of core tables are left out: a running writer adds them,
	// and another process's commit is visible here.
	owns := func(name string) bool {
		return !core[name] && (name == namespace || strings.HasPrefix(name, namespace+"_"))
	}
	var removed []string
	for _, oid := range slices.Sorted(maps.Keys(before)) {
		r := before[oid]
		if core[r.parent] || after[oid].name == r.name {
			continue
		}
		if !owns(r.name) {
			return fmt.Errorf("it removed table %s, which is outside the namespace", r.name)
		}
		removed = append(removed, r.name)
	}
	for _, oid := range slices.Sorted(maps.Keys(after)) {
		r := after[oid]
		if core[r.parent] {
			continue
		}
		if before[oid].name != r.name && !owns(r.name) {
			return fmt.Errorf("it created table %s, which is outside the namespace", r.name)
		}
		if owns(r.name) && !r.tracked {
			return fmt.Errorf("table %s is not tracked for undo (undo_track or undo_by_height_track)", r.name)
		}
	}
	// A rollback would fail on a record of a table that is gone, and would
	// apply the old table's records to one created again under its name.
	var left string
	err = tx.QueryRow(ctx, `SELECT COALESCE(min(tbl), '') FROM (
			SELECT tbl FROM undo_log WHERE tbl = ANY($1)
			UNION ALL
			SELECT u.tbl FROM undo_by_height u WHERE u.tbl = ANY($1) AND NOT EXISTS (
				SELECT 1 FROM pg_trigger g WHERE g.tgrelid = to_regclass(quote_ident(u.tbl)) AND g.tgname = 'undo_height_guard')) AS t`, removed).Scan(&left)
	if err != nil {
		return err
	}
	if left != "" {
		return fmt.Errorf("it removed a table and left the undo records of %s (undo_by_height, undo_log)", left)
	}
	return nil
}
