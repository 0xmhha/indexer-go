// Package schematest checks the answers of JSON-RPC methods against the
// result schemas of an OpenRPC document, for tests of this repository and of
// the projects that add methods.
//
// It checks both ways: a value must match its schema, and an object may hold
// no member the schema does not describe, unless it says additionalProperties.
// The published schemas do not forbid further members, because a result may
// gain them; this check is how a server finds the ones it forgot to describe.
package schematest

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"regexp"
	"slices"
	"strings"
)

const refPrefix = "#/components/schemas/"

// Document is the part of an OpenRPC document that describes results.
type Document struct {
	methods []string
	results map[string]map[string]any
	shapes  map[string]map[string]any
}

// Load reads a document.
func Load(document []byte) (*Document, error) {
	var doc struct {
		Methods []struct {
			Name   string `json:"name"`
			Result struct {
				Schema map[string]any `json:"schema"`
			} `json:"result"`
		} `json:"methods"`
		Components struct {
			Schemas map[string]map[string]any `json:"schemas"`
		} `json:"components"`
	}
	if err := json.Unmarshal(document, &doc); err != nil {
		return nil, fmt.Errorf("schematest: read the document: %w", err)
	}
	d := &Document{results: map[string]map[string]any{}, shapes: doc.Components.Schemas}
	for _, m := range doc.Methods {
		d.methods = append(d.methods, m.Name)
		d.results[m.Name] = m.Result.Schema
	}
	return d, nil
}

// Methods returns the names of the methods of the document, in its order.
func (d *Document) Methods() []string { return slices.Clone(d.methods) }

// Described reports whether the result of method has a schema.
func (d *Document) Described(method string) bool { return len(d.results[method]) > 0 }

// CheckResult returns where result disagrees with the schema of the result of
// method. A method without a described result is a disagreement.
func (d *Document) CheckResult(method string, result json.RawMessage) []string {
	if !d.Described(method) {
		return []string{method + ": the result is not described"}
	}
	return d.check(method, d.results[method], result)
}

// CheckShape returns where value disagrees with the shared shape name.
func (d *Document) CheckShape(name string, value json.RawMessage) []string {
	shape, ok := d.shapes[name]
	if !ok {
		return []string{"there is no shape " + name}
	}
	return d.check(name, shape, value)
}

func (d *Document) check(at string, schema map[string]any, raw json.RawMessage) []string {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	var value any
	if err := decoder.Decode(&value); err != nil {
		return []string{at + ": " + err.Error()}
	}
	if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
		return []string{at + ": something follows the value"}
	}
	if name := repeatedMember(json.NewDecoder(bytes.NewReader(raw))); name != "" {
		return []string{at + ": member " + name + " is written twice"}
	}
	return d.value(at, schema, value)
}

// repeatedMember returns the name of a member an object of the value holds
// twice, which decoding hides, or "". The value is known to be valid.
func repeatedMember(decoder *json.Decoder) string {
	token, err := decoder.Token()
	if err != nil || token != json.Delim('{') && token != json.Delim('[') {
		return ""
	}
	seen := map[string]bool{}
	for decoder.More() {
		if token == json.Delim('{') {
			name, _ := decoder.Token()
			text, _ := name.(string)
			if seen[text] {
				return text
			}
			seen[text] = true
		}
		if name := repeatedMember(decoder); name != "" {
			return name
		}
	}
	_, _ = decoder.Token() // the closing delimiter
	return ""
}

func (d *Document) value(at string, schema map[string]any, value any) []string {
	var problems []string
	fail := func(format string, args ...any) {
		problems = append(problems, at+": "+fmt.Sprintf(format, args...))
	}
	if ref, ok := schema["$ref"].(string); ok {
		shape, ok := d.shapes[strings.TrimPrefix(ref, refPrefix)]
		if !ok {
			fail("$ref %s does not resolve", ref)
			return problems
		}
		return d.value(at, shape, value)
	}
	if forms, ok := schema["anyOf"].([]any); ok {
		var refused []string
		for _, form := range forms {
			form, _ := form.(map[string]any)
			found := d.value(at, form, value)
			if len(found) == 0 {
				return nil
			}
			refused = append(refused, found...)
		}
		fail("no form of anyOf takes the value: %s", strings.Join(refused, "; "))
		return problems
	}
	for _, key := range slices.Sorted(maps.Keys(schema)) {
		switch key {
		case "type", "pattern", "enum", "properties", "required", "additionalProperties", "items", "description":
		default:
			fail("unknown schema keyword %q", key)
		}
	}
	if want, ok := schema["type"].(string); ok && !isType(want, value) {
		fail("%#v is not of type %s", value, want)
		return problems
	}
	if pattern, ok := schema["pattern"].(string); ok {
		s, isString := value.(string)
		if matched, err := regexp.MatchString(pattern, s); err != nil || !isString || !matched {
			fail("%#v does not match %s", value, pattern)
		}
	}
	if values, ok := schema["enum"].([]any); ok && !slices.Contains(values, value) {
		fail("%#v is not one of %v", value, values)
	}
	switch v := value.(type) {
	case []any:
		if items, ok := schema["items"].(map[string]any); ok {
			for i, item := range v {
				problems = append(problems, d.value(fmt.Sprintf("%s[%d]", at, i), items, item)...)
			}
		}
	case map[string]any:
		// A schema without a type says nothing about the members.
		if schema["type"] == "object" {
			problems = append(problems, d.members(at, schema, v)...)
		}
	}
	return problems
}

func (d *Document) members(at string, schema, object map[string]any) []string {
	var problems []string
	properties, _ := schema["properties"].(map[string]any)
	others, open := schema["additionalProperties"].(map[string]any)
	for _, name := range slices.Sorted(maps.Keys(object)) {
		member, described := properties[name].(map[string]any)
		switch {
		case described:
			problems = append(problems, d.value(at+"."+name, member, object[name])...)
		case open:
			problems = append(problems, d.value(at+"."+name, others, object[name])...)
		default:
			problems = append(problems, at+": member "+name+" is not described")
		}
	}
	required, _ := schema["required"].([]any)
	for _, name := range required {
		if n, _ := name.(string); !hasMember(object, n) {
			problems = append(problems, fmt.Sprintf("%s: member %s is missing", at, n))
		}
	}
	return problems
}

func hasMember(object map[string]any, name string) bool {
	_, ok := object[name]
	return ok
}

// isType reports whether value, as decoded with numbers kept, is of the JSON
// Schema type want.
func isType(want string, value any) bool {
	switch v := value.(type) {
	case nil:
		return want == "null"
	case bool:
		return want == "boolean"
	case string:
		return want == "string"
	case []any:
		return want == "array"
	case map[string]any:
		return want == "object"
	case json.Number:
		return want == "number" || want == "integer" && !strings.ContainsAny(v.String(), ".eE")
	}
	return false
}
