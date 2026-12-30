package app

import (
	"context"
	"errors"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ethereum/go-ethereum"
	"github.com/ethereum/go-ethereum/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/internal/config"
	"github.com/0xmhha/indexer-go/internal/rpcproxy"
	"github.com/0xmhha/indexer-go/pkg/chains"
	"github.com/0xmhha/indexer-go/pkg/feature"
	"github.com/0xmhha/indexer-go/pkg/testchain"
)

// Two features of this test binary that are only a service, off unless a
// test turns them on. They start after dex.orderbook (features start in name
// order).
const (
	probeName   = "test.probe"
	failingName = "test.probefail"
)

var errProbe = errors.New("probe start failed")

// probe is what the probe services saw. Tests that enable them are not
// parallel.
var probe struct {
	defaultOn atomic.Bool
	deps      feature.ServiceDeps
	closed    []string
}

type probeFeature struct{ name string }

func (f probeFeature) Name() string     { return f.name }
func (probeFeature) Requires() []string { return nil }
func (probeFeature) ServiceOnly() bool  { return true }
func (f probeFeature) DefaultOn() bool  { return f.name == probeName && probe.defaultOn.Load() }
func (f probeFeature) Register(r feature.Registrar) error {
	r.(feature.ServiceRegistrar).OnService(probeService(f))
	return nil
}

type probeService struct{ name string }

func (s probeService) Start(_ context.Context, d feature.ServiceDeps) error {
	if s.name == failingName {
		return errProbe
	}
	probe.deps = d
	return nil
}

func (s probeService) Close() { probe.closed = append(probe.closed, s.name) }

func init() {
	feature.Register(probeFeature{probeName})
	feature.Register(probeFeature{failingName})
}

func enableProbe(cfg *config.Config, name string, enabled bool) {
	if cfg.Features == nil {
		cfg.Features = map[string]config.FeatureConfig{}
	}
	cfg.Features[name] = config.FeatureConfig{Enabled: &enabled}
}

func serviceNames(services []feature.NamedService) []string {
	var out []string
	for _, s := range services {
		out = append(out, s.Name)
	}
	return out
}

type featuringProfile struct{ chains.Profile }

func (featuringProfile) Features() []string { return []string{probeName} }

// TestServicesWithoutPipeline: a process without a pipeline starts the
// services the same defaults and overrides enable as one with a pipeline.
func TestServicesWithoutPipeline(t *testing.T) {
	t.Cleanup(func() { probe.defaultOn.Store(false) })
	names := func(a *App) []string {
		got, err := a.featureServices()
		require.NoError(t, err)
		return serviceNames(got)
	}
	newApp := func() *App { return &App{config: config.NewConfig(), logger: zap.NewNop()} }

	assert.NotContains(t, names(newApp()), probeName)

	a := newApp()
	a.profile = featuringProfile{}
	assert.Contains(t, names(a), probeName, "a default of the chain profile")

	probe.defaultOn.Store(true)
	assert.Contains(t, names(newApp()), probeName, "on by default")

	a = newApp()
	enableProbe(a.config, probeName, false)
	assert.NotContains(t, names(a), probeName, "turned off")

	a = newApp()
	enableProbe(a.config, "test.unknown", true)
	assert.Contains(t, names(a), probeName, "an unknown name is not refused here")
}

// TestFailedServiceStart: the services started before one that fails are
// closed and nothing of them is left.
func TestFailedServiceStart(t *testing.T) {
	probe.closed = nil
	sc := testchain.BuildDEX()
	srv := testchain.NewServer(sc.Chain)
	t.Cleanup(srv.Close)
	cfg := singleChainConfig(t, srv.URL(), filepath.Join(t.TempDir(), "db"), config.RoleAll)
	enableOrderBooks(t, cfg, sc)
	enableProbe(cfg, probeName, true)
	enableProbe(cfg, failingName, true)

	rec, _, err := newReleaseTracedApp(t, cfg)
	require.Error(t, err)
	assert.Equal(t, errProbe.Error(), err.Error())
	assert.Equal(t, []string{probeName}, probe.closed, "the started one is closed, the failed one is not")
	assert.True(t, slices.Contains(rec.steps, stepOrderBook), "%v", rec.steps)
	require.Eventually(t, func() bool {
		stacks := make([]byte, 1<<20)
		return !strings.Contains(string(stacks[:runtime.Stack(stacks, true)]), "features/dex/orderbook.(*")
	}, 5*time.Second, 10*time.Millisecond, "the order books are stopped")
}

// TestServiceNodeErrorsArePublic: a service reads the node through errors a
// client may see.
func TestServiceNodeErrorsArePublic(t *testing.T) {
	srv := testchain.NewServer(testchain.BuildDefault().Chain)
	cfg := singleChainConfig(t, srv.URL(), filepath.Join(t.TempDir(), "db"), config.RoleAll)
	enableProbe(cfg, probeName, true)
	app, err := NewApp(cfg, zap.NewNop(), false, "")
	require.NoError(t, err)
	defer app.Shutdown()

	address := strings.TrimPrefix(srv.URL(), "http://")
	srv.Close()
	ctx := context.Background()
	_, callErr := probe.deps.Contracts.CallContract(ctx, ethereum.CallMsg{To: &common.Address{1}}, nil)
	_, codeErr := probe.deps.Contracts.CodeAt(ctx, common.Address{1}, nil)
	for _, err := range []error{callErr, codeErr} {
		var public *rpcproxy.NodeError
		require.ErrorAs(t, err, &public)
		assert.NotContains(t, err.Error(), address)
	}
}
