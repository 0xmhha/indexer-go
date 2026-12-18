# V2-P0-4: GraphQL, JSON-RPC, WebSocket 서비스 거부 방어

기준 main `1d6f8eed13d281355dd34e40d5e2e8302b3f622b`. 작업 보드는
[README](../README.md)다. 근거는 설계서 2.3의 5번과 6번, 5.8 TB-3, 검증서 5.1의 SEC-06, SEC-07, SEC-10이다.

## 1. 목적과 범위

인증 없이 열린 읽기 API에서 자원을 고갈시키는 경로 아홉 개를 닫는다.

1. GraphQL fragment DAG 폭탄(`costWalker` 메모이제이션)
2. `/graphql` 요청 본문 크기 제한
3. `limit`를 생략한 목록의 복잡도 과소계산
4. `eth_getLogs` 범위와 행 상한
5. 배치 요청의 항목별 속도 제한과 `ctx.Err()` 확인
6. 필터 ID를 128비트 난수로 교체(8비트 충돌 제거)
7. 속도 제한기(`ratelimit`)의 맵 크기 상한(LRU)
8. CEL 표현식 캐시의 크기 상한(LRU)
9. `/v1/subscriptions/stream`의 `SetReadLimit`

범위 밖이다.

- 키와 스코프 확인은 [P0-3](../v2-p0-3/plan.md)이 맡는다.
- IPv6 주소를 /64로 묶는 속도 제한 키 변경은 하지 않는다. 키 의미가 바뀌어 계약 변경이 된다.
- `eth_getLogs` 상한 때문에 저장소 포트(`port.LogFilter`)에 `Limit` 필드를 더하지 않는다. 포트와 두 어댑터를 건드리는 일은 Phase 3A 이후다. 이 작업은 API 쪽에서 구간을 쪼개 읽는다.
- 필터 소유자 분리(타 호출자의 필터 ID 접근 거부)는 하지 않는다. 공개 JSON-RPC에는 호출자 식별이 없다. 추측 불가능한 ID로 막는다(3.6).
- `Host` 헤더 반사(SEC-06 d)는 확인 결과 취약점이 아니다. 4장에서 다룬다.

## 2. 새 공용 코드: 상한 있는 LRU

항목 7과 8은 같은 구조(키 → 값, 크기 상한, 가장 오래 안 쓴 것 제거)가 필요하다. 코드를 두 번 쓰지 않도록
`internal/lru` 패키지를 하나 만든다.

- 형태: `lru.Cache[K comparable, V any]`. `New(capacity int)`, `Get(k) (V, bool)`, `Add(k, v)`, `Len() int`.
  `container/list`와 `sync.Mutex`를 쓴다. 외부 패키지는 쓰지 않는다. 용량이 0 이하이면 생성자가 오류를 반환한다.
- `Add`는 용량을 넘기면 가장 오래 쓰지 않은 항목을 지운다. 지워진 항목 수를 세는 `Evictions() uint64`를 둔다(시험과 메트릭용).
- 시험: `internal/lru/lru_test.go`(표 기반 + 동시성). `TestCacheEvictsLeastRecentlyUsed`, `TestCacheNeverExceedsCapacity`,
  `TestCacheConcurrentAccess`(고루틴 다수가 `Get`/`Add`).
- 이 시험은 새 동시성 코드이므로 3.7의 게이트에 포함한다.

## 3. 항목별 확인과 수정

### 3.1 fragment DAG 폭탄 (SEC-06 a)

- 확인한 결함: `pkg/api/graphql/limits.go:70-79`(`selections`의 `FragmentSpread` 분기). 같은 fragment를 펼칠 때마다
  `c.selections(f.SelectionSet)`를 다시 계산한다. 메모이제이션이 없다. fragment `F0`이 `F1`을 두 번,
  `F1`이 `F2`를 두 번 ... 부르는 30단 비순환 구조는 2^30번 방문한다. 순환은 `c.active`로 막지만(`:76`) 비순환 재사용은 막지 못한다.
  이 검사는 검증(`validateExecutionDocument`)보다 먼저 돈다(`request.go:38-48`).
