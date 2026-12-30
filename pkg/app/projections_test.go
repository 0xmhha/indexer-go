package app

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/0xmhha/indexer-go/internal/config"
	"github.com/0xmhha/indexer-go/pkg/core/model"
	"github.com/0xmhha/indexer-go/pkg/core/port"
	"github.com/0xmhha/indexer-go/pkg/projection"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

const testSummaryWorker = "execution.summary.v1"

// The startup refuses an unknown projection name with this text.
func TestProjectionSettingsUnknownName(t *testing.T) {
	cfg, _, _ := feedAppConfig(t)
	cfg.Source.Feed.Projections = []string{testSummaryWorker, "extra.v1"}
	const text = `feed: unsupported independent projection "extra.v1"`
	require.EqualError(t, preflightFeeds(cfg, false), text)

	cfg.MultiChain.Enabled = true
	cfg.MultiChain.Chains = []config.ChainConfig{{ID: "arc", Name: "Arc", Enabled: true, ChainID: 5042002, RPCEndpoint: cfg.RPC.Endpoint, StartHeight: 1, Feed: cfg.Source.Feed}}
	cfg.Source = config.SourceConfig{}
	require.EqualError(t, preflightFeeds(cfg, false), "chain arc: "+text)
}

// There is one task per configured projection, in the order of the settings,
// and each keeps its cursor under the same name and definition.
func TestProjectionTaskOrderAndCursorIdentity(t *testing.T) {
	cfg, _, _ := feedAppConfig(t)
	names := []string{model.SourceSearchWorker, testSummaryWorker, model.SourceLookupWorker}
	cfg.Source.Feed.Projections = names
	a, e := NewApp(cfg, zap.NewNop(), false, "")
	require.NoError(t, e)
	defer a.Shutdown()
	m := a.managedFeed
	require.Len(t, m.extraTasks, len(names))

	profile := sha256.Sum256([]byte(m.program.Profile.ID()))
	definitions := map[string]string{
		testSummaryWorker:        "evm-commitments-summary-v1",
		model.SourceLookupWorker: fmt.Sprintf("source-lookup-v1-%x", profile),
		model.SourceSearchWorker: fmt.Sprintf("source-search-v1-%x", profile),
	}
	started := func(name string) bool {
		_, e := m.store.WorkerEvents(t.Context(), name, 0, 1)
		if errors.Is(e, port.ErrNotFound) {
			return false
		}
		require.NoError(t, e)
		return true
	}
	for i, name := range names {
		require.False(t, started(name), "task %d", i)
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan error, 1)
		go func() { done <- m.extraTasks[i](ctx) }()
		require.Eventually(t, func() bool { return started(name) }, 20*time.Second, 10*time.Millisecond, "task %d must run %s", i, name)
		cancel()
		require.ErrorIs(t, <-done, context.Canceled)
		for _, later := range names[i+1:] {
			require.False(t, started(later), "task %d also started %s", i, later)
		}
		// Another definition under the same name is a conflict.
		_, e := m.store.InitializeWorker(t.Context(), name, definitions[name])
		require.NoError(t, e, name)
	}

	// The descriptors declare the identities the workers use.
	declared := map[string]string{}
	for _, d := range projectionDescriptors() {
		declared[d.Name] = d.Definition(projectionDeps{profile: m.program.Profile})
	}
	require.Equal(t, definitions, declared)
}

// A name is valid in the settings when the registry has it.
func TestProjectionSettingsFollowTheRegistry(t *testing.T) {
	cfg, _, _ := feedAppConfig(t)
	r := projection.New[struct{}]()
	require.NoError(t, r.Register(projection.Descriptor[struct{}]{
		Name:       "extra.v1",
		Definition: func(struct{}) string { return "extra-v1" },
		Run:        func(context.Context, struct{}) error { return nil },
	}))
	cfg.Source.Feed.Projections = []string{"extra.v1"}
	require.NoError(t, preflightFeedsWith(cfg, false, r.Supported))
	cfg.Source.Feed.Projections = []string{testSummaryWorker}
	require.EqualError(t, preflightFeedsWith(cfg, false, r.Supported), `feed: unsupported independent projection "execution.summary.v1"`)
}

// Each projection task takes its own waker of the feed's signal.
func TestProjectionTasksWakeSeparately(t *testing.T) {
	r := projection.New[projectionDeps]()
	var wakers []*projection.Waker
	require.NoError(t, r.Register(projection.Descriptor[projectionDeps]{
		Name:       "probe",
		Definition: func(projectionDeps) string { return "probe" },
		Run: func(_ context.Context, d projectionDeps) error {
			wakers = append(wakers, d.wake)
			return nil
		},
	}))
	var signal projection.Signal
	tasks, e := projectionTasks(r, []string{"probe", "probe"}, projectionDeps{}, &signal)
	require.NoError(t, e)
	require.Len(t, tasks, 2)
	for _, task := range tasks {
		require.NoError(t, task(t.Context()))
	}
	require.NotNil(t, wakers[0])
	require.NotNil(t, wakers[1])
	require.NotSame(t, wakers[0], wakers[1])
	signal.Notify()
	for _, w := range wakers {
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		require.NoError(t, w.Wait(ctx, time.Hour))
		cancel()
	}
	_, e = projectionTasks(r, []string{"probe", "absent"}, projectionDeps{}, &signal)
	require.Error(t, e)
}
