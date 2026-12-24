package jsonrpc

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/prometheus/client_golang/prometheus/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/internal/api/middleware"
)

// restoreRegistry removes what a test registers when it ends.
func restoreRegistry(t *testing.T) {
	t.Helper()
	extensionsMu.Lock()
	saved := maps.Clone(extensions)
	extensionsMu.Unlock()
	t.Cleanup(func() {
		extensionsMu.Lock()
		defer extensionsMu.Unlock()
		extensions = saved
	})
}

func echoParams(_ context.Context, _ MethodDeps, params json.RawMessage) (interface{}, *Error) {
	if params == nil {
		return "absent", nil
	}
	return string(params), nil
}

func nothing(context.Context, MethodDeps, json.RawMessage) (interface{}, *Error) { return nil, nil }

var bothProtocols = []Protocol{ProtocolV1, ProtocolV2}

// registerVersionMethods adds the methods the version 2 tests call. The methods
// have names of their own, beside the built-in ones of version 2.
func registerVersionMethods(t *testing.T) {
	t.Helper()
	restoreRegistry(t)
	object := ParamDescriptor{Name: "filter", Type: ParamObject,
		Fields: []ParamDescriptor{optional("from", ParamString)}}
	list := each(optional("items", ParamArray), ParamDescriptor{Type: ParamObject,
		Fields: []ParamDescriptor{optional("name", ParamString)}})
	RegisterSpec(Spec{Name: "test_named", Protocols: bothProtocols, ParamStructure: ParamsByName,
		Params: []ParamDescriptor{optional("limit", ParamInteger), object, list}, Handler: echoParams})
	RegisterSpec(Spec{Name: "test_required", Protocols: bothProtocols, ParamStructure: ParamsByName,
		Params: []ParamDescriptor{required("hash", ParamString)}, Handler: echoParams})
	RegisterSpec(Spec{Name: "test_none", Protocols: bothProtocols, ParamStructure: ParamsNone, Handler: echoParams})
	RegisterSpec(Spec{Name: "test_positional", Protocols: bothProtocols, ParamStructure: ParamsByPosition,
		Params: []ParamDescriptor{optional("x", ParamString)}, Handler: echoParams})
	RegisterSpec(Spec{Name: "test_nil", Protocols: bothProtocols, Handler: nothing})
}

func versionServer(t *testing.T) *Server {
	t.Helper()
	s := NewServer(&mockStorage{latestHeight: 7}, zap.NewNop())
	t.Cleanup(s.Close)
	return s
}

func serve(h http.Handler, ctx context.Context, body string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodPost, "/rpc", strings.NewReader(body)).WithContext(ctx)
	h.ServeHTTP(w, r)
	return w
}

func rpcCall(method, params string) string {
	if params != "" {
		params = `,"params":` + params
	}
	return fmt.Sprintf(`{"jsonrpc":"2.0","id":1,"method":%q%s}`, method, params)
}

func TestProtocolsAreV1AndV2(t *testing.T) {
	assert.Equal(t, []Protocol{ProtocolV1, ProtocolV2}, Protocols())
	assert.Equal(t, ProtocolV1, DefaultProtocol)
}

func TestSpecProtocols(t *testing.T) {
	restoreRegistry(t)
	named := func(name string, protocols ...Protocol) Spec {
		return Spec{Name: name, Protocols: protocols, Handler: nothing}
	}
	assert.Panics(t, func() { RegisterSpec(named("test_bad", "v3")) }, "unknown")
	assert.Panics(t, func() { RegisterSpec(named("test_bad", ProtocolV2, ProtocolV2)) }, "repeated")

	RegisterMethod("test_plain", nothing)
	RegisterSpec(named("test_split", ProtocolV1))
	RegisterSpec(named("test_split", ProtocolV2))
	assert.Panics(t, func() { RegisterSpec(named("test_split", ProtocolV2)) })
	assert.Panics(t, func() { RegisterSpec(named("test_plain", bothProtocols...)) })
	// A built-in version 1 name is free on version 2.
	RegisterSpec(named("getLatestHeight", ProtocolV2))

	s := versionServer(t)
	assert.Contains(t, s.MethodNames(), "test_plain")
	served := s.V2().MethodNames()
	assert.Subset(t, served, []string{"getLatestHeight", "rpc.discover", "test_split"})
	assert.NotContains(t, served, "test_plain", "a registration that names no protocol is version 1 only")
	assert.NotContains(t, served, "getBlock", "a built-in version 1 method stays on version 1")
}

