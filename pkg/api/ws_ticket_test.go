package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	gws "github.com/gorilla/websocket"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"

	apimiddleware "github.com/0xmhha/indexer-go/internal/api/middleware"
	"github.com/0xmhha/indexer-go/internal/notifications"
	"github.com/0xmhha/indexer-go/pkg/core/port"
)

const (
	ticketIssuePath = "/v1/auth/ws-ticket" // TicketPath, spelled as clients do
	// Test keys and their labels.
	aliceKey  = "alice-key-0123456789abcdef01"
	readerKey = "reader-key-0123456789abcdef0"
)

func ticketConfig(requireKeys bool) *Config {
	cfg := DefaultConfig()
	cfg.EnableGraphQL = true
	cfg.EnableRateLimit = false
	cfg.EnableAPIKeyAuth = requireKeys
	cfg.APIKeys = map[string]string{aliceKey: "alice", readerKey: "reader"}
	cfg.KeyScopes = map[string][]string{"reader": {"public_read"}}
	return cfg
}

// ticketServer serves a single-chain server with a stream endpoint.
func ticketServer(t *testing.T, cfg *Config, logger *zap.Logger, opts *ServerOptions) (*httptest.Server, *notifications.Streams) {
	t.Helper()
	streams := notifications.NewStreams(4)
	if opts == nil {
		opts = &ServerOptions{}
	}
	opts.NotificationStreams = streams
	s, err := NewServerWithOptions(cfg, logger, &mockStorage{}, opts)
	require.NoError(t, err)
	web := httptest.NewServer(s.Router())
	t.Cleanup(func() {
		require.NoError(t, s.Stop(context.Background()))
		web.Close()
	})
	return web, streams
}

// postTicket asks for a ticket and returns the response with its body.
func postTicket(t *testing.T, web *httptest.Server, path string, header http.Header) (*http.Response, map[string]any) {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, web.URL+path, nil)
	require.NoError(t, err)
	for k, v := range header {
		req.Header[http.CanonicalHeaderKey(k)] = v
	}
	resp, err := web.Client().Do(req)
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()
	body := map[string]any{}
	_ = json.NewDecoder(resp.Body).Decode(&body)
	return resp, body
}

func issueTicket(t *testing.T, web *httptest.Server, key string) string {
	t.Helper()
	resp, body := postTicket(t, web, ticketIssuePath, http.Header{"X-API-Key": {key}})
	require.Equal(t, http.StatusCreated, resp.StatusCode, "%v", body)
	ticket, _ := body["ticket"].(string)
	require.NotEmpty(t, ticket)
	return ticket
}

// dial opens pathAndQuery as a WebSocket and returns the status of the
// handshake (101 when it succeeded; the connection is then closed).
func dial(t *testing.T, web *httptest.Server, pathAndQuery string, header http.Header) int {
	t.Helper()
	url := "ws" + strings.TrimPrefix(web.URL, "http") + pathAndQuery
	conn, resp, err := gws.DefaultDialer.Dial(url, header)
	require.NotNil(t, resp, "%v", err)
	if err == nil {
		_ = conn.Close()
	}
	return resp.StatusCode
}

func TestStreamTicketOpensTheStreamOnce(t *testing.T) {
	for name, requireKeys := range map[string]bool{"open API": false, "keys required": true} {
		t.Run(name, func(t *testing.T) {
			web, _ := ticketServer(t, ticketConfig(requireKeys), zap.NewNop(), nil)
			resp, body := postTicket(t, web, ticketIssuePath, http.Header{"Authorization": {"Bearer " + aliceKey}})
			require.Equal(t, http.StatusCreated, resp.StatusCode, "%v", body)
			assert.Equal(t, "no-store", resp.Header.Get("Cache-Control"))
			assert.EqualValues(t, 30, body["expiresInSeconds"])
			assert.NotEmpty(t, body["expiresAt"])

			path := SubscriptionStreamPath + "?ticket=" + body["ticket"].(string)
			assert.Equal(t, http.StatusSwitchingProtocols, dial(t, web, path, nil), "first use")
			assert.Equal(t, http.StatusUnauthorized, dial(t, web, path, nil), "second use")
			assert.Equal(t, http.StatusUnauthorized, dial(t, web, SubscriptionStreamPath+"?ticket=unknown", nil))
			assert.Equal(t, http.StatusUnauthorized, dial(t, web, SubscriptionStreamPath+"?ticket=", nil))
		})
	}
}

