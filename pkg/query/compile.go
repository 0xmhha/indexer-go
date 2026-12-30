package query

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// ErrInvalidSpec is returned for a Spec the catalog does not allow.
var ErrInvalidSpec = errors.New("query: invalid query")

// Output is one column of a compiled query's rows.
type Output struct {
	Ref      Ref
	Kind     Kind
	Nullable bool
}

// Query is a compiled Spec. A row holds the values of Columns followed by the
// values of Keys, in this order; numeric columns are read as their decimal
// text.
type Query struct {
	SQL  string
	Args []any
	// Columns are the selected columns.
	Columns []Output
	// Keys are the order columns, from which Cursor makes a cursor.
	Keys []Output
	// Limit is the page size. SQL reads one row more: a row past Limit means
	// there is a next page, and is not part of this one.
	Limit int
	shape shape
}

// fragment is a piece of SQL text. Run-time strings become fragments only in
// quoteIdentifier and bind.
type fragment string

// quoteIdentifier quotes a catalog name, which holds no quote.
func quoteIdentifier(name identifier) fragment { return fragment(`"` + string(name) + `"`) }

type builder struct {
	text strings.Builder
	args []any
}

func (b *builder) write(parts ...fragment) {
	for _, p := range parts {
		b.text.WriteString(string(p))
	}
}

// bind adds an argument and returns its placeholder.
func (b *builder) bind(v any) fragment {
	b.args = append(b.args, v)
	return fragment("$" + strconv.Itoa(len(b.args)))
}

// list writes the separator of a list before every item but the first.
func (b *builder) list(i int, separator fragment) {
	if i > 0 {
		b.write(separator)
	}
}

// column is a resolved reference.
type column struct {
	tableColumn
	ref   Ref
	table *table
}

// write writes the column, qualified with its table's name, which every
// table is aliased to.
func (c column) write(b *builder) {
	b.write(quoteIdentifier(c.table.name), ".", quoteIdentifier(c.id))
}

func (c column) output() Output { return Output{Ref: c.ref, Kind: c.Kind, Nullable: c.Nullable} }

// cast is what a placeholder compared with the column needs: numeric values
// are bound as text.
func (c column) cast() fragment {
	if c.Kind == KindNumeric {
		return "::numeric"
	}
	return ""
}

type compiledFilter struct {
	column column
	op     Operator
	args   []any
}

type orderColumn struct {
	column
	descending bool
}

// plan is a checked Spec.
type plan struct {
	root    *table
	tables  map[string]*table
	joins   []*join
	added   []*table // the table each join adds
	selects []column
	filters []compiledFilter
	anyOf   []compiledFilter
	order   []orderColumn
}

// Compile checks spec against the catalog and returns its SQL. A table with a
// view is read through it, so rows that are not published yet stay hidden; a
// database that never ran execution mode shows every row through its views.
// Compile returns
// ErrInvalidSpec for a spec the catalog does not allow and
// ErrInvalidCursor for a cursor of another spec.
func (c *Catalog) Compile(spec Spec) (Query, error) {
	if c == nil {
		return Query{}, fmt.Errorf("%w: no catalog", ErrInvalidSpec)
	}
	if spec.Limit < 1 || spec.Limit > MaxLimit {
		return Query{}, fmt.Errorf("%w: limit %d is not in 1..%d", ErrInvalidSpec, spec.Limit, MaxLimit)
	}
	p, err := c.check(spec)
	if err != nil {
		return Query{}, err
	}
	q := Query{Limit: spec.Limit, shape: p.shape(spec)}
	after, err := decodeCursor(spec.After, q.shape, p.order)
	if err != nil {
		return Query{}, err
	}

	b := &builder{}
	b.write("SELECT ")
	n := 0
	selected := func(col column) {
		b.list(n, ", ")
		n++
		col.write(b)
		if col.Kind == KindNumeric || col.Kind == KindJSON {
			b.write("::text")
		}
	}
	for _, col := range p.selects {
		selected(col)
		q.Columns = append(q.Columns, col.output())
	}
	for _, o := range p.order {
		selected(o.column)
		q.Keys = append(q.Keys, o.output())
	}
	from := func(t *table) {
		relation := t.name
		if t.view != "" {
			relation = t.view
		}
		b.write(quoteIdentifier(relation), " AS ", quoteIdentifier(t.name))
	}
	b.write(" FROM ")
	from(p.root)
	for i, j := range p.joins {
		b.write(" JOIN ")
		from(p.added[i])
		b.write(" ON ")
		for k, pair := range j.on {
			b.list(k, " AND ")
			column{tableColumn: pair[0], table: j.left}.write(b)
			b.write(" = ")
			column{tableColumn: pair[1], table: j.right}.write(b)
		}
	}
	where := 0
	condition := func() {
		if where == 0 {
			b.write(" WHERE ")
		} else {
			b.write(" AND ")
		}
		where++
	}
	for _, f := range p.filters {
		condition()
		writeFilter(b, f)
	}
	if len(p.anyOf) > 0 {
		condition()
		b.write("(")
		for i, f := range p.anyOf {
			b.list(i, " OR ")
			writeFilter(b, f)
		}
		b.write(")")
	}
	if after != nil {
		condition()
		writeKeyset(b, p.order, after)
	}
	b.write(" ORDER BY ")
	for i, o := range p.order {
		b.list(i, ", ")
		o.write(b)
		if o.descending {
			b.write(" DESC")
		}
	}
	b.write(" LIMIT ", b.bind(int64(spec.Limit)+1))
	q.SQL, q.Args = b.text.String(), b.args
	return q, nil
}

