package graphql

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"

	"github.com/graphql-go/graphql"
	"github.com/graphql-go/graphql/language/ast"

	"github.com/0xmhha/indexer-go/internal/constants"
	"github.com/0xmhha/indexer-go/pkg/core/port"
)

// Limits bound what one GraphQL request may ask for; a request over a
// limit is refused before any resolver runs (api.graphql.max_depth,
// api.graphql.max_complexity). 0 turns a limit off.
type Limits struct {
	// MaxDepth is the deepest field nesting allowed.
	MaxDepth int
	// MaxComplexity is the highest complexity allowed (see QueryCost).
	MaxComplexity int
	// MaxOffset is the largest list offset allowed (api.max_offset).
	MaxOffset int
}

func (l Limits) enabled() bool { return l.MaxDepth > 0 || l.MaxComplexity > 0 || l.MaxOffset > 0 }

// maxListMultiplier caps the page size QueryCost reads from an argument.
const maxListMultiplier = 1000

// QueryCost returns the depth and the complexity of the costliest operation
// of doc.
//
// Depth counts nested fields (fragments add none). Complexity counts every
// field a request may resolve: a field costs 1 plus its selections, and the
// selections of a field asking for a page (a pagination: {limit} argument,
// or a limit or first argument) count once per row of the page. A request
// for 100 blocks with 3 fields each costs 1 + 100 * 3 = 301. variables
// gives the values of page sizes passed as variables.
func QueryCost(doc *ast.Document, variables map[string]interface{}) (depth, complexity int) {
	return queryCost(nil, doc, variables)
}

// QueryCostForSchema is QueryCost for a document that runs against schema.
// It also knows which fields take a page: a page field that omits its limit
// is charged the page size its resolver returns by default (pageDefaults,
// else constants.DefaultPaginationLimit), as QueryCost charges 1 row for it.
// A field the schema cannot type (undefined, or below one) keeps a
// multiplier of 1.
func QueryCostForSchema(schema *graphql.Schema, doc *ast.Document, variables map[string]interface{}) (depth, complexity int) {
	return queryCost(schema, doc, variables)
}

func queryCost(schema *graphql.Schema, doc *ast.Document, variables map[string]interface{}) (depth, complexity int) {
	c := costWalker{
		schema:    schema,
		fragments: map[string]*ast.FragmentDefinition{},
		active:    map[string]bool{},
		memo:      map[string]fragmentCost{},
		variables: variables,
	}
	for _, def := range doc.Definitions {
		if f, ok := def.(*ast.FragmentDefinition); ok && f.Name != nil {
			c.fragments[f.Name.Value] = f
		}
	}
	for _, def := range doc.Definitions {
		if op, ok := def.(*ast.OperationDefinition); ok {
			// A variable the request omits (or sends as null) takes the default
			// of its definition, as the executor applies it. The defaults differ
			// per operation, so fragment costs are not shared between operations.
			c.variables = withVariableDefaults(variables, op.VariableDefinitions)
			clear(c.memo)
			d, n := c.selections(op.SelectionSet, c.rootType(op.Operation))
			depth, complexity = max(depth, d), max(complexity, n)
		}
	}
	return depth, complexity
}

// withVariableDefaults returns variables with the default value of each
// definition whose variable the request leaves out or sends as null. Only
// integers and objects are read, the shapes a page size takes. The request's
// own map is not changed.
func withVariableDefaults(variables map[string]interface{}, defs []*ast.VariableDefinition) map[string]interface{} {
	out, copied := variables, false
	for _, d := range defs {
		if d.Variable == nil || d.Variable.Name == nil || d.DefaultValue == nil {
			continue
		}
		name := d.Variable.Name.Value
		if v, given := variables[name]; given && v != nil {
			continue
		}
		v, ok := literalValue(d.DefaultValue)
		if !ok {
			continue
		}
		if !copied {
			out = make(map[string]interface{}, len(variables)+len(defs))
			for k, v := range variables {
				out[k] = v
			}
			copied = true
		}
		out[name] = v
	}
	return out
}

// literalValue converts a literal AST value to the Go value the variable would
// carry in a request: float64 for integers, a map for objects.
func literalValue(v ast.Value) (interface{}, bool) {
	switch x := v.(type) {
	case *ast.IntValue:
		var n float64
		if _, err := fmt.Sscan(x.Value, &n); err != nil {
			return nil, false
		}
		return n, true
	case *ast.StringValue:
		return x.Value, true // read like a variable sent as a string
	case *ast.ObjectValue:
		m := make(map[string]interface{}, len(x.Fields))
		for _, f := range x.Fields {
			if f.Name == nil {
				continue
			}
			if fv, ok := literalValue(f.Value); ok {
				m[f.Name.Value] = fv
			}
		}
		return m, true
	}
	return nil, false
}

// fragmentCost is the cost of one fragment's selections. It does not depend
// on where the fragment is spread: the page multiplier of the enclosing field
// is applied by the caller.
type fragmentCost struct{ depth, complexity int }