- 수정 방향: `costWalker`에 `memo map[string]fragmentCost`(fragment 이름 → `{depth, complexity int}`)를 둔다.
  `FragmentSpread`에서 memo에 있으면 그 값을 쓰고, 없으면 계산한 뒤 저장한다. fragment의 비용은 호출 문맥과 무관하다.
  바깥 필드의 페이지 배수는 호출한 쪽(`Field` 분기)이 곱하기 때문이다.
  순환 때문에 일부만 계산된 결과는 저장하지 않는다(`c.active`에 걸려 건너뛴 spread가 있으면 저장 생략). 순환 문서는 이후 검증에서 거부된다.
  변수 값에 따라 비용이 달라지지 않는지 확인한다. 변수는 `Field`의 페이지 크기에만 쓰이고 fragment 비용은 그 안쪽 필드에서만 정해지므로,
  같은 요청 안에서는 변수가 같다. memo 수명은 `QueryCost` 한 번 호출이다.
- RED 시험: `pkg/api/graphql/limits_test.go`에 `TestQueryCostFragmentDAGIsLinear`.
  30단 fragment 문서(각 fragment가 다음 fragment를 2회 spread, 마지막은 필드 하나)를 만들어 `QueryCost`를 호출하고 10ms 안에 끝나는지 본다.
  현재 코드는 시간 초과(타이머 고루틴으로 한계를 걸어 시험이 멈추지 않게 한다)로 실패한다.
  `TestQueryCostFragmentMemoMatchesNaive`: 작은 문서(깊이 6)에서 memo 결과와 느린 기준 구현(시험 안에서만 쓰는 재귀)의 결과가 같다.
  `TestHandlerRejectsFragmentBombQuickly`: HTTP 요청으로 보내면 `QUERY_TOO_COMPLEX`가 10ms 안에 돌아온다(복잡도가 포화 값 `MaxInt32`에 닿는다).
- GREEN 기준: 위 시험 통과, 기존 `TestQueryCost`, `TestHandlerLimits`, `TestExecutionCallRangeCostIncludesDefaultsAndCoverage` 통과.
  fuzz(`FuzzGraphQLQueryCostAndSubAST`)는 Phase 1~3의 검증서 5.2 항목이므로 이 작업에 넣지 않는다.

### 3.2 `/graphql` 본문 크기 (SEC-06 b)

- 확인한 결함: `pkg/api/graphql/request.go:19-25`. `serveRequest`가 `graphqlhandler.NewRequestOptions(r)`로 본문을 끝까지 읽는다.
  `http.MaxBytesReader`가 없다(저장소 전체에서 `jsonrpc/server.go:41`에만 있다). 10 MiB 본문이 메모리에 올라온다.
  또한 `requestOptions(r, h.limits.enabled())`는 한계가 꺼져 있으면 본문 읽기 오류를 확인하지 않는다(`request.go:87-90`).
- 수정 방향: `serveRequest` 맨 앞에서 `r.Body = http.MaxBytesReader(w, r.Body, maxRequestBodyBytes)`로 감싼다.
  `const maxRequestBodyBytes = 1 << 20`(1 MiB, 설계서 값). `requestOptions`가 읽기 오류를 항상 확인하게 하고,
  `errors.As(err, *http.MaxBytesError)`이면 HTTP 413과 GraphQL 오류 본문
  (`extensions.code: "REQUEST_TOO_LARGE"`)을 반환한다. 다른 읽기 오류는 지금처럼 400이다.
  기존 계약("본문 읽기 실패는 400")은 크기 초과를 제외하고 유지한다.
  GET 질의 문자열은 서버의 `MaxHeaderBytes`가 이미 제한한다(`constants.DefaultMaxHeaderBytes`).
