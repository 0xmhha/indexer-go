package port

import (
	"context"
	"errors"
	"fmt"
	"math/big"
	"strings"

	"github.com/ethereum/go-ethereum/common"

	"github.com/0xmhha/indexer-go/pkg/core/model"
)

// TransactionType represents the type of transaction relative to an address
type TransactionType int

const (
	// TxTypeAll includes both sent and received transactions
	TxTypeAll TransactionType = iota
	// TxTypeSent includes only transactions sent from the address
	TxTypeSent
	// TxTypeReceived includes only transactions received by the address
	TxTypeReceived
)

// TransactionFilter provides filtering options for transaction queries
type TransactionFilter struct {
	// FromBlock is the starting block number (inclusive)
	FromBlock uint64
	// ToBlock is the ending block number (inclusive)
	ToBlock uint64
	// MinValue is the minimum transaction value (inclusive)
	MinValue *big.Int
	// MaxValue is the maximum transaction value (inclusive)
	MaxValue *big.Int
	// TxType filters by transaction direction
	TxType TransactionType
	// SuccessOnly filters for successful transactions only
	SuccessOnly bool
	// IsFeeDelegated filters by fee delegation status (nil=ignore, true=fee delegated only, false=non-fee delegated only)
	IsFeeDelegated *bool
	// MethodID filters by function selector (first 4 bytes of input data, e.g., "0xa9059cbb")
	MethodID string
	// MinGasUsed is the minimum gas used filter (inclusive)
	MinGasUsed *uint64
	// MaxGasUsed is the maximum gas used filter (inclusive)
	MaxGasUsed *uint64
}

// TransactionWithReceipt combines a transaction with its receipt and location
type TransactionWithReceipt struct {
	// Transaction is the transaction data
	Transaction *model.Transaction
	// Receipt is the transaction receipt
	Receipt *model.Receipt
	// Location is the transaction location (block height, index)
	Location *TxLocation
}

// BalanceSnapshot represents a balance at a specific block
type BalanceSnapshot struct {
	// BlockNumber is the block number for this snapshot
	BlockNumber uint64
	// Balance is the account balance at this block
	Balance *big.Int
	// Delta is the change in balance (positive or negative)
	Delta *big.Int
	// TxHash is the transaction that caused the balance change (may be empty)
	TxHash common.Hash
}

// MinerStats represents mining statistics for a miner address
type MinerStats struct {
	// Address is the miner's address
	Address common.Address
	// BlockCount is the number of blocks mined
	BlockCount uint64
	// LastBlockNumber is the most recent block mined
	LastBlockNumber uint64
	// LastBlockTime is the timestamp of the last block mined
	LastBlockTime uint64
	// Percentage is the percentage of total blocks mined
	Percentage float64
	// TotalRewards is the total mining rewards in Wei
	TotalRewards *big.Int
}

// TokenBalance represents a token balance for an address
type TokenBalance struct {
	// ContractAddress is the token contract address
	ContractAddress common.Address
	// TokenType is the token standard (ERC20, ERC721, ERC1155)
	TokenType string
	// Balance is the token balance (for ERC20) or count (for ERC721)
	Balance *big.Int
	// TokenID is the token ID (for ERC721/ERC1155, empty string for ERC20)
	TokenID string
	// Name is the token name (e.g., "Wrapped Ether")
	Name string
	// Symbol is the token symbol (e.g., "WETH")
	Symbol string
	// Decimals is the number of decimals (for ERC20 only, nil for NFTs)
	Decimals *int
	// Metadata is additional token information as JSON string
	Metadata string
}

// GasStats represents gas usage statistics
type GasStats struct {
	// TotalGasUsed is the total gas used in the range
	TotalGasUsed uint64
	// TotalGasLimit is the total gas limit in the range
	TotalGasLimit uint64
	// AverageGasUsed is the average gas used per block
	AverageGasUsed uint64
	// AverageGasPrice is the average gas price
	AverageGasPrice *big.Int
	// BlockCount is the number of blocks in the range
	BlockCount uint64
	// TransactionCount is the number of transactions in the range whose
	// receipts are stored
	TransactionCount uint64
}

