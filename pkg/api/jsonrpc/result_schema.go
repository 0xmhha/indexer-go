package jsonrpc

// How the result of a method is described in the version 2 OpenRPC document:
// a part of JSON Schema, with the shapes many methods answer shared by name
// (result_shapes.go). A published result may gain members and nothing else
// (TestV2DocumentOnlyGrows), so no schema forbids further members.

import (
	"errors"
	"fmt"
	"slices"
)

// ResultType is the kind of JSON value a result takes.
type ResultType string

// The result types.
const (
	ResultString  ResultType = "string"
	ResultInteger ResultType = "integer"
	ResultNumber  ResultType = "number"
	ResultBoolean ResultType = "boolean"
	ResultNull    ResultType = "null"
	ResultObject  ResultType = "object"
	ResultArray   ResultType = "array"
)

// ResultSchema describes a value a method answers. It names a shared shape
// (Ref), or one of several forms (AnyOf), or a type with what bounds it; with
// none of the three it takes any value, which only a part of a result may.
type ResultSchema struct {
	Type ResultType
	// Ref is the name of a shared shape, such as "Block".
	Ref   string
	AnyOf []ResultSchema
	// Pattern and Enum bound a string.
	Pattern string
	Enum    []string
	// Properties are the members an object may hold, and Required the names
	// of those it always holds.
	Properties []ResultMember
	Required   []string
	// AdditionalProperties describes the members of an object that Properties
	// does not name; nil means there are none.
	AdditionalProperties *ResultSchema
	// Items describes the elements of an array.
	Items       *ResultSchema
	Description string
}

// ResultMember is one member of an object result.
type ResultMember struct {
	Name   string
	Schema ResultSchema
}

// The forms of the strings results hold, as ECMA 262 patterns: hex is in
// lower case, and a quantity has no leading zero.
const (
	ResultPatternQuantity = `^0x(0|[1-9a-f][0-9a-f]*)$`
	// ResultPatternSignedQuantity is a quantity that may be negative; zero
	// has no sign.
	ResultPatternSignedQuantity = `^(0x0|-?0x[1-9a-f][0-9a-f]*)$`
	ResultPatternAddress        = `^0x[0-9a-f]{40}$`
	ResultPatternHash           = `^0x[0-9a-f]{64}$`
	ResultPatternData           = `^0x([0-9a-f]{2})*$`
)

// schema returns the JSON Schema of the value.
func (s ResultSchema) schema() map[string]any {
	out := map[string]any{}
	if s.Description != "" {
		out["description"] = s.Description
	}
	if s.Ref != "" {
		out["$ref"] = "#/components/schemas/" + s.Ref
	}
	if len(s.AnyOf) > 0 {
		forms := make([]any, len(s.AnyOf))
		for i, form := range s.AnyOf {
			forms[i] = form.schema()
		}
		out["anyOf"] = forms
	}
	if s.Type != "" {
		out["type"] = s.Type
	}
	if s.Pattern != "" {
		out["pattern"] = s.Pattern
	}
	if len(s.Enum) > 0 {
		out["enum"] = s.Enum
	}
	if len(s.Properties) > 0 {
		properties := make(map[string]any, len(s.Properties))
		for _, m := range s.Properties {
			properties[m.Name] = m.Schema.schema()
		}
		out["properties"] = properties
	}
	if len(s.Required) > 0 {
		out["required"] = s.Required
	}
	if s.AdditionalProperties != nil {
		out["additionalProperties"] = s.AdditionalProperties.schema()
	}
	if s.Items != nil {
		out["items"] = s.Items.schema()
	}
	return out
}

// isAny reports whether the schema takes any value.
func (s ResultSchema) isAny() bool { return s.Type == "" && s.Ref == "" && len(s.AnyOf) == 0 }

// checkResult returns why a result cannot be described, or nil.
func checkResult(result *ResultSchema) error {
	if result == nil {
		return nil
	}
	if result.isAny() {
		return errors.New("it names no type, shape or forms")
	}
	return checkResultSchema(*result, resultShapes())
}

func checkResultSchema(s ResultSchema, shapes map[string]ResultSchema) error {
	switch s.Type {
	case "", ResultString, ResultInteger, ResultNumber, ResultBoolean, ResultNull, ResultObject, ResultArray:
	default:
		return fmt.Errorf("unknown type %q", s.Type)
	}
	named := 0
	for _, given := range []bool{s.Type != "", s.Ref != "", len(s.AnyOf) > 0} {
		if given {
			named++
		}
	}
	switch {
	case named > 1:
		return errors.New("give one of a type, a ref and anyOf")
	case s.Ref != "" && shapes[s.Ref].isAny():
		return fmt.Errorf("unknown shape %q", s.Ref)
	case s.Type != ResultString && (s.Pattern != "" || s.Enum != nil):
		return errors.New("a pattern or enum bounds a string only")
	case s.Type != ResultObject && (s.Properties != nil || s.Required != nil || s.AdditionalProperties != nil):
		return errors.New("only an object has members")
	case s.Type != ResultArray && s.Items != nil:
		return errors.New("only an array has items")
	case s.Enum != nil && len(s.Enum) == 0:
		return errors.New("an empty enum")
	}
	for i, value := range s.Enum {
		if slices.Contains(s.Enum[:i], value) {
			return fmt.Errorf("enum value %q is listed twice", value)
		}
	}
	if err := checkPattern(s.Pattern); err != nil {
		return err
	}
	for i, form := range s.AnyOf {
		if err := checkResultSchema(form, shapes); err != nil {
			return fmt.Errorf("anyOf[%d]: %w", i, err)
		}
	}
	members := make(map[string]bool, len(s.Properties))
	for _, m := range s.Properties {
		if m.Name == "" {
			return errors.New("a member has no name")
		}
		if members[m.Name] {
			return fmt.Errorf("member %q is described twice", m.Name)
		}
		members[m.Name] = true
		if err := checkResultSchema(m.Schema, shapes); err != nil {
			return fmt.Errorf("%q: %w", m.Name, err)
		}
	}
	for i, name := range s.Required {
		if !members[name] {
			return fmt.Errorf("required member %q is not described", name)
		}
		if slices.Contains(s.Required[:i], name) {
			return fmt.Errorf("member %q is required twice", name)
		}
	}
	if s.AdditionalProperties != nil {
		if err := checkResultSchema(*s.AdditionalProperties, shapes); err != nil {
			return fmt.Errorf("additionalProperties: %w", err)
		}
	}
	if s.Items != nil {
		if err := checkResultSchema(*s.Items, shapes); err != nil {
			return fmt.Errorf("items: %w", err)
		}
	}
	return nil
}
