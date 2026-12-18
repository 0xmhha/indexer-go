# V2-P0-4 진행 기록

- 브랜치: `fix/api-dos-guards` (기준 main 50fc3bf)
- 워크트리: `.claude/worktrees/agent-a304c8519ad40f724`

## 1. 공용 LRU (`internal/lru`)

RED: 시험을 쓰고 `Add`의 제거 루프를 비운 구현으로 돌렸다. 다음 단언이 실패했다.

```
--- FAIL: TestCacheEvictsLeastRecentlyUsed  Should be false
--- FAIL: TestCacheNeverExceedsCapacity     "11" is not less than or equal to "10"
--- FAIL: TestCacheConcurrentAccess         "200" is not less than or equal to "64"
```

GREEN: 구현을 되돌리자 `ok internal/lru`.

## 2. GraphQL fragment DAG (SEC-06 a)

RED (수정 전 코드):

```
--- FAIL: TestQueryCostFragmentDAGIsLinear (0.05s)  limits_test.go:182: not finished within 50ms
--- FAIL: TestHandlerRejectsFragmentBombQuickly (0.20s)  limits_test.go:235: not finished within 200ms
```

`TestQueryCostFragmentMemoMatchesNaive`는 수정 전에도 통과한다(느린 구현과 같은 값이라는 회귀 보호용).
GREEN: `go test ./pkg/api/graphql` 통과.

편차: 계획은 순환으로 잘린 결과를 저장하지 않는 것까지만 적었다. 순환 문서가 지수 시간이 되지 않도록
순환을 만나면 이후 spread 확장을 멈추게 했다(`cyclic` 플래그). 순환 문서는 검증에서 거부된다.
시험의 기대값도 고쳤다. 30단 폭탄의 복잡도는 `1 + 2^30`이라 `MaxInt32`에 닿지 않는다. 계획의 "포화"는 틀린 가정이었다. 5000 한계는 넘는다.

## 3. GraphQL 본문 크기 (SEC-06 b)

RED (상수만 먼저 두고 동작은 그대로): 2 MiB 본문이 413이 아니라 처리된다.

```
--- FAIL: TestRequestBodyOverLimitIs413 (0.03s)   Error: Not equal (413 기대)
--- FAIL: TestRequestBodyLimitAppliesWithoutComplexityLimits (0.02s)
```

`TestRequestBodyAtLimitIsServed`는 수정 전에도 통과한다(경계 보호용).
GREEN: `go test ./pkg/api/graphql` 통과. 읽기 오류는 한계 설정과 무관하게 항상 확인한다.
크기 초과는 413 + `REQUEST_TOO_LARGE`, 그 밖의 읽기 오류는 지금처럼 400.

## 4. 기본 페이지 크기 (SEC-06 c)

RED (`QueryCostForSchema`를 `QueryCost`로 위임하는 빈 구현):

```
--- FAIL: TestQueryCostDefaultPageSize   expected: 21 actual: 3   (blocks, 생략 limit)
                                         expected: 21 actual: 3   (pagination에 offset만)
                                         expected: 21 actual: 2   (reorgs 기본 20)
--- FAIL: TestHandlerRejectsOmittedLimitAliasFlood  "800" is not greater than "5000"
```

GREEN: `go test ./pkg/api/graphql` 통과. `TestFrontendDocuments`, `TestSchemaSnapshot`, `TestRESTMatchesFrontendQueries`, `TestMethodsStayServed` 통과(스냅샷 diff 없음).

`pageDefaults` 근거(리졸버 기본값 grep):

