package jsonrpc

import (
	"context"
	"encoding/json"
	"maps"
	"math/big"
	"regexp"
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A description that would give a broken document is a wiring bug.
func TestRegisterSpecRefusesBadDescriptions(t *testing.T) {
	noop := func(context.Context, MethodDeps, json.RawMessage) (interface{}, *Error) { return nil, nil }
	saved := maps.Clone(extensions)
	t.Cleanup(func() { extensions = saved })

	str := ParamDescriptor{Name: "a", Type: ParamString}
	req := ParamDescriptor{Name: "b", Type: ParamString, Required: true}
	object := func(fields ...ParamDescriptor) []ParamDescriptor {
		return []ParamDescriptor{{Name: "o", Type: ParamObject, Fields: fields}}
	}
	one := func(p ParamDescriptor) []ParamDescriptor { p.Name = "p"; return []ParamDescriptor{p} }
	bad := map[string]Spec{
		"no param name":           {Params: []ParamDescriptor{{Type: ParamString}}},
		"param twice":             {Params: []ParamDescriptor{str, str}},
		"no field name":           {Params: object(ParamDescriptor{Type: ParamString})},
		"field twice":             {Params: object(str, str)},
		"field twice in an item":  {Params: one(ParamDescriptor{Type: ParamArray, Items: &ParamDescriptor{Type: ParamObject, Fields: []ParamDescriptor{str, str}}})},
		"required after optional": {ParamStructure: ParamsByPosition, Params: []ParamDescriptor{str, req}},
		"the same by name":        {ParamStructure: ParamsByName, Params: []ParamDescriptor{str, req}},
		"no type":                 {Params: []ParamDescriptor{{Name: "p"}}},
		"unknown type":            {Params: one(ParamDescriptor{Type: "text"})},
		"unknown item type":       {Params: one(ParamDescriptor{Type: ParamArray, Items: &ParamDescriptor{Type: "text"}})},
		"pattern":                 {Params: one(ParamDescriptor{Type: ParamString, Pattern: "("})},
		"item pattern":            {Params: one(ParamDescriptor{Type: ParamArray, Items: &ParamDescriptor{Type: ParamString, Pattern: "("}})},
		"Go flags":                {Params: one(ParamDescriptor{Type: ParamString, Pattern: "(?i)a"})},
		"Go named group":          {Params: one(ParamDescriptor{Type: ParamString, Pattern: "(?P<x>a)"})},
		"Go anchors":              {Params: one(ParamDescriptor{Type: ParamString, Pattern: `\Aa\z`})},
		"Go character class":      {Params: one(ParamDescriptor{Type: ParamString, Pattern: "[[:alpha:]]"})},
		"negative MinItems":       {Params: one(ParamDescriptor{Type: ParamArray, MinItems: -1})},
		"negative MaxItems":       {Params: one(ParamDescriptor{Type: ParamArray, MaxItems: -1})},
		"MinItems over MaxItems":  {Params: one(ParamDescriptor{Type: ParamArray, MinItems: 2, MaxItems: 1})},
		"Minimum over Maximum":    {Params: one(ParamDescriptor{Type: ParamInteger, Minimum: bound(2), Maximum: bound(1)})},
		"error without a message": {Errors: []ErrorDescriptor{{Code: -1}}},
	}
	for name, spec := range bad {
		t.Run(name, func(t *testing.T) {
			spec.Name, spec.Handler = "test_bad_description", noop
			assert.Panics(t, func() { RegisterSpec(spec) })
			assert.NotContains(t, extensions, spec.Name)
		})
	}

	assert.NotPanics(t, func() {
		RegisterMethod("test_only_a_name", noop)
		RegisterSpec(Spec{Name: "test_good_description", Handler: noop, ParamStructure: ParamsByName,
			Params: []ParamDescriptor{req, {Name: "a", Type: ParamString, Pattern: `^(?:a|\.\(\?i)$`}}})
	})
}

func TestBuiltinSpecsPassRegistrationChecks(t *testing.T) {
	for _, spec := range builtinSpecs() {
		assert.NoError(t, checkDescription(spec), spec.Name)
	}
}

// strings of up to four characters of an alphabet that covers the number
// forms Go reads.
func shortStrings() []string {
	alphabet := []string{"0", "1", "7", "9", "a", "f", "b", "o", "x", "X", "_", "+", "-", " "}
	out, last := []string{""}, []string{""}
	for range 4 {
		var next []string
		for _, prefix := range last {
			for _, c := range alphabet {
				next = append(next, prefix+c)
			}
		}
		out, last = append(out, next...), next
	}
	return out
}

// The number patterns say what the parsers of the handlers accept.
func TestNumberPatterns(t *testing.T) {
	h, _ := documentHandler(t)
	base0 := regexp.MustCompile(patternNumberAnyBase)
	signed := regexp.MustCompile(patternBigAnyBase)
	block := regexp.MustCompile(patternBlockNumber)
	for _, s := range append(shortStrings(), "earliest", "latest", "pending", "abc", "0x_1", "0_17") {
		_, err := strconv.ParseUint(s, 0, 64)
		require.Equal(t, err == nil, base0.MatchString(s), "ParseUint %q", s)
		_, ok := new(big.Int).SetString(s, 0)
		require.Equal(t, ok, signed.MatchString(s), "SetString %q", s)
		// The log filter parser reads a number off the front of the string,
		// so the pattern may take more than it does, never less.
		if _, err := h.parseBlockNumber(context.Background(), s); err == nil {
			require.True(t, block.MatchString(s), "block number %q", s)
		}
	}
	for _, s := range []string{"", "abc", "x1", "-1", "0xzz"} {
		assert.False(t, block.MatchString(s), "%q", s)
	}
}

// The limits that are fixed facts of the handlers are in the schemas.
func TestSchemaLimits(t *testing.T) {
	h, ctx := documentHandler(t)
	_, methods := discover(t, h)
	schema := func(method string, path ...string) map[string]any {
		for _, p := range methods[method].Params {
			if p.Name == path[0] {
				s := p.Schema
				for _, member := range path[1:] {
					properties, _ := s["properties"].(map[string]any)
					s, _ = properties[member].(map[string]any)
				}
				require.NotNil(t, s, "%s %v", method, path)
				return s
			}
		}
		require.FailNow(t, "not described", "%s %v", method, path)
		return nil
	}
	for _, m := range []string{"getERC20Transfer", "getERC721Transfer"} {
		assert.Equal(t, float64(0), schema(m, "logIndex")["minimum"], m)
	}
	for _, field := range []string{"blockNumber", "txIndex", "logIndex"} {
		assert.Equal(t, float64(0), schema("decodeLog", "log", field)["minimum"], field)
	}
	assert.Equal(t, float64(1), schema("getExecutionCalls", "limit")["minimum"])
	assert.Equal(t, float64(256), schema("getExecutionCalls", "limit")["maximum"])
	for _, m := range []string{"eth_getLogs", "eth_newFilter"} {
		topics := schema(m, "filter", "topics")
		assert.Equal(t, float64(4), topics["maxItems"], m)
		position := topics["items"].(map[string]any)["anyOf"].([]any)[1].(map[string]any)
		assert.Equal(t, float64(1000), position["maxItems"], m)
		addresses := schema(m, "filter", "address")["anyOf"].([]any)[1].(map[string]any)
		assert.Equal(t, float64(1000), addresses["maxItems"], m)
	}
	// A filter id may be empty: it names no filter.
	for _, m := range []string{"eth_uninstallFilter", "eth_getFilterChanges", "eth_getFilterLogs"} {
		assert.NotContains(t, methods[m].Params[0].Schema, "minLength", m)
		if rpcErr := callWith(t, h, ctx, m, []any{""}); rpcErr != nil {
			assert.NotEqual(t, InvalidParams, rpcErr.Code, m)
		}
	}
}

// docs/API.md says that null stands for an absent optional param, but for the
// methods listed here.
func TestNullIsAnAbsentOptionalParam(t *testing.T) {
	h, ctx := documentHandler(t)
	_, methods := discover(t, h)
	refusesNull := map[string]bool{
		"getExecutionCalls":                                   true,
		"deleteContractABI contract.address":                  true,
		"getTransactionsByAddressFiltered filter.minValue":    true,
		"getTransactionsByAddressFiltered filter.maxValue":    true,
		"getTransactionsByAddressFiltered filter.txType":      true,
		"getTransactionsByAddressFiltered filter.successOnly": true,
	}
	check := func(method, what string, params any) {
		t.Helper()
		rpcErr := callWith(t, h, ctx, method, params)
		refused := rpcErr != nil && rpcErr.Code == InvalidParams
		assert.Equal(t, refusesNull[method] || refusesNull[method+" "+what], refused, "%s %s: %v", method, what, rpcErr)
	}
	// with sets the member of the object of the smallest params to null.
	for name, m := range methods {
		for i, p := range m.Params {
			params := smallest(t, m, "")
			if byName, ok := params.(map[string]any); ok && !p.Required {
				byName[p.Name] = nil
				check(name, p.Name, byName)
			}
			properties, _ := p.Schema["properties"].(map[string]any)
			required := map[any]bool{}
			list, _ := p.Schema["required"].([]any)
			for _, r := range list {
				required[r] = true
			}
			for field := range properties {
				if required[field] {
					continue
				}
				params = smallest(t, m, "")
				var object map[string]any
				switch x := params.(type) {
				case []any:
					object = x[i].(map[string]any)
				case map[string]any:
					var found bool
					object, found = x[p.Name].(map[string]any)
					if !found {
						object = valueOf(t, p.Name, p.Schema).(map[string]any)
						x[p.Name] = object
					}
				}
				object[field] = nil
				check(name, p.Name+"."+field, params)
			}
		}
	}
}

// A required string that the schema says is not empty is refused when it is.
func TestRequiredStringsRefuseEmpty(t *testing.T) {
	h, ctx := documentHandler(t)
	_, methods := discover(t, h)
	for name, m := range methods {
		for _, p := range m.Params {
			if !p.Required || p.Schema["minLength"] == nil {
				continue
			}
			params := smallest(t, m, "")
			switch x := params.(type) {
			case []any:
				x[0] = ""
			case map[string]any:
				x[p.Name] = ""
			}
			rpcErr := callWith(t, h, ctx, name, params)
			if assert.NotNil(t, rpcErr, "%s %s", name, p.Name) {
				assert.Equal(t, InvalidParams, rpcErr.Code, "%s %s: %s", name, p.Name, rpcErr.Message)
			}
		}
	}
}
