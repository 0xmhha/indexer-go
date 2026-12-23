package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"os"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/ethereum/go-ethereum/common"
	gql "github.com/graphql-go/graphql"
	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/pkg/api/graphql"
	"github.com/0xmhha/indexer-go/pkg/api/jsonrpc"
	"github.com/0xmhha/indexer-go/pkg/core/port"
	"github.com/0xmhha/indexer-go/pkg/storage"
	"github.com/0xmhha/indexer-go/pkg/storage/postgres"
	sc "github.com/0xmhha/indexer-go/x/stablenet/systemcontracts"
)

// kvQueryStore is a driver as these tests need it: the API serves it and
// the system contract store writes through its key-value access.
type kvQueryStore interface {
	port.QueryStore
	port.KV
}

var (
	storedContract      = common.HexToAddress("0x0000000000000000000000000000000000000a01")
	storedOtherContract = common.HexToAddress("0x0000000000000000000000000000000000000a02")
	storedAccount       = common.HexToAddress("0x0000000000000000000000000000000000000b01")
	storedRecipient     = common.HexToAddress("0x0000000000000000000000000000000000000b02")
	storedBlocks        = []uint64{10, 20, 30}
)

// forEachDriver runs test over a Pebble store and, when
// INDEXER_TEST_POSTGRES names a database, over a PostgreSQL store.
func forEachDriver(t *testing.T, test func(t *testing.T, db kvQueryStore)) {
	t.Helper()
	t.Run("pebble", func(t *testing.T) {
		db, err := storage.NewPebbleStorage(storage.DefaultConfig(t.TempDir()))
		require.NoError(t, err)
		t.Cleanup(func() { _ = db.Close() })
		test(t, db)
	})
	t.Run("postgres", func(t *testing.T) {
		dsn := os.Getenv("INDEXER_TEST_POSTGRES")
		if dsn == "" {
			t.Skip("set INDEXER_TEST_POSTGRES")
		}
		ctx := context.Background()
		schema := fmt.Sprintf("sc_api_%d", time.Now().UnixNano())
		db, err := postgres.Open(ctx, postgres.Options{DSN: dsn, Schema: schema, MaxConns: 4})
		require.NoError(t, err)
		t.Cleanup(func() {
			_ = db.Close()
			conn, err := pgx.Connect(ctx, dsn)
			if err != nil {
				return
			}
			defer func() { _ = conn.Close(ctx) }()
			_, _ = conn.Exec(ctx, "DROP SCHEMA IF EXISTS "+pgx.Identifier{schema}.Sanitize()+" CASCADE")
		})
		test(t, db)
	})
}

