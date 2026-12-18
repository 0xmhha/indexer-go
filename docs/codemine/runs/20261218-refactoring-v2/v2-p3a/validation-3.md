# V2-P3A 검증 (P3A-3 Coordinator 추출)

검증 대상은 브랜치 `refactor/postgres-store-p3a-3`의 HEAD `bdf7c543`이다. 기준은 `e2d565e`다. Go, make, git, Docker 명령은 모두 샌드박스 밖에서 실행했다. 로컬 Go는 `go1.26.12`이고, lint만 `GOTOOLCHAIN=go1.26.8`로 돌렸다. PostgreSQL 테스트는 `scripts/test-postgres.sh`가 만들고 지우는 일회용 컨테이너에서 돌렸다. 로컬에 있던 `postgres:16-alpine` 이미지를 썼고 내려받지 않았다.

## 1. 결과 표

| 명령 | 결과 |
| --- | --- |
| `go build ./...` | 통과 |
| `go vet ./...` | 통과 |
| `GOTOOLCHAIN=go1.26.8 make lint` | `0 issues.` (재시도 없이 한 번에) |
| `go test -count=1 ./pkg/storage/...` | ok. `pkg/storage` 193초, `pkg/storage/postgres` 0.6초(PostgreSQL 없이 대부분 Skip) |
| `go test -count=1 ./pkg/app -run 'TestGolden\|TestNativeBalances\|TestSchemaSnapshot' -v` (Pebble) | ok 12초. PASS 7: `TestSchemaSnapshot`, `TestNativeBalancesMatchChainEVM`, `TestNativeBalancesMatchChainStableNet`, `TestNativeBalancesSurviveNodeErrors`, `TestGoldenKeyspace`, `TestGoldenKeyspaceStableNet`, `TestGoldenKeysHaveRegisteredOwners` |
| `./scripts/test-postgres.sh ./pkg/app -run 'TestPostgresMatchesPebble\|TestGolden' -timeout=30m -v` | ok 3초. `TestPostgresMatchesPebble` PASS(evm 702건, stablenet 575건 비교). 골든 3개는 SKIP(아래 2장) |
| `./scripts/test-postgres.sh ./pkg/storage/postgres/... -timeout=45m -v` | ok 303초. 최상위 PASS 170, FAIL 0, SKIP 1(`TestMeasureReservedReaderWake`). 하위 테스트 FAIL 0, SKIP 0 |
| `GOMAXPROCS=1 ./scripts/test-postgres.sh ./pkg/storage/postgres -race -count=20 -run '^(TestReservedQueryIOCancellation\|TestExecutionReadSnapshotReservedSlotParallelCancelAndRewind\|TestGenesisLookup)$'` | ok 110초. `DATA RACE` 0건. 테스트별 횟수는 `-v` 없이 돌려 세지 않았다 |
| `git merge-tree --write-tree HEAD origin/main`(`d844dd7`) | 충돌 없음. 트리 `34af345c` |
| 병합 트리에서 `go build ./...`, `go vet ./pkg/storage/... ./pkg/app/...`, AST·reflect 게이트 3개 | 통과 |

## 2. Skip

- `TestMeasureReservedReaderWake`는 측정용이라 기본으로 건너뛴다. 지난 검증(validation.md)의 Skip과 같다.
- `TestGoldenKeyspace`, `TestGoldenKeyspaceStableNet`, `TestGoldenKeysHaveRegisteredOwners`는 PostgreSQL 실행에서 `pebbleOnly`로 건너뛴다(`pkg/app/testdb_test.go:51`). 같은 세 개는 Pebble 실행에서 통과했다.
- Skip은 통과로 세지 않았다.
- 최상위 PASS 170은 지난 검증의 169에 이번에 더한 `TestRepositoriesDoNotTouchPool` 하나를 더한 값이다.

## 3. 돌연변이

운영 코드를 잠시 바꾸고 테스트가 실패하는지 보았다. 끝날 때마다 `git checkout`으로 되돌렸고 마지막 `git status`는 깨끗했다.

| 돌연변이 | 실행 | 결과 |
| --- | --- | --- |
| A. `store.go:200` `tx.owner == s` → `tx.owner == nil` | PG, `-run '^(TestQueuedWritesReadTheirOwn\|TestQueuedWriteErrorsFailTheCommit)$'` | FAIL. 1200초에 `panic: test timed out after 20m0s` |
| B. `exec_raw_deletion.go:152` `scope.owner != s.Pool4Coordinator` → `==` | PG, `-run '^TestExecutionRawDeletion'` | FAIL 3, PASS 3. 실패: `...CommitsAuthorizationBeforeCallbackAndRequiresExactCompletion`, `...CoversSplitSegmentsAndBoundsCompletion`, `...RealFilesRecoverOnlyExactDurableReceipt` |
| C. `exec_read.go:30` `v.owner == s` → `v.owner == nil` | PG, `-run '^TestExecutionReadSnapshot'` | FAIL 1, PASS 4. 실패: `TestExecutionReadSnapshotUsesReservedFourthSlotAndRejectsWrites` |
| D. `dex.go` 끝에 `func (s *Store) reviewProbe() { _ = s.pool }` 추가 | `go test -run '^TestRepositoriesDoNotTouchPool$'` | FAIL. `+ "dex.go": 1` |
| E. 같은 탐침을 `query_reader.go` 끝에 추가 | 같은 명령 | **ok.** 파일 통째 제외라서 잡지 못한다(review-3.md 5.2) |
| F. `ClearChainData`, `PrefetchBalances`의 수신자를 `*Pool4Coordinator`로 | `go vet ./pkg/storage/postgres/` | 컴파일된다(review-3.md 6장) |
| G. `describeToken`의 수신자를 `*Pool4Coordinator`로 | `go build ./pkg/storage/postgres/` | 컴파일 실패. `*Pool4Coordinator does not implement history.TokenMetadataStore` |

A~C의 컨테이너와 볼륨은 스크립트의 정리 단계가 지웠다. 끝난 뒤 `docker ps -a --filter name=indexer-test-postgres`와 라벨 `com.0xmhha.indexer.test=postgres`의 볼륨 목록이 비어 있었다.

## 4. 이동 확인 방법

기준과 HEAD의 `pkg/storage/postgres`를 `git archive`로 풀었다. 파일마다 `gofmt -r 'a.Pool4Coordinator -> a'`를 적용하고 `*Pool4Coordinator`를 `*Store`로 바꾼 뒤 `diff -r`했다. 남은 차이는 `store.go`의 구조체 분리와 `newStore`, `assembly.go`의 줄 접기뿐이다. 메서드 이름 중복은 `func (s *Pool4Coordinator)`와 `func (… *Store)`의 이름 목록을 `comm -12`로 비교했다. 0건이다.

## 5. 돌리지 않은 것

- 패키지 전체 `-race`(`go test -race ./pkg/storage/postgres/...`)는 돌리지 않았다. 대상 세 테스트의 `-race -count=20`만 돌렸다. 구현자는 같은 세 테스트를 `-count=200`으로 두 번 돌렸다고 기록했다(`progress-3.md`). 그 기록은 다시 재현하지 않았다.
- `make test-ci-postgres-short`, `make test-ci-short`는 돌리지 않았다. 변경이 `pkg/storage/postgres` 안의 수신자와 필드 위치뿐이고, 같은 패키지의 PG 스위트 전체와 `TestPostgresMatchesPebble`을 돌렸다.
- 두 Store가 한 컨텍스트를 나누는 경우(owner 검사를 빼는 돌연변이)는 돌리지 않았다. 그런 테스트가 없다.
