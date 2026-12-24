package postgres

import (
	"context"
	"testing"
	"time"

	"github.com/ethereum/go-ethereum/common"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"

	"github.com/0xmhha/indexer-go/pkg/core/model"
	"github.com/0xmhha/indexer-go/pkg/core/port"
)

const (
	fixtureRows = 8 // rows of each table in one filterFixture block
	visibleTx   = "exec_visible_transactions"
	visibleRcpt = "exec_visible_receipts"
)

// fixtureAt is filterFixture with transaction hashes unique to the height.
func fixtureAt(number uint64, hash byte) (*model.Block, []*model.Receipt) {
	b, rs := filterFixture(number, hash, 5)
	for i, tx := range b.Transactions {
		tx.Hash = common.Hash{0xaa, hash, byte(number), byte(i)}
		rs[i].TxHash = tx.Hash
	}
	return b, rs
}

// forgetColumns makes the stored rows up to end look like rows of a build
// without the filter columns, as migration 26 finds them.
func forgetColumns(t *testing.T, s *Store, end uint64) {
	t.Helper()
	for _, q := range []string{
		"UPDATE transactions SET tx_type = NULL, value = NULL, method_selector = NULL WHERE block_number <= $1",
		"UPDATE receipts SET gas_used = NULL WHERE block_number <= $1",
	} {
		_, err := s.pool.Exec(t.Context(), q, i64(end))
		require.NoError(t, err)
	}
	_, err := s.pool.Exec(t.Context(), "INSERT INTO meta (name, value) VALUES ('filter_columns_pending', int8send($1))", i64(end))
	require.NoError(t, err)
}

// oldStore has blocks 1..blocks, ingested with undo, whose rows lack the
// filter columns.
func oldStore(t *testing.T, schema string, blocks uint64) *Store {
	t.Helper()
	s := openTestStore(t, schema, false)
	for n := uint64(1); n <= blocks; n++ {
		b, rs := fixtureAt(n, 1)
		writeFilterBlock(t, s, b, rs)
	}
	forgetColumns(t, s, blocks)
	return s
}

func fillStep(t *testing.T, s *Store, maxRows int) port.ColumnFillStep {
	t.Helper()
	step, err := s.FillFilterColumns(t.Context(), maxRows)
	require.NoError(t, err)
	return step
}

// fillAll steps until the store no longer asks for more.
func fillAll(t *testing.T, s *Store, maxRows int) (last port.ColumnFillStep, steps int) {
	t.Helper()
	for steps = 1; steps < 100; steps++ {
		if last = fillStep(t, s, maxRows); last.State != port.ColumnFillMore {
			return last, steps
		}
	}
	t.Fatal("filling did not end")
	return last, steps
}

func count(t *testing.T, s *Store, query string) int {
	t.Helper()
	var n int
	require.NoError(t, s.pool.QueryRow(t.Context(), query).Scan(&n))
	return n
}

const (
	entries      = "SELECT count(*) FROM meta WHERE name LIKE 'filter_columns_%'"
	unfilledTx   = "SELECT count(*) FROM transactions WHERE tx_type IS NULL"
	unfilledRcpt = "SELECT count(*) FROM receipts WHERE gas_used IS NULL"
)

func requireComplete(t *testing.T, s *Store, want bool) {
	t.Helper()
	complete, err := s.FilterColumnsComplete(t.Context())
	require.NoError(t, err)
	require.Equal(t, want, complete)
}

// readOnlySessions returns a store whose sessions refuse every write.
func readOnlySessions(t *testing.T, schema string) *Store {
	t.Helper()
	cfg, err := pgxpool.ParseConfig(testDSN(t))
	require.NoError(t, err)
	cfg.MaxConns = 2
	cfg.ConnConfig.RuntimeParams["search_path"] = schema
	cfg.ConnConfig.RuntimeParams["default_transaction_read_only"] = "on"
	pool, err := pgxpool.NewWithConfig(t.Context(), cfg)
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	return newStore(pool, schema, Options{})
}

