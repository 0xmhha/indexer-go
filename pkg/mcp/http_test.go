package mcp

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus/testutil"
	"github.com/stretchr/testify/require"
)

var testPrincipal = Principal{Label: "agent", Scopes: []string{"agent_read"}}

func handlerOf(s *Server) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { s.ServeHTTPAs(w, r, testPrincipal) })
}

// post builds a POST of body; headers replace the defaults, and an empty
// value list removes one.
func post(body string, headers http.Header) *http.Request {
	r := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Accept", "application/json, text/event-stream")
	for name, values := range headers {
		r.Header.Del(name)
		for _, v := range values {
			r.Header.Add(name, v)
		}
	}
	return r
}

func serveHTTP(t testing.TB, s *Server, r *http.Request) (*httptest.ResponseRecorder, map[string]any) {
	t.Helper()
	w := httptest.NewRecorder()
	s.ServeHTTPAs(w, r, testPrincipal)
	var m map[string]any
	if w.Body.Len() > 0 {
		require.Equal(t, "application/json", w.Header().Get("Content-Type"))
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &m), w.Body.String())
	}
	return w, m
}

func modernBody(method, params string) string {
	if params != "" {
		params += ","
	}
	return `{"jsonrpc":"2.0","id":1,"method":"` + method + `","params":{` + params + modernMeta + `}}`
}

// modernHeaders are the headers of a current request; name is left out when
// empty.
func modernHeaders(method, name string) http.Header {
	h := legacyHeaders("2026-07-28")
	h.Set(HeaderMethod, method)
	if name != "" {
		h.Set(HeaderName, name)
	}
	return h
}

// legacyHeaders are the headers of a request that names version.
func legacyHeaders(version string) http.Header {
	h := http.Header{}
	h.Set(HeaderProtocolVersion, version)
	return h
}

func with(h http.Header, name string, values ...string) http.Header {
	h = h.Clone()
	h[http.CanonicalHeaderKey(name)] = values
	return h
}

