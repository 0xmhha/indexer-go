package postgres

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"
)

// countingTracer counts database round trips: one per Exec, Query or
// QueryRow, and one per SendBatch. Statements counts every SQL statement,
// including those inside a batch. Transaction control (begin, commit,
// rollback) is not counted, so a measurement covers only the work a method
// asks for.
type countingTracer struct {
	roundTrips atomic.Int64
	statements atomic.Int64
	rows       atomic.Int64 // rows the queries outside a batch returned
}

// queryCount is a snapshot of a countingTracer.
type queryCount struct{ RoundTrips, Statements int64 }

func (c *countingTracer) snapshot() queryCount {
	return queryCount{RoundTrips: c.roundTrips.Load(), Statements: c.statements.Load()}
}

// since returns what was counted after before was taken.
func (c *countingTracer) since(before queryCount) queryCount {
	now := c.snapshot()
	return queryCount{RoundTrips: now.RoundTrips - before.RoundTrips, Statements: now.Statements - before.Statements}
}

func isTransactionControl(sql string) bool {
	switch strings.ToLower(strings.TrimSpace(sql)) {
	case "begin", "commit", "rollback":
		return true
	}
	return false
}

// TraceQueryStart implements pgx.QueryTracer.
func (c *countingTracer) TraceQueryStart(ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryStartData) context.Context {
	if !isTransactionControl(data.SQL) {
		c.roundTrips.Add(1)
		c.statements.Add(1)
	}
	return ctx
}

// TraceQueryEnd implements pgx.QueryTracer.
func (c *countingTracer) TraceQueryEnd(_ context.Context, _ *pgx.Conn, data pgx.TraceQueryEndData) {
	c.rows.Add(data.CommandTag.RowsAffected())
}

// TraceBatchStart implements pgx.BatchTracer.
func (c *countingTracer) TraceBatchStart(ctx context.Context, _ *pgx.Conn, _ pgx.TraceBatchStartData) context.Context {
	c.roundTrips.Add(1)
	return ctx
}

// TraceBatchQuery implements pgx.BatchTracer.
func (c *countingTracer) TraceBatchQuery(context.Context, *pgx.Conn, pgx.TraceBatchQueryData) {
	c.statements.Add(1)
}

// TraceBatchEnd implements pgx.BatchTracer.
func (c *countingTracer) TraceBatchEnd(context.Context, *pgx.Conn, pgx.TraceBatchEndData) {}

var (
	_ pgx.QueryTracer = (*countingTracer)(nil)
	_ pgx.BatchTracer = (*countingTracer)(nil)
)

// openCountingStore returns a second store on the schema of seed, whose
// connections count their round trips. Production code is untouched: the
// tracer replaces the pool's observer in a copy of its configuration. The
// schema is already migrated by seed, which also holds the data to read.
func openCountingStore(t *testing.T, seed *Store) (*Store, *countingTracer) {
	t.Helper()
	opts := Options{DSN: testDSN(t), Schema: seed.schema, MaxConns: 4}
	cfg, schema, err := poolConfig(opts)
	require.NoError(t, err)
	tracer := &countingTracer{}
	cfg.ConnConfig.Tracer = tracer
	pool, err := pgxpool.NewWithConfig(context.Background(), cfg)
	require.NoError(t, err)
	s := newStore(pool, schema, opts)
	t.Cleanup(func() { _ = s.Close() })
	require.NoError(t, s.loadExecutionMode(context.Background()))
	return s, tracer
}

// TestCountingTracerCountsRoundTrips pins what the counter measures: a
// batch is one round trip however many statements it carries.
func TestCountingTracerCountsRoundTrips(t *testing.T) {
	seed := newTestStore(t)
	s, tracer := openCountingStore(t, seed)
	ctx := context.Background()

	before := tracer.snapshot()
	_, err := s.pool.Exec(ctx, "SELECT 1")
	require.NoError(t, err)
	require.Equal(t, queryCount{RoundTrips: 1, Statements: 1}, tracer.since(before))

	before = tracer.snapshot()
	batch := &pgx.Batch{}
	for i := 0; i < 3; i++ {
		batch.Queue("SELECT 1")
	}
	res := s.pool.SendBatch(ctx, batch)
	for i := 0; i < 3; i++ {
		_, err := res.Exec()
		require.NoError(t, err)
	}
	require.NoError(t, res.Close())
	require.Equal(t, queryCount{RoundTrips: 1, Statements: 3}, tracer.since(before))

	before = tracer.snapshot()
	require.NoError(t, pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, "SELECT 1")
		return err
	}))
	require.Equal(t, queryCount{RoundTrips: 1, Statements: 1}, tracer.since(before), "begin and commit are not counted")
}
