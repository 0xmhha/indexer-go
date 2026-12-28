package postgres

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"math/big"
	"math/rand/v2"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/0xmhha/indexer-go/internal/publicerror"
	"github.com/0xmhha/indexer-go/pkg/core/port"
	"github.com/0xmhha/indexer-go/pkg/query"
)

func ref(table, column string) query.Ref { return query.Ref{Table: table, Column: column} }

// hashList lists the transaction hashes, newest block first.
func hashList(limit int) query.Spec {
	return query.Spec{Root: "transactions", Select: []query.Ref{ref("transactions", "hash")},
		OrderBy: []query.Order{{Column: ref("transactions", "block_number"), Descending: true}, {Column: ref("transactions", "hash")}},
		Limit:   limit}
}

type seededTx struct {
	hash, from, to []byte
	block, index   int64
	status         int64
}

// seedListRows writes transactions with many ties in block, position and
// sender, each with a receipt and an ERC-20 transfer of a tied amount.
func seedListRows(t *testing.T, s *Store, n int) []seededTx {
	t.Helper()
	r := rand.New(rand.NewPCG(1, 2)) //nolint:gosec // reproducible test data
	out := make([]seededTx, n)
	for i := range out {
		tx := seededTx{hash: []byte{byte(r.IntN(256)), byte(i)}, from: []byte{byte(r.IntN(3))},
			block: int64(r.IntN(4)), index: int64(r.IntN(3)), status: int64(r.IntN(2))}
		if r.IntN(3) > 0 {
			tx.to = []byte{byte(r.IntN(3))}
		}
		out[i] = tx
		_, err := s.pool.Exec(t.Context(), `INSERT INTO transactions (hash, block_number, tx_index, block_hash, from_addr, to_addr, data)
			VALUES ($1, $2, $3, $1, $4, $5, $1)`, tx.hash, tx.block, tx.index, tx.from, tx.to)
		require.NoError(t, err)
		_, err = s.pool.Exec(t.Context(), `INSERT INTO receipts (tx_hash, block_number, tx_index, block_hash, status, data)
			VALUES ($1, $2, $3, $1, $4, $1)`, tx.hash, tx.block, tx.index, tx.status)
		require.NoError(t, err)
	}
	return out
}

// readAll follows the cursors of spec and returns every row.
func readAll(t *testing.T, s *Store, spec query.Spec) []port.RelationalRow {
	t.Helper()
	var all []port.RelationalRow
	for pages := 0; ; pages++ {
		require.Less(t, pages, 1000, "the cursor does not advance")
		rows, next, err := s.QueryRows(t.Context(), spec)
		require.NoError(t, err)
		all = append(all, rows...)
		if next == "" {
			return all
		}
		require.Len(t, rows, spec.Limit, "only a full page has a next one")
		spec.After = next
	}
}

func TestRelationalReaderPagesLikeASort(t *testing.T) {
	s := newTestStore(t)
	const n = 24
	seeded := seedListRows(t, s, n)

	spec := query.Spec{Root: "transactions",
		Select: []query.Ref{ref("transactions", "hash"), ref("transactions", "to_addr"), ref("transactions", "tx_index"), ref("receipts", "status")},
		Joins:  []string{"transaction_receipt"},
		OrderBy: []query.Order{
			{Column: ref("transactions", "block_number"), Descending: true},
			{Column: ref("transactions", "tx_index")},
			{Column: ref("receipts", "status"), Descending: true},
			{Column: ref("transactions", "hash")},
		}}
	sorted := slices.Clone(seeded)
	slices.SortFunc(sorted, func(a, b seededTx) int {
		return cmp.Or(cmp.Compare(b.block, a.block), cmp.Compare(a.index, b.index),
			cmp.Compare(b.status, a.status), bytes.Compare(a.hash, b.hash))
	})
	want := make([]port.RelationalRow, n)
	for i, tx := range sorted {
		to := port.RelationalValue{Bytes: tx.to}
		if tx.to == nil {
			to = port.RelationalValue{Null: true}
		}
		want[i] = port.RelationalRow{{Bytes: tx.hash}, to, {Int: tx.index}, {Int: tx.status}}
	}
	for size := 1; size <= n+1; size++ {
		spec.Limit = size
		require.Equal(t, want, readAll(t, s, spec), "page size %d", size)
	}
	rows, next, err := s.QueryRows(t.Context(), func() query.Spec {
		spec.Limit = 5
		spec.Filters = []query.Filter{{Column: ref("transactions", "block_number"), Op: query.OpAtLeast, Values: []query.Value{query.Int(100)}}}
		return spec
	}())
	require.NoError(t, err)
	assert.Empty(t, rows)
	assert.Empty(t, next)
}