type costWalker struct {
	schema    *graphql.Schema // nil: no field is typed, no default page applies
	fragments map[string]*ast.FragmentDefinition
	active    map[string]bool         // fragments being expanded
	memo      map[string]fragmentCost // finished fragments, so a shared fragment is walked once
	cyclic    bool                    // a cycle was met; validation refuses the document
	variables map[string]interface{}
}

// rootType returns the schema's root object of an operation, or nil.
func (c *costWalker) rootType(op string) graphql.Type {
	if c.schema == nil {
		return nil
	}
	var root *graphql.Object
	switch op {
	case ast.OperationTypeMutation:
		root = c.schema.MutationType()
	case ast.OperationTypeSubscription:
		root = c.schema.SubscriptionType()
	default:
		root = c.schema.QueryType()
	}
	if root == nil {
		return nil // a nil *graphql.Object must not become a non-nil Type
	}
	return root
}

// fieldDefinition returns the definition of the field name selected on
// parent, or nil when parent is unknown or has no such field.
func fieldDefinition(parent graphql.Type, name string) *graphql.FieldDefinition {
	switch t := graphql.GetNamed(parent).(type) {
	case *graphql.Object:
		return t.Fields()[name]
	case *graphql.Interface:
		return t.Fields()[name]
	}
	return nil
}

// selections costs set, whose fields are selected on parent (nil: unknown).
func (c *costWalker) selections(set *ast.SelectionSet, parent graphql.Type) (depth, complexity int) {
	if set == nil {
		return 0, 0
	}
	for _, sel := range set.Selections {
		var d, n int
		switch s := sel.(type) {
		case *ast.Field:
			def := fieldDefinition(parent, s.Name.Value)
			var child graphql.Type
			if def != nil {
				child = def.Type
			}
			d, n = c.selections(s.SelectionSet, child)
			d++
			n = saturatingAdd(1, saturatingMul(c.pageSize(s, def), n))
		case *ast.InlineFragment:
			d, n = c.selections(s.SelectionSet, c.conditionType(s.TypeCondition, parent))
		case *ast.FragmentSpread:
			name := s.Name.Value
			f, ok := c.fragments[name]
			if !ok || c.cyclic {
				continue
			}
			if c.active[name] {
				// Cycles are left to validation. Stop expanding so a
				// cyclic document cannot be walked exponentially.
				c.cyclic = true
				continue
			}
			if m, done := c.memo[name]; done {
				d, n = m.depth, m.complexity
				break
			}
			c.active[name] = true
			d, n = c.selections(f.SelectionSet, c.conditionType(f.TypeCondition, nil))
			delete(c.active, name)
			if !c.cyclic {
				// A result cut short by a cycle is not the fragment's cost.
				c.memo[name] = fragmentCost{d, n}
			}
		}
		depth = max(depth, d)
		complexity = saturatingAdd(complexity, n)
	}
	return depth, complexity
}

// conditionType returns the type named by a type condition, else fallback
// (an inline fragment without a condition keeps its parent). A name the
// schema does not know yields nil: nothing below it can be typed.
func (c *costWalker) conditionType(cond *ast.Named, fallback graphql.Type) graphql.Type {
	if cond == nil || cond.Name == nil {
		return fallback
	}
	if c.schema == nil {
		return nil
	}
	if t := c.schema.Type(cond.Name.Value); t != nil {
		return t
	}
	return nil
}

// pageSize returns how many rows field asks for: the limit of its
// pagination argument, or its limit or first argument. Without one it is the
// resolver's default page when def declares such an argument, else 1.
func (c *costWalker) pageSize(field *ast.Field, def *graphql.FieldDefinition) int {
	for _, arg := range field.Arguments {
		switch arg.Name.Value {
		case "limit", "first":
			if n, ok := c.intValue(arg.Value); ok {
				return callRangePageSize(field, c.explicitPage(n, field, def))
			}
		case "pagination":
			if n, ok := c.objectField(arg.Value, "limit"); ok {
				return callRangePageSize(field, c.explicitPage(n, field, def))
			}
		}
	}
	return callRangePageSize(field, defaultPageSize(field.Name.Value, def))
}

// explicitPage is the page size of a limit n the request gives. Resolvers read
// a limit of 0 or less as "not given" (or, for the token lists, as "all"), so
// it costs the field's default page, never 1 row.
func (c *costWalker) explicitPage(n int, field *ast.Field, def *graphql.FieldDefinition) int {
	if n <= 0 {
		return defaultPageSize(field.Name.Value, def)
	}
	return clampPage(n)
}

// defaultListMultiplier is the page size of a field that omits its limit:
// what parsePaginationParams and the limit resolvers return by default.
const defaultListMultiplier = constants.DefaultPaginationLimit

// pageDefaults lists fields whose resolver default differs from
// defaultListMultiplier (field name -> rows). Each entry names its source.
var pageDefaults = map[string]int{
	"tokens":                tokenListDefaultLimit,
	"tokenHolders":          tokenListDefaultLimit,
	"reorgs":                reorgsDefaultLimit,
	"dynamicContractEvents": dynamicContractEventsDefaultLimit,
}

