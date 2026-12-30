package query

import (
	"cmp"
	"errors"
	"fmt"
	"maps"
	"slices"
)

// ErrInvalidCatalog is returned by NewCatalog for a catalog that could not
// compile safely.
var ErrInvalidCatalog = errors.New("query: invalid catalog")

// maxIdentifier is the length PostgreSQL keeps of a name.
const maxIdentifier = 63

// Kind is the type of a column.
type Kind uint8

// The column types of the catalog. The zero Kind is not one.
const (
	KindBigint Kind = iota + 1
	KindInteger
	KindBytes
	KindNumeric
	KindBool
	// KindText and KindJSON columns have values of any size: they are
	// selected only (Opaque). JSON is read as its text.
	KindText
	KindJSON
)

// Column describes one column of a table.
type Column struct {
	Name     string
	Kind     Kind
	Nullable bool
	// Opaque columns hold encoded data: they are selected, and neither
	// filtered, ordered nor joined on.
	Opaque bool
}

// Table describes one table of a catalog.
type Table struct {
	Name string
	// View, when set, is the relation that shows only published rows.
	// Compile reads the table through it.
	View    string
	Columns []Column
	// UniqueKeys lists the column sets the database keeps unique. Their
	// columns are never null. A table has at least one.
	UniqueKeys [][]string
}

// ColumnPair is one equality of a join condition.
type ColumnPair struct{ Left, Right string }

// Join is a join a Spec may name: an inner join of two tables on the
// equality of every pair.
type Join struct {
	Name        string
	Left, Right string
	On          []ColumnPair
}

// identifier is a name that passed newIdentifier and so may be quoted into
// SQL.
type identifier string

// newIdentifier accepts lower case names of letters, digits and underscores
// that start with no digit.
func newIdentifier(name string) (identifier, error) {
	valid := name != "" && len(name) <= maxIdentifier
	for i := 0; valid && i < len(name); i++ {
		c := name[i]
		valid = c == '_' || (c >= 'a' && c <= 'z') || (i > 0 && c >= '0' && c <= '9')
	}
	if !valid {
		return "", fmt.Errorf("%w: name %q", ErrInvalidCatalog, name)
	}
	return identifier(name), nil
}

// QuoteIdentifier returns name quoted for SQL text, for a caller that writes
// its own statements. It refuses, with ErrInvalidCatalog, a name NewCatalog
// would refuse.
func QuoteIdentifier(name string) (string, error) {
	id, err := newIdentifier(name)
	if err != nil {
		return "", err
	}
	return string(quoteIdentifier(id)), nil
}

type tableColumn struct {
	Column
	id identifier
}

type table struct {
	def     Table // the catalog's own copy
	name    identifier
	view    identifier // empty without a view
	columns map[string]tableColumn
}

// uniqueWithin reports whether columns contain a unique key of the table, so
// that equality on them matches at most one row.
func (t *table) uniqueWithin(columns []string) bool {
	return slices.ContainsFunc(t.def.UniqueKeys, func(key []string) bool {
		return !slices.ContainsFunc(key, func(c string) bool { return !slices.Contains(columns, c) })
	})
}

type join struct {
	def         Join // the catalog's own copy
	left, right *table
	on          [][2]tableColumn
	// oneRight reports that a row of left matches at most one row of right,
	// oneLeft the reverse.
	oneLeft, oneRight bool
}

// Catalog is the set of tables and joins a Spec may name. It does not change
// after NewCatalog and is safe for concurrent use.
type Catalog struct {
	tables map[string]*table
	joins  map[string]*join
}

// NewCatalog checks and copies tables and joins.
func NewCatalog(tables []Table, joins []Join) (*Catalog, error) {
	if len(tables) == 0 {
		return nil, fmt.Errorf("%w: no tables", ErrInvalidCatalog)
	}
	c := &Catalog{tables: make(map[string]*table, len(tables)), joins: make(map[string]*join, len(joins))}
	relations := map[string]bool{} // table and view names share one space
	for _, def := range tables {
		t, err := newTable(def)
		if err != nil {
			return nil, err
		}
		for _, name := range []identifier{t.name, t.view} {
			if name == "" {
				continue
			}
			if relations[string(name)] {
				return nil, fmt.Errorf("%w: relation %q declared twice", ErrInvalidCatalog, name)
			}
			relations[string(name)] = true
		}
		c.tables[def.Name] = t
	}
	for _, def := range joins {
		if _, err := newIdentifier(def.Name); err != nil {
			return nil, err
		}
		if c.joins[def.Name] != nil {
			return nil, fmt.Errorf("%w: join %q declared twice", ErrInvalidCatalog, def.Name)
		}
		j, err := c.newJoin(def)
		if err != nil {
			return nil, err
		}
		c.joins[def.Name] = j
	}
	return c, nil
}