// Amounts and booleans keep their type, and an order by a numeric column pages
// past values no bigint holds.
func TestRelationalReaderNumericAndBoolean(t *testing.T) {
	s := newTestStore(t)
	huge := new(big.Int).Lsh(big.NewInt(1), 200)
	amounts := []*big.Int{huge, big.NewInt(5), huge, big.NewInt(0), big.NewInt(5)}
	for i, v := range amounts {
		_, err := s.pool.Exec(t.Context(), `INSERT INTO erc20_transfers (tx_hash, log_index, contract, from_addr, to_addr, value, block_number, timestamp)
			VALUES ($1, 0, $1, $1, $1, $2::numeric, 1, 1)`, []byte{byte(i)}, v.String())
		require.NoError(t, err)
		_, err = s.pool.Exec(t.Context(), `INSERT INTO logs (block_number, tx_index, log_index, block_hash, tx_hash, address, topics, data, removed)
			VALUES (1, 0, $1, $2, $2, $2, $2, $2, $3)`, i, []byte{byte(i)}, i%2 == 0)
		require.NoError(t, err)
	}
	rows := readAll(t, s, query.Spec{Root: "erc20_transfers",
		Select: []query.Ref{ref("erc20_transfers", "value")}, Limit: 1,
		OrderBy: []query.Order{{Column: ref("erc20_transfers", "value"), Descending: true},
			{Column: ref("erc20_transfers", "tx_hash")}, {Column: ref("erc20_transfers", "log_index")}}})
	var got []string
	for _, row := range rows {
		got = append(got, row[0].Numeric.String())
	}
	assert.Equal(t, []string{huge.String(), huge.String(), "5", "5", "0"}, got)

	logs := readAll(t, s, query.Spec{Root: "logs", Select: []query.Ref{ref("logs", "removed"), ref("logs", "topic0")}, Limit: 2,
		OrderBy: []query.Order{{Column: ref("logs", "block_number")}, {Column: ref("logs", "tx_index")}, {Column: ref("logs", "log_index")}}})
	require.Len(t, logs, 5)
	for i, row := range logs {
		assert.Equal(t, port.RelationalRow{{Bool: i%2 == 0}, {Null: true}}, row)
	}
}

func TestRelationalReaderRefuses(t *testing.T) {
	s := newTestStore(t)
	spec := hashList(10)

	bad := spec
	bad.After = "nonsense"
	_, _, err := s.QueryRows(t.Context(), bad)
	require.ErrorIs(t, err, port.ErrInvalidCursor)
	assert.Equal(t, err.Error(), publicerror.Text(err), "the caller's cursor is no internal error")

	bad = spec
	bad.Root = "kv"
	_, _, err = s.QueryRows(t.Context(), bad)
	require.ErrorIs(t, err, query.ErrInvalidSpec)

	bound, tx, err := s.BeginBlock(t.Context())
	require.NoError(t, err)
	_, _, err = s.QueryRows(bound, spec)
	require.ErrorIs(t, err, port.ErrInvalidData)
	tx.Rollback()

	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	_, _, err = s.QueryRows(cancelled, spec)
	require.ErrorIs(t, err, context.Canceled)

	// Too little time left: no statement runs.
	var statements int
	observed := ObserveQueries(t.Context(), func(o QueryObservation) {
		if o.Stage == "query" {
			statements++
		}
	})
	short, stop := context.WithTimeout(observed, relationalDeadlineMargin)
	defer stop()
	_, _, err = s.QueryRows(short, spec)
	require.ErrorIs(t, err, context.DeadlineExceeded)
	assert.Zero(t, statements)
	assert.Zero(t, s.pool.Stat().AcquiredConns())
	assert.Empty(t, s.gate)

	require.NoError(t, s.Close())
	_, _, err = s.QueryRows(t.Context(), spec)
	var stored *port.StoreError
	require.ErrorAs(t, err, &stored, "a driver failure is a store failure")
}

