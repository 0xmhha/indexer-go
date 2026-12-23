package jsonv2

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"strconv"
	"unicode/utf8"

	"github.com/ethereum/go-ethereum/common"
)

// object writes one JSON object with members in the order they are added.
// The first error is kept and returned by close.
type object struct {
	buf []byte
	err error
}

func newObject(size int) *object {
	return &object{buf: append(make([]byte, 0, size), '{')}
}

// key starts a member. Names are the package's constants or checked extension
// names, none of which needs escaping; quoted names go through member.
func (o *object) key(name string) {
	o.comma()
	o.buf = append(o.buf, '"')
	o.buf = append(o.buf, name...)
	o.buf = append(o.buf, '"', ':')
}

func (o *object) comma() {
	if len(o.buf) > 1 {
		o.buf = append(o.buf, ',')
	}
}

func (o *object) fail(err error) {
	if o.err == nil {
		o.err = err
	}
}

func (o *object) raw(name string, value []byte) {
	o.key(name)
	o.buf = append(o.buf, value...)
}

func (o *object) null(name string) { o.raw(name, []byte("null")) }

func (o *object) boolean(name string, v bool) {
	o.key(name)
	o.buf = strconv.AppendBool(o.buf, v)
}

// data writes a byte string: hashes, addresses and variable length data.
func (o *object) data(name string, v []byte) {
	o.key(name)
	o.buf = appendData(o.buf, v)
}

func (o *object) hash(name string, v common.Hash) { o.data(name, v[:]) }

func (o *object) address(name string, v common.Address) { o.data(name, v[:]) }

// optAddress writes null for an absent address.
func (o *object) optAddress(name string, v *common.Address) {
	if v == nil {
		o.null(name)
		return
	}
	o.address(name, *v)
}

func (o *object) optHash(name string, v *common.Hash) {
	if v != nil {
		o.hash(name, *v)
	}
}

func (o *object) quantity(name string, v uint64) {
	o.key(name)
	o.buf = append(o.buf, '"', '0', 'x')
	o.buf = strconv.AppendUint(o.buf, v, 16)
	o.buf = append(o.buf, '"')
}

func (o *object) optQuantity(name string, v *uint64) {
	if v != nil {
		o.quantity(name, *v)
	}
}

// number writes a big integer quantity; a nil one is unknown and left out.
func (o *object) number(name string, v *big.Int) {
	if v == nil {
		return
	}
	if v.Sign() < 0 {
		o.fail(fmt.Errorf("%w: %s is %s", ErrNegative, name, v))
		return
	}
	o.key(name)
	o.buf = append(o.buf, '"', '0', 'x')
	o.buf = v.Append(o.buf, 16)
	o.buf = append(o.buf, '"')
}

func (o *object) hashes(name string, v []common.Hash) {
	o.key(name)
	o.buf = append(o.buf, '[')
	for i := range v {
		if i > 0 {
			o.buf = append(o.buf, ',')
		}
		o.buf = appendData(o.buf, v[i][:])
	}
	o.buf = append(o.buf, ']')
}

// array writes n values produced by item.
func (o *object) array(name string, n int, item func(i int) ([]byte, error)) {
	o.key(name)
	o.buf = append(o.buf, '[')
	for i := range n {
		v, err := item(i)
		if err != nil {
			o.fail(fmt.Errorf("%s[%d]: %w", name, i, err))
			break
		}
		if i > 0 {
			o.buf = append(o.buf, ',')
		}
		o.buf = append(o.buf, v...)
	}
	o.buf = append(o.buf, ']')
}

// member writes a member whose name and value need encoding/json. A value
// that is null in JSON is left out.
func (o *object) member(name string, value any) {
	k, err := json.Marshal(name)
	if err != nil {
		o.fail(err)
		return
	}
	v, err := json.Marshal(value)
	if err == nil {
		err = checkJSON(v)
	}
	if err != nil {
		o.fail(fmt.Errorf("%w: %s: %w", ErrExtensionValue, name, err))
		return
	}
	if string(v) == "null" {
		return
	}
	o.comma()
	o.buf = append(append(append(o.buf, k...), ':'), v...)
}

// checkJSON rejects what encoding/json passes through from a json.RawMessage
// or a MarshalJSON method and a public response must not hold: bytes that are
// not UTF-8 and objects that repeat a key.
func checkJSON(data []byte) error {
	if !utf8.Valid(data) {
		return errors.New("not valid UTF-8")
	}
	if !bytes.ContainsRune(data, '{') {
		return nil
	}
	// One entry per open container: the keys seen in an object, nil for an
	// array. wantKey is true where an object's next token is a key or its end.
	var open []map[string]bool
	wantKey := false
	d := json.NewDecoder(bytes.NewReader(data))
	d.UseNumber()
	for {
		t, err := d.Token()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		switch t {
		case json.Delim('{'):
			open, wantKey = append(open, map[string]bool{}), true
			continue
		case json.Delim('['):
			open, wantKey = append(open, nil), false
			continue
		case json.Delim('}'), json.Delim(']'):
			open = open[:len(open)-1]
		default:
			if key, ok := t.(string); ok && wantKey {
				seen := open[len(open)-1]
				if seen[key] {
					return fmt.Errorf("object key %q repeated", key)
				}
				seen[key], wantKey = true, false
				continue
			}
		}
		// A value ended.
		wantKey = len(open) > 0 && open[len(open)-1] != nil
	}
}

func (o *object) close() ([]byte, error) {
	if o.err != nil {
		return nil, o.err
	}
	return append(o.buf, '}'), nil
}

func appendData(buf, v []byte) []byte {
	buf = append(buf, '"', '0', 'x')
	buf = hex.AppendEncode(buf, v)
	return append(buf, '"')
}
