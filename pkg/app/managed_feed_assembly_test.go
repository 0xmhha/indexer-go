package app

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/0xmhha/indexer-go/internal/config"
	"github.com/0xmhha/indexer-go/internal/progress"
	"github.com/0xmhha/indexer-go/internal/projection"
	"github.com/0xmhha/indexer-go/pkg/capture"
	"github.com/0xmhha/indexer-go/pkg/chainfeed/evmstate"
	"github.com/0xmhha/indexer-go/pkg/chainfeed/evmtrace"
	"github.com/0xmhha/indexer-go/pkg/core/model"
	"github.com/0xmhha/indexer-go/pkg/core/port"
	"github.com/0xmhha/indexer-go/pkg/feed"
	"github.com/0xmhha/indexer-go/pkg/testchain"
	"github.com/ethereum/go-ethereum/common"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

// These tests characterize the managed feed assembly (initManagedFeed):
// the assembled managedFeed, the durable records it leaves, and which
// check fails first when several inputs are invalid. The failing checks
// are ordered against the startup side effects through what a failed
// start leaves behind.

const testFeedWindowKey = "app/feed-window/v1"

// fullFeed turns on every optional part of a managed feed.
func fullFeed(cfg *config.Config) {
	f := cfg.Source.Feed
	f.StateProofs = stateProofConfig()
	f.StateProofs.ProjectChanges = true
	f.CallTraces = &evmtrace.Config{Name: "call-v1", Provider: "fixture-pool", StartHeight: 1}
	f.Projections = []string{projection.Summary, model.SourceSearchWorker, model.SourceLookupWorker}
	f.Telemetry = &feed.TelemetryConfig{}
}

// feedArtifacts is what a managed feed start leaves on disk and in the
// database.
type feedArtifacts struct {
	captured   bool   // capture state initialized
	volume     bool   // volume metadata written
	window     bool   // raw window directory present
	binding    []byte // durable window binding
	descriptor []byte // projection descriptor
}

type noCanonical struct{}

func (noCanonical) HashAt(context.Context, uint64) (common.Hash, error) {
	return common.Hash{}, port.ErrNotFound
}

func feedChainOf(t *testing.T, cfg *config.Config) model.FeedChain {
	t.Helper()
	anchor, e := cfg.Source.Feed.Identity()
	require.NoError(t, e)
	return anchor.Chain
}

func readFeedArtifacts(t *testing.T, cfg *config.Config) feedArtifacts {
	t.Helper()
	var out feedArtifacts
	v := cfg.WindowStorage.Volumes["external"]
	_, e := os.Stat(filepath.Join(v.Root, ".indexer-volume.json"))
	out.volume = e == nil
	_, e = os.Stat(cfg.WindowStorage.Windows["arc"].Path)
	out.window = e == nil
	// Pebble opens read-only only through PostgreSQL's API role; the App
	// is closed, so a writable open reads the same records.
	ro, e := openStore(t.Context(), &cfg.Database, testOnPostgres(), nil, zap.NewNop())
	require.NoError(t, e)
	defer func() { require.NoError(t, ro.Close()) }()
	db, ok := ro.(port.CaptureDatabase)
	require.True(t, ok)
	chain := feedChainOf(t, cfg)
	st, e := capture.New(db, chain, noCanonical{})
	require.NoError(t, e)
	_, e = st.State(t.Context())
	if !errors.Is(e, port.ErrNotFound) {
		require.NoError(t, e)
		out.captured = true
	}
	require.NoError(t, db.CaptureView(t.Context(), chain, func(r port.CaptureReader) error {
		b, e := r.Get([]byte(testFeedWindowKey))
		if errors.Is(e, port.ErrNotFound) {
			return nil
		}
		out.binding = b
		return e
	}))
	b, e := ro.(port.KVStore).Get(t.Context(), []byte(progress.DescriptorKey))
	if !errors.Is(e, port.ErrNotFound) {
		require.NoError(t, e)
		out.descriptor = b
	}
	return out
}