- 일반 `pagination` 필드: `pkg/api/graphql/resolver_helpers.go:64-67` `parsePaginationParams`, 기본 `constants.DefaultPaginationLimit`(10).
- `limit` 인자 필드 `topMiners`, `topAddressesByGasUsed`, `topAddressesByTxCount`: `resolvers_historical.go:328,649,709` 기본 10. 표 불필요.
- `search`: `resolvers_search.go:33` 기본 10. `recentSetCodeTransactions`: `resolvers_setcode.go:282` 기본 10. `searchTokens`: `resolvers_token.go:80` 기본 10.
- `reorgs`: `resolvers_reorg.go:29-33` 기본 20. 표에 넣었다.
- `dynamicContractEvents`: `resolvers_dynamic_contract.go:96` 기본 100. 표에 넣었다.
- `executionCalls`: 스키마 인자에 `DefaultValue: 50`이 있어(`schema_execution_calls.go:32`) 스키마의 기본값을 먼저 쓴다. 기존 128 하한은 그대로다.

설계: 스키마 인자 `DefaultValue`(정수)를 먼저, 다음에 `pageDefaults`, 그다음 10을 쓴다.
부모 타입은 필드 정의, 인라인 프래그먼트와 프래그먼트의 타입 조건으로 따라간다. 타입을 못 정하면 배수 1이다(`TestQueryCostUnknownTypeKeepsMultiplierOne`).
`QueryCost`는 그대로 두고 `checkDocumentLimits`만 `QueryCostForSchema`를 쓴다. fragment 메모는 프래그먼트 이름 단위로 저장하며 타입 조건이 이름마다 고정이라 안전하다.

## 5. eth_getLogs 범위와 행 상한 (SEC-07 a)

RED (수정 전, 오류 코드 상수만 추가한 상태):

```
--- FAIL: TestGetLogsRejectsRangeOverLimit        Expected value not to be nil.   (0..20000이 통과)
--- FAIL: TestGetLogsRejectsRowsOverLimit (42.75s) Expected value not to be nil.   (블록당 1500행 x 1만 블록을 전부 읽었다)
--- FAIL: TestGetLogsChunkedResultEqualsSingleCall "1" is not greater than "1"      (한 번에 읽는다)
--- FAIL: TestGetFilterLogsAppliesSameLimits      Expected value not to be nil.
```

GREEN: `go test ./pkg/api/jsonrpc` 통과(5.7s). 행 상한 시험은 42초에서 즉시로 줄었다.
`getLogsBounded`가 `eth_getLogs`와 `eth_getFilterLogs` 둘 다에서 쓰인다. 상수는 `maxLogsBlockRange`, `maxLogsRows`, `logsChunkBlocks`(1000)이다.
`eth_getFilterChanges` 경로(`GetLogsSinceLastPoll`)는 계획 범위 밖이라 건드리지 않았다.
`from > to`는 저장소에 그대로 넘긴다. `-32060`(LimitExceeded)과 `-32005`(RateLimited)를 `types.go`에 한 줄씩 추가했다.

## 6. 배치 속도 제한과 ctx.Err() (SEC-07 b)

RED (수정 전):

```
--- FAIL: TestBatchChargesPerItem    expected: 429 actual: 200   (11개 배치가 토큰 1개로 실행)
--- FAIL: TestBatchStopsWhenClientGone  expected: 3 actual: 50    (끊긴 뒤에도 50개 모두 실행, 응답도 씀)
```

`TestBatchWithoutLimiterIsUnchanged`는 수정 전에도 통과한다(회귀 보호).
GREEN: `go test ./pkg/api/jsonrpc ./internal/api/middleware` 통과.
`middleware.WithCharger`/`ChargeFrom`(새 파일 `charger.go`), `RateLimiter.AllowN`을 추가했고 미들웨어가 컨텍스트에 charger를 싣는다.
`handleBatchRequest`는 크기 검사 뒤 `charge(len(batch)-1)`이 실패하면 항목을 하나도 실행하지 않고 429, `Retry-After: 1`, `-32005`를 반환한다.

## 7. 필터 ID 128비트 난수 (SEC-07 c)

RED (`NewFilter`를 `(string, error)`로 바꾼 뒤 ID 생성만 옛 방식):

