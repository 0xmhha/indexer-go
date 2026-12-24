// Package query is a fixture of TestQueryStaticSecurity.
package query

type fragment string

type builder struct{ parts []fragment }

type other struct{}

func (b *builder) write(value string) { b.parts = append(b.parts, fragment(value)) }

func (other) write(value string) fragment { return fragment(value) }

func (other) bind(value string) fragment { return fragment(value) }

func quoteIdentifier(value string) fragment { return fragment(value) }

func (other) newIdentifier(value string) fragment { return fragment(value) }
