package query_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/0xmhha/indexer-go/pkg/query"
)

func twoTables() ([]query.Table, []query.Join) {
	return []query.Table{
			{Name: "a", View: "a_view", UniqueKeys: [][]string{{"id"}},
				Columns: []query.Column{{Name: "id", Kind: query.KindBigint}, {Name: "note", Kind: query.KindBytes, Nullable: true}}},
			{Name: "b", UniqueKeys: [][]string{{"id"}},
				Columns: []query.Column{{Name: "id", Kind: query.KindBigint}, {Name: "a_id", Kind: query.KindBigint}}},
		}, []query.Join{
			{Name: "b_a", Left: "b", Right: "a", On: []query.ColumnPair{{Left: "a_id", Right: "id"}}},
		}
}

func TestCatalogRejects(t *testing.T) {
	cases := map[string]func(tables []query.Table, joins []query.Join) ([]query.Table, []query.Join){
		"no tables": func([]query.Table, []query.Join) ([]query.Table, []query.Join) { return nil, nil },
		"table name": func(ts []query.Table, js []query.Join) ([]query.Table, []query.Join) {
			ts[0].Name = `a"; DROP TABLE a;--`
			return ts, nil
		},
		"view name": func(ts []query.Table, js []query.Join) ([]query.Table, []query.Join) {
			ts[0].View = "A View"
			return ts, js
		},
		"column name": func(ts []query.Table, js []query.Join) ([]query.Table, []query.Join) {
			ts[0].Columns[1].Name = "Note"
			return ts, js
		},
		"long name": func(ts []query.Table, js []query.Join) ([]query.Table, []query.Join) {
			ts[0].Columns[1].Name = "c234567890123456789012345678901234567890123456789012345678901234"
			return ts, js
		},
		"duplicate table": func(ts []query.Table, js []query.Join) ([]query.Table, []query.Join) {
			return append(ts, ts[0]), js
		},
		"view named like a table": func(ts []query.Table, js []query.Join) ([]query.Table, []query.Join) {
			ts[1].View = "a"
			return ts, js
		},
		"duplicate column": func(ts []query.Table, js []query.Join) ([]query.Table, []query.Join) {
			ts[0].Columns = append(ts[0].Columns, ts[0].Columns[0])
			return ts, js
		},
		"column without a kind": func(ts []query.Table, js []query.Join) ([]query.Table, []query.Join) {
			ts[0].Columns[1].Kind = 0
			return ts, js
		},
		"no unique key": func(ts []query.Table, js []query.Join) ([]query.Table, []query.Join) {
			ts[0].UniqueKeys = nil
			return ts, js
		},
		"empty unique key": func(ts []query.Table, js []query.Join) ([]query.Table, []query.Join) {
			ts[0].UniqueKeys = [][]string{{}}
			return ts, js
		},
		"unique key of an unknown column": func(ts []query.Table, js []query.Join) ([]query.Table, []query.Join) {
			ts[0].UniqueKeys = [][]string{{"nope"}}
			return ts, js
		},
		"nullable unique key": func(ts []query.Table, js []query.Join) ([]query.Table, []query.Join) {
			ts[0].UniqueKeys = [][]string{{"note"}}
			return ts, js
		},
		"opaque unique key": func(ts []query.Table, js []query.Join) ([]query.Table, []query.Join) {
			ts[0].Columns[0].Opaque = true
			return ts, js
		},
		"column twice in a unique key": func(ts []query.Table, js []query.Join) ([]query.Table, []query.Join) {
			ts[0].UniqueKeys = [][]string{{"id", "id"}}
			return ts, js
		},
		"duplicate join": func(ts []query.Table, js []query.Join) ([]query.Table, []query.Join) {
			return ts, append(js, js[0])
		},
		"join name": func(ts []query.Table, js []query.Join) ([]query.Table, []query.Join) {
			js[0].Name = "b a"
			return ts, js
		},
		"join of an unknown table": func(ts []query.Table, js []query.Join) ([]query.Table, []query.Join) {
			js[0].Right = "c"
			return ts, js
		},
		"join of a table with itself": func(ts []query.Table, js []query.Join) ([]query.Table, []query.Join) {
			js[0].Right = "b"
			return ts, js
		},
		"join of an unknown column": func(ts []query.Table, js []query.Join) ([]query.Table, []query.Join) {
			js[0].On[0].Right = "nope"
			return ts, js
		},
		"join of two kinds": func(ts []query.Table, js []query.Join) ([]query.Table, []query.Join) {
			js[0].On[0].Right = "note"
			return ts, js
		},
		"join without columns": func(ts []query.Table, js []query.Join) ([]query.Table, []query.Join) {
			js[0].On = nil
			return ts, js
		},
	}
	tables, joins := twoTables()
	_, err := query.NewCatalog(tables, joins)
	require.NoError(t, err)
	for name, edit := range cases {
		t.Run(name, func(t *testing.T) {
			tables, joins := twoTables()
			c, err := query.NewCatalog(edit(tables, joins))
			require.ErrorIs(t, err, query.ErrInvalidCatalog)
			assert.Nil(t, c)
		})
	}
}

