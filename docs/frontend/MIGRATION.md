# Frontend query migration

`indexer-frontend` has 26 GraphQL documents, frozen in this repository, that do not work against the current schema.
This table gives, for each of them, the document to use instead or the reason there is none.

The list is [known-invalid.txt](../../pkg/app/testdata/frontend/known-invalid.txt).
`TestFrontendMigrationTable` checks that the table has each entry once, that the present errors are the real ones, and that every replacement validates against the served schema.
It does not run the replacements against indexed data, and it says nothing about what the other repository deploys now.

## Before you start

- **Class.** `renamed`: a field has a new name and the same meaning. `changed`: arguments, the shape of the answer or the served fields differ. `not served`: no field has the same meaning; a replacement, if given, is another way that covers part of it.
- **Values.** Values typed `BigInt` (amounts, block numbers, gas, `timestamp`, the counts of bundlers and paymasters) are decimal strings. `userOpCount`, `moduleEventCount` and `totalCount` are `Int` numbers. `timestamp` is in Unix seconds. Gas costs are in wei.
- **Absent values.** An optional address or hash (`paymaster`, `factory`) is `null`, not the zero address.
- **Pages.** `limit` is 10 by default and at most 100. Page with `after` and `pageInfo.endCursor`. `totalCount` of `logs` with a block range is the total in that range, also with `after`. The `totalCount` of account abstraction and module lists is the number of items on the page.
- **Operations.** `success` of an operation is the field `status`. `gasUsed` is the `actualGasUsed` of the event, so `actualGasCost` divided by `gasUsed` is the fee paid per gas. The index of the transaction in its block is not on the operation: read `transaction(hash:) { transactionIndex }`. The fee and gas limit fields of `UserOperation` (`maxFeePerGas`, `callGasLimit` and the others), `callData` and `signature` are not collected: do not select them. `userLogsStartIndex` holds the block log index of the `UserOperationEvent` today, but its name promises the start of a log range, so do not depend on it.
- **Empty answers.** An empty list or `null` can mean that the feature is off or the range is not indexed. It is not proof that nothing happened.
- **Binary.** `depositMintProposals` is served by the StableNet binary (`indexer-stablenet`) only. See [API](../API.md) for the other profiles.

## The 26 documents

"Present error" is what the current schema answers, without the validator's spelling suggestions.

