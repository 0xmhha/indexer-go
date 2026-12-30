package declared

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/ethereum/go-ethereum/accounts/abi"

	"github.com/0xmhha/indexer-go/pkg/core/port"
	"github.com/0xmhha/indexer-go/pkg/query"
)

// The typed form of a declared table: a PostgreSQL table with one column per
// event argument (refactoring plan R6-1, version 2). Nothing here reaches a
// database; TableSchema.DDL is the text that creates the table.

// ColumnType is the PostgreSQL type of a column.
type ColumnType string

// The column types of a declared table.
const (
	TypeBigint  ColumnType = "bigint"
	TypeNumeric ColumnType = "numeric(78,0)" // 78 digits: any uint256 or int256
	TypeBytea   ColumnType = "bytea"
	TypeBoolean ColumnType = "boolean"
	TypeText    ColumnType = "text"
	TypeJSONB   ColumnType = "jsonb" // arrays and tuples
)

var columnTypes = []ColumnType{TypeBigint, TypeNumeric, TypeBytea, TypeBoolean, TypeText, TypeJSONB}

// Column is one column of a declared table. Every column is NOT NULL.
type Column struct {
	Name string
	// Argument is the event argument the column holds, as Decode names it;
	// empty for a fixed column.
	Argument string
	Type     ColumnType
	// Bytes is the exact length of a bytea value; 0 allows any.
	Bytes int
}

// Index is the index that serves one declared key.
type Index struct {
	Name    string
	Columns []string
}

// TableSchema is the database table of a declared table.
type TableSchema struct {
	Name string
	// Columns are the fixed columns followed by the event's arguments.
	Columns    []Column
	PrimaryKey []string
	// Indexes are in the order of the declared keys.
	Indexes []Index
}

// TablePrefix begins the name of every declared table's database table.
const TablePrefix = port.DeclaredTablePrefix

const (
	tablePrefix = TablePrefix
	// undoSuffix ends the name of the index undo_by_height_track creates.
	undoSuffix = "_undo_height"
	// maxTableName keeps that index name, the longest one derived from the
	// table's, within the 63 bytes PostgreSQL keeps.
	maxTableName = 63 - len(tablePrefix) - len(undoSuffix)
	// PostgreSQL indexes at most 32 columns; a key's index ends in the two
	// of the primary key.
	maxKeyFields = 30
)

// fixedColumns identify the log a row comes from. A table holds one event,
// so a log's position is unique in it.
var fixedColumns = []Column{
	{Name: "block_number", Type: TypeBigint},
	{Name: "log_index", Type: TypeBigint},
	{Name: "tx_hash", Type: TypeBytea, Bytes: 32},
	{Name: "address", Type: TypeBytea, Bytes: 20},
	{Name: "block_time", Type: TypeBigint},
}

var primaryKey = []string{"block_number", "log_index"}

// reservedColumns are names an argument cannot take besides the fixed
// columns: the column undo by height adds, and PostgreSQL's system columns,
// which are refused even when quoted.
var reservedColumns = []string{"undo_height", "tableoid", "xmin", "cmin", "xmax", "cmax", "ctid"}

// Schema compiles the table's typed schema. A column is named after its
// argument in lower case. The result depends on the table's name, its event
// and its keys only, so a table that gained contracts keeps its schema.
//
// It refuses what a database table cannot hold as declared: a table name
// over 42 bytes or ending in "_undo_height", an argument without a column
// name of its own, a type without a column type, and a key over a value of
// unbounded size (string, bytes, array or tuple that is not indexed).
func (t *TablePlan) Schema() (*TableSchema, error) {
	if !namePattern.MatchString(t.Name) || len(t.Name) > maxTableName || strings.HasSuffix(t.Name, undoSuffix) {
		return nil, fmt.Errorf("table %q: the name of a database table is a lower-case identifier of at most %d bytes that does not end in %q",
			t.Name, maxTableName, undoSuffix)
	}
	if len(t.Event.Inputs) > maxEventArguments {
		return nil, fmt.Errorf("table %q: event %s has more than %d arguments", t.Name, t.Event.Name, maxEventArguments)
	}
	s := &TableSchema{Name: tablePrefix + t.Name, Columns: slices.Clone(fixedColumns), PrimaryKey: slices.Clone(primaryKey)}
	taken := map[string]string{} // column name -> what holds it
	for _, c := range fixedColumns {
		taken[c.Name] = "a fixed column"
	}
	for _, name := range reservedColumns {
		taken[name] = "the database"
	}
	byArgument := map[string]Column{}
	for _, a := range t.Event.Inputs {
		c, err := argumentColumn(a)
		if err == nil && taken[c.Name] != "" {
			err = fmt.Errorf("column %q is taken by %s", c.Name, taken[c.Name])
		}
		if err != nil {
			return nil, fmt.Errorf("table %q: event %s: argument %q: %w", t.Name, t.Event.Name, a.Name, err)
		}
		taken[c.Name] = fmt.Sprintf("argument %q", a.Name)
		byArgument[a.Name] = c
		s.Columns = append(s.Columns, c)
	}
	for i, key := range t.Keys {
		if len(key) > maxKeyFields {
			return nil, fmt.Errorf("table %q: key %v has more than %d fields", t.Name, key, maxKeyFields)
		}
		// Table names begin with tablePrefix, so no table takes this name;
		// the number follows the last "_", so no other key does.
		index := Index{Name: "dk_" + t.Name + "_" + strconv.Itoa(i+1)}
		for _, field := range key {
			c, ok := byArgument[field]
			if !ok {
				return nil, fmt.Errorf("table %q: key field %q is not an argument of %s", t.Name, field, t.Event.Name)
			}
			if c.Type == TypeText || c.Type == TypeJSONB || c.Type == TypeBytea && c.Bytes == 0 {
				return nil, fmt.Errorf("table %q: event %s: key field %q holds values of any size, which an index cannot", t.Name, t.Event.Name, field)
			}
			index.Columns = append(index.Columns, c.Name)
		}
		index.Columns = append(index.Columns, primaryKey...)
		s.Indexes = append(s.Indexes, index)
	}
	return s, nil
}

