package anomaly

import (
	"bytes"
	"errors"
	"fmt"
	"math/big"
	"slices"

	"github.com/ethereum/go-ethereum/common"

	"github.com/0xmhha/indexer-go/pkg/core/model"
)

// ErrBlockData reports a block and receipts that do not form one block.
var ErrBlockData = errors.New("inconsistent block data")

// BlockInput is what NewBlockAnalysisView reads.
type BlockInput struct {
	ChainID uint64
	Block   *model.Block
	// Receipts has the receipt of each transaction of Block, in order.
	Receipts []*model.Receipt
	// ReorgDepth is the number of blocks a reorganization removed just before
	// this block replaced them, and 0 otherwise.
	ReorgDepth uint64
	// Consensus is nil when the chain has no record of who signed.
	Consensus *Consensus
}

// Consensus is who took part in agreeing on a block, for chains with a known
// validator set.
type Consensus struct {
	Round      uint32 // rounds that failed before the block was agreed
	Validators []common.Address
	Signers    []common.Address // validators whose signature committed the block
}

func (c Consensus) clone() Consensus {
	c.Validators, c.Signers = slices.Clone(c.Validators), slices.Clone(c.Signers)
	return c
}

// Transaction is a transaction of a view, with what its receipt says.
type Transaction struct {
	Hash common.Hash
	Type uint8 // the chain's type number
	// Opaque is true when no chain profile understood the type. From, To and
	// Value are then what the node reported: From is not checked against a
	// signature, a nil To may not mean a contract creation, and Value is nil
	// when the node reported none.
	Opaque    bool
	Index     uint
	From      common.Address
	To        *common.Address // nil for contract creation
	Value     *big.Int        // nil only when Opaque
	Succeeded bool
	Logs      []model.Log
}

// BlockAnalysisView is one block as a Detector reads it. It holds its own
// copy of the data and no storage handle, and its methods return copies, so a
// detector can change neither the block nor what another detector reads.
type BlockAnalysisView struct {
	chainID    uint64
	number     uint64
	hash       common.Hash
	parentHash common.Hash
	time       uint64
	reorgDepth uint64
	consensus  *Consensus
	txs        []Transaction
}

// NewBlockAnalysisView copies a block and its receipts into a view. Every
// transaction of a known type needs a value. A log must not be marked removed, must not name
// another block or transaction, and its index must be above that of the log
// before it in the block.
func NewBlockAnalysisView(in BlockInput) (BlockAnalysisView, error) {
	b := in.Block
	switch {
	case in.ChainID == 0:
		return BlockAnalysisView{}, ErrMissingChainID
	case b == nil:
		return BlockAnalysisView{}, fmt.Errorf("%w: no block", ErrBlockData)
	case b.Hash == (common.Hash{}):
		return BlockAnalysisView{}, ErrMissingBlockHash
	case len(in.Receipts) != len(b.Transactions):
		return BlockAnalysisView{}, fmt.Errorf("%w: block %d has %d transactions and %d receipts",
			ErrBlockData, b.Number, len(b.Transactions), len(in.Receipts))
	}
	v := BlockAnalysisView{
		chainID: in.ChainID, number: b.Number, hash: b.Hash, parentHash: b.ParentHash,
		time: b.Time, reorgDepth: in.ReorgDepth, txs: make([]Transaction, len(b.Transactions)),
	}
	if in.Consensus != nil {
		c := in.Consensus.clone()
		v.consensus = &c
	}
	var lastLog *model.Log
	for i, tx := range b.Transactions {
		r := in.Receipts[i]
		if tx == nil || r == nil || r.TxHash != tx.Hash ||
			(r.BlockHash != (common.Hash{}) && r.BlockHash != b.Hash) || slices.Contains(r.Logs, nil) {
			return BlockAnalysisView{}, fmt.Errorf("%w: transaction %d of block %d", ErrBlockData, i, b.Number)
		}
		if tx.Value == nil && !tx.Opaque {
			return BlockAnalysisView{}, fmt.Errorf("%w: transaction %d of block %d has no value", ErrBlockData, i, b.Number)
		}
		logs := make([]model.Log, len(r.Logs))
		for j, l := range r.Logs {
			if l.Removed || (l.BlockHash != (common.Hash{}) && l.BlockHash != b.Hash) ||
				(l.TxHash != (common.Hash{}) && l.TxHash != tx.Hash) || (lastLog != nil && l.Index <= lastLog.Index) {
				return BlockAnalysisView{}, fmt.Errorf("%w: log %d of transaction %d of block %d", ErrBlockData, j, i, b.Number)
			}
			logs[j], lastLog = *l, l
		}
		v.txs[i] = cloneTransaction(Transaction{
			Hash: tx.Hash, Type: tx.Type, Opaque: tx.Opaque, Index: uint(i), From: tx.From, To: tx.To, Value: tx.Value,
			Succeeded: r.Status == model.ReceiptStatusSuccessful, Logs: logs,
		})
	}
	return v, nil
}

func cloneTransaction(tx Transaction) Transaction {
	if tx.To != nil {
		tx.To = new(*tx.To)
	}
	if tx.Value != nil {
		tx.Value = new(big.Int).Set(tx.Value)
	}
	tx.Logs = slices.Clone(tx.Logs)
	for i := range tx.Logs {
		tx.Logs[i].Topics = slices.Clone(tx.Logs[i].Topics)
		tx.Logs[i].Data = bytes.Clone(tx.Logs[i].Data)
	}
	return tx
}

// ChainID returns the chain of the block.
func (v BlockAnalysisView) ChainID() uint64 { return v.chainID }

// Number returns the block's height.
func (v BlockAnalysisView) Number() uint64 { return v.number }

// Hash returns the block's hash.
func (v BlockAnalysisView) Hash() common.Hash { return v.hash }

// ParentHash returns the hash of the block before it.
func (v BlockAnalysisView) ParentHash() common.Hash { return v.parentHash }

// Time returns the block header's time in seconds.
func (v BlockAnalysisView) Time() uint64 { return v.time }

// ReorgDepth returns BlockInput.ReorgDepth.
func (v BlockAnalysisView) ReorgDepth() uint64 { return v.reorgDepth }

// Consensus returns who agreed on the block, and false when that is unknown.
func (v BlockAnalysisView) Consensus() (Consensus, bool) {
	if v.consensus == nil {
		return Consensus{}, false
	}
	return v.consensus.clone(), true
}

// Transactions returns a copy of the block's transactions, in block order.
func (v BlockAnalysisView) Transactions() []Transaction {
	out := make([]Transaction, len(v.txs))
	for i, tx := range v.txs {
		out[i] = cloneTransaction(tx)
	}
	return out
}
