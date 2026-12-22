package api

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/0xmhha/indexer-go/internal/notifications"
	"github.com/0xmhha/indexer-go/pkg/core/port"
)

// chiMethods is how many methods chi registers for Handle.
const chiMethods = 9

// asmRouteTable lists the router's routes as "METHOD pattern" lines, "*"
// for a route that takes every method.
func asmRouteTable(t *testing.T, s *Server) string {
	t.Helper()
	methods := map[string][]string{}
	require.NoError(t, chi.Walk(s.Router(), func(method, route string, _ http.Handler, _ ...func(http.Handler) http.Handler) error {
		methods[route] = append(methods[route], method)
		return nil
	}))
	patterns := make([]string, 0, len(methods))
	for p := range methods {
		patterns = append(patterns, p)
	}
	slices.Sort(patterns)
	var b strings.Builder
	for _, p := range patterns {
		m := methods[p]
		slices.Sort(m)
		if len(m) == chiMethods {
			m = []string{"*"}
		}
		fmt.Fprintf(&b, "%s %s\n", strings.Join(m, ","), p)
	}
	return b.String()
}

// TestAssemblyRouteTable pins every route (method and pattern) of each way
// the server is assembled. Regenerate testdata/route-table.txt with
// go test ./pkg/api -run TestAssemblyRouteTable -update.
func TestAssemblyRouteTable(t *testing.T) {
	asmRoutes(t,
		asmEchoRoute(http.MethodGet, "/ext/{name}", nil),
		asmEchoRoute(http.MethodPost, "/ext/{name}", nil),
		asmEchoRoute(http.MethodGet, "/ext-order/{id}", nil),
		asmEchoRoute(http.MethodGet, "/ext-number/{id:[0-9]+}", nil),
	)
	allOff := func(c *Config) {
		c.EnableGraphQL, c.EnableJSONRPC, c.EnableREST, c.EnableWebSocket = false, false, false, false
	}
	custom := func(rest string) func(*Config) {
		return func(c *Config) {
			c.GraphQLPath, c.GraphQLPlaygroundPath = "/q", "/q-play"
			c.JSONRPCPath, c.WebSocketPath, c.RESTPath = "/node", "/events", rest
		}
	}
	declared := func(c *Config) { c.DeclaredOnly = true }
	healthOnly := func(c *Config) { c.HealthOnly = true }

	single := func() (port.QueryStore, *ServerOptions) { return &asmStore{}, &ServerOptions{} }
	singleStreams := func() (port.QueryStore, *ServerOptions) {
		return &asmStore{}, &ServerOptions{NotificationStreams: notifications.NewStreams(1)}
	}
	declaredSingle := func() (port.QueryStore, *ServerOptions) {
		return &asmDeclaredStore{}, &ServerOptions{NotificationStreams: notifications.NewStreams(1)}
	}
	plain := func() *asmChains { return newAsmChains(map[string]port.QueryStore{"a": &asmStore{}}) }
	multi := func() (port.QueryStore, *ServerOptions) { return nil, &ServerOptions{Chains: plain()} }
	notifying := func() (port.QueryStore, *ServerOptions) {
		return nil, &ServerOptions{Chains: asmNotifyingChains{asmChains: plain()}}
	}
	// Root options that only the single-chain server mounts.
	multiRootStreams := func() (port.QueryStore, *ServerOptions) {
		return nil, &ServerOptions{Chains: plain(), NotificationStreams: notifications.NewStreams(1)}
	}
	storeAndChains := func() (port.QueryStore, *ServerOptions) {
		return &asmStore{}, &ServerOptions{Chains: plain()}
	}

	cases := []struct {
		name   string
		mutate []func(*Config)
		server func() (port.QueryStore, *ServerOptions)
	}{
		{"single default", nil, single},
		{"single notification streams", nil, singleStreams},
		{"single only websocket", []func(*Config){allOff, func(c *Config) { c.EnableWebSocket = true }}, single},
		{"single only graphql", []func(*Config){allOff, func(c *Config) { c.EnableGraphQL = true }}, single},
		{"single only jsonrpc", []func(*Config){allOff, func(c *Config) { c.EnableJSONRPC = true }}, single},
		{"single only rest, streams", []func(*Config){allOff, func(c *Config) { c.EnableREST = true }}, singleStreams},
		{"single custom paths", []func(*Config){custom("/api-rest")}, single},
		{"single custom paths, REST with trailing slash", []func(*Config){custom("/api-rest/")}, single},
		{"single REST path slash", []func(*Config){custom("/")}, single},
		{"single REST path empty", []func(*Config){custom("")}, single},
		{"single health only", []func(*Config){healthOnly}, singleStreams},
		{"single health only without websocket", []func(*Config){healthOnly, allOff}, singleStreams},
		{"single declared only", []func(*Config){declared}, declaredSingle},
		{"multi default", nil, multi},
		{"multi with chain notifications", nil, notifying},
		{"multi custom paths", []func(*Config){custom("/api-rest")}, multi},
		{"multi all off except websocket", []func(*Config){allOff, func(c *Config) { c.EnableWebSocket = true }}, notifying},
		{"multi only jsonrpc", []func(*Config){allOff, func(c *Config) { c.EnableJSONRPC = true }}, multi},
		{"multi only rest", []func(*Config){allOff, func(c *Config) { c.EnableREST = true }}, multi},
		{"multi declared only", []func(*Config){declared}, notifying},
		{"multi health only", []func(*Config){healthOnly}, notifying},
		{"multi with root streams", nil, multiRootStreams},
		{"store and chains", nil, storeAndChains},
	}
	var got strings.Builder
	for _, tc := range cases {
		store, opts := tc.server()
		s := asmServer(t, asmConfig(tc.mutate...), store, opts)
		fmt.Fprintf(&got, "== %s\n%s", tc.name, asmRouteTable(t, s))
	}

	golden := filepath.Join("testdata", "route-table.txt")
	if *updateChains {
		require.NoError(t, os.WriteFile(golden, []byte(got.String()), 0o644))
	}
	want, err := os.ReadFile(golden)
	require.NoError(t, err)
	assert.Equal(t, string(want), got.String())
}

