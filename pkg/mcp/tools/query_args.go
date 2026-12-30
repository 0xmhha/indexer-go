package tools

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"math/big"
	"slices"
	"strconv"
	"strings"

	"github.com/ethereum/go-ethereum/common/hexutil"

	"github.com/0xmhha/indexer-go/pkg/mcp"
	"github.com/0xmhha/indexer-go/pkg/query"
)

// The bounds of a query of an agent, within those of query.
const (
	maxQueryRows     = 100
	defaultQueryRows = 20
	// maxQuerySelect leaves room for the columns read besides the selected
	// ones: the order columns and the block of a row.
	maxQuerySelect = query.MaxSelect - query.MaxOrder - 1
)

// The bounds of the texts of a query.
const (
	maxNameLength = 63
	// maxDecimalLength holds a sign and a number of 256 bits.
	maxDecimalLength = 79
	maxNumberBits    = 256
	// maxExactNumber is the largest JSON number no sender rounds another one
	// to.
	maxExactNumber = 1<<53 - 1
	// echoLength is how much of a refused text its refusal repeats.
	echoLength = 40
)

// plainInteger says what the check asks of a JSON integer beyond the schema.
const plainInteger = "An integer is written without a fraction or an exponent."

var operators = []query.Operator{query.OpEqual, query.OpAtLeast, query.OpAtMost, query.OpIn, query.OpIsNull, query.OpIsNotNull}

// argumentError refuses the arguments of a query; its text says which one.
type argumentError struct{ reason string }

func (e *argumentError) Error() string { return e.reason }

// Unwrap says what kind of refusal it is.
func (e *argumentError) Unwrap() error { return mcp.ErrInvalidArguments }

func refuseArgument(path, format string, args ...any) error {
	reason := fmt.Sprintf(format, args...)
	if path != "" {
		reason = path + ": " + reason
	}
	return &argumentError{reason: reason}
}

// echo is the beginning of a refused text, in printable ASCII.
func echo(text string) string {
	if len(text) > echoLength {
		text = text[:echoLength]
	}
	return strconv.QuoteToASCII(text)
}

// queryArguments reads the arguments of indexer_query_relational, which
// describe a query.Spec. Every name is looked up in the published catalog, so
// that no text of the caller goes further than this.
type queryArguments struct {
	catalog *query.Catalog
	view    published
}

var _ mcp.Arguments = queryArguments{}

// queryRequest is a checked query.
type queryRequest struct {
	// spec is what the store is asked: the caller's query with the order
	// columns and the block of a row selected besides.
	spec     query.Spec
	compiled query.Query
	// columns is how many of the selected columns are the caller's.
	columns int
	// order holds the place of each order column in a row.
	order []int
	// block is the place of the block of a row, -1 when the tables have none.
	block int
	// used are the columns the caller named anywhere.
	used []query.Ref
}