// seedSystemContracts stores records of every kind the queries read, at
// the blocks of storedBlocks.
func seedSystemContracts(t *testing.T, db port.KV) {
	t.Helper()
	ctx := context.Background()
	s := sc.NewStore(db, zap.NewNop())
	statuses := []sc.ProposalStatus{sc.ProposalStatusVoting, sc.ProposalStatusApproved, sc.ProposalStatusExecuted}
	for i, block := range storedBlocks {
		hash := common.BigToHash(new(big.Int).SetUint64(block))
		id := big.NewInt(int64(i + 1))
		old := storedRecipient
		contract := storedContract
		if i == 2 {
			contract = storedOtherContract
		}
		require.NoError(t, s.StoreMintEvent(ctx, &sc.MintEvent{BlockNumber: block, TxHash: hash, Minter: storedAccount, To: storedRecipient, Amount: id, Timestamp: block}))
		require.NoError(t, s.StoreBurnEvent(ctx, &sc.BurnEvent{BlockNumber: block, TxHash: hash, Burner: storedAccount, Amount: id, Timestamp: block}))
		require.NoError(t, s.StoreMinterConfigEvent(ctx, &sc.MinterConfigEvent{BlockNumber: block, TxHash: hash, Minter: storedAccount, Allowance: id, Action: "configured", Timestamp: block}))
		require.NoError(t, s.StoreGasTipUpdateEvent(ctx, &sc.GasTipUpdateEvent{BlockNumber: block, TxHash: hash, OldTip: id, NewTip: id, Updater: storedAccount, Timestamp: block}))
		require.NoError(t, s.StoreProposal(ctx, &sc.Proposal{Contract: contract, ProposalID: id, Proposer: storedAccount, MemberVersion: big.NewInt(1), Status: statuses[i], CreatedAt: block, BlockNumber: block, TxHash: hash}))
		require.NoError(t, s.StoreDepositMintProposal(ctx, &sc.DepositMintProposal{ProposalID: id, Requester: storedAccount, Beneficiary: storedRecipient, Amount: id, DepositID: "d", Status: statuses[i], BlockNumber: block, TxHash: hash, Timestamp: block}))
		require.NoError(t, s.StoreProposalVote(ctx, &sc.ProposalVote{Contract: storedContract, ProposalID: big.NewInt(1), Voter: common.BigToAddress(id), Approval: true, BlockNumber: block, TxHash: hash, Timestamp: block}))
		require.NoError(t, s.StoreValidatorChangeEvent(ctx, &sc.ValidatorChangeEvent{BlockNumber: block, TxHash: hash, Validator: storedAccount, Action: "changed", OldValidator: &old, Timestamp: block}))
		require.NoError(t, s.StoreMemberChangeEvent(ctx, &sc.MemberChangeEvent{Contract: storedContract, BlockNumber: block, TxHash: hash, Member: storedAccount, Action: "added", TotalMembers: 3, NewQuorum: 2, Timestamp: block}))
		require.NoError(t, s.StoreBlacklistEvent(ctx, &sc.BlacklistEvent{BlockNumber: block, TxHash: hash, Account: storedAccount, Action: "blacklisted", ProposalID: id, Timestamp: block}))
		require.NoError(t, s.StoreEmergencyPauseEvent(ctx, &sc.EmergencyPauseEvent{Contract: storedContract, BlockNumber: block, TxHash: hash, ProposalID: id, Action: "paused", Timestamp: block}))
		require.NoError(t, s.StoreMaxProposalsUpdateEvent(ctx, &sc.MaxProposalsUpdateEvent{Contract: storedContract, BlockNumber: block, TxHash: hash, OldMax: 1, NewMax: 2, Timestamp: block}))
		require.NoError(t, s.StoreProposalExecutionSkippedEvent(ctx, &sc.ProposalExecutionSkippedEvent{Contract: storedContract, BlockNumber: block, TxHash: hash, Account: storedAccount, ProposalID: id, Reason: "r", Timestamp: block}))
	}
	require.NoError(t, s.StoreAuthorizedAccountEvent(ctx, &sc.AuthorizedAccountEvent{Contract: sc.GovCouncilAddress, BlockNumber: 10, Account: storedAccount, Action: "added"}))
	require.NoError(t, s.UpdateActiveMinter(ctx, storedAccount, big.NewInt(5), true))
	require.NoError(t, s.UpdateActiveValidator(ctx, storedAccount, true))
	require.NoError(t, s.UpdateBlacklistStatus(ctx, storedAccount, true))
	require.NoError(t, s.UpdateTotalSupply(ctx, big.NewInt(7)))
}

// allFields returns a selection of every field of typ, nested to the
// leaves; a leaf type has none.
func allFields(typ gql.Type) string {
	switch t := typ.(type) {
	case *gql.NonNull:
		return allFields(t.OfType)
	case *gql.List:
		return allFields(t.OfType)
	case *gql.Object:
		var fields []string
		for name, field := range t.Fields() {
			fields = append(fields, name+allFields(field.Type))
		}
		sort.Strings(fields)
		return " { " + strings.Join(fields, " ") + " }"
	default:
		return ""
	}
}

