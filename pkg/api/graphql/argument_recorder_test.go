// The methods in this file record what resolvers hand to the storage and the
// notification service (argument_behavior_test.go).

package graphql

import (
	"context"
	"github.com/0xmhha/indexer-go/internal/notifications"
	"github.com/0xmhha/indexer-go/internal/userop"
	"github.com/0xmhha/indexer-go/pkg/core/model"
	"github.com/0xmhha/indexer-go/pkg/core/port"
	"github.com/ethereum/go-ethereum/common"
	"math/big"
)

func (r *argumentRecorder) GetAccountModules(_ context.Context, a1 common.Address) (*port.AccountModules, error) {
	r.record("GetAccountModules", a1)
	return *new(*port.AccountModules), errRecorded
}

func (r *argumentRecorder) GetAddressBalance(_ context.Context, a1 common.Address, a2 uint64) (*big.Int, error) {
	r.record("GetAddressBalance", a1, a2)
	return *new(*big.Int), errRecorded
}

func (r *argumentRecorder) GetAddressDelegationState(_ context.Context, a1 common.Address) (*port.AddressDelegationState, error) {
	r.record("GetAddressDelegationState", a1)
	return *new(*port.AddressDelegationState), errRecorded
}

func (r *argumentRecorder) GetAddressSetCodeStats(_ context.Context, a1 common.Address) (*port.AddressSetCodeStats, error) {
	r.record("GetAddressSetCodeStats", a1)
	return *new(*port.AddressSetCodeStats), errRecorded
}

func (r *argumentRecorder) GetAddressStats(_ context.Context, a1 common.Address) (*port.AddressStats, error) {
	r.record("GetAddressStats", a1)
	return *new(*port.AddressStats), errRecorded
}

func (r *argumentRecorder) GetBalanceHistory(_ context.Context, a1 common.Address, a2 uint64, a3 uint64, a4 port.Page) ([]port.BalanceSnapshot, string, error) {
	r.record("GetBalanceHistory", a1, a2, a3, a4)
	return *new([]port.BalanceSnapshot), *new(string), errRecorded
}

func (r *argumentRecorder) GetBlock(_ context.Context, a1 uint64) (*model.Block, error) {
	r.record("GetBlock", a1)
	return *new(*model.Block), errRecorded
}

func (r *argumentRecorder) GetBlockByHash(_ context.Context, a1 common.Hash) (*model.Block, error) {
	r.record("GetBlockByHash", a1)
	return *new(*model.Block), errRecorded
}

func (r *argumentRecorder) GetBlockByTimestamp(_ context.Context, a1 uint64) (*model.Block, error) {
	r.record("GetBlockByTimestamp", a1)
	return *new(*model.Block), errRecorded
}

func (r *argumentRecorder) GetBlockCount(_ context.Context) (uint64, error) {
	r.record("GetBlockCount")
	return *new(uint64), errRecorded
}

func (r *argumentRecorder) GetBlocks(_ context.Context, a1 uint64, a2 uint64) ([]*model.Block, error) {
	r.record("GetBlocks", a1, a2)
	return *new([]*model.Block), errRecorded
}

func (r *argumentRecorder) GetBlocksByTimeRange(_ context.Context, a1 uint64, a2 uint64, a3 port.Page) ([]*model.Block, string, error) {
	r.record("GetBlocksByTimeRange", a1, a2, a3)
	return *new([]*model.Block), *new(string), errRecorded
}

func (r *argumentRecorder) GetBundlerStats(_ context.Context, a1 common.Address) (*userop.BundlerStats, error) {
	r.record("GetBundlerStats", a1)
	return *new(*userop.BundlerStats), errRecorded
}

func (r *argumentRecorder) GetContractCreation(_ context.Context, a1 common.Address) (*port.ContractCreation, error) {
	r.record("GetContractCreation", a1)
	return *new(*port.ContractCreation), errRecorded
}

func (r *argumentRecorder) GetContractVerification(_ context.Context, a1 common.Address) (*port.ContractVerification, error) {
	r.record("GetContractVerification", a1)
	return *new(*port.ContractVerification), errRecorded
}

