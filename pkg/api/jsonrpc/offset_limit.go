package jsonrpc

import (
	"bytes"
	"encoding/json"
	"errors"
	"math"

	"github.com/0xmhha/indexer-go/pkg/core/port"
)

// offsetParam is the parameter name that skips items of a list, at the top
// of the params object or inside a pagination object.
const offsetParam = "offset"

// offsetTooLargeCode is the code in the data of the error of an offset over
// the limit (the same as the GraphQL extension code).
const offsetTooLargeCode = "OFFSET_TOO_LARGE"

// checkParamsOffset answers -32602 when the params of a call carry an
// "offset" above max (api.max_offset), at any depth, so built-in and chain
// methods are checked in one place before they read the store. max <= 0
// turns the check off.
//
// Params that name no offset (the common case) are not decoded. A key
// written with an escape sequence is not recognised by that scan, so params
// with a backslash are always decoded.
func checkParamsOffset(params json.RawMessage, max int) *Error {
	if max <= 0 || len(params) == 0 {
		return nil
	}
	if !bytes.Contains(params, []byte(offsetParam)) && bytes.IndexByte(params, '\\') < 0 {
		return nil
	}
	dec := json.NewDecoder(bytes.NewReader(params))
	dec.UseNumber()
	var v interface{}
	if err := dec.Decode(&v); err != nil {
		return nil // malformed params are the method's to report
	}
	if err := scanOffsets(v, max); err != nil {
		var tooLarge *port.OffsetTooLargeError
		if errors.As(err, &tooLarge) {
			return NewError(InvalidParams, tooLarge.Error(), map[string]interface{}{
				"code": offsetTooLargeCode, "offset": tooLarge.Offset, "limit": tooLarge.Max,
			})
		}
	}
	return nil
}

func scanOffsets(v interface{}, max int) error {
	switch x := v.(type) {
	case map[string]interface{}:
		for k, e := range x {
			if k == offsetParam {
				if err := checkOffsetValue(e, max); err != nil {
					return err
				}
			}
			if err := scanOffsets(e, max); err != nil {
				return err
			}
		}
	case []interface{}:
		for _, e := range x {
			if err := scanOffsets(e, max); err != nil {
				return err
			}
		}
	}
	return nil
}

// checkOffsetValue checks a JSON number; other kinds are left to the method.
// A number that does not fit an int64 is checked as a float.
func checkOffsetValue(v interface{}, max int) error {
	n, ok := v.(json.Number)
	if !ok {
		return nil
	}
	if i, err := n.Int64(); err == nil {
		return port.CheckOffset(i, max)
	}
	if f, _ := n.Float64(); f > float64(max) {
		return port.CheckOffset(math.MaxInt64, max) // a fraction or a number beyond int64
	}
	return nil
}
