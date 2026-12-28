package postgres

import (
	"context"
	"errors"
	"math"
	"time"

	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/pkg/core/port"
	"github.com/0xmhha/indexer-go/pkg/query"
)

// transactionHeightPages bounds the queries of one HeightsWithTransactionType:
// a type that many blocks hold costs at most this many, and the heights after
// the last of them are read block by block.
const transactionHeightPages = 5

var _ port.TransactionHeightReader = (*Store)(nil)

// HeightsWithTransactionType implements port.TransactionHeightReader. Nothing
// is known while the filter columns are not filled, when the first page fails
// or finds no slot, when the caller's context has ended, and for a type the
// column cannot hold.
//
// After the first page, typeHeights stops before starting another page once
// the time spent reaches its budget, and if a later page fails while ctx is
// still alive it returns the heights of the finished pages with ok true. A
// busy slot is not logged; any other failure is logged once.
func (s *TxReceiptLogRepo) HeightsWithTransactionType(ctx context.Context, txType int, from, to uint64) ([]uint64, uint64, bool) {
	if txType < math.MinInt32 || txType > math.MaxInt32 || from > to || from > math.MaxInt64 {
		return nil, 0, false
	}
	filled, err := s.FilterColumnsComplete(ctx)
	if err == nil && !filled {
		return nil, 0, false
	}
	var heights []uint64
	var through uint64
	var partial bool
	if err == nil {
		heights, through, partial, err = s.typeHeights(ctx, txType, from, to)
	}
	if err != nil {
		// A caller that is gone and a busy slot are no failures.
		if ctx.Err() == nil && !errors.Is(err, errRelationalBusy) {
			s.logger.Warn("reading a block range without the transaction type filter", zap.Error(err))
		}
		if !partial || ctx.Err() != nil {
			return nil, 0, false
		}
	}
	if ctx.Err() != nil {
		return nil, 0, false
	}
	return heights, through, true
}

// transactionHeightBudget is the time typeHeights may spend before stopping
// between pages: the smaller of relationalStatementTimeout and a quarter of
// what ctx had left when the loop began (relationalStatementTimeout when ctx
// has no deadline).
func transactionHeightBudget(ctx context.Context, start time.Time) time.Duration {
	budget := relationalStatementTimeout
	if deadline, ok := ctx.Deadline(); ok {
		budget = min(budget, deadline.Sub(start)/4)
	}
	return budget
}

// typeHeights queries the heights of the type from from on. Each query starts
// after the last height found, so the other transactions of that block are not
// read.
//
// A page after the first starts only while the elapsed time is below the
// budget. Do not derive a context with an earlier deadline for this: in an
// execution snapshot a context that ends while a statement runs closes the
// snapshot's connection, and the rest of the request with it.
func (s *TxReceiptLogRepo) typeHeights(ctx context.Context, txType int, from, to uint64) (heights []uint64, through uint64, partial bool, err error) {
	column := func(name string) query.Ref { return query.Ref{Table: tableTxs, Column: name} }
	where := func(name string, op query.Operator, v query.Value) query.Filter {
		return query.Filter{Column: column(name), Op: op, Values: []query.Value{v}}
	}
	started := time.Now()
	budget := transactionHeightBudget(ctx, started)
	// No stored height is above what a bigint holds.
	upper := min(to, math.MaxInt64)
	next := from
	for page := range transactionHeightPages {
		if page > 0 && time.Since(started) >= budget {
			return heights, through, true, nil
		}
		rows, more, err := s.relational.QueryRows(ctx, query.Spec{
			Root:   tableTxs,
			Select: []query.Ref{column("block_number")},
			Filters: []query.Filter{
				where("tx_type", query.OpEqual, query.Int(int64(txType))),
				where("block_number", query.OpAtLeast, query.Uint(next)),
				where("block_number", query.OpAtMost, query.Uint(upper)),
			},
			OrderBy: []query.Order{{Column: column("block_number")}, {Column: column("tx_index")}, {Column: column("hash")}},
			Limit:   query.MaxLimit,
		})
		if err != nil {
			if page > 0 {
				return heights, through, true, err
			}
			return nil, 0, false, err
		}
		for _, row := range rows {
			if h := uint64(row[0].Int); len(heights) == 0 || heights[len(heights)-1] != h {
				heights = append(heights, h)
			}
		}
		if more == "" || heights[len(heights)-1] >= upper {
			return heights, to, false, nil
		}
		// Rows are ordered by block_number, so every matching height below the
		// last row's block has been seen and that block itself is already
		// listed; through therefore covers its whole block even when the page
		// ends inside it.
		through = heights[len(heights)-1]
		next = through + 1
	}
	return heights, through, true, nil
}