func (r *argumentRecorder) GetContractsByCreator(_ context.Context, a1 common.Address, a2 port.Page) ([]common.Address, string, error) {
	r.record("GetContractsByCreator", a1, a2)
	return *new([]common.Address), *new(string), errRecorded
}

func (r *argumentRecorder) GetContractsCount(_ context.Context) (int, error) {
	r.record("GetContractsCount")
	return *new(int), errRecorded
}

func (r *argumentRecorder) GetERC20Transfer(_ context.Context, a1 common.Hash, a2 uint) (*port.ERC20Transfer, error) {
	r.record("GetERC20Transfer", a1, a2)
	return *new(*port.ERC20Transfer), errRecorded
}

func (r *argumentRecorder) GetERC20TransfersByAddress(_ context.Context, a1 common.Address, a2 bool, a3 port.Page) ([]*port.ERC20Transfer, string, error) {
	r.record("GetERC20TransfersByAddress", a1, a2, a3)
	return *new([]*port.ERC20Transfer), *new(string), errRecorded
}

func (r *argumentRecorder) GetERC20TransfersByToken(_ context.Context, a1 common.Address, a2 port.Page) ([]*port.ERC20Transfer, string, error) {
	r.record("GetERC20TransfersByToken", a1, a2)
	return *new([]*port.ERC20Transfer), *new(string), errRecorded
}

func (r *argumentRecorder) GetERC721Owner(_ context.Context, a1 common.Address, a2 *big.Int) (common.Address, error) {
	r.record("GetERC721Owner", a1, a2)
	return *new(common.Address), errRecorded
}

func (r *argumentRecorder) GetERC721Transfer(_ context.Context, a1 common.Hash, a2 uint) (*port.ERC721Transfer, error) {
	r.record("GetERC721Transfer", a1, a2)
	return *new(*port.ERC721Transfer), errRecorded
}

func (r *argumentRecorder) GetERC721TransfersByAddress(_ context.Context, a1 common.Address, a2 bool, a3 port.Page) ([]*port.ERC721Transfer, string, error) {
	r.record("GetERC721TransfersByAddress", a1, a2, a3)
	return *new([]*port.ERC721Transfer), *new(string), errRecorded
}

func (r *argumentRecorder) GetERC721TransfersByToken(_ context.Context, a1 common.Address, a2 port.Page) ([]*port.ERC721Transfer, string, error) {
	r.record("GetERC721TransfersByToken", a1, a2)
	return *new([]*port.ERC721Transfer), *new(string), errRecorded
}

func (r *argumentRecorder) GetFactoryStats(_ context.Context, a1 common.Address) (*userop.FactoryStats, error) {
	r.record("GetFactoryStats", a1)
	return *new(*userop.FactoryStats), errRecorded
}

func (r *argumentRecorder) GetGasStatsByAddress(_ context.Context, a1 common.Address, a2 uint64, a3 uint64) (*port.AddressGasStats, error) {
	r.record("GetGasStatsByAddress", a1, a2, a3)
	return *new(*port.AddressGasStats), errRecorded
}

func (r *argumentRecorder) GetGasStatsByBlockRange(_ context.Context, a1 uint64, a2 uint64) (*port.GasStats, error) {
	r.record("GetGasStatsByBlockRange", a1, a2)
	return *new(*port.GasStats), errRecorded
}

func (r *argumentRecorder) GetHolderTokens(_ context.Context, a1 common.Address, a2 port.Page) ([]*port.TokenHolder, string, error) {
	r.record("GetHolderTokens", a1, a2)
	return *new([]*port.TokenHolder), *new(string), errRecorded
}

func (r *argumentRecorder) GetInstalledModule(_ context.Context, a1 common.Address, a2 common.Address) (*port.InstalledModule, error) {
	r.record("GetInstalledModule", a1, a2)
	return *new(*port.InstalledModule), errRecorded
}

func (r *argumentRecorder) GetInternalTransactions(_ context.Context, a1 common.Hash) ([]*port.InternalTransaction, error) {
	r.record("GetInternalTransactions", a1)
	return *new([]*port.InternalTransaction), errRecorded
}

