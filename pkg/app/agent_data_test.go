package app

import (
	"context"
	"encoding/json"
	"math/big"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/0xmhha/indexer-go/pkg/ai"
	"github.com/0xmhha/indexer-go/pkg/core/port"
	"github.com/0xmhha/indexer-go/pkg/query"
	"github.com/0xmhha/indexer-go/pkg/storage/postgres"
	"github.com/0xmhha/indexer-go/pkg/testchain"
)

// The agent data facade over the store the engine indexes into: what it
// answers about the test chain's scenario is what the chain holds.
func TestAgentDataFromAnIndexedChain(t *testing.T) {
	sc := testchain.BuildDefault()
	srv := testchain.NewServer(sc.Chain)
	t.Cleanup(srv.Close)
	a := startApp(t, srv, filepath.Join(t.TempDir(), "db"))
	t.Cleanup(a.Shutdown)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	require.NoError(t, a.FetchRange(ctx, 0, sc.Chain.Head()))

	facade, err := ai.New(a.Storage(), ai.Options{})
	require.NoError(t, err)
	alice, bob, carol := sc.Accounts[0].Address, sc.Accounts[1].Address, sc.Accounts[2].Address

	dossier, err := facade.Dossier(ctx, ai.AddressSubject(alice), ai.MaxBudget)
	require.NoError(t, err)
	assert.Equal(t, sc.Chain.Head(), dossier.Height)
	available := map[ai.SectionName]bool{}
	for _, section := range dossier.Sections {
		available[section.Name] = section.Available
	}
	assert.Equal(t, map[ai.SectionName]bool{ai.SectionBalance: true, ai.SectionActivity: true,
		ai.SectionContract: false, ai.SectionAnomalies: false, ai.SectionTokens: true}, available)
	var recent *ai.RecentTransaction
	tokens := map[common.Address]*ai.Token{}
	for _, item := range dossier.Items {
		switch item.Kind {
		case ai.ItemBalance:
			assert.Equal(t, ai.Amount(sc.Chain.BalanceAt(alice, sc.Chain.Head()).String()), item.Balance.Amount)
		case ai.ItemActivity:
			assert.False(t, item.Activity.Window.More)
			assert.Positive(t, item.Activity.Sent)
			assert.Equal(t, 1, item.Activity.Failed)
		case ai.ItemToken:
			tokens[item.Token.Address] = item.Token
		case ai.ItemRecent:
			if recent == nil {
				recent = item.Recent
			}
		}
	}
	require.NotNil(t, recent)
	require.Contains(t, tokens, sc.ERC20)
	require.NotNil(t, tokens[sc.ERC20].Symbol)
	symbol, err := json.Marshal(tokens[sc.ERC20].Symbol)
	require.NoError(t, err)
	assert.JSONEq(t, `{"untrusted_onchain_data":true,"value":"TT","truncated":false}`, string(symbol))

	of, err := facade.Dossier(ctx, ai.TransactionSubject(recent.Hash), ai.MaxBudget)
	require.NoError(t, err)
	require.NotEmpty(t, of.Items)
	require.Equal(t, ai.ItemTransaction, of.Items[0].Kind)
	assert.Equal(t, recent.Block, of.Items[0].Transaction.Block)
	assert.Equal(t, recent.Status, of.Items[0].Transaction.Status)

	flow, err := facade.FundFlow(ctx, alice, ai.FlowLimits{MaxDepth: 4})
	require.NoError(t, err)
	assert.Equal(t, ai.MaxFlowDepth, flow.MaxDepth)
	amounts := map[string]ai.Amount{}
	for _, edge := range flow.Edges {
		if edge.From == alice {
			amounts[string(edge.Asset)+" "+edge.To.Hex()] = edge.Amount
		}
	}
	ether := func(n int64) *big.Int { return new(big.Int).Mul(big.NewInt(n), big.NewInt(1e18)) }
	// Block 1 sends 5 to bob and 3 to carol; the failed 2 of block 10 is not
	// an edge. Block 3 sends bob 1000 of the token, later blocks send carol.
	assert.Equal(t, ai.Amount(ether(5).String()), amounts["native "+bob.Hex()])
	assert.Equal(t, ai.Amount(ether(3).String()), amounts["native "+carol.Hex()])
	assert.Equal(t, ai.Amount("1000"), amounts["token "+bob.Hex()])
	assert.Contains(t, amounts, "token "+carol.Hex())
}

// recordedQueries keeps the structured queries the facade sends.
type recordedQueries struct {
	*postgres.Store
	specs []query.Spec
}

