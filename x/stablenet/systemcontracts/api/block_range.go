package api

import (
	"math"
	"strconv"
)

// latestBlockBound stands for "up to the latest block". It is one below the
// largest uint64 because the store's range scans end before toBlock+1.
const latestBlockBound uint64 = math.MaxUint64 - 1

// upperBlockBound returns the last block of a filter whose toBlock is to;
// nil, an omitted toBlock, reads up to the latest block.
func upperBlockBound(to *uint64) uint64 {
	if to == nil {
		return latestBlockBound
	}
	return min(*to, latestBlockBound)
}

// filterBlockRange returns the block range of a GraphQL filter. An omitted
// fromBlock starts at the first block and an omitted toBlock ends at the
// latest one.
func filterBlockRange(filter map[string]interface{}) (fromBlock, toBlock uint64) {
	// A value that does not parse keeps what ParseUint returns for it (0, or
	// the largest uint64 when out of range) instead of being refused, as
	// clients have been answered so far.
	if from, ok := filter["fromBlock"].(string); ok {
		fromBlock, _ = strconv.ParseUint(from, 10, 64)
	}
	to, ok := filter["toBlock"].(string)
	if !ok {
		return fromBlock, upperBlockBound(nil)
	}
	parsed, err := strconv.ParseUint(to, 10, 64)
	if err != nil {
		return fromBlock, parsed
	}
	return fromBlock, upperBlockBound(&parsed)
}
