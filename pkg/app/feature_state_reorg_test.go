package app

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/internal/config"
	"github.com/0xmhha/indexer-go/internal/features/address"
	"github.com/0xmhha/indexer-go/internal/features/balance"
	"github.com/0xmhha/indexer-go/internal/features/token"
	"github.com/0xmhha/indexer-go/pkg/storage"
	"github.com/0xmhha/indexer-go/pkg/testchain"
)

// orderDependent are features backfilled before ingest starts.
var orderDependent = []string{balance.Name, address.Name, token.TransfersName}

func featuresSet(on bool) map[string]bool {
	m := map[string]bool{}
	for _, n := range orderDependent {
		m[n] = on
	}
	return m
}

// runUntilReplaced runs the live loop until block head of the replaced branch
// is indexed.
func runUntilReplaced(t *testing.T, app *App, head uint64) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- app.fetcher.Run(ctx) }()
	require.Eventually(t, func() bool {
		b, err := app.storage.GetBlock(ctx, head)
		return err == nil && b.Extra != nil
	}, time.Minute, 20*time.Millisecond)
	cancel()
	<-done
}

// TestReorgWhileFeatureOff replaces blocks a disabled feature had handled
// and enables it again: the backfill must cover the replaced blocks, leaving
// the storage of a database that indexed the new chain with the feature on.
func TestReorgWhileFeatureOff(t *testing.T) {
	for _, when := range []string{"live loop", "startup recovery"} {
		t.Run(when, func(t *testing.T) {
			sc := testchain.BuildDefault()
			srv := testchain.NewServer(sc.Chain)
			defer srv.Close()
			head := sc.Chain.Head()
			keep := head - 3
			dir := filepath.Join(t.TempDir(), "db")
			indexWithFeatures(t, srv, dir, 0, head, nil)
			indexWithFeatures(t, srv, dir, head, head, featuresSet(false))

			var app *App
			var err error
			if when == "live loop" {
				app, err = startAppFeatures(t, srv, dir, featuresSet(false))
				require.NoError(t, err)
				reorgChain(sc, keep, 5)
				runUntilReplaced(t, app, sc.Chain.Head())
			} else {
				reorgChain(sc, keep, 5)
				app, err = startAppFeatures(t, srv, dir, featuresSet(false))
				require.NoError(t, err)
				require.NoError(t, app.fetcher.FetchRange(context.Background(), keep+1, sc.Chain.Head()))
			}
			for _, name := range orderDependent {
				st := featureState(t, app, name)
				require.False(t, st.Active, name)
				require.Equal(t, keep, st.Through, "%s claims no replaced block", name)
			}
			app.Shutdown()

			newHead := sc.Chain.Head()
			indexWithFeatures(t, srv, dir, newHead, newHead, nil) // backfill
			fresh := filepath.Join(t.TempDir(), "fresh")
			indexWithFeatures(t, srv, fresh, 0, newHead, nil)
			diff := testchain.DiffKeyspace(dumpDir(t, fresh), dumpDir(t, dir), 0)
			require.Empty(t, diff, testchain.SummarizeDiff(diff))
		})
	}
}

// TestFailedRollbackKeepsFeatureProgress stops a rollback half way: the
// progress of a disabled feature matches the blocks left.
func TestFailedRollbackKeepsFeatureProgress(t *testing.T) {
	sc := testchain.BuildDefault()
	srv := testchain.NewServer(sc.Chain)
	defer srv.Close()
	head := sc.Chain.Head()
	dir := filepath.Join(t.TempDir(), "db")
	on := map[string]bool{onlineFeatureName: true}
	indexWithFeatures(t, srv, dir, 0, head, on)
	off := featuresSet(false)
	off[onlineFeatureName] = true
	app, err := startAppFeatures(t, srv, dir, off)
	require.NoError(t, err)
	defer app.Shutdown()

	reorgChain(sc, head-3, 5)
	onlineRollbackFailAt.Store(int64(head - 2))
	defer onlineRollbackFailAt.Store(-1)
	_, err = app.fetcher.HandleReorg(context.Background(), head)
	require.ErrorContains(t, err, "injected rollback failure")
	latest, err := app.storage.GetLatestHeight(context.Background())
	require.NoError(t, err)
	require.Equal(t, head-2, latest, "two blocks were rolled back")
	require.Equal(t, head-2, featureState(t, app, balance.Name).Through)
}

