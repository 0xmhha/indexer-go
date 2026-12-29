package history

import (
	"context"
	"errors"
	"fmt"
	"math/big"
	"slices"

	"github.com/ethereum/go-ethereum/common"

	"github.com/0xmhha/indexer-go/pkg/chains"
	"github.com/0xmhha/indexer-go/pkg/core/port"
)

// NativeCoin is what TokenBalances needs to know of the chain's native coin.
// The zero value is a chain without a contract or a view of it.
type NativeCoin struct {
	// Contract is the chain's native coin contract
	// (chains.NativeCoinContract); the zero address, which holds no
	// contract, for none.
	Contract common.Address
	// Views are the tokens that show the native balance
	// (chains.KnownToken.NativeView), in address order.
	Views []NativeView
	// Journal reports that balances come from the execution account
	// journal, whatever the feature state says.
	Journal bool
	// FeatureStates and Balance read the store (Balance at height 0 is the
	// latest balance). They are called only when Views is not empty.
	FeatureStates func(context.Context) (map[string]port.FeatureState, error)
	Balance       func(context.Context, common.Address, uint64) (*big.Int, error)
}

// NativeView is a token contract that shows the native balance.
type NativeView struct {
	Contract common.Address
	// Decimals is the token's decimals, 0 to chains.NativeDecimals.
	Decimals int
}

// amount returns the native balance at the token's decimals, truncated
// toward zero.
func (v NativeView) amount(balance *big.Int) *big.Int {
	unit := new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(chains.NativeDecimals-v.Decimals)), nil)
	return new(big.Int).Quo(balance, unit)
}

// NewNativeCoin returns the NativeCoin of a store that was given contract
// (the zero address for none) and the token metadata known of its chain
// profile.
func NewNativeCoin(contract common.Address, known map[common.Address]chains.KnownToken) NativeCoin {
	n := NativeCoin{Contract: contract}
	for token, t := range known {
		if t.NativeView {
			n.Views = append(n.Views, NativeView{Contract: token, Decimals: t.Decimals})
		}
	}
	slices.SortFunc(n.Views, func(a, b NativeView) int { return a.Contract.Cmp(b.Contract) })
	return n
}

// balance returns addr's native balance, or nil when the store cannot tell:
// balance.native does not cover every indexed block, or the execution
// journal does not cover the account.
func (n NativeCoin) balance(ctx context.Context, addr common.Address) (*big.Int, error) {
	if !n.Journal {
		states, err := n.FeatureStates(ctx)
		if err != nil {
			return nil, fmt.Errorf("failed to read the feature states: %w", err)
		}
		if !states[balanceFeature].Complete() {
			return nil, nil
		}
	}
	balance, err := n.Balance(ctx, addr, 0)
	if errors.Is(err, port.ErrExecutionCoverage) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("failed to get the native balance: %w", err)
	}
	return balance, nil
}

// balanceFeature is the feature that keeps the native balances.
const balanceFeature = "balance.native"
