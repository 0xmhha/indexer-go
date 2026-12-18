# V2-P0-4 재검증 (리뷰 후 수정)

검증한 커밋은 `fix/api-dos-guards`의 `783323f`다. 로컬 main `b29b71f` 위로 리베이스했고 충돌은 없었다.
로컬 Go는 `go1.26.12`다. lint만 `GOTOOLCHAIN=go1.26.8`로 돌렸다.
공유 호스트라 Go 명령은 샌드박스 밖에서 돌렸다. 로그는 `$TMPDIR/v2-p0-4-review2-<이름>.log`에 남겼다.
지시대로 `make test-ci-short`는 돌리지 않았다.

## 1. 실행 결과

| 명령 | 결과 |
| --- | --- |
| `go build ./...` | 통과 |
| `go vet ./...` | 통과 |
| `GOTOOLCHAIN=go1.26.8 make lint` | 통과, `0 issues.` (첫 실행에 통과, 재시도 없음) |
| `go test -count=1 ./internal/lru/... ./internal/api/... ./pkg/api/... ./internal/notifications/...` | 통과, ok 10개, 실패 0, 시험 파일 없는 패키지 2개 |
| `go test -count=1 ./pkg/app -run '^(TestSchemaSnapshot\|TestMethodsStayServed\|TestFrontendDocuments)$' -v` | 통과, 3개 PASS |
| `git merge-tree --write-tree fix/api-scopes-and-ssrf HEAD` | 충돌 1건(`pkg/api/jsonrpc/types.go`), 자동 병합 3건. `review-2.md` 6장 |
| `git merge-tree --write-tree 5bc0e5d HEAD` (검토 중 앞선 main) | 충돌 없음 |

시험 뒤 `git status`가 깨끗했다. 스냅샷 파일 diff는 없다.

## 2. race 반복

이 브랜치가 더한 시험 가운데 동시성 코드(LRU, 제한기, CEL 캐시, 필터 관리자)를 거치는 것만 `-run`으로 골랐다.
각 묶음을 `GOMAXPROCS=1`과 기본 GOMAXPROCS로 `-race -count=200` 한 번씩 돌렸다. 8회 모두 통과했다.

| 묶음 | 대상 시험 | `GOMAXPROCS=1` | 기본 |
| --- | --- | --- | --- |
| `internal/lru` | `TestNewRejectsNonPositiveCapacity`, `TestCacheEvictsLeastRecentlyUsed`, `TestCacheAddReplacesValue`, `TestCacheNeverExceedsCapacity`, `TestCacheConcurrentAccess`, `TestCacheRemoveOldestWhile`, `TestCacheGetOrAddKeepsFirstValue` | ok 3.9s | ok 3.2s |
| `internal/api/middleware` | `TestLimiterMapIsBounded`, `TestLimiterKeepsRecentAddresses`, `TestRateLimitInstallsChargerForTheClient`, `TestChargeFromWithoutLimiterAlwaysAllows`, `TestRateLimiter_Concurrent` | ok 167.4s | ok 122.5s |
| `internal/notifications` | `TestExpressionCacheIsBounded`, `TestExpressionCacheReusesCompiledProgram` | ok 352.6s | ok 307.2s |
| `pkg/api/jsonrpc` | `TestFilterIDsDoNotCollideBeyond256`, `TestFilterIDCollisionRetriesOnce`, `TestFilterCapRejectsExcess`, `TestEthNewFilterAtCapReturnsLimitExceeded` | ok 6.0s | ok 6.0s |

리뷰 후 수정(B1, M1, M2)은 동시성 코드를 바꾸지 않았다. 위 반복은 브랜치 전체의 새 동시성 시험을 다시 확인한 것이다.

## 3. 임시 시험

`review-2.md`의 근거다. 시험 파일은 패키지 안에 임시로 만들어 돌린 뒤 지웠다. 커밋하지 않았다.
모두 프로세스 안에서 돌았다(`HandleMethodDirect`, `QueryCostForSchema`, `httptest.NewRecorder`). 네트워크 연결은 하지 않았다.

- `pkg/api/jsonrpc`: 포트 계약을 따르는 `rangeLogStore`, 최신 높이 50,000.
  - `latest`, `pending`, 필드 생략, 숫자·문자열 0, 숫자 -1: 모두 `-32060`, 저장소 읽기 0회.
  - 제네시스 `blockHash`: 최신 500이면 501행(블록 0~500), 최신 50,000이면 `-32060`.
  - 헤드 경합: 높이 9,000 → 60,000이면 9,001행만 읽었다. 높이 0 → 50,000, 16 → 50,000이면 저장소가 열린 범위를 읽은 뒤 `-32060`이었다.
- `pkg/api/graphql`:
  - 변수 기본값 `$p: PaginationInput = {limit: 100}`, `transactions` 별칭 100개: 변수를 안 보내면 비용 7,100, 같은 값을 보내면 70,100.
  - `$l: Int = 1000`의 `reorgs` 별칭 50개: 비용 1,050.
  - `blocks` 변수 `limit` 0, -5, -1e300, `"0"`, null: 모두 비용 21.
  - `tokens(limit: 0)`과 `tokenHolders(limit: -1)`: 41. `searchTokens(limit: 0)`: 11.

## 4. 검증하지 않은 범위

- PostgreSQL 실제 저장소로 R2-M1과 B1을 재현하지 않았다.
- R2-M1의 전체 읽기는 저장소 코드로만 확인했다. 큰 보유자 집합으로 시간과 메모리를 재지 않았다.
- P0-3과 병합한 트리는 빌드하지 않았다.
- `make test-ci-short`, PostgreSQL 시험, 부하 측정은 돌리지 않았다.
