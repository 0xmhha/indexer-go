package storage

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// TestAdaptersKeepErrorCauses fails when an adapter turns an error into text:
// the mark of a store failure (port.StoreError) is found only through the
// chain of causes, so an error must be wrapped with %w.
func TestAdaptersKeepErrorCauses(t *testing.T) {
	isError := func(e ast.Expr) bool {
		id, ok := e.(*ast.Ident)
		return ok && (id.Name == "err" || strings.HasSuffix(id.Name, "Err"))
	}
	fset := token.NewFileSet()
	for _, pattern := range []string{"*.go", "postgres/*.go"} {
		files, err := filepath.Glob(pattern)
		if err != nil || len(files) == 0 {
			t.Fatalf("no files match %s: %v", pattern, err)
		}
		for _, name := range files {
			if strings.HasSuffix(name, "_test.go") {
				continue
			}
			f, err := parser.ParseFile(fset, name, nil, 0)
			if err != nil {
				t.Fatal(err)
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
				if sel.Sel.Name == "Error" && len(call.Args) == 0 && isError(sel.X) {
					t.Errorf("%s: an error is turned into text; wrap it with %%w", fset.Position(call.Pos()))
				}
				pkg, ok := sel.X.(*ast.Ident)
				if !ok || pkg.Name != "fmt" || len(call.Args) < 2 {
					return true
				}
				errorArgs := 0
				for _, a := range call.Args {
					if isError(a) {
						errorArgs++
					}
				}
				wrapped := 0
				if lit, ok := call.Args[0].(*ast.BasicLit); ok && sel.Sel.Name == "Errorf" {
					format, err := strconv.Unquote(lit.Value)
					if err != nil {
						t.Fatal(err)
					}
					wrapped = strings.Count(format, "%w")
				}
				if errorArgs > wrapped {
					t.Errorf("%s: fmt.%s formats an error without %%w", fset.Position(call.Pos()), sel.Sel.Name)
				}
				return true
			})
		}
	}
}
