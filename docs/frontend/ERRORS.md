# 오류 코드와 대응

오류는 프로토콜마다 다른 자리에 코드를 담으므로, 메시지 문구가 아니라 코드와 상태 값으로 분기한다.
여기에는 소스에서 확인한 코드만 적는다. 코드 없이 문구만 오는 오류도 있다.

## 1. 모든 HTTP 요청

프로토콜에 닿기 전에 거절하는 응답은 형식이 다르다.

| 상태 | 본문 | 원인 | 대응 |
| --- | --- | --- | --- |
| 401 | `{"error":"unauthorized","message":...}` (`code` 없음) | 모르는 API key, 또는 필수인 key가 없다 | key를 확인한다 |
| 429 | `{"error":"rate limit exceeded",...}` | 주소별 속도 제한 | `Retry-After`만큼 기다린다 |
| 404 | 경로마다 다름 | 없는 경로, 모르는 체인 | 주소를 확인한다 |
| 503 | 경로마다 다름 | 실행 중이 아닌 체인 | 잠시 뒤 다시 시도한다 |
| 500 | `{"error":"chain API is unavailable"}` | 체인 API를 만들지 못했다 | 운영자에게 알린다 |

## 2. GraphQL

코드는 `errors[].extensions.code`에 있고, 따로 적지 않으면 HTTP 200이다.

| 코드 | 원인 | 대응 |
| --- | --- | --- |
| `QUERY_TOO_DEEP` | 중첩이 `max_depth`(기본 15)를 넘는다 | 선택을 줄인다 |
| `QUERY_TOO_COMPLEX` | 복잡도가 `max_complexity`(기본 5000)를 넘는다 | 필드나 `limit`을 줄이고 요청을 나눈다 |
| `OFFSET_TOO_LARGE` | `offset`이 상한(기본 10,000)을 넘는다 | `after` 커서로 읽는다 |
| `REQUEST_TOO_LARGE` (HTTP 413) | 본문이 1 MiB를 넘는다 | 요청을 나눈다 |
| `QUERY_TIMEOUT` | query가 실행 시간(기본 12초)을 넘었다. `data`가 없다 | 범위를 줄여 다시 보낸다 |
| `RETRY_LATER` | 통계 query가 동시 실행 상한에 걸렸다 | `extensions.retryAfterMs` 뒤에 다시 보낸다 |
| `INVALID_ARGUMENT` | 인자 형식이 틀렸다. `extensions.argument`가 이름이다 | 입력을 고친다 |
| `UNAUTHENTICATED` | 알림 API나 컨트랙트 ABI 등록·삭제를 key 없이 호출했다 | key를 보낸다 |
| `FORBIDDEN` | key에 필요한 스코프가 없다 | 스코프가 있는 key를 쓴다 |
| `ALREADY_VERIFIED` | 이미 검증한 컨트랙트다 | 저장된 결과를 조회한다 |
| `ALREADY_PENDING` | 같은 주소의 검증이 진행 중이다 | 끝난 뒤 조회한다 |
| `TOO_MANY_PENDING` | 대기 중인 검증이 많다 | 나중에 다시 보낸다 |
| `VERIFICATION_TIMEOUT` | 검증이 시간 안에 끝나지 않았다. 저장하지 않는다 | 다시 보낸다 |

`executionCalls` 조회는 소문자 코드를 쓴다.

| 코드 | 원인 | 대응 |
| --- | --- | --- |
| `invalid_execution_call_query` | 인자 조합이 틀렸다 | 입력을 고친다 |
| `execution_call_cursor_stale` | 커서가 저장한 데이터와 맞지 않는다 | 첫 페이지부터 읽는다 |
| `execution_call_cancelled` | 요청이 취소되었거나 시간이 끝났다 | 범위를 줄여 다시 보낸다 |
| `execution_calls_not_collected` | 범위의 호출을 수집하지 않았다. `extensions.missing`이 있을 수 있다 | 수집된 범위만 조회한다 |
| `execution_calls_unavailable` | 서버가 호출 조회를 지원하지 않거나 읽지 못했다 | 다시 시도하고, 반복되면 그 기능을 끈다 |

코드가 없는 대표 오류는 다음과 같다.

| 문구 | 원인과 대응 |
| --- | --- |
| `invalid pagination cursor` | 커서가 맞지 않는다. 첫 페이지부터 읽는다 |
| `offset above 10000 requires a block range ...` | 블록 범위 없는 조회의 `offset`이 크다. 범위를 주거나 커서를 쓴다 |
| `internal error` | 서버의 실패다. 잠시 뒤 다시 시도하고, 계속되면 운영자에게 알린다 |
| 문법·검증 오류 | query가 스키마와 맞지 않는다. 문서를 고친다 |

