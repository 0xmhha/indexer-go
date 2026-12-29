// Package history computes the statistics of port.HistoricalReader from the
// storage ports (blocks, receipts, the address transaction list), so every
// store gives the same answers (refactoring plan R4-2). The stores keep what
// depends on their layout: the time index, balance history and paging.
package history

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math/big"
	"slices"
	"time"

	"github.com/ethereum/go-ethereum/common"
	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/pkg/chains"
	"github.com/0xmhha/indexer-go/pkg/core/model"
	"github.com/0xmhha/indexer-go/pkg/core/port"
)

// DefaultLimit is the number of entries the top lists return when they are
// given no limit.
const DefaultLimit = 10

// Source is what the statistics read.
type Source interface {
	port.BlockReader
	GetLatestHeight(ctx context.Context) (uint64, error)
	GetReceiptsByBlockNumber(ctx context.Context, blockNumber uint64) ([]*model.Receipt, error)
}

// TxGasPrice returns the gas price as go-ethereum reports it, which the
// statistics have always used: the fee cap (equal to the gas price of
// legacy and access-list transactions, whose fee cap is their gas price).
func TxGasPrice(tx *model.Transaction) *big.Int {
	if tx.GasFeeCap != nil {
		return tx.GasFeeCap
	}
	return tx.GasPrice
}

// ReceiptGasPrice returns the price a transaction paid per gas: the
// receipt's effective gas price, or the transaction's gas price when the
// receipt has none.
func ReceiptGasPrice(r *model.Receipt, tx *model.Transaction) *big.Int {
	if r != nil && r.EffectiveGasPrice != nil {
		return r.EffectiveGasPrice
	}
	return TxGasPrice(tx)
}

// checkRange rejects a block range that ends before it starts.
func checkRange(fromBlock, toBlock uint64) error {
	if fromBlock > toBlock {
		return fmt.Errorf("fromBlock (%d) cannot be greater than toBlock (%d)", fromBlock, toBlock)
	}
	return nil
}

// eachBlock calls fn with every stored block in [fromBlock, toBlock] and its
// receipts; a block or receipts that are not stored or do not decode are
// skipped (leftOut). Another failed read is returned, and the context's error
// once ctx ended, as what fn saw is then incomplete.
func eachBlock(ctx context.Context, s Source, fromBlock, toBlock uint64, fn func(height uint64, block *model.Block, receipts []*model.Receipt)) error {
	return eachHeight(ctx, s, fromBlock, toBlock, true, func(g *heightGroup, height uint64) error {
		block, err := g.block(ctx, height)
		if err != nil {
			return blockFailure(height, err)
		}
		receipts, err := g.receiptsOf(ctx, height)
		if err != nil {
			return receiptsFailure(height, err)
		}
		fn(height, block, receipts)
		return nil
	})
}

// blockFailure returns the failure a failed read of the block at height is to
// a statistic, nil when the block is left out.
func blockFailure(height uint64, err error) error {
	if leftOut(err) {
		return nil
	}
	return fmt.Errorf("failed to get block %d: %w", height, err)
}

// receiptsFailure is blockFailure for the receipts of the block at height.
func receiptsFailure(height uint64, err error) error {
	if leftOut(err) {
		return nil
	}
	return fmt.Errorf("failed to get the receipts of block %d: %w", height, err)
}

// eachPaid calls fn with every transaction of txs that has its receipt, the
// one carrying its hash, among receipts. A store leaves out a receipt it does
// not have, so the positions of the two lists need not agree.
func eachPaid(txs []*model.Transaction, receipts []*model.Receipt, fn func(*model.Transaction, *model.Receipt)) {
	// Built at the first transaction whose receipt is not at its position.
	var byHash map[common.Hash]*model.Receipt
	for i, tx := range txs {
		if byHash == nil {
			if i < len(receipts) && receipts[i] != nil && receipts[i].TxHash == tx.Hash {
				fn(tx, receipts[i])
				continue
			}
			byHash = make(map[common.Hash]*model.Receipt, len(receipts))
			for _, r := range receipts {
				if r != nil {
					byHash[r.TxHash] = r
				}
			}
		}
		if r, ok := byHash[tx.Hash]; ok {
			fn(tx, r)
		}
	}
}

// ========== Gas statistics ==========