```
--- FAIL: TestFilterIDsDoNotCollideBeyond256   should have 1000 item(s), but has 256 / expected: 1000 actual: 256
--- FAIL: TestFilterIDHas128BitsOfEntropy      should have 34 item(s), but has 66  (0x000...0001, 순차)
--- FAIL: TestFilterIDRandFailureReturnsError  Expected error with "no entropy" in chain but got nil.
--- FAIL: TestFilterIDCollisionRetriesOnce     An error is expected but got nil.
```

GREEN: `go test ./pkg/api/jsonrpc` 통과.
`crypto/rand` 16바이트를 `hexutil.Encode`한 34자 ID를 쓴다. `FilterManager.randRead`로 난수 원천을 주입한다. 충돌은 한 번 재시도하고 그래도 충돌하면 오류다. 기존 필터는 덮어쓰지 않는다.
`nextID` 필드를 지웠다. `NewFilter` 호출 시험 20여 곳은 `mustNewFilter(t, fm, ...)` 헬퍼로 바꿨다(`filter_helpers_test.go`).
편차: 시험 이름 `TestFilterCapRejectsExcess`는 다음 커밋(필터 수 상한)에 둔다.

## 8. 활성 필터 수 상한 (SEC-07 c, 별도 커밋)

RED:

```
--- FAIL: TestFilterCapRejectsExcess   Expected error with "jsonrpc: too many active filters" in chain but got nil.
--- FAIL: TestEthNewFilterAtCapReturnsLimitExceeded  Expected value not to be nil. (eth_newFilter)
```

GREEN: `go test ./pkg/api/jsonrpc` 통과. `maxFilters = 4096`, 넘으면 `ErrTooManyFilters`, JSON-RPC에서는 `-32060`.
설정으로 바꾸지 않는다(계획에 설정 항목이 없다).

## 9. 속도 제한기 LRU (SEC-10 a)

RED (`maxLimiters` 상수와 `Evictions` 자리표시만 둔 상태):

```
--- FAIL: TestLimiterMapIsBounded   limiter count 100000 exceeds the bound 65536
```

`TestLimiterKeepsRecentAddresses`는 수정 전에도 통과한다(제거가 최근 주소를 건드리지 않는다는 회귀 보호).
GREEN: `go test ./internal/lru ./internal/api/middleware` 통과.

계획 대비 변경:

- `lru`에 `RemoveOldestWhile`(TTL 정리용)과 `GetOrAdd`(생성 경합 방지)를 더했다. 처음에 Get 후 Add로 만들었더니 `TestRateLimiter_Concurrent`가 "expected 100 allowed requests, got 104"로 실패했다. 같은 주소의 두 요청이 각자 제한기를 만들어 한쪽이 덮어쓰였다. `GetOrAdd`로 고쳤다.
- 기존 `TestRateLimiter_Cleanup`은 내부 맵과 락을 직접 만졌다. 새 구조에 맞게 항목 접근만 고쳤다(검증 내용은 같다).
- 읽기 경로의 `RWMutex` 빠른 경로는 없앴다. LRU의 뮤텍스 하나가 모든 조회를 직렬화한다. 부하 측정은 하지 않았다(보류 항목).

## 10. CEL 표현식 캐시 LRU (SEC-10 b)

RED (`sync.Map` 그대로, 상한 상수만 추가):

```
--- FAIL: TestExpressionCacheIsBounded   "4296" is not less than or equal to "4096"
```

`TestExpressionCacheReusesCompiledProgram`은 수정 전에도 통과한다(회귀 보호).
GREEN: `go test ./internal/notifications -run Expression` 통과.
편차: 계획은 서로 다른 조건식 10,000개를 컴파일하라고 했다. 상한(4096)을 넘기는 4296개로 줄였다. 같은 사실을 보이고 시간이 짧다.
전역 `var`는 유지했다(계획대로 제거는 설계서 4.2의 6번).

## 11. 알림 스트림 읽기 한도 (SEC-10 c)

