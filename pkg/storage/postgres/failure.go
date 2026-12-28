package postgres

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/0xmhha/indexer-go/pkg/core/port"
)

// failed marks an error of pgx or the server as a store failure
// (port.StoreError). The pool, the transactions and the reserved connection
// answer their errors through it. No rows, a finished transaction and an
// ended context are answers of their own and stay as they are.
func failed(err error) error {
	// Success returns before anything else: failed runs for every row, and
	// the target of errors.As below is allocated where it is declared.
	if err == nil {
		return nil
	}
	switch {
	case errors.Is(err, pgx.ErrNoRows), errors.Is(err, pgx.ErrTxClosed),
		err == context.Canceled, err == context.DeadlineExceeded:
		return err
	}
	var marked *port.StoreError
	if errors.As(err, &marked) {
		return err
	}
	return &port.StoreError{Cause: err}
}

// markedPool is the pool with its errors marked. It holds one pointer, so
// that using it as a querier allocates nothing. A connection from Acquire
// is pgx's own: mark what it answers.
type markedPool struct{ *pgxpool.Pool }

func (p markedPool) Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error) {
	tag, err := p.Pool.Exec(ctx, sql, args...)
	return tag, failed(err)
}

func (p markedPool) Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error) {
	rows, err := p.Pool.Query(ctx, sql, args...)
	return markRows(rows, err)
}

func (p markedPool) QueryRow(ctx context.Context, sql string, args ...any) pgx.Row {
	return markedRow{p.Pool.QueryRow(ctx, sql, args...)}
}

func (p markedPool) SendBatch(ctx context.Context, b *pgx.Batch) pgx.BatchResults {
	return markedBatch{p.Pool.SendBatch(ctx, b)}
}

func (p markedPool) Begin(ctx context.Context) (pgx.Tx, error) {
	return markTx(p.Pool.Begin(ctx))
}

func (p markedPool) BeginTx(ctx context.Context, o pgx.TxOptions) (pgx.Tx, error) {
	return markTx(p.Pool.BeginTx(ctx, o))
}

func (p markedPool) Acquire(ctx context.Context) (*pgxpool.Conn, error) {
	conn, err := p.Pool.Acquire(ctx)
	return conn, failed(err)
}

// markTx wraps the transaction a Begin returned.
func markTx(tx pgx.Tx, err error) (pgx.Tx, error) {
	if err != nil {
		return nil, failed(err)
	}
	return markedTx{tx}, nil
}

type markedTx struct{ pgx.Tx }

func (t markedTx) Begin(ctx context.Context) (pgx.Tx, error) { return markTx(t.Tx.Begin(ctx)) }
func (t markedTx) Commit(ctx context.Context) error          { return failed(t.Tx.Commit(ctx)) }
func (t markedTx) Rollback(ctx context.Context) error        { return failed(t.Tx.Rollback(ctx)) }

func (t markedTx) Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error) {
	tag, err := t.Tx.Exec(ctx, sql, args...)
	return tag, failed(err)
}

func (t markedTx) Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error) {
	rows, err := t.Tx.Query(ctx, sql, args...)
	return markRows(rows, err)
}

func (t markedTx) QueryRow(ctx context.Context, sql string, args ...any) pgx.Row {
	return markedRow{t.Tx.QueryRow(ctx, sql, args...)}
}

func (t markedTx) SendBatch(ctx context.Context, b *pgx.Batch) pgx.BatchResults {
	return markedBatch{t.Tx.SendBatch(ctx, b)}
}

func (t markedTx) CopyFrom(ctx context.Context, table pgx.Identifier, columns []string, src pgx.CopyFromSource) (int64, error) {
	n, err := t.Tx.CopyFrom(ctx, table, columns, src)
	return n, failed(err)
}

func (t markedTx) Prepare(ctx context.Context, name, sql string) (*pgconn.StatementDescription, error) {
	d, err := t.Tx.Prepare(ctx, name, sql)
	return d, failed(err)
}

// markRows wraps the result of a Query.
func markRows(rows pgx.Rows, err error) (pgx.Rows, error) {
	if err != nil {
		return nil, failed(err)
	}
	return markedRows{rows}, nil
}

type markedRows struct{ pgx.Rows }

func (r markedRows) Err() error             { return failed(r.Rows.Err()) }
func (r markedRows) Scan(dest ...any) error { return failed(r.Rows.Scan(dest...)) }

func (r markedRows) Values() ([]any, error) {
	values, err := r.Rows.Values()
	return values, failed(err)
}

type markedRow struct{ row pgx.Row }

func (r markedRow) Scan(dest ...any) error { return failed(r.row.Scan(dest...)) }

type markedBatch struct{ pgx.BatchResults }

func (b markedBatch) Exec() (pgconn.CommandTag, error) {
	tag, err := b.BatchResults.Exec()
	return tag, failed(err)
}

func (b markedBatch) Query() (pgx.Rows, error) { return markRows(b.BatchResults.Query()) }
func (b markedBatch) QueryRow() pgx.Row        { return markedRow{b.BatchResults.QueryRow()} }
func (b markedBatch) Close() error             { return failed(b.BatchResults.Close()) }

// Tx is the transaction a batch began, nil when it began none.
func (b markedBatch) Tx() pgx.Tx {
	tx := b.BatchResults.Tx()
	if tx == nil {
		return nil
	}
	return markedTx{tx}
}
