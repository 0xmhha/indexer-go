package events

import (
	"encoding/json"
	"time"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"

	"github.com/0xmhha/indexer-go/pkg/core/gethconv"
	"github.com/0xmhha/indexer-go/pkg/core/model"
)

// EventType represents the type of blockchain event
type EventType string

const (
	// EventTypeBlock represents a new block event
	EventTypeBlock EventType = "block"

	// EventTypeTransaction represents a new transaction event
	EventTypeTransaction EventType = "transaction"

	// EventTypeLog represents a log event emitted from receipts
	EventTypeLog EventType = "log"

	// EventTypeChainConfig represents a chain configuration change event
	EventTypeChainConfig EventType = "chainConfig"

	// EventTypeValidatorSet represents a validator set change event
	EventTypeValidatorSet EventType = "validatorSet"

	// EventTypeReorg reports indexed blocks rolled back by a chain
	// reorganization
	EventTypeReorg EventType = "reorg"

	// EventTypeAll subscribes to every event type (it is never an event's
	// type): a consumer of the change stream sees every sequence.
	EventTypeAll EventType = "*"
)

// Event is the base interface for all blockchain events
type Event interface {
	// Type returns the event type
	Type() EventType

	// Timestamp returns when the event was created
	Timestamp() time.Time
}

// BlockEvent represents a new block event
type BlockEvent struct {
	Stream // change stream position (R3-1)

	// Block holds the block's header as go-ethereum's (no transactions).
	// Its Hash() follows the Ethereum rule, which is not the chain's block
	// hash on every chain: identify the block by Hash.
	Block *types.Block

	// Block number
	Number uint64

	// Hash is the block hash the chain reports.
	Hash common.Hash

	// Timestamp when this event was created
	CreatedAt time.Time

	// Number of transactions in the block
	TxCount int

	// The model block of an event made from a decoded block.
	block *model.Block
}

// ModelBlock returns the block an event made by NewBlockEvent was made from,
// nil for any other (such as one decoded from the outbox). It is shared and
// must not be changed.
func (e *BlockEvent) ModelBlock() *model.Block { return e.block }

// Type implements Event interface
func (e *BlockEvent) Type() EventType {
	return EventTypeBlock
}

// Timestamp implements Event interface
func (e *BlockEvent) Timestamp() time.Time {
	return e.CreatedAt
}

// TransactionEvent represents a new transaction event
type TransactionEvent struct {
	Stream // change stream position (R3-1)

	// Tx is the transaction of a pending transaction event. Events of an
	// indexed block leave it nil and keep the transaction as the model
	// (NewBlockTransactionEvent); Transaction returns a go-ethereum view
	// of either.
	Tx *types.Transaction

	// Hash is the transaction hash the chain reports.
	Hash common.Hash

	// Block number containing this transaction
	BlockNumber uint64

	// Block hash containing this transaction
	BlockHash common.Hash

	// Transaction index in the block
	Index uint

	// From address (sender)
	From common.Address

	// To address (receiver, nil for contract creation)
	To *common.Address

	// Value transferred
	Value string // big.Int as string to avoid serialization issues

	// Receipt of a pending transaction event (nil); events of an indexed
	// block keep the receipt as the model.
	Receipt *types.Receipt

	// Timestamp when this event was created
	CreatedAt time.Time

	// The model transaction and receipt of an event of an indexed block.
	tx      *model.Transaction
	receipt *model.Receipt
}

// Type implements Event interface
func (e *TransactionEvent) Type() EventType {
	return EventTypeTransaction
}

// Timestamp implements Event interface
func (e *TransactionEvent) Timestamp() time.Time {
	return e.CreatedAt
}

// NewBlockEvent creates the event of a block decoded by its chain profile.
// Hash is the block's model hash; Block holds only its header, as an event
// decoded from the outbox does.
func NewBlockEvent(b *model.Block) *BlockEvent {
	return &BlockEvent{
		Block:     types.NewBlockWithHeader(gethconv.HeaderToGeth(b)),
		Number:    b.Number,
		Hash:      b.Hash,
		CreatedAt: time.Now(),
		TxCount:   len(b.Transactions),
		block:     b,
	}
}

