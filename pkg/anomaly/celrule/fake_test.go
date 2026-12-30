package celrule

import (
	"bytes"
	"cmp"
	"context"
	"math/big"
	"slices"
	"strconv"
	"sync"

	"github.com/ethereum/go-ethereum/common"

	"github.com/0xmhha/indexer-go/pkg/core/port"
	"github.com/0xmhha/indexer-go/pkg/query"
)

type fakeRow map[string]any

// fakeReader answers specs from rows in memory. It compiles each spec against
// the catalog of the stores, so that a spec a store would refuse fails.
type fakeReader struct {
	mu     sync.Mutex
	tables map[string][]fakeRow
	calls  int
	// err, when set, is what a query of the table answers.
	err map[string]error
	// before, when set, runs before each query is answered.
	before func(call int)
}

func hashOf(n uint64) common.Hash { return common.BigToHash(new(big.Int).SetUint64(n + 1000)) }

func addr(n int64) common.Address { return common.BigToAddress(big.NewInt(n)) }

func blockAt(n uint64) Block { return Block{Number: n, Hash: hashOf(n), Time: 100 + n} }

// chain returns a reader with empty blocks from through to.
func chain(from, to uint64) *fakeReader {
	f := &fakeReader{tables: map[string][]fakeRow{}, err: map[string]error{}}
	for n := from; n <= to; n++ {
		f.tables["blocks"] = append(f.tables["blocks"], fakeRow{"number": int64(n), "hash": hashOf(n).Bytes()})
	}
	return f
}

type fakeTx struct {
	from, to common.Address
	value    *big.Int // nil is a null column
	gas      *big.Int
	failed   bool
}

func (f *fakeReader) add(block uint64, txs ...fakeTx) {
	for _, tx := range txs {
		index := int64(len(f.tables["transactions"]))
		hash := common.BigToHash(big.NewInt(index + 1)).Bytes()
		row := fakeRow{"hash": hash, "block_number": int64(block), "tx_index": index,
			"from_addr": tx.from.Bytes(), "to_addr": tx.to.Bytes()}
		if tx.value != nil {
			row["value"] = tx.value
		}
		f.tables["transactions"] = append(f.tables["transactions"], row)
		status := int64(1)
		if tx.failed {
			status = 0
		}
		receipt := fakeRow{"tx_hash": hash, "block_number": int64(block), "tx_index": index, "status": status}
		if tx.gas != nil {
			receipt["gas_used"] = tx.gas
		}
		f.tables["receipts"] = append(f.tables["receipts"], receipt)
	}
}

func compare(a, b any) int {
	switch x := a.(type) {
	case int64:
		switch y := b.(type) {
		case int64:
			return cmp.Compare(x, y)
		case string:
			n, _ := new(big.Int).SetString(y, 10)
			return big.NewInt(x).Cmp(n)
		}
	case []byte:
		return bytes.Compare(x, b.([]byte))
	case *big.Int:
		n, _ := new(big.Int).SetString(b.(string), 10)
		return x.Cmp(n)
	}
	panic("incomparable values")
}

func (f *fakeReader) QueryRows(ctx context.Context, spec query.Spec) ([]port.RelationalRow, string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.calls++; f.before != nil {
		f.before(f.calls)
	}
	catalog, err := query.CoreCatalog()
	if err != nil {
		return nil, "", err
	}
	offset := 0
	if spec.After != "" {
		if offset, err = strconv.Atoi(spec.After); err != nil {
			return nil, "", err
		}
		spec.After = ""
	}
	compiled, err := catalog.Compile(spec)
	if err != nil {
		return nil, "", err
	}
	if err := f.err[spec.Root]; err != nil {
		return nil, "", err
	}

	rows := f.tables[spec.Root]
	if len(spec.Joins) > 0 { // transaction_receipt
		status := map[string]any{}
		for _, r := range f.tables["receipts"] {
			status[string(r["tx_hash"].([]byte))] = r["status"]
		}
		joined := make([]fakeRow, len(rows))
		for i, r := range rows {
			j := fakeRow{"receipts.status": status[string(r["hash"].([]byte))]}
			for k, v := range r {
				j[k] = v
			}
			joined[i] = j
		}
		rows = joined
	}
	value := func(r fakeRow, ref query.Ref) any {
		if ref.Table != spec.Root {
			return r[ref.Table+"."+ref.Column]
		}
		return r[ref.Column]
	}
	// The arguments are bound in the order of Filters, then of AnyOf.
	args := compiled.Args
	matcher := func(filter query.Filter) func(fakeRow) bool {
		if filter.Op == query.OpIsNull {
			return func(r fakeRow) bool { return value(r, filter.Column) == nil }
		}
		arg := args[0]
		args = args[1:]
		return func(r fakeRow) bool {
			v := value(r, filter.Column)
			if v == nil {
				return false
			}
			c := compare(v, arg)
			switch filter.Op {
			case query.OpEqual:
				return c == 0
			case query.OpAtLeast:
				return c >= 0
			}
			return c <= 0
		}
	}
	var all, anyOf []func(fakeRow) bool
	for _, filter := range spec.Filters {
		all = append(all, matcher(filter))
	}
	for _, filter := range spec.AnyOf {
		anyOf = append(anyOf, matcher(filter))
	}
	var found []fakeRow
next:
	for _, r := range rows {
		for _, match := range all {
			if !match(r) {
				continue next
			}
		}
		if len(anyOf) > 0 && !slices.ContainsFunc(anyOf, func(match func(fakeRow) bool) bool { return match(r) }) {
			continue
		}
		found = append(found, r)
	}
	slices.SortFunc(found, func(a, b fakeRow) int {
		for _, o := range spec.OrderBy {
			x, y := value(a, o.Column), value(b, o.Column)
			c := 0
			if n, ok := x.(int64); ok {
				c = cmp.Compare(n, y.(int64))
			} else {
				c = bytes.Compare(x.([]byte), y.([]byte))
			}
			if c != 0 {
				return c
			}
		}
		return 0
	})
	found = found[min(offset, len(found)):]
	after := ""
	if len(found) > spec.Limit {
		found, after = found[:spec.Limit], strconv.Itoa(offset+spec.Limit)
	}
	out := make([]port.RelationalRow, len(found))
	for i, r := range found {
		for _, ref := range spec.Select {
			var v port.RelationalValue
			switch x := value(r, ref).(type) {
			case nil:
				v.Null = true
			case int64:
				v.Int = x
			case []byte:
				v.Bytes = x
			case *big.Int:
				v.Numeric = new(big.Int).Set(x)
			}
			out[i] = append(out[i], v)
		}
	}
	return out, after, nil
}