// AddressGasStats represents gas usage statistics for a specific address
type AddressGasStats struct {
	// Address is the address
	Address common.Address
	// TotalGasUsed is the total gas used by this address
	TotalGasUsed uint64
	// TransactionCount is the number of transactions
	TransactionCount uint64
	// AverageGasPerTx is the average gas per transaction
	AverageGasPerTx uint64
	// TotalFeesPaid is the total fees paid (gas * gasPrice)
	TotalFeesPaid *big.Int
}

// NetworkMetrics represents network activity metrics
type NetworkMetrics struct {
	// TPS is the transactions per second
	TPS float64
	// BlockTime is the average block time in seconds
	BlockTime float64
	// TotalBlocks is the total number of blocks
	TotalBlocks uint64
	// TotalTransactions is the total number of transactions
	TotalTransactions uint64
	// AverageBlockSize is the average block size in gas
	AverageBlockSize uint64
	// TimePeriod is the time period for this metric (in seconds)
	TimePeriod uint64
}

// AddressActivityStats represents activity statistics for an address
type AddressActivityStats struct {
	// Address is the address
	Address common.Address
	// TransactionCount is the total number of transactions
	TransactionCount uint64
	// TotalGasUsed is the total gas used
	TotalGasUsed uint64
	// LastActivityBlock is the most recent block with activity
	LastActivityBlock uint64
	// FirstActivityBlock is the first block with activity
	FirstActivityBlock uint64
}

// AddressStats represents aggregated statistics for an address
type AddressStats struct {
	// Address is the address
	Address common.Address
	// TotalTransactions is the total number of transactions
	TotalTransactions uint64
	// SentCount is the number of sent transactions
	SentCount uint64
	// ReceivedCount is the number of received transactions
	ReceivedCount uint64
	// SuccessCount is the number of successful transactions
	SuccessCount uint64
	// FailedCount is the number of failed transactions
	FailedCount uint64
	// TotalGasUsed is the total gas used across all transactions
	TotalGasUsed uint64
	// TotalGasCost is the total gas cost in wei (gasUsed * effectiveGasPrice)
	TotalGasCost *big.Int
	// TotalValueSent is the total value sent in wei
	TotalValueSent *big.Int
	// TotalValueReceived is the total value received in wei
	TotalValueReceived *big.Int
	// ContractInteractionCount is the number of transactions interacting with contracts
	ContractInteractionCount uint64
	// UniqueAddressCount is the number of unique addresses interacted with
	UniqueAddressCount uint64
	// FirstTransactionTimestamp is the timestamp of the first transaction (0 if none)
	FirstTransactionTimestamp uint64
	// LastTransactionTimestamp is the timestamp of the last transaction (0 if none)
	LastTransactionTimestamp uint64
}

