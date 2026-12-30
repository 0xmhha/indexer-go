package jsonrpc

import (
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

// checkDocument is a structural check of an OpenRPC 1.3 document, for the
// parts this package writes. It is not the official meta schema. Members and
// schema keywords it does not know are problems, so a new one must be added
// here on purpose.
func checkDocument(raw []byte) []string {
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		return []string{err.Error()}
	}
	c := &checker{doc: doc}
	c.members("document", doc, "openrpc", "info", "methods", "components")
	c.components(doc)
	if v, _ := doc["openrpc"].(string); !regexp.MustCompile(`^1\.3\.\d+$`).MatchString(v) {
		c.fail("openrpc: %q is not a 1.3 version", v)
	}
	info, _ := doc["info"].(map[string]any)
	c.members("info", info, "title", "version", "description")
	c.text("info", info, "title")
	c.text("info", info, "version")
	methods, ok := doc["methods"].([]any)
	if !ok {
		c.fail("methods is not a list")
	}
	seen := map[string]bool{}
	for i, m := range methods {
		method, _ := m.(map[string]any)
		name := c.text(fmt.Sprintf("methods[%d]", i), method, "name")
		if seen[name] {
			c.fail("method %s is listed twice", name)
		}
		seen[name] = true
		c.method(name, method)
	}
	return c.problems
}

type checker struct {
	doc      map[string]any
	problems []string
}

func (c *checker) fail(format string, args ...any) {
	c.problems = append(c.problems, fmt.Sprintf(format, args...))
}

func (c *checker) members(at string, object map[string]any, known ...string) {
	for key := range object {
		if !slices.Contains(known, key) && !strings.HasPrefix(key, "x-") {
			c.fail("%s: unknown member %q", at, key)
		}
	}
}

func (c *checker) text(at string, object map[string]any, key string) string {
	v, _ := object[key].(string)
	if v == "" {
		c.fail("%s: %s is not a non-empty string", at, key)
	}
	return v
}

// components checks the error map and the shared shapes, the parts of
// components written.
func (c *checker) components(doc map[string]any) {
	v, present := doc["components"]
	if !present {
		return
	}
	components, _ := v.(map[string]any)
	c.members("components", components, "errors", "schemas")
	shapes, _ := components["schemas"].(map[string]any)
	for name, shape := range shapes {
		c.schema("components.schemas."+name, shape)
	}
	errs, ok := components["errors"].(map[string]any)
	if !ok {
		c.fail("components: errors is not an object")
	}
	for name, e := range errs {
		entry, _ := e.(map[string]any)
		c.members("components.errors."+name, entry, "code", "message", "data")
		if code, ok := entry["code"].(float64); !ok || code != float64(int(code)) {
			c.fail("%s: error code %v is not an integer", name, entry["code"])
		}
		c.text("components.errors."+name, entry, "message")
	}
}

func (c *checker) flag(at string, object map[string]any, key string) bool {
	v, present := object[key]
	b, ok := v.(bool)
	if present && !ok {
		c.fail("%s: %s is not a boolean", at, key)
	}
	return b
}

func (c *checker) method(name string, m map[string]any) {
	c.members(name, m, "name", "summary", "description", "paramStructure", "params", "result", "errors", "deprecated")
	c.flag(name, m, "deprecated")
	structure, present := m["paramStructure"]
	if present && !slices.Contains([]any{"by-name", "by-position", "either"}, structure) {
		c.fail("%s: paramStructure %v", name, structure)
	}
	params, ok := m["params"].([]any)
	if !ok {
		c.fail("%s: params is not a list", name)
	}
	seen, optionalSeen := map[string]bool{}, false
	for i, p := range params {
		param, _ := p.(map[string]any)
		at := fmt.Sprintf("%s.params[%d]", name, i)
		pname := c.descriptor(at, param)
		if seen[pname] {
			c.fail("%s: param %s is listed twice", name, pname)
		}
		seen[pname] = true
		required := c.flag(at, param, "required")
		if required && optionalSeen {
			c.fail("%s: required param %s follows an optional one", name, pname)
		}
		optionalSeen = optionalSeen || !required
	}
	result, _ := m["result"].(map[string]any)
	c.descriptor(name+".result", result)
	errs, present := m["errors"]
	list, ok := errs.([]any)
	if present && !ok {
		c.fail("%s: errors is not a list", name)
	}
	for _, e := range list {
		entry, _ := e.(map[string]any)
		c.members(name+".errors", entry, "code", "message", "data")
		if code, ok := entry["code"].(float64); !ok || code != float64(int(code)) {
			c.fail("%s: error code %v is not an integer", name, entry["code"])
		}
		c.text(name+".errors", entry, "message")
	}
}

// descriptor checks a content descriptor and returns its name.
func (c *checker) descriptor(at string, d map[string]any) string {
	c.members(at, d, "name", "summary", "description", "required", "schema", "deprecated")
	c.schema(at, d["schema"])
	return c.text(at, d, "name")
}