- RED 시험: `pkg/api/graphql/request_test.go`에 `TestRequestBodyOverLimitIs413`(2 MiB 본문 → 413, 응답에 `REQUEST_TOO_LARGE`),
  `TestRequestBodyAtLimitIsServed`(1 MiB 이하 정상 처리),
  `TestRequestBodyLimitAppliesWithoutComplexityLimits`(`Limits{}`이어도 413). 현재 코드는 200으로 처리하므로 실패한다.
- GREEN 기준: 위 시험 통과, 기존 요청 형식 시험(JSON, form, `application/graphql`, GET) 통과.

### 3.3 기본 페이지 크기 반영 (SEC-06 c)

- 확인한 결함: `limits.go:88-102`(`pageSize`). `limit`, `first`, `pagination.limit`이 모두 없으면 `callRangePageSize(field, 1)`로 배수 1을 쓴다.
  그러나 리졸버는 생략 시 기본 개수를 반환한다. `parsePaginationParams`(`resolver_helpers.go:60-90`)는 10(`constants.DefaultPaginationLimit`), 최대 100이다.
  `resolvers_historical.go:328`, `:649`, `:709`도 10, `resolvers_reorg.go:32`는 20, `resolvers_dynamic_contract.go:96`은 100이다.
  `limit`를 생략하면 비용이 최대 10배(일부 100배) 낮게 계산된다. 별칭 100개로 한계를 지난다.
- 수정 방향(가장 위험한 설계 항목이다):
  - `costWalker`는 스키마를 모른다. 필드가 페이지를 받는지 알아야 하므로 `QueryCost`는 그대로 두고, 스키마를 받는 `QueryCostForSchema(schema *graphql.Schema, doc, variables)`를 더한다.
    `Handler.checkDocumentLimits`가 이 함수를 쓴다. 기존 `QueryCost`의 시그니처와 결과는 바꾸지 않는다(기존 시험 보호).
  - 새 함수는 선택 집합을 따라 내려가며 부모 타입을 추적한다(`graphql.Object.Fields()`와 `graphql.GetNamed`). 필드 정의가 `pagination`, `limit`, `first` 인자를 선언하고
    요청이 그 값을 주지 않았으면 기본 페이지 크기를 쓴다. 기본 크기는 상수 `defaultListMultiplier = constants.DefaultPaginationLimit`(10)이고, 리졸버의 기본값이 더 큰
    필드는 작은 예외 표(`pageDefaults map[string]int`, 필드 이름 → 크기)로 둔다. 표 항목은 구현자가 `grep`한 리졸버 기본값에서 얻고 `progress.md`에 근거(파일:줄)를 적는다.
  - 타입 추적이 불가능한 경우(확장 필드, 인터페이스)는 보수적으로 1을 쓴다(현행 유지). 이 경우를 시험으로 고정한다.
- RED 시험: `pkg/api/graphql/limits_test.go`에 `TestQueryCostDefaultPageSize`.
  `{ blocks { nodes { number } } }`의 복잡도가 `1 + 10*(...)`이어야 한다(현재는 `1 + 1*(...)`).
  `TestHandlerRejectsOmittedLimitAliasFlood`: 필드를 충분히 고른 `transactions` 별칭 100개 쿼리(기본 크기 적용 시 5,000 초과, 미적용 시 5,000 이하가 되게 구성)를 기본 한계(`max_complexity` 5000)로 보내면 `QUERY_TOO_COMPLEX`다.
  `TestQueryCostUnknownTypeKeepsMultiplierOne`.
  구성이 한계를 정확히 넘는지는 시험 안에서 두 비용을 직접 계산해 단언한다(하드코딩 숫자만 쓰지 않는다).