func TestV2DoesNotServeV1Names(t *testing.T) {
	s := versionServer(t)
	for _, method := range []string{"getLatestHeight", "getBlock", "notification_getSettings", "setContractABI", "nope"} {
		w := serve(s.V2(), context.Background(), rpcCall(method, ""))
		assert.JSONEq(t, fmt.Sprintf(`{"jsonrpc":"2.0","id":1,"error":{"code":-32601,"message":"method '%s' not found"}}`, method),
			w.Body.String(), method)
	}
	// A large offset does not change the answer for a name that is not served.
	w := serve(s.V2(), context.Background(), rpcCall("getBlock", `{"offset":1000000000}`))
	assert.Contains(t, w.Body.String(), `"code":-32601`)
}

func TestV2NotifyNamesNeedTheirScope(t *testing.T) {
	restoreRegistry(t)
	RegisterSpec(Spec{Name: "notify_listSettings", Protocols: []Protocol{ProtocolV2}, Handler: nothing})
	assert.Panics(t, func() {
		RegisterSpec(Spec{Name: "notify_other", Protocols: []Protocol{ProtocolV2},
			Scope: middleware.ScopeAdminABI, Handler: nothing})
	})
	s := versionServer(t)
	for _, method := range []string{"notify_listSettings", "notify_unknown"} {
		w := serve(s.V2(), context.Background(), rpcCall(method, ""))
		assert.Contains(t, w.Body.String(), `"code":-32001`, method)
		w = serve(s.V2(), keyContext("agent", middleware.ScopeAgentRead), rpcCall(method, ""))
		assert.Contains(t, w.Body.String(), `"code":-32002`, method)
	}
	allowed := keyContext("op", middleware.ScopeNotifyWrite)
	assert.Contains(t, serve(s.V2(), allowed, rpcCall("notify_unknown", "")).Body.String(), `"code":-32601`)
	assert.Contains(t, serve(s, context.Background(), rpcCall("notify_unknown", "")).Body.String(), `"code":-32601`,
		"notify_ means nothing on version 1")
}