// lockTable holds an exclusive lock on a table of the store from a connection
// outside its pool, so that reads of the table stay running until unlock.
func lockTable(t *testing.T, s *Store, table string) (unlock func()) {
	t.Helper()
	conn, err := pgx.Connect(context.Background(), testDSN(t))
	require.NoError(t, err)
	tx, err := conn.Begin(context.Background())
	require.NoError(t, err)
	_, err = tx.Exec(context.Background(), "LOCK TABLE "+pgx.Identifier{s.schema, table}.Sanitize()+" IN ACCESS EXCLUSIVE MODE")
	require.NoError(t, err)
	unlock = sync.OnceFunc(func() {
		_ = tx.Rollback(context.Background())
		_ = conn.Close(context.Background())
	})
	t.Cleanup(unlock)
	return unlock
}

// waitingReads waits until at least n statements of the store wait for a lock.
// More may: readers that run on their own can pass n between two polls.
func waitingReads(t *testing.T, s *Store, n int) {
	t.Helper()
	conn, err := pgx.Connect(context.Background(), testDSN(t))
	require.NoError(t, err)
	defer func() { _ = conn.Close(context.Background()) }()
	// Polled here, not with Eventually: its condition may still use the
	// connection when it gives up.
	got := -1
	for deadline := time.Now().Add(5 * time.Second); got < n && time.Now().Before(deadline); time.Sleep(2 * time.Millisecond) {
		require.NoError(t, conn.QueryRow(t.Context(), `SELECT count(*) FROM pg_stat_activity
			WHERE wait_event_type = 'Lock' AND query LIKE '%FROM %' AND pid IN (
				SELECT l.pid FROM pg_locks l JOIN pg_class c ON c.oid = l.relation JOIN pg_namespace n ON n.oid = c.relnamespace
				WHERE n.nspname = $1 AND NOT l.granted)`, s.schema).Scan(&got))
	}
	require.GreaterOrEqual(t, got, n, "reads waiting for a lock")
}

// assertQueryTimeout checks that err is a query timeout and nothing that would
// be answered as an internal error or stop the process as a storage failure.
func assertQueryTimeout(t *testing.T, err error) {
	t.Helper()
	require.ErrorIs(t, err, port.ErrQueryTimeout)
	var stored *port.StoreError
	assert.False(t, errors.As(err, &stored), "a timeout is no store failure")
	var state interface{ SQLState() string }
	assert.False(t, errors.As(err, &state), "no SQLSTATE for opsguard to classify")
	assert.Equal(t, err.Error(), publicerror.Text(err))
}

func TestRelationalReaderStatementTimeout(t *testing.T) {
	schema := newTestSchema(t)
	s, err := Open(t.Context(), Options{DSN: testDSN(t), Schema: schema, MaxConns: 1})
	require.NoError(t, err)
	t.Cleanup(func() { _ = s.Close() })
	unlock := lockTable(t, s, "transactions")

	ctx, cancel := context.WithTimeout(t.Context(), 400*time.Millisecond)
	defer cancel()
	opened := s.pool.Stat().NewConnsCount()
	_, _, err = s.QueryRows(ctx, hashList(10))
	assertQueryTimeout(t, err)
	require.NoError(t, ctx.Err(), "the statement ends before the caller does")

	unlock()
	_, _, err = s.QueryRows(t.Context(), hashList(10))
	require.NoError(t, err)
	var setting string
	require.NoError(t, s.pool.QueryRow(t.Context(), "SHOW statement_timeout").Scan(&setting))
	assert.Equal(t, "0", setting, "the limit ends with its transaction")
	assert.Equal(t, max(opened, 1), s.pool.Stat().NewConnsCount(), "the connection was kept")
}

// A shorter limit the operator set for the session or the transaction stays.
func TestRelationalReaderKeepsAShorterTimeout(t *testing.T) {
	s, cfg := executionFixture(t)
	require.NoError(t, s.InitExecution(t.Context(), cfg))
	alone, err := Open(t.Context(), Options{DSN: testDSN(t), Schema: s.schema, MaxConns: 1})
	require.NoError(t, err)
	t.Cleanup(func() { _ = alone.Close() })
	_, err = alone.pool.Exec(t.Context(), "SET statement_timeout = '200ms'") // the pool's only session
	require.NoError(t, err)
	lockTable(t, s, "transactions")

	started := time.Now()
	_, _, err = alone.QueryRows(t.Context(), hashList(10))
	assertQueryTimeout(t, err)
	assert.Less(t, time.Since(started), relationalStatementTimeout)

	require.NoError(t, s.ReadSnapshot(t.Context(), func(view context.Context) error {
		var set string
		require.NoError(t, s.q(view).QueryRow(view, "SELECT set_config('statement_timeout', '200', true)").Scan(&set))
		started := time.Now()
		_, _, err := s.QueryRows(view, hashList(10))
		assertQueryTimeout(t, err)
		assert.Less(t, time.Since(started), relationalStatementTimeout)
		return nil
	}))
}

