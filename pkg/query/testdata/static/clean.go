// Package query is a fixture of TestQueryStaticSecurity.
package query

import "strconv"

type fragment string

const where fragment = "WHERE " + "a = "

type builder struct{}

func (builder) bind(n int) fragment { return fragment("$" + strconv.Itoa(n)) }

// Where writes only constants and placeholders.
func Where(b builder, n int) []fragment { return []fragment{where, b.bind(n + 1), fragment("x")} }
