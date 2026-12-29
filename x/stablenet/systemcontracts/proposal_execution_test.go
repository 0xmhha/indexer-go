package systemcontracts

import (
	"context"
	"math/big"
	"testing"

	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/pkg/core/model"
	"github.com/0xmhha/indexer-go/pkg/events"
)

// An execution that fails leaves the proposal as it was, to be tried again;
// only a successful one marks it Executed at its block.
func TestFailedExecutionKeepsTheProposalOpen(t *testing.T) {
	db := newTestPebble(t)
	ctx := context.Background()
	parser := NewSystemContractEventParser(db.Store, zap.NewNop())
	var published []any
	parser.SetPublisher(func(e events.Event) bool {
		if ev, ok := e.(*SystemContractEvent); ok && ev.EventName == SystemContractEventProposalExecuted {
			published = append(published, ev.Data["success"])
		}
		return true
	})
	index := func(logs ...*model.Log) {
		t.Helper()
		require.NoError(t, parser.ParseAndIndexLogs(ctx, logs))
	}
	proposal := func(id int64) *Proposal {
		t.Helper()
		p, err := db.GetProposalById(ctx, GovMinterAddress, big.NewInt(id))
		require.NoError(t, err)
		require.NotNil(t, p)
		return p
	}
	index(mintLogs(1)...)
	index(mintLogs(2)...)
	index(statusLog(EventSigProposalApproved, 1), statusLog(EventSigProposalApproved, 2))

	index(executedLog(1, false), executedLog(2, false))
	require.Equal(t, ProposalStatusApproved, proposal(1).Status)
	require.Nil(t, proposal(1).ExecutedAt)
	require.Equal(t, []any{false, false}, published)
	require.Equal(t, map[int64]ProposalStatus{1: ProposalStatusApproved, 2: ProposalStatusApproved},
		mintStatuses(t, ctx, db.Store, ProposalStatusAll))

	retry := executedLog(1, true)
	retry.BlockNumber = 3
	index(retry, statusLog(EventSigProposalFailed, 2))
	require.Equal(t, ProposalStatusExecuted, proposal(1).Status)
	require.NotNil(t, proposal(1).ExecutedAt)
	require.EqualValues(t, 3, *proposal(1).ExecutedAt)
	require.Nil(t, proposal(2).ExecutedAt, "a failed proposal was not executed")
	require.Equal(t, []any{false, false, true}, published)
	require.Equal(t, map[int64]ProposalStatus{1: ProposalStatusExecuted, 2: ProposalStatusFailed},
		mintStatuses(t, ctx, db.Store, ProposalStatusAll))
}

// A ProposalExecuted log without its success word is malformed.
func TestProposalExecutedWithoutResult(t *testing.T) {
	parser, mock := newTestParser()
	log := executedLog(1, true)
	log.Data = log.Data[:31]
	require.Error(t, parser.parseProposalExecutedEvent(context.Background(), log))
	require.Empty(t, mock.proposalStatusUpdates)
}
