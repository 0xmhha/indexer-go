package postgres

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/0xmhha/indexer-go/pkg/query"
)

var catalogTypes = map[query.Kind]string{
	query.KindBigint: "bigint", query.KindInteger: "integer", query.KindBytes: "bytea",
	query.KindNumeric: "numeric", query.KindBool: "boolean",
}

// The core catalog of pkg/query names the columns, types, nullability and
// unique keys the migrations made. A column the catalog leaves out is allowed:
// no query can name it.
func TestCoreCatalogMatchesSchema(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	catalog, err := query.CoreCatalog()
	require.NoError(t, err)

	type column struct {
		Type     string
		Nullable bool
	}
	columns := func(relation string) map[string]column {
		rows, err := s.pool.Query(ctx, `SELECT column_name::text, data_type::text, is_nullable = 'YES'
			FROM information_schema.columns WHERE table_schema = $1 AND table_name = $2`, s.schema, relation)
		require.NoError(t, err)
		out := map[string]column{}
		var name string
		var c column
		_, err = pgx.ForEachRow(rows, []any{&name, &c.Type, &c.Nullable}, func() error {
			out[name] = c
			return nil
		})
		require.NoError(t, err)
		require.NotEmpty(t, out, "relation %s", relation)
		return out
	}
	uniqueKeys := func(relation string) []string {
		rows, err := s.pool.Query(ctx, `SELECT string_agg(a.attname::text, ',' ORDER BY a.attname::text)
			FROM pg_index i
			JOIN pg_class c ON c.oid = i.indrelid
			JOIN pg_namespace n ON n.oid = c.relnamespace
			JOIN pg_attribute a ON a.attrelid = c.oid AND a.attnum = ANY(i.indkey)
			WHERE n.nspname = $1 AND c.relname = $2 AND i.indisunique AND i.indpred IS NULL
			GROUP BY i.indexrelid`, s.schema, relation)
		require.NoError(t, err)
		keys, err := pgx.CollectRows(rows, pgx.RowTo[string])
		require.NoError(t, err)
		return keys
	}
	for _, table := range catalog.Tables() {
		base := columns(table.Name)
		var view map[string]column
		if table.View != "" {
			view = columns(table.View)
		}
		for _, c := range table.Columns {
			got, ok := base[c.Name]
			if !assert.True(t, ok, "%s.%s is missing", table.Name, c.Name) {
				continue
			}
			assert.Equal(t, column{catalogTypes[c.Kind], c.Nullable}, got, "%s.%s", table.Name, c.Name)
			if view != nil { // a view's columns all read as nullable
				assert.Equal(t, got.Type, view[c.Name].Type, "%s.%s", table.View, c.Name)
			}
		}
		unique := uniqueKeys(table.Name)
		for _, key := range table.UniqueKeys {
			sorted := slices.Clone(key)
			slices.Sort(sorted)
			assert.Contains(t, unique, strings.Join(sorted, ","), "%s %v is not unique", table.Name, key)
		}
	}
}

