package api

import (
	"context"
	"encoding/json"
	"errors"
	"math/big"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/pkg/api/jsonrpc"
	"github.com/0xmhha/indexer-go/pkg/core/model"
	"github.com/0xmhha/indexer-go/pkg/core/port"
	"github.com/0xmhha/indexer-go/pkg/storage"
	sc "github.com/0xmhha/indexer-go/x/stablenet/systemcontracts"
)

const diskBroke = "disk broke"

// brokenStore fails the reads fail names.
type brokenStore struct {
	*storage.PebbleStorage
	fail *string
}

func (s brokenStore) err(read string) error {
	if *s.fail == read {
		return &port.StoreError{Cause: errors.New(diskBroke)}
	}
	return nil
}

func (s brokenStore) Get(ctx context.Context, key []byte) ([]byte, error) {
	if err := s.err("get"); err != nil {
		return nil, err
	}
	return s.PebbleStorage.Get(ctx, key)
}

func (s brokenStore) Scan(ctx context.Context, lower, upper []byte, reverse bool, fn func(key, value []byte) bool) error {
	if err := s.err("scan"); err != nil {
		return err
	}
	return s.PebbleStorage.Scan(ctx, lower, upper, reverse, fn)
}

func (s brokenStore) GetBlock(ctx context.Context, height uint64) (*model.Block, error) {
	if err := s.err("block"); err != nil {
		return nil, err
	}
	return s.PebbleStorage.GetBlock(ctx, height)
}

func newV2Store(t *testing.T) (brokenStore, *sc.Store) {
	t.Helper()
	db, err := storage.NewPebbleStorage(storage.DefaultConfig(t.TempDir()))
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	require.NoError(t, db.SetFeatureState(t.Context(), "stablenet.system_contracts", port.FeatureState{Active: true}))
	return brokenStore{PebbleStorage: db, fail: new(string)}, sc.NewStore(db, zap.NewNop())
}