func (r *argumentRecorder) GetInternalTransactionsByAddress(_ context.Context, a1 common.Address, a2 bool, a3 port.Page) ([]*port.InternalTransaction, string, error) {
	r.record("GetInternalTransactionsByAddress", a1, a2, a3)
	return *new([]*port.InternalTransaction), *new(string), errRecorded
}

func (r *argumentRecorder) GetLogsByAddress(_ context.Context, a1 common.Address, a2 uint64, a3 uint64) ([]*model.Log, error) {
	r.record("GetLogsByAddress", a1, a2, a3)
	return *new([]*model.Log), errRecorded
}

func (r *argumentRecorder) GetModuleEventCount(_ context.Context) (int, error) {
	r.record("GetModuleEventCount")
	return *new(int), errRecorded
}

func (r *argumentRecorder) GetModuleStats(_ context.Context, a1 common.Address) (*port.ModuleStats, error) {
	r.record("GetModuleStats", a1)
	return *new(*port.ModuleStats), errRecorded
}

func (r *argumentRecorder) GetModulesByAccount(_ context.Context, a1 common.Address, a2 port.Page) ([]*port.InstalledModule, string, error) {
	r.record("GetModulesByAccount", a1, a2)
	return *new([]*port.InstalledModule), *new(string), errRecorded
}

func (r *argumentRecorder) GetModulesByType(_ context.Context, a1 port.ModuleType, a2 port.Page) ([]*port.InstalledModule, string, error) {
	r.record("GetModulesByType", a1, a2)
	return *new([]*port.InstalledModule), *new(string), errRecorded
}

func (r *argumentRecorder) GetNFTsByOwner(_ context.Context, a1 common.Address, a2 port.Page) ([]*port.NFTOwnership, string, error) {
	r.record("GetNFTsByOwner", a1, a2)
	return *new([]*port.NFTOwnership), *new(string), errRecorded
}

func (r *argumentRecorder) GetNetworkMetrics(_ context.Context, a1 uint64, a2 uint64) (*port.NetworkMetrics, error) {
	r.record("GetNetworkMetrics", a1, a2)
	return *new(*port.NetworkMetrics), errRecorded
}

func (r *argumentRecorder) GetOrphanedBlock(_ context.Context, a1 common.Hash) (*port.OrphanedBlock, error) {
	r.record("GetOrphanedBlock", a1)
	return *new(*port.OrphanedBlock), errRecorded
}

func (r *argumentRecorder) GetOrphanedBlocksAt(_ context.Context, a1 uint64) ([]*port.OrphanedBlock, error) {
	r.record("GetOrphanedBlocksAt", a1)
	return *new([]*port.OrphanedBlock), errRecorded
}

func (r *argumentRecorder) GetOrphanedTransaction(_ context.Context, a1 common.Hash) ([]*port.OrphanedBlock, error) {
	r.record("GetOrphanedTransaction", a1)
	return *new([]*port.OrphanedBlock), errRecorded
}

func (r *argumentRecorder) GetPaymasterStats(_ context.Context, a1 common.Address) (*userop.PaymasterStats, error) {
	r.record("GetPaymasterStats", a1)
	return *new(*userop.PaymasterStats), errRecorded
}

func (r *argumentRecorder) GetReceipt(_ context.Context, a1 common.Hash) (*model.Receipt, error) {
	r.record("GetReceipt", a1)
	return *new(*model.Receipt), errRecorded
}

func (r *argumentRecorder) GetReceiptsByBlockNumber(_ context.Context, a1 uint64) ([]*model.Receipt, error) {
	r.record("GetReceiptsByBlockNumber", a1)
	return *new([]*model.Receipt), errRecorded
}

func (r *argumentRecorder) GetRecentModuleEvents(_ context.Context, a1 port.Page) ([]*port.InstalledModule, string, error) {
	r.record("GetRecentModuleEvents", a1)
	return *new([]*port.InstalledModule), "", errRecorded
}