func writeFilter(b *builder, f compiledFilter) {
	f.column.write(b)
	compare := func(op fragment) { b.write(op, b.bind(f.args[0]), f.column.cast()) }
	switch f.op {
	case OpEqual:
		compare(" = ")
	case OpAtLeast:
		compare(" >= ")
	case OpAtMost:
		compare(" <= ")
	case OpIn:
		b.write(" IN (")
		for i, v := range f.args {
			b.list(i, ", ")
			b.write(b.bind(v), f.column.cast())
		}
		b.write(")")
	case OpIsNull:
		b.write(" IS NULL")
	case OpIsNotNull:
		b.write(" IS NOT NULL")
	}
}

// writeKeyset writes the condition of the rows after the key values in the
// order of the columns, each ascending or descending on its own:
//
//	k1 >= v1 AND (k1 > v1 OR (k1 = v1 AND k2 > v2) OR ...)
//
// with <= and < for a descending column. The first comparison repeats part of
// the rest, to give an index on k1 a bound. Order columns are never null, so
// no comparison is unknown.
func writeKeyset(b *builder, order []orderColumn, after []any) {
	bound := make([]fragment, len(order))
	for i, v := range after {
		bound[i] = b.bind(v)
	}
	compare := func(i int, op fragment) {
		order[i].write(b)
		b.write(op, bound[i], order[i].cast())
	}
	past := func(i int) fragment {
		if order[i].descending {
			return " < "
		}
		return " > "
	}
	if len(order) == 1 {
		compare(0, past(0))
		return
	}
	if order[0].descending {
		compare(0, " <= ")
	} else {
		compare(0, " >= ")
	}
	b.write(" AND (")
	compare(0, past(0))
	for i := 1; i < len(order); i++ {
		b.write(" OR (")
		for j := range i {
			compare(j, " = ")
			b.write(" AND ")
		}
		compare(i, past(i))
		b.write(")")
	}
	b.write(")")
}

// check resolves the names of spec and checks everything but its cursor.
func (c *Catalog) check(spec Spec) (*plan, error) {
	root := c.tables[spec.Root]
	if root == nil {
		return nil, fmt.Errorf("%w: unknown table %q", ErrInvalidSpec, spec.Root)
	}
	p := &plan{root: root, tables: map[string]*table{spec.Root: root}}
	for _, name := range spec.Joins {
		if err := p.join(c.joins[name], name); err != nil {
			return nil, err
		}
	}
	if len(spec.Select) == 0 || len(spec.Select) > MaxSelect {
		return nil, fmt.Errorf("%w: %d selected columns", ErrInvalidSpec, len(spec.Select))
	}
	for i, ref := range spec.Select {
		col, err := p.resolve(ref)
		if err != nil {
			return nil, err
		}
		if slices.Contains(spec.Select[:i], ref) {
			return nil, fmt.Errorf("%w: %q.%q selected twice", ErrInvalidSpec, ref.Table, ref.Column)
		}
		p.selects = append(p.selects, col)
	}
	if err := p.orderBy(spec.OrderBy); err != nil {
		return nil, err
	}
	if n := len(spec.Filters) + len(spec.AnyOf); n > MaxFilters {
		return nil, fmt.Errorf("%w: %d filters", ErrInvalidSpec, n)
	}
	var err error
	if p.filters, err = p.compileFilters(spec.Filters); err != nil {
		return nil, err
	}
	if p.anyOf, err = p.compileFilters(spec.AnyOf); err != nil {
		return nil, err
	}
	return p, nil
}

