package ai

import (
	"encoding"
	"encoding/json"
	"fmt"
	"math/big"
	"reflect"
	"time"

	"github.com/ethereum/go-ethereum/common"
)

// checked are the types with their own encoding, or with text in it, that an
// answer may hold: what they write is wrapped, or is digits and fixed marks.
var checked = map[reflect.Type]bool{
	reflect.TypeFor[Untrusted]():      true,
	reflect.TypeFor[Cell]():           true,
	reflect.TypeFor[common.Hash]():    true,
	reflect.TypeFor[common.Address](): true,
	reflect.TypeFor[big.Int]():        true,
	reflect.TypeFor[time.Time]():      true,
}

// CheckAnswerType is for tests of an answer type. It walks what encoding/json
// would write of a value of the type and returns one line, "path: type", for
// each place that could carry text that is not Untrusted: a string whose type
// is not listed in trusted, and whatever the type alone does not decide (an
// interface, bytes, a map keyed by strings, a type with its own MarshalJSON or
// MarshalText other than Untrusted, Cell, common.Hash, common.Address, big.Int
// and time.Time). Nothing is returned for a type that passes.
//
// Marshal does not call it: check the item type the answer is built from.
//
// trusted names the string types whose values the program makes itself: hex,
// decimal numbers, enumerations and fixed texts. Listing one is a promise the
// check cannot verify. Only named string types can be listed.
func CheckAnswerType(answer reflect.Type, trusted ...reflect.Type) []string {
	c := typeCheck{trusted: map[reflect.Type]bool{}, open: map[reflect.Type]bool{}}
	for _, t := range trusted {
		if t == nil || t.Kind() != reflect.String || t.PkgPath() == "" {
			c.found = append(c.found, fmt.Sprintf("trusted: %v is not a named string type", t))
			continue
		}
		c.trusted[t] = true
	}
	if answer == nil {
		return append(c.found, "answer: no type")
	}
	c.walk("answer", answer)
	return c.found
}

type typeCheck struct {
	trusted map[reflect.Type]bool
	// open holds the types on the path being walked, which ends a cycle.
	open  map[reflect.Type]bool
	found []string
}

func (c *typeCheck) walk(path string, t reflect.Type) {
	if t.Kind() == reflect.Pointer && t.Name() == "" {
		c.walk(path, t.Elem())
		return
	}
	if checked[t] || c.open[t] {
		return
	}
	if ownEncoding(t) {
		c.report(path, t)
		return
	}
	c.open[t] = true
	defer delete(c.open, t)

	switch t.Kind() {
	case reflect.Bool, reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr,
		reflect.Float32, reflect.Float64:
	case reflect.String:
		if !c.trusted[t] {
			c.report(path, t)
		}
	case reflect.Pointer, reflect.Array:
		c.walk(path+"[]", t.Elem())
	case reflect.Slice:
		// encoding/json writes a slice of bytes as a base64 string.
		if t.Elem().Kind() == reflect.Uint8 && !ownEncoding(t.Elem()) {
			c.report(path, t)
			return
		}
		c.walk(path+"[]", t.Elem())
	case reflect.Map:
		if t.Key().Kind() == reflect.String || ownEncoding(t.Key()) {
			c.report(path, t)
			return
		}
		c.walk(path+"[]", t.Elem())
	case reflect.Struct:
		c.fields(path, t)
	default: // interface, func, channel, complex, unsafe pointer
		c.report(path, t)
	}
}

func (c *typeCheck) fields(path string, t reflect.Type) {
	for i := range t.NumField() {
		f := t.Field(i)
		// An unexported embedded struct still gives its exported fields.
		embedded := f.Anonymous && (f.Type.Kind() == reflect.Struct ||
			f.Type.Kind() == reflect.Pointer && f.Type.Elem().Kind() == reflect.Struct)
		if f.Tag.Get("json") == "-" || !f.IsExported() && !embedded {
			continue
		}
		c.walk(path+"."+f.Name, f.Type)
	}
}

func (c *typeCheck) report(path string, t reflect.Type) {
	c.found = append(c.found, path+": "+t.String())
}

// ownEncoding reports whether t, or a pointer to it, writes itself.
func ownEncoding(t reflect.Type) bool {
	for _, i := range []reflect.Type{reflect.TypeFor[json.Marshaler](), reflect.TypeFor[encoding.TextMarshaler]()} {
		if t.Implements(i) || reflect.PointerTo(t).Implements(i) {
			return true
		}
	}
	return false
}
