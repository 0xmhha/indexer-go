// Package query is a fixture of TestQueryStaticSecurity.
package query

type fragment string

type identifier string

// Where turns values into SQL types outside the functions that may.
func Where(column, value string) []any {
	return []any{identifier(column), fragment(value), fragment("WHERE")}
}
