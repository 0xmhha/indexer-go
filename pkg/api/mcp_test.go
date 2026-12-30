package api

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/common/expfmt"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"

	"github.com/0xmhha/indexer-go/pkg/mcp"
)

const mcpArgument = "argument-that-must-not-be-logged"

type mcpTool struct {
	name string
	fn   func(context.Context, mcp.Principal) (any, error)
}

func (t mcpTool) Spec() mcp.ToolSpec {
	return mcp.ToolSpec{Name: t.name, Input: &mcp.Schema{Type: mcp.TypeObject, Properties: map[string]*mcp.Schema{
		"text": {Type: mcp.TypeString, MaxLength: 100},
	}}}
}

func (t mcpTool) Call(ctx context.Context, p mcp.Principal, _ json.RawMessage) (any, error) {
	return t.fn(ctx, p)
}

type mcpServerOptions struct {
	configure func(*Config)
	tools     []mcp.Tool
	quota     mcp.Quota
}

// mcpServer is an API server that serves /mcp, and its log.
func mcpServer(t *testing.T, o mcpServerOptions) (*Server, *observer.ObservedLogs) {
	t.Helper()
	tools := append([]mcp.Tool{mcpTool{name: "who", fn: func(_ context.Context, p mcp.Principal) (any, error) {
		return map[string]any{"label": p.Label, "scopes": p.Scopes}, nil
	}}}, o.tools...)
	core, logs := observer.New(zapcore.DebugLevel)
	server, err := mcp.New(mcp.Config{Name: "indexer", Version: "test", Tools: tools, Quota: o.quota, Logger: zap.New(core)})
	require.NoError(t, err)
	cfg := DefaultConfig()
	cfg.AllowedOrigins = []string{"*", "https://app.example"}
	cfg.APIKeys = map[string]string{keyOps: "ops", keyPlain: "plain", keyAgent: "agent"}
	cfg.KeyScopes = map[string][]string{"ops": {"ops_admin"}, "agent": {"agent_read"}}
	if o.configure != nil {
		o.configure(cfg)
	}
	s, err := NewServerWithOptions(cfg, zap.New(core), &mockStorage{}, &ServerOptions{MCP: server})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, s.Stop(context.Background())) })
	return s, logs
}

func mcpCall(tool string) string {
	return `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"` + tool + `","arguments":{"text":"` + mcpArgument + `"}}}`
}

// mcpRequest is a POST of body by the agent key; headers replace the
// defaults and an empty value removes one.
func mcpRequest(method, target, body string, headers map[string]string) *http.Request {
	r := httptest.NewRequest(method, target, strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Authorization", "Bearer "+keyAgent)
	r.Header.Set(mcp.HeaderProtocolVersion, "2025-11-25")
	for name, value := range headers {
		if value == "" {
			r.Header.Del(name)
		} else {
			r.Header.Set(name, value)
		}
	}
	return r
}

func mcpDo(s *Server, r *http.Request) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	s.Router().ServeHTTP(w, r)
	return w
}