// TestAssemblyRoutesAnswer: each route is served by its own handler over its
// own chain's store, at the root and under /chains/{id}/.
func TestAssemblyRoutesAnswer(t *testing.T) {
	asmRoutes(t, asmEchoRoute(http.MethodGet, "/ext/{name}", nil), asmEchoRoute(http.MethodPost, "/ext/{name}", nil),
		asmEchoRoute(http.MethodGet, "/ext-order/{id}", nil))
	single := asmServer(t, asmConfig(), &asmStore{height: 7}, nil)
	multi := asmServer(t, asmConfig(), nil, &ServerOptions{Chains: newAsmChains(map[string]port.QueryStore{
		"a": &asmStore{height: 7}, "b": &asmStore{height: 9},
	})})

	for _, tc := range []struct {
		s      *Server
		prefix string
		height string
	}{{single, "", "7"}, {multi, "/chains/a", "7"}, {multi, "/chains/b", "9"}} {
		s, p := tc.s, tc.prefix
		assert.JSONEq(t, `{"data":{"latestHeight":"`+tc.height+`"}}`, asmGraphQL(s, p+"/graphql", "{latestHeight}"), p)
		assert.Contains(t, asmRPC(s, p+"/rpc", "getLatestHeight"), `"height":`+tc.height, p)
		rest := asmDo(s, http.MethodGet, p+"/v1/blocks", "")
		assert.Equal(t, http.StatusOK, rest.Code, "%s: %s", p, rest.Body.String())
		assert.Contains(t, rest.Body.String(), `"blocks"`, p)
		assert.Equal(t, "route /ext/{name} "+tc.height, asmDo(s, http.MethodGet, p+"/ext/x", "").Body.String())
		assert.Equal(t, "route /ext/{name} "+tc.height, asmDo(s, http.MethodPost, p+"/ext/x", "").Body.String())

		// The playground always points at /graphql, also for a chain, where
		// multichain mode serves nothing at that path.
		play := asmDo(s, http.MethodGet, p+"/playground", "")
		assert.Equal(t, http.StatusOK, play.Code, p)
		assert.Equal(t, "text/html", play.Header().Get("Content-Type"), p)
		assert.Contains(t, play.Body.String(), "endpoint: '/graphql',", p)
	}
	assert.Equal(t, http.StatusOK, asmDo(single, http.MethodGet, "/ext-order/1", "").Code)
	assert.Equal(t, http.StatusNotFound, asmDo(multi, http.MethodGet, "/chains/a/ext-order/1", "").Code,
		"a route with its own {id} is not mounted per chain")
	assert.Equal(t, http.StatusNotFound, asmDo(multi, http.MethodPost, "/graphql", `{}`).Code)

	// Etherscan: GET and POST, single-chain mode only, also without a verifier.
	for _, method := range []string{http.MethodGet, http.MethodPost} {
		w := asmDo(single, method, "/api?module=nothing", "")
		assert.Equal(t, http.StatusOK, w.Code, method)
		assert.Contains(t, w.Body.String(), "Invalid module", method)
		assert.Equal(t, http.StatusNotFound, asmDo(multi, method, "/chains/a/api?module=nothing", "").Code, method)
		assert.Equal(t, http.StatusNotFound, asmDo(multi, method, "/api?module=nothing", "").Code, method)
	}
}

// TestAssemblyCustomPaths: the custom paths apply to the single-chain
// server; subscriptions stay at /graphql/ws and the playground keeps naming
// /graphql.
func TestAssemblyCustomPaths(t *testing.T) {
	for configured, mounted := range map[string]string{"/api-rest": "/api-rest", "/api-rest/": "/api-rest", "/": "/v1", "": "/v1"} {
		s := asmServer(t, asmConfig(func(c *Config) {
			c.RESTPath, c.GraphQLPath, c.GraphQLPlaygroundPath, c.JSONRPCPath = configured, "/q", "/q-play", "/node"
		}), &asmStore{height: 7}, nil)
		assert.Equal(t, http.StatusOK, asmDo(s, http.MethodGet, mounted+"/blocks", "").Code, "rest %q", configured)
		assert.Contains(t, asmGraphQL(s, "/q", "{latestHeight}"), `"latestHeight":"7"`)
		assert.Contains(t, asmRPC(s, "/node", "getLatestHeight"), `"height":7`)
		assert.Contains(t, asmDo(s, http.MethodGet, "/q-play", "").Body.String(), "endpoint: '/graphql',")
	}
}