- GREEN 기준: 위 시험 통과. 기존 `TestQueryCost`가 그대로 통과한다. `docs/FRONTEND_MIGRATION.md`와 `pkg/app/testdata/frontend/`의 문서 검증(`TestFrontendDocuments`)이 통과한다
  (프런트 문서가 새 비용 때문에 거부되면 한계값이 아니라 문서를 점검하고 `progress.md`에 보고한다. 기대 파일 `known-invalid.txt`는 이 작업에서 고치지 않는다).

### 3.4 `eth_getLogs` 범위와 행 상한 (SEC-07 a)

- 확인한 결함: `pkg/api/jsonrpc/methods_logs.go:68-80`. `fromBlock` 생략은 0, `toBlock` 생략은 최신 높이로 둔다(`:70-87`).
  범위를 검사하지 않고 `h.storage.GetLogs(ctx, filter)`(`:140`)에 넘긴다. `[0, latest]` 요청은 전 체인의 로그를 한 번에 메모리에 올린다.
  행 상한도 없다. GraphQL 쪽은 이미 `maxUnboundedScan`(10,000)을 쓴다(`pkg/api/graphql/unbounded_queries.go:17-27`).
- 수정 방향:
  - 상수 `maxLogsBlockRange = 10000`, `maxLogsRows = 10000`.
  - 범위: 해석된 `[from, to]`의 길이(`to - from + 1`)가 상한을 넘으면 새 오류 코드 `-32060`(`LimitExceeded`, `types.go`에 상수 추가)과 메시지 `query exceeds max block range 10000`을 반환한다. `from > to`는 현재 동작을 유지한다.
  - 행: 범위를 1,000블록 조각으로 나눠 오름차순으로 `GetLogs`를 부르고 누적한다. 누적 행이 상한을 넘는 순간 `-32060`(`query returned more than 10000 results`)으로 중단한다. 조각 사이에 `ctx.Err()`를 확인한다.
    조각 경계는 `LogFilter`의 `FromBlock/ToBlock`를 잘라 쓰므로 어댑터는 그대로다. 결과 순서는 단일 호출과 같아야 한다(블록, 로그 인덱스 오름차순).
  - `blockHash` 경로는 한 블록이므로 범위 검사 대상이 아니다. 행 상한은 적용한다.
  - 필터(`eth_newFilter`)로 만든 `eth_getFilterLogs`(`filter_manager.go:419-455`)도 같은 상한을 거쳐야 한다. 공용 함수로 뽑아 두 경로가 쓴다.
- RED 시험: `pkg/api/jsonrpc/methods_logs_limit_test.go`(신규).
  `TestGetLogsRejectsRangeOverLimit`(`[0, 20000]`), `TestGetLogsRejectsRowsOverLimit`(목 저장소가 조각마다 많은 로그를 돌려준다), `TestGetLogsChunkedResultEqualsSingleCall`(상한 이내에서 조각 읽기와 단일 읽기 결과가 같다),
  `TestGetFilterLogsAppliesSameLimits`. 현재 코드는 모두 통과시키므로 앞의 세 시험이 실패한다(마지막은 공용화 뒤 검증).
- GREEN 기준: 위 시험 통과, 기존 `methods_logs` 시험 통과. 정상 크기 요청의 응답은 바뀌지 않는다.

### 3.5 배치 속도 제한과 `ctx.Err()` (SEC-07 b)

- 확인한 결함: `pkg/api/jsonrpc/server.go:105-161`(`handleBatchRequest`).
  - 속도 제한 미들웨어(`internal/api/middleware/ratelimit.go:152-170`)는 HTTP 요청 하나에 토큰 하나를 쓴다. 100개짜리 배치는 100배 일을 하고 토큰은 1개다.
  - 루프(`:122-153`)가 항목마다 `HandleMethod`를 부르면서 `ctx.Err()`를 확인하지 않는다. 클라이언트가 끊어도 100개를 모두 실행한다.
