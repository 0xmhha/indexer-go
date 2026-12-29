package api

import (
	"context"
	"encoding/json"
	"errors"
	"math/big"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/pkg/api/graphql"
	"github.com/0xmhha/indexer-go/pkg/api/jsonrpc"
	"github.com/0xmhha/indexer-go/pkg/core/model"
	"github.com/0xmhha/indexer-go/pkg/core/port"
	"github.com/0xmhha/indexer-go/pkg/storage"
	sc "github.com/0xmhha/indexer-go/x/stablenet/systemcontracts"
)

// countingBlocks is a Pebble store that records its block reads and can fail
// them.
type countingBlocks struct {
	*storage.PebbleStorage
	reads []uint64
	fail  error
}

func (s *countingBlocks) GetBlock(ctx context.Context, height uint64) (*model.Block, error) {
	s.reads = append(s.reads, height)
	if s.fail != nil {
		return nil, s.fail
	}
	return s.PebbleStorage.GetBlock(ctx, height)
}

// timedBlocks also reads block times in one call.
type timedBlocks struct {
	*countingBlocks
	batches [][]uint64
	err     error
}

func (s *timedBlocks) GetBlockTimes(ctx context.Context, heights []uint64) (map[uint64]uint64, error) {
	s.batches = append(s.batches, heights)
	if s.err != nil {
		return nil, s.err
	}
	out := map[uint64]uint64{}
	for _, h := range heights {
		if b, err := s.PebbleStorage.GetBlock(ctx, h); err == nil {
			out[h] = b.Time
		}
	}
	return out, nil
}

var (
	recordAccount = common.HexToAddress("0xaaaa000000000000000000000000000000000001")
	recordOther   = common.HexToAddress("0xbbbb000000000000000000000000000000000002")
)

// untimedStore stores blocks 5 and 6 and one record of each kind at block 5
// without a time, as earlier versions wrote them. Mints are at blocks 5 (two),
// 6 and 9; there is no block 9.
func untimedStore(t *testing.T) *countingBlocks {
	t.Helper()
	ctx := context.Background()
	db, err := storage.NewPebbleStorage(storage.DefaultConfig(t.TempDir()))
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	for _, n := range []uint64{5, 6} {
		require.NoError(t, db.SetBlock(ctx, &model.Block{Number: n, Hash: common.BigToHash(new(big.Int).SetUint64(n)), Time: 100 * n}))
	}
	store, err := sc.Open(db, zap.NewNop())
	require.NoError(t, err)
	one := big.NewInt(1)
	for i, n := range []uint64{5, 5, 6, 9} {
		require.NoError(t, store.StoreMintEvent(ctx, &sc.MintEvent{BlockNumber: n, LogIndex: uint(i), Minter: recordAccount, Amount: one}))
	}
	require.NoError(t, store.StoreBurnEvent(ctx, &sc.BurnEvent{BlockNumber: 5, Burner: recordAccount, Amount: one}))
	require.NoError(t, store.StoreMinterConfigEvent(ctx, &sc.MinterConfigEvent{BlockNumber: 5, Minter: recordAccount, Allowance: one, Action: "configured"}))
	require.NoError(t, store.StoreProposal(ctx, &sc.Proposal{Contract: sc.GovMinterAddress, ProposalID: one, MemberVersion: one, Status: sc.ProposalStatusVoting, BlockNumber: 5}))
	require.NoError(t, store.StoreProposalVote(ctx, &sc.ProposalVote{Contract: sc.GovMinterAddress, ProposalID: one, Voter: recordAccount, BlockNumber: 5}))
	require.NoError(t, store.StoreGasTipUpdateEvent(ctx, &sc.GasTipUpdateEvent{BlockNumber: 5, OldTip: one, NewTip: one}))
	require.NoError(t, store.StoreBlacklistEvent(ctx, &sc.BlacklistEvent{BlockNumber: 5, Account: recordAccount, ProposalID: one}))
	require.NoError(t, store.StoreValidatorChangeEvent(ctx, &sc.ValidatorChangeEvent{BlockNumber: 5, Validator: recordAccount, Action: "changed", OldValidator: &recordOther}))
	require.NoError(t, store.StoreMemberChangeEvent(ctx, &sc.MemberChangeEvent{Contract: sc.GovValidatorAddress, BlockNumber: 5, Member: recordAccount, Action: "added", OldMember: &recordOther}))
	require.NoError(t, store.StoreEmergencyPauseEvent(ctx, &sc.EmergencyPauseEvent{Contract: sc.GovMasterMinterAddress, BlockNumber: 5, ProposalID: one}))
	require.NoError(t, store.StoreDepositMintProposal(ctx, &sc.DepositMintProposal{ProposalID: one, Requester: recordAccount, Beneficiary: recordOther, Amount: one, BankReference: "ref", Status: sc.ProposalStatusVoting, BlockNumber: 5}))
	require.NoError(t, store.StoreMaxProposalsUpdateEvent(ctx, &sc.MaxProposalsUpdateEvent{Contract: sc.GovCouncilAddress, BlockNumber: 5}))
	require.NoError(t, store.StoreProposalExecutionSkippedEvent(ctx, &sc.ProposalExecutionSkippedEvent{Contract: sc.GovCouncilAddress, BlockNumber: 5, Account: recordAccount, ProposalID: one}))
	return &countingBlocks{PebbleStorage: db}
}

