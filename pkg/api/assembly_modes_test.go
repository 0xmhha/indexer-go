package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ethereum/go-ethereum/ethclient"
	"github.com/ethereum/go-ethereum/rpc"
	gws "github.com/gorilla/websocket"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/internal/notifications"
	"github.com/0xmhha/indexer-go/internal/rpcproxy"
	"github.com/0xmhha/indexer-go/internal/verifier"
	"github.com/0xmhha/indexer-go/pkg/core/port"
	"github.com/0xmhha/indexer-go/pkg/events"
)

const (
	asmAddress = "0x00000000000000000000000000000000000000aa"
	asmWait    = 10 * time.Second
)

// asmNode is a loopback node whose addresses all have code; calls counts the
// requests it received.
func asmNode(t *testing.T) (*rpcproxy.Proxy, func() int) {
	t.Helper()
	var mu sync.Mutex
	calls := 0
	node := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
		}
		body, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(body, &req)
		mu.Lock()
		calls++
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": "0x01"})
	}))
	t.Cleanup(node.Close)
	client, err := rpc.Dial(node.URL)
	require.NoError(t, err)
	t.Cleanup(client.Close)
	proxy := rpcproxy.NewProxy(ethclient.NewClient(client), client, nil, rpcproxy.DefaultConfig(), zap.NewNop())
	require.NoError(t, proxy.Start())
	t.Cleanup(func() { require.NoError(t, proxy.Stop()) })
	return proxy, func() int {
		mu.Lock()
		defer mu.Unlock()
		return calls
	}
}

// TestAssemblyRPCProxy: the single-chain GraphQL handler has the node proxy
// and REST, over the same resolvers, does not; chain handlers never have it.
func TestAssemblyRPCProxy(t *testing.T) {
	proxy, calls := asmNode(t)
	chains := newAsmChains(map[string]port.QueryStore{"a": &asmStore{}})
	single := asmServer(t, asmConfig(), &asmStore{}, &ServerOptions{RPCProxy: proxy})
	multi := asmServer(t, asmConfig(), nil, &ServerOptions{Chains: chains, RPCProxy: proxy})
	const overview = `{ addressOverview(address: "` + asmAddress + `") { isContract nonce } }`
	const metrics = `{ rpcProxyMetrics { totalRequests } }`

	for _, path := range []string{"/v1/addresses/" + asmAddress + "/overview", "/chains/a/v1/addresses/" + asmAddress + "/overview"} {
		s := single
		if strings.HasPrefix(path, "/chains") {
			s = multi
		}
		w := asmDo(s, http.MethodGet, path, "")
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		assert.Contains(t, w.Body.String(), `"isContract":false`, path)
		assert.NotContains(t, w.Body.String(), `"errors"`, path)
	}
	assert.Zero(t, calls(), "REST must not call the node")

	assert.Contains(t, asmGraphQL(multi, "/chains/a/graphql", overview), `"isContract":false`)
	assert.Contains(t, asmGraphQL(multi, "/chains/a/graphql", metrics), "Cannot query field")
	assert.Zero(t, calls(), "a chain's GraphQL has no node proxy")

	assert.Contains(t, asmGraphQL(single, "/graphql", overview), `"isContract":true`)
	assert.NotZero(t, calls())
	assert.NotContains(t, asmGraphQL(single, "/graphql", metrics), `"errors"`)
}

// TestAssemblySettersAfterConstruction: the handlers are built by the
// constructor, so SetRPCProxy and SetNotificationService change no served
// GraphQL schema or JSON-RPC server.
func TestAssemblySettersAfterConstruction(t *testing.T) {
	proxy, _ := asmNode(t)
	cfg := asmConfig(func(c *Config) { c.APIKeys = map[string]string{asmKey: "owner"} })
	s := asmServer(t, cfg, &asmStore{}, nil)
	s.SetRPCProxy(proxy)
	s.SetNotificationService(asmNotifier{name: "late"})
	assert.Contains(t, asmGraphQL(s, "/graphql", `{ rpcProxyMetrics { totalRequests } }`), "Cannot query field")
	assert.Contains(t, asmGraphQL(s, "/graphql", `{ notificationSettings { id } }`, "X-API-Key", asmKey), "Cannot query field")
	assert.NotContains(t, asmRPC(s, "/rpc", "notification_getSettings", "X-API-Key", asmKey), "late")
}

