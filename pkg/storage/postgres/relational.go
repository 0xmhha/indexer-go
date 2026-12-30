package postgres

import (
	"context"
	"errors"
	"fmt"
	"math/big"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/0xmhha/indexer-go/pkg/core/port"
	"github.com/0xmhha/indexer-go/pkg/query"
)

const (
	// relationalStatementTimeout is the longest a relational read's statement
	// runs.
	relationalStatementTimeout = 2 * time.Second
	// relationalDeadlineMargin is left of the caller's deadline after the
	// statement, so that the server ends the statement before the caller's
	// context does, which would cost the connection.
	relationalDeadlineMargin = 50 * time.Millisecond
	// relationalMinTimeout is the shortest limit worth sending a statement for.
	relationalMinTimeout = 10 * time.Millisecond
	// relationalMaxSlots is the most connections relational reads take at once
	// in a process that does not index.
	relationalMaxSlots = 4
	// relationalBriefWait is how long a brief read waits for a slot and a
	// connection together (briefRelational).
	relationalBriefWait = 100 * time.Millisecond
	// relationalCleanupTimeout bounds the statements that give a transaction
	// back after the caller's context may have ended.
	relationalCleanupTimeout = 5 * time.Second
	// sqlStateQueryCanceled is what the server answers a statement it ended.
	sqlStateQueryCanceled = "57014"
)

// RelationalRepo reads structured queries (port.RelationalReader).
type RelationalRepo struct {
	*Pool4Coordinator
	catalog *query.Catalog
	gate    relationalGate
}

var _ port.RelationalReader = (*Store)(nil)

// relationalSlots is how many connections relational reads take at once: one in
// a process that writes the database, whose connections belong to indexing, and half of
// the pool, up to relationalMaxSlots, in a read-only one (node.role api).
func (s *Pool4Coordinator) relationalSlots() int {
	if !s.readOnly || s.pool.Pool == nil {
		return 1
	}
	return max(1, min(int(s.pool.Config().MaxConns)/2, relationalMaxSlots))
}

// relationalConn takes a connection of the pool, never the API's reserved one,
// which is for short reads.
func (s *Pool4Coordinator) relationalConn(ctx context.Context) (*pgxpool.Conn, error) {
	return s.pool.Acquire(ctx)
}

// QueryRows implements port.RelationalReader.
//
// Inside a snapshot (ReadSnapshot in execution mode) it runs in the snapshot's
// transaction under a savepoint; otherwise in a read-only transaction of its
// own. A block transaction is refused: its writes are queued until they are
// read, and a slow list would hold the writer up.
func (s *RelationalRepo) QueryRows(ctx context.Context, spec query.Spec) ([]port.RelationalRow, string, error) {
	return s.queryRows(ctx, spec, false)
}

// errRelationalBusy is the answer of a brief read that found no slot or no
// connection in time.
var errRelationalBusy = errors.New("the relational reads are busy")

// briefRelational is the relational reads of a caller that has another way to
// read and needs time for it. QueryRows waits at most relationalBriefWait for
// a slot and a connection, then fails with errRelationalBusy, and its
// statement runs for at most half of the time ctx has left.
type briefRelational struct{ repo *RelationalRepo }

// QueryRows implements port.RelationalReader.
func (b briefRelational) QueryRows(ctx context.Context, spec query.Spec) ([]port.RelationalRow, string, error) {
	return b.repo.queryRows(ctx, spec, true)
}

// queryRows is QueryRows, or that of briefRelational when brief.
func (s *RelationalRepo) queryRows(ctx context.Context, spec query.Spec, brief bool) ([]port.RelationalRow, string, error) {
	q, err := s.catalog.Compile(spec)
	if errors.Is(err, query.ErrInvalidCursor) {
		return nil, "", fmt.Errorf("%w: %w", port.ErrInvalidCursor, err)
	}
	if err != nil {
		return nil, "", err
	}
	if s.boundTx(ctx) != nil {
		return nil, "", fmt.Errorf("postgres: relational read in a block transaction: %w", port.ErrInvalidData)
	}
	var rows []port.RelationalRow
	var next string
	if view, ok := ctx.Value(executionReadKey{}).(*executionReadView); ok && view.owner == s.Pool4Coordinator {
		rows, next, err = s.readInSnapshot(ctx, view, q, brief)
	} else {
		rows, next, err = s.readAlone(ctx, q, brief)
	}
	if err != nil {
		// Whatever failed, a caller that is gone reads its context's error.
		if ended := ctx.Err(); ended != nil {
			err = ended
		}
		return nil, "", fmt.Errorf("postgres: relational read: %w", err)
	}
	return rows, next, nil
}