## 3. GraphQL WebSocket (`/graphql/ws`)

구독 하나의 실패는 그 `id`의 `error` 메시지로 온다. `payload`는 `{message, extensions}` 배열이다.

| `extensions.code` | 원인 | 대응 |
| --- | --- | --- |
| `SLOW_SUBSCRIBER` | 읽는 속도가 느려 대기열이 넘쳤다. 이어서 close 1008 | `extensions.resumeFrom`이 있으면 거기부터 다시 구독하고 `sequence`로 중복을 거른다. 없으면 상태를 다시 조회한다 |
| `SEQUENCE_TOO_OLD` | 요청한 순서의 이벤트를 이미 지웠다. `extensions.oldest`가 있을 수 있다 | snapshot부터 다시 시작한다 |
| `RESUME_UNSUPPORTED` | 서버가 재개를 지원하지 않는다 | `fromSequence` 없이 구독하고 상태를 조회한다 |
| `RETRY_LATER` | 재개 읽기를 오래 기다렸다 | `retryAfterMs` 뒤에 다시 구독한다 |
| `TOO_MANY_SUBSCRIPTIONS` | 연결당 구독 수를 넘었다. `extensions.limit`이 있다 | 구독을 줄이거나 연결을 나눈다 |

코드 없이 문구만 오는 구독 오류도 있다. 잘못된 `fromSequence`, 이미 쓰는 `id`, 읽을 수 없는 필터가 그렇다. 같은 요청을 되풀이하지 않는다.

`payloadFormat: "graphql"` 연결의 `next`에는 `errors`가 담길 수 있고 `QUERY_TIMEOUT`이 올 수 있다. 구독은 계속된다.

| 연결 결과 | 원인 | 대응 |
| --- | --- | --- |
| close 4400 | `connection_init`의 `payloadFormat`이나 묶음 옵션이 틀렸다 | 옵션을 고친다 |
| close 4408 | 정한 시간 안에 `connection_init`이 없었다 (서버가 설정한 경우) | 연결 직후 `connection_init`을 보낸다 |
| close 1008 | 구독자가 느리다 | 다시 연결해 재개한다 |
| close 1009 | 클라이언트 메시지가 4 KiB를 넘었다 | 구독 문서를 줄인다 |
| close 1011 | 서버 내부 오류 | 다시 연결한다. 같은 요청이 반복해서 끊기면 구독 내용을 바꾼다 |
| close 1001 | 서버 종료 또는 이벤트 흐름 중단 | 잠시 뒤 다시 연결한다 |
| HTTP 429 `SUBSCRIPTION_REFUSED` | 연결 수 상한 | 연결을 줄이고 간격을 늘려 다시 시도한다 |
| HTTP 403 | 허용하지 않은 Origin | 서버의 `api.allowed_origins`를 확인한다 |

브라우저의 WebSocket은 연결 전 거절의 HTTP 상태와 본문을 읽을 수 없다. close 1006만 보인다. 6장의 알림 스트림도 같다.

## 4. REST (`/v1`)

GraphQL query를 실행하므로 `errors`의 코드는 2장과 같다.

| 상태 | 원인 | 대응 |
| --- | --- | --- |
| 200 | 성공. `errors`가 함께 올 수 있다 | `errors`를 확인한다 |
| 304 | `If-None-Match`가 ETag와 같다 | 가진 응답을 쓴다 |
| 400 `{"error":...}` | 파라미터가 틀렸다. `offset` 상한 초과도 같다 | 입력을 고친다 |
| 404, 405 | 없는 경로, `GET`·`HEAD`가 아닌 요청 | 요청을 고친다 |
| 503 | 통계 조회가 몰렸거나(`Retry-After`) `QUERY_TIMEOUT` | 기다리거나 범위를 줄인다 |
| 500 | 모든 `data`가 `null`인 실패. 잘못된 커서나 블록 범위도 여기에 든다 | `errors`를 확인한다. 입력 문제면 고치고 `internal error`면 다시 시도한다 |

## 5. JSON-RPC (`/rpc`, `/rpc/v1`, `/rpc/v2`)

