# JSON-RPC v2 메서드 이름표

D29에서 정한 이름이다. v1 이름 79개 전부의 v2 이름을 적었다. 이름을 먼저 정해 두는 것이며, 한꺼번에 구현하지 않는다. "핵심" 표시가 있는 메서드만 P6-7에서 만들고 나머지는 Phase 3B 뒤나 필요할 때 만든다. "보류" 표시는 아래 "보류한 이름"을 본다. 표준 메서드는 79개에 들지 않아 v1 칸을 "(표준)"으로 적었다. `eth_getBalance` 말고는 v1 경로에서도 이미 같은 이름으로 제공한다.

## 규칙

- 표준 `eth_*`, `net_*`, `web3_*`, `rpc.discover`는 이름과 뜻을 그대로 둔다. 파라미터도 표준대로 순서로 받는다. `/rpc`, `/rpc/v1`, `/rpc/v2`에서 같다.
- 인덱서 메서드는 `idx_*`, 알림은 `notify_*`, 합의는 `wbft_*`, StableNet 시스템 컨트랙트는 `stablenet_*`다.
- 동사는 `get`(하나), `list`(여럿), `count`, `set`, `delete`, `create`, `update`, `cancel`, `retry`, `test`, `check`, `decode`다.
- 이 이름들은 파라미터를 이름으로만 받는다. 목록은 `limit`과 `after`를 받고 `nextCursor`를 돌려준다. 커서의 내용은 공개 계약이 아니다.
- 대상만 다른 v1 메서드는 하나로 합친다. 서로 배타적인 선택자는 정확히 하나만 받고, 둘 이상이거나 없으면 `-32602`다. `idx_listSetCodeTransactions`와 `wbft_getEpoch`는 선택자를 생략하면 최신을 뜻한다.
- 한 번 공개한 이름은 v2 안에서 없애거나 뜻을 바꾸지 않는다.

## v2 JSON 형식

블록, 트랜잭션, receipt, 로그는 `pkg/core/model/jsonv2`가 만든다. `eth_*`, `idx_*`, 알림 본문 v2가 같은 형식을 쓴다. 공개한 뒤에는 필드를 더하는 것만 할 수 있다.