func v2Call(t *testing.T, s brokenStore, method, params string) (result, code, body string) {
	t.Helper()
	server := jsonrpc.NewServer(s, zap.NewNop())
	defer server.Close()
	w := httptest.NewRecorder()
	server.V2().ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/rpc/v2",
		strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"`+method+`","params":`+params+`}`)))
	var answer struct {
		Result json.RawMessage
		Error  *struct{ Code json.Number }
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &answer), w.Body.String())
	if answer.Error != nil {
		code = answer.Error.Code.String()
	}
	return string(answer.Result), code, w.Body.String()
}

const (
	v2Contract = "0x0000000000000000000000000000000000001003"
	proposalOf = `{"contract":"` + v2Contract + `","proposalId":"0x1"}`
)

// saveProposal stores a proposal and a vote without times, as earlier
// versions wrote them, of a block that may be read for its time.
func saveProposal(t *testing.T, store *sc.Store) {
	t.Helper()
	contract := common.HexToAddress(v2Contract)
	require.NoError(t, store.StoreProposal(t.Context(), &sc.Proposal{Contract: contract, ProposalID: big.NewInt(1),
		MemberVersion: big.NewInt(1), Status: sc.ProposalStatusVoting, BlockNumber: 7}))
	require.NoError(t, store.StoreProposalVote(t.Context(), &sc.ProposalVote{Contract: contract, ProposalID: big.NewInt(1),
		Voter: common.Address{1}, BlockNumber: 7}))
}

func TestV2ReadFailureIsAnError(t *testing.T) {
	s, store := newV2Store(t)
	saveProposal(t, store)
	for _, tc := range []struct{ fail, method, params string }{
		{"scan", "stablenet_listActiveMinters", `{}`},
		{"get", "stablenet_getMinterAllowance", `{"minter":"` + v2Contract + `"}`},
		{"scan", "stablenet_listBlacklistedAddresses", `{}`},
		{"get", "stablenet_getProposal", proposalOf},
		{"block", "stablenet_getProposal", proposalOf},
		{"scan", "stablenet_listProposalVotes", proposalOf},
		{"block", "stablenet_listProposalVotes", proposalOf},
		{"get", "stablenet_listProposalVotes", proposalOf},
	} {
		*s.fail = tc.fail
		_, code, body := v2Call(t, s, tc.method, tc.params)
		assert.Equal(t, "-32603", code, "%s %s: %s", tc.fail, tc.method, body)
		assert.NotContains(t, body, diskBroke, tc.method)
	}
}

// TestV2UnreadableRecordIsNotLeftOut: version 1 drops a vote it cannot
// decode; version 2 does not answer without it.
func TestV2UnreadableRecordIsNotLeftOut(t *testing.T) {
	s, store := newV2Store(t)
	saveProposal(t, store)
	contract := common.HexToAddress(v2Contract)
	require.NoError(t, s.Put(t.Context(), sc.ProposalVoteKey(contract, "1", common.Address{2}), []byte{0xff}))
	require.NoError(t, s.Put(t.Context(), append(sc.BlacklistActiveIndexKeyPrefix(), "zz"...), []byte{1}))
	require.NoError(t, s.Put(t.Context(), append(sc.MinterActiveIndexKeyPrefix(), "zz"...), []byte{1}))
	for method, params := range map[string]string{
		"stablenet_listProposalVotes":        proposalOf,
		"stablenet_listBlacklistedAddresses": `{}`,
		"stablenet_listActiveMinters":        `{}`,
	} {
		_, code, body := v2Call(t, s, method, params)
		assert.Equal(t, "-32603", code, "%s: %s", method, body)
	}
}

// TestV2RecordsOfABlockThatIsNotStored leave their time out.
func TestV2RecordsOfABlockThatIsNotStored(t *testing.T) {
	s, store := newV2Store(t)
	saveProposal(t, store)
	for _, method := range []string{"stablenet_getProposal", "stablenet_listProposalVotes"} {
		result, code, body := v2Call(t, s, method, proposalOf)
		require.Empty(t, code, body)
		assert.NotContains(t, result, "timestamp", method)
	}
}

func (s brokenStore) answer(t *testing.T, method, params string) string {
	t.Helper()
	result, code, body := v2Call(t, s, method, params)
	require.Empty(t, code, body)
	return result
}

// TestV2StoredProposalIsAnsweredAsItIs compares whole answers over records
// whose members all differ.
func TestV2StoredProposalIsAnsweredAsItIs(t *testing.T) {
	s, store := newV2Store(t)
	contract := common.HexToAddress(v2Contract)
	executed := uint64(13)
	require.NoError(t, store.StoreProposal(t.Context(), &sc.Proposal{Contract: contract, ProposalID: big.NewInt(1),
		Proposer: common.Address{0xaa}, ActionType: [32]byte{0xac}, CallData: []byte{0xcd},
		MemberVersion: big.NewInt(3), RequiredApprovals: 2, Status: sc.ProposalStatusExecuted,
		CreatedAt: 1000, ExecutedAt: &executed, BlockNumber: 7, TxHash: common.Hash{0x71}}))
	require.NoError(t, store.StoreProposalVote(t.Context(), &sc.ProposalVote{Contract: contract, ProposalID: big.NewInt(1),
		Voter: common.Address{0x01}, Approval: true, BlockNumber: 8, TxHash: common.Hash{0x81}, Timestamp: 1001}))
	require.NoError(t, store.StoreProposalVote(t.Context(), &sc.ProposalVote{Contract: contract, ProposalID: big.NewInt(1),
		Voter: common.Address{0x02}, Approval: false, BlockNumber: 9, TxHash: common.Hash{0x91}, Timestamp: 1002}))

	assert.JSONEq(t, `{"contract":"`+v2Contract+`","proposalId":"0x1",
		"proposer":"0xaa00000000000000000000000000000000000000","actionType":"`+common.Hash{0xac}.Hex()+`",
		"callData":"0xcd","memberVersion":"0x3","requiredApprovals":"0x2","status":"executed",
		"blockNumber":"0x7","transactionHash":"`+common.Hash{0x71}.Hex()+`","timestamp":"0x3e8",
		"executedBlockNumber":"0xd"}`, s.answer(t, "stablenet_getProposal", proposalOf))
	assert.JSONEq(t, `{"votes":[
		{"voter":"0x0100000000000000000000000000000000000000","approval":true,"blockNumber":"0x8",
			"transactionHash":"`+common.Hash{0x81}.Hex()+`","timestamp":"0x3e9"},
		{"voter":"0x0200000000000000000000000000000000000000","approval":false,"blockNumber":"0x9",
			"transactionHash":"`+common.Hash{0x91}.Hex()+`","timestamp":"0x3ea"}]}`,
		s.answer(t, "stablenet_listProposalVotes", proposalOf))
}

// TestV2ExecutionBlockOfAProposalThatWasNotExecuted: a block kept with
// another status is not told.
func TestV2ExecutionBlockOfAProposalThatWasNotExecuted(t *testing.T) {
	s, store := newV2Store(t)
	executed := uint64(13)
	require.NoError(t, store.StoreProposal(t.Context(), &sc.Proposal{Contract: common.HexToAddress(v2Contract),
		ProposalID: big.NewInt(1), MemberVersion: big.NewInt(1), Status: sc.ProposalStatusFailed,
		CreatedAt: 1000, ExecutedAt: &executed}))
	assert.NotContains(t, s.answer(t, "stablenet_getProposal", proposalOf), "executedBlockNumber")
}

// TestV2VotesOfAProposalMadeBeforeIndexing: the votes before it are missing,
// so the ones stored are not the votes on the proposal.
func TestV2VotesOfAProposalMadeBeforeIndexing(t *testing.T) {
	s, store := newV2Store(t)
	assert.JSONEq(t, `{"votes":[]}`, s.answer(t, "stablenet_listProposalVotes", proposalOf))
	require.NoError(t, store.StoreProposalVote(t.Context(), &sc.ProposalVote{Contract: common.HexToAddress(v2Contract),
		ProposalID: big.NewInt(1), Voter: common.Address{1}, BlockNumber: 8, Timestamp: 1}))
	_, code, body := v2Call(t, s, "stablenet_listProposalVotes", proposalOf)
	assert.Equal(t, "-32054", code, body)
	assert.Contains(t, body, `"feature":"stablenet.system_contracts"`)
}