func TestHTTPStatuses(t *testing.T) {
	cfg := fixtureConfig()
	cfg.Limits.MaxLineBytes = 4096
	s := newServer(t, cfg)

	call := modernBody("tools/call", `"name":"echo","arguments":{}`)
	callHeaders := modernHeaders("tools/call", "echo")
	read := modernBody("resources/read", `"uri":"test://doc"`)
	list := modernBody("tools/list", "")
	listHeaders := modernHeaders("tools/list", "")
	const legacyList = `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`
	const initialize = `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-11-25"}}`
	const initialized = `{"jsonrpc":"2.0","method":"notifications/initialized"}`
	modernNotification := `{"jsonrpc":"2.0","method":"notifications/cancelled","params":{` + modernMeta + `}}`
	noCapabilities := `{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28"}}}`
	old := strings.ReplaceAll(list, "2026-07-28", "2099-01-01")
	encoded := func(v string) string { return "=?base64?" + base64.StdEncoding.EncodeToString([]byte(v)) + "?=" }

	cases := []struct {
		name    string
		body    string
		headers http.Header
		status  int
		code    int // 0: a result or no body
	}{
		{"call", call, callHeaders, 200, 0},
		{"call, encoded name", call, modernHeaders("tools/call", encoded("echo")), 200, 0},
		{"read", read, modernHeaders("resources/read", "test://doc"), 200, 0},
		{"list", list, listHeaders, 200, 0},
		{"list with a name header", list, modernHeaders("tools/list", "anything"), 200, 0},
		{"discover", modernBody("server/discover", ""), modernHeaders("server/discover", ""), 200, 0},
		{"unknown tool", modernBody("tools/call", `"name":"none"`), modernHeaders("tools/call", "none"), 200, -32602},
		{"unknown method", modernBody("tools/run", ""), modernHeaders("tools/run", ""), 404, -32601},
		{"initialize of the current revision", modernBody("initialize", ""), modernHeaders("initialize", ""), 404, -32601},
		{"no capabilities", noCapabilities, listHeaders, 400, -32602},
		{"unsupported version", old, with(listHeaders, HeaderProtocolVersion, "2099-01-01"), 400, -32022},
		{"current header without _meta", legacyList, legacyHeaders("2026-07-28"), 400, -32020},
		{"current header, initialize without _meta", initialize, legacyHeaders("2026-07-28"), 400, -32020},
		{"current header, ping without _meta", `{"jsonrpc":"2.0","id":1,"method":"ping"}`, legacyHeaders("2026-07-28"), 400, -32020},
		{"current header, response", `{"jsonrpc":"2.0","id":1,"result":{}}`, legacyHeaders("2026-07-28"), 400, -32020},
		{"name with a character no header holds", modernBody("resources/read", "\"uri\":\"test://\u00e9\""), modernHeaders("resources/read", "test://\u00e9"), 400, -32020},
		{"name with a control character", modernBody("resources/read", `"uri":"test://\u007f"`), modernHeaders("resources/read", "test://\x7f"), 400, -32020},
		{"no version header", list, with(listHeaders, HeaderProtocolVersion), 400, -32020},
		{"other version header", list, with(listHeaders, HeaderProtocolVersion, "2025-11-25"), 400, -32020},
		{"two version headers", list, with(listHeaders, HeaderProtocolVersion, "2026-07-28", "2026-07-28"), 400, -32020},
		{"no method header", list, with(listHeaders, HeaderMethod), 400, -32020},
		{"other method header", list, with(listHeaders, HeaderMethod, "tools/call"), 400, -32020},
		{"method header case", list, with(listHeaders, HeaderMethod, "Tools/List"), 400, -32020},
		{"two method headers", list, with(listHeaders, HeaderMethod, "tools/list", "tools/list"), 400, -32020},
		{"method header not ASCII", list, with(listHeaders, HeaderMethod, "tools/list\u00e9"), 400, -32020},
		{"no name header", call, with(callHeaders, HeaderName), 400, -32020},
		{"other name header", call, with(callHeaders, HeaderName, "other"), 400, -32020},
		{"two name headers", call, with(callHeaders, HeaderName, "echo", "echo"), 400, -32020},
		{"name not Base64", call, with(callHeaders, HeaderName, "=?base64?!!?="), 400, -32020},
		{"name header of a read", read, modernHeaders("resources/read", "test://other"), 400, -32020},
		{"name of another parameter", modernBody("resources/read", `"name":"x","uri":"test://doc"`), modernHeaders("resources/read", "x"), 400, -32020},

		{"initialize", initialize, nil, 200, 0},
		{"initialize with a version header", initialize, legacyHeaders("2025-06-18"), 200, 0},
		{"2025-11-25", legacyList, legacyHeaders("2025-11-25"), 200, 0},
		{"2025-06-18", legacyList, legacyHeaders("2025-06-18"), 200, 0},
		{"2025-03-26", legacyList, legacyHeaders("2025-03-26"), 400, -32022},
		{"no version at all", legacyList, nil, 400, -32020},
		{"unknown method of an earlier revision", `{"jsonrpc":"2.0","id":1,"method":"tools/run"}`, legacyHeaders("2025-11-25"), 200, -32601},
		{"unknown resource of an earlier revision", `{"jsonrpc":"2.0","id":1,"method":"resources/read","params":{"uri":"test://no"}}`, legacyHeaders("2025-11-25"), 200, -32002},
		{"notification", initialized, legacyHeaders("2025-11-25"), 202, 0},
		{"response", `{"jsonrpc":"2.0","id":1,"result":{}}`, legacyHeaders("2025-11-25"), 202, 0},
		{"response without jsonrpc", `{"id":1,"result":{}}`, legacyHeaders("2025-11-25"), 400, -32600},
		{"error response of another jsonrpc", `{"jsonrpc":"1.0","id":1,"error":{}}`, legacyHeaders("2025-11-25"), 400, -32600},
		{"response without jsonrpc or id", `{"result":{}}`, legacyHeaders("2025-11-25"), 400, -32600},
		{"notification without jsonrpc", `{"method":"notifications/initialized"}`, legacyHeaders("2025-11-25"), 400, -32600},
		{"request without jsonrpc", `{"id":1,"method":"tools/list"}`, legacyHeaders("2025-11-25"), 400, -32600},
		{"notification of the current revision without _meta", initialized, legacyHeaders("2026-07-28"), 400, -32020},
		{"notification of the current revision", modernNotification, legacyHeaders("2026-07-28"), 202, 0},
		{"notification, other version header", modernNotification, legacyHeaders("2025-11-25"), 400, -32020},
		{"notification, no version header", modernNotification, nil, 400, -32020},
		{"notification without a version", initialized, nil, 400, -32020},

		{"not JSON", "{", listHeaders, 400, -32700},
		{"batch", "[" + list + "]", listHeaders, 400, -32600},
		{"params not an object", `{"jsonrpc":"2.0","id":1,"method":"tools/list","params":[]}`, listHeaders, 400, -32602},
		{"too large", list + strings.Repeat(" ", 4096), listHeaders, 413, -32600},
		{"no content type", list, with(listHeaders, "Content-Type"), 415, -32600},
		{"text", list, with(listHeaders, "Content-Type", "text/plain"), 415, -32600},
		{"another application type", list, with(listHeaders, "Content-Type", "application/xml"), 415, -32600},
		{"a type that begins like JSON", list, with(listHeaders, "Content-Type", "application/json-seq"), 415, -32600},
		{"content type with a charset", list, with(listHeaders, "Content-Type", "application/json; charset=utf-8"), 200, 0},
		{"no accept", list, with(listHeaders, "Accept"), 200, 0},
		{"accept JSON only", list, with(listHeaders, "Accept", "application/json"), 200, 0},
		{"accept anything", list, with(listHeaders, "Accept", "*/*"), 200, 0},
		{"accept application", list, with(listHeaders, "Accept", "text/html, application/*;q=0.1"), 200, 0},
		{"accept in two headers", list, with(listHeaders, "Accept", "text/event-stream", "application/json"), 200, 0},
		{"accept events only", list, with(listHeaders, "Accept", "text/event-stream"), 406, -32600},
		{"accept refuses JSON", list, with(listHeaders, "Accept", "application/json;q=0, */*"), 406, -32600},
		{"session headers", list, with(with(listHeaders, "Mcp-Session-Id", "abc"), "Last-Event-ID", "7"), 200, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w, m := serveHTTP(t, s, post(tc.body, tc.headers))
			require.Equal(t, tc.status, w.Code, w.Body.String())
			require.Empty(t, w.Header().Get("Mcp-Session-Id"))
			require.Equal(t, "no-store", w.Header().Get("Cache-Control"))
			switch {
			case tc.status == 202:
				require.Zero(t, w.Body.Len())
			case tc.code == 0:
				resultOf(t, m)
			default:
				require.Equal(t, tc.code, errorCode(t, m), w.Body.String())
			}
		})
	}

	for _, method := range []string{http.MethodGet, http.MethodDelete, http.MethodPut, http.MethodHead} {
		w := httptest.NewRecorder()
		s.ServeHTTPAs(w, httptest.NewRequest(method, "/mcp", nil), testPrincipal)
		require.Equal(t, http.StatusMethodNotAllowed, w.Code, method)
		require.Equal(t, "POST", w.Header().Get("Allow"), method)
	}
}