// A statement an administrator cancelled has the SQLSTATE of a timeout but is
// a failure of the store.
func TestRelationalReaderAdministratorCancel(t *testing.T) {
	s := newTestStore(t)
	lockTable(t, s, "transactions")
	done := make(chan error, 1)
	go func() { _, _, err := s.QueryRows(t.Context(), hashList(10)); done <- err }()
	waitingReads(t, s, 1)
	_, err := s.pool.Exec(t.Context(), `SELECT pg_cancel_backend(l.pid) FROM pg_locks l JOIN pg_class c ON c.oid = l.relation
		JOIN pg_namespace n ON n.oid = c.relnamespace WHERE n.nspname = $1 AND NOT l.granted`, s.schema)
	require.NoError(t, err)
	err = <-done
	require.NotErrorIs(t, err, port.ErrQueryTimeout)
	var stored *port.StoreError
	require.ErrorAs(t, err, &stored)
}

// A process that indexes gives relational reads one connection of its pool.
func TestRelationalReaderIndexingRole(t *testing.T) {
	s := newTestStore(t)
	unlock := lockTable(t, s, "transactions")
	done := make(chan error, 3)
	for range 3 {
		go func() { _, _, err := s.QueryRows(t.Context(), hashList(10)); done <- err }()
	}
	waitingReads(t, s, 1)
	assert.Never(t, func() bool { return s.pool.Stat().AcquiredConns() > 1 }, 200*time.Millisecond, 5*time.Millisecond)
	unlock()
	for range 3 {
		require.NoError(t, <-done)
	}
}

func TestRelationalReaderCancellation(t *testing.T) {
	s := newTestStore(t)
	spec := hashList(10)
	read := func(ctx context.Context) <-chan error {
		done := make(chan error, 1)
		go func() { _, _, err := s.QueryRows(ctx, spec); done <- err }()
		return done
	}

	// While it waits for a slot.
	s.gate <- struct{}{}
	ctx, cancel := context.WithCancel(t.Context())
	done := read(ctx)
	cancel()
	require.ErrorIs(t, <-done, context.Canceled)
	assert.Zero(t, s.pool.Stat().AcquiredConns())
	<-s.gate

	// While its statement runs.
	unlock := lockTable(t, s, "transactions")
	ctx, cancel = context.WithCancel(t.Context())
	done = read(ctx)
	waitingReads(t, s, 1)
	cancel()
	require.ErrorIs(t, <-done, context.Canceled)
	assert.Empty(t, s.gate)
	require.Eventually(t, func() bool { return s.pool.Stat().AcquiredConns() == 0 }, 5*time.Second, time.Millisecond)
	unlock()
	require.NoError(t, <-read(t.Context()))
}

// currentTimeout reads the statement timeout of the snapshot bound to ctx.
func currentTimeout(t *testing.T, s *Store, ctx context.Context) string {
	t.Helper()
	var v string
	require.NoError(t, s.q(ctx).QueryRow(ctx, "SELECT current_setting('statement_timeout')").Scan(&v))
	return v
}

func TestRelationalReaderInsideSnapshot(t *testing.T) {
	s, cfg := executionFixture(t)
	require.NoError(t, s.InitExecution(t.Context(), cfg))
	blocks := query.Spec{Root: "blocks", Select: []query.Ref{ref("blocks", "number")},
		OrderBy: []query.Order{{Column: ref("blocks", "number")}}, Limit: 10}

	require.NoError(t, s.ReadSnapshot(t.Context(), func(view context.Context) error {
		var set string
		require.NoError(t, s.q(view).QueryRow(view, "SELECT set_config('statement_timeout', '7777', true)").Scan(&set))
		held := s.pool.Stat().AcquiredConns()

		rows, _, err := s.QueryRows(view, blocks)
		require.NoError(t, err)
		assert.Len(t, rows, 1)
		assert.Equal(t, "7777ms", currentTimeout(t, s, view), "restored after a success")

		unlock := lockTable(t, s, "transactions")
		field, cancel := context.WithTimeout(view, 400*time.Millisecond)
		defer cancel()
		_, _, err = s.QueryRows(field, hashList(10))
		assertQueryTimeout(t, err)
		assert.Equal(t, "7777ms", currentTimeout(t, s, view), "restored after a timeout")
		_, err = s.GetBlock(view, 0)
		require.NoError(t, err, "the snapshot still reads")
		unlock()

		_, _, err = s.QueryRows(view, hashList(10))
		require.NoError(t, err)
		assert.Equal(t, held, s.pool.Stat().AcquiredConns(), "no connection besides the snapshot's")
		return nil
	}))
	assert.Zero(t, s.pool.Stat().AcquiredConns())
	assert.Empty(t, s.gate)
}

