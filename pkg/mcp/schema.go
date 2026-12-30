package mcp

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"
)

// Arguments describes and checks the arguments of a tool. Schema does both
// from one declaration; a tool whose argument type is defined elsewhere brings
// its own.
type Arguments interface {
	// JSONSchema is the published schema, with an object at its root.
	JSONSchema() json.RawMessage
	// Check refuses arguments the schema does not allow, with an error made
	// by Invalid. raw is an object without repeated names.
	Check(raw json.RawMessage) error
}

// Invalid is a refusal of arguments; the client reads its text.
func Invalid(reason string) error { return errors.New(reason) }

// Type is the JSON type of a Schema.
type Type string

// The types a Schema describes.
const (
	TypeObject  Type = "object"
	TypeString  Type = "string"
	TypeInteger Type = "integer"
	TypeBoolean Type = "boolean"
	TypeArray   Type = "array"
)

// Schema is a declaration that both writes a JSON Schema and checks a value
// against it. Every string, integer and array is bounded, and an object allows
// no other property. It is stricter than JSON Schema in one way: an integer is
// written without a fraction or an exponent.
type Schema struct {
	Type        Type
	Description string
	// MaxLength is the most code points of a string without Enum, MinLength
	// the least; zero is no least length.
	MinLength, MaxLength int
	// Pattern restricts a string. It is published as it is, so it keeps to
	// what RE2 and ECMA-262 read the same way.
	Pattern string
	Enum    []string
	// Minimum and Maximum are the inclusive range of an integer.
	Minimum, Maximum int64
	Items            *Schema
	MaxItems         int
	Properties       map[string]*Schema
	Required         []string
}

var _ Arguments = (*Schema)(nil)

// Validate reports a declaration that cannot be published as written.
func (s *Schema) Validate() error {
	switch s.Type {
	case TypeBoolean:
	case TypeString:
		if s.MaxLength <= 0 && len(s.Enum) == 0 {
			return errors.New("a string needs a maximum length or an enum")
		}
		if s.MinLength < 0 || (s.MaxLength > 0 && s.MinLength > s.MaxLength) {
			return errors.New("a string's least length is above its maximum")
		}
		if _, err := regexp.Compile(s.Pattern); err != nil {
			return fmt.Errorf("pattern: %w", err)
		}
	case TypeInteger:
		if s.Minimum >= s.Maximum {
			return errors.New("an integer needs a range")
		}
	case TypeArray:
		if s.MaxItems <= 0 || s.Items == nil {
			return errors.New("an array needs items and a maximum")
		}
		return s.Items.Validate()
	case TypeObject:
		for _, name := range s.Required {
			if _, ok := s.Properties[name]; !ok {
				return fmt.Errorf("required property %q is not declared", name)
			}
		}
		for name, p := range s.Properties {
			if err := p.Validate(); err != nil {
				return fmt.Errorf("property %q: %w", name, err)
			}
		}
	default:
		return fmt.Errorf("unknown type %q", s.Type)
	}
	return nil
}

// published is the JSON Schema of s.
func (s *Schema) published() map[string]any {
	out := map[string]any{"type": s.Type}
	if s.Description != "" {
		out["description"] = s.Description
	}
	switch s.Type {
	case TypeString:
		if s.MinLength > 0 {
			out["minLength"] = s.MinLength
		}
		if s.MaxLength > 0 {
			out["maxLength"] = s.MaxLength
		}
		if s.Pattern != "" {
			out["pattern"] = s.Pattern
		}
		if len(s.Enum) > 0 {
			out["enum"] = s.Enum
		}
	case TypeInteger:
		out["minimum"], out["maximum"] = s.Minimum, s.Maximum
	case TypeArray:
		out["items"], out["maxItems"] = s.Items.published(), s.MaxItems
	case TypeObject:
		properties := map[string]any{}
		for name, p := range s.Properties {
			properties[name] = p.published()
		}
		out["properties"], out["additionalProperties"] = properties, false
		if len(s.Required) > 0 {
			out["required"] = s.Required
		}
	}
	return out
}

// JSONSchema implements Arguments.
func (s *Schema) JSONSchema() json.RawMessage {
	// Maps, strings and integers always encode.
	raw, _ := encode(s.published())
	return raw
}

// Check implements Arguments.
func (s *Schema) Check(raw json.RawMessage) error {
	v, err := decodeStrict(raw)
	if err != nil {
		return Invalid(err.Error())
	}
	return s.check("", v)
}

func (s *Schema) check(path string, v any) error {
	refuse := func(format string, args ...any) error {
		if path == "" {
			return Invalid(fmt.Sprintf(format, args...))
		}
		return Invalid(path + ": " + fmt.Sprintf(format, args...))
	}
	switch s.Type {
	case TypeBoolean:
		if _, ok := v.(bool); !ok {
			return refuse("must be a boolean")
		}
	case TypeString:
		return s.checkString(v, refuse)
	case TypeInteger:
		n, ok := v.(json.Number)
		if !ok || strings.ContainsAny(string(n), ".eE") {
			return refuse("must be an integer, written without fraction or exponent")
		}
		// Int64 fails for a number outside it, which is outside the range too.
		if i, err := n.Int64(); err != nil || i < s.Minimum || i > s.Maximum {
			return refuse("must be from %d to %d", s.Minimum, s.Maximum)
		}
	case TypeArray:
		a, ok := v.([]any)
		if !ok {
			return refuse("must be an array")
		}
		if len(a) > s.MaxItems {
			return refuse("must have at most %d items", s.MaxItems)
		}
		for i, item := range a {
			if err := s.Items.check(fmt.Sprintf("%s[%d]", path, i), item); err != nil {
				return err
			}
		}
	case TypeObject:
		return s.checkObject(path, v, refuse)
	}
	return nil
}

func (s *Schema) checkString(v any, refuse func(string, ...any) error) error {
	text, ok := v.(string)
	switch {
	case !ok:
		return refuse("must be a string")
	case s.MaxLength > 0 && utf8.RuneCountInString(text) > s.MaxLength:
		return refuse("must have at most %d characters", s.MaxLength)
	case utf8.RuneCountInString(text) < s.MinLength:
		return refuse("must have at least %d characters", s.MinLength)
	case len(s.Enum) > 0 && !slices.Contains(s.Enum, text):
		return refuse("must be one of %s", strings.Join(s.Enum, ", "))
	}
	if s.Pattern != "" {
		if match, err := regexp.MatchString(s.Pattern, text); err != nil || !match {
			return refuse("must match %s", s.Pattern)
		}
	}
	return nil
}

func (s *Schema) checkObject(path string, v any, refuse func(string, ...any) error) error {
	o, ok := v.(map[string]any)
	if !ok {
		return refuse("must be an object")
	}
	for _, name := range s.Required {
		if _, ok := o[name]; !ok {
			return refuse("%q is required", name)
		}
	}
	names := make([]string, 0, len(o))
	for name := range o {
		names = append(names, name)
	}
	// The same arguments are refused for the same reason.
	slices.Sort(names)
	for _, name := range names {
		p, ok := s.Properties[name]
		if !ok {
			return refuse("unknown property %.64q", name)
		}
		child := name
		if path != "" {
			child = path + "." + name
		}
		if err := p.check(child, o[name]); err != nil {
			return err
		}
	}
	return nil
}