// TestAssemblyNotificationService: the service reaches GraphQL and JSON-RPC
// in both modes; a chain gets only its own, never the root option's.
func TestAssemblyNotificationService(t *testing.T) {
	cfg := asmConfig(func(c *Config) { c.APIKeys = map[string]string{asmKey: "owner"} })
	base := newAsmChains(map[string]port.QueryStore{"a": &asmStore{}, "b": &asmStore{}})
	single := asmServer(t, cfg, &asmStore{}, &ServerOptions{NotificationService: asmNotifier{name: "root"}})
	multi := asmServer(t, cfg, nil, &ServerOptions{
		Chains:              asmNotifyingChains{asmChains: base, services: map[string]notifications.Service{"a": asmNotifier{name: "chain-a"}}},
		NotificationService: asmNotifier{name: "root"},
	})
	plain := asmServer(t, cfg, nil, &ServerOptions{Chains: base, NotificationService: asmNotifier{name: "root"}})
	const query = `{ notificationSettings { id } }`
	settings := func(s *Server, prefix string) (string, string) {
		return asmGraphQL(s, prefix+"/graphql", query, "X-API-Key", asmKey),
			asmRPC(s, prefix+"/rpc", "notification_getSettings", "X-API-Key", asmKey)
	}

	gql, rpcBody := settings(single, "")
	assert.Contains(t, gql, `"id":"root"`)
	assert.Contains(t, rpcBody, `"root"`)
	gql, rpcBody = settings(multi, "/chains/a")
	assert.Contains(t, gql, `"id":"chain-a"`)
	assert.Contains(t, rpcBody, `"chain-a"`)
	for _, c := range []struct {
		s      *Server
		prefix string
	}{{multi, "/chains/b"}, {plain, "/chains/a"}} {
		gql, rpcBody = settings(c.s, c.prefix)
		assert.Contains(t, gql, "Cannot query field", c.prefix)
		assert.Contains(t, rpcBody, `"error"`, c.prefix)
		assert.NotContains(t, rpcBody, "root", c.prefix)
	}
}

// TestAssemblyGraphQLLimits: depth and complexity limits refuse GraphQL
// requests in both modes and never REST, which runs its documents over a
// GraphQL handler without them.
func TestAssemblyGraphQLLimits(t *testing.T) {
	cfg := asmConfig(func(c *Config) { c.GraphQLMaxDepth, c.GraphQLMaxComplexity = 1, 1 })
	single := asmServer(t, cfg, &asmStore{}, nil)
	multi := asmServer(t, cfg, nil, &ServerOptions{Chains: newAsmChains(map[string]port.QueryStore{"a": &asmStore{}})})
	for s, prefix := range map[*Server]string{single: "", multi: "/chains/a"} {
		assert.Contains(t, asmGraphQL(s, prefix+"/graphql", `{ blocks { nodes { number } } }`), "QUERY_TOO_", prefix)
		w := asmDo(s, http.MethodGet, prefix+"/v1/blocks", "")
		assert.Equal(t, http.StatusOK, w.Code, "%s: %s", prefix, w.Body.String())
		assert.NotContains(t, w.Body.String(), "QUERY_TOO_", prefix)
	}
}

// TestAssemblyDeclaredOnly: the GraphQL schema holds the extensions alone.
func TestAssemblyDeclaredOnly(t *testing.T) {
	cfg := asmConfig(func(c *Config) { c.DeclaredOnly = true })
	single := asmServer(t, cfg, &asmDeclaredStore{}, nil)
	multi := asmServer(t, cfg, nil, &ServerOptions{Chains: newAsmChains(map[string]port.QueryStore{"a": &asmDeclaredStore{}})})
	for s, prefix := range map[*Server]string{single: "", multi: "/chains/a"} {
		assert.JSONEq(t, `{"data":{"assemblyDeclared":"declared"}}`, asmGraphQL(s, prefix+"/graphql", "{assemblyDeclared}"))
		assert.Contains(t, asmGraphQL(s, prefix+"/graphql", "{latestHeight}"), "Cannot query field", prefix)
		assert.Equal(t, http.StatusOK, asmDo(s, http.MethodGet, prefix+"/playground", "").Code, prefix)
	}
}

