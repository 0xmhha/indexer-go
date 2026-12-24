// Package query is a fixture of TestQueryStaticSecurity.
package query

import "strings"

// Query is a compiled query.
type Query struct {
	SQL string
	N   int
}

type builder struct{ text strings.Builder }

func two(value string) (string, int) { return value, 0 }

// Compile sets SQL from more than the builder.
func Compile(b *builder, value string) []Query {
	var q Query
	q.SQL = b.text.String() // the builder's text
	q.SQL = value
	q.SQL, q.N = two(value)
	return []Query{q, {SQL: value}, {SQL: b.text.String()}}
}