RED (`streamReadLimit` 상수만 추가):

```
--- FAIL: TestStreamClosesOnOversizedClientFrame (5.00s)
    closed as too big: read tcp ...: i/o timeout     (64 KiB 프레임에도 연결 유지)
```

`TestStreamKeepsConnectionForPings`는 수정 전에도 통과한다(회귀 보호, 4 KiB 메시지와 ping/pong).
GREEN: `go test ./pkg/api` 통과. `Upgrade` 직후 `conn.SetReadLimit(4 KiB)`. 초과 시 서버가 1009로 닫고 스트림을 반환한다.

## 12. Etherscan 호환 `/api` 본문 상한 (보드의 후속 항목)

RED (상수만 두고 동작은 그대로):

```
--- FAIL: TestRequestBodyOverLimitIs413   expected: 413 actual: 200   (3 MiB 폼 본문이 처리됨)
    "Missing contract address" does not contain "exceeds the limit"
```

`TestRequestBodyUnderLimitIsServed`는 수정 전에도 통과한다(회귀 보호).
GREEN: `go test ./internal/api/etherscan` 통과.
한도는 2 MiB(JSON-RPC와 같은 값)다. 계획에 이 값이 없어 정했다. 표준 라이브러리의 폼 기본 한도는 10 MiB다.
`ServeHTTP`의 POST 경로에서 `MaxBytesReader`로 감싸고 초과하면 HTTP 413과 Etherscan 형식의 `NOTOK` 응답이다. 이 파일은 P0-3이 검증 핸들러를 고칠 수 있으므로 `ServeHTTP` 한 곳만 건드렸다.

## 13. 동시성 게이트 (race, count=200)

모두 GOMAXPROCS=1과 기본값 두 가지로 돌렸다. 새 시험도 함께 넣었다(`GetOrAdd`, charger, 필터 상한, `TestRateLimiter_Concurrent`).

| 대상 | GOMAXPROCS=1 | 기본 |
| --- | --- | --- |
| `internal/lru` (Concurrent, GetOrAdd) | ok 2.2s | ok 4.7s |
| `internal/api/middleware` (limiter 4개) | ok 218s | ok 142s |
| `pkg/api/jsonrpc` (필터 ID, 상한, 배치 2개) | ok 5.5s | ok 6.0s |
| `pkg/api` (스트림 2개) | ok 2.0s | 1차 FAIL, 수정 후 ok 2.0s |
| `internal/notifications` (`TestExpressionCacheIsBounded`) | ok 356s | 아래 참고 |

발견한 시험 결함: `TestStreamClosesOnOversizedClientFrame`이 기본 GOMAXPROCS에서 `write: broken pipe`로 실패했다.
서버가 64 KiB를 다 받기 전에 닫아 클라이언트 쓰기가 실패한 것이다. 서버 동작은 맞다. 쓰기 오류를 허용하고 읽기가 타임아웃이 아니라 종료로 끝나는지만 보게 고쳤다. 고친 뒤 두 설정 모두 200회 통과.

## 14. 마무리 검증

- `go build ./...`, `go vet ./...`: 통과.
- `GOTOOLCHAIN=go1.26.8 make lint`: 0 issues.
- `make test-ci-short`: EXIT=0.
- `make test-ci-postgres-short`: EXIT=0 (durable core smoke 11개 통과).
- 스키마 스냅샷, `TestFrontendDocuments`, `TestRESTMatchesFrontendQueries`, `TestMethodsStayServed`: 통과, 스냅샷 diff 없음.
- `go.mod`, `go.sum`: 변경 없음.
- `playground.go`는 `html/template`을 쓴다(31행). SEC-06 d는 계획대로 수정하지 않았다.
- race count=200 결과는 13장.

## 15. SEC 대응표

SEC-06 a: 2장. b: 3장. c: 4장. SEC-07 a: 5장. b: 6장. c: 7, 8장. SEC-10 a: 9장. b: 10장. c: 11장. 보드 후속 항목(`/api` 본문): 12장.