// TestAssemblyHandlerCannotBeBuilt: with declared data only and no extension
// the schema is empty and cannot be built. The single-chain server starts
// without GraphQL and playground routes but keeps /graphql/ws; a chain
// answers 500 saying the chain's API is unavailable, without the cause.
func TestAssemblyHandlerCannotBeBuilt(t *testing.T) {
	cfg := asmConfig(func(c *Config) { c.DeclaredOnly, c.ReserveQueryReader = true, true })
	singleStore, chainStore := &asmReserving{}, &asmReserving{}
	single := asmServer(t, cfg, singleStore, nil)
	assert.Equal(t, http.StatusNotFound, asmDo(single, http.MethodPost, "/graphql", `{}`).Code)
	assert.Equal(t, http.StatusNotFound, asmDo(single, http.MethodGet, "/playground", "").Code)
	assert.Equal(t, http.StatusServiceUnavailable, asmDo(single, http.MethodGet, "/graphql/ws", "").Code)

	multi := asmServer(t, cfg, nil, &ServerOptions{Chains: newAsmChains(map[string]port.QueryStore{"a": chainStore})})
	now := time.Now()
	multi.chainRoutes.now = func() time.Time { return now }
	for _, path := range []string{"/chains/a/graphql", "/chains/a/playground", "/chains/a/graphql/ws"} {
		w := asmDo(multi, http.MethodGet, path, "")
		assert.Equal(t, http.StatusInternalServerError, w.Code, path)
		assert.Equal(t, "application/json", w.Header().Get("Content-Type"), path)
		assert.JSONEq(t, `{"error":"chain API is unavailable"}`, w.Body.String(), path)
	}
	assert.EqualValues(t, 1, chainStore.reserved.Load(), "the failure is kept")
	assert.EqualValues(t, 1, chainStore.closed.Load(), "a failed build releases its reader")
	now = now.Add(chainBuildRetryAfter)
	assert.Equal(t, http.StatusInternalServerError, asmDo(multi, http.MethodGet, "/chains/a/playground", "").Code)
	assert.EqualValues(t, 2, chainStore.reserved.Load(), "and then the build is tried again")
}

// asmVerifier reports the verification it was asked for.
type asmVerifier struct {
	verifier.Verifier
	asked chan struct{}
}

func (v asmVerifier) Verify(context.Context, *verifier.VerificationRequest) (*verifier.VerificationResult, error) {
	v.asked <- struct{}{}
	return nil, errors.New("test verifier")
}