- 이름과 형식은 Ethereum 실행 JSON-RPC 명세를 따른다. 수량은 앞의 0이 없는 0x 16진수, 블록 `nonce`는 8바이트, `logsBloom`은 256바이트, 데이터는 0x 16진수, 주소는 소문자다. 필드 순서는 고정이다.
- `type`은 체인의 타입이고(StableNet fee delegation은 `0x16`), `hash`는 모델 hash다. go-ethereum 타입으로 다시 계산하지 않는다.
- 항상 있는 필드의 전체 목록은 v2 OpenRPC 문서의 `components.schemas`에 있는 `required`다. 그중 값이 비어도 쓰는 것은 다음과 같다. 트랜잭션 `to`와 receipt `contractAddress`(없으면 `null`), `transactions`, `uncles`, `logs`, `topics`(빈 배열), typed 트랜잭션의 `accessList`(빈 배열), 로그의 `removed`.
- 그 밖의 선택 필드는 값이 있을 때만 쓴다. 모르는 값을 0으로 쓰지 않는다. `size`가 0이면 뺀다. `totalDifficulty`는 저장하지 않으므로 쓰지 않는다.
- 타입을 해석하지 못한 트랜잭션(opaque)은 `accessList`와 `yParity`를 쓰지 않는다. 읽지 않은 값이기 때문이다.
- receipt의 `from`, `to`는 그 트랜잭션에서 가져온다. 트랜잭션의 블록 hash, 번호, index는 블록에서 가져온다.
- 타입 0과 1의 `gasPrice`는 서명한 값이다. 실제 지불한 가격은 receipt의 `effectiveGasPrice`다.
- 나머지 타입에서 채굴된 트랜잭션의 `gasPrice`는 receipt의 `effectiveGasPrice`다. receipt를 주지 않거나 그 값이 없으면 `gasPrice`를 뺀다. 지불 가격을 모르고, 체인마다 계산이 London 식과 다를 수 있기 때문이다. 따라서 `eth_*` 메서드는 항상 receipt를 함께 줘야 한다.
- 블록에 들어가지 않은(pending) 트랜잭션은 `blockHash`, `blockNumber`, `transactionIndex`가 `null`이고, fee market 타입의 `gasPrice`는 `maxFeePerGas`다. go-ethereum의 응답과 같다.
- 로그에는 지금 `blockTimestamp`가 없다. 이름은 예약해 두었다.
- Byzantium 이전 receipt의 `root`는 모델에 없다. 모델이 갖게 되면 그런 receipt는 `status` 대신 `root`를 쓴다. 그래서 스키마는 `status`를 필수로 적지 않는다.
- StableNet의 `feePayer`, `fv`, `fr`, `fs`와 `blockAccessListHash`, `slotNumber`는 최상위에 쓴다. 그 밖의 확장 값은 `extensions.<확장 키 이름>`에 쓴다. 지금은 `extensions."stablenet.fee_delegation"`의 `senderTransactionHash`, `feePayerInvalid`뿐이다.
- `feePayer`는 gas를 지불한 계정이다. 선언한 fee payer가 없으면 sender다. 트랜잭션에 fee payer 서명이 없으면(`fv`, `fr`, `fs`가 모두 0) 세 필드를 뺀다.
- `senderTransactionHash`는 sender의 내부 EIP-1559 트랜잭션 hash다. 서명까지 포함한 값이며 sender가 서명한 hash가 아니다.

## 표

| v1 | v2 | 합친 파라미터 | 핵심 |
| --- | --- | --- | --- |
| `rpc.discover` | `rpc.discover` |  |  |
| (표준) | `eth_chainId` |  | 핵심 |
| (표준) | `eth_blockNumber` |  | 핵심 |
| (표준) | `eth_getBlockByNumber` |  | 핵심 |
| (표준) | `eth_getBlockByHash` |  | 핵심 |
| (표준) | `eth_getTransactionByHash` |  | 핵심 |
| (표준) | `eth_getTransactionReceipt` |  | 핵심 |
| (표준) | `net_version` |  | 핵심 |
| (표준) | `web3_clientVersion` |  | 핵심 |
| (표준) | `rpc_modules` |  | 핵심 |
| (표준) | `eth_getBalance` | `[address, block]` |  |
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
| `getBlockCount` | `idx_countBlocks` |  | 보류 |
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
| `getERC20TransfersByToken` | `idx_listERC20Transfers` | `{token 또는 from 또는 to}` |  |
| `getERC20TransfersByAddress` | `idx_listERC20Transfers` | `{token 또는 from 또는 to}` |  |
| `getERC721Transfer` | `idx_getERC721Transfer` |  |  |
| `getERC721TransfersByToken` | `idx_listERC721Transfers` | `{token 또는 from 또는 to}` |  |
| `getERC721TransfersByAddress` | `idx_listERC721Transfers` | `{token 또는 from 또는 to}` |  |
| `getERC721Owner` | `idx_getERC721Owner` |  |  |
| `setContractABI` | `idx_setContractABI` |  |  |
| `getContractABI` | `idx_getContractABI` |  |  |
| `deleteContractABI` | `idx_deleteContractABI` |  |  |
| `listContractABIs` | `idx_listContractABIs` |  | 보류 |
| `decodeLog` | `idx_decodeLog` |  |  |
| `getSetCodeAuthorization` | `idx_getSetCodeAuthorization` |  |  |
| `getSetCodeAuthorizationsByTx` | `idx_listSetCodeAuthorizations` | `{txHash 또는 target 또는 authority}` |  |
| `getSetCodeAuthorizationsByTarget` | `idx_listSetCodeAuthorizations` | `{txHash 또는 target 또는 authority}` |  |
| `getSetCodeAuthorizationsByAuthority` | `idx_listSetCodeAuthorizations` | `{txHash 또는 target 또는 authority}` |  |
| `getAddressSetCodeInfo` | `idx_getSetCodeInfo` |  |  |
| `getSetCodeTransactionsInBlock` | `idx_listSetCodeTransactions` | `{blockNumber?}` |  |
| `getRecentSetCodeTransactions` | `idx_listSetCodeTransactions` | `{blockNumber?}` | 일부 보류 |
| `getSetCodeTransactionCount` | `idx_countSetCodeTransactions` |  | 보류 |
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
| `getAllValidatorsSigningStats` | `wbft_listValidatorSigningStats` |  | 보류 |
| `getValidatorSigningActivity` | `wbft_listValidatorSigningActivity` |  | 보류 |
| `getBlockSigners` | `wbft_getBlockSigners` |  |  |
| `getTotalSupply` | `stablenet_getTotalSupply` |  |  |
| `getActiveMinters` | `stablenet_listActiveMinters` |  |  |
| `getMinterAllowance` | `stablenet_getMinterAllowance` |  |  |
| `getActiveValidators` | `stablenet_listActiveValidators` |  |  |
| `getBlacklistedAddresses` | `stablenet_listBlacklistedAddresses` |  |  |
| `getProposal` | `stablenet_getProposal` |  |  |
| `getProposals` | `stablenet_listProposals` |  | 보류 |
| `getProposalVotes` | `stablenet_listProposalVotes` |  |  |
| `getMintEvents` | `stablenet_listMintEvents` |  | 보류 |
| `getBurnEvents` | `stablenet_listBurnEvents` |  | 보류 |