// executeData runs query and returns its data as decoded JSON.
func executeData(t *testing.T, h *graphql.Handler, query string) map[string]interface{} {
	t.Helper()
	result := h.ExecuteQuery(query, nil)
	require.Empty(t, result.Errors, "query %s", query)
	raw, err := json.Marshal(result.Data)
	require.NoError(t, err)
	var data map[string]interface{}
	require.NoError(t, json.Unmarshal(raw, &data))
	return data
}

// Every query of the package, with every field selected and the optional
// filters left out, answers with the stored records.
func TestEveryQueryReturnsStoredData(t *testing.T) {
	account, contract := storedAccount.Hex(), storedContract.Hex()
	queries := map[string]string{
		"totalSupply":                    "",
		"activeMinters":                  "",
		"activeMinterAddresses":          "",
		"minterAllowance":                fmt.Sprintf(`(minter: %q)`, account),
		"activeValidators":               "",
		"activeValidatorAddresses":       "",
		"blacklistedAddresses":           "",
		"proposals":                      "",
		"proposal":                       fmt.Sprintf(`(contract: %q, proposalId: "1")`, contract),
		"proposalVotes":                  fmt.Sprintf(`(contract: %q, proposalId: "1")`, contract),
		"mintEvents":                     `(filter: {})`,
		"burnEvents":                     `(filter: {})`,
		"minterHistory":                  fmt.Sprintf(`(minter: %q)`, account),
		"validatorHistory":               fmt.Sprintf(`(validator: %q)`, account),
		"gasTipHistory":                  `(filter: {})`,
		"blacklistHistory":               fmt.Sprintf(`(address: %q)`, account),
		"memberHistory":                  fmt.Sprintf(`(contract: %q)`, contract),
		"emergencyPauseHistory":          fmt.Sprintf(`(contract: %q)`, contract),
		"depositMintProposals":           `(filter: {})`,
		"minterConfigHistory":            `(filter: {})`,
		"burnHistory":                    `(filter: {})`,
		"authorizedAccounts":             "",
		"maxProposalsUpdateHistory":      fmt.Sprintf(`(contract: %q)`, contract),
		"proposalExecutionSkippedEvents": fmt.Sprintf(`(contract: %q)`, contract),
	}
	forEachDriver(t, func(t *testing.T, db kvQueryStore) {
		seedSystemContracts(t, db)
		h, err := graphql.NewHandler(db, zap.NewNop())
		require.NoError(t, err)
		schema, err := graphql.NewSchema(db, zap.NewNop())
		require.NoError(t, err)
		built := schema.Schema()
		for name, args := range queries {
			t.Run(name, func(t *testing.T) {
				field := built.QueryType().Fields()[name]
				require.NotNil(t, field)
				value := executeData(t, h, "{ "+name+args+allFields(field.Type)+" }")[name]
				if connection, ok := value.(map[string]interface{}); ok && connection["nodes"] != nil {
					value = connection["nodes"]
				}
				require.NotNil(t, value)
				if list, ok := value.([]interface{}); ok {
					assert.NotEmpty(t, list)
				}
				assert.NotEqual(t, "0", value)
				if connection, ok := value.(map[string]interface{}); ok {
					assert.NotContains(t, connection, "nodes", "no records")
				}
			})
		}
	})
}

// blocksOf returns the block numbers of the records a query returned.
func blocksOf(t *testing.T, value interface{}) []string {
	t.Helper()
	if connection, ok := value.(map[string]interface{}); ok {
		value = connection["nodes"]
	}
	blocks := []string{}
	if value == nil {
		return blocks
	}
	for _, record := range value.([]interface{}) {
		blocks = append(blocks, record.(map[string]interface{})["blockNumber"].(string))
	}
	sort.Strings(blocks)
	return blocks
}

