package graphql

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/graphql-go/graphql"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	libraryImport   = "github.com/graphql-go/graphql"
	extensionImport = "github.com/0xmhha/indexer-go/pkg/api/graphql"
)

// importName returns the name path is imported under in file, "" when it is
// not imported.
func importName(file *ast.File, path string) string {
	for _, spec := range file.Imports {
		if spec.Path.Value != strconv.Quote(path) {
			continue
		}
		if spec.Name != nil {
			return spec.Name.Name
		}
		return filepath.Base(path)
	}
	return ""
}

// takesExtension reports whether fn has an *graphql.Extension parameter: it
// then builds types for one schema.
func takesExtension(fn *ast.FuncDecl) bool {
	for _, param := range fn.Type.Params.List {
		if star, ok := param.Type.(*ast.StarExpr); ok {
			if sel, ok := star.X.(*ast.SelectorExpr); ok && sel.Sel.Name == "Extension" {
				return true
			}
		}
	}
	return false
}

// root returns the variable an assigned expression belongs to.
func root(expr ast.Expr) *ast.Ident {
	for {
		switch e := expr.(type) {
		case *ast.Ident:
			return e
		case *ast.SelectorExpr:
			expr = e.X
		case *ast.IndexExpr:
			expr = e.X
		case *ast.StarExpr:
			expr = e.X
		case *ast.ParenExpr:
			expr = e.X
		default:
			return nil
		}
	}
}

// extensionTypeViolations returns where the files of one package can keep a
// type that graphql-go has not completed: a library constructor outside the
// functions that build one schema, function literals included, and a package
// variable assigned by one of those functions.
func extensionTypeViolations(files map[string]*ast.File) []string {
	packageVars := map[string]bool{}
	for _, file := range files {
		for _, decl := range file.Decls {
			if gen, ok := decl.(*ast.GenDecl); ok && gen.Tok == token.VAR {
				for _, spec := range gen.Specs {
					for _, name := range spec.(*ast.ValueSpec).Names {
						packageVars[name.Name] = true
					}
				}
			}
		}
	}
	var violations []string
	for name, file := range files {
		library := importName(file, libraryImport)
		isPackageVar := func(id *ast.Ident) bool {
			// A local of the same name resolves to another object.
			return id != nil && packageVars[id.Name] && (id.Obj == nil || id.Obj == file.Scope.Lookup(id.Name))
		}
		for _, decl := range file.Decls {
			fn, isFunc := decl.(*ast.FuncDecl)
			perSchema := isFunc && takesExtension(fn)
			ast.Inspect(decl, func(n ast.Node) bool {
				switch n := n.(type) {
				case *ast.CallExpr:
					sel, ok := n.Fun.(*ast.SelectorExpr)
					if !ok || perSchema {
						return true
					}
					pkg, ok := sel.X.(*ast.Ident)
					if ok && pkg.Name == library && slices.Contains(
						[]string{"NewObject", "NewEnum", "NewInputObject", "NewInterface", "NewUnion"}, sel.Sel.Name) {
						violations = append(violations, name+": "+sel.Sel.Name)
					}
				case *ast.AssignStmt:
					if !perSchema || n.Tok == token.DEFINE {
						return true
					}
					for _, left := range n.Lhs {
						if id := root(left); isPackageVar(id) {
							violations = append(violations, name+": assigns "+id.Name)
						}
					}
				}
				return true
			})
		}
	}
	return violations
}

// packageFiles parses the files of a directory without its tests.
func packageFiles(t *testing.T, dir string) map[string]*ast.File {
	t.Helper()
	names, err := filepath.Glob(filepath.Join(dir, "*.go"))
	require.NoError(t, err)
	files := map[string]*ast.File{}
	for _, name := range names {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		files[name], err = parser.ParseFile(token.NewFileSet(), name, nil, 0)
		require.NoError(t, err)
	}
	return files
}

// A type an extension keeps beyond one schema build is read by every schema,
// so it is made by the constructors that complete it. Every package of the
// module that imports this one is checked.
func TestExtensionTypesUseSharedConstructors(t *testing.T) {
	self, err := filepath.Abs(".")
	require.NoError(t, err)
	dirs := map[string]bool{}
	for _, top := range []string{"../../../x", "../../../internal", "../../../pkg"} {
		require.NoError(t, filepath.WalkDir(top, func(path string, entry fs.DirEntry, err error) error {
			if err != nil || entry.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return err
			}
			file, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.ImportsOnly)
			if err != nil {
				return err
			}
			abs, err := filepath.Abs(filepath.Dir(path))
			if err != nil {
				return err
			}
			if abs != self && importName(file, extensionImport) != "" {
				dirs[filepath.Dir(path)] = true
			}
			return nil
		}))
	}
	assert.GreaterOrEqual(t, len(dirs), 6, "extension packages found")
	for dir := range dirs {
		assert.Empty(t, extensionTypeViolations(packageFiles(t, dir)),
			"use graphql.SharedObject, SharedEnum or SharedInput")
	}
}

func TestExtensionTypeViolationsFound(t *testing.T) {
	const header = `package p
import (
	gql "github.com/graphql-go/graphql"
	"github.com/0xmhha/indexer-go/pkg/api/graphql"
)
var kept *gql.Object
`
	for name, tc := range map[string]struct {
		source string
		want   int
	}{
		"package variable": {`var t = gql.NewObject(gql.ObjectConfig{})`, 1},
		"function literal": {`var t = sync.OnceValue(func() *gql.Object { return gql.NewObject(gql.ObjectConfig{}) })`, 1},
		"helper closure":   {`func h() { f := func() { _ = gql.NewEnum(gql.EnumConfig{}) }; f() }`, 1},
		"lazy assignment":  {`func r(e *graphql.Extension) { once.Do(func() { kept = gql.NewObject(gql.ObjectConfig{}) }) }`, 1},
		"per schema":       {`func r(e *graphql.Extension) { kept := gql.NewObject(gql.ObjectConfig{}); kept = nil; _ = kept }`, 0},
		"shared":           {`var t = graphql.SharedObject(gql.ObjectConfig{})`, 0},
	} {
		file, err := parser.ParseFile(token.NewFileSet(), "p.go", header+tc.source, 0)
		require.NoError(t, err, name)
		assert.Len(t, extensionTypeViolations(map[string]*ast.File{"p.go": file}), tc.want, name)
	}
}

func TestExportedSharedConstructorsFill(t *testing.T) {
	object := graphql.ObjectConfig{Name: "O", Fields: graphql.Fields{"f": constantField("")}}
	input := graphql.InputObjectConfig{Name: "I", Fields: graphql.InputObjectConfigFieldMap{"f": {Type: graphql.String}}}
	enum := graphql.EnumConfig{Name: "E", Values: graphql.EnumValueConfigMap{"V": {Value: 1}}}

	assert.True(t, filled(SharedObject(object)))
	assert.True(t, filled(SharedInput(input)))
	assert.True(t, filled(SharedEnum(enum)))
}
