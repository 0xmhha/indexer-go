package consensus

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/ethereum/go-ethereum/common"
	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/internal/constants"
	"github.com/0xmhha/indexer-go/pkg/core/model"
	"github.com/0xmhha/indexer-go/pkg/core/port"
	"github.com/0xmhha/indexer-go/pkg/storage"
)

// Backend is the storage the WBFT store needs: key-value access (bound to
// the block transaction through ctx while a block is indexed) and the
// stored blocks.
type Backend interface {
	port.KV
	port.BlockReader
	GetLatestHeight(ctx context.Context) (uint64, error)
}

// Store reads and writes WBFT consensus data.
type Store struct {
	db     Backend
	logger *zap.Logger
}

var (
	_ WBFTReader = (*Store)(nil)
	_ WBFTWriter = (*Store)(nil)
)

// NewStore returns a WBFT store over db.
func NewStore(db Backend, logger *zap.Logger) *Store {
	if logger == nil {
		logger = zap.NewNop()
	}
	return &Store{db: db, logger: logger}
}

// Open returns a WBFT store over s, which must provide key-value access and
// stored blocks (the Pebble storage does).
func Open(s any, logger *zap.Logger) (*Store, error) {
	db, ok := s.(Backend)
	if !ok {
		return nil, fmt.Errorf("storage %T does not support WBFT data", s)
	}
	return NewStore(db, logger), nil
}

// getJSON decodes the value of key into v; a missing key is
// port.ErrNotFound.
func (s *Store) getJSON(ctx context.Context, key []byte, what string, v any) error {
	raw, err := s.db.Get(ctx, key)
	if err != nil {
		if errors.Is(err, port.ErrNotFound) {
			return port.ErrNotFound
		}
		return fmt.Errorf("failed to get %s: %w", what, err)
	}
	if err := json.Unmarshal(raw, v); err != nil {
		return fmt.Errorf("failed to decode %s: %w", what, err)
	}
	return nil
}

func (s *Store) putJSON(ctx context.Context, key []byte, what string, v any) error {
	raw, err := json.Marshal(v)
	if err != nil {
		return fmt.Errorf("failed to encode %s: %w", what, err)
	}
	if err := s.db.Put(ctx, key, raw); err != nil {
		return fmt.Errorf("failed to save %s: %w", what, err)
	}
	return nil
}

// scanPrefix visits the keys under prefix in key order (reverse order when
// reverse is set) until fn returns false.
func (s *Store) scanPrefix(ctx context.Context, prefix []byte, reverse bool, fn func(key, value []byte) bool) error {
	return s.db.Scan(ctx, prefix, storage.PrefixEnd(prefix), reverse, fn)
}

// GetWBFTBlockExtra returns WBFT consensus metadata for a block
func (s *Store) GetWBFTBlockExtra(ctx context.Context, blockNumber uint64) (*WBFTBlockExtra, error) {
	var extra WBFTBlockExtra
	if err := s.getJSON(ctx, WBFTBlockExtraKey(blockNumber), "WBFT block extra", &extra); err != nil {
		return nil, err
	}
	return &extra, nil
}

// GetWBFTBlockExtraByHash returns WBFT consensus metadata for a block by
// hash. The block number comes from the stored block, so any storage driver
// that serves blocks by hash works. An unknown hash is port.ErrNotFound.
func (s *Store) GetWBFTBlockExtraByHash(ctx context.Context, blockHash common.Hash) (*WBFTBlockExtra, error) {
	blk, err := s.db.GetBlockByHash(ctx, blockHash)
	if err != nil {
		if errors.Is(err, port.ErrNotFound) {
			return nil, port.ErrNotFound
		}
		return nil, fmt.Errorf("get block by hash: %w", err)
	}
	return s.GetWBFTBlockExtra(ctx, blk.Number)
}

// GetEpochInfo returns epoch information for a specific epoch
func (s *Store) GetEpochInfo(ctx context.Context, epochNumber uint64) (*EpochInfo, error) {
	var info EpochInfo
	if err := s.getJSON(ctx, WBFTEpochKey(epochNumber), "epoch info", &info); err != nil {
		return nil, err
	}
	return &info, nil
}

// GetLatestEpochInfo returns the most recent epoch information
func (s *Store) GetLatestEpochInfo(ctx context.Context) (*EpochInfo, error) {
	raw, err := s.db.Get(ctx, LatestEpochKey())
	if err != nil {
		if errors.Is(err, port.ErrNotFound) {
			return nil, port.ErrNotFound
		}
		return nil, fmt.Errorf("failed to get latest epoch: %w", err)
	}
	epochNumber, err := storage.DecodeUint64(raw)
	if err != nil {
		return nil, fmt.Errorf("failed to decode epoch number: %w", err)
	}
	return s.GetEpochInfo(ctx, epochNumber)
}