// TestFillFilterColumnsUpgrade: rows of a schema 25 database end with the
// values of their encoded models and no entry remains.
func TestFillFilterColumnsUpgrade(t *testing.T) {
	schema := newTestSchema(t)
	conn := migrateTo(t, schema, filterSchemaVersion-1)
	for n := uint64(1); n <= 3; n++ {
		b, rs := fixtureAt(n, 1)
		for i, tx := range b.Transactions {
			data, err := model.EncodeTransaction(tx)
			require.NoError(t, err)
			_, err = conn.Exec(t.Context(), `INSERT INTO transactions(hash,block_number,tx_index,block_hash,from_addr,data)
				VALUES($1,$2,$3,$4,'\x03',$5)`, tx.Hash.Bytes(), i64(n), i, b.Hash.Bytes(), data)
			require.NoError(t, err)
			data, err = model.EncodeReceipt(rs[i])
			require.NoError(t, err)
			_, err = conn.Exec(t.Context(), `INSERT INTO receipts(tx_hash,block_number,tx_index,block_hash,status,data)
				VALUES($1,$2,$3,$4,1,$5)`, tx.Hash.Bytes(), i64(n), i, b.Hash.Bytes(), data)
			require.NoError(t, err)
		}
	}
	// Progress an incomplete return to schema 25 left must not skip rows.
	_, err := conn.Exec(t.Context(), `INSERT INTO meta (name, value) VALUES ('filter_columns_filled', '\x00000000000000020000000000000000')`)
	require.NoError(t, err)
	s := openTestStore(t, schema, false)
	requireComplete(t, s, false)

	step, steps := fillAll(t, s, fixtureRows)
	assert.Equal(t, port.ColumnFillDone, step.State)
	assert.Equal(t, 3, steps, "one block a step")
	assert.Zero(t, step.Damaged)
	requireFilterColumns(t, s, visibleTx, visibleRcpt, 3*fixtureRows)
	assert.Zero(t, count(t, s, entries))
	requireComplete(t, s, true)
}

// TestFillFilterColumnsSteps: a step is bounded by rows, a block larger than
// the bound is filled whole, progress survives a restart and filled rows are
// not written again.
func TestFillFilterColumnsSteps(t *testing.T) {
	schema := newTestSchema(t)
	s := oldStore(t, schema, 3)
	step := fillStep(t, s, 1)
	assert.Equal(t, port.ColumnFillStep{State: port.ColumnFillMore, Rows: 2 * fixtureRows, Height: 1, End: 3}, step)
	assert.Equal(t, 2*fixtureRows, count(t, s, unfilledTx))
	require.NoError(t, s.Close())

	s = openTestStore(t, schema, false)
	written := count(t, s, "SELECT COALESCE(sum(xmin::text::bigint), 0) FROM transactions WHERE block_number = 1")
	step, steps := fillAll(t, s, 1)
	assert.Equal(t, port.ColumnFillDone, step.State)
	assert.Equal(t, 2, steps)
	assert.Equal(t, written, count(t, s, "SELECT COALESCE(sum(xmin::text::bigint), 0) FROM transactions WHERE block_number = 1"))
	requireFilterColumns(t, s, visibleTx, visibleRcpt, 3*fixtureRows)
	// The undo of every block is as ingest left it.
	assert.Zero(t, count(t, s, "SELECT count(*) FROM transactions WHERE undo_height IS DISTINCT FROM block_number"))
	assert.Zero(t, count(t, s, "SELECT count(*) FROM undo_log WHERE tbl IN ('transactions', 'receipts')"))

	ro := readOnlySessions(t, schema)
	assert.Equal(t, port.ColumnFillStep{}, fillStep(t, ro, 1), "a complete database is only read")
}

// TestFillFilterColumnsReorg: a rollback below and above the progress height
// deletes the rows as before, and the blocks written again keep their values.
func TestFillFilterColumnsReorg(t *testing.T) {
	for name, to := range map[string]uint64{"below the progress": 1, "above the progress": 3} {
		t.Run(name, func(t *testing.T) {
			s := oldStore(t, newTestSchema(t), 4)
			require.Equal(t, uint64(1), fillStep(t, s, fixtureRows).Height)
			require.Equal(t, uint64(2), fillStep(t, s, fixtureRows).Height)

			_, err := s.RollbackTo(t.Context(), to, nil)
			require.NoError(t, err)
			require.Equal(t, int(to)*fixtureRows, count(t, s, "SELECT count(*) FROM transactions"))
			require.Equal(t, int(to)*fixtureRows, count(t, s, "SELECT count(*) FROM receipts"))
			for n := to + 1; n <= 5; n++ {
				b, rs := fixtureAt(n, 2)
				writeFilterBlock(t, s, b, rs)
			}
			step, _ := fillAll(t, s, fixtureRows)
			assert.Equal(t, port.ColumnFillDone, step.State)
			requireFilterColumns(t, s, visibleTx, visibleRcpt, 5*fixtureRows)
			assert.Zero(t, count(t, s, entries))
		})
	}
}