- 수정 방향:
  - 미들웨어가 요청 컨텍스트에 "추가 토큰 차감 함수"를 싣는다: `middleware.WithCharger(ctx, func(n int) bool)`, `middleware.ChargeFrom(ctx) func(n int) bool`. 구현은 해당 IP 제한기의 `AllowN(time.Now(), n)`이다.
    제한기가 꺼져 있으면 컨텍스트에 아무것도 싣지 않고 `ChargeFrom`은 항상 `true`를 반환하는 함수를 돌려준다.
  - `handleBatchRequest`는 배치 크기 검사 직후 `charge(len(batch) - 1)`을 부른다(첫 항목은 미들웨어가 이미 차감했다). 실패하면 항목을 하나도 실행하지 않고
    HTTP 429, `Retry-After: 1`, JSON-RPC 오류 본문(코드 `-32005`, `RateLimited`)을 반환한다. 일부만 실행하는 방식은 쓰지 않는다.
  - 루프 시작마다 `ctx.Err() != nil`이면 중단하고 응답을 쓰지 않는다.
  - `pkg/api`의 라우터 연결은 바꾸지 않는다(미들웨어가 `Use`로 이미 앞에 있다).
- RED 시험: `pkg/api/jsonrpc/server_batch_test.go`(신규, 미들웨어 포함 `httptest`). `TestBatchChargesPerItem`(속도 5/s, 버스트 10인 제한기에서 항목 11개 배치 → 429, 항목 10개 → 200),
  `TestBatchStopsWhenClientGone`(루프 중간에 요청 컨텍스트를 취소하면 이후 항목이 실행되지 않는다. 호출 횟수를 센다),
  `TestBatchWithoutLimiterIsUnchanged`. 현재 코드는 앞의 둘이 실패한다.
- 동시성: 새 공유 상태는 없다. `AllowN`은 `rate.Limiter`가 동시 호출에 안전하다. 별도 `-count=200` 대상은 3.7에 적은 시험뿐이다.
- GREEN 기준: 위 시험 통과, 기존 배치 시험 통과.

### 3.6 필터 ID 128비트 난수 (SEC-07 c)

- 확인한 결함: `pkg/api/jsonrpc/filter_manager.go:283-290`(`generateID`). `nextID`를 1씩 올리고 `common.LeftPadBytes([]byte{byte(id)}, 32)`로 해시를 만든다.
  `byte(id)`는 8비트라 257번째 필터가 1번째와 같은 ID가 된다. 덮어쓰기(`fm.filters[id] = filter`, `:119`)로 다른 호출자의 필터를 빼앗고, ID가 순차라 추측도 쉽다.
- 수정 방향: `crypto/rand`에서 16바이트를 읽어 `hexutil.Encode`한 `0x` + 32자리 16진 문자열을 ID로 쓴다. 읽기 실패는 오류로 반환하고 `NewFilter`의 시그니처가 `(string, error)`가 되도록 호출부(`methods_filter.go`)를 바꾼다.
  `nextID` 필드는 지운다. 충돌 시 재시도 한 번 후 오류를 반환한다. 시계와 난수는 시험에서 바꿀 수 있게 `FilterManager`가 `randRead func([]byte) (int, error)` 필드(기본 `rand.Read`)를 갖는다.
  권장 사항으로 활성 필터 수 상한(`maxFilters = 4096`)을 더하고, 넘으면 `-32005`급 오류 대신 `LimitExceeded`(-32060)를 반환한다. 이 상한은 3.1~3.6의 다른 항목과 독립이므로 별도 커밋으로 둔다.
- RED 시험: `pkg/api/jsonrpc/filter_manager_id_test.go`(신규). `TestFilterIDsDoNotCollideBeyond256`(1,000개 생성해 서로 다른 ID 1,000개이고 전부 조회 가능),
  `TestFilterIDHas128BitsOfEntropy`(길이 34, `0x` 접두, 두 ID가 순차 관계가 아님), `TestFilterIDRandFailureReturnsError`(주입한 `randRead`가 실패하면 오류, 필터 미생성), `TestFilterCapRejectsExcess`.
  현재 코드는 257번째 생성에서 앞 필터를 덮어쓰므로 앞의 둘이 실패한다.
