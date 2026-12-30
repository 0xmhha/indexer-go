package app

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/ethereum/go-ethereum/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/internal/config"
	"github.com/0xmhha/indexer-go/pkg/api/jsonrpc"
	"github.com/0xmhha/indexer-go/pkg/api/jsonrpc/schematest"
	"github.com/0xmhha/indexer-go/pkg/chains"
	"github.com/0xmhha/indexer-go/pkg/core/model"
	"github.com/0xmhha/indexer-go/pkg/feature"
	"github.com/0xmhha/indexer-go/pkg/testchain"
)

// TestV2AnswersMatchTheirSchemas indexes the test chains, calls every method
// version 2 serves and checks each answer against the served document, both
// ways: it matches the schema, and holds no member the schema leaves out. A
// method without a described result, or without an answer checked here, fails.
func TestV2AnswersMatchTheirSchemas(t *testing.T) {
	covered := map[string]bool{}
	var methods []string
	for name, scenario := range map[string]*testchain.Scenario{
		"evm":       testchain.BuildDefault(),
		"stablenet": &testchain.BuildStableNet().Scenario,
	} {
		t.Run(name, func(t *testing.T) { methods = checkV2Answers(t, scenario, covered) })
		t.Run(name+" assets", func(t *testing.T) { checkV2AssetAnswers(t, scenario, covered) })
	}
	t.Run("fee delegation", checkV2FeeDelegationAnswers)
	t.Run("stablenet methods", func(t *testing.T) { checkV2StableNetAnswers(t, covered) })
	for _, method := range methods {
		// The notification methods need a key; TestV2Notify checks them.
		if executionOnly[method] || strings.HasPrefix(method, "notify_") {
			continue
		}
		assert.True(t, covered[method], "%s: no answer that is not null was checked", method)
	}
}

// executionOnly names the methods that answer other than null only on a store
// in execution mode. TestV2ExecutionMethodsPostgres of pkg/api checks their
// answers against the served document.
var executionOnly = map[string]bool{
	"idx_getExecutionAccount": true, "idx_getExecutionCode": true, "idx_getExecutionStorage": true,
	"idx_listExecutionCalls": true, "idx_listInternalTransactions": true,
}

// checkV2Answers marks the methods that answered other than null in covered
// and returns the methods of the document.
func checkV2Answers(t *testing.T, sc *testchain.Scenario, covered map[string]bool) []string {
	srv := testchain.NewServer(sc.Chain)
	t.Cleanup(srv.Close)
	cfg := versionConfig(t, srv.URL(), filepath.Join(t.TempDir(), "db"))
	cfg.API.RateLimit.Enabled = false
	app, err := NewApp(cfg, zap.NewNop(), false, "")
	require.NoError(t, err)
	t.Cleanup(app.Shutdown)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	t.Cleanup(cancel)
	head := sc.Chain.Head()
	require.Greater(t, head, uint64(1))
	require.NoError(t, app.fetcher.FetchRange(ctx, 0, 1))

	call := routerCaller(t, app.apiServer.Router())
	var document *schematest.Document
	answered := func(method string, params any) json.RawMessage {
		t.Helper()
		result := call("/rpc/v2", method, params)
		assert.Empty(t, document.CheckResult(method, result), "%s %v", method, params)
		if string(result) != "null" {
			covered[method] = true
		}
		return result
	}
	raw := call("/rpc/v2", "rpc.discover", nil)
	document, err = schematest.Load(raw)
	require.NoError(t, err)
	for _, method := range document.Methods() {
		require.True(t, document.Described(method), "%s: the result is not described", method)
	}
	answered("rpc.discover", nil)

	// The filters are made before the later blocks, so that their polls find
	// something.
	var blockFilter, logFilter, pendingFilter string
	require.NoError(t, json.Unmarshal(answered("eth_newBlockFilter", nil), &blockFilter))
	require.NoError(t, json.Unmarshal(answered("eth_newFilter", []any{map[string]any{"fromBlock": "earliest"}}), &logFilter))
	require.NoError(t, json.Unmarshal(answered("eth_newPendingTransactionFilter", nil), &pendingFilter))
	require.NoError(t, app.fetcher.FetchRange(ctx, 2, head))

	var blocks, logs []json.RawMessage
	require.NoError(t, json.Unmarshal(answered("eth_getFilterChanges", []any{blockFilter}), &blocks))
	require.NotEmpty(t, blocks)
	require.NoError(t, json.Unmarshal(answered("eth_getFilterChanges", []any{logFilter}), &logs))
	require.NotEmpty(t, logs)
	answered("eth_getFilterChanges", []any{pendingFilter})
	answered("eth_getFilterLogs", []any{logFilter})
	answered("eth_uninstallFilter", []any{logFilter})
	answered("eth_getLogs", []any{map[string]any{"fromBlock": "earliest"}})
	answered("eth_getLogs", []any{map[string]any{"blockHash": common.Hash{}.Hex()}})

	for _, method := range []string{"eth_chainId", "eth_blockNumber", "net_version", "web3_clientVersion",
		"rpc_modules", "idx_getLatestHeight", "idx_countTransactions"} {
		answered(method, nil)
	}
	transactions := 0
	addresses := map[string]bool{}
	for n := range head + 1 {
		number := jsonrpc.Quantity(n)
		answered("eth_getBlockByNumber", []any{number, true})
		var block struct {
			Hash         string   `json:"hash"`
			Timestamp    string   `json:"timestamp"`
			Transactions []string `json:"transactions"`
		}
		require.NoError(t, json.Unmarshal(answered("idx_getBlock", map[string]any{"number": number}), &block))
		answered("eth_getBlockByHash", []any{block.Hash})
		answered("idx_getBlock", map[string]any{"hash": block.Hash, "fullTransactions": true})
		answered("idx_getBlock", map[string]any{"timestamp": block.Timestamp})
		for _, hash := range block.Transactions {
			transactions++
			answered("eth_getTransactionByHash", []any{hash})
			answered("eth_getTransactionReceipt", []any{hash})
			answered("idx_getReceipt", map[string]any{"hash": hash})
			var tx struct {
				From string `json:"from"`
			}
			require.NoError(t, json.Unmarshal(answered("idx_getTransaction", map[string]any{"hash": hash}), &tx))
			addresses[tx.From] = true
		}
	}
	require.Positive(t, transactions)
	answered("idx_listBlocks", map[string]any{"fromTimestamp": "0x0", "toTimestamp": "0xffffffffff", "limit": 100})
	contracts := 0
	for address := range addresses {
		answered("idx_listTransactions", map[string]any{"address": address, "limit": 1})
		answered("idx_listTransactions", map[string]any{"address": address, "limit": 100})
		answered("idx_listBalanceHistory", map[string]any{"address": address})
		answered("eth_getBalance", []any{address, "earliest"})
		answered("idx_getBalance", map[string]any{"address": address})
		var page struct {
			Contracts []struct {
				ContractAddress string `json:"contractAddress"`
			} `json:"contracts"`
		}
		require.NoError(t, json.Unmarshal(answered("idx_listContracts", map[string]any{"creator": address}), &page))
		for _, contract := range page.Contracts {
			contracts++
			require.NotEqual(t, "null", string(answered("idx_getContractCreation",
				map[string]any{"address": contract.ContractAddress})))
		}
	}
	t.Logf("%d contract creations checked", contracts)
	return document.Methods()
}