// A catalog keeps its own copy of what it was built from.
func TestCatalogCopiesItsInput(t *testing.T) {
	tables, joins := twoTables()
	c, err := query.NewCatalog(tables, joins)
	require.NoError(t, err)
	tables[0].Name, tables[0].View = "x", `x"`
	tables[0].Columns[0].Name = `x"`
	tables[0].UniqueKeys[0][0] = "nope"
	joins[0].On[0].Left = `x"`
	q, err := c.Compile(query.Spec{Root: "b", Joins: []string{"b_a"}, Select: []query.Ref{ref("a", "id")},
		OrderBy: []query.Order{{Column: ref("b", "id")}}, Limit: 1})
	require.NoError(t, err)
	assert.Equal(t, `SELECT "a"."id", "b"."id" FROM "b" AS "b" JOIN "a_view" AS "a" ON "b"."a_id" = "a"."id" ORDER BY "b"."id" LIMIT $1`, q.SQL)
}

// Two catalogs do not share state.
func TestCoreCatalogIsBuiltPerCall(t *testing.T) {
	a, b := core(t), core(t)
	assert.NotSame(t, a, b)
	assert.Equal(t, a.Tables(), b.Tables())
	a.Tables()[0].Columns[0].Name = "changed"
	assert.Equal(t, a.Tables(), b.Tables())
	names := make([]string, 0, len(a.Tables()))
	for _, table := range a.Tables() {
		names = append(names, table.Name)
	}
	assert.Equal(t, []string{"address_transactions", "blocks", "erc20_transfers", "erc721_transfers", "logs", "receipts", "transactions"}, names)
}

func TestQuoteIdentifier(t *testing.T) {
	got, err := query.QuoteIdentifier("from")
	require.NoError(t, err)
	assert.Equal(t, `"from"`, got)
	for _, bad := range []string{"", "A", "1a", `a"b`, "a b", strings.Repeat("a", 64)} {
		_, err := query.QuoteIdentifier(bad)
		assert.ErrorIs(t, err, query.ErrInvalidCatalog, bad)
	}
}

// Joins lists the joins by name, as copies of what the catalog was built from.
func TestCatalogJoins(t *testing.T) {
	c, err := query.CoreCatalog()
	require.NoError(t, err)
	joins := c.Joins()
	require.Len(t, joins, 8)
	assert.True(t, slices.IsSortedFunc(joins, func(a, b query.Join) int { return strings.Compare(a.Name, b.Name) }))
	assert.Equal(t, query.Join{Name: "address_transaction", Left: "address_transactions", Right: "transactions",
		On: []query.ColumnPair{{Left: "tx_hash", Right: "hash"}}}, joins[0])
	joins[0].On[0].Left = "changed"
	assert.Equal(t, "tx_hash", c.Joins()[0].On[0].Left)
}
