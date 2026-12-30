package api

import (
	"context"
	"encoding/base64"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"

	apimiddleware "github.com/0xmhha/indexer-go/internal/api/middleware"
	"github.com/0xmhha/indexer-go/internal/notifications"
	"github.com/0xmhha/indexer-go/pkg/core/port"
)

// chainStreamServer serves two chains with their own streams and no root
// stream.
func chainStreamServer(t *testing.T, cfg *Config, logger *zap.Logger) *httptest.Server {
	t.Helper()
	chains := asmNotifyingChains{
		asmChains: newAsmChains(map[string]port.QueryStore{"a": &asmStore{}, "b": &asmStore{}}),
		streams:   map[string]*notifications.Streams{"a": notifications.NewStreams(4), "b": notifications.NewStreams(4)},
		services:  map[string]notifications.Service{"a": asmNotifier{name: "a"}, "b": asmNotifier{name: "b"}},
	}
	s, err := NewServerWithOptions(cfg, logger, nil, &ServerOptions{Chains: chains})
	require.NoError(t, err)
	web := httptest.NewServer(s.Router())
	t.Cleanup(func() {
		require.NoError(t, s.Stop(context.Background()))
		web.Close()
	})
	return web
}

// answer sends a WebSocket handshake, or a plain request, and returns the
// status and body.
func answer(t *testing.T, web *httptest.Server, method, path string, header http.Header, upgrade bool) (int, string) {
	t.Helper()
	req, err := http.NewRequest(method, web.URL+path, nil)
	require.NoError(t, err)
	for name, values := range header {
		req.Header[http.CanonicalHeaderKey(name)] = values
	}
	if upgrade {
		req.Header.Set("Connection", "Upgrade")
		req.Header.Set("Upgrade", "websocket")
		req.Header.Set("Sec-WebSocket-Version", "13")
		req.Header.Set("Sec-WebSocket-Key", base64.StdEncoding.EncodeToString(make([]byte, 16)))
	}
	resp, err := web.Client().Do(req)
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode == http.StatusSwitchingProtocols {
		return resp.StatusCode, ""
	}
	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	return resp.StatusCode, string(body)
}

// TestStreamRefusesKeyInTheURL: a stream path refuses a key in the URL with
// one answer, whatever the key and whatever else the request carries. The
// header key and the ticket still open it.
func TestStreamRefusesKeyInTheURL(t *testing.T) {
	for name, requireKeys := range map[string]bool{"open API": false, "keys required": true} {
		single := func(t *testing.T, logger *zap.Logger) *httptest.Server {
			web, _ := ticketServer(t, ticketConfig(requireKeys), logger, nil)
			return web
		}
		chains := func(t *testing.T, logger *zap.Logger) *httptest.Server {
			return chainStreamServer(t, ticketConfig(requireKeys), logger)
		}
		for _, tc := range []struct {
			name, path string
			serve      func(*testing.T, *zap.Logger) *httptest.Server
		}{
			{"single chain", SubscriptionStreamPath, single},
			{"multichain", "/chains/a" + SubscriptionStreamPath, chains},
		} {
			t.Run(name+"/"+tc.name, func(t *testing.T) {
				core, logs := observer.New(zapcore.DebugLevel)
				web := tc.serve(t, zap.New(core))
				ticket := issueTicket(t, web, aliceKey)

				var bodies []string
				for _, r := range []struct {
					name, query string
					header      http.Header
					method      string
					upgrade     bool
				}{
					{"valid key", "?api_key=" + aliceKey, nil, http.MethodGet, true},
					{"unknown key", "?api_key=wrong-query-key", nil, http.MethodGet, true},
					{"empty key", "?api_key=", nil, http.MethodGet, true},
					{"escaped name", "?api%5Fkey=" + aliceKey, nil, http.MethodGet, true},
					{"after a semicolon", "?a=1;api_key=" + aliceKey, nil, http.MethodGet, true},
					{"beside a header key", "?api_key=" + aliceKey, keyHeader(aliceKey), http.MethodGet, true},
					{"beside a bearer key", "?api_key=" + aliceKey,
						http.Header{"Authorization": {"Bearer " + aliceKey}}, http.MethodGet, true},
					{"beside a ticket", "?ticket=" + ticket + "&api_key=" + aliceKey, nil, http.MethodGet, true},
					{"not an upgrade", "?api_key=" + aliceKey, nil, http.MethodGet, false},
					{"post", "?api_key=" + aliceKey, nil, http.MethodPost, false},
				} {
					status, body := answer(t, web, r.method, tc.path+r.query, r.header, r.upgrade)
					assert.Equal(t, http.StatusUnauthorized, status, r.name)
					bodies = append(bodies, body)
				}
				for _, body := range bodies {
					assert.Equal(t, bodies[0], body, "every refusal reads the same")
				}
				for _, named := range []string{"UNAUTHENTICATED", "POST " + TicketPath, apimiddleware.APIKeyHeader, "Authorization"} {
					assert.Contains(t, bodies[0], named)
				}
				assert.NotContains(t, bodies[0], aliceKey)

				assert.Equal(t, http.StatusSwitchingProtocols, dial(t, web, tc.path+"?ticket="+ticket, nil),
					"the refusal left the ticket usable")
				assert.Equal(t, http.StatusSwitchingProtocols, dial(t, web, tc.path, keyHeader(aliceKey)))
				assert.Equal(t, http.StatusSwitchingProtocols,
					dial(t, web, tc.path, http.Header{"Authorization": {"Bearer " + aliceKey}}))

				for _, e := range logs.All() {
					line := fmt.Sprintf("%s %v", e.Message, e.ContextMap())
					for _, hidden := range []string{aliceKey, "wrong-query-key", "api_key="} {
						assert.NotContains(t, line, hidden)
					}
				}
			})
		}
	}
}

