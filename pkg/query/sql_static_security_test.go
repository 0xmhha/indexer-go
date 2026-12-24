package query_test

import (
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// This file is SEC-09 (b): SQL text is not built from values.
//
// In pkg/query the compiler writes SQL as values of the type fragment, so a
// string known only at run time reaches the text only through a conversion
// or a concatenation, and both are allowed only in the few functions that
// quote a catalog identifier or number a placeholder. Query.SQL is set only
// from the builder's text. In the packages that use pkg/query, the compiled
// text goes straight into a query call and is used for nothing else.

// The package is a leaf: it imports no other package of the module, so that
// ports can be declared with its types.
const (
	module      = "github.com/0xmhha/indexer-go/"
	queryImport = module + "pkg/query"
)

// sqlTypes are the named string types SQL is made of.
var sqlTypes = []string{"fragment", "identifier"}

// conversionSites are the functions that may turn a run-time string into one
// of sqlTypes or join strings, a method named with its receiver's type.
var conversionSites = []string{"newIdentifier", "quoteIdentifier", "builder.bind", "builder.write"}

// queryCalls are the calls that may take compiled SQL.
var queryCalls = []string{"Query", "QueryRow", "Exec", "Prepare", "Queue"}

func funcName(fn *ast.FuncDecl) string {
	if fn.Recv == nil {
		return fn.Name.Name
	}
	recv := fn.Recv.List[0].Type
	if star, ok := recv.(*ast.StarExpr); ok {
		recv = star.X
	}
	return types.ExprString(recv) + "." + fn.Name.Name
}

// compilerViolations type-checks the files of one package and returns where
// it builds text from run-time values outside conversionSites.
func compilerViolations(t *testing.T, fset *token.FileSet, files []*ast.File) []string {
	t.Helper()
	info := &types.Info{Types: map[ast.Expr]types.TypeAndValue{}, Defs: map[*ast.Ident]types.Object{}, Uses: map[*ast.Ident]types.Object{}}
	conf := types.Config{Importer: importer.ForCompiler(fset, "source", nil)}
	_, err := conf.Check(queryImport, fset, files, info)
	require.NoError(t, err)

	var out []string
	report := func(n ast.Node, what string) { out = append(out, fset.Position(n.Pos()).String()+": "+what) }
	isString := func(e ast.Expr) bool {
		basic, ok := info.Types[e].Type.Underlying().(*types.Basic)
		return ok && basic.Info()&types.IsString != 0
	}
	constant := func(e ast.Expr) bool { return info.Types[e].Value != nil }
	// namedAs returns the name of the named type t is or points to, through
	// aliases.
	namedAs := func(t types.Type) string {
		t = types.Unalias(t)
		if ptr, ok := t.(*types.Pointer); ok {
			t = types.Unalias(ptr.Elem())
		}
		if named, ok := t.(*types.Named); ok {
			return named.Obj().Name()
		}
		return ""
	}
	// builderText reports whether e is the text of the builder.
	builderText := func(e ast.Expr) bool {
		call, ok := e.(*ast.CallExpr)
		if !ok || len(call.Args) != 0 {
			return false
		}
		method, ok := call.Fun.(*ast.SelectorExpr)
		if !ok || method.Sel.Name != "String" {
			return false
		}
		text, ok := method.X.(*ast.SelectorExpr)
		return ok && text.Sel.Name == "text" && namedAs(info.Types[text.X].Type) == "builder"
	}
	for _, file := range files {
		for _, imp := range file.Imports {
			if p := strings.Trim(imp.Path.Value, `"`); p == "database/sql" || p == "text/template" || p == "unsafe" ||
				strings.Contains(p, "pgx") || strings.HasPrefix(p, module) {
				report(imp, "imports "+p)
			}
		}
		for _, decl := range file.Decls {
			if fn, ok := decl.(*ast.FuncDecl); ok && slices.Contains(conversionSites, funcName(fn)) {
				continue
			}
			ast.Inspect(decl, func(n ast.Node) bool {
				switch n := n.(type) {
				case *ast.BinaryExpr:
					if n.Op == token.ADD && isString(n) && !constant(n) {
						report(n, "concatenates strings")
					}
				case *ast.AssignStmt:
					if n.Tok == token.ADD_ASSIGN && isString(n.Lhs[0]) {
						report(n, "concatenates strings")
					}
					for i, lhs := range n.Lhs {
						sel, ok := lhs.(*ast.SelectorExpr)
						if ok && sel.Sel.Name == "SQL" && namedAs(info.Types[sel.X].Type) == "Query" &&
							(len(n.Lhs) != len(n.Rhs) || !builderText(n.Rhs[i])) {
							report(n, "sets Query.SQL from something else than the builder")
						}
					}
				case *ast.CompositeLit:
					if namedAs(info.Types[n].Type) != "Query" {
						return true
					}
					for _, elt := range n.Elts {
						kv, ok := elt.(*ast.KeyValueExpr)
						if !ok {
							report(elt, "builds a Query without field names")
							continue
						}
						if key, ok := kv.Key.(*ast.Ident); ok && key.Name == "SQL" && !builderText(kv.Value) {
							report(kv, "sets Query.SQL from something else than the builder")
						}
					}
				case *ast.TypeSpec:
					if name := namedAs(info.Types[n.Type].Type); slices.Contains(sqlTypes, name) {
						report(n, "gives "+name+" another name")
					}
				case *ast.CallExpr:
					if info.Types[n.Fun].IsType() {
						if name := namedAs(info.Types[n.Fun].Type); slices.Contains(sqlTypes, name) && !constant(n.Args[0]) {
							report(n, "converts a run-time string to "+name)
						}
						return true
					}
					sel, ok := n.Fun.(*ast.SelectorExpr)
					if !ok {
						return true
					}
					obj, ok := info.Uses[sel.Sel].(*types.Func)
					if !ok || obj.Pkg() == nil {
						return true
					}
					name := obj.Name()
					switch pkg := obj.Pkg().Path(); {
					case pkg == "fmt" && name != "Errorf",
						pkg == "strings" && (name == "Join" || strings.HasPrefix(name, "Replace") || strings.HasPrefix(name, "Write")),
						pkg == "bytes", pkg == "io" && name == "WriteString":
						report(n, "builds text with "+pkg+"."+name)
					}
				}
				return true
			})
		}
	}
	return out
}

// userViolations returns where a file that imports pkg/query uses the SQL of
// a compiled query other than as an argument of a query call.
func userViolations(fset *token.FileSet, file *ast.File) []string {
	var out []string
	report := func(n ast.Node, what string) { out = append(out, fset.Position(n.Pos()).String()+": "+what) }
	passed := map[ast.Expr]bool{}
	ast.Inspect(file, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.CallExpr:
			// A call is visited before its arguments.
			if sel, ok := n.Fun.(*ast.SelectorExpr); ok && slices.Contains(queryCalls, sel.Sel.Name) {
				for _, arg := range n.Args {
					passed[ast.Unparen(arg)] = true
				}
			}
		case *ast.SelectorExpr:
			if n.Sel.Name == "SQL" && !passed[n] {
				report(n, "uses compiled SQL outside a query call")
			}
		case *ast.KeyValueExpr:
			if key, ok := n.Key.(*ast.Ident); ok && key.Name == "SQL" {
				report(n, "sets compiled SQL")
			}
		}
		return true
	})
	return out
}

