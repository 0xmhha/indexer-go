package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/goleak"
	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/pkg/api/graphql"
	"github.com/0xmhha/indexer-go/pkg/core/port"
)

// TestChainRebuildFailureRecovers: when the schema of a restarted chain
// cannot be built, the chain answers 500 on every request, and a later
// request that can build serves new handlers, also over the former store.
func TestChainRebuildFailureRecovers(t *testing.T) {
	baseline := goleak.IgnoreCurrent()
	// With declared data only, asmStore has no extension and so no schema.
	good, bad := &asmDeclaredStore{}, &asmStore{}
	bus := asmBus(t)
	chains := newAsmChains(map[string]port.QueryStore{})
	chains.set("a", good, bus)
	s, err := NewServerWithOptions(asmConfig(func(c *Config) { c.DeclaredOnly = true }), zap.NewNop(), nil,
		&ServerOptions{Chains: chains})
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, asmDo(s, http.MethodGet, "/chains/a/playground", "").Code)

	chains.set("a", bad, bus)
	for range 2 {
		assert.Equal(t, http.StatusInternalServerError, asmDo(s, http.MethodGet, "/chains/a/playground", "").Code)
	}
	assert.Zero(t, engineSubscribers(bus))

	chains.set("a", good, bus)
	assert.Contains(t, asmGraphQL(s, "/chains/a/graphql", "{assemblyDeclared}"), `"assemblyDeclared":"declared"`)
	assert.Equal(t, 1, engineSubscribers(bus), "subscriptions run again")
	assert.NotContains(t, asmDo(s, http.MethodGet, "/chains/a/graphql/ws", "").Body.String(), "shutting down")

	require.NoError(t, s.Stop(context.Background()))
	bus.Stop()
	goleak.VerifyNone(t, baseline)
}

// TestChainRouteConstructorPanics: a registered route whose constructor
// panics leaves nothing of the chain's handlers running, and the next
// request builds them again.
func TestChainRouteConstructorPanics(t *testing.T) {
	var broken atomic.Bool
	broken.Store(true)
	echo := asmEchoRoute(http.MethodGet, "/ext", nil)
	build := echo.Handler
	echo.Handler = func(store port.QueryStore, logger *zap.Logger) http.Handler {
		if broken.Load() {
			panic("route constructor")
		}
		return build(store, logger)
	}
	asmRoutes(t, echo)

	baseline := goleak.IgnoreCurrent()
	store := &asmReserving{}
	bus := asmBus(t)
	chains := newAsmChains(map[string]port.QueryStore{})
	chains.set("a", store, bus)
	s, err := NewServerWithOptions(asmConfig(reserving), zap.NewNop(), nil, &ServerOptions{Chains: chains})
	require.NoError(t, err)

	for range 2 {
		w := asmDo(s, http.MethodGet, "/chains/a/playground", "")
		assert.Equal(t, http.StatusInternalServerError, w.Code)
		assert.Empty(t, w.Body.String(), "as any panic is answered")
		assert.Zero(t, engineSubscribers(bus), "the subscription engine is closed")
		assert.Equal(t, store.reserved.Load(), store.closed.Load(), "the reader is released")
	}

	broken.Store(false)
	assert.Equal(t, http.StatusOK, asmDo(s, http.MethodGet, "/chains/a/ext", "").Code)
	require.NoError(t, s.Stop(context.Background()))
	bus.Stop()
	goleak.VerifyNone(t, baseline)
}

