package port

import (
	"context"
	"math/big"

	"github.com/ethereum/go-ethereum/common"
)

// TokenHolder represents a token holder's balance
type TokenHolder struct {
	TokenAddress  common.Address `json:"tokenAddress"`  // Token contract address
	HolderAddress common.Address `json:"holderAddress"` // Holder address
	Balance       *big.Int       `json:"balance"`       // Token balance
	LastUpdatedAt uint64         `json:"lastUpdatedAt"` // Block number when last updated
}

// TokenHolderStats represents aggregate stats for a token
type TokenHolderStats struct {
	TokenAddress   common.Address `json:"tokenAddress"`   // Token contract address
	HolderCount    int            `json:"holderCount"`    // Number of unique holders
	TransferCount  int            `json:"transferCount"`  // Total number of transfers
	LastActivityAt uint64         `json:"lastActivityAt"` // Block number of last activity
}

// MaxTokenBalance returns the largest balance a holder record holds,
// 2^256-1: what a uint256 can.
func MaxTokenBalance() *big.Int {
	return new(big.Int).Sub(new(big.Int).Lsh(big.NewInt(1), 256), big.NewInt(1))
}

type holderCorrectionsKey struct{}

// WithHolderCorrections returns ctx with report, which
// ProcessERC20TransferForHolders calls, on its own goroutine, for every
// balance it sets to a bound instead of what the events add up to.
func WithHolderCorrections(ctx context.Context, report func(token common.Address)) context.Context {
	return context.WithValue(ctx, holderCorrectionsKey{}, report)
}

// BoundTokenBalance brings a balance of token that a transfer computed into
// the range of a holder record, in place, and reports a correction to ctx's
// WithHolderCorrections. It is for ProcessERC20TransferForHolders
// implementations.
func BoundTokenBalance(ctx context.Context, token common.Address, balance *big.Int) {
	switch {
	case balance.Sign() < 0:
		balance.SetInt64(0)
	case balance.BitLen() > 256:
		balance.Set(MaxTokenBalance())
	default:
		return
	}
	if report, ok := ctx.Value(holderCorrectionsKey{}).(func(common.Address)); ok && report != nil {
		report(token)
	}
}

// TokenHolderIndexReader defines read operations for token holder indexing
type TokenHolderIndexReader interface {
	// GetTokenHolders returns one page of a token's holders, sorted by
	// balance (largest first; holders with equal balances in a fixed order)
	// (see Page). Limit <= 0 returns every holder. A cursor stays valid
	// while balances change: the next page continues after the balance and
	// holder the cursor ended at.
	GetTokenHolders(ctx context.Context, token common.Address, page Page) ([]*TokenHolder, string, error)

	// GetTokenHolderCount returns the number of unique holders for a token.
	GetTokenHolderCount(ctx context.Context, token common.Address) (int, error)

	// GetTokenBalance retrieves the balance of a specific holder for a token.
	// Returns ErrNotFound if the holder has no balance.
	GetTokenBalance(ctx context.Context, token, holder common.Address) (*big.Int, error)

	// GetTokenHolderStats retrieves aggregate statistics for a token.
	// Returns ErrNotFound if the token has no stats recorded.
	GetTokenHolderStats(ctx context.Context, token common.Address) (*TokenHolderStats, error)

	// GetHolderTokens returns one page of the tokens an address holds, in
	// token address order (see Page). Limit <= 0 returns every token.
	GetHolderTokens(ctx context.Context, holder common.Address, page Page) ([]*TokenHolder, string, error)
}

// TokenHolderIndexWriter defines write operations for token holder indexing
type TokenHolderIndexWriter interface {
	// UpdateTokenHolder updates the balance for a token holder.
	// Creates a new entry if the holder doesn't exist.
	// If balance becomes zero, the holder is removed from the active holders list.
	UpdateTokenHolder(ctx context.Context, holder *TokenHolder) error

	// UpdateTokenHolderStats updates the statistics for a token.
	// Creates a new entry if the token doesn't have stats yet.
	UpdateTokenHolderStats(ctx context.Context, stats *TokenHolderStats) error

	// ProcessERC20TransferForHolders processes an ERC20 transfer event and updates holder balances.
	// This is called during indexing to maintain holder balances: the value
	// leaves From and reaches To, the zero address holds nothing and a nil
	// value is zero. A balance stays between 0 and MaxTokenBalance; one the
	// events would take past a bound is reported (WithHolderCorrections).
	ProcessERC20TransferForHolders(ctx context.Context, transfer *ERC20Transfer) error
}

// TokenHolderIndexReaderWriter combines reader and writer interfaces
type TokenHolderIndexReaderWriter interface {
	TokenHolderIndexReader
	TokenHolderIndexWriter
}
