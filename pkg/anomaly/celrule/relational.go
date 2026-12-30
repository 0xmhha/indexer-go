package celrule

import (
	"context"
	"errors"
	"fmt"
	"math/big"

	"github.com/ethereum/go-ethereum/common"

	"github.com/0xmhha/indexer-go/pkg/core/model"
	"github.com/0xmhha/indexer-go/pkg/core/port"
	"github.com/0xmhha/indexer-go/pkg/query"
)

// maxPages is the most pages of query.MaxLimit rows, those of the window and
// of the block, that one method call reads of a table of transactions.
const maxPages = 100

// The tables, joins and columns read through query.CoreCatalog.
const (
	tableBlocks   = "blocks"
	tableTxs      = "transactions"
	tableReceipts = "receipts"
	joinTxReceipt = "transaction_receipt"
	columnBlock   = "block_number"
)

// relationalSource answers windows with structured queries.
type relationalSource struct{ reader port.RelationalReader }

// NewRelationalSource reads windows from reader. Each query has the reader's
// time limit, and one call of a method reads at most maxPages pages of
// transactions; a window with more rows is ErrReadLimit.
func NewRelationalSource(reader port.RelationalReader) WindowSource {
	return relationalSource{reader: reader}
}

// Series implements WindowSource.
func (s relationalSource) Series(ctx context.Context, at Block, m Metric, blocks uint64) (Series, error) {
	first, err := s.firstBlock(ctx, at, blocks)
	if err != nil {
		return Series{}, err
	}
	spec, add, err := metricSpec(m)
	if err != nil {
		return Series{}, err
	}
	lacking := false // the block itself has a row without a value
	sums := make([]*big.Int, at.Number-first+1)
	for i := range sums {
		sums[i] = new(big.Int)
	}
	spec.Filters = append(spec.Filters, blockRange(spec.Root, first, at.Number)...)
	err = s.pages(ctx, spec, func(row port.RelationalRow) error {
		n := uint64(max(row[0].Int, 0))
		if n < first || n > at.Number {
			return fmt.Errorf("%w: a row outside the window", ErrRead)
		}
		err := add(sums[n-first], row)
		if n == at.Number && errors.Is(err, ErrMissingValue) {
			lacking = true
			return nil
		}
		return err
	})
	if err != nil {
		return Series{}, err
	}
	// The rows were read in separate transactions.
	if err := s.checkBlock(ctx, at); err != nil {
		return Series{}, err
	}
	last := len(sums) - 1
	out := Series{Current: sums[last], Window: sums[:last]}
	if lacking {
		out.Current = nil
	}
	return out, nil
}

// TxCount implements WindowSource.
func (s relationalSource) TxCount(ctx context.Context, at Block, subject common.Address, blocks uint64) (uint64, error) {
	first, err := s.firstBlock(ctx, at, blocks)
	if err != nil || first == at.Number {
		return 0, err
	}
	spec := txSpec(tableTxs)
	spec.Filters = blockRange(tableTxs, first, at.Number-1)
	address := query.Bytes(subject.Bytes())
	spec.AnyOf = []query.Filter{
		where(tableTxs, "from_addr", query.OpEqual, address),
		where(tableTxs, "to_addr", query.OpEqual, address),
	}
	var count uint64
	if err := s.pages(ctx, spec, func(port.RelationalRow) error { count++; return nil }); err != nil {
		return 0, err
	}
	return count, s.checkBlock(ctx, at)
}

// firstBlock checks that the block at and its window are stored without a gap
// and returns the number of the window's first block, at.Number for an empty
// window.
func (s relationalSource) firstBlock(ctx context.Context, at Block, blocks uint64) (uint64, error) {
	lowest := at.Number - min(blocks, at.Number)
	number := column(tableBlocks, "number")
	spec := query.Spec{
		Root:   tableBlocks,
		Select: []query.Ref{number, column(tableBlocks, "hash")},
		Filters: []query.Filter{
			where(tableBlocks, "number", query.OpAtLeast, query.Uint(lowest)),
			where(tableBlocks, "number", query.OpAtMost, query.Uint(at.Number)),
		},
		OrderBy: []query.Order{{Column: number}},
		Limit:   query.MaxLimit,
	}
	var first, next uint64
	var hash common.Hash
	gap, seen := false, false
	err := s.pages(ctx, spec, func(row port.RelationalRow) error {
		n := uint64(max(row[0].Int, 0))
		if !seen {
			first, seen = n, true
		} else if n != next {
			gap = true
		}
		next, hash = n+1, common.BytesToHash(row[1].Bytes)
		return nil
	})
	switch {
	case err != nil:
		return 0, err
	// A height that was rolled back and is not indexed again yet has no row:
	// the evaluated block is gone, not a block of its window.
	case !seen || next != at.Number+1 || hash != at.Hash:
		return 0, ErrBlockChanged
	case gap:
		return 0, ErrMissingBlocks
	case first == lowest:
		return first, nil
	}
	// A shorter window is the start of the stored chain only when nothing is
	// stored below it.
	spec.Filters = []query.Filter{where(tableBlocks, "number", query.OpAtMost, query.Uint(first-1))}
	spec.Limit = 1
	rows, _, err := s.reader.QueryRows(ctx, spec)
	if err != nil {
		return 0, sourceError(err)
	}
	if len(rows) > 0 {
		return 0, ErrMissingBlocks
	}
	return first, nil
}

