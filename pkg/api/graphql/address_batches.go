package graphql

import (
	"context"
	"errors"
	"slices"
	"strconv"

	"github.com/ethereum/go-ethereum/common"
	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/pkg/core/model"
	"github.com/0xmhha/indexer-go/pkg/core/port"
)

// addressTransactions reads the transactions of an address list in one
// batch, in the order of hashes. A transaction the batch left out, for
// whatever reason, is read alone, so a failed batch does not change the
// answer; one that cannot be read is nil and logged. The exception is a
// PostgreSQL snapshot, whose transaction a failed statement ends.
func (s *Schema) addressTransactions(ctx context.Context, hashes []common.Hash, address string) ([]*model.Transaction, []*port.TxLocation) {
	txs := make([]*model.Transaction, len(hashes))
	locations := make([]*port.TxLocation, len(hashes))
	if len(hashes) == 0 {
		return txs, locations
	}
	got, gotLocations, err := s.storage.GetTransactions(ctx, hashes)
	copy(txs, got)
	copy(locations, gotLocations)
	if err != nil && ctx.Err() != nil {
		s.logger.Error("failed to get transactions", zap.String("address", address), zap.Error(err))
		return txs, locations
	}
	for i, hash := range hashes {
		if txs[i] != nil {
			continue
		}
		tx, location, err := s.storage.GetTransaction(ctx, hash)
		switch {
		case errors.Is(err, port.ErrNotFound):
			s.logger.Warn("transaction not found", zap.String("txHash", hash.Hex()), zap.String("address", address))
		case err != nil:
			s.logger.Error("failed to get transaction",
				zap.String("txHash", hash.Hex()), zap.String("address", address), zap.Error(err))
		default:
			txs[i], locations[i] = tx, location
		}
	}
	return txs, locations
}

// blockTimestamps returns the time of each block that holds one of
// locations, by height. A store with port.BlockTimeReader is asked once;
// without it, or when that read fails, each block is read alone and one that
// cannot be read has no entry.
func (s *Schema) blockTimestamps(ctx context.Context, locations []*port.TxLocation) map[uint64]string {
	heights := make([]uint64, 0, len(locations))
	for _, location := range locations {
		if location != nil {
			heights = append(heights, location.BlockHeight)
		}
	}
	slices.Sort(heights)
	heights = slices.Compact(heights)

	times := make(map[uint64]string, len(heights))
	if reader, ok := s.storage.(port.BlockTimeReader); ok && len(heights) > 0 {
		got, err := reader.GetBlockTimes(ctx, heights)
		if err == nil {
			for h, t := range got {
				times[h] = strconv.FormatUint(t, 10)
			}
			return times
		}
		if ctx.Err() != nil {
			return times
		}
	}
	for _, h := range heights {
		if b, err := s.storage.GetBlock(ctx, h); err == nil && b != nil {
			times[h] = strconv.FormatUint(b.Time, 10)
		}
	}
	return times
}

// setBlockTimestamp adds the time of the transaction's block to its map,
// when that block was read.
func setBlockTimestamp(txMap map[string]interface{}, location *port.TxLocation, times map[uint64]string) {
	if location == nil {
		return
	}
	if ts, ok := times[location.BlockHeight]; ok {
		txMap["blockTimestamp"] = ts
	}
}
