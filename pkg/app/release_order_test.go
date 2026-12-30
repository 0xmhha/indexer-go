package app

import (
	"math/big"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/internal/config"
	"github.com/0xmhha/indexer-go/internal/features/dex"
	"github.com/0xmhha/indexer-go/internal/features/dex/orderbook"
	"github.com/0xmhha/indexer-go/pkg/core/port"
	"github.com/0xmhha/indexer-go/pkg/testchain"
)

// releaseRecorder collects the release steps an App's release trace
// reports, in order.
type releaseRecorder struct {
	mu    sync.Mutex
	steps []string
}

func (r *releaseRecorder) record(step string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.steps = append(r.steps, step)
}

// take returns the steps recorded so far and forgets them.
func (r *releaseRecorder) take() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	steps := r.steps
	r.steps = nil
	return steps
}

// newReleaseTracedApp runs newApp with a release trace. A failed start has
// already released what it opened when this returns.
func newReleaseTracedApp(t *testing.T, cfg *config.Config) (*releaseRecorder, *App, error) {
	t.Helper()
	rec := &releaseRecorder{}
	a, err := newApp(cfg, zap.NewNop(), StartOptions{releaseTrace: rec.record})
	return rec, a, err
}

// requireContractOrder checks that steps follow the release order
// releaseSteps defines.
func requireContractOrder(t *testing.T, steps []string) {
	t.Helper()
	var order []string
	for _, step := range (&App{}).releaseSteps() {
		order = append(order, step.name)
	}
	last := -1
	for _, step := range steps {
		i := slices.Index(order, step)
		require.Greater(t, i, last, "step %q out of the release order in %v", step, steps)
		last = i
	}
}

// requireShutdownOrder shuts a down and checks the steps it released, then
// that a second Shutdown releases only what stays open after the first.
func requireShutdownOrder(t *testing.T, rec *releaseRecorder, a *App, want, again []string) {
	t.Helper()
	require.Empty(t, rec.take(), "nothing is released before Shutdown")
	a.Shutdown()
	got := rec.take()
	requireContractOrder(t, got)
	require.Equal(t, want, got)
	a.Shutdown()
	require.Equal(t, again, rec.take())
}

// The release steps an App has something to release in after a successful
// start, by mode. Shutdown runs them in this order; a change is a change of
// the shutdown order and needs its own review.
var (
	wantReleaseIngest = []string{stepDetach, stepFetcher, stepEventBus, stepStorage, stepClient}
	wantReleaseAll    = []string{
		stepNotifications, stepAPIServer, stepRPCProxy, stepVerifier, stepDetach,
		stepFetcher, stepEventBus, stepStorage, stepClient,
	}
	wantReleaseRecorded = []string{
		stepOperations, stepDetach, stepFetcher, stepEventBus, stepStorage,
		stepClient, stepRPCArchive,
	}
	wantReleaseEra = []string{
		stepDetach, stepFetcher, stepEventBus, stepStorage, stepClient, stepEraSource,
	}
	wantReleaseOrderBook = []string{
		stepOrderBook, stepDetach, stepFetcher, stepEventBus, stepStorage, stepClient,
	}
	wantReleaseMultiChain = []string{stepAPIServer, stepMultichain}
	wantReleaseManaged    = []string{stepManagedFeed, stepDetach, stepFetcher, stepEventBus, stepStorage, stepClient}
	wantReleaseAPI        = []string{stepDetach, stepEventBus, stepStorage, stepClient}
	wantReleaseExecution  = []string{stepExecutionFeed, stepDetach, stepFetcher, stepEventBus, stepStorage, stepClient}

	// A second Shutdown finds again what the first does not forget. The RPC
	// archive, the era source and the order books are forgotten once
	// released.
	wantReleaseAgain = func(first []string) []string {
		return slices.DeleteFunc(slices.Clone(first), func(s string) bool {
			return s == stepRPCArchive || s == stepEraSource || s == stepOrderBook
		})
	}
)

