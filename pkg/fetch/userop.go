package fetch

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"math/big"
	"time"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/internal/userop"
	"github.com/0xmhha/indexer-go/pkg/core/port"
)

// UserOpIndexer defines the interface for indexing ERC-4337 UserOperations
type UserOpIndexer interface {
	port.UserOpIndexWriter
	port.UserOpIndexReader
}

// UserOpProcessor handles processing of ERC-4337 UserOperations from blocks
type UserOpProcessor struct {
	logger  *zap.Logger
	storage UserOpIndexer
	// entryPoints are the EntryPoint contracts whose events are indexed,
	// with their versions.
	entryPoints map[common.Address]userop.EntryPointVersion
}

// NewUserOpProcessor creates a new UserOp processor that indexes the known
// EntryPoints (userop.KnownEntryPoints).
func NewUserOpProcessor(logger *zap.Logger, storage UserOpIndexer) *UserOpProcessor {
	return &UserOpProcessor{
		logger:      logger.Named("userop"),
		storage:     storage,
		entryPoints: userop.KnownEntryPoints,
	}
}

// SetEntryPoints replaces the EntryPoints whose events are indexed. Call it
// before the first block; the map is not copied.
func (p *UserOpProcessor) SetEntryPoints(entryPoints map[common.Address]userop.EntryPointVersion) {
	p.entryPoints = entryPoints
}

// ProcessUserOpsFromBlock processes all ERC-4337 UserOperations from a block's receipts.
// It scans all transaction receipts for known EntryPoint event logs and extracts UserOp data.
func (p *UserOpProcessor) ProcessUserOpsFromBlock(
	ctx context.Context,
	block *types.Block,
	receipts types.Receipts,
) error {
	receiptMap := make(map[common.Hash]*types.Receipt, len(receipts))
	for _, receipt := range receipts {
		if receipt != nil {
			receiptMap[receipt.TxHash] = receipt
		}
	}
	var bundles []UserOpBundle
	for _, tx := range block.Transactions() {
		if receipt, ok := receiptMap[tx.Hash()]; ok && receipt != nil {
			bundles = append(bundles, UserOpBundle{Sender: getTransactionSender(tx), Receipt: receipt})
		}
	}
	return p.ProcessUserOps(ctx, block.NumberU64(), block.Hash(), block.Time(), bundles)
}

// UserOpBundle is one transaction of a block that may carry UserOperations:
// its sender (the bundler) and its receipt.
type UserOpBundle struct {
	Sender  common.Address
	Receipt *types.Receipt
}

// ProcessUserOps processes the UserOperations of a block given by number,
// hash and time, so the caller supplies the hash the chain reports (the
// go-ethereum block hash is wrong for WBFT blocks, D16).
func (p *UserOpProcessor) ProcessUserOps(
	ctx context.Context,
	blockNumber uint64,
	blockHash common.Hash,
	blockTimestamp uint64,
	txs []UserOpBundle,
) error {
	blockTime := time.Unix(int64(blockTimestamp), 0).UTC() // stored: the same whatever the host time zone

	var allOps []*userop.UserOperation
	bundlerTxCounts := make(map[common.Address]int) // Track bundles per bundler in this block

	for _, t := range txs {
		receipt := t.Receipt

		// Check if this transaction contains any EntryPoint events
		entryPointAddr, version := p.detectEntryPointTx(receipt)
		if entryPointAddr == (common.Address{}) {
			continue
		}

		bundler := t.Sender

		// Track that this bundler submitted a bundle
		bundlerTxCounts[bundler]++

		// Parse UserOperationEvent logs from this receipt
		ops := p.parseUserOpsFromReceipt(receipt, entryPointAddr, version, bundler, blockNumber, blockHash, blockTime)
		allOps = append(allOps, ops...)
	}

	if len(allOps) == 0 {
		return nil
	}

	// Save all UserOps in batch
	if err := p.storage.SaveUserOps(ctx, allOps); err != nil {
		p.logger.Error("Failed to save UserOperations",
			zap.Uint64("blockNumber", blockNumber),
			zap.Int("count", len(allOps)),
			zap.Error(err))
		return err
	}

	// Update stats for bundlers, paymasters, factories, and smart accounts
	// Storage errors fail the block so it is retried (defect D5): stats
	// skipped once, or reset from a failed read, would stay wrong.
	if err := p.updateStats(ctx, allOps, bundlerTxCounts); err != nil {
		return fmt.Errorf("update ERC-4337 stats of block %d: %w", blockNumber, err)
	}

	p.logger.Info("Indexed ERC-4337 UserOperations",
		zap.Uint64("blockNumber", blockNumber),
		zap.Int("userOpCount", len(allOps)))

	return nil
}

