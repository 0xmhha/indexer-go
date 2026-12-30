package bundle_test

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"

	"github.com/0xmhha/indexer-go/internal/api/middleware"
	"github.com/0xmhha/indexer-go/internal/notifications"
	"github.com/0xmhha/indexer-go/pkg/api/jsonrpc"
	"github.com/0xmhha/indexer-go/pkg/storage"
	_ "github.com/0xmhha/indexer-go/x/stablenet/bundle"
)

// breakableStore returns a store and a function after which its reads of
// stored tables fail in the driver: its one table spans the keyspace and is
// overwritten on disk.
func breakableStore(t *testing.T) (*storage.PebbleStorage, func()) {
	t.Helper()
	ctx := context.Background()
	dir := t.TempDir()
	config := storage.DefaultConfig(dir)
	config.Cache = 0
	store, err := storage.NewPebbleStorage(config)
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })
	require.NoError(t, store.Put(ctx, []byte{0}, []byte("first")))
	require.NoError(t, store.Put(ctx, []byte{0xff, 0xff}, []byte("last")))
	require.NoError(t, store.Compact(ctx, []byte{0}, []byte{0xff, 0xff, 0xff}))
	return store, func() {
		t.Helper()
		tables, err := filepath.Glob(filepath.Join(dir, "*.sst"))
		require.NoError(t, err)
		require.NotEmpty(t, tables)
		for _, table := range tables {
			info, err := os.Stat(table)
			require.NoError(t, err)
			require.NoError(t, os.WriteFile(table, make([]byte, info.Size()), 0o600))
		}
	}
}

const (
	failAddress = `"0x1111111111111111111111111111111111111111"`
	failHash    = `"0x2222222222222222222222222222222222222222222222222222222222222222"`
	failABI     = `"[{\"type\":\"event\",\"name\":\"E\",\"inputs\":[]}]"`
)