// GasStatsByBlockRange implements HistoricalReader.GetGasStatsByBlockRange.
func GasStatsByBlockRange(ctx context.Context, s Source, fromBlock, toBlock uint64) (*port.GasStats, error) {
	if err := checkRange(fromBlock, toBlock); err != nil {
		return nil, err
	}

	stats := &port.GasStats{AverageGasPrice: big.NewInt(0)}
	totalGasPrice := big.NewInt(0)
	gasPriceCount := uint64(0)

	err := eachHeight(ctx, s, fromBlock, toBlock, true, func(g *heightGroup, height uint64) error {
		block, err := g.block(ctx, height)
		if err != nil {
			return blockFailure(height, err)
		}
		stats.BlockCount++
		stats.TotalGasLimit += block.GasLimit
		stats.TotalGasUsed += block.GasUsed

		// A block whose receipts are left out still counts.
		receipts, err := g.receiptsOf(ctx, height)
		if err != nil {
			return receiptsFailure(height, err)
		}
		stats.TransactionCount += uint64(len(receipts))
		eachPaid(block.Transactions, receipts, func(tx *model.Transaction, _ *model.Receipt) {
			if gasPrice := TxGasPrice(tx); gasPrice != nil && gasPrice.Sign() > 0 {
				totalGasPrice.Add(totalGasPrice, gasPrice)
				gasPriceCount++
			}
		})
		return nil
	})
	if err != nil {
		return nil, err
	}

	if stats.BlockCount > 0 {
		stats.AverageGasUsed = stats.TotalGasUsed / stats.BlockCount
	}
	if gasPriceCount > 0 {
		stats.AverageGasPrice.Div(totalGasPrice, new(big.Int).SetUint64(gasPriceCount))
	}
	return stats, nil
}

// addGas adds a sent transaction's gas and fee (at the price it paid) to
// stats.
func addGas(stats *port.AddressGasStats, tx *model.Transaction, receipt *model.Receipt) {
	stats.TotalGasUsed += receipt.GasUsed
	stats.TransactionCount++
	if gasPrice := ReceiptGasPrice(receipt, tx); gasPrice != nil {
		fee := new(big.Int).Mul(new(big.Int).SetUint64(receipt.GasUsed), gasPrice)
		stats.TotalFeesPaid.Add(stats.TotalFeesPaid, fee)
	}
}

// GasStatsByAddress implements HistoricalReader.GetGasStatsByAddress: the
// transactions addr sent in the range.
func GasStatsByAddress(ctx context.Context, s Source, addr common.Address, fromBlock, toBlock uint64) (*port.AddressGasStats, error) {
	if err := checkRange(fromBlock, toBlock); err != nil {
		return nil, err
	}
	stats := &port.AddressGasStats{Address: addr, TotalFeesPaid: big.NewInt(0)}
	err := eachBlock(ctx, s, fromBlock, toBlock, func(_ uint64, block *model.Block, receipts []*model.Receipt) {
		eachPaid(block.Transactions, receipts, func(tx *model.Transaction, receipt *model.Receipt) {
			if tx.From == addr {
				addGas(stats, tx, receipt)
			}
		})
	})
	if err != nil {
		return nil, err
	}
	if stats.TransactionCount > 0 {
		stats.AverageGasPerTx = stats.TotalGasUsed / stats.TransactionCount
	}
	return stats, nil
}

// TopAddressesByGasUsed implements HistoricalReader.GetTopAddressesByGasUsed:
// senders by gas used, most first, equal ones in address order.
func TopAddressesByGasUsed(ctx context.Context, s Source, limit int, fromBlock, toBlock uint64) ([]port.AddressGasStats, error) {
	if limit <= 0 {
		limit = DefaultLimit
	}
	if err := checkRange(fromBlock, toBlock); err != nil {
		return nil, err
	}

	bySender := make(map[common.Address]*port.AddressGasStats)
	err := eachBlock(ctx, s, fromBlock, toBlock, func(_ uint64, block *model.Block, receipts []*model.Receipt) {
		eachPaid(block.Transactions, receipts, func(tx *model.Transaction, receipt *model.Receipt) {
			stats, ok := bySender[tx.From]
			if !ok {
				stats = &port.AddressGasStats{Address: tx.From, TotalFeesPaid: big.NewInt(0)}
				bySender[tx.From] = stats
			}
			addGas(stats, tx, receipt)
		})
	})
	if err != nil {
		return nil, err
	}

	result := make([]port.AddressGasStats, 0, len(bySender))
	for _, stats := range bySender {
		if stats.TransactionCount > 0 {
			stats.AverageGasPerTx = stats.TotalGasUsed / stats.TransactionCount
		}
		result = append(result, *stats)
	}
	slices.SortFunc(result, func(a, b port.AddressGasStats) int {
		return cmp.Or(cmp.Compare(b.TotalGasUsed, a.TotalGasUsed), a.Address.Cmp(b.Address))
	})
	if len(result) > limit {
		result = result[:limit]
	}
	return result, nil
}

