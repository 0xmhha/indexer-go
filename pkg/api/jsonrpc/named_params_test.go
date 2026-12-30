package jsonrpc

import (
	"encoding/json"
	"math/big"
	"regexp"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/0xmhha/indexer-go/pkg/core/port"
)

func TestNamedReaders(t *testing.T) {
	raw := func(s string) json.RawMessage { return json.RawMessage(s) }
	for _, left := range []json.RawMessage{nil, raw(`null`)} {
		assert.Nil(t, Given(left))
		_, rpcErr := ReadQuantity(left, "n")
		require.NotNil(t, rpcErr)
		assert.Equal(t, invalidParams("missing n"), rpcErr)
		_, rpcErr = ReadAddress(left, "a")
		assert.Equal(t, invalidParams("missing a"), rpcErr)
		_, rpcErr = ReadHash(left, "h")
		assert.Equal(t, invalidParams("missing h"), rpcErr)
		full, rpcErr := ReadBool(left, "b")
		assert.Nil(t, rpcErr)
		assert.False(t, full)
		page, rpcErr := ReadPage(left, left)
		assert.Nil(t, rpcErr)
		assert.Equal(t, port.FirstPage(20), page)
	}

	n, rpcErr := ReadQuantity(raw(`"0x1a"`), "n")
	assert.Nil(t, rpcErr)
	assert.Equal(t, uint64(26), n)
	full, rpcErr := ReadBool(raw(`true`), "b")
	assert.Nil(t, rpcErr)
	assert.True(t, full)
	page, rpcErr := ReadPage(raw(`"c"`), raw(`100`))
	assert.Nil(t, rpcErr)
	assert.Equal(t, port.Page{After: "c", Limit: 100}, page)

	for name, args := range map[string][2]json.RawMessage{
		"limit 0": {nil, raw(`0`)}, "limit over": {nil, raw(`101`)}, "limit string": {nil, raw(`"1"`)},
		"empty after": {raw(`""`), nil}, "after number": {raw(`1`), nil},
	} {
		_, rpcErr := ReadPage(args[0], args[1])
		require.NotNil(t, rpcErr, name)
		assert.Equal(t, InvalidParams, rpcErr.Code, name)
	}

	names := []string{"a", "b", "c"}
	selected, rpcErr := ReadSelector(names, nil, raw(`1`), raw(`null`))
	assert.Nil(t, rpcErr)
	assert.Equal(t, 1, selected)
	for _, values := range [][]json.RawMessage{{nil, raw(`null`), nil}, {raw(`1`), nil, raw(`2`)}} {
		_, rpcErr = ReadSelector(names, values...)
		assert.Equal(t, invalidParams("exactly one of a, b and c"), rpcErr)
	}
}

func TestSingleValueWriters(t *testing.T) {
	assert.Equal(t, "0x0", Quantity(0))
	assert.Equal(t, "0xff", Quantity(255))
	signed := regexp.MustCompile(ResultPatternSignedQuantity)
	huge := new(big.Int).Lsh(big.NewInt(1), 100)
	for want, n := range map[string]*big.Int{
		"0x0":                           new(big.Int).Neg(new(big.Int)),
		"0x1a":                          big.NewInt(26),
		"-0x1a":                         big.NewInt(-26),
		"-0x10000000000000000000000000": new(big.Int).Neg(huge),
	} {
		got := SignedQuantity(n)
		assert.Equal(t, want, got)
		assert.Regexp(t, signed, got)
	}
	assert.NotRegexp(t, signed, "-0x0")
	assert.Equal(t, "0x00000000000000000000000000000000000abcde", LowerAddress(common.HexToAddress("0xABCDE")))
}