// TestShutdownReleaseOrderByMode pins the steps Shutdown releases after a
// successful start of each mode, in the order it releases them.
func TestShutdownReleaseOrderByMode(t *testing.T) {
	sc := testchain.BuildDefault()
	srv := testchain.NewServer(sc.Chain)
	t.Cleanup(srv.Close)

	t.Run("ingest", func(t *testing.T) {
		cfg := singleChainConfig(t, srv.URL(), filepath.Join(t.TempDir(), "db"), config.RoleIngest)
		rec, a, err := newReleaseTracedApp(t, cfg)
		require.NoError(t, err)
		requireShutdownOrder(t, rec, a, wantReleaseIngest, wantReleaseAgain(wantReleaseIngest))
	})
	t.Run("all with api, notifications and verifier", func(t *testing.T) {
		cfg := singleChainConfig(t, srv.URL(), filepath.Join(t.TempDir(), "db"), config.RoleAll)
		cfg.API.Enabled = true
		cfg.API.Host = "127.0.0.1"
		cfg.API.Port = freeAPIPort(t)
		cfg.Notifications.Enabled = true
		cfg.Verifier.Enabled = true
		cfg.Verifier.AutoDownload = false
		cfg.Verifier.SolcBinDir = t.TempDir()
		cfg.Verifier.SolcCacheDir = t.TempDir()
		rec, a, err := newReleaseTracedApp(t, cfg)
		require.NoError(t, err)
		requireShutdownOrder(t, rec, a, wantReleaseAll, wantReleaseAgain(wantReleaseAll))
	})
	t.Run("recording with operations", func(t *testing.T) {
		cfg := singleChainConfig(t, srv.URL(), filepath.Join(t.TempDir(), "db"), config.RoleIngest)
		cfg.RPC.RecordDir = t.TempDir()
		cfg.Operations = operationsConfig(t.TempDir())
		rec, a, err := newReleaseTracedApp(t, cfg)
		require.NoError(t, err)
		requireShutdownOrder(t, rec, a, wantReleaseRecorded, wantReleaseAgain(wantReleaseRecorded))
	})
	t.Run("era archives", func(t *testing.T) {
		eraDir := t.TempDir()
		require.NoError(t, sc.Chain.WriteEra1(filepath.Join(eraDir, "test-00000-00000000.era1"), 0, sc.Chain.Head()/2))
		cfg := eraConfig(t, srv.URL(), eraDir, filepath.Join(t.TempDir(), "db"))
		rec, a, err := newReleaseTracedApp(t, cfg)
		require.NoError(t, err)
		requireShutdownOrder(t, rec, a, wantReleaseEra, wantReleaseAgain(wantReleaseEra))
	})
	t.Run("order books", func(t *testing.T) {
		dsc := testchain.BuildDEX()
		answerDEXState(dsc, big.NewInt(19804))
		dsrv := testchain.NewServer(dsc.Chain)
		t.Cleanup(dsrv.Close)
		cfg := config.NewConfig()
		cfg.RPC.Endpoint = dsrv.URL()
		cfg.RPC.Timeout = 5 * time.Second
		setTestDatabase(t, cfg, filepath.Join(t.TempDir(), "db"))
		cfg.API.Enabled = false
		on := true
		cfg.Features = map[string]config.FeatureConfig{
			dex.PoolsName: {Enabled: &on}, dex.TradesName: {Enabled: &on}, orderbook.Name: {Enabled: &on},
		}
		require.NoError(t, cfg.SetFeatureSettings(dex.PoolsName, dex.Settings{Venues: []dex.Venue{
			{Type: string(port.DexPerpOrderBook), Engine: dsc.Engine.Hex(), OrderManager: dsc.OrderManager.Hex()},
		}}))
		require.NoError(t, cfg.SetFeatureSettings(orderbook.Name, orderbook.Settings{StepBps: 100, Levels: 5, ReconcileInterval: "0"}))
		rec, a, err := newReleaseTracedApp(t, cfg)
		require.NoError(t, err)
		require.NotNil(t, orderBooks(a))
		requireShutdownOrder(t, rec, a, wantReleaseOrderBook, wantReleaseAgain(wantReleaseOrderBook))
	})
	t.Run("multichain", func(t *testing.T) {
		cfg := multiChainConfig(t, t.TempDir(), chainEntry("one", srv.URL()), chainEntry("two", srv.URL()))
		rec, a, err := newReleaseTracedApp(t, cfg)
		require.NoError(t, err)
		requireShutdownOrder(t, rec, a, wantReleaseMultiChain, wantReleaseAgain(wantReleaseMultiChain))
	})
	t.Run("managed feed", func(t *testing.T) {
		cfg, _, _ := feedAppConfig(t)
		rec, a, err := newReleaseTracedApp(t, cfg)
		require.NoError(t, err)
		requireShutdownOrder(t, rec, a, wantReleaseManaged, wantReleaseAgain(wantReleaseManaged))
	})
	t.Run("api", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), "db")
		ingest, err := NewApp(roleConfig(t, srv.URL(), dir, config.RoleIngest, "ingest"), zap.NewNop(), false, "")
		require.NoError(t, err)
		t.Cleanup(ingest.Shutdown)
		rec, a, err := newReleaseTracedApp(t, roleConfig(t, srv.URL(), dir, config.RoleAPI, "api"))
		require.NoError(t, err)
		requireShutdownOrder(t, rec, a, wantReleaseAPI, wantReleaseAgain(wantReleaseAPI))
	})
	t.Run("execution feed", func(t *testing.T) {
		if !testOnPostgres() {
			t.Skip("execution mode needs PostgreSQL")
		}
		f := loadExecutionFrozen(t, "wbft-native")
		s, cfg := preparedExecutionDB(t, f)
		require.NoError(t, s.Close())
		_, rpc := fixtureRPC(t, f)
		cfg.RPC.Endpoint = rpc.URL
		cfg.RPC.CoalesceReads = false
		ipc, err := os.MkdirTemp("", "release-ipc-")
		require.NoError(t, err)
		t.Cleanup(func() { require.NoError(t, os.RemoveAll(ipc)) })
		cfg.Source.Execution.Socket = filepath.Join(ipc, "feed.sock")
		no := false
		cfg.Features = map[string]config.FeatureConfig{"token.metadata": {Enabled: &no}}
		rec := &releaseRecorder{}
		a, err := newApp(cfg, zap.NewNop(), StartOptions{Adapter: "stablenet", releaseTrace: rec.record})
		require.NoError(t, err)
		require.NotNil(t, a.executionFeed)
		requireShutdownOrder(t, rec, a, wantReleaseExecution, wantReleaseAgain(wantReleaseExecution))
	})
}