// TopAddressesByTxCount implements HistoricalReader.GetTopAddressesByTxCount:
// senders by transactions sent, most first, equal ones in address order.
func TopAddressesByTxCount(ctx context.Context, s Source, limit int, fromBlock, toBlock uint64) ([]port.AddressActivityStats, error) {
	if limit <= 0 {
		limit = DefaultLimit
	}
	if err := checkRange(fromBlock, toBlock); err != nil {
		return nil, err
	}

	bySender := make(map[common.Address]*port.AddressActivityStats)
	err := eachBlock(ctx, s, fromBlock, toBlock, func(height uint64, block *model.Block, receipts []*model.Receipt) {
		eachPaid(block.Transactions, receipts, func(tx *model.Transaction, receipt *model.Receipt) {
			stats, ok := bySender[tx.From]
			if !ok {
				stats = &port.AddressActivityStats{Address: tx.From, FirstActivityBlock: height}
				bySender[tx.From] = stats
			}
			stats.TransactionCount++
			stats.TotalGasUsed += receipt.GasUsed
			stats.LastActivityBlock = max(stats.LastActivityBlock, height)
			stats.FirstActivityBlock = min(stats.FirstActivityBlock, height)
		})
	})
	if err != nil {
		return nil, err
	}

	result := make([]port.AddressActivityStats, 0, len(bySender))
	for _, stats := range bySender {
		result = append(result, *stats)
	}
	slices.SortFunc(result, func(a, b port.AddressActivityStats) int {
		return cmp.Or(cmp.Compare(b.TransactionCount, a.TransactionCount), a.Address.Cmp(b.Address))
	})
	if len(result) > limit {
		result = result[:limit]
	}
	return result, nil
}

// ========== Miners ==========

// TopMiners implements HistoricalReader.GetTopMiners: blocks per miner in
// the range (all blocks when both bounds are 0; the range stops at the
// head), their share, the last block, and the fees paid in their blocks (gas
// used * price paid; how a chain shares them out is not considered), most
// blocks first, equal ones in address order.
func TopMiners(ctx context.Context, s Source, limit int, fromBlock, toBlock uint64) ([]port.MinerStats, error) {
	latest, err := s.GetLatestHeight(ctx)
	if err != nil {
		if errors.Is(err, port.ErrNotFound) {
			return []port.MinerStats{}, nil
		}
		return nil, fmt.Errorf("failed to get latest height: %w", err)
	}
	end := toBlock
	if toBlock == 0 || toBlock > latest {
		end = latest
	}
	if fromBlock > end {
		return []port.MinerStats{}, nil
	}

	byMiner := make(map[common.Address]*port.MinerStats)
	totalBlocks := uint64(0)
	err = eachHeight(ctx, s, fromBlock, end, true, func(g *heightGroup, height uint64) error {
		block, err := g.block(ctx, height)
		if err != nil {
			return blockFailure(height, err)
		}
		totalBlocks++
		stats, ok := byMiner[block.Miner]
		if !ok {
			stats = &port.MinerStats{Address: block.Miner, TotalRewards: big.NewInt(0)}
			byMiner[block.Miner] = stats
		}
		stats.BlockCount++
		if height > stats.LastBlockNumber {
			stats.LastBlockNumber = height
			stats.LastBlockTime = block.Time
		}
		return addBlockFees(ctx, g, block, stats)
	})
	if err != nil {
		return nil, err
	}

	if limit <= 0 {
		limit = DefaultLimit
	}
	result := make([]port.MinerStats, 0, len(byMiner))
	for _, stats := range byMiner {
		stats.Percentage = float64(stats.BlockCount) / float64(totalBlocks) * 100.0
		result = append(result, *stats)
	}
	slices.SortFunc(result, func(a, b port.MinerStats) int {
		return cmp.Or(cmp.Compare(b.BlockCount, a.BlockCount), a.Address.Cmp(b.Address))
	})
	if len(result) > limit {
		result = result[:limit]
	}
	return result, nil
}

