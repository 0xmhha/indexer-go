# P6-13 첫 단계: 핸들러 조립 동작 고정 테스트

`pkg/api/server.go`(단일 체인)와 `pkg/api/chains.go`(멀티체인)의 핸들러 조립을 하나로 합치기 전에, 지금 동작을 테스트로 고정한다(`plan.md` 6.10). 옳고 그름을 따지지 않고 현재 값을 고정한다. 프로덕션 코드는 바꾸지 않았다.

## 1. 추가한 파일

| 파일 | 내용 |
|---|---|
| `pkg/api/assembly_helpers_test.go` | 가짜 저장소, 체인 목록, 알림 서비스, 요청 도우미 |
| `pkg/api/assembly_routes_test.go` | 라우트 표, 라우트별 응답, 사용자 지정 경로 |
| `pkg/api/assembly_modes_test.go` | 두 모드의 차이와 옵션 전달 |
| `pkg/api/assembly_lifecycle_test.go` | 핸들러 생성, 재생성, 종료, 읽기 예약 |
| `pkg/api/assembly_middleware_test.go` | 미들웨어 순서, 헤더, 라우트 스냅샷 |
| `pkg/api/assembly_keepalive_test.go` | 구독 keep-alive (`testing/synctest`) |
| `pkg/api/testdata/route-table.txt` | 라우트 표 23개 구성의 golden |

golden은 `go test ./pkg/api -run TestAssemblyRouteTable -update`로 다시 만든다. 등록 라우트는 전역 상태라서, 각 테스트가 자기 라우트로 바꿔 끼우고 끝나면 되돌린다. GraphQL 확장은 해제할 수 없으므로 테스트 전용 저장소 타입에만 필드를 추가한다.

## 2. 고정한 동작

- 라우트의 메서드와 패턴: 단일 체인 13개 구성, 멀티체인 9개 구성, 저장소와 체인을 함께 준 구성 1개.
- 라우트마다 자기 체인의 저장소로 답한다.
- RPC 프록시, verifier, 알림 서비스, outbox, 직접 구독 모드, 허용 origin, keep-alive, GraphQL 제한이 각 핸들러에 전달되는지.
- 체인 핸들러는 첫 요청에 만들고 재사용한다. 저장소가 바뀌면 다시 만들고 이전 것을 닫는다(읽기 예약, 구독 엔진, 스트림 연결, JSON-RPC 서버).
- 단일 체인은 시작할 때 읽기를 예약하고 `Stop`에서 해제한다. 멀티체인은 첫 요청에 예약한다.
- 알 수 없는 체인은 404, 실행 중이 아닌 체인은 503, 핸들러를 만들 수 없는 체인은 500이다.
- rate limit, CORS, API 키의 순서와 panic 응답, 응답 헤더.
- 등록한 GET 라우트는 두 모드 모두 저장소 스냅샷 안에서 읽는다.

### 기존 테스트가 이미 고정해서 다시 쓰지 않은 것

| 동작 | 기존 테스트 |
|---|---|
| REST, JSON-RPC, GraphQL의 최대 offset | `TestServerRefusesOffsetOverMaxOffset`, `TestServerOffsetCapFailsClosed` |
| 클라이언트별 필터 상한 | `TestJSONRPCFilterCapPerClient`, `TestMultichainRPCAppliesFilterCapPerClient` |
| 루트 `/ws`, `/graphql/ws`의 origin 검사 | `TestWebSocketOriginCheck` |
| 키 없는 preflight 응답 | `TestCORSPreflightIsAnsweredBeforeAPIKeyAuth` |
| CORS credential, 위조 헤더와 rate limit | `TestCORSNeverAllowsCredentials`, `TestDefaultRateLimitIgnoresForgedHeaders`, `TestRateLimitBehindTrustedProxy` |
| 단일 체인의 GraphQL 깊이와 복잡도 제한 | `TestGraphQLBoundsAreOnByDefault` |
| `/subscribers`와 스트림의 scope | `TestSubscribersNeedsOpsAdmin`, `TestSubscriptionStreamNeedsNotifyWrite` |
| `Stop`이 구독 엔진과 스트림을 닫음 | `TestServerStopClosesSubscriptionEngine`, `TestChainRoutesStopClosesSubscriptionEngine`, `TestSubscriptionStreamStopsWithTheServer` |
| `Stop` 뒤 고루틴이 남지 않음 | `TestServerStopReleasesGoroutines` |
| 체인 GraphQL의 예약 읽기와 해제 | `TestExecutionChainAPIUsesOwnReservedReader` |
| `GET /chains` 응답 | `TestChainsResponseJSON` |

## 3. 두 모드의 차이

| 항목 | 단일 체인 | 멀티체인 |
|---|---|---|
| 경로 | 루트 | `/chains/{id}` 아래, `/chains` 목록 추가 |
| GraphQL, 플레이그라운드, JSON-RPC, REST 경로 설정 | 적용 | 무시하고 고정 경로 사용 |
| `WebSocketPath`의 이벤트 허브 | 있음 | 루트에만 있음 |
| Etherscan API | `GET`, `POST /api`. verifier가 없어도 붙음 | 없음 |
| GraphQL의 RPC 프록시 | 있음 | 없음 |
| REST의 RPC 프록시 | 없음 | 없음 |
| 알림 서비스 | 서버 옵션의 서비스 | `ChainNotifications`가 준 체인별 서비스. 서버 옵션은 무시 |
| 알림 스트림 라우트 | 옵션에 `NotificationStreams`가 있을 때 | `ChainNotifications`를 구현하면 항상 붙고, 스트림이 없는 체인은 404 |
| 이벤트 버스 | `SetEventBus` | 체인별 버스. `SetEventBus`는 영향 없음 |
| 읽기 예약 | 생성자에서. 실패하면 시작 실패 | 첫 요청에서. 실패하면 503 |
| GraphQL 핸들러 생성 실패 | 로그만 남기고 `/graphql`, `/playground` 없이 시작. `/graphql/ws`는 남음 | 요청마다 500 |
| `{id}`를 쓰는 등록 라우트 | 붙음 | 붙지 않음 |
| 등록 라우트 핸들러 생성 시점 | 생성자 | 체인의 첫 요청 |
| REST의 핸들러 | 별도 GraphQL 핸들러 | 체인의 GraphQL 핸들러 |

