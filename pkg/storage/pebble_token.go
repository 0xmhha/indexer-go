package storage

import (
	"context"

	"github.com/ethereum/go-ethereum/common"

	"github.com/0xmhha/indexer-go/internal/storage/history"
	"github.com/0xmhha/indexer-go/pkg/core/port"
)

// ============================================================================
// Token Balance Methods
// ============================================================================

// GetTokenBalances returns token balances for an address: the sum of each
// token's Transfer events, and the native balance for a native coin the chain
// defines as a token (history.TokenBalances).
func (s *PebbleStorage) GetTokenBalances(ctx context.Context, addr common.Address, tokenType string) ([]port.TokenBalance, error) {
	if err := s.ensureNotClosed(); err != nil {
		return nil, err
	}

	native := history.NewNativeCoin(s.nativeCoin, s.knownTokens)
	native.FeatureStates, native.Balance = s.FeatureStates, s.GetAddressBalance
	return history.TokenBalances(ctx, s, addr, tokenType, native, func(ctx context.Context, tb *port.TokenBalance) {
		s.applyTokenMetadata(ctx, tb, tb.ContractAddress)
	})
}
