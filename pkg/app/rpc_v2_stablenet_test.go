package app

import (
	"context"
	"encoding/json"
	"math/big"
	"net/http"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/internal/config"
	"github.com/0xmhha/indexer-go/pkg/api/jsonrpc"
	"github.com/0xmhha/indexer-go/pkg/api/jsonrpc/schematest"
	"github.com/0xmhha/indexer-go/pkg/testchain"
	sc "github.com/0xmhha/indexer-go/x/stablenet/systemcontracts"
)

// v2StableNetScenario adds, to the StableNet test chain, minters, blacklisted
// addresses and two governance proposals. Proposal 1 (made by the scenario)
// is executed, proposal 2 fails to execute.
type v2StableNetScenario struct {
	*testchain.StableNetScenario
	minters, removed, blacklisted []common.Address
	voters                        []common.Address
	executedAt                    uint64
}

func buildV2StableNetScenario() *v2StableNetScenario {
	s := &v2StableNetScenario{StableNetScenario: testchain.BuildStableNet()}
	sender := s.Accounts[1]
	s.voters = []common.Address{s.Accounts[0].Address, s.Accounts[1].Address}
	s.minters = []common.Address{{0x0a}, {0xb1}, {0x3c}}
	s.removed = []common.Address{{0xdd}}
	s.blacklisted = []common.Address{{0x0e}, {0xf1}, {0x72}}

	topic := func(a common.Address) common.Hash { return common.BytesToHash(a.Bytes()) }
	number := func(n int64) common.Hash { return common.BigToHash(big.NewInt(n)) }
	words := func(values ...common.Hash) []byte {
		var out []byte
		for _, v := range values {
			out = append(out, v.Bytes()...)
		}
		return out
	}
	block := func(to common.Address, logs ...*types.Log) {
		s.Chain.AddBlock(testchain.TxSpec{From: sender, Logs: logs, GasUsed: 100000,
			Tx: &types.LegacyTx{To: &to, Gas: 200000, GasPrice: big.NewInt(2_000_000_000)}})
	}
	log := func(at common.Address, data []byte, topics ...common.Hash) *types.Log {
		return &types.Log{Address: at, Topics: topics, Data: data}
	}

	var logs []*types.Log
	for i, m := range slices.Concat(s.minters, s.removed) {
		logs = append(logs, log(sc.NativeCoinAdapterAddress, words(number(int64(1000*i))), sc.EventSigMinterConfigured, topic(m)))
	}
	logs = append(logs, log(sc.NativeCoinAdapterAddress, nil, sc.EventSigMinterRemoved, topic(s.removed[0])))
	for _, a := range s.blacklisted {
		logs = append(logs, log(sc.GovCouncilAddress, nil, sc.EventSigAddressBlacklisted, topic(a), number(1)))
	}
	block(sc.NativeCoinAdapterAddress, logs...)

	voted := func(id int64, voter common.Address) *types.Log {
		return log(sc.GovMinterAddress, words(number(1), number(1), number(0)), sc.EventSigProposalVoted, number(id), topic(voter))
	}
	approved := func(id int64) *types.Log {
		return log(sc.GovMinterAddress, words(number(2), number(0)), sc.EventSigProposalApproved, number(id), topic(s.voters[1]))
	}
	executed := func(id, success int64) *types.Log {
		return log(sc.GovMinterAddress, words(number(success)), sc.EventSigProposalExecuted, number(id), topic(s.voters[1]))
	}
	created := log(sc.GovMinterAddress,
		words(crypto.Keccak256Hash([]byte("ACTION_BURN")), number(1), number(2), number(0x80), number(0)),
		sc.EventSigProposalCreated, number(2), topic(s.voters[0]))
	block(sc.GovMinterAddress, voted(1, s.voters[0]), created, voted(2, s.voters[0]))
	block(sc.GovMinterAddress, voted(1, s.voters[1]), approved(1), executed(1, 1))
	s.executedAt = s.Chain.Head()
	block(sc.GovMinterAddress, voted(2, s.voters[1]), approved(2), executed(2, 0))
	s.Chain.AddBlock()
	return s
}

