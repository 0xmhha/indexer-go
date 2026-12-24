package jsonrpc

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The range JSON-RPC 2.0 reserves for error codes.
const (
	lowestReservedCode  = -32768
	highestReservedCode = -32000
)

// reservedLiteral returns the error code a literal such as -32050 writes.
func reservedLiteral(n ast.Node) (int, bool) {
	neg, ok := n.(*ast.UnaryExpr)
	if !ok || neg.Op != token.SUB {
		return 0, false
	}
	lit, ok := neg.X.(*ast.BasicLit)
	if !ok || lit.Kind != token.INT {
		return 0, false
	}
	v, err := strconv.Atoi(lit.Value)
	if err != nil || -v < lowestReservedCode || -v > highestReservedCode {
		return 0, false
	}
	return -v, true
}

// Every code constant and code literal of this package and of the chain APIs
// is in the table.
func TestErrorTableHasEveryCode(t *testing.T) {
	names, codes := map[string]int{}, map[int]bool{}
	for _, e := range ErrorTable() {
		require.NotContains(t, names, e.Name)
		require.NotEmpty(t, e.Message, e.Name)
		require.NotEmpty(t, e.Meaning, e.Name)
		names[e.Name], codes[e.Code] = e.Code, true
	}
	var files []string
	for _, pattern := range []string{"*.go", "../../../x/*/api/*.go", "../../../x/*/*/api/*.go"} {
		found, err := filepath.Glob(pattern)
		require.NoError(t, err)
		files = append(files, found...)
	}
	constants := map[string]int{}
	chainFiles := 0
	fset := token.NewFileSet()
	for _, file := range files {
		if strings.HasSuffix(file, "_test.go") {
			continue
		}
		if strings.Contains(file, "x/") {
			chainFiles++
		}
		tree, err := parser.ParseFile(fset, file, nil, 0)
		require.NoError(t, err)
		ast.Inspect(tree, func(n ast.Node) bool {
			if v, ok := reservedLiteral(n); ok {
				assert.True(t, codes[v], "%s: code %d is not in ErrorTable", fset.Position(n.Pos()), v)
			}
			spec, ok := n.(*ast.ValueSpec)
			if !ok || len(spec.Names) != len(spec.Values) {
				return true
			}
			for i, value := range spec.Values {
				code, isCode := reservedLiteral(value)
				if ident, ok := value.(*ast.Ident); ok {
					code, isCode = constants[ident.Name]
				}
				if isCode {
					constants[spec.Names[i].Name] = code
				}
			}
			return true
		})
	}
	require.NotZero(t, chainFiles, "the chain APIs were not read")
	require.NotEmpty(t, constants)
	for name, code := range constants {
		got, ok := names[name]
		assert.True(t, ok && got == code, "constant %s (%d) is not in ErrorTable", name, code)
	}
}
