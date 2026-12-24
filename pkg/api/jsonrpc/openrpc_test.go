package jsonrpc

import (
	"context"
	"encoding/json"
	"maps"
	"net/http"
	"net/http/httptest"
	"regexp"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/internal/api/middleware"
	"github.com/0xmhha/indexer-go/pkg/storage"
)

// documentHandler returns a handler over an empty store with notifications
// on, and a context that holds every scope the built-in methods ask for.
func documentHandler(t *testing.T) (*Handler, context.Context) {
	t.Helper()
	store, err := storage.NewPebbleStorage(storage.DefaultConfig(t.TempDir()))
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })
	h := NewHandler(store, zap.NewNop())
	t.Cleanup(h.Close)
	h.SetNotificationService(emptyNotifications{})
	return h, keyContext("op", middleware.ScopeNotifyWrite, middleware.ScopeAdminABI)
}

type readDocument struct {
	Methods []readMethod `json:"methods"`
}

type readMethod struct {
	Name           string `json:"name"`
	Description    string `json:"description"`
	ParamStructure string `json:"paramStructure"`
	Params         []struct {
		Name     string         `json:"name"`
		Required bool           `json:"required"`
		Schema   map[string]any `json:"schema"`
	} `json:"params"`
	Errors       []map[string]any `json:"errors"`
	Deprecated   bool             `json:"deprecated"`
	Access       string           `json:"x-access"`
	Scope        string           `json:"x-scope"`
	Undocumented bool             `json:"x-undocumented"`
}

// discover returns the document of h as rpc.discover answers it.
func discover(t *testing.T, h *Handler) ([]byte, map[string]readMethod) {
	t.Helper()
	result, rpcErr := h.HandleMethod(context.Background(), discoverMethod, nil)
	require.Nil(t, rpcErr)
	raw, err := json.Marshal(result)
	require.NoError(t, err)
	var doc readDocument
	require.NoError(t, json.Unmarshal(raw, &doc))
	methods := map[string]readMethod{}
	for _, m := range doc.Methods {
		methods[m.Name] = m
	}
	require.Len(t, methods, len(doc.Methods))
	return raw, methods
}

// valueOf returns the plainest value the schema of the parameter name allows.
func valueOf(t *testing.T, name string, schema map[string]any) any {
	t.Helper()
	if forms, ok := schema["anyOf"].([]any); ok {
		return valueOf(t, name, forms[0].(map[string]any))
	}
	switch schema["type"] {
	case "string":
		pattern, _ := schema["pattern"].(string)
		candidates := []string{"1", tagLatest, "0x1234567890123456789012345678901234567890",
			"0x1234567890123456789012345678901234567890123456789012345678901234"}
		if name == "abi" {
			return scopeTestABI
		}
		for _, c := range candidates {
			if regexp.MustCompile(pattern).MatchString(c) {
				return c
			}
		}
		require.FailNow(t, "no sample for the pattern", "%s: %s", name, pattern)
	case "number", "integer":
		return 1
	case "boolean":
		return true
	case "array":
		out := []any{}
		for n, _ := schema["minItems"].(float64); len(out) < int(n); {
			out = append(out, valueOf(t, name, schema["items"].(map[string]any)))
		}
		return out
	case "object":
		out := map[string]any{}
		properties, _ := schema["properties"].(map[string]any)
		required, _ := schema["required"].([]any)
		for _, r := range required {
			field := r.(string)
			out[field] = valueOf(t, field, properties[field].(map[string]any))
		}
		return out
	}
	require.FailNow(t, "no sample for the schema", "%s: %v", name, schema)
	return nil
}

// smallest returns the smallest params the document allows, without the
// parameter skip; nil for a method that takes none.
func smallest(t *testing.T, m readMethod, skip string) any {
	t.Helper()
	byName, byPosition := map[string]any{}, []any{}
	for _, p := range m.Params {
		if p.Required && p.Name != skip {
			byName[p.Name] = valueOf(t, p.Name, p.Schema)
			byPosition = append(byPosition, byName[p.Name])
		}
	}
	switch m.ParamStructure {
	case string(ParamsByName):
		return byName
	case string(ParamsByPosition):
		return byPosition
	}
	require.Empty(t, m.Params, m.Name)
	return nil
}

func callWith(t *testing.T, h *Handler, ctx context.Context, method string, params any) *Error {
	t.Helper()
	var raw json.RawMessage
	if params != nil {
		var err error
		raw, err = json.Marshal(params)
		require.NoError(t, err)
	}
	_, rpcErr := h.HandleMethod(ctx, method, raw)
	return rpcErr
}

