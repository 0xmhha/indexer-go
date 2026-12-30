# Frontend 연동 안내

화면에서 필드를 골라 읽으면 GraphQL, 새 이벤트를 바로 받으면 `/graphql/ws`, 정해진 조회를 자주 반복하면 REST `/v1`을 쓴다.
이 문서는 프로토콜을 고르는 기준과 공통 규칙을 설명한다. 인자와 응답의 전체 설명은 [API 안내](../API.md)에 있다.

## 1. 프로토콜 고르기

| 하려는 일 | 쓸 것 | 주소 |
| --- | --- | --- |
| 화면마다 다른 필드 조합을 한 번에 읽는다 | GraphQL | `POST /graphql` |
| 새 블록, 트랜잭션, 로그, reorg를 받는다 | GraphQL 구독 | `GET /graphql/ws` (WebSocket) |
| 블록·거래 목록, 주소 요약, 통계를 자주 반복해 읽는다 | REST | `GET /v1/...` |
| Ethereum 라이브러리의 읽기 호출과 `eth_getLogs`를 쓴다 | JSON-RPC | `POST /rpc` |
| 이름 있는 파라미터, `idx_*` 메서드, 0x 16진수 수량이 필요하다 | JSON-RPC v2 | `POST /rpc/v2` |
| 자기 알림 설정에 걸린 이벤트를 받는다 (API key 필요) | 알림 스트림 | `GET /v1/subscriptions/stream` (WebSocket) |

- `/rpc`와 `/rpc/v1`은 같은 요청에 같은 바이트로 답한다. 새 코드에서 `idx_*`를 쓰려면 `/rpc/v2`를 쓴다.
- JSON-RPC에는 `eth_subscribe`와 `eth_call`이 없다. 실시간 수신은 WebSocket 두 가지 중 하나를 쓴다.
- GraphQL 구독과 알림 스트림은 전달 보장이 다르다. 알림 스트림은 연결이 끊긴 동안의 알림을 다시 보내지 않는다.
- REST 응답은 GraphQL과 같은 `data`/`errors` 구조다. 성공 응답에는 ETag와 1초 `Cache-Control`이 붙는다.
  실행 수집 모드의 서버는 ETag를 붙이지 않는다.

