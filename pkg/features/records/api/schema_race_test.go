package api

import (
	"testing"

	"github.com/0xmhha/indexer-go/internal/api/graphqltest"
)

// The types in package variables are used by every schema (run with -race).
func TestSchemasShareCompleteTypes(t *testing.T) {
	graphqltest.RequireConcurrentSchemas(t, `{ records(table: "t", where: [{field: "f", value: "v"}]) { nodes { table } } }`)
}