// TestReorgDuringOnlineBackfill reorganizes while an online backfill is
// still behind: its gap ends at the fork, and the new branch's blocks are
// handled once, by the live pipeline.
func TestReorgDuringOnlineBackfill(t *testing.T) {
	for _, tc := range []struct {
		name string
		// stop is how far below the head the backfill stands at the reorg.
		stop uint64
		gap  bool // part of the gap is left below the fork
	}{
		{name: "gap shortened", stop: 6, gap: true},
		{name: "gap removed", stop: 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sc := testchain.BuildDefault()
			srv := testchain.NewServer(sc.Chain)
			defer srv.Close()
			head := sc.Chain.Head()
			keep, stop := head-3, head-tc.stop
			dir := filepath.Join(t.TempDir(), "db")
			indexWithFeatures(t, srv, dir, 0, head, nil) // not enabled

			onlineSeen.Clear()
			onlineFailAt.Store(int64(stop))
			defer onlineFailAt.Store(-1)
			app, err := startAppFeatures(t, srv, dir, map[string]bool{onlineFeatureName: true})
			require.NoError(t, err)
			defer app.Shutdown()
			require.Eventually(t, func() bool {
				g := featureState(t, app, onlineFeatureName).Gap
				return g != nil && g.From == stop
			}, time.Minute, 10*time.Millisecond)

			reorgChain(sc, keep, 5)
			ctx := context.Background()
			fork, err := app.fetcher.HandleReorg(ctx, head)
			require.NoError(t, err)
			require.Equal(t, keep, fork)
			st := featureState(t, app, onlineFeatureName)
			require.True(t, st.Active)
			if tc.gap {
				require.NotNil(t, st.Gap)
				require.Equal(t, keep, st.Gap.To, "the live pipeline handles the new branch")
			} else {
				require.Nil(t, st.Gap)
			}

			newHead := sc.Chain.Head()
			onlineFailAt.Store(-1)
			require.NoError(t, app.fetcher.FetchRange(ctx, keep+1, newHead))
			app.fetcher.WaitBackground()
			require.Nil(t, featureState(t, app, onlineFeatureName).Gap)
			for h := keep + 1; h <= newHead; h++ {
				b, err := app.storage.GetBlock(ctx, h)
				require.NoError(t, err)
				require.Equal(t, 1, onlineSeenCount(b.Hash), "block %d of the new branch", h)
			}
			app.Shutdown()

			fresh := filepath.Join(t.TempDir(), "fresh")
			indexWithFeatures(t, srv, fresh, 0, newHead, map[string]bool{onlineFeatureName: true})
			diff := testchain.DiffKeyspace(dumpDir(t, fresh), dumpDir(t, dir), 0)
			require.Empty(t, diff, testchain.SummarizeDiff(diff))
		})
	}
}

// startAppFrom is startAppFeatures with indexer.start_height.
func startAppFrom(t *testing.T, srv *testchain.Server, dir string, start uint64, features map[string]bool) (*App, error) {
	t.Helper()
	cfg := config.NewConfig()
	cfg.RPC.Endpoint = srv.URL()
	cfg.RPC.Timeout = 5 * time.Second
	setTestDatabase(t, cfg, dir)
	cfg.API.Enabled = false
	cfg.Indexer.StartHeight = start
	enableTestChainFeatures(cfg)
	for name, on := range features {
		on := on
		cfg.Features[name] = config.FeatureConfig{Enabled: &on}
	}
	return NewApp(cfg, zap.NewNop(), false, "")
}

func indexFrom(t *testing.T, srv *testchain.Server, dir string, start, from, to uint64, features map[string]bool) {
	t.Helper()
	app, err := startAppFrom(t, srv, dir, start, features)
	require.NoError(t, err)
	defer app.Shutdown()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	require.NoError(t, app.fetcher.FetchRange(ctx, from, to))
	app.fetcher.WaitBackground()
}