// HistoricalReader provides read-only access to historical blockchain data
type HistoricalReader interface {
	// GetBlocksByTimeRange returns blocks within a time range, both ends
	// inclusive, in time order, one page at a time (see Page). It finds the
	// blocks stored with BlockWriter.SetBlock and those indexed with
	// SetBlockTimestamp.
	GetBlocksByTimeRange(ctx context.Context, fromTime, toTime uint64, page Page) ([]*model.Block, string, error)

	// GetBlockByTimestamp returns the first block at or after the given
	// timestamp, or the last block when every block is earlier. Callers turn
	// a time into a block bound with it, so it never returns a block before
	// the time while a later one exists.
	GetBlockByTimestamp(ctx context.Context, timestamp uint64) (*model.Block, error)

	// GetTransactionsByAddressFiltered returns one page of an address's
	// transactions that match filter, in the order they were indexed (see
	// Page). Offset counts matching transactions; a cursor continues after
	// the last match returned.
	GetTransactionsByAddressFiltered(ctx context.Context, addr common.Address, filter *TransactionFilter, page Page) ([]*TransactionWithReceipt, string, error)

	// GetAddressBalance returns the balance of an address at a specific block
	// If blockNumber is 0, returns the latest balance
	GetAddressBalance(ctx context.Context, addr common.Address, blockNumber uint64) (*big.Int, error)

	// GetBalanceHistory returns one page of an address's balance snapshots
	// between fromBlock and toBlock inclusive, in the order they were
	// recorded (see Page).
	GetBalanceHistory(ctx context.Context, addr common.Address, fromBlock, toBlock uint64, page Page) ([]BalanceSnapshot, string, error)

	// GetBlockCount returns the total number of indexed blocks
	GetBlockCount(ctx context.Context) (uint64, error)

	// GetTransactionCount returns the total number of indexed transactions
	GetTransactionCount(ctx context.Context) (uint64, error)

	// GetTopMiners returns the top miners by block count, equal ones in
	// address order (ascending), so a limit always cuts the same ones.
	// If fromBlock and toBlock are both 0, returns all-time statistics
	GetTopMiners(ctx context.Context, limit int, fromBlock, toBlock uint64) ([]MinerStats, error)

	// GetTokenBalances returns token balances for an address: the sum of each
	// token's Transfer events. The logs of the chain's native coin contract
	// are not added up. A token the chain defines as showing the native
	// balance is listed with it at the token's decimals, not with the sum of
	// its logs.
	// If tokenType is not empty, filters by token type ("ERC20", "ERC721", "ERC1155")
	GetTokenBalances(ctx context.Context, addr common.Address, tokenType string) ([]TokenBalance, error)

	// GetGasStatsByBlockRange returns gas usage statistics for a block range
	GetGasStatsByBlockRange(ctx context.Context, fromBlock, toBlock uint64) (*GasStats, error)

	// GetGasStatsByAddress returns gas usage statistics for a specific address
	GetGasStatsByAddress(ctx context.Context, addr common.Address, fromBlock, toBlock uint64) (*AddressGasStats, error)

	// GetTopAddressesByGasUsed returns the top addresses by total gas used,
	// equal ones in address order (ascending).
	GetTopAddressesByGasUsed(ctx context.Context, limit int, fromBlock, toBlock uint64) ([]AddressGasStats, error)

	// GetTopAddressesByTxCount returns the top addresses by transaction
	// count, equal ones in address order (ascending).
	GetTopAddressesByTxCount(ctx context.Context, limit int, fromBlock, toBlock uint64) ([]AddressActivityStats, error)

	// GetNetworkMetrics returns network activity metrics for a time range,
	// both ends inclusive. The totals cover every block in the range, so the
	// cost grows with the number of blocks; the scan stops with the
	// context's error when ctx is done.
	GetNetworkMetrics(ctx context.Context, fromTime, toTime uint64) (*NetworkMetrics, error)

	// GetAddressStats returns aggregated statistics for an address
	GetAddressStats(ctx context.Context, addr common.Address) (*AddressStats, error)
}

// HistoricalWriter provides write access for historical blockchain data
type HistoricalWriter interface {
	// SetBlockTimestamp indexes a block by timestamp
	SetBlockTimestamp(ctx context.Context, timestamp uint64, height uint64) error

	// UpdateBalance updates the balance for an address at a specific block
	UpdateBalance(ctx context.Context, addr common.Address, blockNumber uint64, delta *big.Int, txHash common.Hash) error

	// SetBalance sets the balance for an address at a specific block
	SetBalance(ctx context.Context, addr common.Address, blockNumber uint64, balance *big.Int) error
}

// ErrNegativeBalance is returned by UpdateBalance when a delta would make a
// balance negative: the indexed balance has diverged from the chain.
var ErrNegativeBalance = errors.New("storage: balance would become negative")

// BalanceSource reads an account's balance at a block from the node. A
// store given one (SetGenesisBalanceResolver) answers GetAddressBalance for
// an account with no recorded balance with its genesis allocation, which it
// does not store.
type BalanceSource interface {
	BalanceAt(ctx context.Context, account common.Address, blockNumber *big.Int) (*big.Int, error)
}

// GenesisLookupMaxBlock bounds the genesis lookup: only a balance asked for
// at a block below it is looked up.
const GenesisLookupMaxBlock = 1000

// BalanceRecordChecker reports whether a balance was ever recorded for an
// account, without the genesis lookup GetAddressBalance performs.
type BalanceRecordChecker interface {
	HasBalanceRecord(ctx context.Context, addr common.Address) (bool, error)
}

