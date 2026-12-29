package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/ethereum/go-ethereum/ethclient"
	"github.com/ethereum/go-ethereum/rpc"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/internal/rpcproxy"
	"github.com/0xmhha/indexer-go/pkg/api/jsonrpc"
	"github.com/0xmhha/indexer-go/pkg/core/port"
)

// minersStore holds every miners read until release is called.
type minersStore struct {
	asmStore
	entered chan struct{}
	gate    chan struct{}
	release func()
}

func newMinersStore() *minersStore {
	s := &minersStore{asmStore: asmStore{height: 7}, entered: make(chan struct{}, 16), gate: make(chan struct{})}
	s.release = sync.OnceFunc(func() { close(s.gate) })
	return s
}

func (s *minersStore) GetTopMiners(ctx context.Context, _ int, _, _ uint64) ([]port.MinerStats, error) {
	s.entered <- struct{}{}
	select {
	case <-s.gate:
		return nil, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// The core serves no statistic method, so these tests add one.
func init() {
	jsonrpc.RegisterSpec(jsonrpc.Spec{Name: "test_statistic", Access: jsonrpc.AccessRead, Statistic: true,
		Handler: func(context.Context, jsonrpc.MethodDeps, json.RawMessage) (interface{}, *jsonrpc.Error) {
			return 0, nil
		}})
}

const (
	minersBody = `{"query":"{ topMiners { address } }"}`
	countBody  = `{"jsonrpc":"2.0","id":1,"method":"test_statistic"}`
	heightBody = `{"query":"{ latestHeight }"}`
)

func statConfig(slots int) *Config {
	cfg := asmConfig()
	cfg.EnableRateLimit = false
	cfg.MaxConcurrentStatistics = slots
	cfg.statisticWait = 20 * time.Millisecond
	return cfg
}

// assertRefused sends a statistic request to each API under prefix and checks
// the refusals; another request is served.
func assertRefused(t *testing.T, s *Server, prefix string) {
	t.Helper()
	graphQL := asmDo(s, http.MethodPost, prefix+"/graphql", minersBody)
	assert.Equal(t, http.StatusOK, graphQL.Code)
	assert.Contains(t, graphQL.Body.String(), `"code":"RETRY_LATER"`)

	rest := asmDo(s, http.MethodGet, prefix+"/v1/stats/miners", "")
	assert.Equal(t, http.StatusServiceUnavailable, rest.Code, rest.Body.String())
	assert.Equal(t, "2", rest.Header().Get("Retry-After"))
	assert.Equal(t, "no-store", rest.Header().Get("Cache-Control"))
	assert.Empty(t, rest.Header().Get("ETag"))

	assert.Contains(t, asmDo(s, http.MethodPost, prefix+"/rpc", countBody).Body.String(), `"code":-32062`)
	assert.NotContains(t, asmDo(s, http.MethodPost, prefix+"/graphql", heightBody).Body.String(), "errors")
}

func holdSlot(t *testing.T, s *Server, store *minersStore, prefix string) <-chan *httptest.ResponseRecorder {
	t.Helper()
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() { done <- asmDo(s, http.MethodPost, prefix+"/graphql", minersBody) }()
	receive(t, store.entered, "the statistic read")
	return done
}

func assertServed(t *testing.T, s *Server, prefix string) {
	t.Helper()
	rest := asmDo(s, http.MethodGet, prefix+"/v1/stats/miners", "")
	assert.Equal(t, http.StatusOK, rest.Code, "a refusal is not kept: %s", rest.Body.String())
	assert.NotContains(t, asmDo(s, http.MethodPost, prefix+"/rpc", countBody).Body.String(), "error")
}

func TestStatisticSlotsAreSharedByTheAPIs(t *testing.T) {
	store := newMinersStore()
	s := asmServer(t, statConfig(1), store, nil)
	t.Cleanup(store.release)

	held := holdSlot(t, s, store, "")
	assertRefused(t, s, "")

	store.release()
	assert.NotContains(t, receive(t, held, "the held query").Body.String(), "errors")
	assertServed(t, s, "")
}

// With a node proxy REST reads through a GraphQL handler of its own, which
// passes the same gate.
func TestRESTWithANodeProxySharesTheStatisticSlots(t *testing.T) {
	client, err := rpc.Dial("http://127.0.0.1:1")
	require.NoError(t, err)
	t.Cleanup(client.Close)
	proxy := rpcproxy.NewProxy(ethclient.NewClient(client), client, nil, rpcproxy.DefaultConfig(), zap.NewNop())
	store := newMinersStore()
	s := asmServer(t, statConfig(1), store, &ServerOptions{RPCProxy: proxy})
	t.Cleanup(store.release)

	held := holdSlot(t, s, store, "")
	assertRefused(t, s, "")
	store.release()
	receive(t, held, "the held query")
	assertServed(t, s, "")
}

func TestEachChainHasItsOwnStatisticSlots(t *testing.T) {
	a, b := newMinersStore(), newMinersStore()
	b.release()
	s := asmServer(t, statConfig(1), nil, &ServerOptions{Chains: newAsmChains(map[string]port.QueryStore{"a": a, "b": b})})
	t.Cleanup(a.release)

	held := holdSlot(t, s, a, "/chains/a")
	assertServed(t, s, "/chains/b")
	assertRefused(t, s, "/chains/a")

	a.release()
	receive(t, held, "the held query")
	assertServed(t, s, "/chains/a")
}

func TestNoStatisticSlotLimit(t *testing.T) {
	store := newMinersStore()
	s := asmServer(t, statConfig(0), store, nil)
	t.Cleanup(store.release)

	first := holdSlot(t, s, store, "")
	second := holdSlot(t, s, store, "")
	store.release()
	receive(t, first, "the first query")
	receive(t, second, "the second query")
}

func TestStatisticSlotsConfig(t *testing.T) {
	cfg := DefaultConfig()
	assert.Equal(t, 2, cfg.MaxConcurrentStatistics)
	cfg.MaxConcurrentStatistics = -1
	require.ErrorContains(t, cfg.Validate(), "statistic")
}