// An unsupported version is answered alike wherever it is named.
func TestHTTPUnsupportedVersionData(t *testing.T) {
	s := newServer(t, fixtureConfig())
	data := func(body string, headers http.Header) any {
		_, m := serveHTTP(t, s, post(body, headers))
		require.Equal(t, -32022, errorCode(t, m))
		return m["error"].(map[string]any)["data"]
	}
	want := map[string]any{"supported": []any{"2026-07-28"}, "requested": "2025-03-26"}
	require.Equal(t, want, data(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`, legacyHeaders("2025-03-26")))
	require.Equal(t, want, data(strings.ReplaceAll(modernBody("tools/list", ""), "2026-07-28", "2025-03-26"),
		with(modernHeaders("tools/list", ""), HeaderProtocolVersion, "2025-03-26")))
	long := data(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`, legacyHeaders(strings.Repeat("9", 500)))
	require.Len(t, long.(map[string]any)["requested"], 64)
}

// A header error answers with the id of the request.
func TestHTTPHeaderErrorNamesTheRequest(t *testing.T) {
	_, m := serveHTTP(t, newServer(t, fixtureConfig()), post(modernBody("tools/list", ""), nil))
	require.Equal(t, -32020, errorCode(t, m))
	require.EqualValues(t, 1, m["id"])
}

func TestHeaderDecoding(t *testing.T) {
	enc := func(v string) string { return base64.StdEncoding.EncodeToString([]byte(v)) }
	cases := []struct {
		header, want string
		ok           bool
	}{
		{"echo", "echo", true},
		{"", "", true},
		{"=?base64?" + enc("Hello, \u4e16\u754c") + "?=", "Hello, \u4e16\u754c", true},
		{"=?base64?" + enc(" padded ") + "?=", " padded ", true},
		{"=?base64?PT9iYXNlNjQ/bGl0ZXJhbD89?=", "=?base64?literal?=", true},
		{"=?base64??=", "", true},
		// Not wholly marked: the value is itself.
		{"=?base64?abc", "=?base64?abc", true},
		{"abc?=", "abc?=", true},
		{"=?BASE64?ZWNobw==?=", "=?BASE64?ZWNobw==?=", true},
		{"=?base64?=", "=?base64?=", true},
		// Marked and unreadable.
		{"=?base64?ZWNobw?=", "", false},
		{"=?base64?ZWNobw===?=", "", false},
		{"=?base64?ZWN obw==?=", "", false},
		{"=?base64?ZWNo\nbw==?=", "", false},
		{"=?base64?ZWNobx==?=", "", false}, // bits left over
		{"=?base64?" + enc("\xff\xfe") + "?=", "", false},
	}
	for _, tc := range cases {
		got, ok := decodeHeaderValue(tc.header)
		require.Equal(t, tc.ok, ok, "%q", tc.header)
		require.Equal(t, tc.want, got, "%q", tc.header)
	}
}

func FuzzHeaderValue(f *testing.F) {
	for _, seed := range []string{"echo", "=?base64?ZWNobw==?=", "=?base64??=", "=?base64?=", "=?base64?\n?=", "?==?base64?"} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, value string) {
		// Every text has an encoded form that reads back as itself.
		if utf8Valid := strings.ToValidUTF8(value, ""); utf8Valid == value {
			got, ok := decodeHeaderValue(base64Prefix + base64.StdEncoding.EncodeToString([]byte(value)) + base64Suffix)
			require.True(t, ok)
			require.Equal(t, value, got)
		}
		got, ok := decodeHeaderValue(value)
		marked := len(value) >= len(base64Prefix)+len(base64Suffix) &&
			strings.HasPrefix(value, base64Prefix) && strings.HasSuffix(value, base64Suffix)
		switch {
		case !marked:
			require.True(t, ok)
			require.Equal(t, value, got)
		case ok:
			inner := value[len(base64Prefix) : len(value)-len(base64Suffix)]
			require.Equal(t, inner, base64.StdEncoding.EncodeToString([]byte(got)))
		default:
			require.Empty(t, got)
		}
	})
}