// GetEpochInfoForBlock returns the epoch whose validator set applies to the
// block: the one recorded in the last epoch block below it. It is
// port.ErrNotFound when no stored epoch block is below the block, as for
// genesis or a block before the one indexing started at.
func (s *Store) GetEpochInfoForBlock(ctx context.Context, blockNumber uint64) (*EpochInfo, error) {
	latest, err := s.GetLatestEpochInfo(ctx)
	if err != nil {
		return nil, err
	}
	if latest.BlockNumber < blockNumber {
		return latest, nil
	}
	// Epochs are numbered one after another as their blocks are indexed, so
	// a binary search by number takes few reads. A number without a record
	// is below the first stored epoch.
	var found *EpochInfo
	for low, high := uint64(0), latest.EpochNumber; low < high; {
		mid := low + (high-low)/2
		info, err := s.GetEpochInfo(ctx, mid)
		switch {
		case errors.Is(err, port.ErrNotFound):
			low = mid + 1
		case err != nil:
			return nil, err
		case info.BlockNumber < blockNumber:
			found, low = info, mid+1
		default:
			high = mid
		}
	}
	if found == nil {
		return nil, port.ErrNotFound
	}
	return found, nil
}

// proposals is what one proposer has among the blocks of a range.
type proposals struct {
	count uint64
	last  uint64 // the highest block proposed
}

// proposerCounts counts the stored blocks in [from, to] by proposer
// (coinbase), reading no height above the latest one. A height without a
// stored block is left out. It returns the context's error once ctx ended.
func (s *Store) proposerCounts(ctx context.Context, from, to uint64) (map[common.Address]proposals, error) {
	counts := make(map[common.Address]proposals)
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	latest, err := s.db.GetLatestHeight(ctx)
	if errors.Is(err, port.ErrNotFound) {
		return counts, nil // nothing indexed
	}
	if err != nil {
		return nil, fmt.Errorf("get latest height: %w", err)
	}
	to = min(to, latest)
	for n := from; n <= to; n++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		b, err := s.db.GetBlock(ctx, n)
		if err != nil && !errors.Is(err, port.ErrNotFound) {
			return nil, fmt.Errorf("get block %d: %w", n, err)
		}
		if err == nil && b != nil {
			counts[b.Miner] = proposals{count: counts[b.Miner].count + 1, last: n}
		}
		if n == to { // to may be the largest uint64
			break
		}
	}
	return counts, ctx.Err() // once ended, the last block may be missing
}

// GetValidatorSigningStats returns signing statistics for a validator
func (s *Store) GetValidatorSigningStats(ctx context.Context, validatorAddress common.Address, fromBlock, toBlock uint64) (*ValidatorSigningStats, error) {
	stats := &ValidatorSigningStats{ValidatorAddress: validatorAddress, FromBlock: fromBlock, ToBlock: toBlock}
	err := s.scanActivity(ctx, validatorAddress, fromBlock, toBlock, func(activity *ValidatorSigningActivity) bool {
		stats.count(activity)
		return true
	})
	if err != nil {
		return nil, err
	}
	proposed, err := s.proposerCounts(ctx, fromBlock, toBlock)
	if err != nil {
		return nil, err
	}
	stats.finish(proposed[validatorAddress])
	return stats, nil
}

// count adds one signing record of the validator, whose first one gives the
// index.
func (v *ValidatorSigningStats) count(activity *ValidatorSigningActivity) {
	if v.PrepareSignCount+v.PrepareMissCount == 0 {
		v.ValidatorIndex = activity.ValidatorIndex
	}
	if activity.SignedPrepare {
		v.PrepareSignCount++
	} else {
		v.PrepareMissCount++
	}
	if activity.SignedCommit {
		v.CommitSignCount++
		v.LastCommittedBlock = max(v.LastCommittedBlock, activity.BlockNumber)
	} else {
		v.CommitMissCount++
	}
}

// finish sets the rates once every record is counted.
func (v *ValidatorSigningStats) finish(proposed proposals) {
	if records := v.PrepareSignCount + v.PrepareMissCount; records > 0 {
		v.SigningRate = float64(v.PrepareSignCount) / float64(records) * constants.PercentageMultiplier
	}
	v.TotalBlocks = blocksIn(v.FromBlock, v.ToBlock)
	v.BlocksProposed = proposed.count
	v.LastProposedBlock = proposed.last
	if v.TotalBlocks > 0 {
		v.ProposalRate = float64(proposed.count) / float64(v.TotalBlocks) * constants.PercentageMultiplier
	}
}

// blocksIn is the number of heights in [from, to]: 0 when from is above to,
// and the largest uint64 for all heights, one more than it can say.
func blocksIn(from, to uint64) uint64 {
	if from > to {
		return 0
	}
	return max(to-from, to-from+1)
}