// failureParams holds valid parameters of every method.
func failureParams() map[string]string {
	address := `{"address":` + failAddress + `}`
	hash := `{"hash":` + failHash + `}`
	tx := `{"txHash":` + failHash + `,"logIndex":0}`
	byToken := `{"token":` + failAddress + `}`
	byAddress := `{"address":` + failAddress + `,"isFrom":true}`
	blocks := `{"fromBlock":"1","toBlock":"2"}`
	validator := `{"validatorAddress":` + failAddress + `,"fromBlock":"1","toBlock":"2"}`
	proposal := `{"contract":` + failAddress + `,"proposalId":"1"}`
	id := `{"id":"placeholder"}`
	return map[string]string{
		"getLatestHeight": `{}`, "getBlock": `{"number":1}`, "getBlockByHash": hash,
		"getTxResult": hash, "getTxReceipt": hash,
		"getExecutionAccount": address, "getExecutionCode": address,
		"getExecutionStorage":  `{"address":` + failAddress + `,"slot":` + failHash + `}`,
		"getExecutionCalls":    `{"address":` + failAddress + `,"fromBlock":"1","toBlock":"2"}`,
		"getBlocksByTimeRange": `{"fromTime":1,"toTime":2}`, "getBlockByTimestamp": `{"timestamp":1}`,
		"getTransactionsByAddressFiltered": `{"address":` + failAddress + `,"filter":{"fromBlock":1,"toBlock":2}}`,
		"getAddressBalance":                address, "getBalanceHistory": `{"address":` + failAddress + `,"fromBlock":"1","toBlock":"2"}`,
		"getBlockCount": `{}`, "getTransactionCount": `{}`,
		"getContractCreation": address, "getContractsByCreator": `{"creator":` + failAddress + `}`,
		"getInternalTransactions": tx, "getInternalTransactionsByAddress": byAddress,
		"getERC20Transfer": tx, "getERC20TransfersByToken": byToken, "getERC20TransfersByAddress": byAddress,
		"getERC721Transfer": tx, "getERC721TransfersByToken": byToken, "getERC721TransfersByAddress": byAddress,
		"getERC721Owner":     `{"token":` + failAddress + `,"tokenId":"1"}`,
		"eth_getLogs":        `[{"fromBlock":"latest","toBlock":"latest"}]`,
		"eth_newFilter":      `[{}]`,
		"eth_newBlockFilter": `[]`, "eth_newPendingTransactionFilter": `[]`,
		"eth_getFilterChanges": `["0x1"]`, "eth_getFilterLogs": `["0x1"]`, "eth_uninstallFilter": `["0x1"]`,
		"setContractABI": `[{"address":` + failAddress + `,"abi":` + failABI + `}]`,
		"getContractABI": `[` + address + `]`, "deleteContractABI": `[` + address + `]`, "listContractABIs": `[]`,
		"decodeLog":                        `[{"address":` + failAddress + `,"topics":[` + failHash + `],"data":"0x"}]`,
		"getSetCodeAuthorization":          `{"txHash":` + failHash + `,"authIndex":0}`,
		"getSetCodeAuthorizationsByTx":     `{"txHash":` + failHash + `}`,
		"getSetCodeAuthorizationsByTarget": address, "getSetCodeAuthorizationsByAuthority": address,
		"getAddressSetCodeInfo": address, "getSetCodeTransactionsInBlock": `{"blockNumber":"1"}`,
		"getRecentSetCodeTransactions": `{}`, "getSetCodeTransactionCount": `{}`,
		"notification_getSettings": `{}`, "notification_getSetting": id,
		"notification_createSetting": `{"name":"n","type":"webhook","eventTypes":["block"],"destination":{"webhookUrl":"https://example.com/hook"}}`,
		"notification_updateSetting": id, "notification_deleteSetting": id,
		"notification_list": `{}`, "notification_get": id, "notification_getStats": id,
		"notification_getHistory": id, "notification_test": id, "notification_retry": id,
		"notification_cancel": id, "notification_checkExpressions": `{}`,
		"getWBFTBlockExtra": `{"blockNumber":1}`, "getWBFTBlockExtraByHash": `{"blockHash":` + failHash + `}`,
		"getEpochInfo": `{"epochNumber":1}`, "getLatestEpochInfo": `{}`,
		"getValidatorSigningStats": validator, "getAllValidatorsSigningStats": blocks,
		"getValidatorSigningActivity": validator, "getBlockSigners": `{"blockNumber":1}`,
		"getTotalSupply": `{}`, "getActiveMinters": `{}`, "getMinterAllowance": `{"minter":` + failAddress + `}`,
		"getActiveValidators": `{}`, "getBlacklistedAddresses": `{}`,
		"getProposal": proposal, "getProposals": `{"contract":` + failAddress + `}`, "getProposalVotes": proposal,
		"getMintEvents": `{"fromBlock":1,"toBlock":2}`, "getBurnEvents": `{"fromBlock":1,"toBlock":2}`,
		"rpc.discover":   `[]`,
		"eth_getBalance": `[` + failAddress + `,"latest"]`,
		"eth_chainId":    `[]`, "eth_blockNumber": `[]`, "net_version": `[]`, "web3_clientVersion": `[]`, "rpc_modules": `[]`,
		"eth_getBlockByNumber": `["0x1",true]`, "eth_getBlockByHash": `[` + failHash + `,true]`,
		"eth_getTransactionByHash": `[` + failHash + `]`, "eth_getTransactionReceipt": `[` + failHash + `]`,
	}
}