// take takes a slot and then a connection. A brief read, which has another
// way to read, gives up with errRelationalBusy.
func (s *RelationalRepo) take(ctx context.Context, brief bool) (conn *pgxpool.Conn, release func(), err error) {
	wait := ctx
	if brief {
		var cancel context.CancelFunc
		wait, cancel = context.WithTimeout(ctx, relationalBriefWait)
		defer cancel()
		defer func() {
			if err != nil && wait.Err() != nil && ctx.Err() == nil {
				err = errRelationalBusy
			}
		}()
	}
	leave, err := s.gate.enter(wait)
	if err != nil {
		return nil, nil, err
	}
	if conn, err = s.relationalConn(wait); err != nil {
		leave()
		return nil, nil, err
	}
	return conn, func() { conn.Release(); leave() }, nil
}

// readAlone reads in a transaction of its own.
func (s *RelationalRepo) readAlone(ctx context.Context, q query.Query, brief bool) ([]port.RelationalRow, string, error) {
	conn, release, err := s.take(ctx, brief)
	if err != nil {
		return nil, "", err
	}
	defer release()

	if _, err := statementLimit(ctx, brief); err != nil {
		return nil, "", err // before a statement is sent
	}
	execution := s.executionMode.Load()
	options := pgx.TxOptions{AccessMode: pgx.ReadOnly}
	if execution {
		options.IsoLevel = pgx.RepeatableRead
	}
	tx, err := markTx(conn.BeginTx(ctx, options))
	if err != nil {
		return nil, "", err
	}
	defer func() {
		cleanup, cancel := context.WithTimeout(context.Background(), relationalCleanupTimeout)
		defer cancel()
		_ = tx.Rollback(cleanup)
	}()
	if execution {
		if err := admitExecutionRead(ctx, tx); err != nil {
			return nil, "", err
		}
	}
	return readRelational(ctx, transactionQuery{tx}, q, brief)
}

// readInSnapshot reads in the snapshot's transaction, whose connection it uses,
// so it takes no slot. A savepoint keeps a failed or timed out statement from ending
// the transaction, so that other reads of the snapshot go on, and the
// statement timeout the transaction had is given back. It does not help when
// ctx ends while a statement runs: as for every read of a snapshot, pgx then
// closes the connection, and the snapshot with it.
func (s *RelationalRepo) readInSnapshot(ctx context.Context, view *executionReadView, q query.Query, brief bool) (rows []port.RelationalRow, next string, err error) {
	release, err := view.admit(ctx)
	if err != nil {
		return nil, "", err
	}
	defer release()

	if _, err := statementLimit(ctx, brief); err != nil {
		return nil, "", err // before a statement is sent
	}
	run := transactionQuery{view.tx}
	var previous string
	if err := run.QueryRow(ctx, "SELECT current_setting('statement_timeout')").Scan(&previous); err != nil {
		return nil, "", err
	}
	if _, err := run.Exec(ctx, "SAVEPOINT relational_read"); err != nil {
		return nil, "", err
	}
	defer func() {
		cleanup, cancel := context.WithTimeout(context.Background(), relationalCleanupTimeout)
		defer cancel()
		if err != nil {
			// Also gives the previous timeout back. A failure here leaves the
			// transaction aborted, which its next read reports.
			_, _ = run.Exec(cleanup, "ROLLBACK TO SAVEPOINT relational_read")
		} else if _, err = run.Exec(cleanup, "SELECT set_config('statement_timeout', $1, true)", previous); err != nil {
			_, _ = run.Exec(cleanup, "ROLLBACK TO SAVEPOINT relational_read")
			rows, next = nil, ""
		}
		_, _ = run.Exec(cleanup, "RELEASE SAVEPOINT relational_read")
	}()
	return readRelational(ctx, run, q, brief)
}

// statementLimit is the time a statement started now may run: the smaller of
// relationalStatementTimeout and what is left of the caller's deadline less a
// margin, or half of that for a brief read. It returns the context's error
// when nothing useful is left.
func statementLimit(ctx context.Context, brief bool) (time.Duration, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	limit := relationalStatementTimeout
	if deadline, ok := ctx.Deadline(); ok {
		left := time.Until(deadline) - relationalDeadlineMargin
		if brief {
			left /= 2
		}
		limit = min(limit, left)
	}
	if limit < relationalMinTimeout {
		return 0, context.DeadlineExceeded
	}
	return limit.Truncate(time.Millisecond), nil
}

// limitStatement sets the statement timeout of the transaction to the limit
// of a statement started now and returns it. A shorter timeout that is
// already set, such as the operator's, stays; 0 means none is set.
func limitStatement(ctx context.Context, run transactionQuery, brief bool) (time.Duration, error) {
	limit, err := statementLimit(ctx, brief)
	if err != nil {
		return 0, err
	}
	var set int64
	// pg_settings has the value in milliseconds; set_config answers it with a unit.
	err = run.QueryRow(ctx, `SELECT l.ms FROM (
			SELECT LEAST($1::bigint, NULLIF(setting::bigint, 0)) AS ms FROM pg_settings WHERE name = 'statement_timeout') l,
		LATERAL set_config('statement_timeout', l.ms::text, true)`, limit.Milliseconds()).Scan(&set)
	return time.Duration(set) * time.Millisecond, err
}