오류는 `error.code`에 있고 HTTP 상태는 대부분 200이다.
코드의 뜻 전체는 [API 안내의 오류 코드 표](../API.md#오류-코드-표)에 있고, 아래는 클라이언트의 대응이다.

| 코드 | 이름 | 대응 |
| --- | --- | --- |
| `-32700` | `ParseError` | JSON과 본문 크기(2 MiB)를 확인한다 |
| `-32600` | `InvalidRequest` | 요청 객체와 배치 크기(100개)를 확인한다 |
| `-32601` | `MethodNotFound` | 경로의 버전과 OpenRPC 문서를 확인한다 |
| `-32602` | `InvalidParams` | 입력을 고친다. `data.code`가 `OFFSET_TOO_LARGE`이면 커서를 쓴다 |
| `-32603` | `InternalError` | 다시 시도한다. 다만 v1의 `block not found`, `transaction not found`, `receipt not found`도 이 코드다. 이때는 없음으로 처리하고, 방금 보낸 트랜잭션이면 색인을 기다린다 |
| `-32000` | `FilterNotFound` | 필터를 다시 만들고 빈 구간은 `eth_getLogs`로 읽는다. 필터는 5분 동안 조회하지 않거나 서버가 다시 시작하면 사라진다 |
| `-32000` | `InvalidBlockRange` | 시작과 끝 블록을 바로잡는다 |
| `-32000` | `BlockNotFound`, `BalanceNotAvailable` | 색인하지 않은 값으로 표시한다. 0으로 표시하지 않는다 |
| `-32001` | `Unauthorized` | API key를 보낸다 |
| `-32002` | `Forbidden` | 필요한 스코프의 key를 쓴다 |
| `-32005` | `RateLimited` | HTTP 429다. `Retry-After` 뒤에 다시 보내거나 배치를 줄인다 |
| `-32050` | `SnapshotUnavailable`, `ExecutionCallsUnavailable` | 잠시 뒤 다시 시도한다 |
| `-32051` | `ExecutionCallsNotCollected` | 수집된 범위만 조회한다 |
| `-32052` | `ExecutionCallCursorStale` | 첫 페이지부터 읽는다 |
| `-32053` | `AddressIndexIncomplete` | 색인이 끝날 때까지 "준비 중"으로 표시한다 |
| `-32054` | `IndexIncomplete` | `data.feature`를 확인하고 그 화면을 끄거나 범위를 바꾼다 |
| `-32060` | `LimitExceeded` | 블록 범위, 배치, 필터 수를 줄인다 |
| `-32061` | `RequestTimeout` | 배치를 나누거나 범위를 줄여 다시 보낸다 |
| `-32062` | `ServerBusy` | `data.retryAfterMs` 뒤에 다시 보낸다 |

- `-32000`은 여러 뜻이 함께 쓴다. 호출한 메서드로 구분한다.
- 표준 `eth_*` 메서드는 없는 블록이나 트랜잭션에 오류가 아니라 `result: null`을 답한다. `eth_getBalance`는 예외로 `-32000`이다.

## 6. 알림 스트림 (`/v1/subscriptions/stream`)

연결 전의 거절은 `{"code":"...","error":"..."}` 본문으로 온다. 모르는 API key는 1장의 401 형식이라 `code`가 없다.

| 응답 | 원인 | 대응 |
| --- | --- | --- |
| 401 `UNAUTHENTICATED` | key나 티켓이 없거나 틀렸다. URL의 `api_key`도 거절한다 | 헤더나 새 티켓을 쓴다 |
| 403 `FORBIDDEN` | `notify_write` 스코프가 없다 | 스코프가 있는 key를 쓴다 |
| 400 `BAD_REQUEST` | 티켓과 key 헤더를 함께 보냈다 | 하나만 보낸다 |
| 429 `STREAM_REFUSED` | key의 동시 연결 수(기본 4)를 넘었다 | 쓰지 않는 연결을 닫는다 |
| 503 `STREAM_REFUSED` | 서버가 종료 중이다 | 잠시 뒤 다시 연결한다 |
| 400 `STREAM_REFUSED` | 그 밖의 거절 | 요청을 확인한다 |

티켓 발급(`POST /v1/auth/ws-ticket`)은 401, 403, 429 `TOO_MANY_TICKETS`, 500 `INTERNAL`로 거절할 수 있다.

| close 코드 | 원인 | 대응 |
| --- | --- | --- |
| 1008 `SLOW_SUBSCRIBER` | 대기 메시지가 1,024개나 16 MiB를 넘었다 | 메시지를 바로 읽고 다시 연결한다 |
| 1009 | 클라이언트 메시지가 4 KiB를 넘었다 | 큰 메시지를 보내지 않는다 |
| 1001 | 서버가 종료한다 | 잠시 뒤 다시 연결한다 |

연결 뒤에 오는 메시지의 `type`은 `notification`, `lagging`, `error`다.

- `lagging`: `from_block`부터 `delivery: fast` 평가를 건너뛰었다. 그 범위의 상태를 조회해 맞춘다.
- `error`: 설정의 조건식 평가가 실패했다. `disabled`가 참이면 설정이 꺼졌으므로 고친다.
- 연결이 없는 동안의 알림은 다시 오지 않는다. 놓치면 안 되는 알림은 webhook을 쓴다.
