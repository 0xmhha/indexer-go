package postgres

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/pkg/core/model"
	"github.com/0xmhha/indexer-go/pkg/core/port"
)

// Rows stored before migration 26 have NULL filter columns. The meta entry
// the migration left (metaFilterPending) names the highest height that may
// hold one; filling visits the heights up to it, a range a transaction, and
// records in metaFilterFilled how far it got.
//
// Undo: transactions and receipts are undone by height (migration 0012), so
// they have no undo trigger, and their guard only acts while indexer.undo is
// on. The step's transaction has it off and leaves undo_height alone: the
// update records nothing, and a later rollback deletes the rows as before.
// Only an update or delete record left in undo_log by a build before
// migration 0012 could restore a row without the columns; filling waits
// until no such record remains.

const (
	// metaFilterPending is written by migration 26: a uint64 height.
	metaFilterPending = "filter_columns_pending"
	// metaFilterFilled is the progress: the highest height visited and the
	// number of rows that could not be decoded, a uint64 each.
	metaFilterFilled = "filter_columns_filled"
	// filterFillHeights bounds the heights one step visits.
	filterFillHeights = 10_000
	// filterFillLockTimeout bounds the wait for a row another session has
	// locked: the step holds the single writer, so ingest waits with it.
	filterFillLockTimeout = time.Second
)

var _ port.ColumnFiller = (*Store)(nil)

// filterProgress is what the meta entries of the filling hold.
type filterProgress struct {
	end     uint64 // highest height that may hold NULL columns
	next    uint64 // lowest height not visited yet
	damaged uint64
}

// FillFilterColumns implements port.ColumnFiller: it fills the rows of the
// next heights from their encoded models, one transaction, about maxRows of
// each table (a whole block at least). A database in execution mode is not
// filled, since its rows are written by another path. A row that cannot be
// decoded is logged, counted and left NULL, and the database then stays
// incomplete; removing metaFilterFilled makes the next start try again.
func (s *TxReceiptLogRepo) FillFilterColumns(ctx context.Context, maxRows int) (port.ColumnFillStep, error) {
	var none port.ColumnFillStep
	if s.readOnly || s.executionMode.Load() {
		return none, nil
	}
	p, pending, err := s.filterProgress(ctx)
	if err != nil || !pending {
		return none, err
	}
	if p.next > p.end {
		// Only damaged rows are left: reported without writing.
		return port.ColumnFillStep{State: port.ColumnFillIncomplete, Height: p.end, End: p.end, Damaged: p.damaged}, nil
	}
	if p.next == 0 {
		// No such record is written any more, so once is enough: undo_log
		// has no index for this and may be large.
		restorable, err := s.exists(ctx, `SELECT EXISTS (SELECT 1 FROM undo_log
			WHERE op <> 'I' AND tbl IN ('transactions', 'receipts'))`)
		if err != nil {
			return none, fmt.Errorf("postgres: fill filter columns: %w", err)
		}
		if restorable {
			return port.ColumnFillStep{State: port.ColumnFillWaiting, End: p.end}, nil
		}
	}
	var step port.ColumnFillStep
	err = s.inTx(ctx, func(q querier) error {
		step, err = s.fillFilterRange(ctx, q, p, maxRows)
		return err
	})
	if err != nil {
		return none, fmt.Errorf("postgres: fill filter columns from %d: %w", p.next, err)
	}
	return step, nil
}

// filterProgress reads the meta entries; pending is false when every row
// holds the columns.
func (s *TxReceiptLogRepo) filterProgress(ctx context.Context) (p filterProgress, pending bool, err error) {
	var end, filled []byte
	err = s.q(ctx).QueryRow(ctx, `SELECT m.value, f.value FROM meta m LEFT JOIN meta f ON f.name = $2 WHERE m.name = $1`,
		metaFilterPending, metaFilterFilled).Scan(&end, &filled)
	if errors.Is(err, pgx.ErrNoRows) {
		return p, false, nil
	}
	if err != nil {
		return p, false, fmt.Errorf("postgres: read filter column progress: %w", err)
	}
	if len(end) != 8 || (filled != nil && len(filled) != 16) {
		return p, false, fmt.Errorf("postgres: filter column progress has %d and %d bytes, want 8 and 16", len(end), len(filled))
	}
	p.end = binary.BigEndian.Uint64(end)
	if filled != nil {
		p.next = binary.BigEndian.Uint64(filled[:8]) + 1
		p.damaged = binary.BigEndian.Uint64(filled[8:])
	}
	return p, true, nil
}

