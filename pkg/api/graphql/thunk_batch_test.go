package graphql

import (
	"strings"
	"testing"

	"github.com/graphql-go/graphql"
	"github.com/stretchr/testify/require"
)

// TestThunksOfSiblingFieldsCollectBeforeTheFirstRuns pins the behaviour of the
// GraphQL library the request loaders rest on: every resolver of a request,
// including those of fields nested under different list items, has run before
// the first thunk a resolver returned is called. The keys registered by the
// resolvers are therefore all known when the first thunk reads them.
func TestThunksOfSiblingFieldsCollectBeforeTheFirstRuns(t *testing.T) {
	var events []string
	thunked := func(name string) *graphql.Field {
		return &graphql.Field{Type: graphql.Int, Resolve: func(graphql.ResolveParams) (interface{}, error) {
			events = append(events, "resolve "+name)
			return func() (interface{}, error) {
				events = append(events, "thunk "+name)
				return 1, nil
			}, nil
		}}
	}
	item := graphql.NewObject(graphql.ObjectConfig{Name: "Item", Fields: graphql.Fields{
		"a": thunked("a"), "b": thunked("b"),
	}})
	list := func(of graphql.Output) *graphql.Field {
		return &graphql.Field{Type: graphql.NewList(of), Resolve: func(graphql.ResolveParams) (interface{}, error) {
			return []interface{}{map[string]interface{}{}, map[string]interface{}{}, map[string]interface{}{}}, nil
		}}
	}
	group := graphql.NewObject(graphql.ObjectConfig{Name: "Group", Fields: graphql.Fields{"items": list(item)}})
	schema, err := graphql.NewSchema(graphql.SchemaConfig{Query: graphql.NewObject(graphql.ObjectConfig{
		Name: "Query", Fields: graphql.Fields{"groups": list(group), "items": list(item)},
	})})
	require.NoError(t, err)

	res := graphql.Do(graphql.Params{Schema: schema, RequestString: `{ groups { items { a b } } items { a } }`})
	require.Empty(t, res.Errors)

	// 3 groups x 3 items x 2 fields, and 3 more items with 1 field.
	const fields = 3*3*2 + 3
	require.Len(t, events, 2*fields)
	for i, e := range events {
		require.Equal(t, i >= fields, strings.HasPrefix(e, "thunk "), "event %d is %q", i, e)
	}
}