// v2StableNetApp indexes chain with every feature the test chain serves.
func v2StableNetApp(t *testing.T, chain *testchain.Chain, adjust func(*config.Config)) *App {
	t.Helper()
	srv := testchain.NewServer(chain)
	t.Cleanup(srv.Close)
	cfg := versionConfig(t, srv.URL(), filepath.Join(t.TempDir(), "db"))
	cfg.API.RateLimit.Enabled = false
	if adjust != nil {
		adjust(cfg)
	}
	app, err := NewApp(cfg, zap.NewNop(), false, "")
	require.NoError(t, err)
	t.Cleanup(app.Shutdown)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	t.Cleanup(cancel)
	require.NoError(t, app.fetcher.FetchRange(ctx, 0, chain.Head()))
	return app
}

type v2Refusal struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    any    `json:"data"`
}

func v2Refused(t *testing.T, app *App, method string, params any) v2Refusal {
	t.Helper()
	body, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": params})
	require.NoError(t, err)
	var answer struct {
		Error *v2Refusal `json:"error"`
	}
	out := serve(t, app.apiServer.Router(), http.MethodPost, "/rpc/v2", string(body))
	require.NoError(t, json.Unmarshal([]byte(out), &answer))
	require.NotNil(t, answer.Error, "%s %s answered %s", method, body, out)
	return *answer.Error
}

