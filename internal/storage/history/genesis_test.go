package history

import (
	"context"
	"errors"
	"math/big"
	"testing"
	"time"

	"github.com/ethereum/go-ethereum/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/pkg/core/port"
)

// genesisNode answers BalanceAt with balance or err and counts the calls.
type genesisNode struct {
	balance int64
	err     error
	calls   int
}

func (n *genesisNode) BalanceAt(_ context.Context, _ common.Address, block *big.Int) (*big.Int, error) {
	n.calls++
	if block == nil || block.Sign() != 0 {
		return nil, errors.New("not block 0")
	}
	return big.NewInt(n.balance), n.err
}

func TestGenesisBalanceIsAskedOnce(t *testing.T) {
	for _, balance := range []int64{0, 1000} {
		var g GenesisBalances
		node := &genesisNode{balance: balance}
		g.Use(node)
		for range 3 {
			got := g.Balance(t.Context(), common.Address{1}, 0, zap.NewNop())
			assert.Equal(t, balance, got.Int64())
			got.SetInt64(-1) // the answer is the caller's own
		}
		assert.Equal(t, 1, node.calls)
	}
}

func TestGenesisBalanceWithoutALookup(t *testing.T) {
	var g GenesisBalances
	assert.Zero(t, g.Balance(t.Context(), common.Address{1}, 0, zap.NewNop()).Sign(), "no source")
	node := &genesisNode{balance: 1000}
	g.Use(node)
	assert.Zero(t, g.Balance(t.Context(), common.Address{1}, port.GenesisLookupMaxBlock, zap.NewNop()).Sign())
	assert.Equal(t, int64(1000), g.Balance(t.Context(), common.Address{1}, port.GenesisLookupMaxBlock-1, zap.NewNop()).Int64())
	g.Use(nil)
	assert.Zero(t, g.Balance(t.Context(), common.Address{1}, 0, zap.NewNop()).Sign(), "turned off")
	assert.Equal(t, 1, node.calls)
}

func TestFailedGenesisLookupIsRepeatedLater(t *testing.T) {
	var g GenesisBalances
	node := &genesisNode{balance: 1000, err: errors.New("down")}
	g.Use(node)
	now := time.Unix(0, 0)
	g.now = func() time.Time { return now }
	read := func() int64 { return g.Balance(t.Context(), common.Address{1}, 0, zap.NewNop()).Int64() }

	assert.Zero(t, read())
	node.err = nil
	now = now.Add(genesisRetry - 1)
	assert.Zero(t, read())
	require.Equal(t, 1, node.calls, "not repeated at once")
	now = now.Add(1)
	assert.Equal(t, int64(1000), read())
	assert.Equal(t, 2, node.calls)
}

func TestGenesisLookupOfACallerThatLeftIsNotAFailure(t *testing.T) {
	var g GenesisBalances
	node := &genesisNode{balance: 1000, err: context.Canceled}
	g.Use(node)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	assert.Zero(t, g.Balance(ctx, common.Address{1}, 0, zap.NewNop()).Sign())
	node.err = nil
	assert.Equal(t, int64(1000), g.Balance(t.Context(), common.Address{1}, 0, zap.NewNop()).Int64())
}

func TestGenesisLookupsKeptAreBounded(t *testing.T) {
	var g GenesisBalances
	g.Use(&genesisNode{})
	for i := range genesisEntries + 10 {
		g.Balance(t.Context(), common.BigToAddress(big.NewInt(int64(i))), 0, zap.NewNop())
	}
	assert.Equal(t, genesisEntries, g.seen.Len())
}