// addBlockFees adds the fees of a block's transactions (gas used * price
// paid, ReceiptGasPrice) to the miner's rewards.
func addBlockFees(ctx context.Context, g *heightGroup, block *model.Block, stats *port.MinerStats) error {
	receipts, err := g.receiptsOf(ctx, block.Number)
	if err != nil {
		return receiptsFailure(block.Number, err)
	}
	eachPaid(block.Transactions, receipts, func(tx *model.Transaction, receipt *model.Receipt) {
		if gasPrice := ReceiptGasPrice(receipt, tx); gasPrice != nil && receipt.GasUsed > 0 {
			fee := new(big.Int).Mul(gasPrice, new(big.Int).SetUint64(receipt.GasUsed))
			stats.TotalRewards.Add(stats.TotalRewards, fee)
		}
	})
	return nil
}

// ========== Network metrics ==========

// NetworkMetrics implements HistoricalReader.GetNetworkMetrics over the
// blocks of the time range, which blocks yields in time order.
func NetworkMetrics(ctx context.Context, fromTime, toTime uint64, blocks func(yield func(*model.Block) error) error) (*port.NetworkMetrics, error) {
	if fromTime > toTime {
		return nil, fmt.Errorf("fromTime (%d) cannot be greater than toTime (%d)", fromTime, toTime)
	}

	metrics := &port.NetworkMetrics{TimePeriod: toTime - fromTime}
	totalGasUsed := uint64(0)
	var firstBlockTime, lastBlockTime uint64
	err := blocks(func(block *model.Block) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if metrics.TotalBlocks == 0 {
			firstBlockTime = block.Time
		}
		lastBlockTime = block.Time
		metrics.TotalBlocks++
		metrics.TotalTransactions += uint64(len(block.Transactions))
		totalGasUsed += block.GasUsed
		return nil
	})
	if err != nil {
		return nil, err
	}
	if metrics.TotalBlocks == 0 {
		return metrics, nil
	}

	metrics.AverageBlockSize = totalGasUsed / metrics.TotalBlocks
	if metrics.TotalBlocks > 1 {
		if timeDiff := lastBlockTime - firstBlockTime; timeDiff > 0 {
			metrics.BlockTime = float64(timeDiff) / float64(metrics.TotalBlocks-1)
			metrics.TPS = float64(metrics.TotalTransactions) / float64(timeDiff)
		}
	}
	return metrics, nil
}

// ========== Token balances ==========

// transferTopic is the topic of ERC-20 and ERC-721 Transfer events.
var transferTopic = common.HexToHash(port.ERC20TransferTopic)

