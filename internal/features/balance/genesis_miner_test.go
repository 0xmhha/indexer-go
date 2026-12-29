package balance

import (
	"context"
	"math/big"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/pkg/core/model"
	"github.com/0xmhha/indexer-go/pkg/feature"
	"github.com/0xmhha/indexer-go/pkg/storage"
)

type genesisNode struct{ calls int }

func (n *genesisNode) BalanceAt(context.Context, common.Address, *big.Int) (*big.Int, error) {
	n.calls++
	return big.NewInt(1000), nil
}

// TestGenesisMinerIsRecorded: the genesis balance of block 0's miner is
// recorded although the store already answers it from the node, and is not
// recorded again.
func TestGenesisMinerIsRecorded(t *testing.T) {
	db, err := storage.NewPebbleStorage(storage.DefaultConfig(t.TempDir()))
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	db.SetGenesisBalanceResolver(&genesisNode{})
	node := &genesisNode{}
	h := &handler{
		r: db, w: db, records: db, balanceAt: node.BalanceAt, logger: zap.NewNop(),
		accounting: preparationAccounting{},
	}
	miner := common.Address{7}
	for range 2 {
		require.NoError(t, h.HandleBlock(t.Context(), &feature.Block{Model: &model.Block{Miner: miner}}))
		recorded, err := db.HasBalanceRecord(t.Context(), miner)
		require.NoError(t, err)
		require.True(t, recorded)
	}
	require.Equal(t, 1, node.calls)
}
