package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	gws "github.com/gorilla/websocket"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/goleak"
	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/internal/notifications"
	"github.com/0xmhha/indexer-go/pkg/core/port"
)

func reserving(c *Config) { c.ReserveQueryReader = true }

// TestAssemblyChainHandlersBuiltOnce: a chain's handlers are built on its
// first request and reused while its store stays the same.
func TestAssemblyChainHandlersBuiltOnce(t *testing.T) {
	var built atomic.Int32
	asmRoutes(t, asmEchoRoute(http.MethodGet, "/ext", &built), asmEchoRoute(http.MethodGet, "/ext/{id}", &built))
	a, b := &asmReserving{}, &asmReserving{}
	s := asmServer(t, asmConfig(reserving), nil, &ServerOptions{Chains: newAsmChains(map[string]port.QueryStore{"a": a, "b": b})})

	assert.Equal(t, http.StatusOK, asmDo(s, http.MethodGet, "/chains", "").Code)
	assert.Zero(t, built.Load())
	assert.Zero(t, a.reserved.Load()+b.reserved.Load())
	assert.Zero(t, s.ReservedQueryReaders(), "a multichain server reserves no reader of its own")

	for range 2 {
		asmGraphQL(s, "/chains/a/graphql", "{latestHeight}")
		asmDo(s, http.MethodGet, "/chains/a/playground", "")
		asmRPC(s, "/chains/a/rpc", "getLatestHeight")
	}
	assert.EqualValues(t, 1, built.Load(), "one build of the routable route")
	assert.EqualValues(t, 1, a.reserved.Load())
	assert.Zero(t, b.reserved.Load())
	assert.Zero(t, a.closed.Load())
}

// TestAssemblyChainRestart: a chain that restarts with another store gets new
// handlers on its next request, and the old ones are closed: their reader,
// subscription engine, streams and JSON-RPC server. While the chain is not
// running they are kept as they are.
func TestAssemblyChainRestart(t *testing.T) {
	baseline := goleak.IgnoreCurrent()
	old, next := &asmReserving{asmStore: asmStore{height: 1}}, &asmReserving{asmStore: asmStore{height: 2}}
	oldBus, nextBus := asmBus(t), asmBus(t)
	streams := notifications.NewStreams(4)
	chains := newAsmChains(map[string]port.QueryStore{})
	chains.listed = []string{"a"}
	chains.set("a", old, oldBus)
	cfg := asmConfig(reserving, func(c *Config) { c.APIKeys = map[string]string{asmKey: "owner"} })
	s, err := NewServerWithOptions(cfg, zap.NewNop(), nil, &ServerOptions{Chains: asmNotifyingChains{
		asmChains: chains,
		services:  map[string]notifications.Service{"a": asmNotifier{}},
		streams:   map[string]*notifications.Streams{"a": streams},
	}})
	require.NoError(t, err)
	web := httptest.NewServer(s.Router())
	key := http.Header{"X-API-Key": {asmKey}}

	sub, _ := asmDial(t, web, "/chains/a/graphql/ws", nil)
	require.NotNil(t, sub)
	stream, _ := asmDial(t, web, "/chains/a"+SubscriptionStreamPath, key)
	require.NotNil(t, stream)
	require.Eventually(t, func() bool { return streams.Connected("owner") == 1 }, asmWait, time.Millisecond)

	chains.set("a", nil, nil)
	assert.Equal(t, http.StatusServiceUnavailable, asmDo(s, http.MethodGet, "/chains/a/playground", "").Code)
	assert.Zero(t, old.closed.Load())
	assert.Equal(t, 1, engineSubscribers(oldBus))
	assert.Equal(t, 1, streams.Connected("owner"))

	chains.set("a", next, nextBus)
	assert.Zero(t, old.closed.Load(), "nothing happens before the next request")
	assert.Contains(t, asmGraphQL(s, "/chains/a/graphql", "{latestHeight}"), `"latestHeight":"2"`)
	assert.EqualValues(t, 1, old.closed.Load())
	assert.EqualValues(t, 1, next.reserved.Load())
	assert.Zero(t, engineSubscribers(oldBus))
	assert.Equal(t, 1, engineSubscribers(nextBus))
	assert.Zero(t, streams.Connected("owner"))
	requireClosedByServer(t, sub)
	require.NoError(t, stream.SetReadDeadline(time.Now().Add(asmWait)))
	_, _, err = stream.ReadMessage()
	assert.True(t, gws.IsCloseError(err, gws.CloseGoingAway), "closed as going away: %v", err)

	require.NoError(t, s.Stop(context.Background()))
	assert.EqualValues(t, 1, next.closed.Load())
	assert.Zero(t, engineSubscribers(nextBus))
	_ = sub.Close()
	_ = stream.Close()
	web.Close()
	oldBus.Stop()
	nextBus.Stop()
	// The old JSON-RPC server's filter manager would be left running here.
	goleak.VerifyNone(t, baseline)
}

