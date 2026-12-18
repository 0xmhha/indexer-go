package postgres

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestOnlyOnePoolIsCreated keeps the pool-of-four contract by construction:
// the package's production code creates a pgx pool in exactly one place,
// store.go. A second pool would add connections beyond the four the
// execution writers, the API reservation and the part limit are sized for.
func TestOnlyOnePoolIsCreated(t *testing.T) {
	files, err := filepath.Glob("*.go")
	require.NoError(t, err)
	fset := token.NewFileSet()
	var sites []string
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, name, nil, 0)
		require.NoError(t, err)
		ast.Inspect(f, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			if pkg, ok := sel.X.(*ast.Ident); ok && pkg.Name == "pgxpool" && strings.HasPrefix(sel.Sel.Name, "New") {
				sites = append(sites, name+": pgxpool."+sel.Sel.Name)
			}
			return true
		})
	}
	require.Equal(t, []string{"store.go: pgxpool.NewWithConfig"}, sites)
}