// Both eras' sequences over a real server.
func TestHTTPSequences(t *testing.T) {
	web := httptest.NewServer(handlerOf(newServer(t, fixtureConfig())))
	defer web.Close()
	client := web.Client()
	defer client.CloseIdleConnections()

	ask := func(body string, headers http.Header) map[string]any {
		r := post(body, headers)
		r.RequestURI = ""
		r.URL.Scheme, r.URL.Host = "http", strings.TrimPrefix(web.URL, "http://")
		resp, err := client.Do(r)
		require.NoError(t, err)
		defer func() { _ = resp.Body.Close() }()
		data, err := io.ReadAll(resp.Body)
		require.NoError(t, err)
		if resp.StatusCode == http.StatusAccepted {
			require.Empty(t, data)
			return nil
		}
		require.Equal(t, http.StatusOK, resp.StatusCode, string(data))
		var m map[string]any
		require.NoError(t, json.Unmarshal(data, &m), string(data))
		return resultOf(t, m)
	}

	require.Contains(t, ask(modernBody("server/discover", ""), modernHeaders("server/discover", "")), "supportedVersions")
	for _, list := range []string{"tools/list", "resources/list", "resources/templates/list", "prompts/list"} {
		require.Equal(t, "complete", ask(modernBody(list, ""), modernHeaders(list, ""))["resultType"])
	}
	require.Contains(t, ask(modernBody("tools/call", `"name":"echo"`), modernHeaders("tools/call", "echo"))["structuredContent"], "label")
	require.Contains(t, ask(modernBody("resources/read", `"uri":"test://doc"`), modernHeaders("resources/read", "test://doc")), "contents")
	require.Contains(t, ask(modernBody("prompts/get", `"name":"explain","arguments":{"tx":"1"}`), modernHeaders("prompts/get", "explain")), "messages")

	for _, version := range []string{"2025-11-25", "2025-06-18"} {
		h := legacyHeaders(version)
		require.Equal(t, version, ask(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"`+version+`"}}`, nil)["protocolVersion"])
		require.Nil(t, ask(`{"jsonrpc":"2.0","method":"notifications/initialized"}`, h))
		ask(`{"jsonrpc":"2.0","id":2,"method":"ping"}`, h)
		require.Len(t, ask(`{"jsonrpc":"2.0","id":3,"method":"tools/list"}`, h)["tools"], 1)
		ask(`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"echo"}}`, h)
		ask(`{"jsonrpc":"2.0","id":5,"method":"resources/read","params":{"uri":"test://doc"}}`, h)
		ask(`{"jsonrpc":"2.0","id":6,"method":"prompts/get","params":{"name":"explain","arguments":{"tx":"1"}}}`, h)
	}
}

// A client that leaves ends its call.
func TestHTTPDisconnectCancels(t *testing.T) {
	started, ended := make(chan struct{}, 1), make(chan struct{}, 1)
	cfg := fixtureConfig()
	cfg.Tools = append(cfg.Tools, blockTool(started, ended))
	cfg.Limits.CallTimeout = time.Minute
	web := httptest.NewServer(handlerOf(newServer(t, cfg)))
	defer web.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	r, err := http.NewRequestWithContext(ctx, http.MethodPost, web.URL,
		strings.NewReader(modernBody("tools/call", `"name":"block"`)))
	require.NoError(t, err)
	r.Header = modernHeaders("tools/call", "block")
	r.Header.Set("Content-Type", "application/json")
	gone := make(chan struct{})
	go func() {
		defer close(gone)
		resp, err := web.Client().Do(r)
		if err == nil {
			_ = resp.Body.Close()
		}
	}()
	wait(t, started, "call did not start")
	cancel()
	wait(t, ended, "call did not end")
	wait(t, gone, "request did not end")
}

// The write timeout of the server does not cut the answer of a call.
func TestHTTPWriteTimeoutDoesNotCutACall(t *testing.T) {
	cfg := fixtureConfig()
	cfg.Tools = append(cfg.Tools, tool("slow", func(context.Context) (any, error) {
		time.Sleep(300 * time.Millisecond)
		return map[string]any{}, nil
	}))
	web := httptest.NewUnstartedServer(handlerOf(newServer(t, cfg)))
	web.Config.WriteTimeout = 100 * time.Millisecond
	web.Start()
	defer web.Close()
	r, err := http.NewRequest(http.MethodPost, web.URL, strings.NewReader(modernBody("tools/call", `"name":"slow"`)))
	require.NoError(t, err)
	r.Header = modernHeaders("tools/call", "slow")
	r.Header.Set("Content-Type", "application/json")
	resp, err := web.Client().Do(r)
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()
	data, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	require.Contains(t, string(data), "structuredContent")
}

// What a client sends never becomes a label.
func TestHTTPMetricLabels(t *testing.T) {
	s := newServer(t, fixtureConfig())
	other := requests.WithLabelValues("other", "error")
	before := testutil.ToFloat64(other)
	serveHTTP(t, s, post(modernBody("made/up", ""), modernHeaders("made/up", "")))
	require.Equal(t, before+1, testutil.ToFloat64(other))
	refused := refusals.WithLabelValues("headers")
	before = testutil.ToFloat64(refused)
	serveHTTP(t, s, post(modernBody("tools/list", ""), nil))
	require.Equal(t, before+1, testutil.ToFloat64(refused))
	failed := requests.WithLabelValues("tools/call", "tool_error")
	before = testutil.ToFloat64(failed)
	serveHTTP(t, s, post(modernBody("tools/call", `"name":"echo","arguments":1`), modernHeaders("tools/call", "echo")))
	require.Equal(t, before+1, testutil.ToFloat64(failed))
}