REST 경로와 JSON-RPC 메서드의 목록은 [API 안내의 REST](../API.md#3-rest)와 [JSON-RPC API](../API.md#4-json-rpc-api)에 있다.

### 서버가 무엇을 제공하는지 확인하기

서버 설정에 따라 제공하는 기능이 다르다. 붙기 전에 아래를 확인한다.

- `GET /version`: 빌드, JSON-RPC 프로토콜, GraphQL 스키마 hash, 체인 profile, 켜진 기능
- `GET /openrpc.json`: `/rpc`의 메서드와 인자
- `GET /rpc/v2/openrpc.json`: `/rpc/v2`의 메서드, 인자, 결과 형식
- `POST /graphql`의 introspection: 실제 스키마

`node.role: ingest` 프로세스는 API를 제공하지 않는다. `indexer.mode: declared` 서버는 GraphQL 확장과 구독만 제공한다.

## 2. 인증

읽기 API는 기본 설정에서 key 없이 쓸 수 있다.

| 경우 | 필요한 것 |
| --- | --- |
| 블록, 거래, 로그, 주소 조회 (기본 설정) | 없음 |
| 알림 설정 API, 알림 스트림 | `notify_write` 스코프의 API key |
| 컨트랙트 ABI 등록·삭제 | `admin_abi` 스코프의 API key |
| 서버가 `enable_api_key_auth: true`인 경우 | `/health`, `/version`, `/metrics` 밖의 모든 경로에 key |

- key는 `X-API-Key: YOUR_API_KEY` 또는 `Authorization: Bearer YOUR_API_KEY` 헤더로 보낸다.
- `?api_key=`로도 받지만 URL은 로그와 기록에 남을 수 있다. 알림 스트림은 이 방식을 거절한다.
- 브라우저 코드에 넣은 key는 방문자가 읽을 수 있다. 여러 사용자가 함께 쓰는 비밀 key를 화면 코드에 넣지 않는다.
- key를 설정한 서버에 모르는 key를 보내면 key가 필요 없는 경로도 401이다.
- 요청 속도 제한은 기본으로 켜져 있다. 클라이언트 주소마다 초당 100개, burst 200개다. 넘으면 429와 `Retry-After`를 받는다.

### 브라우저의 알림 스트림 티켓

브라우저는 WebSocket에 헤더를 붙일 수 없으므로 일회용 티켓을 쓴다.

1. `POST /v1/auth/ws-ticket`을 key 헤더와 함께 보낸다.
2. 30초 안에 `/v1/subscriptions/stream?ticket=...`으로 연결한다.

티켓은 한 번만 쓰고 알림 스트림에만 쓴다. 다시 연결할 때는 새로 발급한다.
`enable_api_key_auth: true`인 서버의 `/graphql/ws`에는 티켓이 통하지 않는다. 브라우저는 `?api_key=`로만 연결할 수 있으므로, 그 key가 방문자에게 보여도 되는지 먼저 정한다.
응답 형식과 실패 코드는 [API 안내의 브라우저 stream 연결](../API.md#브라우저의-stream-연결)에 있다.

## 3. 멀티체인 경로

멀티체인 서버에서는 체인마다 `/chains/{id}/`를 앞에 붙인다.

| 단일 체인 | 멀티체인 |
| --- | --- |
| `/graphql`, `/graphql/ws` | `/chains/{id}/graphql`, `/chains/{id}/graphql/ws` |
| `/rpc`, `/rpc/v2` | `/chains/{id}/rpc`, `/chains/{id}/rpc/v2` |
| `/v1/...` | `/chains/{id}/v1/...` |
| `/openrpc.json`, `/version` | `/chains/{id}/openrpc.json`, `/chains/{id}/version` |

- 체인 목록은 `GET /chains`로 읽는다.
- 모르는 체인은 404, 실행 중이 아닌 체인은 503이다.
- 루트의 `/graphql`, `/rpc`, `/v1/...`은 없다. `/api`(Etherscan 호환)와 `/mcp`도 멀티체인 서버에는 없다.
- 컨트랙트 검증(`verifyContract`)은 멀티체인 서버에서 쓸 수 없다.
- 멀티체인의 GraphQL에는 노드를 호출하는 필드(`contractCall`, `liveBalance`, `transactionStatus`, `internalTransactionsRPC`)가 없다.
- 스트림 티켓은 루트의 `/v1/auth/ws-ticket`에서 발급해 어느 체인에도 쓸 수 있다.

## 4. 오류와 부분 커버리지의 원칙

응답에 데이터가 없다고 해서 체인에 그 데이터가 없다는 뜻은 아니다.

- 오류는 메시지 문구가 아니라 코드로 분기한다. GraphQL은 `errors[].extensions.code`, JSON-RPC는 `error.code`를 본다. 코드가 없는 오류도 있다.
- GraphQL은 HTTP 200으로 오류를 답할 수 있다. 상태 코드와 `errors`를 함께 확인한다.
- `internal error`는 서버의 실패다. 입력을 고쳐도 해결되지 않으므로 잠시 뒤 다시 시도한다.
- `RETRY_LATER`나 `Retry-After`를 받으면 지정한 시간만큼 기다린다.
- 빈 목록을 받으면 [부분 커버리지](CONCEPTS.md#5-부분-커버리지)를 확인한다. 기능이 꺼져 있어도 빈 목록일 수 있다.

## 5. 문서 목록

| 문서 | 내용 |
| --- | --- |
| [CONCEPTS](CONCEPTS.md) | reorg, 최종성, 커서, `scannedThrough`, 부분 커버리지 |
| [CHEATSHEET](CHEATSHEET.md) | 큰 정수, hash, 주소, 시각, 커서의 형식 |
| [ERRORS](ERRORS.md) | 프로토콜별 오류 코드와 대응 |
| [Frontend query migration](MIGRATION.md) | 동작하지 않는 기존 frontend query와 대체 방법 (영어) |
