package fetch

import (
	"context"
	"fmt"
	"math/big"
	"time"

	"github.com/ethereum/go-ethereum/common"
	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/pkg/core/gethconv"
	"github.com/0xmhha/indexer-go/pkg/core/model"
	"github.com/0xmhha/indexer-go/pkg/core/port"
)

// setCodeTxType is the EIP-7702 transaction type. The model carries a
// chain's type numbers as they are and has no constants for them.
const setCodeTxType uint8 = 0x04

// SetCodeIndexer defines the interface for indexing EIP-7702 SetCode transactions
type SetCodeIndexer interface {
	port.SetCodeIndexWriter
}

// SetCodeProcessor handles processing of EIP-7702 SetCode transactions
type SetCodeProcessor struct {
	logger  *zap.Logger
	storage SetCodeIndexer
}

// NewSetCodeProcessor creates a new SetCode processor
func NewSetCodeProcessor(logger *zap.Logger, storage SetCodeIndexer) *SetCodeProcessor {
	return &SetCodeProcessor{
		logger:  logger.Named("setcode"),
		storage: storage,
	}
}

// ProcessSetCodeTransaction processes a SetCode transaction and indexes its
// authorizations. The block number, hash and time come from the model block,
// so the hash is the one the chain reports.
func (p *SetCodeProcessor) ProcessSetCodeTransaction(
	ctx context.Context,
	tx *model.Transaction,
	receipt *model.Receipt,
	block *model.Block,
	txIndex uint64,
) error {
	return p.ProcessSetCodeTransactionAt(ctx, tx, receipt, block.Number, block.Hash, block.Time, txIndex)
}

// ProcessSetCodeTransactionAt is ProcessSetCodeTransaction with the block
// given by number, hash and time, so the caller supplies the hash the chain
// reports. The authorizations are the transaction's AuthList: a decoder of
// type 4 transactions must fill it.
func (p *SetCodeProcessor) ProcessSetCodeTransactionAt(
	ctx context.Context,
	tx *model.Transaction,
	receipt *model.Receipt,
	blockNumber uint64,
	blockHash common.Hash,
	blockTimestamp uint64,
	txIndex uint64,
) error {
	// Only process SetCode transactions (type 0x04)
	if tx.Type != setCodeTxType {
		return nil
	}

	authList := tx.AuthList
	if len(authList) == 0 {
		p.logger.Debug("SetCode transaction has no authorizations",
			zap.String("txHash", tx.Hash.Hex()))
		return nil
	}

	blockTime := time.Unix(int64(blockTimestamp), 0).UTC() // stored: the same whatever the host time zone
	txHash := tx.Hash

	// Determine if the transaction was successful
	txSuccess := receipt != nil && receipt.Status == model.ReceiptStatusSuccessful

	p.logger.Debug("Processing SetCode transaction",
		zap.String("txHash", txHash.Hex()),
		zap.Uint64("blockNumber", blockNumber),
		zap.Int("authCount", len(authList)),
		zap.Bool("txSuccess", txSuccess))

	// Extract and process each authorization
	records := make([]*port.SetCodeAuthorizationRecord, 0, len(authList))

	for i, auth := range authList {
		record := p.extractAuthorizationRecord(
			auth,
			txHash,
			blockNumber,
			blockHash,
			txIndex,
			i,
			blockTime,
			txSuccess,
		)
		records = append(records, record)

		// Update stats for target and authority addresses
		// Storage errors fail the block so it is retried (defect D5): a
		// block committed without them would miss data for good.
		if err := p.storage.IncrementSetCodeStats(ctx, record.TargetAddress, true, false, blockNumber); err != nil {
			return fmt.Errorf("increment SetCode stats of target %s: %w", record.TargetAddress.Hex(), err)
		}

		if record.AuthorityAddress != (common.Address{}) {
			if err := p.storage.IncrementSetCodeStats(ctx, record.AuthorityAddress, false, true, blockNumber); err != nil {
				return fmt.Errorf("increment SetCode stats of authority %s: %w", record.AuthorityAddress.Hex(), err)
			}
		}

		// Update delegation state if authorization was applied successfully
		if record.Applied {
			state := &port.AddressDelegationState{
				Address:           record.AuthorityAddress,
				LastUpdatedBlock:  blockNumber,
				LastUpdatedTxHash: txHash,
				UpdatedAt:         blockTime, // block time keeps reindexing deterministic
			}

			// Check if this is clearing delegation (target is zero address)
			if record.TargetAddress == (common.Address{}) {
				state.HasDelegation = false
				state.DelegationTarget = nil
			} else {
				state.HasDelegation = true
				target := record.TargetAddress
				state.DelegationTarget = &target
			}

			if err := p.storage.UpdateAddressDelegationState(ctx, state); err != nil {
				return fmt.Errorf("update delegation state of %s: %w", record.AuthorityAddress.Hex(), err)
			}
		}
	}

	// Save all authorization records in batch
	if err := p.storage.SaveSetCodeAuthorizations(ctx, records); err != nil {
		p.logger.Error("Failed to save SetCode authorizations",
			zap.String("txHash", txHash.Hex()),
			zap.Error(err))
		return err
	}

	p.logger.Info("Indexed SetCode transaction",
		zap.String("txHash", txHash.Hex()),
		zap.Uint64("blockNumber", blockNumber),
		zap.Int("authCount", len(records)))

	return nil
}

