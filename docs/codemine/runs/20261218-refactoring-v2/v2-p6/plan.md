# V2-P6: OpenRPC, 버전 API, DataLoader, 통합 WebSocket

기준 main `9b0b1223`, 브랜치 `docs/next-phase-plans`.
상위 정본은 [설계서 §5.5, §5.6, §6, §7 Phase 6](../../../../analysis/refactoring-v2-design.md)과
[검증서 §3 Phase 6, §4.5](../../../../analysis/refactoring-v2-verification.md)다.

이 문서는 구현 문서다. V2-P6은 V2-P3B보다 먼저 구현한다(작업 보드 결정 D26).
2026-12-22에 main `9b0b1223`의 코드와 다시 대조했다.

## 1. 목적

프런트엔드와 외부 클라이언트가 쓰는 API 계층을 규격화하고 빠르게 한다. 네 묶음이다.

- JSON-RPC: 메서드 레지스트리 하나에서 디스패치와 OpenRPC 1.3.2 문서를 함께 만든다. v1과 v2를 나눈다.
- GraphQL: `types.go`를 쪼개고, 요청 범위 DataLoader로 N+1을 없앤다. DB 스냅샷과 외부 RPC 호출을 분리한다.
- 서버 조립: 단일 체인과 멀티체인이 같은 라우트 조립을 쓴다.
- WebSocket: `pkg/stream` v2. 구독 색인, 배칭, 재연결 폭풍 방어, 브라우저 안전 인증. 좀비 `/ws` 허브를 지운다.

수집 경로의 계약(pool4, part2, API 예약 1, RPC5, 두 번의 EVM 실행, final canonical → generation fence → COMMIT → exact ACK)은 바꾸지 않는다.
API 계층은 이 계약에 새 부하를 주지 않는다.

## 2. 현재 코드에서 확인한 사실

모두 main `9b0b1223`에서 파일을 열어 확인했다.

### 2.1 JSON-RPC