func TestMCPAccess(t *testing.T) {
	for _, keyAuth := range []bool{false, true} {
		s, logs := mcpServer(t, mcpServerOptions{configure: func(c *Config) { c.EnableAPIKeyAuth = keyAuth }})
		none := map[string]string{"Authorization": ""}
		cases := []struct {
			name    string
			method  string
			target  string
			headers map[string]string
			status  int
		}{
			{"agent key", "POST", "/mcp", nil, 200},
			{"X-API-Key", "POST", "/mcp", map[string]string{"Authorization": "", "X-API-Key": keyAgent}, 200},
			{"no key", "POST", "/mcp", none, 401},
			{"no key, GET", "GET", "/mcp", none, 401},
			{"unknown key", "POST", "/mcp", map[string]string{"Authorization": "Bearer unknown-" + keyAgent}, 401},
			{"basic", "POST", "/mcp", map[string]string{"Authorization": "Basic " + keyAgent}, 401},
			{"default scopes", "POST", "/mcp", map[string]string{"Authorization": "Bearer " + keyPlain}, 403},
			{"other scope", "POST", "/mcp", map[string]string{"Authorization": "Bearer " + keyOps}, 403},
			{"key in the URL", "POST", "/mcp?api_key=" + keyAgent, none, 400},
			{"key in the URL beside a header", "POST", "/mcp?api_key=" + keyAgent, nil, 400},
			{"empty key in the URL", "POST", "/mcp?api_key=", nil, 400},
			{"escaped name", "POST", "/mcp?api%5Fkey=x", nil, 400},
			{"unreadable value", "POST", "/mcp?a=1&api_key=%zz", nil, 400},
			{"other query", "POST", "/mcp?trace=1", nil, 200},
			{"GET with a key", "GET", "/mcp", nil, 405},
			{"own host, not listed", "POST", "/mcp", map[string]string{"Origin": "http://example.com"}, 403},
			{"key after a semicolon", "POST", "/mcp?a=1;api_key=" + keyAgent, nil, 400},
			{"key before a semicolon", "POST", "/mcp?api_key=x;a=1", nil, 400},
			{"listed origin", "POST", "/mcp", map[string]string{"Origin": "https://App.example/"}, 200},
			{"other origin, * configured", "POST", "/mcp", map[string]string{"Origin": "https://other.example"}, 403},
			{"null origin", "POST", "/mcp", map[string]string{"Origin": "null"}, 403},
			{"origin before the key", "POST", "/mcp", map[string]string{"Origin": "https://other.example", "Authorization": ""}, 403},
			{"origin before an unknown key", "POST", "/mcp", map[string]string{"Origin": "https://other.example", "Authorization": "Bearer nope"}, 403},
			{"trailing slash", "POST", "/mcp/", nil, 404},
			{"under a chain", "POST", "/chains/1/mcp", nil, 404},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				r := mcpRequest(tc.method, tc.target, mcpCall("who"), tc.headers)
				w := mcpDo(s, r)
				require.Equal(t, tc.status, w.Code, "key auth %v: %s", keyAuth, w.Body.String())
				assert.Equal(t, tc.status == 401, w.Header().Get("WWW-Authenticate") == "Bearer")
				assert.NotContains(t, w.Body.String(), "-0123456789abcdef")
				if tc.status == 200 {
					assert.Contains(t, w.Body.String(), `"label":"agent"`)
					assert.Contains(t, w.Body.String(), `"scopes":["agent_read"]`)
				}
			})
		}
		assertNoMCPSecrets(t, logs)
	}
}

// Two Origin headers are refused, listed or not: a proxy and this server
// could each read another one.
func TestMCPTwoOrigins(t *testing.T) {
	s, _ := mcpServer(t, mcpServerOptions{})
	r := mcpRequest("POST", "/mcp", mcpCall("who"), nil)
	r.Header.Add("Origin", "https://app.example")
	r.Header.Add("Origin", "https://app.example")
	require.Equal(t, http.StatusForbidden, mcpDo(s, r).Code)
}

// X-API-Key is the key of a request that sends both headers.
func TestMCPBothKeyHeaders(t *testing.T) {
	s, _ := mcpServer(t, mcpServerOptions{})
	both := func(apiKey, bearer string) int {
		return mcpDo(s, mcpRequest("POST", "/mcp", mcpCall("who"),
			map[string]string{"X-API-Key": apiKey, "Authorization": "Bearer " + bearer})).Code
	}
	require.Equal(t, http.StatusOK, both(keyAgent, keyPlain))
	require.Equal(t, http.StatusForbidden, both(keyPlain, keyAgent))
}

// refusalCount is the refusals counted for reason.
func refusalCount(t *testing.T, reason string) float64 {
	t.Helper()
	families, err := prometheus.DefaultGatherer.Gather()
	require.NoError(t, err)
	for _, family := range families {
		if family.GetName() != "api_mcp_refusals_total" {
			continue
		}
		for _, metric := range family.GetMetric() {
			if metric.GetLabel()[0].GetValue() == reason {
				return metric.GetCounter().GetValue()
			}
		}
	}
	return 0
}

func TestMCPRefusalsAreCounted(t *testing.T) {
	s, _ := mcpServer(t, mcpServerOptions{})
	for reason, r := range map[string]*http.Request{
		"origin":      mcpRequest("POST", "/mcp", "", map[string]string{"Origin": "https://other.example"}),
		"url_key":     mcpRequest("POST", "/mcp?api_key=x", "", nil),
		"no_key":      mcpRequest("POST", "/mcp", "", map[string]string{"Authorization": ""}),
		"unknown_key": mcpRequest("POST", "/mcp", "", map[string]string{"Authorization": "Bearer unknown"}),
		"scope":       mcpRequest("POST", "/mcp", "", map[string]string{"Authorization": "Bearer " + keyPlain}),
	} {
		before := refusalCount(t, reason)
		mcpDo(s, r)
		assert.Equal(t, before+1, refusalCount(t, reason), reason)
	}
}

