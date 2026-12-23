// Package graphqltest holds checks for the packages that extend the GraphQL
// schema.
package graphqltest

import (
	"context"
	"sync"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	gql "github.com/graphql-go/graphql"
	"github.com/graphql-go/graphql/testutil"
	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/pkg/api/graphql"
	"github.com/0xmhha/indexer-go/pkg/core/port"
)

// builds is how many schemas are built and queried at the same time.
const builds = 4

// noStore is what building a schema needs of a store: the stored ABIs.
type noStore struct{ port.QueryStore }

func (noStore) ListABIs(context.Context) ([]common.Address, error) { return nil, nil }

// RequireConcurrentSchemas builds schemas of the linked extensions at the
// same time and runs introspection and the queries on each. Run it with
// -race: an extension type kept in a package variable must be complete
// before the first schema, and only the first build of a process can show
// that it is not. The queries reach the enums and input types the test is
// about; their own errors (there is no storage) are not checked.
func RequireConcurrentSchemas(t testing.TB, queries ...string) {
	t.Helper()
	start := make(chan struct{})
	var wg sync.WaitGroup
	for range builds {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			built, err := graphql.NewSchemaBuilder(noStore{}, zap.NewNop()).Build()
			if err != nil {
				t.Errorf("build schema: %v", err)
				return
			}
			run := func(query string) *gql.Result {
				return gql.Do(gql.Params{Schema: built.Schema(), RequestString: query, Context: context.Background()})
			}
			if res := run(testutil.IntrospectionQuery); res.HasErrors() {
				t.Errorf("introspection: %v", res.Errors)
			}
			for _, query := range queries {
				run(query)
			}
		}()
	}
	close(start)
	wg.Wait()
}