// NewTransactionEvent creates the event of a go-ethereum transaction, such
// as a pending transaction the node announced.
func NewTransactionEvent(
	tx *types.Transaction,
	blockNumber uint64,
	blockHash common.Hash,
	index uint,
	from common.Address,
	receipt *types.Receipt,
) *TransactionEvent {
	var to *common.Address
	if tx.To() != nil {
		toAddr := *tx.To()
		to = &toAddr
	}

	return &TransactionEvent{
		Tx:          tx,
		Hash:        tx.Hash(),
		BlockNumber: blockNumber,
		BlockHash:   blockHash,
		Index:       index,
		From:        from,
		To:          to,
		Value:       tx.Value().String(),
		Receipt:     receipt,
		CreatedAt:   time.Now(),
	}
}

// NewBlockTransactionEvent creates the event of transaction index of an
// indexed block, from the transaction and receipt its chain profile
// decoded: Hash and From are the chain's.
func NewBlockTransactionEvent(tx *model.Transaction, receipt *model.Receipt, blockNumber uint64, blockHash common.Hash, index uint) *TransactionEvent {
	var to *common.Address
	if tx.To != nil {
		toAddr := *tx.To
		to = &toAddr
	}
	value := "0"
	if tx.Value != nil {
		value = tx.Value.String()
	}
	return &TransactionEvent{
		Hash:        tx.Hash,
		BlockNumber: blockNumber,
		BlockHash:   blockHash,
		Index:       index,
		From:        tx.From,
		To:          to,
		Value:       value,
		CreatedAt:   time.Now(),
		tx:          tx,
		receipt:     receipt,
	}
}

// Model returns the model transaction and receipt of an event made by
// NewBlockTransactionEvent, nil and nil for any other. They are shared and
// must not be changed.
func (e *TransactionEvent) Model() (*model.Transaction, *model.Receipt) {
	return e.tx, e.receipt
}

// Transaction returns the event's transaction as go-ethereum's: Tx, or a
// view of the model transaction of an indexed block. A type go-ethereum
// cannot represent (a StableNet fee delegation transaction) is viewed as
// the closest standard transaction, whose Hash() is not the chain's. It is
// nil for an event decoded from the outbox.
func (e *TransactionEvent) Transaction() *types.Transaction {
	if e.Tx != nil || e.tx == nil {
		return e.Tx
	}
	tx, err := gethconv.TxToGeth(e.tx)
	if err != nil {
		return nil
	}
	return tx
}

// MarshalJSON encodes the event's exported fields, with Tx and Receipt
// of an indexed block's event as their go-ethereum views (Transaction).
// Notifications serialize events with it; the outbox encoding is
// MarshalEvent's.
func (e *TransactionEvent) MarshalJSON() ([]byte, error) {
	type fields TransactionEvent // without this method
	f := fields(*e)
	f.Tx = e.Transaction()
	if f.Receipt == nil && e.receipt != nil {
		f.Receipt = gethconv.ReceiptToGeth(e.receipt)
	}
	return json.Marshal(&f)
}

// LogEvent represents a log emitted as part of a transaction receipt
type LogEvent struct {
	Stream // change stream position (R3-1)

	// Log is the raw Ethereum log data
	Log *types.Log

	// CreatedAt is when this event was generated
	CreatedAt time.Time
}

// Type implements Event interface
func (e *LogEvent) Type() EventType {
	return EventTypeLog
}

// Timestamp implements Event interface
func (e *LogEvent) Timestamp() time.Time {
	return e.CreatedAt
}

// NewLogEvent wraps a types.Log into an Event
func NewLogEvent(log *types.Log) *LogEvent {
	return &LogEvent{
		Log:       log,
		CreatedAt: time.Now(),
	}
}

// NewBlockLogEvent creates the event of a log of an indexed block.
func NewBlockLogEvent(l *model.Log) *LogEvent {
	return NewLogEvent(gethconv.LogToGeth(l))
}

// ReorgEvent reports that the indexer rolled back blocks that left the
// chain. It is published after the rollback commits, followed by a LogEvent
// with Removed set for every log of the removed blocks and then by the
// events of the new branch. The removed blocks stay queryable as orphans
// under the same sequence number.
type ReorgEvent struct {
	Stream // change stream position (R3-1)

	Seq        uint64 // reorganization record number
	ForkNumber uint64 // newest block both branches share
	ForkHash   common.Hash
	OldHead    uint64     // indexed height before the rollback
	Removed    []BlockRef // rolled-back blocks, newest first
	CreatedAt  time.Time
}

