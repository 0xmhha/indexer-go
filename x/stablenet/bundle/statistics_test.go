package bundle_test

import (
	"maps"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/internal/notifications"
	"github.com/0xmhha/indexer-go/internal/rpcproxy"
	"github.com/0xmhha/indexer-go/pkg/api/graphql"
	"github.com/0xmhha/indexer-go/pkg/api/jsonrpc"
	_ "github.com/0xmhha/indexer-go/pkg/app" // the feature APIs the binary links
	"github.com/0xmhha/indexer-go/pkg/events"
	"github.com/0xmhha/indexer-go/pkg/storage"
	_ "github.com/0xmhha/indexer-go/x/stablenet/bundle"
)

// Statistic queries read and decode the blocks or records of a range or of the
// whole chain, so they pass the statistic gate (api.max_concurrent_statistics).
// Every query field and JSON-RPC method of the StableNet indexer is in one of
// the two lists, so a new one is placed on purpose.

var statisticQueries = []string{
	// core
	"addressGasStats", "addressStats", "gasStats", "networkMetrics", "tokenBalances",
	"topAddressesByGasUsed", "topAddressesByTxCount", "topMiners",
	// StableNet
	"allValidatorStats", "allValidatorsSigningStats", "epochs", "feeDelegationStats", "feePayerStats",
	"topFeePayers", "validatorParticipation", "validatorSigningActivity", "validatorSigningStats", "validatorStats",
}

var plainQueries = []string{
	// These count rows and read no block or record.
	"contracts", "moduleEventCount", "setCodeTransactionCount", "tokenCount", "tokens", "userOperationCount",
	"accountModules", "activeMinterAddresses", "activeMinters", "activeValidatorAddresses",
	"activeValidators", "addressBalance", "addressOverview", "addressSetCodeInfo", "authorizedAccounts",
	"balanceHistory", "blacklistHistory", "blacklistedAddresses", "block", "blockByHash",
	"blockByTimestamp", "blockCount", "blockSigners", "blocks", "blocksByTimeRange", "blocksRange",
	"bundler", "bundlers", "burnEvents", "burnHistory", "chainActivity", "checkNotificationExpressions",
	"consensusData", "contractCall", "contractCreation", "contractVerification", "contractsByCreator",
	"deliveryHistory", "depositMintProposals", "dexCandles", "dexLiquidityChanges", "dexMarket",
	"dexMarkets", "dexOrder", "dexOrderBook", "dexOrders", "dexTrades", "dexTradesByTrader",
	"dexVolume", "dynamicContractEvents", "emergencyPauseHistory", "epochByNumber", "epochData",
	"epochInfo", "erc20Transfer", "erc20TransfersByAddress", "erc20TransfersByToken", "erc721Owner",
	"erc721Transfer", "erc721TransfersByAddress", "erc721TransfersByToken", "executionAccount",
	"executionCalls", "executionCode", "executionStorage", "factories", "factory",
	"feePayerTransactions", "gasTipHistory", "installedModules", "internalTransactions",
	"internalTransactionsByAddress", "internalTransactionsCollected", "internalTransactionsRPC",
	"latestEpochData", "latestEpochInfo",
	"latestHeight", "listModuleStats", "liveBalance", "logs", "maxProposalsUpdateHistory",
	"memberHistory", "mintEvents", "minterAllowance", "minterConfigHistory", "minterHistory",
	"moduleStats", "nftsByOwner", "notification", "notificationSetting", "notificationSettings",
	"notificationStats", "notifications", "orphanedBlock", "orphanedBlocks", "orphanedTransaction",
	"paymaster", "paymasters", "proposal", "proposalExecutionSkippedEvents", "proposalVotes",
	"proposals", "receipt", "receiptsByBlock", "recentSetCodeTransactions", "records",
	"registeredContract", "registeredContracts", "reorg", "reorgs", "rpcProxyMetrics", "search",
	"searchTokens", "setCodeAuthorization", "setCodeAuthorizationsByAuthority",
	"setCodeAuthorizationsByTarget", "setCodeAuthorizationsByTx", "setCodeTransactionsInBlock",
	"smartAccount", "smartAccounts", "streamSequence", "tokenBalance", "tokenHolderCount",
	"tokenHolderStats", "tokenHolders", "tokenMetadata", "tokenTransferVolume", "totalSupply",
	"transaction", "transactionCount", "transactionStatus", "transactions", "transactionsByAddress",
	"transactionsByAddressFiltered", "userOperation", "userOperations", "userOperationsBySender",
	"validatorHistory", "wbftBlock", "wbftBlockExtra", "wbftBlockExtraByHash",
}

var statisticMethods = map[jsonrpc.Protocol][]string{
	jsonrpc.ProtocolV1: {
		"getAllValidatorsSigningStats", "getValidatorSigningActivity",
		"getValidatorSigningStats",
	},
	// PostgreSQL in execution mode counts the rows.
	jsonrpc.ProtocolV2: {"idx_countTransactions", "wbft_getValidatorSigningStats"},
}

