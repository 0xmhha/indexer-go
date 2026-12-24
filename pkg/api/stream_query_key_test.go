package api

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"testing"

	gws "github.com/gorilla/websocket"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"

	"github.com/0xmhha/indexer-go/internal/notifications"
	"github.com/0xmhha/indexer-go/pkg/core/port"
)

// queryKeyWarnings returns the deprecation warnings of logs.
func queryKeyWarnings(logs *observer.ObservedLogs) []observer.LoggedEntry {
	return logs.FilterMessageSnippet("API key in the query").All()
}

// TestStreamQueryKeyIsAcceptedAndWarnedOncePerLabel: a query key still opens
// the stream, and each label is told about the ticket endpoint once.
func TestStreamQueryKeyIsAcceptedAndWarnedOncePerLabel(t *testing.T) {
	for name, requireKeys := range map[string]bool{"open API": false, "keys required": true} {
		t.Run(name, func(t *testing.T) {
			core, logs := observer.New(zapcore.DebugLevel)
			web, _ := ticketServer(t, ticketConfig(requireKeys), zap.New(core), nil)

			// Neither a header key, a ticket, nor a query key elsewhere warns.
			assert.Equal(t, http.StatusSwitchingProtocols, dial(t, web, SubscriptionStreamPath, keyHeader(aliceKey)))
			assert.Equal(t, http.StatusSwitchingProtocols,
				dial(t, web, SubscriptionStreamPath+"?ticket="+issueTicket(t, web, aliceKey), nil))
			assert.Equal(t, http.StatusSwitchingProtocols,
				dial(t, web, SubscriptionStreamPath+"?api_key=wrong", keyHeader(aliceKey)), "the header key is used")
			resp, err := web.Client().Get(web.URL + "/health?api_key=" + aliceKey)
			require.NoError(t, err)
			_ = resp.Body.Close()
			dial(t, web, "/graphql/ws?api_key="+aliceKey, nil)
			dial(t, web, SubscriptionStreamPath+"?api_key=wrong", nil)
			require.Empty(t, queryKeyWarnings(logs))

			for range 2 {
				assert.Equal(t, http.StatusSwitchingProtocols, dial(t, web, SubscriptionStreamPath+"?api_key="+aliceKey, nil))
				assert.Equal(t, http.StatusForbidden, dial(t, web, SubscriptionStreamPath+"?api_key="+readerKey, nil))
			}

			warnings := queryKeyWarnings(logs)
			require.Len(t, warnings, 2)
			for i, label := range []string{"alice", "reader"} {
				assert.Equal(t, zapcore.WarnLevel, warnings[i].Level)
				assert.Equal(t, label, warnings[i].ContextMap()["key_label"])
				assert.Equal(t, TicketPath, warnings[i].ContextMap()["replacement"])
				line := fmt.Sprintf("%s %v", warnings[i].Message, warnings[i].ContextMap())
				assert.NotContains(t, line, aliceKey)
				assert.NotContains(t, line, readerKey)
				assert.NotContains(t, line, "api_key=")
			}
		})
	}
}

// TestStreamQueryKeyWarningIsOfTheServer: the chains of one server share the
// warning of a label, and another server warns for itself.
func TestStreamQueryKeyWarningIsOfTheServer(t *testing.T) {
	core, logs := observer.New(zapcore.DebugLevel)
	for server := range 2 {
		chains := asmNotifyingChains{
			asmChains: newAsmChains(map[string]port.QueryStore{"a": &asmStore{}, "b": &asmStore{}}),
			streams:   map[string]*notifications.Streams{"a": notifications.NewStreams(1), "b": notifications.NewStreams(1)},
			services:  map[string]notifications.Service{"a": asmNotifier{name: "a"}, "b": asmNotifier{name: "b"}},
		}
		s, err := NewServerWithOptions(ticketConfig(true), zap.New(core), nil, &ServerOptions{Chains: chains})
		require.NoError(t, err)
		web := httptest.NewServer(s.Router())
		for _, chain := range []string{"a", "b"} {
			path := "/chains/" + chain + SubscriptionStreamPath + "?api_key=" + aliceKey
			assert.Equal(t, http.StatusSwitchingProtocols, dial(t, web, path, nil), chain)
		}
		assert.Len(t, queryKeyWarnings(logs), server+1)
		require.NoError(t, s.Stop(context.Background()))
		web.Close()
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
	for _, expected := range []string{"http request", "invalid API key", "panic: stream-handler-panic", "API key in the query"} {
		assert.Contains(t, output, expected, "the requests were logged")
	}
	for _, hidden := range []string{aliceKey, readerKey, "wrong-query-key", "api_key="} {
		assert.NotContains(t, output, hidden)
	}
}

// serveQueryKeyRequests sends stream requests with a query key to servers
// logging everything to standard output: accepted, refused, failing to
// upgrade and panicking.
func serveQueryKeyRequests(t *testing.T) {
	logger := zap.New(zapcore.NewCore(
		zapcore.NewJSONEncoder(zap.NewProductionEncoderConfig()), zapcore.Lock(os.Stdout), zapcore.DebugLevel))
	for _, requireKeys := range []bool{false, true} {
		cfg := ticketConfig(requireKeys)
		cfg.AllowedOrigins = []string{"https://app.example"}
		s, err := NewServerWithOptions(cfg, logger, &mockStorage{},
			&ServerOptions{NotificationStreams: notifications.NewStreams(1)})
		require.NoError(t, err)
		web := httptest.NewServer(s.Router())

		send := func(panicking bool) {
			for _, key := range []string{aliceKey, readerKey, "wrong-query-key"} {
				path := SubscriptionStreamPath + "?api_key=" + key
				wsURL := "ws" + strings.TrimPrefix(web.URL, "http") + path
				for _, header := range []http.Header{nil, {"Origin": {"https://other.example"}}} {
					conn, resp, err := gws.DefaultDialer.Dial(wsURL, header)
					if err == nil {
						_ = conn.Close()
					}
					if resp != nil {
						_ = resp.Body.Close()
					}
				}
				// Not an upgrade: the upgrader refuses it.
				resp, err := web.Client().Get(web.URL + path)
				require.NoError(t, err)
				_ = resp.Body.Close()
				if panicking && key == aliceKey {
					require.Equal(t, http.StatusInternalServerError, resp.StatusCode)
				}
			}
		}
		send(false)
		s.Router().Get(SubscriptionStreamPath, func(http.ResponseWriter, *http.Request) {
			panic("stream-handler-panic")
		})
		send(true)

		require.NoError(t, s.Stop(context.Background()))
		web.Close()
	}
}