// checkV2StableNetAnswers checks the wbft_* and stablenet_* methods against
// the served document and the chain they indexed. It marks the methods that
// answered other than null in covered.
func checkV2StableNetAnswers(t *testing.T, covered map[string]bool) {
	s := buildV2StableNetScenario()
	app := v2StableNetApp(t, s.Chain, nil)
	call := routerCaller(t, app.apiServer.Router())
	document, err := schematest.Load(call("/rpc/v2", "rpc.discover", nil))
	require.NoError(t, err)
	type object = map[string]any
	answered := func(method string, params any) json.RawMessage {
		t.Helper()
		result := call("/rpc/v2", method, params)
		assert.Empty(t, document.CheckResult(method, result), "%s %v", method, params)
		if string(result) != "null" {
			covered[method] = true
		}
		return result
	}
	read := func(out any, method string, params any) {
		t.Helper()
		require.NoError(t, json.Unmarshal(answered(method, params), out))
	}
	q := jsonrpc.Quantity
	head := s.Chain.Head()
	validators := make([]string, len(s.Validators))
	for i, v := range s.Validators {
		validators[i] = jsonrpc.LowerAddress(v.Address)
	}

	// Blocks: the extra of each, by number and by hash, and its signers.
	for n := range head + 1 {
		var extra struct {
			BlockNumber, BlockHash, Timestamp string
			PrevCommittedSeal                 *struct{ Sealers, Signature string }
			Epoch                             *struct{ BlockNumber string }
		}
		read(&extra, "wbft_getBlockExtra", object{"blockNumber": q(n)})
		assert.Equal(t, q(n), extra.BlockNumber)
		assert.Equal(t, answered("wbft_getBlockExtra", object{"blockNumber": q(n)}),
			answered("wbft_getBlockExtra", object{"blockHash": extra.BlockHash}))
		assert.Equal(t, n%4 == 0, extra.Epoch != nil, "block %d", n)
		assert.Equal(t, n >= 1, extra.PrevCommittedSeal != nil, "block %d", n)

		raw := answered("wbft_getBlockSigners", object{"blockNumber": q(n)})
		if n == 0 || n == head {
			assert.Equal(t, "null", string(raw), "block %d has no recorded signers", n)
			continue
		}
		var signers struct {
			BlockNumber, BlockHash string
			Preparers, Committers  []string
		}
		require.NoError(t, json.Unmarshal(raw, &signers))
		assert.Equal(t, extra.BlockHash, signers.BlockHash)
		assert.NotEmpty(t, signers.Preparers)
		assert.Subset(t, validators, signers.Committers)
		assert.True(t, slices.IsSorted(signers.Committers))
	}
	assert.Equal(t, "null", string(answered("wbft_getBlockExtra", object{"blockHash": common.Hash{1}.Hex()})))

	// Epochs: numbered from genesis, one every 4 blocks.
	type epoch struct {
		EpochNumber, BlockNumber string
		Validators               []struct{ Address, BLSPublicKey string }
		Candidates               []struct{ Address, Diligence string }
	}
	var latest, first epoch
	read(&latest, "wbft_getEpoch", object{})
	assert.Equal(t, q(head/4), latest.EpochNumber)
	assert.Equal(t, q(head/4*4), latest.BlockNumber)
	assert.Equal(t, latest, func() (e epoch) {
		read(&e, "wbft_getEpoch", object{"epochNumber": latest.EpochNumber})
		return
	}())
	read(&first, "wbft_getEpoch", object{"epochNumber": "0x0"})
	assert.Equal(t, "0x0", first.BlockNumber)
	require.Len(t, first.Validators, len(validators))
	require.Len(t, first.Candidates, len(validators))
	assert.Equal(t, validators[0], first.Validators[0].Address)
	assert.Equal(t, q(1_000_000), first.Candidates[0].Diligence)
	assert.Equal(t, "null", string(answered("wbft_getEpoch", object{"epochNumber": "0xffff"})))

	// Signing statistics: the latest block has no record yet.
	type stats struct {
		FromBlock, ToBlock                     string
		SigningToBlock                         *string
		PrepareSignedCount, PrepareMissedCount uint64
		CommitSignedCount, CommitMissedCount   uint64
		BlocksProposed                         uint64
		LastProposedBlock, LastCommittedBlock  *string
	}
	signing := func(address string, from, to uint64) (out stats) {
		t.Helper()
		read(&out, "wbft_getValidatorSigningStats", object{"validatorAddress": address, "fromBlock": q(from), "toBlock": q(to)})
		return out
	}
	all := signing(validators[0], 0, head)
	require.NotNil(t, all.SigningToBlock)
	assert.Equal(t, q(head-1), *all.SigningToBlock)
	assert.Equal(t, head-1, all.PrepareSignedCount+all.PrepareMissedCount)
	assert.Equal(t, head-1, all.CommitSignedCount+all.CommitMissedCount)
	assert.Positive(t, all.BlocksProposed)
	assert.NotNil(t, all.LastProposedBlock)
	assert.NotNil(t, all.LastCommittedBlock)
	newest := signing(validators[0], head, head)
	assert.Nil(t, newest.SigningToBlock)
	assert.Zero(t, newest.PrepareSignedCount+newest.PrepareMissedCount)
	nobody := signing("0x00000000000000000000000000000000000000aa", 0, head)
	assert.Zero(t, nobody.PrepareSignedCount+nobody.PrepareMissedCount+nobody.BlocksProposed)
	assert.Nil(t, nobody.LastProposedBlock)
	assert.Nil(t, nobody.LastCommittedBlock)

	// Lists: one element a page gives each element once.
	pages := func(method, member string) (out []json.RawMessage) {
		t.Helper()
		params := object{"limit": 1}
		for {
			var page map[string]json.RawMessage
			read(&page, method, params)
			var items []json.RawMessage
			require.NoError(t, json.Unmarshal(page[member], &items))
			out = append(out, items...)
			if string(page["nextCursor"]) == "null" {
				return out
			}
			require.Len(t, items, 1)
			require.Less(t, len(out), 100)
			params["after"] = json.RawMessage(page["nextCursor"])
		}
	}
	lower := func(addresses []common.Address) (out []string) {
		for _, a := range addresses {
			out = append(out, jsonrpc.LowerAddress(a))
		}
		return out
	}
	var minters []string
	for _, raw := range pages("stablenet_listActiveMinters", "minters") {
		var m struct{ Minter, ConfiguredAllowance string }
		require.NoError(t, json.Unmarshal(raw, &m))
		minters = append(minters, m.Minter)
		assert.JSONEq(t, string(raw), string(answered("stablenet_getMinterAllowance", object{"minter": m.Minter})))
	}
	assert.ElementsMatch(t, lower(s.minters), minters)
	assert.JSONEq(t, `{"minter":"`+jsonrpc.LowerAddress(s.minters[1])+`","configuredAllowance":"0x3e8"}`,
		string(answered("stablenet_getMinterAllowance", object{"minter": s.minters[1]})))
	for _, gone := range []common.Address{s.removed[0], {0x99}} {
		assert.Equal(t, "null", string(answered("stablenet_getMinterAllowance", object{"minter": gone})))
	}
	var blacklisted []string
	for _, raw := range pages("stablenet_listBlacklistedAddresses", "addresses") {
		var a string
		require.NoError(t, json.Unmarshal(raw, &a))
		blacklisted = append(blacklisted, a)
	}
	assert.ElementsMatch(t, lower(s.blacklisted), blacklisted)
	var whole struct {
		Addresses  []string
		NextCursor *string
	}
	read(&whole, "stablenet_listBlacklistedAddresses", object{"limit": len(s.blacklisted)})
	assert.Equal(t, blacklisted, whole.Addresses, "the pages keep the order of the list")
	assert.Nil(t, whole.NextCursor, "a full last page has no cursor")

	// Proposals and their votes.
	type proposal struct {
		ProposalID, Status, RequiredApprovals, Timestamp, BlockNumber, CallData string
		ExecutedBlockNumber                                                     *string
	}
	get := func(id string) (p proposal) {
		t.Helper()
		read(&p, "stablenet_getProposal", object{"contract": sc.GovMinterAddress, "proposalId": id})
		return p
	}
	one, two := get("0x1"), get("0x2")
	assert.Equal(t, "executed", one.Status)
	require.NotNil(t, one.ExecutedBlockNumber)
	assert.Equal(t, q(s.executedAt), *one.ExecutedBlockNumber)
	assert.Equal(t, "0xdeadbeef", one.CallData)
	assert.Equal(t, "0x2", one.RequiredApprovals)
	assert.NotEmpty(t, one.Timestamp)
	assert.Equal(t, "approved", two.Status)
	assert.Nil(t, two.ExecutedBlockNumber)
	assert.Equal(t, "0x", two.CallData)
	for _, params := range []object{
		{"contract": sc.GovMinterAddress, "proposalId": "0x3"},
		{"contract": common.Address{0x42}, "proposalId": "0x1"},
	} {
		assert.Equal(t, "null", string(answered("stablenet_getProposal", params)))
		assert.JSONEq(t, `{"votes":[]}`, string(answered("stablenet_listProposalVotes", params)))
	}
	var votes struct {
		Votes []struct {
			Voter, BlockNumber, TransactionHash, Timestamp string
			Approval                                       bool
		}
	}
	read(&votes, "stablenet_listProposalVotes", object{"contract": sc.GovMinterAddress, "proposalId": "0x1"})
	require.Len(t, votes.Votes, 2)
	for i, vote := range votes.Votes {
		assert.Equal(t, jsonrpc.LowerAddress(s.voters[i]), vote.Voter, "oldest first")
		assert.True(t, vote.Approval)
		assert.NotEmpty(t, vote.Timestamp)
	}

	checkV2StableNetRefusals(t, app, head, validators[0])
	checkV2StableNetOff(t, s, head)
}