// scanActivity visits the signing records of a validator in [from, to] by
// height until fn returns false. A record that does not decode ends the scan
// with its error.
func (s *Store) scanActivity(ctx context.Context, validator common.Address, from, to uint64, fn func(*ValidatorSigningActivity) bool) error {
	if from > to {
		return ctx.Err()
	}
	end := append(WBFTValidatorActivityKey(validator, to), 0) // just past the last record
	var decodeErr error
	err := s.db.Scan(ctx, WBFTValidatorActivityKey(validator, from), end, false, func(key, value []byte) bool {
		var activity ValidatorSigningActivity
		if err := json.Unmarshal(value, &activity); err != nil {
			decodeErr = fmt.Errorf("failed to decode validator activity %s: %w", key, err)
			return false
		}
		return fn(&activity)
	})
	if err := errors.Join(err, decodeErr); err != nil {
		return fmt.Errorf("failed to iterate validator activities: %w", err)
	}
	return nil
}

// clampLimit applies the default and maximum page size.
func clampLimit(limit int) int {
	if limit <= 0 {
		return constants.DefaultMaxPaginationLimit
	}
	if limit > constants.MaxPaginationLimitExtended {
		return constants.MaxPaginationLimitExtended
	}
	return limit
}

// GetAllValidatorsSigningStats returns signing statistics of the validators
// with a signing record in a block range, by address.
func (s *Store) GetAllValidatorsSigningStats(ctx context.Context, fromBlock, toBlock uint64, limit, offset int) ([]*ValidatorSigningStats, error) {
	return s.validatorsStats(ctx, fromBlock, toBlock, false, limit, offset)
}

// GetActiveValidatorsStats is GetAllValidatorsSigningStats with the
// validators that only proposed blocks in the range listed too.
func (s *Store) GetActiveValidatorsStats(ctx context.Context, fromBlock, toBlock uint64, limit, offset int) ([]*ValidatorSigningStats, error) {
	return s.validatorsStats(ctx, fromBlock, toBlock, true, limit, offset)
}

// validatorsStats gives a page of the validators' statistics by address.
func (s *Store) validatorsStats(ctx context.Context, fromBlock, toBlock uint64, withProposers bool, limit, offset int) ([]*ValidatorSigningStats, error) {
	limit = clampLimit(limit)

	// Scan all validator activity records to aggregate stats
	statsMap := make(map[common.Address]*ValidatorSigningStats)
	statsOf := func(validator common.Address) *ValidatorSigningStats {
		stats, ok := statsMap[validator]
		if !ok {
			stats = &ValidatorSigningStats{ValidatorAddress: validator, FromBlock: fromBlock, ToBlock: toBlock}
			statsMap[validator] = stats
		}
		return stats
	}
	var decodeErr error
	err := s.scanPrefix(ctx, WBFTValidatorActivityAllKeyPrefix(), false, func(key, value []byte) bool {
		var activity ValidatorSigningActivity
		if err := json.Unmarshal(value, &activity); err != nil {
			decodeErr = fmt.Errorf("failed to decode validator activity %s: %w", key, err)
			return false
		}
		if activity.BlockNumber >= fromBlock && activity.BlockNumber <= toBlock {
			statsOf(activity.ValidatorAddress).count(&activity)
		}
		return true
	})
	if err := errors.Join(err, decodeErr); err != nil {
		return nil, fmt.Errorf("failed to iterate validator activities: %w", err)
	}

	proposed, err := s.proposerCounts(ctx, fromBlock, toBlock)
	if err != nil {
		return nil, err
	}
	if withProposers {
		for proposer := range proposed {
			if proposer != (common.Address{}) { // a block without a proposer, as genesis
				statsOf(proposer)
			}
		}
	}
	result := make([]*ValidatorSigningStats, 0, len(statsMap))
	for _, stats := range statsMap {
		stats.finish(proposed[stats.ValidatorAddress])
		result = append(result, stats)
	}

	// The map has no order: the pages follow the addresses.
	slices.SortFunc(result, func(a, b *ValidatorSigningStats) int {
		return a.ValidatorAddress.Cmp(b.ValidatorAddress)
	})

	// Apply pagination
	if offset >= len(result) {
		return []*ValidatorSigningStats{}, nil
	}
	end := offset + limit
	if end > len(result) {
		end = len(result)
	}
	return result[offset:end], nil
}

