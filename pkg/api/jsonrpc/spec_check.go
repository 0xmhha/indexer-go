package jsonrpc

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
)

// The description of a method goes into the OpenRPC document as it is, so
// RegisterSpec refuses one that would give a broken document.

// portableEscapes are the escaped characters that Go's regexp and ECMA 262
// read the same way. An escaped punctuation character is portable too.
const portableEscapes = "dDwWbBsSnrtfv"

// checkDescription returns why the params, errors or result of spec cannot be
// described, or nil.
func checkDescription(spec Spec) error {
	if err := checkMembers(spec.Params); err != nil {
		return err
	}
	optionalSeen := false
	for _, p := range spec.Params {
		if p.Required && optionalSeen {
			return fmt.Errorf("required param %q follows an optional one", p.Name)
		}
		optionalSeen = optionalSeen || !p.Required
	}
	for _, e := range spec.Errors {
		if e.Message == "" {
			return fmt.Errorf("error %d has no message", e.Code)
		}
	}
	if err := checkResult(spec.Result); err != nil {
		return fmt.Errorf("result: %w", err)
	}
	return nil
}

// checkMembers checks the params of a method or the fields of an object.
func checkMembers(members []ParamDescriptor) error {
	seen := make(map[string]bool, len(members))
	for _, m := range members {
		if m.Name == "" {
			return errors.New("a param or field has no name")
		}
		if seen[m.Name] {
			return fmt.Errorf("param or field %q is described twice", m.Name)
		}
		seen[m.Name] = true
		if err := checkValue(m); err != nil {
			return fmt.Errorf("%q: %w", m.Name, err)
		}
	}
	return nil
}

// checkValue checks what a descriptor says about a value and its parts.
func checkValue(d ParamDescriptor) error {
	switch d.Type {
	case ParamString, ParamAddress, ParamHash, ParamDecimal, ParamInteger, ParamBoolean,
		ParamNumeric, ParamStringOrArray, ParamObject, ParamArray:
	default:
		return fmt.Errorf("unknown type %q", d.Type)
	}
	if d.MinItems < 0 || d.MaxItems < 0 {
		return errors.New("negative MinItems or MaxItems")
	}
	if d.MaxItems > 0 && d.MinItems > d.MaxItems {
		return errors.New("min items is over max items")
	}
	if d.Minimum != nil && d.Maximum != nil && *d.Minimum > *d.Maximum {
		return errors.New("the minimum is over the maximum")
	}
	if err := checkPattern(d.Pattern); err != nil {
		return err
	}
	if d.Items != nil {
		if err := checkValue(*d.Items); err != nil {
			return fmt.Errorf("items: %w", err)
		}
	}
	return checkMembers(d.Fields)
}

// checkPattern accepts a pattern that Go compiles and that ECMA 262, which
// the document's readers use, takes to mean the same. Go has no lookaround
// or backreferences, so what is left to refuse is what only Go has.
func checkPattern(pattern string) error {
	if _, err := regexp.Compile(pattern); err != nil {
		return fmt.Errorf("pattern: %w", err)
	}
	refused := func(what string) error {
		return fmt.Errorf("pattern %q: %s is not ECMA 262", pattern, what)
	}
	inClass := false
	for i := 0; i < len(pattern); i++ {
		rest := pattern[i:]
		switch c := pattern[i]; {
		case c == '\\':
			i++ // a compiled pattern does not end in a lone backslash
			e := pattern[i]
			isWord := e == '_' || '0' <= e && e <= '9' || 'a' <= e && e <= 'z' || 'A' <= e && e <= 'Z'
			hex := e == 'x' && i+1 < len(pattern) && pattern[i+1] != '{'
			if isWord && !hex && !strings.ContainsRune(portableEscapes, rune(e)) {
				return refused(`\` + string(e))
			}
		case inClass && strings.HasPrefix(rest, "[:"):
			return refused("a named character class")
		case inClass:
			inClass = c != ']'
		case c == '[':
			// Go reads a ']' that opens a class as a member of it.
			if strings.HasPrefix(rest, "[]") || strings.HasPrefix(rest, "[^]") {
				return refused("a class that begins with ]")
			}
			inClass = true
		case strings.HasPrefix(rest, "(?") && !strings.HasPrefix(rest, "(?:"):
			return refused("a flag or named group")
		}
	}
	return nil
}
