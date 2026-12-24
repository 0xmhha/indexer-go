// Package query is a fixture of TestQueryStaticSecurity.
package query

// Select builds SQL from a value.
func Select(table string) string {
	sql := "SELECT * FROM " + table
	sql += " WHERE name = '" + "x" + "'"
	return sql
}