// copyBigInt returns a new non-nil copy of x (0 for nil). Records are stored
// as JSON, where a nil *big.Int would become null instead of 0, and must not
// alias the model's values.
func copyBigInt(x *big.Int) *big.Int {
	if x == nil {
		return new(big.Int)
	}
	return new(big.Int).Set(x)
}

// authorityOf recovers the signer of an authorization.
func authorityOf(auth model.SetCodeAuthorization) (common.Address, error) {
	g := gethconv.AuthToGeth(auth)
	return g.Authority()
}

// extractAuthorizationRecord extracts an authorization record from a SetCodeAuthorization
func (p *SetCodeProcessor) extractAuthorizationRecord(
	auth model.SetCodeAuthorization,
	txHash common.Hash,
	blockNumber uint64,
	blockHash common.Hash,
	txIndex uint64,
	authIndex int,
	blockTime time.Time,
	txSuccess bool,
) *port.SetCodeAuthorizationRecord {
	record := &port.SetCodeAuthorizationRecord{
		TxHash:        txHash,
		BlockNumber:   blockNumber,
		BlockHash:     blockHash,
		TxIndex:       txIndex,
		AuthIndex:     authIndex,
		TargetAddress: auth.Address,
		ChainID:       copyBigInt(auth.ChainID),
		Nonce:         auth.Nonce,
		YParity:       auth.V,
		R:             copyBigInt(auth.R),
		S:             copyBigInt(auth.S),
		Timestamp:     blockTime,
	}

	// Recover authority address from signature
	authority, err := authorityOf(auth)
	if err != nil {
		p.logger.Warn("Failed to recover authority from SetCode authorization",
			zap.String("txHash", txHash.Hex()),
			zap.Int("authIndex", authIndex),
			zap.Error(err))
		record.AuthorityAddress = common.Address{}
		record.Applied = false
		record.Error = port.SetCodeErrRecoveryFailed
	} else {
		record.AuthorityAddress = authority

		// Validate the authorization
		validationErr := p.validateAuthorization(auth, authority, txSuccess)
		if validationErr != "" {
			record.Applied = false
			record.Error = validationErr
		} else {
			// If tx was successful and validation passed, assume authorization was applied
			record.Applied = txSuccess
		}
	}

	return record
}

// validateAuthorization performs basic validation on an authorization
// Note: Full validation (nonce check, account state) requires state access
// which is not available in the indexer. We perform basic sanity checks only.
func (p *SetCodeProcessor) validateAuthorization(
	auth model.SetCodeAuthorization,
	authority common.Address,
	txSuccess bool,
) string {
	// Validate ChainID (0 = any chain, otherwise must match)
	// Note: We can't validate chain ID match without knowing the current chain ID
	// This is handled by the node during execution

	// Check for nonce overflow (2^64-1 is max)
	if auth.Nonce == ^uint64(0) {
		return port.SetCodeErrNonceOverflow
	}

	// Check signature components are valid (non-zero R and S)
	if isZero(auth.R) || isZero(auth.S) {
		return port.SetCodeErrInvalidSignature
	}

	// If the transaction failed, we can't determine the exact error
	// The node may have rejected it for various reasons
	if !txSuccess {
		// Don't set error - the tx failure could be for other reasons
		return ""
	}

	return port.SetCodeErrNone
}

