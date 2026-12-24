// Package query is a fixture of TestQueryStaticSecurity.
package query

import (
	"fmt"
	"strings"
)

// Where formats values into SQL.
func Where(value string) string {
	var b strings.Builder
	b.WriteString(value)
	return b.String() + fmt.Sprintf(" id = '%s'", value) + strings.Join([]string{value}, ",")
}