// The write timeout of the server does not cut the answer of a call: the
// writers of the middleware stack let the handler move the deadline.
func TestMCPWriteTimeoutDoesNotCutACall(t *testing.T) {
	s, _ := mcpServer(t, mcpServerOptions{tools: []mcp.Tool{
		mcpTool{name: "slow", fn: func(context.Context, mcp.Principal) (any, error) {
			time.Sleep(300 * time.Millisecond)
			return map[string]any{"done": true}, nil
		}},
	}})
	s.server.WriteTimeout = 100 * time.Millisecond
	listener, err := newLoopbackListener()
	require.NoError(t, err)
	served := make(chan error, 1)
	go func() { served <- s.server.Serve(listener) }()

	r := mcpRequest("POST", "/mcp", mcpCall("slow"), nil)
	r.RequestURI = ""
	r.URL.Scheme, r.URL.Host = "http", listener.Addr().String()
	client := &http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{DisableKeepAlives: true}}
	resp, err := client.Do(r)
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()
	data, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	require.Contains(t, string(data), `"done":true`)
	require.NoError(t, s.Stop(context.Background()))
	require.ErrorIs(t, <-served, http.ErrServerClosed)
}

// Neither a key nor the arguments of a call are logged or published.
func assertNoMCPSecrets(t *testing.T, logs *observer.ObservedLogs) {
	t.Helper()
	require.NotZero(t, logs.Len())
	var out bytes.Buffer
	for _, entry := range logs.All() {
		out.WriteString(entry.Message)
		fields, err := json.Marshal(entry.ContextMap())
		require.NoError(t, err)
		out.Write(fields)
	}
	families, err := prometheus.DefaultGatherer.Gather()
	require.NoError(t, err)
	for _, family := range families {
		if strings.HasPrefix(family.GetName(), "api_mcp_") {
			_, err := expfmt.MetricFamilyToText(&out, family)
			require.NoError(t, err)
		}
	}
	require.Contains(t, out.String(), "api_mcp_refusals_total")
	for _, secret := range []string{"-0123456789abcdef", mcpArgument} {
		require.NotContains(t, out.String(), secret)
	}
}

func TestMCPFailuresHideKeysAndArguments(t *testing.T) {
	s, logs := mcpServer(t, mcpServerOptions{tools: []mcp.Tool{
		mcpTool{name: "panics", fn: func(context.Context, mcp.Principal) (any, error) { panic("broken") }},
	}})
	w := mcpDo(s, mcpRequest("POST", "/mcp", mcpCall("panics"), nil))
	require.Equal(t, 200, w.Code)
	require.Contains(t, w.Body.String(), "internal error")
	mcpDo(s, mcpRequest("POST", "/mcp?api_key="+keyAgent, mcpCall("who"), nil))
	mcpDo(s, mcpRequest("POST", "/mcp", mcpCall("who"), map[string]string{"Authorization": "Bearer unknown-" + keyAgent}))
	assertNoMCPSecrets(t, logs)
}