// fillFilterRange fills the next range of p in q's transaction and records the progress,
// or removes the entries when it reaches the end with no damaged row.
func (s *TxReceiptLogRepo) fillFilterRange(ctx context.Context, q querier, p filterProgress, maxRows int) (port.ColumnFillStep, error) {
	var none port.ColumnFillStep
	// An update must record no undo, whatever the session holds.
	if _, err := q.Exec(ctx, "SET LOCAL indexer.undo = 'off'"); err != nil {
		return none, err
	}
	if _, err := q.Exec(ctx, "SELECT set_config('lock_timeout', $1, true)",
		strconv.FormatInt(filterFillLockTimeout.Milliseconds(), 10)); err != nil {
		return none, err
	}
	upTo, rows := p.end, 0
	// Start at the next height that has a row, so empty heights cost nothing.
	var lowest *int64
	if err := q.QueryRow(ctx, `SELECT LEAST(
		(SELECT min(block_number) FROM transactions WHERE block_number >= $1),
		(SELECT min(block_number) FROM receipts WHERE block_number >= $1))`, i64(p.next)).Scan(&lowest); err != nil {
		return none, err
	}
	if lowest != nil && *lowest <= i64(p.end) {
		from := *lowest
		last := min(i64(p.end), from+filterFillHeights-1)
		for _, bound := range []string{
			"SELECT block_number FROM transactions WHERE block_number BETWEEN $1 AND $2 ORDER BY block_number OFFSET $3 LIMIT 1",
			"SELECT block_number FROM receipts WHERE block_number BETWEEN $1 AND $2 ORDER BY block_number OFFSET $3 LIMIT 1",
		} {
			var over int64
			switch err := q.QueryRow(ctx, bound, from, last, maxRows).Scan(&over); {
			case err == nil:
				// The range ends before the block that passes the bound.
				last = max(from, over-1)
			case !errors.Is(err, pgx.ErrNoRows):
				return none, err
			}
		}
		transactions, damagedTransactions, err := s.fillTransactionColumns(ctx, q, from, last)
		if err != nil {
			return none, err
		}
		receipts, damagedReceipts, err := s.fillReceiptColumns(ctx, q, from, last)
		if err != nil {
			return none, err
		}
		upTo, rows = uint64(last), transactions+receipts
		p.damaged += damagedTransactions + damagedReceipts
	}

	step := port.ColumnFillStep{State: port.ColumnFillMore, Rows: rows, Height: upTo, End: p.end, Damaged: p.damaged}
	if upTo >= p.end {
		if p.damaged == 0 {
			step.State = port.ColumnFillDone
			_, err := q.Exec(ctx, "DELETE FROM meta WHERE name IN ($1, $2)", metaFilterPending, metaFilterFilled)
			return step, err
		}
		step.State = port.ColumnFillIncomplete
	}
	var v [16]byte
	binary.BigEndian.PutUint64(v[:8], upTo)
	binary.BigEndian.PutUint64(v[8:], p.damaged)
	_, err := q.Exec(ctx, `INSERT INTO meta (name, value) VALUES ($1, $2)
		ON CONFLICT (name) DO UPDATE SET value = EXCLUDED.value`, metaFilterFilled, v[:])
	return step, err
}

// storedRow is a row whose filter columns are NULL.
type storedRow struct {
	Hash   []byte
	Height int64
	Data   []byte
}

// unfilledRows reads the rows query selects between two heights.
func unfilledRows(ctx context.Context, q querier, query string, from, to int64) ([]storedRow, error) {
	rows, err := q.Query(ctx, query, from, to)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[storedRow])
}

// damagedRows counts the rows of one step that cannot be decoded and keeps
// the first, so that a step logs one line however many there are.
type damagedRows struct {
	count uint64
	first storedRow
	err   error
}