// In execution mode a read shows only published rows and is refused while a
// rewind runs.
func TestQueryVisibleHeight(t *testing.T) {
	s, cfg, p := publicationFixture(t, 7)
	heights := query.Spec{Root: "blocks", Select: []query.Ref{ref("blocks", "number")},
		OrderBy: []query.Order{{Column: ref("blocks", "number")}}, Limit: 10}
	read := func(ctx context.Context) []int64 {
		rows, _, err := s.QueryRows(ctx, heights)
		require.NoError(t, err)
		var out []int64
		for _, row := range rows {
			out = append(out, row[0].Int)
		}
		return out
	}
	anchor, next := int64(cfg.Anchor.Height), int64(p.Ref.Height)
	require.Equal(t, []int64{anchor}, read(t.Context()), "a written, unpublished block is hidden")
	require.NoError(t, s.ReadSnapshot(t.Context(), func(view context.Context) error {
		require.Equal(t, []int64{anchor}, read(view))
		_, err := s.CommitExecution(t.Context(), p, func(context.Context) error { return nil }, func(context.Context) error { return nil })
		require.NoError(t, err)
		require.Equal(t, []int64{anchor}, read(view), "the snapshot keeps its height")
		return nil
	}))
	require.Equal(t, []int64{anchor, next}, read(t.Context()))

	_, err := s.pool.Exec(t.Context(), "UPDATE exec_control SET rewinding=true WHERE id")
	require.NoError(t, err)
	_, _, err = s.QueryRows(t.Context(), heights)
	require.ErrorIs(t, err, port.ErrExecutionRewinding)
	assert.Zero(t, s.pool.Stat().AcquiredConns())
}

func TestRelationalReaderSlotsFollowTheRole(t *testing.T) {
	writer := newTestStore(t)
	for _, c := range []struct {
		conns    int32
		readOnly bool
		slots    int
	}{{4, false, 1}, {20, false, 1}, {1, true, 1}, {2, true, 1}, {4, true, 2}, {6, true, 3}, {20, true, 4}} {
		s, err := Open(t.Context(), Options{DSN: testDSN(t), Schema: writer.schema, MaxConns: c.conns, ReadOnly: c.readOnly})
		require.NoError(t, err)
		assert.Equal(t, c.slots, cap(s.gate), "max_conns %d, read only %v", c.conns, c.readOnly)
		require.NoError(t, s.Close())
	}
}

// An API process reserves no connection: its relational reads run side by side
// and ordinary reads go on beside them.
func TestRelationalReaderAPIRole(t *testing.T) {
	writer := newTestStore(t)
	s := openTestStore(t, writer.schema, true)
	lease, err := s.ReserveQueryReader(t.Context())
	require.NoError(t, err)
	require.Nil(t, lease)
	unlock := lockTable(t, s, "transactions")

	done := make(chan error, 3)
	for range 3 {
		go func() { _, _, err := s.QueryRows(t.Context(), hashList(10)); done <- err }()
	}
	waitingReads(t, s, 2)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	for range 5 {
		_, err := s.HasBlock(ctx, 0)
		require.NoError(t, err)
	}
	assert.Equal(t, int32(2), s.pool.Stat().AcquiredConns(), "the third read holds no connection")
	unlock()
	for range 3 {
		require.NoError(t, <-done)
	}
}

