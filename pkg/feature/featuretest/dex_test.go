package featuretest_test

import (
	"testing"

	"github.com/0xmhha/indexer-go/internal/features/agg"
	"github.com/0xmhha/indexer-go/internal/features/dex"
	"github.com/0xmhha/indexer-go/pkg/core/port"
	"github.com/0xmhha/indexer-go/pkg/feature/featuretest"
	"github.com/0xmhha/indexer-go/pkg/testchain"
)

// TestDEXAndAggregatesAreDeterministic checks dex.pools, dex.trades and the
// aggregates over the DEX scenario, including its competing branch: other
// fills, a cancel, another swap and a new V3 position replace blocks 5-8.
func TestDEXAndAggregatesAreDeterministic(t *testing.T) {
	sc := testchain.BuildDEX()
	featuretest.RequireDeterministic(t, featuretest.Check{
		Chain:    sc.Chain,
		Features: []string{dex.PoolsName, dex.TradesName, agg.CandlesName, agg.TimeSeriesName},
		Settings: map[string]any{
			dex.PoolsName: dex.Settings{Venues: []dex.Venue{
				{Type: string(port.DexUniswapV3), Factory: sc.V3Factory.Hex()},
				{Type: string(port.DexUniswapV2), Factory: sc.V2Factory.Hex()},
				{Type: string(port.DexPerpOrderBook), Engine: sc.Engine.Hex(), OrderManager: sc.OrderManager.Hex()},
			}},
			agg.TimeSeriesName: agg.TimeSeriesSettings{Series: []string{agg.SeriesChain, agg.SeriesDex, agg.SeriesToken}},
		},
		Prefixes: []string{"/dex/", "/agg/"},
		Reorg:    func(*testchain.Chain) { sc.Fork() },
	})
}
