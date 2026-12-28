package app

import (
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/internal/config"
	"github.com/0xmhha/indexer-go/internal/opsguard"
	"github.com/0xmhha/indexer-go/pkg/testchain"
)

// The bootstrap steps of each mode, in the order newApp runs them. A change
// here is a change of the startup order and needs its own review.
var (
	wantIngestSteps = []string{
		"operations", "mode", "rpc_archive", "storage", "event_bus",
		"notifications", "client", "notification_chain", "connection",
		"known_tokens", "storage_complete", "fetcher", "notification_stream",
		"order_book", "records", "attach_progress", "api_server",
	}
	wantAPISteps = []string{
		"operations", "mode", "storage", "event_bus", "notifications",
		"client", "connection", "known_tokens", "genesis_resolver", "change_stream",
		"order_book", "records", "attach_progress", "api_server",
	}
	wantMultiChainSteps = []string{"operations", "mode", "multichain", "api_server"}
)

// newTracedApp runs newApp with a bootstrap trace and returns the steps it
// started.
func newTracedApp(t *testing.T, cfg *config.Config, opts StartOptions) ([]string, *App, error) {
	t.Helper()
	var steps []string
	opts.bootstrapTrace = func(step string) { steps = append(steps, step) }
	a, err := newApp(cfg, zap.NewNop(), opts)
	if a != nil {
		t.Cleanup(a.Shutdown)
	}
	return steps, a, err
}

// singleChainConfig is a single-chain configuration of role reading the
// test chain at endpoint into the test database dir.
func singleChainConfig(t *testing.T, endpoint, dir, role string) *config.Config {
	t.Helper()
	cfg := config.NewConfig()
	cfg.RPC.Endpoint = endpoint
	cfg.RPC.Timeout = 5 * time.Second
	setTestDatabase(t, cfg, dir)
	cfg.Node.Role = role
	cfg.API.Enabled = false
	enableTestChainFeatures(cfg)
	return cfg
}

// closedEndpoint is a loopback HTTP endpoint nothing listens on.
func closedEndpoint(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	addr := l.Addr().String()
	require.NoError(t, l.Close())
	return "http://" + addr
}

// failOperations makes the operations step fail: capacity monitoring
// without a halt file.
func failOperations(cfg *config.Config) {
	cfg.Operations.Capacity = &opsguard.CapacityConfig{}
}

// TestBootstrapStepsIngestRole pins the steps an indexing process (role
// ingest or all) starts, and that a failing step is the last one started.
func TestBootstrapStepsIngestRole(t *testing.T) {
	sc := testchain.BuildDefault()
	srv := testchain.NewServer(sc.Chain)
	t.Cleanup(srv.Close)

	for _, role := range []string{config.RoleIngest, config.RoleAll} {
		t.Run(role, func(t *testing.T) {
			cfg := singleChainConfig(t, srv.URL(), filepath.Join(t.TempDir(), "db"), role)
			steps, a, err := newTracedApp(t, cfg, StartOptions{})
			require.NoError(t, err)
			require.NotNil(t, a.fetcher)
			require.Equal(t, wantIngestSteps, steps)
		})
	}

	cases := []struct {
		name   string
		change func(t *testing.T, cfg *config.Config)
		last   string
		err    string
	}{
		{"operations", func(_ *testing.T, cfg *config.Config) { failOperations(cfg) }, "operations", "halt_file"},
		{"storage", func(t *testing.T, cfg *config.Config) {
			// A Pebble database path that is a file cannot be opened.
			file := filepath.Join(t.TempDir(), "file")
			require.NoError(t, os.WriteFile(file, nil, 0o600))
			cfg.Database = config.DatabaseConfig{Path: file}
		}, "storage", "failed to create storage"},
		{"client", func(t *testing.T, cfg *config.Config) {
			cfg.RPC.Endpoint = closedEndpoint(t)
		}, "client", "failed to create Ethereum client"},
		{"fetcher", func(t *testing.T, cfg *config.Config) {
			cfg.Source.EraDir = filepath.Join(t.TempDir(), "missing")
		}, "fetcher", "open era1 archives"},
	}
	for _, tc := range cases {
		t.Run("fails at "+tc.name, func(t *testing.T) {
			cfg := singleChainConfig(t, srv.URL(), filepath.Join(t.TempDir(), "db"), config.RoleIngest)
			tc.change(t, cfg)
			steps, a, err := newTracedApp(t, cfg, StartOptions{})
			require.ErrorContains(t, err, tc.err)
			require.Nil(t, a)
			require.Equal(t, stepsThrough(t, wantIngestSteps, tc.last), steps)
		})
	}
}