// argumentColumn is the column of one event argument.
func argumentColumn(a abi.Argument) (Column, error) {
	// identPattern comes first: it admits ASCII only, and ToLower turns
	// some other letters into ASCII ones.
	if !identPattern.MatchString(a.Name) {
		return Column{}, fmt.Errorf("a column needs a name of letters, digits and underscores")
	}
	c := Column{Name: strings.ToLower(a.Name), Argument: a.Name}
	if _, err := query.QuoteIdentifier(c.Name); err != nil {
		return Column{}, fmt.Errorf("column name: %w", err)
	}
	if err := checkType(a.Type); err != nil {
		return Column{}, err
	}
	if a.Indexed && dynamic(a.Type) {
		c.Type, c.Bytes = TypeBytea, 32 // the topic: the hash of the value
		return c, nil
	}
	switch a.Type.T {
	case abi.IntTy, abi.UintTy:
		c.Type = TypeNumeric
	case abi.AddressTy:
		c.Type, c.Bytes = TypeBytea, 20
	case abi.BoolTy:
		c.Type = TypeBoolean
	case abi.FixedBytesTy:
		c.Type, c.Bytes = TypeBytea, a.Type.Size
	case abi.BytesTy:
		c.Type = TypeBytea
	case abi.StringTy:
		c.Type = TypeText
	default: // checkType left arrays and tuples
		c.Type = TypeJSONB
	}
	return c, nil
}

// checkType accepts the types with a column type, arrays and tuples of them
// included. The ABI parser also accepts integer sizes no contract has.
func checkType(t abi.Type) error {
	switch t.T {
	case abi.IntTy, abi.UintTy:
		if t.Size < 8 || t.Size > 256 || t.Size%8 != 0 {
			return fmt.Errorf("type %s is not supported", t)
		}
	case abi.AddressTy, abi.BoolTy, abi.FixedBytesTy, abi.BytesTy, abi.StringTy:
	case abi.SliceTy, abi.ArrayTy:
		return checkType(*t.Elem)
	case abi.TupleTy:
		for _, elem := range t.TupleElems {
			if err := checkType(*elem); err != nil {
				return err
			}
		}
	default:
		return fmt.Errorf("type %s is not supported", t)
	}
	return nil
}

// DDL returns the statements that create the table: the table, the index of
// each key and undo by height for it, in that order. They need the core
// schema and must run in one transaction. The same schema gives the same
// text. Every name is checked and quoted and every type is checked, so a
// schema changed by hand cannot add other SQL; whether such a schema makes
// sense is not checked.
func (s *TableSchema) DDL() (string, error) {
	w := &ddlWriter{}
	table := w.quote(s.Name)
	w.text("CREATE TABLE ", table, " (\n")
	for _, c := range s.Columns {
		if !slices.Contains(columnTypes, c.Type) {
			return "", fmt.Errorf("table %q: column %q: type %q", s.Name, c.Name, c.Type)
		}
		name := w.quote(c.Name)
		w.text("    ", name, " ", string(c.Type), " NOT NULL")
		if c.Bytes > 0 {
			w.text(" CHECK (octet_length(", name, ") = ", strconv.Itoa(c.Bytes), ")")
		}
		w.text(",\n")
	}
	// The primary key is named: the default, <table>_pkey, could be the
	// name of another declared table.
	w.text("    CONSTRAINT ", w.quote("dpk_"+strings.TrimPrefix(s.Name, tablePrefix)),
		" PRIMARY KEY (", w.list(s.PrimaryKey), ")\n);\n")
	for _, index := range s.Indexes {
		w.text("CREATE INDEX ", w.quote(index.Name), " ON ", table, " (", w.list(index.Columns), ");\n")
	}
	// The function takes the name as a value; quote has checked it.
	w.text("SELECT undo_by_height_track('", s.Name, "');\n")
	if w.err != nil {
		return "", fmt.Errorf("table %q: %w", s.Name, w.err)
	}
	return w.b.String(), nil
}

// ddlWriter collects DDL text and the first name it could not quote.
type ddlWriter struct {
	b   strings.Builder
	err error
}

func (w *ddlWriter) text(parts ...string) {
	for _, p := range parts {
		w.b.WriteString(p)
	}
}

func (w *ddlWriter) quote(name string) string {
	quoted, err := query.QuoteIdentifier(name)
	if err != nil && w.err == nil {
		w.err = err
	}
	return quoted
}

func (w *ddlWriter) list(names []string) string {
	quoted := make([]string, len(names))
	for i, n := range names {
		quoted[i] = w.quote(n)
	}
	return strings.Join(quoted, ", ")
}
