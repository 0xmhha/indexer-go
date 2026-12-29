package bundle_test

import (
	"context"
	"encoding/json"
	"strconv"
	"testing"
	"time"

	"github.com/ethereum/go-ethereum/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/pkg/api/graphql"
	"github.com/0xmhha/indexer-go/pkg/api/jsonrpc"
	"github.com/0xmhha/indexer-go/pkg/app/apptest"
	"github.com/0xmhha/indexer-go/pkg/events"
	"github.com/0xmhha/indexer-go/pkg/testchain"
	"github.com/0xmhha/indexer-go/x/stablenet/features/systemcontracts"
	sccontracts "github.com/0xmhha/indexer-go/x/stablenet/systemcontracts"
)

// TestSystemContractRecordTimes indexes the StableNet scenario and requires
// the GraphQL and JSON-RPC answers and the first published event to have the
// time of their block; the answers also for records stored without one.
func TestSystemContractRecordTimes(t *testing.T) {
	sc := testchain.BuildStableNet()
	srv := testchain.NewServer(sc.Chain)
	t.Cleanup(srv.Close)
	cfg := apptest.Config(t, srv.URL())
	apptest.Enable(cfg, systemcontracts.Name)
	a := apptest.Start(t, cfg)
	sub := a.EventBus().Subscribe("record-times", []events.EventType{sccontracts.EventTypeSystemContract}, nil, 1000)
	apptest.FetchAll(t, a, 0, sc.Chain.Head())
	ctx := context.Background()

	blockTime := func(height uint64) string {
		b, err := a.Storage().GetBlock(ctx, height)
		require.NoError(t, err)
		require.NotZero(t, b.Time)
		return strconv.FormatUint(b.Time, 10)
	}
	// The scenario mints and burns in block 5 and proposes in block 6.
	transfer, proposal := blockTime(5), blockTime(6)

	select {
	case ev := <-sub.Channel:
		e := ev.(*sccontracts.SystemContractEvent)
		assert.Equal(t, blockTime(e.BlockNumber), strconv.FormatInt(e.CreatedAt.Unix(), 10), "event %s", e.EventName)
	case <-time.After(5 * time.Second):
		t.Fatal("no system contract event")
	}

	check := func(t *testing.T) {
		h, err := graphql.NewHandler(a.Storage(), zap.NewNop())
		require.NoError(t, err)
		res := h.ExecuteQuery(`{
			mintEvents(filter: {}) { nodes { timestamp } }
			burnEvents(filter: {}) { nodes { timestamp } }
			proposals { nodes { createdAt executedAt } }
			depositMintProposals(filter: {}) { timestamp }
		}`, nil)
		require.Empty(t, res.Errors)
		got, err := json.Marshal(res.Data)
		require.NoError(t, err)
		assert.JSONEq(t, `{
			"mintEvents": {"nodes": [{"timestamp": "`+transfer+`"}]},
			"burnEvents": {"nodes": [{"timestamp": "`+transfer+`"}]},
			"proposals": {"nodes": [{"createdAt": "`+proposal+`", "executedAt": null}]},
			"depositMintProposals": [{"timestamp": "`+proposal+`"}]
		}`, string(got))

		rpc := jsonrpc.NewHandler(a.Storage(), zap.NewNop())
		minter := common.Address(testchain.GovMinter).Hex()
		for _, tc := range []struct{ method, params, list, field, want string }{
			{"getMintEvents", `{}`, "events", "timestamp", transfer},
			{"getBurnEvents", `{}`, "events", "timestamp", transfer},
			{"getProposals", `{"contract":"` + minter + `"}`, "proposals", "createdAt", proposal},
		} {
			res, rpcErr := rpc.HandleMethod(ctx, tc.method, json.RawMessage(tc.params))
			require.Nil(t, rpcErr, tc.method)
			list := res.(map[string]interface{})[tc.list].([]map[string]interface{})
			require.Len(t, list, 1, tc.method)
			assert.Equal(t, tc.want, list[0][tc.field], tc.method)
		}
	}
	t.Run("as indexed", check)

	// Records written by earlier versions have no time.
	store, err := sccontracts.Open(a.Storage(), zap.NewNop())
	require.NoError(t, err)
	mints, err := store.GetMintEvents(ctx, 0, sc.Chain.Head(), common.Address{}, 0, 0)
	require.NoError(t, err)
	require.Len(t, mints, 1)
	mints[0].Timestamp = 0
	require.NoError(t, store.StoreMintEvent(ctx, mints[0]))
	burns, err := store.GetBurnEvents(ctx, 0, sc.Chain.Head(), common.Address{}, 0, 0)
	require.NoError(t, err)
	require.Len(t, burns, 1)
	burns[0].Timestamp = 0
	require.NoError(t, store.StoreBurnEvent(ctx, burns[0]))
	proposals, err := store.GetProposals(ctx, sccontracts.ProposalFilter{Status: sccontracts.ProposalStatusAll}, 0, 0)
	require.NoError(t, err)
	require.Len(t, proposals, 1)
	proposals[0].CreatedAt = 0
	require.NoError(t, store.StoreProposal(ctx, proposals[0]))
	deposits, err := store.GetDepositMintProposals(ctx, 0, sc.Chain.Head(), sccontracts.ProposalStatusAll)
	require.NoError(t, err)
	require.Len(t, deposits, 1)
	deposits[0].Timestamp = 0
	require.NoError(t, store.StoreDepositMintProposal(ctx, deposits[0]))
	t.Run("stored without a time", check)
}