// detectEntryPointTx checks if a transaction receipt contains events of an indexed EntryPoint.
// Returns the EntryPoint address and version if found.
func (p *UserOpProcessor) detectEntryPointTx(receipt *types.Receipt) (common.Address, string) {
	for _, log := range receipt.Logs {
		if len(log.Topics) > 0 && log.Topics[0] == userop.UserOperationEventSig {
			if v, ok := p.entryPoints[log.Address]; ok {
				return log.Address, string(v)
			}
		}
	}
	return common.Address{}, ""
}

// parseUserOpsFromReceipt extracts UserOperation records from a receipt's logs.
func (p *UserOpProcessor) parseUserOpsFromReceipt(
	receipt *types.Receipt,
	entryPoint common.Address,
	epVersion string,
	bundler common.Address,
	blockNumber uint64,
	blockHash common.Hash,
	blockTime time.Time,
) []*userop.UserOperation {
	var ops []*userop.UserOperation

	// Collect AccountDeployed events for factory detection
	accountDeployedMap := make(map[common.Hash]*accountDeployedInfo)
	// Collect revert reasons
	revertReasonMap := make(map[common.Hash][]byte)

	for _, log := range receipt.Logs {
		if log.Address != entryPoint || len(log.Topics) == 0 {
			continue
		}

		switch log.Topics[0] {
		case userop.AccountDeployedSig:
			if len(log.Topics) >= 3 && len(log.Data) >= 64 {
				opHash := log.Topics[1]
				info := &accountDeployedInfo{}
				// factory is first 32-byte word in data (padded address)
				factoryAddr := common.BytesToAddress(log.Data[12:32])
				if factoryAddr != (common.Address{}) {
					info.factory = &factoryAddr
				}
				// paymaster is second 32-byte word in data
				paymasterAddr := common.BytesToAddress(log.Data[44:64])
				if paymasterAddr != (common.Address{}) {
					info.paymaster = &paymasterAddr
				}
				accountDeployedMap[opHash] = info
			}

		case userop.UserOperationRevertReasonSig:
			if len(log.Topics) >= 3 && len(log.Data) >= 64 {
				opHash := log.Topics[1]
				// Data layout: nonce (32 bytes) + offset (32 bytes) + length (32 bytes) + revert reason bytes
				if len(log.Data) >= 96 {
					// ABI decode: skip nonce (32) + offset (32) + length (32), then read bytes
					// Compared with the bytes that remain: adding to the
					// length could wrap.
					length := new(big.Int).SetBytes(log.Data[64:96])
					if length.IsUint64() && length.Uint64() <= uint64(len(log.Data)-96) {
						revertReasonMap[opHash] = log.Data[96 : 96+length.Uint64()]
					}
				}
			}
		}
	}

	// Now parse UserOperationEvent logs
	var bundleIndex uint32
	for _, log := range receipt.Logs {
		if log.Address != entryPoint || len(log.Topics) == 0 {
			continue
		}

		if log.Topics[0] != userop.UserOperationEventSig {
			continue
		}

		// UserOperationEvent(bytes32 indexed userOpHash, address indexed sender, address indexed paymaster, uint256 nonce, bool success, uint256 actualGasCost, uint256 actualGasUsed)
		if len(log.Topics) < 4 || len(log.Data) < 128 {
			p.logger.Warn("Invalid UserOperationEvent log",
				zap.String("txHash", receipt.TxHash.Hex()),
				zap.Int("logIndex", int(log.Index)))
			continue
		}

		opHash := log.Topics[1]
		sender := common.BytesToAddress(log.Topics[2].Bytes())
		paymasterAddr := common.BytesToAddress(log.Topics[3].Bytes())

		// Decode data: nonce (32) + success (32) + actualGasCost (32) + actualGasUsed (32)
		nonce := new(big.Int).SetBytes(log.Data[0:32])
		success := new(big.Int).SetBytes(log.Data[32:64]).Uint64() != 0
		actualGasCost := new(big.Int).SetBytes(log.Data[64:96])
		actualGasUsed := new(big.Int).SetBytes(log.Data[96:128])

		// Determine paymaster
		var paymaster *common.Address
		if paymasterAddr != (common.Address{}) {
			paymaster = &paymasterAddr
		}

		// Determine factory from AccountDeployed event
		var factory *common.Address
		if info, ok := accountDeployedMap[opHash]; ok {
			factory = info.factory
		}

		// Determine sponsor type
		sponsorType := userop.DetermineSponsorType(paymaster)

		op := &userop.UserOperation{
			Hash:                 common.Hash(opHash),
			Sender:               sender,
			Nonce:                nonce.String(),
			CallData:             nil, // Not available from events
			CallGasLimit:         "0",
			VerificationGasLimit: "0",
			PreVerificationGas:   "0",
			MaxFeePerGas:         "0",
			MaxPriorityFeePerGas: "0",
			Signature:            nil,
			EntryPoint:           entryPoint,
			EntryPointVersion:    epVersion,
			TransactionHash:      receipt.TxHash,
			BlockNumber:          blockNumber,
			BlockHash:            blockHash,
			BundleIndex:          bundleIndex,
			Bundler:              bundler,
			Factory:              factory,
			Paymaster:            paymaster,
			Status:               success,
			GasUsed:              actualGasUsed.String(),
			ActualGasCost:        actualGasCost.String(),
			SponsorType:          sponsorType,
			UserLogsStartIndex:   uint32(log.Index),
			UserLogsCount:        1,
			Timestamp:            blockTime,
		}

		// Attach revert reason if present
		if reason, ok := revertReasonMap[opHash]; ok {
			op.RevertReason = reason
		}

		ops = append(ops, op)
		bundleIndex++
	}

	return ops
}

