package graphql

import (
	"context"

	"github.com/0xmhha/indexer-go/pkg/core/model"
	"github.com/0xmhha/indexer-go/pkg/core/port"
)

// blockReadChunk is the most heights one GetBlocks call of a scan covers. It
// bounds the blocks a scan holds, since a query may read thousands of them.
const blockReadChunk = uint64(64)

// blockRangeReader is the part of a store a scan of block heights reads.
type blockRangeReader interface {
	GetBlock(ctx context.Context, height uint64) (*model.Block, error)
	GetBlocks(ctx context.Context, start, end uint64) ([]*model.Block, error)
}

// blockScan describes which heights a scan visits and in which order.
type blockScan struct {
	// from and to are the lowest and highest height, both visited.
	from, to uint64
	// first is how many heights the first read covers. Each later read covers
	// twice as many, up to blockReadChunk, so a caller that may stop early
	// starts small.
	first uint64
	// expected, when set, returns how many further heights the caller expects
	// to need after the given number of visited ones. It keeps a read from
	// going far past the height that ends the scan.
	expected func(visited uint64) uint64
	// descending visits to first and from last.
	descending bool
}

// blockVisitor receives a height of a scan with its block, or with why the
// height has none (port.ErrNotFound when the store holds no block there). It
// returns false to end the scan; its error ends the scan too.
type blockVisitor func(height uint64, block *model.Block, readErr error) (more bool, err error)

// chunkSize returns how many heights to read after visited ones, when
// doubling the previous read gives size. An expectation that proves too low
// does not keep the reads small: they still grow with the visited heights.
func (s blockScan) chunkSize(size, visited uint64) uint64 {
	if s.expected != nil && visited > 0 {
		size = min(size, max(s.expected(visited), visited/4, 1))
	}
	return min(size, blockReadChunk)
}

// scanBlocks calls visit for the heights of scan in order, reading them with
// GetBlocks. A chunk whose read fails is read again one height at a time, so
// that a failure is reported for its own height only and a height the caller
// does not reach cannot fail the scan.
func scanBlocks(ctx context.Context, store blockRangeReader, scan blockScan, visit blockVisitor) error {
	if scan.from > scan.to {
		return nil
	}
	visited := uint64(0)
	size := scan.chunkSize(max(scan.first, 1), visited)
	for low, high := scan.from, scan.to; ; size = scan.chunkSize(2*size, visited) {
		if err := ctx.Err(); err != nil {
			return err
		}
		// The chunk is [start, end]; the differences cannot overflow.
		start, end := low, high
		if high-low >= size {
			if scan.descending {
				start = high - (size - 1)
			} else {
				end = low + (size - 1)
			}
		}
		more, err := visitChunk(ctx, store, start, end, scan.descending, visit)
		if err != nil || !more {
			return err
		}
		// The last chunk is recognized before moving past it, since the
		// range may end at the largest height or at zero.
		if start == low && end == high {
			return nil
		}
		visited += size
		if scan.descending {
			high = start - 1
		} else {
			low = end + 1
		}
	}
}

// visitChunk reads [start, end] and visits its heights.
func visitChunk(ctx context.Context, store blockRangeReader, start, end uint64, descending bool, visit blockVisitor) (bool, error) {
	blocks, readErr := store.GetBlocks(ctx, start, end)
	if err := ctx.Err(); err != nil {
		return false, err
	}
	height, last, step := start, end, uint64(1)
	if descending {
		height, last, step = end, start, ^uint64(0) // adding it subtracts one
	}
	byHeight := make(map[uint64]*model.Block, len(blocks))
	for _, b := range blocks {
		byHeight[b.Number] = b
	}
	for {
		if err := ctx.Err(); err != nil {
			return false, err
		}
		var (
			block *model.Block
			err   error
		)
		if readErr != nil {
			block, err = store.GetBlock(ctx, height)
		} else if block = byHeight[height]; block == nil {
			err = port.ErrNotFound
		}
		more, visitErr := visit(height, block, err)
		if visitErr != nil || !more || height == last {
			return more, visitErr
		}
		height += step
	}
}