func TestDocumentDescribesEveryMethod(t *testing.T) {
	h, _ := documentHandler(t)
	raw, methods := discover(t, h)
	assert.Empty(t, checkDocument(raw))
	assert.ElementsMatch(t, mapKeys(h.registry), mapKeys(methods))

	assert.Equal(t, "admin_abi", methods["setContractABI"].Scope)
	assert.Equal(t, "mutate", methods["setContractABI"].Access)
	assert.Equal(t, "notify_write", methods["notification_list"].Scope)
	assert.Equal(t, "read", methods["notification_list"].Access)
	assert.Empty(t, methods["getBlock"].Scope)
	assert.Empty(t, methods["getLatestHeight"].Params)
	assert.Empty(t, methods["getLatestHeight"].ParamStructure)

	again, _ := documentHandler(t)
	second, _ := discover(t, again)
	assert.Equal(t, string(raw), string(second), "the same registry gives the same bytes")
	assert.Equal(t, string(raw), string(h.document))
	assert.Contains(t, string(raw), `"info":{"title":"indexer-go JSON-RPC API","version":"1.0.0","description":`)
}

func mapKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

// Every method is served with the smallest params the document allows, and
// refused with -32602 when one required param is left out.
func TestDocumentedParamsAreAccepted(t *testing.T) {
	h, ctx := documentHandler(t)
	_, methods := discover(t, h)
	for name, m := range methods {
		t.Run(name, func(t *testing.T) {
			if rpcErr := callWith(t, h, ctx, name, smallest(t, m, "")); rpcErr != nil {
				assert.NotContains(t, []int{MethodNotFound, InvalidParams}, rpcErr.Code, rpcErr.Error())
			}
			for _, p := range m.Params {
				if !p.Required {
					continue
				}
				rpcErr := callWith(t, h, ctx, name, smallest(t, m, p.Name))
				if assert.NotNil(t, rpcErr, "without %s", p.Name) {
					assert.Equal(t, InvalidParams, rpcErr.Code, "without %s: %s", p.Name, rpcErr.Message)
				}
			}
		})
	}
}

// A documented pattern refuses no string its handler accepts.
func TestDocumentedPatternsAreNotStricterThanHandlers(t *testing.T) {
	const (
		upper    = "0XABCDEFabcdef0123456789012345678901234567"
		lower    = "0xABCDEFabcdef0123456789012345678901234567"
		bare     = "ABCDEFabcdef0123456789012345678901234567"
		word     = "0XABCDEFabcdef0123456789012345678901234567890123456789012345678901"
		anything = "not hex"
	)
	h, ctx := documentHandler(t)
	_, methods := discover(t, h)
	object := func(k string, v any) []any { return []any{map[string]any{k: v}} }
	setting := func(filter map[string]any) any {
		return map[string]any{"name": "n", "type": "stream", "eventTypes": []string{"log"}, "filter": filter}
	}
	tests := []struct {
		method string
		path   []string // the parameter and the members down to the string
		params func(string) any
		values []string
	}{
		{"getExecutionAccount", []string{"address"},
			func(v string) any { return map[string]any{"address": v} }, []string{lower}},
		{"getExecutionStorage", []string{"slot"},
			func(v string) any { return map[string]any{"address": lower, "slot": v} }, []string{word}},
		{"getContractABI", []string{"contract", "address"},
			func(v string) any { return object("address", v) }, []string{upper, lower}},
		{"getERC721Owner", []string{"tokenId"},
			func(v string) any { return map[string]any{"token": lower, "tokenId": v} }, []string{"0", "+5", "-5"}},
		{"getBlock", []string{"number"},
			func(v string) any { return map[string]any{"number": v} }, []string{"0", "007"}},
		{"getBlockByTimestamp", []string{"timestamp"},
			func(v string) any { return map[string]any{"timestamp": v} }, []string{"5", "0x1F", "0b1", "1_000", "017"}},
		{"getBlockByHash", []string{"hash"},
			func(v string) any { return map[string]any{"hash": v} }, []string{word, anything}},
		{"getContractCreation", []string{"address"},
			func(v string) any { return map[string]any{"address": v} }, []string{upper, bare, anything}},
		{"eth_getLogs", []string{"filter", "address"},
			func(v string) any { return object("address", v) }, []string{"", bare, anything}},
		{"eth_getLogs", []string{"filter", "fromBlock"},
			func(v string) any { return []any{map[string]any{"fromBlock": v, "toBlock": v}} }, []string{"latest", "0x1", "1"}},
		{"notification_createSetting", []string{"filter", "addresses"},
			func(v string) any { return setting(map[string]any{"addresses": []string{v}}) }, []string{upper, lower, bare}},
		{"notification_createSetting", []string{"filter", "topics"},
			func(v string) any { return setting(map[string]any{"topics": [][]string{{v}, nil}}) }, []string{word}},
	}
	for _, tc := range tests {
		var schema map[string]any
		for _, p := range methods[tc.method].Params {
			if p.Name == tc.path[0] {
				schema = p.Schema
			}
		}
		for _, member := range tc.path[1:] {
			properties, _ := schema["properties"].(map[string]any)
			schema, _ = properties[member].(map[string]any)
		}
		require.NotNil(t, schema, "%s %v is not described", tc.method, tc.path)
		patterns := patternsOf(schema)
		for _, v := range tc.values {
			if rpcErr := callWith(t, h, ctx, tc.method, tc.params(v)); rpcErr != nil {
				assert.NotEqual(t, InvalidParams, rpcErr.Code, "%s %v %q: %s", tc.method, tc.path, v, rpcErr.Message)
			}
			for _, pattern := range patterns {
				assert.Regexp(t, pattern, v, "%s %v", tc.method, tc.path)
			}
		}
	}
}

