package graphql

import (
	"fmt"
	"math"
	"math/rand/v2"
	"strings"
	"testing"

	"github.com/graphql-go/graphql/language/ast"
	"github.com/graphql-go/graphql/language/parser"
	"github.com/stretchr/testify/require"
)

// expandedCost computes a document's cost by expanding every spread where it
// stands. It is the definition QueryCost's shared fragment costs must match.
func expandedCost(doc *ast.Document, variables map[string]interface{}) (depth, complexity int) {
	c := costWalker{fragments: map[string]*ast.FragmentDefinition{}, variables: variables}
	for _, def := range doc.Definitions {
		if f, ok := def.(*ast.FragmentDefinition); ok && f.Name != nil {
			c.fragments[f.Name.Value] = f
		}
	}
	var walk func(set *ast.SelectionSet) (int, int)
	walk = func(set *ast.SelectionSet) (depth, complexity int) {
		if set == nil {
			return 0, 0
		}
		for _, sel := range set.Selections {
			var d, n int
			switch s := sel.(type) {
			case *ast.Field:
				d, n = walk(s.SelectionSet)
				d++
				n = saturatingAdd(1, saturatingMul(c.pageSize(s), n))
			case *ast.InlineFragment:
				d, n = walk(s.SelectionSet)
			case *ast.FragmentSpread:
				f, ok := c.fragments[s.Name.Value]
				if !ok {
					continue
				}
				d, n = walk(f.SelectionSet)
			}
			depth = max(depth, d)
			complexity = saturatingAdd(complexity, n)
		}
		return depth, complexity
	}
	for _, def := range doc.Definitions {
		if op, ok := def.(*ast.OperationDefinition); ok {
			d, n := walk(op.SelectionSet)
			depth, complexity = max(depth, d), max(complexity, n)
		}
	}
	return depth, complexity
}

// randomDocument writes operations and fragments without cycles: a fragment
// spreads only fragments with a higher number, or one that is not defined.
func randomDocument(r *rand.Rand) string {
	const fragments = 6
	var b strings.Builder
	var set func(from, level int)
	set = func(from, level int) {
		b.WriteString("{ ")
		for range 1 + r.IntN(3) {
			switch k := r.IntN(8); {
			case k < 2 && level < 3:
				args := []string{"", "(limit: 0)", "(limit: 7)", "(first: 5000)", "(limit: $n)",
					"(pagination: {limit: 3})", "(pagination: $p)", "(pagination: {limit: $n})"}
				fmt.Fprintf(&b, "f%d%s ", r.IntN(3), args[r.IntN(len(args))])
				set(from, level+1)
			case k == 2 && level < 3:
				b.WriteString("... on Query ")
				set(from, level+1)
			case k < 6:
				fmt.Fprintf(&b, "...F%d ", from+r.IntN(fragments+1-from))
			default:
				b.WriteString("x ")
			}
		}
		b.WriteString("} ")
	}
	for i := range 1 + r.IntN(2) {
		fmt.Fprintf(&b, "query Q%d ", i)
		set(0, 0)
	}
	for i := range fragments {
		fmt.Fprintf(&b, "fragment F%d on Query ", i)
		set(i+1, 0)
	}
	return b.String()
}

// TestQueryCostOfFragmentsMatchesExpansion: a fragment's cost is computed
// once, and the depth and complexity of a document are those of the document
// with every spread expanded.
func TestQueryCostOfFragmentsMatchesExpansion(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2)) // #nosec G404 -- reproducible documents
	variables := []map[string]interface{}{
		nil,
		{"n": float64(4), "p": map[string]interface{}{"limit": float64(9)}},
	}
	for i := range 3000 {
		query := randomDocument(r)
		doc, err := parser.Parse(parser.ParseParams{Source: query})
		require.NoError(t, err, query)
		for _, v := range variables {
			wantDepth, wantComplexity := expandedCost(doc, v)
			depth, complexity := QueryCost(doc, v)
			require.Equal(t, [2]int{wantDepth, wantComplexity}, [2]int{depth, complexity}, "document %d: %s", i, query)
		}
	}
}

// TestQueryCostOfRepeatedFragments: the work follows the size of the
// document, not the number of places its fragments expand to.
func TestQueryCostOfRepeatedFragments(t *testing.T) {
	const levels = 200
	var b strings.Builder
	b.WriteString("query { ...F0 } ")
	for i := range levels {
		fmt.Fprintf(&b, "fragment F%d on Query { ...F%d ...F%d } ", i, i+1, i+1)
	}
	fmt.Fprintf(&b, "fragment F%d on Query { x }", levels)
	doc, err := parser.Parse(parser.ParseParams{Source: b.String()})
	require.NoError(t, err)

	depth, complexity := QueryCost(doc, nil)
	require.Equal(t, 1, depth)
	require.Equal(t, math.MaxInt32, complexity)
}

// TestQueryCostOfCyclicFragmentsEnds: fragments that spread each other are
// refused by validation; costing them ends.
func TestQueryCostOfCyclicFragmentsEnds(t *testing.T) {
	const n = 40
	var b strings.Builder
	b.WriteString("query { ...F0 }")
	for i := range n {
		fmt.Fprintf(&b, " fragment F%d on Query { x", i)
		for j := range n {
			fmt.Fprintf(&b, " ...F%d", j)
		}
		b.WriteString(" }")
	}
	doc, err := parser.Parse(parser.ParseParams{Source: b.String()})
	require.NoError(t, err)
	_, complexity := QueryCost(doc, nil)
	require.Positive(t, complexity)
}
