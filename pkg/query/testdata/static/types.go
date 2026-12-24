// Package query is a fixture of TestQueryStaticSecurity.
package query

type fragment string

type alias = fragment

type renamed fragment

// Where reaches fragment through other names of it.
func Where(value string) []any { return []any{alias(value), renamed("x")} }