// Snapshots that hold every connection and then read relationally, while a
// caller outside waits for one of those connections, all finish.
func TestRelationalReaderSnapshotsHoldEveryConnection(t *testing.T) {
	writer, cfg := executionFixture(t)
	require.NoError(t, writer.InitExecution(t.Context(), cfg))
	for _, conns := range []int32{1, 2} {
		s, err := Open(t.Context(), Options{DSN: testDSN(t), Schema: writer.schema, MaxConns: conns, ReadOnly: true})
		require.NoError(t, err)
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)

		var held sync.WaitGroup
		held.Add(int(conns))
		start := make(chan struct{})
		inside := make(chan error, conns)
		for range conns {
			go func() {
				inside <- s.ReadSnapshot(ctx, func(view context.Context) error {
					held.Done()
					<-start
					_, _, err := s.QueryRows(view, hashList(10))
					return err
				})
			}()
		}
		held.Wait()
		outside := make(chan error, 1)
		go func() { _, _, err := s.QueryRows(ctx, hashList(10)); outside <- err }()
		require.Eventually(t, func() bool { return len(s.gate) == 1 }, 5*time.Second, time.Millisecond)
		close(start)
		for range conns {
			require.NoError(t, <-inside, "max_conns %d", conns)
		}
		require.NoError(t, <-outside, "max_conns %d", conns)
		assert.Zero(t, s.pool.Stat().AcquiredConns())
		cancel()
		require.NoError(t, s.Close())
	}
}

// With many slow relational reads running and waiting, the seven execution
// writers publish a block and ordinary reads answer, on the pool of four. Two
// of the readers read inside a snapshot, on its connection. More slow snapshots
// than the pool has connections make other reads wait, as slow snapshots of
// any kind do, and are not covered.
func TestPool4NonStarvationUnderQueryEngine(t *testing.T) {
	s, _, p := publicationFixture(t, 0)
	lease, err := s.ReserveQueryReader(t.Context())
	require.NoError(t, err)
	defer lease.Close()
	// Nothing of the publication touches the address index, so its reads stay
	// slow for as long as the lock is held.
	slow := query.Spec{Root: "address_transactions", Select: []query.Ref{ref("address_transactions", "id")},
		OrderBy: []query.Order{{Column: ref("address_transactions", "id")}}, Limit: 10}
	unlock := lockTable(t, s, "address_transactions")

	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	const readers = 50
	stop := make(chan struct{})
	var wg sync.WaitGroup
	timedOut := make(chan struct{}, 1)
	for i := range readers {
		wg.Go(func() {
			for {
				select {
				case <-stop:
					return
				default:
				}
				// Two read inside a snapshot, as a GraphQL request does.
				read := func(ctx context.Context) error {
					limited, cancel := context.WithTimeout(ctx, 300*time.Millisecond)
					defer cancel()
					_, _, err := s.QueryRows(limited, slow)
					return err
				}
				var err error
				if i >= 2 {
					err = read(ctx)
				} else {
					err = s.ReadSnapshot(lease.Context(ctx), read)
				}
				switch {
				case errors.Is(err, port.ErrQueryTimeout):
					select {
					case timedOut <- struct{}{}:
					default:
					}
				case errors.Is(err, context.DeadlineExceeded):
				case ctx.Err() != nil: // the test gave up
					return
				default:
					assert.NoError(t, err)
					return
				}
			}
		})
	}
	waitingReads(t, s, 1)

	work, done := context.WithTimeout(ctx, 10*time.Second)
	defer done()
	b := publicationBlock(p)
	var writers sync.WaitGroup
	part := port.ExecutionPart{Ref: p.Ref, Parent: p.Parent, Digest: p.Digest}
	for _, w := range port.ExecutionWriters() {
		writers.Go(func() {
			part := part
			part.Writer = w
			assert.NoError(t, s.WriteExecutionPart(work, part, func(ctx context.Context) error {
				if w == port.ExecutionBlocks {
					return s.ApplyExecutionCore(ctx, w, b, nil)
				}
				return nil
			}))
		})
	}
	writers.Wait()
	published, err := s.CommitExecution(work, p, func(context.Context) error { return nil }, func(context.Context) error { return nil })
	require.NoError(t, err)
	require.True(t, published)
	for range 20 {
		_, err := s.GetBlock(lease.Context(work), p.Ref.Height)
		require.NoError(t, err)
	}
	select {
	case <-timedOut:
	case <-work.Done():
		t.Fatal("no slow read reached its statement timeout")
	}
	close(stop)
	wg.Wait()
	unlock()
	assert.Empty(t, s.gate)
}
