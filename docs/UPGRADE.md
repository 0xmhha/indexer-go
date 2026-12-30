# 버전 업그레이드

릴리스를 올릴 때 확인할 점과 순서다. 이 파일은 v0.4.1에서 v0.5.0으로, v0.4.0에서 v0.4.1로 올리는 경우와 v0.3.x에서 v0.4.0으로 올리는 경우를 다룬다. v0.3.x에서 v0.4.1로 바로 올릴 때는 두 절을 모두 본다. 각 항목의 자세한 규칙은 연결한 문서에 있다.

## v0.4.1에서 v0.5.0으로

### 새 명령

- `indexer mcp --config <file>`: 표준 입출력으로 MCP를 서빙한다. `node.role: api`와 PostgreSQL 설정이 필요하다. 읽기 전용 도구, 리소스, 프롬프트를 서빙하며, 기존 명령과 설정의 동작은 바뀌지 않는다. [API 안내](API.md#7-mcp)

### 응답이 달라지는 조회

모든 체인의 GraphQL:

- `logs`: `pagination.after`를 주면 그 cursor 다음 로그부터 답한다. 전에는 무시하고 첫 페이지를 답했다. 이때 `offset`은 쓰지 않는다. 블록 범위나 필터를 바꾸면서 앞의 cursor를 함께 보내면, cursor의 로그가 새 목록에 없을 때 `invalid pagination cursor`로 거절한다. [API 안내](API.md)
- `blocks`, `transactions`: `pagination.after`를 주면 그 cursor 뒤부터 답한다. 전에는 무시하고 첫 페이지를 답했다. 이때 `offset`은 쓰지 않고, 형식이 다르거나 목록에 없는 cursor는 `invalid pagination cursor`로 거절한다. [API 안내](API.md)
- `blocks`의 `pageInfo`: 번호 범위를 주지 않은 목록은 `endCursor`가 페이지의 가장 낮은 번호, `startCursor`가 가장 높은 번호다. 전에는 반대였다. 번호 범위가 최신 높이를 넘는 목록은 색인한 블록이 뒤에 없으면 `hasNextPage`가 거짓이다. 전에는 참이었다. 필터에 맞는 블록이 없는데 `hasNextPage`가 참인 페이지는 `null`이던 `endCursor`에 마지막으로 읽은 번호를 준다.
- `rpcProxyMetrics`: 항상 0이던 요청 수와 `activeWorkers`가 proxy가 노드에 보낸 요청을 센다. 이 값으로 만든 경보는 기준을 다시 정한다. `queueDepth`는 항상 0이다.
- `installedModules`: `account`와 `moduleType`을 함께 주면 둘 다 맞는 모듈만 답한다. 전에는 `moduleType`을 무시했다. 아는 값이 아닌 `moduleType`은 빈 목록을 답한다. 한 페이지가 `limit`보다 적거나 비어도 `hasNextPage`가 참일 수 있으므로 `endCursor`로 이어 읽는다.
- `internalTransactions`와 JSON-RPC v1 `getInternalTransactions`: 실행 수집 모드(`source.execution`)에서 저장한 호출 프레임으로 답한다. 전에는 항상 빈 목록이었다. 다른 모드의 응답은 그대로다. 빈 목록이 내부 호출이 없다는 뜻인지는 새 조회 `internalTransactionsCollected`가 알려 준다. [API 안내](API.md)

StableNet:

- 시스템 컨트랙트 기록의 `timestamp`, 제안의 `createdAt`, `systemContractEvents` 구독의 `timestamp`: 블록의 시각을 보인다. 전에 색인한 자료도 재색인 없이 채워진다. [API 안내](API.md)
- 시각 없이 저장된 기록이 있으면 조회가 그 블록을 읽는다. Pebble에서는 서로 다른 높이마다 블록 전체를 하나씩 해석한다. 거래 200건이 담긴 블록들의 기록 3,000건을 채우는 데 약 1초가 걸렸다.

### 새 JSON-RPC v2 메서드

`/rpc/v2`에 메서드가 늘었다. `/rpc`와 `/rpc/v1`에는 `eth_getBalance`만 늘었고 없어진 메서드는 없다. `eth_getBalance`는 저장한 잔액으로만 답하고 노드에 묻지 않는다. 모든 v2 메서드는 `/rpc/v2/openrpc.json`에 결과의 모양을 적는다. [API 안내](API.md)

- 색인 데이터: 블록 목록, 저장한 잔액과 이력, 컨트랙트 생성, 실행 수집 모드의 호출과 상태
- 토큰 전송, set code authorization, 컨트랙트 ABI와 로그 디코딩
- 알림: `notify_*` 13개. key와 `notify_write` 스코프는 v1과 같다. webhook URL과 비밀값은 답하지 않고, 새로 만드는 설정의 본문은 버전 2다
- StableNet 바이너리: `wbft_*` 4개와 `stablenet_*` 5개

메서드가 읽는 기능이 꺼져 있거나 색인한 블록을 다 처리하지 못했으면 빈 답이 아니라 `-32054`로 답한다.

### 새로 켤 수 있는 기능

- `mcp.enabled`: API 프로세스가 `POST /mcp`를 서빙한다. 기본으로 꺼져 있고 `agent_read` 스코프의 key가 필요하다. [설정](CONFIG.md#mcp-mcp)
- `token.holders`: 토큰 보유자와 잔액을 기록한다. 기본으로 꺼져 있고, 켜지 않으면 `tokenHolders` 계열 조회는 전처럼 빈 답을 준다. 켜면 시작할 때 저장된 블록을 모두 다시 읽어 채우고, 그동안 색인은 멈춘다. 잔액은 이벤트로 계산해 `balanceOf`와 다를 수 있다. [설정](CONFIG.md)의 "토큰 holder"
- 저장소 포트로 보유자를 직접 기록해 온 Pebble DB는 켜기 전에 `--reindex`로 다시 색인한다. 옛 기록이 남으면 보유자가 두 번 보일 수 있다.

선언한 표를 PostgreSQL 테이블로 저장하는 `features.records.v2`가 생겼다. 기본은 꺼져 있고 v1 레코드의 동작은 그대로다. 규칙은 [CONFIG.md](CONFIG.md)의 "선언 표 v2"에 있다.

### 알림

- 조건식과 payload 식의 `bigCmp`는 512자를 넘는 문자열을 실행 오류로 처리한다. uint256은 10진수로 78자까지라 이벤트 인자를 비교하는 식은 해당하지 않는다. [설정](CONFIG.md#notifications)
- 취소한 알림은 보내지 않는다. 전에는 대기열에 있던 알림이 그대로 전송됐고, 실패하면 다시 `retrying`이 되어 재시도를 이어 갔다. 전송 중에 취소하면 실패나 연기는 `cancelled`로 남고, 성공은 `sent`로 기록한다. 소유자의 재시도 요청은 취소한 알림도 다시 보낸다. `node.role: api` 프로세스에서 취소하면, 색인 프로세스가 상태를 쓰는 순간과 겹칠 때 취소가 덮일 수 있다.
- 보관 기간(`notifications.storage.history_retention`, 기본 168h)이 지난 전송 이력을 지운다. 전에는 지우지 않았다. 더 오래 남기려면 올리기 전에 값을 늘린다. 지운 이력은 되돌릴 수 없다. 알림 자체와 설정 통계는 남는다.
- 알림을 보내는 프로세스(`all`, `ingest`)가 시작 1시간 뒤부터 1시간마다 지운다. 지운 수는 `cleaned up old notification history` 로그의 `count`로 남는다. 쌓인 이력이 많으면 첫 실행이 오래 걸린다. 그동안에도 전송은 이어지고, 중간에 멈추면 다음 실행이 나머지를 지운다.

### RPC로 읽는 블록의 검증

**수집이 멈출 수 있다.** RPC로 읽은 블록은 `tx_root`, `receipt_root`, `bloom`, `gas_used`를 헤더와 비교한다. 맞지 않는 블록은 저장하지 않고 그 높이를 계속 다시 읽는다. gap recovery에서는 프로세스가 끝난다.

- `stablenet`과 `arc`는 모르는 거래 유형이 담긴 블록도 거부한다. 새 거래 유형을 더하는 hard fork 전에 그 유형을 지원하는 버전으로 올린다.
- 이미 저장한 블록은 다시 검증하지 않는다. 저장된 위치 값도 그대로다. 검증이 필요하면 다시 색인한다.
- 외부 profile도 기본으로 비교한다. 헤더 해시 검사를 껐어도 같다. 끄려면 `evm.WithCommitmentCheck(false)`를 주거나 `chains.CommitmentProfile`에서 `false`를 돌려준다.
- 영수증과 로그의 위치 값 일곱 가지(영수증의 블록 번호와 거래 index, 로그의 블록 번호, 블록 hash, 거래 hash, 거래 index, 로그 번호)는 노드의 답 대신 블록에서 가져온다. 로그 번호는 블록 안의 누적 순번이다. 번호를 다르게 매기는 체인은 비교를 끈다.
- `removed: true`인 로그가 담긴 답은 모든 profile과 declared 모드에서 거부한다.
- 외부 profile의 영수증 decoder는 호출자가 써도 되는 영수증과 로그를 돌려준다.

메트릭과 동작은 [RPC 블록 검증](CONFIG.md#rpc-블록-검증), 규칙은 [체인 확장 안내](CHAIN_CUSTOMIZATION.md#3-디코딩과-검증-계약)에 있다.

### 거절하는 설정

- `features.records`: 인자 두 개의 이름이 같은 이벤트를 쓰는 표가 있으면 시작하지 않는다. 전에는 받아들이고 두 값 가운데 하나만 저장했다. 이벤트 시그니처의 인자 이름을 서로 다르게 바꾸고 그 표를 `rebuild`에 적으면 처음부터 다시 채운다.

### 없앤 것

v0.4.0에서 예고한 두 가지를 없앴다. 올리기 전에 클라이언트와 설정을 고친다.

| 대상 | v0.5.0의 동작 | 할 일 |
| --- | --- | --- |
| 알림 stream(`/v1/subscriptions/stream`, `/chains/{id}/v1/subscriptions/stream`)의 `?api_key=` | 값과 상관없이 `401`이다. 헤더의 key를 함께 보내도 같다. [API 안내](API.md#질의-인자의-key-api_key) | 브라우저는 [일회용 티켓](API.md#브라우저의-stream-연결), 그 밖의 클라이언트는 헤더를 쓴다. URL에 `api_key`를 남기지 않는다 |
| 설정 파일의 `api.enable_websocket` | 값이 `false`여도 시작하지 않는다. 오류는 `line 12: api: unknown setting`처럼 줄 번호만 알린다 | 줄을 지운다 |
| `--websocket` | `unknown flag: --websocket`으로 끝난다(exit 2) | 명령에서 지운다 |
| `INDEXER_API_WEBSOCKET` | 값을 읽지 않는다. 값이 있으면 `Unsupported setting ignored` 경고가 남는다 | 환경에서 지운다. 이전 `docker-compose.yml`은 `false`를 넣으므로 새 파일로 바꾼다 |

다른 경로의 `?api_key=`와 `api.enable_websocket_keepalive`는 그대로다.

### PostgreSQL schema 27

- 색인 프로세스를 처음 시작하면 schema가 27이 된다. 빈 원장 표 `schema_extension_migrations` 하나를 만든다. 기존 표는 바꾸지 않는다.
- 그 뒤에는 이전 빌드가 이 DB를 열지 못한다. `node.role: api` 프로세스도 시작을 거절한다. 새 빌드의 API 프로세스는 색인 프로세스가 schema를 올리기 전까지 시작을 거절한다. 색인 프로세스를 먼저 올린다.
- 이전 빌드로 되돌리려면 모든 프로세스를 멈추고 [migration 26으로 되돌리는 SQL](CONFIG.md#migration-26으로-되돌리기)을 실행한다.

### 재색인이 필요한 경우

블록의 시각을 보는 데에는 재색인이 필요 없다. 위의 조회 비용을 없애려면 `--reindex`로 다시 색인해 시각을 저장한다. [재인덱싱](CONFIG.md#재인덱싱-reindex)

기능이 꺼진 동안 reorg가 일어난 뒤 다시 켠 DB, 또는 background backfill 중에 reorg가 일어난 DB는 그 기능의 자료가 틀릴 수 있다. 이전 버전에서 reorg를 처리한 뒤 아직 꺼 둔 기능도 같다. 올린 뒤에 켜도 바뀐 블록을 건너뛴다. 해당하면 `--reindex`로 DB를 다시 색인한다. [재인덱싱](CONFIG.md#재인덱싱-reindex)

영수증에 blob gas price가 없는 소스로 색인했고 그 요금이 계정의 첫 잔액 변화였으면, 첫 잔액 기록이 블록 처리 전이 아니라 후의 값이다. 그 블록에서 계정의 다른 증감이 없던 경우만 해당한다. 그보다 앞선 블록의 잔액을 조회한다면 다시 색인한다.

## v0.4.0에서 v0.4.1로

### 요약

- 설정 키, PostgreSQL schema 버전(26), Pebble의 저장 형식은 그대로다. 빌드만 바꾸면 되고, v0.4.0 빌드로 되돌릴 수 있다.
- 조회 결과의 잘못을 고친 릴리스다. 대부분 재색인 없이 바로잡힌다. 예외는 아래 "재색인이 필요한 경우"에 있다.

### 응답이 달라지는 조회

StableNet:

- `consensusData`: 블록마다 그 블록에 적용되는 epoch의 `epochInfo`와 `validators`를 보인다. 전에는 모든 블록에 가장 최근 epoch를 보였다. `participationRate`, `isHealthy`, 빠진 검증자 목록도 따라서 달라진다. `isEpochBoundary`는 epoch 정보를 담은 블록에서만 `true`이다. 적용되는 epoch를 모르는 블록은 `epochInfo`가 `null`이고 `isHealthy`가 `false`이다. [API 안내](API.md)
- `validatorStats`, `allValidatorStats`: 항상 `null`이던 `lastProposedBlock`, `lastCommittedBlock`, `lastSeenBlock`을 채운다.
- `allValidatorStats`: `totalBlocks`는 범위의 블록 수가 아니라 검증자의 서명 기록이 있는 블록 수다. `validatorStats`와 같은 뜻이고 `participationRate`도 이 수로 계산한다. 제안만 한 검증자도 목록에 있다.
- `depositMintProposals`: 투표가 끝나도 `VOTING`에 머물던 상태를 거버넌스 제안의 상태로 보이고, 필터도 이 상태로 거른다.
- `feePayerTransactions`: `after`를 주면 `offset`을 무시한다. 다른 목록과 같다.

모든 체인:

- `topMiners`, `topAddressesByGasUsed`, `topAddressesByTxCount`: 값이 같으면 주소 순서로 보인다.
- `recentSetCodeTransactions`, `setCodeTransactionsInBlock`과 같은 자료의 JSON-RPC 메서드: 한 거래가 authorization을 여러 개 담아도 목록이 짧아지지 않는다. 순서는 블록 순서다.
- 통계, 합의 데이터, SetCode 목록: 저장된 기록을 읽지 못하면 그 기록을 뺀 값 대신 오류로 답한다. 저장되지 않은 기록은 전처럼 뺀다. 가스, 활동, 토큰 잔액 통계는 해석하지 못하는 기록도 전처럼 뺀다.

### 로그

StableNet GraphQL 조회의 실패는 두 번이 아니라 한 번 남는다. 저장소 실패의 메시지는 `GraphQL request failed`이고 조회의 메시지는 `failure` 필드에 있다. `failed to get proposals`처럼 메시지로 거르는 경보가 있으면 고친다.

### 재색인이 필요한 경우

해당하는 값이 필요할 때만 `--reindex`로 다시 색인한다. [재인덱싱](CONFIG.md#재인덱싱-reindex)

- **실행에 실패한 StableNet 제안**: 이전 버전은 `ProposalExecuted`가 실패를 알려도 `EXECUTED`로 저장했다. 새로 색인하면 `APPROVED`로 남는다. 컨트랙트에서 다시 실행할 수 있는 상태이기 때문이다. `executeWithFailure`로 끝난 제안도 같은 이벤트를 내므로 `APPROVED`로 보인다.
- **`FAILED`로 끝난 제안의 `executedAt`**: 새로 색인하면 `null`이다.
- **era1 파일이나 원본 블록으로 채운 StableNet DB의 가스 가격**: 헤더의 가스 팁이 빈 값인 블록에서 `effectiveGasPrice`가 높게 저장됐을 수 있고, 이 값으로 계산한 잔액도 달라진다. RPC로 받은 블록은 해당하지 않는다.

## v0.3.x에서 v0.4.0으로

### 요약

- 설정 키는 그대로 쓴다. 다만 v0.3.x가 무시하던 모르는 키가 있으면 이제 시작하지 않는다.
- PostgreSQL schema는 버전 13에서 26으로 올라간다. 올린 DB는 v0.3.x가 열지 않는다. 올리기 전에 백업한다.
- Pebble의 저장 형식 버전은 그대로다.
- 기존 GraphQL 필드와 JSON-RPC 메서드는 남아 있다. 요청 상한과 권한은 더 엄격해졌다.
- 일부 저장값은 재색인해야 바로잡힌다. 아래 "재색인이 필요한 경우"를 본다.

### 올리기 전에 고칠 것

해당하는 항목만 고친다.

| 지금 쓰는 것 | 바뀐 점과 할 일 |
| --- | --- |
| 모르는 키, 오타, `indexer:`처럼 값이 없는 절이 있는 설정 파일 | v0.3.x는 대부분 무시했다. v0.4.0은 시작하지 않는다. v0.3.x의 `config.example.yaml`과 `configs/config-devnet.yaml`에 있던 `storage` 절을 지운다. YAML의 별칭(`*name`)과 병합 키(`<<`)도 쓸 수 없다 |
| `log.format: json`과 함께 쓰는 `log.level` | v0.3.x는 `level`을 무시하고 항상 `info`로 남겼다. v0.4.0은 적용한다. `warn`이면 `info` 로그가 더는 남지 않는다 |
| `/ws` 구독 | 없앴다(404). `/graphql/ws`를 쓴다. 설정 `api.enable_websocket`과 `--websocket`은 경고만 남기며 다음 릴리스에서 없앤다. 켜진 API가 이것뿐이면 시작하지 않는다 |
| subprotocol `graphql-ws`만 제안하는 구독 클라이언트 | 브라우저에서 연결이 실패한다. `graphql-transport-ws`를 쓴다. [Frontend integration](FRONTEND_MIGRATION.md) |
| key 없이 부르는 `setContractABI`, `deleteContractABI` | `api.keys`의 key와 `admin_abi` 스코프가 필요하다. [API 키 스코프](CONFIG.md#notifications) |
| key 없이 부르는 `/subscribers` | `ops_admin` 스코프를 가진 key가 필요하다 |
| `/v1/subscriptions/stream?api_key=` | v0.4.0은 받고 경고를 남긴다. 다음 릴리스는 거절한다. 브라우저는 [일회용 티켓](API.md#브라우저의-stream-연결), 그 밖의 클라이언트는 헤더를 쓴다 |
| 10,000을 넘는 목록 `offset` | 거절한다. `after` 커서로 넘기거나 `api.max_offset`을 올린다 |
| 범위가 넓은 `eth_getLogs` | 10,000블록이나 10,000행을 넘으면 `-32060`이다. v0.3.x는 Pebble에서만 블록 수를 제한했고 오류는 `-32603`이었다. 범위를 나눈다. `fromBlock`을 생략하면 0이므로, 블록이 그보다 많은 체인에서는 `fromBlock`을 준다 |
| 필터를 여러 개 쓰는 JSON-RPC 클라이언트 | 클라이언트 주소마다 64개다(`api.jsonrpc.max_filters_per_client`). 프록시 뒤에서 `api.trusted_proxies`를 비워 두면 모든 클라이언트가 이 수를 함께 쓴다 |
| 순서대로 커지는 JSON-RPC 필터 id | 무작위 128비트 값이다. 받은 문자열을 그대로 쓴다 |
| JSON-RPC 배치 | 항목마다 속도 제한 토큰을 1개 쓴다. 큰 배치를 보내는 클라이언트가 있으면 `api.rate_limit`을 확인한다. 응답의 합은 32 MiB까지다 |
| 페이지 크기를 생략한 GraphQL 목록 | 복잡도를 1행이 아니라 기본 페이지 크기(대부분 10행)로 계산한다. 중첩한 조회가 `QUERY_TOO_COMPLEX`로 거절되면 `limit`을 줄여 적거나 조회를 나눈다 |
| `limit: 0`으로 토큰 목록을 한 번에 받기 | `tokens`와 `tokenHolders`는 한 번에 100행까지만 준다. 0 이하는 20행이다. 커서로 넘긴다 |
| 12초를 넘는 조회, 동시에 여러 개 실행하는 통계 조회 | 시간 상한과 동시 실행 상한(체인마다 2개)이 있다. 거절되면 잠시 뒤 다시 부른다. 설정은 `api.graphql.max_execution_time`, `api.jsonrpc.max_execution_time`, `api.max_concurrent_statistics`다 |
| PostgreSQL 14 이하 | 지원하지 않는다. 15 이상을 쓴다 |
| PostgreSQL DSN | 읽는 규칙이 바뀌었다. 비밀번호의 특수문자, 호스트 생략, IPv6, TLS 인증서 경로가 달라질 수 있다. [Configuration Guide](CONFIG.md)의 PostgreSQL 절에 있는 표와 대조한다 |
| 시스템 헤더를 바꾸는 webhook 설정 | `Content-Type`, `X-Event-Type`, `X-Webhook-*`, 서명 헤더는 직접 정할 수 없다 |
| 비잔티움 이전 영수증이 있는 체인의 색인 | 틀린 `status`를 저장하지 않고 그 높이에서 색인을 멈춘다. [체인 계약](CHAIN_CUSTOMIZATION.md) |
| 저장소의 Go 패키지를 import하는 코드 | 호환을 약속하지 않는다. 버전을 고정하고 다시 빌드한다. [확장 문서](EXTENDING.md) |

모든 상한과 오류 코드는 [요청 상한과 오류 코드](API.md#요청-상한과-오류-코드)에 있다.

### 응답이 달라지는 조회

값이 바로잡히거나 채워진 것이다. 클라이언트가 이전 값에 기대고 있으면 확인한다.

- GraphQL 목록의 `Transaction.receipt`: 전에는 `null`이던 곳에 영수증이 온다. 한 요청에서 10,000건까지 채운다. REST의 주소 거래 목록도 같다.
- `topMiners.totalRewards`: 실제로 낸 가스 가격으로 계산한다.
- `tokenBalances`: 체인의 native 코인을 나타내는 토큰은 이동 로그의 합이 아니라 native 잔액을 보인다. 목록은 주소 순서이고 이 토큰은 맨 뒤에 온다. StableNet의 native 코인 컨트랙트와 Arc의 USDC 컨트랙트가 해당한다. `balance.native`가 꺼져 있거나 채우는 중이면 이 토큰은 목록에 없다.
- StableNet 검증자 통계: 제안한 블록 수를 채우고, 서명 통계는 저장된 서명 기록으로 계산하며, 주소 순서로 보인다.
- StableNet `proposals`, `depositMintProposals`: 필터 값을 생략하면 전체를 뜻한다. 전에는 빈 목록이 올 수 있었다.
- PostgreSQL의 `wbftBlockExtraByHash`, `getWBFTBlockExtraByHash`: 색인된 블록에서 `null`이 오던 문제를 고쳤다.
- 노드와 저장소의 실패: 원문 대신 고정 문구로 답한다. 원인은 서버 로그에 있다. 문구가 아니라 오류 코드로 판단한다.
- 컨트랙트 검증: 바이트코드가 비슷한 것으로는 통과하지 않고, 이미 검증된 컨트랙트는 덮어쓰지 않는다.

### 순서

1. 설정을 위 표와 대조해 새 설정 파일을 만든다. 설정만 따로 검사하는 명령은 없다. 모르는 키나 잘못된 값이 있으면 시작할 때 줄 번호를 알리는 오류로 끝난다. 모르는 키의 이름은 비밀번호나 API key일 수 있어 보이지 않는다. 예: `line 12: api: unknown setting`.
2. 이 DB를 쓰는 이전 빌드를 모두 멈춘다. `node.role: api` 프로세스도 멈춘다. migration은 표의 잠금을 얻을 때까지 진행 중인 조회를 기다린다.
3. DB를 백업하고, 이전 빌드와 이전 설정 파일도 함께 보관한다. Pebble은 프로세스를 멈춘 뒤에 폴더를 복사해야 한다. PostgreSQL은 되돌리는 방법이 백업뿐이다.
4. 새 빌드로 바꾸고 색인 프로세스(`all` 또는 `ingest`)를 먼저 시작한다. PostgreSQL migration은 이때 적용된다. 표를 다시 쓰지 않는다.
5. 색인이 이어지는지 확인한 뒤 `api` 프로세스를 시작한다. `api` 프로세스는 migration을 적용하지 않는다. 노드에서 체인을 확인하지 못하면 시작하지 않으므로 노드가 응답하는지 먼저 본다.
6. `/version`의 `buildVersion`과 `gitCommit`에서 빌드를, 로그에서 `Unsupported setting ignored` 경고를 확인한다.

PostgreSQL은 이미 저장한 행의 필터 컬럼을 수집과 함께 채운다. 끝나면 `info` 수준의 `Filter columns filled` 로그가 한 번 남는다. 채울 행이 없거나 읽을 수 없는 행이 있으면 남지 않는다. 어느 쪽이든 응답은 같다. [필터 컬럼](CONFIG.md#필터-컬럼-migration-26)

### 되돌리기

v0.3.x는 schema 13까지만 연다. PostgreSQL은 올리기 전의 백업을 복구한다. Pebble도 백업으로 되돌리기를 권한다. 빌드와 설정 파일도 보관해 둔 것으로 되돌린다. 새 설정 파일을 그대로 쓰면 v0.3.x는 새 키를 대부분 무시하므로 새 키로 켠 제한과 권한이 적용되지 않는다. `operations`와 `features` 절에 새 키가 있으면 시작하지 않는다.

### 재색인이 필요한 경우

업그레이드는 저장된 값을 다시 계산하지 않는다. 아래 값이 필요하면 `--reindex`로 다시 색인한다. 컨트랙트 검증 정보와 ABI는 남는다. [재인덱싱](CONFIG.md#재인덱싱-reindex)

- **Pebble의 native 잔액**: 이전 버전이 만든 DB는 genesis 잔액이 있는 계정의 최신 잔액이 틀릴 수 있다. GraphQL `addressBalance`를 노드의 `eth_getBalance`와 비교한다. 다르면 재색인한다. 재색인하지 않으면 틀린 값에서 계속 계산한다. PostgreSQL은 해당하지 않는다.
- **컨트랙트 생성 기록의 `bytecodeSize`**: 이전 버전은 다른 길이를 저장했다. 새로 색인한 기록은 생성 입력의 길이다.
- **토큰의 이름, 기호, URI와 이동 금액**: v0.3.1 이하가 저장한 값은 v0.3.2의 수정이 반영되지 않았다. v0.4.0의 길이 상한도 새로 색인한 값에만 적용된다.

재색인은 시작 높이부터 노드의 상태를 읽는다. 노드에 그 상태가 남아 있는지 먼저 확인한다. [Configuration Guide](CONFIG.md)

### 새로 쓸 수 있는 것

- JSON-RPC 버전 2(`/rpc/v2`)와 OpenRPC 문서(`/openrpc.json`, `/rpc/v2/openrpc.json`). `/rpc`는 `/rpc/v1`과 같고 기존 응답 형식을 유지한다. [API 안내](API.md)
- 표준 조회 메서드 `eth_chainId`, `eth_blockNumber`, `eth_getBlockByNumber`, `eth_getBlockByHash`, `eth_getTransactionByHash`, `eth_getTransactionReceipt`
- 구독 메시지 묶음 전송(`batchIntervalMs`)과 GraphQL 형식의 구독 응답(`payloadFormat`)
- 알림 payload 버전 2(`payloadVersion: v2`)와 브라우저용 stream 티켓
- 컨트랙트 검증 등급(`matchGrade`)과 불변 변수 값(`immutables`)
- `/version`의 빌드, 프로토콜, schema, 체인 정보
- 노드의 실행 결과를 직접 받는 실행 수집 모드. 기본으로 꺼져 있고 운영 환경에서 검증하지 않았다. [운영 설정 준비 현황](OPERATIONS_READINESS.md)
