package systemcontracts

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/ethereum/go-ethereum/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/pkg/core/model"
	"github.com/0xmhha/indexer-go/pkg/events"
	"github.com/0xmhha/indexer-go/pkg/feature"
	"github.com/0xmhha/indexer-go/pkg/storage"
	sc "github.com/0xmhha/indexer-go/x/stablenet/systemcontracts"
)

const blockTime = uint64(1_700_000_014)

// TestRecordsCarryTheirBlockTime indexes one log of each stored record kind
// and requires the stored record and the published event to have the time of
// the block that holds the log.
func TestRecordsCarryTheirBlockTime(t *testing.T) {
	a := common.HexToAddress("0xaaaa000000000000000000000000000000000001")
	b := common.HexToAddress("0xbbbb000000000000000000000000000000000002")
	id := common.BigToHash(common.Big1)
	text := append(append(word(32), word(2)...), common.RightPadBytes([]byte("wd"), 32)...)
	join := func(parts ...[]byte) []byte {
		var out []byte
		for _, p := range parts {
			out = append(out, p...)
		}
		return out
	}
	type entry struct {
		addr   common.Address
		topics []common.Hash
		data   []byte
	}
	entries := []entry{
		{sc.NativeCoinAdapterAddress, []common.Hash{sc.EventSigMint, addrTopic(a), addrTopic(b)}, word(5)},
		{sc.NativeCoinAdapterAddress, []common.Hash{sc.EventSigBurn, addrTopic(a)}, word(1)},
		{sc.GovMinterAddress, []common.Hash{sc.EventSigBurnExecuted, addrTopic(b), common.BytesToHash(word(1))}, text},
		{sc.NativeCoinAdapterAddress, []common.Hash{sc.EventSigMinterConfigured, addrTopic(a)}, word(9)},
		{sc.NativeCoinAdapterAddress, []common.Hash{sc.EventSigMinterRemoved, addrTopic(a)}, nil},
		{sc.GovMinterAddress, []common.Hash{sc.EventSigProposalCreated, id, addrTopic(a)},
			join(word(1), word(1), word(2), word(128), word(0))},
		{sc.GovMinterAddress, []common.Hash{sc.EventSigProposalVoted, id, addrTopic(a)}, join(word(1), word(1), word(0))},
		{sc.GovValidatorAddress, []common.Hash{sc.EventSigMemberAdded, addrTopic(a)}, join(word(4), word(3))},
		{sc.GovValidatorAddress, []common.Hash{sc.EventSigMemberChanged, addrTopic(a), addrTopic(b)}, nil},
		{sc.GovValidatorAddress, []common.Hash{sc.EventSigGasTipUpdated, addrTopic(a)}, join(word(1), word(2))},
		{sc.GovMasterMinterAddress, []common.Hash{sc.EventSigEmergencyPaused, id}, nil},
		{sc.GovMinterAddress, []common.Hash{sc.EventSigDepositMintProposed, id, common.HexToHash("0xde"), addrTopic(a)},
			join(addrTopic(b).Bytes(), word(10), word(96), word(2), common.RightPadBytes([]byte("br"), 32))},
		{sc.GovCouncilAddress, []common.Hash{sc.EventSigAddressBlacklisted, addrTopic(a), id}, nil},
		{sc.GovCouncilAddress, []common.Hash{sc.EventSigAuthorizedAccountAdded, addrTopic(a), id}, nil},
		{sc.GovCouncilAddress, []common.Hash{sc.EventSigMaxProposalsPerMemberUpdated}, join(word(1), word(2))},
		{sc.GovCouncilAddress, []common.Hash{sc.EventSigProposalExecutionSkipped, addrTopic(a), id}, text},
	}

	ctx := context.Background()
	db, err := storage.NewPebbleStorage(storage.DefaultConfig(t.TempDir()))
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	store, err := sc.Open(db, zap.NewNop())
	require.NoError(t, err)

	var published []*sc.SystemContractEvent
	publish := func(ev events.Event) bool {
		if e, ok := ev.(*sc.SystemContractEvent); ok {
			published = append(published, e)
		}
		return true
	}
	parser := sc.NewSystemContractEventParser(store, zap.NewNop())
	parser.SetPublisher(publish)
	h := &handler{parser: parser, logger: zap.NewNop(), publishFn: publish}

	receipt := &model.Receipt{TxHash: common.HexToHash("0x01")}
	for i, e := range entries {
		receipt.Logs = append(receipt.Logs, &model.Log{Address: e.addr, Topics: e.topics, Data: e.data,
			BlockNumber: 7, TxHash: receipt.TxHash, Index: uint(i)})
	}
	require.NoError(t, h.HandleBlock(ctx, &feature.Block{
		Model:    &model.Block{Number: 7, Time: blockTime},
		Receipts: []*model.Receipt{receipt},
	}))

	require.Len(t, published, len(entries))
	for _, e := range published {
		assert.Equal(t, time.Unix(int64(blockTime), 0), e.CreatedAt, "event %s", e.EventName)
	}

	// times returns the times of records, and fails on a read error or on a
	// kind that was not stored.
	kinds := map[string]func(*testing.T) []uint64{
		"mint": func(t *testing.T) []uint64 {
			r, err := store.GetMintEvents(ctx, 0, 100, common.Address{}, 0, 0)
			require.NoError(t, err)
			return timesOf(r, func(v *sc.MintEvent) uint64 { return v.Timestamp })
		},
		"burn": func(t *testing.T) []uint64 {
			r, err := store.GetBurnEvents(ctx, 0, 100, common.Address{}, 0, 0)
			require.NoError(t, err)
			return timesOf(r, func(v *sc.BurnEvent) uint64 { return v.Timestamp })
		},
		"minter config": func(t *testing.T) []uint64 {
			r, err := store.GetMinterConfigHistory(ctx, 0, 100)
			require.NoError(t, err)
			return timesOf(r, func(v *sc.MinterConfigEvent) uint64 { return v.Timestamp })
		},
		"proposal": func(t *testing.T) []uint64 {
			r, err := store.GetProposals(ctx, sc.ProposalFilter{Status: sc.ProposalStatusAll}, 0, 0)
			require.NoError(t, err)
			return timesOf(r, func(v *sc.Proposal) uint64 { return v.CreatedAt })
		},
		"vote": func(t *testing.T) []uint64 {
			r, err := store.GetProposalVotes(ctx, sc.GovMinterAddress, common.Big1)
			require.NoError(t, err)
			return timesOf(r, func(v *sc.ProposalVote) uint64 { return v.Timestamp })
		},
		"member change": func(t *testing.T) []uint64 {
			r, err := store.GetMemberHistory(ctx, sc.GovValidatorAddress)
			require.NoError(t, err)
			return timesOf(r, func(v *sc.MemberChangeEvent) uint64 { return v.Timestamp })
		},
		"validator change": func(t *testing.T) []uint64 {
			r, err := store.GetValidatorHistory(ctx, b)
			require.NoError(t, err)
			return timesOf(r, func(v *sc.ValidatorChangeEvent) uint64 { return v.Timestamp })
		},
		"gas tip": func(t *testing.T) []uint64 {
			r, err := store.GetGasTipHistory(ctx, 0, 100)
			require.NoError(t, err)
			return timesOf(r, func(v *sc.GasTipUpdateEvent) uint64 { return v.Timestamp })
		},
		"emergency pause": func(t *testing.T) []uint64 {
			r, err := store.GetEmergencyPauseHistory(ctx, sc.GovMasterMinterAddress)
			require.NoError(t, err)
			return timesOf(r, func(v *sc.EmergencyPauseEvent) uint64 { return v.Timestamp })
		},
		"deposit mint proposal": func(t *testing.T) []uint64 {
			r, err := store.GetDepositMintProposals(ctx, 0, 100, sc.ProposalStatusAll)
			require.NoError(t, err)
			return timesOf(r, func(v *sc.DepositMintProposal) uint64 { return v.Timestamp })
		},
		"blacklist": func(t *testing.T) []uint64 {
			r, err := store.GetBlacklistHistory(ctx, a)
			require.NoError(t, err)
			return timesOf(r, func(v *sc.BlacklistEvent) uint64 { return v.Timestamp })
		},
		"authorized account": func(t *testing.T) []uint64 {
			// No query returns these records; read the stored one.
			data, err := db.Get(ctx, sc.AuthorizedAccountEventKey(sc.GovCouncilAddress, 7, 13))
			require.NoError(t, err)
			var v sc.AuthorizedAccountEvent
			require.NoError(t, json.Unmarshal(data, &v))
			return []uint64{v.Timestamp}
		},
		"max proposals update": func(t *testing.T) []uint64 {
			r, err := store.GetMaxProposalsUpdateHistory(ctx, sc.GovCouncilAddress)
			require.NoError(t, err)
			return timesOf(r, func(v *sc.MaxProposalsUpdateEvent) uint64 { return v.Timestamp })
		},
		"execution skipped": func(t *testing.T) []uint64 {
			r, err := store.GetProposalExecutionSkippedEvents(ctx, sc.GovCouncilAddress, nil)
			require.NoError(t, err)
			return timesOf(r, func(v *sc.ProposalExecutionSkippedEvent) uint64 { return v.Timestamp })
		},
	}
	for name, times := range kinds {
		t.Run(name, func(t *testing.T) {
			got := times(t)
			require.NotEmpty(t, got)
			for _, ts := range got {
				assert.Equal(t, blockTime, ts)
			}
		})
	}
}

func timesOf[T any](records []T, at func(T) uint64) []uint64 {
	out := make([]uint64, 0, len(records))
	for _, r := range records {
		out = append(out, at(r))
	}
	return out
}
