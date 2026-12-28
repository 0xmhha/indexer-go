package postgres

import (
	"context"
	"encoding/hex"
	"errors"
	"math"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/ethereum/go-ethereum/common"
	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/internal/storage/history"
	"github.com/0xmhha/indexer-go/pkg/core/model"
	"github.com/0xmhha/indexer-go/pkg/core/port"
	"github.com/0xmhha/indexer-go/pkg/query"
)

// The tables and joins of a narrowed address list (query.CoreCatalog).
const (
	tableAddressList = "address_transactions"
	tableTxs         = "transactions"
	tableReceipts    = "receipts"
	joinAddressTx    = "address_transaction"
	joinTxReceipt    = "transaction_receipt"
	// maxValueBits is the longest amount query.Numeric takes.
	maxValueBits = 256
)

// filterColumnState says whether every row holds the filter columns
// (TxReceiptLogRepo).
type filterColumnState interface {
	FilterColumnsComplete(ctx context.Context) (bool, error)
}

// addressNarrowing is the part of a transaction filter that SQL decides for an
// address's list. It only narrows the candidates that are read:
// port.TransactionFilter.MatchTransaction still decides each of them, so SQL
// may let through too much and never too little.
type addressNarrowing struct {
	joins   []string
	filters []query.Filter
	anyOf   []query.Filter
}

// narrowAddressFilter translates the parts of filter that SQL can decide. A
// part is added here and nowhere else. ok is false when they would leave out
// nothing worth a different read: a default filter, or one whose other parts
// only Go decides.
//
// Parts that compare the filter columns (migration 26) are translated only
// when columns says every row holds them, since an empty column would leave a
// match out. It is asked at most once, and only for a filter with such a
// part.
func narrowAddressFilter(addr common.Address, filter *port.TransactionFilter, columns func() bool) (n addressNarrowing, ok bool) {
	where := func(table, column string, op query.Operator, v query.Value) query.Filter {
		return query.Filter{Column: query.Ref{Table: table, Column: column}, Op: op, Values: []query.Value{v}}
	}
	from := where(tableTxs, "from_addr", query.OpEqual, query.Bytes(addr.Bytes()))
	to := where(tableTxs, "to_addr", query.OpEqual, query.Bytes(addr.Bytes()))
	n.joins = []string{joinAddressTx}
	switch filter.TxType {
	case port.TxTypeSent:
		n.filters, ok = append(n.filters, from), true
	case port.TxTypeReceived:
		n.filters, ok = append(n.filters, to), true
	case port.TxTypeAll:
		// Leaves out only the entries of a fee payer and the like, which is
		// not worth it alone.
		n.anyOf = []query.Filter{from, to}
	}
	// A bound the bigint column cannot hold is left to Go.
	if filter.FromBlock > 0 && filter.FromBlock <= math.MaxInt64 {
		n.filters, ok = append(n.filters, where(tableTxs, "block_number", query.OpAtLeast, query.Uint(filter.FromBlock))), true
	}
	if filter.ToBlock <= math.MaxInt64 {
		n.filters, ok = append(n.filters, where(tableTxs, "block_number", query.OpAtMost, query.Uint(filter.ToBlock))), true
	}
	// The receipt join is an inner one, so it is taken only when a missing
	// receipt cannot match.
	receipt := func(column string, op query.Operator, v query.Value) {
		if !slices.Contains(n.joins, joinTxReceipt) {
			n.joins = append(n.joins, joinTxReceipt)
		}
		n.filters, ok = append(n.filters, where(tableReceipts, column, op, v)), true
	}
	if filter.SuccessOnly {
		receipt("status", query.OpEqual, query.Int(int64(model.ReceiptStatusSuccessful)))
	}

	filled := sync.OnceValue(columns)
	column := func(name string, op query.Operator, v query.Value) {
		if filled() {
			n.filters, ok = append(n.filters, where(tableTxs, name, op, v)), true
		}
	}
	// A bound of more bits than query.Numeric takes is left to Go.
	if v := filter.MinValue; v != nil && v.BitLen() <= maxValueBits {
		column("value", query.OpAtLeast, query.Numeric(v))
	}
	if v := filter.MaxValue; v != nil && v.BitLen() <= maxValueBits {
		column("value", query.OpAtMost, query.Numeric(v))
	}
	// A method that is no selector matches no transaction, which Go finds.
	if selector, valid := methodSelector(filter.MethodID); valid {
		column("method_selector", query.OpEqual, query.Bytes(selector))
	}
	if filter.MinGasUsed != nil && filled() {
		receipt("gas_used", query.OpAtLeast, query.Uint(*filter.MinGasUsed))
	}
	if filter.MaxGasUsed != nil && filled() {
		receipt("gas_used", query.OpAtMost, query.Uint(*filter.MaxGasUsed))
	}
	return n, ok
}