func checkV2StableNetRefusals(t *testing.T, app *App, head uint64, validator string) {
	type object = map[string]any
	q := jsonrpc.Quantity
	stats := func(from, to uint64) object {
		return object{"validatorAddress": validator, "fromBlock": q(from), "toBlock": q(to)}
	}
	contract := sc.GovMinterAddress
	for _, tc := range []struct {
		method string
		params object
		code   int
	}{
		{"wbft_getBlockExtra", object{}, jsonrpc.InvalidParams},
		{"wbft_getBlockExtra", object{"blockNumber": "0x1", "blockHash": common.Hash{1}.Hex()}, jsonrpc.InvalidParams},
		{"wbft_getBlockExtra", object{"blockNumber": "1"}, jsonrpc.InvalidParams},
		{"wbft_getBlockExtra", object{"blockNumber": "latest"}, jsonrpc.InvalidParams},
		{"wbft_getBlockExtra", object{"blockHash": "0x12"}, jsonrpc.InvalidParams},
		{"wbft_getBlockExtra", object{"blockNumber": q(head + 1)}, jsonrpc.BlockNotFound},
		{"wbft_getBlockSigners", object{}, jsonrpc.InvalidParams},
		{"wbft_getBlockSigners", object{"blockNumber": q(head + 1)}, jsonrpc.BlockNotFound},
		{"wbft_getEpoch", object{"epochNumber": 1}, jsonrpc.InvalidParams},
		{"wbft_getValidatorSigningStats", object{"validatorAddress": validator, "fromBlock": "0x1"}, jsonrpc.InvalidParams},
		{"wbft_getValidatorSigningStats", stats(2, 1), jsonrpc.InvalidParams},
		{"wbft_getValidatorSigningStats", stats(0, 10_000), jsonrpc.InvalidParams},
		{"wbft_getValidatorSigningStats", stats(0, head+1), jsonrpc.BlockNotFound},
		{"stablenet_listActiveMinters", object{"limit": 0}, jsonrpc.InvalidParams},
		{"stablenet_listActiveMinters", object{"limit": 101}, jsonrpc.InvalidParams},
		{"stablenet_listActiveMinters", object{"after": "nonsense"}, jsonrpc.InvalidParams},
		{"stablenet_listBlacklistedAddresses", object{"after": ""}, jsonrpc.InvalidParams},
		{"stablenet_getMinterAllowance", object{}, jsonrpc.InvalidParams},
		{"stablenet_getProposal", object{"contract": contract}, jsonrpc.InvalidParams},
		{"stablenet_getProposal", object{"contract": contract, "proposalId": "1"}, jsonrpc.InvalidParams},
		{"stablenet_getProposal", object{"contract": contract, "proposalId": "0x01"}, jsonrpc.InvalidParams},
		{"stablenet_listProposalVotes", object{"proposalId": "0x1"}, jsonrpc.InvalidParams},
		// Held: the index does not hold what their names say.
		{"stablenet_getTotalSupply", object{}, jsonrpc.MethodNotFound},
		{"stablenet_listActiveValidators", object{}, jsonrpc.MethodNotFound},
	} {
		assert.Equal(t, tc.code, v2Refused(t, app, tc.method, tc.params).Code, "%s %v", tc.method, tc.params)
	}
}

