package storage

import (
	"context"

	"github.com/0xmhha/indexer-go/internal/storage/history"
	"github.com/0xmhha/indexer-go/pkg/chains"
	"github.com/0xmhha/indexer-go/pkg/core/port"
	"github.com/ethereum/go-ethereum/common"
)

// KnownTokensConfigurer is implemented by stores that are told what their
// chain profile says about token contracts: the metadata it defines
// (chains.KnownTokenProfile) and the native coin contract
// (chains.NativeCoinProfile), whose Transfer logs token balances do not add
// up, nor those of a defined token that shows the native balance. The
// application calls the setters once, before the store serves reads; the
// store keeps the map and does not change it.
type KnownTokensConfigurer interface {
	SetKnownTokens(known map[common.Address]chains.KnownToken)
	SetNativeCoinContract(contract common.Address)
}

var _ KnownTokensConfigurer = (*PebbleStorage)(nil)

// SetKnownTokens implements KnownTokensConfigurer.
func (s *PebbleStorage) SetKnownTokens(known map[common.Address]chains.KnownToken) {
	s.knownTokens = known
}

// SetNativeCoinContract implements KnownTokensConfigurer.
func (s *PebbleStorage) SetNativeCoinContract(contract common.Address) {
	s.nativeCoin = contract
}

// ============================================================================
// Token Balance Helpers
// ============================================================================

// applyTokenMetadata fills in a token balance's metadata (history.DescribeToken).
func (s *PebbleStorage) applyTokenMetadata(ctx context.Context, tb *port.TokenBalance, contract common.Address) {
	tb.ContractAddress = contract
	history.DescribeToken(ctx, tb, s.knownTokens, s, s.tokenMetadataFetcher, s.logger)
}
