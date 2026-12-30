package mcp

import (
	"encoding/json"
	"regexp"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/require"
)

func testSchema() *Schema {
	return &Schema{Type: TypeObject, Required: []string{"name"}, Properties: map[string]*Schema{
		"name":  {Type: TypeString, MaxLength: 4},
		"hash":  {Type: TypeString, MaxLength: 6, Pattern: "^0x[0-9a-f]+$"},
		"kind":  {Type: TypeString, Enum: []string{"a", "b"}},
		"limit": {Type: TypeInteger, Minimum: 1, Maximum: 100},
		"full":  {Type: TypeBoolean},
		"list":  {Type: TypeArray, MaxItems: 2, Items: &Schema{Type: TypeInteger, Minimum: -5, Maximum: 5}},
		"sub": {Type: TypeObject, Required: []string{"x"}, Properties: map[string]*Schema{
			"x": {Type: TypeBoolean},
		}},
	}}
}

// conforms evaluates the published JSON Schema, for the keywords this package
// writes, without the code under test.
func conforms(t testing.TB, schema map[string]any, v any) bool {
	for key := range schema {
		require.Contains(t, []string{"type", "properties", "required", "additionalProperties", "maxLength",
			"pattern", "enum", "minimum", "maximum", "items", "maxItems", "description"}, key)
	}
	switch schema["type"] {
	case "object":
		o, ok := v.(map[string]any)
		if !ok || schema["additionalProperties"] != false {
			return false
		}
		required, _ := schema["required"].([]any)
		for _, name := range required {
			if _, ok := o[name.(string)]; !ok {
				return false
			}
		}
		props := schema["properties"].(map[string]any)
		for name, value := range o {
			p, ok := props[name].(map[string]any)
			if !ok || !conforms(t, p, value) {
				return false
			}
		}
		return true
	case "string":
		s, ok := v.(string)
		if !ok {
			return false
		}
		if max, ok := schema["maxLength"].(float64); ok && utf8.RuneCountInString(s) > int(max) {
			return false
		}
		if p, ok := schema["pattern"].(string); ok && !regexp.MustCompile(p).MatchString(s) {
			return false
		}
		enum, ok := schema["enum"].([]any)
		return !ok || slices.Contains(enum, any(s))
	case "integer":
		n, ok := v.(float64)
		return ok && n == float64(int64(n)) && n >= schema["minimum"].(float64) && n <= schema["maximum"].(float64)
	case "boolean":
		_, ok := v.(bool)
		return ok
	case "array":
		a, ok := v.([]any)
		if !ok || len(a) > int(schema["maxItems"].(float64)) {
			return false
		}
		items := schema["items"].(map[string]any)
		return !slices.ContainsFunc(a, func(e any) bool { return !conforms(t, items, e) })
	}
	t.Fatalf("unknown type %v", schema["type"])
	return false
}

var argumentCases = map[string]bool{
	`{"name":"abcd"}`: true,
	`{"name":"éééé","hash":"0xab","kind":"a","limit":100,"full":false,"list":[-5,5],"sub":{"x":true}}`: true,
	`{}`:                                           false,
	`{"name":"abcde"}`:                             false,
	`{"name":1}`:                                   false,
	`{"name":null}`:                                false,
	`{"Name":"a"}`:                                 false,
	`{"name":"a","extra":1}`:                       false,
	`{"name":"a","hash":"ab"}`:                     false,
	`{"name":"a","hash":"0xabcde"}`:                false,
	`{"name":"a","hash":"0xab\n"}`:                 false,
	`{"name":"a","kind":"c"}`:                      false,
	`{"name":"a","limit":0}`:                       false,
	`{"name":"a","limit":101}`:                     false,
	`{"name":"a","limit":1.5}`:                     false,
	`{"name":"a","limit":"1"}`:                     false,
	`{"name":"a","limit":99999999999999999999999}`: false,
	`{"name":"a","full":0}`:                        false,
	`{"name":"a","list":[1,2,3]}`:                  false,
	`{"name":"a","list":[6]}`:                      false,
	`{"name":"a","list":{}}`:                       false,
	`{"name":"a","sub":{}}`:                        false,
	`{"name":"a","sub":{"x":true,"y":1}}`:          false,
	`[]`:                                           false,
	`null`:                                         false,
}

func TestSchemaPublishesWhatItChecks(t *testing.T) {
	s := testSchema()
	require.NoError(t, s.Validate())
	var published map[string]any
	require.NoError(t, json.Unmarshal(s.JSONSchema(), &published))
	for args, ok := range argumentCases {
		err := s.Check(json.RawMessage(args))
		require.Equal(t, ok, err == nil, "%s: %v", args, err)
		var v any
		require.NoError(t, json.Unmarshal([]byte(args), &v))
		require.Equal(t, ok, conforms(t, published, v), args)
	}
}

// Stricter than JSON Schema on purpose: an integer is written as one, a name
// appears once and nesting is bounded.
func TestSchemaStrictness(t *testing.T) {
	s := testSchema()
	for _, args := range []string{
		`{"name":"a","limit":1.0}`, `{"name":"a","limit":1e1}`, `{"name":"a","limit":1e999999999}`,
		`{"name":"a","name":"b"}`, `{"name":"a","sub":{"x":true,"x":true}}`,
		`{"name":` + strings.Repeat("[", 100) + strings.Repeat("]", 100) + `}`,
		`{"name":"a"} 1`,
	} {
		require.Error(t, s.Check(json.RawMessage(args)), args)
	}
}