// checkV2FeeDelegationAnswers checks the answers about a fee delegation
// transaction (0x16), whose members a chain adds. go-ethereum cannot build
// one, so the test chain answers a recorded block, indexed on its own.
func checkV2FeeDelegationAnswers(t *testing.T) {
	blocks, receipts := stableNetLiveVectors(t)
	sc := testchain.BuildStableNet()
	for sc.Chain.Head() < feeDelegationBlock {
		sc.Chain.AddBlock()
	}
	number := strconv.Itoa(feeDelegationBlock)
	sc.Chain.SetRawBlock(feeDelegationBlock, testchain.RawBlock{Block: blocks[number], Receipts: receipts[number]})
	srv := testchain.NewServer(sc.Chain)
	t.Cleanup(srv.Close)
	cfg := versionConfig(t, srv.URL(), filepath.Join(t.TempDir(), "db"))
	// Other features would ask the test chain about the recorded accounts.
	off := false
	profile, ok := chains.Lookup("stablenet")
	require.True(t, ok)
	for _, name := range append(feature.Defaults(), profile.Features()...) {
		cfg.Features[name] = config.FeatureConfig{Enabled: &off}
	}
	app, err := NewApp(cfg, zap.NewNop(), false, "")
	require.NoError(t, err)
	t.Cleanup(app.Shutdown)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	t.Cleanup(cancel)
	require.NoError(t, app.fetcher.FetchRange(ctx, feeDelegationBlock, feeDelegationBlock))

	call := routerCaller(t, app.apiServer.Router())
	document, err := schematest.Load(call("/rpc/v2", "rpc.discover", nil))
	require.NoError(t, err)
	answered := func(method string, params any) json.RawMessage {
		t.Helper()
		result := call("/rpc/v2", method, params)
		assert.Empty(t, document.CheckResult(method, result), "%s %v", method, params)
		return result
	}
	var block struct {
		Transactions []struct {
			Hash     string `json:"hash"`
			FeePayer string `json:"feePayer"`
		} `json:"transactions"`
	}
	require.NoError(t, json.Unmarshal(answered("idx_getBlock",
		map[string]any{"number": jsonrpc.Quantity(feeDelegationBlock), "fullTransactions": true}), &block))
	delegated := 0
	for _, tx := range block.Transactions {
		if tx.FeePayer == "" {
			continue
		}
		delegated++
		answered("eth_getTransactionByHash", []any{tx.Hash})
		answered("eth_getTransactionReceipt", []any{tx.Hash})
	}
	require.Positive(t, delegated)
}

// TestExtensionMembersAreDescribed: every member an extension of a linked
// chain may write is in the published schemas.
func TestExtensionMembersAreDescribed(t *testing.T) {
	keys := model.RegisteredExtKeys()
	require.NotEmpty(t, keys)
	for _, key := range keys {
		for _, name := range key.JSON().Names {
			described := false
			for _, m := range key.JSON().Members {
				described = described || m.Name == name
			}
			assert.True(t, described, "extension %s writes %s without a description", key, name)
		}
	}
}