// An omitted fromBlock reads from the first block and an omitted toBlock up
// to the latest one, for every query with a block range.
func TestBlockRangeBounds(t *testing.T) {
	ranges := []struct {
		name, filter string
		want         []string
	}{
		{"no bounds", ``, []string{"10", "20", "30"}},
		{"fromBlock only", `fromBlock: "20"`, []string{"20", "30"}},
		{"toBlock only", `toBlock: "20"`, []string{"10", "20"}},
		{"equal bounds", `fromBlock: "20", toBlock: "20"`, []string{"20"}},
		{"toBlock zero is block zero", `toBlock: "0"`, []string{}},
		{"empty range", `fromBlock: "30", toBlock: "10"`, []string{}},
		{"largest toBlock", `toBlock: "18446744073709551615"`, []string{"10", "20", "30"}},
		// An unparsable number keeps its former reading.
		{"unparsable fromBlock", `fromBlock: "x"`, []string{"10", "20", "30"}},
		{"unparsable toBlock", `toBlock: "x"`, []string{}},
	}
	queries := []struct{ name, query, extra string }{
		{"mintEvents", "mintEvents(filter: {%s}) { nodes { blockNumber } }", ""},
		{"mintEvents by minter", "mintEvents(filter: {%s}) { nodes { blockNumber } }", fmt.Sprintf(`minter: %q`, storedAccount.Hex())},
		{"burnEvents", "burnEvents(filter: {%s}) { nodes { blockNumber } }", ""},
		{"burnEvents by burner", "burnEvents(filter: {%s}) { nodes { blockNumber } }", fmt.Sprintf(`burner: %q`, storedAccount.Hex())},
		{"burnHistory", "burnHistory(filter: {%s}) { nodes { blockNumber } }", ""},
		{"gasTipHistory", "gasTipHistory(filter: {%s}) { blockNumber }", ""},
		{"minterConfigHistory", "minterConfigHistory(filter: {%s}) { blockNumber }", ""},
		{"depositMintProposals", "depositMintProposals(filter: {%s}) { blockNumber }", ""},
	}
	forEachDriver(t, func(t *testing.T, db kvQueryStore) {
		seedSystemContracts(t, db)
		h, err := graphql.NewHandler(db, zap.NewNop())
		require.NoError(t, err)
		for _, q := range queries {
			for _, r := range ranges {
				t.Run(q.name+"/"+r.name, func(t *testing.T) {
					query := "{ " + fmt.Sprintf(q.query, r.filter+" "+q.extra) + " }"
					field, _, _ := strings.Cut(q.name, " ")
					assert.Equal(t, r.want, blocksOf(t, executeData(t, h, query)[field]))
				})
			}
		}
	})
}

