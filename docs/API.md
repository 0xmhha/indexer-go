# API 안내

단일 체인의 full 모드와 `all` 역할을 기준으로 설명한다. 기능·체인·역할·declared 모드에 따라 제공 범위가 달라진다. 전체 필드와 인자는 [GraphQL snapshot](../pkg/app/testdata/api/graphql-schema.txt), 메서드 이름은 [JSON-RPC snapshot](../pkg/app/testdata/api/jsonrpc-methods.txt)에서 확인한다. Snapshot은 시험 구성의 API를 고정한 목록이며 기능 활성화나 실제 노드 지원까지 보장하지 않는다.

## 1. Endpoints

| 경로 | 용도 |
|---|---|
| `/graphql` | GraphQL 조회·조작 |
| `/playground` | GraphQL Playground와 introspection |
| `/graphql/ws` | GraphQL 구독 |
| `/rpc`, `/rpc/v1`, `/rpc/v2` | JSON-RPC. `/rpc`와 `/rpc/v1`은 v1, `/rpc/v2`는 v2 (아래 "프로토콜 버전") |
| `/openrpc.json` | v1 메서드를 설명하는 OpenRPC 1.3.2 문서 (GET) |
| `/rpc/v2/openrpc.json` | v2 메서드를 설명하는 OpenRPC 1.3.2 문서 (GET) |
| `/v1/...` | 자주 조회하는 경로의 REST |
| `/v1/subscriptions/stream` | API key 소유자의 알림 stream |
| `/v1/auth/ws-ticket` | 브라우저가 알림 stream을 열 때 쓰는 일회용 티켓 발급(POST) |
| `/api` | Etherscan 호환 API |
| `/mcp` | MCP (POST). `mcp.enabled`일 때만 있고 `/chains/{id}/` 아래에는 없다 (아래 "7. MCP") |
| `/version` | 빌드, 프로토콜, 스키마, 체인 정보 (GET, 아래 `GET /version`) |
| `/health`, `/metrics` | 상태·Prometheus 지표 |

멀티체인은 `/chains/{id}/graphql`, `/chains/{id}/rpc`(`/rpc/v1`, `/rpc/v2`, `/rpc/v2/openrpc.json`), `/chains/{id}/openrpc.json`, `/chains/{id}/version`, `/chains/{id}/v1/...`처럼 체인별 경로를 사용한다. 체인 목록은 `GET /chains`다. 루트 탐색 API가 있다고 가정하지 않는다. `ingest` 역할의 HTTP는 health·metrics·version만 제공한다.

멀티체인의 체인별 GraphQL에는 RPC proxy를 연결하지 않는다. 그래서 노드를 호출하는 필드는 비활성이다.

- `contractCall`, `liveBalance`, `transactionStatus`, `internalTransactionsRPC`, `rpcProxyMetrics`는 체인별 스키마에 없다. 요청하면 검증 오류가 난다.
- 주소 개요의 `currentBalance`와 `nonce`는 채워지지 않는다. `isContract`는 색인한 정보로만 판단한다.

`/chains/{id}/playground`는 `/chains/{id}/graphql`로 요청하고, 단일 체인의 playground는 설정한 GraphQL 경로로 요청한다. `Accept: text/html`로 GraphQL 경로를 열어도 같은 페이지를 준다. 페이지의 스크립트와 스타일은 브라우저가 `cdn.jsdelivr.net`에서 받는다. 버전을 고정하고 해시를 확인하므로, 스크립트를 받지 못하거나 내용이 다르면 편집기가 뜨지 않는다. 체인의 핸들러를 만들 수 없으면 500과 `{"error":"chain API is unavailable"}`로 답하고 원인은 서버 로그에 남긴다. 체인이 실행 중이 아니거나 DB 읽기 연결을 예약하지 못하면 503이다. 핸들러는 체인마다 따로 만들며, 만드는 동안 그 체인의 요청만 기다린다. 만들기에 실패하면 1초 동안 그 체인의 요청에 같은 응답을 하고 그 뒤 요청에서 다시 만든다. 체인이 새 저장소로 다시 뜨면 바로 다시 만든다.

### `GET /version`

클라이언트가 서버가 말하는 프로토콜과 스키마를 확인할 때 쓴다. `version`과 `name`은 빌드와 상관없이 같은 값이다.

```json
{"version":"1.0.0","name":"indexer-go","buildVersion":"v1.2.3","gitCommit":"abc1234",
 "protocolVersions":["v1","v2"],"defaultProtocolVersion":"v1","openrpcVersion":"1.3.2",
 "graphqlSchemaHash":"<SHA-256 hex>","chainProfile":"evm","enabledFeatures":["address.index","token.transfers"]}
```

| 키 | 내용 | 없는 경우 |
|---|---|---|
| `buildVersion`, `gitCommit` | 빌드할 때 넣은 버전과 커밋. 넣지 않고 빌드하면 `buildVersion`은 `dev`다 | 빌드에 값이 없음 |
| `protocolVersions`, `defaultProtocolVersion` | JSON-RPC 프로토콜 버전. `v1`, `v2`이고 `/rpc`가 `v1`이다 | JSON-RPC를 제공하지 않음 |
| `openrpcVersion` | OpenRPC 문서가 따르는 명세 버전 | JSON-RPC를 제공하지 않음 |
| `graphqlSchemaHash` | 제공하는 GraphQL 스키마의 SHA-256 (아래 설명) | GraphQL을 제공하지 않음, 멀티체인 루트 |
| `chainProfile` | 체인 profile id | 멀티체인 루트, profile을 알 수 없음 |
| `enabledFeatures` | 켜진 기능 이름(정렬). 켜진 것이 없으면 `[]`다 | 멀티체인 루트, 알 수 없음 |

값이 없는 키는 빈 값으로 두지 않고 뺀다. 응답은 `Cache-Control: no-store`다.

`graphqlSchemaHash`는 타입(구현한 인터페이스, union 구성 포함), 필드, 인자, input 필드, enum 값, 인자와 input 필드의 기본값, deprecation이 같으면 같다. 설명 문구와 directive 정의는 포함하지 않는다. 값이 같아도 resolver의 동작이나 값의 형식까지 같다는 뜻은 아니다.

- 멀티체인의 루트는 `chainProfile`, `enabledFeatures`, `graphqlSchemaHash`를 답하지 않는다. `GET /chains/{id}/version`이 그 체인의 값을 답한다. 모르는 체인은 404, 실행 중이 아닌 체인은 503이다.
- `node.role: api`는 기능을 실행하지 않는다. 그래서 `enabledFeatures`는 색인 프로세스가 데이터베이스에 기록한 활성 기능에, 이 프로세스가 직접 제공하는 `dex.orderbook`(자기 설정에서 켠 경우)을 더한 것이다. 블록 처리기가 없는 기능은 기록이 남지 않으므로 색인 프로세스의 설정만으로는 알 수 없다. 기록은 5초에 한 번까지 읽고 그 사이의 요청은 같은 답을 받는다. 읽기 실패도 5초 동안 유지한다. 읽지 못하거나 기록이 없으면 키를 뺀다. 색인 프로세스가 멈춰 있어도 마지막 기록을 답한다.
- `node.role: ingest`는 API를 제공하지 않으므로 빌드, `chainProfile`, `enabledFeatures`만 답한다.
- `indexer.mode: declared`는 JSON-RPC가 없으므로 프로토콜 키가 없다.
- 루트 `/version`은 API key 인증을 켜도 key 없이 답한다. `/chains/{id}/version`은 다른 체인 경로처럼 key가 필요하다.

## 2. GraphQL API

높이·금액·해시·주소처럼 모델의 큰 숫자/hex 값은 해당 스키마의 String 형식을 따른다. 반환 필드와 인자는 snapshot 또는 실제 introspection으로 확인한다. 기본 블록 필드는 `number`, `timestamp`, `transactionCount`다.

```graphql
query {
  latestHeight
}
```

```graphql
query BlockAt($number: String!) {
  block(number: $number) {
    number
    hash
    parentHash
    timestamp
    transactionCount
    gasUsed
    baseFeePerGas
  }
}
```

```graphql
query TransactionByHash($hash: String!) {
  transaction(hash: $hash) {
    hash
    from
    to
    value
    blockNumber
  }
}
```

`block(height: ...)`, `Block.height`, `Block.time`, `Block.numTxs`는 현재 snapshot의 이름이 아니다. 최근 시작한 DB의 이전 블록이나 아직 색인하지 않은 값이 항상 존재한다고 가정하지 않는다.

### Pagination

`PaginationInput`은 `limit`, `offset`, `after`를 제공한다. Cursor가 지원되는 목록에서는 반환된 `pageInfo.endCursor`를 다음 `after`로 보낸다. `offset`은 `api.max_offset`(기본 10,000)까지만 받는다. 넘으면 저장소를 읽기 전에 거절하므로 깊은 페이지는 `after`로 읽는다. GraphQL에서는 건너뛰는 항목도 `max_complexity`에 센다. offset을 준 목록 필드는 50개마다 1(올림)을 더한다. `after`로 이어 읽는 페이지와 번호로 위치를 계산하는 `blocks`는 더하지 않는다. `transactions`는 `after`와 함께 준 `offset`도 센다. Cursor는 불투명한 값이며 클라이언트가 새로 만들지 않는다. 각 목록의 필터·순서·범위 제한은 해당 resolver와 [설정](CONFIG.md)을 확인한다.

```graphql
query AddressTransactions($address: String!, $after: String) {
  transactionsByAddress(address: $address, pagination: {limit: 20, after: $after}) {
    nodes { hash blockNumber from to value }
    pageInfo { hasNextPage endCursor }
    totalCount
  }
}
```

### `totalCount`의 뜻

`totalCount`는 목록마다 뜻이 다르다. 페이지 개수인 목록에서 다음 쪽이 있는지는 `pageInfo`로 판단한다.

| 목록(조회) | `totalCount` |
| --- | --- |
| `contracts` | 색인한 컨트랙트 전체 |
| `tokens` | 지정한 `standard`의 토큰 전체(없으면 모든 토큰) |
| `tokenHolders` | 그 토큰의 holder 전체 |
| `epochs` | 기록한 epoch 전체 |
| `topFeePayers` | 블록 범위의 fee payer 전체 |
| `internalTransactionsRPC` | 그 거래의 내부 거래 전체 |
| `blocks` | 번호 범위와 무관하게 색인한 최신 높이에 1을 더한 값(0번이 아닌 블록부터 색인했으면 실제 블록 수보다 크다). `offset`이나 `after`로 페이지의 시작이 `numberTo`(번호 범위가 없으면 0번)를 넘으면 0. `numberTo`가 최신 높이보다 크면 최신 높이와 `numberTo` 사이의 빈 페이지는 0이 아니다. timestamp나 miner 필터를 주면 페이지 개수 |
| `transactions` | `from`, `to`, `type` 필터가 없으면 블록 범위와 무관하게 색인한 거래 전체. 필터를 주면 찾은 일치 항목 수이고, 후보를 다 읽지 않았으면 하한이며, `after`를 주면 cursor 뒤부터 센다 |
| `logs` | 블록 범위를 주면 읽은 블록(`scannedThrough` 참고)의 일치 로그 수(`after`를 주어도 같다). 없으면 멈출 때까지 찾은 수(하한)이고, `after`를 주면 cursor 뒤부터 센다 |
| `blocksByTimeRange`, `transactionsByAddress`, `transactionsByAddressFiltered`, `contractsByCreator`, `balanceHistory` | 페이지 개수 |
| 내부 거래, ERC-20, ERC-721, NFT 소유 목록 | 페이지 개수 |
| SetCode 위임, 모듈, UserOperation, bundler, factory, paymaster, smart account 목록 | 페이지 개수 |
| StableNet `proposals`, `mintEvents`, `burnEvents`, 검증자 서명 통계와 활동 | 페이지 개수 |

### 저장한 값의 한계

아래 값은 v1 JSON-RPC와 GraphQL이 답하는 색인한 값이다. 이름이 뜻하는 체인의 값과 다를 수 있다. 정확한 값은 노드에서 조회한다.

- EIP-7702의 `applied`, `hasDelegation`, `delegationTarget`: 거래의 성공 여부와 서명만 보고 판정한다. chain id, nonce, 계정의 코드는 보지 않는다. 실행에 실패한 거래의 위임도 체인에서는 남지만 적용되지 않은 것으로 답한다. 현재 위임은 `eth_getCode`로 확인한다.
- StableNet `totalSupply`: 색인한 mint와 burn 이벤트로 계산한다. genesis 배정액이 들어 있지 않고, 거버넌스 burn은 이벤트가 둘이라 두 번 뺀다. 정확한 값은 `NativeCoinAdapter`의 `totalSupply()`를 호출해 얻는다.
- StableNet `burnEvents`, `burnHistory`: 거버넌스 burn 하나가 `Burn`과 `BurnExecuted` 두 항목으로 나온다. `withdrawalId`는 `BurnExecuted` 항목에만 있다.

### 토큰 holder 조회

`tokenHolders`, `tokenHolderCount`, `tokenBalance`, `tokenHolderStats`는 `token.holders` 기능이 켜져 있어야 답한다
([CONFIG.md](CONFIG.md)의 "토큰 holder"). 꺼져 있으면 빈 목록, 0, `"0"`, `null`이다.

native 잔액을 보여 주는 토큰(Arc의 `0x3600…`)은 기록하지 않아서 켜도 같은 답이다. native 전송과 gas가 그 토큰의 `Transfer` 이벤트 없이 잔액을 바꾸기 때문이다.

잔액은 컨트랙트에 묻지 않고 색인한 ERC-20 `Transfer` 이벤트로 계산한다. 그래서 다음 경우에는 `balanceOf`와 다르다.

- 이벤트 없이 잔액이 바뀌는 토큰(rebase 등), 전송량과 다르게 잔액을 옮기면서 그 차이를 이벤트로 내지 않는 토큰.
- 이벤트 없이 생긴 발행량. 처음 받은 적이 없는 계정이 보내면 그 계정의 잔액은 0으로 둔다.
- 색인을 0번 블록보다 뒤에서 시작한 DB(`indexer.start_height`, 실행 모드의 anchor). 그 전에 받은 잔액을 모른다.

계산한 잔액이 0보다 작으면 0으로, 2^256-1보다 크면 2^256-1로 둔다. 그 뒤의 값은 보정한 값에서 이어 계산한다.

### 내부 거래

실행 모드(`source.execution`)에서는 `internalTransactions(transactionHash)`와 JSON-RPC v1 `getInternalTransactions`가 저장한 [호출 프레임](EXECUTION_CALL_TRACES.md)으로 답한다. root가 아닌 프레임만 호출 순서대로 낸다. 실패하거나 되돌려진 호출도 목록에 남는다.

| 값 | 뜻 |
| --- | --- |
| `index`, `depth` | 그 거래 안의 내부 호출 순서(0부터), 호출 깊이(1부터) |
| `error` | 그 호출 자체의 실패 문구다. 호출자의 실패는 넣지 않는다 |
| `reverted`, `ancestorReverted` | 그 호출이나 호출자가 실패했는지, 호출자가 실패했는지 |
| 값이 없는 호출(`STATICCALL`) | JSON-RPC의 `value`는 `null`이다. GraphQL의 `value`는 non-null이라 `"0"`이고 `callValue`가 `null`이다 |
| 컨트랙트를 만들지 못한 생성 | JSON-RPC의 `to`는 `null`이다. GraphQL의 `to`는 zero 주소이고 `target`이 `null`이다 |

`DELEGATECALL`과 `CALLCODE`의 값은 EVM 문맥의 값이며 전송 근거가 아니다. `reverted`가 `true`인 호출은 `value`가 남아 있어도 옮긴 금액이 없다.

GraphQL 요청 하나가 `internalTransactions`로 읽는 내부 거래는 모든 필드와 alias를 합쳐 10,000개까지다. 넘는 목록은 `null`이고 오류는 요청당 하나다. 저장한 프레임을 확인하지 못하면 GraphQL은 `internal error`, JSON-RPC는 `-32603`으로 답한다.

GraphQL `internalTransactionsCollected(transactionHash)`는 그 거래의 호출이 수집됐는지 알려 준다. 빈 목록이 “내부 호출 없음”인지는 이 값이 `true`일 때만 알 수 있다. `null`은 오류와 함께 오며 알 수 없었다는 뜻이다. 실행 모드가 아니거나, 모르는 거래이거나, 호출을 수집하지 않은 블록이면 `false`다.

주소별 조회(`internalTransactionsByAddress`, `getInternalTransactionsByAddress`)는 어느 모드에서도 수집하지 않는다. `InternalTransactionConnection.collected`는 항상 `false`이고 `addressOverview.internalTxCount`도 이 조회를 쓴다. 주소의 호출은 블록 범위를 받는 `executionCalls`로 조회한다.