// TestBootstrapStepsAPIRole pins the steps an API process starts. Its
// database must be PostgreSQL that an indexing process migrated; without
// one only the failing storage step is checked.
func TestBootstrapStepsAPIRole(t *testing.T) {
	sc := testchain.BuildDefault()
	srv := testchain.NewServer(sc.Chain)
	t.Cleanup(srv.Close)

	t.Run("fails at operations", func(t *testing.T) {
		cfg := singleChainConfig(t, srv.URL(), filepath.Join(t.TempDir(), "db"), config.RoleAPI)
		failOperations(cfg)
		steps, a, err := newTracedApp(t, cfg, StartOptions{})
		require.ErrorContains(t, err, "halt_file")
		require.Nil(t, a)
		require.Equal(t, stepsThrough(t, wantAPISteps, "operations"), steps)
	})
	t.Run("fails at storage", func(t *testing.T) {
		// A read-only process needs PostgreSQL; Pebble refuses to open.
		cfg := singleChainConfig(t, srv.URL(), filepath.Join(t.TempDir(), "db"), config.RoleAPI)
		cfg.Database = config.DatabaseConfig{Path: filepath.Join(t.TempDir(), "db")}
		steps, a, err := newTracedApp(t, cfg, StartOptions{})
		require.ErrorContains(t, err, "failed to create storage")
		require.Nil(t, a)
		require.Equal(t, stepsThrough(t, wantAPISteps, "storage"), steps)
	})
	t.Run("serves", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), "db")
		ingest, err := NewApp(roleConfig(t, srv.URL(), dir, config.RoleIngest, "ingest"), zap.NewNop(), false, "")
		require.NoError(t, err)
		t.Cleanup(ingest.Shutdown)

		steps, a, err := newTracedApp(t, roleConfig(t, srv.URL(), dir, config.RoleAPI, "api"), StartOptions{})
		require.NoError(t, err)
		require.Nil(t, a.fetcher)
		require.Equal(t, wantAPISteps, steps)

		cfg := roleConfig(t, closedEndpoint(t), dir, config.RoleAPI, "api-unreachable")
		steps, a, err = newTracedApp(t, cfg, StartOptions{})
		require.ErrorContains(t, err, "failed to create Ethereum client")
		require.Nil(t, a)
		require.Equal(t, stepsThrough(t, wantAPISteps, "client"), steps)

		// Without a chain profile it could not tell the chain's native coin
		// contract from a token, nor check that the binary serves the chain.
		unknown := testchain.NewServer(sc.Chain)
		t.Cleanup(unknown.Close)
		unknown.DisableMethod("web3_clientVersion")
		steps, a, err = newTracedApp(t, roleConfig(t, unknown.URL(), dir, config.RoleAPI, "api-no-profile"), StartOptions{})
		require.ErrorContains(t, err, "detect chain profile")
		require.Nil(t, a)
		require.Equal(t, stepsThrough(t, wantAPISteps, "known_tokens"), steps)

		cfg = roleConfig(t, unknown.URL(), dir, config.RoleAPI, "api-named-profile")
		named, err := NewApp(cfg, zap.NewNop(), false, "evm")
		require.NoError(t, err, "a named profile needs no detection; the binaries check the node's chain besides (StartOptions.CheckChain)")
		named.Shutdown()
	})
}

// TestBootstrapStepsMultiChainRole pins the steps of multichain mode: the
// chains' own Apps start when the manager runs, not in newApp.
func TestBootstrapStepsMultiChainRole(t *testing.T) {
	sc := testchain.BuildDefault()
	srv := testchain.NewServer(sc.Chain)
	t.Cleanup(srv.Close)

	multi := func(t *testing.T) *config.Config {
		cfg := multiChainConfig(t, t.TempDir(), chainEntry("one", srv.URL()), chainEntry("two", srv.URL()))
		cfg.API.Enabled = false
		return cfg
	}
	t.Run("starts", func(t *testing.T) {
		steps, a, err := newTracedApp(t, multi(t), StartOptions{})
		require.NoError(t, err)
		require.NotNil(t, a.multichain)
		require.Equal(t, wantMultiChainSteps, steps)
	})
	t.Run("before the api role", func(t *testing.T) {
		// Validation refuses node.role api in multichain mode; newApp does
		// not validate, so the mode order decides: multichain comes first.
		cfg := multi(t)
		cfg.Node.Role = config.RoleAPI
		steps, a, err := newTracedApp(t, cfg, StartOptions{})
		require.NoError(t, err)
		require.NotNil(t, a.multichain)
		require.Equal(t, wantMultiChainSteps, steps)
	})
	t.Run("fails at operations", func(t *testing.T) {
		cfg := multi(t)
		failOperations(cfg)
		steps, a, err := newTracedApp(t, cfg, StartOptions{})
		require.ErrorContains(t, err, "halt_file")
		require.Nil(t, a)
		require.Equal(t, stepsThrough(t, wantMultiChainSteps, "operations"), steps)
	})
	t.Run("fails at multichain", func(t *testing.T) {
		cfg := multi(t)
		cfg.MultiChain.Chains[1].ID = cfg.MultiChain.Chains[0].ID
		steps, a, err := newTracedApp(t, cfg, StartOptions{})
		require.ErrorContains(t, err, "failed to initialize multi-chain manager")
		require.Nil(t, a)
		require.Equal(t, stepsThrough(t, wantMultiChainSteps, "multichain"), steps)
	})
}

// stepsThrough returns steps up to and including last.
func stepsThrough(t *testing.T, steps []string, last string) []string {
	t.Helper()
	for i, s := range steps {
		if s == last {
			return steps[:i+1]
		}
	}
	t.Fatalf("no step %q in %v", last, steps)
	return nil
}