func TestV2RequestObjects(t *testing.T) {
	registerVersionMethods(t)
	s := versionServer(t)
	const (
		invalid     = `"error":{"code":-32600,`
		parse       = `"error":{"code":-32700,`
		absentTwice = `[{"jsonrpc":"2.0","result":"absent","id":2}]` + "\n"
	)
	tests := []struct {
		name, body string
		status     int
		contains   []string // none: an empty body
	}{
		{"notification", `{"jsonrpc":"2.0","method":"test_nil"}`, http.StatusNoContent, nil},
		{"unknown notification", `{"jsonrpc":"2.0","method":"nope"}`, http.StatusNoContent, nil},
		{"null result", rpcCall("test_nil", ""), http.StatusOK, []string{`{"jsonrpc":"2.0","result":null,"id":1}`}},
		{"batch of notifications", `[{"jsonrpc":"2.0","method":"test_nil"}]`, http.StatusNoContent, nil},
		{"mixed batch", `[{"jsonrpc":"2.0","method":"test_nil"},{"jsonrpc":"2.0","id":2,"method":"test_named"}]`,
			http.StatusOK, []string{`[{"jsonrpc":"2.0","result":"{}","id":2}]`}},
		{"number", `5`, http.StatusOK, []string{invalid, `"id":null`}},
		{"string", `"x"`, http.StatusOK, []string{invalid, `"id":null`}},
		{"null", `null`, http.StatusOK, []string{invalid, `"id":null`}},
		{"empty object", `{}`, http.StatusOK, []string{invalid, `"id":null`}},
		{"method not a string", `{"jsonrpc":"2.0","id":9,"method":5}`, http.StatusOK, []string{invalid, `"id":9`}},
		{"version not a string", `{"jsonrpc":2,"id":"a","method":"test_nil"}`, http.StatusOK, []string{invalid, `"id":"a"`}},
		{"object id", `{"jsonrpc":"2.0","id":{},"method":"test_nil"}`, http.StatusOK, []string{invalid, `"id":null`}},
		{"boolean id", `{"jsonrpc":"2.0","id":true,"method":"test_nil"}`, http.StatusOK, []string{invalid, `"id":null`}},
		{"member in another case", `{"jsonrpc":"2.0","id":3,"Method":"test_nil"}`, http.StatusOK, []string{invalid, `"id":3`}},
		{"params in another case", `{"jsonrpc":"2.0","id":3,"method":"test_nil","Params":{}}`, http.StatusOK, []string{invalid, `"id":3`}},
		{"id in another case", `{"jsonrpc":"2.0","Id":3,"method":"test_nil"}`, http.StatusOK, []string{invalid, `"id":null`}},
		{"params twice", `{"jsonrpc":"2.0","id":3,"method":"test_nil","params":{},"params":null}`, http.StatusOK, []string{invalid, `"id":3`}},
		{"method twice through an escape", `{"jsonrpc":"2.0","id":3,"method":"test_nil","m\u0065thod":"test_nil"}`, http.StatusOK, []string{invalid}},
		{"another member", `{"jsonrpc":"2.0","id":3,"method":"test_nil","trace":1,"trace":2}`, http.StatusOK, []string{`"result":null`}},
		{"no version, no id", `{"method":"test_nil"}`, http.StatusOK, []string{invalid}},
		{"batch of non objects", `[1,[]]`, http.StatusOK, []string{
			`[{"jsonrpc":"2.0","error":{"code":-32600,"message":"invalid request"},"id":null},` +
				`{"jsonrpc":"2.0","error":{"code":-32600,"message":"invalid request"},"id":null}]`}},
		{"empty batch", `[]`, http.StatusOK, []string{invalid, "empty batch"}},
		{"large batch", "[" + strings.Repeat("1,", 100) + "1]", http.StatusOK, []string{invalid, "batch too large"}},
		{"broken", `{"jsonrpc":`, http.StatusOK, []string{parse}},
		{"broken batch", `[{"jsonrpc":"2.0","id":1,"method":"test_nil"},`, http.StatusOK, []string{parse}},
		{"empty body", ``, http.StatusOK, []string{parse}},
		{"two values", `{} {}`, http.StatusOK, []string{parse}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			w := serve(s.V2(), context.Background(), tc.body)
			assert.Equal(t, tc.status, w.Code)
			if len(tc.contains) == 0 {
				assert.Empty(t, w.Body.String())
			}
			for _, want := range tc.contains {
				assert.Contains(t, w.Body.String(), want)
			}
		})
	}
}

func TestV2BatchChargesBeforeAnyElementRuns(t *testing.T) {
	restoreRegistry(t)
	ran := 0
	RegisterSpec(Spec{Name: "test_count", Protocols: []Protocol{ProtocolV2},
		Handler: func(context.Context, MethodDeps, json.RawMessage) (interface{}, *Error) { ran++; return nil, nil }})
	s := versionServer(t)
	charged := 0
	ctx := middleware.WithCharger(context.Background(), func(n int) bool { charged = n; return false })
	w := serve(s.V2(), ctx, "["+rpcCall("test_count", "")+",1,"+rpcCall("test_count", "")+"]")
	assert.Equal(t, http.StatusTooManyRequests, w.Code)
	assert.Equal(t, 2, charged)
	assert.Zero(t, ran)
}

