package api

import (
	"testing"

	"github.com/0xmhha/indexer-go/internal/api/graphqltest"
)

// The types in package variables are used by every schema (run with -race).
func TestSchemasShareCompleteTypes(t *testing.T) {
	graphqltest.RequireConcurrentSchemas(t, `{ proposals(filter: {status: VOTING}) { totalCount } }`)
}
