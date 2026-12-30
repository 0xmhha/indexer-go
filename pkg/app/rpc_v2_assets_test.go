package app

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/pkg/api/jsonrpc"
	"github.com/0xmhha/indexer-go/pkg/api/jsonrpc/schematest"
	"github.com/0xmhha/indexer-go/pkg/core/port"
	"github.com/0xmhha/indexer-go/pkg/testchain"
)

// The ABI the answers are checked with: the Transfer event of ERC-20 and one
// function.
const assetCheckABI = `[{"type":"event","name":"Transfer","inputs":[{"name":"from","type":"address","indexed":true},
{"name":"to","type":"address","indexed":true},{"name":"value","type":"uint256","indexed":false}]},
{"type":"function","name":"decimals","stateMutability":"view","inputs":[],"outputs":[{"name":"","type":"uint8"}]}]`

// checkV2AssetAnswers checks the answers of the transfer, set code and ABI
// methods against the served document, as TestV2AnswersMatchTheirSchemas does
// for the others, with a key that may change ABIs.
func checkV2AssetAnswers(t *testing.T, sc *testchain.Scenario, covered map[string]bool) {
	srv := testchain.NewServer(sc.Chain)
	t.Cleanup(srv.Close)
	cfg := versionConfig(t, srv.URL(), filepath.Join(t.TempDir(), "db"))
	cfg.API.RateLimit.Enabled = false
	key := strings.Repeat("k", 40)
	cfg.API.EnableKeyAuth = true
	cfg.API.Keys = map[string]string{"admin": key}
	cfg.API.KeyScopes = map[string][]string{"admin": {"admin_abi"}}
	app, err := NewApp(cfg, zap.NewNop(), false, "")
	require.NoError(t, err)
	t.Cleanup(app.Shutdown)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	t.Cleanup(cancel)
	require.NoError(t, app.fetcher.FetchRange(ctx, 0, sc.Chain.Head()))

	call := func(method string, params any) json.RawMessage {
		t.Helper()
		body, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": params})
		require.NoError(t, err)
		req := httptest.NewRequest(http.MethodPost, "/rpc/v2", strings.NewReader(string(body)))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-API-Key", key)
		rec := httptest.NewRecorder()
		app.apiServer.Router().ServeHTTP(rec, req)
		var out struct {
			Result json.RawMessage `json:"result"`
			Error  *jsonrpc.Error  `json:"error"`
		}
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &out), rec.Body.String())
		require.Nil(t, out.Error, "%s %s: %s", method, body, rec.Body.String())
		return out.Result
	}
	document, err := schematest.Load(call("rpc.discover", nil))
	require.NoError(t, err)
	answered := func(method string, params any) json.RawMessage {
		t.Helper()
		result := call(method, params)
		assert.Empty(t, document.CheckResult(method, result), "%s %v", method, params)
		if string(result) != "null" {
			covered[method] = true
		}
		return result
	}
	// pages lists method a page of limit elements at a time.
	pages := func(method, member, selector string, value any, limit int) []map[string]any {
		t.Helper()
		var all []map[string]any
		params := map[string]any{selector: value, "limit": limit}
		for {
			var page map[string]json.RawMessage
			require.NoError(t, json.Unmarshal(answered(method, params), &page))
			var items []map[string]any
			require.NoError(t, json.Unmarshal(page[member], &items))
			all = append(all, items...)
			if string(page["nextCursor"]) == "null" {
				return all
			}
			var next string
			require.NoError(t, json.Unmarshal(page["nextCursor"], &next))
			require.NotEqual(t, params["after"], next)
			params["after"] = next
		}
	}
	whole := func(method, member, selector string, value any) []map[string]any {
		t.Helper()
		all := pages(method, member, selector, value, 100)
		assert.Equal(t, all, pages(method, member, selector, value, 1), "%s %s %v", method, selector, value)
		return all
	}

	var logs []struct {
		Address string   `json:"address"`
		Topics  []string `json:"topics"`
		Data    string   `json:"data"`
	}
	require.NoError(t, json.Unmarshal(answered("eth_getLogs", []any{map[string]any{"fromBlock": "earliest"}}), &logs))
	for _, log := range logs {
		if len(log.Topics) < 3 || log.Topics[0] != port.ERC20TransferTopic {
			continue
		}
		list, get := "idx_listERC20Transfers", "idx_getERC20Transfer"
		if len(log.Topics) == 4 {
			list, get = "idx_listERC721Transfers", "idx_getERC721Transfer"
		}
		// A chain's native coin contract has no transfers here.
		for _, transfer := range whole(list, "transfers", "token", log.Address) {
			answered(get, map[string]any{"txHash": transfer["transactionHash"], "logIndex": transfer["logIndex"]})
			whole(list, "transfers", "from", transfer["from"])
			whole(list, "transfers", "to", transfer["to"])
			if len(log.Topics) == 4 {
				answered("idx_getERC721Owner", map[string]any{"token": log.Address, "tokenId": transfer["tokenId"]})
			}
		}
		if len(log.Topics) == 3 {
			answered("idx_setContractABI", map[string]any{"address": log.Address, "abi": assetCheckABI})
			answered("idx_getContractABI", map[string]any{"address": log.Address})
			answered("idx_decodeLog", map[string]any{"address": log.Address, "topics": log.Topics, "data": log.Data})
			answered("idx_deleteContractABI", map[string]any{"address": log.Address})
		}
	}

	// A scenario may have no set code transaction; the caller checks that each
	// method got an answer from one of them.
	for n := range sc.Chain.Head() + 1 {
		for _, tx := range whole("idx_listSetCodeTransactions", "transactions", "blockNumber", jsonrpc.Quantity(n)) {
			for _, record := range whole("idx_listSetCodeAuthorizations", "authorizations", "txHash", tx["hash"]) {
				answered("idx_getSetCodeAuthorization",
					map[string]any{"txHash": tx["hash"], "authorizationIndex": record["authorizationIndex"]})
				whole("idx_listSetCodeAuthorizations", "authorizations", "target", record["address"])
				whole("idx_listSetCodeAuthorizations", "authorizations", "authority", record["authority"])
				answered("idx_getSetCodeInfo", map[string]any{"address": record["authority"]})
			}
		}
	}
}