// timeQueries selects the time of every record query. path leads from the
// data to the record or list of records.
func timeQueries() map[string]struct {
	query string
	field string
} {
	account := recordAccount.Hex()
	minter := sc.GovMinterAddress.Hex()
	all := `(filter: {})`
	q := func(query, field string) struct{ query, field string } {
		return struct{ query, field string }{query, field}
	}
	return map[string]struct{ query, field string }{
		"mintEvents":                     q(`mintEvents`+all+` { nodes { timestamp } }`, "timestamp"),
		"burnEvents":                     q(`burnEvents`+all+` { nodes { timestamp } }`, "timestamp"),
		"burnHistory":                    q(`burnHistory`+all+` { nodes { timestamp } }`, "timestamp"),
		"minterHistory":                  q(`minterHistory(minter: "`+account+`") { timestamp }`, "timestamp"),
		"minterConfigHistory":            q(`minterConfigHistory`+all+` { timestamp }`, "timestamp"),
		"proposals":                      q(`proposals { nodes { createdAt } }`, "createdAt"),
		"proposal":                       q(`proposal(contract: "`+minter+`", proposalId: "1") { createdAt }`, "createdAt"),
		"proposalVotes":                  q(`proposalVotes(contract: "`+minter+`", proposalId: "1") { timestamp }`, "timestamp"),
		"gasTipHistory":                  q(`gasTipHistory`+all+` { timestamp }`, "timestamp"),
		"blacklistHistory":               q(`blacklistHistory(address: "`+account+`") { timestamp }`, "timestamp"),
		"validatorHistory":               q(`validatorHistory(validator: "`+account+`") { timestamp }`, "timestamp"),
		"memberHistory":                  q(`memberHistory(contract: "`+sc.GovValidatorAddress.Hex()+`") { timestamp }`, "timestamp"),
		"emergencyPauseHistory":          q(`emergencyPauseHistory(contract: "`+sc.GovMasterMinterAddress.Hex()+`") { timestamp }`, "timestamp"),
		"depositMintProposals":           q(`depositMintProposals`+all+` { timestamp }`, "timestamp"),
		"maxProposalsUpdateHistory":      q(`maxProposalsUpdateHistory(contract: "`+sc.GovCouncilAddress.Hex()+`") { timestamp }`, "timestamp"),
		"proposalExecutionSkippedEvents": q(`proposalExecutionSkippedEvents(contract: "`+sc.GovCouncilAddress.Hex()+`") { timestamp }`, "timestamp"),
	}
}

// valuesOf collects every value of field in data.
func valuesOf(data interface{}, field string) []interface{} {
	var out []interface{}
	switch v := data.(type) {
	case map[string]interface{}:
		for k, child := range v {
			if k == field {
				out = append(out, child)
			} else {
				out = append(out, valuesOf(child, field)...)
			}
		}
	case []interface{}:
		for _, child := range v {
			out = append(out, valuesOf(child, field)...)
		}
	}
	return out
}

func queryData(t *testing.T, s port.QueryStore, query string) (interface{}, []string) {
	t.Helper()
	h, err := graphql.NewHandler(s, zap.NewNop())
	require.NoError(t, err)
	res := h.ExecuteQuery("{ "+query+" }", nil)
	var msgs []string
	for _, e := range res.Errors {
		msgs = append(msgs, e.Message)
	}
	// Through JSON, so lists and maps have one type each.
	raw, err := json.Marshal(res.Data)
	require.NoError(t, err)
	var data interface{}
	require.NoError(t, json.Unmarshal(raw, &data))
	return data, msgs
}

