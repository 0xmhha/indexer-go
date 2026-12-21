package postgres

import (
	"context"

	"github.com/0xmhha/indexer-go/pkg/core/model"
)

// ExecutionRepo holds the execution-mode storage methods: the state, read
// and visibility queries here, the writers and retention in the files that
// still hang off Store. It reaches the pool only through the coordinator.
type ExecutionRepo struct {
	*Pool4Coordinator
	blocks    executionBlocks
	receipts  executionReceipts
	lifecycle executionLifecycle
}

// executionBlocks is the block access the execution methods use (BlockRepo).
type executionBlocks interface {
	GetBlock(ctx context.Context, height uint64) (*model.Block, error)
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

// executionLifecycle is what the state and read methods ask of the rewind
// and bootstrap code, which are not moved into ExecutionRepo yet.
type executionLifecycle interface {
	rewindWriteAllowed(ctx context.Context) error
	executionFullCoverage(ctx context.Context, height uint64) (bool, error)
}
