package jsonrpc

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"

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
// Params that cannot name an offset (the common case) are not decoded; see
// mayNameOffset. Keys are compared as encoding/json compares struct fields
// (strings.EqualFold: no regard to case, and U+017F folds to s), because the
// methods decode params into structs and "OFFSET" or "offſet" reach the same
// field as "offset".
func checkParamsOffset(params json.RawMessage, max int) *Error {
	if max <= 0 || len(params) == 0 {
		return nil
	}
	if !mayNameOffset(params) {
		return nil
	}
	if !json.Valid(params) {
		return nil // malformed params are the method's to report
	}
	dec := json.NewDecoder(bytes.NewReader(params))
	dec.UseNumber()
	if err := scanOffsets(dec, false, max); err != nil {
		var tooLarge *port.OffsetTooLargeError
		if errors.As(err, &tooLarge) {
			return NewError(InvalidParams, tooLarge.Error(), map[string]interface{}{
				"code": offsetTooLargeCode, "offset": tooLarge.Given(), "limit": tooLarge.Max,
			})
		}
	}
	return nil
}

// scanOffsets reads the next value of dec, which holds valid JSON; named says
// that the value's name is offset. It reads the text and not a decoded map: a
// map keeps the last value of a repeated name only, while a struct keeps an
// earlier number when the last value is null and merges repeated objects. So
// one value over the limit refuses the call, whatever the others are.
func scanOffsets(dec *json.Decoder, named bool, max int) error {
	token, err := dec.Token()
	if err != nil {
		return err
	}
	open, nested := token.(json.Delim)
	if !nested {
		if named {
			return checkOffsetValue(token, max)
		}
		return nil
	}
	for dec.More() {
		offset := false
		if open == '{' {
			key, err := dec.Token()
			if err != nil {
				return err
			}
			name, _ := key.(string)
			offset = strings.EqualFold(name, offsetParam)
		}
		if err := scanOffsets(dec, offset, max); err != nil {
			return err
		}
	}
	_, err = dec.Token() // the closing delimiter
	return err
}

// checkOffsetValue checks a JSON number; other kinds are left to the method.
// A number that does not fit an int64 is checked as a float.
func checkOffsetValue(v json.Token, max int) error {
	n, ok := v.(json.Number)
	if !ok {
		return nil
	}
	if i, err := n.Int64(); err == nil {
		return port.CheckOffset(i, max)
	}
	if f, _ := n.Float64(); f > float64(max) {
		return port.OffsetOverflow(n.String(), max) // a fraction or a number beyond int64
	}
	return nil
}

// mayNameOffset reports whether params may hold a key that encoding/json
// reads as offset: the letters in any case, a long s (U+017F, UTF-8 0xC5
// 0xBF), or an escape sequence that could spell either.
func mayNameOffset(params []byte) bool {
	if bytes.IndexByte(params, '\\') >= 0 || bytes.Contains(params, []byte{0xC5, 0xBF}) {
		return true
	}
	const word = offsetParam
	for i := 0; i+len(word) <= len(params); i++ {
		match := true
		for j := 0; j < len(word); j++ {
			// Letters differ from their upper case form by the 0x20 bit.
			if params[i+j]|0x20 != word[j] {
				match = false
				break
			}
		}
		if match {
			return true
		}
	}
	return false
}