// TestUntimedRecordsAreAnsweredWithTheirBlockTime reads records stored
// without a time through every GraphQL query that returns one.
func TestUntimedRecordsAreAnsweredWithTheirBlockTime(t *testing.T) {
	s := untimedStore(t)
	for name, q := range timeQueries() {
		t.Run(name, func(t *testing.T) {
			data, errs := queryData(t, s, q.query)
			require.Empty(t, errs)
			got := valuesOf(data, q.field)
			require.NotEmpty(t, got)
			if name == "mintEvents" {
				assert.ElementsMatch(t, []interface{}{"500", "500", "600", "0"}, got, "a block that is not stored keeps 0")
				return
			}
			for _, v := range got {
				assert.Equal(t, "500", v)
			}
		})
	}
}

// TestUntimedRecordsOverJSONRPC is the same for the JSON-RPC methods.
func TestUntimedRecordsOverJSONRPC(t *testing.T) {
	s := untimedStore(t)
	h := jsonrpc.NewHandler(s, zap.NewNop())
	minter := sc.GovMinterAddress.Hex()
	for method, tc := range map[string]struct{ params, field string }{
		"getMintEvents":    {`{}`, "timestamp"},
		"getBurnEvents":    {`{}`, "timestamp"},
		"getProposal":      {`{"contract":"` + minter + `","proposalId":"1"}`, "createdAt"},
		"getProposals":     {`{"contract":"` + minter + `"}`, "createdAt"},
		"getProposalVotes": {`{"contract":"` + minter + `","proposalId":"1"}`, "timestamp"},
	} {
		t.Run(method, func(t *testing.T) {
			res, rpcErr := h.HandleMethod(context.Background(), method, json.RawMessage(tc.params))
			require.Nil(t, rpcErr)
			raw, err := json.Marshal(res)
			require.NoError(t, err)
			var data interface{}
			require.NoError(t, json.Unmarshal(raw, &data))
			got := valuesOf(data, tc.field)
			require.NotEmpty(t, got)
			if method == "getMintEvents" {
				assert.ElementsMatch(t, []interface{}{"500", "500", "600", "0"}, got)
				return
			}
			for _, v := range got {
				assert.Equal(t, "500", v)
			}
		})
	}
}

// TestBlockTimeReads pins how the blocks of a page are read.
func TestBlockTimeReads(t *testing.T) {
	query := `mintEvents(filter: {}) { nodes { timestamp } }`
	want := []interface{}{"500", "500", "600", "0"}

	t.Run("each height once", func(t *testing.T) {
		s := untimedStore(t)
		data, errs := queryData(t, s, query)
		require.Empty(t, errs)
		assert.ElementsMatch(t, want, valuesOf(data, "timestamp"))
		assert.Equal(t, []uint64{5, 6, 9}, s.reads)
	})

	t.Run("one batch", func(t *testing.T) {
		s := &timedBlocks{countingBlocks: untimedStore(t)}
		data, errs := queryData(t, s, query)
		require.Empty(t, errs)
		assert.ElementsMatch(t, want, valuesOf(data, "timestamp"))
		assert.Equal(t, [][]uint64{{5, 6, 9}}, s.batches)
		assert.Empty(t, s.reads)
	})

	t.Run("nothing to fill", func(t *testing.T) {
		s := untimedStore(t)
		store, err := sc.Open(s.PebbleStorage, zap.NewNop())
		require.NoError(t, err)
		require.NoError(t, store.StoreGasTipUpdateEvent(context.Background(),
			&sc.GasTipUpdateEvent{BlockNumber: 5, OldTip: big.NewInt(1), NewTip: big.NewInt(1), Timestamp: 7}))
		data, errs := queryData(t, s, `gasTipHistory(filter: {}) { timestamp }`)
		require.Empty(t, errs)
		assert.Equal(t, []interface{}{"7"}, valuesOf(data, "timestamp"))
		assert.Empty(t, s.reads)
	})

	t.Run("block read failure", func(t *testing.T) {
		s := untimedStore(t)
		s.fail = errors.New("disk")
		for name, q := range timeQueries() {
			_, errs := queryData(t, s, q.query)
			assert.NotEmpty(t, errs, name)
		}
		_, rpcErr := jsonrpc.NewHandler(s, zap.NewNop()).HandleMethod(context.Background(), "getMintEvents", json.RawMessage(`{}`))
		require.NotNil(t, rpcErr)
		assert.Equal(t, jsonrpc.InternalError, rpcErr.Code)
	})

	t.Run("batch read failure", func(t *testing.T) {
		s := &timedBlocks{countingBlocks: untimedStore(t), err: errors.New("disk")}
		_, errs := queryData(t, s, query)
		assert.NotEmpty(t, errs)
	})
}