## 16. 하지 않은 것

- `docs/CONFIG.md`, `docs/FRONTEND_MIGRATION.md`에 상한과 오류 코드 기록(체크리스트의 문서 전용 커밋). 하지 않았다.
- 부하·성능 측정(보류 항목). 속도 제한기의 LRU 뮤텍스가 읽기 경로를 직렬화하는 영향은 측정하지 않았다.
- IPv6 /64 묶기, 필터 소유자 분리, `port.LogFilter.Limit`(계획 범위 밖).
- `eth_getFilterChanges` 경로의 행 상한(계획 범위 밖).

## 17. 리뷰 후 수정

리뷰(`review.md` 2장)가 B1, M1, M2를 반려했다. main(`2858a5b`)에 rebase했고 충돌은 없었다.

### B1 `toBlock` 0이 상한을 우회한다

- 원인: 포트 계약은 `ToBlock` 0을 "최신까지"로 읽는다. `getLogsBounded`는 0을 블록 0으로 읽어 범위 검사를 지나갔다.
- 시험 저장소 `rangeLogStore`도 계약대로 `ToBlock` 0을 최신으로 읽게 고쳤다. 이 때문에 앞선 시험이 놓쳤다.
- RED(수정 전 코드, 고친 저장소):

```
--- FAIL: TestGetLogsOpenEndedToBlockIsBounded
    toBlock_0x0, toBlock_earliest        Expected value not to be nil  (오류 없이 통과)
    from_0_to_0, from_earliest_to_0      Should be empty, but was [[0 0]]  (저장소를 읽었다)
    decimal_toBlock_zero                 Expected value not to be nil
--- FAIL: TestGetLogsGenesisBlockHashIsBounded    Should be empty, but was [[0 0]]
--- FAIL: TestGetLogsInvertedRangeIsRowBounded    (행 상한 없이 통과)
--- FAIL: TestGetFilterLogsOpenEndedToBlockIsBounded
    toBlock_0x0, toBlock_earliest        Expected value not to be nil
    from_0_to_0                          Should be empty, but was [[0 0]]
```

- 수정: `to == 0`이면 최신 높이로 바꾼 뒤 범위 검사를 한다. 첫 조각을 읽기 전에 검사하므로 m4도 닫힌다. 역순 범위도 행 상한을 지난다.
- GREEN: `go test ./pkg/api/jsonrpc` 통과.
- 남는 점(기존 동작): 제네시스 `blockHash`는 저장소에서 `[0, 최신]`로 읽히므로 제네시스 한 블록만의 로그가 아니다. 이제 10,000블록 이내 체인에서만 응답하고 그 밖은 -32060이다. 한 블록만 읽는 일은 포트에 블록 지정 조회가 필요해 이 작업에서 고치지 않았다.

### M1 0 이하 `limit`

- 원인: `clampPage`가 0과 음수를 1로 올렸다. 리졸버는 0 이하를 기본 페이지(`tokens`, `tokenHolders`는 전부)로 읽는다.
- RED:

```
--- FAIL: TestQueryCostNonPositiveLimitCostsTheDefaultPage   expected: 21 actual: 3 (pagination limit 0, -5, 변수) / actual: 2 (reorgs limit 0)
--- FAIL: TestHandlerRejectsZeroLimitAliasFlood              expected: "QUERY_TOO_COMPLEX" actual: ""
```

- 수정: 명시한 값이 0 이하이면 `defaultPageSize`로 계산한다(`explicitPage`).
- GREEN: `go test ./pkg/api/graphql` 통과.
- 남는 점: `tokens`, `tokenHolders`는 `limit` 0이 저장소에서 전부 읽기다. 비용은 기본 20행으로 잡는다. 지시대로 기본 페이지를 썼다. 리졸버에서 상한을 거는 일은 이 작업에서 하지 않았다.

### M2 `pageDefaults` 누락