- 동시성: `filter_manager.go`의 `*Filter` 데이터 레이스 수정은 [P0-6](../v2-p0-6/plan.md)이 맡는다. 같은 파일이므로 6장을 따른다.
- GREEN 기준: 위 시험 통과, 기존 필터 시험(`eth_newFilter`, `eth_getFilterChanges`, 만료 정리) 통과.

### 3.7 속도 제한기 LRU (SEC-10 a)

- 확인한 결함: `internal/api/middleware/ratelimit.go:14-23`. `limiters map[string]*limiterEntry`는 상한이 없다. 정리는 10분마다 TTL이 지난 항목만 지운다(`:61-69`, `:92-101`).
  10분 사이에 서로 다른 주소를 계속 보내면 맵이 계속 커진다. 서로 다른 IPv6 주소 10만 개면 수십 MiB다.
- 수정 방향: `limiters`를 `lru.Cache[string, *rate.Limiter]`(용량 `maxLimiters = 65536`)로 바꾼다. 읽기 경로의 `RWMutex` 빠른 경로와 `atomic lastAccess`는 LRU가 순서를 관리하므로 없앤다.
  TTL 정리 고루틴(`autoCleanup`)과 `Stop()`은 유지한다(TTL 만료를 위해 `Add` 시각을 값에 함께 저장한다). 쫓겨난 주소가 다시 오면 새 제한기(전체 버스트)를 받는다. 주소를 바꿔 가며 우회하는 공격은 원래도 막을 수 없으므로 의미 변화가 아니다.
  `LimiterCount()`는 `Len()`을 반환한다.
- RED 시험: `internal/api/middleware/ratelimit_test.go`에 `TestLimiterMapIsBounded`(100,000개 서로 다른 주소 → `LimiterCount() <= 65536`; 현재 100,000), `TestLimiterKeepsRecentAddresses`(최근 주소의 소진된 토큰 상태는 유지), 기존 시험 통과.
- GREEN 기준: 위 시험 통과. 메모리 일정 유지를 시험으로 단언하는 방식은 `LimiterCount`와 `Evictions` 값이다(힙 크기 단언은 플레이키라서 쓰지 않는다).

### 3.8 CEL 표현식 캐시 LRU (SEC-10 b)

- 확인한 결함: `internal/notifications/expression.go:69`. `var expressionCache sync.Map`이고 `:204`에서 읽고 `:231`에서 쓴다. 지우는 코드가 없다.
  `checkNotificationExpressions`(GraphQL)와 `notification_checkExpressions`(JSON-RPC)가 서로 다른 조건식마다 항목을 하나씩 늘린다. 키가 필요한 API지만 키 하나로 무제한 증가시킬 수 있다.
- 수정 방향: `lru.Cache[expressionKey, *expressions]`(용량 `maxExpressionCache = 4096`)로 바꾼다. 전역 가변 상태(`var`)는 유지하되(패키지 내부 한 곳) 크기만 제한한다.
  전역 제거는 설계서 4.2의 6번(Phase 1 이후)이 맡는다. 같은 키를 동시에 컴파일하는 중복은 허용한다(결과는 같고 마지막 `Add`가 이긴다).
- RED 시험: `internal/notifications/expression_test.go`에 `TestExpressionCacheIsBounded`(서로 다른 조건식 10,000개를 컴파일해 캐시 길이가 4,096을 넘지 않는다), `TestExpressionCacheReusesCompiledProgram`(같은 키 두 번 → 같은 포인터).
- GREEN 기준: 위 시험 통과, 기존 표현식 시험 통과.

### 3.9 `/v1/subscriptions/stream` 읽기 한도 (SEC-10 c)

