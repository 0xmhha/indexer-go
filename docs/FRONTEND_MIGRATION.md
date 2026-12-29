# Frontend integration

Integrate against the server's linked profile, enabled features and indexed
range. The backend contract is the current runtime schema and
[API reference](API.md); a separate frontend checkout's state is not inferred
from saved documents in this repository.

## GraphQL fields and collection status

Use runtime introspection and the [schema snapshot](../pkg/app/testdata/api/graphql-schema.txt).
Account abstraction clients use [the current AA queries](ACCOUNT_ABSTRACTION.md):

| Client query intent | Backend field |
| --- | --- |
| UserOperation by hash | `userOperation(hash:)` |
| UserOperation list | `userOperations(pagination:, sender:)` |
| Bundler list/detail | `bundlers(pagination:)`, `bundler(address:)` |
| Paymaster list/detail | `paymasters(pagination:)`, `paymaster(address:)` |

Cursor pages retain their documented query/filter and epoch/hash pins. Do not
turn unavailable/uncollected or incomplete coverage into an empty complete
result. Trace, blob, proof and source queries have separate collection contracts.

## Polling and subscriptions

Use the [REST endpoints](API.md#3-rest) for supported fixed queries. They execute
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
[API](API.md#5-websocket구독알림).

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
[API](API.md#메시지-묶음-전달).

## Limits a client can hit

The server refuses oversized or expensive requests instead of running them. Values are in [CONFIG](CONFIG.md); the table of codes is in [API](API.md#요청-상한과-오류-코드).

- **GraphQL complexity.** A page field without `limit` (or with `limit` of 0 or less) is charged its default page (10; 20 for `tokens`, `tokenHolders` and `reorgs`; 100 for `dynamicContractEvents`; `executionCalls` has a default of 50 rows but is charged at least 128 for its coverage entries). A default given on the operation variable (`$p: PaginationInput = {limit: 100}`) counts when the request omits the variable. A query that was close to `max_complexity` may now return `QUERY_TOO_COMPLEX` (HTTP 200, `errors[0].extensions.code`). Send an explicit small `limit`, or split the query.
- **List offset.** `offset` above `api.max_offset` (default 10,000) is refused before the store is read: GraphQL answers `OFFSET_TOO_LARGE` (HTTP 200, `errors[0].extensions` has `offset` and `limit`), JSON-RPC `-32602` (`error.data.code` is `OFFSET_TOO_LARGE`), REST `/v1` HTTP 400. It applies to every list field, including `blocks`, `reorgs` and the chain extensions, whether `offset` is a literal, a variable or inside a `pagination` variable. An `offset` equal to the limit is served. Page deeper with `after` and `pageInfo.endCursor` (JSON-RPC `nextCursor`), or narrow the block range (`numberFrom`/`numberTo`). The 22 `offset` uses in the frozen documents take their values from variables, so `TestFrontendDocuments` is unaffected; a client with a page-number control must switch to cursors or stop at page `10000 / limit`.
- **Execution time.** A query that runs longer than `api.graphql.max_execution_time` (default 12s) gets no data and one error with `extensions.code: QUERY_TIMEOUT` and `extensions.limit` (HTTP 200; REST `/v1` HTTP 503). Retry later, or ask for less in one request.
- **Statistic queries.** Only `api.max_concurrent_statistics` (default 2) queries that read a block range or the whole chain run at once per chain; a page that loads several such panels may see some refused after a 5s wait. GraphQL gives no data and one error with `extensions.code: RETRY_LATER` and `extensions.retryAfterMs`, REST `/v1` HTTP 503 with `Retry-After`, JSON-RPC `-32062`. Retry after the given time. Selecting several statistic fields in one operation uses one slot, so one query is better than several parallel ones. The fields are listed in [API](API.md#통계-query의-동시-실행).
- **GraphQL body.** A request body over 1 MiB gets HTTP 413 and `REQUEST_TOO_LARGE`. Send large values as variables of reasonable size or split the request.
- **`eth_getLogs` and filters.** A range over 10,000 blocks, or more than 10,000 rows, returns JSON-RPC error `-32060`. A missing `fromBlock` means block 0 and fails on a chain past 10,000 blocks, so always pass a range, and page through history in windows of at most 10,000 blocks. `toBlock` of `0x0` or `earliest` means the latest block. `eth_newFilter`, `eth_newBlockFilter` and `eth_newPendingTransactionFilter` return `-32060` while the server holds 4,096 filters, or while your client address holds 64 (`api.jsonrpc.max_filters_per_client`); uninstall filters you no longer poll. A filter with more than 4 topic positions, more than 1,000 values in a position or more than 1,000 addresses is refused with `-32602`, also by `eth_getLogs`.
- **Search.** The `search` field cuts a `limit` over 100 to 100 (0 or less gives the default 10).
- **Token lists.** `tokens`, `tokenHolders` and `searchTokens` no longer return everything for `limit: 0` (or less): they return the default page, and a `limit` over 100 is cut to 100. `tokens` and `tokenHolders` page with `after` or `offset`; `searchTokens` has neither, so narrow the `query` instead.
- **Log filters.** `eth_getFilterChanges` is not range-capped by this change; only `eth_getLogs` and `eth_getFilterLogs` are. A `fromBlock` after `toBlock` is the error `-32000` "invalid block range params" (also from `eth_newFilter`), as on go-ethereum. An empty chain and the genesis `blockHash` return an empty list.
- **JSON-RPC batches.** A batch of N items costs N rate-limit tokens. If the bucket cannot pay, nothing runs and the server answers HTTP 429 with `Retry-After: 1` and error `-32005`. Retry later or send smaller batches.
- **Notification stream.** The stream ignores client messages and closes the connection (1009) on one over 4 KiB.

## Validate a client change

Compare each document/variable shape with runtime introspection before deploying.
The repository's `TestFrontendDocuments` checks the frozen GraphQL documents in
[pkg/app/testdata/frontend](../pkg/app/testdata/frontend/) against the backend
schema and its explicit known-invalid list. This is fixture compatibility,
not a statement that another repository is currently deployed or fixed.
Run that focused check when changing API/client contracts; docs-only maintenance
does not require starting the server or rerunning runtime tests.

Keep secrets out of URL/query/log output, respect API limits, and distinguish
service health from indexing progress. Frontend implementation/deployment in
another project is [deferred work](analysis/open-items.md#ext-03).
