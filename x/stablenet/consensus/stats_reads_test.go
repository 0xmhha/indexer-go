package consensus

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/pkg/core/model"
)

var errRead = errors.New("read failed")

// failingReads is a backend whose chosen reads fail.
type failingReads struct {
	Backend
	block uint64 // height whose block cannot be read
	scan  string // prefix of the scans that fail
}

func (f failingReads) GetBlock(ctx context.Context, height uint64) (*model.Block, error) {
	if height == f.block {
		return nil, errRead
	}
	return f.Backend.GetBlock(ctx, height)
}

func (f failingReads) Scan(ctx context.Context, lower, upper []byte, reverse bool, fn func(key, value []byte) bool) error {
	if f.scan != "" && strings.HasPrefix(string(lower), f.scan) {
		return errRead
	}
	return f.Backend.Scan(ctx, lower, upper, reverse, fn)
}

// TestAllValidatorStatsMeanWhatOneValidatorsStatsMean: both count the blocks
// with a signing record and name the last blocks of the range.
func TestAllValidatorStatsMeanWhatOneValidatorsStatsMean(t *testing.T) {
	s, first, second := valuesStore(t)
	cs := NewConsensusStorage(s, zap.NewNop())
	for _, r := range [][2]uint64{{1, 8}, {3, 1000}, {9, 9}} {
		all, err := cs.GetAllValidatorStats(t.Context(), r[0], r[1], 10, 0)
		require.NoError(t, err)
		for addr, got := range all {
			one, err := cs.GetValidatorStats(t.Context(), addr, r[0], r[1])
			require.NoError(t, err)
			require.Equal(t, one, got, "range %v", r)
		}
	}

	// Validator 2 signed no commit: its last block seen is the last it
	// proposed. Block 9 has no signing record yet.
	got, err := cs.GetValidatorStats(t.Context(), second, 1, 1000)
	require.NoError(t, err)
	require.EqualValues(t, 9, got.LastProposedBlock)
	require.Zero(t, got.LastCommittedBlock)
	require.EqualValues(t, 9, got.LastSeenBlock)
	require.EqualValues(t, 8, got.TotalBlocks)

	// Validator 1 did not commit block 5 and proposed block 4 before it.
	got, err = cs.GetValidatorStats(t.Context(), first, 3, 5)
	require.NoError(t, err)
	require.EqualValues(t, 4, got.LastProposedBlock)
	require.EqualValues(t, 4, got.LastCommittedBlock)
	require.EqualValues(t, 4, got.LastSeenBlock)
}

// TestStatisticsReportAFailedRead: an answer is not computed from part of
// what is stored.
func TestStatisticsReportAFailedRead(t *testing.T) {
	s, first, _ := valuesStore(t)
	broken := NewStore(failingReads{Backend: s.db, block: 4}, nil)
	_, err := broken.GetValidatorSigningStats(t.Context(), first, 1, 8)
	require.ErrorIs(t, err, errRead)
	_, err = broken.GetAllValidatorsSigningStats(t.Context(), 1, 8, 10, 0)
	require.ErrorIs(t, err, errRead)

	// A height without a stored block is not a failure.
	stats, err := s.GetValidatorSigningStats(t.Context(), first, 0, 8)
	require.NoError(t, err)
	require.EqualValues(t, 4, stats.BlocksProposed)

	signers := NewConsensusStorage(NewStore(failingReads{Backend: s.db, scan: "/index/wbft/signers/"}, nil), zap.NewNop())
	require.NoError(t, s.SaveWBFTBlockExtra(t.Context(), &WBFTBlockExtra{BlockNumber: 2}))
	_, err = signers.GetConsensusData(t.Context(), 2)
	require.ErrorIs(t, err, errRead)
}

// TestUndecodableRecordsFailTheRead: a stored record that does not decode is
// an error, not a record that is left out.
func TestUndecodableRecordsFailTheRead(t *testing.T) {
	s, first, _ := valuesStore(t)
	require.NoError(t, s.db.Put(t.Context(), WBFTValidatorActivityKey(first, 3), []byte("{")))

	_, err := s.GetValidatorSigningStats(t.Context(), first, 1, 8)
	require.ErrorContains(t, err, "decode validator activity")
	_, err = s.GetValidatorSigningActivity(t.Context(), first, 1, 8, 10, 0)
	require.ErrorContains(t, err, "decode validator activity")
	_, err = s.GetAllValidatorsSigningStats(t.Context(), 1, 8, 10, 0)
	require.ErrorContains(t, err, "decode validator activity")

	require.NoError(t, s.SaveEpochInfo(t.Context(), &EpochInfo{EpochNumber: 1}))
	require.NoError(t, s.db.Put(t.Context(), WBFTEpochKey(2), []byte("{")))
	_, _, err = s.GetEpochsList(t.Context(), 10, 0)
	require.ErrorContains(t, err, "decode epoch info")

	// The latest epoch that cannot be read is not the same as none.
	require.NoError(t, s.db.Put(t.Context(), LatestEpochKey(), []byte{0, 0, 0, 0, 0, 0, 0, 2}))
	require.NoError(t, s.SaveWBFTBlockExtra(t.Context(), &WBFTBlockExtra{BlockNumber: 2}))
	_, err = NewConsensusStorage(s, zap.NewNop()).GetConsensusData(t.Context(), 2)
	require.ErrorContains(t, err, "decode epoch info")
}

// TestEpochWithAValidatorThatNamesNoCandidate: the validator set is not
// answered with that validator left out.
func TestEpochWithAValidatorThatNamesNoCandidate(t *testing.T) {
	s, _, _ := valuesStore(t)
	require.NoError(t, s.SaveEpochInfo(t.Context(), &EpochInfo{
		EpochNumber: 1, Candidates: []Candidate{{Address: common.Address{1}}}, Validators: []uint32{0, 1},
	}))
	require.NoError(t, s.SaveWBFTBlockExtra(t.Context(), &WBFTBlockExtra{BlockNumber: 2}))
	cs := NewConsensusStorage(s, zap.NewNop())
	_, err := cs.GetEpochInfo(t.Context(), 1)
	require.ErrorContains(t, err, "names no candidate")
	_, err = cs.GetConsensusData(t.Context(), 2)
	require.ErrorContains(t, err, "names no candidate")
}