func keyHeader(key string) http.Header { return http.Header{"X-API-Key": {key}} }

// TestStreamTicketIssueRefusals: the key comes from a header only and needs
// notify_write.
func TestStreamTicketIssueRefusals(t *testing.T) {
	for name, requireKeys := range map[string]bool{"open API": false, "keys required": true} {
		t.Run(name, func(t *testing.T) {
			web, _ := ticketServer(t, ticketConfig(requireKeys), zap.NewNop(), nil)
			for _, tc := range []struct {
				name, path string
				header     http.Header
				status     int
			}{
				{"no key", ticketIssuePath, nil, http.StatusUnauthorized},
				{"unknown key", ticketIssuePath, keyHeader("nope"), http.StatusUnauthorized},
				{"query key", ticketIssuePath + "?api_key=" + aliceKey, nil, http.StatusUnauthorized},
				{"query key behind a bearer word", ticketIssuePath + "?api_key=" + aliceKey,
					http.Header{"Authorization": {"Basic abc"}}, http.StatusUnauthorized},
				{"key without the scope", ticketIssuePath, keyHeader(readerKey), http.StatusForbidden},
			} {
				resp, body := postTicket(t, web, tc.path, tc.header)
				assert.Equal(t, tc.status, resp.StatusCode, tc.name)
				assert.Nil(t, body["ticket"], tc.name)
			}
			_, body := postTicket(t, web, ticketIssuePath, keyHeader(readerKey))
			assert.Equal(t, "FORBIDDEN", body["code"])
			assert.NotEmpty(t, body["error"])
		})
	}
}

// TestStreamTicketAndKeyTogether: a request with both is refused and the
// ticket stays usable.
func TestStreamTicketAndKeyTogether(t *testing.T) {
	web, _ := ticketServer(t, ticketConfig(true), zap.NewNop(), nil)
	ticket := issueTicket(t, web, aliceKey)
	path := SubscriptionStreamPath + "?ticket=" + ticket
	assert.Equal(t, http.StatusBadRequest, dial(t, web, path, keyHeader(aliceKey)))
	assert.Equal(t, http.StatusUnauthorized, dial(t, web, path+"&api_key="+aliceKey, nil))
	assert.Equal(t, http.StatusUnauthorized, dial(t, web, path+"&ticket="+ticket, nil), "two tickets")
	assert.Equal(t, http.StatusSwitchingProtocols, dial(t, web, path, nil))
}

// TestStreamTicketAuthenticatesNothingElse: only a WebSocket upgrade of
// exactly the stream path redeems a ticket.
func TestStreamTicketAuthenticatesNothingElse(t *testing.T) {
	web, _ := ticketServer(t, ticketConfig(true), zap.NewNop(), nil)
	ticket := issueTicket(t, web, aliceKey)
	query := "?ticket=" + ticket
	for _, path := range []string{
		SubscriptionStreamPath + "/",
		"/" + SubscriptionStreamPath,
		"/v1//subscriptions/stream",
		"/v1/subscriptions%2Fstream",
		"/v1/subscriptions/%73tream",
		"/v1/./subscriptions/stream",
		"/x" + SubscriptionStreamPath,
		"/chains/a" + SubscriptionStreamPath, // not a multichain server
		"/graphql/ws",
		"/ws",
		"/graphql",
		"/subscribers",
		TicketPath,
	} {
		assert.Equal(t, http.StatusUnauthorized, dial(t, web, path+query, nil), path)
	}
	// Not an upgrade, or not a GET.
	for _, method := range []string{http.MethodGet, http.MethodPost} {
		req, err := http.NewRequest(method, web.URL+SubscriptionStreamPath+query, nil)
		require.NoError(t, err)
		resp, err := web.Client().Do(req)
		require.NoError(t, err)
		_ = resp.Body.Close()
		assert.Equal(t, http.StatusUnauthorized, resp.StatusCode, method)
	}
	// Upgrade headers on another method.
	req, err := http.NewRequest(http.MethodPost, web.URL+SubscriptionStreamPath+query, nil)
	require.NoError(t, err)
	req.Header.Set("Connection", "Upgrade")
	req.Header.Set("Upgrade", "websocket")
	resp, err := web.Client().Do(req)
	require.NoError(t, err)
	_ = resp.Body.Close()
	assert.Equal(t, http.StatusUnauthorized, resp.StatusCode, "POST with upgrade headers")

	assert.Equal(t, http.StatusSwitchingProtocols, dial(t, web, SubscriptionStreamPath+query, nil), "none consumed it")
}

