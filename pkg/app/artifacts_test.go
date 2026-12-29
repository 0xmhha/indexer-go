package app

import (
	"context"
	"math"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/internal/features/agg"
	"github.com/0xmhha/indexer-go/internal/features/dex"
	"github.com/0xmhha/indexer-go/pkg/core/port"
	"github.com/0xmhha/indexer-go/pkg/feature"
	"github.com/0xmhha/indexer-go/pkg/testchain"
)

// dexAggStorage is what the DEX features and the aggregates use.
type dexAggStorage interface {
	port.Reader
	port.DexReader
	port.DexWriter
	port.AggReader
	port.AggWriter
}

// tradeReads counts the reads of a block's stored trades.
type tradeReads struct {
	dexAggStorage
	reads map[uint64]int
}

func (s *tradeReads) ListDexTradesInBlock(ctx context.Context, block uint64) ([]*port.DexTrade, error) {
	s.reads[block]++
	return s.dexAggStorage.ListDexTradesInBlock(ctx, block)
}

var dexAggFeatures = []string{dex.PoolsName, dex.TradesName, agg.CandlesName, agg.TimeSeriesName}

// The aggregates take a block's trades from dex.trades, also when it
// recorded none: no block is read back from the store.
func TestAggregatesTakeTradesFromTheBlock(t *testing.T) {
	sc := testchain.BuildDEX()
	srv := testchain.NewServer(sc.Chain)
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	app := startAggApp(t, srv, filepath.Join(t.TempDir(), "db"), sc,
		[]string{agg.CandlesName, agg.TimeSeriesName}, []string{agg.SeriesChain, agg.SeriesDex})
	defer app.Shutdown()

	store := &tradeReads{dexAggStorage: app.storage.(dexAggStorage), reads: map[uint64]int{}}
	pipeline, err := feature.Build(dexAggFeatures, feature.Deps{
		Storage: store, Logger: zap.NewNop(), Publish: app.fetcher.Publish, Settings: app.config.FeatureSettings,
	})
	require.NoError(t, err)
	app.fetcher.SetFeatures(pipeline)
	require.NoError(t, app.fetcher.FetchRange(ctx, 0, sc.Chain.Head()))

	trades, _, err := store.ListDexTrades(ctx, port.DexMarketKey{Address: sc.V3Pool}, port.FirstPage(10))
	require.NoError(t, err)
	require.NotEmpty(t, trades, "the pipeline indexed the trades")
	require.Empty(t, store.reads, "reads of stored trades per block")
}

// What dex.trades hands over is what reading the block's trades back gives,
// every field and in the same order.
func TestHandedOverTradesEqualStored(t *testing.T) {
	sc := testchain.BuildDEXLoadMixed(3, 12)
	srv := testchain.NewServer(sc.Chain)
	defer srv.Close()
	head := uint64(4)
	sc.Chain.SetHead(head)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	// Index the chain without the DEX features, then run them over the
	// stored blocks, holding on to each block.
	app := startAggApp(t, srv, filepath.Join(t.TempDir(), "db"), nil, nil, nil)
	defer app.Shutdown()
	require.NoError(t, app.fetcher.FetchRange(ctx, 0, head))
	s := app.storage.(dexAggStorage)
	require.NoError(t, app.config.SetFeatureSettings(dex.PoolsName, dexVenues(sc)))
	pipeline, err := feature.Build([]string{dex.PoolsName, dex.TradesName}, feature.Deps{
		Storage: s, Logger: zap.NewNop(), Settings: app.config.FeatureSettings,
	})
	require.NoError(t, err)

	var total int
	for n := uint64(0); n <= head; n++ {
		mb, err := s.GetBlock(ctx, n)
		require.NoError(t, err)
		receipts, err := app.storage.(aggSources).GetReceiptsByBlockNumber(ctx, n)
		require.NoError(t, err)
		b := &feature.Block{Model: mb, Receipts: receipts}
		require.NoError(t, pipeline.HandleBlock(ctx, b))

		handed, ok := feature.GetArtifact(b, dex.TradesKey)
		require.True(t, ok, "block %d", n)
		stored, err := s.ListDexTradesInBlock(ctx, n)
		require.NoError(t, err)
		if len(stored) == 0 {
			require.Empty(t, handed, "block %d", n)
			continue
		}
		require.Equal(t, stored, handed, "block %d", n)
		require.Equal(t, jsonOf(t, stored), jsonOf(t, handed), "block %d", n)
		total += len(handed)
	}
	require.Greater(t, total, 12, "several blocks of several trades each")
}