func TestV2ByNameParams(t *testing.T) {
	registerVersionMethods(t)
	s := versionServer(t)
	result := func(text string) string {
		quoted, err := json.Marshal(text)
		require.NoError(t, err)
		return `"result":` + string(quoted)
	}
	refused := func(text string) string {
		quoted, err := json.Marshal(text)
		require.NoError(t, err)
		return `"error":{"code":-32602,"message":"invalid params","data":` + string(quoted) + `}`
	}
	long := strings.Repeat("n", 5000)
	tests := []struct {
		name, method, params, want string
	}{
		{"object", "test_named", `{"limit":1}`, result(`{"limit":1}`)},
		{"absent, nothing required", "test_named", "", result(`{}`)},
		{"null, nothing required", "test_named", "null", result(`{}`)},
		{"absent, one required", "test_required", "", refused("params must be an object")},
		{"null, one required", "test_required", "null", refused("params must be an object")},
		{"array", "test_named", `[]`, refused("params must be an object")},
		{"number", "test_named", `1`, refused("params must be an object")},
		{"unknown", "test_named", `{"nope":1}`, refused(`unknown member "nope"`)},
		{"other case", "test_named", `{"Limit":1}`, refused(`unknown member "Limit"`)},
		{"repeated", "test_named", `{"limit":1,"limit":2}`, refused(`repeated member "limit"`)},
		{"repeated through an escape", "test_named", `{"limit":1,"lim\u0069t":2}`, refused(`repeated member "limit"`)},
		{"nested unknown", "test_named", `{"filter":{"to":1}}`, refused(`unknown member "filter.to"`)},
		{"nested repeated", "test_named", `{"filter":{"from":"a","from":"b"}}`, refused(`repeated member "filter.from"`)},
		{"nested of another kind", "test_named", `{"filter":5}`, result(`{"filter":5}`)},
		{"element unknown", "test_named", `{"items":[{"name":"a"},{"nam":1}]}`, refused(`unknown member "items[1].nam"`)},
		{"long name", "test_named", `{"` + long + `":1}`, refused(`unknown member "` + long[:64] + `..."`)},
		{"none, absent", "test_none", "", result("absent")},
		{"none, null", "test_none", "null", result("null")},
		{"none, empty object", "test_none", "{ }", result("{ }")},
		{"none, empty array", "test_none", "[ ]", result("[ ]")},
		{"none, members", "test_none", `{"a":1}`, refused("the method takes no params")},
		{"none, elements", "test_none", `[1]`, refused("the method takes no params")},
		{"none, scalar", "test_none", `1`, refused("the method takes no params")},
		{"positional is the handler's", "test_positional", `[{"Any":1,"Any":2}]`, result(`[{"Any":1,"Any":2}]`)},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			w := serve(s.V2(), context.Background(), rpcCall(tc.method, tc.params))
			assert.Contains(t, w.Body.String(), tc.want)
		})
	}
	t.Run("a long method name is cut", func(t *testing.T) {
		w := serve(s.V2(), context.Background(), rpcCall(long, ""))
		assert.Contains(t, w.Body.String(), "method '"+long[:64]+"...' not found")
	})
	t.Run("version 1 is as before", func(t *testing.T) {
		w := serve(s, context.Background(), rpcCall("test_named", `{"Limit":1,"nope":2}`))
		assert.Contains(t, w.Body.String(), result(`{"Limit":1,"nope":2}`))
	})
}

// The offset limit holds on version 2 too, before the handler runs.
func TestV2ChecksTheOffset(t *testing.T) {
	restoreRegistry(t)
	RegisterSpec(Spec{Name: "test_list", Protocols: []Protocol{ProtocolV2}, ParamStructure: ParamsByName,
		Params: []ParamDescriptor{optional("offset", ParamInteger)}, Handler: echoParams})
	h := versionServer(t)
	h.SetMaxOffset(10)
	w := serve(h.V2(), context.Background(), rpcCall("test_list", `{"offset":11}`))
	assert.Contains(t, w.Body.String(), offsetTooLargeCode)
	w = serve(h.V2(), context.Background(), rpcCall("test_list", `{"offset":10}`))
	assert.Contains(t, w.Body.String(), `"result"`)
}

