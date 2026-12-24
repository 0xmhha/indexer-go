package query

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"math/big"
)

// MaxCursorLength is the length of the longest cursor read; the longest
// Query.Cursor makes is shorter.
const MaxCursorLength = 512

var (
	// ErrInvalidCursor is returned for a Spec.After that is not a cursor of
	// that spec (malformed, or of another query).
	ErrInvalidCursor = errors.New("query: invalid page cursor")
	// ErrInvalidKey is returned by Query.Cursor for key values that do not
	// fit the order columns.
	ErrInvalidKey = errors.New("query: invalid cursor key")
)

// A cursor is the base64 of: the version, the shape of its spec, and the key
// values of the row the next page follows, in the order of the order columns.
const (
	cursorVersion = 1
	shapeSize     = 16
	cursorHeader  = 1 + shapeSize
	intSize       = 8
)

// shape identifies everything of a spec that decides which rows a list holds
// and in what order: all of it but After and Limit.
type shape [shapeSize]byte

func (p *plan) shape(spec Spec) shape {
	var b []byte
	str := func(s string) { b = append(binary.AppendUvarint(b, uint64(len(s))), s...) }
	num := func(n int) { b = binary.AppendUvarint(b, uint64(n)) }
	ref := func(r Ref) { str(r.Table); str(r.Column) }
	str(spec.Root)
	num(len(spec.Joins))
	for _, j := range spec.Joins {
		str(j)
	}
	num(len(p.selects))
	for _, c := range p.selects {
		ref(c.ref)
	}
	// Each list starts with its length, so a filter of one is never read as a
	// filter of the other.
	for _, filters := range [][]compiledFilter{p.filters, p.anyOf} {
		num(len(filters))
		for _, f := range filters {
			ref(f.column.ref)
			str(string(f.op))
			num(len(f.args))
			for _, v := range f.args {
				b = appendKey(b, v)
			}
		}
	}
	num(len(p.order))
	for _, o := range p.order {
		ref(o.ref)
		if o.descending {
			num(1)
		} else {
			num(0)
		}
	}
	sum := sha256.Sum256(b)
	return shape(sum[:shapeSize])
}

// appendKey appends a bound argument made by Value.arg.
func appendKey(b []byte, v any) []byte {
	switch v := v.(type) {
	case int64:
		return binary.BigEndian.AppendUint64(b, uint64(v))
	case string:
		return append(binary.AppendUvarint(b, uint64(len(v))), v...)
	case []byte:
		return append(binary.AppendUvarint(b, uint64(len(v))), v...)
	case bool:
		if v {
			return append(b, 1)
		}
		return append(b, 0)
	}
	return b
}

// Cursor returns the cursor of the page after the row with the given values of
// Keys.
func (q Query) Cursor(keys []Value) (string, error) {
	if len(keys) != len(q.Keys) || len(keys) == 0 {
		return "", fmt.Errorf("%w: %d values for %d order columns", ErrInvalidKey, len(keys), len(q.Keys))
	}
	b := append([]byte{cursorVersion}, q.shape[:]...)
	for i, k := range keys {
		arg, ok := k.arg(q.Keys[i].Kind)
		if !ok {
			return "", fmt.Errorf("%w: value %d does not fit its column", ErrInvalidKey, i)
		}
		b = appendKey(b, arg)
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// decodeCursor returns the key arguments of a cursor of a list of this shape,
// nil for an empty cursor.
func decodeCursor(cursor string, want shape, order []orderColumn) ([]any, error) {
	if cursor == "" {
		return nil, nil
	}
	if len(cursor) > MaxCursorLength {
		return nil, ErrInvalidCursor
	}
	b, err := base64.RawURLEncoding.Strict().DecodeString(cursor)
	if err != nil || len(b) < cursorHeader || b[0] != cursorVersion || shape(b[1:cursorHeader]) != want {
		return nil, ErrInvalidCursor
	}
	b = b[cursorHeader:]
	args := make([]any, len(order))
	for i, o := range order {
		value, rest, ok := readKey(b, o.Kind)
		if !ok {
			return nil, ErrInvalidCursor
		}
		if args[i], ok = value.arg(o.Kind); !ok {
			return nil, ErrInvalidCursor
		}
		b = rest
	}
	if len(b) != 0 {
		return nil, ErrInvalidCursor
	}
	return args, nil
}

// readKey reads one key value of a column of kind and returns the rest.
func readKey(b []byte, kind Kind) (Value, []byte, bool) {
	switch kind {
	case KindBigint, KindInteger:
		if len(b) < intSize {
			return Value{}, nil, false
		}
		return Int(int64(binary.BigEndian.Uint64(b))), b[intSize:], true
	case KindBool:
		if len(b) < 1 || b[0] > 1 {
			return Value{}, nil, false
		}
		return Bool(b[0] == 1), b[1:], true
	case KindBytes, KindNumeric:
		size, n := binary.Uvarint(b)
		if n <= 0 || size > uint64(len(b)-n) {
			return Value{}, nil, false
		}
		data, rest := b[n:n+int(size)], b[n+int(size):]
		if kind == KindBytes {
			return Bytes(data), rest, true
		}
		number, ok := new(big.Int).SetString(string(data), 10)
		if !ok || number.String() != string(data) {
			return Value{}, nil, false
		}
		return Numeric(number), rest, true
	}
	return Value{}, nil, false
}