func parseFiles(t *testing.T, fset *token.FileSet, paths ...string) []*ast.File {
	t.Helper()
	files := make([]*ast.File, 0, len(paths))
	for _, path := range paths {
		f, err := parser.ParseFile(fset, path, nil, 0)
		require.NoError(t, err)
		files = append(files, f)
	}
	return files
}

func packageFiles(t *testing.T) []string {
	t.Helper()
	all, err := filepath.Glob("*.go")
	require.NoError(t, err)
	files := slices.DeleteFunc(all, func(p string) bool { return strings.HasSuffix(p, "_test.go") })
	require.NotEmpty(t, files)
	return files
}

func TestQueryStaticSecurity(t *testing.T) {
	t.Run("compiler", func(t *testing.T) {
		fset := token.NewFileSet()
		assert.Empty(t, compilerViolations(t, fset, parseFiles(t, fset, packageFiles(t)...)))
	})
	t.Run("users", func(t *testing.T) {
		fset := token.NewFileSet()
		root := filepath.Join("..", "..")
		require.FileExists(t, filepath.Join(root, "go.mod"))
		require.NoError(t, filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				if name := d.Name(); path != root && (strings.HasPrefix(name, ".") || name == "testdata" || name == "build") {
					return filepath.SkipDir
				}
				return nil
			}
			if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return nil
			}
			src, err := os.ReadFile(path)
			if err != nil || !strings.Contains(string(src), `"`+queryImport+`"`) {
				return err
			}
			assert.Empty(t, userViolations(fset, parseFiles(t, fset, path)[0]))
			return nil
		}))
	})

	// The checks fail on code that builds SQL from values.
	for fixture, want := range map[string]int{
		"concat.go":     2,
		"conversion.go": 2,
		"format.go":     5,
		"types.go":      3,
		"assign.go":     3,
		"exempt.go":     3,
		"clean.go":      0,
	} {
		t.Run("fixture "+fixture, func(t *testing.T) {
			fset := token.NewFileSet()
			got := compilerViolations(t, fset, parseFiles(t, fset, filepath.Join("testdata", "static", fixture)))
			assert.Len(t, got, want, "%v", got)
		})
	}
	t.Run("fixture user.go", func(t *testing.T) {
		fset := token.NewFileSet()
		got := userViolations(fset, parseFiles(t, fset, filepath.Join("testdata", "static", "user.go"))[0])
		assert.Len(t, got, 8, "%v", got)
	})
}