var plainMethods = map[jsonrpc.Protocol][]string{
	jsonrpc.ProtocolV1: {
		"decodeLog", "deleteContractABI", "eth_blockNumber", "eth_chainId", "eth_getBalance", "eth_getBlockByHash",
		"eth_getBlockByNumber", "eth_getFilterChanges", "eth_getFilterLogs", "eth_getLogs",
		"eth_getTransactionByHash", "eth_getTransactionReceipt", "eth_newBlockFilter", "eth_newFilter",
		"eth_newPendingTransactionFilter", "eth_uninstallFilter", "getActiveMinters", "getActiveValidators",
		"getAddressBalance", "getAddressSetCodeInfo", "getBalanceHistory", "getBlacklistedAddresses",
		"getBlock", "getBlockByHash", "getBlockByTimestamp", "getBlockCount", "getBlockSigners",
		"getBlocksByTimeRange", "getBurnEvents", "getContractABI", "getContractCreation",
		"getContractsByCreator", "getERC20Transfer", "getERC20TransfersByAddress",
		"getERC20TransfersByToken", "getERC721Owner", "getERC721Transfer", "getERC721TransfersByAddress",
		"getERC721TransfersByToken", "getEpochInfo", "getExecutionAccount", "getExecutionCalls",
		"getExecutionCode", "getExecutionStorage", "getInternalTransactions",
		"getInternalTransactionsByAddress", "getLatestEpochInfo", "getLatestHeight", "getMintEvents",
		"getMinterAllowance", "getProposal", "getProposalVotes", "getProposals",
		"getRecentSetCodeTransactions", "getSetCodeAuthorization", "getSetCodeAuthorizationsByAuthority",
		"getSetCodeAuthorizationsByTarget", "getSetCodeAuthorizationsByTx", "getSetCodeTransactionCount",
		"getSetCodeTransactionsInBlock",
		"getTotalSupply", "getTransactionCount", "getTransactionsByAddressFiltered", "getTxReceipt",
		"getTxResult", "getWBFTBlockExtra", "getWBFTBlockExtraByHash", "listContractABIs", "net_version",
		"notification_cancel", "notification_checkExpressions", "notification_createSetting",
		"notification_deleteSetting", "notification_get", "notification_getHistory",
		"notification_getSetting", "notification_getSettings", "notification_getStats", "notification_list",
		"notification_retry", "notification_test", "notification_updateSetting", "rpc.discover",
		"rpc_modules", "setContractABI", "web3_clientVersion",
	},
	jsonrpc.ProtocolV2: {
		"eth_blockNumber", "eth_chainId", "eth_getBalance", "eth_getBlockByHash", "eth_getBlockByNumber",
		"eth_getFilterChanges", "eth_getFilterLogs", "eth_getLogs", "eth_getTransactionByHash",
		"eth_getTransactionReceipt", "eth_newBlockFilter", "eth_newFilter",
		"eth_newPendingTransactionFilter", "eth_uninstallFilter", "idx_getBalance", "idx_getBlock", "idx_getContractCreation",
		"idx_getExecutionAccount", "idx_getExecutionCode", "idx_getExecutionStorage", "idx_getLatestHeight",
		"idx_getReceipt", "idx_getTransaction", "idx_listBalanceHistory", "idx_listBlocks",
		"idx_listContracts", "idx_listExecutionCalls", "idx_listInternalTransactions", "idx_listTransactions",
		"net_version", "rpc.discover", "rpc_modules", "web3_clientVersion",
		"idx_decodeLog", "idx_deleteContractABI", "idx_getContractABI", "idx_getERC20Transfer",
		"idx_getERC721Owner", "idx_getERC721Transfer", "idx_getSetCodeAuthorization", "idx_getSetCodeInfo",
		"idx_listERC20Transfers", "idx_listERC721Transfers", "idx_listSetCodeAuthorizations",
		"idx_listSetCodeTransactions", "idx_setContractABI",
		"stablenet_getMinterAllowance", "stablenet_getProposal", "stablenet_listActiveMinters",
		"stablenet_listBlacklistedAddresses", "stablenet_listProposalVotes", "wbft_getBlockExtra",
		"wbft_getBlockSigners", "wbft_getEpoch",
		"notify_cancelNotification", "notify_checkExpressions", "notify_createSetting",
		"notify_deleteSetting", "notify_getNotification", "notify_getSetting",
		"notify_getStats", "notify_listDeliveryHistory", "notify_listNotifications",
		"notify_listSettings", "notify_retryNotification", "notify_testSetting",
		"notify_updateSetting",
	},
}

func TestEveryQueryIsClassifiedAsStatisticOrNot(t *testing.T) {
	store, err := storage.NewPebbleStorage(storage.DefaultConfig(t.TempDir()))
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, store.Close()) })

	h, err := graphql.NewHandlerWithOptions(store, zap.NewNop(), &graphql.HandlerOptions{
		RPCProxy:                    &rpcproxy.Proxy{},
		NotificationService:         (*notifications.NotificationService)(nil),
		ContractRegistrationService: &events.ContractRegistrationService{},
	})
	require.NoError(t, err)
	check(t, h.QueryStatistics(), statisticQueries, plainQueries)
}

func TestEveryMethodIsClassifiedAsStatisticOrNot(t *testing.T) {
	store, err := storage.NewPebbleStorage(storage.DefaultConfig(t.TempDir()))
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, store.Close()) })
	srv := jsonrpc.NewServer(store, zap.NewNop())
	t.Cleanup(srv.Close)

	for _, p := range jsonrpc.Protocols() {
		served := srv.Statistics(p)
		check(t, served, statisticMethods[p], plainMethods[p])
	}
}

// check compares what is served with the two lists.
func check(t *testing.T, served map[string]bool, statistics, plain []string) {
	t.Helper()
	want := map[string]bool{}
	for _, name := range plain {
		want[name] = false
	}
	for _, name := range statistics {
		assert.NotContains(t, plain, name, "%s is in both lists", name)
		want[name] = true
	}
	assert.Equal(t, want, served, "served: %v", slices.Sorted(maps.Keys(served)))
}
