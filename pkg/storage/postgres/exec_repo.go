package postgres

import (
	"context"

	"github.com/0xmhha/indexer-go/pkg/core/model"
)

// ExecutionRepo holds the execution-mode storage methods: the state, read,
// visibility and write queries here, retention and ingress in the files that
// still hang off Store. It reaches the pool only through the coordinator.
type ExecutionRepo struct {
	*Pool4Coordinator
	blocks   executionBlocks
	receipts executionReceipts
	// orphans is how the execution rewind archives the blocks it rolls
	// back (the ReorgRepo).
	orphans orphanArchiver
}

// executionBlocks is the block access the execution methods use (BlockRepo).
type executionBlocks interface {
	GetBlock(ctx context.Context, height uint64) (*model.Block, error)
	SetBlock(ctx context.Context, b *model.Block) error
	GetLatestHeight(ctx context.Context) (uint64, error)
	SetLatestHeight(ctx context.Context, height uint64) error
}

// executionReceipts is the receipt and log access the execution core part
// uses (TxReceiptLogRepo).
type executionReceipts interface {
	SetReceipt(ctx context.Context, r *model.Receipt) error
	GetLogsByBlock(ctx context.Context, blockNumber uint64) ([]*model.Log, error)
	IndexLogs(ctx context.Context, logs []*model.Log) error
}