// TestAssemblyChainReservationFails: a chain whose reader cannot be reserved
// answers 503 and is tried again on the next request.
func TestAssemblyChainReservationFails(t *testing.T) {
	store := &asmReserving{}
	store.fail.Store(true)
	s := asmServer(t, asmConfig(reserving), nil, &ServerOptions{Chains: newAsmChains(map[string]port.QueryStore{"a": store})})
	w := asmDo(s, http.MethodGet, "/chains/a/playground", "")
	assert.Equal(t, http.StatusServiceUnavailable, w.Code)
	assert.JSONEq(t, `{"error":"chain is not running"}`, w.Body.String())
	store.fail.Store(false)
	assert.Equal(t, http.StatusOK, asmDo(s, http.MethodGet, "/chains/a/playground", "").Code)
	assert.EqualValues(t, 1, store.reserved.Load())
}

// TestAssemblyFailedRebuildKeepsClosedHandlers: when a rebuild fails, the old
// handlers are already closed but stay cached, so they are served again if
// the chain returns to their store: subscriptions then answer 503.
func TestAssemblyFailedRebuildKeepsClosedHandlers(t *testing.T) {
	old, next := &asmReserving{}, &asmReserving{}
	next.fail.Store(true)
	bus := asmBus(t)
	chains := newAsmChains(map[string]port.QueryStore{})
	chains.set("a", old, bus)
	s := asmServer(t, asmConfig(reserving), nil, &ServerOptions{Chains: chains})
	require.Equal(t, http.StatusOK, asmDo(s, http.MethodGet, "/chains/a/playground", "").Code)

	chains.set("a", next, bus)
	require.Equal(t, http.StatusServiceUnavailable, asmDo(s, http.MethodGet, "/chains/a/playground", "").Code)
	assert.EqualValues(t, 1, old.closed.Load())

	chains.set("a", old, bus)
	assert.Equal(t, http.StatusOK, asmDo(s, http.MethodGet, "/chains/a/playground", "").Code)
	w := asmDo(s, http.MethodGet, "/chains/a/graphql/ws", "")
	assert.Equal(t, http.StatusServiceUnavailable, w.Code)
	assert.Contains(t, w.Body.String(), "shutting down")
	assert.EqualValues(t, 1, old.reserved.Load(), "no new reader for the cached handlers")
}

// TestAssemblyUnservedChains: an unknown chain is 404 and a listed chain
// without a running store is 503, on every chain route.
func TestAssemblyUnservedChains(t *testing.T) {
	asmRoutes(t, asmEchoRoute(http.MethodGet, "/ext", nil))
	chains := newAsmChains(map[string]port.QueryStore{"nil-store": nil})
	chains.listed = []string{"nil-store", "stopped"}
	s := asmServer(t, asmConfig(), nil, &ServerOptions{Chains: asmNotifyingChains{asmChains: chains}})
	for id, want := range map[string]struct {
		status int
		body   string
	}{
		"unknown":   {http.StatusNotFound, `{"error":"chain not found"}`},
		"stopped":   {http.StatusServiceUnavailable, `{"error":"chain is not running"}`},
		"nil-store": {http.StatusServiceUnavailable, `{"error":"chain is not running"}`},
	} {
		for _, path := range []string{"/graphql", "/graphql/ws", "/playground", "/v1/blocks", "/ext", SubscriptionStreamPath, "/rpc"} {
			method := http.MethodGet
			if path == "/rpc" {
				method = http.MethodPost
			}
			w := asmDo(s, method, "/chains/"+id+path, "")
			assert.Equal(t, want.status, w.Code, id+path)
			assert.Equal(t, "application/json", w.Header().Get("Content-Type"), id+path)
			assert.JSONEq(t, want.body, w.Body.String(), id+path)
		}
	}
}

