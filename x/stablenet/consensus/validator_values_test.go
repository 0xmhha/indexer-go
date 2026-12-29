package consensus

import (
	"context"
	"errors"
	"math"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/pkg/core/model"
	"github.com/0xmhha/indexer-go/pkg/core/port"
)

// valuesStore holds blocks 1 to 9. Validator 1 proposed the even ones, and
// blocks 1 to 8 have signing records: validator 1 prepared all of them and
// committed all but block 5, validator 2 signed none.
func valuesStore(t *testing.T) (s *Store, first, second common.Address) {
	t.Helper()
	db := newTestPebble(t)
	t.Cleanup(func() { _ = db.Close() })
	s = NewStore(db, nil)
	first, second = common.Address{1}, common.Address{2}
	for n := uint64(1); n <= 9; n++ {
		miner := second
		if n%2 == 0 {
			miner = first
		}
		require.NoError(t, db.SetBlock(t.Context(), &model.Block{Number: n, Hash: common.Hash{byte(n)}, Miner: miner}))
		if n == 9 {
			break
		}
		require.NoError(t, s.UpdateValidatorSigningStats(t.Context(), n, []*ValidatorSigningActivity{
			{BlockNumber: n, ValidatorAddress: first, ValidatorIndex: uint32(n), SignedPrepare: true, SignedCommit: n != 5},
			{BlockNumber: n, ValidatorAddress: second, ValidatorIndex: 4},
		}))
	}
	require.NoError(t, db.SetLatestHeight(t.Context(), 9))
	return s, first, second
}

// TestValidatorSigningStatsCountTheRecords: one validator's statistics are
// those the list of all validators gives it.
func TestValidatorSigningStatsCountTheRecords(t *testing.T) {
	s, first, second := valuesStore(t)
	got, err := s.GetValidatorSigningStats(t.Context(), first, 2, 6)
	require.NoError(t, err)
	require.Equal(t, &ValidatorSigningStats{
		ValidatorAddress: first, ValidatorIndex: 2, // that of the first record
		PrepareSignCount: 5, CommitSignCount: 4, CommitMissCount: 1,
		FromBlock: 2, ToBlock: 6, SigningRate: 100,
		BlocksProposed: 3, TotalBlocks: 5, ProposalRate: 60,
		LastProposedBlock: 6, LastCommittedBlock: 6,
	}, got)

	for _, r := range [][2]uint64{{0, 9}, {1, 1}, {3, 8}, {5, 1000}, {1, math.MaxUint64}} {
		all, err := s.GetAllValidatorsSigningStats(t.Context(), r[0], r[1], 10, 0)
		require.NoError(t, err)
		require.Len(t, all, 2)
		for i, v := range []common.Address{first, second} {
			one, err := s.GetValidatorSigningStats(t.Context(), v, r[0], r[1])
			require.NoError(t, err)
			require.Equal(t, all[i], one, "range %v", r)
		}
	}

	// Without a record there is nothing to miss; a reversed range is empty.
	for _, r := range [][2]uint64{{9, 9}, {6, 2}} {
		none, err := s.GetValidatorSigningStats(t.Context(), first, r[0], r[1])
		require.NoError(t, err)
		require.Zero(t, none.PrepareSignCount+none.PrepareMissCount+none.CommitSignCount+none.CommitMissCount)
		require.Zero(t, none.BlocksProposed)
	}
	reversed, err := s.GetValidatorSigningStats(t.Context(), first, 6, 2)
	require.NoError(t, err)
	require.Zero(t, reversed.TotalBlocks)
}

func TestBlocksIn(t *testing.T) {
	for _, tc := range []struct{ from, to, want uint64 }{
		{0, 0, 1}, {3, 5, 3}, {5, 3, 0},
		{1, math.MaxUint64, math.MaxUint64}, {0, math.MaxUint64, math.MaxUint64},
	} {
		require.Equal(t, tc.want, blocksIn(tc.from, tc.to), "%d to %d", tc.from, tc.to)
	}
}

func TestValidatorStatsCountProposedBlocks(t *testing.T) {
	s, first, second := valuesStore(t)
	cs := NewConsensusStorage(s, zap.NewNop())
	one, err := cs.GetValidatorStats(t.Context(), first, 1, 8)
	require.NoError(t, err)
	require.Equal(t, &ValidatorStats{
		Address: first, TotalBlocks: 8, BlocksProposed: 4,
		PreparesSigned: 8, CommitsSigned: 7, CommitsMissed: 1, ParticipationRate: 87.5,
		LastProposedBlock: 8, LastCommittedBlock: 8, LastSeenBlock: 8,
	}, one)
	all, err := cs.GetAllValidatorStats(t.Context(), 1, 8, 10, 0)
	require.NoError(t, err)
	require.Equal(t, one, all[first])
	require.EqualValues(t, 4, all[second].BlocksProposed)
}

// TestValidatorStatsReadEveryRecord: no record of a long range is left out.
func TestValidatorStatsReadEveryRecord(t *testing.T) {
	db := newTestPebble(t)
	defer func() { _ = db.Close() }()
	s := NewStore(db, nil)
	const n = 1_001 // one more than the largest page
	v := common.Address{1}
	activities := make([]*ValidatorSigningActivity, n)
	for i := range activities {
		activities[i] = &ValidatorSigningActivity{BlockNumber: uint64(i), ValidatorAddress: v, SignedCommit: true}
	}
	ctx, tx, err := db.BeginBlock(t.Context())
	require.NoError(t, err)
	require.NoError(t, s.UpdateValidatorSigningStats(ctx, 0, activities))
	require.NoError(t, tx.Commit())
	got, err := NewConsensusStorage(s, zap.NewNop()).GetValidatorStats(t.Context(), v, 0, n)
	require.NoError(t, err)
	require.EqualValues(t, n, got.CommitsSigned)
}

// failingBlocks fails the read of one block.
type failingBlocks struct {
	Backend
	height uint64
	err    error
}

func (b failingBlocks) GetBlock(ctx context.Context, height uint64) (*model.Block, error) {
	if height == b.height {
		return nil, b.err
	}
	return b.Backend.GetBlock(ctx, height)
}

func TestValidatorParticipationNamesTheProposer(t *testing.T) {
	s, first, _ := valuesStore(t)
	cs := NewConsensusStorage(s, zap.NewNop())
	proposed := func(p *ValidatorParticipation) (out []uint64) {
		for _, b := range p.Blocks {
			if b.WasProposer {
				out = append(out, b.BlockNumber)
			}
		}
		return out
	}
	p, err := cs.GetValidatorParticipation(t.Context(), first, 1, 8, 5, 2)
	require.NoError(t, err)
	require.Len(t, p.Blocks, 5)
	require.Equal(t, []uint64{4, 6}, proposed(p))
	require.EqualValues(t, 2, p.BlocksProposed)

	backend := s.db
	s.db = failingBlocks{backend, 4, port.ErrNotFound}
	p, err = cs.GetValidatorParticipation(t.Context(), first, 1, 8, 5, 2)
	require.NoError(t, err)
	require.Equal(t, []uint64{6}, proposed(p), "a block that is not stored")

	boom := errors.New("boom")
	s.db = failingBlocks{backend, 4, boom}
	_, err = cs.GetValidatorParticipation(t.Context(), first, 1, 8, 5, 2)
	require.ErrorIs(t, err, boom)
}
