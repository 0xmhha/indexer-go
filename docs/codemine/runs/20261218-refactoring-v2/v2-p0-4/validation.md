# V2-P0-4 검증

검증한 커밋은 main `cc32c9d` 위로 리베이스한 `fix/api-dos-guards`의 `139ddc3`이다(검토 문서 커밋 전).
로컬 Go는 `go1.26.12`다. lint만 `GOTOOLCHAIN=go1.26.8`로 돌렸다.
공유 호스트라 Go 명령은 샌드박스 밖에서 돌렸다(샌드박스 안에서는 Go 캐시에 쓸 수 없다). 로그는 `$TMPDIR/v2-p0-4-review-<이름>.log`에 남겼다.

## 1. 실행 결과

| 명령 | 결과 |
| --- | --- |
| `go build ./...` | 통과 |
| `go vet ./...` | 통과 |
| `GOTOOLCHAIN=go1.26.8 make lint` | 통과, `0 issues.` |
| `go test -count=1 ./internal/lru/... ./internal/api/... ./pkg/api/... ./internal/notifications/...` | 통과, 패키지 10개 ok, 실패 0 |
| `go test -count=1 ./pkg/app -run '^(TestSchemaSnapshot\|TestMethodsStayServed\|TestFrontendDocuments\|TestRESTMatchesFrontendQueries)$' -v` | 통과, 4개 PASS |
| `make test-ci-short` | 1차 `EXIT=2`: 루트 모듈 ok 107개, FAIL 1개(`x/arc/ingress`). 아래 1.1 |
| `go test -short -count=1 -timeout=10m ./x/arc/ingress` (재실행 1회) | 통과, ok 166.9s |
| `cd execwire && go test -short -count=1 -timeout=5m ./...` | 통과, ok 8개 |
| `cd x/stablenet/executor && go test -short -count=1 -timeout=5m ./...` | 통과, ok 6개 |
| `betterleaks git . --log-opts="main..HEAD"` | 통과, `no leaks found` |

시험 뒤 `git status`가 깨끗했다. `pkg/app/testdata`, `go.mod`, `go.sum`의 main 대비 diff는 0줄이다. 스냅샷 diff는 없다.

### 1.1 `make test-ci-short` 실패 처리

- 실패한 시험은 `TestMaintenanceRecoversEachDurableBoundaryWithoutRestartingRaw/cow_effects`(`x/arc/ingress/maintenance_test.go:193`)다.
  기대한 오류 대신 `arc native verify: context deadline exceeded`가 나왔다. 호스트를 에이전트 약 12개가 함께 쓰는 중이었다.
- `go list -deps -test ./x/arc/ingress`의 저장소 패키지 48개 중에 이 브랜치가 바꾼 패키지(`internal/lru`, `internal/api/...`, `internal/notifications`, `pkg/api/...`)는 없다.
- 같은 패키지만 한 번 다시 돌렸고 통과했다. 이 브랜치와 무관한 부하성 타임아웃으로 본다(사실 기반 의견: 의존 그래프에 변경 패키지가 없고 재실행이 통과).
- 루트 모듈이 실패해 `make`가 멈췄으므로 남은 두 단계(`execwire`, `x/stablenet/executor`)는 같은 명령을 따로 돌렸다. 둘 다 통과했다.
- `make test-ci-short` 전체를 다시 한 번에 통과시키지는 않았다.

## 2. RED → GREEN 증거

수정 코드를 일부러 되돌려 새 시험이 실패하는지 봤다. 확인 뒤 `git checkout`으로 되돌렸고 `git diff`가 빈 것을 확인했다.

| 가드 | 되돌린 곳 | RED | GREEN(현재 코드) |
| --- | --- | --- | --- |
| fragment 메모 | `limits.go:151-154` | `TestQueryCostFragmentDAGIsLinear` 50ms 초과, `TestHandlerRejectsFragmentBombQuickly` 200ms 초과 | 통과 |
| `/graphql` 본문 | `request.go:28-30` | `TestRequestBodyOverLimitIs413`, `TestRequestBodyLimitAppliesWithoutComplexityLimits`: 413 기대, 200 | 통과 |
| 배치 차감 | `server.go:135` 인자를 0으로 | `TestBatchChargesPerItem`: 429 기대, 200 | 통과 |
| `eth_getLogs` 상한 | `getLogsBounded` 대신 `readLogs` | `TestGetLogsRejectsRangeOverLimit`: 오류 없음, `TestGetLogsChunkedResultEqualsSingleCall`: 한 번에 읽음 | 통과 |
| 스트림 읽기 한도 | `subscription_stream.go:98` 삭제 | `TestStreamClosesOnOversizedClientFrame`: 5초 i/o timeout | 통과 |

## 3. race 표본

| 명령 | 결과 |
| --- | --- |
| `GOMAXPROCS=1 go test -race -count=50 -run '^(TestCacheConcurrentAccess\|TestCacheGetOrAddKeepsFirstValue\|TestCacheRemoveOldestWhile)$' ./internal/lru` | ok 1.6s |
| `GOMAXPROCS=1 go test -race -count=50 -run '^(TestRateLimiter_Concurrent\|TestLimiterMapIsBounded\|TestLimiterKeepsRecentAddresses\|TestRateLimitInstallsChargerForTheClient\|TestRateLimiter_Cleanup)$' ./internal/api/middleware` | ok 34.8s |

구현자의 `-count=200` 전체 결과(`progress.md` 13장)는 다시 돌리지 않았다. 위 두 표본만 확인했다.

## 4. 임시 우회 시험

검토 문서 B1과 M1의 근거다. 시험 파일은 패키지 안에 임시로 만들어 돌린 뒤 지웠다. 커밋하지 않았다.

- `pkg/api/jsonrpc`: 포트 계약(`ToBlock 0` = 최신)을 따르는 목 저장소, 최신 높이 50,000.
  `toBlock 0x0`과 `"earliest"`가 50,000행을 오류 없이 돌려줬다. `eth_getFilterLogs`도 같았다.
- `pkg/api/graphql`: `pagination: {limit: 0}`이 붙은 별칭 100개 쿼리의 비용이 800이었다. 기본 한계 5000에서 HTTP 200으로 실행됐다.
- `pkg/api/graphql`: 순환 fragment 뒤에 30단 폭탄을 붙인 문서의 비용은 1이었다. 하지만 검증에서 278µs 만에 거절됐다.

## 5. 검증하지 않은 범위

- PostgreSQL 실제 저장소로 B1을 재현하지 않았다. `make test-ci-postgres-short`도 돌리지 않았다(이번 지시 범위 밖).
- 부하, 메모리 측정은 하지 않았다(보류 항목).
- P0-3 브랜치와 실제 병합은 해 보지 않았다. 겹치는 줄은 검토 문서 5장에 적었다.
