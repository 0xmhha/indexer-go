package mcp

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"unicode/utf8"
)

// maxDepth bounds the nesting of a message and of arguments.
const maxDepth = 32

var (
	errSyntax = errors.New("not a JSON value in UTF-8")
	errDepth  = fmt.Errorf("nested deeper than %d levels", maxDepth)
)

// decodeStrict reads exactly one JSON value into map[string]any, []any,
// string, json.Number, bool and nil. Unlike encoding/json into a struct it
// keeps the case of names, and it refuses a name given twice, deep nesting
// and bytes that are not UTF-8. It fails with errSyntax when data is not JSON.
func decodeStrict(data []byte) (any, error) {
	if !utf8.Valid(data) || !json.Valid(data) {
		return nil, errSyntax
	}
	d := json.NewDecoder(bytes.NewReader(data))
	d.UseNumber()
	return decodeValue(d, 0)
}

// decodeValue reads the next value of d, which holds valid JSON.
func decodeValue(d *json.Decoder, depth int) (any, error) {
	token, err := d.Token()
	if err != nil {
		return nil, errSyntax
	}
	delim, open := token.(json.Delim)
	if !open {
		return token, nil
	}
	if depth == maxDepth {
		return nil, errDepth
	}
	var (
		object map[string]any
		array  []any
	)
	if delim == '{' {
		object = map[string]any{}
	} else {
		array = []any{}
	}
	for d.More() {
		var name string
		if object != nil {
			key, err := d.Token()
			if err != nil {
				return nil, errSyntax
			}
			name, _ = key.(string)
			if _, twice := object[name]; twice {
				return nil, fmt.Errorf("the name %.64q is given twice", name)
			}
		}
		value, err := decodeValue(d, depth+1)
		if err != nil {
			return nil, err
		}
		if object != nil {
			object[name] = value
		} else {
			array = append(array, value)
		}
	}
	if _, err := d.Token(); err != nil {
		return nil, errSyntax
	}
	if object != nil {
		return object, nil
	}
	return array, nil
}

// DecodeStrict is how the server reads a message, for a tool that reads its
// arguments itself: exactly one JSON value in UTF-8, no name given twice and no
// deep nesting. Numbers are json.Number.
func DecodeStrict(data []byte) (any, error) { return decodeStrict(data) }

// encode writes v as one line of JSON, leaving <, > and & as they are.
func encode(v any) ([]byte, error) {
	var b bytes.Buffer
	e := json.NewEncoder(&b)
	e.SetEscapeHTML(false)
	if err := e.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(b.Bytes(), []byte("\n")), nil
}
