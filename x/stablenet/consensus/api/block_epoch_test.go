package api

import (
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/pkg/api/graphql"
	"github.com/0xmhha/indexer-go/pkg/core/model"
	"github.com/0xmhha/indexer-go/pkg/storage"
	"github.com/0xmhha/indexer-go/x/stablenet/consensus"
)

// TestConsensusDataQueryNamesTheEpochOfTheBlock: an old block does not show
// the newest set or an epoch boundary.
func TestConsensusDataQueryNamesTheEpochOfTheBlock(t *testing.T) {
	db, err := storage.NewPebbleStorage(storage.DefaultConfig(t.TempDir()))
	require.NoError(t, err)
	defer func() { _ = db.Close() }()
	store := consensus.NewStore(db, zap.NewNop())
	for i, n := range []uint64{0, 10} {
		require.NoError(t, store.SaveEpochInfo(t.Context(), &consensus.EpochInfo{
			EpochNumber: uint64(i), BlockNumber: n, Validators: []uint32{0},
			Candidates: []consensus.Candidate{{Address: common.Address{byte(i + 1)}}},
		}))
	}
	require.NoError(t, db.SetBlock(t.Context(), &model.Block{Number: 5}))
	require.NoError(t, store.SaveWBFTBlockExtra(t.Context(), &consensus.WBFTBlockExtra{BlockNumber: 5}))

	handler, err := graphql.NewHandler(db, zap.NewNop())
	require.NoError(t, err)
	result := handler.ExecuteQuery(`{ consensusData(blockNumber: "5") { isEpochBoundary validators epochInfo { epochNumber } } }`, nil)
	require.Empty(t, result.Errors)
	got := result.Data.(map[string]interface{})["consensusData"].(map[string]interface{})
	require.Equal(t, false, got["isEpochBoundary"])
	require.Equal(t, []interface{}{common.Address{1}.Hex()}, got["validators"])
	require.Equal(t, "0", got["epochInfo"].(map[string]interface{})["epochNumber"])
}
