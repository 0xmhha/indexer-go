package consensus

import (
	"context"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/pkg/core/model"
)

// oneValidator is the epoch info a block carries for a set of one validator.
func oneValidator(number, block uint64, validator common.Address) *EpochInfo {
	return &EpochInfo{
		EpochNumber: number, BlockNumber: block,
		Candidates: []Candidate{{Address: validator}}, Validators: []uint32{0},
	}
}

// saveBlock stores a block and its WBFT data as the feature does: the epoch
// info a block carries is in its extra and among the epochs.
func saveBlock(t *testing.T, s *Store, n uint64, carried *EpochInfo) {
	t.Helper()
	db, ok := s.db.(interface {
		SetBlock(context.Context, *model.Block) error
	})
	require.True(t, ok)
	require.NoError(t, db.SetBlock(t.Context(), &model.Block{Number: n, Hash: common.Hash{byte(n), 1}}))
	require.NoError(t, s.SaveWBFTBlockExtra(t.Context(), &WBFTBlockExtra{BlockNumber: n, EpochInfo: carried}))
	if carried != nil {
		require.NoError(t, s.SaveEpochInfo(t.Context(), carried))
	}
}

// TestConsensusDataWithoutAKnownEpoch: indexing began after the epoch block of
// the first blocks, so nothing says how many of the validators signed them.
func TestConsensusDataWithoutAKnownEpoch(t *testing.T) {
	db := newTestPebble(t)
	defer func() { _ = db.Close() }()
	s := NewStore(db, nil)
	saveBlock(t, s, 15, nil)
	require.NoError(t, s.UpdateValidatorSigningStats(t.Context(), 15, []*ValidatorSigningActivity{{
		BlockNumber: 15, ValidatorAddress: common.Address{0xa}, SignedCommit: true,
	}}))
	saveBlock(t, s, 20, oneValidator(2, 20, common.Address{0xb}))

	got, err := NewConsensusStorage(s, zap.NewNop()).GetConsensusData(t.Context(), 15)
	require.NoError(t, err)
	require.Equal(t, 1, got.CommitCount)
	require.Empty(t, got.Validators)
	require.False(t, got.IsHealthy())
}

// TestConsensusDataNamesTheEpochOfTheBlock: a block shows the set recorded in
// the last epoch block below it, and only a block that carries epoch info is
// an epoch boundary.
func TestConsensusDataNamesTheEpochOfTheBlock(t *testing.T) {
	db := newTestPebble(t)
	defer func() { _ = db.Close() }()
	s := NewStore(db, nil)
	sets := []common.Address{{0xa}, {0xb}, {0xc}}
	carried := map[uint64]*EpochInfo{}
	for i, n := range []uint64{0, 10, 20} {
		carried[n] = oneValidator(uint64(i), n, sets[i])
	}
	for _, n := range []uint64{0, 1, 5, 10, 11, 20, 21, 25} {
		saveBlock(t, s, n, carried[n])
	}
	cs := NewConsensusStorage(s, zap.NewNop())

	for _, tc := range []struct {
		block    uint64
		epoch    int // -1: none applies
		boundary bool
	}{
		{0, -1, true},
		{1, 0, false}, {5, 0, false}, {10, 0, true},
		{11, 1, false}, {20, 1, true},
		{21, 2, false}, {25, 2, false},
	} {
		got, err := cs.GetConsensusData(t.Context(), tc.block)
		require.NoError(t, err)
		require.Equal(t, tc.boundary, got.IsEpochBoundary, "block %d", tc.block)
		if tc.epoch < 0 {
			require.Nil(t, got.EpochInfo, "block %d", tc.block)
			require.Empty(t, got.Validators, "block %d", tc.block)
			continue
		}
		require.NotNil(t, got.EpochInfo, "block %d", tc.block)
		require.EqualValues(t, tc.epoch, got.EpochInfo.EpochNumber, "block %d", tc.block)
		require.Equal(t, []common.Address{sets[tc.epoch]}, got.Validators, "block %d", tc.block)
	}
}

// countedReads counts the key-value reads.
type countedReads struct {
	Backend
	reads *int
}

func (c countedReads) Get(ctx context.Context, key []byte) ([]byte, error) {
	*c.reads++
	return c.Backend.Get(ctx, key)
}

func (c countedReads) Scan(ctx context.Context, lower, upper []byte, reverse bool, fn func(key, value []byte) bool) error {
	return c.Backend.Scan(ctx, lower, upper, reverse, func(key, value []byte) bool {
		*c.reads++
		return fn(key, value)
	})
}

