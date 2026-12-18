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

// allowedDirectPoolUses lists, per file, how many times code outside
// Pool4Coordinator's own methods reads the pool field. These are the
// execution-part transactions and the capture and reorg paths that begin
// their own transaction; the number may only go down. A new direct use has
// to be a deliberate change to this table.
var allowedDirectPoolUses = map[string]int{
	"assembly.go":               1,
	"capacity.go":               2,
	"capture.go":                2,
	"exec_bootstrap.go":         1,
	"exec_confirm.go":           2,
	"exec_consensus.go":         1,
	"exec_control.go":           2,
	"exec_ingress.go":           2,
	"exec_parts.go":             2,
	"exec_publish.go":           2,
	"exec_raw_deletion.go":      1,
	"exec_read.go":              1,
	"exec_reorg_check.go":       1,
	"exec_retention.go":         3,
	"exec_retention_release.go": 1,
	"exec_rewind.go":            3,
	"exec_state.go":             2,
	"indexing.go":               1,
	"reorg.go":                  1,
}

// TestRepositoriesDoNotTouchPool counts the places that reach the pool field
// from outside the Pool4Coordinator methods and requires the count to match
// the table above, so the pool stays owned by the coordinator.
func TestRepositoriesDoNotTouchPool(t *testing.T) {
	files, err := filepath.Glob("*.go")
	require.NoError(t, err)
	got := map[string]int{}
	fset := token.NewFileSet()
	for _, name := range files {
		// query_reader.go holds the API reservation, part of the coordinator.
		if strings.HasSuffix(name, "_test.go") || name == "query_reader.go" {
			continue
		}
		src, err := os.ReadFile(name)
		require.NoError(t, err)
		file, err := parser.ParseFile(fset, name, src, 0)
		require.NoError(t, err)
		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Body == nil || receiverIsCoordinator(fn) {
				continue
			}
			ast.Inspect(fn.Body, func(n ast.Node) bool {
				if sel, ok := n.(*ast.SelectorExpr); ok && sel.Sel.Name == "pool" {
					got[name]++
				}
				return true
			})
		}
	}
	require.Equal(t, allowedDirectPoolUses, got)
}

func receiverIsCoordinator(fn *ast.FuncDecl) bool {
	if fn.Recv == nil || len(fn.Recv.List) != 1 {
		return false
	}
	star, ok := fn.Recv.List[0].Type.(*ast.StarExpr)
	if !ok {
		return false
	}
	id, ok := star.X.(*ast.Ident)
	return ok && id.Name == "Pool4Coordinator"
}