// JSONSchema implements mcp.Arguments.
func (a queryArguments) JSONSchema() json.RawMessage {
	var tables, joins []string
	for _, t := range a.view.tables {
		tables = append(tables, t.Name)
	}
	for _, j := range a.view.joins {
		joins = append(joins, j.Name)
	}
	type object = map[string]any
	closed := func(properties object, required ...string) object {
		return object{"type": "object", "properties": properties, "required": required, "additionalProperties": false}
	}
	list := func(items any, low, high int, description string) object {
		return object{"type": "array", "items": items, "minItems": low, "maxItems": high, "description": description}
	}
	column := object{"$ref": "#/$defs/column"}
	filter := object{"$ref": "#/$defs/filter"}
	schema := closed(object{
		"from":     object{"type": "string", "enum": tables, "description": "Table the query starts at."},
		"joins":    list(object{"type": "string", "enum": joins}, 0, query.MaxTables-1, "Each adds one table."),
		"select":   list(column, 1, maxQuerySelect, "Columns of a row, in this order."),
		"filters":  list(filter, 0, query.MaxFilters, "All must hold."),
		"any_of":   list(filter, 0, query.MaxFilters, "At least one must hold. With filters at most "+strconv.Itoa(query.MaxFilters)+"."),
		"order_by": list(closed(object{"column": column, "descending": object{"type": "boolean"}}, "column"), 1, query.MaxOrder, "Ends in a unique key of the rows. No nullable column."),
		"limit":    object{"type": "integer", "minimum": 1, "maximum": maxQueryRows, "description": "Rows of a page, " + strconv.Itoa(defaultQueryRows) + " without it. " + plainInteger},
		"cursor":   object{"type": "string", "maxLength": query.MaxCursorLength, "description": "next_cursor of the same query."},
	}, "from", "select", "order_by")
	schema["$defs"] = object{
		"column": closed(object{
			"table":  object{"type": "string", "enum": tables},
			"column": object{"type": "string", "maxLength": maxNameLength},
		}, "table", "column"),
		"filter": closed(object{
			"column": column,
			"op":     object{"type": "string", "enum": operators},
			"values": list(object{"type": []string{"integer", "string", "boolean"}}, 0, query.MaxInValues,
				"One value, up to "+strconv.Itoa(query.MaxInValues)+" for in, none for is_null and is_not_null. "+
					"bigint and integer: an integer or a decimal string; numeric: a decimal string; bytes: 0x hex; bool: a boolean. "+
					plainInteger),
		}, "column", "op"),
	}
	// Maps, strings and integers always encode.
	raw, _ := json.Marshal(schema)
	return raw
}

// Check implements mcp.Arguments.
func (a queryArguments) Check(raw json.RawMessage) error {
	_, err := a.read(raw)
	return err
}

// read reads and checks the arguments.
func (a queryArguments) read(raw json.RawMessage) (queryRequest, error) {
	var none queryRequest
	value, err := mcp.DecodeStrict(raw)
	if err != nil {
		return none, refuseArgument("", "%s", err)
	}
	o, err := objectOf("", value, "from", "joins", "select", "filters", "any_of", "order_by", "limit", "cursor")
	if err != nil {
		return none, err
	}
	spec, err := a.spec(o)
	if err != nil {
		return none, err
	}
	return a.request(spec)
}

// spec reads the query the arguments describe.
func (a queryArguments) spec(o map[string]any) (query.Spec, error) {
	spec := query.Spec{Limit: defaultQueryRows}
	root, ok := o["from"].(string)
	if !ok {
		return spec, refuseArgument("from", "a table name is required")
	}
	if _, known := a.view.table(root); !known {
		return spec, refuseArgument("from", "unknown table %s", echo(root))
	}
	spec.Root = root

	joins, err := arrayOf("joins", o, "joins", query.MaxTables-1)
	if err != nil {
		return spec, err
	}
	for i, v := range joins {
		name, ok := v.(string)
		if !ok || !a.view.hasJoin(name) {
			return spec, refuseArgument(at("joins", i), "unknown join %s", echo(name))
		}
		spec.Joins = append(spec.Joins, name)
	}

	selected, err := arrayOf("select", o, "select", maxQuerySelect)
	if err != nil {
		return spec, err
	}
	for i, v := range selected {
		ref, _, err := a.column(at("select", i), v)
		if err != nil {
			return spec, err
		}
		spec.Select = append(spec.Select, ref)
	}

	if spec.Filters, err = a.filters(o, "filters"); err != nil {
		return spec, err
	}
	if spec.AnyOf, err = a.filters(o, "any_of"); err != nil {
		return spec, err
	}

	order, err := arrayOf("order_by", o, "order_by", query.MaxOrder)
	if err != nil {
		return spec, err
	}
	for i, v := range order {
		path := at("order_by", i)
		item, err := objectOf(path, v, "column", "descending")
		if err != nil {
			return spec, err
		}
		ref, _, err := a.column(path+".column", item["column"])
		if err != nil {
			return spec, err
		}
		descending, ok := item["descending"].(bool)
		if _, given := item["descending"]; given && !ok {
			return spec, refuseArgument(path+".descending", "must be a boolean")
		}
		spec.OrderBy = append(spec.OrderBy, query.Order{Column: ref, Descending: descending})
	}

	if v, given := o["limit"]; given {
		n, ok := v.(json.Number)
		limit, err := strconv.Atoi(n.String())
		if !ok || err != nil || limit < 1 || limit > maxQueryRows {
			return spec, refuseArgument("limit", "must be an integer from 1 to %d", maxQueryRows)
		}
		spec.Limit = limit
	}
	if v, given := o["cursor"]; given {
		cursor, ok := v.(string)
		if !ok || len(cursor) > query.MaxCursorLength {
			return spec, refuseArgument("cursor", "must be a next_cursor of this query")
		}
		spec.After = cursor
	}
	return spec, nil
}

