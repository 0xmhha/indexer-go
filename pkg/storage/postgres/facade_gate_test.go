package postgres

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestStoreIsFacadeOnly requires that no method with a body is declared on
// Store. Store only embeds the repositories and the coordinator, so every
// port method is promoted from one of them. Open is a function and Close is
// the coordinator's, so no method is exempt.
func TestStoreIsFacadeOnly(t *testing.T) {
	files, err := filepath.Glob("*.go")
	require.NoError(t, err)
	var got []string
	fset := token.NewFileSet()
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		src, err := os.ReadFile(name)
		require.NoError(t, err)
		file, err := parser.ParseFile(fset, name, src, 0)
		require.NoError(t, err)
		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Body == nil || !receivesStore(fn) {
				continue
			}
			got = append(got, name+": "+fn.Name.Name)
		}
	}
	require.Empty(t, got, "Store must declare no methods; move them to a repository")
}

func receivesStore(fn *ast.FuncDecl) bool {
	if fn.Recv == nil || len(fn.Recv.List) != 1 {
		return false
	}
	typ := fn.Recv.List[0].Type
	if star, ok := typ.(*ast.StarExpr); ok {
		typ = star.X
	}
	id, ok := typ.(*ast.Ident)
	return ok && id.Name == "Store"
}