실행 모드가 아니면 두 조회의 답은 전과 같고, `reverted`와 `ancestorReverted`는 `null`이다. JSON-RPC v2에는 내부 거래 메서드가 없다.

### `logs`의 cursor

`logs`는 `pagination.after`에 앞 페이지의 `pageInfo.endCursor`를 받아 다음 로그부터 답한다. 순서는 체인 순서(블록, log index)다. `after`를 주면 `offset`은 쓰지 않는다. 읽는 블록 범위는 cursor가 없을 때와 같다. 그래서 `scannedThrough` 뒤의 로그는 cursor가 아니라 `blockNumberFrom`으로 이어 읽는다.

Cursor는 마지막 로그의 transaction hash와 log index를 담는다. 새 블록이 추가되어도 유효하다. 다음 값은 `invalid pagination cursor`다.

- 형식이 다른 값
- 필터에 맞지 않거나 읽는 범위 밖에 있는 로그의 cursor
- reorg로 트랜잭션이 빠졌거나 log index가 달라진 cursor

Cursor에는 블록 정보가 없다. reorg 뒤에 같은 트랜잭션이 같은 log index로 다시 들어오면 새 체인의 그 위치부터 이어 답한다. `reorgs`에서 reorg를 확인하면 첫 페이지부터 다시 읽는다.

### `blocks`의 cursor

`blocks`는 `pagination.after`에 앞 페이지의 `pageInfo.endCursor`를 받아 그 뒤를 답한다. `after`를 주면 `offset`은 쓰지 않는다. Cursor는 블록 번호다.

| 목록 | 페이지 순서 | `endCursor` | 다음 페이지 |
| --- | --- | --- | --- |
| 번호 범위 없음(timestamp, miner 필터 포함) | 최신 페이지부터. 페이지 안은 번호 오름차순 | 페이지의 가장 낮은 번호 | 그 번호보다 낮은 블록 |
| 번호 범위 있음 | 번호 오름차순 | 페이지의 가장 높은 번호 | 그 번호보다 높은 블록 |

`startCursor`는 목록 순서에서 페이지의 첫 블록이다. 번호 범위가 없으면 가장 높은 번호다.

timestamp나 miner 필터를 주면 한 페이지가 읽는 `limit`개 블록에서 일치하는 것만 답한다. 그래서 `hasNextPage`가 참인데 페이지가 적거나 빌 수 있다. 빈 페이지의 `endCursor`는 마지막으로 읽은 블록이므로 그 값으로 이어 읽는다.

번호 범위가 최신 높이를 넘으면, 색인한 블록이 뒤에 없는 페이지의 `hasNextPage`는 거짓이다. 0번보다 높은 블록부터 색인했으면 번호 범위가 없는 목록은 첫 저장 블록 아래로도 빈 페이지를 0번까지 잇는다. 여기서 빈 페이지가 나오면 첫 저장 블록을 지난 것이다.

번호는 높이를 가리키므로 reorg 뒤에도 유효하고, 새 체인의 그 높이에서 이어 답한다. 다음 값은 `invalid pagination cursor`다.

- 10진수가 아닌 값
- 색인한 최신 높이보다 큰 값(reorg로 체인이 짧아진 경우를 포함한다)
- 번호 범위 밖의 값

### `transactions`의 cursor

`transactions`는 `pagination.after`에 트랜잭션 hash를 받아 그보다 오래된 트랜잭션부터 답한다. 순서는 cursor가 없을 때와 같이 최신순이다. `after`를 주면 `offset`은 쓰지 않는다. 새 블록이 추가되어도 cursor는 유효하다. reorg 뒤에 같은 트랜잭션이 다시 들어오면 새 위치부터 이어 답한다.

읽는 블록 범위는 cursor가 없을 때와 같다. 블록 범위가 없고 색인을 쓰지 않는 조회는 최신 블록에서 10,000개까지다. `blockNumberTo` 없이 10,000블록을 넘는 범위도 최신 블록을 기준으로 자른다. 이 두 경우에는 새 블록이 들어오면 범위의 아래쪽 끝이 올라간다. cursor가 범위 밖으로 밀리면 거절하므로 `scannedThrough`를 보고 `blockNumberTo`로 이어 읽는다.

다음 값은 `invalid pagination cursor`다.

- 32 byte hex가 아닌 값
- 저장되어 있지 않은 트랜잭션(reorg로 빠진 경우를 포함한다)
- 필터에 맞지 않거나 읽는 범위 밖에 있는 트랜잭션

`from`이나 `to`를 주소 색인으로 답하는 조회는 cursor까지 색인을 앞에서부터 읽는다. 그래서 cursor가 깊을수록 비용이 늘어난다. 그 밖의 경우에는 cursor의 블록부터 읽는다.

### `installedModules`의 필터

`account`와 `moduleType`을 함께 주면 둘 다 맞는 모듈을 답한다. `offset`은 맞는 모듈을 센다. 한 요청은 `offset`을 넘어 그 계정의 모듈을 10,000개까지 읽는다. 상한에 닿으면 페이지가 `limit`보다 적거나 비어도 `hasNextPage`가 참이다. `endCursor`로 이어 읽는다.

`account`와 함께 준 `moduleType`이 아는 값이 아니면 빈 목록을 답하고 `hasNextPage`는 거짓이다.

### RPC proxy 메트릭

`rpcProxyMetrics`는 proxy가 노드에 보낸 요청을 센다. 캐시에서 답한 요청, 진행 중인 요청을 함께 기다린 호출, rate limit이나 circuit breaker가 거절한 요청은 세지 않는다.

| 필드 | 뜻 |
| --- | --- |
| `totalRequests` | 끝난 노드 요청. `successfulRequests`와 `failedRequests`의 합이다 |
| `successfulRequests` | 노드가 답한 요청. 데이터, "not found", 노드의 JSON-RPC 오류(revert 등)를 포함한다 |
| `failedRequests` | 노드가 답하지 않은 요청(연결, timeout, HTTP 상태, 해석할 수 없는 응답) |
| `activeWorkers` | 지금 실행 중인 노드 요청 |
| `queueDepth` | 항상 0. proxy의 rate limit을 넘은 요청은 기다리지 않고 거절한다 |

트랜잭션 상태 조회는 노드를 여러 번 호출해도 요청 하나로 센다. 그 안에서 receipt나 블록 번호를 받지 못하면 상태는 답하되 요청은 `failedRequests`에 센다.

블록을 지정하지 않은 잔액, nonce, code 조회는 최신 블록 번호를 따로 읽고, 이 읽기도 요청 하나다. 번호는 1초 동안 함께 쓴다.

`circuitState`의 판정은 이 메트릭과 다를 수 있다. breaker는 `contractCall`, 잔액, nonce, code, trace, 트랜잭션 상태 조회에서 노드의 JSON-RPC 오류도 실패로 센다.

### `logs`의 `topics`

`logs` 조회의 `topics`는 위치를 보지 않는다. 준 topic 가운데 하나라도 로그의 어느 위치에 있으면 일치한다. `logs` 구독은 다르다. `n`번째 항목을 로그의 `n`번째 topic과 비교하고 `null`은 아무 값이나 허용한다.

PostgreSQL은 필터 컬럼이 모두 채워졌고 저장소가 높이를 읽을 수 있을 때, 블록 범위를 준 `transactions`의 `type` 조건에서 그 타입이 있는 블록만 읽는다. 저장소가 답한 구간까지만 이렇게 읽고, 나머지 구간이나 높이를 읽지 못한 경우에는 전처럼 블록을 차례로 읽는다. 응답은 같고 한 가지만 다르다. 저장소가 답한 구간 안에서는 저장된 블록이 디코딩되지 않아도 그 타입의 거래가 없는 블록이면 조회가 실패하지 않는다. 그 타입의 거래가 있는 블록이면 전처럼 실패한다.

넓은 범위 또는 색인이 없는 조건은 scan 상한과 `scannedThrough`로 조회한 범위를 알릴 수 있다. DEX·집계·records·AA·StableNet 전용 조회는 기능 설정과 저장된 자료가 필요하다. 프로젝트 조회는 [확장 방법](EXTENDING.md)으로 추가한다.

StableNet 시스템 컨트랙트 조회에서 `fromBlock`을 생략하면 첫 블록부터, `toBlock`을 생략하면 최신 블록까지 읽는다. `toBlock: "0"`은 블록 0까지다. `proposals`와 `depositMintProposals`는 `status`를 생략하면 모든 상태를, `proposals`는 `contract`를 생략할 때만 모든 컨트랙트를 돌려준다. `""`나 zero 주소를 주면 그 주소의 것만 찾는다. `proposer` 필터는 page를 자르기 전에 적용하고, `hasNextPage`는 다음 일치 항목이 있을 때만 참이다. JSON-RPC `getMintEvents`, `getBurnEvents`의 `toBlock`과 `getProposals`의 `status`도 같다(`getProposals`의 `contract`는 필수다).

StableNet 시스템 컨트랙트 기록의 `timestamp`와 제안의 `createdAt`은 그 기록을 담은 블록의 시각이다(Unix 초). `systemContractEvents` 구독의 `timestamp`도 같다. 시각 없이 저장된 기록은 조회할 때 블록에서 읽어 채우고, 그 블록이 저장돼 있지 않으면 `0`이다. 저장된 블록을 읽지 못하면 목록 전체가 `0` 대신 오류로 답한다. 제안의 `executedAt`은 시각이 아니라 제안을 실행한 블록의 번호다. `depositMintProposals`는 `requester`, `beneficiary`, `bankReference`도 돌려준다. `beneficiary`는 `to`와 같은 값이다.

### 영수증과 `addressOverview`

`Transaction.receipt`는 그 객체가 어디에서 나오든(`transaction`, `Block.transactions`, 거래 목록, `GET /v1/addresses/{address}/transactions`) 저장된 영수증을 돌려주고, 없으면 `null`이다. 선택하지 않으면 읽지 않는다. 한 요청의 영수증은 한 번의 묶음 조회로 읽는다. 제거된 블록(`orphanedBlock`, `orphanedTransaction`)의 거래는 그 블록에 있던 영수증을 돌려준다. `blocksRange`의 `includeReceipts` 인자는 받기만 하고 결과를 바꾸지 않는다.

한 요청이 읽는 영수증은 서로 다른 거래 10,000건까지다. 넘는 거래의 `receipt`와 생성 거래의 `contractAddress`는 `null`이고, `errors`에는 몇 건이 넘었는지와 관계없이 항목이 하나만 붙는다. 영수증 조회가 실패하면 오류 항목 없이 `null`이 된다.

`addressOverview`는 선택한 필드에 필요한 자료만 읽는다. 같은 필드를 별칭으로 여러 번 골라도 한 번 읽는다.

읽기 시점이 하나로 고정되는 것은 요청 스냅샷이 있는 구성(실행 모드의 PostgreSQL)뿐이다. Pebble과 그 밖의 PostgreSQL 모드에서는 필드와 영수증을 차례로 읽으므로, 그 사이에 색인이나 재구성이 일어나면 서로 다른 시점의 값이 섞일 수 있다. 다만 거래의 `blockHash`와 다른 블록의 영수증은 돌려주지 않고 `null`로 답한다. `currentBalance`, `nonce`처럼 RPC로 읽는 필드는 어느 구성에서나 최신 값이다.

## 3. REST

대표 경로는 다음과 같다.

- `GET /v1/blocks`
- `GET /v1/transactions`
- `GET /v1/addresses/{address}/balance`
- `GET /v1/addresses/{address}/overview`
- `GET /v1/addresses/{address}/tokens`
- `GET /v1/addresses/{address}/transactions`
- `GET /v1/stats/miners`, `GET /v1/stats/network`