// TestPlaygroundEndpointIsEscaped: nothing a chain id or a configured path
// holds can leave the script string of the playground page.
func TestPlaygroundEndpointIsEscaped(t *testing.T) {
	const hostile = `x'"<script>alert(1)`
	multi := asmServer(t, asmConfig(), nil, &ServerOptions{Chains: newAsmChains(map[string]port.QueryStore{hostile: &asmStore{}})})
	single := asmServer(t, asmConfig(func(c *Config) { c.GraphQLPath = "/</script><script>alert(1)//" }), &asmStore{}, nil)
	for name, tc := range map[string]struct {
		server *Server
		path   string
		want   string
	}{
		"chain id": {multi, "/chains/" + url.PathEscape(hostile) + "/playground",
			`"/chains/x%27%22%3Cscript%3Ealert%281%29/graphql"`},
		"configured path": {single, "/playground", `"/\u003c/script\u003e\u003cscript\u003ealert(1)//"`},
		"request query": {single, "/playground?endpoint=" + url.QueryEscape("<script>alert(1)"),
			`"/\u003c/script\u003e\u003cscript\u003ealert(1)//"`},
	} {
		w := asmDo(tc.server, http.MethodGet, tc.path, "")
		require.Equal(t, http.StatusOK, w.Code, name)
		assert.Equal(t, "text/html", w.Header().Get("Content-Type"), name)
		assert.NotContains(t, w.Body.String(), "<script>alert", name)
		assert.Contains(t, w.Body.String(), "endpoint: "+tc.want+",", name)
	}
}

// TestPlaygroundDefaultEndpoint: the handler's own playground names the
// default GraphQL path.
func TestPlaygroundDefaultEndpoint(t *testing.T) {
	h, err := graphql.NewHandler(&asmStore{}, zap.NewNop())
	require.NoError(t, err)
	w := httptest.NewRecorder()
	h.PlaygroundHandler()(w, httptest.NewRequest(http.MethodGet, "/playground", nil))
	assert.Contains(t, w.Body.String(), `endpoint: "/graphql",`)
}

// TestStoppedServerBuildsNoChainHandlers: a request that arrives after Stop,
// over a connection the shutdown did not end, reserves and starts nothing.
func TestStoppedServerBuildsNoChainHandlers(t *testing.T) {
	store := &asmReserving{}
	bus := asmBus(t)
	chains := newAsmChains(map[string]port.QueryStore{})
	chains.set("a", store, bus)
	s, err := NewServerWithOptions(asmConfig(reserving), zap.NewNop(), nil, &ServerOptions{Chains: chains})
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, asmDo(s, http.MethodGet, "/chains/a/playground", "").Code)
	require.NoError(t, s.Stop(context.Background()))

	assert.Equal(t, http.StatusServiceUnavailable, asmDo(s, http.MethodGet, "/chains/a/playground", "").Code)
	assert.EqualValues(t, 1, store.reserved.Load())
	assert.EqualValues(t, 1, store.closed.Load())
	assert.Zero(t, engineSubscribers(bus))
}

// TestServerStopTwice: Stop can be called again, also while another Stop
// runs, with the event hub on.
func TestServerStopTwice(t *testing.T) {
	cfg := asmConfig(func(c *Config) { c.EnableWebSocket, c.EnableRateLimit = true, true })
	const callers = 4
	for name, multi := range map[string]bool{"single": false, "multi": true} {
		baseline := goleak.IgnoreCurrent()
		var (
			store port.QueryStore = &asmStore{}
			opts  *ServerOptions
		)
		if multi {
			store, opts = nil, &ServerOptions{Chains: newAsmChains(map[string]port.QueryStore{"a": &asmStore{}})}
		}
		s, err := NewServerWithOptions(cfg, zap.NewNop(), store, opts)
		require.NoError(t, err, name)
		if multi {
			require.Equal(t, http.StatusOK, asmDo(s, http.MethodGet, "/chains/a/playground", "").Code)
		}

		var wg sync.WaitGroup
		for range callers {
			wg.Add(1)
			go func() {
				defer wg.Done()
				assert.NotPanics(t, func() { assert.NoError(t, s.Stop(context.Background()), name) })
			}()
		}
		wg.Wait()
		assert.NotPanics(t, func() { assert.NoError(t, s.Stop(context.Background()), name) })
		goleak.VerifyNone(t, baseline)
	}
}
