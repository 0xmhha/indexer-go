# JSON-RPC v2 메서드 이름표

D29에서 정한 이름이다. v1 이름 79개 전부의 v2 이름을 적었다. 이름을 먼저 정해 두는 것이며, 한꺼번에 구현하지 않는다. "핵심" 표시가 있는 메서드만 P6-7에서 만들고 나머지는 Phase 3B 뒤나 필요할 때 만든다.

## 규칙

- 표준 `eth_*`, `net_*`, `web3_*`, `rpc.discover`는 이름과 뜻을 그대로 둔다. 파라미터도 표준대로 순서로 받는다. `/rpc`, `/rpc/v1`, `/rpc/v2`에서 같다.
- 인덱서 메서드는 `idx_*`, 알림은 `notify_*`, 합의는 `wbft_*`, StableNet 시스템 컨트랙트는 `stablenet_*`다.
- 동사는 `get`(하나), `list`(여럿), `count`, `set`, `delete`, `create`, `update`, `cancel`, `retry`, `test`, `check`, `decode`다.
- 이 이름들은 파라미터를 이름으로만 받는다. 목록은 `limit`과 `after`를 받고 `nextCursor`를 돌려준다. 커서의 내용은 공개 계약이 아니다.
- 대상만 다른 v1 메서드는 하나로 합친다. 서로 배타적인 선택자는 정확히 하나만 받고, 둘 이상이거나 없으면 `-32602`다. `idx_listSetCodeTransactions`와 `wbft_getEpoch`는 선택자를 생략하면 최신을 뜻한다.
- 한 번 공개한 이름은 v2 안에서 없애거나 뜻을 바꾸지 않는다.

## 표