// TestFillFilterColumnsBesideIngest: blocks written between steps keep their
// values and their undo.
func TestFillFilterColumnsBesideIngest(t *testing.T) {
	s := oldStore(t, newTestSchema(t), 3)
	for n := uint64(4); ; n++ {
		b, rs := fixtureAt(n, 1)
		writeFilterBlock(t, s, b, rs)
		if step := fillStep(t, s, fixtureRows); step.State != port.ColumnFillMore {
			require.Equal(t, port.ColumnFillDone, step.State)
			assert.Equal(t, uint64(3), step.End)
			requireFilterColumns(t, s, visibleTx, visibleRcpt, int(n)*fixtureRows)
			_, err := s.RollbackTo(t.Context(), 1, nil)
			require.NoError(t, err)
			requireFilterColumns(t, s, visibleTx, visibleRcpt, fixtureRows)
			return
		}
		require.Less(t, n, uint64(10))
	}
}

// TestFillFilterColumnsCanceled: a step canceled while it writes records
// nothing and the next one fills the rows.
func TestFillFilterColumnsCanceled(t *testing.T) {
	schema := newTestSchema(t)
	s := oldStore(t, schema, 2)
	holder := schemaConn(t, schema)
	held, err := holder.Begin(t.Context())
	require.NoError(t, err)
	defer func() { _ = held.Rollback(context.Background()) }()
	_, err = held.Exec(t.Context(), "SELECT 1 FROM receipts FOR UPDATE")
	require.NoError(t, err)

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := s.FillFilterColumns(ctx, 100)
		done <- err
	}()
	require.Eventually(t, func() bool {
		return count(t, s, "SELECT count(*) FROM pg_locks WHERE NOT granted") > 0
	}, 10*time.Second, 5*time.Millisecond)
	cancel()
	require.ErrorIs(t, <-done, context.Canceled)
	require.NoError(t, held.Rollback(t.Context()))

	assert.Equal(t, 2*fixtureRows, count(t, s, unfilledTx))
	assert.Equal(t, 1, count(t, s, entries))
	step, _ := fillAll(t, s, 100)
	assert.Equal(t, port.ColumnFillDone, step.State)
}

// TestFillFilterColumnsDamagedRow: a row that cannot be decoded keeps its
// NULL columns, the rest is filled and the database stays incomplete.
func TestFillFilterColumnsDamagedRow(t *testing.T) {
	schema := newTestSchema(t)
	s := oldStore(t, schema, 3)
	var tx, receipt []byte
	require.NoError(t, s.pool.QueryRow(t.Context(), "SELECT data FROM transactions WHERE block_number = 1 AND tx_index = 0").Scan(&tx))
	require.NoError(t, s.pool.QueryRow(t.Context(), "SELECT data FROM receipts WHERE block_number = 2 AND tx_index = 0").Scan(&receipt))
	for table, height := range map[string]int{"transactions": 1, "receipts": 2} {
		_, err := s.pool.Exec(t.Context(), "UPDATE "+table+` SET data = '\xff' WHERE block_number = $1 AND tx_index = 0`, height)
		require.NoError(t, err)
	}

	step, _ := fillAll(t, s, fixtureRows)
	assert.Equal(t, port.ColumnFillIncomplete, step.State)
	assert.Equal(t, uint64(2), step.Damaged)
	assert.Equal(t, 1, count(t, s, unfilledTx))
	assert.Equal(t, 1, count(t, s, unfilledRcpt))
	requireComplete(t, s, false)

	again := fillStep(t, readOnlySessions(t, schema), fixtureRows)
	assert.Equal(t, port.ColumnFillIncomplete, again.State)
	assert.Equal(t, uint64(2), again.Damaged)

	// Repaired rows are filled once the progress entry is removed.
	for table, data := range map[string][]byte{"transactions": tx, "receipts": receipt} {
		height := map[string]int{"transactions": 1, "receipts": 2}[table]
		_, err := s.pool.Exec(t.Context(), "UPDATE "+table+" SET data = $1 WHERE block_number = $2 AND tx_index = 0", data, height)
		require.NoError(t, err)
	}
	_, err := s.pool.Exec(t.Context(), "DELETE FROM meta WHERE name = 'filter_columns_filled'")
	require.NoError(t, err)
	step, _ = fillAll(t, s, fixtureRows)
	assert.Equal(t, port.ColumnFillDone, step.State)
	requireFilterColumns(t, s, visibleTx, visibleRcpt, 3*fixtureRows)
}