- RED(`tokens`, `tokenHolders` 항목을 뺀 상태):

```
--- FAIL: TestPageDefaultsMatchResolvers          expected 4개 항목 / actual: reorgs, dynamicContractEvents 둘뿐
--- FAIL: TestQueryCostTokenListsUseTheirDefault  expected: 41 actual: 21 (tokens, tokenHolders)
```

- 근거: `parseTokenPagination`의 기본값 20(`resolvers_token.go`)을 `tokens`, `tokenHolders`가 쓴다.
- 수정: `tokenListDefaultLimit`, `reorgsDefaultLimit`, `dynamicContractEventsDefaultLimit` 상수를 리졸버와 `pageDefaults`가 함께 쓴다. `TestPageDefaultsMatchResolvers`가 `pageDefaults` 전체와 일반 기본값(`parsePaginationParams`, `parseTokenPagination`)을 대조한다.
- 한계: `reorgs`와 `dynamicContractEvents`는 기본값이 리졸버 안의 값이라 상수를 공유하는 것으로만 묶인다. 리졸버가 상수를 안 쓰게 바뀌면 시험이 못 잡는다.

### m6 문서

`docs/CONFIG.md`(상한 목록), `docs/API.md`(상한과 오류 코드 표), `docs/FRONTEND_MIGRATION.md`(클라이언트가 보는 것)를 썼다. m8: 10,000블록을 넘는 체인에서 `fromBlock` 없는 `eth_getLogs`는 실패하므로 범위를 지정해야 한다고 적었다.

### 이번에 하지 않은 것

M3(클라이언트별 필터 상한, 사용자 결정 필요), m1, m2, m3, m5, m7, m9.

### 리뷰 후 게이트

- `go build ./...`, `go vet ./...`: 통과. `make lint`: 0 issues(첫 실행의 staticcheck QF1008 2건은 시험 파일의 불필요한 필드 선택자라 고쳤다).
- `go test ./internal/lru/... ./internal/api/... ./pkg/api/... ./internal/notifications/...`: 통과. `pkg/app` 스냅샷 4개 통과.
- `make test-ci-short`: 1차 EXIT=2. `x/arc/ingress`만 `context deadline exceeded`로 실패했다(`TestMaintenance*`, 호스트 부하 시간 초과로 판단). 단독 재실행은 ok 31s. 루트 모듈이 실패해 make가 `execwire`와 `x/stablenet/executor` 단계를 건너뛰었으므로 두 모듈을 따로 돌려 통과를 확인했다. 전체를 한 번에 돌린 EXIT=0 결과는 없다.

## 18. 재검토(review-2) 후 수정

main으로 rebase했고 충돌은 없었다. 새 동시성 코드는 없다(필터 관리자, 제한기는 건드리지 않았다).

### R2-M1 토큰 목록과 `searchTokens`의 limit

- RED(수정 전):

```
--- FAIL: TestTokenListsClampTheLimit  tokens, tokenHolders 모두
    limit 0:       expected: 20  actual: 0
    limit -1:      expected: 20  actual: -1
    limit 1000000: expected: 100 actual: 1000000
--- FAIL: TestTokenListsIgnoreNegativeOffset
--- FAIL: TestSearchTokensClampsTheLimit  0 -> []int{0}, -3 -> []int{-3}, 1000000 -> []int{1000000} (기대 10, 10, 100)
```

- 수정: `limit > 0`일 때만 받고 `constants.DefaultMaxPaginationLimit`(100)으로 자른다. `offset`은 0 이상일 때만 받는다. `searchTokens`는 기본 `constants.DefaultPaginationLimit`(10). 새 리터럴은 없다.
- GREEN: `go test ./pkg/api/graphql` 통과. 기록하는 저장소(`tokenRecorder`)가 받은 `port.Page.Limit`을 본다.

### R2-M2 변수 기본값

- RED:

```
--- FAIL: TestQueryCostUsesVariableDefaults   expected: 701 actual: 71 (생략), 701 vs 71 (null), 51 vs 21 (스칼라 기본값 reorgs)
--- FAIL: TestHandlerRejectsVariableDefaultAliasFlood   expected: "QUERY_TOO_COMPLEX" actual: ""
```

- 수정: 연산마다 `VariableDefinitions`의 기본값(정수, 객체)을 요청이 보내지 않았거나 null인 변수에 채운다(요청의 맵은 바꾸지 않는다). 기본값이 연산마다 다르므로 fragment 메모를 연산마다 비운다.

### R2-m2, R2-m1 로그 조회

- RED:

```
--- FAIL: TestGetLogsGenesisBlockHashReturnsNothing   Expected nil, but got -32060 (최신 높이 50,000 목)
--- FAIL: TestGetLogsBlockHashKeepsOnlyThatBlock      포크 블록 로그가 섞여 나옴
--- FAIL: TestGetLogsInvertedRangeReadsNothing        읽은 범위 [[32 16]], [[50001 0]]
--- FAIL: TestGetLogsEmptyChainReadsNothing           읽은 범위 [[0 0]]
```

- 수정: 블록 번호가 0이면 빈 목록(제네시스에는 로그가 없다). 결과를 요청한 `blockHash`의 로그만 남긴다. 최신 높이를 한 번 정한 뒤 `to == 0`(색인된 블록이 없다)이거나 `from > to`이면 저장소를 읽지 않고 빈 결과다. 역순 범위를 빈 결과로 바꾼 것은 동작 변경이다. 실제 저장소는 이전에 오류(-32603)를 냈다.
- 기존 `TestGetLogsInvertedRangeIsRowBounded`는 실서버에 없는 경로를 시험했으므로 지웠다. 행 상한은 `TestGetLogsRejectsRowsOverLimit`이 계속 본다.
- 가정(확인 안 함): 저장소가 돌려주는 로그의 `BlockHash`가 채워져 있다. 비어 있으면 `blockHash` 조회가 빈 결과가 된다.

### R2-m3 시험 강화

`TestPageDefaultsMatchResolvers`를 고쳤다. 스키마 `Query`의 페이지 필드 전부가 `pageFields` 표에 있어야 하고(없으면 실패), `tokens`·`tokenHolders`·`searchTokens`·`reorgs`는 기록 저장소로 limit 생략과 limit 0을 실행해 받은 `Page.Limit`을 `defaultPageSize`와 비교한다. 시험 쪽 nit(`tokenHolders`의 `tokenAddress` 인자, `holder` 필드)도 고쳤다.
변이 RED(임시로 고치고 되돌림): `resolveReorgs`의 기본값을 50으로 바꾸면 `expected: 20 actual: 50`, 표에서 `topMiners`를 빼면 `page field "topMiners" is not in pageFields`.
한계: `dynamicContractEvents`는 서비스 구성이 무거워 상수 공유만 확인한다. 나머지 `generic` 필드는 `parsePaginationParams` 기본값 하나와 스키마 정의로 확인하고 필드별 관측은 하지 않았다. 확장(dex 등) 필드는 이 시험 스키마에 없다.

### 후속으로 남김

- R2-m4: 속도 제한기의 IPv6 /64 묶기(키 의미가 바뀌는 계약 변경).
- 첫 검토 M3: 클라이언트별 필터 상한. 결정됨(D15, 2026-12-18). V2-P0-7에서 구현한다.
- `eth_getFilterChanges` 범위·행 상한(첫 검토 m5).

## 19. 3차 검토(review-3) 후 수정

### R3-M1 문자열 숫자 변수

- RED(수정 전):