// checkBlock checks that the block at is still the stored one, and so are the
// blocks below it that were read meanwhile.
func (s relationalSource) checkBlock(ctx context.Context, at Block) error {
	rows, _, err := s.reader.QueryRows(ctx, query.Spec{
		Root:    tableBlocks,
		Select:  []query.Ref{column(tableBlocks, "hash")},
		Filters: []query.Filter{where(tableBlocks, "number", query.OpEqual, query.Uint(at.Number))},
		OrderBy: []query.Order{{Column: column(tableBlocks, "number")}},
		Limit:   1,
	})
	if err != nil {
		return sourceError(err)
	}
	if len(rows) != 1 || common.BytesToHash(rows[0][0].Bytes) != at.Hash {
		return ErrBlockChanged
	}
	return nil
}

// pages follows the cursors of spec and gives each row to visit.
func (s relationalSource) pages(ctx context.Context, spec query.Spec, visit func(port.RelationalRow) error) error {
	for range maxPages {
		rows, next, err := s.reader.QueryRows(ctx, spec)
		if err != nil {
			return sourceError(err)
		}
		for _, row := range rows {
			if err := visit(row); err != nil {
				return err
			}
		}
		if next == "" {
			return nil
		}
		spec.After = next
	}
	return fmt.Errorf("%w: more than %d rows in a window", ErrReadLimit, maxPages*query.MaxLimit)
}

// sourceError keeps the errors whose text is fixed and hides the others.
func sourceError(err error) error {
	for _, fixed := range []error{context.Canceled, context.DeadlineExceeded} {
		if errors.Is(err, fixed) {
			return fixed
		}
	}
	if errors.Is(err, port.ErrQueryTimeout) {
		return port.ErrQueryTimeout
	}
	return &readError{cause: err}
}

func column(table, name string) query.Ref { return query.Ref{Table: table, Column: name} }

func where(table, name string, op query.Operator, values ...query.Value) query.Filter {
	return query.Filter{Column: column(table, name), Op: op, Values: values}
}

func blockRange(table string, from, to uint64) []query.Filter {
	return []query.Filter{
		where(table, columnBlock, query.OpAtLeast, query.Uint(from)),
		where(table, columnBlock, query.OpAtMost, query.Uint(to)),
	}
}

// txSpec lists rows of a table of transactions in block order, the order of
// the table's index on the block. The block number is the first column.
func txSpec(table string, columns ...query.Ref) query.Spec {
	key := "hash"
	if table == tableReceipts {
		key = "tx_hash"
	}
	number := column(table, columnBlock)
	return query.Spec{
		Root:    table,
		Select:  append([]query.Ref{number}, columns...),
		OrderBy: []query.Order{{Column: number}, {Column: column(table, "tx_index")}, {Column: column(table, key)}},
		Limit:   query.MaxLimit,
	}
}

// metricSpec is the query of a metric without its block range, and how a row
// of it adds to the block's sum.
func metricSpec(m Metric) (query.Spec, func(sum *big.Int, row port.RelationalRow) error, error) {
	count := func(sum *big.Int, _ port.RelationalRow) error {
		sum.Add(sum, big.NewInt(1))
		return nil
	}
	amount := func(sum *big.Int, row port.RelationalRow) error {
		// Rows stored before the column was added have no value until it is
		// filled, and a transaction of an unknown type may have none.
		if row[1].Null || row[1].Numeric == nil {
			return ErrMissingValue
		}
		sum.Add(sum, row[1].Numeric)
		return nil
	}
	switch m {
	case MetricTxCount:
		return txSpec(tableTxs), count, nil
	case MetricFailedTxCount:
		spec := txSpec(tableReceipts)
		spec.Filters = []query.Filter{where(tableReceipts, "status", query.OpEqual, query.Int(int64(model.ReceiptStatusFailed)))}
		return spec, count, nil
	case MetricGasUsed:
		return txSpec(tableReceipts, column(tableReceipts, "gas_used")), amount, nil
	case MetricNativeValue:
		spec := txSpec(tableTxs, column(tableTxs, "value"))
		spec.Joins = []string{joinTxReceipt}
		spec.Filters = []query.Filter{where(tableReceipts, "status", query.OpEqual, query.Int(int64(model.ReceiptStatusSuccessful)))}
		// Nothing is moved by a value of zero; a null one is read to be refused.
		spec.AnyOf = []query.Filter{
			where(tableTxs, "value", query.OpAtLeast, query.Int(1)),
			where(tableTxs, "value", query.OpIsNull),
		}
		return spec, amount, nil
	}
	return query.Spec{}, nil, fmt.Errorf("%w: unknown metric", ErrArgument)
}
