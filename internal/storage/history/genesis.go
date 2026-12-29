package history

import (
	"context"
	"math/big"
	"sync"
	"time"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/common/lru"
	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/pkg/core/port"
)

const (
	// genesisEntries bounds the accounts whose lookup is kept: anyone who
	// may read a balance chooses them.
	genesisEntries = 10_000
	// genesisRetry is how long a failed lookup is kept. A node without the
	// state of block 0 fails every one, so they are not repeated at once.
	genesisRetry = 30 * time.Second
	// genesisTimeout bounds one lookup, so that a node that does not answer
	// fails it before the time limit of a request ends.
	genesisTimeout = 5 * time.Second
)

// GenesisBalances answers what an account held at block 0, asking the node. It
// only answers reads and stores nothing: a balance record made for a reader
// could replace a later balance, or become the start of an account that
// changed before the index begins. The zero value answers 0 for every account
// until Use names a source. It is safe for concurrent use.
type GenesisBalances struct {
	mu     sync.Mutex
	source port.BalanceSource
	seen   *lru.Cache[common.Address, genesisLookup]
}

// genesisLookup is the result of one lookup. A failed one has no balance.
type genesisLookup struct {
	balance *big.Int
	failed  time.Time
}

// Use sets the node that is asked and forgets the lookups made so far. Nil
// turns the lookup off.
func (g *GenesisBalances) Use(source port.BalanceSource) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.source = source
	g.seen = lru.NewCache[common.Address, genesisLookup](genesisEntries)
}

// Balance returns the balance of addr at block 0, for a balance asked for at
// block (0: the latest) before which none is recorded. It is 0 from
// port.GenesisLookupMaxBlock on, without a source, and while the node cannot
// tell, which is logged.
func (g *GenesisBalances) Balance(ctx context.Context, addr common.Address, block uint64, logger *zap.Logger) *big.Int {
	g.mu.Lock()
	source, seen := g.source, g.seen
	g.mu.Unlock()
	if source == nil || block >= port.GenesisLookupMaxBlock {
		return new(big.Int)
	}
	if known, ok := seen.Get(addr); ok {
		if known.balance != nil {
			return new(big.Int).Set(known.balance)
		}
		if time.Since(known.failed) < genesisRetry {
			return new(big.Int)
		}
	}
	balance, err := genesisBalance(ctx, source, addr)
	if err != nil {
		logger.Debug("failed to fetch genesis balance from RPC", zap.String("address", addr.Hex()), zap.Error(err))
		if ctx.Err() != nil { // a caller that left says nothing about the node
			return new(big.Int)
		}
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if err != nil {
		// Another reader may have been answered in the meantime.
		if known, ok := seen.Peek(addr); ok && known.balance != nil {
			return new(big.Int).Set(known.balance)
		}
		seen.Add(addr, genesisLookup{failed: time.Now()})
		return new(big.Int)
	}
	seen.Add(addr, genesisLookup{balance: new(big.Int).Set(balance)})
	return balance
}

// genesisBalance asks source for the balance of addr at block 0.
func genesisBalance(ctx context.Context, source port.BalanceSource, addr common.Address) (*big.Int, error) {
	ctx, cancel := context.WithTimeout(ctx, genesisTimeout)
	defer cancel()
	return source.BalanceAt(ctx, addr, new(big.Int))
}