- 확인한 결함: `pkg/api/subscription_stream.go:136-153`(`serve`). 읽기 고루틴이 `conn.ReadMessage()`를 반복하고 `SetReadLimit`이 없다.
  gorilla/websocket의 기본 읽기 한도는 무제한이다. 20 MiB 프레임이 그대로 메모리에 올라온다. 저장소에서 `SetReadLimit`이 없는 WS 서버는 이 하나뿐이다
  (`internal/api/websocket/client.go:83`, `pkg/api/graphql/subscription.go:328`에는 있다).
- 수정 방향: `Upgrade` 직후 `conn.SetReadLimit(streamReadLimit)`. `const streamReadLimit = 4 << 10`. 클라이언트 메시지는 읽고 버리는 용도(`:140` 주석)라서 작아도 된다.
  제어 프레임(ping/pong/close)은 125바이트 이하라 영향이 없다.
- RED 시험: `pkg/api/subscription_stream_test.go`에 `TestStreamClosesOnOversizedClientFrame`. 연결 후 64 KiB 프레임을 보내면 서버가 연결을 닫고(`websocket.CloseMessageTooBig` 1009 또는 읽기 오류) 서버 쪽 고루틴이 끝난다. 현재는 연결이 유지되므로 실패한다.
  `TestStreamKeepsConnectionForPings`: 정상 ping/pong과 서버 → 클라이언트 알림은 영향이 없다.
- 동시성: 시험은 연결과 종료를 다루므로 3.9도 아래 게이트에 넣는다.
- GREEN 기준: 위 시험 통과, 기존 스트림 시험(`stream_test.go`, `streams_test.go`) 통과, `goleak`(`pkg/api/goleak_test.go`) 통과.

## 4. Not confirmed

- SEC-06 (d) `Host: evil.com`: `renderPlayground`(`pkg/api/graphql/request.go:76`, `playground.go:43-61`)가 `r.Host`로 만든 문자열을 템플릿에 넣는다.
  템플릿은 `html/template`를 쓰는 것으로 읽었고(JS 문맥은 자동으로 이스케이프된다) 요청한 쪽이 자기 요청의 Host만 바꿀 수 있어 다른 사용자에게 영향이 없다. 이 작업의 수정 목록에서 뺀다.
  구현자는 `playground.go` import가 `html/template`인지 한 번 더 확인하고, 아니면 보고한다.
- 3.6의 "타 테넌트 접근 거부": 공개 JSON-RPC에 테넌트 개념이 없어 구현하지 않는다. 128비트 ID로 추측을 막는 것까지가 이 작업이다.

## 5. 동시성 게이트

새 동시성 코드는 `internal/lru`, 제한기 LRU, 필터 ID 생성, 배치 차감, 스트림 읽기 한도다.
push 전에 변경한 시험만 `-run`으로 지정해 한 번 돌린다. 패키지 전체를 반복하지 않는다.

```bash
GOMAXPROCS=1 go test -race -count=200 -run '^(TestCacheConcurrentAccess)$' ./internal/lru
GOMAXPROCS=1 go test -race -count=200 -run '^(TestLimiterMapIsBounded|TestLimiterKeepsRecentAddresses)$' ./internal/api/middleware
GOMAXPROCS=1 go test -race -count=200 -run '^(TestFilterIDsDoNotCollideBeyond256|TestBatchChargesPerItem|TestBatchStopsWhenClientGone)$' ./pkg/api/jsonrpc
GOMAXPROCS=1 go test -race -count=200 -run '^(TestStreamClosesOnOversizedClientFrame)$' ./pkg/api
GOMAXPROCS=1 go test -race -count=200 -run '^(TestExpressionCacheIsBounded)$' ./internal/notifications
```

## 6. 관련 불변 계약과 건드리면 안 되는 것

