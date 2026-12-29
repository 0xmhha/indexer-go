package storage

import (
	"context"
	"math/big"

	"github.com/ethereum/go-ethereum/common"

	"github.com/0xmhha/indexer-go/pkg/core/port"
)

// GenesisBalanceConfigurer is implemented by storages that can answer the
// balance of an account without a recorded one with its genesis allocation.
type GenesisBalanceConfigurer interface {
	SetGenesisBalanceResolver(client port.BalanceSource)
}

// SetGenesisBalanceResolver enables the genesis lookup: GetAddressBalance
// answers an account with no balance recorded at or before an early block with
// the node's balance at block 0. The answer is not stored.
func (s *PebbleStorage) SetGenesisBalanceResolver(client port.BalanceSource) { s.genesis.Use(client) }

// GetAddressBalance returns the balance of addr at blockNumber (0 = latest),
// its genesis allocation when none is recorded and a resolver is set.
func (s *PebbleStorage) GetAddressBalance(ctx context.Context, addr common.Address, blockNumber uint64) (*big.Int, error) {
	balance, recorded, err := s.recordedBalance(ctx, addr, blockNumber)
	if err != nil || recorded {
		return balance, err
	}
	return s.genesis.Balance(ctx, addr, blockNumber, s.logger), nil
}