func (r *argumentRecorder) GetRecentSetCodeAuthorizations(_ context.Context, a1 int) ([]*port.SetCodeAuthorizationRecord, error) {
	r.record("GetRecentSetCodeAuthorizations", a1)
	return *new([]*port.SetCodeAuthorizationRecord), errRecorded
}

func (r *argumentRecorder) GetRecentUserOps(_ context.Context, a1 port.Page) ([]*userop.UserOperation, string, error) {
	r.record("GetRecentUserOps", a1)
	return *new([]*userop.UserOperation), "", errRecorded
}

func (r *argumentRecorder) GetReorg(_ context.Context, a1 uint64) (*port.Reorg, error) {
	r.record("GetReorg", a1)
	return *new(*port.Reorg), errRecorded
}

func (r *argumentRecorder) GetReorgs(_ context.Context, a1 port.Page) ([]*port.Reorg, string, error) {
	r.record("GetReorgs", a1)
	return *new([]*port.Reorg), *new(string), errRecorded
}

func (r *argumentRecorder) GetSetCodeAuthorizationsByAuthority(_ context.Context, a1 common.Address, a2 port.Page) ([]*port.SetCodeAuthorizationRecord, string, error) {
	r.record("GetSetCodeAuthorizationsByAuthority", a1, a2)
	return *new([]*port.SetCodeAuthorizationRecord), *new(string), errRecorded
}

func (r *argumentRecorder) GetSetCodeAuthorizationsByBlock(_ context.Context, a1 uint64) ([]*port.SetCodeAuthorizationRecord, error) {
	r.record("GetSetCodeAuthorizationsByBlock", a1)
	return *new([]*port.SetCodeAuthorizationRecord), errRecorded
}

func (r *argumentRecorder) GetSetCodeAuthorizationsByTarget(_ context.Context, a1 common.Address, a2 port.Page) ([]*port.SetCodeAuthorizationRecord, string, error) {
	r.record("GetSetCodeAuthorizationsByTarget", a1, a2)
	return *new([]*port.SetCodeAuthorizationRecord), *new(string), errRecorded
}

func (r *argumentRecorder) GetSetCodeAuthorizationsByTx(_ context.Context, a1 common.Hash) ([]*port.SetCodeAuthorizationRecord, error) {
	r.record("GetSetCodeAuthorizationsByTx", a1)
	return *new([]*port.SetCodeAuthorizationRecord), errRecorded
}

func (r *argumentRecorder) GetSetCodeTransactionCount(_ context.Context) (int, error) {
	r.record("GetSetCodeTransactionCount")
	return *new(int), errRecorded
}

func (r *argumentRecorder) GetSmartAccount(_ context.Context, a1 common.Address) (*userop.SmartAccount, error) {
	r.record("GetSmartAccount", a1)
	return *new(*userop.SmartAccount), errRecorded
}

func (r *argumentRecorder) GetTokenBalance(_ context.Context, a1 common.Address, a2 common.Address) (*big.Int, error) {
	r.record("GetTokenBalance", a1, a2)
	return *new(*big.Int), errRecorded
}

func (r *argumentRecorder) GetTokenBalances(_ context.Context, a1 common.Address, a2 string) ([]port.TokenBalance, error) {
	r.record("GetTokenBalances", a1, a2)
	return *new([]port.TokenBalance), errRecorded
}

func (r *argumentRecorder) GetTokenHolderCount(_ context.Context, a1 common.Address) (int, error) {
	r.record("GetTokenHolderCount", a1)
	return *new(int), errRecorded
}

func (r *argumentRecorder) GetTokenHolderStats(_ context.Context, a1 common.Address) (*port.TokenHolderStats, error) {
	r.record("GetTokenHolderStats", a1)
	return *new(*port.TokenHolderStats), errRecorded
}

func (r *argumentRecorder) GetTokenHolders(_ context.Context, a1 common.Address, a2 port.Page) ([]*port.TokenHolder, string, error) {
	r.record("GetTokenHolders", a1, a2)
	return *new([]*port.TokenHolder), *new(string), errRecorded
}

func (r *argumentRecorder) GetTokenMetadata(_ context.Context, a1 common.Address) (*port.TokenMetadata, error) {
	r.record("GetTokenMetadata", a1)
	return *new(*port.TokenMetadata), errRecorded
}