// methodSelector returns the bytes of a method written as 0x and the eight hex
// digits of a selector, in any case, the only form
// port.TransactionFilter.MatchTransaction matches.
func methodSelector(method string) ([]byte, bool) {
	if len(method) != 2+2*methodSelectorLength || !strings.EqualFold(method[:2], "0x") {
		return nil, false
	}
	selector, err := hex.DecodeString(method[2:])
	return selector, err == nil
}

// spec is the query of up to limit candidates of addr's list after entry
// afterID, which is below math.MaxInt64. The position is a filter, not
// Spec.After, so that the list's cursor stays the entry id of either read.
func (n addressNarrowing) spec(addr common.Address, afterID int64, limit int) query.Spec {
	id := query.Ref{Table: tableAddressList, Column: "id"}
	return query.Spec{
		Root:   tableAddressList,
		Select: []query.Ref{id, {Table: tableAddressList, Column: "tx_hash"}},
		Joins:  n.joins,
		Filters: append([]query.Filter{
			{Column: query.Ref{Table: tableAddressList, Column: "address"}, Op: query.OpEqual, Values: []query.Value{query.Bytes(addr.Bytes())}},
			{Column: id, Op: query.OpAtLeast, Values: []query.Value{query.Int(afterID + 1)}},
		}, n.filters...),
		AnyOf:   n.anyOf,
		OrderBy: []query.Order{{Column: id}},
		Limit:   min(limit, query.MaxLimit),
	}
}

// addressCandidates is the candidate read of one filtered request for addr's
// list, starting after entry afterID. It reads only the entries SQL cannot
// rule out. Should that read fail while ctx goes on, a slow query or a wait for
// a connection included, the request continues from the same position with the whole list, so that no
// answer depends on how fast the query ran.
func (s *AddressRepo) addressCandidates(addr common.Address, filter *port.TransactionFilter, afterID int64) history.AddressEntries {
	var narrowing addressNarrowing
	var narrow, prepared bool
	return func(ctx context.Context, n int) ([]history.AddressEntry, bool, error) {
		var (
			rows []addressEntry
			more bool
			err  error
		)
		if !prepared {
			prepared = true
			narrowing, narrow = narrowAddressFilter(addr, filter, func() bool { return s.columnsFilled(ctx) })
		}
		if narrow && afterID < math.MaxInt64 {
			rows, more, err = s.narrowedEntries(ctx, narrowing.spec(addr, afterID, n))
			if err != nil {
				if ctx.Err() != nil {
					return nil, false, err
				}
				narrow = false
				if !errors.Is(err, errRelationalBusy) { // which is load, not a failure
					s.logger.Warn("reading an address list without the SQL filter", zap.Error(err))
				}
			}
		}
		if !narrow || afterID == math.MaxInt64 { // no id follows the largest
			if rows, err = s.addressEntries(ctx, addr, afterID, n); err != nil {
				return nil, false, err
			}
			more = len(rows) == n
		}
		entries := make([]history.AddressEntry, len(rows))
		for i, r := range rows {
			entries[i] = history.AddressEntry{Position: strconv.FormatInt(r.ID, 10), Hash: common.BytesToHash(r.TxHash)}
			afterID = r.ID
		}
		return entries, more, nil
	}
}

// columnsFilled reports whether a query may compare the filter columns. A
// question that fails answers no, which changes no result.
func (s *AddressRepo) columnsFilled(ctx context.Context) bool {
	filled, err := s.columns.FilterColumnsComplete(ctx)
	if err != nil && ctx.Err() == nil {
		s.logger.Warn("reading an address list without the column filters", zap.Error(err))
	}
	return err == nil && filled
}

// narrowedEntries reads one page of spec, which selects the id and the
// transaction hash of list entries.
func (s *AddressRepo) narrowedEntries(ctx context.Context, spec query.Spec) ([]addressEntry, bool, error) {
	rows, next, err := s.relational.QueryRows(ctx, spec)
	if err != nil {
		return nil, false, err
	}
	entries := make([]addressEntry, len(rows))
	for i, row := range rows {
		entries[i] = addressEntry{ID: row[0].Int, TxHash: row[1].Bytes}
	}
	return entries, next != "", nil
}