// request checks the whole query against the catalog and adds the columns
// that are read besides the selected ones.
func (a queryArguments) request(spec query.Spec) (queryRequest, error) {
	var none queryRequest
	// The query as the caller wrote it, so that it names no column of a table
	// that is only added below.
	first := spec
	first.After = ""
	if _, err := a.catalog.Compile(first); err != nil {
		return none, refuseArgument("", "%s", err)
	}

	out := queryRequest{columns: len(spec.Select), block: -1, used: slices.Clone(spec.Select)}
	for _, f := range slices.Concat(spec.Filters, spec.AnyOf) {
		out.used = append(out.used, f.Column)
	}
	place := func(ref query.Ref) int {
		if i := slices.Index(spec.Select, ref); i >= 0 {
			return i
		}
		spec.Select = append(spec.Select, ref)
		return len(spec.Select) - 1
	}
	spec.Select = slices.Clone(spec.Select)
	for _, o := range spec.OrderBy {
		out.used = append(out.used, o.Column)
		out.order = append(out.order, place(o.Column))
	}
	// The address index holds no block; its transaction does.
	if spec.Root == "address_transactions" && len(spec.Joins) == 0 && a.view.hasJoin("address_transaction") {
		spec.Joins = []string{"address_transaction"}
	}
	if ref, ok := a.blockOf(spec); ok {
		out.block = place(ref)
	}

	compiled, err := a.catalog.Compile(spec)
	if errors.Is(err, query.ErrInvalidCursor) {
		return none, refuseArgument("cursor", "not a next_cursor of this query")
	}
	if err != nil {
		return none, refuseArgument("", "%s", err)
	}
	out.spec, out.compiled = spec, compiled
	return out, nil
}

// blockOf is a column of the query's tables that holds the block of a row.
func (a queryArguments) blockOf(spec query.Spec) (query.Ref, bool) {
	tables := []string{spec.Root}
	for _, name := range spec.Joins {
		for _, j := range a.view.joins {
			if j.Name == name {
				tables = append(tables, j.Left, j.Right)
			}
		}
	}
	for _, t := range tables {
		if ref, ok := a.view.blockColumn(t); ok {
			return ref, true
		}
	}
	return query.Ref{}, false
}

func (a queryArguments) column(path string, v any) (query.Ref, query.Column, error) {
	o, err := objectOf(path, v, "table", "column")
	if err != nil {
		return query.Ref{}, query.Column{}, err
	}
	table, tok := o["table"].(string)
	name, cok := o["column"].(string)
	if !tok || !cok {
		return query.Ref{}, query.Column{}, refuseArgument(path, "needs a table and a column")
	}
	ref := query.Ref{Table: table, Column: name}
	c, ok := a.view.column(ref)
	if !ok {
		return query.Ref{}, query.Column{}, refuseArgument(path, "unknown column %s of table %s", echo(name), echo(table))
	}
	return ref, c, nil
}