func (r *recordedQueries) QueryRows(ctx context.Context, spec query.Spec) ([]port.RelationalRow, string, error) {
	r.specs = append(r.specs, spec)
	return r.Store.QueryRows(ctx, spec)
}

// An account with more transfers than a read window: a block range reaches
// the older ones where the store has structured queries, and the answer says
// how it was read where it has not.
func TestAgentDataOfALongHistory(t *testing.T) {
	const blocks = 60
	sc := testchain.BuildDefault()
	busy := sc.Accounts[5]
	token := common.HexToAddress("0x00000000000000000000000000000000000DD001")
	recipient := func(i int) common.Address { return common.BigToAddress(big.NewInt(int64(0xbeef00 + i))) }
	first := sc.Chain.Head() + 1
	for i := range blocks {
		to := recipient(i)
		sc.Chain.AddBlock(testchain.TxSpec{From: busy,
			Tx: &types.LegacyTx{To: &to, Value: big.NewInt(1), Gas: 60000, GasPrice: big.NewInt(2_000_000_000)},
			Logs: []*types.Log{{Address: token, Data: common.BigToHash(big.NewInt(7)).Bytes(), Topics: []common.Hash{
				crypto.Keccak256Hash([]byte("Transfer(address,address,uint256)")),
				common.BytesToHash(busy.Address.Bytes()), common.BytesToHash(to.Bytes())}}}})
	}
	srv := testchain.NewServer(sc.Chain)
	t.Cleanup(srv.Close)
	dir := filepath.Join(t.TempDir(), "db")
	a := startApp(t, srv, dir)
	t.Cleanup(a.Shutdown)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	require.NoError(t, a.FetchRange(ctx, 0, sc.Chain.Head()))

	var store ai.Store = a.Storage()
	var recorded *recordedQueries
	if testOnPostgres() {
		recorded = &recordedQueries{Store: a.Storage().(*postgres.Store)}
		store = recorded
	}
	facade, err := ai.New(store, ai.Options{})
	require.NoError(t, err)

	reached := func(limits ai.FlowLimits) (native, tokens []common.Address, flow *ai.Flow) {
		limits.MaxDepth = 1
		flow, err := facade.FundFlow(ctx, busy.Address, limits)
		require.NoError(t, err)
		for _, edge := range flow.Edges {
			if edge.Asset == ai.AssetNative {
				native = append(native, edge.To)
			} else {
				tokens = append(tokens, edge.To)
			}
		}
		return native, tokens, flow
	}
	recipients := func(from, to int) []common.Address {
		var out []common.Address
		for i := from; i < to; i++ {
			out = append(out, recipient(i))
		}
		return out
	}

	// The whole history: the newest 50 transactions, and the newest or the
	// oldest 50 transfers.
	native, tokens, _ := reached(ai.FlowLimits{})
	assert.ElementsMatch(t, recipients(10, 60), native)
	if testOnPostgres() {
		assert.ElementsMatch(t, recipients(10, 60), tokens)
	} else {
		assert.ElementsMatch(t, recipients(0, 50), tokens)
	}
	// A range that leaves out the newest.
	native, tokens, flow := reached(ai.FlowLimits{FromBlock: first, ToBlock: first + 4})
	assert.ElementsMatch(t, recipients(0, 5), tokens)
	for _, window := range flow.Windows {
		assert.Equal(t, testOnPostgres(), window.RangeMovesWindow, window.Edges)
	}
	if testOnPostgres() {
		assert.ElementsMatch(t, recipients(0, 5), native)
	} else {
		assert.Empty(t, native, "the range is past the newest transactions")
	}

	dossier, err := facade.Dossier(ctx, ai.AddressSubject(busy.Address), ai.MaxBudget)
	require.NoError(t, err)
	source := ai.SourceReceipts
	if testOnPostgres() {
		source = ai.SourceTransfers
	}
	for _, section := range dossier.Sections {
		if section.Name == ai.SectionTokens {
			assert.Equal(t, source, section.Source)
			assert.Empty(t, section.Reason)
		}
	}

	// The plan check fills 200,000 rows a table (long).
	if recorded != nil && !testing.Short() {
		assertIndexReads(ctx, t, testSchema(dir), busy.Address, recorded.specs)
	}
}

