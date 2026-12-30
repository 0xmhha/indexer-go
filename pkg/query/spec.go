package query

import (
	"math"
	"math/big"
	"slices"
)

// The bounds of a Spec.
const (
	// MaxTables is the number of tables one query reads.
	MaxTables = 3
	// MaxSelect is the number of selected columns: the five fixed columns of
	// a declared table and its at most 64 event arguments.
	MaxSelect = 69
	// MaxFilters is the number of filters, those of Filters and AnyOf
	// together.
	MaxFilters = 16
	// MaxInValues is the length of the list of OpIn.
	MaxInValues = 200
	// MaxOrder is the number of order columns.
	MaxOrder = 4
	// MaxLimit is the number of rows of a page.
	MaxLimit = 200
	// MaxBytesValue is the length of a bytes value: hashes, addresses and
	// topics are at most 32 bytes.
	MaxBytesValue = 64
	// maxNumericBits is the size of a chain amount or token id.
	maxNumericBits = 256
)

// Operator is the comparison of a filter.
type Operator string

// The operators of a filter.
const (
	OpEqual     Operator = "eq"
	OpAtLeast   Operator = "gte"
	OpAtMost    Operator = "lte"
	OpIn        Operator = "in"
	OpIsNull    Operator = "is_null"
	OpIsNotNull Operator = "is_not_null"
)

// Ref names a column of a table of the query.
type Ref struct{ Table, Column string }

// Filter is one condition of a Spec.
type Filter struct {
	Column Ref
	Op     Operator
	// Values holds one value, one to MaxInValues values for OpIn and none
	// for the null checks.
	Values []Value
}

// Order is one column of the order of a list.
type Order struct {
	Column     Ref
	Descending bool
}

// Spec describes one page of a list.
type Spec struct {
	Root   string
	Select []Ref
	// Joins names joins of the catalog; each adds one table to the ones
	// before it.
	Joins []string
	// Filters must all hold.
	Filters []Filter
	// AnyOf is one group of alternatives: when it is not empty, at least one
	// of its filters must hold, besides every filter of Filters.
	AnyOf []Filter
	// OrderBy ends in a unique key of a table whose row determines the rows
	// of the other tables. Its columns are never null.
	OrderBy []Order
	// After is the cursor of the previous page, empty for the first.
	After string
	// Limit is the page size, 1 to MaxLimit.
	Limit int
}

type valueType uint8

const (
	valueInt valueType = iota + 1
	valueNumber
	valueBytes
	valueBool
)

// Value is a value of a filter or a cursor key. The zero Value fits no
// column.
type Value struct {
	typ    valueType
	number int64
	text   string // the decimal form of a numeric value
	bytes  []byte
	flag   bool
}

// Int returns a value for an integer, bigint or numeric column.
func Int(v int64) Value { return Value{typ: valueInt, number: v} }

// Uint returns a value for an integer, bigint or numeric column; above
// math.MaxInt64 only a numeric column takes it.
func Uint(v uint64) Value {
	if v <= math.MaxInt64 {
		return Int(int64(v))
	}
	return Value{typ: valueNumber, text: new(big.Int).SetUint64(v).String()}
}

// Numeric returns a value for a numeric column, of at most 256 bits. A nil v
// returns the zero Value.
func Numeric(v *big.Int) Value {
	if v == nil || v.BitLen() > maxNumericBits {
		return Value{}
	}
	return Value{typ: valueNumber, text: v.String()}
}

// Bytes returns a copy of v as a value for a bytes column. A nil v, which
// SQL would read as null, returns the zero Value.
func Bytes(v []byte) Value {
	if v == nil {
		return Value{}
	}
	return Value{typ: valueBytes, bytes: slices.Clone(v)}
}

// Bool returns a value for a boolean column.
func Bool(v bool) Value { return Value{typ: valueBool, flag: v} }

// arg returns the bound argument of v for a column of kind, and whether v
// fits it.
func (v Value) arg(kind Kind) (any, bool) {
	switch kind {
	case KindBigint:
		return v.number, v.typ == valueInt
	case KindInteger:
		return v.number, v.typ == valueInt && v.number >= math.MinInt32 && v.number <= math.MaxInt32
	case KindNumeric:
		if v.typ == valueInt {
			return big.NewInt(v.number).String(), true
		}
		return v.text, v.typ == valueNumber
	case KindBytes:
		if v.typ != valueBytes || len(v.bytes) > MaxBytesValue {
			return nil, false
		}
		// Each caller gets its own copy, so that Query.Args cannot change a
		// Value.
		return append([]byte{}, v.bytes...), true
	case KindBool:
		return v.flag, v.typ == valueBool
	}
	return nil, false
}
