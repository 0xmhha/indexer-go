package tools

import (
	"slices"

	"github.com/0xmhha/indexer-go/pkg/query"
)

// The kinds of column an answer names.
const (
	kindBigint  ColumnKind = "bigint"
	kindInteger ColumnKind = "integer"
	kindBytes   ColumnKind = "bytes"
	kindNumeric ColumnKind = "numeric"
	kindBool    ColumnKind = "bool"
)

// ColumnKind is how the values of a column are written.
type ColumnKind string

// columnKinds are the kinds a query of an agent reads. A column of another
// kind is not published.
var columnKinds = map[query.Kind]ColumnKind{
	query.KindBigint: kindBigint, query.KindInteger: kindInteger, query.KindBytes: kindBytes,
	query.KindNumeric: kindNumeric, query.KindBool: kindBool,
}

// lateColumns are the columns that rows stored before they existed do not
// hold until they are filled (FilterColumnsComplete).
var lateColumns = map[query.Ref]bool{
	{Table: "transactions", Column: "tx_type"}:         true,
	{Table: "transactions", Column: "value"}:           true,
	{Table: "transactions", Column: "method_selector"}: true,
	{Table: "receipts", Column: "gas_used"}:            true,
}

// published is the part of a catalog a query of an agent may name: the columns
// it can read, the keys made of them and the joins on them.
type published struct {
	tables []query.Table // by name
	joins  []query.Join  // by name
}

// publish leaves out opaque columns, columns of an unknown kind and whatever
// needs one of them.
func publish(tables []query.Table, joins []query.Join) published {
	var out published
	for _, t := range tables {
		t.Columns = slices.DeleteFunc(slices.Clone(t.Columns), func(c query.Column) bool {
			_, known := columnKinds[c.Kind]
			return c.Opaque || !known
		})
		if len(t.Columns) == 0 {
			continue
		}
		t.UniqueKeys = slices.DeleteFunc(slices.Clone(t.UniqueKeys), func(key []string) bool {
			return slices.ContainsFunc(key, func(c string) bool { _, ok := column(t, c); return !ok })
		})
		out.tables = append(out.tables, t)
	}
	for _, j := range joins {
		left, lok := out.table(j.Left)
		right, rok := out.table(j.Right)
		if lok && rok && !slices.ContainsFunc(j.On, func(p query.ColumnPair) bool {
			_, l := column(left, p.Left)
			_, r := column(right, p.Right)
			return !l || !r
		}) {
			out.joins = append(out.joins, j)
		}
	}
	return out
}

func column(t query.Table, name string) (query.Column, bool) {
	i := slices.IndexFunc(t.Columns, func(c query.Column) bool { return c.Name == name })
	if i < 0 {
		return query.Column{}, false
	}
	return t.Columns[i], true
}

func (p published) table(name string) (query.Table, bool) {
	i := slices.IndexFunc(p.tables, func(t query.Table) bool { return t.Name == name })
	if i < 0 {
		return query.Table{}, false
	}
	return p.tables[i], true
}

func (p published) column(ref query.Ref) (query.Column, bool) {
	t, ok := p.table(ref.Table)
	if !ok {
		return query.Column{}, false
	}
	return column(t, ref.Column)
}

func (p published) hasJoin(name string) bool {
	return slices.ContainsFunc(p.joins, func(j query.Join) bool { return j.Name == name })
}

// blockColumn is the column of a table that holds the block of a row.
func (p published) blockColumn(table string) (query.Ref, bool) {
	name := "block_number"
	if table == "blocks" {
		name = "number"
	}
	ref := query.Ref{Table: table, Column: name}
	_, ok := p.column(ref)
	return ref, ok
}
