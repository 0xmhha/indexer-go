package capture_test

import (
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/stretchr/testify/require"

	"github.com/0xmhha/indexer-go/pkg/capture"
	"github.com/0xmhha/indexer-go/pkg/core/model"
)

// The observer runs after each commit that the state shows, and only then.
func TestCommitObserver(t *testing.T) {
	for _, backend := range []string{"pebble", "postgres"} {
		t.Run(backend, func(t *testing.T) {
			db := openFactory(t, backend)()
			defer func() { require.NoError(t, db.Close()) }()
			plain := service(t, db, newOracle())
			var seen []capture.State
			s := plain.WithCommitObserver(func() {
				st, e := plain.State(ctx) // readable: the transaction has ended
				require.NoError(t, e)
				seen = append(seen, st)
			})
			initialize(t, s)
			require.Empty(t, seen)

			require.ErrorIs(t, s.Commit(ctx, input(2, 1, common.Hash{3}, common.Hash{2})), capture.ErrGap)
			require.Empty(t, seen)
			require.NoError(t, s.Commit(ctx, input(1, 1, common.Hash{2}, chain.GenesisHash)))
			require.Len(t, seen, 1)
			require.EqualValues(t, 1, seen[0].Through.Number)

			anchor := model.FeedBlock{Chain: chain, Hash: chain.GenesisHash}
			require.ErrorIs(t, s.Reset(ctx, 9, anchor), capture.ErrStale)
			require.Len(t, seen, 1)
			require.NoError(t, s.Reset(ctx, 1, anchor))
			require.Len(t, seen, 2)
			require.EqualValues(t, 2, seen[1].Generation)
			require.Zero(t, seen[1].Through.Number)
		})
	}
}
