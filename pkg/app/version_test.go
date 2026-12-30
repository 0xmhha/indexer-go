package app

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/internal/config"
	"github.com/0xmhha/indexer-go/internal/features/dex"
	"github.com/0xmhha/indexer-go/internal/features/dex/orderbook"
	"github.com/0xmhha/indexer-go/pkg/core/port"
	"github.com/0xmhha/indexer-go/pkg/feature"
	"github.com/0xmhha/indexer-go/pkg/features/records"
	"github.com/0xmhha/indexer-go/pkg/storage"
	"github.com/0xmhha/indexer-go/pkg/testchain"
)

// versionAnswer is the body of /version.
type versionAnswer struct {
	Version                string   `json:"version"`
	Name                   string   `json:"name"`
	BuildVersion           string   `json:"buildVersion"`
	GitCommit              *string  `json:"gitCommit"`
	ProtocolVersions       []string `json:"protocolVersions"`
	DefaultProtocolVersion string   `json:"defaultProtocolVersion"`
	OpenRPCVersion         string   `json:"openrpcVersion"`
	GraphQLSchemaHash      string   `json:"graphqlSchemaHash"`
	ChainProfile           string   `json:"chainProfile"`
	EnabledFeatures        []string `json:"enabledFeatures"`
}

// versionOf asks app's API for path and returns the answer and its text.
func versionOf(t *testing.T, app *App, path string) (versionAnswer, string) {
	t.Helper()
	rec := httptest.NewRecorder()
	app.apiServer.Router().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var out versionAnswer
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &out))
	return out, rec.Body.String()
}

// versionConfig is a configuration with the API on a free local port.
func versionConfig(t *testing.T, endpoint, dir string) *config.Config {
	t.Helper()
	cfg := config.NewConfig()
	cfg.RPC.Endpoint = endpoint
	cfg.RPC.Timeout = 5 * time.Second
	setTestDatabase(t, cfg, dir)
	cfg.API.Enabled = true
	cfg.API.Host = "127.0.0.1"
	cfg.API.Port = freeAPIPort(t)
	cfg.API.EnableGraphQL = true
	cfg.API.EnableJSONRPC = true
	enableTestChainFeatures(cfg)
	return cfg
}

// activeFeatures are the features app runs, sorted.
func activeFeatures(app *App) []string {
	names := slices.Clone(app.features.Features())
	slices.Sort(names)
	return names
}

// TestVersionHoldsNoSetting: the answer names the build, the chain and what
// it runs, and nothing of where the process, its database or its node are.
func TestVersionHoldsNoSetting(t *testing.T) {
	const marker = "zz-marker-zz"
	sc := testchain.BuildDefault()
	srv := testchain.NewServer(sc.Chain)
	t.Cleanup(srv.Close)

	cfg := versionConfig(t, srv.URL()+"/"+marker+"?key="+marker, filepath.Join(t.TempDir(), marker))
	cfg.RPC.FallbackEndpoints = []string{"http://" + marker + ".invalid"}
	cfg.Node.ID = marker + "-node"
	cfg.API.Keys = map[string]string{marker + "-label": marker + "-value-0123456789012345"}
	cfg.API.AllowedOrigins = []string{"http://" + marker + ".example"}
	cfg.Verifier.SolcBinDir = filepath.Join(t.TempDir(), marker)
	cfg.Notifications.Email.SMTPHost = marker + ".invalid"
	cfg.Notifications.Email.SMTPUsername = marker
	require.NoError(t, cfg.Validate())

	app, err := newApp(cfg, zap.NewNop(), StartOptions{Build: BuildInfo{Name: "indexer", Version: "v9.9.9", Commit: noCommit, Time: "then"}})
	require.NoError(t, err)
	defer app.Shutdown()

	got, body := versionOf(t, app, "/version")
	assert.NotContains(t, body, marker)
	assert.NotContains(t, body, "127.0.0.1")
	if testOnPostgres() {
		assert.NotContains(t, body, cfg.Database.Postgres.Schema)
	}
	assert.Equal(t, "v9.9.9", got.BuildVersion)
	assert.JSONEq(t, `{"jsonrpc":"2.0","result":"indexer-go/v9.9.9","id":1}`,
		serve(t, app.apiServer.Router(), http.MethodPost, "/rpc", `{"jsonrpc":"2.0","id":1,"method":"web3_clientVersion"}`))
	assert.Nil(t, got.GitCommit, "a build given no commit names none")
	assert.Equal(t, "evm", got.ChainProfile)
	assert.NotEmpty(t, got.EnabledFeatures)
	assert.Equal(t, activeFeatures(app), got.EnabledFeatures)
	assert.Len(t, got.GraphQLSchemaHash, 64)

	// A second App over another database, built apart, serves the same
	// schema and names the same hash.
	other, err := NewApp(versionConfig(t, srv.URL(), filepath.Join(t.TempDir(), "db")), zap.NewNop(), false, "")
	require.NoError(t, err)
	defer other.Shutdown()
	again, _ := versionOf(t, other, "/version")
	assert.Equal(t, got.GraphQLSchemaHash, again.GraphQLSchemaHash)
}