// The database is the same, byte for byte, whether the aggregates were
// handed the trades (live) or read them from the store (each backfilled
// alone), also after the blocks are rolled back and indexed again.
func TestAggregatesSameWithAndWithoutHandOver(t *testing.T) {
	sc := testchain.BuildDEX()
	srv := testchain.NewServer(sc.Chain)
	defer srv.Close()
	head := sc.Chain.Head()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	series := []string{agg.SeriesChain, agg.SeriesDex, agg.SeriesToken}
	aggregates := []string{agg.CandlesName, agg.TimeSeriesName}
	rollbackAndReindex := func(app *App) {
		keep := sc.Trades[2].Block - 1
		_, err := app.storage.(rollbacker).RollbackTo(ctx, keep, nil)
		require.NoError(t, err)
		require.NoError(t, app.fetcher.FetchRange(ctx, keep+1, head))
	}

	handed := filepath.Join(t.TempDir(), "db")
	app := startAggApp(t, srv, handed, sc, aggregates, series)
	require.NoError(t, app.fetcher.FetchRange(ctx, 0, head))
	app.Shutdown()
	want := dumpDir(t, handed)

	read := filepath.Join(t.TempDir(), "db")
	app = startAggApp(t, srv, read, sc, nil, series)
	require.NoError(t, app.fetcher.FetchRange(ctx, 0, head))
	app.Shutdown()
	app = startAggApp(t, srv, read, sc, aggregates, series)
	app.fetcher.WaitBackground() // order-independent features backfill online
	app.Shutdown()
	require.Equal(t, want, dumpDir(t, read), "backfilled from stored trades")

	app = startAggApp(t, srv, handed, sc, aggregates, series)
	rollbackAndReindex(app)
	app.Shutdown()
	require.Equal(t, want, dumpDir(t, handed), "indexed again after a rollback")
}

// Without dex.trades in the run, as when an aggregate is backfilled alone,
// each aggregate reads a block's stored trades once.
func TestAggregatesReadStoredTradesWithoutHandOver(t *testing.T) {
	sc := testchain.BuildDEX()
	srv := testchain.NewServer(sc.Chain)
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	app := startAggApp(t, srv, filepath.Join(t.TempDir(), "db"), sc, nil, []string{agg.SeriesDex})
	defer app.Shutdown()
	require.NoError(t, app.fetcher.FetchRange(ctx, 0, sc.Chain.Head()))

	store := &tradeReads{dexAggStorage: app.storage.(dexAggStorage), reads: map[uint64]int{}}
	pipeline, err := feature.Build(dexAggFeatures, feature.Deps{Storage: store, Logger: zap.NewNop(), Settings: app.config.FeatureSettings})
	require.NoError(t, err)
	mb, err := store.GetBlock(ctx, sc.Trades[0].Block)
	require.NoError(t, err)
	for _, name := range []string{agg.CandlesName, agg.TimeSeriesName} {
		require.NoError(t, pipeline.Only(name).HandleBlock(ctx, &feature.Block{Model: mb}))
	}
	require.Equal(t, map[uint64]int{mb.Number: 2}, store.reads)
	candles, _, err := store.ListDexCandles(ctx, port.DexMarketKey{Address: sc.Trades[0].Market, ID: sc.Trades[0].MarketID}, 60, 0, math.MaxUint64, port.FirstPage(10))
	require.NoError(t, err)
	require.NotEmpty(t, candles)
}