// BalancePrefetcher is a store that reads the balances (and whether each
// was recorded) of many accounts at once, for the block transaction bound
// to ctx, so the block's balance updates and record checks need no read
// each (a store across a network saves a round trip per account). It is
// optional: features call it when the store has it, and a store without a
// block transaction ignores it.
type BalancePrefetcher interface {
	PrefetchBalances(ctx context.Context, addrs []common.Address) error
}

// HistoricalStorage combines historical read and write interfaces
type HistoricalStorage interface {
	HistoricalReader
	HistoricalWriter
}

// Validate validates the transaction filter
func (f *TransactionFilter) Validate() error {
	if f.FromBlock > f.ToBlock {
		return fmt.Errorf("fromBlock (%d) cannot be greater than toBlock (%d)", f.FromBlock, f.ToBlock)
	}

	if f.MinValue != nil && f.MaxValue != nil {
		if f.MinValue.Cmp(f.MaxValue) > 0 {
			return fmt.Errorf("minValue cannot be greater than maxValue")
		}
	}

	if f.MinValue != nil && f.MinValue.Sign() < 0 {
		return fmt.Errorf("minValue cannot be negative")
	}

	if f.MaxValue != nil && f.MaxValue.Sign() < 0 {
		return fmt.Errorf("maxValue cannot be negative")
	}

	if f.MinGasUsed != nil && f.MaxGasUsed != nil {
		if *f.MinGasUsed > *f.MaxGasUsed {
			return fmt.Errorf("minGasUsed cannot be greater than maxGasUsed")
		}
	}

	return nil
}

// MatchTransaction checks if a transaction matches the filter criteria
func (f *TransactionFilter) MatchTransaction(tx *model.Transaction, receipt *model.Receipt, location *TxLocation, targetAddr common.Address) bool {
	// Check block range
	if location.BlockHeight < f.FromBlock || location.BlockHeight > f.ToBlock {
		return false
	}

	// Check transaction type: the sender as the chain reports it
	from := tx.From
	to := tx.To
	switch f.TxType {
	case TxTypeSent:
		if from != targetAddr {
			return false
		}
	case TxTypeReceived:
		if to == nil || *to != targetAddr {
			return false
		}
	case TxTypeAll:
		if from != targetAddr && (to == nil || *to != targetAddr) {
			return false
		}
	}

	// Check value range
	if f.MinValue != nil && valueOf(tx).Cmp(f.MinValue) < 0 {
		return false
	}

	if f.MaxValue != nil && valueOf(tx).Cmp(f.MaxValue) > 0 {
		return false
	}

	// Check success status
	if f.SuccessOnly && (receipt == nil || receipt.Status != model.ReceiptStatusSuccessful) {
		return false
	}

	// Check methodId
	if f.MethodID != "" {
		inputData := tx.Input
		if len(inputData) < 4 {
			return false
		}
		txMethodID := fmt.Sprintf("0x%x", inputData[:4])
		if !strings.EqualFold(txMethodID, f.MethodID) {
			return false
		}
	}

	// Check gas used range (skip transaction if receipt is nil when gas filter is set)
	if f.MinGasUsed != nil || f.MaxGasUsed != nil {
		if receipt == nil {
			return false
		}
		if f.MinGasUsed != nil && receipt.GasUsed < *f.MinGasUsed {
			return false
		}
		if f.MaxGasUsed != nil && receipt.GasUsed > *f.MaxGasUsed {
			return false
		}
	}

	return true
}

// valueOf returns the value a transaction transfers (zero when unset).
func valueOf(tx *model.Transaction) *big.Int {
	if tx.Value == nil {
		return new(big.Int)
	}
	return tx.Value
}

// DefaultTransactionFilter returns a default filter with no restrictions
func DefaultTransactionFilter() *TransactionFilter {
	return &TransactionFilter{
		FromBlock:   0,
		ToBlock:     ^uint64(0), // Max uint64
		MinValue:    nil,
		MaxValue:    nil,
		TxType:      TxTypeAll,
		SuccessOnly: false,
	}
}