// join adds the table j reaches. A join of two tables already read would be
// a repeat or a cycle.
func (p *plan) join(j *join, name string) error {
	if j == nil {
		return fmt.Errorf("%w: unknown join %q", ErrInvalidSpec, name)
	}
	left, right := p.tables[j.left.def.Name] != nil, p.tables[j.right.def.Name] != nil
	if left == right {
		return fmt.Errorf("%w: join %q does not add one table to the query", ErrInvalidSpec, name)
	}
	added := j.right
	if right {
		added = j.left
	}
	if len(p.tables) == MaxTables {
		return fmt.Errorf("%w: more than %d tables", ErrInvalidSpec, MaxTables)
	}
	p.tables[added.def.Name] = added
	p.joins = append(p.joins, j)
	p.added = append(p.added, added)
	return nil
}

func (p *plan) resolve(ref Ref) (column, error) {
	if t := p.tables[ref.Table]; t != nil {
		if col, ok := t.columns[ref.Column]; ok {
			return column{tableColumn: col, ref: ref, table: t}, nil
		}
	}
	return column{}, fmt.Errorf("%w: unknown column %q.%q", ErrInvalidSpec, ref.Table, ref.Column)
}

func (p *plan) orderBy(order []Order) error {
	if len(order) == 0 || len(order) > MaxOrder {
		return fmt.Errorf("%w: %d order columns", ErrInvalidSpec, len(order))
	}
	for i, o := range order {
		col, err := p.resolve(o.Column)
		if err != nil {
			return err
		}
		if col.Nullable || col.Opaque {
			return fmt.Errorf("%w: cannot order by %q.%q", ErrInvalidSpec, o.Column.Table, o.Column.Column)
		}
		if slices.ContainsFunc(order[:i], func(prev Order) bool { return prev.Column == o.Column }) {
			return fmt.Errorf("%w: ordered by %q.%q twice", ErrInvalidSpec, o.Column.Table, o.Column.Column)
		}
		p.order = append(p.order, orderColumn{column: col, descending: o.Descending})
	}
	if !p.unique() {
		return fmt.Errorf("%w: the order does not end in a unique key of the rows", ErrInvalidSpec)
	}
	return nil
}

// unique reports whether the order ends in a unique key of a table whose row
// determines one row of every other table.
func (p *plan) unique() bool {
	for _, t := range p.tables {
		for _, key := range t.def.UniqueKeys {
			if len(key) > len(p.order) {
				continue
			}
			tail := p.order[len(p.order)-len(key):]
			if !slices.ContainsFunc(tail, func(o orderColumn) bool {
				return o.table != t || !slices.Contains(key, o.ref.Column)
			}) && p.determines(t) {
				return true
			}
		}
	}
	return false
}

// determines reports whether every table is reached from t through joins that
// match at most one row.
func (p *plan) determines(t *table) bool {
	reached := map[*table]bool{t: true}
	for range p.joins {
		for _, j := range p.joins {
			if reached[j.left] && j.oneRight {
				reached[j.right] = true
			}
			if reached[j.right] && j.oneLeft {
				reached[j.left] = true
			}
		}
	}
	return len(reached) == len(p.tables)
}

func (p *plan) compileFilters(filters []Filter) ([]compiledFilter, error) {
	out := make([]compiledFilter, 0, len(filters))
	for _, f := range filters {
		compiled, err := p.filter(f)
		if err != nil {
			return nil, err
		}
		out = append(out, compiled)
	}
	return out, nil
}

func (p *plan) filter(f Filter) (compiledFilter, error) {
	col, err := p.resolve(f.Column)
	if err != nil {
		return compiledFilter{}, err
	}
	refuse := func(why string) (compiledFilter, error) {
		return compiledFilter{}, fmt.Errorf("%w: filter on %q.%q: %s", ErrInvalidSpec, f.Column.Table, f.Column.Column, why)
	}
	if col.Opaque {
		return refuse("the column cannot be filtered")
	}
	low, high := 1, 1
	switch f.Op {
	case OpEqual:
	case OpAtLeast, OpAtMost:
		if col.Kind == KindBytes || col.Kind == KindBool {
			return refuse("the column has no range")
		}
	case OpIn:
		high = MaxInValues
	case OpIsNull, OpIsNotNull:
		low, high = 0, 0
		if !col.Nullable {
			return refuse("the column is never null")
		}
	default:
		return refuse("unknown operator")
	}
	if len(f.Values) < low || len(f.Values) > high {
		return refuse("wrong number of values")
	}
	out := compiledFilter{column: col, op: f.Op}
	for _, v := range f.Values {
		arg, ok := v.arg(col.Kind)
		if !ok {
			return refuse("a value does not fit the column")
		}
		out.args = append(out.args, arg)
	}
	return out, nil
}