// TestKeyInTheURLIsAcceptedOnOtherPaths: the refusal is of the stream paths
// only.
func TestKeyInTheURLIsAcceptedOnOtherPaths(t *testing.T) {
	web, _ := ticketServer(t, ticketConfig(true), zap.NewNop(), nil)
	// The server has no event bus, so what is past the key middleware
	// answers something else than 401.
	for _, path := range []string{"/graphql/ws", "/subscribers", "/graphql"} {
		assert.NotEqual(t, http.StatusUnauthorized, dial(t, web, path+"?api_key="+aliceKey, nil), path)
		assert.Equal(t, http.StatusUnauthorized, dial(t, web, path+"?api_key=wrong-query-key", nil), path)
	}
}

// queryKeyChild marks the process of TestStreamQueryKeyIsInNoOutput that
// serves the requests.
const queryKeyChild = "INDEXER_TEST_QUERY_KEY_CHILD"

// TestStreamQueryKeyIsInNoOutput: nothing the server writes for a stream
// request holds the key of its query. A child process serves the requests,
// so that the output includes what bypasses the logger (chi's recoverer and
// the standard library's log).
func TestStreamQueryKeyIsInNoOutput(t *testing.T) {
	if os.Getenv(queryKeyChild) != "" {
		serveQueryKeyRequests(t)
		return
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestStreamQueryKeyIsInNoOutput$", "-test.v")
	cmd.Env = append(os.Environ(), queryKeyChild+"=1")
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, "%s", out)
	output := string(out)
	assert.Contains(t, output, "http request", "the requests were logged")
	for _, hidden := range []string{aliceKey, readerKey, "wrong-query-key", "api_key="} {
		assert.NotContains(t, output, hidden)
	}
}

// serveQueryKeyRequests sends stream requests with a query key to servers
// logging everything to standard output.
func serveQueryKeyRequests(t *testing.T) {
	logger := zap.New(zapcore.NewCore(
		zapcore.NewJSONEncoder(zap.NewProductionEncoderConfig()), zapcore.Lock(os.Stdout), zapcore.DebugLevel))
	for _, requireKeys := range []bool{false, true} {
		cfg := ticketConfig(requireKeys)
		cfg.AllowedOrigins = []string{"https://app.example"}
		web, _ := ticketServer(t, cfg, logger, nil)
		for _, key := range []string{aliceKey, readerKey, "wrong-query-key"} {
			path := SubscriptionStreamPath + "?api_key=" + key
			for _, header := range []http.Header{nil, {"Origin": {"https://other.example"}}, keyHeader(aliceKey)} {
				answer(t, web, http.MethodGet, path, header, true)
			}
			answer(t, web, http.MethodGet, path, nil, false)
		}
	}
}