// failureParamsV2 holds valid parameters of the methods version 2 alone has or
// reads differently.
func failureParamsV2() map[string]string {
	hash := `{"hash":` + failHash + `}`
	id := `{"id":"placeholder"}`
	return map[string]string{
		"idx_getLatestHeight": `{}`, "idx_getBlock": `{"number":"0x1"}`,
		"idx_getTransaction": hash, "idx_getReceipt": hash,
		"idx_listTransactions":  `{"address":` + failAddress + `}`,
		"idx_countTransactions": `{}`, "idx_listBlocks": `{"fromTimestamp":"0x1","toTimestamp":"0x2"}`,
		"idx_listBalanceHistory":       `{"address":` + failAddress + `}`,
		"idx_getContractCreation":      `{"address":` + failAddress + `}`,
		"idx_getBalance":               `{"address":` + failAddress + `}`,
		"idx_listContracts":            `{"creator":` + failAddress + `}`,
		"idx_listInternalTransactions": `{"txHash":` + failHash + `}`,
		"idx_listExecutionCalls":       `{"address":` + failAddress + `,"fromBlock":"0x1","toBlock":"0x2"}`,
		"idx_getExecutionAccount":      `{"address":` + failAddress + `}`,
		"idx_getExecutionStorage":      `{"address":` + failAddress + `,"slot":` + failHash + `}`,
		"idx_getExecutionCode":         `{"address":` + failAddress + `}`,
		"eth_getLogs":                  `[{}]`,

		"idx_getERC20Transfer":          `{"txHash":` + failHash + `,"logIndex":"0x0"}`,
		"idx_listERC20Transfers":        `{"token":` + failAddress + `}`,
		"idx_getERC721Transfer":         `{"txHash":` + failHash + `,"logIndex":"0x0"}`,
		"idx_listERC721Transfers":       `{"token":` + failAddress + `}`,
		"idx_getERC721Owner":            `{"token":` + failAddress + `,"tokenId":"0x1"}`,
		"idx_getSetCodeAuthorization":   `{"txHash":` + failHash + `,"authorizationIndex":"0x0"}`,
		"idx_listSetCodeAuthorizations": `{"txHash":` + failHash + `}`,
		"idx_getSetCodeInfo":            `{"address":` + failAddress + `}`,
		"idx_listSetCodeTransactions":   `{"blockNumber":"0x1"}`,
		"idx_setContractABI":            `{"address":` + failAddress + `,"abi":` + failABI + `}`,
		"idx_getContractABI":            `{"address":` + failAddress + `}`,
		"idx_deleteContractABI":         `{"address":` + failAddress + `}`,
		"idx_decodeLog":                 `{"address":` + failAddress + `,"topics":[` + failHash + `]}`,

		"wbft_getBlockExtra": `{"blockNumber":"0x1"}`, "wbft_getEpoch": `{}`,
		"wbft_getBlockSigners": `{"blockNumber":"0x1"}`,
		"wbft_getValidatorSigningStats": `{"validatorAddress":` + failAddress +
			`,"fromBlock":"0x1","toBlock":"0x2"}`,
		"stablenet_listActiveMinters":        `{}`,
		"stablenet_getMinterAllowance":       `{"minter":` + failAddress + `}`,
		"stablenet_listBlacklistedAddresses": `{}`,
		"stablenet_getProposal":              `{"contract":` + failAddress + `,"proposalId":"0x1"}`,
		"stablenet_listProposalVotes":        `{"contract":` + failAddress + `,"proposalId":"0x1"}`,

		"notify_listSettings": `{}`, "notify_getSetting": id,
		"notify_createSetting": `{"name":"n","type":"stream","eventTypes":["block"]}`,
		"notify_updateSetting": id, "notify_deleteSetting": id,
		"notify_listNotifications": `{"settingId":"placeholder"}`, "notify_getNotification": id,
		"notify_getStats":            `{"settingId":"placeholder"}`,
		"notify_listDeliveryHistory": `{"notificationId":"placeholder"}`,
		"notify_testSetting":         id, "notify_retryNotification": id, "notify_cancelNotification": id,
		"notify_checkExpressions": `{}`,
	}
}