// TestStreamTicketExpires: a ticket is refused from the moment it expires.
func TestStreamTicketExpires(t *testing.T) {
	var offset atomic.Int64
	base := time.Now()
	web, _ := ticketServer(t, ticketConfig(true), zap.NewNop(), &ServerOptions{
		ticketClock: func() time.Time { return base.Add(time.Duration(offset.Load())) },
	})
	early, late := issueTicket(t, web, aliceKey), issueTicket(t, web, aliceKey)
	offset.Store(int64(apimiddleware.TicketTTL - time.Nanosecond))
	assert.Equal(t, http.StatusSwitchingProtocols, dial(t, web, SubscriptionStreamPath+"?ticket="+early, nil))
	offset.Store(int64(apimiddleware.TicketTTL))
	assert.Equal(t, http.StatusUnauthorized, dial(t, web, SubscriptionStreamPath+"?ticket="+late, nil))
}

// TestStreamTicketKeepsStreamLimits: a connection opened with a ticket
// counts for the key, and the per-key ticket limit answers 429.
func TestStreamTicketKeepsStreamLimits(t *testing.T) {
	web, streams := ticketServer(t, ticketConfig(true), zap.NewNop(), nil)
	url := "ws" + strings.TrimPrefix(web.URL, "http") + SubscriptionStreamPath + "?ticket="
	var conns []*gws.Conn
	for range 4 { // the per-key connection limit of ticketServer
		conn, _, err := gws.DefaultDialer.Dial(url+issueTicket(t, web, aliceKey), nil)
		require.NoError(t, err)
		conns = append(conns, conn)
	}
	assert.Equal(t, 4, streams.Connected("alice"))
	assert.Equal(t, http.StatusTooManyRequests, dial(t, web, SubscriptionStreamPath+"?ticket="+issueTicket(t, web, aliceKey), nil))
	for _, conn := range conns {
		_ = conn.Close()
	}

	for range apimiddleware.MaxTicketsPerKey {
		issueTicket(t, web, aliceKey)
	}
	resp, body := postTicket(t, web, ticketIssuePath, keyHeader(aliceKey))
	assert.Equal(t, http.StatusTooManyRequests, resp.StatusCode)
	assert.Equal(t, "TOO_MANY_TICKETS", body["code"])
}

// TestStreamTicketAcrossChains: a ticket issued at the root opens any
// chain's stream, once.
func TestStreamTicketAcrossChains(t *testing.T) {
	chains := asmNotifyingChains{
		asmChains: newAsmChains(map[string]port.QueryStore{"a": &asmStore{}, "b": &asmStore{}}),
		streams:   map[string]*notifications.Streams{"a": notifications.NewStreams(1), "b": notifications.NewStreams(1)},
		services:  map[string]notifications.Service{"a": asmNotifier{name: "a"}, "b": asmNotifier{name: "b"}},
	}
	s, err := NewServerWithOptions(ticketConfig(true), zap.NewNop(), nil, &ServerOptions{Chains: chains})
	require.NoError(t, err)
	web := httptest.NewServer(s.Router())
	t.Cleanup(func() {
		require.NoError(t, s.Stop(context.Background()))
		web.Close()
	})

	for _, chain := range []string{"a", "b"} {
		path := "/chains/" + chain + SubscriptionStreamPath + "?ticket=" + issueTicket(t, web, aliceKey)
		assert.Equal(t, http.StatusSwitchingProtocols, dial(t, web, path, nil), chain)
		assert.Equal(t, http.StatusUnauthorized, dial(t, web, path, nil), chain)
	}
	query := "?ticket=" + issueTicket(t, web, aliceKey)
	for _, path := range []string{
		SubscriptionStreamPath, // no root stream
		"/chains/" + SubscriptionStreamPath,
		"/chains/a/b" + SubscriptionStreamPath,
		"/chains/a" + SubscriptionStreamPath + "/",
		"/chains/a/graphql/ws",
		"/chains",
	} {
		assert.Equal(t, http.StatusUnauthorized, dial(t, web, path+query, nil), path)
	}
}