마지막 줄은 밖에서 보이는 차이가 없다. REST는 `Execute`를 쓰므로 깊이와 복잡도 제한이 두 모드 모두 적용되지 않는다. 합칠 때 지켜야 하는 것은 단일 체인 REST에 RPC 프록시가 붙지 않는 것이다.

## 4. 이상해 보이지만 고정한 동작

합치는 PR에서 고치지 않는다면 그대로 유지해야 한다. 고친다면 해당 테스트를 함께 바꾼다.

1. 멀티체인의 플레이그라운드가 `/graphql`을 가리킨다. 그 경로는 멀티체인에 없다. 사용자 지정 GraphQL 경로를 써도 단일 체인 플레이그라운드는 `/graphql`을 가리킨다. 구독 경로도 `/graphql/ws`로 고정이다.
2. `HealthOnly` 서버도 `EnableWebSocket`이면 `/ws`를 연다.
3. Etherscan `/api`는 GraphQL, JSON-RPC, REST를 모두 꺼도 붙는다.
4. rate limit이 CORS와 API 키보다 앞선다. preflight와 인증 없는 요청도 허용량을 쓴다. 429 응답에는 CORS 헤더가 없어서 브라우저가 읽지 못한다.
5. panic 응답은 본문이 없는 500이다. chi의 `Recoverer`가 먼저 잡아서 JSON 본문을 쓰는 바깥 `Recovery`까지 가지 않는다.
6. 핸들러를 만들 수 없는 체인은 500인데 본문은 `chain not found`다.
7. 체인 핸들러를 다시 만들다가 읽기 예약에 실패하면, 이미 닫은 이전 핸들러가 캐시에 남는다. 체인이 이전 저장소로 돌아오면 그 핸들러를 다시 쓰고 `/graphql/ws`는 503을 낸다.
8. 체인이 멈춰 503을 내는 동안에는 이전 핸들러를 닫지 않는다. 구독 엔진, 스트림 연결, 읽기 예약이 다음 재생성이나 `Stop`까지 남는다.
9. `SetRPCProxy`와 `SetNotificationService`는 생성 뒤에 불러도 이미 만든 GraphQL과 JSON-RPC에 영향이 없다.

## 5. 변이 시험

`go test -overlay`로 `server.go`와 `chains.go`의 복사본을 바꿔 끼웠다. 원본은 건드리지 않았다. 변이 43개를 모두 잡았다.

- 새 테스트가 잡은 것은 37개다.
  - REST에 프록시 연결, REST가 GraphQL 핸들러 옵션을 그대로 받음
  - `POST /api` 누락, verifier 누락, 모드별 라우트 누락, 체인에 사용자 지정 경로 적용
  - 모드별 outbox, 직접 구독 모드, keep-alive, 알림 서비스, 제한, 라우트 스냅샷 누락
  - 체인 origin 검사 누락
  - 이전 핸들러, JSON-RPC 서버, 스트림을 닫지 않음
  - 매 요청 재생성, 실패 때 캐시 삭제
  - 읽기 예약의 context, 해제, 실패 처리 누락
  - 생성 실패 상태 코드 변경
  - CORS 순서, rate limit 순서, `Recoverer` 제거
- 기존 테스트만 잡은 것은 6개다. 모드별 필터 상한 2개, 단일 RPC 최대 offset 1개, 체인 RPC와 REST 최대 offset 2개, 단일 origin 검사 1개다.
- keep-alive 누락은 처음에 살아남아서 `TestAssemblyKeepAlive`를 추가했다.

## 6. 검증

| 검사 | 결과 |
|---|---|
| `gofmt -l pkg/api` | 출력 없음 |
| `go vet ./pkg/api/...` | 통과 |
| `go test -race -count=1 ./pkg/api` | 통과 |
| `go test -count=20 -run TestAssembly ./pkg/api` | 통과 |
| `GOTOOLCHAIN=go1.26.8 make lint` | 0 issues |
| `make check-ast` | 새 위반 0 |
| `python3 -B scripts/check_docs.py` | 오류 0 |

## 7. 확인하지 않은 것

- PostgreSQL 저장소로는 돌리지 않았다. 새 테스트는 가짜 저장소만 쓴다.
- `pkg/api` 밖의 테스트(`pkg/app`)는 돌리지 않았다.
- 서버의 읽기, 쓰기, idle timeout과 `Start`의 listen 동작은 고정하지 않았다. `Start`는 조립과 무관하다.
- 로그 메시지와 request ID는 고정하지 않았다.
- `Stop` 뒤에 `Router()`로 직접 요청하는 경우는 고정하지 않았다.
- 같은 체인에 동시 요청이 들어올 때 핸들러를 한 번만 만드는지는 시험하지 않았다.