// isZero reports whether x is nil or 0.
func isZero(x *big.Int) bool { return x == nil || x.Sign() == 0 }

// ProcessSetCodeTransactionBatch processes multiple SetCode transactions in a
// batch. Unlike the indexing path, it logs the error of a transaction as a
// warning and goes on with the next one, so it always returns nil. A caller
// that must fail the block on a storage error uses ProcessSetCodeTransaction.
func (p *SetCodeProcessor) ProcessSetCodeTransactionBatch(
	ctx context.Context,
	txs []*model.Transaction,
	receipts []*model.Receipt,
	block *model.Block,
) error {
	for i, tx := range txs {
		if tx.Type == setCodeTxType {
			var receipt *model.Receipt
			if i < len(receipts) {
				receipt = receipts[i]
			}
			if err := p.ProcessSetCodeTransaction(ctx, tx, receipt, block, uint64(i)); err != nil {
				// Log error but continue processing other transactions
				p.logger.Warn("Failed to process SetCode transaction",
					zap.String("txHash", tx.Hash.Hex()),
					zap.Error(err))
			}
		}
	}
	return nil
}

// ExtractSetCodeAuthorizationsFromTx extracts authorization records from a transaction
// without saving to storage. Useful for API responses.
func ExtractSetCodeAuthorizationsFromTx(
	tx *model.Transaction,
	blockNumber uint64,
	blockHash common.Hash,
	txIndex uint64,
	blockTime time.Time,
) []*port.SetCodeAuthorizationRecord {
	if tx.Type != setCodeTxType {
		return nil
	}

	authList := tx.AuthList
	if len(authList) == 0 {
		return nil
	}

	txHash := tx.Hash
	records := make([]*port.SetCodeAuthorizationRecord, 0, len(authList))

	for i, auth := range authList {
		record := &port.SetCodeAuthorizationRecord{
			TxHash:        txHash,
			BlockNumber:   blockNumber,
			BlockHash:     blockHash,
			TxIndex:       txIndex,
			AuthIndex:     i,
			TargetAddress: auth.Address,
			ChainID:       copyBigInt(auth.ChainID),
			Nonce:         auth.Nonce,
			YParity:       auth.V,
			R:             copyBigInt(auth.R),
			S:             copyBigInt(auth.S),
			Timestamp:     blockTime,
		}

		// Recover authority address
		if authority, err := authorityOf(auth); err == nil {
			record.AuthorityAddress = authority
		}

		records = append(records, record)
	}

	return records
}

// IsSetCodeTransaction reports whether the model transaction is an EIP-7702
// SetCode transaction, judged by its Type as the chain reports it.
func IsSetCodeTransaction(tx *model.Transaction) bool {
	return tx.Type == setCodeTxType
}

// GetSetCodeAuthorizationCount returns the length of the model transaction's
// AuthList, or 0 when it is not a SetCode transaction.
func GetSetCodeAuthorizationCount(tx *model.Transaction) int {
	if tx.Type != setCodeTxType {
		return 0
	}
	return len(tx.AuthList)
}