`eth_getBalance`는 블록 번호, `latest`, `earliest`만 받는다(D36). `/rpc`의 v1 경로에도 둔다. 저장소가 알 수 없는 값은 0이 아니라 오류다.

`idx_listInternalTransactions`는 수집한 호출 프레임에서 답한다. 수집하지 않은 범위는 기존 `-32051` `execution_calls_not_collected`를 쓰고 다른 메시지를 만들지 않는다. 모르는 트랜잭션은 `null`이다.

## 보류한 이름

정해 둔 이름이지만 저장소가 준비될 때까지 만들지 않는다. 해당 묶음의 PR이 커서나 개수를 더하거나 이름을 계속 보류한다.

| v2 | 보류한 이유 |
| --- | --- |
| `idx_countBlocks` | 저장소는 마지막 높이에 1을 더해 답한다. `start_height`가 0보다 크면 틀린다 |
| `idx_countSetCodeTransactions` | 정확한 카운터가 없어 전체를 훑어야 한다 |
| `idx_listContractABIs` | 저장소에 커서와 범위 상한이 없다 |
| `idx_listSetCodeTransactions`의 `blockNumber` 없는 호출 | 위와 같다. 지금은 `blockNumber`가 필수이며 나중에 선택으로 바꾸는 것은 더하기다 |
| `wbft_listValidatorSigningStats` | 위와 같다 |
| `wbft_listValidatorSigningActivity` | 위와 같다 |
| `stablenet_listProposals` | 위와 같다 |
| `stablenet_listMintEvents` | 위와 같다 |
| `stablenet_listBurnEvents` | 위와 같다 |
| `stablenet_getTotalSupply` | 저장한 값은 색인한 mint에서 burn을 뺀 합이다. genesis 공급량이 빠지고 거버넌스 burn은 두 번 빠진다 |
| `stablenet_listActiveValidators` | 저장한 목록은 이벤트로 더해진 `GovValidator`의 거버넌스 member다. 합의 validator 주소가 아니다. `wbft_getEpoch`가 validator를 준다 |
