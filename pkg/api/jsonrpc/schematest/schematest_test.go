package schematest_test

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/0xmhha/indexer-go/pkg/api/jsonrpc/schematest"
)

const document = `{"methods":[
	{"name":"m","result":{"name":"result","schema":{"anyOf":[{"$ref":"#/components/schemas/B"},{"type":"null"}]}}},
	{"name":"n","result":{"name":"result","schema":{}}}],
	"components":{"schemas":{"B":{"type":"object","properties":{
		"h":{"type":"string","pattern":"^0x[0-9a-f]+$","description":"d"},
		"e":{"type":"string","enum":["x"]},
		"b":{"type":"boolean"},
		"i":{"type":"integer"},
		"n":{"type":"number"},
		"l":{"type":"array","items":{"type":"object","properties":{"k":{"type":"string"}},"required":["k"]}},
		"m":{"type":"object","additionalProperties":{"type":"string"}},
		"x":{"type":"object","additionalProperties":{}}},
		"required":["h"]}}}}`

func TestCheck(t *testing.T) {
	d, err := schematest.Load([]byte(document))
	require.NoError(t, err)
	assert.Equal(t, []string{"m", "n"}, d.Methods())
	assert.True(t, d.Described("m"))
	assert.False(t, d.Described("n"))

	for name, value := range map[string]string{
		"null":      `null`,
		"every one": `{"h":"0xab","e":"x","b":true,"i":-3,"n":1.5,"l":[{"k":""}],"m":{"z":"1"},"x":{"z":[1,{}]}}`,
		"required":  `{"h":"0x1"}`,
	} {
		assert.Empty(t, d.CheckResult("m", json.RawMessage(value)), name)
		if value != `null` {
			assert.Empty(t, d.CheckShape("B", json.RawMessage(value)), name)
		}
	}
	for name, value := range map[string]string{
		"undescribed member":        `{"h":"0x1","z":1}`,
		"undescribed inner member":  `{"h":"0x1","l":[{"k":"","z":1}]}`,
		"missing member":            `{}`,
		"missing inner member":      `{"h":"0x1","l":[{}]}`,
		"pattern":                   `{"h":"0xAB"}`,
		"enum":                      `{"h":"0x1","e":"y"}`,
		"string expected":           `{"h":1}`,
		"null where none":           `{"h":null}`,
		"not an integer":            `{"h":"0x1","i":1.5}`,
		"map value":                 `{"h":"0x1","m":{"z":1}}`,
		"not an object":             `[]`,
		"not an array":              `{"h":"0x1","l":{}}`,
		"not a boolean":             `{"h":"0x1","b":"true"}`,
		"member twice":              `{"h":"0x1","h":"0x1"}`,
		"inner member twice":        `{"h":"0x1","l":[{"k":""},{"k":"","k":""}]}`,
		"not readable":              `{`,
		"something after the value": `null null`,
	} {
		assert.NotEmpty(t, d.CheckResult("m", json.RawMessage(value)), name)
	}
	assert.NotEmpty(t, d.CheckResult("n", json.RawMessage(`1`)), "a result without a description")
	assert.NotEmpty(t, d.CheckResult("none", json.RawMessage(`1`)), "an unknown method")
	assert.NotEmpty(t, d.CheckShape("none", json.RawMessage(`1`)), "an unknown shape")
}

// A keyword the check does not know is a problem, not something it skips.
func TestCheckRefusesAnUnknownKeyword(t *testing.T) {
	d, err := schematest.Load([]byte(`{"methods":[{"name":"m","result":{"schema":{"type":"string","format":"f"}}}]}`))
	require.NoError(t, err)
	assert.NotEmpty(t, d.CheckResult("m", json.RawMessage(`"a"`)))
}