// CalculateSetCodeIntrinsicGas calculates the intrinsic gas for a SetCode transaction
// Formula: TxGas + (len(authList) * TxAuthTupleGas) + accessListGas + dataGas
func CalculateSetCodeIntrinsicGas(tx *model.Transaction) uint64 {
	if tx.Type != setCodeTxType {
		return 0
	}

	const (
		TxGas          = 21000 // Base transaction gas
		TxAuthTupleGas = 12500 // Gas per authorization
	)

	// Base gas
	gas := uint64(TxGas)

	// Authorization gas
	authCount := len(tx.AuthList)
	gas += uint64(authCount) * TxAuthTupleGas

	// Access list gas (if any)
	accessList := tx.AccessList
	if accessList != nil {
		const (
			TxAccessListAddressGas    = 2400 // Gas per address in access list
			TxAccessListStorageKeyGas = 1900 // Gas per storage key
		)
		for _, entry := range accessList {
			gas += TxAccessListAddressGas
			gas += uint64(len(entry.StorageKeys)) * TxAccessListStorageKeyGas
		}
	}

	// Data gas
	data := tx.Input
	if len(data) > 0 {
		const (
			TxDataZeroGas    = 4  // Gas per zero byte
			TxDataNonZeroGas = 16 // Gas per non-zero byte
		)
		for _, b := range data {
			if b == 0 {
				gas += TxDataZeroGas
			} else {
				gas += TxDataNonZeroGas
			}
		}
	}

	return gas
}

// SetCodeTxStats holds statistics about SetCode transactions
type SetCodeTxStats struct {
	TotalTransactions   int
	TotalAuthorizations int
	AppliedCount        int
	FailedCount         int
	UniqueTargets       int
	UniqueAuthorities   int
}

// CalculateSetCodeTxStats calculates statistics from a list of authorization records
func CalculateSetCodeTxStats(records []*port.SetCodeAuthorizationRecord) SetCodeTxStats {
	stats := SetCodeTxStats{}
	if len(records) == 0 {
		return stats
	}

	txHashes := make(map[common.Hash]bool)
	targets := make(map[common.Address]bool)
	authorities := make(map[common.Address]bool)

	for _, r := range records {
		txHashes[r.TxHash] = true
		targets[r.TargetAddress] = true
		if r.AuthorityAddress != (common.Address{}) {
			authorities[r.AuthorityAddress] = true
		}

		if r.Applied {
			stats.AppliedCount++
		} else {
			stats.FailedCount++
		}
	}

	stats.TotalTransactions = len(txHashes)
	stats.TotalAuthorizations = len(records)
	stats.UniqueTargets = len(targets)
	stats.UniqueAuthorities = len(authorities)

	return stats
}

// SetCodeGasBreakdown provides a detailed gas breakdown for a SetCode transaction
type SetCodeGasBreakdown struct {
	BaseGas          uint64 `json:"baseGas"`
	AuthorizationGas uint64 `json:"authorizationGas"`
	AccessListGas    uint64 `json:"accessListGas"`
	DataGas          uint64 `json:"dataGas"`
	TotalIntrinsic   uint64 `json:"totalIntrinsic"`
	AuthCount        int    `json:"authCount"`
}

// GetSetCodeGasBreakdown returns a detailed gas breakdown for a SetCode transaction
func GetSetCodeGasBreakdown(tx *model.Transaction) *SetCodeGasBreakdown {
	if tx.Type != setCodeTxType {
		return nil
	}

	const (
		TxGas                     = 21000
		TxAuthTupleGas            = 12500
		TxAccessListAddressGas    = 2400
		TxAccessListStorageKeyGas = 1900
		TxDataZeroGas             = 4
		TxDataNonZeroGas          = 16
	)

	breakdown := &SetCodeGasBreakdown{
		BaseGas:   TxGas,
		AuthCount: len(tx.AuthList),
	}

	// Authorization gas
	breakdown.AuthorizationGas = uint64(breakdown.AuthCount) * TxAuthTupleGas

	// Access list gas
	for _, entry := range tx.AccessList {
		breakdown.AccessListGas += TxAccessListAddressGas
		breakdown.AccessListGas += uint64(len(entry.StorageKeys)) * TxAccessListStorageKeyGas
	}

	// Data gas
	data := tx.Input
	for _, b := range data {
		if b == 0 {
			breakdown.DataGas += TxDataZeroGas
		} else {
			breakdown.DataGas += TxDataNonZeroGas
		}
	}

	breakdown.TotalIntrinsic = breakdown.BaseGas + breakdown.AuthorizationGas +
		breakdown.AccessListGas + breakdown.DataGas

	return breakdown
}