| 주제 | 확인한 사실 | 위치 |
| --- | --- | --- |
| 디스패치 | 내장 메서드가 `switch` 60개 `case`다. 그 밖은 `registeredMethod`로 간다. 설계서의 "62+"는 틀리다. | `pkg/api/jsonrpc/methods.go:133-266`, `registry.go:26-51` |
| 등록 | `RegisterMethod(name, MethodFunc)`는 이름과 함수만 받는다. 설명, 파라미터, 권한 정보가 없다. 변이 메서드는 이름 집합으로 따로 표시한다. | `registry.go:23-69` |
| 스냅샷 면제 | `notification_*`, `setContractABI`, `deleteContractABI`, 등록된 변이는 읽기 스냅샷 밖에서 돈다. | `methods.go:105` |
| 파라미터 | 핸들러가 `json.RawMessage`를 인라인 익명 구조체로 직접 푼다. 위치 배열을 구조체에 풀면 실패한다. 즉 지금은 이름 있는 객체만 받는다. 내장 핸들러에서 이렇게 푸는 곳이 50곳이다. | `methods.go:288-328`, `grep json.Unmarshal(params` |
| 없는 블록 | `getBlock`은 없으면 `InternalError`("block not found")를 낸다. `null` 결과가 아니다. | `methods.go:316-319` |
| 응답 구조체 | `Response.Result`에 `omitempty`가 있다. 성공 결과가 nil이면 `result` 키가 응답에 없을 수 있다. 확인 못 했다(실행해 보지 않음). RED로 확인한다. | `types.go:16-22` |
| `id` | `ID interface{}`라서 `id` 없음과 `id: null`을 구분하지 못한다. 알림(notification, `id` 없음)에도 응답한다. | `types.go:9-14`, `server.go:76-106` |
| 배치 | 100개 상한이 있다. 오류는 항목별로 격리된다. 항목 수만큼 속도 제한 토큰을 쓰고, 모자라면 하나도 실행하지 않고 `429`(`-32005`)를 낸다(#293). | `server.go:109-190` |
| 표준 `eth_*` | 7개(`eth_getLogs`와 필터 6개)다. `eth_chainId`, `eth_blockNumber`, `eth_getBlockBy*`, `eth_getBalance`, `net_version`, `web3_clientVersion`, `rpc_modules`는 없다. | `methods.go` `switch`, `pkg/app/testdata/api/jsonrpc-methods.txt` |
| 스냅샷 목록 | 메서드 이름 77개다(내장과 체인 확장). `notification_checkExpressions`가 빠져 있다(드리프트). | `jsonrpc-methods.txt`, `methods.go` `switch` |
| 경로 | `POST /rpc`(설정 `JSONRPCPath`)와 `POST /chains/{id}/rpc`. 프로토콜 버전 개념이 없다. | `internal/constants/constants.go:68-69`, `pkg/api/server.go:383`, `pkg/api/chains.go:130` |
| REST와 겹침 | REST는 `/v1/*`(기본 `RESTPath=/v1`)을 차지한다. `/v1/subscriptions/stream`도 같은 접두사다. | `constants.go:77-78`, `server.go:350-364` |
| 버전 | `GET /version`은 `{"version":"1.0.0","name":"indexer-go"}` 고정이다. | `server.go:434-438` |
| 빌드 버전 | `cmd/cli/cli.go`의 `version`, `commit`, `buildTime` 변수에 `-X`로 주입한다. `pkg/api`는 이를 import하지 않는다. | `cmd/cli/cli.go:21-28` |
| 인증 | 키는 헤더, `?api_key=`, Bearer에서 읽는다. 키 라벨마다 스코프가 있다(`api.key_scopes`, #289). 항목이 없는 라벨은 `notify_write`만 가진다. JSON-RPC는 `notification_*`에 `notify_write`, ABI 설정과 삭제에 `admin_abi`를 요구한다. 거부 코드는 `-32001`(키 없음), `-32002`(스코프 없음)다. | `internal/api/middleware/auth.go:98-109`, `scope.go`, `methods.go:117-132` |

### 2.2 GraphQL

| 주제 | 확인한 사실 | 위치 |
| --- | --- | --- |
| 스칼라 | `bytesType`, `bigIntType`, `addressType`, `hashType`는 모두 `graphql.String`의 별칭이다. 사용자 정의 스칼라가 아니다. | `pkg/api/graphql/types.go:7-12` |
| 스키마 노출 | 스냅샷의 타입 이름은 `String`이다. 프런트엔드 문서 137개 가운데 33개가 `$address: String!`을 선언한다. | `pkg/app/testdata/api/graphql-schema.txt`, `testdata/frontend/documents.json` |
| 파일 크기 | `types.go` 1,704줄. 타입은 패키지 전역 변수에 `init()`이 채운다. 스키마는 모듈(`module.go`, `schema_<module>.go`)로 조립한다. | `types.go:107,112,433,579,621,773,1033` |
| `Transaction.receipt` | 필드에 `Resolve`가 없다. 기본 해석기가 맵의 `receipt` 키를 읽는다. 변환 함수가 `"receipt": nil`로 시작한다. 일부 경로만 채운다. 변환 함수는 계약 생성 트랜잭션마다 영수증을 한 번 더 읽는다(`mappers.go:156-162`). | `types.go:330-332`, `mappers.go:144`, `resolvers.go:323,373`, `resolvers_historical.go:163` |
| 스냅샷 | `executeParsed`가 읽기 연산 전체를 `port.WithQuerySnapshot`으로 감싼다. 이 안에서 `rpcProxy`가 도는 필드가 있다. | `pkg/api/graphql/execution_snapshot.go:45-59`, `resolvers_address.go:76,201,207`, `resolvers_rpcproxy.go` |
| 스냅샷 활성 조건 | `ReadSnapshot`은 PostgreSQL 저장소에만 있고 실행 모드가 켜졌을 때만 REPEATABLE READ 읽기 트랜잭션을 연다. 아니면 그냥 `read(ctx)`를 부른다. | `pkg/storage/postgres/exec_read.go:35-78` |
| 점유 연결 | 스냅샷은 API 예약 연결이 있으면 그것을 쓰고 읽기가 끝날 때까지 놓지 않는다. 예약은 1개다. 쓰기 가능한 저장소이고 `max_conns`가 4 이상일 때만 예약한다. | `exec_read.go:82-91`, `query_reader.go:20-60` |
| `addressOverview` | 한 함수가 219줄(20~238)이다. 순차 I/O가 많다. | `resolvers_address.go:20-238` |
| 배치 조회 포트 | `GetTransactions(hashes)`, `GetReceipts(hashes)`가 있다. PostgreSQL은 해시 10,000개마다 SQL 한 번(`= ANY($1)`)이다(#284). Pebble은 해시마다 읽는다. 읽지 못한 항목만 nil로 두고, 부분 결과와 첫 오류를 함께 돌려준다. PostgreSQL은 조회 자체가 실패하면 모두 nil이다. | `pkg/core/port/core.go:44-56`, `pkg/storage/postgres/tx_receipts.go:72-190`, `pkg/storage/pebble_receipts.go:19-44` |
| 검증기 | `Schema.SetVerifier`의 호출처가 없다. `verifyContract` 변이는 항상 "contract verifier is not configured"다. `HandlerOptions`에 검증기 필드가 없다. | `pkg/api/graphql/schema.go:143-145`, `resolvers_contract_verification.go:98-100`, `handler.go:28-41` |
| 단일 체인 조립 | REST용으로 `graphql.NewHandler(s.storage, s.logger)`를 따로 하나 더 만든다. 옵션(제한, RPC 프록시, 알림)이 없다. REST는 `Handler.Execute`를 부르며, 이 경로에는 원래 요청 제한(깊이, 복잡도)이 적용되지 않는다. | `pkg/api/server.go:350-364`, `pkg/api/graphql/handler.go` `Execute`, `internal/api/rest/rest.go` |
| 멀티체인 조립 | 체인마다 `HandlerOptions{Limits, ExtensionsOnly, Stream, NotificationService}`로 만든다. RPC 프록시는 없다. REST는 같은 `gql` 핸들러를 쓴다. | `pkg/api/chains.go:214-240` |
| 플레이그라운드 | 멀티체인에도 `/chains/{id}/playground` 경로가 있다. HTML의 `endpoint`가 `'/graphql'`로 고정이다. 체인 경로를 가리키지 않는다. GraphQL 경로에 `Accept: text/html`로 온 요청은 다른 렌더러를 쓴다. 이 렌더러의 `endpoint`는 요청 경로이고 구독 주소는 `/subscriptions`다. 그런 라우트는 없다. | `pkg/api/chains.go:127`, `pkg/api/graphql/handler.go:103`, `request.go:75`, `playground.go` |
| 확장 API | 확장은 루트 쿼리, 변이, 구독 필드만 더한다. 기존 타입에 필드를 더하는 길이 없다. | `pkg/api/graphql/extension.go:20-85` |
| 존재하지 않는 필드 | `Block.wbft`, `Block.beaconSlot`, `Transaction.feeDelegation`, `ERC20Transfer.token`은 지금 스키마에 없다. | `graphql-schema.txt` |
| 의존성 | `gqlgen`, `gqlparser`, `schema.graphql`은 없다(#278). `graphql-go/graphql v0.8.1`이 파서를 제공한다(`language/parser`, `language/ast`). | `go.mod:15-16`, `pkg/api/graphql/request.go`, `limits.go` |
| 프런트엔드 문서 | 137개 중 깨진 것은 26개다. 27이 아니다. AA 15, 모듈 2, 주소 인덱싱 2, RPC 프록시 1, 시스템 컨트랙트 6이다. | `pkg/app/testdata/frontend/known-invalid.txt` |

### 2.3 서버 조립과 WebSocket

| 주제 | 확인한 사실 | 위치 |
| --- | --- | --- |
| `/ws` 허브 | `EnableWebSocket`이면 등록한다. 등록이 `HealthOnly` 반환보다 앞이다. 다만 App은 `ingest` 역할에서 `EnableWebSocket`을 끄므로 실행 바이너리의 `ingest`에서는 열리지 않는다. 생산자는 없다. | `pkg/api/server.go:266-273,287-290`, `pkg/app/app_api.go`, `internal/api/websocket/` |
| 구독 판별 | 쿼리 문자열에 `contains`로 "reorg", "newBlock" 등이 들어 있는지 본다. 주석에 "reorg"가 있으면 `reorg` 구독으로 오판한다. | `pkg/api/graphql/subscription.go:967-1012` |
| 확장 구독 판별 | 이름이 가장 긴 것을 `strings.Contains`로 고른다. | `extension.go:137-147` |
| 선언 | 스키마의 구독은 `consensus*` 4개, `dexTrade`, `logs`, `newBlock`, `newPendingTransactions`, `newTransaction`, `reorg`다. `chainConfig`와 `validatorSet`은 서버가 처리하지만 스키마에 없다. | `graphql-schema.txt:1056-1065`, `subscription.go:97-105` |
| 스칼라 | `newBlock` 페이로드는 `number`와 `timestamp`를 JSON 숫자로 낸다. 쿼리 응답은 문자열이다. | `subscription.go:838-843` |
| 서브프로토콜 | `graphql-transport-ws`와 `graphql-ws`를 광고한다. 클라이언트 메시지 상한은 4,096바이트다. | `subscription.go:31,217,363` |
| 엔진 색인 | 이벤트 종류별 목록(copy-on-write)이다. 같은 종류 안에서는 구독마다 `match`를 호출한다. | `pkg/stream/engine.go:191-211` |
| 큐 비우기 | `Take`는 `c.queue = c.queue[:0]`만 한다. 원소를 비우지 않는다. | `engine.go:438-456` |
| 따라잡기 | `SubscribeFrom`은 구독마다 `go c.catchUp(...)`다. 동시 실행 상한이 없다. 먼저 `ReadOutbox`로 보존 여부를 확인한다. | `pkg/stream/resume.go:68-109` |
| 폴링 | `api` 역할은 `Indexer.PollInterval`이 있으면 그 간격, 없을 때만 `DefaultPoll`(1초)이다. | `pkg/app/role.go` `streamPoll`, `pkg/stream/outboxbus.go:18` |
| outbox 신호 | `OutboxBus.Notify()`는 릴레이만 부른다. | `pkg/fetch/outbox.go:125` |
| 알림 스트림 | `/v1/subscriptions/stream`은 키 라벨이 없으면 401, `notify_write`가 없으면 403이다(#289). 읽기 한도는 4KiB다(#293). 서버 종료 때 연결을 닫는다(#273). 키당 연결 수 상한이 있다. | `pkg/api/subscription_stream.go:72-105` |
| 압축 | `EnableCompression` 사용처가 없다. `gorilla/websocket v1.5.0`을 쓴다. | `grep EnableCompression`, `go.mod:14` |
| 연결 상한 | GraphQL 구독에는 전역 연결 수, 연결당 구독 수 상한이 없다. 알림 스트림은 키당 상한(`notifications.max_streams_per_owner`)만 있다. | `subscription.go`, `internal/config/notifications.go` |

## 3. Phase 0와 겹치는 항목

Phase 0, 1, 2, 3A는 모두 머지됐다([작업 보드](../README.md)). 아래 표는 main `9b0b1223`의 코드로 확인한 상태다.

| 항목 | 설계서가 Phase 0에 둔 근거 | 현재 상태 | 이 문서에 남는 부분 |
| --- | --- | --- | --- |
| `/v1/subscriptions/stream` `SetReadLimit` | Phase 0 본문 | 끝(#293) | 없음. |
| `/ws` 허브를 `HealthOnly` 뒤로 격리 | §5.6 | 라우트 등록 순서는 그대로다. App은 `ingest`에서 허브를 켜지 않는다(§2.3). | 허브 제거(P6-20). |
| `api.Server.Stop()`의 `stopEngine()` 호출 | §2.3 11 | 끝(#273). `SubscriptionServer.Close`를 부른다. direct 모드 연결은 끊지 않는다. | §3.1. |
| `Transaction.receipt` 최소 resolver | §2.3 12 | 넣지 않았다. `v2-p0-6`이 Phase 6으로 넘겼다. | P6-10이 resolver와 로더를 함께 한다. |
| DB 스냅샷 점유 중 외부 RPC | §2.3 12 | 고치지 않았다. `v2-p0-6`이 Phase 6으로 넘겼다. | 구조적 분리(P6-11). |
| `eth_getLogs` 상한, 필터 상한, 배치 rate limit | §2.3 6 | 끝(#293, #297). 목록 `offset` 상한도 생겼다(#299). | 없음. |
| GraphQL 프래그먼트 DAG, 본문 크기, 복잡도 | §2.3 5 | 끝(#293) | 없음. |
| `TestSchemaSnapshotFullOptions` | Phase 0 | 끝(#303) | 이 문서의 스키마 변경 게이트가 이를 쓴다. |
| 스코프 모델, `EnableAPIKeyAuth` 연결 | Phase 0 `v2-p0-3` | 끝(#289) | `MethodSpec.RequiredScope`가 `middleware.Scope`를 쓴다. |
| 검증기 보안 | Phase 0 `v2-p0-2` | 끝(#272와 후속 PR) | P6-12의 선행이 풀렸다. |
| `Conn.Take` 비우기, 연결 수 상한 | §5.6(Phase 0 목록에 없음) | 고치지 않았다. | P6-14가 한다. |

### 3.1 앞선 작업이 이 Phase로 넘긴 것

[작업 보드](../README.md)의 결정과 후속 목록에 있다.

- 알림 페이로드의 체인 기준 본문(D17): P6-23.
- 아웃박스 블록 이벤트 안쪽 헤더(D18): §6.11.
- `?api_key=` 거부(SEC-13)와 일회용 티켓: P6-19.
- GraphQL 검증 경로를 연결하는 조건(후속 목록의 "V2-P6 연결 조건"): P6-12에서 지킨다.
- direct 모드 구독 연결의 종료(`v2-p0-6`): P6-14.
- 불변 변수 값의 기록과 표시(D24): P6-24.

## 4. 설계서 정정 사항

구현 전에 설계서를 고쳐야 할 곳이다. Phase 6 마감 때 설계서와 검증서에 반영했다. 파일 이름은 Phase 8 계획을 따라 `MIGRATION.md`로 했다.

1. **`switch`는 60분기다.** "62+"를 60으로 고친다(`methods.go:133-266`).
2. **프런트엔드 불일치는 26건이다.** 27이 아니다. `known-invalid.txt`의 비주석 줄이 26개이고 `CLAUDE.md`도 26이라고 쓴다. 137개 중 26개다. 설계서와 검증서의 27과 `MIGRATION_27.md`는 26으로 고친다.
3. **사용자 정의 스칼라는 계약 변경이다.** 설계서는 `Address`, `Hash`, `BigInt`, `Bytes` 스칼라에 `ParseValue`/`ParseLiteral`을 달라고 한다. 지금 이 넷은 `String`이고 프런트엔드 문서가 `$address: String!`을 쓴다. 입력 위치의 타입이 `Address!`가 되면 `String!` 변수는 검증에서 실패한다. 스냅샷도 바뀐다. 현행 스키마에서는 인자를 해석기 경계에서 검증하는 방식으로 하고(§5.6), 이름 있는 스칼라는 새 버전 스키마에서만 쓴다. 열린 질문 5다.
4. **파서는 새 의존성이 아니다.** 설계서는 AST 구독에 `gqlparser`를 든다. `gqlparser`는 `go.mod`에 없다. `gqlgen`과 함께 지워졌다(#278). 이미 쓰는 `graphql-go/graphql/language/parser`로 한다(`request.go`).
5. **`Block.wbft`, `Transaction.feeDelegation`, `Block.beaconSlot`, `ERC20Transfer.token`은 새 필드다.** "정식 Resolve를 연결"이 아니라 스키마 추가다. 체인 중립 `pkg/api/graphql`은 `x/<chain>`을 import할 수 없다(INV-7). 확장이 기존 타입에 필드를 더하는 API가 없다. 이 문서는 그 API(`AddTypeField`)를 P6-8에서 만든다. `beaconSlot`은 Go CL(Phase 4) 없이는 값이 없다. 이번 범위에서 뺀다.
6. **`DataLoader`의 `AnomaliesByTx`는 Phase 7 것이다.** 이 문서에서 뺀다.
7. **스냅샷과 RPC 충돌은 실행 모드에서만 일어난다.** 기본(비실행) 모드에서 `ReadSnapshot`은 읽기를 그냥 부른다(`exec_read.go:42-44`). 점유 시간 0ms 게이트는 실행 모드 테스트로 건다. 연결 하나를 오래 붙드는 해로움은 API 예약이 1개라서 더 크다.
8. **플레이그라운드 버그가 구체적으로 다르다.** 설계서는 "Playground 경로(`/chains/{id}/graphql`)"를 말한다. 경로는 있다(`chains.go:127`). 문제는 HTML 안의 엔드포인트가 `'/graphql'`로 고정이라 멀티체인에서 단일 체인 엔드포인트를 가리킨다는 점이다(`handler.go:103`). HTML은 `cdn.jsdelivr.net`의 스크립트를 무결성 검사 없이 불러온다. 이 보안 문제는 이 문서 범위 밖으로 두고 질문 10에 올린다.
9. **v1 파라미터는 `[obj]`가 아니다.** 설계서는 v1이 "named-object / `[obj]`"를 받는다고 쓴다. 코드는 객체만 받는다(`methods.go:289-295`). 배열을 구조체에 풀면 오류다. v1 호환 번역기는 객체를 그대로 받고 배열은 `-32602`로 둔다.
10. **`/v1` 접두사가 둘로 쓰인다.** REST는 `/v1/*`(`RESTPath` 기본)이다. JSON-RPC 프로토콜 v1을 `/v1/rpc`에 두면 REST 버전과 이름이 겹친다. 정적 경로가 와일드카드보다 앞서므로 라우팅은 된다. 그러나 `RESTPath`를 바꾸면 달라진다. 열린 질문 3이다.
11. **`graphqlSchemaHash`는 해석기 코드가 아니라 스키마의 해시다.** 스냅샷 텍스트와 같은 정규화로 계산한다. 스키마가 확장과 켜진 기능에 따라 달라지므로 요청마다가 아니라 핸들러 생성 시점에 한 번 계산한다.
12. **`WS eth_subscribe`는 이 Phase에 없다.** 설계서 §5.5 표는 "WS `eth_subscribe` 완비"라고 쓴다. §5.6과 Phase 6 본문에는 구현 항목이 없다. 현재 `CLAUDE.md`도 "no eth_subscribe"다. 이번 범위 밖으로 둔다. 열린 질문 2다.

## 5. 범위

### 5.1 범위 안

- JSON-RPC 2.0 적합성 수정(알림, `null` 결과, `id`).
- `MethodSpec` 레지스트리, `rpc.discover`, `/openrpc.json`, `rpc_modules`.
- v1 호환 번역기, v2 네임스페이스와 이름 있는 파라미터, 프로토콜 버전 협상, `GET /version`.
- GraphQL `types.go` 분해와 `TypeRegistry`, 입력 검증, DataLoader, `Transaction.receipt`, 스냅샷 분리, `ContractVerifier` 연결.
- 서버 라우트 조립 통합, 플레이그라운드 엔드포인트.
- `pkg/stream` v2: 색인, 배칭, 따라잡기 제한, AST 구독, WS 티켓 인증, `/ws` 허브 제거.
- 프런트엔드 문서 26건의 처리 방식.

### 5.2 범위 밖

- 표준 `eth_*`의 상태 의존 메서드(`eth_call`, `eth_estimateGas`, 과거 블록의 `eth_getBalance`). 인덱서가 답할 수 없다.
- `eth_subscribe`(질문 2).
- `beaconSlot`(Phase 4 의존), `AnomaliesByTx`(Phase 7).
- REST OpenAPI 3.1과 WebSocket AsyncAPI 3.0 산출(Phase 8).
- CBOR 프레이밍과 `LISTEN/NOTIFY`(P6-13에서 보류, 질문 7, 8).
- 새 성능 측정. 기존 SLO 하니스(`make test-slo`)를 그대로 쓰고, 5,000명 구독자 확장은 PERF-01 해제 전까지 목표치(비게이트)다.
- 실제 노드, 피어, 운영 DB.

## 6. 설계

### 6.1 JSON-RPC 2.0 적합성 (P6-1)

현행 서버에서 먼저 고친다. `MethodSpec`과 별개이고, 이후 모든 작업의 바탕이다.

- `Request.ID`를 `json.RawMessage`로 바꾼다. `id` 키가 없으면 알림이다. 명세는 알림에 응답하지 않는다고 한다(배치 안의 알림도 응답 배열에서 뺀다. 모두 알림인 배치는 응답 본문이 없다). HTTP 상태 코드는 구현 때 정한다.
- **기존 `/rpc`는 알림에 지금처럼 응답한다(D27).** `id` 없이 요청하고 응답을 읽는 클라이언트가 있을 수 있다. 무응답은 요청 처리의 선택 항목으로 만들고, 새 버전 경로(P6-4)에서만 켠다.
- 성공 응답의 `result`는 항상 쓴다. `Result`에서 `omitempty`를 뺀다. 그러려면 성공/오류를 가르는 응답 모양을 둘로 나누거나 `MarshalJSON`을 쓴다.
- 이 변경은 v1 응답 바이트를 바꿀 수 있다(없는 `result`가 `null`로 나온다). 영향은 RED 테스트가 보여 준다. 호환을 깨면 v1 번역기에서 옛 모양을 유지한다(P6-5).
- 확인 못 한 것: 현재 어떤 핸들러가 nil 결과를 성공으로 돌려주는지. RED가 전수로 확인한다.

### 6.2 `MethodSpec` 레지스트리 (P6-2)

설계서의 `MethodSpec[Req, Res]`는 제네릭이다. 레지스트리는 서로 다른 `Req`, `Res`를 한 맵에 담아야 하므로 타입을 지운 항목(`entry`)으로 저장한다.

```go
type Spec struct {
    Name, Namespace, Summary string
    Aliases        []string
    MinVersion, MaxVersion ProtocolVersion
    ParamStructure ParamStructure
    Access         AccessMode       // ReadOnly | Mutation
    RequiredScope  middleware.Scope // internal/api/middleware의 스코프
    Deprecated     *DeprecationInfo
    Errors         []ErrorDescriptor
    Params         []ParamDescriptor // 이름, 필수 여부, JSON Schema
    Result         ResultDescriptor
}

func Register[Req, Res any](r *Registry, s Spec, h func(context.Context, Deps, Req) (Res, *Error))
```

- `Req`, `Res`에서 파라미터와 결과의 JSON Schema를 뽑는다. 단일 진실 원천이 타입이다. 디코딩도 같은 `Req`로 한다.
- **현행 핸들러는 익명 구조체로 직접 푼다(§2.1).** 한 번에 50곳을 타입 핸들러로 바꾸지 않는다. 두 단계로 간다.
  1. 어댑터: 기존 `func(ctx, params json.RawMessage)`를 `Spec`과 함께 등록한다. `Params`는 손으로 쓴 기술자다. 디스패치 동작은 그대로다.
  2. 메서드별로 인라인 구조체를 이름 있는 `Req` 타입으로 꺼내 타입 핸들러로 옮긴다. 기계적 변환이다.
  손으로 쓴 기술자는 어긋날 수 있다. 어댑터 항목마다 "기술자로 만든 최소 유효 요청이 `InvalidParams`가 아니다"를 확인하는 테스트로 막는다.
- 레지스트리는 인스턴스다. `jsonrpc.NewServer`가 만든다. 체인 확장(`x/<chain>`)의 `RegisterMethod`는 `init()` 전역 등록이라 남는다(컴파일 단위 간 확장점의 예외). 기존 `RegisterMethod`는 `Spec`이 없는 항목을 만드는 호환 경로로 두고, 새 `RegisterSpec`을 더한다. `Spec`이 없는 항목은 `rpc.discover`에 "설명 없음"으로 나온다. 이 항목 수를 테스트가 세어 0이 되게 목표로 한다(게이트는 내장 메서드에 한한다).
- `switch`는 레지스트리 조회로 바뀐다. 변이 판별(`registeredMutation`, 이름 접두사 검사)은 `Spec.Access`로 모은다(`methods.go:105`).
- `RequiredScope` 검사는 디스패치 한 곳에서 한다. 현재 `handleMethod` 앞머리의 스코프 검사(`methods.go:117-132`, `notification_*`와 ABI 설정, 삭제)를 이 검사로 대체한다. 동작은 같아야 한다(`-32001`, `-32002`).
- `pkg/app/testdata/api/jsonrpc-methods.txt`는 레지스트리에서 생성한다. `-update`로 갱신하고 평소에는 비교한다. `notification_checkExpressions`가 들어가는 변경이 생긴다(드리프트 수정).

### 6.3 OpenRPC 1.3.2 (P6-3)

- 생성기는 `Spec`과 타입에서 결정적 JSON을 만든다. 맵 순회는 정렬한다. 같은 입력은 같은 바이트다.
- 서버 시작 시 한 번 만들어 `atomic.Pointer`에 둔다. 켜진 기능과 링크된 체인 프로필에 따라 메서드 집합이 달라진다.
- `rpc.discover`(JSON-RPC 메서드), `GET /openrpc.json`(기본 버전), `GET /v{N}/openrpc.json`, 멀티체인은 `GET /chains/{id}/v{N}/openrpc.json`. `rpc_modules`도 같은 레지스트리에서 낸다.
- 타입에서 JSON Schema를 뽑는 반사 코드는 작게 직접 쓴다. 지원 범위: 구조체, 슬라이스, 맵, 포인터, 기본형, `json.RawMessage`, `*big.Int`와 해시/주소 타입은 문자열 패턴으로 표현한다. 지원하지 않는 타입은 등록 시 패닉이 아니라 오류다. 새 의존성은 쓰지 않는다.
- **메타 스키마 검증.** 검증서는 공식 OpenRPC 1.3.2 JSON Schema로 오프라인 검증을 요구한다. 이를 하려면 (a) 메타 스키마 파일을 저장소에 넣고 (b) 스키마 검증기가 필요하다. 검증기는 새 의존성이다(`santhosh-tekuri/jsonschema` 등). §7.2에 정리했다. 대안은 우리가 만드는 부분집합만 검사하는 직접 쓴 구조 검사기다. 이 경우 "공식 메타 스키마로 검증"은 성립하지 않는다. 열린 질문 1이다.
- 메타 스키마 파일을 가져오는 일은 네트워크 요청이다. 이 문서 작성에서는 가져오지 않았다. 구현 때 출처와 해시를 기록한다.
- 전수 일치(Zero Drift) 테스트: 레지스트리의 모든 `Spec`이 `rpc.discover`에 있고, 문서의 모든 메서드를 문서가 말하는 최소 요청으로 호출했을 때 `-32601`이 아니다.

### 6.4 프로토콜 버전과 번역기 (P6-4 ~ P6-6)

| 항목 | 설계 |
| --- | --- |
| 경로 | `/rpc`(기존, v1), `/rpc/v1`, `/rpc/v2`. 멀티체인은 `/chains/{id}/rpc`와 `/chains/{id}/rpc/v{N}`. `JSONRPCPath` 설정을 바꾸면 버전 경로도 그 아래로 간다. 버전 헤더는 두지 않는다(D29). |
| 기본 경로의 버전 | `/rpc`는 v1이다. 바꾸는 설정은 두지 않는다(D29). |
| v1 | 지금 동작 그대로다. 번역기가 v1 이름(`getBlock`, `getTxResult` 등)을 v2 `Spec`에 이어 준다. 응답은 현행 바이트를 유지한다. `Deprecation: true`, `Sunset` 헤더(RFC 8594)와 `api_deprecated_method_calls_total{method}` 메트릭을 더한다. 헤더 추가는 호환이다. |
| v2 | 이름 있는 파라미터만(`ParamStructure: by-name`). 키셋 커서(`after`, `nextCursor`). 응답에 `schemaVersion`, `protocolVersion` 메타. 없는 엔티티는 `result: null`. 오류 코드 표 고정. |
| 호환 규칙 | v2 안에서는 필드 추가와 선택 인자 추가만 허용한다. 제거와 타입 변경은 v3다. 이를 어기는 변경을 막는 테스트는 OpenRPC 스냅샷 비교다(v2 문서의 이전 스냅샷 대비 제거, 타입 변경을 실패로 본다). |
| 네임스페이스 | `idx_*`(인덱서), `wbft_*`/`wemix_*`/`stablenet_*`/`beacon_*`(체인 확장), `notify_*`(알림). 현행 이름 전체의 v2 이름은 [method-names-v2.md](method-names-v2.md)에 정했다(D29). 이름은 `<namespace>_<camelCaseVerb><Noun>`이고 읽기 메서드는 `get`/`list`/`count`로 시작한다. |
| 에러 | `-32000 ~ -32099`는 서버 정의 영역이다. 기존 코드(`FilterNotFound`와 `InvalidBlockRange`=`-32000`, `Unauthorized=-32001`, `Forbidden=-32002`, `RateLimited=-32005`, `-32050` 스냅샷 불가, `LimitExceeded=-32060`)를 표에 옮긴다. 새 코드는 표에만 더한다. |
| `GET /version` | 키 `version`, `name`은 유지(호환). 더하는 키: `buildVersion`, `gitCommit`, `protocolVersions`, `defaultProtocolVersion`, `openrpcVersion`, `graphqlSchemaHash`, `chainProfile`, `enabledFeatures`. 빌드 정보(`cmd/cli`의 `version`, `commit`)는 `pkg/app`을 거쳐 `api.ServerOptions`로 주입한다(`pkg/api`가 `cmd`를 import하지 않는다). 멀티체인에서는 체인별 `chainProfile`, `enabledFeatures`를 `/chains/{id}/version`으로 준다. |

P6-4에서 정한 것이며 위 표와 다르면 아래를 따른다.

- v2의 OpenRPC 문서는 `JSONRPCPath`/v2/openrpc.json(체인별로도)이다. `/rpc/v1/openrpc.json`은 두지 않는다. `info.version`은 `2.0.0`이고 `components.errors`에 오류 코드 표를 싣는다.
- 응답에 `schemaVersion`, `protocolVersion` 같은 메타, 버전 헤더, `Deprecation` 헤더를 두지 않는다.
- `Spec.Protocols`가 버전을 정한다. 비우면 v1뿐이다. v2의 내장 메서드는 지금 `rpc.discover`뿐이다. `eth_getLogs`와 필터 메서드는 주소를 대소문자가 섞인 형식으로 답하므로, v2 로그 형식과 함께 다음 작업에서 v2에 올린다. v1 이름을 v2 `Spec`에 잇는 번역기는 두지 않는다.
- v2는 없는 이름에 `-32601`만 답한다. 요청 객체와 이름 있는 파라미터를 엄격히 읽는다.
- 메트릭은 `api_jsonrpc_calls_total{protocol, method}`다. 거절한 호출도 센다.

- `Deprecated` 메서드의 `Sunset` 날짜는 코드에 하드코딩하지 않고 `Spec`에 둔다. 지금은 날짜를 정하지 않고 헤더도 내지 않는다(D29).
- 표준 `eth_*` 추가(P6-7)는 `eth_chainId`, `eth_blockNumber`, `eth_getBlockByNumber/Hash`, `eth_getTransactionByHash`, `eth_getTransactionReceipt`, `net_version`, `web3_clientVersion`, `rpc_modules`다. `eth_getBalance`는 질문 2와 함께 정한다.
  - 인덱서가 가진 데이터로만 답한다. 블록 태그는 `latest`, `earliest`, 숫자만 받고 `pending`, `safe`, `finalized`는 가능한 범위(`finality` 설정과 일치)에서만 받는다. 못 받는 태그는 `-32602`에 이유를 쓴다.
  - 16진 수량 형식(`0x` 접두, 앞의 0 없음)과 해시 길이를 검사한다.
  - `eth_getBalance`는 `balance.native`가 켜져 있을 때만 가능하고, 과거 블록은 잔액 이력이 있는 범위에서만 답한다. 그 밖은 오류다(0으로 대체하지 않는다).

### 6.4a 알림 페이로드 v2 (P6-23, 결정 D17)

지금 트랜잭션 알림의 `payload.data`는 이벤트 JSON이다. `Tx`, `Receipt`는 go-ethereum 형식 보기이거나(fast path, `outbox: false`) `null`이다(아웃박스 durable 경로). StableNet `0x16`은 `Tx`에서 타입 `0x2`와 다른 hash로 보인다. D17은 v1에서 이 동작을 문서화만 하고, 체인 기준 본문은 여기서 새 버전으로 설계하기로 정했다.

- 새 버전 페이로드는 모델(`pkg/core/model`)의 트랜잭션과 receipt를 체인 기준으로 싣는다. 타입은 체인의 타입(`0x16` 포함)이고, hash는 모델 hash다. 필드 이름과 수량 형식은 v2 JSON-RPC 응답(§6.4)과 같은 규칙을 따른다.
- 경로마다 같은 내용이 나가야 한다. 아웃박스 durable 경로는 지금 본문이 없으므로 둘 중 하나를 고른다. (a) 아웃박스 이벤트에 본문을 더한다. 아웃박스 크기와 인코딩이 바뀐다. (b) 알림을 만들 때 저장소에서 트랜잭션과 receipt를 읽는다. 알림마다 조회가 늘고, API 예약 안에서 읽어야 한다(INV-1). 고르는 것은 질문 12다.
- 버전은 알림 설정이 정한다(예: 설정의 `payloadVersion`, 기본 v1). v1은 지금 바이트를 유지한다. 골든 `TestGoldenEventEncodings`가 v1 바이트를 고정한다.
- 스트림(`/v1/subscriptions/stream`), webhook, Slack, 이메일이 같은 버전 규칙을 쓴다. CEL 변수(`tx.*`)는 바뀌지 않는다.
- 블록 알림 v1 JSON에는 go-ethereum 블록 타입의 공개 필드가 `"Block":{"ReceivedAt":…,"ReceivedFrom":null}`로 나간다. 의미 없는 필드다. v2에서는 내보내지 않는다.
- RED: StableNet `0x16` 트랜잭션의 v2 알림이 fast, durable(아웃박스), `outbox: false` 세 경로에서 같은 바이트다. 타입은 `0x16`, hash는 모델 hash다.
- 구현하며 정한 것([progress-23](progress-23.md)):
  - 설정의 `payloadVersion`은 `""`, `v1`, `v2`만 받는다. 봉투에는 v2일 때만 `payload_version`을 더한다.
  - `data`의 모양은 이벤트의 Go 타입이 정한다. 트랜잭션은 `{transactionHash, transaction, receipt}`, 로그는 로그 객체, 블록은 `{block}`, reorg는 camelCase 객체다.
  - fast path와 아웃박스를 끈 경로는 이벤트가 든 모델 값을 쓴다. 블록 이벤트도 모델 블록을 들고 있게 했다(인코딩하지 않는다).
  - durable 경로는 batch를 알림이 있는 이벤트 64개씩 나눈다. 묶음의 알림을 모두 만든 뒤 본문을 한 번에 읽고 그다음에 보낸다. 읽기가 실패하면 그 묶음부터는 아무것도 보내지 않은 채 batch를 다시 처리한다. 보낸 묶음은 sequence를 기억해 건너뛴다.
  - 저장된 값이 디코드되지 않는 실패(`model.DecodeError`이고 `port.StoreError`가 아님)는 다시 해도 같다. hash와 함께 로그를 남기고 그 본문만 `null`로 보낸다. 그 밖의 실패는 모르는 것까지 모두 오류로 돌려 batch를 다시 처리한다.
  - 디코드 실패 뒤에는 빠진 항목을 하나씩 다시 읽는다. 여기서 일시적 실패가 나오면 그 실패가 우선한다.
  - Pebble의 트랜잭션 위치와 고아 블록 record에도 `model.DecodeError`를 붙였다. 오류 문구는 그대로다.
  - 위치와 receipt의 블록 hash가 이벤트와 다르면 고아 저장소에서 읽는다. 어디에도 없으면 `null`로 보낸다.
  - 값을 JSON으로 쓸 수 없으면 다시 해도 같으므로 로그를 남기고 그 값을 `null`로 보낸다.
  - 스트림 연결의 대기열에 16 MiB 상한을 더했다. 대기열이 비어 있으면 더 큰 메시지 하나는 받는다.

### 6.5 GraphQL 분해와 `TypeRegistry` (P6-8)

- 리팩토링이다. 스냅샷(`graphql-schema.txt`)과 프런트엔드 문서 검증 결과를 바꾸지 않는다.
- `types.go`를 `types_core.go`(블록, 트랜잭션, 영수증, 로그), `types_tx.go`, `types_token.go`, `types_aa.go`, `types_stats.go`, `types_address.go` 등으로 나눈다. 이미 있는 `types_*.go`(`types_notification.go`, `types_reorg.go`, `types_token.go`, `types_dynamic_contract.go`)와 이름이 겹치지 않게 현재 목록을 먼저 본다.
- 전역 `*graphql.Object` 변수를 `TypeRegistry` 인스턴스로 옮긴다. 스키마 빌더마다 레지스트리를 만든다. 멀티체인 핸들러가 한 전역 타입을 공유하는 문제가 없어진다. 확장이 쓰는 `BigIntType`, `HashType`(`extension.go:149-153`)은 레지스트리 접근자로 바꾼다.
- 확장 API에 `AddTypeField(typeName, fieldName, *graphql.Field)`를 더한다. 이름이 겹치면 패닉(현행 `addField`와 같은 규칙). 레지스트리가 인스턴스라서 다른 스키마에 새지 않는다.
- `gqlgen`과 `schema.graphql`은 Phase 1에서 지워졌다(#278). 확장 패키지는 `x/stablenet/*/api`, `internal/features/{agg,dex}/api`, `pkg/features/records/api`다.

### 6.6 입력 검증 (P6-9)

- 현행 스키마의 인자 타입은 `String`으로 둔다(정정 3).
- 해석기 경계에 검증 도우미를 둔다: `argAddress`, `argHash`, `argBigInt`, `argBytes`. 형식이 틀리면 `extensions.code = "INVALID_ARGUMENT"`와 인자 이름이 있는 오류를 낸다. 지금은 해석기마다 제각각이다(`common.IsHexAddress` 등).
- 기존에 관대하게 받던 입력(대소문자 혼합 주소, `0x` 없는 해시)을 어디까지 받을지는 현행 동작을 먼저 모은다. 받던 것을 거부하면 계약 변경이다. 도우미는 현행이 받던 형식을 정규화해 받고, 현행이 거부하던 것만 같은 오류로 거부한다.
- 이름 있는 스칼라(`Address` 등)는 새 스키마 버전에서만 쓴다(질문 5). 이 PR의 범위가 아니다.
- 출력은 이미 문자열이다. 구독 페이로드의 숫자 필드는 P6-13에서 맞춘다.

### 6.7 DataLoader와 `Transaction.receipt` (P6-10)

- 요청 범위 로더를 요청 컨텍스트에 둔다(`context.WithValue`). 로더는 요청이 끝나면 버려진다. 요청 사이에 캐시를 공유하지 않는다. 스냅샷 일관성을 깨지 않기 위해서다.
- 첫 로더: `ReceiptByTxHash`, `ReceiptsByBlock`, `TxByHash`, `TokenMetadataByAddr`. 체인 전용(`FeeDelegationByTx`, `WBFTByBlock`)은 `x/<chain>`이 `AddTypeField`와 로더를 등록한다. 체인 중립 코드가 `x/stablenet`을 import하지 않는다.
- 배치는 기존 포트(`GetReceipts(hashes)`, `GetTransactions(hashes)`)를 쓴다. PostgreSQL에서는 이 두 조회가 이미 한 번의 SQL이다(#284). SQL 수 게이트(블록 20개와 트랜잭션, 영수증 조회가 4회 이하)를 바로 걸 수 있다. 지금 해석기는 트랜잭션마다 `GetReceipt`를 부른다(`resolvers.go:321`).
- **graphql-go v0.8.1은 지연 해석(thunk)을 지원한다.** 해석기가 `func() (interface{}, error)`를 돌려주면 라이브러리가 나중에 호출한다. 쿼리는 너비 우선으로 푼다(`executor.go`의 `dethunkMapWithBreadthFirstTraversal`). 소스로만 확인했다. P6-10의 첫 항목은 배치가 실제로 모이는지 보는 작은 실험이다. 모이지 않으면 부모 해석기가 자식 데이터를 미리 한 번에 읽어 맵에 넣는 방식(선행 로딩)으로 바꾼다. 이 경우 "선택 집합 인지" 효과는 부모 해석기에서 `p.Info.FieldASTs`를 읽어 얻는다.
- `Transaction.receipt`: 필드에 정식 `Resolve`를 단다. 맵에 `receipt`가 있으면 그것을 쓰고, 없으면 로더로 읽는다. 변환 함수의 `"receipt": nil` 기본값(`mappers.go:144`)을 없앤다. 모든 경로(GraphQL, REST `/v1/addresses/{addr}/transactions`)에서 같은 결과여야 한다.
- 없는 영수증은 `null`이다. 오류로 바꾸지 않는다. 일부만 없는 배치에서 항목별 없음을 구분해야 한다. 현행 `GetReceipts`는 읽지 못한 항목만 nil로 두고 첫 오류를 함께 돌려준다(`core.go:53-56`). 없는 항목의 오류는 `port.ErrNotFound`다. Phase 3A 뒤에도 이 계약은 같다. 첫 오류가 `ErrNotFound`여도 뒤 항목의 디코드 실패는 nil로만 보인다.
- `addressOverview` 분해: 필드 해석기마다 요청된 것만 읽게 한다. `balance`, `txCount`, `recentTransactions`, `tokenBalances`, `verification`, `eip7702`. `riskSummary`는 Phase 7 의존이라 뺀다. 현행 필드와 응답은 바꾸지 않는다. 선택 집합에 없는 필드는 I/O를 하지 않는다.

### 6.8 스냅샷과 외부 RPC 분리 (P6-11)

- `executeParsed`가 쿼리 AST를 분류한다. 최상위 필드마다 "순수 DB"와 "외부 RPC 필요"로 나눈다. 분류는 필드 이름이 아니라 해석기에 붙인 표시(`graphql.Field`의 메타 맵 또는 레지스트리 내부 집합)로 한다. 표시가 없는 필드는 순수 DB로 본다.
- 순수 DB 필드는 짧은 `WithQuerySnapshot` 안에서 실행하고 끝나면 연결을 놓는다. RPC 필드는 스냅샷 밖에서 실행한다. 두 결과를 한 응답으로 합친다.
- **일관성 비용.** 두 부분이 다른 높이를 볼 수 있다. 응답의 `extensions.snapshot.height`에 DB 부분의 높이를 쓰고, RPC 필드는 "최신" 값임을 문서에 쓴다. RPC 필드가 이미 노드의 최신 상태를 읽으므로(`rpcProxy`) 지금도 DB 높이와 같지 않다. 이를 숨기지 않는다.
- 혼합 필드(`addressOverview`는 DB와 RPC가 한 객체에 섞여 있다)는 필드 단위로 분리해야 한다. `addressOverview`가 분해되기(P6-10) 전에는 분류가 거칠다. P6-10 뒤에 한다.
- RPC 호출은 `rpcproxy`의 기존 캐시, 서킷브레이커, RPC5 예산을 그대로 쓴다. 스냅샷 밖으로 나가도 물리 요청 상한이 달라지지 않는다(INV-2).
- 게이트: `rpcProxy`를 500ms 지연시키는 가짜를 두고, 그동안 활성 `WithQuerySnapshot` 수가 0이다(실행 모드 PostgreSQL 테스트).

### 6.9 `ContractVerifier` 연결 (P6-12)

- `HandlerOptions`에 검증기 필드를 더하고 `NewHandlerWithOptions`가 `SetVerifier`를 부른다. 서버 조립이 `s.verifier`(`server.go:122`)를 넘긴다. App은 `ingest`와 `api` 역할에서 검증기를 만들지 않는다(`app_api.go`).
- **보안 선행.** `verifyContract`는 쓰기다. 지금은 항상 실패해서 노출이 없다. 연결하면 활성이 된다. Phase 0 `v2-p0-2`(검증기 보안)와 `v2-p0-3`(인증)이 먼저 머지되어야 한다. 둘 다 머지됐다(#272, #289).
- **인증.** 소스 검증(`verifyContract`, etherscan `verifysourcecode`)은 키 없이 공개로 둔다(작업 보드, 2026-12-18 V2-P0-3). 이 문서는 처음에 인증을 요구했으나 그 결정에 맞춰 고쳤다. 두 경로는 같은 상한과 덮어쓰기 규칙을 쓴다.
- 작업 보드 후속 목록의 "V2-P6 연결 조건"을 같이 지킨다.
- RED: 검증기가 연결된 핸들러에서 `verifyContract`가 "not configured"를 내지 않는다. 키 없는 호출도 etherscan 경로와 같은 결과를 낸다.

### 6.10 서버 라우트 조립 (P6-13)

- `ChainRouterBuilder`는 체인 하나의 핸들러 묶음(GraphQL, 구독, RPC, REST, 스트림, 플레이그라운드, 확장 라우트)을 만든다. 단일 체인은 체인 하나를 루트에 붙이고 멀티체인은 `/chains/{id}`에 붙인다. 코드는 한 곳이다.
- 단일 체인의 REST가 따로 만드는 핸들러(`server.go:356`)를 없앤다. REST는 같은 GraphQL 핸들러를 쓴다. REST는 `Handler.Execute`를 쓰므로 핸들러를 합쳐도 요청 제한(깊이, 복잡도)은 적용되지 않는다. 그대로 합치면 REST에 RPC 프록시가 붙어 `/v1/addresses/{addr}/overview`가 노드를 호출하고 `isContract`가 달라질 수 있다. 이 PR은 리팩토링이므로 REST는 지금처럼 프록시 없이 답하게 둔다. REST 테스트로 응답이 같은지 확인한다.
- 멀티체인에 RPC 프록시를 연결할지는 별도 판단이다. 지금 체인별 핸들러는 RPC 프록시가 없다(`chains.go:214-240`). 멀티체인 노드 클라이언트는 체인마다 따로 있어야 한다. 이번에는 연결하지 않고 "멀티체인에서 RPC 프록시 필드는 비활성"을 스키마와 문서에 분명히 한다(질문 9).
- 플레이그라운드 HTML의 `endpoint`를 요청 경로에서 계산한다. 단일은 `/graphql`, 멀티체인은 `/chains/{id}/graphql`.
- 이 PR은 리팩토링이다. 라우트 구성과 스키마 스냅샷을 바꾸지 않는다. 플레이그라운드 수정은 별도 커밋이다.
- Phase 1의 App 분해는 머지됐다. App이 API 서버를 만드는 곳은 `pkg/app/app_api.go`다. 라우트 조립은 `pkg/api/server.go`와 `chains.go`에 있다. `routes_test.go`는 확장이 등록한 라우트만 본다. 전체 라우트 표를 고정하는 테스트는 없다.

### 6.11 `pkg/stream` v2 (P6-14 ~ P6-20)

**기반 수정.**
- `Take`에서 `clear(c.queue)` 뒤에 `[:0]`(큐에 큰 프레임 참조가 남지 않게).
- 전역 연결 수와 연결당 구독 수 상한(설정, 초과 시 거절과 `1008`). 기본값은 설정으로 받는다.
- `Stop` 정상 종료는 끝났다(#273). direct 모드 연결만 남는다(§3.1).

**역색인(P6-15).** 지금은 종류별 목록 안에서 구독마다 `match`를 부른다(`engine.go:200-203`).
- 구독을 종류별로 `주소 → topic0 → 시장` 색인에 넣는다. 필터가 없는 항목은 와일드카드 목록에 둔다. 이벤트마다 색인에서 일치 후보만 모은다.
- 색인은 `atomic.Pointer`로 교체한다(copy-on-write). `Publish`는 락 없이 읽는다. 구독과 해제가 색인을 새로 만든다. 구독이 자주 바뀌면 복사 비용이 든다. 변경을 모아 한 번에 교체하는 방식은 구현 때 측정 없이 정하지 않고 가장 단순한 복사로 시작한다.
- 같은 이벤트가 색인의 여러 경로로 후보가 되면 중복 전달이 없게 구독 ID로 합친다. 결정성: 후보 순서는 구독 등록 순서다.
- 동치 테스트: 색인 경로의 결과가 선형 `match` 경로와 모든 구독에서 같다(퍼즈로 구독과 이벤트를 만들어 두 구현을 비교).

**마이크로 배칭(P6-16).**
- 연결이 협상하는 옵션: `batchIntervalMs`(0~250), `maxBatchSize`(1~200). 범위 밖 값은 거부한다.
- 이벤트를 생략하는 합치기(`coalesce: latest`)는 넣지 않는다(질문 6, D27). 시퀀스마다 한 번 전달한다는 `fromSequence` 계약을 그대로 둔다.
- 옵션 기본값은 0(현행과 같은 즉시 전달)이다. 옵트인이다.

**따라잡기 제한(P6-17).**
- 동시 `catchUp` 수를 세마포어로 제한한다(상한은 설정). 상한을 넘은 구독은 대기열에서 기다린다. 대기 시간 상한을 넘으면 `RETRY_LATER`와 재시도 힌트로 거절한다.
- 같은 구간을 읽는 동시 요청은 하나로 합친다(singleflight). 읽은 구간을 짧게 보관하는 링 캐시를 둘 수 있다. 캐시 수명과 크기는 상한을 둔다.
- 이 읽기는 모두 읽기 전용 풀이나 API 예약 안에서 실행된다. 새 연결을 만들지 않는다(INV-1).
- 게이트: 500명 동시 재연결에서 각 클라이언트가 중복과 누락 없이 모든 시퀀스를 한 번씩 받는다. `ReadOutbox` 동시 실행 수가 상한 이하다.

**AST 구독(P6-18).**
- `contains`/`containsHelper`와 `registeredSubscriptionIn`의 문자열 검색을 파서 호출로 바꾼다. 이미 쓰는 `graphql-go/graphql/language/parser`다.
- 문서를 한 번 파싱하고, 연산이 `subscription`인지, 최상위 선택 필드가 무엇인지 AST에서 읽는다. 필드가 둘 이상이면 오류다(GraphQL 명세는 구독 루트 필드 하나를 요구한다).
- 별칭, 프래그먼트, 변수 인자를 처리한다. 주석 안의 문자열은 영향이 없다.
- 선택 집합을 읽어 페이로드를 그 필드로만 투영한다. 쿼리와 같은 스칼라 규칙(큰 정수, 숫자 필드는 문자열)을 구독 페이로드에도 적용한다(`subscription.go:838-843`의 `number`, `timestamp`).
- 스키마에 `chainConfig`, `validatorSet`을 선언하고, `fromSequence`와 `filter`를 인자로 올린다. 새 스키마 필드이므로 스냅샷이 바뀐다(허용되는 추가 변경).
- 서브프로토콜은 `graphql-ws`(구 프로토콜) 광고를 뺀다. 구 프로토콜 어댑터를 새로 만들지 않는다. 광고를 빼면 구 프로토콜 클라이언트는 연결이 실패한다. 영향이 있는 클라이언트가 있는지 모른다(확인 못 했다). 질문 7이다.
- 숫자 필드를 문자열로 바꾸는 것은 구독 클라이언트에게 호환을 깬다. 쿼리와 일치시키는 것이 목적이다. 클라이언트에 미치는 영향은 `docs/frontend`(Phase 8)에 쓴다. 질문 7이다.

**브라우저 WS 티켓 인증(P6-19).**
- `POST /v1/auth/ws-ticket`: `X-API-Key` 헤더로 인증하고 30초 유효, 1회용, 불투명 티켓을 낸다. 티켓은 서버 메모리의 맵에 있다(키 라벨, 만료, 사용 여부).
- `GET /v1/subscriptions/stream?ticket=...` 또는 `connection_init.payload`로 쓴다. 한 번 쓰면 폐기한다. 만료, 재사용은 401이다.
- 티켓은 프로세스 로컬이다. 멀티 프로세스 배포에서는 발급한 프로세스에서만 쓸 수 있다. 이를 문서에 쓴다. 공유 저장소가 필요하면 별도 설계다.
- 맵은 크기와 수명으로 상한을 둔다(만료 청소, 키당 발급 상한).
- `?api_key=`는 `/v1/subscriptions/stream`에서 거부한다. 지금 `APIKeyAuth`와 `APIKeyIdentify`가 쿼리 키를 모든 경로에서 받는다(`auth.go:102`). 경로별 거부는 스코프 모델(`v2-p0-3`)과 같은 곳에서 정한다. 이 문서는 "WebSocket 경로에서 쿼리 키 거부"까지만 한다. `v2-p0-3`은 다른 경로의 쿼리 키를 없애지 않았다.
- 이 스트림은 `notify_write` 스코프를 요구한다(#289). 티켓으로 연 연결도 같은 검사를 통과해야 한다.
- 티켓은 로그에 쓰지 않는다(마스킹).

**좀비 `/ws` 허브 제거(P6-20).**
- `internal/api/websocket/`를 지우고 `EnableWebSocket`, `WebSocketPath` 설정과 `/ws` 등록을 없앤다. 설정 파일의 키는 `api.enable_websocket` 하나다(`internal/config/api.go:18`). `--websocket` 플래그와 `INDEXER_API_WEBSOCKET`도 있다(`cmd/flags/config.go`). `WebSocketPath`는 `pkg/api.Config` 필드일 뿐 설정 키가 없다. `enable_websocket_keepalive`는 GraphQL 구독용이라 남긴다. 설정 키를 지우면 strict YAML이 기존 설정을 거부한다. `Config.Validate`도 `EnableWebSocket`을 "하나는 켜져 있어야 한다" 검사에 쓴다(`pkg/api/config.go:200`). 지원 중단(경고 후 무시)을 한 릴리스 두고 지울지 질문 8이다.
- 생산자가 없으므로 기능 손실은 없다(`CLAUDE.md`: "currently receives no events").

**아웃박스 블록 헤더(결정 D18).** 아웃박스 블록 이벤트의 안쪽 `header`는 go-ethereum 헤더 JSON이라 `hash`가 go-ethereum 규칙 hash다(StableNet에서 바깥 `hash`와 다르다). 지금은 주석으로만 밝혔다. 이 Phase에서 아웃박스 인코딩을 바꾸는 작업이 생기면, 안쪽 헤더를 모델 헤더로 바꾸는 것을 함께 검토한다. 옛 행의 디코드를 지원해야 한다.

**보류.**
- CBOR 프레이밍과 `/v2/ws/stream` JSON 배열 엔벨로프. 새 의존성(CBOR 인코더)이 필요하다. 마이크로 배칭이 JSON 배열 프레임을 이미 낸다. CBOR는 질문 7.
- `permessage-deflate`: `gorilla/websocket v1.5.0`은 실험 수준으로 지원한다(godoc). `SetReadLimit`은 받은 프레임의 크기를 세므로(`conn.go`) 압축을 풀기 전 크기다. 풀린 크기 상한은 따로 두어야 한다. 서버가 보내는 쪽만 압축해도 이득이 있다.
- `LISTEN/NOTIFY`: P5 plan §5.8.3과 같은 제약. 받는 쪽은 `api` 역할의 outbox 릴레이에만 해당한다. 보내는 쪽 변경은 사용자 결정이 필요하다.

### 6.12 프런트엔드 문서 26건 (P6-21)

- 현재 26건은 `known-invalid.txt`의 근거 주석대로 두 종류다. 필드 이름이 달라진 것(AA, 모듈 일부)과 서버가 제공한 적 없는 것(동적 컨트랙트, RPC 프록시 일부)이다.
- 호환 별칭(`@deprecated` 필드)은 API 표면을 영구히 늘린다. 이름이 바뀐 것은 새 이름이 있어 문서만으로 해결된다(`FRONTEND_MIGRATION.md`의 표). 모양이 다른 것(`bundlerStats`)은 별칭으로 못 맞춘다.
- 추천은 별칭을 더하지 않고 문서와 마이그레이션 표(Phase 8)로 해결하는 것이다(질문 11). 이 문서는 어떤 것을 별칭으로 해결할 수 있는지 분류하는 작업(P6-21)만 둔다. 분류 결과는 `progress.md`에 쓰고 사용자가 결정한다.
- `TestFrontendDocuments`는 `known-invalid.txt`의 항목이 동작하기 시작하면 실패한다(항목을 지우라는 신호). 별칭을 더하는 PR은 해당 줄을 같이 지운다.
- 이 하위 작업은 코드를 바꾸지 않을 수 있다. 사용자가 "별칭 없음"으로 정하면 분류 문서만 남는다.

## 7. 의존성과 선행 조건

### 7.1 Phase 의존

| 의존 | 이유 | 영향받는 하위 작업 |
| --- | --- | --- |
| Phase 0 `v2-p0-3` (머지, #289) | 스코프 모델, 인증 연결 | P6-2(`RequiredScope`), P6-12, P6-19 |
| Phase 0 `v2-p0-2` (머지, #272) | 검증기 보안 | P6-12 |
| Phase 0 `v2-p0-4`, `v2-p0-6` (머지, #293, #273) | §3의 겹침 | P6-9~P6-11, P6-14, P6-20 |
| Phase 0 `v2-p0-1` (머지, #303) | `TestSchemaSnapshotFullOptions` | P6-8 이후 모든 스키마 변경 |
| Phase 1 (머지) | `gqlgen`과 `schema.graphql` 제거(#278), App 분해 | P6-8, P6-13 |
| Phase 2 (머지) | 체인 capability(`pkg/chains/capabilities/{wbft,feedelegation}`) 경계 | P6-10의 체인 전용 로더 |
| Phase 3A (머지) | `GetReceipts`/`GetTransactions` 한 번의 SQL(#284) | P6-10의 SQL 수 게이트 |
| Phase 3B (뒤 차수) | `pkg/query`. 이 Phase는 직접 쓰지 않는다. 3B가 필요한 다중 조건 조회 메서드는 3B 뒤로 둔다(D26). | 그런 메서드가 있으면 P6-7 |
| Phase 4 | `beaconSlot`. 이번 범위 밖. | 없음 |
| Phase 5 | 이 Phase의 어떤 작업도 필요하지 않다. 설계서 흐름도는 P5를 P7의 선행으로 둔다. | 없음 |

### 7.2 새 외부 의존성 (공급망 검토 대상, 설치하지 않음)

| 후보 | 용도 | 비고 |
| --- | --- | --- |
| JSON Schema 검증기(예: `santhosh-tekuri/jsonschema`) | OpenRPC 메타 스키마 검증 테스트 | 테스트에서만 쓴다(`_test.go` 의존). 모듈 경로, 최신 릴리스, 라이선스, 전이 의존성, 유지 상태를 검토해야 한다. 유사 이름 패키지(typosquatting)에 주의한다. 이 검토 환경의 모듈 캐시에 해당 모듈이 있었지만 이 저장소의 `go.mod`에는 없다. 캐시에 있다는 사실은 신뢰의 근거가 아니다. |
| OpenRPC 1.3.2 메타 스키마 JSON | 같은 테스트 | 공식 저장소에서 가져와 파일로 저장소에 넣는다. 출처 URL, 가져온 날짜, 해시를 기록한다. 이 문서 작성 중에는 가져오지 않았다. |
| CBOR 인코더 | 보류된 CBOR 프레이밍 | 질문 7 결정 전에는 검토하지 않는다. |
| `gqlparser` | 설계서가 든 AST 파서 | 쓰지 않는다. `graphql-go`의 파서로 충분하다(정정 4). |

JSON Schema 생성기(`invopop/jsonschema` 등)는 쓰지 않는다. 직접 쓴 작은 반사 코드로 한다(§6.3). 이유는 지원 타입이 좁고 결정성과 감사 범위를 우리가 통제하기 위해서다. 단점은 유지 비용이다.

### 7.3 먼저 할 수 있는 일

선행 Phase가 모두 머지됐다. 아래는 Phase 6 안의 선행도 없거나 짧다.

- P6-1(JSON-RPC 적합성), P6-2(레지스트리 어댑터), P6-3(OpenRPC 생성기), P6-6(`/version`).
- P6-14(스트림 기반 수정), P6-15(색인), P6-18(AST 구독).

## 8. 하위 작업 (PR 단위)

PR 하나는 한 묶음만 다룬다. 리팩토링과 기능을 섞지 않는다.

| ID | 내용 | 종류 | 선행 | 규모 |
| --- | --- | --- | --- | --- |
| P6-1 | JSON-RPC 2.0 적합성(알림, `null` 결과, `id`) | 결함 수정 | 없음 | 소 |
| P6-2 | `Spec`/`Registry` 어댑터, 디스패치를 레지스트리로, 메서드 목록 생성 | 리팩토링 | P6-1, `v2-p0-3`(머지) | 중 |
| P6-3 | OpenRPC 생성기, `rpc.discover`, `/openrpc.json`, `rpc_modules`, 전수 일치 테스트 | 기능 | P6-2, 질문 1 | 대 |
| P6-4 | 프로토콜 버전 경로와 협상, 오류 코드 표 | 기능 | P6-2 | 중 |
| P6-5 | v1 번역기, `Deprecation`/`Sunset`, 메트릭 | 미룸(D29) | P6-4 | 중 |
| P6-6 | `GET /version` 실제 메타데이터 | 기능 | P6-3(`openrpcVersion`) | 소 |
| P6-7 | v2 핵심 메서드와 표준 `eth_*`, 공통 v2 인코딩. 나머지 이름은 미룸(D29) | 기능 | P6-4 | 중 |
| P6-8 | `types.go` 분해, `TypeRegistry`, `AddTypeField` | 리팩토링 | Phase 1(머지) | 대 |
| P6-9 | 인자 검증 도우미 | 기능 | P6-8 | 중 |
| P6-10 | DataLoader, `Transaction.receipt`, `addressOverview` 분해 | 기능 | P6-8, Phase 3A(머지) | 대 |
| P6-11 | 스냅샷과 외부 RPC 분리 | 기능 | P6-10 | 중 |
| P6-12 | `ContractVerifier` 연결 | 결함 수정 | `v2-p0-2`, `v2-p0-3`(머지) | 소 |
| P6-13 | `ChainRouterBuilder`, REST 핸들러 통합, 플레이그라운드 경로 | 리팩토링 | Phase 1(머지) | 중 |
| P6-14 | 스트림 기반 수정(`Take`, 연결 수 상한, direct 모드 연결 종료) | 결함 수정 | 없음 | 소 |
| P6-15 | 역색인 | 기능 | P6-14 | 중 |
| P6-16 | 마이크로 배칭 | 기능 | P6-15 | 중 |
| P6-17 | 따라잡기 제한과 singleflight | 기능 | P6-14 | 중 |
| P6-18 | AST 구독, 스칼라 일관화, 스키마 선언 | 기능 | P6-8 | 대 |
| P6-19 | WS 티켓 인증 | 기능 | `v2-p0-3`(머지) | 중 |
| P6-20 | `/ws` 허브 제거 | 리팩토링 | 없음 | 소 |
| P6-21 | 프런트엔드 문서 26건 분류 | 문서 | P6-8 | 소 |
| P6-22 | 압축, CBOR, `LISTEN` | 보류 | 질문 7 | - |
| P6-23 | 알림 페이로드 v2(체인 기준 본문, D17) | 기능 | P6-7의 v2 인코딩 | 중 |
| P6-24 | 불변 변수 값의 기록과 표시(D24) | 기능 | P6-8 | 중 |

### 8.1 남은 작업과 순서 (2026-12-23, D29)

2026-12-24에 아래 표를 모두 마쳤다. 결과는 [마감 검증](closing-validation.md)에 있고, 미룬 항목은 [checklist.md](checklist.md)에 `(미룸)`으로 적었다. 아래는 정할 때의 기록이다.

끝난 하위 작업은 P6-1~P6-3, P6-8~P6-10, P6-12~P6-17, P6-19, P6-21, P6-24다. 남은 것은 아래 순서로 한다. 같은 단계의 작업은 파일이 겹치지 않아 함께 진행할 수 있다.

| 단계 | 작업 | 내용 |
| --- | --- | --- |
| 1 | P6-11 | 스냅샷과 노드 호출 분리 |
| 1 | P6-18 | 구독 문서를 파서로 읽기, `payloadFormat`, `graphql-ws` 광고 제거 |
| 1 | P6-20 | `/ws` 허브 제거, 설정 키 경고 |
| 2 | P6-6 | `GET /version` |
| 3 | P6-4 | `/rpc/v1`, `/rpc/v2`, 오류 코드 표, v1 호출 메트릭 |
| 4 | P6-7(핵심) | 공통 v2 JSON 인코딩, 표준 `eth_*`, `idx_*` 5개, `rpc_modules` |
| 5 | P6-23 | 알림 본문 v2. P6-7의 인코딩을 쓴다 |
| 6 | 마감 | 작은 후속 항목, Phase 6 마감 검증 |

이번 Phase에서 하지 않는 것: P6-5(v1 번역기), 이름표의 나머지 메서드, P6-22, 검증 기록의 교체. 앞의 둘은 3B가 목록 조회를 바꾼 뒤에 한다. 지금 만들면 메서드 표면이 두 배가 되고 목록 파라미터를 3B보다 먼저 굳히게 된다.

각 하위 작업은 [checklist.md](checklist.md)의 같은 번호 절을 따른다.

## 9. RED와 GREEN

### 9.1 게이트 (머지를 막는 것)

검증서 §3 Phase 6, §4.5에 맞췄다.

1. **JSON-RPC 적합성.** 알림 무응답, 없는 엔티티 `null`, 잘못된 파라미터 `-32602`, 모르는 메서드 `-32601`, 배치 순서와 항목별 오류 격리.
2. **전수 일치.** 레지스트리와 `rpc.discover`가 어긋나지 않는다. 메서드 목록 파일이 레지스트리에서 생성된다.
3. **OpenRPC 적합성.** 출력이 OpenRPC 1.3.2 메타 스키마(또는 질문 1에서 정한 대체 검사)를 통과한다. 같은 입력은 같은 바이트다.
4. **v1/v2 호환 매트릭스.** 같은 데이터에 v1 별칭과 v2 표준이 의미상 같다. v1 응답에 `Deprecation`/`Sunset`과 메트릭 증가. v1 응답 바이트가 번역기 도입 전과 같다(Phase 0 이후 기준 스냅샷).
5. **GraphQL.** 블록 20개와 트랜잭션, 영수증 조회의 SQL 호출이 4회 이하(Phase 3A 뒤). `address { balance }`만 요청하면 `transactions`, `tokenBalances`, `rpcProxy` I/O가 0회. `rpcProxy` 지연 중 활성 스냅샷 수 0(실행 모드). `Transaction.receipt`가 모든 경로에서 채워진다.
6. **스키마 불변.** 리팩토링 PR(P6-8, P6-13)은 `TestSchemaSnapshot`, `TestSchemaSnapshotFullOptions`, `TestFrontendDocuments`를 바꾸지 않는다. 기능 PR의 스키마 변경은 `-update`와 사유를 `progress.md`에 쓴다.
7. **스트림.** 구독 정합성(주석 속 `"reorg"`가 있는 `newBlock` 구독이 정상, 필드와 스칼라가 선택 집합과 일치). 역색인과 선형 경로 동치. 500명 재연결에서 중복 누락 0, `ReadOutbox` 동시 수 상한 이하. 1,000명 구독 SLO 유지(end-to-end p99 250ms 이하, 1% 느린 구독자 격리 시 악화 20% 이하). `1008 SLOW_SUBSCRIBER`와 `resumeFrom`.
8. **티켓 인증.** 발급, 한 번 사용 성공, 재사용 401, 30초 뒤 401, `?api_key=` 거부.
9. **연결 예산.** 새 풀이나 연결이 없다. 따라잡기 읽기와 스냅샷은 기존 API 예약과 풀 안이다.
10. **고루틴 누수.** `goleak`(`pkg/stream`, `pkg/api/graphql`, `pkg/api`).

5,000명 구독자와 필터 10,000개 측정은 PERF-01 해제 전까지 목표치(비게이트)다.

### 9.2 RED 우선 목록

| RED 테스트 | 실패해야 하는 현행 동작 |
| --- | --- |
| `id` 없는 요청이 응답을 받지 않는다 | 알림에도 응답한다 |
| 성공 `null` 결과 응답에 `result` 키가 있다 | `omitempty`로 빠질 수 있다(확인 필요) |
| `rpc.discover` 호출 | `-32601` |
| 메서드 목록과 레지스트리 일치 | `notification_checkExpressions`가 목록에 없다 |
| `/openrpc.json` | 404 |
| `/v2/rpc` | 404 |
| `GET /version`의 `protocolVersions` | 키가 없다 |
| 블록 20개 조회의 영수증 SQL 수 | 트랜잭션마다 1회 |
| `Transaction.receipt` (REST 주소 트랜잭션 경로 포함) | `null` |
| 스냅샷 점유 중 `rpcProxy` 호출 | 활성 스냅샷 수 > 0 |
| `verifyContract` | "contract verifier is not configured" |
| 멀티체인 플레이그라운드 엔드포인트 | `'/graphql'` |
| 주석에 `"reorg"`가 있는 `newBlock` 구독 | `reorg`로 오판 |
| `newBlock` 페이로드의 `number` | JSON 숫자 |
| 역색인 vs 선형 | 색인이 없다 |
| 500명 동시 재연결 | 구독마다 `catchUp` 고루틴, `ReadOutbox` 동시 수 상한 없음 |
| `ticket` 재사용 | 티켓 엔드포인트가 없다 |
| `Take` 후 큐 원소 | 참조가 남는다 |
| `HealthOnly`이고 `EnableWebSocket`인 `pkg/api` 서버에 `/ws`가 없다 | 등록된다(App의 `ingest`는 `EnableWebSocket`을 끄므로 해당 없다) |

### 9.3 명령

```
go test -race ./pkg/api/... ./pkg/stream/... ./internal/api/...
go test ./pkg/app -run 'TestSchemaSnapshot|TestMethodsStayServed|TestFrontendDocuments'
make test-postgres
INDEXER_LOAD_SLO=1 make test-slo
GOMAXPROCS=1 go test -race -count=200 -run '^(Test<신규 케이스>)$' ./pkg/stream/...
```

신규 동시성 코드는 색인 교체, 따라잡기 제한, 티켓 맵, 배칭 타이머다. 이 케이스들만 `-run`으로 지정한다. 패키지 전체 200회는 돌리지 않는다. SLO 하니스는 기존 것이고 새 성능 측정이 아니다.

## 10. 불변 계약 확인

| 계약 | 이 Phase에서 지키는 방법 |
| --- | --- |
| INV-1 풀 | 새 풀과 새 연결이 없다. `LISTEN`은 보류. 따라잡기 읽기는 기존 읽기 경로 안이고 동시 수에 상한이 있다. |
| INV-2 RPC5 | 스냅샷 밖으로 나온 RPC 필드도 `rpcproxy`와 `rpcpool`을 거친다. 새 노드 호출 경로가 없다. 표준 `eth_*`는 저장된 데이터만 답한다. |
| INV-3 | 이 Phase는 EVM 실행과 무관하다. |
| INV-4 | API는 공개된(visible) 데이터만 읽는다. ACK, 완료, GC 권한이 없다. |
| INV-5 | 새 `BeginBlock` 호출이 없다. |
| INV-6 | 모든 SQL은 바인딩이다. 이 Phase는 새 SQL을 거의 만들지 않는다. |
| INV-7 | `pkg/api`와 `pkg/stream`은 `x/<chain>`을 import하지 않는다. 체인 전용 로더와 필드는 `x/<chain>`이 `AddTypeField`로 등록한다. |
| INV-8 | 실제 노드, 피어, 운영 DB 접속이 없다. |

## 11. 열린 질문 (판단이 필요한 것)

1. **OpenRPC 메타 스키마 검증 방식.** 공식 메타 스키마 검증은 새 테스트 의존성(JSON Schema 검증기)과 가져온 스키마 파일이 필요하다. 쓸까, 직접 쓴 구조 검사기로 대신할까?
   추천: 검증기를 테스트 전용 의존성으로 쓰되 공급망 검토를 먼저 한다. 직접 쓴 검사기는 "공식 스키마 통과"를 말할 수 없고, 검증서 4.5가 이를 요구한다. 검토가 안 끝나면 구조 검사기로 시작하고 검증서의 해당 항목을 "대체 검사"로 표시한다.
   결정(D27): 직접 쓴 구조 검사기로 시작한다. 새 의존성과 공식 스키마 파일은 공급망 검토 뒤에 정한다. 검증서의 해당 항목은 "대체 검사"로 표시한다.
2. **표준 `eth_*` 범위와 `eth_subscribe`.** 설계서는 표준 완비와 WS `eth_subscribe`를 말한다. 인덱서가 답할 수 없는 메서드(`eth_call`, 과거 상태 `eth_getBalance`)가 있다. 어디까지 할까?
   추천: 인덱싱한 데이터로 답할 수 있는 것(§6.4의 목록)만 하고 나머지는 `-32601`로 두며 OpenRPC에 지원 범위를 쓴다. `eth_subscribe`는 이번에 빼고 `/graphql/ws`와 알림 스트림을 쓰게 한다. `eth_subscribe`는 별도 프로토콜 계층이라 규모가 크다.
   결정(D27): 추천대로 한다.
3. **`/v1/rpc`와 REST `/v1` 이름 충돌.** JSON-RPC 프로토콜 버전 경로를 REST 접두사 `/v1`과 같은 이름으로 둘까?
   추천: `/rpc/v1`, `/rpc/v2`로 둔다. 접두사가 REST와 겹치지 않고 `RESTPath` 설정과 독립이다. 설계서의 `/v2/rpc`와 다르다는 단점이 있다. 설계서 경로를 유지하려면 `RESTPath`를 `/v1`로 고정하고 충돌 테스트를 추가해야 한다.
   결정(D29): `/rpc/v2`로 한다. `/rpc`와 `/rpc/v1`은 지금 동작이다. 버전 헤더와 `/rpc`를 v2로 바꾸는 설정은 만들지 않는다. 같은 것을 정하는 방법이 둘이면 어긋날 때의 규칙이 더 필요하다.
4. **v2 메서드 이름 표와 `Sunset` 날짜.** 현행 60개 메서드 전부의 v2 이름과 지원 중단 날짜가 필요하다. 이 문서는 규칙만 정했다. 표를 누가 정할까?
   추천: 구현 서브에이전트가 규칙대로 초안을 쓰고 사용자가 검토한다. 날짜는 사용자가 정한다. 구현이 제안하지 않는다.
   결정(D29): 이름표는 [method-names-v2.md](method-names-v2.md)다. 날짜는 정하지 않고 `Deprecation`과 `Sunset` 헤더도 내지 않는다. v1은 릴리스 노트에서 deprecated로 알린 뒤 최소 마이너 릴리스 두 번 동안 유지한다. 지금은 메서드별 v1 호출 메트릭만 둔다.
5. **사용자 정의 스칼라.** `Address`, `Hash`, `BigInt`, `Bytes` 스칼라는 현행 스키마에서 `String`이던 입력 타입을 바꾼다. 프런트엔드 문서의 변수 선언이 깨질 수 있다(`$address: String!`을 선언한 문서만 137개 중 33개다). 어떻게 할까?
   추천: 현행 스키마는 `String`을 유지하고 해석기에서 검증한다(P6-9). 이름 있는 스칼라는 새 스키마 버전(예: `/v2/graphql`)에서만 도입한다. 스키마 버전 분리는 이번 범위가 아니므로 도입 시점은 따로 정한다.
   결정(D27): 추천대로 `String`을 유지한다.
6. **`coalesce: latest`와 `fromSequence`.** 합친 프레임은 시퀀스 구멍을 만든다. 재개 계약(시퀀스마다 정확히 한 번)과 충돌한다. 어떻게 할까?
   추천: 합친 프레임에 `seq` 범위(`from`, `to`)를 싣고, 재개는 마지막 `to + 1`부터 한다. 합치기는 클라이언트가 협상한 구독에만 적용한다. 대안은 합치기를 빼고 배칭(프레임 묶음)만 하는 것이다. 이 쪽이 계약이 단순하다. 단점은 고빈도 같은 키의 낡은 프레임이 모두 전달된다는 것이다.
   결정(D27): 합치기를 빼고 배칭만 한다.
7. **WS 호환 변경과 보류 항목.** (a) `graphql-ws` 서브프로토콜 광고를 빼면 구 프로토콜 클라이언트가 끊어진다. (b) 구독 페이로드의 숫자를 문자열로 바꾸면 현재 클라이언트가 깨진다. (c) CBOR와 압축은 새 의존성 또는 한계 확인이 필요하다. 어떻게 할까?
   추천: (a)와 (b)는 한다. 쿼리와 구독이 다른 타입을 내는 현재가 더 큰 함정이고 설계서가 요구한다. 단 변경을 `docs`에 분명히 쓴다. 영향 클라이언트 여부는 확인하지 못했으니 사용자가 판단해야 한다. (c)는 이번에 하지 않는다.
   (c)는 이번에 하지 않는다(D27).
   결정(D29): (a) 광고를 뺀다. 서버는 구 프로토콜의 `start`와 `stop`을 처리한 적이 없어 구 클라이언트는 지금도 구독하지 못한다. `graphql-ws`만 요청하면서 새 프로토콜 메시지를 보내는 브라우저 클라이언트는 연결이 닫힌다. 문서에 쓴다. (b) `connection_init`의 `payloadFormat: "graphql"`을 보낸 연결에만 적용한다. 그 연결은 문서를 스키마로 검증하고, 루트 필드 하나를 요구하고, 별칭과 선택 필드와 문자열 숫자를 쿼리와 같게 낸다. 보내지 않은 연결의 메시지는 바뀌지 않는다.
   보내지 않은 연결도 문서는 파서로 읽는다. 지금 동작하는 문서는 계속 받는다. `{ newBlock }`처럼 `subscription`이 없는 문서와 루트 필드가 여럿인 문서는 연결마다 한 번 경고를 남기고 지금과 같은 구독을 만든다. 파서가 읽지 못하는 문서만 그 id에 오류로 답한다. `operationName`이 있으면 그 연산을 쓰고, 루트의 프래그먼트는 펼친다.
8. **`/ws` 허브와 설정 키 제거.** 허브를 지우면 `api.enable_websocket` 설정 키가 없어진다(`--websocket` 플래그와 `INDEXER_API_WEBSOCKET`도 같다). strict YAML이 기존 설정을 거부한다. 한 릴리스 경고 후 제거할까, 바로 제거할까?
   추천: 한 릴리스는 키를 받되 경고하고 무시한다. 다음 릴리스에 제거한다. 운영 설정을 깨뜨리지 않는다. 단점은 죽은 키가 한 릴리스 남는다는 것이다.
   결정(D29): 허브와 주소는 지금 지운다(`/ws`는 404). `api.enable_websocket`, `--websocket`, `INDEXER_API_WEBSOCKET`은 한 릴리스 동안 받고 시작할 때 경고한다. 기본값은 `false`로 바꿔 기본 설정에서는 경고가 없다. 이 키만 켠 설정은 켜진 API가 없으므로 시작을 거절하고 `/graphql/ws`를 안내한다.
9. **멀티체인 RPC 프록시.** 멀티체인 핸들러에는 RPC 프록시가 없다. 이번에 체인별 프록시를 붙일까?
   추천: 붙이지 않는다. 체인별 노드 클라이언트와 RPC5 예산이 얽혀서 범위가 크다. 멀티체인에서 RPC 프록시 필드를 비활성임을 문서와 스키마 설명에 쓴다.
   결정(D27): 추천대로 한다.
10. **플레이그라운드의 외부 스크립트.** 플레이그라운드 HTML이 CDN에서 무결성 검사 없이 스크립트를 불러온다. 이 문서는 엔드포인트만 고친다. 스크립트 로딩은 어떻게 할까?
   추천: 별도 보안 작업으로 분리한다. SRI 해시 고정이나 제거 중 하나다. 해시를 얻으려면 외부 요청이 필요해서 이번에는 하지 않았다.
   결정(D27): 추천대로 별도 보안 작업으로 분리한다.
11. **프런트엔드 26건.** 별칭(`@deprecated`)으로 해결할까, 문서와 마이그레이션 표로 해결할까?
   추천: 문서와 마이그레이션 표(Phase 8)로 한다. 별칭은 API 표면을 영구히 늘리고, 모양이 다른 필드는 별칭으로 맞출 수 없다. 별칭이 낫다면 이름만 바뀐 것(예: AA 조회 몇 개)에 한정한다. 분류 결과(P6-21)를 보고 정한다.
   결정(D27): 추천대로 한다.

12. **알림 페이로드 v2의 durable 본문.** 아웃박스 이벤트에 트랜잭션 본문을 더할까, 알림을 만들 때 저장소에서 읽을까(§6.4a)?
   추천: 저장소에서 읽는다. 아웃박스 인코딩과 기존 골든을 바꾸지 않고, v2 설정이 있을 때만 비용이 든다. 단점은 알림마다 조회가 늘고, 재조직으로 지워진 블록의 본문은 고아 저장소에서 읽어야 한다는 것이다. 아웃박스에 더하면 조회는 없지만 모든 이벤트의 크기가 늘고, 기존 소비자의 디코드를 확인해야 한다.
   결정(D27): 추천대로 저장소에서 읽는다.

13. **검증 기록의 교체.** `partial` 기록을 `exact` 검증으로 바꿀 수 있게 할까? 지금은 처음 등록된 기록이 남는다(D23). 바꾸려면 요청에 섞인 쓰지 않는 소스 파일, 해시가 보증하지 않는 필드(이름, 생성자 인자, 라이선스), 이미 검증된 주소에 다시 요청했을 때의 Etherscan 호환 응답을 함께 정해야 한다. `system`과 `unknown` 기록은 어느 쪽이든 공개 API로 바꾸지 않는다.
   결정(D29): 이번 Phase에서는 처음 등록된 기록을 유지한다. 교체는 위 조건을 모두 정하는 별도 작업으로 둔다. 일부만 하는 안도 같은 조건이 모두 필요해서 더 작아지지 않는다.
14. **페이지 개수인 `totalCount`와 `logs`의 `topics`.** UserOperation, 모듈, bundler, paymaster 목록과 StableNet의 `proposals`, `mintEvents`, `burnEvents`는 `totalCount`가 페이지에 담긴 개수다. GraphQL `logs`의 `topics`는 위치와 상관없이 하나라도 맞으면 찾는다.
   결정(D29): 둘 다 그대로 둔다. `totalCount`는 non-null이라 `null`로 바꿀 수 없고, 전체 개수를 세려면 목록 전체를 읽어야 한다. 스키마 설명과 `docs/API.md`에 뜻을 쓴다. 위치를 구분하는 필터는 요청이 있을 때 새 인자로 더한다.
15. **알림 스트림의 `?api_key=`.** 결정(D29): 다음 릴리스에서는 받되 키 라벨마다 한 번 경고한다. 로그에 값을 쓰지 않는다. 그다음 릴리스에서 `/v1/subscriptions/stream`에 한해 거절한다. 티켓이 있는 릴리스와 거절하는 릴리스가 겹치는 기간을 두기 위해서다.