// TestStoredTimeIsKept reads one result that holds records with and without a
// stored time.
func TestStoredTimeIsKept(t *testing.T) {
	s := untimedStore(t)
	store, err := sc.Open(s.PebbleStorage, zap.NewNop())
	require.NoError(t, err)
	require.NoError(t, store.StoreMintEvent(context.Background(),
		&sc.MintEvent{BlockNumber: 6, LogIndex: 9, Minter: recordAccount, Amount: big.NewInt(1), Timestamp: 7}))
	data, errs := queryData(t, s, `mintEvents(filter: {}) { nodes { timestamp } }`)
	require.Empty(t, errs)
	assert.ElementsMatch(t, []interface{}{"500", "500", "600", "7", "0"}, valuesOf(data, "timestamp"))
}

// TestUnreadableBlockFailsTheList damages one of the blocks of a list: the
// list answers an error, not a time of 0.
func TestUnreadableBlockFailsTheList(t *testing.T) {
	s := untimedStore(t)
	require.NoError(t, s.Put(context.Background(), storage.BlockKey(6), []byte{0xff}))
	data, errs := queryData(t, s, `mintEvents(filter: {}) { nodes { timestamp } }`)
	assert.NotEmpty(t, errs)
	assert.Empty(t, valuesOf(data, "timestamp"))
}

// chunkRecorder answers every height with itself as its time.
type chunkRecorder struct {
	blockSource
	sizes []int
}

func (r *chunkRecorder) GetBlockTimes(_ context.Context, heights []uint64) (map[uint64]uint64, error) {
	r.sizes = append(r.sizes, len(heights))
	out := make(map[uint64]uint64, len(heights))
	for _, h := range heights {
		out[h] = h
	}
	return out, nil
}

func TestBlockTimeReadsAreChunked(t *testing.T) {
	records := make([]*sc.MintEvent, port.MaxBlockTimeHeights+2)
	for i := range records {
		records[i] = &sc.MintEvent{BlockNumber: uint64(i + 1)}
	}
	reader := &chunkRecorder{}
	got, err := withTimes(context.Background(), reader, records, nil, mintTime)
	require.NoError(t, err)
	assert.Equal(t, []int{port.MaxBlockTimeHeights, 2}, reader.sizes)
	for _, r := range got {
		require.Equal(t, r.BlockNumber, r.Timestamp)
	}
}

// cancelingBlocks cancels the request while its first block is read.
type cancelingBlocks struct {
	cancel context.CancelFunc
	reads  int
}

func (b *cancelingBlocks) GetBlock(context.Context, uint64) (*model.Block, error) {
	b.reads++
	b.cancel()
	return &model.Block{Time: 1}, nil
}

func TestBlockTimeReadsEndWithTheContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	blocks := &cancelingBlocks{cancel: cancel}
	records := []*sc.MintEvent{{BlockNumber: 1}, {BlockNumber: 2}, {BlockNumber: 3}}
	got, err := withTimes(ctx, blocks, records, nil, mintTime)
	require.ErrorIs(t, err, context.Canceled)
	assert.Nil(t, got)
	assert.Equal(t, 1, blocks.reads)
}

// TestDepositMintProposalParties reads the parties and the bank reference of a
// deposit mint proposal.
func TestDepositMintProposalParties(t *testing.T) {
	data, errs := queryData(t, untimedStore(t), `depositMintProposals(filter: {}) { requester beneficiary bankReference to }`)
	require.Empty(t, errs)
	assert.Equal(t, []interface{}{map[string]interface{}{
		"requester": recordAccount.Hex(), "beneficiary": recordOther.Hex(), "bankReference": "ref", "to": recordOther.Hex(),
	}}, data.(map[string]interface{})["depositMintProposals"])
}
