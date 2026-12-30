package graphql

import (
	"context"
	"errors"
	"fmt"
	"strconv"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/pkg/core/model"
	"github.com/0xmhha/indexer-go/pkg/core/port"
)

// parseBlockCursor reads a blocks cursor, the block number the list continues
// behind. A number names a height, not a block, so it stays valid across a
// reorganization while the chain reaches it.
func parseBlockCursor(after string) (uint64, error) {
	n, err := strconv.ParseUint(after, 10, 64)
	if err != nil {
		return 0, errInvalidListCursor
	}
	return n, nil
}

// blockRangeAfter returns the blocks of the page behind the cursor, of the
// newest-first list or of the filtered range; ok is false when none are left.
// The cursor has to be a height of the list.
func blockRangeAfter(after uint64, filter BlockFilter, latestHeight uint64, limit int, ranged bool) (BlockRange, bool, error) {
	if after > latestHeight || ranged && (after < filter.NumberFrom || after > filter.NumberTo) {
		return BlockRange{}, false, errInvalidListCursor
	}
	if ranged {
		if after == filter.NumberTo {
			return BlockRange{}, false, nil
		}
		r, ok := calculateBlockRangeForward(after+1, filter.NumberTo, 0, limit)
		return r, ok, nil
	}
	if after == 0 {
		return BlockRange{}, false, nil
	}
	r, ok := calculateBlockRangeReverse(after-1, 0, limit)
	return r, ok, nil
}

// txCursor is the transaction a transactions cursor (its hash) names, at the
// place it has now. The list continues behind it, so after a reorganization
// the cursor follows its transaction and is refused once that is gone.
type txCursor struct {
	hash   common.Hash
	height uint64
	index  uint64
}

func parseTxCursor(after string) (common.Hash, error) {
	b, err := hexutil.Decode(after)
	if err != nil || len(b) != common.HashLength {
		return common.Hash{}, errInvalidListCursor
	}
	return common.BytesToHash(b), nil
}

// txCursorAt returns the cursor of the transaction hash, which has to match
// the filter and be indexed.
func (s *Schema) txCursorAt(ctx context.Context, hash common.Hash, filter TransactionFilter, latestHeight uint64) (*txCursor, error) {
	tx, location, err := s.storage.GetTransaction(ctx, hash)
	if errors.Is(err, port.ErrNotFound) {
		return nil, errInvalidListCursor
	}
	if err != nil {
		return nil, fmt.Errorf("failed to get the cursor's transaction: %w", s.resolveFailure("failed to get the cursor's transaction", err))
	}
	if location.BlockHeight > latestHeight || !s.matchesTransactionFilter(tx, filter) {
		return nil, errInvalidListCursor
	}
	return &txCursor{hash: hash, height: location.BlockHeight, index: location.TxIndex}, nil
}

// older returns block with only the transactions behind the cursor in a
// newest-first list: in the cursor's block, those before it.
func (c *txCursor) older(block *model.Block) *model.Block {
	if c == nil || block.Number != c.height {
		return block
	}
	cut := *block
	cut.Transactions = block.Transactions[:min(c.index, uint64(len(block.Transactions)))]
	return &cut
}

// expectedBlocks estimates how many further blocks a newest-first scan needs
// to hold need matches, from the matches per block found so far.
func expectedBlocks(found *[]map[string]interface{}, need int) func(visited uint64) uint64 {
	return func(visited uint64) uint64 {
		n := uint64(len(*found))
		if n == 0 {
			return blockReadChunk
		}
		return ((uint64(need)-n)*visited + n - 1) / n
	}
}

// rangeTransactionsAfter serves the page of a transactions query with a block
// range behind the cursor. The range is the one read without a cursor, and the
// cursor has to be in it. It reads newest first from the cursor's block and
// stops once the page is filled, so totalCount with an address or type filter
// counts the matches from the cursor, a lower bound.
func (s *Schema) rangeTransactionsAfter(ctx context.Context, filter TransactionFilter, pagination PaginationParams, after *txCursor, blockFrom, blockTo uint64, cut *uint64) (interface{}, error) {
	if after.height < blockFrom || after.height > blockTo {
		return nil, errInvalidListCursor
	}

	need := pagination.Limit + 1
	var collected []map[string]interface{}
	plan := s.transactionScans(ctx, filter, blockFrom, after.height)
	for i := len(plan.scans) - 1; i >= 0 && len(collected) < need; i-- {
		scan := plan.scans[i]
		scan.descending, scan.first, scan.expected = true, 1, expectedBlocks(&collected, need)
		err := scanBlocks(ctx, s.storage, scan, func(h uint64, block *model.Block, err error) (bool, error) {
			if errors.Is(err, port.ErrNotFound) || (err != nil && plan.skips(h)) {
				return true, nil
			}
			if err != nil {
				return false, fmt.Errorf("failed to get block %d: %w", h, s.resolveFailure("failed to get block", err, zap.Uint64("blockNumber", h)))
			}
			matches := s.filterTransactionsFromBlocks([]*model.Block{after.older(block)}, filter)
			reverseSlice(matches)
			collected = append(collected, matches...)
			return len(collected) < need, nil
		})
		if err != nil {
			return nil, err
		}
	}

	totalCount := s.calculateTxTotalCount(ctx, filter, collected)
	page := applyPagination(collected, 0, pagination.Limit)
	resp := s.buildTxConnectionResponse(page, totalCount, len(collected), pagination)
	if cut != nil {
		markScanStopped(resp, *cut)
	}
	return resp, nil
}
