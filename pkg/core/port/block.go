package port

import (
	"context"

	"github.com/ethereum/go-ethereum/common"

	"github.com/0xmhha/indexer-go/pkg/core/model"
)

// BlockReader reads blocks, transactions and receipts as the chain-neutral
// model (pkg/core/model), exactly as the chain profile decoded them
// (canonical hashes, chain-specific transaction types and extensions).
type BlockReader interface {
	GetBlock(ctx context.Context, height uint64) (*model.Block, error)
	GetBlockByHash(ctx context.Context, hash common.Hash) (*model.Block, error)
	// GetBlocks returns the stored blocks in [start, end]; missing
	// heights are skipped.
	GetBlocks(ctx context.Context, start, end uint64) ([]*model.Block, error)
	GetTransaction(ctx context.Context, hash common.Hash) (*model.Transaction, *TxLocation, error)
	GetReceipt(ctx context.Context, hash common.Hash) (*model.Receipt, error)
}

// MaxBlockTimeHeights is the most heights one GetBlockTimes call takes.
const MaxBlockTimeHeights = 10_000

// BlockTimeReader reads the times of many blocks, consecutive or not, at
// once. A store across a network implements it; it is optional, and callers
// read GetBlock per height without it.
type BlockTimeReader interface {
	// GetBlockTimes returns the time of each stored block among heights,
	// by height; a height with no stored block is absent. It refuses more
	// than MaxBlockTimeHeights heights with ErrBatchTooLarge.
	GetBlockTimes(ctx context.Context, heights []uint64) (map[uint64]uint64, error)
}

// BlockWriter stores blocks and receipts. Every key is derived from the
// model's hashes, so a block or transaction is found under the hash its
// chain reports.
type BlockWriter interface {
	// SetBlock stores the block, its hash index, its time (a store that
	// also implements HistoricalReader finds the block by time) and every
	// transaction with its location.
	SetBlock(ctx context.Context, b *model.Block) error
	// SetReceipt stores one receipt.
	SetReceipt(ctx context.Context, r *model.Receipt) error
}