func (d *damagedRows) add(r storedRow, err error) {
	if d.count == 0 {
		d.first, d.err = r, err
	}
	d.count++
}

// warnDamaged reports the rows of a table left without their filter columns.
func (s *TxReceiptLogRepo) warnDamaged(table string, d damagedRows) {
	if d.count == 0 {
		return
	}
	s.logger.Warn("Stored rows cannot be decoded; their filter columns stay empty",
		zap.String("table", table), zap.Uint64("damaged_rows", d.count), zap.Int64("first_height", d.first.Height),
		zap.String("first_hash", fmt.Sprintf("0x%x", d.first.Hash)), zap.Error(d.err))
}

func (s *TxReceiptLogRepo) fillTransactionColumns(ctx context.Context, q querier, from, to int64) (filled int, _ uint64, err error) {
	rows, err := unfilledRows(ctx, q, `SELECT hash, block_number, data FROM transactions
		WHERE block_number BETWEEN $1 AND $2 AND tx_type IS NULL`, from, to)
	if err != nil {
		return 0, 0, err
	}
	var damaged damagedRows
	var hashes, selectors [][]byte
	var kinds []int32
	var values []pgtype.Numeric
	for _, r := range rows {
		t, err := model.DecodeTransaction(r.Data)
		if err != nil {
			damaged.add(r, err)
			continue
		}
		kind, value, selector := transactionFilterColumns(t)
		hashes, kinds = append(hashes, r.Hash), append(kinds, kind)
		values, selectors = append(values, value), append(selectors, selector)
	}
	s.warnDamaged("transactions", damaged)
	if len(hashes) == 0 {
		return 0, damaged.count, nil
	}
	_, err = q.Exec(ctx, `UPDATE transactions AS t SET tx_type = x.k, value = x.v, method_selector = x.s
		FROM unnest($1::bytea[], $2::integer[], $3::numeric[], $4::bytea[]) AS x(h, k, v, s)
		WHERE t.hash = x.h`, hashes, kinds, values, selectors)
	return len(hashes), damaged.count, err
}

func (s *TxReceiptLogRepo) fillReceiptColumns(ctx context.Context, q querier, from, to int64) (filled int, _ uint64, err error) {
	rows, err := unfilledRows(ctx, q, `SELECT tx_hash, block_number, data FROM receipts
		WHERE block_number BETWEEN $1 AND $2 AND gas_used IS NULL`, from, to)
	if err != nil {
		return 0, 0, err
	}
	var damaged damagedRows
	var hashes [][]byte
	var gas []pgtype.Numeric
	for _, r := range rows {
		receipt, err := model.DecodeReceipt(r.Data)
		if err != nil {
			damaged.add(r, err)
			continue
		}
		hashes, gas = append(hashes, r.Hash), append(gas, receiptGasUsed(receipt))
	}
	s.warnDamaged("receipts", damaged)
	if len(hashes) == 0 {
		return 0, damaged.count, nil
	}
	_, err = q.Exec(ctx, `UPDATE receipts AS r SET gas_used = x.g
		FROM unnest($1::bytea[], $2::numeric[]) AS x(h, g)
		WHERE r.tx_hash = x.h`, hashes, gas)
	return len(hashes), damaged.count, err
}

// FilterColumnsComplete reports whether every row holds the filter columns,
// so that a query may filter on them; until then it must decode the rows.
// Ask before opening the snapshot the query reads: an older one may still see
// empty columns.
// Once true it is remembered: writers fill every new row. Only running the
// documented down SQL and upgrading again changes it, with the processes
// stopped.
func (s *TxReceiptLogRepo) FilterColumnsComplete(ctx context.Context) (bool, error) {
	if s.filterComplete.Load() {
		return true, nil
	}
	pending, err := s.exists(ctx, "SELECT EXISTS (SELECT 1 FROM meta WHERE name = $1)", metaFilterPending)
	if err != nil {
		return false, fmt.Errorf("postgres: read filter column state: %w", err)
	}
	if !pending {
		s.filterComplete.Store(true)
	}
	return !pending, nil
}