// BlockRef identifies a block.
type BlockRef struct {
	Number uint64
	Hash   common.Hash
}

// Type implements Event interface
func (e *ReorgEvent) Type() EventType { return EventTypeReorg }

// Timestamp implements Event interface
func (e *ReorgEvent) Timestamp() time.Time { return e.CreatedAt }

// ChainConfigEvent represents a chain configuration change event
type ChainConfigEvent struct {
	Stream // change stream position (R3-1)

	// Block number where the config change occurred
	BlockNumber uint64

	// Block hash
	BlockHash common.Hash

	// Config parameter that changed (e.g., "gasLimit", "difficulty", "chainId")
	Parameter string

	// Old value (JSON encoded)
	OldValue string

	// New value (JSON encoded)
	NewValue string

	// Timestamp when this event was created
	CreatedAt time.Time
}

// Type implements Event interface
func (e *ChainConfigEvent) Type() EventType {
	return EventTypeChainConfig
}

// Timestamp implements Event interface
func (e *ChainConfigEvent) Timestamp() time.Time {
	return e.CreatedAt
}

// NewChainConfigEvent creates a new chain config change event
func NewChainConfigEvent(blockNumber uint64, blockHash common.Hash, parameter, oldValue, newValue string) *ChainConfigEvent {
	return &ChainConfigEvent{
		BlockNumber: blockNumber,
		BlockHash:   blockHash,
		Parameter:   parameter,
		OldValue:    oldValue,
		NewValue:    newValue,
		CreatedAt:   time.Now(),
	}
}

// ValidatorSetEvent represents a validator set change event
type ValidatorSetEvent struct {
	Stream // change stream position (R3-1)

	// Block number where the validator set change occurred
	BlockNumber uint64

	// Block hash
	BlockHash common.Hash

	// Change type: "added", "removed", "updated"
	ChangeType string

	// Validator address that was added/removed/updated
	Validator common.Address

	// Additional validator info (optional, JSON encoded)
	// May include: voting power, commission rate, etc.
	ValidatorInfo string

	// Current validator set size after this change
	ValidatorSetSize int

	// Timestamp when this event was created
	CreatedAt time.Time
}

// Type implements Event interface
func (e *ValidatorSetEvent) Type() EventType {
	return EventTypeValidatorSet
}

// Timestamp implements Event interface
func (e *ValidatorSetEvent) Timestamp() time.Time {
	return e.CreatedAt
}

// NewValidatorSetEvent creates a new validator set change event
func NewValidatorSetEvent(
	blockNumber uint64,
	blockHash common.Hash,
	changeType string,
	validator common.Address,
	validatorInfo string,
	validatorSetSize int,
) *ValidatorSetEvent {
	return &ValidatorSetEvent{
		BlockNumber:      blockNumber,
		BlockHash:        blockHash,
		ChangeType:       changeType,
		Validator:        validator,
		ValidatorInfo:    validatorInfo,
		ValidatorSetSize: validatorSetSize,
		CreatedAt:        time.Now(),
	}
}

// EventTypeContract is the type of events decoded from the logs of
// contracts registered at runtime (the dynamic contract pipeline).
const EventTypeContract EventType = "contract"

// ContractLogEvent is a contract log decoded by the dynamic contract
// pipeline.
type ContractLogEvent struct {
	Stream // change stream position (R3-1)

	Contract    common.Address
	EventName   string
	BlockNumber uint64
	TxHash      common.Hash
	LogIndex    uint
	Data        map[string]interface{}
	CreatedAt   time.Time
}

// Type implements Event.
func (e *ContractLogEvent) Type() EventType { return EventTypeContract }

// Timestamp implements Event.
func (e *ContractLogEvent) Timestamp() time.Time { return e.CreatedAt }

// Source implements SourcedEvent.
func (e *ContractLogEvent) Source() (common.Address, string, uint64) {
	return e.Contract, e.EventName, e.BlockNumber
}

func init() {
	RegisterCodec(EventTypeContract, StructCodec[ContractLogEvent]())
}