func TestJSONRPCStoreFailuresAnswerFixedMessage(t *testing.T) {
	core, logs := observer.New(zap.DebugLevel)
	logger := zap.New(core)
	store, breakReads := breakableStore(t)
	server := jsonrpc.NewServer(store, logger)
	t.Cleanup(server.Close)
	server.SetNotificationService(notifications.NewService(nil, notifications.NewPebbleStorage(store), nil, zap.NewNop()))

	ctx := middleware.WithAPIKeyLabel(context.Background(), "test")
	ctx = middleware.WithAPIKeyScopes(ctx, []middleware.Scope{middleware.ScopeNotifyWrite, middleware.ScopeAdminABI})

	causeLogs := func() (n int) {
		for _, e := range logs.TakeAll() {
			if strings.Contains(fmt.Sprint(e.Message, e.ContextMap()), "pebble") {
				n++
			}
		}
		return n
	}
	// Filters are made while the store answers, to be polled afterwards.
	filter := func(method, params string) string {
		t.Helper()
		id, rpcErr := server.HandleMethodDirect(ctx, method, json.RawMessage(params))
		require.Nil(t, rpcErr)
		return fmt.Sprintf(`["%v"]`, id)
	}
	logFilter := filter("eth_newFilter", `[{}]`)
	blockFilter := filter("eth_newBlockFilter", `[]`)
	pendingFilter := filter("eth_newPendingTransactionFilter", `[]`)
	breakReads()
	params := failureParams()
	failed := 0
	serveOn := func(handler http.Handler, method, params string) string {
		t.Helper()
		causeLogs()
		body := fmt.Sprintf(`{"jsonrpc":"2.0","id":1,"method":%q,"params":%s}`, method, params)
		request := httptest.NewRequestWithContext(ctx, http.MethodPost, "/rpc", strings.NewReader(body))
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		answer := response.Body.String()
		for _, private := range []string{"pebble", "sstable", "checksum", "invalid table", ".sst"} {
			assert.NotContains(t, answer, private, method)
		}
		var decoded struct{ Error *jsonrpc.Error }
		require.NoError(t, json.Unmarshal([]byte(answer), &decoded), method)
		if strings.Contains(answer, `"internal error"`) {
			failed++
			assert.Equal(t, 1, causeLogs(), "%s: the cause is logged once", method)
		}
		return answer
	}
	call := func(method, params string) string {
		t.Helper()
		return serveOn(server, method, params)
	}
	for _, method := range server.MethodNames() {
		p, ok := params[method]
		require.True(t, ok, "no parameters for %s", method)
		call(method, p)
	}
	for _, id := range []string{logFilter, blockFilter, pendingFilter} {
		call("eth_getFilterChanges", id)
	}
	call("eth_getFilterLogs", logFilter)
	assert.Greater(t, failed, 50, "answers of a failed store")

	failed = 0
	maps.Copy(params, failureParamsV2())
	for _, method := range server.V2().MethodNames() {
		if method == "rpc.discover" {
			continue // The document reads no store and lists the error texts.
		}
		p, ok := params[method]
		require.True(t, ok, "no parameters for %s", method)
		answer := serveOn(server.V2(), method, p)
		assert.NotContains(t, answer, `-32602`, method)
	}
	for _, id := range []string{logFilter, blockFilter, pendingFilter} {
		serveOn(server.V2(), "eth_getFilterChanges", id)
	}
	serveOn(server.V2(), "eth_getFilterLogs", logFilter)
	assert.Greater(t, failed, 12, "answers of a failed store")

	// Code and message stay.
	assert.JSONEq(t, `{"jsonrpc":"2.0","id":1,"error":{"code":-32603,"message":"failed to get block","data":"internal error"}}`,
		call("getBlock", `{"number":1}`))
	// Both ends of both methods read the store to resolve a block tag.
	for _, method := range []string{"eth_getLogs", "eth_newFilter"} {
		for end, filter := range map[string]string{
			"fromBlock": `[{"fromBlock":"latest"}]`,
			"toBlock":   `[{"fromBlock":"1","toBlock":"latest"}]`,
		} {
			assert.JSONEq(t, fmt.Sprintf(`{"jsonrpc":"2.0","id":1,"error":{"code":-32602,"message":"invalid %s","data":"internal error"}}`, end),
				call(method, filter), method)
		}
	}
}
