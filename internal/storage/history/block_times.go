package history

import (
	"context"
	"slices"

	"github.com/0xmhha/indexer-go/pkg/core/port"
)

// blockTimes returns the time of each block that holds one of locations, by
// height, from a port.BlockTimeReader in one read. It returns nil when s is
// none or the read fails; the caller reads a height without an entry alone.
func blockTimes(ctx context.Context, s TransactionBatchReader, locations []*port.TxLocation) map[uint64]uint64 {
	reader, ok := s.(port.BlockTimeReader)
	if !ok {
		return nil
	}
	heights := make([]uint64, 0, len(locations))
	for _, location := range locations {
		if location != nil {
			heights = append(heights, location.BlockHeight)
		}
	}
	slices.Sort(heights)
	heights = slices.Compact(heights)
	if len(heights) == 0 {
		return nil
	}
	times, err := reader.GetBlockTimes(ctx, heights)
	if err != nil {
		return nil
	}
	return times
}
