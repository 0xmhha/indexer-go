package api

import (
	"context"
	"math/big"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/pkg/core/model"
	"github.com/0xmhha/indexer-go/pkg/core/port"
	sc "github.com/0xmhha/indexer-go/x/stablenet/systemcontracts"
)

// A rolled back block takes its status change of a proposal with it, and the
// deposit mint proposal follows.
func TestDepositMintProposalStatusAfterRollback(t *testing.T) {
	forEachDriver(t, func(t *testing.T, db kvQueryStore) {
		blocks, ok := db.(interface {
			port.BlockTransactor
			port.BlockWriter
			port.Rollbacker
			SetLatestHeight(context.Context, uint64) error
		})
		require.True(t, ok)
		ctx := context.Background()
		s := sc.NewStore(db, zap.NewNop())
		id := big.NewInt(1)
		indexBlock := func(height uint64, write func(context.Context)) {
			t.Helper()
			txCtx, tx, err := blocks.BeginBlock(ctx)
			require.NoError(t, err)
			defer tx.Rollback()
			tx.SetHeight(height)
			require.NoError(t, blocks.SetBlock(txCtx, &model.Block{Number: height, Hash: common.Hash{byte(height)}}))
			require.NoError(t, blocks.SetLatestHeight(txCtx, height))
			write(txCtx)
			require.NoError(t, tx.Commit())
		}
		status := func() sc.ProposalStatus {
			t.Helper()
			proposals, err := s.GetDepositMintProposals(ctx, 0, 100, sc.ProposalStatusAll)
			require.NoError(t, err)
			require.Len(t, proposals, 1)
			return proposals[0].Status
		}
		indexBlock(1, func(ctx context.Context) {
			require.NoError(t, s.StoreProposal(ctx, &sc.Proposal{Contract: sc.GovMinterAddress, ProposalID: id, MemberVersion: big.NewInt(1), Status: sc.ProposalStatusVoting, BlockNumber: 1}))
			require.NoError(t, s.StoreDepositMintProposal(ctx, &sc.DepositMintProposal{ProposalID: id, Amount: id, Status: sc.ProposalStatusVoting, BlockNumber: 1}))
		})
		indexBlock(2, func(ctx context.Context) {
			require.NoError(t, s.UpdateProposalStatus(ctx, sc.GovMinterAddress, id, sc.ProposalStatusExecuted, 2))
		})
		require.Equal(t, sc.ProposalStatusExecuted, status())

		_, err := blocks.RollbackTo(ctx, 1, nil)
		require.NoError(t, err)
		require.Equal(t, sc.ProposalStatusVoting, status())
	})
}
