package query_test

import (
	"math"
	"math/big"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/0xmhha/indexer-go/pkg/query"
)

func core(t testing.TB) *query.Catalog {
	t.Helper()
	c, err := query.CoreCatalog()
	require.NoError(t, err)
	return c
}

func ref(table, column string) query.Ref { return query.Ref{Table: table, Column: column} }

// blockSpec is a valid spec the rejection cases change one thing of.
func blockSpec() query.Spec {
	return query.Spec{
		Root:    "blocks",
		Select:  []query.Ref{ref("blocks", "data")},
		OrderBy: []query.Order{{Column: ref("blocks", "number")}},
		Limit:   10,
	}
}

func TestCompilerRejects(t *testing.T) {
	long := make([]query.Value, query.MaxInValues+1)
	for i := range long {
		long[i] = query.Int(int64(i))
	}
	filter := func(c query.Ref, op query.Operator, v ...query.Value) func(*query.Spec) {
		return func(s *query.Spec) { s.Filters = []query.Filter{{Column: c, Op: op, Values: v}} }
	}
	number := ref("blocks", "number")
	anyOf := func(c query.Ref, op query.Operator, v ...query.Value) func(*query.Spec) {
		return func(s *query.Spec) {
			s.AnyOf = []query.Filter{
				{Column: number, Op: query.OpEqual, Values: []query.Value{query.Int(1)}},
				{Column: c, Op: op, Values: v},
			}
		}
	}
	wei := new(big.Int).Lsh(big.NewInt(1), 256)
	cases := []struct {
		name string
		edit func(*query.Spec)
	}{
		{"injected root", func(s *query.Spec) { s.Root = `"; DROP TABLE blocks;--` }},
		{"unknown root", func(s *query.Spec) { s.Root = "kv" }},
		{"injected select", func(s *query.Spec) { s.Select = []query.Ref{ref("blocks", `"; DROP TABLE blocks;--`)} }},
		{"column not in the catalog", func(s *query.Spec) { s.Select = []query.Ref{ref("blocks", "undo_height")} }},
		{"column of a table not joined", func(s *query.Spec) { s.Select = []query.Ref{ref("logs", "data")} }},
		{"empty select", func(s *query.Spec) { s.Select = nil }},
		{"repeated select", func(s *query.Spec) { s.Select = append(s.Select, s.Select[0]) }},
		{"too many selected columns", func(s *query.Spec) {
			s.Select = make([]query.Ref, query.MaxSelect+1)
			for i := range s.Select {
				s.Select[i] = number
			}
		}},
		{"undeclared join", func(s *query.Spec) { s.Joins = []string{"blocks_logs"} }},
		{"injected join", func(s *query.Spec) { s.Joins = []string{`transaction_block" ON true --`} }},
		{"join that does not reach the query", func(s *query.Spec) { s.Joins = []string{"log_transaction"} }},
		{"repeated join", func(s *query.Spec) {
			s.Joins = []string{"transaction_block", "transaction_block"}
			s.OrderBy = []query.Order{{Column: ref("transactions", "hash")}}
		}},
		// blocks - transactions - logs - blocks, then one more: a cycle of
		// depth five.
		{"cyclic joins of depth five", func(s *query.Spec) {
			s.Joins = []string{"transaction_block", "log_transaction", "log_block", "receipt_block", "transaction_receipt"}
		}},
		{"cycle of three tables", func(s *query.Spec) {
			s.Joins = []string{"transaction_block", "log_transaction", "log_block"}
		}},
		{"four tables", func(s *query.Spec) {
			s.Joins = []string{"transaction_block", "log_transaction", "transaction_receipt"}
		}},
		{"no order", func(s *query.Spec) { s.OrderBy = nil }},
		{"order not unique", func(s *query.Spec) { s.OrderBy = []query.Order{{Column: ref("blocks", "time")}} }},
		{"unique key not last", func(s *query.Spec) {
			s.OrderBy = []query.Order{{Column: number}, {Column: ref("blocks", "time")}}
		}},
		{"part of a unique key", func(s *query.Spec) {
			*s = query.Spec{Root: "logs", Select: []query.Ref{ref("logs", "data")}, Limit: 1,
				OrderBy: []query.Order{{Column: ref("logs", "block_number")}, {Column: ref("logs", "tx_index")}}}
		}},
		{"unique key of a table that joins many rows", func(s *query.Spec) { s.Joins = []string{"transaction_block"} }},
		{"two one-to-many joins", func(s *query.Spec) {
			s.Joins = []string{"transaction_block", "log_block"}
			s.OrderBy = []query.Order{{Column: ref("transactions", "hash")}}
		}},
		{"nullable order column", func(s *query.Spec) {
			*s = query.Spec{Root: "transactions", Select: []query.Ref{ref("transactions", "data")}, Limit: 1,
				OrderBy: []query.Order{{Column: ref("transactions", "to_addr")}, {Column: ref("transactions", "hash")}}}
		}},
		{"opaque order column", func(s *query.Spec) {
			s.OrderBy = []query.Order{{Column: ref("blocks", "data")}, {Column: number}}
		}},
		{"repeated order column", func(s *query.Spec) {
			s.OrderBy = []query.Order{{Column: number}, {Column: number, Descending: true}}
		}},
		{"too many order columns", func(s *query.Spec) {
			s.OrderBy = []query.Order{{Column: ref("blocks", "hash")}, {Column: ref("blocks", "parent_hash")},
				{Column: ref("blocks", "time")}, {Column: ref("blocks", "miner")}, {Column: number}}
		}},
		{"order column not joined", func(s *query.Spec) {
			s.OrderBy = []query.Order{{Column: ref("logs", "block_number")}, {Column: number}}
		}},
		{"unknown operator", filter(number, query.Operator("> 0 OR true --"), query.Int(1))},
		{"filter on an unknown column", filter(ref("blocks", "1=1"), query.OpEqual, query.Int(1))},
		{"filter on an opaque column", filter(ref("blocks", "data"), query.OpEqual, query.Bytes([]byte{1}))},
		{"missing value", filter(number, query.OpEqual)},
		{"two values", filter(number, query.OpEqual, query.Int(1), query.Int(2))},
		{"value of a null check", filter(number, query.OpIsNull, query.Int(1))},
		{"null check of a column never null", filter(number, query.OpIsNull)},
		{"zero value", filter(number, query.OpEqual, query.Value{})},
		{"bytes for an integer", filter(number, query.OpEqual, query.Bytes([]byte("1")))},
		{"integer for bytes", filter(ref("blocks", "hash"), query.OpEqual, query.Int(1))},
		{"nil bytes", filter(ref("blocks", "hash"), query.OpEqual, query.Bytes(nil))},
		{"long bytes", filter(ref("blocks", "hash"), query.OpEqual, query.Bytes(make([]byte, query.MaxBytesValue+1)))},
		{"above bigint", filter(number, query.OpAtMost, query.Uint(math.MaxInt64+1))},
		{"above integer", func(s *query.Spec) {
			*s = query.Spec{Root: "logs", Select: []query.Ref{ref("logs", "data")}, Limit: 1,
				OrderBy: []query.Order{{Column: ref("logs", "block_number")}, {Column: ref("logs", "tx_index")}, {Column: ref("logs", "log_index")}},
				Filters: []query.Filter{{Column: ref("logs", "tx_index"), Op: query.OpEqual, Values: []query.Value{query.Int(math.MaxInt32 + 1)}}}}
		}},
		{"nil numeric", func(s *query.Spec) {
			erc20Spec(s)
			s.Filters = []query.Filter{{Column: ref("erc20_transfers", "value"), Op: query.OpEqual, Values: []query.Value{query.Numeric(nil)}}}
		}},
		{"numeric above 256 bits", func(s *query.Spec) {
			erc20Spec(s)
			s.Filters = []query.Filter{{Column: ref("erc20_transfers", "value"), Op: query.OpEqual, Values: []query.Value{query.Numeric(wei)}}}
		}},
		{"range of bytes", filter(ref("blocks", "hash"), query.OpAtLeast, query.Bytes([]byte{1}))},
		{"empty in list", filter(number, query.OpIn)},
		{"long in list", filter(number, query.OpIn, long...)},
		{"too many filters", func(s *query.Spec) {
			for i := 0; i <= query.MaxFilters; i++ {
				s.Filters = append(s.Filters, query.Filter{Column: number, Op: query.OpEqual, Values: []query.Value{query.Int(1)}})
			}
		}},
		{"any of an unknown column", anyOf(ref("blocks", "1=1"), query.OpEqual, query.Int(1))},
		{"any of an opaque column", anyOf(ref("blocks", "data"), query.OpEqual, query.Bytes([]byte{1}))},
		{"any of an unknown operator", anyOf(number, query.Operator("> 0 OR true --"), query.Int(1))},
		{"any of a value that does not fit", anyOf(number, query.OpEqual, query.Bytes([]byte{1}))},
		{"any of a column of a table not joined", anyOf(ref("logs", "block_number"), query.OpEqual, query.Int(1))},
		{"too many filters in both lists", func(s *query.Spec) {
			one := query.Filter{Column: number, Op: query.OpEqual, Values: []query.Value{query.Int(1)}}
			for range query.MaxFilters {
				s.Filters = append(s.Filters, one)
			}
			s.AnyOf = []query.Filter{one}
		}},
		{"zero limit", func(s *query.Spec) { s.Limit = 0 }},
		{"negative limit", func(s *query.Spec) { s.Limit = -1 }},
		{"limit above the maximum", func(s *query.Spec) { s.Limit = query.MaxLimit + 1 }},
	}
	c := core(t)
	_, err := c.Compile(blockSpec())
	require.NoError(t, err, "the base spec of the cases is valid")
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := blockSpec()
			tc.edit(&s)
			q, err := c.Compile(s)
			require.ErrorIs(t, err, query.ErrInvalidSpec)
			assert.Empty(t, q.SQL)
		})
	}
	t.Run("catalog not built", func(t *testing.T) {
		var nilCatalog *query.Catalog
		_, err := nilCatalog.Compile(blockSpec())
		require.ErrorIs(t, err, query.ErrInvalidSpec)
	})
	t.Run("bad cursor", func(t *testing.T) {
		s := blockSpec()
		s.After = "x"
		_, err := c.Compile(s)
		require.ErrorIs(t, err, query.ErrInvalidCursor)
	})
}