// TestBlockEpochIsFoundInFewReads: the epoch of an old block is found without
// reading every epoch, and a block before the first stored epoch (indexing
// started later) is answered without one.
func TestBlockEpochIsFoundInFewReads(t *testing.T) {
	db := newTestPebble(t)
	defer func() { _ = db.Close() }()
	s := NewStore(db, nil)
	// Epochs 30 to 1029, carried by blocks 300, 310, ...
	const first, count = 30, 1000
	for i := uint64(first); i < first+count; i++ {
		require.NoError(t, s.SaveEpochInfo(t.Context(), oneValidator(i, i*10, common.Address{byte(i % 251)})))
	}
	for _, n := range []uint64{295, 300, 301, 310, 5005, 10290, 20000} {
		saveBlock(t, s, n, nil)
	}
	reads := 0
	cs := NewConsensusStorage(NewStore(countedReads{Backend: db, reads: &reads}, nil), zap.NewNop())

	for block, epoch := range map[uint64]int{
		295: -1, 300: -1, 301: 30, 310: 30, 5005: 500, 10290: 1028, 20000: 1029,
	} {
		reads = 0
		got, err := cs.GetConsensusData(t.Context(), block)
		require.NoError(t, err)
		require.False(t, got.IsEpochBoundary, "block %d", block)
		require.LessOrEqual(t, reads, 20, "block %d", block)
		if epoch < 0 {
			require.Nil(t, got.EpochInfo, "block %d", block)
			continue
		}
		require.NotNil(t, got.EpochInfo, "block %d", block)
		require.EqualValues(t, epoch, got.EpochInfo.EpochNumber, "block %d", block)
	}
}

// TestSavedConsensusDataKeepsItsEpochBoundary: what SaveConsensusData stores
// of a boundary block says that it carries epoch info.
func TestSavedConsensusDataKeepsItsEpochBoundary(t *testing.T) {
	db := newTestPebble(t)
	defer func() { _ = db.Close() }()
	require.NoError(t, db.SetBlock(t.Context(), &model.Block{Number: 7}))
	cs := NewConsensusStorage(NewStore(db, nil), zap.NewNop())
	require.NoError(t, cs.SaveConsensusData(t.Context(), &ConsensusData{
		BlockNumber: 7, IsEpochBoundary: true,
		EpochInfo: &EpochData{EpochNumber: 0, Candidates: []CandidateInfo{{Address: common.Address{1}}}},
	}))
	got, err := cs.GetConsensusData(t.Context(), 7)
	require.NoError(t, err)
	require.True(t, got.IsEpochBoundary)
}

// TestAllValidatorStatsListProposersWithoutRecords: a validator that proposed
// in the range but has no signing record there is listed as GetValidatorStats
// gives it, in address order.
func TestAllValidatorStatsListProposersWithoutRecords(t *testing.T) {
	s, first, second := valuesStore(t) // blocks 1 to 9, records 1 to 8
	db, ok := s.db.(interface {
		SetBlock(context.Context, *model.Block) error
		SetLatestHeight(context.Context, uint64) error
	})
	require.True(t, ok)
	// third sorts before the others and has no signing record.
	third := common.Address{0, 1}
	require.NoError(t, db.SetBlock(t.Context(), &model.Block{Number: 10, Miner: third}))
	require.NoError(t, db.SetBlock(t.Context(), &model.Block{Number: 11})) // no proposer
	require.NoError(t, db.SetLatestHeight(t.Context(), 11))
	cs := NewConsensusStorage(s, zap.NewNop())

	all, err := cs.GetAllValidatorStats(t.Context(), 9, 11, 10, 0)
	require.NoError(t, err)
	require.Len(t, all, 2) // second proposed block 9, third block 10
	for _, v := range []common.Address{second, third} {
		one, err := cs.GetValidatorStats(t.Context(), v, 9, 11)
		require.NoError(t, err)
		require.Equal(t, one, all[v])
	}

	for offset, want := range []common.Address{third, first, second} {
		page, err := cs.GetAllValidatorStats(t.Context(), 1, 11, 1, offset)
		require.NoError(t, err)
		require.Len(t, page, 1, "offset %d", offset)
		require.Contains(t, page, want, "offset %d", offset)
	}
	page, err := cs.GetAllValidatorStats(t.Context(), 1, 11, 1, 3)
	require.NoError(t, err)
	require.Empty(t, page)
}