// An omitted status selects every status; a given one only its own.
func TestProposalStatusFilter(t *testing.T) {
	contract := storedContract.Hex()
	cases := []struct {
		name, query string
		want        []string
	}{
		{"deposit mint, no status", `depositMintProposals(filter: {}) { blockNumber }`, []string{"10", "20", "30"}},
		{"deposit mint, voting", `depositMintProposals(filter: {status: VOTING}) { blockNumber }`, []string{"10"}},
		{"deposit mint, none", `depositMintProposals(filter: {status: NONE}) { blockNumber }`, []string{}},
		{"deposit mint, status and range", `depositMintProposals(filter: {status: APPROVED, fromBlock: "30"}) { blockNumber }`, []string{}},
		{"proposals, no filter", `proposals { nodes { blockNumber } }`, []string{"10", "20", "30"}},
		{"proposals, contract", fmt.Sprintf(`proposals(filter: {contract: %q}) { nodes { blockNumber } }`, contract), []string{"10", "20"}},
		{"proposals, status", `proposals(filter: {status: EXECUTED}) { nodes { blockNumber } }`, []string{"30"}},
		{"proposals, contract and status", fmt.Sprintf(`proposals(filter: {contract: %q, status: APPROVED}) { nodes { blockNumber } }`, contract), []string{"20"}},
		{"proposals, none", `proposals(filter: {status: NONE}) { nodes { blockNumber } }`, []string{}},
		{"proposals, empty contract", `proposals(filter: {contract: ""}) { nodes { blockNumber } }`, []string{}},
		{"proposals, zero contract", `proposals(filter: {contract: "0x0000000000000000000000000000000000000000"}) { nodes { blockNumber } }`, []string{}},
		{"proposals, zero contract and status", `proposals(filter: {contract: "0x0000000000000000000000000000000000000000", status: VOTING}) { nodes { blockNumber } }`, []string{}},
		{"proposals, empty contract and status", `proposals(filter: {contract: "", status: VOTING}) { nodes { blockNumber } }`, []string{}},
		{"proposals, unreadable contract", `proposals(filter: {contract: "x"}) { nodes { blockNumber } }`, []string{}},
		{"proposals, first page", `proposals(pagination: {limit: 2}) { nodes { blockNumber } }`, []string{"10", "20"}},
		{"proposals, second page", `proposals(pagination: {limit: 2, offset: 2}) { nodes { blockNumber } }`, []string{"30"}},
	}
	forEachDriver(t, func(t *testing.T, db kvQueryStore) {
		seedSystemContracts(t, db)
		h, err := graphql.NewHandler(db, zap.NewNop())
		require.NoError(t, err)
		for _, c := range cases {
			t.Run(c.name, func(t *testing.T) {
				field, _, _ := strings.Cut(c.query, " ")
				field, _, _ = strings.Cut(field, "(")
				assert.Equal(t, c.want, blocksOf(t, executeData(t, h, "{ "+c.query+" }")[field]))
			})
		}
		t.Run("recipient is the beneficiary", func(t *testing.T) {
			data := executeData(t, h, `{ depositMintProposals(filter: {fromBlock: "0", toBlock: "10", status: VOTING}) { to } }`)
			list := data["depositMintProposals"].([]interface{})
			require.Len(t, list, 1)
			assert.Equal(t, storedRecipient.Hex(), list[0].(map[string]interface{})["to"])
		})
	})
}

// The JSON-RPC methods read an omitted toBlock and status the same way.
func TestJSONRPCOmittedFilters(t *testing.T) {
	forEachDriver(t, func(t *testing.T, db kvQueryStore) {
		seedSystemContracts(t, db)
		h := &rpcHandler{storage: sc.NewStore(db, zap.NewNop()), logger: zap.NewNop()}
		for name, call := range map[string]struct {
			method func(context.Context, json.RawMessage) (interface{}, *jsonrpc.Error)
			key    string
		}{
			"getMintEvents": {h.getMintEvents, "events"},
			"getBurnEvents": {h.getBurnEvents, "events"},
		} {
			for _, c := range []struct {
				params string
				want   int
			}{
				{`{}`, 3},
				{`{"fromBlock":20}`, 2},
				{`{"toBlock":20}`, 2},
				{`{"fromBlock":20,"toBlock":20}`, 1},
				{`{"toBlock":0}`, 0},
				{`{"toBlock":null}`, 3},
				{`{"toBlock":18446744073709551615}`, 3},
			} {
				result, rpcErr := call.method(context.Background(), json.RawMessage(c.params))
				require.Nil(t, rpcErr, "%s %s", name, c.params)
				assert.Len(t, result.(map[string]interface{})[call.key], c.want, "%s %s", name, c.params)
			}
		}
		for params, want := range map[string]int{
			fmt.Sprintf(`{"contract":%q}`, storedContract.Hex()):                   2,
			fmt.Sprintf(`{"contract":%q,"status":"voting"}`, storedContract.Hex()): 1,
			`{"contract":"x"}`: 0,
			`{"contract":"0x0000000000000000000000000000000000000000"}`:                   0,
			`{"contract":"0x0000000000000000000000000000000000000000","status":"voting"}`: 0,
			fmt.Sprintf(`{"contract":%q,"status":""}`, storedContract.Hex()):              0,
			fmt.Sprintf(`{"contract":%q,"status":null}`, storedContract.Hex()):            2,
		} {
			result, rpcErr := h.getProposals(context.Background(), json.RawMessage(params))
			require.Nil(t, rpcErr, params)
			assert.Len(t, result.(map[string]interface{})["proposals"], want, params)
		}
	})
}

