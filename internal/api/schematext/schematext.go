// Package schematext writes a GraphQL schema as normalized text: its root
// types, types with their interfaces or union members, fields, arguments and
// input fields with their default values, and enum values, with deprecations,
// one sorted line each. Descriptions and directive definitions are left out.
// The same schema gives the same text in every process. The API schema
// snapshots are this text, and GET /version serves its hash.
package schematext

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/graphql-go/graphql"
)

// query asks for everything the text names. A type reference is followed
// through four list and non-null wrappers, such as [[Name!]!].
const query = `{ __schema {
  queryType { name } mutationType { name } subscriptionType { name }
  types { name kind
    fields(includeDeprecated: true) { name args { name defaultValue type { ...T } } type { ...T } isDeprecated deprecationReason }
    inputFields { name defaultValue type { ...T } }
    enumValues(includeDeprecated: true) { name isDeprecated deprecationReason }
    interfaces { name }
    possibleTypes { name }
  }
} }
fragment T on __Type { kind name ofType { kind name ofType { kind name ofType { kind name ofType { kind name } } } } }`

// Of returns the text of schema. It runs an introspection query over the
// schema alone: it calls no resolver of the schema's own and reads no data.
func Of(schema graphql.Schema) (string, error) {
	res := graphql.Do(graphql.Params{Schema: schema, RequestString: query})
	if len(res.Errors) > 0 {
		return "", fmt.Errorf("introspect the schema: %w", errors.New(res.Errors[0].Message))
	}
	root, ok := asMap(res.Data)["__schema"].(map[string]any)
	if !ok {
		return "", errors.New("introspect the schema: no __schema in the answer")
	}

	var lines []string
	for _, name := range []string{"queryType", "mutationType", "subscriptionType"} {
		if r := asMap(root[name]); r != nil {
			lines = append(lines, fmt.Sprintf("schema %s: %v", name, r["name"]))
		}
	}
	for _, ty := range asList(root["types"]) {
		lines = appendType(lines, asMap(ty))
	}
	slices.Sort(lines)
	return strings.Join(lines, "\n") + "\n", nil
}

// appendType appends the lines of one type; introspection's own types have
// none.
func appendType(lines []string, t map[string]any) []string {
	name := fmt.Sprint(t["name"])
	if strings.HasPrefix(name, "__") {
		return lines
	}
	line := fmt.Sprintf("%s %s", t["kind"], name)
	// An interface's possible types are its implementations, which name it
	// themselves; a union's members are named only here.
	if implemented := names(t["interfaces"]); len(implemented) > 0 {
		line += " implements " + strings.Join(implemented, " & ")
	}
	if t["kind"] == "UNION" {
		line += " = " + strings.Join(names(t["possibleTypes"]), " | ")
	}
	lines = append(lines, line)
	for _, f := range asList(t["fields"]) {
		field := asMap(f)
		var args []string
		for _, a := range asList(field["args"]) {
			args = append(args, inputValue(asMap(a)))
		}
		slices.Sort(args) // graphql-go keeps arguments in a map
		lines = append(lines, fmt.Sprintf("%s.%v(%s): %s%s", name, field["name"], strings.Join(args, ", "),
			typeRef(asMap(field["type"])), deprecation(field)))
	}
	for _, f := range asList(t["inputFields"]) {
		lines = append(lines, name+"."+inputValue(asMap(f)))
	}
	for _, e := range asList(t["enumValues"]) {
		value := asMap(e)
		lines = append(lines, fmt.Sprintf("%s = %v%s", name, value["name"], deprecation(value)))
	}
	return lines
}

// inputValue writes an argument or input field: name: Type = default.
func inputValue(v map[string]any) string {
	out := fmt.Sprintf("%v: %s", v["name"], typeRef(asMap(v["type"])))
	if def, ok := v["defaultValue"].(string); ok {
		out += " = " + def
	}
	return out
}

// deprecation is the mark of a deprecated field or enum value, "" for others.
func deprecation(v map[string]any) string {
	if v["isDeprecated"] != true {
		return ""
	}
	return fmt.Sprintf(" @deprecated(%q)", v["deprecationReason"])
}

// names returns the names of a list of types, sorted: graphql-go keeps some
// in maps.
func names(v any) []string {
	var out []string
	for _, t := range asList(v) {
		out = append(out, fmt.Sprint(asMap(t)["name"]))
	}
	slices.Sort(out)
	return out
}

// typeRef writes a type reference as GraphQL does: [Name!]!.
func typeRef(t map[string]any) string {
	if t == nil {
		return "?"
	}
	switch t["kind"] {
	case "NON_NULL":
		return typeRef(asMap(t["ofType"])) + "!"
	case "LIST":
		return "[" + typeRef(asMap(t["ofType"])) + "]"
	}
	return fmt.Sprint(t["name"])
}

func asMap(v any) map[string]any {
	m, _ := v.(map[string]any)
	return m
}

func asList(v any) []any {
	l, _ := v.([]any)
	return l
}