고정된 GraphQL 문서를 같은 resolver로 실행하며 응답은 `data`/`errors` 구조다. 성공 응답의 ETag·Cache-Control과 1초 cache를 사용한다. 상세 인자·범위·오류 동작은 [설정의 REST 설명](CONFIG.md)과 [frontend 오류 안내](frontend/ERRORS.md#4-rest-v1)를 본다. frontend 이전 경로는 [이전 안내](FRONTEND_MIGRATION.md)에 있다.

## 4. JSON-RPC API

```bash
curl -s http://127.0.0.1:8080/rpc \
  -H 'Content-Type: application/json' \
  -d '{"jsonrpc":"2.0","method":"getLatestHeight","params":{},"id":1}'
```

프로젝트 메서드 이름과 Ethereum 호환 메서드 일부를 제공한다. 모든 Ethereum RPC가 구현돼 있다고 가정하지 않는다. 예를 들어 현재 목록에는 `getLatestHeight`, `getBlock`, `getTxResult`, `getTxReceipt`, `eth_getLogs`, filter 메서드가 있고 `eth_subscribe`는 없다. 메서드의 인자는 서버가 제공하는 [OpenRPC 문서](#openrpc-문서)(`/openrpc.json`, `/rpc/v2/openrpc.json`)에서 확인한다. v2의 결과 형식도 `/rpc/v2/openrpc.json`에 있고, v1의 값 형식은 [frontend 값 형식 요약](frontend/CHEATSHEET.md)을 본다.

### 프로토콜 버전

경로가 버전을 정한다. 버전 헤더나 `Deprecation` 헤더는 없고 응답에 버전 정보를 더하지 않는다. `/rpc`와 `/rpc/v1`은 같은 요청에 같은 바이트로 답한다. 버전이 달라도 필터, 알림 설정, 속도 제한, 인증은 하나다.

v2의 내장 메서드는 `rpc.discover`와 아래의 "표준 메서드", `idx_*`, "v2의 로그와 필터"의 7개, `notify_*` 13개다. v2에 없는 이름은 v1에 있더라도 `-32601`이다. `notify_`로 시작하는 이름은 있든 없든 `notify_write` 스코프를 먼저 요구한다.

v2가 요청을 읽는 방식은 v1과 다르다.

- `id`가 없는 요청(notification)에는 답하지 않는다(204). 값이 없는 성공은 `"result": null`이다.
- JSON이 아니면 `-32700`, JSON이지만 요청 객체가 아니면 `-32600`이다. 배치는 항목마다 판단한다. `id`를 읽을 수 없으면 `null`이다. 객체의 키 이름은 대소문자까지 `jsonrpc`, `method`, `params`, `id`여야 한다. 대소문자만 다른 키나 두 번 쓴 키가 있으면 `-32600`이다. 그 밖의 키는 무시한다.
- 이름으로 받는 파라미터는 객체여야 한다. 필수 인자가 없는 메서드는 생략하거나 `null`을 보내도 된다. 설명에 없는 이름, 대소문자가 다른 이름, 두 번 쓴 이름은 `-32602`이고 `data`가 그 이름을 알려 준다(64바이트까지). 필드를 설명한 중첩 객체도 같다.
- 인자를 받지 않는 메서드는 생략, `null`, `{}`, `[]`만 받는다.
- 배치의 상한과 항목마다의 속도 제한은 v1과 같다.

### 표준 메서드

표준 메서드는 Ethereum API의 읽기 전용 일부다. 색인한 데이터로만 답하며 `eth_call`이나 노드의 상태 조회는 없다. 모든 경로(`/rpc`, `/rpc/v1`, `/rpc/v2`, 체인별 경로)에서 같고 인자는 배열로 받는다.

| 메서드 | 인자 | 결과 |
| --- | --- | --- |
| `eth_chainId` | 없음 | 16진 수량. 체인 id를 모르면 `-32603` `chain id is not known` |
| `net_version` | 없음 | 10진 문자열. 위와 같다 |
| `eth_blockNumber` | 없음 | 마지막으로 색인한 높이. 색인한 블록이 없으면 `"0x0"` |
| `eth_getBlockByNumber` | `block`, `full`(선택, 기본 `false`) | 블록 또는 `null` |
| `eth_getBlockByHash` | `hash`, `full`(선택) | 블록 또는 `null` |
| `eth_getTransactionByHash` | `hash` | 트랜잭션 또는 `null` |
| `eth_getTransactionReceipt` | `hash` | receipt 또는 `null` |
| `eth_getBalance` | `address`, `block` | 16진 수량. 색인한 잔액이다(아래 "잔액") |
| `web3_clientVersion` | 없음 | `indexer-go/<빌드 버전>`, 버전이 없으면 `indexer-go/dev` |
| `rpc_modules` | 없음 | 그 프로토콜의 네임스페이스. `eth`, `net`, `web3`, `rpc`는 `"1.0"`이고, v2만 그 밖의 네임스페이스를 `"2.0"`으로 더한다 |

- `block`은 16진 수량, `latest`, `earliest`(블록 0)만 받는다. `pending`, `safe`, `finalized`는 `-32602`이고 `data`가 이유를 알려 준다. 블록 0부터 색인하지 않았으면 `earliest`는 `null`이다.
- 수량은 `0x` 접두를 쓰고 앞에 0을 붙이지 않는다. hash는 `0x`와 32바이트 hex다. 인자가 더 많으면 `-32602`다.
- 블록, 트랜잭션, receipt의 필드와 형식은 [v2 JSON 형식](codemine/runs/20261218-refactoring-v2/v2-p6/method-names-v2.md)을 따른다. fee market 트랜잭션의 `gasPrice`는 receipt의 실제 가격이며 receipt가 저장돼 있지 않으면 뺀다.
- 타입 번호와 hash는 체인의 것이다. go-ethereum의 `ethclient`는 `0x16`처럼 모르는 타입이 든 블록과 트랜잭션을 읽지 못한다.
- uncle이 있는 블록을 `ethclient`의 `BlockByNumber`, `BlockByHash`로 읽으면 `eth_getUncleByBlockHashAndIndex`도 호출한다. 이 메서드는 없다.

### `idx_*` 메서드

v2에만 있고 파라미터를 이름으로만 받는다. 블록, 트랜잭션, receipt는 `pkg/core/model/jsonv2`의 형식이다. 수량은 16진 문자열이고 `limit`만 JSON 정수다. 선택 인자에 `null`을 보내면 생략한 것과 같다.

| 메서드 | 파라미터 | 결과 |
| --- | --- | --- |
| `idx_getLatestHeight` | 없음 | 마지막으로 색인한 높이. 색인한 것이 없으면 `"0x0"` |
| `idx_getBlock` | `number`, `hash`, `timestamp` 중 정확히 하나, `fullTransactions`(기본 `false`) | 블록 또는 `null`. `timestamp`는 그 시각 이후의 첫 블록이고, 모든 블록이 더 앞서면 마지막 블록이다 |
| `idx_getTransaction` | `hash` | 트랜잭션 또는 `null` |
| `idx_getReceipt` | `hash` | receipt 또는 `null` |
| `idx_getBalance` | `address`, `block`(선택, 기본 `latest`) | `{"address","balance","blockNumber","blockHash"}` |
| `idx_listTransactions` | `address`, `after`, `limit`(1~100, 기본 20) | `{"transactions":[...],"nextCursor":"..."}`. 마지막 페이지의 `nextCursor`는 `null`이다 |

- `idx_getBlock`의 선택자가 없거나 둘 이상이면 `-32602`다. OpenRPC는 이 제약을 표현하지 못해 설명 문장에 적는다.
- `idx_listTransactions`는 주소가 sender, recipient, fee payer인 트랜잭션을 최신순으로 준다. v1의 `getTransactionsByAddressFiltered`는 오래된 순이고 fee payer만인 트랜잭션은 주지 않는다. `limit`이 범위를 벗어나면 줄이지 않고 `-32602`다. 저장소가 받지 않는 `after`도 `-32602`다.
- `address.index`가 꺼져 있거나 색인한 블록을 모두 처리하지 못했으면 일부만 담은 페이지를 주지 않고 `-32053`으로 답한다.

#### 잔액

`eth_getBalance`는 모든 경로에서, `idx_getBalance`는 v2에서 답한다. `block`은 16진 수량, `latest`, `earliest`(블록 0)이며 그 밖의 값은 `-32602`다. 저장한 것으로만 답한다. 노드에 묻지 않고 genesis 조회도 쓰지 않는다.

- 값은 색인한 잔액이다. `balance.native`는 체인의 회계가 보는 변화를 따라간다. 일반 EVM은 내부 호출로 옮긴 값을 다시 읽기 전까지 보지 못한다. `allow_pruned_state`를 켰으면 근삿값이다.
- 높이가 마지막으로 색인한 블록보다 크거나 저장돼 있지 않으면 `-32000` `block not found`다.
- 색인한 어떤 블록도 바꾸지 않은 계정은 저장한 잔액이 없다. 0이 아니라 `-32000` `balance not available`이다.
- 계정의 첫 기록보다 앞선 블록은 첫 기록의 값(첫 변화 전에 읽은 잔액)으로 답한다. 일반 EVM에서는 이 값에 첫 기록 전에 내부 호출로 받은 값이 이미 들어 있을 수 있다.
- 실행 수집 모드가 아니면 `balance.native`가 색인한 블록을 모두 처리해야 한다. 아니면 `-32054`다.
- 실행 수집 모드는 실행 상태에서 읽는다. anchor보다 앞선 블록이나 부분 상태가 담지 않는 계정은 `balance not available`이다.

#### 블록, 잔액 이력, 컨트랙트

목록은 `after`와 `limit`(1~100, 기본 20)을 받고 `{"<이름>":[...],"nextCursor":...}`로 답한다. 마지막 페이지의 `nextCursor`는 `null`이다. 저장소가 받지 않는 `after`는 `-32602`다. `idx_listBlocks`, `idx_listBalanceHistory`, `idx_listContracts`의 cursor는 만든 조회의 파라미터에만 쓸 수 있고(`limit`은 바꿔도 된다), 다른 파라미터에 주면 `-32602`다.

| 메서드 | 파라미터 | 결과 |
| --- | --- | --- |
| `idx_countTransactions` | 없음 | 색인한 트랜잭션 수(16진 수량). 통계 query 상한을 함께 쓴다(`-32062`) |
| `idx_listBlocks` | `fromTimestamp`, `toTimestamp`, `after`, `limit` | `blocks`. 양 끝을 포함하고 오래된 순이며 트랜잭션은 hash만 담는다 |
| `idx_listBalanceHistory` | `address`, `fromBlock`(선택), `toBlock`(선택), `after`, `limit` | `entries`. 항목은 `blockNumber`, `balance`, `delta`, `transactionHash`(없으면 `null`)다 |
| `idx_getContractCreation` | `address` | `contractAddress`, `creator`, `transactionHash`, `blockNumber`, `timestamp`, `initCodeSize` 또는 `null` |
| `idx_listContracts` | `creator`, `after`, `limit` | `contracts`. 위와 같은 객체이며 생성 블록이 오래된 순이다 |

- `initCodeSize`는 생성에 쓴 입력의 바이트 수다. v1이 `bytecodeSize`라고 부르는 값이다.
- `idx_listBlocks`는 시간 색인이 생기기 전에 저장한 블록이 범위에 들 수 있으면 `-32054`(`time.index`)로 답한다. 이런 Pebble 데이터베이스는 reindex해야 한다. 이 검사는 가장 낮은 블록들이 빠진 경우만 알아낸다.
- `idx_listBalanceHistory`는 `balance.native`가 색인한 블록을 모두 처리해야 답한다. 범위를 생략하면 색인한 전체다. `delta`가 음수면 `"-0x..."`다.
- 실행 수집 모드의 잔액 이력은 실행 상태에서 읽는다. `fromBlock`을 생략하면 anchor 블록부터다. 상태가 담지 않는 범위는 `-32054`(`execution.state`)다.
- `idx_getContractCreation`과 `idx_listContracts`는 `address.index`가 필요하다. 없으면 `-32054`다.
- 실행 수집 모드에서 `idx_getContractCreation`과 `idx_listContracts`는 `-32054`로 답한다. 그 모드는 기능 상태를 기록하지 않는다.
- `idx_listContracts`는 기록을 읽지 못한 컨트랙트를 빼지 않고 페이지 전체를 오류로 답한다.

#### 실행 데이터

아래 다섯 메서드는 PostgreSQL 실행 수집 모드의 저장소가 필요하다. 그 밖의 저장소에서 호출 목록 둘은 `-32051` `execution_calls_not_collected`, 상태를 읽는 셋은 `-32054`(`execution.state`)로 답한다.

| 메서드 | 파라미터 | 결과 |
| --- | --- | --- |
| `idx_listInternalTransactions` | `txHash`, `after`, `limit` | `internalTransactions`. 모르는 트랜잭션은 `null`이고 내부 호출이 없으면 빈 배열이다 |
| `idx_listExecutionCalls` | `address`, `fromBlock`, `toBlock`, `after`, `limit` | `calls`. 범위는 128블록까지다 |
| `idx_getExecutionAccount` | `address` | `address`, `exists`, `nonce`, `balance`, `extra`, `codeHash`, `storageRoot` |
| `idx_getExecutionStorage` | `address`, `slot`(32바이트) | `address`, `slot`, `value` |
| `idx_getExecutionCode` | `address` | `address`, `code` |

- 상태를 읽는 세 메서드의 결과에는 `blockNumber`, `blockHash`, `stateRoot`, `generation`이 함께 있다. 상태가 담지 않는 계정이나 slot은 `-32054`(`execution.state`)다. 되감는 중이면 `-32050`이다.
- 호출 객체는 `index`, `parent`, `depth`, `type`, `from`, `to`, `value`, `gas`, `gasUsed`, `input`, `output`, `error`, `reverted`, `ancestorReverted`다. `idx_listExecutionCalls`는 `blockNumber`와 `transactionHash`를 더한다.
- `index`는 블록 안의 순번이고 `parent`는 부른 호출의 `index`다. 트랜잭션의 첫 호출은 `parent`가 `null`이다. `idx_listInternalTransactions`는 첫 호출을 담지 않는다. v1 `getInternalTransactions`의 `index`는 트랜잭션 안의 순번이라 값이 다르다.
- 호출을 수집하지 않은 블록의 트랜잭션은 `-32051`이다. `idx_listExecutionCalls`는 범위의 한 블록이라도 빠지면 `-32051`이고 `data.missing`이 구간을 알려 준다(10진 문자열).
- 커서는 되감기 뒤에 `-32052`가 된다. `idx_listExecutionCalls`의 커서는 `limit`을 바꿔도 `-32052`다.

#### 토큰 전송

전송은 `token.transfers`가 `Transfer` 로그에서 읽은 것이다. topic이 3개면 ERC-20, 4개면 ERC-721이다. 다섯 메서드 모두 이 기능이 색인한 블록을 다 처리해야 답하고 아니면 `-32054`다. 체인의 native coin 컨트랙트는 토큰 전송에 들어가지 않는다.

| 메서드 | 파라미터 | 결과 |
| --- | --- | --- |
| `idx_getERC20Transfer` | `txHash`, `logIndex`(블록 안의 로그 번호) | 전송 또는 `null` |
| `idx_listERC20Transfers` | `token`, `from`, `to` 중 정확히 하나, `after`, `limit` | `transfers`. 블록과 로그 순서이며 오래된 것부터다 |
| `idx_getERC721Transfer` | `txHash`, `logIndex` | 전송 또는 `null` |
| `idx_listERC721Transfers` | `token`, `from`, `to` 중 정확히 하나, `after`, `limit` | `transfers` |
| `idx_getERC721Owner` | `token`, `tokenId`(256비트까지의 16진 수량) | 주소 또는 `null` |

- 전송 객체는 `token`, `from`, `to`, `value`(ERC-721은 `tokenId`), `transactionHash`, `blockNumber`, `logIndex`, `timestamp`다.
- `idx_getERC721Owner`는 마지막으로 색인한 블록의 소유자만 답한다. 컨트랙트에 묻지 않고 색인한 전송에서 얻는다. 태운 토큰은 zero 주소이고, 색인한 전송이 없는 토큰은 `null`이다.

#### Set code (EIP-7702)

| 메서드 | 파라미터 | 결과 |
| --- | --- | --- |
| `idx_getSetCodeAuthorization` | `txHash`, `authorizationIndex` | authorization 또는 `null` |
| `idx_listSetCodeAuthorizations` | `txHash`, `target`, `authority` 중 정확히 하나, `after`, `limit` | `authorizations`. `txHash`는 목록에 적힌 순서, 나머지는 최신순이다 |
| `idx_getSetCodeInfo` | `address` | `address`, `asTargetCount`, `asAuthorityCount`, `lastActivityBlock` |
| `idx_listSetCodeTransactions` | `blockNumber`(필수), `after`, `limit` | `transactions`. 블록 안의 순서다 |

- 앞의 세 메서드는 `aa.eip7702`가 필요하다(`-32054`). `idx_listSetCodeTransactions`는 저장한 블록에서 읽으므로 이 기능이 없어도 답한다. 마지막보다 높거나 저장돼 있지 않은 블록은 `-32000` `block not found`다.
- authorization 객체는 `transactionHash`, `blockNumber`, `blockHash`, `transactionIndex`, `authorizationIndex`, `chainId`, `address`(위임 대상), `nonce`, `yParity`, `r`, `s`, `authority`, `error`, `timestamp`다. 서명자를 복원하지 못했으면 `authority`는 `null`이다.
- v2는 authorization이 효력을 냈는지 답하지 않는다. 노드의 `eth_getCode`로 확인한다.
- zero 주소는 서명하지 않으므로 `authority`가 zero 주소인 목록은 비어 있다. `target`의 zero 주소는 위임을 지우는 authorization이다.
- `error`는 색인기가 하는 검사에서 걸린 이유(`recovery_failed`, `invalid_signature`, `nonce_overflow` 등)다. `null`이어도 효력을 냈다는 뜻은 아니다.
- `asTargetCount`, `asAuthorityCount`는 효력과 상관없이 모두 센다. 활동이 없으면 `lastActivityBlock`은 `null`이다.
- 전송 목록과 `target`, `authority` 목록의 커서는 만든 파라미터에만 쓸 수 있다. 다르면 `-32602`다.
- 페이지에 담을 항목을 저장소에서 읽지 못하면 빼지 않고 오류로 답한다. 다만 Pebble의 주소별 목록과 전송 목록은 마지막 페이지에서 읽지 못한 항목을 알아내지 못한다.

#### 컨트랙트 ABI

| 메서드 | 파라미터 | 결과 |
| --- | --- | --- |
| `idx_setContractABI` | `address`, `abi`(JSON 배열을 담은 문자열) | `true` |
| `idx_getContractABI` | `address` | `address`, `abi`, `events`, `functions` 또는 `null` |
| `idx_deleteContractABI` | `address` | `true` |
| `idx_decodeLog` | `address`, `topics`(4개까지), `data`(선택, 기본 빈 값) | `name`, `signature`, `args` 또는 `null` |

- 저장과 삭제는 v1처럼 `admin_abi` 스코프의 key가 필요하다. 저장은 있는 ABI를 바꾸고, 없는 ABI를 지워도 오류가 아니다. 크기와 중첩의 상한은 v1과 같다(1 MiB). v2는 JSON 배열 하나가 아닌 문자열을 `-32602`로 거절한다. `idx_getContractABI`와 `idx_decodeLog`는 v1이 저장한 글에서 첫 JSON 값만 읽고 `null`은 빈 배열로 답한다.
- `idx_decodeLog`는 저장한 ABI를 읽는다. ABI가 없거나 topic이 없거나 첫 topic의 이벤트가 ABI에 없으면 `null`이다. anonymous 이벤트는 찾지 않는다. topic 수나 `data`가 그 이벤트에 맞지 않으면 `-32602`다.
- `args`의 항목은 `name`, `type`, `indexed`, `hashed`, `value`다. 정수는 16진 수량(음수는 `"-0x..."`), 주소와 bytes는 소문자 hex, bool은 boolean, 배열은 배열, tuple은 구성원을 순서대로 담은 배열이다. 이름 없는 인자의 `name`은 `arg<위치>`(0부터)이고, `name`은 서로 같을 수 있다. indexed인 `string`, `bytes`, 배열, tuple은 로그에 hash만 있어 `hashed`가 `true`이고 `value`는 그 topic이다. UTF-8이 아닌 `string`은 대체 문자로 바뀐다.

### `wbft_*`와 `stablenet_*` 메서드

StableNet 바이너리(`indexer-stablenet`)의 v2에만 있고 파라미터를 이름으로만 받는다. 수량은 16진 문자열이다. 서비스가 센 개수는 JSON 정수다. `wbft_*`는 `stablenet.wbft`, `stablenet_*`는 `stablenet.system_contracts`가 색인한 블록을 모두 처리해야 답한다. 아니면 `-32054`다. 읽지 못한 기록이 있으면 일부를 빼지 않고 오류로 답한다.

| 메서드 | 파라미터 | 결과 |
| --- | --- | --- |
| `wbft_getBlockExtra` | `blockNumber`, `blockHash` 중 정확히 하나 | 블록의 WBFT 데이터 또는 `null` |
| `wbft_getEpoch` | `epochNumber`(선택, 기본 최신) | `{"epochNumber","blockNumber","validators","candidates"}` 또는 `null` |
| `wbft_getBlockSigners` | `blockNumber` | `{"blockNumber","blockHash","preparers","committers"}` 또는 `null` |
| `wbft_getValidatorSigningStats` | `validatorAddress`, `fromBlock`, `toBlock` | 서명과 제안 개수 |
| `stablenet_listActiveMinters` | `after`, `limit`(1~100, 기본 20) | `{"minters":[{"minter","configuredAllowance"}],"nextCursor"}` |
| `stablenet_getMinterAllowance` | `minter` | `{"minter","configuredAllowance"}` 또는 `null` |
| `stablenet_listBlacklistedAddresses` | `after`, `limit`(1~100, 기본 20) | `{"addresses":[...],"nextCursor"}` |
| `stablenet_getProposal` | `contract`, `proposalId` | proposal 또는 `null`. `null`은 색인을 시작한 뒤에 만든 그 번호의 proposal이 없다는 뜻이다 |
| `stablenet_listProposalVotes` | `contract`, `proposalId` | `{"votes":[...]}` |

#### WBFT

- `wbft_getBlockExtra`와 `wbft_getBlockSigners`는 마지막 블록보다 크거나 저장돼 있지 않은 높이에 `-32000` `block not found`로 답한다. 저장한 블록이지만 읽을 수 있는 extra가 없으면 `wbft_getBlockExtra`는 `null`이다.
- `preparedSeal`과 `committedSeal`은 노드가 본 그 블록의 seal이다. `prevPreparedSeal`과 `prevCommittedSeal`은 부모 블록의 것이다.
- 블록 N의 validator는 N-1 이하의 마지막 epoch 블록이 정한다. `wbft_getEpoch`의 `validators`는 `blockNumber` 다음 블록부터 다음 epoch 블록까지 서명한다. 순서는 seal bitmap의 순서다.
- 색인이 genesis에서 시작하지 않았으면 epoch 번호를 알 수 없다. `epochNumber`를 답에서 빼고, 번호로 묻는 요청은 `-32054`다. 색인이 genesis에서 시작했는데 genesis의 epoch을 읽지 못했으면 `-32603`이고 원인은 로그에 남는다.
- 블록의 서명자는 다음 블록이 기록한다. 마지막 블록, 블록 0처럼 기록이 없으면 `wbft_getBlockSigners`는 `null`이다. 아무도 서명하지 않았다는 뜻이 아니다.
- `wbft_getValidatorSigningStats`의 범위는 저장한 블록 10,000개까지다. 더 넓으면 `-32602`, 저장 범위 밖이면 `-32000`이다. `signingToBlock`은 서명 개수가 담은 마지막 블록이며 담은 것이 없거나 블록 0뿐이면 `null`이다. `blocksProposed`는 `toBlock`까지 센다. validator였던 적이 없는 주소는 모두 0이다.
- 블록과 그 기록을 읽는 동안 블록이 바뀌면 다시 읽는다. 계속 바뀌면 `-32603`이다.

#### 시스템 컨트랙트

- 목록과 값은 색인을 시작한 뒤의 이벤트만 담는다. genesis 상태의 minter와 blacklist는 없다.
- 두 목록의 순서는 EIP-55 표기 주소의 바이트 순서다.
- `configuredAllowance`는 마지막으로 설정한 값이다. mint해도 줄지 않는다. 설정한 적이 없거나 제거한 minter는 `null`이다.
- proposal의 `status`가 `approved`여도 실행에 실패해 체인에서는 `failed`일 수 있다. 이벤트가 구별하지 않는다. 찬성과 반대 개수는 저장된 값이 갱신되지 않아 답에 없다.
- `stablenet_listProposalVotes`는 투표를 voter 주소순으로 모두 준다. 투표는 member당 하나라 255개를 넘지 않는다. 투표도 proposal도 저장돼 있지 않으면 빈 배열이다.
- 색인을 시작하기 전에 만든 proposal의 투표가 저장돼 있으면 `-32054`(`stablenet.system_contracts`)다. 앞선 투표가 빠졌기 때문이다.
- `executedBlockNumber`는 `status`가 `executed`일 때만 있다.
- v0.4.0 이하로 색인한 데이터베이스는 실패한 실행을 `executed`로 저장했다. 다시 색인할 때까지 그렇게 답한다.
- `stablenet_getTotalSupply`와 `stablenet_listActiveValidators`는 제공하지 않는다. 저장한 값이 이름이 뜻하는 것과 다르다.

### v2의 로그와 필터

`eth_getLogs`, `eth_newFilter`, `eth_newBlockFilter`, `eth_newPendingTransactionFilter`, `eth_uninstallFilter`, `eth_getFilterChanges`, `eth_getFilterLogs`다. 파라미터는 순서로 받는다. v1의 응답과 인자 해석은 바뀌지 않는다.

- 필터는 두 경로가 함께 쓴다. 한쪽에서 만든 id를 다른 쪽에서 조회할 수 있다. 응답 형식은 조회한 경로를 따른다. v2의 로그는 v2 JSON 형식이다(주소와 hex는 소문자, `removed` 포함). `decode`로 만든 필터도 v2에서 조회하면 `decoded`가 없다.
- 필터 객체의 키는 `address`(주소 또는 주소 배열), `topics`, `fromBlock`, `toBlock`, `blockHash`뿐이다. `eth_newFilter`는 `blockHash`를 받지 않는다. 다른 키(`decode` 포함), 대소문자가 다른 키, 두 번 쓴 키는 `-32602`다. 값이 `null`인 키는 생략한 것과 같다.
- `fromBlock`, `toBlock`은 `latest`, `earliest`(블록 0), 0x 16진 수량이다. 10진 문자열, JSON 숫자, `pending`, `safe`, `finalized`는 `-32602`다. 생략하면 둘 다 `latest`다. v1 `eth_getLogs`의 `fromBlock` 기본값은 0이다.
- `toBlock`이 블록 0이면 최신까지가 아니라 블록 0까지다. `eth_getLogs`는 빈 배열을 돌려준다. `eth_newFilter`는 `-32602`로 거절한다.
- 두 끝을 모두 숫자나 `earliest`로 적었는데 `fromBlock`이 더 크면 `-32000`이다. 한쪽이 `latest`(생략 포함)이면 오류가 아니라 빈 배열이다.
- 주소, hash, topic은 0x를 붙인 정확한 길이만 받는다. topic 자리의 배열 안에는 `null`을 쓸 수 없다.
- `eth_getLogs`의 `blockHash`가 색인되지 않은 블록이면 `result: null`이다. v1은 `-32603`("block not found")이다.
- 블록 필터의 `eth_getFilterChanges`는 소문자 hex hash 배열이다. pending 트랜잭션 필터는 만들 수 있지만 색인기에 pending 트랜잭션의 출처가 없어 조회 결과가 항상 빈 배열이다.
- 블록, 행, 필터 수, 필터 크기의 상한과 오류 코드는 v1과 같다(아래 "요청 상한과 오류 코드").
- 필터의 `fromBlock`이 `latest`이면 만들 때의 높이로 고정된다. `toBlock`이 `latest`이면 고정하지 않아서, `eth_getFilterLogs`가 조회할 때의 최신 높이까지 읽는다(v1은 만들 때의 높이로 고정한다). 범위가 10,000블록을 넘으면 `-32060`이다. `eth_getFilterChanges`는 v1처럼 범위와 무관하게 새 블록을 따라간다.

### `notify_*` 메서드

v1 `notification_*`에 해당하는 v2 메서드다. v2에만 있고 파라미터를 이름으로만 받는다. key, `notify_write` 스코프, 소유 규칙은 v1과 같다. 다른 key의 설정은 없는 것처럼 보이고 operator key는 모두 본다.

| 메서드 | 파라미터 | 결과 |
| --- | --- | --- |
| `notify_listSettings` | `types`, `enabled`, `after`, `limit` | `{"settings":[...],"nextCursor":...}` |
| `notify_getSetting` | `id` | 설정 또는 `null` |
| `notify_createSetting` | `name`, `type`, `eventTypes`와 아래 설정 필드 | 설정 |
| `notify_updateSetting` | `id`, `name`, `eventTypes`와 아래 설정 필드 | 설정 |
| `notify_deleteSetting` | `id` | `true` |
| `notify_listNotifications` | `settingId`(필수), `status`, `eventTypes`, `after`, `limit` | `{"notifications":[...],"nextCursor":...}` |
| `notify_getNotification` | `id` | 알림 또는 `null` |
| `notify_getStats` | `settingId` | 전송 횟수 또는 `null` |
| `notify_listDeliveryHistory` | `notificationId`, `after`, `limit` | `{"attempts":[...],"nextCursor":...}` |
| `notify_testSetting` | `id` | 전송 결과 |
| `notify_retryNotification`, `notify_cancelNotification` | `id` | 바꾼 뒤의 알림 |
| `notify_checkExpressions` | `event`, `condition`, `payload`, `log`, `transaction`, `block` | `valid`, `notify`, `error`, `result`, `decoded` |

#### 값의 형식

- 결과의 필드 이름은 camelCase다. 시각은 UTC의 RFC 3339 문자열이고 없으면 `null`이다.
- 블록 번호, chain id, `minValue` 같은 체인의 수는 16진 문자열이다. 횟수, 비율, 시간은 JSON 숫자이고 단위를 이름에 담는다(`durationMs`, `successRatePercent`).
- 파라미터의 `filter.minValue`, `transaction.value`, `log.logIndex`, `block.number`, `block.timestamp`도 16진 문자열이다. v1의 `log.index`는 v2에서 `log.logIndex`다.
- `failedAttempts`는 만든 뒤 또는 마지막 재시도 요청 뒤에 실패한 횟수다.
- 주소와 해시 파라미터는 `0x`(소문자 x)로 시작해야 한다. `log.data`는 `0x`로 시작하는 바이트 단위 hex다.
- 선택 파라미터와 선택 필드는 `null`을 보내면 생략한 것과 같다. OpenRPC 문서의 스키마에도 `null`을 적는다.
- `payload.chainId`와 `payload.decoded`는 항상 있고 모르면 `null`이다. `payload.result`는 값이 있을 때만 있다.
- 조건이 없는 필터는 `filter: null`이다. `{}`를 보내도 `null`로 저장한다.
- `notify_getStats`의 `successRatePercent`는 성공과 실패가 모두 없으면 `null`이다. 평균 전송 시간은 답하지 않는다.
- `notify_checkExpressions`의 `notify`는 `log`나 `transaction` 표본이 없으면 `null`이다.

#### 답하지 않는 값

| 저장한 값 | 결과에 담는 것 |
| --- | --- |
| webhook secret | `hasWebhookSecret` |
| webhook URL | `hasWebhookURL`과 `webhookOrigin`(`scheme://host[:port]`) |
| Slack webhook URL | `hasSlackWebhookURL`과 `slackWebhookOrigin`(`scheme://host[:port]`) |
| webhook 헤더 | 헤더 이름 목록 `webhookHeaderNames` |
| 목적지가 보낸 응답 본문 | 담지 않는다 |
| 전송 오류 문구 | Slack 응답 부분을 빼고, URL은 scheme과 host로 줄인다 |

URL의 경로와 query에는 토큰이 담길 수 있어 operator key에도 답하지 않는다. 그래서 같은 host를 쓰는 두 설정은 `name`과 `id`로만 구분한다. 이메일 주소는 그대로 답하고, 알림의 `payload`는 이벤트 데이터 그대로다.

#### 설정 필드와 갱신 규칙

`notify_updateSetting`은 보낸 필드만 바꾼다. 읽을 때 받지 못하는 secret은 다시 보내지 않아도 남는다.

| 필드 | 생략 또는 `null` | 빈 값 |
| --- | --- | --- |
| `name` | 그대로 | `""`는 `-32602` |
| `enabled` | 그대로(생성할 때는 `true`) | 없음 |
| `delivery` | 그대로 | `""`는 `durable` |
| `payloadVersion` | 그대로(생성할 때는 `v2`) | `""`는 `v2` |
| `condition`, `payload` | 그대로 | `""`는 지운다 |
| `channels` | 그대로 | `[]`는 지운다 |
| `eventTypes` | 그대로 | `[]`는 `-32602`. 모르는 값, `""`, 겹친 값도 `-32602` |
| `filter` | 그대로 | 객체를 보내면 필터 전체를 바꾼다. `{}`는 필터를 지운다 |
| `destination` | 그대로 | `{}`는 아무것도 바꾸지 않는다 |
| `destination`의 각 필드 | 그대로 | `""` 또는 `[]`는 그 필드만 지운다 |

- v1은 `destination` 객체를 보내면 목적지 전체를 바꾼다. 그래서 보내지 않은 secret, 헤더, 이메일 참조 주소가 지워진다. v2는 필드별로 바꾼다.
- 같은 설정을 동시에 갱신하면 전체를 읽어 바꾸고 저장하므로 마지막 갱신만 남는다.
- webhook 헤더와 이메일 참조 주소는 v2에서도 설정하는 파라미터가 없다. 저장돼 있으면 남는다.
- 저장한 값과 다른 `webhookURL`을 보낼 때는 다음을 지킨다. host가 같아도 마찬가지다. 같은 URL을 다시 보내면 아무것도 바뀌지 않는다.
  - secret이 저장돼 있으면 `webhookSecret`도 보낸다. 새 값이나 `""`(삭제)다. 없으면 `-32602`다.
  - webhook 헤더가 저장돼 있으면 v2에서는 URL을 바꿀 수 없다. `-32602`이므로 설정을 새로 만든다.
- Slack 요청에는 저장한 secret이나 헤더를 싣지 않으므로 Slack URL에는 이 규칙이 없다.
- `type`은 바꿀 수 없다.

#### 목록의 순서와 페이지

`limit`은 1~100이고 기본은 20이다. 커서는 마지막 항목의 위치를 담으므로 항목이 늘거나 줄어도 남은 항목이 한 번씩 나온다.

- 설정은 id 순이다.
- 알림은 `settingId`가 가리키는 설정의 것만, 최신순으로 준다. 여러 설정의 알림을 한 번에 받는 방법은 없다.
- 전송 이력은 시도 번호 순이다. 재시도를 요청하면 번호가 1부터 다시 시작해 이전 기록을 덮어쓴다(v1과 같다).
- `nextCursor`는 그 메서드와 그 조건의 목록에만 쓴다. 다른 목록이나 다른 조건에 보내면 `-32602`다.
- 알림 목록은 한 요청에서 최대 1,000건을 읽는다. 조건에 맞는 것이 적으면 페이지가 짧거나 비어도 `nextCursor`가 있다. `null`이 될 때까지 읽는다.
- 설정 목록에는 읽는 건수의 상한이 없다. 상한에서 끊으면 커서에 다른 key의 설정 id가 담기기 때문이다.
- 없거나 다른 key의 `settingId`, `notificationId`를 지정하면 빈 목록이다. 커서는 이때도 검사한다.

#### 재시도와 취소

`notify_retryNotification`은 `failed`나 `cancelled`인 알림만, `notify_cancelNotification`은 `pending`이나 `retrying`인 알림만 바꾼다. 다른 상태는 `-32602`이고 `data`가 현재 상태를 알려 준다. 취소한 알림은 다시 보내지 않는다. 이미 전송 중인 알림은 도착할 수 있고, 그러면 `sent`가 된다.

#### 오류

| 상황 | 코드 |
| --- | --- |
| key가 없다, 스코프가 없다 | `-32001`, `-32002` |
| 알림이 꺼져 있다 | `-32054` `notifications are not enabled`, `data.feature`는 `notifications` |
| 없거나 다른 key의 것을 바꾸거나 지우거나 보낸다 | `-32602`, `data`는 `setting not found` 또는 `notification not found` |
| 설정 값이나 표본을 받을 수 없다 | `-32602`, `data`가 이유다 |
| key의 설정 수가 상한이다 | `-32060` |
| 저장한 기록을 읽을 수 없다 | `-32603`. 목록에서 빼지 않는다 |

- `notify_testSetting`은 전송이 실패해도 오류가 아니라 `success: false`인 결과다.
- 설정 기록 하나를 읽을 수 없으면 소유자를 알 수 없어 모든 key의 `notify_listSettings`가 `-32603`이 된다. 서버 로그가 그 기록의 저장 key를 알려 준다.
- `notify_listNotifications`는 지정한 설정만 읽으므로 다른 설정의 손상에 영향받지 않는다.

### 오류 코드 표

모든 버전이 쓰는 코드다. v2의 OpenRPC 문서는 이 표를 `components.errors`에 싣는다. `message`는 대표 문구이며 실제 응답은 더 자세할 수 있다.

| 코드 | 이름 | 뜻 |
| --- | --- | --- |
| `-32700` | `ParseError` | 읽을 수 있는 JSON이 아니다 |
| `-32600` | `InvalidRequest` | 요청 객체가 아니거나 배치가 비었거나 너무 크다 |
| `-32601` | `MethodNotFound` | 그 프로토콜에 없는 메서드다 |
| `-32602` | `InvalidParams` | 메서드가 받는 인자가 아니다 |
| `-32603` | `InternalError` | 서버가 실패했다 |
| `-32000` | `FilterNotFound` | 필터가 없다 |
| `-32000` | `InvalidBlockRange` | 시작 블록이 끝 블록보다 크다 |
| `-32000` | `BlockNotFound` | 잔액을 물은 블록이 마지막보다 크거나 저장돼 있지 않다 |
| `-32000` | `BalanceNotAvailable` | 답할 잔액이 저장돼 있지 않다. 색인한 블록이 바꾼 적 없는 계정이거나 상태가 담지 않는다 |
| `-32001` | `Unauthorized` | API key가 필요하다 |
| `-32002` | `Forbidden` | API key에 필요한 스코프가 없다 |
| `-32005` | `RateLimited` | 배치가 속도 제한을 넘는다 |
| `-32050` | `SnapshotUnavailable` | 저장한 데이터를 한 시점으로 읽을 수 없다 |
| `-32050` | `ExecutionCallsUnavailable` | 호출을 읽지 못했거나 다 읽기 전에 요청이 끝났다 |
| `-32051` | `ExecutionCallsNotCollected` | 요청한 범위의 호출을 수집하지 않았거나 저장소가 실행 수집 모드가 아니다 |
| `-32052` | `ExecutionCallCursorStale` | 호출 커서가 저장한 데이터와 맞지 않는다 |
| `-32053` | `AddressIndexIncomplete` | `address.index`가 꺼져 있거나 색인한 블록을 모두 처리하지 못했다 |
| `-32054` | `IndexIncomplete` | 메서드가 읽는 기능이나 색인이 꺼져 있거나 요청한 범위를 다 담지 못한다. `data.feature`가 이름이다. 알림이 꺼져 있으면 message가 `notifications are not enabled`다 |
| `-32060` | `LimitExceeded` | 블록, 행, 필터 수, key의 알림 설정 수 또는 배치 응답 크기가 상한을 넘는다 |
| `-32061` | `RequestTimeout` | 요청의 호출들이 실행 시간 상한을 넘었다 |
| `-32062` | `ServerBusy` | 통계 query가 상한만큼 실행 중이라 시작하지 못했다. 다시 보낼 수 있다 |

### 호출 메트릭

`/metrics`의 `api_jsonrpc_calls_total{protocol, method}`는 호출을 센다. 배치는 항목마다 하나다. 거절한 호출도 센다. `method`는 그 프로토콜에 등록된 이름이고, 그 밖의 이름이나 거절한 요청 객체는 `unknown`이다. 파싱 오류, 빈 배치, 100개를 넘는 배치, 속도 제한으로 실행하지 않은 배치, HTTP 단계에서 거절한 요청(API key, 속도 제한)은 세지 않는다. 체인 레이블은 없다.

### 컨트랙트 ABI 등록

`setContractABI`와 `deleteContractABI`(스코프 `admin_abi`)는 ABI를 저장하고, 같은 체인의 GraphQL과 JSON-RPC 로그 decode에 다음 요청부터 반영한다. 멀티체인의 체인끼리는 ABI를 나누지 않는다. 저장이 실패하면 `-32603`이고 decode에 쓰는 ABI는 바뀌지 않는다. 저장된 ABI는 핸들러를 만들 때 한 번 읽는다. 따라서 같은 데이터베이스를 쓰는 다른 프로세스가 바꾼 ABI는 다시 시작하기 전까지 반영하지 않는다(`node.role: api` 프로세스 포함).

### OpenRPC 문서

서버는 제공하는 메서드를 OpenRPC 1.3.2 문서로 설명한다. v1 경로의 `rpc.discover` 메서드와 `GET /openrpc.json`(멀티체인은 `GET /chains/{id}/openrpc.json`)이 같은 문서를 돌려준다. v2는 `/rpc/v2`의 `rpc.discover`와 `GET /rpc/v2/openrpc.json`(멀티체인은 `/chains/{id}/rpc/v2/openrpc.json`)이다. v2 문서는 `info.version`이 `2.0.0`이고 `components.errors`와 `components.schemas`가 있다.

v2 문서는 이 저장소의 모든 메서드의 결과를 `result.schema`에 설명한다. 확장 프로젝트가 더한 메서드는 `Spec.Result`를 적었을 때만 설명이 있다. 함께 쓰는 모양은 `components.schemas`에 있고 `$ref`로 가리킨다.

- 모양은 `Block`, `Transaction`, `Receipt`, `Log`, `AccessListEntry`, `Authorization`, `Withdrawal`이다.
- `required`는 항상 쓰는 필드다. 값이 `null`일 수 있는 필드는 스키마에 `null`이 함께 적혀 있다.
- 체인이 더하는 최상위 필드는 그 체인을 링크한 바이너리의 문서에만 있다. `extensions`는 어떤 키든 담는 객체다.
- 공개한 결과에는 필드를 더할 수만 있다. 필드 제거, 타입이나 `null` 허용 여부의 변경, 필수를 선택으로 바꾸기는 하지 않는다. `enum`, `anyOf`, `pattern`, 범위를 넓히는 것도 하지 않는다.
- 따라서 클라이언트는 모르는 필드를 무시해야 한다.

아래 설명은 v1 문서 기준이다.

```bash
curl -s http://127.0.0.1:8080/openrpc.json
```

- 제공 조건과 인증은 `/rpc`와 같다. JSON-RPC를 끈 서버, `indexer.mode: declared`, `node.role: ingest`에는 없다. `/rpc` 경로를 바꿔 조립한 서버에서도 문서 경로는 `/openrpc.json`이다.
- 문서는 핸들러를 만들 때 한 번 만든다. 같은 빌드 구성에서는 바이트가 같다. `info.version`은 빌드 버전이 아니라 프로토콜 버전 `1.0.0`이다.
- GET 응답에는 `ETag`와 `Cache-Control: no-cache`가 있다. `If-None-Match`가 같으면 304다.
- 파라미터의 이름, 필수 여부, JSON Schema를 싣는다. 결과의 모양은 아직 설명하지 않으므로 모든 메서드의 `result.schema`가 `{}`다.
- `paramStructure`가 `by-name`인 메서드는 인자가 모두 선택이어도 `params`에 객체(`{}`)를 보낸다. `params`를 빼면 `-32602`다. `notification_getSettings`, `notification_list`는 빼도 된다. `paramStructure`가 없는 메서드는 `params`를 읽지 않는다.
- 스키마의 `pattern`은 핸들러가 거절하는 형식만 적는다. `pattern`이 없는 주소·해시는 설명에 적은 형식(20바이트, 32바이트 hex)으로 보낸다. 조건에 따라 필수가 되는 인자는 `description`에 적는다.
- 선택 인자와 객체의 선택 필드는 `null`을 보내면 생략한 것과 같다. `notify_*`를 빼면 스키마에는 `null`을 적지 않았다. 예외는 세 가지이며 `null`이 `-32602`다. `getExecutionCalls`의 모든 인자, `deleteContractABI`의 `address`, `getTransactionsByAddressFiltered`의 `filter.minValue`, `maxValue`, `txType`, `successOnly`다.
- 스키마를 통과해도 거절될 수 있다. `offset`의 상한(`api.max_offset`)처럼 설정에 따라 다른 값은 스키마에 없다. 블록 범위의 크기처럼 두 인자를 함께 보는 조건도 없다. 아래 요청 상한을 본다. 정수 인자는 `1.0`처럼 소수점을 붙이지 않는다.
- 확장 필드: `x-access`는 `read` 또는 `mutate`다. `x-scope`는 API key에 필요한 스코프이며 key가 필요 없으면 없다. `x-undocumented`는 설명 없이 등록한 메서드이며 `params`가 비어 있어도 인자를 받을 수 있다. 현재 StableNet 확장 메서드가 여기에 해당한다.

### 노드에 묻는 GraphQL 필드와 `extensions.snapshot`

PostgreSQL 실행 수집 모드에서 GraphQL query는 하나의 read snapshot 안에서 DB를 읽는다. 다음 필드는 snapshot을 닫은 뒤에 노드에 묻는다.

- 최상위 필드 `contractCall`, `transactionStatus`, `internalTransactionsRPC`, `liveBalance`
- `addressOverview`의 `currentBalance`, `nonce`, 그리고 색인한 생성 기록이 없는 주소의 `isContract`

이 필드를 고른 query의 응답에는 `extensions.snapshot.height`(문자열)가 붙는다. DB에서 읽은 값의 높이다. 노드에서 읽은 값은 요청 시점의 최신 값이므로 이 높이와 다를 수 있다. 노드 필드만 고른 query는 snapshot을 잡지 않고 `extensions.snapshot`도 없다. 따라서 상태를 rewind하는 동안에도 노드의 답을 돌려준다. `contractCall`이 `abi` 없이 읽는 저장 ABI는 실행 상태가 아니므로 그때도 같게 읽는다. DB 필드가 함께 있으면 rewind 중에는 전처럼 query 전체가 오류다. 그 밖의 query와 다른 수집 모드의 응답은 바뀌지 않는다. 실행 시간 상한 하나가 두 부분에 함께 걸린다. mutation은 snapshot을 쓰지 않는다.

`tokenBalances`는 잔액을 snapshot에서 읽고, 저장소에 metadata가 없는 token만 snapshot을 닫은 뒤 노드에 묻는다. 이렇게 읽은 metadata는 저장하지 않는다. `tokenType` 필터는 노드가 답한 종류까지 보고 거른다. 이 필드를 고른 응답에도 `extensions.snapshot.height`가 붙는다.

### 토큰 이름과 URI의 길이

컨트랙트는 어떤 길이의 문자열이든 답할 수 있다. 그래서 토큰의 `name`과 `symbol`은 앞의 256자만 저장한다. `baseURI`가 2,048바이트를 넘으면 비워 둔다. 잘린 URI는 다른 주소가 되기 때문이다. 내용을 그대로 담은 긴 `data:` URI가 여기에 해당한다. 이미 저장한 값은 다시 인덱싱해야(`--reindex`) 바뀐다.

### 토큰 잔액의 native coin

`tokenBalances`의 항목은 컨트랙트 주소 순서이고, native 잔액을 보여 주는 토큰은 맨 뒤에 온다. `tokenBalances`는 native coin 컨트랙트의 `Transfer` 로그를 합산하지 않는다. 체인이 native 잔액을 보여 주는 토큰을 정의하면 그 토큰의 항목은 로그 합이 아니라 native 잔액이다. 토큰의 decimals에 맞춰 0 쪽으로 버린다.

| 체인 | 토큰 | decimals | 항목의 잔액 |
| --- | --- | --- | --- |
| StableNet | `0x0000000000000000000000000000000000001000` | 18 | `addressBalance`와 같다 |
| Arc | `0x3600000000000000000000000000000000000000` (USDC) | 6 | `addressBalance`를 10^12로 나눈 몫 |

몫이 0이거나 색인이 잔액을 알 수 없으면 항목이 없다. 그래서 Arc에서 `addressBalance`가 10^12보다 작으면 0이 아니어도 USDC 항목이 없다. Arc의 `erc20TransfersByToken`은 `0x3600..`의 전송을 그대로 보여 주지만, 그 합은 잔액과 다르다. native 전송과 gas는 `0x3600..` 로그를 남기지 않는다.

Arc 항목의 `name`과 `symbol`은 저장된 토큰 metadata에서 읽고, 없으면 노드에 묻는다. 노드에는 컨트랙트 bytecode에서 토큰 표준을 알아낼 수 있을 때만 묻는다(proxy이면 알아내지 못할 수 있다). 값을 얻지 못하면 비어 있고 항목은 그대로 있다. `decimals`는 항상 6이고 `tokenType`은 `ERC20`이다.

색인이 잔액을 알 수 없는 것은 `balance.native`가 꺼져 있거나 backfill이 끝나지 않은 경우다. 실행 모드에서는 account journal이 다루지 않는 주소가 그렇다. 잔액 기록이 없는 주소를 조회하면 `addressBalance`처럼 노드에서 genesis 잔액을 읽을 수 있다.

`addressBalance`(JSON-RPC `getAddressBalance`)는 조회한 블록까지 잔액 기록이 없는 주소에 genesis 잔액을 답한다. 최신 잔액이나 1,000번보다 낮은 블록을 조회할 때만 그렇다. 이 값은 저장하지 않으므로 `balanceHistory`에는 나오지 않는다. 노드가 실패를 답하거나 5초 안에 답하지 않으면 0을 답하고, 30초가 지난 뒤의 조회에서 다시 읽는다. 실행 모드에서는 노드에 묻지 않고 account journal의 잔액만 답한다. genesis가 아닌 블록부터 색인했으면 그 전의 변경은 빠져 있다. 노드의 현재 잔액은 `liveBalance`로 읽는다.

### 요청 상한과 오류 코드

GraphQL 깊이·복잡도(`api.graphql.max_depth`, `max_complexity`), 속도 제한(`api.rate_limit`), 클라이언트별 필터 수(`api.jsonrpc.max_filters_per_client`), GraphQL 구독 연결 수와 연결당 구독 수(`api.graphql.max_subscription_connections`, `max_subscriptions_per_connection`), 구독 재개 읽기 수와 클라이언트별 구독 연결 수, `connection_init` 대기 시간(`api.subscription_max_catch_up_reads`, `max_subscription_connections_per_client`, `subscription_init_timeout`), 목록 `offset` 상한(`api.max_offset`)은 설정으로 바꾼다. 나머지는 고정값이며 [설정](CONFIG.md)에 이유와 함께 적혀 있다.

| 상한 | 값 | 넘었을 때 |
| --- | --- | --- |
| `/graphql` 본문 | 1 MiB | HTTP 413, `extensions.code: REQUEST_TOO_LARGE` |
| GraphQL 깊이·복잡도 | `max_depth` 15, `max_complexity` 5000 | `QUERY_TOO_DEEP`, `QUERY_TOO_COMPLEX` (HTTP 200) |
| GraphQL query 실행 시간 (연결 대기 포함) | `api.graphql.max_execution_time`, 기본 12s (`0s` 제한 없음) | 데이터 없이 오류 1개, `extensions.code: QUERY_TIMEOUT`, `extensions.limit`(`"12s"` 형식) (HTTP 200, REST `/v1`은 HTTP 503). mutation과 구독에는 적용하지 않는다 |
| 동시에 실행하는 통계 query (체인마다, GraphQL·REST·JSON-RPC 합산) | `api.max_concurrent_statistics`, 기본 2 (`0` 제한 없음) | 최대 5초 기다린 뒤 거절한다. 아래 "통계 query의 동시 실행" 참고 |
| GraphQL 구독 연결 수 (서버 전체) | `max_subscription_connections`, 기본 0(제한 없음) | HTTP 429, `{"code":"SUBSCRIPTION_REFUSED"}` |
| 연결당 GraphQL 구독 수 | `max_subscriptions_per_connection`, 기본 0(제한 없음) | 그 id에 `error`, `TOO_MANY_SUBSCRIPTIONS` |
| 클라이언트 주소마다 GraphQL 구독 연결 수 | `api.max_subscription_connections_per_client`, 기본 0(제한 없음) | HTTP 429, `{"code":"SUBSCRIPTION_REFUSED"}` |
| `connection_init` 대기 시간 | `api.subscription_init_timeout`, 기본 0(제한 없음) | close 4408 |
| `fromSequence` 재개의 읽기 대기 (차례 포함) | 10초, 동시 읽기 `api.subscription_max_catch_up_reads` 2 | 그 id에 `error`, `RETRY_LATER`, `extensions.retryAfterMs` |
| 목록 `offset` | `api.max_offset` 10,000 (GraphQL, JSON-RPC, REST) | GraphQL `OFFSET_TOO_LARGE` (HTTP 200), JSON-RPC `-32602`(`data.code: OFFSET_TOO_LARGE`), REST HTTP 400 |
| JSON-RPC 실행 시간 (HTTP 요청마다, 배치는 함께 쓴다) | `api.jsonrpc.max_execution_time`, 기본 12s (`0s` 제한 없음) | `-32061` "request exceeded the execution time limit of 12s" (HTTP 200) |
| `/api` POST 본문 | 2 MiB | HTTP 413, Etherscan 형식 `status: "0"` |
| JSON-RPC 본문, 배치 | 2 MiB, 100개 | 파싱 오류, `InvalidRequest` |
| JSON-RPC 배치 응답 크기 (모든 버전) | 항목 응답을 인코딩한 합 32 MiB | 넘긴 항목과 그 뒤 항목은 `-32060` "response too large" |
| JSON-RPC 배치 속도 | 항목마다 토큰 1개 | HTTP 429, `Retry-After: 1`, `-32005` |
| `eth_getLogs`, `eth_getFilterLogs` | 10,000블록, 10,000행 | `-32060` |
| 활성 필터 | 서버 전체 4,096개, 클라이언트 주소마다 64개(`max_filters_per_client`) | `-32060` |
| 로그 필터 크기 (`eth_newFilter`, `eth_getLogs`) | 토픽 자리 4개, 자리마다 값 1,000개, 주소 1,000개 | `-32602` |
| 알림 스트림 클라이언트 메시지 | 4 KiB | close 1009 |

배치 응답 크기는 항목의 응답을 인코딩한 바이트를 순서대로 더해 본다. 32 MiB를 넘기게 한 항목은 실행은 됐지만 결과를 버리고 오류로 답한다. 그 뒤의 항목은 실행하지 않는다(뒤에 있는 v2 notification도 실행하지 않고 답하지 않는다). 앞의 항목은 그대로 답한다. 각 오류는 자기 `id`를 가지며 합에는 넣지 않는다. 단일 호출에는 이 상한이 없다.

JSON-RPC 실행 시간은 요청 본문을 읽은 뒤부터 센다. 배치의 호출은 이 시간을 함께 쓴다.

- 시간 안에 끝난 호출의 응답은 그대로 보낸다. 실행 중이던 호출과 아직 시작하지 않은 호출은 `-32061`로 답한다. 답하지 않는 v2 notification은 전처럼 답하지 않는다.
- 시간이 지난 뒤에 끝난 조회의 결과는 성공이어도 버린다. 다 읽지 못한 값이 빠졌을 수 있기 때문이다.
- 데이터를 바꾸는 메서드(`notification_*`의 변경, `setContractABI`, `deleteContractABI`)는 시작했으면 끊지 않고 결과를 답한다. 시간이 지난 뒤에는 시작하지 않는다.
- 시간이 지나 id나 변경분을 답하지 못한 호출은 필터를 남기지 않고 읽은 위치도 옮기지 않는다. 다음 `eth_getFilterChanges`가 같은 변경분을 돌려준다. 필터를 이미 바꾼 호출은 늦어도 성공을 답한다.
- `-32060`과 달리 요청이 너무 크다는 뜻은 아니다. 다시 보낼 수 있다. 배치는 나눠 보내고, 조회는 범위를 줄이면 시간 안에 끝날 가능성이 높아진다.
- 클라이언트가 먼저 연결을 끊으면 전처럼 아무것도 쓰지 않는다.

#### 통계 query의 동시 실행

범위나 체인 전체의 블록 또는 기록을 읽어 계산하는 query를 통계 query라고 부른다. 페이지 크기와 상관없이 비용이 커지고, 실행하는 동안 DB 연결 하나를 잡는다. 행 수만 세는 필드(`tokenCount`, 목록의 `totalCount` 등)는 통계 query가 아니다. 그래서 체인마다 동시에 실행하는 수를 `api.max_concurrent_statistics`로 제한한다.

대상은 다음과 같다.

- GraphQL: `gasStats`, `addressGasStats`, `addressStats`, `topAddressesByGasUsed`, `topAddressesByTxCount`, `topMiners`, `networkMetrics`, `tokenBalances`
- StableNet GraphQL: `feeDelegationStats`, `topFeePayers`, `feePayerStats`, `validatorStats`, `allValidatorStats`, `validatorSigningStats`, `allValidatorsSigningStats`, `validatorSigningActivity`, `validatorParticipation`, `epochs`
- StableNet JSON-RPC: `getValidatorSigningStats`, `getAllValidatorsSigningStats`, `getValidatorSigningActivity`
- REST: `/v1/addresses/{address}/tokens`, `/v1/stats/miners`, `/v1/stats/network`

검증자 통계의 목록(`allValidatorStats`, `allValidatorsSigningStats`, `getAllValidatorsSigningStats`)은 주소 순서다. `topFeePayers`는 거래 수가 많은 순서이고, 거래 수가 같으면 주소 순서다. `toBlock`이 최신 블록보다 높으면 제안한 블록은 최신 블록까지만 센다. `totalBlocks`와 `proposalRate`는 요청한 범위로 계산한다.

예외는 `validatorStats`, `allValidatorStats`, `validatorParticipation`의 `totalBlocks`다. 검증자의 서명 기록이 있는 블록 수이고, `validatorParticipation`의 수는 모두 요청한 페이지의 것이다. 블록의 서명은 다음 블록이 저장될 때 기록되므로 최신 블록의 서명은 아직 없다. 제안한 블록 수(`blocksProposed`)에는 최신 블록도 들어간다.

`validatorStats`와 `allValidatorStats`의 `lastProposedBlock`, `lastCommittedBlock`, `lastSeenBlock`은 요청한 범위 안의 값이다. `lastSeenBlock`은 제안했거나 commit에 서명한 마지막 블록이다. 해당하는 블록이 없으면 `null`이다.

`allValidatorStats`는 요청한 범위에서 서명 기록이 있거나 블록을 제안한 검증자를 나열한다. 제안만 한 검증자의 `totalBlocks`는 0이다. `allValidatorsSigningStats`와 `getAllValidatorsSigningStats`는 서명 기록이 있는 검증자만 나열한다.

`consensusData`의 `validators`와 `epochInfo`는 그 블록에 적용되는 epoch의 것이다. 블록 N에는 N-1 이하의 마지막 epoch 블록에 기록된 검증자 집합이 적용된다. epoch 블록 자신은 이전 집합을 보여 준다. `isEpochBoundary`는 다음 집합(epoch 정보)을 담은 블록에서만 `true`이다. 그 블록이 담은 정보는 `wbftBlockExtra`의 `epochInfo`로 읽는다. genesis와, 저장한 첫 epoch 블록까지의 블록(색인을 중간부터 시작한 경우)은 `epochInfo`가 `null`이고 `validators`가 비어 있다. 이때는 참여 정도를 알 수 없어 `participationRate`는 0, `isHealthy`는 `false`이고 `missedPrepare`와 `missedCommit`은 비어 있다.

통계와 합의 데이터 query는 저장된 기록을 읽거나 해석하지 못하면 오류를 답한다. 그 기록을 뺀 값은 답하지 않는다.

동작은 다음과 같다.

- 요청 하나는 통계 필드를 몇 개 고르든 자리 하나를 쓴다. `@skip`·`@include`는 계산하지 않고, 고른 필드는 모두 센다.
- JSON-RPC 배치는 통계 호출마다 자리를 하나씩 차례로 쓴다.
- 자리가 없으면 최대 5초 기다린다. 기다리는 동안에는 DB 연결을 잡지 않는다. 기다리는 순서는 보장하지 않는다.
- 기다리는 시간은 실행 시간 상한에 포함된다. 기다리다 상한에 닿으면 `QUERY_TIMEOUT`(JSON-RPC `-32061`)이다.
- 거절 응답:
  - GraphQL: HTTP 200, `data` 없이 오류 1개, `extensions.code: RETRY_LATER`, `extensions.retryAfterMs: 2000`
  - REST: HTTP 503, `Retry-After: 2`, `Cache-Control: no-store`
  - JSON-RPC: `-32062`, `data: {"code": "RETRY_LATER", "retryAfterMs": 2000}`
- mutation, 구독, introspection, 통계 필드가 없는 query는 영향을 받지 않는다.

v1의 `eth_getLogs`는 `toBlock`이 0이나 `earliest`이면 최신 높이까지로 본다. 10,000블록을 넘는 체인에서는 `fromBlock`을 주어야 한다. `fromBlock`이 `toBlock`보다 크면 오류 `-32000`("invalid block range params")이다(`eth_newFilter`도 같다). 색인된 블록이 없으면 빈 결과다. `eth_getFilterChanges`는 이 상한을 받지 않는다.

### GraphQL 인자 오류

내장 GraphQL 조회와 알림 설정 API가 주소·해시·정수 인자를 거절하면 오류에 `extensions.code: INVALID_ARGUMENT`와 `extensions.argument`가 붙는다. `argument`는 인자 이름이고 input 객체의 필드는 `filter.fromBlock`처럼 점으로 잇는다. 비었거나 빠진 필수 인자도 같다. 메시지는 전과 같다. 스키마가 non-null로 선언한 인자를 생략하면 해석기 전에 라이브러리가 거절하므로 `extensions`가 없다. 범위의 순서가 뒤집혔으면 `argument`는 아래쪽 경계의 이름이다. 잘못된 `pagination.after`(`invalid pagination cursor`), 컨트랙트 검증(`contractVerification`, `verifyContract`), 실행 조회(`execution...`), 구독, 체인과 기능 확장의 조회에는 아직 붙지 않는다.

현재 스키마의 인자 타입은 `String`이다. 대부분의 주소·해시 인자는 형식을 검사하지 않는다. 길면 앞을 자르고 짧으면 0으로 채워 다른 값으로 조회하므로, 클라이언트가 형식을 확인해 보내야 한다. 위 규칙을 따르는 조회 가운데 40자리 16진수(`0x`는 없어도 된다)만 받는 것은 `tokenBalances(address)`와 `contractCall(address)`이다. 알림 설정의 필터, 컨트랙트 검증, 구독은 각자 형식을 검사한다.

JSON-RPC 인증 오류 코드는 다음과 같다.

| 코드 | 뜻 |
| --- | --- |
| `-32001` | API key가 필요한 메서드를 key 없이 호출했다. |
| `-32002` | API key에 그 메서드가 요구하는 스코프가 없다(Forbidden). |

### 노드를 읽지 못할 때

`contractCall`, `transactionStatus`, `internalTransactionsRPC`, `liveBalance`처럼 노드를 읽는 조회가 노드의 답을 받지 못하면 메시지는 `the node could not be read, retry later`로 고정이다. 앞에는 전처럼 `contract call failed: `, `failed to get transaction: ` 같은 조회별 머리말이 붙는다. `dexOrderBook`의 `reconciliation.error`도 같다. 노드가 JSON-RPC 오류로 답한 것(예: `execution reverted`), 인자·ABI 오류, `RATE_LIMITED`, `CIRCUIT_OPEN`, 요청 자체의 취소는 전과 같은 메시지다. 원인은 서버 로그에 남고(`dexOrderBook`은 debug 수준) 노드 URL은 scheme과 host만 적는다.

### 컨트랙트 호출의 ABI

`contractCall(abi)`는 호출하는 메서드의 타입만 읽는다. ABI는 1 MiB, 타입 문자열과 인자·필드 이름은 256바이트, 배열과 튜플의 중첩은 16단계, 이름이 같은 메서드는 128개까지 받는다. 넘으면 `failed to parse provided ABI: ...`로 답한다. 길이가 0인 배열 타입(`T[0]`), 필드가 없는 튜플, 이름이 같은 필드가 둘인 튜플도 같은 오류다. 셋 다 Solidity 컴파일러가 만들지 않는 타입이다. 배열과 튜플 인자는 받지 않는다. `setContractABI`는 크기, 중첩, 이름, `T[0]`에 같은 상한을 적용하고, 상한을 넘는 저장된 ABI는 시작할 때 경고를 남기고 건너뛴다.

컨트랙트의 답이 타입과 맞지 않거나 1 MiB를 넘으면 `result` 없이 `decoded: false`와 `rawResult`만 답한다. 여러 오프셋이 같은 값을 가리켜 답의 크기보다 값이 훨씬 많아지는 데이터도 같다.

### 저장소를 읽지 못할 때

GraphQL(`POST`, `GET`, 구독)과 REST는 저장소 실패를 `internal error`라는 고정 문구로 답한다. 연결 끊김, 질의 실패, 저장된 행을 풀지 못한 경우가 여기에 든다. 메일 서버의 응답처럼 서버 쪽에서 난 다른 라이브러리의 오류와 해석기의 panic도 같다. 오류의 `path`, `locations`, `extensions`는 전과 같고 원인은 서버 로그에 남는다. 인덱서가 직접 쓴 문구와 요청의 입력(JSON, hex, ABI, CEL, URL)에 관한 해석 오류는 전과 같다.

JSON-RPC도 같다. `code`와 `message`는 전과 같고 `data`가 `internal error`다. `-32050`(`query snapshot unavailable`)은 `data.reason`이 `internal error`이고, `execution rewinding`처럼 인덱서가 직접 쓴 이유는 그대로다. 블록 번호 `latest`, `pending`을 정하려고 저장소를 읽다 실패한 `-32602`도 `data`가 `internal error`다. 요청 본문을 읽다 난 네트워크 오류의 `-32700`도 같다. 원인은 서버 로그에 남는다. 메서드에서 난 원인은 메서드 이름과 함께 남는다.

Etherscan API는 오류를 조회별 고정 문구로 답한다. 검증 실패의 이유는 요청에 관한 것만 적는다.

알림의 webhook과 Slack 전송이 답을 받지 못하면 문구는 설정에 적은 URL의 scheme과 host, 그리고 `connection failed`, `timed out`, `the host could not be resolved`, `the certificate was not accepted`, `no answer`, 거절한 내부 목적지 중 하나를 담는다. URL의 경로와 query, 해석한 주소는 적지 않는다.

### 컨트랙트 소스 검증

GraphQL `verifyContract`와 Etherscan `verifysourcecode`는 같은 검증 서비스를 쓴다. 기본 설정에서는 둘 다 키 없이 부른다. `api.enable_api_key_auth`를 켜면 다른 경로와 같이 키가 필요하다. 대기 중인 검증 256개, 동시 컴파일 2개, 주소당 1건이라는 상한을 함께 센다. 이미 검증된 컨트랙트는 덮어쓰지 않는다. 단일 체인에서 `verifier.enabled`일 때만 동작한다. 멀티체인의 `/chains/{id}/graphql`은 `contract verifier is not configured`를 돌려준다.

#### 불변 변수 값

`ContractVerification.immutables`는 검증할 때 배포 코드에서 읽은 불변 변수 값이다. `verifyContract`와 `verifysourcecode`가 모두 기록한다. Etherscan 조회 응답은 바뀌지 않는다.

```graphql
{ contractVerification(address: "0x...") { immutables { id value positions { start length } } } }
```

| 필드 | 뜻 |
| --- | --- |
| `id` | solc가 붙인 AST 노드 id다. IR 코드 생성의 라이브러리 자기 주소는 `library_deploy_address`다. Yul 코드는 AST id가 아니라 소스가 고른 이름이다. |
| `value` | 그 위치의 배포 바이트를 `0x` hex로 옮긴 것이다. 왼쪽이나 오른쪽 padding과 음수의 상위 바이트는 타입과 컴파일러에 따라 다르므로 타입 없이 해석하지 않는다. |
| `positions` | 배포 코드의 바이트 위치(`start`, `length`)다. |

항목은 첫 위치 순서다. 런타임 코드가 읽지 않는 불변 변수는 소스에 선언했어도 목록에 없다. 변수 이름과 타입은 없다. 지금 요청하는 컴파일 출력에 들어 있지 않다.

값의 의미는 제한적이다. 검증 성공은 코드가 제출한 소스와 맞고 한 변수의 모든 위치에 같은 값이 있다는 뜻이다. 값 자체는 배포할 때 정해지며 검증기가 보증하지 않는다. 값이 생성자 인자나 소스의 의도와 맞는지는 확인하지 않는다.

`[]`와 `null`은 다르다.

- `[]`: 컴파일러가 빈 `immutableReferences`를 냈다. 기록할 불변 변수가 없다.
- `null`: 값을 기록하지 않았다. 이 필드 이전의 기록, system contract 등록 기록, 상한(변수 256개, 위치 합계 1024개, 값 32바이트, id 64자)을 넘는 컴파일 결과가 해당한다. 컴파일러 출력에 `immutableReferences`가 없을 때도 `null`이다. standard JSON의 `outputSelection`이 요청하지 않았거나, 불변 변수를 지원하기 전의 컴파일러(solc 0.6.5 미만)이거나, 오래된 컴파일러의 Yul 출력인 경우다. 일부만 잘라 기록하지 않는다.

`addressOverview.verificationInfo`의 `immutables`는 항상 `null`이다. `contractVerification`으로 조회한다.

`verifyContract`는 검증이 끝날 때까지 응답하지 않는다. `verifysourcecode`는 GUID를 바로 돌려주고 `checkverifystatus`로 확인한다. 컴파일러 버전의 앞 `v`는 떼고, `file.sol:Name` 꼴의 컨트랙트 이름은 `Name`만 저장한다.

| GraphQL `extensions.code` | 뜻 |
| --- | --- |
| `ALREADY_VERIFIED` | 이미 검증된 컨트랙트다. |
| `ALREADY_PENDING` | 같은 주소의 검증이 진행 중이다. |
| `TOO_MANY_PENDING` | 대기 중인 검증이 상한에 닿았다. |
| `VERIFICATION_TIMEOUT` | 시간 안에 끝나지 않았다. 이 검증은 저장하지 않았다. 같은 요청의 앞 필드가 저장한 것은 남는다. |

실패 문구는 두 경로가 같은 규칙을 쓴다. 바이트코드 불일치, 제출한 소스의 컴파일 오류, 컴파일러 버전, 상한처럼 요청에 관한 실패는 내용을 돌려준다. 노드와 저장소의 실패는 고정 문구를 답한다(`the node could not be read, retry later`, `failed to check contract verification`, `failed to store verification`). 그 밖의 실패는 `internal error`다. 원인은 서버 로그에 남고, 로그의 노드 URL은 scheme과 host만 적는다.

`optimizationRuns`를 생략하면 200이다. 준 값은 0을 포함해 `verifysourcecode`의 `runs`처럼 그대로 쓴다.

`verifyContract`의 시간 한도는 `30초(worker 대기) + verifier.max_compilation_time`이다. 한 요청에 `verifyContract`가 여러 개면 한도를 함께 쓴다. 이 요청만 `http.Server`의 write timeout(15초)보다 늦게 응답할 수 있다. 앞단 프록시의 응답 timeout도 이 한도보다 길어야 한다.

solc 내려받기도 이 한도 안에 든다. 내려받기가 한도를 넘으면 `VERIFICATION_TIMEOUT`으로 끝나고 설치된 것은 남지 않는다. 다시 불러도 처음부터 받는다. 느린 환경에서는 solc를 `solc_bin_dir`에 미리 넣거나 `verifysourcecode`를 쓴다. 이 경로에는 전체 한도가 없다.

## 5. WebSocket·구독·알림

색인 이벤트 구독은 `/graphql/ws`를 사용한다. `graphql-transport-ws` 프로토콜을 사용할 수 있으며 연결은 `connection_init` 뒤 `subscribe`로 구독한다. 예를 들면 다음 GraphQL 문서다.

```graphql
subscription {
  newBlock { number hash timestamp transactionCount }
}
```

Subprotocol은 `graphql-transport-ws`만 알린다. 옛 이름 `graphql-ws`만 제안하는 클라이언트에는 subprotocol을 골라 주지 않으므로 브라우저에서는 연결이 실패한다.

Outbox가 켜져 있으면 `extensions.sequence`와 `fromSequence`로 재동기화할 수 있다. `fromSequence`는 모든 구독 필드의 인자이며 같은 이름의 변수로도 보낼 수 있다. Queue overflow·`SLOW_SUBSCRIBER`·`SEQUENCE_TOO_OLD` 처리와 snapshot 절차는 [CONFIG](CONFIG.md)와 [구독 설계](analysis/subscriptions-design.md)에 있다.

재개 요청은 차례를 기다릴 수 있다. 읽기를 10초 넘게 기다리면 그 id에 `error`(`extensions.code: RETRY_LATER`, `extensions.retryAfterMs`)를 보내고 그 구독만 끝낸다. 읽는 도중에 이벤트가 정리된 것을 알게 되면 같은 방식으로 `SEQUENCE_TOO_OLD`(`extensions.oldest`)를 보낸다. 두 경우 모두 그때까지의 `next` 메시지를 먼저 보내고, 연결과 다른 구독은 그대로다. 마지막으로 받은 sequence 다음부터 다시 구독한다.

`SLOW_SUBSCRIBER`의 `extensions.resumeFrom`은 연결 하나에 하나다. 서버가 그 연결의 어느 구독에든 아직 보내지 못한 sequence 가운데 가장 작은 값이다. 여기서부터 다시 구독하면 놓치는 이벤트는 없다. 다만 어떤 구독은 이미 받은 이벤트를 다시 받을 수 있으므로 `extensions.sequence`로 거른다. 저장된 이벤트를 아직 읽는 구독이 있으면 값이 그 위치까지 내려간다. 오류를 받지 못한 클라이언트는 구독마다 마지막으로 받은 sequence 다음부터 다시 구독한다.

저장된 이벤트를 따라잡는 동안에는 클라이언트가 늦게 읽어도 끊지 않고 그 속도에 맞춘다. `SLOW_SUBSCRIBER`는 실시간 전달로 바뀐 뒤 대기열이 넘칠 때 난다. 동시 읽기 자리는 모든 클라이언트가 함께 쓰며, 차례를 기다리는 재개는 `RETRY_LATER`를 받을 수 있다. 외부에 여는 서버는 `max_subscriptions_per_connection`과 `max_subscription_connections_per_client`를 함께 설정한다. 리버스 프록시 뒤에서는 `api.trusted_proxies`도 설정해야 클라이언트 주소가 구분된다.

실시간 이벤트를 어떤 구독의 형식으로 만들다 서버에서 예기치 않은 오류가 나면 그 구독만 `error`(`internal error`, `extensions` 없음)로 끝난다. 이벤트를 알리지 않고 건너뛰지는 않는다. 연결과 다른 구독은 계속되고, 같은 `id`로 다시 구독할 수 있다. 다시 구독할 때는 문제가 된 이벤트가 들어가지 않게 한다. 그 이벤트가 `replayLast` 범위에 들면 연결이 close 1011로 끊기고, `fromSequence` 범위에 들면 구독이 다시 오류로 끝난다. 필요한 상태는 snapshot으로 읽는다.

`complete`를 보낸 id를 다시 쓰면 서버는 이전 구독의 대기 중인 이벤트를 새 구독에 보내지 않는다. 이미 전송 중인 메시지는 `complete` 뒤에도 도착할 수 있다.

### 구독 문서를 읽는 방식

서버는 문서를 GraphQL parser로 한 번 읽는다. 구독 종류는 선택한 연산(`operationName`)의 루트 필드가 정한다. 프래그먼트와 inline fragment는 펼친다. 주석, 문자열, 별칭, 중첩 필드에 있는 이름은 영향을 주지 않는다. `null` literal이 있어도 같은 방식으로 읽는다.

옵션 없는 연결은 parser가 읽지 못하는 문서(괄호 불일치, 빈 선택 `{}`, 끝의 `;` 등)를 예전처럼 주석과 문자열을 뺀 본문의 이름으로 받고 연결마다 한 번 경고한다. 이름이 없으면 그 id에 `error`를 보내고 연결은 유지한다.

옵션이 없는 연결의 `next` 메시지는 선택 집합과 무관한 고정 형식이다. 연산 종류는 검사하지 않는다(`{ newBlock }`). 루트 필드가 여럿이면 하나만 전달한다. 필터는 `variables`의 `filter`(dexTrade는 `markets`)에서 읽고, 문서 안의 인자는 읽지 않는다.

### 쿼리와 같은 응답 (`payloadFormat`)

```json
{"type":"connection_init","payload":{"payloadFormat":"graphql"}}
{"type":"connection_ack","payload":{"payloadFormat":"graphql"}}
```

이 연결은 다음과 같이 동작한다. 다른 값은 close 4400이며 close 이유에 `payloadFormat`이 있다. 묶음 옵션과 함께 쓸 수 있다.

- 문서를 스키마로 검증한다. `subscription` 연산이어야 하고 루트 필드는 하나여야 한다. `api.graphql.max_depth`와 `max_complexity`를 적용한다. 거절하면 그 id에 `error`(GraphQL 오류 배열)를 보낸다.
- `next`의 `data`는 같은 객체를 조회한 결과와 같다. 선택한 필드만, 별칭, `__typename`, `@include`/`@skip`, 스키마의 scalar 형식(`BigInt`는 문자열)을 따른다.
- 블록과 트랜잭션은 저장소에서 읽는다. 저장소에 이벤트 시점의 객체가 없으면(대기 중인 트랜잭션, reorg로 사라진 블록) 이벤트가 가진 값만 채운다. 없는 필드는 `errors`에 이유를 담고 `null`로 답한다. non-null 필드면 `data`가 `null`이다.
- 저장소 읽기가 실패하면 그 이벤트에 `internal error`를, 시간 제한(`api.graphql.max_execution_time`, 없으면 10초)을 넘기면 `QUERY_TIMEOUT`을 담은 `next`를 `data` 없이 보낸다. 구독은 계속되며 실패는 캐시하지 않는다. 실행 중 panic은 그 구독을 `error`(`internal error`)로 끝낸다.
- 필터는 인자(literal 또는 변수)로 준다. 같은 이름의 `variables`도 계속 읽으며 인자가 우선한다. `newTransaction(filter:)`의 타입은 `TransactionSubscriptionFilter`다. `logs(filter:)`의 `LogFilter`는 `address`, `topics`, `blockNumberFrom`, `blockNumberTo`만 받는다. 주소 여러 개나 위치별 topic 목록이 필요하면 옵션 없는 연결을 쓴다. `replayLast`는 인자가 아니라 변수로만 보낸다.
- 연결 하나에 이런 구독은 32개까지다. 넘으면 `error`(`extensions.code: TOO_MANY_SUBSCRIPTIONS`, `limit: 32`)를 보낸다. `api.max_subscriptions_per_connection`이 더 작으면 그 값이 먼저 적용된다.
- `api.subscription_engine: false`에서도 같다.

#### 비용

- 이벤트 하나의 실행 수는 모든 연결의 서로 다른 (문서 문자열, `operationName`, 선언한 변수) 조합 수다. 최악은 연결 수 × 32다. 서버 전체의 상한은 없으므로 외부에 여는 서버는 `max_subscription_connections_per_client`를 함께 설정한다.
- 같은 조합은 실행 한 번과 JSON 인코딩 한 번을 함께 쓴다. 블록·트랜잭션 조회는 이벤트와 구독 종류당 한 번이다.
- 조회와 실행은 query처럼 API 예약 reader와 query snapshot을 쓴다. PostgreSQL에서는 동시에 많은 실행이 그 자리를 기다리며, 기다린 시간도 제한에 든다.
- 결과 바이트는 그 메시지가 어느 연결의 대기열에든 남아 있는 동안 메모리에 있다.
- 재개(`fromSequence`)·replay 메시지와 직접 전달은 연결마다 실행한다.

### 메시지 묶음 전달

`/graphql/ws` 연결은 `connection_init`의 payload로 메시지 묶음을 요청할 수 있다. 요청하지 않으면 메시지는 지금까지와 같다.

```json
{"type":"connection_init","payload":{"batchIntervalMs":50,"maxBatchSize":100}}
{"type":"connection_ack","payload":{"batchIntervalMs":50,"maxBatchSize":100}}
```

| 필드 | 값 | 의미 |
| --- | --- | --- |
| `batchIntervalMs` | 정수 0..250 | 첫 메시지를 붙잡은 뒤 배열을 보내기까지의 시간. 없거나 0이면 묶지 않는다 |
| `maxBatchSize` | 정수 1..200 | 배열 하나의 최대 메시지 수. 없으면 200 |

- 묶음 연결의 text frame은 두 종류다. 배열이면 `next` 메시지들이고, 하나씩 보낼 때와 같은 순서다. 메시지가 하나뿐이어도 배열이다. 객체면 그 밖의 메시지(`connection_ack`, `pong`, `error`)다.
- 배열은 `maxBatchSize`개가 모이거나 `batchIntervalMs`가 지나면 보낸다. 객체 메시지와 서버의 close 앞에서는 붙잡은 메시지를 먼저 보낸다. 그래서 읽는 순서는 묶지 않을 때와 같다.
- 메시지마다 `extensions.sequence`가 그대로 있다. 이벤트를 생략하거나 합치지 않는다. `fromSequence` 재개와 `SLOW_SUBSCRIBER`의 `resumeFrom`도 같다.
- `complete`한 구독의 붙잡힌 메시지는 버린다. 같은 id를 다시 구독해도 이전 메시지는 오지 않는다.
- 두 필드의 값이 범위를 벗어나거나 정수가 아니면(`null` 포함) 연결을 close 4400으로 닫는다. close 이유에 필드 이름이 있다. payload의 다른 필드와 객체가 아닌 payload는 무시한다.
- 설정은 첫 `connection_init`에서 정해진다. 뒤에 보낸 `connection_init`은 첫 설정의 `connection_ack`를 다시 받을 뿐이다.
- `api.subscription_engine: false`에서는 값을 검사만 하고 묶지 않는다. 이때 `connection_ack`에는 payload가 없으므로 클라이언트는 이것으로 구분한다.

API key 알림은 `/v1/subscriptions/stream`을 사용한다. 설정은 만든 key의 소유이며 조건식·fast/durable·webhook challenge·채널 설정은 [Notifications 설정](CONFIG.md#notifications)을 따른다. Fast 경로는 commit 전 평가이고 durable 경로는 outbox 소비다. 일반 GraphQL 구독과 같은 전달 보장이라고 가정하지 않는다.

### 질의 인자의 key (`?api_key=`)

`/v1/subscriptions/stream`(멀티체인은 `/chains/{id}/v1/subscriptions/stream`)은 `?api_key=`를 받지 않는다(v0.5.0부터). 브라우저는 아래 티켓을 쓰고, 그 밖의 클라이언트는 `X-API-Key` 또는 `Authorization: Bearer` 헤더를 쓴다. 다른 경로의 `?api_key=`는 바뀌지 않는다.

질의 인자에 `api_key`가 있으면 값을 보지 않고 upgrade 전에 `401`로 답한다. 유효한 key, 모르는 key, 빈 값의 응답이 같고, 헤더의 key나 티켓을 함께 보내도 거절한다. 거절한 요청의 티켓은 남는다. 본문은 다음과 같다.

```json
{"code":"UNAUTHENTICATED","error":"an API key is not accepted in the URL of this path: send it in X-API-Key or Authorization: Bearer, or exchange it for a ticket at POST /v1/auth/ws-ticket"}
```

### 브라우저의 stream 연결

브라우저는 WebSocket 요청에 헤더를 붙일 수 없다. 대신 API key를 일회용 티켓으로 바꿔 쓴다.

1. `POST /v1/auth/ws-ticket`을 `X-API-Key` 또는 `Authorization: Bearer` 헤더와 함께 보낸다. 질의 인자의 key는 받지 않는다. key에 `notify_write` 스코프가 있어야 한다.
2. 응답은 `201`과 `{"ticket":"...","expiresAt":"...","expiresInSeconds":30}`이다. `Cache-Control: no-store`가 붙는다.
3. 30초 안에 `GET /v1/subscriptions/stream?ticket=...`(멀티체인은 `/chains/{id}/v1/subscriptions/stream?ticket=...`)로 WebSocket을 연다.

티켓은 한 번만 쓸 수 있다. 연결이 그 뒤의 이유(Origin 거절, 연결 수 초과 등)로 실패해도 다시 쓸 수 없으므로 새로 발급한다. 재연결할 때마다 새 티켓이 필요하다. 루트에서 발급한 티켓은 어느 체인의 stream에도 쓸 수 있다.

| 응답 | 상황 |
| --- | --- |
| 401 `UNAUTHENTICATED` | 발급: 헤더에 유효한 key가 없다. 연결: 모르는 티켓, 이미 쓴 티켓, 만료된 티켓 |
| 403 `FORBIDDEN` | key에 `notify_write`가 없다 |
| 400 `BAD_REQUEST` | 연결 요청에 티켓과 헤더의 API key를 함께 보냈다. 티켓은 남는다 |
| 429 `TOO_MANY_TICKETS` | 아직 쓰지 않은 티켓이 key 라벨당 16개 또는 전체 4,096개다 |

오류 본문은 `{"code":"...","error":"..."}`이다. 다만 모르는 key를 보낸 요청과, `enable_api_key_auth: true`에서 key 없이 보낸 요청은 인증 middleware가 먼저 거절하므로 `code`가 없는 `{"error":"unauthorized",...}`를 받는다.

티켓은 발급한 프로세스의 메모리에만 있다. 재시작하면 사라지고, 여러 프로세스가 같은 주소를 나눠 받는 배포에서는 발급한 프로세스로 연결해야 한다. 발급 endpoint는 stream을 여는 프로세스에만 있다. 티켓은 WebSocket upgrade인 stream 요청에만 효력이 있고, 서버 로그에는 질의 문자열을 쓰지 않는다. 앞단 proxy의 접속 로그에는 남을 수 있지만 이미 쓴 티켓은 다시 쓸 수 없다.

다른 출처의 페이지에서 발급을 요청하려면 그 출처가 `api.allowed_origins`에 있어야 한다. CORS는 `POST`와 `X-API-Key` 헤더를 허용한다.

`/ws` hub는 제거했고 `/ws`는 404다. 새 블록과 로그의 구독은 `/graphql/ws`를 쓴다.

## 6. 접근과 검증 범위

알림 설정 API는 `api.keys`의 key가 필요하다. Key 소유권·rate limit·trusted proxy·CORS·GraphQL depth/complexity·WebSocket Origin 검사 등 접근 조건은 [설정](CONFIG.md)에 있다.

API snapshot과 로컬 시험은 이름·계약·회귀를 검증한다. 실제 노드의 전체 데이터·내부 이동·native 잔액 정확성 또는 모든 체인의 동시 운영을 보장하지 않는다. 미검증 영역과 후속 작업은 [open-items](analysis/open-items.md), 실제 공개 RPC 표본은 [작업 기록](analysis/work-log-2026-10.md)에 있다.

컨트랙트 생성 기록의 `bytecodeSize`(GraphQL `ContractCreation`, JSON-RPC)는 생성 트랜잭션 입력(init code)의 바이트 수다. 배포된 런타임 코드 크기가 아니다. 이전 빌드는 주소 길이 `20`을 저장했다. 이미 색인한 DB의 값은 자동으로 바뀌지 않으므로 재색인해야 고쳐진다.

ERC-4337 클라이언트는 [현재 AA 목록·상세 쿼리](ACCOUNT_ABSTRACTION.md)를 따른다.

## 7. MCP

[Model Context Protocol](https://modelcontextprotocol.io) 서버는 두 가지 전송을 가진다. 표준 입출력(`indexer mcp`)과 HTTP(`POST /mcp`)다.
두 전송은 같은 [도구, 리소스, 프롬프트](#도구-리소스-프롬프트)를 서빙한다. 모두 읽기 전용이고 노드에 요청하지 않는다.
두 전송 모두 개정 `2026-07-28`, `2025-11-25`, `2025-06-18`을 받는다.

### 도구, 리소스, 프롬프트

| 도구 | 인자 | 답 |
| --- | --- | --- |
| `indexer_get_status` | 없음 | 마지막으로 색인한 블록과 기능별 색인 범위 |
| `indexer_get_block` | `number`나 `hash` 중 하나. 둘 다 없으면 최신 블록 | 헤더와 트랜잭션 요약 |
| `indexer_get_tx_bundle` | `hash` | 트랜잭션, receipt, 로그, 내부 호출 |
| `indexer_get_address_dossier` | `address`나 `transaction` 중 하나, `budget`(4096~16384) | 잔액, 최근 활동, 토큰, 컨트랙트 기록이나 트랜잭션 요약 |
| `indexer_trace_fund_flow` | `address`, `direction`(`out` 기본, `in`, `both`), `max_depth`(3까지), `max_edges`(100까지), `from_block`, `to_block` | 네이티브와 ERC-20 이동 그래프 |
| `indexer_query_relational` | `from`, `joins`, `select`, `filters`, `any_of`, `order_by`, `limit`(100까지, 기본 20), `cursor` | 색인 테이블의 행 한 페이지 ([구조화 조회](#구조화-조회)) |
| `indexer_search_contracts` | `address`, `name`(2~64자), `creator` 중 하나, `standard`, `verified`, `cursor`(`creator`만) | 컨트랙트의 생성, 검증, ABI 유무, 토큰 메타데이터 |

| 리소스 | 내용 |
| --- | --- |
| `indexer://status` | `indexer_get_status`와 같은 답 |
| `indexer://contracts/{address}/abi` | 등록했거나 검증한 ABI. 없으면 리소스가 없다는 오류다 |
| `indexer://schema/tables` | `indexer_query_relational`이 읽는 테이블, 열, 유일 키, 조인, 한도 |

프롬프트는 `investigate_exploit_tx`(`transaction`), `audit_address_risk`(`address`), `investigate_block`(`block`: 번호나 해시)이다.
첫 메시지는 고정한 지시문이고, 둘째 메시지는 확인한 인자를 담은 JSON이다. 형식이 틀린 인자는 `-32602`다.

답의 공통 규칙은 다음과 같다.

- `height`는 읽기 시작할 때의 최신 색인 블록이다. 그보다 높은 블록의 자료는 돌려주지 않는다.
  `snapshot`은 모든 읽기가 같은 세대를 보았는지를 뜻하며 실행 모드에서만 참이다.
- 자료가 없으면 오류가 아니라 `found: false`다. dossier에서는 `sections`에 읽을 수 없었던 부분이 있으면 자료가 없다는 뜻이 아니다.
- 모르는 개수는 0으로 적지 않고 필드를 뺀다. receipt가 없으면 `log_count`가 없고, 수집하지 않은 호출에는 `total`이 없다.
  가스를 썼는데 트랜잭션 없이 저장한 블록은 `transactions_state: "not_collected"`이고 `tx_count`가 없다.
- 256비트 수는 10진 문자열이다.
- 체인에서 온 자유 글(이름, 심볼, ABI, 호출 오류)은 `{"untrusted_onchain_data": true, "value", "truncated"}`로 감싼다.
  제어 문자, 양방향 제어 문자, 제로폭 문자를 지우고 1 KiB에서 자른다. 감싸는 것은 데이터와 지시를 구분할 뿐이며 프롬프트 인젝션을 막는다는 보증은 아니다.
- `input`, 로그 `data`, `extra`는 앞부분의 16진수와 원래 길이를 준다.
- 도구 결과는 `structuredContent`와 `content`의 글로 두 번 실린다. 그래서 객체 하나는 20 KiB까지다.
  응답 상한을 낮추면 (상한 - 2 KiB)의 3분의 1까지다. 넘는 목록은 자르고 뺀 개수를 적는다(`omitted_*`, `dropped_items`, `left_out`).
- `indexer_get_address_dossier`는 `mcp.max_answer_bytes`가 20480보다 작으면 거절한다.
- 내부 호출(`calls.state`)은 실행 모드의 DB에만 있다. `not_collected`는 호출이 없다는 뜻이 아니라 모른다는 뜻이다.
- DB 조회 하나는 2초까지다. 넘으면 도구 오류다. 자금 흐름과 dossier의 토큰 목록은 예외로, 읽은 것만 답하고
  `query_timeout`으로 표시한다.

### 구조화 조회

`indexer_query_relational`은 SQL 글을 받지 않는다. 열은 `{"table","column"}`으로 가리키고 조인은 이름으로 고른다.

```json
{"from": "transactions", "joins": ["transaction_receipt"],
 "select": [{"table": "transactions", "column": "hash"}, {"table": "receipts", "column": "status"}],
 "filters": [{"column": {"table": "transactions", "column": "block_number"}, "op": "eq", "values": [100]}],
 "order_by": [{"column": {"table": "transactions", "column": "hash"}}], "limit": 50}
```

- 연산자는 `eq`, `gte`, `lte`, `in`, `is_null`, `is_not_null`이다. 값은 `values` 배열에 담는다.
- `bigint`와 `integer` 값은 JSON 정수나 10진 문자열이다. 2^53 이상인 JSON 수는 거절한다. `numeric`은 10진 문자열, `bytes`는 `0x` 16진수다.
- `order_by`는 행을 하나로 정하는 유일 키로 끝나야 한다. null이 될 수 있는 열로는 정렬하지 않는다.
- 인코딩한 자료를 담는 열은 보이지 않고 어느 자리에도 쓸 수 없다.
- 답의 `columns`는 열의 이름과 종류이고 `rows`는 같은 순서의 값 배열이다. 2^53 이상인 정수와 `numeric`은 문자열이다.
- `next_cursor`를 같은 질의의 `cursor`에 주면 이어 읽는다. 다른 질의의 cursor는 거절한다.
- 답이 커지면 페이지를 앞에서 자르고 `truncated: true`로 알린다. 그때의 `next_cursor`는 마지막으로 보인 행 다음부터다.
  행 하나도 들어가지 않으면 도구 오류다.
- 답의 `height`보다 높은 블록의 행은 싣지 않는다. 오름차순(`order_by`의 첫 열 기준)에서 읽은 행이 모두 그런 행이면
  `returned: 0`과 `read_again: true`로 답한다. 이때 `next_cursor`는 요청에 준 cursor이고, 첫 페이지였으면 없다.
  같은 호출을 나중에 다시 하면 그 행을 읽는다. 내림차순에서는 `next_cursor`가 그대로 앞으로 간다.
- 보장: `next_cursor`를 끝까지 따라가면, 첫 답의 `height` 이하 블록에서 그때 저장돼 있던 행은 모두 한 번씩 온다.
  `read_again`이면 `next_cursor`가 없어도 끝이 아니다. 블록 순서로 정렬했다면 남은 행은 모두 첫 답보다 새 것이다.
  읽는 사이에 reorg가 일어나면 이 보장은 없다.
- 첫 답의 `height`보다 높은 블록의 행은 올 수도 있고 빠질 수도 있다. 블록 순서가 아닌 정렬에서는
  페이지 중간에서 뺀 행과, 이미 지나간 자리에 새로 색인된 행이 빠진다. 새 행까지 받으려면 처음부터 다시 조회한다.
- `limit`과 정수 값은 소수점이나 지수 없이 쓴다. 인자에 `null`을 주면 거절한다.
- 조회는 2초까지다. 넘으면 블록 범위를 좁히거나 색인된 열을 `eq`로 거르라는 도구 오류다.
- 필터 열(`tx_type`, `value`, `method_selector`, `gas_used`)을 아직 채우지 못한 DB에서는 그 열을 쓴 답에 `incomplete_columns`가 붙는다.
  오래된 행은 null로 읽히고 그 열로 거르면 빠진다. 스키마 리소스에는 `may_be_incomplete`로 표시한다.

`indexer_search_contracts`는 이름 검색에서 토큰 이름이나 심볼의 일부를 대소문자 구분 없이 찾는다. 검증한 컨트랙트 이름이나 접두사 검색은 없다.
이름 검색은 25개까지 읽고 더 있으면 `more_matches: true`다. `creator`는 오래된 것부터 25개씩이며 `next_cursor`로 이어 읽는다.
`standard`와 `verified`는 읽은 것에만 적용한다. `looked_at`이 그 개수이고, 답이 비어도 `next_cursor`가 있을 수 있다.

이름 검색에는 cursor가 없다. 답 크기 때문에 뺀 `omitted_contracts`개는 이어 읽을 수 없다.
`more_matches`도 마찬가지여서, 찾는 컨트랙트가 그 뒤에 있을 수 있다. 이름을 더 길게 주어 좁히거나 `address`로 조회한다.
항목 하나가 답에 들어가지 않으면 토큰 이름과 심볼을 더 짧게 자른다. 그래도 넘으면 둘을 빼고 `text_omitted: true`를 붙인다.
이름 검색이 2초를 넘으면 `address`나 `creator`로 조회한다. 이름 검색은 저장한 토큰을 모두 읽으므로 이름을 바꿔도 빨라지지 않는다.

### 표준 입출력

`indexer mcp --config <file>`은 클라이언트 하나를 표준 입출력으로 상대한다.

- 설정은 API 프로세스와 같다. `node.role: api`와 `database.driver: postgres`가 필요하고 `indexer.mode: declared`는 거절한다. 색인 프로세스가 스키마를 만든 뒤에 시작한다. DB는 읽기 전용으로 연다.
- 노드에 요청하지 않고 포트를 열지 않는다. 그래서 DB가 어느 체인의 것인지는 확인하지 않는다.
- 이전 두 개정은 `initialize`로 시작한다.
- 표준 출력에는 프로토콜 메시지만 쓰고 로그는 표준 오류로 보낸다.
- 입력이 끝나면 시작한 호출의 응답을 최대 2초 기다려 쓴 뒤, 남은 호출을 취소하고 종료한다.
  종료 신호나 읽기, 쓰기 실패에는 기다리지 않는다. 표준 출력이 닫히면 쓰기 실패이고 종료 코드는 1이다.
- 메시지는 1 MiB, 호출 응답은 64 KiB까지다. 넘는 응답은 자르지 않고 오류로 답한다.
- 요청 id는 JSON으로 256바이트까지다. 1024바이트를 넘는 uri는 없는 리소스의 오류에 되돌려 주지 않는다.
- 인증은 없다. 명령을 실행할 수 있고 설정 파일의 DSN을 읽을 수 있는 사람이 접근 경계다.

### HTTP (`POST /mcp`)

API 프로세스(`node.role: api`)가 `mcp.enabled: true`이면 API 서버에서 `POST /mcp`를 서빙한다. 기본은 꺼져 있다. [설정](CONFIG.md#mcp-mcp)

- 인증은 정적 API key다. 명세의 OAuth 인가 방식이 아니므로 OAuth만 지원하는 클라이언트는 연결할 수 없다.
- 서버는 TLS를 직접 처리하지 않는다. key가 평문으로 가지 않게 앞단에서 TLS를 종료한다.
- `agent_read` 스코프가 있는 key를 `Authorization: Bearer`나 `X-API-Key`로 보낸다. URL의 `api_key`는 값과 상관없이 400으로 거절한다.
- 요청 하나에 메시지 하나를 보내고 `application/json` 객체 하나를 받는다. SSE와 세션은 없다.
  `Mcp-Session-Id`와 `Last-Event-ID`는 무시하고 되돌려 주지 않는다.
- `X-API-Key`와 `Authorization: Bearer`를 함께 보내면 `X-API-Key`를 쓴다. 그 key가 틀리면 다른 header가 맞아도 거절한다.
- `Origin`이 있으면 `api.allowed_origins`에 이름으로 적힌 것이어야 한다. 아니면 403이다.
  서버 자신의 host도 적혀 있어야 하고, `*`는 여기서 아무 origin도 허용하지 않는다. `Origin`이 없는 요청은 받는다.
- 알림(notification)은 202로 받고 본문이 없다. 배치는 받지 않는다. 메시지는 1 MiB까지다.
  `jsonrpc`가 `"2.0"`이 아닌 메시지는 알림이나 응답이어도 400이다.

현행 개정(`2026-07-28`)은 요청이 스스로 완결한다. 헤더 `MCP-Protocol-Version`, `Mcp-Method`가 본문과 같아야 한다.
`tools/call`, `resources/read`, `prompts/get`에는 `Mcp-Name`(`params.name`이나 `params.uri`)도 필요하다.
ASCII 헤더에 담을 수 없는 값은 `=?base64?...?=`로 적는다.
`MCP-Protocol-Version: 2026-07-28`을 보낸 메시지의 본문에 `_meta` 버전이 없으면, 알림을 포함해 모두 400(`-32020`)이다.

```bash
curl -s https://indexer.example.com/mcp \
  -H "Authorization: Bearer $MCP_KEY" \
  -H 'Content-Type: application/json' -H 'Accept: application/json, text/event-stream' \
  -H 'MCP-Protocol-Version: 2026-07-28' -H 'Mcp-Method: tools/list' \
  -d '{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28","io.modelcontextprotocol/clientCapabilities":{}}}}'
```

이전 개정(`2025-11-25`, `2025-06-18`)은 `initialize`를 보낸 뒤 모든 요청에 `MCP-Protocol-Version`을 싣는다.
서버는 세션이 없으므로 `initialize` 여부를 기억하지 않는다. 헤더도 `_meta` 버전도 없는 요청은 400이다.

```bash
curl -s https://indexer.example.com/mcp \
  -H "Authorization: Bearer $MCP_KEY" \
  -H 'Content-Type: application/json' -H 'Accept: application/json, text/event-stream' \
  -H 'MCP-Protocol-Version: 2025-11-25' \
  -d '{"jsonrpc":"2.0","id":2,"method":"tools/list"}'
```

| 상태 | 경우 |
| --- | --- |
| 200 | 결과와, 실행한 메서드가 답한 JSON-RPC 오류 |
| 202 | 알림 |
| 400 | 읽을 수 없는 메시지, 헤더 불일치(`-32020`), 지원하지 않는 버전(`-32022`, `data`에 `supported`와 `requested`), `_meta` 오류(`-32602`), URL의 key |
| 401, 403 | key가 없거나 모르는 key(401, `WWW-Authenticate: Bearer`), `agent_read` 없는 key와 허용하지 않는 origin(403) |
| 404 | 현행 개정의 모르는 메서드(`-32601`) |
| 405, 406, 415, 413 | POST가 아님, `Accept`가 JSON을 제외함, `Content-Type`이 JSON이 아님, 메시지가 너무 큼 |
| 429 | key의 한도를 넘은 `resources/read`, `prompts/get`(`Retry-After`, 코드 `429`), API 서버의 주소별 요청 속도 제한 |

key마다 `tools/call`, `resources/read`, `prompts/get`의 분당 호출 수와 동시 실행 수에 한도가 있다. 다른 메서드는 세지 않는다.
한도를 넘은 `tools/call`은 200이고 결과가 `isError: true`다. 걸린 한도와 다시 시도할 시간은 `content`의 글에만 있다.
도구의 출력 스키마와 맞지 않는 `structuredContent`는 싣지 않는다. 다른 두 메서드는 오류의 `data`에 `limit`, `max`, `retryAfterSeconds`를 담는다.
동시 한도를 넘은 호출은 대기하지 않고 바로 거절한다.