// TestAssemblySingleReader: the single-chain server reserves its reader when
// it is built, every handler reads with it, and Stop releases it.
func TestAssemblySingleReader(t *testing.T) {
	asmRoutes(t, asmEchoRoute(http.MethodGet, "/ext", nil))
	store := &asmReserving{asmStore: asmStore{height: 3}}
	s, err := NewServer(asmConfig(reserving), zap.NewNop(), store)
	require.NoError(t, err)
	assert.EqualValues(t, 1, store.reserved.Load())
	assert.Equal(t, 1, s.ReservedQueryReaders())

	assert.Contains(t, asmGraphQL(s, "/graphql", "{latestHeight}"), `"latestHeight":"3"`)
	assert.Contains(t, asmRPC(s, "/rpc", "getLatestHeight"), `"height":3`)
	rest := asmDo(s, http.MethodGet, "/v1/blocks", "")
	assert.Equal(t, http.StatusOK, rest.Code, rest.Body.String())
	assert.NotContains(t, rest.Body.String(), "reserved reader")
	assert.Equal(t, http.StatusOK, asmDo(s, http.MethodGet, "/ext", "").Code)

	require.NoError(t, s.Stop(context.Background()))
	assert.EqualValues(t, 1, store.closed.Load())
}

// TestAssemblyChainReaderContext: every chain handler reads with the chain's
// reader.
func TestAssemblyChainReaderContext(t *testing.T) {
	asmRoutes(t, asmEchoRoute(http.MethodGet, "/ext", nil))
	store := &asmReserving{asmStore: asmStore{height: 3}}
	s := asmServer(t, asmConfig(reserving), nil, &ServerOptions{Chains: newAsmChains(map[string]port.QueryStore{"a": store})})
	assert.Contains(t, asmGraphQL(s, "/chains/a/graphql", "{latestHeight}"), `"latestHeight":"3"`)
	assert.Contains(t, asmRPC(s, "/chains/a/rpc", "getLatestHeight"), `"height":3`)
	rest := asmDo(s, http.MethodGet, "/chains/a/v1/blocks", "")
	assert.Equal(t, http.StatusOK, rest.Code, rest.Body.String())
	assert.NotContains(t, rest.Body.String(), "reserved reader")
	assert.Equal(t, http.StatusOK, asmDo(s, http.MethodGet, "/chains/a/ext", "").Code)
}

// TestAssemblySingleReaderStart: a failed reservation stops the start, a
// health-only server reserves too, and nothing is reserved without
// ReserveQueryReader or when the store gives no lease.
func TestAssemblySingleReaderStart(t *testing.T) {
	failing := &asmReserving{}
	failing.fail.Store(true)
	s, err := NewServer(asmConfig(reserving), zap.NewNop(), failing)
	assert.Nil(t, s)
	assert.ErrorContains(t, err, "reserve API query reader: no reader")

	health := &asmReserving{}
	s = asmServer(t, asmConfig(reserving, func(c *Config) { c.HealthOnly = true }), health, nil)
	assert.Equal(t, 1, s.ReservedQueryReaders())

	off := &asmReserving{}
	s = asmServer(t, asmConfig(), off, nil)
	assert.Zero(t, off.reserved.Load())
	assert.Zero(t, s.ReservedQueryReaders())

	s = asmServer(t, asmConfig(reserving), &asmReserving{noLease: true}, nil)
	assert.Zero(t, s.ReservedQueryReaders())
}

// TestAssemblyStopDeclaredOnly: a server without JSON-RPC and Etherscan
// handlers stops cleanly, before and after its chain handlers exist.
func TestAssemblyStopDeclaredOnly(t *testing.T) {
	cfg := asmConfig(func(c *Config) { c.DeclaredOnly, c.EnableRateLimit = true, true })
	for name, opts := range map[string]*ServerOptions{
		"single": nil,
		"multi":  {Chains: newAsmChains(map[string]port.QueryStore{"a": &asmDeclaredStore{}})},
	} {
		baseline := goleak.IgnoreCurrent()
		var store port.QueryStore
		if opts == nil {
			store = &asmDeclaredStore{}
		}
		s, err := NewServerWithOptions(cfg, zap.NewNop(), store, opts)
		require.NoError(t, err, name)
		if opts != nil {
			require.Equal(t, http.StatusOK, asmDo(s, http.MethodGet, "/chains/a/playground", "").Code)
		}
		require.NotPanics(t, func() { require.NoError(t, s.Stop(context.Background()), name) })
		goleak.VerifyNone(t, baseline)
	}
}
