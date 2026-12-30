package app

import (
	"context"
	"encoding/json"
	"math/big"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/internal/config"
	"github.com/0xmhha/indexer-go/internal/features/dex"
	"github.com/0xmhha/indexer-go/internal/features/dex/orderbook"
	"github.com/0xmhha/indexer-go/pkg/testchain"
)

// enableOrderBooks turns on the DEX features and the order books over sc's
// venues.
func enableOrderBooks(t *testing.T, cfg *config.Config, sc *testchain.DEXScenario) {
	t.Helper()
	on := true
	if cfg.Features == nil {
		cfg.Features = map[string]config.FeatureConfig{}
	}
	for _, name := range []string{dex.PoolsName, dex.TradesName, orderbook.Name} {
		cfg.Features[name] = config.FeatureConfig{Enabled: &on}
	}
	require.NoError(t, cfg.SetFeatureSettings(dex.PoolsName, dexVenues(sc)))
	require.NoError(t, cfg.SetFeatureSettings(orderbook.Name, orderbook.Settings{StepBps: 100, Levels: 5, ReconcileInterval: "0"}))
}

// askBook asks the GraphQL API at path for the perpetual market's book and
// returns the response body.
func askBook(app *App, sc *testchain.DEXScenario, path string) string {
	body, _ := json.Marshal(map[string]any{"query": `{ dexOrderBook(market: "` + sc.OrderManager.Hex() + `", marketId: "7") { venue } }`})
	rec := httptest.NewRecorder()
	app.apiServer.Router().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, path, strings.NewReader(string(body))))
	return rec.Body.String()
}

const (
	bookAnswer    = `{"data":{"dexOrderBook":{"venue":"perp_orderbook"}}}`
	noBookAnswer  = `{"data":{"dexOrderBook":null}}`
	noBooksAnswer = "order books are not enabled (features.dex.orderbook)"
)

// TestOrderBooksOfEachChain: each chain's API reads the books of that chain.
func TestOrderBooksOfEachChain(t *testing.T) {
	sc := testchain.BuildDEX()
	answerDEXState(sc, big.NewInt(19804))
	withDEX := testchain.NewServer(sc.Chain)
	t.Cleanup(withDEX.Close)
	without := testchain.NewServer(testchain.BuildDefault().Chain)
	t.Cleanup(without.Close)

	cfg := multiChainConfig(t, t.TempDir(), chainEntry("one", withDEX.URL()), chainEntry("two", without.URL()))
	enableOrderBooks(t, cfg, sc)
	app, err := NewApp(cfg, zap.NewNop(), false, "")
	require.NoError(t, err)
	defer app.Shutdown()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- app.Run(ctx) }()
	defer func() { cancel(); <-done }()

	require.EventuallyWithT(t, func(c *assert.CollectT) {
		assert.JSONEq(c, bookAnswer, askBook(app, sc, "/chains/one/graphql"))
		assert.JSONEq(c, noBookAnswer, askBook(app, sc, "/chains/two/graphql"))
	}, 30*time.Second, 20*time.Millisecond)
	got, _ := versionOf(t, app, "/chains/one/version")
	assert.Contains(t, got.EnabledFeatures, orderbook.Name)

	// A restarted chain serves the books it runs now.
	stores := chainStores{app.multichain.manager}
	old := chainBooks(stores, "one")
	require.NotNil(t, old)
	require.NoError(t, app.multichain.manager.StopChain(ctx, "one"))
	require.NoError(t, app.multichain.manager.StartChain(ctx, "one"))
	require.EventuallyWithT(t, func(c *assert.CollectT) {
		assert.JSONEq(c, bookAnswer, askBook(app, sc, "/chains/one/graphql"))
	}, 30*time.Second, 20*time.Millisecond)
	assert.NotSame(t, old, chainBooks(stores, "one"))
}

// chainBooks returns the running order books of a chain, nil without them.
func chainBooks(stores chainStores, id string) *orderbook.Service {
	lookup, ok := stores.ChainServices(id)
	if !ok {
		return nil
	}
	r, _ := lookup(orderbook.Name).(*orderbook.Runner)
	return r.Service()
}

// TestOrderBooksAtTheRoot: the server's own GraphQL API reads the books of a
// process that indexes and serves.
func TestOrderBooksAtTheRoot(t *testing.T) {
	sc := testchain.BuildDEX()
	answerDEXState(sc, big.NewInt(19804))
	srv := testchain.NewServer(sc.Chain)
	t.Cleanup(srv.Close)

	app := startDEXApp(t, srv, filepath.Join(t.TempDir(), "db"), sc, func(c *config.Config) {
		enableOrderBooks(t, c, sc)
		c.API.Enabled = true
		c.API.Host = "127.0.0.1"
		c.API.Port = freeAPIPort(t)
		c.API.EnableGraphQL = true
	})
	defer app.Shutdown()
	require.NoError(t, app.fetcher.FetchRange(context.Background(), 0, sc.Chain.Head()))
	require.EventuallyWithT(t, func(c *assert.CollectT) {
		assert.JSONEq(c, bookAnswer, askBook(app, sc, "/graphql"))
	}, 10*time.Second, 20*time.Millisecond)
}