// readRelational runs the compiled query under its time limit. A statement the server ended after
// its limit is port.ErrQueryTimeout and carries no driver error: the storage
// did not fail.
func readRelational(ctx context.Context, run transactionQuery, q query.Query, brief bool) ([]port.RelationalRow, string, error) {
	limit, err := limitStatement(ctx, run, brief)
	if err != nil {
		return nil, "", err
	}
	start := time.Now()
	rows, next, err := scanRelational(ctx, run, q)
	var server *pgconn.PgError
	// The same state answers a statement someone cancelled; only one that ran
	// for its whole limit timed out.
	if errors.As(err, &server) && server.Code == sqlStateQueryCanceled && time.Since(start) >= limit {
		return nil, "", port.ErrQueryTimeout
	}
	return rows, next, err
}

// scanRelational reads at most q.Limit rows and, when the query found one
// more, the cursor after the last of them.
func scanRelational(ctx context.Context, run transactionQuery, q query.Query) ([]port.RelationalRow, string, error) {
	outputs := append(append([]query.Output{}, q.Columns...), q.Keys...)
	targets := make([]any, len(outputs))
	for i, o := range outputs {
		switch o.Kind {
		case query.KindBigint, query.KindInteger:
			targets[i] = new(pgtype.Int8)
		case query.KindBytes:
			targets[i] = new([]byte)
		case query.KindNumeric: // selected as its decimal text
			targets[i] = new(pgtype.Text)
		case query.KindBool:
			targets[i] = new(pgtype.Bool)
		case query.KindText, query.KindJSON:
			targets[i] = new(textTarget)
		default:
			return nil, "", fmt.Errorf("column %q.%q has no kind: %w", o.Ref.Table, o.Ref.Column, port.ErrInvalidData)
		}
	}
	found, err := run.Query(ctx, q.SQL, q.Args...)
	if err != nil {
		return nil, "", err
	}
	defer found.Close()

	var rows []port.RelationalRow
	var last []port.RelationalValue // the key values of the last row kept
	more := false
	for found.Next() {
		if len(rows) == q.Limit {
			more = true
			continue
		}
		if err := found.Scan(targets...); err != nil {
			return nil, "", err
		}
		values := make([]port.RelationalValue, len(targets))
		for i, target := range targets {
			if values[i], err = relationalValue(target); err != nil {
				return nil, "", err
			}
		}
		rows = append(rows, values[:len(q.Columns):len(q.Columns)])
		last = values[len(q.Columns):]
	}
	if err := found.Err(); err != nil {
		return nil, "", err
	}
	if !more {
		return rows, "", nil
	}
	keys := make([]query.Value, len(last))
	for i, v := range last {
		keys[i] = cursorKey(q.Keys[i].Kind, v)
	}
	next, err := q.Cursor(keys)
	if err != nil {
		return nil, "", err
	}
	return rows, next, nil
}

// textTarget keeps a text column apart from a numeric one, which is also
// scanned as text.
type textTarget struct{ pgtype.Text }

// relationalValue converts a scanned target. The bytes are the row's own.
func relationalValue(target any) (port.RelationalValue, error) {
	switch v := target.(type) {
	case *pgtype.Int8:
		return port.RelationalValue{Null: !v.Valid, Int: v.Int64}, nil
	case *[]byte:
		return port.RelationalValue{Null: *v == nil, Bytes: *v}, nil
	case *pgtype.Text:
		if !v.Valid {
			return port.RelationalValue{Null: true}, nil
		}
		n, ok := new(big.Int).SetString(v.String, 10)
		if !ok {
			return port.RelationalValue{}, &port.StoreError{Cause: fmt.Errorf("stored number %q is no integer", v.String)}
		}
		return port.RelationalValue{Numeric: n}, nil
	case *pgtype.Bool:
		return port.RelationalValue{Null: !v.Valid, Bool: v.Bool}, nil
	case *textTarget:
		return port.RelationalValue{Null: !v.Valid, Text: v.String}, nil
	}
	return port.RelationalValue{}, port.ErrInvalidData
}

// cursorKey is the cursor value of a key column, which is never null.
func cursorKey(kind query.Kind, v port.RelationalValue) query.Value {
	switch kind {
	case query.KindBytes:
		return query.Bytes(v.Bytes)
	case query.KindNumeric:
		return query.Numeric(v.Numeric)
	case query.KindBool:
		return query.Bool(v.Bool)
	}
	return query.Int(v.Int)
}