// The proposer filter applies before the page is cut, and hasNextPage says
// whether a further match exists, on the scan and on the status index.
func TestProposalPagesWithFilters(t *testing.T) {
	proposer, other := storedAccount, storedRecipient
	contract := storedContract.Hex()
	byProposer := fmt.Sprintf(`proposer: %q`, proposer.Hex())
	indexed := fmt.Sprintf(`contract: %q, status: VOTING, proposer: %q`, contract, proposer.Hex())
	cases := []struct {
		name, filter  string
		limit, offset int
		want          []string
		next          bool
	}{
		{"proposer, first page", byProposer, 2, 0, []string{"10", "30"}, true},
		{"proposer, last page", byProposer, 2, 2, []string{"50", "70"}, false},
		{"proposer, page of exactly the matches", byProposer, 4, 0, []string{"10", "30", "50", "70"}, false},
		{"proposer, middle", byProposer, 1, 1, []string{"30"}, true},
		{"indexed, first page", indexed, 2, 0, []string{"30", "50"}, true},
		{"indexed, last page", indexed, 2, 2, []string{"70"}, false},
		{"indexed, page of exactly the matches", indexed, 3, 0, []string{"30", "50", "70"}, false},
		{"indexed, middle", indexed, 1, 1, []string{"50"}, true},
		// The offset counts matches only, not the proposals the scan passes.
		{"status of every contract, offset", `status: VOTING`, 2, 1, []string{"30", "40"}, true},
	}
	forEachDriver(t, func(t *testing.T, db kvQueryStore) {
		ctx := context.Background()
		s := sc.NewStore(db, zap.NewNop())
		for id := int64(1); id <= 7; id++ {
			p := &sc.Proposal{Contract: storedContract, ProposalID: big.NewInt(id), Proposer: proposer, MemberVersion: big.NewInt(1), Status: sc.ProposalStatusVoting, BlockNumber: uint64(id * 10)}
			if id%2 == 0 {
				p.Proposer = other
			}
			if id == 1 {
				p.Status = sc.ProposalStatusApproved
			}
			require.NoError(t, s.StoreProposal(ctx, p))
		}
		h, err := graphql.NewHandler(db, zap.NewNop())
		require.NoError(t, err)
		for _, c := range cases {
			t.Run(c.name, func(t *testing.T) {
				query := fmt.Sprintf(`{ proposals(filter: {%s}, pagination: {limit: %d, offset: %d}) { nodes { blockNumber } pageInfo { hasNextPage } } }`, c.filter, c.limit, c.offset)
				page := executeData(t, h, query)["proposals"].(map[string]interface{})
				assert.Equal(t, c.want, blocksOf(t, page))
				assert.Equal(t, c.next, page["pageInfo"].(map[string]interface{})["hasNextPage"])
			})
		}
	})
}

// failingKV fails every cursor unless pass is set.
type failingKV struct {
	port.KV
	pass bool
}

func (f failingKV) NewCursor(ctx context.Context, lower, upper []byte) (port.Cursor, error) {
	if !f.pass {
		return nil, errors.New("cursor failed")
	}
	return f.KV.NewCursor(ctx, lower, upper)
}

// A storage failure and an unreadable record fail the query for all
// statuses.
func TestProposalQueriesReportStorageErrors(t *testing.T) {
	db, err := storage.NewPebbleStorage(storage.DefaultConfig(t.TempDir()))
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	require.NoError(t, db.Put(context.Background(), sc.ProposalKey(storedContract, "1"), []byte{1}))
	for _, pass := range []bool{false, true} {
		reader := sc.NewStore(failingKV{KV: db, pass: pass}, zap.NewNop())
		_, err := reader.GetProposals(context.Background(), sc.ProposalFilter{Status: sc.ProposalStatusAll}, 10, 0)
		assert.Error(t, err, "cursor readable=%v", pass)
	}
}