// PostgreSQL plans what the compiler writes: parameter types, casts, views,
// joins and the keyset condition.
func TestCompiledQueriesAreAccepted(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	catalog, err := query.CoreCatalog()
	require.NoError(t, err)
	ref := func(table, column string) query.Ref { return query.Ref{Table: table, Column: column} }
	value := func(v ...query.Value) []query.Value { return v }
	addr := query.Bytes(make([]byte, 20))

	cases := map[string]struct {
		spec query.Spec
		keys []query.Value
	}{
		"transactions of an address": {
			spec: query.Spec{Root: "address_transactions",
				Select: []query.Ref{ref("transactions", "data"), ref("receipts", "data")},
				Joins:  []string{"address_transaction", "transaction_receipt"},
				Filters: []query.Filter{
					{Column: ref("address_transactions", "address"), Op: query.OpEqual, Values: value(addr)},
					{Column: ref("transactions", "block_number"), Op: query.OpAtLeast, Values: value(query.Int(1))},
					{Column: ref("transactions", "tx_index"), Op: query.OpIn, Values: value(query.Int(0), query.Int(1))},
					{Column: ref("transactions", "to_addr"), Op: query.OpIsNotNull},
					{Column: ref("receipts", "status"), Op: query.OpEqual, Values: value(query.Int(1))},
				},
				OrderBy: []query.Order{{Column: ref("address_transactions", "id"), Descending: true}}},
			keys: value(query.Int(7)),
		},
		"logs of a block in mixed directions": {
			spec: query.Spec{Root: "logs",
				Select: []query.Ref{ref("logs", "topics"), ref("blocks", "time")},
				Joins:  []string{"log_block"},
				Filters: []query.Filter{
					{Column: ref("logs", "removed"), Op: query.OpEqual, Values: value(query.Bool(false))},
					{Column: ref("logs", "topic0"), Op: query.OpIsNull},
				},
				OrderBy: []query.Order{
					{Column: ref("logs", "block_number"), Descending: true},
					{Column: ref("logs", "tx_index")},
					{Column: ref("logs", "log_index"), Descending: true},
				}},
			keys: value(query.Int(9), query.Int(2), query.Int(3)),
		},
		"token transfers by amount": {
			spec: query.Spec{Root: "erc20_transfers",
				Select: []query.Ref{ref("erc20_transfers", "value")},
				Filters: []query.Filter{
					{Column: ref("erc20_transfers", "value"), Op: query.OpIn, Values: value(query.Int(1), query.Uint(1<<63))},
				},
				OrderBy: []query.Order{
					{Column: ref("erc20_transfers", "value"), Descending: true},
					{Column: ref("erc20_transfers", "tx_hash")},
					{Column: ref("erc20_transfers", "log_index")},
				}},
			keys: value(query.Int(100), addr, query.Int(1)),
		},
		"token ids": {
			spec: query.Spec{Root: "erc721_transfers",
				Select:  []query.Ref{ref("erc721_transfers", "token_id"), ref("transactions", "from_addr")},
				Joins:   []string{"erc721_transaction"},
				OrderBy: []query.Order{{Column: ref("erc721_transfers", "tx_hash")}, {Column: ref("erc721_transfers", "log_index")}}},
			keys: value(addr, query.Int(1)),
		},
	}
	for name, tc := range cases {
		spec := tc.spec
		spec.Limit = query.MaxLimit
		first, err := catalog.Compile(spec)
		require.NoError(t, err, name)
		spec.After, err = first.Cursor(tc.keys)
		require.NoError(t, err, name)
		next, err := catalog.Compile(spec)
		require.NoError(t, err, name)
		for _, q := range []query.Query{first, next} {
			rows, err := s.pool.Query(ctx, "EXPLAIN "+q.SQL, q.Args...)
			require.NoError(t, err, "%s: %s", name, q.SQL)
			rows.Close()
			require.NoError(t, rows.Err(), "%s: %s", name, q.SQL)
		}
	}
}

// "Sent by or to an address" keeps a contract creation the address sent: its
// null to_addr makes one side of the OR unknown, not the whole of it.
func TestCompiledAnyOfWithNullColumn(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	catalog, err := query.CoreCatalog()
	require.NoError(t, err)
	x, y := []byte{0x01}, []byte{0x02}
	rows := []struct {
		hash     byte
		from, to []byte
	}{{1, x, nil}, {2, y, x}, {3, y, nil}, {4, y, y}}
	for _, r := range rows {
		_, err := s.pool.Exec(ctx, `INSERT INTO transactions (hash, block_number, tx_index, block_hash, from_addr, to_addr, data)
			VALUES ($1, 1, $2, $1, $3, $4, $1)`, []byte{r.hash}, int(r.hash), r.from, r.to)
		require.NoError(t, err)
	}
	equal := func(column string) query.Filter {
		return query.Filter{Column: query.Ref{Table: "transactions", Column: column}, Op: query.OpEqual,
			Values: []query.Value{query.Bytes(x)}}
	}
	hash := query.Ref{Table: "transactions", Column: "hash"}
	q, err := catalog.Compile(query.Spec{Root: "transactions", Select: []query.Ref{hash},
		AnyOf: []query.Filter{equal("from_addr"), equal("to_addr")}, OrderBy: []query.Order{{Column: hash}}, Limit: 10})
	require.NoError(t, err)
	got, err := s.pool.Query(ctx, q.SQL, q.Args...)
	require.NoError(t, err)
	var selected, key []byte
	var hashes [][]byte
	_, err = pgx.ForEachRow(got, []any{&selected, &key}, func() error {
		hashes = append(hashes, slices.Clone(selected))
		return nil
	})
	require.NoError(t, err)
	assert.Equal(t, [][]byte{{1}, {2}}, hashes)
}
