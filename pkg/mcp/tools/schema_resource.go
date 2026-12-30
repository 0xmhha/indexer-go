package tools

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/0xmhha/indexer-go/pkg/ai"
	"github.com/0xmhha/indexer-go/pkg/mcp"
	"github.com/0xmhha/indexer-go/pkg/query"
)

const tablesURI = "indexer://schema/tables"

// SchemaColumn is a column indexer_query_relational reads.
type SchemaColumn struct {
	Name     ai.Code    `json:"name"`
	Kind     ColumnKind `json:"kind"`
	Nullable bool       `json:"nullable,omitempty"`
	// MayBeIncomplete says that rows stored before the column existed do not
	// hold it yet.
	MayBeIncomplete bool `json:"may_be_incomplete,omitempty"`
}

// SchemaTable is a table indexer_query_relational reads.
type SchemaTable struct {
	Name       ai.Code        `json:"name"`
	Columns    []SchemaColumn `json:"columns"`
	UniqueKeys [][]ai.Code    `json:"unique_keys"`
}

// SchemaPair is one equality of a join.
type SchemaPair struct {
	Left  ai.Code `json:"left"`
	Right ai.Code `json:"right"`
}

// SchemaJoin is a join a query may name: an inner join of the two tables on
// every pair of columns.
type SchemaJoin struct {
	Name  ai.Code      `json:"name"`
	Left  ai.Code      `json:"left"`
	Right ai.Code      `json:"right"`
	On    []SchemaPair `json:"on"`
}

// SchemaLimits are the bounds of a query.
type SchemaLimits struct {
	Rows    int `json:"rows"`
	Tables  int `json:"tables"`
	Columns int `json:"selected_columns"`
	Filters int `json:"filters"`
	Values  int `json:"in_values"`
	Order   int `json:"order_columns"`
}

// Schema is what indexer_query_relational can read.
type Schema struct {
	Limits        SchemaLimits  `json:"limits"`
	Joins         []SchemaJoin  `json:"joins"`
	Tables        []SchemaTable `json:"tables"`
	OmittedJoins  int           `json:"omitted_joins,omitempty"`
	OmittedTables int           `json:"omitted_tables,omitempty"`
}

// schema describes the published catalog, as much of it as fits.
func (s *set) schema(ctx context.Context, p published) (Schema, error) {
	incomplete, err := s.incomplete(ctx)
	if err != nil {
		return Schema{}, err
	}
	whole := Schema{Limits: SchemaLimits{Rows: maxQueryRows, Tables: query.MaxTables, Columns: maxQuerySelect,
		Filters: query.MaxFilters, Values: query.MaxInValues, Order: query.MaxOrder},
		Joins: []SchemaJoin{}, Tables: []SchemaTable{}}
	for _, j := range p.joins {
		join := SchemaJoin{Name: ai.Code(j.Name), Left: ai.Code(j.Left), Right: ai.Code(j.Right)}
		for _, pair := range j.On {
			join.On = append(join.On, SchemaPair{Left: ai.Code(pair.Left), Right: ai.Code(pair.Right)})
		}
		whole.Joins = append(whole.Joins, join)
	}
	for _, t := range p.tables {
		table := SchemaTable{Name: ai.Code(t.Name), UniqueKeys: [][]ai.Code{}}
		for _, c := range t.Columns {
			table.Columns = append(table.Columns, SchemaColumn{Name: ai.Code(c.Name), Kind: columnKinds[c.Kind],
				Nullable: c.Nullable, MayBeIncomplete: incomplete && lateColumns[query.Ref{Table: t.Name, Column: c.Name}]})
		}
		for _, key := range t.UniqueKeys {
			names := make([]ai.Code, len(key))
			for i, name := range key {
				names[i] = ai.Code(name)
			}
			table.UniqueKeys = append(table.UniqueKeys, names)
		}
		whole.Tables = append(whole.Tables, table)
	}
	// Tables are left out before joins.
	return fit(s, len(whole.Joins)+len(whole.Tables), func(k int) Schema {
		cut := whole
		joins := min(k, len(whole.Joins))
		cut.Joins, cut.Tables = whole.Joins[:joins], whole.Tables[:k-joins]
		cut.OmittedJoins, cut.OmittedTables = len(whole.Joins)-joins, len(whole.Tables)-(k-joins)
		return cut
	})
}

type tablesResource struct {
	s *set
	p published
}

func (tablesResource) Spec() mcp.ResourceSpec {
	return mcp.ResourceSpec{URI: tablesURI, Name: "schema_tables", Title: "Tables of structured queries",
		Description: "The tables, columns, keys, joins and limits of indexer_query_relational.", MIMEType: jsonMIME}
}

func (r tablesResource) Read(ctx context.Context, _ mcp.Principal) (string, error) {
	schema, err := r.s.schema(ctx, r.p)
	if err != nil {
		return "", err
	}
	data, err := json.Marshal(schema)
	if err != nil {
		return "", fmt.Errorf("encode the resource: %w", err)
	}
	return string(data), nil
}