// TestFillFilterColumnsWaitsForUndo: rows a build before undo by height
// wrote can be restored by a rollback without the columns, so nothing is
// filled while such a record exists.
func TestFillFilterColumnsWaitsForUndo(t *testing.T) {
	s := oldStore(t, newTestSchema(t), 2)
	_, err := s.pool.Exec(t.Context(), `INSERT INTO undo_log (height, tbl, op, pk, old) VALUES (2, 'transactions', 'U', '{}', '{}')`)
	require.NoError(t, err)
	assert.Equal(t, port.ColumnFillWaiting, fillStep(t, s, 100).State)
	assert.Equal(t, 2*fixtureRows, count(t, s, unfilledTx))
	_, err = s.pool.Exec(t.Context(), "DELETE FROM undo_log WHERE tbl = 'transactions'")
	require.NoError(t, err)
	step, _ := fillAll(t, s, 100)
	assert.Equal(t, port.ColumnFillDone, step.State)
}

// TestFillFilterColumnsLockedRow: a row another session holds must not hold
// the writer, and so ingest, for longer than the lock timeout.
func TestFillFilterColumnsLockedRow(t *testing.T) {
	schema := newTestSchema(t)
	s := oldStore(t, schema, 2)
	held, err := schemaConn(t, schema).Begin(t.Context())
	require.NoError(t, err)
	defer func() { _ = held.Rollback(context.Background()) }()
	_, err = held.Exec(t.Context(), "SELECT 1 FROM transactions WHERE block_number = 1 FOR UPDATE")
	require.NoError(t, err)

	ctx, cancel := context.WithTimeout(t.Context(), 10*filterFillLockTimeout)
	defer cancel()
	_, err = s.FillFilterColumns(ctx, 100)
	require.Error(t, err)
	require.NoError(t, ctx.Err(), "the step ended by itself")
	require.NoError(t, held.Rollback(t.Context()))
	step, _ := fillAll(t, s, 100)
	assert.Equal(t, port.ColumnFillDone, step.State)
	requireFilterColumns(t, s, visibleTx, visibleRcpt, 2*fixtureRows)
}

// TestFillFilterColumnsWarnsOncePerStep: many damaged rows must not flood
// the log.
func TestFillFilterColumnsWarnsOncePerStep(t *testing.T) {
	s := oldStore(t, newTestSchema(t), 3)
	core, logs := observer.New(zap.WarnLevel)
	s.logger = zap.New(core)
	_, err := s.pool.Exec(t.Context(), `UPDATE transactions SET data = '\xff'`)
	require.NoError(t, err)
	step := fillStep(t, s, 100)
	assert.Equal(t, uint64(3*fixtureRows), step.Damaged)
	entries := logs.All()
	require.Len(t, entries, 1)
	assert.Equal(t, uint64(3*fixtureRows), entries[0].ContextMap()["damaged_rows"])
}

// TestFillFilterColumnsExecutionMode: an execution database is not filled.
func TestFillFilterColumnsExecutionMode(t *testing.T) {
	s, _, b, rs := executionCoreFixture(t)
	writeRows := func() {
		require.NoError(t, s.SetBlock(t.Context(), b))
		require.NoError(t, s.SetReceipt(t.Context(), rs[0]))
	}
	writeRows()
	forgetColumns(t, s, 1)
	assert.Equal(t, port.ColumnFillStep{}, fillStep(t, s, 100))
	assert.Equal(t, 1, count(t, s, unfilledTx))
	assert.Equal(t, 1, count(t, s, entries))
	requireComplete(t, s, false)
}

// TestFillFilterColumnsEmptyHeights: entries of a database whose rows are
// gone are removed.
func TestFillFilterColumnsEmptyHeights(t *testing.T) {
	s := newTestStore(t)
	forgetColumns(t, s, 1_000_000)
	step, steps := fillAll(t, s, 100)
	assert.Equal(t, port.ColumnFillDone, step.State)
	assert.Equal(t, 1, steps)
	assert.Zero(t, count(t, s, entries))
}