<!-- migration-table -->
| File | Operation | Class | Present error | Asks now | Use instead | Note |
| --- | --- | --- | --- | --- | --- | --- |
| `lib/apollo/queries/aa.ts` | `GetUserOp` | changed | `Cannot query field "userOp" on type "Query".` | `userOp(userOpHash:)` with 15 fields | [user-operation](#user-operation) | `hash` argument. `txIndex`: read `transaction(hash:) { transactionIndex }`. `actualUserOpFeePerGas` is not served: divide `actualGasCost` by `gasUsed`. `logIndex`: see `userLogsStartIndex` above. `null` for an unknown hash. |
| `lib/apollo/queries/aa.ts` | `GetUserOpsBySender` | changed | `Cannot query field "userOpsBySender" on type "Query".` | `userOpsBySender` list with `totalCount` | [user-operations-by-sender](#user-operations-by-sender) | `totalCount` is the number of items on this page, not the total. `actualUserOpFeePerGas` is not served: divide `actualGasCost` by `gasUsed`. Newest first. |
| `lib/apollo/queries/aa.ts` | `GetUserOpsByBundler` | not served | `Cannot query field "userOpsByBundler" on type "Query".` | the operations of one bundler | [user-operations-page](#user-operations-page) | No bundler filter or argument. Another way: read the pages of all operations and keep those with the wanted `bundler`. The cost grows with the history. |
| `lib/apollo/queries/aa.ts` | `GetUserOpsByPaymaster` | not served | `Cannot query field "userOpsByPaymaster" on type "Query".` | the operations of one paymaster | [user-operations-page](#user-operations-page) | No paymaster filter or argument. Another way: read the pages of all operations and keep those with the wanted `paymaster`. The cost grows with the history. |
| `lib/apollo/queries/aa.ts` | `GetUserOpsByTx` | not served | `Cannot query field "userOpsByTx" on type "Query".` | the operations in one transaction | [user-operation-logs-of-transaction](#user-operation-logs-of-transaction) | No query by transaction. Another way: decode the EntryPoint logs of the transaction, or call `userOperation(hash:)` for each hash found there. A log has no timestamp; the section gives the layout of the event. |
| `lib/apollo/queries/aa.ts` | `GetUserOpsByBlock` | not served | `Cannot query field "userOpsByBlock" on type "Query".` | the operations in one block | [user-operation-logs-of-block](#user-operation-logs-of-block) | No query by block. Another way: read the `UserOperationEvent` logs of the block and decode them, or call `userOperation(hash:)` for each hash. A log has no timestamp; the section gives the layout of the event. |
| `lib/apollo/queries/aa.ts` | `GetRecentUserOps` | changed | `Cannot query field "recentUserOps" on type "Query".` | the newest `limit` operations | [recent-user-operations](#recent-user-operations) | Without `sender`, `userOperations` returns the newest first. The list is now under `nodes`. |
| `lib/apollo/queries/aa.ts` | `GetUserOpCount` | renamed | `Cannot query field "userOpCount" on type "Query".` | the number of operations | [user-operation-count](#user-operation-count) | Same count and type (`Int!`). The alias keeps the old result key. |
| `lib/apollo/queries/aa.ts` | `GetBundlerStats` | changed | `Cannot query field "bundlerStats" on type "Query".` | `bundlerStats` with success, failure, gas and last activity | [bundler-stats](#bundler-stats) | Only `address`, `totalOps` and `totalBundles` are served. An address with no operations gives zeros, not `null`. |
| `lib/apollo/queries/aa.ts` | `GetPaymasterStats` | changed | `Cannot query field "paymasterStats" on type "Query".` | `paymasterStats` with success, failure, gas and last activity | [paymaster-stats](#paymaster-stats) | Only `address` and `totalOps` are served. An address with no operations gives zeros, not `null`. |
| `lib/apollo/queries/aa.ts` | `GetAllBundlers` | changed | `Cannot query field "allBundlers" on type "Query".` | all bundlers with statistics | [all-bundlers](#all-bundlers) | Only `address`, `totalOps`, `totalBundles`. Ordered by address, not by activity. `totalCount` is the size of this page. |
| `lib/apollo/queries/aa.ts` | `GetAllPaymasters` | changed | `Cannot query field "allPaymasters" on type "Query".` | all paymasters with statistics | [all-paymasters](#all-paymasters) | Only `address`, `totalOps`. Ordered by address, not by activity. `totalCount` is the size of this page. |
| `lib/apollo/queries/aa.ts` | `GetAccountDeployment` | changed | `Cannot query field "accountDeployment" on type "Query".` | the deployment made by one operation | [account-deployment](#account-deployment) | Read from the operation. `factory` is `null` when the operation deployed no account. The log index of `AccountDeployed` is not served. |
| `lib/apollo/queries/aa.ts` | `GetDeploymentsByFactory` | not served | `Cannot query field "accountDeploymentsByFactory" on type "Query".` | the accounts deployed by one factory | [user-operations-page](#user-operations-page), [smart-accounts-page](#smart-accounts-page) | No factory filter. Another way: page all operations and keep those with the wanted `factory`. They have `paymaster` and `blockNumber`; only `logIndex` is missing. If the accounts are enough, `smartAccounts` is the cheaper list. `factory(address:)` gives only the number of accounts. |
| `lib/apollo/queries/aa.ts` | `GetUserOpRevert` | changed | `Cannot query field "userOpRevert" on type "Query".` | the revert of one operation | [user-operation-revert](#user-operation-revert) | Read from the operation. `revertType` and the log index of the revert event are not served. `revertReason` is raw hex bytes, or `null` when no reason was logged. |
| `lib/apollo/queries/module.ts` | `GetListModuleStats` | changed | `Unknown argument "moduleType" on field "listModuleStats" of type "Query".` | module statistics of one type | [module-stats](#module-stats) | No `moduleType` filter: keep the wanted `moduleType` (`validator`, `executor`, `fallback`, `hook`) on the client, so a page can come out short. `totalCount` is the size of this page. |
| `lib/apollo/queries/module.ts` | `GetModuleEventCount` | changed | `Unknown argument "account" on field "moduleEventCount" of type "Query".`<br>`Unknown argument "moduleType" on field "moduleEventCount" of type "Query".` | the count for an account or a type | [module-count](#module-count), [installed-modules](#installed-modules) | `moduleEventCount` counts all install records. A filtered count is not served: page `installedModules` and count. `account` and `moduleType` can be given together. |
| `lib/graphql/queries/address-indexing.ts` | `GetERC20Transfer` | changed | `Unknown argument "txHash" on field "erc20Transfer" of type "Query".`<br>`Field "erc20Transfer" argument "transactionHash" of type "String!" is required but not provided.` | one transfer by `txHash` | [erc20-transfer](#erc20-transfer) | The argument is `transactionHash`. The fields are unchanged. `value` is a decimal string in token base units. |
| `lib/graphql/queries/address-indexing.ts` | `GetERC721Transfer` | changed | `Unknown argument "txHash" on field "erc721Transfer" of type "Query".`<br>`Field "erc721Transfer" argument "transactionHash" of type "String!" is required but not provided.` | one transfer by `txHash` | [erc721-transfer](#erc721-transfer) | The argument is `transactionHash`. The fields are unchanged. |
| `lib/graphql/queries/rpcProxy.ts` | `RPCProxyMetrics` | renamed | `Cannot query field "averageLatency" on type "RPCProxyMetrics".` | `averageLatency` | [rpc-proxy-metrics](#rpc-proxy-metrics) | `averageLatencyMs` is whole milliseconds, as a decimal string. The alias keeps the old result key. The request counts are those sent to the node, without cache hits. `queueDepth` is always 0. |
| `lib/graphql/queries/system-contracts.ts` | `GetDepositMintProposals` | changed | `Unknown argument "status" on field "depositMintProposals" of type "Query".` | a `status` argument | [deposit-mint-proposals](#deposit-mint-proposals) | StableNet binary only. `status` goes inside `filter`. The fields are unchanged. `depositId` is empty today. |
| `lib/graphql/queries/system-contracts.ts` | `DynamicContractEvents` | not served | `no subscription the server serves` | events of registered contracts, decoded | [contract-log-subscription](#contract-log-subscription), [contract-logs](#contract-logs) | No product connects the contract registration service. Another way: the logs of one contract address. `contract` is `address` and `txHash` is `transactionHash`. The live message has no `decoded`, `contractName`, `eventName` or `timestamp`, and its `data` is raw hex. |
| `lib/graphql/queries/system-contracts.ts` | `RegisterContract` | not served | `Variable "$input" cannot be non-input type "RegisterContractInput!".`<br>`Unknown type "RegisterContractInput".`<br>`Cannot query field "registerContract" on type "Mutation".` | register a contract for event parsing | none | No GraphQL way. To decode logs, JSON-RPC `setContractABI` stores an ABI (scope `admin_abi`). It does not register or track a contract. |
| `lib/graphql/queries/system-contracts.ts` | `UnregisterContract` | not served | `Cannot query field "unregisterContract" on type "Mutation".` | remove a registration | none | No registration exists to remove. JSON-RPC `deleteContractABI` (scope `admin_abi`) removes a stored ABI. |
| `lib/graphql/queries/system-contracts.ts` | `GetRegisteredContracts` | not served | `Cannot query field "registeredContracts" on type "Query".` | the registered contracts | none | No list of registrations. JSON-RPC `listContractABIs` lists only the addresses that have a stored ABI, a different set. |
| `lib/graphql/queries/system-contracts.ts` | `GetRegisteredContract` | not served | `Cannot query field "registeredContract" on type "Query".` | one registered contract | none | No registration data. JSON-RPC `getContractABI` returns a stored ABI with its events, but no name, registration time or block. |
<!-- /migration-table -->

## Replacement documents

Each heading is the id used in the table. The variables are examples: put your own values.

#### user-operation

One operation by its hash.

```graphql
query GetUserOp($hash: String!) {
  userOp: userOperation(hash: $hash) {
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
    gasUsed
    blockHash
    nonce
    userLogsStartIndex
  }
}
```

```json
{"hash": "0x2222222222222222222222222222222222222222222222222222222222222222"}
```

#### user-operations-by-sender

One page of a sender's operations.

```graphql
query GetUserOpsBySender($sender: String!, $limit: Int, $offset: Int) {
  userOpsBySender: userOperationsBySender(sender: $sender, pagination: { limit: $limit, offset: $offset }) {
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
      nonce
      gasUsed
    }
    totalCount
    pageInfo {
      hasNextPage
      endCursor
    }
  }
}
```

```json
{"sender": "0x1111111111111111111111111111111111111111", "limit": 20, "offset": 0}
```

#### user-operations-page

One page of all operations, newest first. Pass `endCursor` back as `after` until `hasNextPage` is false.

```graphql
query UserOperationsPage($limit: Int, $after: String) {
  userOperations(pagination: { limit: $limit, after: $after }) {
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
      factory
    }
    pageInfo {
      hasNextPage
      endCursor
    }
  }
}
```

```json
{"limit": 100}
```

#### user-operation-logs-of-transaction

The logs of one transaction. Keep those whose `address` is an EntryPoint and whose `topics[0]` is `0x49628fd1471006c1482da88028e9ce4dbb080b815c9b0344d39e5a8e6ec1419f`. `from` is the bundler. In `UserOperationEvent`, `topics[1]` is the operation hash, `topics[2]` the sender and `topics[3]` the paymaster (zero when there is none); `data` holds four 32-byte words: `nonce`, `success`, `actualGasCost`, `actualGasUsed`. A log has no timestamp. An unknown hash answers an error `not found`, not `null`.

```graphql
query UserOpLogsByTx($txHash: String!) {
  transaction(hash: $txHash) {
    hash
    blockNumber
    from
    receipt {
      logs {
        address
        topics
        data
        logIndex
      }
    }
  }
}
```

```json
{"txHash": "0x2222222222222222222222222222222222222222222222222222222222222222"}
```

#### user-operation-logs-of-block

The `UserOperationEvent` logs of one block for the two EntryPoints indexed by default. Set both range ends to the block number (1 or more). Add one field per further configured EntryPoint. In `UserOperationEvent`, `topics[1]` is the operation hash, `topics[2]` the sender and `topics[3]` the paymaster (zero when there is none); `data` holds four 32-byte words: `nonce`, `success`, `actualGasCost`, `actualGasUsed`. A log has no timestamp. While a `hasNextPage` is true, ask again with its `endCursor` as `after`.

```graphql
query UserOpLogsByBlock($v06: LogFilter!, $v07: LogFilter!, $after06: String, $after07: String) {
  v06: logs(filter: $v06, pagination: { limit: 100, after: $after06 }) {
    nodes {
      transactionHash
      logIndex
      topics
      data
    }
    pageInfo {
      hasNextPage
      endCursor
    }
  }
  v07: logs(filter: $v07, pagination: { limit: 100, after: $after07 }) {
    nodes {
      transactionHash
      logIndex
      topics
      data
    }
    pageInfo {
      hasNextPage
      endCursor
    }
  }
}
```

```json
{"v06": {"address": "0x5FF137D4b0FDCD49DcA30c7CF57E578a026d2789", "topics": ["0x49628fd1471006c1482da88028e9ce4dbb080b815c9b0344d39e5a8e6ec1419f"], "blockNumberFrom": "100", "blockNumberTo": "100"}, "v07": {"address": "0x0000000071727De22E5E9d8BAf0edAc6f37da032", "topics": ["0x49628fd1471006c1482da88028e9ce4dbb080b815c9b0344d39e5a8e6ec1419f"], "blockNumberFrom": "100", "blockNumberTo": "100"}}
```

#### recent-user-operations

The newest operations.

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

```json
{"limit": 10}
```

#### user-operation-count

The number of operations.

```graphql
query GetUserOpCount {
  userOpCount: userOperationCount
}
```

#### bundler-stats

Counts of one bundler.

```graphql
query GetBundlerStats($address: String!) {
  bundlerStats: bundler(address: $address) {
    address
    totalOps
    totalBundles
  }
}
```

```json
{"address": "0x1111111111111111111111111111111111111111"}
```

#### paymaster-stats

The count of one paymaster.

```graphql
query GetPaymasterStats($address: String!) {
  paymasterStats: paymaster(address: $address) {
    address
    totalOps
  }
}
```

```json
{"address": "0x1111111111111111111111111111111111111111"}
```

#### all-bundlers

One page of bundlers.

```graphql
query GetAllBundlers($limit: Int, $offset: Int) {
  allBundlers: bundlers(pagination: { limit: $limit, offset: $offset }) {
    nodes {
      address
      totalOps
      totalBundles
    }
    totalCount
    pageInfo {
      hasNextPage
      endCursor
    }
  }
}
```

```json
{"limit": 20, "offset": 0}
```

#### all-paymasters

One page of paymasters.

```graphql
query GetAllPaymasters($limit: Int, $offset: Int) {
  allPaymasters: paymasters(pagination: { limit: $limit, offset: $offset }) {
    nodes {
      address
      totalOps
    }
    totalCount
    pageInfo {
      hasNextPage
      endCursor
    }
  }
}
```

```json
{"limit": 20, "offset": 0}
```

#### account-deployment

The deployment fields of one operation.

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

```json
{"hash": "0x2222222222222222222222222222222222222222222222222222222222222222"}
```

#### smart-accounts-page

One page of smart accounts, ordered by address. The creation fields are `null` for an account whose deployment was not indexed.

```graphql
query SmartAccountsPage($limit: Int, $after: String) {
  smartAccounts(pagination: { limit: $limit, after: $after }) {
    nodes {
      sender: address
      factory
      userOpHash: creationOpHash
      txHash: creationTxHash
      timestamp: creationTimestamp
    }
    pageInfo {
      hasNextPage
      endCursor
    }
  }
}
```

```json
{"limit": 100}
```

#### user-operation-revert

The result and revert reason of one operation. A successful one has `success: true`.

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

```json
{"hash": "0x2222222222222222222222222222222222222222222222222222222222222222"}
```

#### module-stats

One page of module statistics, all types.

```graphql
query GetListModuleStats($limit: Int, $offset: Int) {
  listModuleStats(pagination: { limit: $limit, offset: $offset }) {
    nodes {
      module
      moduleType
      totalInstalls
      activeInstalls
    }
    totalCount
    pageInfo {
      hasNextPage
      hasPreviousPage
    }
  }
}
```

```json
{"limit": 20, "offset": 0}
```

#### module-count

All install records, one per account and module. Uninstalls do not lower it.

```graphql
query GetModuleEventCount {
  moduleEventCount
}
```

#### installed-modules

Install records of one account, of one type, or both, to count. With both, a page can hold fewer than `limit` records, or none, while `hasNextPage` is true: go on with `endCursor`.

```graphql
query InstalledModulesPage($account: String, $moduleType: String, $limit: Int, $after: String) {
  installedModules(account: $account, moduleType: $moduleType, pagination: { limit: $limit, after: $after }) {
    nodes {
      account
      module
      moduleType
      active
    }
    pageInfo {
      hasNextPage
      endCursor
    }
  }
}
```

```json
{"account": "0x1111111111111111111111111111111111111111", "limit": 100}
```

#### erc20-transfer

One ERC-20 transfer. `logIndex` is the index of the log in its block.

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

```json
{"txHash": "0x2222222222222222222222222222222222222222222222222222222222222222", "logIndex": 0}
```

#### erc721-transfer

One ERC-721 transfer. `logIndex` is the index of the log in its block.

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

```json
{"txHash": "0x2222222222222222222222222222222222222222222222222222222222222222", "logIndex": 0}
```

#### rpc-proxy-metrics

The proxy counters. The `BigInt` values are decimal strings. The request counts and `activeWorkers` are those the proxy sends to the node; answers from the cache are not among them. `queueDepth` is always 0. See [API](../API.md#rpc-proxy-메트릭).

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

#### deposit-mint-proposals

Deposit mint proposals of a block range. Leave `status` out to get every status. `beneficiary` is the same address as `to`. `timestamp` is `0` when the block of a record is not stored.

```graphql
query GetDepositMintProposals($filter: SystemContractEventFilter!) {
  depositMintProposals(filter: $filter) {
    proposalId
    requester
    beneficiary
    amount
    depositId
    bankReference
    status
    blockNumber
    transactionHash
    timestamp
  }
}
```

```json
{"filter": {"fromBlock": "0", "toBlock": "1000", "status": "VOTING"}}
```

#### contract-log-subscription

New logs of one contract, over `/graphql/ws`. The message has a fixed shape unless `payloadFormat` is set. In the fixed shape, `blockNumber` is a JSON number, not a string. The old `contract` is `address` and the old `txHash` is `transactionHash`. `data` is raw hex and there is no `decoded`: decode it on the client, or read the stored log with [contract-logs](#contract-logs).

```graphql
subscription ContractLogs($filter: LogFilter!) {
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

```json
{"filter": {"address": "0x1111111111111111111111111111111111111111"}}
```

#### contract-logs

Stored logs of one contract. `decoded` is set when the stored ABI of the address decodes the log, or when the event is one the server knows without an ABI. It is `null` otherwise. A range over 10,000 blocks is not refused: its oldest blocks are read and the last block read is in `scannedThrough`. Page with `after`. Logs past `scannedThrough` are read with a later `blockNumberFrom`, not with the cursor.

```graphql
query ContractLogs($filter: LogFilter!, $limit: Int, $after: String) {
  logs(filter: $filter, decode: true, pagination: { limit: $limit, after: $after }) {
    nodes {
      address
      topics
      data
      blockNumber
      transactionHash
      logIndex
      decoded {
        eventName
        params {
          name
          type
          value
        }
      }
    }
    totalCount
    scannedThrough
    pageInfo {
      hasNextPage
      endCursor
    }
  }
}
```

```json
{"filter": {"address": "0x1111111111111111111111111111111111111111", "blockNumberFrom": "1", "blockNumberTo": "1000"}, "limit": 100}
```

## Other client changes

Integrate against the server's linked profile, enabled features and indexed
range. The backend contract is the current runtime schema and
[API reference](../API.md); a separate frontend checkout's state is not inferred
from saved documents in this repository.

### GraphQL fields and collection status

Use runtime introspection and the [schema snapshot](../../pkg/app/testdata/api/graphql-schema.txt).
Account abstraction clients use [the current AA queries](../ACCOUNT_ABSTRACTION.md):

| Client query intent | Backend field |
| --- | --- |
| UserOperation by hash | `userOperation(hash:)` |
| UserOperation list | `userOperations(pagination:, sender:)` |
| Bundler list/detail | `bundlers(pagination:)`, `bundler(address:)` |
| Paymaster list/detail | `paymasters(pagination:)`, `paymaster(address:)` |

Cursor pages retain their documented query/filter and epoch/hash pins. Do not
turn unavailable/uncollected or incomplete coverage into an empty complete
result. Trace, blob, proof and source queries have separate collection contracts.

### Polling and subscriptions

Use the [REST endpoints](../API.md#3-rest) for supported fixed queries. They execute
the same GraphQL resolvers and use the documented ETag/Cache-Control behavior.
Use `/graphql/ws` and the documented subscription protocol for live events;
reconnect and resume/reconcile through durable stream cursors as supported.
Notification streams use their own authentication/settings; they are not an
operator-alert destination. Multi-chain clients use the corresponding chain route.

The server offers only the `graphql-transport-ws` subprotocol. A client that
offers only the old name `graphql-ws` no longer connects.

Without options a `next` message has a fixed shape, whatever the document
selects. A client that wants the selected fields only, with aliases and the
schema's scalar forms (as a query answers them), sends
`{"payloadFormat":"graphql"}` in `connection_init`. Its documents are then
validated against the schema and must select one root field, so fix these first:
arguments the schema does not declare (`replayLast` goes in `variables`), a
`newTransaction` filter variable typed `TransactionFilter` (use
`TransactionSubscriptionFilter`), and `logs` filters with `addresses` or nested
topics (only the plain connection takes them), the `[Hash!]` variable type of
`OnLogsByTopics` (the schema has no such type for it), and at most 32 such
subscriptions per connection. See
[API](../API.md#5-websocket구독알림).

A client with a high message rate that parses WebSocket frames itself may ask for
batches: send `batchIntervalMs` (1..250) and optionally `maxBatchSize` (1..200,
default 200) in the `connection_init` payload. Libraries for the
`graphql-transport-ws` protocol (`graphql-ws` and others) do not understand
arrays, so do not set these fields through them. Nothing changes for a client
that does not ask. Read each text frame as follows:

```js
const data = JSON.parse(event.data)
if (Array.isArray(data)) data.forEach(handleNext) // only "next" messages
else handleControl(data) // connection_ack, pong, error
```

Batching is on only when `connection_ack` has a payload with the two values.
Sequences, resume and errors are as without batching. Details are in
[API](../API.md#메시지-묶음-전달).

### Limits a client can hit

The server refuses oversized or expensive requests instead of running them. Values are in [CONFIG](../CONFIG.md); the table of codes is in [API](../API.md#요청-상한과-오류-코드).

- **GraphQL complexity.** A page field without `limit` (or with `limit` of 0 or less) is charged its default page (10; 20 for `tokens`, `tokenHolders` and `reorgs`; 100 for `dynamicContractEvents`; `executionCalls` has a default of 50 rows but is charged at least 128 for its coverage entries). A default given on the operation variable (`$p: PaginationInput = {limit: 100}`) counts when the request omits the variable. A query that was close to `max_complexity` may now return `QUERY_TOO_COMPLEX` (HTTP 200, `errors[0].extensions.code`). Send an explicit small `limit`, or split the query.
- **List offset.** `offset` above `api.max_offset` (default 10,000) is refused before the store is read: GraphQL answers `OFFSET_TOO_LARGE` (HTTP 200, `errors[0].extensions` has `offset` and `limit`), JSON-RPC `-32602` (`error.data.code` is `OFFSET_TOO_LARGE`), REST `/v1` HTTP 400. It applies to every list field, including `blocks`, `reorgs` and the chain extensions, whether `offset` is a literal, a variable or inside a `pagination` variable. An `offset` equal to the limit is served. Page deeper with `after` and `pageInfo.endCursor` (JSON-RPC `nextCursor`), or narrow the block range (`numberFrom`/`numberTo`). The 22 `offset` uses in the frozen documents take their values from variables, so `TestFrontendDocuments` is unaffected; a client with a page-number control must switch to cursors or stop at page `10000 / limit`.
- **Execution time.** A query that runs longer than `api.graphql.max_execution_time` (default 12s) gets no data and one error with `extensions.code: QUERY_TIMEOUT` and `extensions.limit` (HTTP 200; REST `/v1` HTTP 503). Retry later, or ask for less in one request.
- **Statistic queries.** Only `api.max_concurrent_statistics` (default 2) queries that read a block range or the whole chain run at once per chain; a page that loads several such panels may see some refused after a 5s wait. GraphQL gives no data and one error with `extensions.code: RETRY_LATER` and `extensions.retryAfterMs`, REST `/v1` HTTP 503 with `Retry-After`, JSON-RPC `-32062`. Retry after the given time. Selecting several statistic fields in one operation uses one slot, so one query is better than several parallel ones. The fields are listed in [API](../API.md#통계-query의-동시-실행).
- **GraphQL body.** A request body over 1 MiB gets HTTP 413 and `REQUEST_TOO_LARGE`. Send large values as variables of reasonable size or split the request.
- **`eth_getLogs` and filters.** A range over 10,000 blocks, or more than 10,000 rows, returns JSON-RPC error `-32060`. A missing `fromBlock` means block 0 and fails on a chain past 10,000 blocks, so always pass a range, and page through history in windows of at most 10,000 blocks. `toBlock` of `0x0` or `earliest` means the latest block. `eth_newFilter`, `eth_newBlockFilter` and `eth_newPendingTransactionFilter` return `-32060` while the server holds 4,096 filters, or while your client address holds 64 (`api.jsonrpc.max_filters_per_client`); uninstall filters you no longer poll. A filter with more than 4 topic positions, more than 1,000 values in a position or more than 1,000 addresses is refused with `-32602`, also by `eth_getLogs`.
- **Search.** The `search` field cuts a `limit` over 100 to 100 (0 or less gives the default 10).
- **Token lists.** `tokens`, `tokenHolders` and `searchTokens` no longer return everything for `limit: 0` (or less): they return the default page, and a `limit` over 100 is cut to 100. `tokens` and `tokenHolders` page with `after` or `offset`; `searchTokens` has neither, so narrow the `query` instead.
- **Log filters.** `eth_getFilterChanges` is not range-capped by this change; only `eth_getLogs` and `eth_getFilterLogs` are. A `fromBlock` after `toBlock` is the error `-32000` "invalid block range params" (also from `eth_newFilter`), as on go-ethereum. An empty chain and the genesis `blockHash` return an empty list.
- **JSON-RPC batches.** A batch of N items costs N rate-limit tokens. If the bucket cannot pay, nothing runs and the server answers HTTP 429 with `Retry-After: 1` and error `-32005`. Retry later or send smaller batches.
- **Notification stream.** The stream ignores client messages and closes the connection (1009) on one over 4 KiB.

### Validate a client change

Compare each document/variable shape with runtime introspection before deploying.
The repository's `TestFrontendDocuments` checks the frozen GraphQL documents in
[pkg/app/testdata/frontend](../../pkg/app/testdata/frontend/) against the backend
schema and its explicit known-invalid list. This is fixture compatibility,
not a statement that another repository is currently deployed or fixed.
Run that focused check when changing API/client contracts; docs-only maintenance
does not require starting the server or rerunning runtime tests.

Keep secrets out of URL/query/log output, respect API limits, and distinguish
service health from indexing progress. Frontend implementation/deployment in
another project is [deferred work](../analysis/open-items.md#ext-03).
