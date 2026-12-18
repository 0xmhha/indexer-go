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
// their own transaction. The test requires the counts to match exactly, so
// a new direct use, or one removed, has to be a deliberate change to this
// table.
var allowedDirectPoolUses = map[string]int{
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
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		src, err := os.ReadFile(name)
		require.NoError(t, err)
		file, err := parser.ParseFile(fset, name, src, 0)
		require.NoError(t, err)
		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Body == nil || ownsPool(fn) {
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

// poolOwnerTypes are the receiver types allowed to use the pool field: the
// coordinator and the API's reserved query connection, which borrows from
// the coordinator's pool (query_reader.go).
var poolOwnerTypes = map[string]bool{
	"Pool4Coordinator":    true,
	"reservedQueryReader": true,
	"queryReaderLease":    true,
}

func ownsPool(fn *ast.FuncDecl) bool {
	if fn.Recv == nil || len(fn.Recv.List) != 1 {
		return false
	}
	typ := fn.Recv.List[0].Type
	if star, ok := typ.(*ast.StarExpr); ok {
		typ = star.X
	}
	id, ok := typ.(*ast.Ident)
	return ok && poolOwnerTypes[id.Name]
}