// GetValidatorSigningActivity returns detailed signing activity for a validator
func (s *Store) GetValidatorSigningActivity(ctx context.Context, validatorAddress common.Address, fromBlock, toBlock uint64, limit, offset int) ([]*ValidatorSigningActivity, error) {
	limit = clampLimit(limit)

	result := make([]*ValidatorSigningActivity, 0, 32)
	count := 0
	err := s.scanActivity(ctx, validatorAddress, fromBlock, toBlock, func(activity *ValidatorSigningActivity) bool {
		if count < offset {
			count++
			return true
		}
		result = append(result, activity)
		return len(result) < limit
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}

// signersAt returns the validators indexed under prefix; the address is
// the last element of each key.
func (s *Store) signersAt(ctx context.Context, prefix []byte) ([]common.Address, error) {
	out := make([]common.Address, 0, 32)
	err := s.scanPrefix(ctx, prefix, false, func(key, _ []byte) bool {
		k := string(key)
		if i := strings.LastIndexByte(k, '/'); i >= 0 && i+1 < len(k) {
			out = append(out, common.HexToAddress(k[i+1:]))
		}
		return true
	})
	return out, err
}

// GetBlockSigners returns list of validators who signed a specific block
func (s *Store) GetBlockSigners(ctx context.Context, blockNumber uint64) (preparers []common.Address, committers []common.Address, err error) {
	preparers, err = s.signersAt(ctx, WBFTSignerPrepareIndexKeyPrefix(blockNumber))
	if err != nil {
		return nil, nil, fmt.Errorf("failed to iterate prepare signers: %w", err)
	}
	committers, err = s.signersAt(ctx, WBFTSignerCommitIndexKeyPrefix(blockNumber))
	if err != nil {
		return nil, nil, fmt.Errorf("failed to iterate commit signers: %w", err)
	}
	return preparers, committers, nil
}

// GetEpochsList returns a paginated list of epochs, ordered by epoch number descending
func (s *Store) GetEpochsList(ctx context.Context, limit, offset int) ([]*EpochInfo, int, error) {
	// The latest epoch key lives under /meta/wbft/, outside this prefix.
	var allEpochs []*EpochInfo
	var decodeErr error
	err := s.scanPrefix(ctx, WBFTEpochKeyPrefix(), true, func(key, value []byte) bool {
		var info EpochInfo
		if err := json.Unmarshal(value, &info); err != nil {
			decodeErr = fmt.Errorf("failed to decode epoch info %s: %w", key, err)
			return false
		}
		allEpochs = append(allEpochs, &info)
		return true
	})
	if err := errors.Join(err, decodeErr); err != nil {
		return nil, 0, fmt.Errorf("failed to iterate epochs: %w", err)
	}

	totalCount := len(allEpochs)
	if offset >= totalCount {
		return []*EpochInfo{}, totalCount, nil
	}
	end := offset + limit
	if end > totalCount {
		end = totalCount
	}
	return allEpochs[offset:end], totalCount, nil
}

// SaveWBFTBlockExtra saves WBFT consensus metadata for a block
func (s *Store) SaveWBFTBlockExtra(ctx context.Context, extra *WBFTBlockExtra) error {
	return s.putJSON(ctx, WBFTBlockExtraKey(extra.BlockNumber), "WBFT block extra", extra)
}

// SaveEpochInfo saves epoch information and makes it the latest epoch
func (s *Store) SaveEpochInfo(ctx context.Context, epochInfo *EpochInfo) error {
	if err := s.putJSON(ctx, WBFTEpochKey(epochInfo.EpochNumber), "epoch info", epochInfo); err != nil {
		return err
	}
	if err := s.db.Put(ctx, LatestEpochKey(), storage.EncodeUint64(epochInfo.EpochNumber)); err != nil {
		return fmt.Errorf("failed to update latest epoch: %w", err)
	}
	return nil
}

// UpdateValidatorSigningStats records the signing activity of validators
// for a block, with signer indexes. While a block is indexed the writes
// belong to the block transaction.
func (s *Store) UpdateValidatorSigningStats(ctx context.Context, blockNumber uint64, signingActivities []*ValidatorSigningActivity) error {
	for _, activity := range signingActivities {
		if err := s.putJSON(ctx, WBFTValidatorActivityKey(activity.ValidatorAddress, activity.BlockNumber), "validator activity", activity); err != nil {
			return err
		}
		if activity.SignedPrepare {
			if err := s.db.Put(ctx, WBFTSignerPrepareIndexKey(activity.BlockNumber, activity.ValidatorAddress), []byte{1}); err != nil {
				return fmt.Errorf("failed to save prepare signer index: %w", err)
			}
		}
		if activity.SignedCommit {
			if err := s.db.Put(ctx, WBFTSignerCommitIndexKey(activity.BlockNumber, activity.ValidatorAddress), []byte{1}); err != nil {
				return fmt.Errorf("failed to save commit signer index: %w", err)
			}
		}
	}
	return nil
}

// GetBlock returns a stored block (the proposer of WBFT data).
func (s *Store) GetBlock(ctx context.Context, height uint64) (*model.Block, error) {
	return s.db.GetBlock(ctx, height)
}