func newTable(def Table) (*table, error) {
	def = cloneTable(def)
	name, err := newIdentifier(def.Name)
	if err != nil {
		return nil, err
	}
	t := &table{def: def, name: name, columns: make(map[string]tableColumn, len(def.Columns))}
	if def.View != "" {
		if t.view, err = newIdentifier(def.View); err != nil {
			return nil, err
		}
	}
	for _, col := range def.Columns {
		id, err := newIdentifier(col.Name)
		if err != nil {
			return nil, err
		}
		if col.Kind < KindBigint || col.Kind > KindJSON || (col.Kind >= KindText && !col.Opaque) {
			return nil, fmt.Errorf("%w: %s.%s has no kind", ErrInvalidCatalog, name, id)
		}
		if _, ok := t.columns[col.Name]; ok {
			return nil, fmt.Errorf("%w: %s.%s declared twice", ErrInvalidCatalog, name, id)
		}
		t.columns[col.Name] = tableColumn{Column: col, id: id}
	}
	if len(def.UniqueKeys) == 0 {
		return nil, fmt.Errorf("%w: %s has no unique key", ErrInvalidCatalog, name)
	}
	for _, key := range def.UniqueKeys {
		if len(key) == 0 {
			return nil, fmt.Errorf("%w: %s has an empty unique key", ErrInvalidCatalog, name)
		}
		for i, c := range key {
			col, ok := t.columns[c]
			if !ok || col.Nullable || col.Opaque || slices.Contains(key[:i], c) {
				return nil, fmt.Errorf("%w: %s cannot have %q in a unique key", ErrInvalidCatalog, name, c)
			}
		}
	}
	return t, nil
}

func (c *Catalog) newJoin(def Join) (*join, error) {
	def = cloneJoin(def)
	j := &join{def: def, left: c.tables[def.Left], right: c.tables[def.Right]}
	if j.left == nil || j.right == nil || j.left == j.right || len(def.On) == 0 {
		return nil, fmt.Errorf("%w: join %q needs two tables of the catalog and a condition", ErrInvalidCatalog, def.Name)
	}
	var left, right []string
	for _, pair := range def.On {
		l, lok := j.left.columns[pair.Left]
		r, rok := j.right.columns[pair.Right]
		if !lok || !rok || l.Kind != r.Kind || l.Opaque || r.Opaque {
			return nil, fmt.Errorf("%w: join %q cannot compare %q with %q", ErrInvalidCatalog, def.Name, pair.Left, pair.Right)
		}
		j.on = append(j.on, [2]tableColumn{l, r})
		left, right = append(left, pair.Left), append(right, pair.Right)
	}
	j.oneLeft, j.oneRight = j.left.uniqueWithin(left), j.right.uniqueWithin(right)
	return j, nil
}

// Extend returns a new catalog of c's tables and joins and the given ones.
func (c *Catalog) Extend(tables []Table, joins []Join) (*Catalog, error) {
	for _, name := range slices.Sorted(maps.Keys(c.joins)) {
		joins = append(joins, c.joins[name].def)
	}
	return NewCatalog(append(c.Tables(), tables...), joins)
}

// Tables returns a copy of the catalog's tables, ordered by name.
func (c *Catalog) Tables() []Table {
	out := make([]Table, 0, len(c.tables))
	for _, t := range c.tables {
		out = append(out, cloneTable(t.def))
	}
	slices.SortFunc(out, func(a, b Table) int {
		switch {
		case a.Name < b.Name:
			return -1
		case a.Name > b.Name:
			return 1
		}
		return 0
	})
	return out
}

// Joins returns a copy of the catalog's joins, ordered by name.
func (c *Catalog) Joins() []Join {
	out := make([]Join, 0, len(c.joins))
	for _, j := range c.joins {
		out = append(out, cloneJoin(j.def))
	}
	slices.SortFunc(out, func(a, b Join) int { return cmp.Compare(a.Name, b.Name) })
	return out
}

func cloneJoin(j Join) Join {
	j.On = slices.Clone(j.On)
	return j
}

func cloneTable(t Table) Table {
	t.Columns = slices.Clone(t.Columns)
	keys := make([][]string, len(t.UniqueKeys))
	for i, key := range t.UniqueKeys {
		keys[i] = slices.Clone(key)
	}
	t.UniqueKeys = keys
	return t
}