func erc20Spec(s *query.Spec) {
	*s = query.Spec{Root: "erc20_transfers", Select: []query.Ref{ref("erc20_transfers", "value")}, Limit: 5,
		OrderBy: []query.Order{{Column: ref("erc20_transfers", "tx_hash")}, {Column: ref("erc20_transfers", "log_index")}}}
}

// acceptedSpecs are specs of the lists the catalog is for, with their SQL.
func acceptedSpecs() map[string]struct {
	spec query.Spec
	sql  string
	args []any
} {
	addr := []byte{0xaa}
	type accepted = struct {
		spec query.Spec
		sql  string
		args []any
	}
	return map[string]accepted{
		"one table": {
			spec: blockSpec(),
			sql:  `SELECT "blocks"."data", "blocks"."number" FROM "exec_visible_blocks" AS "blocks" ORDER BY "blocks"."number" LIMIT $1`,
			args: []any{int64(11)},
		},
		"transactions of an address": {
			spec: query.Spec{
				Root:   "address_transactions",
				Select: []query.Ref{ref("transactions", "data"), ref("receipts", "data")},
				Joins:  []string{"address_transaction", "transaction_receipt"},
				Filters: []query.Filter{
					{Column: ref("address_transactions", "address"), Op: query.OpEqual, Values: []query.Value{query.Bytes(addr)}},
					{Column: ref("transactions", "from_addr"), Op: query.OpEqual, Values: []query.Value{query.Bytes(addr)}},
					{Column: ref("transactions", "block_number"), Op: query.OpAtLeast, Values: []query.Value{query.Uint(5)}},
					{Column: ref("transactions", "block_number"), Op: query.OpAtMost, Values: []query.Value{query.Int(9)}},
					{Column: ref("receipts", "status"), Op: query.OpEqual, Values: []query.Value{query.Int(1)}},
				},
				OrderBy: []query.Order{{Column: ref("address_transactions", "id")}},
				Limit:   50,
			},
			sql: `SELECT "transactions"."data", "receipts"."data", "address_transactions"."id"` +
				` FROM "address_transactions" AS "address_transactions"` +
				` JOIN "exec_visible_transactions" AS "transactions" ON "address_transactions"."tx_hash" = "transactions"."hash"` +
				` JOIN "exec_visible_receipts" AS "receipts" ON "transactions"."hash" = "receipts"."tx_hash"` +
				` WHERE "address_transactions"."address" = $1 AND "transactions"."from_addr" = $2` +
				` AND "transactions"."block_number" >= $3 AND "transactions"."block_number" <= $4 AND "receipts"."status" = $5` +
				` ORDER BY "address_transactions"."id" LIMIT $6`,
			args: []any{addr, addr, int64(5), int64(9), int64(1), int64(51)},
		},
		"in, null checks, numeric and descending": {
			spec: query.Spec{
				Root:   "erc20_transfers",
				Select: []query.Ref{ref("erc20_transfers", "value"), ref("transactions", "to_addr")},
				Joins:  []string{"erc20_transaction"},
				Filters: []query.Filter{
					{Column: ref("erc20_transfers", "contract"), Op: query.OpIn, Values: []query.Value{query.Bytes(addr), query.Bytes([]byte{})}},
					{Column: ref("erc20_transfers", "value"), Op: query.OpAtLeast, Values: []query.Value{query.Numeric(big.NewInt(100))}},
					{Column: ref("transactions", "to_addr"), Op: query.OpIsNotNull},
					{Column: ref("transactions", "to_addr"), Op: query.OpIsNull},
				},
				OrderBy: []query.Order{
					{Column: ref("erc20_transfers", "block_number"), Descending: true},
					{Column: ref("erc20_transfers", "tx_hash")},
					{Column: ref("erc20_transfers", "log_index"), Descending: true},
				},
				Limit: query.MaxLimit,
			},
			sql: `SELECT "erc20_transfers"."value"::text, "transactions"."to_addr", "erc20_transfers"."block_number", "erc20_transfers"."tx_hash", "erc20_transfers"."log_index"` +
				` FROM "erc20_transfers" AS "erc20_transfers"` +
				` JOIN "exec_visible_transactions" AS "transactions" ON "erc20_transfers"."tx_hash" = "transactions"."hash"` +
				` WHERE "erc20_transfers"."contract" IN ($1, $2) AND "erc20_transfers"."value" >= $3::numeric` +
				` AND "transactions"."to_addr" IS NOT NULL AND "transactions"."to_addr" IS NULL` +
				` ORDER BY "erc20_transfers"."block_number" DESC, "erc20_transfers"."tx_hash", "erc20_transfers"."log_index" DESC LIMIT $4`,
			args: []any{addr, []byte{}, "100", int64(query.MaxLimit + 1)},
		},
		"sent or received, or a creation": {
			spec: query.Spec{
				Root:    "transactions",
				Select:  []query.Ref{ref("transactions", "data")},
				Filters: []query.Filter{{Column: ref("transactions", "block_number"), Op: query.OpAtLeast, Values: []query.Value{query.Int(3)}}},
				AnyOf: []query.Filter{
					{Column: ref("transactions", "from_addr"), Op: query.OpEqual, Values: []query.Value{query.Bytes(addr)}},
					{Column: ref("transactions", "to_addr"), Op: query.OpEqual, Values: []query.Value{query.Bytes(addr)}},
					{Column: ref("transactions", "to_addr"), Op: query.OpIsNull},
				},
				OrderBy: []query.Order{{Column: ref("transactions", "hash")}},
				Limit:   2,
			},
			sql: `SELECT "transactions"."data", "transactions"."hash" FROM "exec_visible_transactions" AS "transactions"` +
				` WHERE "transactions"."block_number" >= $1` +
				` AND ("transactions"."from_addr" = $2 OR "transactions"."to_addr" = $3 OR "transactions"."to_addr" IS NULL)` +
				` ORDER BY "transactions"."hash" LIMIT $4`,
			args: []any{int64(3), addr, addr, int64(3)},
		},
		"one block with its many transactions": {
			spec: query.Spec{
				Root:    "blocks",
				Select:  []query.Ref{ref("blocks", "hash"), ref("transactions", "hash")},
				Joins:   []string{"transaction_block"},
				OrderBy: []query.Order{{Column: ref("blocks", "number")}, {Column: ref("transactions", "hash")}},
				Limit:   1,
			},
			sql: `SELECT "blocks"."hash", "transactions"."hash", "blocks"."number", "transactions"."hash"` +
				` FROM "exec_visible_blocks" AS "blocks"` +
				` JOIN "exec_visible_transactions" AS "transactions" ON "transactions"."block_number" = "blocks"."number"` +
				` ORDER BY "blocks"."number", "transactions"."hash" LIMIT $1`,
			args: []any{int64(2)},
		},
	}
}