- INV-1: PostgreSQL 풀 크기와 API 예약 슬롯(`ReserveQueryReader`)을 바꾸지 않는다. `eth_getLogs` 조각 읽기는 기존 `QueryStore` 호출을 순차로 쓴다. 동시 조회를 늘리지 않는다.
- INV-2: RPC 속도 제한(RPC5)은 노드 호출 한도이고 이 작업의 API 속도 제한과 별개다. `rpcpool`을 건드리지 않는다.
- INV-6: SQL을 건드리지 않는다.
- INV-8: 새 외부 패키지가 없다(`container/list`, `crypto/rand`는 표준 라이브러리다).
- 스키마 스냅샷과 JSON-RPC 메서드 스냅샷 diff는 0이어야 한다. 새 오류 코드(`-32060`, `-32005`)는 메서드 목록에 영향이 없다.
- `QueryCost`의 공개 시그니처와 기존 결과를 바꾸지 않는다.
- 기존 한계 설정(`api.graphql.max_depth`, `max_complexity`, `api.rate_limit`)의 의미와 기본값을 바꾸지 않는다.

## 7. 다른 P0 작업과의 겹침

| 파일 | 겹치는 작업 | 조정 |
| --- | --- | --- |
| `pkg/api/jsonrpc/filter_manager.go` | P0-6(`GetFilter`가 `*Filter`를 내보내는 레이스 수정) | 같은 파일이고 `NewFilter`, `GetFilter`가 가깝다. P0-6을 먼저 머지하고 이 작업의 `generateID` 변경을 그 위에 얹는다. 한 구현자가 맡아도 된다. |
| `pkg/api/jsonrpc/types.go`, `methods.go` | P0-3(`Forbidden` 상수, 스코프 확인) | 상수 추가 한 줄씩이라 충돌은 작다. 오류 코드 값이 겹치지 않게 P0-3 `-32002`, 이 작업 `-32060`, `-32005`를 쓴다. |
| `pkg/api/jsonrpc/server.go` | 없음 | 이 작업이 소유한다. |
| `internal/api/middleware/` | P0-3(`auth.go`, 새 `scope.go`) | 이 작업은 `ratelimit.go`와 새 charger 파일이다. 같은 패키지지만 파일이 다르다. |
| `pkg/api/subscription_stream.go` | P0-3(스코프 확인 한 줄, `:71`) | 이 작업은 `serve`/`ServeHTTP`의 `Upgrade` 직후 한 줄이다. 리베이스로 해결한다. |
| `pkg/api/graphql/request.go`, `limits.go`, `handler.go` | 없음 | 이 작업이 소유한다. |
| `internal/notifications/expression.go` | P0-3(`email.go`, `destination.go` 등 같은 패키지의 다른 파일) | 파일이 다르다. |

## 8. 검증 명령

```bash
go build ./... && go vet ./...
go test -count=1 ./internal/lru ./internal/api/middleware ./internal/notifications ./pkg/api/... 
go test -count=1 ./pkg/app -run '^(TestSchemaSnapshot|TestMethodsStayServed|TestFrontendDocuments)$'
GOTOOLCHAIN=go1.26.8 make lint
make test-ci-short
```

- PostgreSQL: 필요 없다. 단 `TestFrontendDocuments`는 Pebble로 돈다.
- 새 시험 이름은 `TestSec`로 시작하지 않아도 된다. 대신 검증서 SEC-06, 07, 10과의 대응표를 `progress.md`에 적는다.
- 증거: RED 실패 출력, GREEN 통과 출력, 5장의 `-count=200` 다섯 호출 결과, 스냅샷 diff 0.

## 9. 남는 위험

- 3.3의 기본 페이지 크기 반영은 정상 클라이언트의 비용 계산을 올린다. `max_complexity` 5000 안에서 기존 프런트 문서가 거부되지 않는지 `TestFrontendDocuments`로 확인한다.
- 3.4의 조각 읽기는 단일 호출보다 호출 수가 늘어난다. 상한(10,000블록)이 조각 수를 10개로 묶는다.
- 속도 제한 키가 주소 단위라 NAT 뒤 다수 사용자가 한 제한기를 공유한다. 이는 현행과 같다.