// patternsOf returns the patterns of a schema and of the schemas inside it.
func patternsOf(v any) []string {
	var out []string
	switch x := v.(type) {
	case map[string]any:
		if p, ok := x["pattern"].(string); ok {
			out = append(out, p)
		}
		for _, e := range x {
			out = append(out, patternsOf(e)...)
		}
	case []any:
		for _, e := range x {
			out = append(out, patternsOf(e)...)
		}
	}
	return out
}

func TestDocumentOfExtensionMethods(t *testing.T) {
	saved := maps.Clone(extensions)
	t.Cleanup(func() { extensions = saved })
	noop := func(context.Context, MethodDeps, json.RawMessage) (interface{}, *Error) { return nil, nil }
	RegisterMethod("test_bare", noop)
	RegisterMutationMethod("test_bare_write", noop)
	RegisterSpec(Spec{Name: "test_described", Summary: "Does a thing.", ParamStructure: ParamsEither,
		Params: []ParamDescriptor{
			{Name: "ids", Type: ParamArray, Required: true, Items: &ParamDescriptor{Type: ParamString}},
			{Name: "other", Type: ParamBoolean},
		},
		Scope:  middleware.ScopePublicRead,
		Errors: []ErrorDescriptor{{Code: -32099, Message: "no such thing"}},
		Deprecation: &Deprecation{Reason: "Slow.", Replacement: "getBlock",
			Sunset: time.Date(2030, 1, 2, 0, 0, 0, 0, time.UTC)},
		Handler: noop})

	h, _ := documentHandler(t)
	raw, methods := discover(t, h)
	assert.Empty(t, checkDocument(raw))

	assert.True(t, methods["test_bare"].Undocumented)
	assert.Empty(t, methods["test_bare"].Params)
	assert.Empty(t, methods["test_bare"].ParamStructure)
	assert.Equal(t, "read", methods["test_bare"].Access)
	assert.Equal(t, "mutate", methods["test_bare_write"].Access)

	got := methods["test_described"]
	assert.False(t, got.Undocumented)
	assert.Empty(t, got.Scope, "public_read needs no key")
	assert.Equal(t, "either", got.ParamStructure)
	require.Len(t, got.Params, 2)
	assert.Equal(t, map[string]any{"type": "array", "items": map[string]any{"type": "string"}}, got.Params[0].Schema)
	assert.Equal(t, map[string]any{"type": "boolean"}, got.Params[1].Schema)
	assert.Equal(t, []map[string]any{{"code": float64(-32099), "message": "no such thing"}}, got.Errors)
	assert.True(t, got.Deprecated)
	assert.Equal(t, "Deprecated. Slow. Use getBlock. Removed after 2030-01-02.", got.Description)
}

func TestReservedNamesPanic(t *testing.T) {
	noop := func(context.Context, MethodDeps, json.RawMessage) (interface{}, *Error) { return nil, nil }
	const want = `jsonrpc: method "rpc.mine": names beginning with "rpc." are reserved`
	assert.PanicsWithValue(t, want, func() { RegisterMethod("rpc.mine", noop) })
	assert.PanicsWithValue(t, want, func() { RegisterMutationMethod("rpc.mine", noop) })
	assert.PanicsWithValue(t, want, func() { RegisterSpec(Spec{Name: "rpc.mine", Handler: noop}) })
}

func TestServeOpenRPC(t *testing.T) {
	h, _ := documentHandler(t)
	s := &Server{handler: h, logger: zap.NewNop()}
	get := func(header, value string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodGet, "/openrpc.json", nil)
		if header != "" {
			r.Header.Set(header, value)
		}
		w := httptest.NewRecorder()
		s.ServeOpenRPC(w, r)
		return w
	}
	first := get("", "")
	require.Equal(t, http.StatusOK, first.Code)
	assert.Equal(t, string(h.document), first.Body.String())
	assert.Equal(t, http.StatusNotModified, get("If-None-Match", first.Header().Get("ETag")).Code)
	assert.Equal(t, http.StatusOK, get("If-None-Match", `"another"`).Code)
}
