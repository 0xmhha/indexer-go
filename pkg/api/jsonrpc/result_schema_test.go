package jsonrpc

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Every built-in description is one RegisterSpec would take.
func TestBuiltinDescriptionsAreAccepted(t *testing.T) {
	for _, spec := range builtinSpecs() {
		assert.NoError(t, checkDescription(spec), spec.Name)
	}
	shapes := resultShapes()
	for name, shape := range shapes {
		assert.NoError(t, checkResultSchema(shape, shapes), name)
	}
}

func TestRegisterSpecRefusesBadResults(t *testing.T) {
	text := ResultSchema{Type: ResultString}
	object := func(required []string, members ...ResultMember) ResultSchema {
		return ResultSchema{Type: ResultObject, Properties: members, Required: required}
	}
	for name, result := range map[string]ResultSchema{
		"says nothing":          {},
		"unknown type":          {Type: "text"},
		"unknown shape":         {Ref: "Nothing"},
		"unknown shape inside":  arrayResult(refResult("Nothing")),
		"two kinds":             {Type: ResultString, Ref: shapeLog},
		"bad pattern":           stringResult("("),
		"Go only pattern":       stringResult(`(?i)a`),
		"pattern of a number":   {Type: ResultInteger, Pattern: "a"},
		"members of a string":   {Type: ResultString, Required: []string{"a"}},
		"items of an object":    {Type: ResultObject, Items: &text},
		"empty enum":            {Type: ResultString, Enum: []string{}},
		"enum twice":            {Type: ResultString, Enum: []string{"a", "a"}},
		"required undescribed":  object([]string{"b"}, ResultMember{"a", text}),
		"required twice":        object([]string{"a", "a"}, ResultMember{"a", text}),
		"member twice":          object(nil, ResultMember{"a", text}, ResultMember{"a", text}),
		"member without a name": object(nil, ResultMember{"", text}),
		"bad member":            object(nil, ResultMember{"a", stringResult("(")}),
		"bad form":              anyOfResult(text, refResult("Nothing")),
		"bad map value":         {Type: ResultObject, AdditionalProperties: &ResultSchema{Type: "text"}},
	} {
		assert.Panics(t, func() {
			RegisterSpec(Spec{Name: "test_bad_result", Handler: nothing, Result: &result})
		}, name)
	}
}

// TestV2ResultsAreDescribed: every method version 2 serves says what it
// answers.
func TestV2ResultsAreDescribed(t *testing.T) {
	w := serve(versionServer(t).V2(), context.Background(), rpcCall(discoverMethod, ""))
	var answer struct {
		Result struct {
			Methods []struct {
				Name   string
				Result struct{ Schema map[string]any }
			}
		}
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &answer))
	require.NotEmpty(t, answer.Result.Methods)
	for _, m := range answer.Result.Methods {
		// Methods other tests register have no result.
		if !isTestMethod(m.Name) {
			assert.NotEmpty(t, m.Result.Schema, "%s: the result is not described", m.Name)
		}
	}
}

// isTestMethod reports whether a test of this package registered the name.
func isTestMethod(name string) bool {
	return strings.HasPrefix(name, "test_") || strings.HasPrefix(name, "fuzz_")
}