// assertIndexReads fills the tables with a long history of addr, so that the
// planner chooses by cost, and checks with EXPLAIN that no query reads the
// whole of it to sort it. It runs after the other checks, which it spoils.
func assertIndexReads(ctx context.Context, t *testing.T, schema string, addr common.Address, specs []query.Spec) {
	t.Helper()
	conn, err := pgx.Connect(ctx, testPostgresDSN(t))
	require.NoError(t, err)
	defer func() { _ = conn.Close(ctx) }()
	_, err = conn.Exec(ctx, "SET search_path TO "+pgx.Identifier{schema}.Sanitize())
	require.NoError(t, err)
	// 200,000 transactions over 20,000 blocks, every tenth one of addr with a
	// token transfer of each kind; the others of 1,000 other accounts.
	const hash = "sha256(int8send(n))"
	const from = "CASE WHEN n % 10 = 0 THEN $1::bytea ELSE substr(sha256(int8send(n % 1000)), 1, 20) END"
	const rows = " FROM generate_series(1, 200000) n"
	for _, statement := range []string{
		"INSERT INTO transactions (hash, block_number, tx_index, block_hash, from_addr, to_addr, data, value) SELECT " +
			hash + ", n / 10, n % 10, " + hash + ", " + from + ", " + from + ", '', 1" + rows,
		"INSERT INTO receipts (tx_hash, block_number, tx_index, block_hash, status, data) SELECT " +
			hash + ", n / 10, n % 10, " + hash + ", 1, " + from + rows,
		"INSERT INTO address_transactions (address, tx_hash) SELECT " + from + ", " + hash + rows,
		"INSERT INTO erc20_transfers (tx_hash, log_index, contract, from_addr, to_addr, value, block_number, timestamp) SELECT " +
			hash + ", 0, " + from + ", " + from + ", " + from + ", 1, n / 10, 0" + rows,
		"INSERT INTO erc721_transfers (tx_hash, log_index, contract, from_addr, to_addr, token_id, block_number, timestamp) SELECT " +
			hash + ", 0, " + from + ", " + from + ", " + from + ", 1, n / 10, 0" + rows,
	} {
		_, err := conn.Exec(ctx, statement, addr.Bytes())
		require.NoError(t, err, statement)
	}
	_, err = conn.Exec(ctx, "ANALYZE")
	require.NoError(t, err)

	catalog, err := query.CoreCatalog()
	require.NoError(t, err)
	explain := func(spec query.Spec) string {
		compiled, err := catalog.Compile(spec)
		require.NoError(t, err)
		lines, err := conn.Query(ctx, "EXPLAIN "+compiled.SQL, compiled.Args...)
		require.NoError(t, err)
		plan, err := pgx.CollectRows(lines, pgx.RowTo[string])
		require.NoError(t, err)
		return strings.Join(plan, "\n")
	}
	// bounded is spec with its block filters replaced by these.
	bounded := func(spec query.Spec, table string, from, to uint64) query.Spec {
		block := query.Ref{Table: table, Column: "block_number"}
		spec.Filters = append(slices.DeleteFunc(slices.Clone(spec.Filters), func(f query.Filter) bool { return f.Column == block }),
			query.Filter{Column: block, Op: query.OpAtLeast, Values: []query.Value{query.Uint(from)}},
			query.Filter{Column: block, Op: query.OpAtMost, Values: []query.Value{query.Uint(to)}})
		return spec
	}
	checked := map[string]bool{}
	for _, spec := range specs {
		if spec.Root == "address_transactions" {
			// Without a range the newest entries are read backwards. With
			// one the planner may read the address's whole list instead: the
			// index holds no block.
			unbounded := spec
			unbounded.Filters = slices.DeleteFunc(slices.Clone(spec.Filters),
				func(f query.Filter) bool { return f.Column.Column == "block_number" })
			plan := explain(unbounded)
			assert.NotContains(t, plan, "Sort", plan)
			assert.Contains(t, plan, "Index Scan Backward using address_transactions_", plan)
			checked[spec.Root] = true
			continue
		}
		side := "_to"
		if slices.ContainsFunc(spec.Filters, func(f query.Filter) bool { return f.Column.Column == "from_addr" }) {
			side = "_from"
		}
		index := spec.Root + side
		plan := explain(bounded(spec, spec.Root, 0, 20000))
		assert.NotContains(t, plan, "Sort", plan)
		assert.Contains(t, plan, "Index Scan Backward using "+index+" ", plan)
		// A range is a part of the same index, sorted or not.
		plan = explain(bounded(spec, spec.Root, 100, 120))
		assert.Contains(t, plan, index, plan)
		assert.Regexp(t, "Index Cond: .*_addr = .*block_number >= .*block_number <= ", plan)
		checked[index] = true
	}
	assert.Len(t, checked, 5, "every list is checked: %v", checked)
}