func (c *checker) schema(at string, v any) {
	s, ok := v.(map[string]any)
	if !ok {
		c.fail("%s: schema is not an object", at)
		return
	}
	properties, _ := s["properties"].(map[string]any)
	for key, value := range s {
		switch key {
		case "type":
			if !slices.Contains([]any{"string", "number", "integer", "boolean", "object", "array", "null"}, value) {
				c.fail("%s: type %v", at, value)
			}
		case "pattern":
			pattern, ok := value.(string)
			if _, err := regexp.Compile(pattern); !ok || err != nil {
				c.fail("%s: pattern %v", at, value)
			}
		case "minimum", "maximum":
			if _, ok := value.(float64); !ok {
				c.fail("%s: %s %v", at, key, value)
			}
		case "minLength", "minItems", "maxItems":
			if n, ok := value.(float64); !ok || n < 0 || n != float64(int(n)) {
				c.fail("%s: %s %v", at, key, value)
			}
		case "description":
			if _, ok := value.(string); !ok {
				c.fail("%s: description %v", at, value)
			}
		case "anyOf":
			list, ok := value.([]any)
			if !ok || len(list) == 0 {
				c.fail("%s: anyOf is not a non-empty list", at)
			}
			for i, item := range list {
				c.schema(fmt.Sprintf("%s.anyOf[%d]", at, i), item)
			}
		case "items":
			c.schema(at+".items", value)
		case "additionalProperties":
			c.schema(at+".additionalProperties", value)
		case "enum":
			if list, ok := value.([]any); !ok || len(list) == 0 {
				c.fail("%s: enum is not a non-empty list", at)
			}
		case "properties":
			if properties == nil {
				c.fail("%s: properties is not an object", at)
			}
			for name, property := range properties {
				c.schema(at+"."+name, property)
			}
		case "required":
			list, ok := value.([]any)
			if !ok {
				c.fail("%s: required is not a list", at)
			}
			listed := map[any]bool{}
			for _, name := range list {
				if listed[name] {
					c.fail("%s: required %v is listed twice", at, name)
				}
				listed[name] = true
				if n, _ := name.(string); properties[n] == nil {
					c.fail("%s: required %v is not a property", at, name)
				}
			}
		case "$ref":
			c.ref(at, value)
		default:
			c.fail("%s: unknown schema keyword %q", at, key)
		}
	}
}

// ref checks that a local reference resolves in the document.
func (c *checker) ref(at string, v any) {
	ref, _ := v.(string)
	pointer, ok := strings.CutPrefix(ref, "#/")
	var node any = c.doc
	for _, part := range strings.Split(pointer, "/") {
		object, _ := node.(map[string]any)
		node = object[part]
	}
	if !ok || node == nil {
		c.fail("%s: $ref %v does not resolve", at, v)
	}
}

func TestDocumentCheckerRefuses(t *testing.T) {
	const good = `{"openrpc":"1.3.2","info":{"title":"t","version":"1"},"methods":[
		{"name":"a","paramStructure":"by-position",
		 "params":[{"name":"p","required":true,"schema":{"type":"string"}},{"name":"q","schema":{}}],
		 "result":{"name":"result","schema":{}},"errors":[{"code":-1,"message":"m"}]}]}`
	assert.Empty(t, checkDocument([]byte(good)))
	tests := map[string][2]string{
		"not a 1.3 version":       {`"1.3.2"`, `"2.0.0"`},
		"no info version":         {`,"version":"1"`, ``},
		"unknown member":          {`"name":"a",`, `"name":"a","nme":1,`},
		"no method name":          {`"name":"a",`, ``},
		"no params":               {`"params":`, `"x-params":`},
		"no result":               {`"result":{"name":"result","schema":{}},`, ``},
		"param structure":         {`"by-position"`, `"none"`},
		"required after optional": {`"params":[`, `"params":[{"name":"o","schema":{}},`},
		"duplicate param":         {`"name":"q"`, `"name":"p"`},
		"required not a boolean":  {`"required":true`, `"required":1`},
		"no schema":               {`,"schema":{}}],`, `}],`},
		"unknown keyword":         {`{"type":"string"}`, `{"typ":"string"}`},
		"unknown type":            {`{"type":"string"}`, `{"type":"text"}`},
		"bad pattern":             {`{"type":"string"}`, `{"pattern":"("}`},
		"empty anyOf":             {`{"type":"string"}`, `{"anyOf":[]}`},
		"required unknown name":   {`{"type":"string"}`, `{"type":"object","required":["z"]}`},
		"dangling ref":            {`{"type":"string"}`, `{"$ref":"#/components/schemas/x"}`},
		"fractional error code":   {`"code":-1`, `"code":1.5`},
		"no error message":        {`,"message":"m"`, ``},
		"the same by name": {`"paramStructure":"by-position",
		 "params":[`, `"paramStructure":"by-name",
		 "params":[{"name":"o","schema":{}},`},
		"required listed twice": {`{"type":"string"}`, `{"type":"object","properties":{"z":{}},"required":["z","z"]}`},
		"fractional minLength":  {`{"type":"string"}`, `{"type":"string","minLength":1.5}`},
		"fractional maxItems":   {`{"type":"string"}`, `{"type":"array","maxItems":1.5}`},
		"minimum not a number":  {`{"type":"string"}`, `{"type":"integer","minimum":"0"}`},
	}
	for name, edit := range tests {
		t.Run(name, func(t *testing.T) {
			bad := strings.Replace(good, edit[0], edit[1], 1)
			assert.NotEqual(t, good, bad, "the edit changes nothing")
			assert.NotEmpty(t, checkDocument([]byte(bad)))
		})
	}
	t.Run("two methods of a name", func(t *testing.T) {
		method := `{"name":"a","params":[],"result":{"name":"result","schema":{}}}`
		bad := `{"openrpc":"1.3.2","info":{"title":"t","version":"1"},"methods":[` + method + `,` + method + `]}`
		assert.NotEmpty(t, checkDocument([]byte(bad)))
	})
}