func TestV2OpenRPCDocument(t *testing.T) {
	s := versionServer(t)
	get := func(serveDocument http.HandlerFunc) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		serveDocument(w, httptest.NewRequest(http.MethodGet, "/openrpc.json", nil))
		return w
	}
	v1, v2 := get(s.ServeOpenRPC), get(s.V2().ServeOpenRPC)
	assert.NotContains(t, v1.Body.String(), `"components"`)
	assert.NotEqual(t, v1.Header().Get("ETag"), v2.Header().Get("ETag"))
	assert.Empty(t, checkDocument(v2.Body.Bytes()))

	var doc struct {
		Info       struct{ Version string }
		Methods    []struct{ Name string }
		Components struct {
			Errors map[string]struct {
				Code    int
				Message string
			}
		}
	}
	require.NoError(t, json.Unmarshal(v2.Body.Bytes(), &doc))
	assert.Equal(t, "2.0.0", doc.Info.Version)
	names := make([]string, 0, len(doc.Methods))
	for _, m := range doc.Methods {
		names = append(names, m.Name)
	}
	assert.Equal(t, s.V2().MethodNames(), names)
	require.Len(t, doc.Components.Errors, len(ErrorTable()))
	for _, e := range ErrorTable() {
		assert.Equal(t, e.Code, doc.Components.Errors[e.Name].Code, e.Name)
		assert.Equal(t, e.Message, doc.Components.Errors[e.Name].Message, e.Name)
	}

	w := serve(s.V2(), context.Background(), rpcCall(discoverMethod, ""))
	assert.JSONEq(t, `{"jsonrpc":"2.0","id":1,"result":`+v2.Body.String()+`}`, w.Body.String())
	w = serve(s, context.Background(), rpcCall(discoverMethod, ""))
	assert.JSONEq(t, `{"jsonrpc":"2.0","id":1,"result":`+v1.Body.String()+`}`, w.Body.String())
}

// The label is a name of the protocol's registry, never a string of the
// client's.
func TestCallsAreCounted(t *testing.T) {
	registerVersionMethods(t)
	s := versionServer(t)
	count := func(p Protocol, method string) float64 {
		return testutil.ToFloat64(calls.WithLabelValues(string(p), method))
	}
	type key struct {
		p      Protocol
		method string
	}
	before := map[key]float64{}
	keys := []key{{ProtocolV1, "getLatestHeight"}, {ProtocolV1, unknownMethod}, {ProtocolV2, "test_named"},
		{ProtocolV2, unknownMethod}, {ProtocolV1, "getBlock"}}
	for _, k := range keys {
		before[k] = count(k.p, k.method)
	}
	ctx := context.Background()
	serve(s, ctx, "["+rpcCall("getLatestHeight", "")+","+rpcCall("getLatestHeight", "")+","+rpcCall("made_up", "")+"]")
	// Refused by the offset check, still a call of getBlock.
	serve(s, ctx, rpcCall("getBlock", `{"offset":1000000000}`))
	// A request object that is refused names no method the server serves.
	serve(s, ctx, `{"jsonrpc":"1.0","id":1,"method":"getLatestHeight"}`)
	serve(s.V2(), ctx, "["+rpcCall("test_named", "")+",7,"+rpcCall("getLatestHeight", "")+"]")

	want := map[key]float64{keys[0]: 2, keys[1]: 2, keys[2]: 1, keys[3]: 2, keys[4]: 1}
	for _, k := range keys {
		assert.Equal(t, want[k], count(k.p, k.method)-before[k], "%v", k)
	}
}
