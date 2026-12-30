package ai

import (
	"bytes"
	"cmp"
	"context"
	"fmt"
	"math/big"
	"slices"
	"strings"

	"github.com/0xmhha/indexer-go/pkg/core/port"
	"github.com/0xmhha/indexer-go/pkg/query"
)

// relationalFake is the fake with structured queries. It compiles each spec it
// receives against the catalog of the stores, keeps it, and answers it from
// the fake's history.
type relationalFake struct {
	*fakeStore
	specs []query.Spec
	// timeout ends a query with port.ErrQueryTimeout.
	timeout func(query.Spec) bool
}

func relational() *relationalFake { return &relationalFake{fakeStore: newFake()} }

// fakeRow is one row of a table with the columns a filter or a select names.
type fakeRow map[string]any

func (s *relationalFake) tableRows(root string) []fakeRow {
	var rows []fakeRow
	switch root {
	case "address_transactions":
		for a, hashes := range s.index {
			for i, h := range hashes {
				tx, receipt := s.txs[h], s.receipts[h]
				if tx == nil || receipt == nil {
					continue // the inner joins drop it
				}
				row := fakeRow{"address_transactions.address": a.Bytes(), "address_transactions.id": int64(i + 1),
					"address_transactions.tx_hash": h.Bytes(), "transactions.block_number": int64(tx.BlockNumber),
					"transactions.from_addr": tx.From.Bytes(), "receipts.status": int64(receipt.Status)}
				if tx.To != nil {
					row["transactions.to_addr"] = tx.To.Bytes()
				}
				if tx.Value != nil {
					row["transactions.value"] = tx.Value
				}
				rows = append(rows, row)
			}
		}
	case "erc20_transfers":
		for _, list := range s.sent {
			for _, t := range list {
				rows = append(rows, fakeRow{"erc20_transfers.contract": t.ContractAddress.Bytes(),
					"erc20_transfers.from_addr": t.From.Bytes(), "erc20_transfers.to_addr": t.To.Bytes(),
					"erc20_transfers.value": t.Value, "erc20_transfers.block_number": int64(t.BlockNumber),
					"erc20_transfers.log_index": int64(t.LogIndex), "erc20_transfers.tx_hash": t.TransactionHash.Bytes()})
			}
		}
	}
	return rows
}

func (s *relationalFake) QueryRows(ctx context.Context, spec query.Spec) ([]port.RelationalRow, string, error) {
	s.specs = append(s.specs, spec)
	catalog, err := query.CoreCatalog()
	if err != nil {
		return nil, "", err
	}
	compiled, err := catalog.Compile(spec)
	if err != nil {
		return nil, "", err
	}
	if s.timeout != nil && s.timeout(spec) {
		s.calls++
		return nil, "", port.ErrQueryTimeout
	}
	// The arguments are bound in the order of the filters, then of AnyOf.
	args := compiled.Args
	matcher := func(f query.Filter) (func(fakeRow) bool, error) {
		name := f.Column.Table + "." + f.Column.Column
		if f.Op == query.OpIsNull {
			return func(r fakeRow) bool { return r[name] == nil }, nil
		}
		arg := args[0]
		args = args[1:]
		return func(r fakeRow) bool {
			var c int
			switch have := r[name].(type) {
			case []byte:
				c = bytes.Compare(have, arg.([]byte))
			case int64:
				c = cmp.Compare(have, arg.(int64))
			case *big.Int:
				want, _ := new(big.Int).SetString(arg.(string), 10)
				c = have.Cmp(want)
			default:
				return false
			}
			switch f.Op {
			case query.OpEqual:
				return c == 0
			case query.OpAtLeast:
				return c >= 0
			case query.OpAtMost:
				return c <= 0
			}
			panic("operator not used by the facade: " + string(f.Op))
		}, nil
	}
	var all, any []func(fakeRow) bool
	for _, f := range spec.Filters {
		m, err := matcher(f)
		if err != nil {
			return nil, "", err
		}
		all = append(all, m)
	}
	for _, f := range spec.AnyOf {
		m, err := matcher(f)
		if err != nil {
			return nil, "", err
		}
		any = append(any, m)
	}
	rows := slices.DeleteFunc(s.tableRows(spec.Root), func(r fakeRow) bool {
		if len(any) > 0 && !slices.ContainsFunc(any, func(m func(fakeRow) bool) bool { return m(r) }) {
			return true
		}
		return slices.ContainsFunc(all, func(m func(fakeRow) bool) bool { return !m(r) })
	})
	slices.SortFunc(rows, func(a, b fakeRow) int {
		for _, o := range spec.OrderBy {
			name := o.Column.Table + "." + o.Column.Column
			var c int
			switch have := a[name].(type) {
			case int64:
				c = cmp.Compare(have, b[name].(int64))
			case []byte:
				c = bytes.Compare(have, b[name].([]byte))
			}
			if o.Descending {
				c = -c
			}
			if c != 0 {
				return c
			}
		}
		return 0
	})
	next := ""
	if len(rows) > spec.Limit {
		rows, next = rows[:spec.Limit], "more"
	}
	out := make([]port.RelationalRow, len(rows))
	for i, r := range rows {
		for _, ref := range spec.Select {
			var v port.RelationalValue
			switch have := r[ref.Table+"."+ref.Column].(type) {
			case []byte:
				v.Bytes = have
			case int64:
				v.Int = have
			case *big.Int:
				v.Numeric = have
			case nil:
				v.Null = true
			default:
				return nil, "", fmt.Errorf("column %v", ref)
			}
			out[i] = append(out[i], v)
		}
	}
	return out, next, s.call(ctx, "query", len(out))
}

// describe writes a spec as "root order[; filter columns]".
func describe(spec query.Spec) string {
	var order, filters []string
	for _, o := range spec.OrderBy {
		direction := " asc"
		if o.Descending {
			direction = " desc"
		}
		order = append(order, o.Column.Column+direction)
	}
	for _, f := range spec.Filters {
		filters = append(filters, f.Column.Column+" "+string(f.Op))
	}
	for _, f := range spec.AnyOf {
		filters = append(filters, "any:"+f.Column.Column+" "+string(f.Op))
	}
	return fmt.Sprintf("%s by %s where %s limit %d", spec.Root, strings.Join(order, ", "), strings.Join(filters, ", "), spec.Limit)
}
