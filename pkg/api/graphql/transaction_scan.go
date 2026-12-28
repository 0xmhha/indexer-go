package graphql

import (
	"context"
	"slices"

	"github.com/0xmhha/indexer-go/pkg/core/port"
)

// transactionScan is the block reads of a transaction list over a range.
type transactionScan struct {
	scans []blockScan
	// heights are the heights up to through that may hold a match; no other
	// height up to it holds one. known is false when every height may.
	heights []uint64
	through uint64
	known   bool
}

// skips reports whether height h is known to hold no match, so that a failure
// to read it cannot change the answer.
func (s transactionScan) skips(h uint64) bool {
	if !s.known || h > s.through {
		return false
	}
	_, listed := slices.BinarySearch(s.heights, h)
	return !listed
}

// transactionScans plans the reads of [from, to] for filter. With a type
// filter a store that knows the heights of a type (port.
// TransactionHeightReader) narrows the range to them; every other list reads
// the whole range.
func (s *Schema) transactionScans(ctx context.Context, filter TransactionFilter, from, to uint64) transactionScan {
	if reader, ok := s.storage.(port.TransactionHeightReader); ok && filter.TxType != nil {
		if heights, through, ok := reader.HeightsWithTransactionType(ctx, *filter.TxType, from, to); ok {
			return transactionScan{scans: heightScans(heights, through, to), heights: heights, through: through, known: true}
		}
	}
	return transactionScan{scans: []blockScan{{from: from, to: to, first: blockReadChunk}}}
}

// heightScans groups the ascending heights into reads of at most
// blockReadChunk heights that start and end at one of them, and reads the
// heights after through as a whole.
//
// It never makes more GetBlocks calls than one read of the whole range. Each
// group starts at least a chunk after the one before it, and the unknown rest
// continues the last group's read instead of starting its own.
func heightScans(heights []uint64, through, to uint64) []blockScan {
	var scans []blockScan
	for _, h := range heights {
		if n := len(scans); n > 0 && h-scans[n-1].from < blockReadChunk {
			scans[n-1].to = h
			continue
		}
		scans = append(scans, blockScan{from: h, to: h, first: blockReadChunk})
	}
	if through < to {
		if n := len(scans); n > 0 {
			scans[n-1].to = to
		} else {
			scans = append(scans, blockScan{from: through + 1, to: to, first: blockReadChunk})
		}
	}
	return scans
}
