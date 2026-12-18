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
const pgxpoolPath = "github.com/jackc/pgx/v5/pgxpool"

// poolImportName returns the name a file uses for the pgx pool package: its
// own name, a rename, "." for a dot import, or "" when the file does not
// import it. The gate follows the import path, so a renamed import cannot
// hide a second pool.
func poolImportName(f *ast.File) string {
	for _, spec := range f.Imports {
		if strings.Trim(spec.Path.Value, `"`) != pgxpoolPath {
			continue
		}
		if spec.Name != nil {
			return spec.Name.Name
		}
		return "pgxpool"
	}
	return ""
}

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
		local := poolImportName(f)
		if local == "" {
			continue
		}
		if local == "." {
			sites = append(sites, name+": dot import of "+pgxpoolPath)
			continue
		}
		ast.Inspect(f, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			if pkg, ok := sel.X.(*ast.Ident); ok && pkg.Name == local && strings.HasPrefix(sel.Sel.Name, "New") {
				sites = append(sites, name+": pgxpool."+sel.Sel.Name)
			}
			return true
		})
	}
	require.Equal(t, []string{"store.go: pgxpool.NewWithConfig"}, sites)
}