// updateStats updates bundler, paymaster, factory, and smart account statistics.
func (p *UserOpProcessor) updateStats(
	ctx context.Context,
	ops []*userop.UserOperation,
	bundlerTxCounts map[common.Address]int,
) error {
	// Update bundler stats
	for bundler, bundleCount := range bundlerTxCounts {
		stats, err := p.storage.GetBundlerStats(ctx, bundler) // empty when none is stored
		if err != nil {
			return fmt.Errorf("bundler stats of %s: %w", bundler.Hex(), err)
		}
		stats.TotalBundles += uint64(bundleCount)
		// Count ops for this bundler
		for _, op := range ops {
			if op.Bundler == bundler {
				stats.TotalOps++
			}
		}
		if err := p.storage.UpdateBundlerStats(ctx, stats); err != nil {
			return fmt.Errorf("update bundler stats of %s: %w", bundler.Hex(), err)
		}
	}

	// Track unique paymasters and factories in this batch
	paymasterOps := make(map[common.Address]uint64)
	factoryAccounts := make(map[common.Address]map[common.Address]bool)

	for _, op := range ops {
		// Paymaster stats
		if op.Paymaster != nil && *op.Paymaster != (common.Address{}) {
			paymasterOps[*op.Paymaster]++
		}

		// Factory stats
		if op.Factory != nil && *op.Factory != (common.Address{}) {
			if factoryAccounts[*op.Factory] == nil {
				factoryAccounts[*op.Factory] = make(map[common.Address]bool)
			}
			factoryAccounts[*op.Factory][op.Sender] = true
		}

		// Update smart account
		account, err := p.storage.GetSmartAccount(ctx, op.Sender)
		if err != nil && !errors.Is(err, port.ErrNotFound) {
			return fmt.Errorf("smart account %s: %w", op.Sender.Hex(), err)
		}
		if err != nil {
			// New smart account
			account = &userop.SmartAccount{
				Address:  op.Sender,
				TotalOps: 0,
			}
		}
		account.TotalOps++

		// Set creation info if this is an account deployment
		if op.Factory != nil && account.CreationOpHash == nil {
			opHash := op.Hash
			txHash := op.TransactionHash
			ts := op.Timestamp
			account.CreationOpHash = &opHash
			account.CreationTxHash = &txHash
			account.CreationTimestamp = &ts
			account.Factory = op.Factory
		}

		if err := p.storage.SaveSmartAccount(ctx, account); err != nil {
			return fmt.Errorf("save smart account %s: %w", op.Sender.Hex(), err)
		}
	}

	// Update paymaster stats
	for pm, count := range paymasterOps {
		stats, err := p.storage.GetPaymasterStats(ctx, pm) // empty when none is stored
		if err != nil {
			return fmt.Errorf("paymaster stats of %s: %w", pm.Hex(), err)
		}
		stats.TotalOps += count
		if err := p.storage.UpdatePaymasterStats(ctx, stats); err != nil {
			return fmt.Errorf("update paymaster stats of %s: %w", pm.Hex(), err)
		}
	}

	// Update factory stats
	for factory, accounts := range factoryAccounts {
		stats, err := p.storage.GetFactoryStats(ctx, factory) // empty when none is stored
		if err != nil {
			return fmt.Errorf("factory stats of %s: %w", factory.Hex(), err)
		}
		stats.TotalAccounts += uint64(len(accounts))
		if err := p.storage.UpdateFactoryStats(ctx, stats); err != nil {
			return fmt.Errorf("update factory stats of %s: %w", factory.Hex(), err)
		}
	}

	return nil
}

// accountDeployedInfo holds parsed AccountDeployed event data
type accountDeployedInfo struct {
	factory   *common.Address
	paymaster *common.Address
}

// Ensure hex import is used
var _ = hex.EncodeToString