func expectedFeedBinding(t *testing.T, cfg *config.Config) []byte {
	t.Helper()
	opts, e := cfg.WindowStorage.OptionsFor("arc", feedChainOf(t, cfg))
	require.NoError(t, e)
	b, e := json.Marshal(struct{ Volume, Root, Path, Reservation string }{opts.Volume.ID, opts.Volume.Root, opts.Path, opts.Reservation})
	require.NoError(t, e)
	return b
}

func TestManagedFeedAssemblyResult(t *testing.T) {
	cases := []struct {
		name     string
		mutate   func(*config.Config)
		required bool
		tasks    int
	}{
		{name: "minimal", mutate: func(*config.Config) {}},
		{name: "full", mutate: fullFeed, tasks: 6},
		{name: "required-state", mutate: func(c *config.Config) {
			c.Source.Feed.StateProofs = stateProofConfig()
			c.Source.Feed.StateProofs.Required = true
		}, required: true, tasks: 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg, _, _ := feedAppConfig(t)
			tc.mutate(cfg)
			c := cfg.Source.Feed
			a, e := NewApp(cfg, zap.NewNop(), false, "")
			require.NoError(t, e)
			m := a.managedFeed
			require.NotNil(t, m)
			p := m.program
			// The App's fetcher is the first projection fetcher.
			require.Same(t, m.first, a.fetcher)
			require.EqualValues(t, 1, m.firstEpoch)
			require.NotNil(t, m.store)
			require.NotNil(t, m.build)
			require.NotNil(t, m.projection)
			require.True(t, any(m.db) == any(a.storage))
			require.True(t, m.storage == any(a.storage))
			require.Same(t, a.logger, m.log)
			require.False(t, m.started)
			require.False(t, m.stopped)
			require.Nil(t, m.cancel)
			require.Nil(t, m.done)
			require.Len(t, m.extraTasks, tc.tasks)
			require.Equal(t, c.Telemetry != nil, m.telemetry != nil)
			require.Equal(t, c.Telemetry != nil, m.releaseTelemetry != nil)
			require.Equal(t, c.StateProofs != nil, m.stateSupplier != nil)

			// Session: every field the assembly sets, and no other.
			s := m.session
			require.NotNil(t, s.OnUsage)
			require.NotNil(t, s.SupplementVerifier)
			require.Same(t, a.logger, s.Logger)
			var required *model.SupplementStreamDescriptor
			if c.StateProofs != nil {
				d, e := c.StateProofs.Descriptor(p.Anchor)
				require.NoError(t, e)
				if tc.required {
					required = &d
				}
			}
			require.NotNil(t, s.OnCommit)
			s.OnUsage, s.SupplementVerifier, s.Logger, s.OnCommit = nil, nil, nil, nil
			require.Equal(t, capture.SessionConfig{RequiredSupplement: required, Storage: cfg.WindowStorage, Instance: c.Window, Plan: p.Plan, Anchor: p.Anchor}, s)

			// The projection descriptor the first fetcher recorded.
			want := model.ProjectionDescriptor{Version: 1, Anchor: p.Anchor, Plan: p.Plan, Workers: append([]string{}, c.Projections...)}
			blobs := p.BlobCapability
			want.BlobCapability = &blobs
			for _, name := range c.Projections {
				if name == model.SourceSearchWorker {
					want.SourceSearch = &model.SourceSearchDescriptor{Version: 1, Profile: p.Profile.ID()}
				}
				if name == model.SourceLookupWorker {
					want.SourceLookup = &model.SourceLookupDescriptor{Version: 1, Profile: p.Profile.ID()}
				}
			}
			want.Telemetry = m.telemetry.Descriptor()
			if c.StateProofs != nil {
				d, e := c.StateProofs.Descriptor(p.Anchor)
				require.NoError(t, e)
				want.StateProofs = &d
				if c.StateProofs.ProjectChanges {
					changes := evmstate.ProjectionDescriptor(d)
					want.StateChanges = &changes
				}
			}
			if c.CallTraces != nil {
				d, e := c.CallTraces.Descriptor(p.Anchor, p.Profile.ID())
				require.NoError(t, e)
				want.CallTraces = &d
			}
			wantJSON, e := json.Marshal(want)
			require.NoError(t, e)
			a.Shutdown()

			got := readFeedArtifacts(t, cfg)
			require.True(t, got.captured)
			require.True(t, got.volume)
			require.True(t, got.window)
			require.Equal(t, expectedFeedBinding(t, cfg), got.binding)
			require.JSONEq(t, string(wantJSON), string(got.descriptor))
		})
	}
}

