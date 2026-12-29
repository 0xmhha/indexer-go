package systemcontracts

import (
	"context"
	"math/big"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/pkg/core/model"
)

// mintLogs returns the logs of a mint proposal: the minter contract emits
// ProposalCreated and DepositMintProposed with one proposal id.
func mintLogs(id int64) []*model.Log {
	word := func(v uint64) []byte { return common.BigToHash(new(big.Int).SetUint64(v)).Bytes() }
	proposalID := common.BigToHash(big.NewInt(id))
	member := common.BytesToHash(common.Address{0xaa}.Bytes())
	join := func(words ...[]byte) []byte {
		var data []byte
		for _, w := range words {
			data = append(data, w...)
		}
		return data
	}
	return []*model.Log{
		{
			Address: GovMinterAddress, BlockNumber: 1,
			Topics: []common.Hash{EventSigProposalCreated, proposalID, member},
			Data:   join(word(0), word(1), word(2), word(128), word(0)),
		},
		{
			Address: GovMinterAddress, BlockNumber: 1, Index: 1,
			Topics: []common.Hash{EventSigDepositMintProposed, proposalID, {}, member},
			Data:   join(word(0xbb), word(5), word(96), word(0)),
		},
	}
}

// statusLog returns the event of the minter contract that moves proposal id.
func statusLog(signature common.Hash, id int64) *model.Log {
	return &model.Log{
		Address: GovMinterAddress, BlockNumber: 2,
		Topics: []common.Hash{signature, common.BigToHash(big.NewInt(id)), {}},
		Data:   make([]byte, 64),
	}
}

func mintStatuses(t *testing.T, ctx context.Context, s *Store, filter ProposalStatus) map[int64]ProposalStatus {
	t.Helper()
	proposals, err := s.GetDepositMintProposals(ctx, 0, 100, filter)
	require.NoError(t, err)
	out := map[int64]ProposalStatus{}
	for _, p := range proposals {
		out[p.ProposalID.Int64()] = p.Status
	}
	return out
}

// A deposit mint proposal has the status of the governance proposal it
// belongs to, and the status filter selects on that status.
func TestDepositMintProposalsFollowTheirProposal(t *testing.T) {
	db := newTestPebble(t)
	ctx := context.Background()
	parser := NewSystemContractEventParser(db.Store, zap.NewNop())
	for id := int64(1); id <= 4; id++ {
		require.NoError(t, parser.ParseAndIndexLogs(ctx, mintLogs(id)))
	}
	require.NoError(t, parser.ParseAndIndexLogs(ctx, []*model.Log{
		statusLog(EventSigProposalApproved, 1),
		statusLog(EventSigProposalExecuted, 2),
		statusLog(EventSigProposalCancelled, 3),
	}))

	require.Equal(t, map[int64]ProposalStatus{
		1: ProposalStatusApproved, 2: ProposalStatusExecuted, 3: ProposalStatusCancelled, 4: ProposalStatusVoting,
	}, mintStatuses(t, ctx, db.Store, ProposalStatusAll))
	require.Equal(t, map[int64]ProposalStatus{2: ProposalStatusExecuted}, mintStatuses(t, ctx, db.Store, ProposalStatusExecuted))
	require.Equal(t, map[int64]ProposalStatus{4: ProposalStatusVoting}, mintStatuses(t, ctx, db.Store, ProposalStatusVoting))
}

// Without the governance proposal the stored status stands, and a proposal
// that cannot be read is an error.
func TestDepositMintProposalsWithoutTheirProposal(t *testing.T) {
	db := newTestPebble(t)
	ctx := context.Background()
	require.NoError(t, db.StoreDepositMintProposal(ctx, &DepositMintProposal{
		ProposalID: big.NewInt(7), Amount: big.NewInt(1), Status: ProposalStatusVoting, BlockNumber: 1,
	}))
	require.Equal(t, map[int64]ProposalStatus{7: ProposalStatusVoting}, mintStatuses(t, ctx, db.Store, ProposalStatusAll))

	require.NoError(t, db.Put(ctx, ProposalKey(GovMinterAddress, "7"), []byte("not a proposal")))
	_, err := db.GetDepositMintProposals(ctx, 0, 100, ProposalStatusAll)
	require.ErrorContains(t, err, "proposal 7")
}

// A rolled back block takes its status change of the proposal with it.
func TestDepositMintProposalStatusAfterRollback(t *testing.T) {
	db := newTestPebble(t)
	ctx := context.Background()
	parser := NewSystemContractEventParser(db.Store, zap.NewNop())
	indexBlock := func(height uint64, logs []*model.Log) {
		t.Helper()
		txCtx, tx, err := db.BeginBlock(ctx)
		require.NoError(t, err)
		defer tx.Rollback()
		tx.SetHeight(height)
		require.NoError(t, db.SetBlock(txCtx, &model.Block{Number: height, Hash: common.Hash{byte(height)}}))
		require.NoError(t, db.SetLatestHeight(txCtx, height))
		require.NoError(t, parser.ParseAndIndexLogs(txCtx, logs))
		require.NoError(t, tx.Commit())
	}
	indexBlock(1, mintLogs(1))
	indexBlock(2, []*model.Log{statusLog(EventSigProposalExecuted, 1)})
	require.Equal(t, map[int64]ProposalStatus{1: ProposalStatusExecuted}, mintStatuses(t, ctx, db.Store, ProposalStatusAll))

	_, err := db.RollbackTo(ctx, 1, nil)
	require.NoError(t, err)
	require.Equal(t, map[int64]ProposalStatus{1: ProposalStatusVoting}, mintStatuses(t, ctx, db.Store, ProposalStatusAll))
}