func TestCompilerSQL(t *testing.T) {
	c := core(t)
	for name, tc := range acceptedSpecs() {
		t.Run(name, func(t *testing.T) {
			q, err := c.Compile(tc.spec)
			require.NoError(t, err)
			assert.Equal(t, tc.sql, q.SQL)
			assert.Equal(t, tc.args, q.Args)
			assert.Len(t, q.Columns, len(tc.spec.Select))
			assert.Len(t, q.Keys, len(tc.spec.OrderBy))
			assert.Equal(t, tc.spec.Limit, q.Limit)
			assert.NotContains(t, q.SQL, ";")
			assert.Zero(t, strings.Count(q.SQL, "'"))
		})
	}
}

// The values a caller keeps may not change a compiled query.
func TestCompiledArgumentsAreCopies(t *testing.T) {
	b := []byte{1}
	n := big.NewInt(7)
	bytesValue, numericValue := query.Bytes(b), query.Numeric(n)
	b[0] = 2
	n.SetInt64(8)
	var s query.Spec
	erc20Spec(&s)
	s.Filters = []query.Filter{
		{Column: ref("erc20_transfers", "contract"), Op: query.OpEqual, Values: []query.Value{bytesValue}},
		{Column: ref("erc20_transfers", "value"), Op: query.OpEqual, Values: []query.Value{numericValue}},
	}
	q, err := core(t).Compile(s)
	require.NoError(t, err)
	assert.Equal(t, []any{[]byte{1}, "7", int64(6)}, q.Args)
}