func TestMCPPreflight(t *testing.T) {
	preflight := func(origin string) *http.Request {
		r := httptest.NewRequest(http.MethodOptions, "/mcp", nil)
		r.Header.Set("Origin", origin)
		r.Header.Set("Access-Control-Request-Method", "POST")
		return r
	}
	s, _ := mcpServer(t, mcpServerOptions{})
	w := mcpDo(s, preflight("https://app.example"))
	require.Equal(t, http.StatusNoContent, w.Code)
	require.Equal(t, "https://app.example", w.Header().Get("Access-Control-Allow-Origin"))
	require.Equal(t, "POST, OPTIONS", w.Header().Get("Access-Control-Allow-Methods"))
	for _, header := range []string{"Authorization", "Content-Type", "X-API-Key", "MCP-Protocol-Version", "Mcp-Method", "Mcp-Name"} {
		require.Contains(t, w.Header().Get("Access-Control-Allow-Headers"), header)
	}
	require.Empty(t, w.Header().Get("Access-Control-Allow-Credentials"))
	require.Equal(t, "Origin", w.Header().Get("Vary"))
	require.Equal(t, "300", w.Header().Get("Access-Control-Max-Age"))
	require.Zero(t, w.Body.Len())

	// An answer a page reads shows it when to try again.
	w = mcpDo(s, mcpRequest("POST", "/mcp", mcpCall("who"), map[string]string{"Origin": "https://app.example"}))
	require.Equal(t, "Retry-After", w.Header().Get("Access-Control-Expose-Headers"))

	// OPTIONS that asks for no method is not a preflight.
	options := map[string]string{"Origin": "https://app.example", "Authorization": ""}
	require.Equal(t, http.StatusUnauthorized, mcpDo(s, mcpRequest("OPTIONS", "/mcp", "", options)).Code)
	w = mcpDo(s, mcpRequest("OPTIONS", "/mcp", "", map[string]string{"Origin": "https://app.example"}))
	require.Equal(t, http.StatusMethodNotAllowed, w.Code)
	require.Equal(t, "POST", w.Header().Get("Allow"))

	w = mcpDo(s, preflight("https://other.example"))
	require.Equal(t, http.StatusForbidden, w.Code)
	require.Empty(t, w.Header().Get("Access-Control-Allow-Origin"))

	// The other paths keep their CORS answer.
	other := preflight("https://other.example")
	other.URL.Path = "/graphql"
	w = mcpDo(s, other)
	require.Equal(t, http.StatusOK, w.Code)
	require.Equal(t, "*", w.Header().Get("Access-Control-Allow-Origin"))

	off, _ := mcpServer(t, mcpServerOptions{configure: func(c *Config) { c.EnableCORS = false }})
	w = mcpDo(off, preflight("https://app.example"))
	require.Equal(t, http.StatusUnauthorized, w.Code)
	require.Empty(t, w.Header().Get("Access-Control-Allow-Origin"))
}

// Without ServerOptions.MCP the path is not there, and HealthOnly serves none.
func TestMCPOff(t *testing.T) {
	cfg := DefaultConfig()
	s, err := NewServerWithOptions(cfg, zap.NewNop(), &mockStorage{}, nil)
	require.NoError(t, err)
	defer func() { require.NoError(t, s.Stop(context.Background())) }()
	require.Equal(t, http.StatusNotFound, mcpDo(s, mcpRequest("POST", "/mcp", mcpCall("who"), nil)).Code)

	health, _ := mcpServer(t, mcpServerOptions{configure: func(c *Config) { c.HealthOnly = true }})
	require.Equal(t, http.StatusNotFound, mcpDo(health, mcpRequest("POST", "/mcp", mcpCall("who"), nil)).Code)
}

// /mcp is under the rate limit of the server like every path.
func TestMCPRateLimit(t *testing.T) {
	s, _ := mcpServer(t, mcpServerOptions{configure: func(c *Config) { c.RateLimitPerSecond, c.RateLimitBurst = 0.001, 2 }})
	for _, want := range []int{200, 200, 429} {
		require.Equal(t, want, mcpDo(s, mcpRequest("POST", "/mcp", mcpCall("who"), nil)).Code)
	}
}

// Stop waits for a running call as for any request.
func TestMCPStopWaitsForCalls(t *testing.T) {
	started, release := make(chan struct{}), make(chan struct{})
	s, _ := mcpServer(t, mcpServerOptions{tools: []mcp.Tool{
		mcpTool{name: "held", fn: func(context.Context, mcp.Principal) (any, error) {
			close(started)
			<-release
			return map[string]any{"done": true}, nil
		}},
	}})
	listener, err := newLoopbackListener()
	require.NoError(t, err)
	served := make(chan error, 1)
	go func() { served <- s.server.Serve(listener) }()

	answered := make(chan string, 1)
	go func() {
		r := mcpRequest("POST", "/mcp", mcpCall("held"), nil)
		r.RequestURI = ""
		r.URL.Scheme, r.URL.Host = "http", listener.Addr().String()
		client := &http.Client{Transport: &http.Transport{DisableKeepAlives: true}}
		resp, err := client.Do(r)
		if err != nil {
			answered <- err.Error()
			return
		}
		defer func() { _ = resp.Body.Close() }()
		data, _ := io.ReadAll(resp.Body)
		answered <- string(data)
	}()
	<-started
	stopped := make(chan error, 1)
	go func() { stopped <- s.Stop(context.Background()) }()
	select {
	case <-stopped:
		t.Fatal("Stop returned with a call running")
	case <-time.After(100 * time.Millisecond):
	}
	close(release)
	require.NoError(t, <-stopped)
	require.Contains(t, <-answered, `"done":true`)
	require.ErrorIs(t, <-served, http.ErrServerClosed)
}

func newLoopbackListener() (net.Listener, error) { return net.Listen("tcp", "127.0.0.1:0") }