func (a queryArguments) filters(args map[string]any, name string) ([]query.Filter, error) {
	items, err := arrayOf(name, args, name, query.MaxFilters)
	if err != nil {
		return nil, err
	}
	var out []query.Filter
	for i, item := range items {
		path := at(name, i)
		o, err := objectOf(path, item, "column", "op", "values")
		if err != nil {
			return nil, err
		}
		ref, c, err := a.column(path+".column", o["column"])
		if err != nil {
			return nil, err
		}
		op, ok := o["op"].(string)
		if !ok || !slices.Contains(operators, query.Operator(op)) {
			return nil, refuseArgument(path+".op", "unknown operator %s", echo(op))
		}
		values, err := arrayOf(path+".values", o, "values", query.MaxInValues)
		if err != nil {
			return nil, err
		}
		f := query.Filter{Column: ref, Op: query.Operator(op)}
		for k, raw := range values {
			value, err := columnValue(c.Kind, raw)
			if err != nil {
				return nil, refuseArgument(at(path+".values", k), "%s", err)
			}
			f.Values = append(f.Values, value)
		}
		out = append(out, f)
	}
	return out, nil
}

// columnValue reads a value of a column of kind; the error says what the
// column takes.
func columnValue(kind query.Kind, v any) (query.Value, error) {
	var none query.Value
	text, isText := v.(string)
	switch kind {
	case query.KindBigint, query.KindInteger:
		if n, ok := v.(json.Number); ok {
			i, err := strconv.ParseInt(n.String(), 10, 64)
			if err != nil || i > maxExactNumber || i < -maxExactNumber {
				return none, errors.New("must be an integer; give one of 2^53 or more as a decimal string")
			}
			text, isText = n.String(), true
		}
		low, high := int64(math.MinInt64), int64(math.MaxInt64)
		if kind == query.KindInteger {
			low, high = math.MinInt32, math.MaxInt32
		}
		n, ok := decimal(text)
		if !isText || !ok || !n.IsInt64() || n.Int64() < low || n.Int64() > high {
			return none, fmt.Errorf("must be an integer from %d to %d", low, high)
		}
		return query.Int(n.Int64()), nil
	case query.KindNumeric:
		n, ok := decimal(text)
		if !isText || !ok || n.BitLen() > maxNumberBits {
			return none, errors.New("must be a decimal string of at most 256 bits")
		}
		return query.Numeric(n), nil
	case query.KindBytes:
		// Two digits a byte and the prefix; the length is checked first.
		if isText && len(text) <= 2+2*query.MaxBytesValue {
			if data, err := hexutil.Decode(text); err == nil {
				return query.Bytes(data), nil
			}
		}
		return none, fmt.Errorf("must be 0x hex of at most %d bytes", query.MaxBytesValue)
	case query.KindBool:
		if b, ok := v.(bool); ok {
			return query.Bool(b), nil
		}
		return none, errors.New("must be a boolean")
	}
	return none, errors.New("the column takes no value")
}

// decimal reads an integer written with digits and at most a minus sign.
func decimal(text string) (*big.Int, bool) {
	digits := strings.TrimPrefix(text, "-")
	if digits == "" || len(text) > maxDecimalLength || strings.Trim(digits, "0123456789") != "" {
		return nil, false
	}
	return new(big.Int).SetString(text, 10)
}

func at(path string, i int) string { return path + "[" + strconv.Itoa(i) + "]" }

// objectOf is v as an object with no property besides names.
func objectOf(path string, v any, names ...string) (map[string]any, error) {
	o, ok := v.(map[string]any)
	if !ok {
		return nil, refuseArgument(path, "must be an object with %s", strings.Join(names, ", "))
	}
	var unknown []string
	for name := range o {
		if !slices.Contains(names, name) {
			unknown = append(unknown, name)
		}
	}
	if len(unknown) > 0 {
		// The same arguments are refused for the same reason.
		return nil, refuseArgument(path, "unknown property %s", echo(slices.Min(unknown)))
	}
	return o, nil
}

// arrayOf is the property name of o as an array of at most most items; nil
// when it is absent. A null is not absent.
func arrayOf(path string, o map[string]any, name string, most int) ([]any, error) {
	v, given := o[name]
	if !given {
		return nil, nil
	}
	a, ok := v.([]any)
	if !ok || len(a) > most {
		return nil, refuseArgument(path, "must be an array of at most %d items", most)
	}
	return a, nil
}