func TestMalformedSchemaIsRefused(t *testing.T) {
	for name, s := range map[string]*Schema{
		"no type":          {},
		"unbounded string": {Type: TypeString},
		"bad pattern":      {Type: TypeString, MaxLength: 1, Pattern: "("},
		"no range":         {Type: TypeInteger},
		"inverted range":   {Type: TypeInteger, Minimum: 2, Maximum: 1},
		"unbounded array":  {Type: TypeArray, Items: &Schema{Type: TypeBoolean}},
		"no items":         {Type: TypeArray, MaxItems: 1},
		"unknown required": {Type: TypeObject, Required: []string{"x"}},
		"bad property":     {Type: TypeObject, Properties: map[string]*Schema{"x": {}}},
	} {
		require.Error(t, s.Validate(), name)
	}
}

// A tool whose argument type is defined elsewhere brings its own schema and
// check.
type ownArguments struct{ schema string }

func (o ownArguments) JSONSchema() json.RawMessage { return json.RawMessage(o.schema) }

func (ownArguments) Check(raw json.RawMessage) error {
	if strings.Contains(string(raw), `"ok":true`) {
		return nil
	}
	return Invalid("ok must be true")
}

func TestOwnArguments(t *testing.T) {
	cfg := fixtureConfig()
	cfg.Tools = []Tool{fakeTool{name: "own", input: ownArguments{`{"type":"object"}`}, fn: echoTool().Call}}
	c := serve(t, newServer(t, cfg))
	call := func(args string) (string, bool) {
		return toolText(t, c.ask(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"own","arguments":`+args+`,`+modernMeta+`}}`))
	}
	_, isError := call(`{"ok":true}`)
	require.False(t, isError)
	text, isError := call(`{"ok":false}`)
	require.True(t, isError)
	require.Equal(t, "invalid arguments: ok must be true", text)
	for _, args := range []string{`[]`, `null`, `"x"`} {
		text, isError = call(args)
		require.True(t, isError)
		require.Equal(t, "invalid arguments: must be an object", text)
	}
	require.NoError(t, c.end())
}

func TestNewRefusesBadRegistrations(t *testing.T) {
	for name, cfg := range map[string]Config{
		"duplicate tool":     {Tools: []Tool{echoTool(), echoTool()}},
		"tool name":          {Tools: []Tool{fakeTool{name: "a b"}}},
		"long tool name":     {Tools: []Tool{fakeTool{name: strings.Repeat("a", 129)}}},
		"input not object":   {Tools: []Tool{fakeTool{name: "a", input: &Schema{Type: TypeBoolean}}}},
		"own not object":     {Tools: []Tool{fakeTool{name: "a", input: ownArguments{`{"type":"array"}`}}}},
		"duplicate resource": {Resources: []Resource{fakeResource{uri: "a://b"}, fakeResource{uri: "a://b"}}},
		"duplicate template": {Templates: []ResourceTemplate{fakeTemplate{}, fakeTemplate{}}},
		"duplicate prompt":   {Prompts: []Prompt{fakePrompt{}, fakePrompt{}}},
	} {
		_, err := New(cfg)
		require.Error(t, err, name)
	}
}

// Lists come in the order of the names, not of registration.
func TestListOrder(t *testing.T) {
	noop := echoTool().Call
	cfg := Config{Tools: []Tool{fakeTool{name: "b", fn: noop}, fakeTool{name: "a", fn: noop, output: &Schema{Type: TypeObject}}}}
	c := serve(t, newServer(t, cfg))
	tools := resultOf(t, c.ask(`{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{`+modernMeta+`}}`))["tools"].([]any)
	require.Equal(t, "a", tools[0].(map[string]any)["name"])
	require.Contains(t, tools[0], "outputSchema")
	require.Equal(t, "b", tools[1].(map[string]any)["name"])
	require.NotContains(t, tools[1], "outputSchema")
	empty := resultOf(t, c.ask(`{"jsonrpc":"2.0","id":2,"method":"prompts/list","params":{`+modernMeta+`}}`))
	require.Equal(t, []any{}, empty["prompts"])
	require.NoError(t, c.end())
}

func FuzzArguments(f *testing.F) {
	for args := range argumentCases {
		f.Add(args)
	}
	s := testSchema()
	var published map[string]any
	require.NoError(f, json.Unmarshal(s.JSONSchema(), &published))
	f.Fuzz(func(t *testing.T, args string) {
		err := s.Check(json.RawMessage(args))
		var v any
		decodeErr := json.Unmarshal([]byte(args), &v)
		if err != nil {
			return
		}
		// What is accepted conforms to what is published.
		require.NoError(t, decodeErr)
		require.True(t, conforms(t, published, v), args)
	})
}

// A string can have a least length.
func TestSchemaMinimumLength(t *testing.T) {
	s := &Schema{Type: TypeString, MinLength: 2, MaxLength: 4}
	require.NoError(t, s.Validate())
	require.JSONEq(t, `{"type":"string","minLength":2,"maxLength":4}`, string(s.JSONSchema()))
	require.NoError(t, s.Check(json.RawMessage(`"éé"`)))
	require.Error(t, s.Check(json.RawMessage(`"é"`)))
	require.Error(t, (&Schema{Type: TypeString, MinLength: 5, MaxLength: 4}).Validate())
}