func (r *argumentRecorder) GetTokensCount(_ context.Context, a1 port.TokenStandard) (int, error) {
	r.record("GetTokensCount", a1)
	return *new(int), errRecorded
}

func (r *argumentRecorder) GetTopAddressesByGasUsed(_ context.Context, a1 int, a2 uint64, a3 uint64) ([]port.AddressGasStats, error) {
	r.record("GetTopAddressesByGasUsed", a1, a2, a3)
	return *new([]port.AddressGasStats), errRecorded
}

func (r *argumentRecorder) GetTopAddressesByTxCount(_ context.Context, a1 int, a2 uint64, a3 uint64) ([]port.AddressActivityStats, error) {
	r.record("GetTopAddressesByTxCount", a1, a2, a3)
	return *new([]port.AddressActivityStats), errRecorded
}

func (r *argumentRecorder) GetTopMiners(_ context.Context, a1 int, a2 uint64, a3 uint64) ([]port.MinerStats, error) {
	r.record("GetTopMiners", a1, a2, a3)
	return *new([]port.MinerStats), errRecorded
}

func (r *argumentRecorder) GetTransaction(_ context.Context, a1 common.Hash) (*model.Transaction, *port.TxLocation, error) {
	r.record("GetTransaction", a1)
	return *new(*model.Transaction), *new(*port.TxLocation), errRecorded
}

func (r *argumentRecorder) GetTransactionCount(_ context.Context) (uint64, error) {
	r.record("GetTransactionCount")
	return *new(uint64), errRecorded
}

func (r *argumentRecorder) GetTransactions(_ context.Context, a1 []common.Hash) ([]*model.Transaction, []*port.TxLocation, error) {
	r.record("GetTransactions", a1)
	return *new([]*model.Transaction), *new([]*port.TxLocation), errRecorded
}

func (r *argumentRecorder) GetTransactionsByAddress(_ context.Context, a1 common.Address, a2 port.Page) ([]common.Hash, string, error) {
	r.record("GetTransactionsByAddress", a1, a2)
	return *new([]common.Hash), *new(string), errRecorded
}

func (r *argumentRecorder) GetTransactionsByAddressFiltered(_ context.Context, a1 common.Address, a2 *port.TransactionFilter, a3 port.Page) ([]*port.TransactionWithReceipt, string, error) {
	r.record("GetTransactionsByAddressFiltered", a1, a2, a3)
	return *new([]*port.TransactionWithReceipt), *new(string), errRecorded
}

func (r *argumentRecorder) GetUserOp(_ context.Context, a1 common.Hash) (*userop.UserOperation, error) {
	r.record("GetUserOp", a1)
	return *new(*userop.UserOperation), errRecorded
}

func (r *argumentRecorder) GetUserOpCount(_ context.Context) (int, error) {
	r.record("GetUserOpCount")
	return *new(int), errRecorded
}

func (r *argumentRecorder) GetUserOpsBySender(_ context.Context, a1 common.Address, a2 port.Page) ([]*userop.UserOperation, string, error) {
	r.record("GetUserOpsBySender", a1, a2)
	return *new([]*userop.UserOperation), *new(string), errRecorded
}

func (r *argumentRecorder) ListBundlers(_ context.Context, a1 port.Page) ([]*userop.BundlerStats, string, error) {
	r.record("ListBundlers", a1)
	return *new([]*userop.BundlerStats), *new(string), errRecorded
}

func (r *argumentRecorder) ListContracts(_ context.Context, a1 port.Page) ([]*port.ContractCreation, string, error) {
	r.record("ListContracts", a1)
	return *new([]*port.ContractCreation), *new(string), errRecorded
}

func (r *argumentRecorder) ListFactories(_ context.Context, a1 port.Page) ([]*userop.FactoryStats, string, error) {
	r.record("ListFactories", a1)
	return *new([]*userop.FactoryStats), *new(string), errRecorded
}

