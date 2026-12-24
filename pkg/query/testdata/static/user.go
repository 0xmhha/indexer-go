// Package user is a fixture of TestQueryStaticSecurity.
package user

import (
	"context"
	"fmt"
	"strings"

	"github.com/0xmhha/indexer-go/pkg/query"
)

type database interface {
	Query(ctx context.Context, sql string, args ...any) error
	QueryRow(ctx context.Context, sql string, args ...any) error
	Exec(ctx context.Context, sql string, args ...any) error
}

// Run passes compiled SQL on, which is allowed.
func Run(ctx context.Context, db database, q query.Query) []error {
	return []error{db.Query(ctx, q.SQL, q.Args...), db.QueryRow(ctx, q.SQL, q.Args...), db.Exec(ctx, (q.SQL), q.Args...)}
}

// Change changes compiled SQL.
func Change(q query.Query, order string) string {
	sql := q.SQL + " ORDER BY " + order
	sql += q.SQL
	q.SQL = fmt.Sprintf("%s %s", order, sql)
	return strings.Replace(q.SQL, "$1", order, 1)
}

// Copy extends a copy of compiled SQL.
func Copy(q query.Query, order string) string {
	sql := q.SQL
	sql += order
	return sql
}

// Tuple copies compiled SQL beside another value.
func Tuple(q query.Query, order string) string {
	sql, _ := q.SQL, q.Args
	return sql + order
}

// Build writes compiled SQL into a builder.
func Build(q query.Query, order string) string {
	var b strings.Builder
	b.WriteString(q.SQL)
	b.WriteString(order)
	return b.String()
}

// Forge makes a query of its own text.
func Forge(order string) query.Query { return query.Query{SQL: order} }