// TestVersionOfAnIngestProcess: it serves no API and names none, but says
// which chain it indexes with which features.
func TestVersionOfAnIngestProcess(t *testing.T) {
	sc := testchain.BuildDefault()
	srv := testchain.NewServer(sc.Chain)
	t.Cleanup(srv.Close)
	cfg := versionConfig(t, srv.URL(), filepath.Join(t.TempDir(), "db"))
	cfg.Node.Role = config.RoleIngest
	app, err := NewApp(cfg, zap.NewNop(), false, "")
	require.NoError(t, err)
	defer app.Shutdown()

	got, _ := versionOf(t, app, "/version")
	assert.Equal(t, "evm", got.ChainProfile)
	assert.Equal(t, activeFeatures(app), got.EnabledFeatures)
	assert.Empty(t, got.ProtocolVersions)
	assert.Empty(t, got.OpenRPCVersion)
	assert.Empty(t, got.GraphQLSchemaHash)
}

// TestVersionInDeclaredMode: no JSON-RPC is served, so no protocol is named.
func TestVersionInDeclaredMode(t *testing.T) {
	sc := testchain.BuildReceipts()
	srv := testchain.NewServer(sc.Chain)
	t.Cleanup(srv.Close)
	cfg := versionConfig(t, srv.URL(), filepath.Join(t.TempDir(), "db"))
	declaredMode(cfg)
	require.NoError(t, cfg.SetFeatureSettings(records.Name, receiptsSpec(sc)))
	on := true
	section := cfg.Features[records.Name]
	section.Enabled = &on
	cfg.Features[records.Name] = section
	app, err := NewApp(cfg, zap.NewNop(), false, "")
	require.NoError(t, err)
	defer app.Shutdown()

	got, _ := versionOf(t, app, "/version")
	assert.Equal(t, "evm", got.ChainProfile)
	assert.Equal(t, []string{records.Name}, got.EnabledFeatures)
	assert.Empty(t, got.ProtocolVersions)
	assert.Empty(t, got.DefaultProtocolVersion)
	assert.Len(t, got.GraphQLSchemaHash, 64, "the extensions' schema")
}

// TestVersionOfMultiChain: each chain names its own profile and features.
func TestVersionOfMultiChain(t *testing.T) {
	evm, snet := testchain.BuildDefault(), testchain.BuildStableNet()
	evmSrv, snetSrv := testchain.NewServer(evm.Chain), testchain.NewServer(snet.Chain)
	t.Cleanup(evmSrv.Close)
	t.Cleanup(snetSrv.Close)
	cfg := multiChainConfig(t, filepath.Join(t.TempDir(), "db"),
		chainEntry("evm", evmSrv.URL()), chainEntry("stablenet", snetSrv.URL()))
	app, err := NewApp(cfg, zap.NewNop(), false, "")
	require.NoError(t, err)
	ctx, stop := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- app.Run(ctx) }()
	defer func() { stop(); <-done; app.Shutdown() }()

	for id, head := range map[string]uint64{"evm": evm.Chain.Head(), "stablenet": snet.Chain.Head()} {
		require.Eventually(t, func() bool {
			ci, err := app.multichain.manager.GetChain(id)
			if err != nil {
				return false
			}
			h, ok := ci.IndexedHeight(ctx)
			return ok && h == head
		}, time.Minute, 20*time.Millisecond, "chain %s indexed to its head", id)
	}

	root, _ := versionOf(t, app, "/version")
	assert.Empty(t, root.ChainProfile)
	assert.Nil(t, root.EnabledFeatures)
	assert.Empty(t, root.GraphQLSchemaHash)

	evmGot, _ := versionOf(t, app, "/chains/evm/version")
	snetGot, _ := versionOf(t, app, "/chains/stablenet/version")
	assert.Equal(t, "evm", evmGot.ChainProfile)
	assert.Equal(t, "stablenet", snetGot.ChainProfile)
	assert.Contains(t, snetGot.EnabledFeatures, "stablenet.wbft")
	assert.NotContains(t, evmGot.EnabledFeatures, "stablenet.wbft")
	assert.Len(t, evmGot.GraphQLSchemaHash, 64)
	assert.Len(t, snetGot.GraphQLSchemaHash, 64)
}

