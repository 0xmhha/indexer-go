package history

import (
	"context"
	"errors"
	"math/big"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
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
	synctest.Test(t, func(t *testing.T) {
		var g GenesisBalances
		node := &genesisNode{balance: 1000, err: errors.New("down")}
		g.Use(node)
		read := func() int64 { return g.Balance(t.Context(), common.Address{1}, 0, zap.NewNop()).Int64() }

		assert.Zero(t, read())
		node.err = nil
		time.Sleep(genesisRetry - 1)
		assert.Zero(t, read())
		require.Equal(t, 1, node.calls, "not repeated at once")
		time.Sleep(time.Nanosecond)
		assert.Equal(t, int64(1000), read())
		assert.Equal(t, 2, node.calls)
	})
}

// balanceFunc is a node that is a function.
type balanceFunc func(ctx context.Context) (*big.Int, error)

func (f balanceFunc) BalanceAt(ctx context.Context, _ common.Address, _ *big.Int) (*big.Int, error) {
	return f(ctx)
}

// A node that never answers holds one read for the time limit of a lookup, not
// every read for the time limit of its request.
func TestGenesisLookupIsBounded(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var g GenesisBalances
		calls := 0
		g.Use(balanceFunc(func(ctx context.Context) (*big.Int, error) {
			calls++
			<-ctx.Done()
			return nil, ctx.Err()
		}))
		start := time.Now()
		for range 3 {
			ctx, cancel := context.WithTimeout(t.Context(), 12*time.Second)
			assert.Zero(t, g.Balance(ctx, common.Address{1}, 0, zap.NewNop()).Sign())
			cancel()
		}
		assert.Equal(t, genesisTimeout, time.Since(start))
		assert.Equal(t, 1, calls)
	})
}

// A lookup that fails after another one of the account was answered gives that
// answer and keeps it.
func TestLateGenesisFailureKeepsTheAnswer(t *testing.T) {
	var g GenesisBalances
	read := func() int64 { return g.Balance(t.Context(), common.Address{1}, 0, zap.NewNop()).Int64() }
	calls := 0
	g.Use(balanceFunc(func(context.Context) (*big.Int, error) {
		if calls++; calls == 1 {
			assert.Equal(t, int64(1000), read(), "the other reader")
			return nil, errors.New("too many requests")
		}
		return big.NewInt(1000), nil
	}))
	assert.Equal(t, int64(1000), read())
	assert.Equal(t, int64(1000), read())
	assert.Equal(t, 2, calls)
}

// Concurrent readers of a few accounts, half of whose lookups fail, while the
// source is replaced: for the race detector.
func TestGenesisBalancesConcurrently(t *testing.T) {
	var (
		g     GenesisBalances
		calls atomic.Int64
		wg    sync.WaitGroup
	)
	node := balanceFunc(func(context.Context) (*big.Int, error) {
		if calls.Add(1)%2 == 0 {
			return nil, errors.New("too many requests")
		}
		return big.NewInt(1000), nil
	})
	g.Use(node)
	for i := range 8 {
		wg.Go(func() {
			for n := range 50 {
				if i == 0 && n%10 == 0 {
					g.Use(node)
				}
				got := g.Balance(t.Context(), common.Address{byte(n % 5)}, 0, zap.NewNop())
				if v := got.Int64(); v != 0 && v != 1000 {
					t.Errorf("balance %d", v)
				}
				got.SetInt64(-1)
			}
		})
	}
	wg.Wait()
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