// TestStreamTicketNotServedWithoutStreams: no stream endpoint, no tickets.
func TestStreamTicketNotServedWithoutStreams(t *testing.T) {
	healthOnly := ticketConfig(false)
	healthOnly.HealthOnly = true
	for name, tc := range map[string]struct {
		cfg   *Config
		store port.QueryStore
		opts  *ServerOptions
	}{
		"no notifications": {ticketConfig(false), &mockStorage{}, nil},
		"health only":      {healthOnly, &mockStorage{}, &ServerOptions{NotificationStreams: notifications.NewStreams(1)}},
		"chains without notifications": {ticketConfig(false), nil,
			&ServerOptions{Chains: newAsmChains(map[string]port.QueryStore{"a": &asmStore{}})}},
	} {
		s, err := NewServerWithOptions(tc.cfg, zap.NewNop(), tc.store, tc.opts)
		require.NoError(t, err)
		web := httptest.NewServer(s.Router())
		resp, body := postTicket(t, web, ticketIssuePath, keyHeader(aliceKey))
		assert.NotEqual(t, http.StatusCreated, resp.StatusCode, name)
		assert.Nil(t, body["ticket"], name)
		require.NoError(t, s.Stop(context.Background()))
		web.Close()
	}
}

// TestStreamTicketPreflight: a browser on an allowed origin may send the key
// header to the issue endpoint, also when keys are required.
func TestStreamTicketPreflight(t *testing.T) {
	cfg := ticketConfig(true)
	cfg.EnableCORS = true
	cfg.AllowedOrigins = []string{"https://app.example"}
	web, _ := ticketServer(t, cfg, zap.NewNop(), nil)
	req, err := http.NewRequest(http.MethodOptions, web.URL+TicketPath, nil)
	require.NoError(t, err)
	req.Header.Set("Origin", "https://app.example")
	req.Header.Set("Access-Control-Request-Method", http.MethodPost)
	req.Header.Set("Access-Control-Request-Headers", "x-api-key")
	resp, err := web.Client().Do(req)
	require.NoError(t, err)
	_ = resp.Body.Close()
	assert.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Equal(t, "https://app.example", resp.Header.Get("Access-Control-Allow-Origin"))
	assert.Contains(t, resp.Header.Get("Access-Control-Allow-Methods"), http.MethodPost)
	assert.Contains(t, resp.Header.Get("Access-Control-Allow-Headers"), "X-API-Key")
}

// TestStreamTicketAndKeysAreNotLogged: no log entry at any level holds a
// ticket or a key.
func TestStreamTicketAndKeysAreNotLogged(t *testing.T) {
	core, logs := observer.New(zapcore.DebugLevel)
	web, _ := ticketServer(t, ticketConfig(true), zap.New(core), nil)
	ticket := issueTicket(t, web, aliceKey)
	path := SubscriptionStreamPath + "?ticket=" + ticket
	dial(t, web, path, keyHeader(aliceKey))
	dial(t, web, path, nil)
	dial(t, web, path, nil)
	dial(t, web, "/graphql/ws?ticket="+ticket, nil)
	dial(t, web, SubscriptionStreamPath+"?api_key="+aliceKey, nil)
	postTicket(t, web, ticketIssuePath, keyHeader(readerKey))
	postTicket(t, web, ticketIssuePath+"?api_key=unknown-key-value", nil)

	require.NotZero(t, logs.FilterMessageSnippet("http request").Len(), "requests are logged")
	for _, e := range logs.All() {
		line := fmt.Sprintf("%s %v", e.Message, e.ContextMap())
		for _, hidden := range []string{ticket, aliceKey, readerKey, "unknown-key-value"} {
			assert.NotContains(t, line, hidden)
		}
	}
}

// TestStreamTicketPathIsTheRoutersPath: a path the router reads differently
// from its escaped form is not a stream endpoint.
func TestStreamTicketPathIsTheRoutersPath(t *testing.T) {
	s := &Server{config: ticketConfig(true), chains: asmNotifyingChains{}}
	for path, want := range map[string]bool{
		"/chains/a" + SubscriptionStreamPath:             true,
		`/chains/"` + "/v1/subscriptions%2Fstream":       false,
		"/chains/a/v1/subscriptions/%73tream":            false,
		"/chains/a%2Fb" + SubscriptionStreamPath + "%2F": false,
	} {
		r := httptest.NewRequest(http.MethodGet, "/", nil)
		target, err := url.ParseRequestURI(path)
		require.NoError(t, err, path)
		r.URL = target
		r.Header.Set("Connection", "Upgrade")
		r.Header.Set("Upgrade", "websocket")
		assert.Equal(t, want, s.isStreamUpgrade(r), path)
	}
}