// TestStoredFeatures: a process that runs no feature names the ones the
// database records as active.
func TestStoredFeatures(t *testing.T) {
	sc := testchain.BuildDefault()
	srv := testchain.NewServer(sc.Chain)
	t.Cleanup(srv.Close)
	cfg := versionConfig(t, srv.URL(), filepath.Join(t.TempDir(), "db"))
	cfg.API.Enabled = false
	app, err := NewApp(cfg, zap.NewNop(), false, "")
	require.NoError(t, err)
	defer app.Shutdown()

	ctx := context.Background()
	states := app.storage.(port.FeatureStateStore)
	got, err := storedFeatures(ctx, states)
	require.NoError(t, err)
	assert.Equal(t, activeFeatures(app), got)

	require.NoError(t, states.SetFeatureState(ctx, records.Name+"/a", port.FeatureState{Active: true}))
	require.NoError(t, states.SetFeatureState(ctx, records.Name+"/b", port.FeatureState{Active: true}))
	require.NoError(t, states.SetFeatureState(ctx, "address.index", port.FeatureState{Through: 3}))
	got, err = storedFeatures(ctx, states)
	require.NoError(t, err)
	assert.Contains(t, got, records.Name, "parts name their feature")
	assert.NotContains(t, got, "address.index", "a disabled feature")
	assert.Equal(t, 1, len(got)-len(slices.DeleteFunc(slices.Clone(got), func(n string) bool { return n == records.Name })), "once")

	none, err := storedFeatures(ctx, noStates{})
	require.NoError(t, err)
	assert.Nil(t, none, "a database that records no feature tells nothing")
	_, err = storedFeatures(ctx, noStates{err: assert.AnError})
	assert.ErrorIs(t, err, assert.AnError)
}

type noStates struct {
	port.FeatureStateStore
	err error
}

func (n noStates) FeatureStates(context.Context) (map[string]port.FeatureState, error) {
	return nil, n.err
}

// countingStates counts the reads of the feature states.
type countingStates struct {
	storage.Storage
	reads int
}

func (s *countingStates) FeatureStates(context.Context) (map[string]port.FeatureState, error) {
	s.reads++
	return map[string]port.FeatureState{"address.index": {Active: true}}, nil
}

func (s *countingStates) SetFeatureState(context.Context, string, port.FeatureState) error {
	return nil
}

// TestAPIProcessReusesItsRead: requests close together share one read.
func TestAPIProcessReusesItsRead(t *testing.T) {
	store := &countingStates{}
	a := &App{storage: store, logger: zap.NewNop()}
	d := a.chainDescription()
	for range 3 {
		assert.Equal(t, []string{"address.index"}, d.Features(context.Background()))
	}
	assert.Equal(t, 1, store.reads)

	// An API process serves the order books, which no record names.
	a.services.add(feature.NamedService{Name: orderbook.Name, Service: &orderbook.Runner{}})
	assert.Equal(t, []string{"address.index", orderbook.Name}, a.chainDescription().Features(context.Background()))
}

// TestVersionNamesAFeatureWithoutABlockHandler: dex.orderbook handles no
// block and is enabled like any other feature.
func TestVersionNamesAFeatureWithoutABlockHandler(t *testing.T) {
	sc := testchain.BuildDEX()
	srv := testchain.NewServer(sc.Chain)
	t.Cleanup(srv.Close)
	cfg := versionConfig(t, srv.URL(), filepath.Join(t.TempDir(), "db"))
	on := true
	for _, name := range []string{dex.PoolsName, orderbook.Name} {
		cfg.Features[name] = config.FeatureConfig{Enabled: &on}
	}
	require.NoError(t, cfg.SetFeatureSettings(dex.PoolsName, dex.Settings{Venues: []dex.Venue{
		{Type: string(port.DexUniswapV2), Factory: sc.V2Factory.Hex()},
	}}))
	app, err := NewApp(cfg, zap.NewNop(), false, "")
	require.NoError(t, err)
	defer app.Shutdown()

	got, _ := versionOf(t, app, "/version")
	assert.Contains(t, got.EnabledFeatures, dex.PoolsName)
	assert.Contains(t, got.EnabledFeatures, orderbook.Name)
}
