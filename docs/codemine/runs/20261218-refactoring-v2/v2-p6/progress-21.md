# P6-21 프런트엔드 문서 26건 분류

## 결론

26건을 모두 분류했다. 이름만 바뀐 것이 4건, 모양이 다른 것이 17건, 서버가 제공한 적 없는 것이 5건이다.

별칭은 더하지 않았다(D27). 코드, 테스트 데이터, 스냅샷도 바꾸지 않았다. 대체 문서 22개는 지금 스키마 검증을 22개 모두 통과했다.

확인하는 중에 서버 쪽 문제 몇 가지를 찾았다. 이번 작업에서는 고치지 않았고 [서버에서 발견한 문제](#서버에서-발견한-문제)에 적었다.

## 무엇을 확인했는가

- **대상:** `known-invalid.txt`의 26건과 `documents.json`의 원문이다.
- **실패 원인:** 임시 테스트로 26건의 검증 오류를 다시 뽑았다. 구독 1건은 서버가 구독 이름을 알아보는지로 판단한다.
- **대체 문서:** `TestFrontendDocuments`와 같은 방법(`Handler.Validate`)으로 검증했다. RPC proxy를 연결한 단일 체인 스키마이고, 테스트 바이너리에는 StableNet 확장이 들어 있다.
- **동작:** 일부는 저장소에 값을 넣고 실행했다. 대상은 deposit mint 제안, UserOperation 목록, JSON-RPC ABI 메서드다.
- **이력:** `git log -S`, `git log -G`, 당시 커밋의 `git grep`으로 서버가 예전에 제공했는지 확인했다.

## 분류 기준

- **a (이름만):** 문서가 요청한 값이 모두 같은 뜻으로 있다. 이름을 바꾸거나 GraphQL 별칭(`옛이름: 새이름`)을 쓰면 응답 모양까지 같다.
- **b (모양이 다름):** 비슷한 데이터는 있다. 그러나 필드가 빠지거나, 인자 위치나 반환 타입이 다르거나, 여러 번 조회해서 조합해야 한다.
- **c (제공한 적 없음):** 서버가 그 조작을 서비스한 기록을 이력에서 찾지 못했다.

## 분류 표

파일 경로는 `aa.ts`와 `module.ts`가 `lib/apollo/queries/` 아래이고, 나머지는 `lib/graphql/queries/` 아래다.

| # | 파일과 문서 | 분류 | 실패하는 것 | 대체 |
| --- | --- | --- | --- | --- |
| 1 | `aa.ts` `GetUserOp` | b | 필드 `userOp(userOpHash:)`가 없다. `txIndex`, `logIndex`, `actualUserOpFeePerGas`는 대응 필드가 없다. | [GetUserOp](#getuserop) |
| 2 | `aa.ts` `GetUserOpsBySender` | b | 필드 `userOpsBySender`가 없다. `actualUserOpFeePerGas`가 없다. `totalCount`의 뜻이 다르다. | [GetUserOpsBySender](#getuseropsbysender) |
| 3 | `aa.ts` `GetUserOpsByBundler` | b | 필드 `userOpsByBundler(bundler:)`가 없다. bundler로 거르는 조회가 없다. | [우회 조회](#getuseropsbybundler) |
| 4 | `aa.ts` `GetUserOpsByPaymaster` | b | 필드 `userOpsByPaymaster(paymaster:)`가 없다. paymaster로 거르는 조회가 없다. | [우회 조회](#getuseropsbypaymaster) |
| 5 | `aa.ts` `GetUserOpsByTx` | b | 필드 `userOpsByTx(txHash:)`가 없다. | [우회 조회](#getuseropsbytx) |
| 6 | `aa.ts` `GetUserOpsByBlock` | b | 필드 `userOpsByBlock(blockNumber:)`가 없다. | [우회 조회](#getuseropsbyblock) |
| 7 | `aa.ts` `GetRecentUserOps` | b | 필드 `recentUserOps(limit:)`가 없다. 새 조회는 목록이 아니라 `nodes`를 가진 객체를 돌려준다. | [GetRecentUserOps](#getrecentuserops) |
| 8 | `aa.ts` `GetUserOpCount` | a | 필드 `userOpCount`가 없다. | `userOperationCount` ([쿼리](#getuseropcount)) |
| 9 | `aa.ts` `GetBundlerStats` | b | 필드 `bundlerStats(bundler:)`가 없다. `successfulOps`, `failedOps`, `totalGasSponsored`, `lastActivityBlock`, `lastActivityTime`이 없다. | [GetBundlerStats](#getbundlerstats) |
| 10 | `aa.ts` `GetPaymasterStats` | b | 필드 `paymasterStats(paymaster:)`가 없다. 빠진 값은 위와 같다. | [GetPaymasterStats](#getpaymasterstats) |
| 11 | `aa.ts` `GetAllBundlers` | b | 필드 `allBundlers`가 없다. 노드에 위의 통계 5개가 없다. | [GetAllBundlers](#getallbundlers) |
| 12 | `aa.ts` `GetAllPaymasters` | b | 필드 `allPaymasters`가 없다. 노드에 위의 통계 5개가 없다. | [GetAllPaymasters](#getallpaymasters) |
| 13 | `aa.ts` `GetAccountDeployment` | b | 필드 `accountDeployment(userOpHash:)`가 없다. `logIndex`가 없다. | [GetAccountDeployment](#getaccountdeployment) |
| 14 | `aa.ts` `GetDeploymentsByFactory` | b | 필드 `accountDeploymentsByFactory(factory:)`가 없다. factory로 거르는 목록이 없다. | [GetDeploymentsByFactory](#getdeploymentsbyfactory) |
| 15 | `aa.ts` `GetUserOpRevert` | b | 필드 `userOpRevert(userOpHash:)`가 없다. `revertType`, `logIndex`가 없다. | [GetUserOpRevert](#getuseroprevert) |
| 16 | `module.ts` `GetListModuleStats` | b | `listModuleStats`의 인자 `moduleType`이 없다. | [GetListModuleStats](#getlistmodulestats) |
| 17 | `module.ts` `GetModuleEventCount` | b | `moduleEventCount`의 인자 `account`, `moduleType`이 없다. | [GetModuleEventCount](#getmoduleeventcount) |
| 18 | `address-indexing.ts` `GetERC20Transfer` | a | `erc20Transfer`의 인자 `txHash`가 없다. 필수 인자 `transactionHash`가 빠졌다. | [GetERC20Transfer](#geterc20transfer) |
| 19 | `address-indexing.ts` `GetERC721Transfer` | a | `erc721Transfer`의 인자 `txHash`가 없다. 필수 인자 `transactionHash`가 빠졌다. | [GetERC721Transfer](#geterc721transfer) |
| 20 | `rpcProxy.ts` `RPCProxyMetrics` | a | `RPCProxyMetrics.averageLatency`가 없다. | `averageLatencyMs` ([쿼리](#rpcproxymetrics)) |
| 21 | `system-contracts.ts` `GetDepositMintProposals` | b | `depositMintProposals`의 인자 `status`가 없다. `requester`, `beneficiary`, `bankReference` 필드가 없다. | [GetDepositMintProposals](#getdepositmintproposals) |
| 22 | `system-contracts.ts` `RegisterContract` | c | mutation `registerContract`와 타입 `RegisterContractInput`이 없다. | [JSON-RPC `setContractABI`, 일부만 대체](#동적-컨트랙트-5건) |
| 23 | `system-contracts.ts` `UnregisterContract` | c | mutation `unregisterContract`가 없다. | [JSON-RPC `deleteContractABI`, 일부만 대체](#동적-컨트랙트-5건) |
| 24 | `system-contracts.ts` `GetRegisteredContracts` | c | 필드 `registeredContracts`가 없다. | [JSON-RPC `listContractABIs`, 일부만 대체](#동적-컨트랙트-5건) |
| 25 | `system-contracts.ts` `GetRegisteredContract` | c | 필드 `registeredContract`가 없다. | [JSON-RPC `getContractABI`, 일부만 대체](#동적-컨트랙트-5건) |
| 26 | `system-contracts.ts` `DynamicContractEvents` | c | 서버가 아는 구독 이름이 아니다. | [`logs` 구독, 일부만 대체](#dynamiccontractevents) |

## 이력

| 대상 | 이력에서 확인한 것 |
| --- | --- |
| 1~10, 13~15 (`userOp` 계열, `bundlerStats`, `paymasterStats` 등) | `d394dbf0`(2026-03-09)에서 제공했다. `6f408a66`(2026-04-05)에서 지금 이름과 타입으로 바뀌었다. |
| 11, 12 (`allBundlers`, `allPaymasters`) | `08b23416`(2026-03-31)에서 제공했고 `6f408a66`에서 없어졌다. |
| 16, 17의 인자 | 모듈 조회를 더한 `572d322c`에도 `moduleType`, `account` 인자가 없다. 그런 인자를 제공한 기록은 찾지 못했다. |
| 18, 19의 `txHash` | `668793ea`(2025-11-26)의 스키마는 `txHash`였다. `2112b8a8`(2025-11-27)에서 `transactionHash`로 바뀌었다. |
| 20의 `averageLatency` | 서비스한 스키마에서는 찾지 못했다. 서비스에 쓰지 않던 `schema.graphql` 파일에만 있었다. |
| 21의 `status` 인자와 필드 3개 | 인자는 처음부터 `filter` 하나였다. 서비스한 타입에 `requester`, `beneficiary`, `bankReference`가 있었던 기록은 찾지 못했다. |
| 22~25 | 스키마 코드는 `e25d5659`(2026-02-08)부터 있다. 등록 서비스를 넘길 때만 붙는데, 그 서비스를 만들어 넘기는 프로세스는 이력에서 찾지 못했다. |
| 26 | `schema.graphql` 파일에만 있었다. WebSocket 서버가 이 구독을 처리한 기록은 찾지 못했다. |

`known-invalid.txt`의 주석은 앞의 22건이 `2c0daafa^` 스키마에서도 같은 이유로 실패했다고 적는다. 이번에 26건 전체를 그 스키마로 다시 돌리지는 않았다.

## 대체 문서

아래 문서는 모두 스키마 검증을 통과했다. 가능한 곳은 GraphQL 별칭으로 옛 이름을 남겼다. 그래도 목록 조회의 변수는 `$offset`에서 `$after`(커서)로 바꾼 곳이 있다. 커서 목록은 `pagination`에 `offset`도 받는다. 예외는 `sender` 없는 `userOperations`다.

UserOperation 조회의 값이 차려면 `aa.erc4337` 기능이 색인한 데이터가 있어야 한다.

### GetUserOp

```graphql
query GetUserOp($hash: String!) {
  userOperation(hash: $hash) {
    userOpHash: hash
    txHash: transactionHash
    blockNumber
    blockHash
    sender
    paymaster
    nonce
    success: status
    actualGasCost
    gasUsed
    bundler
    entryPoint
    timestamp
  }
}
```

`txIndex`는 `transaction(hash:) { transactionIndex }`로 따로 읽는다. `actualUserOpFeePerGas`는 `actualGasCost / gasUsed`로 계산할 수 있다고 본다. EntryPoint 구현과 대조하지는 않았다. `logIndex` 자리에 `userLogsStartIndex`를 넣지 않는다. 지금 코드는 `UserOperationEvent` 로그의 위치를 담지만, 필드 이름이 약속하는 값이 아니다.

### GetUserOpsBySender

```graphql
query GetUserOpsBySender($sender: String!, $limit: Int, $after: String) {
  userOpsBySender: userOperationsBySender(sender: $sender, pagination: { limit: $limit, after: $after }) {
    nodes {
      userOpHash: hash
      txHash: transactionHash
      blockNumber
      sender
      paymaster
      nonce
      success: status
      actualGasCost
      gasUsed
      bundler
      entryPoint
      timestamp
    }
    pageInfo { hasNextPage endCursor }
  }
}
```

`totalCount`는 빼야 한다. 문서 검증은 통과하지만 전체 개수가 아니라 이번 페이지의 개수다. 3건을 넣고 `limit: 2`로 조회하면 2가 나온다.

### GetUserOpsByBundler

같은 조회는 없다. 우회하려면 bundler가 보낸 트랜잭션을 읽고, 트랜잭션마다 [영수증 로그](#getuseropsbytx)를 읽는다.

```graphql
query BundlerTransactions($bundler: String!, $limit: Int, $after: String) {
  transactionsByAddress(address: $bundler, pagination: { limit: $limit, after: $after }) {
    nodes { hash from to blockNumber }
    pageInfo { hasNextPage endCursor }
  }
}
```

`from`이 bundler인 것만 남긴다. `address.index` 기능이 필요하다. 요청 수가 트랜잭션 수만큼 늘어난다. 서버 저장소에는 `GetUserOpsByBundler`가 있지만 GraphQL에는 없다.

### GetUserOpsByPaymaster

같은 조회는 없다. `UserOperationEvent` 로그의 네 번째 topic이 paymaster다. EntryPoint 주소와 32바이트로 채운 paymaster 주소로 로그를 거른다.

```graphql
query PaymasterLogs($filter: LogFilter!, $limit: Int, $offset: Int) {
  logs(filter: $filter, pagination: { limit: $limit, offset: $offset }) {
    nodes { address topics transactionHash blockNumber logIndex }
    pageInfo { hasNextPage }
  }
}
```

`$filter`는 `{ address: <EntryPoint>, topics: [<paymaster 32바이트>] }`이다. GraphQL `logs`의 `topics`는 `eth_getLogs`와 다르게 위치를 보지 않는다. 그래서 받은 뒤에 `topics[0]`이 `0x49628fd1471006c1482da88028e9ce4dbb080b815c9b0344d39e5a8e6ec1419f`(`UserOperationEvent`)이고 `topics[3]`이 paymaster인지 다시 거른다. `topics[1]`이 UserOp 해시다. 해시마다 [GetUserOp](#getuserop)를 부른다. EntryPoint가 여러 개면 주소마다 반복한다.

범위 없이 조회하면 오래된 것부터 나온다. 블록 범위를 주면 10,000블록까지만 읽는다. 이 조회는 검증만 했고 로그를 넣어 실행하지는 않았다.

### GetUserOpsByTx

```graphql
query ReceiptLogs($txHash: String!) {
  receipt(transactionHash: $txHash) {
    transactionHash
    blockNumber
    logs { address topics data logIndex }
  }
}
```

로그 중 `topics[0]`이 위의 `UserOperationEvent` 값이고 `address`가 EntryPoint인 것을 남긴다. `topics[1]`로 [GetUserOp](#getuserop)를 부른다.

### GetUserOpsByBlock

```graphql
query BlockReceiptLogs($blockNumber: String!) {
  receiptsByBlock(blockNumber: $blockNumber) {
    transactionHash
    logs { address topics data logIndex }
  }
}
```

거르는 방법은 위와 같다.

### GetRecentUserOps

```graphql
query GetRecentUserOps($limit: Int) {
  recentUserOps: userOperations(pagination: { limit: $limit }) {
    nodes {
      userOpHash: hash
      txHash: transactionHash
      blockNumber
      sender
      paymaster
      success: status
      actualGasCost
      bundler
      entryPoint
      timestamp
    }
  }
}
```

`data.recentUserOps.nodes`를 읽는다. 최근 것부터 나온다. 이 조회는 커서가 없고 `offset`도 제대로 동작하지 않는다. `limit`만 쓴다.

### GetUserOpCount

```graphql
query GetUserOpCount {
  userOpCount: userOperationCount
}
```

### GetBundlerStats

```graphql
query GetBundlerStats($address: String!) {
  bundlerStats: bundler(address: $address) {
    address
    totalOps
    totalBundles
  }
}
```

`totalBundles`는 새로 생긴 값이다. 모르는 주소는 `null`이 아니라 0으로 채운 객체가 온다.

### GetPaymasterStats

```graphql
query GetPaymasterStats($address: String!) {
  paymasterStats: paymaster(address: $address) {
    address
    totalOps
  }
}
```

### GetAllBundlers

```graphql
query GetAllBundlers($limit: Int, $after: String) {
  allBundlers: bundlers(pagination: { limit: $limit, after: $after }) {
    nodes { address totalOps totalBundles }
    pageInfo { hasNextPage endCursor }
  }
}
```

`totalCount`는 이번 페이지의 개수라서 뺐다. 다음 쪽은 `pageInfo`로 넘긴다.

### GetAllPaymasters

```graphql
query GetAllPaymasters($limit: Int, $after: String) {
  allPaymasters: paymasters(pagination: { limit: $limit, after: $after }) {
    nodes { address totalOps }
    pageInfo { hasNextPage endCursor }
  }
}
```

### GetAccountDeployment

```graphql
query GetAccountDeployment($hash: String!) {
  accountDeployment: userOperation(hash: $hash) {
    userOpHash: hash
    sender
    factory
    paymaster
    txHash: transactionHash
    blockNumber
    timestamp
  }
}
```

`factory`가 `null`이면 그 UserOp는 계정을 만들지 않았다.

### GetDeploymentsByFactory

factory로 거르는 목록은 없다. 스마트 계정 목록을 끝까지 읽고 `factory`로 거른다.

```graphql
query GetDeploymentsByFactory($limit: Int, $after: String) {
  smartAccounts(pagination: { limit: $limit, after: $after }) {
    nodes {
      sender: address
      factory
      userOpHash: creationOpHash
      txHash: creationTxHash
      timestamp: creationTimestamp
    }
    pageInfo { hasNextPage endCursor }
  }
}
```

`factory`가 있는 노드가 배포 기록이다. `paymaster`와 `blockNumber`는 `userOperation(hash: <userOpHash>)`로 읽는다. 계정 수만 필요하면 `factory(address:) { totalAccounts }`를 쓴다.

### GetUserOpRevert

```graphql
query GetUserOpRevert($hash: String!) {
  userOpRevert: userOperation(hash: $hash) {
    userOpHash: hash
    sender
    nonce
    success: status
    revertReason
    txHash: transactionHash
    blockNumber
    timestamp
  }
}
```

`success`가 `false`이면 실패한 것이다. 이유는 `revertReason`이다. 값이 없으면 `null`이다.

### GetListModuleStats

```graphql
query GetListModuleStats($limit: Int, $after: String) {
  listModuleStats(pagination: { limit: $limit, after: $after }) {
    nodes { module moduleType totalInstalls activeInstalls }
    pageInfo { hasNextPage hasPreviousPage endCursor }
  }
}
```

`moduleType`은 받은 노드에서 거른다. 값은 `validator`, `executor`, `fallback`, `hook`, `unknown`이다. 한 쪽을 거르면 결과가 `limit`보다 적을 수 있다.

### GetModuleEventCount

`moduleEventCount`는 인자 없이 전체 개수만 준다. 계정이나 종류별 개수는 설치 기록을 끝까지 읽어 센다.

```graphql
query GetModuleEventCount($account: String, $moduleType: String, $limit: Int, $after: String) {
  installedModules(account: $account, moduleType: $moduleType, pagination: { limit: $limit, after: $after }) {
    nodes { account module moduleType active }
    pageInfo { hasNextPage endCursor }
  }
}
```

`account`를 주면 서버는 `moduleType`을 무시한다. 종류는 받은 노드에서 거른다. `account`와 `moduleType`을 모두 주지 않으면 최근 기록 한 쪽만 오고 커서가 없다. `totalCount`는 이번 페이지의 개수라서 쓰지 않는다.

### GetERC20Transfer

```graphql
query GetERC20Transfer($txHash: String!, $logIndex: Int!) {
  erc20Transfer(transactionHash: $txHash, logIndex: $logIndex) {
    transactionHash
    logIndex
    contractAddress
    from
    to
    value
    blockNumber
  }
}
```

변수는 그대로다.

### GetERC721Transfer

```graphql
query GetERC721Transfer($txHash: String!, $logIndex: Int!) {
  erc721Transfer(transactionHash: $txHash, logIndex: $logIndex) {
    transactionHash
    logIndex
    contractAddress
    from
    to
    tokenId
    blockNumber
  }
}
```

### RPCProxyMetrics

```graphql
query RPCProxyMetrics {
  rpcProxyMetrics {
    totalRequests
    successfulRequests
    failedRequests
    cacheHits
    cacheMisses
    averageLatency: averageLatencyMs
    queueDepth
    activeWorkers
    circuitState
  }
}
```

값은 밀리초를 담은 문자열이다. RPC proxy가 없는 스키마(멀티체인의 체인별 GraphQL)에는 `rpcProxyMetrics` 자체가 없다.

### GetDepositMintProposals

```graphql
query GetDepositMintProposals($filter: SystemContractEventFilter!) {
  depositMintProposals(filter: $filter) {
    proposalId
    amount
    depositId
    status
    blockNumber
    transactionHash
    timestamp
  }
}
```

StableNet 바이너리에만 있는 조회다. 변수는 다음처럼 보낸다.

```json
{"filter": {"fromBlock": "0", "toBlock": "10000", "status": "VOTING"}}
```

세 값을 모두 넣어야 한다. 값을 넣고 실행해 보니 `status`를 빼면 빈 목록이 오고, 블록 범위를 빼도 빈 목록이 온다. `to` 필드는 선택하지 않는다. 스키마에는 있지만 결과가 1건 이상이면 오류가 난다.

`requester`, `beneficiary`, `bankReference`는 저장은 되지만 GraphQL로 읽을 수 없다.

### 동적 컨트랙트 5건

GraphQL 대체는 1~4번에 없다. JSON-RPC의 ABI 메서드가 일부를 대신한다. 파라미터는 객체 하나를 담은 배열이다.

| 문서 | JSON-RPC | 다른 점 |
| --- | --- | --- |
| `RegisterContract` | `setContractABI` `[{"address", "name", "abi"}]` | ABI만 저장한다. 이벤트 수집을 시작하지 않고 `blockNumber`를 받지 않는다. `admin_abi` 스코프의 API 키가 필요하다. |
| `UnregisterContract` | `deleteContractABI` `[{"address"}]` | ABI만 지운다. 키가 필요하다. |
| `GetRegisteredContracts` | `listContractABIs` | 주소 목록과 개수만 준다. |
| `GetRegisteredContract` | `getContractABI` `[{"address"}]` | `address`, `abi`, `events`, `methods`를 준다. `name`, `isVerified`, `registeredAt`은 없다. |

`listContractABIs`는 실행했다. `setContractABI`와 `deleteContractABI`는 키 없이 부르면 거절되는 것까지 확인했다. 키를 넣은 성공 응답은 확인하지 않았다.

### DynamicContractEvents

컨트랙트 주소의 원시 로그를 구독해 frontend에서 해석한다.

```graphql
subscription DynamicContractEvents($filter: LogFilter!) {
  logs(filter: $filter) {
    address
    topics
    data
    blockNumber
    transactionHash
    logIndex
  }
}
```

`contract`는 `filter.address`로 옮긴다. `eventNames`는 이름이 아니라 topic0 해시로 바꿔 `filter.topics`에 넣는다. 구독에서는 `topics`가 위치를 본다. `contractName`, `eventName`, `timestamp`는 없다. WebSocket 서버는 구독 문서를 스키마로 검증하지 않고 이름과 변수만 읽는다. 로그 페이로드의 `blockNumber`는 스키마의 `String`과 달리 숫자로 온다(코드로 확인). 구독을 실제로 연결해 보지는 않았다.

## 서버에서 발견한 문제

이번 작업의 범위 밖이라 고치지 않았다. 고칠지는 따로 정해야 한다.

| 문제 | 확인 방법 |
| --- | --- |
| `DepositMintProposal.to`는 non-null인데 resolver가 `to` 값을 만들지 않는다(`beneficiary`라는 키로 만든다). 결과가 있으면 `Cannot return null` 오류가 난다. | 실행 |
| `depositMintProposals`에서 `status`를 빼면 `NONE` 상태만 찾는다. 색인한 제안은 `VOTING`이라 빈 목록이 된다. | 실행과 코드 |
| 같은 조회에서 `toBlock`을 빼면 0으로 읽는다. | 실행과 코드 |
| `sender` 없는 `userOperations`는 `limit`개만 읽은 뒤 `offset`을 적용한다. `limit: 2, offset: 2`는 3건이 있어도 빈 목록이다. | 실행 |
| UserOperation, bundler, paymaster, 모듈 목록의 `totalCount`는 전체가 아니라 페이지의 개수다. | 일부 실행, 나머지는 코드 |
| GraphQL `logs`의 `topics`는 위치를 무시하고 하나라도 같으면 고른다. 구독의 `logs`와 뜻이 다르다. | 코드 |

## `docs/FRONTEND_MIGRATION.md`

틀린 문장은 찾지 못했다. 그래서 고치지 않았다. 빠진 것은 다음과 같다.

- 26건 가운데 AA 조회의 이름 몇 개만 표에 있다. 나머지 문서는 안내가 없다.
- `sender` 없는 `userOperations`는 커서가 없고 `offset`이 제대로 동작하지 않는다는 말이 없다.
- 목록의 `totalCount`가 페이지 개수라는 말이 없다.
- 동적 컨트랙트 등록이 제공되지 않는다는 말이 없다.

관련해서 두 가지가 더 있다.

- `known-invalid.txt`의 주석은 `FRONTEND_MIGRATION.md`가 각 문서를 고치는 법을 알려 준다고 적는다. 지금 문서는 그렇지 않다. 테스트 데이터는 바꾸지 않기로 해서 그대로 뒀다.
- `docs/ACCOUNT_ABSTRACTION.md`의 "Connections also expose `totalCount`"는 전체 개수로 읽힐 수 있다.

예전 안내문(`b16b5d47`의 `FRONTEND_MIGRATION.md`)에 비슷한 분류가 있었고 `208ff6be`에서 줄었다. Phase 8에서 이 글을 되살려 쓰면 안 된다. 계정별 개수를 `installedModules { totalCount }`로 읽으라는 안내와 `to`를 선택하는 쿼리가 지금은 틀렸다.

## 확인하지 않은 것

- indexer-frontend의 현재 소스. `documents.json`에 저장된 문서만 봤다.
- frontend가 응답 값을 어떻게 쓰는지. 타입(문자열과 숫자), 시각 형식, `moduleType`의 대소문자가 맞는지 모른다.
- 실제 노드나 배포된 서버에 대한 호출.
- 영수증 로그와 paymaster 로그를 넣은 우회 조회의 실행 결과.
- `logs` 구독의 연결과 전달.
- 별칭으로 응답 키를 맞춘 뒤의 frontend 타입 생성(codegen).
- Phase 8의 마이그레이션 표. 이 글은 분류까지다.
