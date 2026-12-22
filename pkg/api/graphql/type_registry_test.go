package graphql

import (
	"context"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"math/big"
	"path/filepath"
	"reflect"
	"slices"
	"sort"
	"strings"
	"sync"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/graphql-go/graphql"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

// registryStore holds one block with one transaction and its receipt.
func registryStore() (*mockStorage, common.Hash) {
	tx := createTestTransaction()
	block := types.NewBlockWithHeader(&types.Header{Number: big.NewInt(1), Difficulty: big.NewInt(1)}).
		WithBody(types.Body{Transactions: []*types.Transaction{tx}})
	receipt := &types.Receipt{TxHash: tx.Hash(), BlockNumber: big.NewInt(1), Logs: []*types.Log{{TxHash: tx.Hash()}}}
	return &mockStorage{
		latestHeight: 1,
		blocks:       map[uint64]*types.Block{1: block},
		blocksByHash: map[common.Hash]*types.Block{block.Hash(): block},
		transactions: map[common.Hash]*types.Transaction{tx.Hash(): tx},
		receipts:     map[common.Hash]*types.Receipt{tx.Hash(): receipt},
	}, tx.Hash()
}

func constantField(value string) *graphql.Field {
	return &graphql.Field{
		Type:    graphql.String,
		Resolve: func(graphql.ResolveParams) (interface{}, error) { return value, nil },
	}
}

// buildWith builds a schema with the core modules after add ran on it, as
// an extension would.
func buildWith(t *testing.T, store *mockStorage, add func(*Extension)) graphql.Schema {
	t.Helper()
	b := NewSchemaBuilder(store, zap.NewNop()).WithModules(nil)
	if add != nil {
		add(&Extension{b: b})
	}
	s, err := b.Build()
	require.NoError(t, err)
	return s.Schema()
}

func queryRegistry(schema graphql.Schema, query string) *graphql.Result {
	return graphql.Do(graphql.Params{Schema: schema, RequestString: query, Context: context.Background()})
}

func fieldNames(t *testing.T, schema graphql.Schema, typeName string) []string {
	t.Helper()
	obj, ok := (&schema).Type(typeName).(*graphql.Object)
	require.True(t, ok, "type %s", typeName)
	var names []string
	for name := range obj.Fields() {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

func TestAddTypeFieldStaysInItsSchema(t *testing.T) {
	store, _ := registryStore()
	with := buildWith(t, store, func(e *Extension) { e.AddTypeField("Block", "extra", constantField("a")) })
	without := buildWith(t, store, nil)

	assert.Contains(t, fieldNames(t, with, "Block"), "extra")
	assert.NotContains(t, fieldNames(t, without, "Block"), "extra")
	assert.NotEmpty(t, queryRegistry(without, `{ block(number: "1") { extra } }`).Errors)
	assert.NotSame(t, (&with).Type("Block"), (&without).Type("Block"))
}

func TestAddTypeFieldInTwoBuilds(t *testing.T) {
	store, _ := registryStore()
	for _, value := range []string{"a", "b"} {
		schema := buildWith(t, store, func(e *Extension) { e.AddTypeField("Block", "extra", constantField(value)) })
		res := queryRegistry(schema, `{ block(number: "1") { extra } }`)
		require.Empty(t, res.Errors)
		assert.Equal(t, map[string]interface{}{"block": map[string]interface{}{"extra": value}}, res.Data)
	}
}

func TestAddTypeFieldResolvesWhereverTheTypeAppears(t *testing.T) {
	store, hash := registryStore()
	schema := buildWith(t, store, func(e *Extension) {
		for _, typeName := range []string{"Block", "Transaction", "Receipt", "Log"} {
			e.AddTypeField(typeName, "extra", constantField(typeName))
		}
		e.AddTypeField("Block", "extraNumber", &graphql.Field{
			Type: graphql.String,
			Resolve: func(p graphql.ResolveParams) (interface{}, error) {
				source, _ := p.Source.(map[string]interface{})
				return source["number"], nil
			},
		})
	})
	res := queryRegistry(schema, fmt.Sprintf(`{
		block(number: "1") { extra extraNumber transactions { extra } }
		blocks(pagination: {limit: 1}) { nodes { extra } }
		blocksRange(startNumber: "1", endNumber: "1") { blocks { extra transactions { extra } } }
		transaction(hash: "%[1]s") { extra }
		receipt(transactionHash: "%[1]s") { extra logs { extra } }
	}`, hash.Hex()))
	require.Empty(t, res.Errors)

	block := map[string]interface{}{"extra": "Block"}
	txs := []interface{}{map[string]interface{}{"extra": "Transaction"}}
	assert.Equal(t, map[string]interface{}{
		"block":       map[string]interface{}{"extra": "Block", "extraNumber": "1", "transactions": txs},
		"blocks":      map[string]interface{}{"nodes": []interface{}{block}},
		"blocksRange": map[string]interface{}{"blocks": []interface{}{map[string]interface{}{"extra": "Block", "transactions": txs}}},
		"transaction": map[string]interface{}{"extra": "Transaction"},
		"receipt": map[string]interface{}{"extra": "Receipt",
			"logs": []interface{}{map[string]interface{}{"extra": "Log"}}},
	}, res.Data)
}

func TestAddTypeFieldPanics(t *testing.T) {
	store, _ := registryStore()
	e := &Extension{b: NewSchemaBuilder(store, zap.NewNop())}
	e.AddTypeField("Block", "extra", constantField("a"))

	for name, add := range map[string]func(){
		"core field":    func() { e.AddTypeField("Block", "number", constantField("a")) },
		"added field":   func() { e.AddTypeField("Block", "extra", constantField("a")) },
		"nil field":     func() { e.AddTypeField("Block", "other", nil) },
		"empty name":    func() { e.AddTypeField("Block", "", constantField("a")) },
		"unknown type":  func() { e.AddTypeField("Blok", "extra", constantField("a")) },
		"shared type":   func() { e.AddTypeField("PageInfo", "extra", constantField("a")) },
		"not an object": func() { e.AddTypeField("BlockFilter", "extra", constantField("a")) },
	} {
		assert.Panics(t, add, name)
	}
	assert.PanicsWithValue(t, `graphql: field "Block.number" defined twice`,
		func() { e.AddTypeField("Block", "number", constantField("a")) })
	defer func() {
		message := fmt.Sprint(recover())
		assert.Contains(t, message, `unknown type "Blok"`)
		assert.Contains(t, message, "Block, BlockConnection")
		assert.Contains(t, message, "Transaction")
	}()
	e.AddTypeField("Blok", "extra", constantField("a"))
}

// Every type that can be named takes a field: a type defined with a thunk
// would drop it silently.
func TestAddTypeFieldOnEveryExtensibleType(t *testing.T) {
	store, _ := registryStore()
	e := &Extension{b: NewSchemaBuilder(store, zap.NewNop())}
	require.NotEmpty(t, e.b.types.objects)
	for name, obj := range e.b.types.objects {
		e.AddTypeField(name, "addedForTest", constantField("a"))
		assert.Contains(t, obj.Fields(), "addedForTest", name)
		assert.NoError(t, obj.Error(), name)
	}
}

// parsePackage returns the package's files without its tests.
func parsePackage(t *testing.T) map[string]*ast.File {
	t.Helper()
	names, err := filepath.Glob("*.go")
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

// calls reports whether n calls a function of one of the names, not counting
// calls inside function literals.
func calls(n ast.Node, names ...string) bool {
	found := false
	ast.Inspect(n, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.FuncLit:
			return false
		case *ast.CallExpr:
			switch fun := n.Fun.(type) {
			case *ast.Ident:
				found = found || slices.Contains(names, fun.Name)
			case *ast.SelectorExpr:
				found = found || slices.Contains(names, fun.Sel.Name)
			}
		}
		return true
	})
	return found
}

// An object type held in a package variable would be in every schema, out of
// AddTypeField's reach, and filled by the first builds that reach it. Only
// PageInfo is shared (TypeRegistry).
func TestNoPackageLevelObjectTypes(t *testing.T) {
	const shared = "pageInfoType"
	files := parsePackage(t)
	packageVars := map[string]bool{}
	for file, parsed := range files {
		for _, decl := range parsed.Decls {
			gen, ok := decl.(*ast.GenDecl)
			if !ok || gen.Tok != token.VAR {
				continue
			}
			for _, spec := range gen.Specs {
				names := spec.(*ast.ValueSpec).Names
				for _, name := range names {
					packageVars[name.Name] = true
				}
				if names[0].Name != shared {
					assert.False(t, calls(spec, "NewObject", "sharedObject"), "%s: %s: use the TypeRegistry", file, names[0].Name)
				}
			}
		}
	}
	require.True(t, packageVars[shared])
	for file, parsed := range files {
		ast.Inspect(parsed, func(n ast.Node) bool {
			assign, ok := n.(*ast.AssignStmt)
			if !ok || assign.Tok != token.ASSIGN {
				return true
			}
			for _, left := range assign.Lhs {
				if name, ok := left.(*ast.Ident); ok && packageVars[name.Name] {
					assert.False(t, calls(assign, "NewObject", "sharedObject"), "%s: %s: use the TypeRegistry", file, name.Name)
				}
			}
			return true
		})
	}
}

// Enums and input types are shared by every schema, so they are made by the
// constructors that fill them.
func TestSharedTypesUseFillingConstructors(t *testing.T) {
	constructors := map[string]string{"sharedEnum": "NewEnum", "sharedInput": "NewInputObject"}
	for file, parsed := range parsePackage(t) {
		for _, decl := range parsed.Decls {
			forbidden := []string{"NewEnum", "NewInputObject"}
			if fn, ok := decl.(*ast.FuncDecl); ok {
				forbidden = slices.DeleteFunc(forbidden, func(name string) bool { return name == constructors[fn.Name.Name] })
			}
			assert.False(t, calls(decl, forbidden...), "%s: use sharedEnum or sharedInput", file)
		}
	}
}

// filled reports whether graphql-go has nothing left to write into a type on
// first use. It reads the library's own marks: waiting for the race they
// cause depends on which test ran first.
func filled(typ graphql.Type) bool {
	v := reflect.ValueOf(typ).Elem()
	switch typ.(type) {
	case *graphql.Object:
		return v.FieldByName("initialisedFields").Bool() && v.FieldByName("initialisedInterfaces").Bool()
	case *graphql.InputObject:
		return v.FieldByName("init").Bool()
	case *graphql.Enum:
		return !v.FieldByName("valuesLookup").IsNil() && !v.FieldByName("nameLookup").IsNil()
	}
	return true
}

func TestSharedTypeConstructorsFill(t *testing.T) {
	object := graphql.ObjectConfig{Name: "O", Fields: graphql.Fields{"f": constantField("")}}
	input := graphql.InputObjectConfig{Name: "I", Fields: graphql.InputObjectConfigFieldMap{"f": {Type: graphql.String}}}
	enum := graphql.EnumConfig{Name: "E", Values: graphql.EnumValueConfigMap{"V": {Value: 1}}}

	assert.True(t, filled(sharedObject(object)))
	assert.True(t, filled(sharedInput(input)))
	assert.True(t, filled(sharedEnum(enum)))
	assert.False(t, filled(graphql.NewObject(object)))
	assert.False(t, filled(graphql.NewInputObject(input)))
	assert.False(t, filled(graphql.NewEnum(enum)))
}

// unfilledIntrospection lists the introspection types that were not filled
// when the package was initialised; TestMain sets it before any schema is
// built.
var unfilledIntrospection []string

func findUnfilledIntrospection() []string {
	var names []string
	for _, typ := range []graphql.Type{
		graphql.SchemaType, graphql.DirectiveType, graphql.TypeType, graphql.FieldType,
		graphql.InputValueType, graphql.EnumValueType, graphql.TypeKindEnumType, graphql.DirectiveLocationEnumType,
	} {
		if !filled(typ) {
			names = append(names, typ.Name())
		}
	}
	return names
}

func TestIntrospectionTypesAreFilled(t *testing.T) { assert.Empty(t, unfilledIntrospection) }

// TestRegistryRecordsEveryType: each type of the registry takes fields.
func TestRegistryRecordsEveryType(t *testing.T) {
	r := newTypeRegistry()
	v := reflect.ValueOf(r).Elem()
	recorded := map[string]bool{}
	for i := range v.NumField() {
		field := v.Type().Field(i)
		if field.Type != reflect.TypeFor[*graphql.Object]() {
			continue
		}
		require.False(t, v.Field(i).IsNil(), field.Name)
		name := v.Field(i).Elem().FieldByName("PrivateName").String()
		require.NotNil(t, r.objects[name], "%s: made without newObject", field.Name)
		assert.Equal(t, v.Field(i).Pointer(), reflect.ValueOf(r.objects[name]).Pointer(), field.Name)
		recorded[name] = true
	}
	assert.Len(t, recorded, len(r.objects))
	assert.PanicsWithValue(t, `graphql: type "Block" defined twice`,
		func() { r.newObject(graphql.ObjectConfig{Name: "Block"}) })
}

func TestAddTypeFieldAfterBuildPanics(t *testing.T) {
	store, _ := registryStore()
	b := NewSchemaBuilder(store, zap.NewNop()).WithModules(nil)
	e := &Extension{b: b}
	_, err := b.Build()
	require.NoError(t, err)
	assert.PanicsWithValue(t, `graphql: field "Block.extra" added after the schema was built`,
		func() { e.AddTypeField("Block", "extra", constantField("a")) })
}

// A schema of extensions alone (indexer.mode: declared) does not reach the
// core types; adding to one is not an error.
func TestAddTypeFieldWithoutCoreModules(t *testing.T) {
	store, _ := registryStore()
	b := NewSchemaBuilder(store, zap.NewNop())
	(&Extension{b: b}).AddTypeField("Block", "extra", constantField("a"))
	s, err := b.Build()
	require.NoError(t, err)
	schema := s.Schema()
	assert.Nil(t, schema.Type("Block"))
}

// Schemas are built and queried concurrently: nothing they share may be
// written after the package is initialised (run with -race).
func TestSchemasBuildAndServeConcurrently(t *testing.T) {
	store, _ := registryStore()
	const query = `{
		block(number: "1") { extra transactions { type } }
		blocks(pagination: {limit: 1}) { nodes { extra } pageInfo { hasNextPage } }
		__schema { types { kind name fields { name args { name type { name } } } inputFields { name } enumValues { name } } }
	}`
	const enumQuery = `{ tokenCount(standard: ERC20) }`
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			b := NewSchemaBuilder(store, zap.NewNop()).WithModules(nil).
				WithRPCProxyQueries().WithNotificationQueries().WithDynamicContractQueries()
			(&Extension{b: b}).AddTypeField("Block", "extra", constantField(fmt.Sprint(i)))
			s, err := b.Build()
			if !assert.NoError(t, err) {
				return
			}
			res := queryRegistry(s.Schema(), query)
			assert.Empty(t, res.Errors)
			queryRegistry(s.Schema(), enumQuery)
		}()
	}
	close(start)
	wg.Wait()
}
