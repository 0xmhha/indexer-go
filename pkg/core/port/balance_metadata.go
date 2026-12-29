package port

import (
	"context"
	"sync"

	"github.com/ethereum/go-ethereum/common"
)

// LaterTokens collects the tokens of balance reads whose metadata only the
// node has, for a caller that must not ask it during the read: one that holds
// a query snapshot. A nil *LaterTokens collects nothing.
type LaterTokens struct {
	mu       sync.Mutex
	describe map[common.Address]func(context.Context, *TokenBalance)
}

type laterTokensKey struct{}

// WithLaterTokens returns a context whose GetTokenBalances asks no node. The
// answer then holds the tokens in the returned collection undescribed and
// whatever the type filter says, since their type is not known. The caller
// describes them afterwards, with Describe, and applies the filter.
func WithLaterTokens(ctx context.Context) (context.Context, *LaterTokens) {
	later := &LaterTokens{describe: map[common.Address]func(context.Context, *TokenBalance){}}
	return context.WithValue(ctx, laterTokensKey{}, later), later
}

// LaterTokensOf is the collection of ctx, nil when the node may be asked.
func LaterTokensOf(ctx context.Context) *LaterTokens {
	later, _ := ctx.Value(laterTokensKey{}).(*LaterTokens)
	return later
}

// Add records how a store describes the token contract.
func (l *LaterTokens) Add(contract common.Address, describe func(context.Context, *TokenBalance)) {
	if l == nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.describe[contract] = describe
}

// Has reports whether the token contract is still to be described.
func (l *LaterTokens) Has(contract common.Address) bool { return l.of(contract) != nil }

// Describe fills in tb when its token was left for later, asking the node.
func (l *LaterTokens) Describe(ctx context.Context, tb *TokenBalance) {
	if describe := l.of(tb.ContractAddress); describe != nil {
		describe(ctx, tb)
	}
}

func (l *LaterTokens) of(contract common.Address) func(context.Context, *TokenBalance) {
	if l == nil {
		return nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.describe[contract]
}
