package jsonrpc

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestReadQuantity(t *testing.T) {
	for in, want := range map[string]uint64{`"0x0"`: 0, `"0x1a"`: 26, `"0xFF"`: 255, `"0xffffffffffffffff"`: 1<<64 - 1} {
		got, rpcErr := readQuantity(json.RawMessage(in), "number")
		require.Nil(t, rpcErr, in)
		assert.Equal(t, want, got, in)
	}
	for _, in := range []string{``, `null`, `1`, `1.0`, `true`, `{}`, `[]`, `""`, `"0x"`, `"0x00"`, `"0x01"`, `"1"`, `"0X1"`,
		`"-0x1"`, `"0x-1"`, `" 0x1"`, `"0x1 "`, `"0xg"`, `"0x10000000000000000"`} {
		_, rpcErr := readQuantity(json.RawMessage(in), "number")
		require.NotNil(t, rpcErr, in)
		assert.Equal(t, InvalidParams, rpcErr.Code, in)
	}
}

func TestReadHashAndAddress(t *testing.T) {
	hash, address := "0x"+strings.Repeat("aB", 32), "0x"+strings.Repeat("Cd", 20)
	h, rpcErr := readHash(json.RawMessage(`"`+hash+`"`), "hash")
	require.Nil(t, rpcErr)
	assert.Equal(t, strings.ToLower(hash), h.Hex())
	a, rpcErr := readAddress(json.RawMessage(`"`+address+`"`), "address")
	require.Nil(t, rpcErr)
	assert.True(t, strings.EqualFold(address, a.Hex()))
	for _, in := range []string{``, `null`, `1`, `""`, `"0x"`, `"` + hash[2:] + `"`, `"` + hash + `00"`, `"` + hash[:65] + `"`,
		`"0X` + hash[2:] + `"`, `"0x` + strings.Repeat("zz", 32) + `"`, `"` + address + `"`} {
		_, rpcErr := readHash(json.RawMessage(in), "hash")
		assert.NotNil(t, rpcErr, in)
	}
	_, rpcErr = readAddress(json.RawMessage(`"`+hash+`"`), "address")
	assert.NotNil(t, rpcErr)
}

func TestReadBlockRef(t *testing.T) {
	for in, want := range map[string]blockRef{
		`"latest"`: {latest: true}, `"earliest"`: {}, `"0x0"`: {}, `"0x10"`: {number: 16},
	} {
		got, rpcErr := readBlockRef(json.RawMessage(in), "block")
		require.Nil(t, rpcErr, in)
		assert.Equal(t, want, got, in)
	}
	for _, in := range []string{`"pending"`, `"safe"`, `"finalized"`} {
		_, rpcErr := readBlockRef(json.RawMessage(in), "block")
		require.NotNil(t, rpcErr, in)
		assert.Contains(t, rpcErr.Data, "not supported")
	}
	for _, in := range []string{``, `null`, `1`, `""`, `"Latest"`, `"16"`, `{"blockNumber":"0x1"}`} {
		_, rpcErr := readBlockRef(json.RawMessage(in), "block")
		assert.NotNil(t, rpcErr, in)
	}
}

func TestPositional(t *testing.T) {
	read := func(params string) ([]json.RawMessage, *Error) {
		return positional(json.RawMessage(params), 1, "block", "full")
	}
	got, rpcErr := read(` [ "a" , true ] `)
	require.Nil(t, rpcErr)
	assert.Equal(t, []json.RawMessage{json.RawMessage(`"a"`), json.RawMessage(`true`)}, got)
	for _, params := range []string{`["a"]`, `["a",null]`} {
		got, rpcErr = read(params)
		require.Nil(t, rpcErr, params)
		assert.Equal(t, []json.RawMessage{json.RawMessage(`"a"`), nil}, got, params)
	}
	for _, params := range []string{``, `null`, `[]`, `[null]`, `[null,true]`, `{}`, `{"block":"a"}`, `"a"`, `1`, `["a",true,1]`, `["a",true,null]`} {
		_, rpcErr = read(params)
		assert.NotNil(t, rpcErr, params)
	}
	got, rpcErr = positional(nil, 0, "full")
	require.Nil(t, rpcErr)
	assert.Equal(t, []json.RawMessage{nil}, got)

	for _, params := range []string{``, `null`, ` [ ] `, `{}`} {
		assert.Nil(t, noParams(json.RawMessage(params)), params)
	}
	for _, params := range []string{`[1]`, `[null]`, `{"a":1}`, `1`, `"x"`} {
		assert.NotNil(t, noParams(json.RawMessage(params)), params)
	}
}

func TestReadBool(t *testing.T) {
	for in, want := range map[string]bool{"": false, "true": true, "false": false} {
		var raw json.RawMessage
		if in != "" {
			raw = json.RawMessage(in)
		}
		got, rpcErr := readBool(raw, "full")
		require.Nil(t, rpcErr, in)
		assert.Equal(t, want, got, in)
	}
	for _, in := range []string{`1`, `"true"`, `{}`, `[]`} {
		_, rpcErr := readBool(json.RawMessage(in), "full")
		assert.NotNil(t, rpcErr, in)
	}
}