| v1 | v2 | 합친 파라미터 | 핵심 |
| --- | --- | --- | --- |
| `rpc.discover` | `rpc.discover` |  |  |
| `eth_getLogs` | `eth_getLogs` |  |  |
| `eth_newFilter` | `eth_newFilter` |  |  |
| `eth_newBlockFilter` | `eth_newBlockFilter` |  |  |
| `eth_newPendingTransactionFilter` | `eth_newPendingTransactionFilter` |  |  |
| `eth_uninstallFilter` | `eth_uninstallFilter` |  |  |
| `eth_getFilterChanges` | `eth_getFilterChanges` |  |  |
| `eth_getFilterLogs` | `eth_getFilterLogs` |  |  |
| `getLatestHeight` | `idx_getLatestHeight` |  | 핵심 |
| `getBlock` | `idx_getBlock` | `{number 또는 hash 또는 timestamp}` | 핵심 |
| `getBlockByHash` | `idx_getBlock` | `{number 또는 hash 또는 timestamp}` | 핵심 |
| `getBlockByTimestamp` | `idx_getBlock` | `{number 또는 hash 또는 timestamp}` | 핵심 |
| `getBlocksByTimeRange` | `idx_listBlocks` |  |  |
| `getBlockCount` | `idx_countBlocks` |  |  |
| `getTxResult` | `idx_getTransaction` |  | 핵심 |
| `getTxReceipt` | `idx_getReceipt` |  | 핵심 |
| `getTransactionCount` | `idx_countTransactions` |  |  |
| `getTransactionsByAddressFiltered` | `idx_listTransactions` |  | 핵심 |
| `getAddressBalance` | `idx_getBalance` |  |  |
| `getBalanceHistory` | `idx_listBalanceHistory` |  |  |
| `getExecutionAccount` | `idx_getExecutionAccount` |  |  |
| `getExecutionStorage` | `idx_getExecutionStorage` |  |  |
| `getExecutionCode` | `idx_getExecutionCode` |  |  |
| `getExecutionCalls` | `idx_listExecutionCalls` |  |  |
| `getContractCreation` | `idx_getContractCreation` |  |  |
| `getContractsByCreator` | `idx_listContracts` |  |  |
| `getInternalTransactions` | `idx_listInternalTransactions` | `{txHash}` |  |
| `getInternalTransactionsByAddress` | `idx_listInternalTransactions` | `{txHash}` |  |
| `getERC20Transfer` | `idx_getERC20Transfer` |  |  |
| `getERC20TransfersByToken` | `idx_listERC20Transfers` | `{token}` |  |
| `getERC20TransfersByAddress` | `idx_listERC20Transfers` | `{token}` |  |
| `getERC721Transfer` | `idx_getERC721Transfer` |  |  |
| `getERC721TransfersByToken` | `idx_listERC721Transfers` | `{token}` |  |
| `getERC721TransfersByAddress` | `idx_listERC721Transfers` | `{token}` |  |
| `getERC721Owner` | `idx_getERC721Owner` |  |  |
| `setContractABI` | `idx_setContractABI` |  |  |
| `getContractABI` | `idx_getContractABI` |  |  |
| `deleteContractABI` | `idx_deleteContractABI` |  |  |
| `listContractABIs` | `idx_listContractABIs` |  |  |
| `decodeLog` | `idx_decodeLog` |  |  |
| `getSetCodeAuthorization` | `idx_getSetCodeAuthorization` |  |  |
| `getSetCodeAuthorizationsByTx` | `idx_listSetCodeAuthorizations` | `{txHash 또는 target 또는 authority}` |  |
| `getSetCodeAuthorizationsByTarget` | `idx_listSetCodeAuthorizations` | `{txHash 또는 target 또는 authority}` |  |
| `getSetCodeAuthorizationsByAuthority` | `idx_listSetCodeAuthorizations` | `{txHash 또는 target 또는 authority}` |  |
| `getAddressSetCodeInfo` | `idx_getSetCodeInfo` |  |  |
| `getSetCodeTransactionsInBlock` | `idx_listSetCodeTransactions` | `{blockNumber?}` |  |
| `getRecentSetCodeTransactions` | `idx_listSetCodeTransactions` | `{blockNumber?}` |  |
| `getSetCodeTransactionCount` | `idx_countSetCodeTransactions` |  |  |
| `notification_getSettings` | `notify_listSettings` |  |  |
| `notification_getSetting` | `notify_getSetting` |  |  |
| `notification_createSetting` | `notify_createSetting` |  |  |
| `notification_updateSetting` | `notify_updateSetting` |  |  |
| `notification_deleteSetting` | `notify_deleteSetting` |  |  |
| `notification_list` | `notify_listNotifications` |  |  |
| `notification_get` | `notify_getNotification` |  |  |
| `notification_getStats` | `notify_getStats` |  |  |
| `notification_getHistory` | `notify_listDeliveryHistory` |  |  |
| `notification_test` | `notify_testSetting` |  |  |
| `notification_retry` | `notify_retryNotification` |  |  |
| `notification_cancel` | `notify_cancelNotification` |  |  |
| `notification_checkExpressions` | `notify_checkExpressions` |  |  |
| `getWBFTBlockExtra` | `wbft_getBlockExtra` | `{blockNumber 또는 blockHash}` |  |
| `getWBFTBlockExtraByHash` | `wbft_getBlockExtra` | `{blockNumber 또는 blockHash}` |  |
| `getEpochInfo` | `wbft_getEpoch` | `{epochNumber?}` |  |
| `getLatestEpochInfo` | `wbft_getEpoch` | `{epochNumber?}` |  |
| `getValidatorSigningStats` | `wbft_getValidatorSigningStats` |  |  |
| `getAllValidatorsSigningStats` | `wbft_listValidatorSigningStats` |  |  |
| `getValidatorSigningActivity` | `wbft_listValidatorSigningActivity` |  |  |
| `getBlockSigners` | `wbft_getBlockSigners` |  |  |
| `getTotalSupply` | `stablenet_getTotalSupply` |  |  |
| `getActiveMinters` | `stablenet_listActiveMinters` |  |  |
| `getMinterAllowance` | `stablenet_getMinterAllowance` |  |  |
| `getActiveValidators` | `stablenet_listActiveValidators` |  |  |
| `getBlacklistedAddresses` | `stablenet_listBlacklistedAddresses` |  |  |
| `getProposal` | `stablenet_getProposal` |  |  |
| `getProposals` | `stablenet_listProposals` |  |  |
| `getProposalVotes` | `stablenet_listProposalVotes` |  |  |
| `getMintEvents` | `stablenet_listMintEvents` |  |  |
| `getBurnEvents` | `stablenet_listBurnEvents` |  |  |
