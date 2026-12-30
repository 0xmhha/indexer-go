package declared

import (
	"encoding/json"
	"fmt"
	"math/big"
	"reflect"
	"strings"
	"unicode/utf8"

	"github.com/ethereum/go-ethereum/accounts/abi"
	"github.com/ethereum/go-ethereum/common"

	"github.com/0xmhha/indexer-go/pkg/core/model"
)

// Limits bound what one row of a typed table holds, since an event's values
// come from any contract: the length of a string or bytes value, and the
// number of array elements in a row, those of nested arrays included.
type Limits struct {
	Bytes    int
	Elements int
}

// The limits of a typed table that declares none.
const (
	DefaultMaxBytes    = 64 << 10
	DefaultMaxElements = 256
)

// Refusal is why a row cannot be stored: one of a fixed set of reasons.
type Refusal string

// The refusals.
const (
	RefusedBytes    Refusal = "bytes_over_limit"
	RefusedElements Refusal = "elements_over_limit"
	RefusedNUL      Refusal = "nul_character" // PostgreSQL stores none in text or jsonb
	RefusedUTF8     Refusal = "invalid_utf8"
)

// Error implements error.
func (r Refusal) Error() string { return "declared row refused: " + string(r) }

// Row returns the values of the argument columns of s for a log, in their
// order: *big.Int (numeric), []byte (bytea), bool, string (text) or
// json.RawMessage (jsonb; integers in decimal strings, addresses and bytes
// as lower-case 0x hex, tuples as objects). A value the table cannot hold
// within limits is a Refusal; any other error is a log that does not decode.
func (t *TablePlan) Row(s *TableSchema, l *model.Log, limits Limits) ([]any, error) {
	values, err := t.DecodeValues(l)
	if err != nil {
		return nil, err
	}
	args := map[string]abi.Argument{}
	for _, a := range t.Event.Inputs {
		args[a.Name] = a
	}
	c := &rowConverter{limits: limits}
	var row []any
	for _, column := range s.Columns {
		if column.Argument == "" {
			continue
		}
		a, v := args[column.Argument], values[column.Argument]
		if a.Indexed && dynamic(a.Type) {
			hash, ok := v.(common.Hash)
			if !ok {
				return nil, fmt.Errorf("%s: the topic of an indexed %s is %T", a.Name, a.Type, v)
			}
			row = append(row, hash.Bytes())
			continue
		}
		out, err := c.column(a.Type, column.Type, v)
		if err != nil {
			return nil, err
		}
		row = append(row, out)
	}
	return row, nil
}

type rowConverter struct {
	limits   Limits
	elements int
}

func (c *rowConverter) column(t abi.Type, column ColumnType, v any) (any, error) {
	switch column {
	case TypeNumeric:
		return integer(v)
	case TypeBytea:
		return c.bytes(t, v)
	case TypeBoolean:
		b, ok := v.(bool)
		if !ok {
			return nil, fmt.Errorf("%s value is %T", t, v)
		}
		return b, nil
	case TypeText:
		return c.text(v)
	case TypeJSONB:
		tree, err := c.tree(t, reflect.ValueOf(v))
		if err != nil {
			return nil, err
		}
		data, err := json.Marshal(tree)
		return json.RawMessage(data), err
	}
	return nil, fmt.Errorf("column type %q", column)
}

func integer(v any) (*big.Int, error) {
	if n, ok := v.(*big.Int); ok {
		return n, nil
	}
	n, ok := new(big.Int).SetString(fmt.Sprint(v), 10) // the sized integer types
	if !ok {
		return nil, fmt.Errorf("integer value is %T", v)
	}
	return n, nil
}

// bytes returns an address, bytesN or bytes value.
func (c *rowConverter) bytes(t abi.Type, v any) ([]byte, error) {
	rv := reflect.ValueOf(v)
	if rv.Kind() != reflect.Array && rv.Kind() != reflect.Slice || rv.Type().Elem().Kind() != reflect.Uint8 {
		return nil, fmt.Errorf("%s value is %T", t, v)
	}
	if t.T == abi.BytesTy && rv.Len() > c.limits.Bytes {
		return nil, RefusedBytes
	}
	out := make([]byte, rv.Len())
	reflect.Copy(reflect.ValueOf(out), rv)
	return out, nil
}

func (c *rowConverter) text(v any) (string, error) {
	s, ok := v.(string)
	switch {
	case !ok:
		return "", fmt.Errorf("string value is %T", v)
	case len(s) > c.limits.Bytes:
		return "", RefusedBytes
	case strings.IndexByte(s, 0) >= 0:
		return "", RefusedNUL
	case !utf8.ValidString(s):
		return "", RefusedUTF8
	}
	return s, nil
}

// tree is the JSON form of a value of type t, checked against the limits
// before it is encoded.
func (c *rowConverter) tree(t abi.Type, v reflect.Value) (any, error) {
	switch t.T {
	case abi.SliceTy, abi.ArrayTy:
		if c.elements += v.Len(); c.elements > c.limits.Elements {
			return nil, RefusedElements
		}
		out := make([]any, v.Len())
		for i := range out {
			e, err := c.tree(*t.Elem, v.Index(i))
			if err != nil {
				return nil, err
			}
			out[i] = e
		}
		return out, nil
	case abi.TupleTy:
		out := make(map[string]any, len(t.TupleElems))
		for i, elem := range t.TupleElems {
			e, err := c.tree(*elem, v.Field(i))
			if err != nil {
				return nil, err
			}
			out[t.TupleRawNames[i]] = e
		}
		return out, nil
	case abi.IntTy, abi.UintTy:
		n, err := integer(v.Interface())
		if err != nil {
			return nil, err
		}
		return n.String(), nil
	case abi.BoolTy:
		return v.Bool(), nil
	case abi.StringTy:
		return c.text(v.Interface())
	default: // address, bytesN, bytes
		b, err := c.bytes(t, v.Interface())
		if err != nil {
			return nil, err
		}
		return "0x" + common.Bytes2Hex(b), nil
	}
}