```
--- FAIL: TestQueryCostReadsNumbersLikeTheExecutor
    reorgs limit:         "100", "1e2" expected 101 actual 21; "1000" expected 1001 actual 21
    searchTokens limit:   "100", "1e2" expected 101 actual 11; "1000" expected 1001 actual 11
    tokens pagination:    "100", "1e2" expected 201 actual 41; "1000" expected 2001 actual 41
    transactions pagination 같은 모양
--- FAIL: TestQueryCostReadsStringDefaultInObject, TestHandlerRejectsStringLimitAliasFlood
```

- 수정: `number`가 `graphql.Int.ParseValue`로 실행기와 같게 읽고 `maxListMultiplier`로 자른다(`json.Number`는 문자열로 바꿔 넘긴다). 변수 기본값 리터럴의 문자열도 같은 경로로 읽는다.
- 실행기가 거절하는 값(" 100" 같은 공백 포함 문자열)은 읽지 않는다. 그 요청은 실행되지 않는다.
- GREEN: `go test ./pkg/api/graphql` 통과.

### R3-m1 역순 범위

- RED:

```
--- FAIL: TestGetLogsInvertedRangeIsAnError   Expected value not to be nil. (from after to, from above latest)
--- FAIL: TestNewFilterInvertedRangeIsAnError Expected value not to be nil.
```

- 수정: 해석한 범위가 `from > to`이면 저장소를 읽지 않고 `-32000`, `"invalid block range params"`(`InvalidBlockRange`, 값은 `FilterNotFound`와 같다). `eth_newFilter`는 `fromBlock`과 `toBlock`을 둘 다 주고 `toBlock`이 0이 아닐 때 역순이면 같은 오류로 거절한다. 색인된 블록이 없으면(`to == 0`) 빈 결과를 유지한다.
- 이전 라운드 문서의 "빈 결과" 서술을 모두 바꿨다.

### R3-n1 generic 필드 관측

- `topMiners`, `topAddressesByGasUsed`, `topAddressesByTxCount`, `recentSetCodeTransactions`, `search`, `blocksByTimeRange`, `balanceHistory`를 기록 저장소로 limit 생략과 limit 0에서 관측한다. 나머지 `generic` 필드는 같은 `parsePaginationParams`를 쓴다는 것에 기댄다(필드별 관측은 하지 않았다).
- 변이 RED(임시로 `resolveTopMiners`의 기본값을 50으로 바꾸고 되돌림):

```
--- FAIL: TestPageDefaultsMatchResolvers/topMiners   expected: 10 actual: 50  (limit 생략, limit 0 둘 다)
```

- `Subscription` 페이지 필드(`newPendingTransactions`)는 "구독이라 limit이 라이브 스트림 상한이고 저장소 페이지가 아니다"는 이유와 함께 `notApplicable` 표에 명시했다. 새 구독 페이지 필드가 생기면 시험이 실패한다.
- 발견(고치지 않음): `search`의 limit은 100 상한이 없다(`resolvers_search.go`).

### R3-n2 문서

`executionCalls`는 기본 50행이지만 비용은 최소 128행이라고 썼다. "연산마다" 프래그먼트 계산, `searchTokens`에는 `after`, `offset`이 없다는 점을 고쳤다.

### 후속으로 남김

- R3-M2: 인트로스펙션 별칭 증폭(기존 결함). 리스트 필드에 스키마 타입 수 배수를 매기거나 `__schema` 한 번만 허용하는 방법이 후보다.
- R3-M3: `offset` 상한. 사용자 결정(D16)을 기다린다.
- 앞선 후속: R2-m4(IPv6 /64), 첫 검토 M3(클라이언트별 필터 상한, 결정됨 D15 → V2-P0-7), `eth_getFilterChanges` 범위 상한.
- (처리됨) `search`의 limit 상한 없음: `fix: clamp search result limit`로 100에서 자른다. RED: `TestSearchClampsTheLimit/1000000 expected: []int{100} actual: []int{1000000}`. 0 이하는 기본 10이다. 다른 경로 `internal/api/indexing/search.go`는 limit을 1~256으로 이미 검사한다. JSON-RPC, REST에는 `search` 경로가 없다.