// TestManagedFeedInitErrorOrder pins which check of the managed feed
// assembly fails first. Each case with two invalid inputs expects the
// error of the earlier check; what the failed start leaves behind shows
// which side effects ran before it.
func TestManagedFeedInitErrorOrder(t *testing.T) {
	if testing.Short() {
		t.Skip("long: starts about 25 managed feed apps")
	}
	type env struct {
		cfg     *config.Config
		chain   *testchain.Chain
		adapter string
	}
	otherChainID := func(t *testing.T, e *env) {
		// Same genesis and blocks, another chain id.
		other := testchain.NewChain(5042, nil)
		addFeedBlocks(other, 2)
		require.Equal(t, e.chain.Block(0).Block.Hash(), other.Block(0).Block.Hash())
		srv := testchain.NewServer(other)
		t.Cleanup(srv.Close)
		e.cfg.RPC.Endpoint = srv.URL()
	}
	// A well-formed anchor the node does not have at that height.
	wrongAnchor := func(t *testing.T, e *env) {
		e.cfg.Source.Feed.AnchorHeight = 1
		e.cfg.Source.Feed.AnchorHash = e.chain.Block(2).Block.Hash().Hex()
		e.cfg.Indexer.StartHeight = 2
	}
	evmProfile := func(t *testing.T, e *env) { e.adapter = "evm" }
	stateStream := func(t *testing.T, e *env) { e.cfg.Source.Feed.StateProofs.StartHeight = 3 }
	traceStream := func(t *testing.T, e *env) { e.cfg.Source.Feed.CallTraces.StartHeight = 2 }
	noWorkers := func(t *testing.T, e *env) { e.cfg.Source.Feed.Projections = nil }
	newVolume := func(t *testing.T, e *env) {
		root := t.TempDir()
		v := e.cfg.WindowStorage.Volumes["external"]
		v.Root = root
		e.cfg.WindowStorage.Volumes["external"] = v
		w := e.cfg.WindowStorage.Windows["arc"]
		w.Path = filepath.Join(root, "raw")
		e.cfg.WindowStorage.Windows["arc"] = w
	}
	removeWindow := func(t *testing.T, e *env) {
		path := e.cfg.WindowStorage.Windows["arc"].Path
		require.NoError(t, os.Rename(path, path+"-removed"))
	}
	isConflict := func(t *testing.T, e error) { require.ErrorIs(t, e, capture.ErrConflict) }
	isCanonical := func(t *testing.T, e error) { require.ErrorIs(t, e, capture.ErrCanonical) }
	isMessage := func(msg string) func(*testing.T, error) {
		return func(t *testing.T, e error) { require.EqualError(t, e, msg) }
	}
	// The raw window open error, not a conflict.
	isWindowMissing := func(t *testing.T, e error) {
		require.Error(t, e)
		require.NotErrorIs(t, e, capture.ErrConflict)
	}
	const (
		chainIDMessage = "feed chain identity differs from RPC chain id"
		profileMessage = "feed module and selected chain profile differ"
	)
	// Nothing written: the check runs before the capture state exists.
	nothing := func(t *testing.T, _, after feedArtifacts) { require.Equal(t, feedArtifacts{}, after) }
	// The stored records of the first start are unchanged, including the
	// projection descriptor the last step rewrites.
	kept := func(t *testing.T, before, after feedArtifacts) {
		require.True(t, after.captured)
		require.Equal(t, before.binding, after.binding)
		require.Equal(t, before.descriptor, after.descriptor)
	}
	// The new volume root was neither initialized nor given a window.
	keptNewVolumeUntouched := func(t *testing.T, before, after feedArtifacts) {
		kept(t, before, after)
		require.False(t, after.volume)
		require.False(t, after.window)
	}
	// The removed window was not recreated.
	keptWindowGone := func(t *testing.T, before, after feedArtifacts) {
		kept(t, before, after)
		require.False(t, after.window)
	}
	type steps = []func(*testing.T, *env)
	cases := []struct {
		name        string
		established bool // a first start with every option succeeded on the same database
		mutate      steps
		check       func(*testing.T, error) // nil: the start succeeds
		left        func(t *testing.T, before, after feedArtifacts)
	}{
		{name: "open", mutate: steps{wrongAnchor}, check: isCanonical, left: nothing},
		{name: "open-before-chain-id", mutate: steps{wrongAnchor, otherChainID}, check: isCanonical, left: nothing},
		{name: "chain-id", mutate: steps{otherChainID}, check: isMessage(chainIDMessage), left: nothing},
		{name: "chain-id-before-profile", mutate: steps{otherChainID, evmProfile}, check: isMessage(chainIDMessage), left: nothing},
		{name: "profile", mutate: steps{evmProfile}, check: isMessage(profileMessage), left: nothing},
		{name: "profile-before-state-stream", established: true, mutate: steps{evmProfile, stateStream}, check: isMessage(profileMessage), left: kept},
		{name: "state-stream", established: true, mutate: steps{stateStream}, check: isConflict, left: kept},
		{name: "state-stream-before-binding", established: true, mutate: steps{stateStream, newVolume}, check: isConflict, left: keptNewVolumeUntouched},
		{name: "state-stream-before-window-open", established: true, mutate: steps{stateStream, removeWindow}, check: isConflict, left: keptWindowGone},
		{name: "binding", established: true, mutate: steps{newVolume}, check: isConflict, left: keptNewVolumeUntouched},
		{name: "window-open", established: true, mutate: steps{removeWindow}, check: isWindowMissing, left: keptWindowGone},
		{name: "window-open-before-call-traces", established: true, mutate: steps{removeWindow, traceStream}, check: isWindowMissing, left: keptWindowGone},
		{name: "call-traces", established: true, mutate: steps{traceStream}, check: isConflict, left: kept},
		{name: "call-traces-before-descriptor", established: true, mutate: steps{traceStream, noWorkers}, check: isConflict, left: kept},
		// Control: without an earlier failure the last step rewrites the
		// descriptor, so "kept" above shows that step did not run.
		{name: "descriptor-rewritten", established: true, mutate: steps{noWorkers}, left: func(t *testing.T, before, after feedArtifacts) {
			require.Equal(t, before.binding, after.binding)
			require.NotEqual(t, before.descriptor, after.descriptor)
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Each case owns its chain, servers, database and volume.
			t.Parallel()
			cfg, chain, _ := feedAppConfig(t)
			e := &env{cfg: cfg, chain: chain}
			var before feedArtifacts
			if tc.established {
				fullFeed(cfg)
				a, err := NewApp(cfg, zap.NewNop(), false, "")
				require.NoError(t, err)
				a.Shutdown()
				before = readFeedArtifacts(t, cfg)
			}
			for _, mutate := range tc.mutate {
				mutate(t, e)
			}
			a, err := NewApp(e.cfg, zap.NewNop(), false, e.adapter)
			if tc.check == nil {
				require.NoError(t, err)
				a.Shutdown()
			} else {
				tc.check(t, err)
			}
			tc.left(t, before, readFeedArtifacts(t, e.cfg))
		})
	}
}