// TestLateFeatureOnDatabaseStartedAboveGenesis enables features on a
// database whose first block is not genesis: the backfill, and the check of
// the node's state before it, begin at the first stored block, whatever the
// start height says now.
func TestLateFeatureOnDatabaseStartedAboveGenesis(t *testing.T) {
	const stored = uint64(5)
	on, off := featuresSet(true), featuresSet(false)
	on[onlineFeatureName], off[onlineFeatureName] = true, false
	for _, tc := range []struct {
		name       string
		start      uint64 // configured when the features are enabled
		prunedFrom uint64 // the node keeps no state below; 0 keeps all
	}{
		{name: "same start height", start: stored},
		{name: "start height removed", start: 0, prunedFrom: stored - 1},
		{name: "start height raised", start: stored + 5},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sc := testchain.BuildDefault()
			srv := testchain.NewServer(sc.Chain)
			defer srv.Close()
			head := sc.Chain.Head()
			fresh := filepath.Join(t.TempDir(), "fresh")
			indexFrom(t, srv, fresh, stored, stored, head, on)
			dir := filepath.Join(t.TempDir(), "db")
			indexFrom(t, srv, dir, stored, stored, head, off)

			if tc.prunedFrom > 0 {
				srv.PruneStateBefore(tc.prunedFrom)
			}
			indexFrom(t, srv, dir, tc.start, head, head, on)
			diff := testchain.DiffKeyspace(dumpDir(t, fresh), dumpDir(t, dir), 0)
			require.Empty(t, diff, testchain.SummarizeDiff(diff))
		})
	}
}

// TestLateFeatureStopsAtHole keeps a missing block inside the stored range
// an error.
func TestLateFeatureStopsAtHole(t *testing.T) {
	sc := testchain.BuildDefault()
	srv := testchain.NewServer(sc.Chain)
	defer srv.Close()
	head := sc.Chain.Head()
	dir := filepath.Join(t.TempDir(), "db")
	off := map[string]bool{balance.Name: false}
	indexFrom(t, srv, dir, 5, 5, 8, off)
	indexFrom(t, srv, dir, 5, 10, head, off)

	_, err := startAppFrom(t, srv, dir, 5, nil)
	require.ErrorContains(t, err, "read block 9")
}

// dropTimeIndex removes the block time index entries of blocks below height,
// which a database written before the index existed does not have.
func dropTimeIndex(t *testing.T, dir string, below uint64) {
	t.Helper()
	db, err := storage.NewPebbleStorage(storage.DefaultConfig(dir))
	require.NoError(t, err)
	defer func() { require.NoError(t, db.Close()) }()
	ctx := context.Background()
	for h := uint64(0); h < below; h++ {
		b, err := db.GetBlock(ctx, h)
		require.NoError(t, err)
		require.NoError(t, db.Delete(ctx, storage.BlockTimestampKey(b.Time, h)))
	}
}

// TestLateFeatureWithoutTimeIndex enables features on a database whose older
// blocks have no time index entry: the backfill still begins at the first
// block.
func TestLateFeatureWithoutTimeIndex(t *testing.T) {
	pebbleOnly(t)
	on, off := featuresSet(true), featuresSet(false)
	on[onlineFeatureName], off[onlineFeatureName] = true, false
	sc := testchain.BuildDefault()
	srv := testchain.NewServer(sc.Chain)
	defer srv.Close()
	head := sc.Chain.Head()
	below := head - 2
	fresh := filepath.Join(t.TempDir(), "fresh")
	indexFrom(t, srv, fresh, 0, 0, head, on)
	dir := filepath.Join(t.TempDir(), "db")
	indexFrom(t, srv, dir, 0, 0, head, off)
	dropTimeIndex(t, fresh, below)
	dropTimeIndex(t, dir, below)

	indexFrom(t, srv, dir, 0, head, head, on)
	diff := testchain.DiffKeyspace(dumpDir(t, fresh), dumpDir(t, dir), 0)
	require.Empty(t, diff, testchain.SummarizeDiff(diff))
}