// TestFailedStartReleaseOrder pins the steps a failed start releases at
// several failure points: what the start opened before it failed, in the
// order Shutdown releases it.
func TestFailedStartReleaseOrder(t *testing.T) {
	sc := testchain.BuildDefault()
	srv := testchain.NewServer(sc.Chain)
	t.Cleanup(srv.Close)

	single := func(t *testing.T, role string) *config.Config {
		return singleChainConfig(t, srv.URL(), filepath.Join(t.TempDir(), "db"), role)
	}
	fileDatabase := func(t *testing.T, cfg *config.Config) {
		// A Pebble database path that is a file cannot be opened.
		file := filepath.Join(t.TempDir(), "file")
		require.NoError(t, os.WriteFile(file, nil, 0o600))
		cfg.Database = config.DatabaseConfig{Path: file}
	}
	cases := []struct {
		name   string
		config func(t *testing.T) *config.Config
		err    string
		want   []string
	}{
		{"operations", func(t *testing.T) *config.Config {
			cfg := single(t, config.RoleIngest)
			failOperations(cfg)
			return cfg
		}, "halt_file", nil},
		{"storage", func(t *testing.T) *config.Config {
			cfg := single(t, config.RoleIngest)
			fileDatabase(t, cfg)
			return cfg
		}, "failed to create storage", nil},
		{"storage after operations and recording", func(t *testing.T) *config.Config {
			cfg := single(t, config.RoleIngest)
			cfg.Operations = operationsConfig(t.TempDir())
			cfg.RPC.RecordDir = t.TempDir()
			fileDatabase(t, cfg)
			return cfg
		}, "failed to create storage", []string{stepOperations, stepRPCArchive}},
		{"storage with observation only", func(t *testing.T) *config.Config {
			// Observation without capacity monitoring: the App owns the
			// observation runtime, and nothing else opens the operations
			// step. The store is a PostgreSQL server nothing listens on.
			cfg := appObservationConfig()
			cfg.RPC.Endpoint = srv.URL()
			cfg.API.Enabled = false
			cfg.Database.Path = filepath.Join(t.TempDir(), "db")
			cfg.Database.Postgres.DSN = "postgres://indexer@" + strings.TrimPrefix(closedEndpoint(t), "http://") + "/indexer?sslmode=disable&connect_timeout=1"
			cfg.Database.Postgres.Schema = "release_observation"
			return cfg
		}, "failed to create storage", []string{stepOperations}},
		{"client", func(t *testing.T) *config.Config {
			cfg := single(t, config.RoleIngest)
			cfg.RPC.Endpoint = closedEndpoint(t)
			cfg.Notifications.Enabled = true
			return cfg
		}, "failed to create Ethereum client", []string{stepNotifications, stepDetach, stepEventBus, stepStorage}},
		{"fetcher", func(t *testing.T) *config.Config {
			cfg := single(t, config.RoleIngest)
			cfg.Source.EraDir = filepath.Join(t.TempDir(), "missing")
			return cfg
		}, "open era1 archives", []string{stepDetach, stepFetcher, stepEventBus, stepStorage, stepClient}},
		{"api server", func(t *testing.T) *config.Config {
			cfg := single(t, config.RoleAll)
			cfg.API.Enabled = true
			// Valid for the application's own checks, refused by the API server's.
			cfg.API.Port = 0
			return cfg
		}, "failed to create API server", []string{stepRPCProxy, stepDetach, stepFetcher, stepEventBus, stepStorage, stepClient}},
		{"multichain", func(t *testing.T) *config.Config {
			cfg := multiChainConfig(t, t.TempDir(), chainEntry("one", srv.URL()), chainEntry("two", srv.URL()))
			cfg.MultiChain.Chains[1].ID = cfg.MultiChain.Chains[0].ID
			return cfg
		}, "failed to initialize multi-chain manager", nil},
		{"multichain api server", func(t *testing.T) *config.Config {
			cfg := multiChainConfig(t, t.TempDir(), chainEntry("one", srv.URL()))
			cfg.API.Port = 0
			return cfg
		}, "failed to create API server", []string{stepMultichain}},
		{"managed feed", func(t *testing.T) *config.Config {
			cfg, _, _ := feedAppConfig(t)
			cfg.Source.Feed.KeyFile = filepath.Join(t.TempDir(), "missing.key")
			return cfg
		}, "missing.key", []string{stepDetach, stepEventBus, stepStorage, stepClient}},
	}
	for _, tc := range cases {
		t.Run("fails at "+tc.name, func(t *testing.T) {
			rec, a, err := newReleaseTracedApp(t, tc.config(t))
			require.ErrorContains(t, err, tc.err)
			require.Nil(t, a)
			got := rec.take()
			requireContractOrder(t, got)
			require.Equal(t, tc.want, got)
		})
	}
}

// TestFailedStartReleasesAPIProcess: a failed start of an API process
// releases the store and the event bus it opened.
func TestFailedStartReleasesAPIProcess(t *testing.T) {
	sc := testchain.BuildDefault()
	srv := testchain.NewServer(sc.Chain)
	t.Cleanup(srv.Close)
	dir := filepath.Join(t.TempDir(), "db")
	ingest, err := NewApp(roleConfig(t, srv.URL(), dir, config.RoleIngest, "ingest"), zap.NewNop(), false, "")
	require.NoError(t, err)
	t.Cleanup(ingest.Shutdown)

	rec, a, err := newReleaseTracedApp(t, roleConfig(t, closedEndpoint(t), dir, config.RoleAPI, "api-unreachable"))
	require.ErrorContains(t, err, "failed to create Ethereum client")
	require.Nil(t, a)
	got := rec.take()
	requireContractOrder(t, got)
	require.Equal(t, []string{stepDetach, stepEventBus, stepStorage}, got)
}