// TestOrderBooksInAPIProcess: an API process, which runs no block handler,
// keeps the books of the database another process indexes, and an indexing
// process of role ingest keeps none.
func TestOrderBooksInAPIProcess(t *testing.T) {
	postgresDSN(t)
	sc := testchain.BuildDEX()
	answerDEXState(sc, big.NewInt(19804))
	srv := testchain.NewServer(sc.Chain)
	t.Cleanup(srv.Close)
	dir := filepath.Join(t.TempDir(), "db")

	cfg := roleConfig(t, srv.URL(), dir, config.RoleIngest, "ingest")
	enableOrderBooks(t, cfg, sc)
	ingest, err := NewApp(cfg, zap.NewNop(), false, "")
	require.NoError(t, err)
	defer ingest.Shutdown()
	require.NoError(t, ingest.fetcher.FetchRange(context.Background(), 0, sc.Chain.Head()))

	apiConfig := func() *config.Config {
		cfg := roleConfig(t, srv.URL(), dir, config.RoleAPI, "api")
		enableOrderBooks(t, cfg, sc)
		cfg.API.Enabled = true
		cfg.API.Host = "127.0.0.1"
		cfg.API.Port = freeAPIPort(t)
		cfg.API.EnableGraphQL = true
		return cfg
	}
	api, err := NewApp(apiConfig(), zap.NewNop(), false, "")
	require.NoError(t, err)
	defer api.Shutdown()
	require.EventuallyWithT(t, func(c *assert.CollectT) {
		assert.JSONEq(c, bookAnswer, askBook(api, sc, "/graphql"))
	}, 10*time.Second, 20*time.Millisecond)
	got, _ := versionOf(t, api, "/version")
	assert.Contains(t, got.EnabledFeatures, orderbook.Name)

	off := apiConfig()
	disabled := false
	off.Features[orderbook.Name] = config.FeatureConfig{Enabled: &disabled}
	without, err := NewApp(off, zap.NewNop(), false, "")
	require.NoError(t, err)
	defer without.Shutdown()
	assert.Nil(t, without.service(orderbook.Name))
	assert.Contains(t, askBook(without, sc, "/graphql"), noBooksAnswer)

	bad := apiConfig()
	require.NoError(t, bad.SetFeatureSettings(orderbook.Name, map[string]int{"depth": 1}))
	_, err = NewApp(bad, zap.NewNop(), false, "")
	require.Error(t, err)
	assert.Equal(t, orderBookUnknownKey, err.Error())

	bad = apiConfig()
	require.NoError(t, bad.SetFeatureSettings(orderbook.Name, orderbook.Settings{StepBps: -1}))
	_, err = NewApp(bad, zap.NewNop(), false, "")
	require.Error(t, err)
	assert.Equal(t, "features.dex.orderbook.step_bps -1 is not between 1 and 5000", err.Error())
}

const orderBookUnknownKey = "features.dex.orderbook: yaml: unmarshal errors:\n  line 1: field depth not found in type orderbook.Settings"

// TestOrderBookStartupErrors pins what an indexing process answers to wrong
// order book settings.
func TestOrderBookStartupErrors(t *testing.T) {
	sc := testchain.BuildDEX()
	srv := testchain.NewServer(sc.Chain)
	t.Cleanup(srv.Close)
	for name, tc := range map[string]struct {
		settings any
		want     string
	}{
		"unknown key": {map[string]int{"depth": 1}, `feature "dex.orderbook": ` + orderBookUnknownKey},
		"step":        {orderbook.Settings{StepBps: -1}, `feature "dex.orderbook": features.dex.orderbook.step_bps -1 is not between 1 and 5000`},
	} {
		t.Run(name, func(t *testing.T) {
			cfg := singleChainConfig(t, srv.URL(), filepath.Join(t.TempDir(), "db"), config.RoleAll)
			enableOrderBooks(t, cfg, sc)
			require.NoError(t, cfg.SetFeatureSettings(orderbook.Name, tc.settings))
			_, err := NewApp(cfg, zap.NewNop(), false, "")
			require.Error(t, err)
			assert.Equal(t, tc.want, err.Error())
		})
	}
}

// TestServicesByRoleAndChain: an ingest process starts no service, every
// chain of multichain mode has its own, and a closed App has none.
func TestServicesByRoleAndChain(t *testing.T) {
	sc := testchain.BuildDEX()
	answerDEXState(sc, big.NewInt(19804))
	srv := testchain.NewServer(sc.Chain)
	t.Cleanup(srv.Close)

	ingest := singleChainConfig(t, srv.URL(), filepath.Join(t.TempDir(), "db"), config.RoleIngest)
	enableOrderBooks(t, ingest, sc)
	app, err := NewApp(ingest, zap.NewNop(), false, "")
	require.NoError(t, err)
	assert.Nil(t, app.service(orderbook.Name))
	app.Shutdown()

	cfg := multiChainConfig(t, t.TempDir(), chainEntry("one", srv.URL()), chainEntry("two", srv.URL()))
	enableOrderBooks(t, cfg, sc)
	root, err := NewApp(cfg, zap.NewNop(), false, "")
	require.NoError(t, err)
	defer root.Shutdown()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- root.Run(ctx) }()
	defer func() { cancel(); <-done }()

	stores := chainStores{root.multichain.manager}
	books := func(id string) *orderbook.Service { return chainBooks(stores, id) }
	require.Eventually(t, func() bool { return books("one") != nil && books("two") != nil }, 30*time.Second, 10*time.Millisecond)
	assert.NotSame(t, books("one"), books("two"))

	lookup, ok := stores.ChainServices("one")
	require.True(t, ok)
	require.NoError(t, root.multichain.manager.StopChain(ctx, "one"))
	assert.Nil(t, lookup(orderbook.Name), "the stopped chain's service is gone")
	_, ok = stores.ChainServices("one")
	assert.False(t, ok)
	assert.NotNil(t, books("two"))
}