// TokenBalances implements HistoricalReader.GetTokenBalances: the net amount
// of the ERC-20 Transfer logs to and from addr per contract over every stored
// block, positive balances only, in address order. The logs of native's contract and of its
// views are not added up, since they miss gas, fee income, genesis
// allocations, mints and burns. Each view is listed last, in address order,
// with the native balance at its decimals (NativeCoin). describe fills in the
// token's name, symbol, decimals, type and metadata as the store knows them;
// the type filter applies after it (ERC20 by default), or is left to the
// caller for the tokens it describes itself (port.WithLaterTokens).
func TokenBalances(ctx context.Context, s Source, addr common.Address, tokenType string, native NativeCoin, describe func(context.Context, *port.TokenBalance)) ([]port.TokenBalance, error) {
	latest, err := s.GetLatestHeight(ctx)
	if err != nil {
		if errors.Is(err, port.ErrNotFound) {
			return []port.TokenBalance{}, nil
		}
		return nil, fmt.Errorf("failed to get latest height: %w", err)
	}

	balances := make(map[common.Address]*big.Int)
	err = eachHeight(ctx, s, 0, latest, false, func(g *heightGroup, height uint64) error {
		receipts, err := g.receiptsOf(ctx, height)
		if err != nil {
			return receiptsFailure(height, err)
		}
		for _, receipt := range receipts {
			addTransfers(receipt, addr, balances)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}

	if native.Contract != (common.Address{}) {
		delete(balances, native.Contract)
	}
	for _, view := range native.Views {
		delete(balances, view.Contract)
	}

	later := port.LaterTokensOf(ctx)
	result := make([]port.TokenBalance, 0, len(balances))
	add := func(contract common.Address, balance *big.Int) {
		if balance.Sign() <= 0 {
			return
		}
		tb := port.TokenBalance{
			ContractAddress: contract,
			TokenType:       string(port.TokenStandardERC20),
			Balance:         balance,
		}
		if describe != nil {
			describe(ctx, &tb)
		}
		if tokenType == "" || tokenType == tb.TokenType || later.Has(contract) {
			result = append(result, tb)
		}
	}
	for _, contract := range slices.SortedFunc(maps.Keys(balances), common.Address.Cmp) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		add(contract, balances[contract])
	}
	// The views have type ERC20, so another filter needs no read.
	if len(native.Views) > 0 && (tokenType == "" || tokenType == string(port.TokenStandardERC20)) {
		balance, err := native.balance(ctx, addr)
		if err != nil {
			return nil, err
		}
		if balance != nil {
			for _, view := range native.Views {
				if err := ctx.Err(); err != nil {
					return nil, err
				}
				add(view.Contract, view.amount(balance))
			}
		}
	}
	// A description cut short by the context is not an answer.
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return result, nil
}

// addTransfers applies a receipt's ERC-20 Transfer logs to and from addr to
// the balances per contract. An ERC-20 transfer has three topics; ERC-721
// adds the token id as a fourth.
func addTransfers(receipt *model.Receipt, addr common.Address, balances map[common.Address]*big.Int) {
	if receipt == nil {
		return
	}
	for _, log := range receipt.Logs {
		if len(log.Topics) != 3 || log.Topics[0] != transferTopic || len(log.Data) < 32 {
			continue
		}
		from := common.BytesToAddress(log.Topics[1].Bytes())
		to := common.BytesToAddress(log.Topics[2].Bytes())
		if from != addr && to != addr {
			continue
		}
		value := new(big.Int).SetBytes(log.Data[:32])
		balance, ok := balances[log.Address]
		if !ok {
			balance = big.NewInt(0)
			balances[log.Address] = balance
		}
		// Both apply to a transfer to oneself, which nets to nothing.
		if to == addr {
			balance.Add(balance, value)
		}
		if from == addr {
			balance.Sub(balance, value)
		}
	}
}

// ========== Address transactions ==========

// AddressStats implements HistoricalReader.GetAddressStats over addr's
// transaction list, which hashes yields in order. The list is read in groups
// of maxAddressGroup, so it costs a read per group rather than per entry.
func AddressStats(ctx context.Context, s TransactionBatchReader, addr common.Address, hashes func(yield func(common.Hash) error) error) (*port.AddressStats, error) {
	stats := &port.AddressStats{
		Address:            addr,
		TotalGasCost:       big.NewInt(0),
		TotalValueSent:     big.NewInt(0),
		TotalValueReceived: big.NewInt(0),
	}
	counterparties := make(map[common.Address]bool)

	pending := make([]AddressEntry, 0, maxAddressGroup)
	addPending := func() error {
		err := addAddressGroup(ctx, s, addr, pending, stats, counterparties)
		pending = pending[:0]
		return err
	}
	err := hashes(func(txHash common.Hash) error {
		pending = append(pending, AddressEntry{Hash: txHash})
		if len(pending) < maxAddressGroup {
			return nil
		}
		return addPending()
	})
	if err == nil {
		err = addPending()
	}
	if err != nil {
		return nil, err
	}
	stats.UniqueAddressCount = uint64(len(counterparties))
	return stats, nil
}

// addAddressGroup adds the transactions of entries to addr's statistics. A
// transaction, receipt or block time that is not stored or does not decode is
// left out (leftOut). Another failed read is returned, and the context's error
// once ctx ended.
func addAddressGroup(ctx context.Context, s TransactionBatchReader, addr common.Address, entries []AddressEntry,
	stats *port.AddressStats, counterparties map[common.Address]bool) error {
	group, err := readAddressGroup(ctx, s, entries)
	if err != nil {
		return err
	}
	times := blockTimes(ctx, s, group.locations)
	for i, e := range entries {
		// The model keeps the sender and hash the chain reports, and the
		// fee payer of fee delegation transactions.
		tx, location, err := group.readTransaction(ctx, i, e.Hash)
		if err != nil {
			if leftOut(err) {
				continue
			}
			return fmt.Errorf("failed to get transaction: %w", err)
		}
		receipt, err := group.receipt(ctx, i, e.Hash)
		if err != nil {
			if !leftOut(err) {
				return fmt.Errorf("failed to get receipt: %w", err)
			}
			receipt = nil
		}
		addTransaction(stats, counterparties, addr, tx, receipt)

		if location == nil {
			continue
		}
		ts, ok := times[location.BlockHeight]
		if !ok {
			block, err := s.GetBlock(ctx, location.BlockHeight)
			if err != nil {
				if err := blockFailure(location.BlockHeight, err); err != nil {
					return err
				}
				continue
			}
			if block == nil {
				continue
			}
			ts = block.Time
		}
		if stats.FirstTransactionTimestamp == 0 || ts < stats.FirstTransactionTimestamp {
			stats.FirstTransactionTimestamp = ts
		}
		if ts > stats.LastTransactionTimestamp {
			stats.LastTransactionTimestamp = ts
		}
	}
	return ctx.Err()
}

// addTransaction adds one of addr's transactions and its receipt (nil when
// none could be read) to the statistics.
func addTransaction(stats *port.AddressStats, counterparties map[common.Address]bool, addr common.Address,
	tx *model.Transaction, receipt *model.Receipt) {
	value := tx.Value
	if value == nil {
		value = new(big.Int)
	}
	succeeded := receipt != nil && receipt.Status == model.ReceiptStatusSuccessful

	stats.TotalTransactions++

	// Sent vs received. A failed transaction moves no value.
	if tx.From == addr {
		stats.SentCount++
		if succeeded {
			stats.TotalValueSent.Add(stats.TotalValueSent, value)
		}
		if tx.To != nil {
			counterparties[*tx.To] = true
		}
	}
	if tx.To != nil && *tx.To == addr {
		stats.ReceivedCount++
		if succeeded {
			stats.TotalValueReceived.Add(stats.TotalValueReceived, value)
		}
		counterparties[tx.From] = true
	}

	if receipt != nil {
		if succeeded {
			stats.SuccessCount++
		} else {
			stats.FailedCount++
		}
		// Gas is counted for the account that paid it: the sender, or
		// the fee payer of a fee delegation transaction.
		if chains.GasPayer(tx) == addr {
			stats.TotalGasUsed += receipt.GasUsed
			if receipt.EffectiveGasPrice != nil {
				cost := new(big.Int).Mul(new(big.Int).SetUint64(receipt.GasUsed), receipt.EffectiveGasPrice)
				stats.TotalGasCost.Add(stats.TotalGasCost, cost)
			}
		}
	}

	// Contract interaction: input data and a target address.
	if tx.To != nil && len(tx.Input) > 0 {
		stats.ContractInteractionCount++
	}
}

// TokenMetadataStore is the token metadata a store keeps.
type TokenMetadataStore interface {
	port.TokenMetadataReader
	port.TokenMetadataWriter
}

// DescribeToken fills in a token balance's name, symbol, decimals, type and
// metadata, from the first source that has them: known, the metadata the
// store's chain profile defines (chains.KnownTokenProfile; nil for none),
// the stored metadata, or the node through fetcher (when not nil), whose
// answer is stored for later reads. A known token without name and symbol
// takes them, and its metadata, from the later sources; its decimals stay
// the known ones, and a native view stays an ERC20.
//
// With port.WithLaterTokens the node is not asked: a token that needs it is
// left as it is and collected. Describing it then asks the node only.
func DescribeToken(ctx context.Context, tb *port.TokenBalance, known map[common.Address]chains.KnownToken, store TokenMetadataStore, fetcher port.TokenMetadataFetcher, logger *zap.Logger) {
	later := port.LaterTokensOf(ctx)
	if later == nil || fetcher == nil {
		describeToken(ctx, tb, known, store, fetcher, logger)
		return
	}
	if !describeToken(ctx, tb, known, store, nil, logger) {
		later.Add(tb.ContractAddress, func(ctx context.Context, tb *port.TokenBalance) {
			describeToken(ctx, tb, known, nodeMetadata{}, fetcher, logger)
		})
	}
}

// describeToken is DescribeToken for a caller that may ask the node. It
// reports whether a source had the metadata.
func describeToken(ctx context.Context, tb *port.TokenBalance, known map[common.Address]chains.KnownToken, store TokenMetadataStore, fetcher port.TokenMetadataFetcher, logger *zap.Logger) bool {
	t, ok := known[tb.ContractAddress]
	if !ok {
		return describeFromStoreOrNode(ctx, tb, store, fetcher, logger)
	}
	described := true
	if t.Name == "" && t.Symbol == "" {
		described = describeFromStoreOrNode(ctx, tb, store, fetcher, logger)
		if t.NativeView {
			tb.TokenType = string(port.TokenStandardERC20)
		}
	} else {
		tb.Name, tb.Symbol = t.Name, t.Symbol
	}
	decimals := t.Decimals
	tb.Decimals = &decimals
	return described
}

// nodeMetadata is the store of a token described after the query snapshot that
// left it for later. It has none: the snapshot had none, and what was stored
// since is newer than the rest of the answer. It keeps none: a snapshot is
// read only, so what is read on its behalf is not stored either.
type nodeMetadata struct{ TokenMetadataStore }

func (nodeMetadata) GetTokenMetadata(context.Context, common.Address) (*port.TokenMetadata, error) {
	return nil, port.ErrNotFound
}

func (nodeMetadata) SaveTokenMetadata(context.Context, *port.TokenMetadata) error {
	return port.ErrReadOnly
}

// describeFromStoreOrNode fills in tb from the stored metadata, or else from the node
// (DescribeToken), and reports whether one had it.
func describeFromStoreOrNode(ctx context.Context, tb *port.TokenBalance, store TokenMetadataStore, fetcher port.TokenMetadataFetcher, logger *zap.Logger) bool {
	contract := tb.ContractAddress
	if md, err := store.GetTokenMetadata(ctx, contract); err == nil && md != nil {
		applyMetadata(tb, md)
		return true
	}
	if fetcher == nil {
		return false
	}
	md, err := fetcher.FetchTokenMetadata(ctx, contract)
	if err != nil || md == nil {
		return false
	}
	applyMetadata(tb, md)
	if err := store.SaveTokenMetadata(ctx, md); err != nil {
		if errors.Is(err, port.ErrReadOnly) {
			return true // an API process: the indexing process stores metadata
		}
		logger.Warn("Failed to cache fetched token metadata", zap.String("contract", contract.Hex()), zap.Error(err))
		return true
	}
	logger.Info("Cached on-demand fetched token metadata",
		zap.String("contract", contract.Hex()),
		zap.String("name", md.Name),
		zap.String("symbol", md.Symbol),
		zap.Uint8("decimals", md.Decimals),
	)
	return true
}

// applyMetadata copies stored or fetched token metadata into tb.
func applyMetadata(tb *port.TokenBalance, md *port.TokenMetadata) {
	tb.Name = md.Name
	tb.Symbol = md.Symbol
	decimals := int(md.Decimals)
	tb.Decimals = &decimals
	if md.Standard != "" {
		tb.TokenType = string(md.Standard)
	}
	tb.Metadata = TokenMetadataJSON(md)
}

// TokenMetadataJSON returns the metadata beyond name, symbol and decimals as
// a JSON object, "" when there is none.
func TokenMetadataJSON(md *port.TokenMetadata) string {
	if md == nil {
		return ""
	}
	m := make(map[string]interface{})
	if md.BaseURI != "" {
		m["baseURI"] = md.BaseURI
	}
	if md.TotalSupply != nil && md.TotalSupply.Sign() > 0 {
		m["totalSupply"] = md.TotalSupply.String()
	}
	if md.SupportsERC165 {
		m["supportsERC165"] = true
	}
	if md.SupportsMetadata {
		m["supportsMetadata"] = true
	}
	if md.SupportsEnumerable {
		m["supportsEnumerable"] = true
	}
	if !md.CreatedAt.IsZero() {
		m["createdAt"] = md.CreatedAt.Format(time.RFC3339)
	}
	if len(m) == 0 {
		return ""
	}
	b, err := json.Marshal(m)
	if err != nil {
		return ""
	}
	return string(b)
}