func (r *argumentRecorder) ListModuleStats(_ context.Context, a1 port.Page) ([]*port.ModuleStats, string, error) {
	r.record("ListModuleStats", a1)
	return *new([]*port.ModuleStats), *new(string), errRecorded
}

func (r *argumentRecorder) ListPaymasters(_ context.Context, a1 port.Page) ([]*userop.PaymasterStats, string, error) {
	r.record("ListPaymasters", a1)
	return *new([]*userop.PaymasterStats), *new(string), errRecorded
}

func (r *argumentRecorder) ListSmartAccounts(_ context.Context, a1 port.Page) ([]*userop.SmartAccount, string, error) {
	r.record("ListSmartAccounts", a1)
	return *new([]*userop.SmartAccount), *new(string), errRecorded
}

func (r *argumentRecorder) ListTokensByStandard(_ context.Context, a1 port.TokenStandard, a2 port.Page) ([]*port.TokenMetadata, string, error) {
	r.record("ListTokensByStandard", a1, a2)
	return *new([]*port.TokenMetadata), *new(string), errRecorded
}

func (r *argumentRecorder) Search(_ context.Context, a1 string, a2 []string, a3 int) ([]port.SearchResult, error) {
	r.record("Search", a1, a2, a3)
	return *new([]port.SearchResult), errRecorded
}

func (r *argumentRecorder) SearchTokens(_ context.Context, a1 string, a2 int) ([]*port.TokenMetadata, error) {
	r.record("SearchTokens", a1, a2)
	return *new([]*port.TokenMetadata), errRecorded
}

func (r *argumentNotifications) CancelNotification(_ context.Context, a1 string) error {
	r.record("CancelNotification", a1)
	return errRecorded
}

func (r *argumentNotifications) CreateSetting(_ context.Context, a1 *notifications.NotificationSetting) (*notifications.NotificationSetting, error) {
	r.record("CreateSetting", a1)
	return *new(*notifications.NotificationSetting), errRecorded
}

func (r *argumentNotifications) DeleteSetting(_ context.Context, a1 string) error {
	r.record("DeleteSetting", a1)
	return errRecorded
}

func (r *argumentNotifications) GetDeliveryHistory(_ context.Context, a1 string) ([]*notifications.DeliveryHistory, error) {
	r.record("GetDeliveryHistory", a1)
	return *new([]*notifications.DeliveryHistory), errRecorded
}

func (r *argumentNotifications) GetNotification(_ context.Context, a1 string) (*notifications.Notification, error) {
	r.record("GetNotification", a1)
	return *new(*notifications.Notification), errRecorded
}

func (r *argumentNotifications) GetSetting(_ context.Context, a1 string) (*notifications.NotificationSetting, error) {
	r.record("GetSetting", a1)
	return *new(*notifications.NotificationSetting), errRecorded
}

func (r *argumentNotifications) GetStats(_ context.Context, a1 string) (*notifications.NotificationStats, error) {
	r.record("GetStats", a1)
	return *new(*notifications.NotificationStats), errRecorded
}

func (r *argumentNotifications) ListNotifications(_ context.Context, a1 *notifications.NotificationsFilter) ([]*notifications.Notification, error) {
	r.record("ListNotifications", a1)
	return *new([]*notifications.Notification), errRecorded
}

func (r *argumentNotifications) ListSettings(_ context.Context, a1 *notifications.SettingsFilter) ([]*notifications.NotificationSetting, error) {
	r.record("ListSettings", a1)
	return *new([]*notifications.NotificationSetting), errRecorded
}

func (r *argumentNotifications) RetryNotification(_ context.Context, a1 string) error {
	r.record("RetryNotification", a1)
	return errRecorded
}

func (r *argumentNotifications) TestSetting(_ context.Context, a1 string) (*notifications.DeliveryResult, error) {
	r.record("TestSetting", a1)
	return *new(*notifications.DeliveryResult), errRecorded
}

func (r *argumentNotifications) UpdateSetting(_ context.Context, a1 *notifications.NotificationSetting) (*notifications.NotificationSetting, error) {
	r.record("UpdateSetting", a1)
	return *new(*notifications.NotificationSetting), errRecorded
}
