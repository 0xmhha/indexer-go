package history

import (
	"context"
	"errors"
	"math"

	"github.com/0xmhha/indexer-go/pkg/core/model"
	"github.com/0xmhha/indexer-go/pkg/core/port"
)

// MaxReceiptRange is the most heights a ReceiptRangeReader reads at once.
const MaxReceiptRange = uint64(64)

// blockGroup is the most heights whose blocks and receipts a statistic reads,
// and so holds in memory, at once.
const blockGroup = MaxReceiptRange

// ReceiptRangeReader is a Source that reads the receipts of a range of blocks
// at once. The statistics read such a source in groups of blockGroup heights
// and any other source one height at a time.
type ReceiptRangeReader interface {
	// GetReceiptsByBlockRange returns, by block number, what
	// GetReceiptsByBlockNumber returns for each height in [from, to]; a
	// height without receipts has no entry. It fails when any of them cannot
	// be read, and with port.ErrBatchTooLarge for more than MaxReceiptRange
	// heights.
	GetReceiptsByBlockRange(ctx context.Context, from, to uint64) (map[uint64][]*model.Receipt, error)
}

// heightGroup is what was read for the heights [start, end] in one go.
type heightGroup struct {
	s          Source
	start, end uint64
	// blocks and receipts are nil when they were not read as a group, and
	// each height is then read alone.
	blocks   map[uint64]*model.Block
	receipts map[uint64][]*model.Receipt
}

// readHeightGroup reads the receipts, and with withBlocks the blocks, of
// [start, end] from a ReceiptRangeReader. A failed group read is not an
// error: its heights are read alone, so one unreadable record changes only
// its own height. Heights past the largest int64, which a store may keep them
// as, are not read as a group.
func readHeightGroup(ctx context.Context, s Source, start, end uint64, withBlocks bool) *heightGroup {
	g := &heightGroup{s: s, start: start, end: end}
	ranges, ok := s.(ReceiptRangeReader)
	if !ok || end > math.MaxInt64 {
		return g
	}
	if withBlocks {
		if blocks, err := s.GetBlocks(ctx, start, end); err == nil {
			g.blocks = make(map[uint64]*model.Block, len(blocks))
			for _, b := range blocks {
				g.blocks[b.Number] = b
			}
			if len(blocks) == 0 {
				return g // no block, so no receipts are asked for
			}
		}
	}
	if receipts, err := ranges.GetReceiptsByBlockRange(ctx, start, end); err == nil {
		g.receipts = receipts
	}
	return g
}

// leftOut reports whether a statistic goes on without the record whose read
// answered err: one that is not stored, or a stored one that does not decode
// (model.DecodeError). Any other failure would make a partial answer look
// complete, so it is the statistic's.
func leftOut(err error) bool {
	var damaged *model.DecodeError
	return errors.Is(err, port.ErrNotFound) || errors.As(err, &damaged)
}

// block returns the block at height, one of the group's.
func (g *heightGroup) block(ctx context.Context, height uint64) (*model.Block, error) {
	if g.blocks == nil {
		return g.s.GetBlock(ctx, height)
	}
	if b, ok := g.blocks[height]; ok {
		return b, nil
	}
	return nil, port.ErrNotFound
}

// receiptsOf returns the receipts of the block at height.
func (g *heightGroup) receiptsOf(ctx context.Context, height uint64) ([]*model.Receipt, error) {
	if g.receipts == nil || height < g.start || height > g.end {
		return g.s.GetReceiptsByBlockNumber(ctx, height)
	}
	return g.receipts[height], nil
}

// eachHeight calls visit for every height in [from, to], in order, with the
// group that holds it; from must not exceed to. It stops at the first error of
// visit and returns it. It returns the context's error once ctx ended, as
// what visit saw is then incomplete.
func eachHeight(ctx context.Context, s Source, from, to uint64, withBlocks bool, visit func(g *heightGroup, height uint64) error) error {
	for start := from; ; {
		if err := ctx.Err(); err != nil {
			return err
		}
		// The differences cannot overflow, though to may be the largest height.
		end := to
		if to-start >= blockGroup {
			end = start + blockGroup - 1
		}
		g := readHeightGroup(ctx, s, start, end, withBlocks)
		for height := start; ; height++ {
			if err := ctx.Err(); err != nil {
				return err
			}
			if err := visit(g, height); err != nil {
				return err
			}
			if height == end {
				break
			}
		}
		if end == to {
			return ctx.Err()
		}
		start = end + 1
	}
}