// TestAssemblyVerifier: the verifier option reaches the Etherscan API.
func TestAssemblyVerifier(t *testing.T) {
	v := asmVerifier{asked: make(chan struct{}, 1)}
	s := asmServer(t, asmConfig(), &asmStore{}, &ServerOptions{Verifier: v})
	form := url.Values{"module": {"contract"}, "action": {"verifysourcecode"}, "contractaddress": {asmAddress},
		"sourceCode": {"contract A {}"}, "compilerversion": {"v0.8.20"}}
	req := httptest.NewRequest(http.MethodPost, "/api", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w := httptest.NewRecorder()
	s.Router().ServeHTTP(w, req)
	require.Contains(t, w.Body.String(), `"status":"1"`)
	select {
	case <-v.asked:
	case <-time.After(asmWait):
		t.Fatal("the verifier was not asked")
	}
}

// asmOutbox is a store that keeps a change stream; read reports outbox reads.
type asmOutbox struct {
	asmStore
	port.Outbox
	read chan struct{}
}

func (*asmOutbox) LastOutboxSeq(context.Context) (uint64, error) { return 7, nil }
func (o *asmOutbox) ReadOutbox(context.Context, uint64, int) ([]port.OutboxEntry, error) {
	select {
	case o.read <- struct{}{}:
	default:
	}
	return nil, nil
}

func asmDial(t *testing.T, web *httptest.Server, path string, header http.Header) (*gws.Conn, int) {
	t.Helper()
	dialer := gws.Dialer{Subprotocols: []string{"graphql-transport-ws"}, HandshakeTimeout: asmWait}
	conn, resp, err := dialer.Dial("ws"+strings.TrimPrefix(web.URL, "http")+path, header)
	status := 0
	if resp != nil {
		status = resp.StatusCode
	}
	if err != nil {
		return nil, status
	}
	t.Cleanup(func() { _ = conn.Close() })
	return conn, status
}

// asmResume subscribes to newBlock from sequence 8 on an open connection.
func asmResume(t *testing.T, conn *gws.Conn) {
	t.Helper()
	require.NoError(t, conn.SetReadDeadline(time.Now().Add(asmWait)))
	require.NoError(t, conn.WriteJSON(map[string]any{"type": "connection_init"}))
	_, _, err := conn.ReadMessage()
	require.NoError(t, err)
	require.NoError(t, conn.WriteJSON(map[string]any{"id": "1", "type": "subscribe", "payload": map[string]any{
		"query": "subscription { newBlock { number } }", "variables": map[string]any{"fromSequence": "8"},
	}}))
}

// TestAssemblySubscriptions: the outbox reaches the streamSequence query and
// /graphql/ws only with StreamResume, and DirectSubscriptions replaces the
// engine, in both modes.
func TestAssemblySubscriptions(t *testing.T) {
	for _, multi := range []bool{false, true} {
		for _, tc := range []struct{ resume, direct bool }{{true, false}, {false, false}, {true, true}} {
			store := &asmOutbox{read: make(chan struct{}, 1)}
			bus := asmBus(t)
			cfg := asmConfig(func(c *Config) { c.StreamResume, c.DirectSubscriptions = tc.resume, tc.direct })
			var s *Server
			prefix := ""
			if multi {
				chains := newAsmChains(map[string]port.QueryStore{})
				chains.set("a", store, bus)
				s = asmServer(t, cfg, nil, &ServerOptions{Chains: chains})
				prefix = "/chains/a"
			} else {
				s = asmServer(t, cfg, store, nil)
				s.SetEventBus(bus)
			}
			name := []any{"multi %v resume %v direct %v", multi, tc.resume, tc.direct}

			want := `{"data":{"streamSequence":null}}`
			if tc.resume {
				want = `{"data":{"streamSequence":"7"}}`
			}
			assert.JSONEq(t, want, asmGraphQL(s, prefix+"/graphql", "{streamSequence}"), name...)

			web := httptest.NewServer(s.Router())
			t.Cleanup(web.Close)
			conn, _ := asmDial(t, web, prefix+"/graphql/ws", nil)
			require.NotNil(t, conn, name...)
			engines := 1
			if tc.direct {
				engines = 0
			}
			assert.Equal(t, engines, engineSubscribers(bus), name...)
			asmResume(t, conn)
			if tc.resume && !tc.direct {
				select {
				case <-store.read:
				case <-time.After(asmWait):
					t.Fatal("the outbox was not read", name)
				}
				continue
			}
			_, message, err := conn.ReadMessage()
			require.NoError(t, err, name...)
			assert.Contains(t, string(message), "RESUME_UNSUPPORTED", name...)
		}
	}
}

// TestAssemblyEventBus: without a bus /graphql/ws answers 503. SetEventBus
// serves the single-chain server only: a chain uses its own bus.
func TestAssemblyEventBus(t *testing.T) {
	single := asmServer(t, asmConfig(), &asmStore{}, nil)
	assert.Equal(t, http.StatusServiceUnavailable, asmDo(single, http.MethodGet, "/graphql/ws", "").Code)

	multi := asmServer(t, asmConfig(), nil, &ServerOptions{Chains: newAsmChains(map[string]port.QueryStore{"a": &asmStore{}})})
	multi.SetEventBus(events.NewEventBus(1, 1))
	assert.Equal(t, http.StatusServiceUnavailable, asmDo(multi, http.MethodGet, "/chains/a/graphql/ws", "").Code)
}

// TestAssemblyWebSocketOrigins: the allowed origins reach the WebSocket
// endpoints of the root and of a chain (/ws and /graphql/ws at the root are
// covered by TestWebSocketOriginCheck).
func TestAssemblyWebSocketOrigins(t *testing.T) {
	cfg := asmConfig(func(c *Config) {
		c.AllowedOrigins = []string{"https://explorer.example"}
		c.APIKeys = map[string]string{asmKey: "owner"}
	})
	chains := newAsmChains(map[string]port.QueryStore{})
	chains.set("a", &asmStore{}, asmBus(t))
	single := asmServer(t, cfg, &asmStore{}, &ServerOptions{NotificationStreams: notifications.NewStreams(4)})
	multi := asmServer(t, cfg, nil, &ServerOptions{Chains: asmNotifyingChains{
		asmChains: chains,
		services:  map[string]notifications.Service{"a": asmNotifier{}},
		streams:   map[string]*notifications.Streams{"a": notifications.NewStreams(4)},
	}})
	for _, tc := range []struct {
		s    *Server
		path string
	}{
		{single, SubscriptionStreamPath},
		{multi, "/chains/a/graphql/ws"},
		{multi, "/chains/a" + SubscriptionStreamPath},
	} {
		web := httptest.NewServer(tc.s.Router())
		t.Cleanup(web.Close)
		for origin, allowed := range map[string]bool{
			"https://explorer.example": true, "": true, web.URL: true, "https://other.example": false,
		} {
			header := http.Header{"X-API-Key": {asmKey}}
			if origin != "" {
				header.Set("Origin", origin)
			}
			conn, status := asmDial(t, web, tc.path, header)
			if allowed {
				assert.NotNil(t, conn, "%s from %q: %d", tc.path, origin, status)
			} else {
				assert.Equal(t, http.StatusForbidden, status, "%s from %q", tc.path, origin)
			}
		}
	}
}

// TestAssemblyChainWithoutNotifications: a chain without a notification
// service or streams answers the stream path with a plain 404.
func TestAssemblyChainWithoutNotifications(t *testing.T) {
	base := newAsmChains(map[string]port.QueryStore{"a": &asmStore{}, "b": &asmStore{}})
	s := asmServer(t, asmConfig(), nil, &ServerOptions{Chains: asmNotifyingChains{
		asmChains: base, services: map[string]notifications.Service{"b": asmNotifier{}},
	}})
	for _, id := range []string{"a", "b"} {
		w := asmDo(s, http.MethodGet, "/chains/"+id+SubscriptionStreamPath, "")
		assert.Equal(t, http.StatusNotFound, w.Code, id)
		assert.Equal(t, "404 page not found\n", w.Body.String(), id)
	}
}