// Page defaults of resolvers that do not use parsePaginationParams. The
// resolvers and pageDefaults share these, so one cannot change without the other
// (TestPageDefaultsMatchResolvers).
const (
	// tokenListDefaultLimit: parseTokenPagination (resolvers_token.go), used by tokens and tokenHolders.
	tokenListDefaultLimit = 20
	// reorgsDefaultLimit: resolveReorgs (resolvers_reorg.go).
	reorgsDefaultLimit = 20
	// dynamicContractEventsDefaultLimit: resolveDynamicContractEvents (resolvers_dynamic_contract.go).
	dynamicContractEventsDefaultLimit = 100
)

// defaultPageSize returns the rows an omitted limit returns for a field, or 1
// when the field takes no page argument or is untyped (def == nil).
func defaultPageSize(name string, def *graphql.FieldDefinition) int {
	if def == nil {
		return 1
	}
	for _, a := range def.Args {
		switch a.PrivateName {
		case "limit", "first", "pagination":
			if n, ok := a.DefaultValue.(int); ok && n > 0 {
				return clampPage(n) // the schema states the default itself
			}
			if n, ok := pageDefaults[name]; ok {
				return n
			}
			return defaultListMultiplier
		}
	}
	return 1
}

// Range responses include up to 128 coverage entries independently of the
// call limit. Charge the larger bound, including an omitted/default limit.
func callRangePageSize(field *ast.Field, n int) int {
	if field.Name.Value == "executionCalls" {
		return max(n, 128)
	}
	return n
}

func clampPage(n int) int { return min(max(n, 1), maxListMultiplier) }

// objectField returns the integer field name of an object value given
// inline or as a variable.
func (c *costWalker) objectField(v ast.Value, name string) (int, bool) {
	switch o := v.(type) {
	case *ast.ObjectValue:
		for _, f := range o.Fields {
			if f.Name.Value == name {
				return c.intValue(f.Value)
			}
		}
	case *ast.Variable:
		if m, ok := c.variables[o.Name.Value].(map[string]interface{}); ok {
			return number(m[name])
		}
	}
	return 0, false
}

func (c *costWalker) intValue(v ast.Value) (int, bool) {
	switch x := v.(type) {
	case *ast.IntValue:
		var n int
		if _, err := fmt.Sscan(x.Value, &n); err == nil {
			return n, true
		}
		return maxListMultiplier, true // too large to read
	case *ast.Variable:
		return number(c.variables[x.Name.Value])
	}
	return 0, false
}

// number reads a variable value as the executor does: graphql.Int.ParseValue
// accepts a number, a numeric string ("1000", "1e3") and a bool, and the
// resolver then reads that integer. A value it refuses (the executor refuses it
// too) is not read. A value over maxListMultiplier is cut to it.
func number(v interface{}) (int, bool) {
	if n, ok := v.(json.Number); ok {
		v = n.String()
	}
	n, ok := graphql.Int.ParseValue(v).(int)
	if !ok {
		if f, isFloat := v.(float64); isFloat && f > maxListMultiplier {
			return maxListMultiplier, true // beyond Int; the executor refuses it, and the cost stays high
		}
		return 0, false
	}
	return min(n, maxListMultiplier), true
}

func saturatingAdd(a, b int) int {
	if a > math.MaxInt32-b {
		return math.MaxInt32
	}
	return a + b
}

func saturatingMul(a, b int) int {
	if a != 0 && b > math.MaxInt32/a {
		return math.MaxInt32
	}
	return a * b
}

// limitError is the GraphQL error of a request over a limit.
type limitError struct {
	Message    string                 `json:"message"`
	Extensions map[string]interface{} `json:"extensions"`
}

// checkDocumentLimits reuses the exact document and variables subsequently
// passed to standard validation/execution. It never rereads or reparses input.
func (h *Handler) checkDocumentLimits(doc *ast.Document, variables map[string]interface{}) *limitError {
	depth, complexity := QueryCostForSchema(&h.schema.schema, doc, variables)
	switch {
	case h.limits.MaxDepth > 0 && depth > h.limits.MaxDepth:
		return &limitError{
			Message:    fmt.Sprintf("query depth %d exceeds the limit %d", depth, h.limits.MaxDepth),
			Extensions: map[string]interface{}{"code": "QUERY_TOO_DEEP", "depth": depth, "limit": h.limits.MaxDepth},
		}
	case h.limits.MaxComplexity > 0 && complexity > h.limits.MaxComplexity:
		return &limitError{
			Message:    fmt.Sprintf("query complexity %d exceeds the limit %d", complexity, h.limits.MaxComplexity),
			Extensions: map[string]interface{}{"code": "QUERY_TOO_COMPLEX", "complexity": complexity, "limit": h.limits.MaxComplexity},
		}
	}
	var tooLarge *port.OffsetTooLargeError
	if err := checkDocumentOffset(doc, variables, h.limits.MaxOffset); errors.As(err, &tooLarge) {
		return &limitError{
			Message:    tooLarge.Error(),
			Extensions: map[string]interface{}{"code": "OFFSET_TOO_LARGE", "offset": tooLarge.Given(), "limit": tooLarge.Max},
		}
	}
	return nil
}