// checkV2StableNetOff: without its feature a method says which one it lacks.
func checkV2StableNetOff(t *testing.T, s *v2StableNetScenario, head uint64) {
	off := false
	app := v2StableNetApp(t, s.Chain, func(cfg *config.Config) {
		cfg.Features["stablenet.wbft"] = config.FeatureConfig{Enabled: &off}
		cfg.Features["stablenet.system_contracts"] = config.FeatureConfig{Enabled: &off}
	})
	type object = map[string]any
	address := common.Address{1}
	proposal := object{"contract": sc.GovMinterAddress, "proposalId": "0x1"}
	for method, params := range map[string]object{
		"wbft_getBlockExtra":                 {"blockNumber": "0x1"},
		"wbft_getEpoch":                      {},
		"wbft_getBlockSigners":               {"blockNumber": "0x1"},
		"wbft_getValidatorSigningStats":      {"validatorAddress": address, "fromBlock": "0x1", "toBlock": jsonrpc.Quantity(head)},
		"stablenet_listActiveMinters":        {},
		"stablenet_getMinterAllowance":       {"minter": address},
		"stablenet_listBlacklistedAddresses": {},
		"stablenet_getProposal":              proposal,
		"stablenet_listProposalVotes":        proposal,
	} {
		refused := v2Refused(t, app, method, params)
		assert.Equal(t, jsonrpc.IndexIncomplete, refused.Code, method)
		feature := "stablenet.system_contracts"
		if method[:4] == "wbft" {
			feature = "stablenet.wbft"
		}
		assert.Equal(t, map[string]any{"feature": feature}, refused.Data, method)
	}
}
