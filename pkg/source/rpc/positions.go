package rpc

import (
	"sync/atomic"

	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/pkg/core/model"
)

// Where a receipt and a log are in their block is not part of the consensus
// encoding, so the header cannot confirm what a node says about it. It
// follows from the verified block, and is taken from there.

// positionField names one of the values taken from the block.
type positionField int

const (
	receiptBlockNumber positionField = iota
	receiptTxIndex
	logBlockNumber
	logBlockHash
	logTxHash
	logTxIndex
	logIndex
	positionFieldCount
)

// positionFieldNames are the metric labels, in the order of the constants.
var positionFieldNames = [positionFieldCount]string{
	"receipt_block_number", "receipt_transaction_index",
	"log_block_number", "log_block_hash", "log_transaction_hash", "log_transaction_index", "log_index",
}

// positionWarned marks the fields already reported: one warning a field in
// the process, however many sources it runs.
var positionWarned [positionFieldCount]atomic.Bool

// positionDiff records which fields held another value than the block's.
type positionDiff [positionFieldCount]bool

func set[T comparable](d *positionDiff, field positionField, dst *T, value T) {
	if *dst != value {
		*dst, d[field] = value, true
	}
}

// setPositions writes into rs, the receipts of b checked by checkReceipts,
// where each receipt and log is in b. A log's index is its running number in
// the block.
func setPositions(b *model.Block, rs []*model.Receipt) (diff positionDiff) {
	var index uint
	for i, r := range rs {
		set(&diff, receiptBlockNumber, &r.BlockNumber, b.Number)
		set(&diff, receiptTxIndex, &r.TxIndex, uint(i))
		for _, l := range r.Logs {
			set(&diff, logBlockNumber, &l.BlockNumber, b.Number)
			set(&diff, logBlockHash, &l.BlockHash, b.Hash)
			set(&diff, logTxHash, &l.TxHash, b.Transactions[i].Hash)
			set(&diff, logTxIndex, &l.TxIndex, uint(i))
			set(&diff, logIndex, &l.Index, index)
			index++
		}
	}
	return diff
}

// takePositions replaces the node's positions of a verified block's receipts
// and reports the fields that differed.
func (s *Source) takePositions(b *model.Block, rs []*model.Receipt) {
	diff := setPositions(b, rs)
	for field, differed := range diff {
		if !differed {
			continue
		}
		name := positionFieldNames[field]
		positionsReplaced.WithLabelValues(name).Inc()
		if positionWarned[field].CompareAndSwap(false, true) {
			s.logger.Warn("A node's position of a receipt or log differs from the verified block: the block's value is stored",
				zap.String("field", name), zap.Uint64("block", b.Number), zap.String("profile", s.profile.ID()))
		}
	}
}
