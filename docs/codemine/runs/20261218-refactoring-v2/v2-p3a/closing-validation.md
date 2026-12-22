# V2-P3A 마감 검증

## 1. 결론

- 검증서 §3 Phase 3A 행의 항목 8개 중 7개를 충족한다. 미충족은 1개다.
- 미충족은 `TestPool4NonStarvationUnderQueryEngine`이다. 이 테스트는 저장소에 없다. `pkg/query`가 있어야 쓸 수 있어서 계획 §9가 Phase 3B로 넘겼다. 이 판정은 그 결정을 바꾸지 않는다.
- 게이트는 모두 통과했다. 실패는 0건이다. 재실행도 0건이다.
- 계획 §10의 완료 정의 7개 중 6개를 충족한다. 미충족 하나는 문서다. 단계 4~13에는 `progress-N.md`만 있고 `review-N.md`와 `validation-N.md`가 없다(6절).
- 체크리스트 `P3A-0`~`P3A-2`의 25개 칸이 비어 있었다. 증거가 있는 24개를 채웠다. 한 칸은 근거 기록이 없어 비워 뒀다(7절).
- 확인하지 못한 것은 8절에 이유와 함께 적었다.

---

## 2. 기준

- 기준 main은 `8e541c6c`(#329)다. 브랜치 `docs/v2-p3a-closing-validation`을 여기서 만들었다. 3절의 게이트는 이 커밋에서 돌렸다.
- Phase 3A는 `5bc0e5db`(#284)부터 `e06b2506`(#323)까지다. 그 뒤 #327이 `Store`에 `SetKnownTokens`를 더했다. 이것은 Phase 2의 변경이다.
- 로컬 Go는 `go1.26.12 darwin/arm64`다. lint만 `GOTOOLCHAIN=go1.26.8`로 돌렸다.
- 이 PR은 문서만 바꾼다. 운영 코드, 테스트, 골든, `go.mod`는 고치지 않았다.
- 네트워크는 쓰지 않았다. 노드와 외부 RPC도 쓰지 않았다. PostgreSQL은 `scripts/test-postgres.sh`가 만든 일회용 컨테이너(`postgres:16-alpine`, `fsync=on`)였다.
- 시간은 벽시계 초다. 호스트는 다른 에이전트와 함께 썼다.
- 단계별 검증서가 이미 증명한 항목(`validation.md`의 RED 재현, `validation-3.md`)은 다시 돌리지 않고 인용했다.

---

## 3. 마감 게이트 실행 결과

| 명령 | 종료 코드 | 시간 | 결과 |
| --- | --- | --- | --- |
| `go build ./...` | 0 | 14초 | 출력 없음 |
| `go vet ./...` | 0 | 4초 | 출력 없음 |
| `GOTOOLCHAIN=go1.26.8 make lint` | 0 | 13초 | `0 issues.` |
| `make check-ast` | 0 | 3초 | `154 packages, 75 in a context, 675 import edges: 0 new violations, 0 baseline entries gone` |
| `make test-ci-short` | 0(로그로 확인) | 314초 | 패키지 `ok` 127개, `FAIL` 0개, 테스트 파일 없음 45개 |
| `make test-ci-postgres-short` | 0 | 11초 | `durable core smoke: 11 actual named passes; no skipped cases` |
| `scripts/test-postgres.sh ./pkg/storage/postgres/... -timeout=60m -v` | 0 | 177초 | 최상위 PASS 172, 하위 PASS 456, FAIL 0, SKIP 1 |
| 같은 명령에 `-race` | 0 | 184초 | 최상위 PASS 172, 하위 PASS 456, FAIL 0, SKIP 1. 데이터 레이스 보고 없음 |
| `scripts/test-postgres.sh ./pkg/app -run '^TestPostgresMatchesPebble$' -timeout=30m -v` | 0 | 8초 | `evm`, `stablenet` 하위 테스트 모두 PASS |
| `make test-postgres` | 0 | 492초 | `pkg/storage/postgres` ok 199초, `pkg/app` ok 486초, `pkg/api` ok 2초, `x/stablenet/bundle` ok 5초 |
| `make test-examples` | 0 | 14초 | `examples/chainprofile`, `examples/receipts` 모두 `ok` |
| `go test -count=1 -v -run '^(TestGoldenKeyspace\|TestGoldenKeyspaceStableNet\|TestGoldenKeysHaveRegisteredOwners)$' ./pkg/app` | 0 | 1초 | 3개 PASS. `-update` 없음 |
| 파사드 게이트 4종(`go test -count=1 -v -run`, PG 없이) | 0 | 2초 | 아래 목록 |

- SKIP 1건은 `TestMeasureReservedReaderWake`다. 측정용이라 기본으로 건너뛴다. `progress.md`의 기준 Skip과 같다. 통과로 세지 않았다.
- `make test-ci-short`는 아래 이유로 종료 코드를 로그에서 읽었다. 이 게이트를 돌리던 중에 뒤 명령을 묶은 실행 스크립트를 고쳐야 했다. 스크립트 셸만 PID로 멈추고 `make`는 두었다. `make`는 혼자 끝났고 로그에 `make: ***`와 `FAIL`이 없으며 `ok` 127개가 있다. 시간은 로그 시작과 끝 시각의 차다.
- 일반 실행과 `-race` 실행의 통과 하위 테스트 이름 집합이 같다(`diff` 결과 없음).
- PG가 없으면 이 패키지의 대부분 테스트는 `t.Skip`된다. `make test-ci-short`의 `pkg/storage/postgres` 0.7초 `ok`가 그 경우다. PG 판정에 쓰지 않았다.
- `TestPortContracts`는 23개 계약을 모두 돈다(PASS 하위 382개, FAIL 0). 계약 이름은 `BlockReaderWriter`, `Reader`, `Writer`, `BlockTransactor`, `Logs`, `ABI`, `Search`, `ContractVerification`, `TokenMetadata`, `Historical`, `BalanceRecordChecker`, `AddressIndex`, `TokenHolderIndex`, `SetCodeIndex`, `UserOpIndex`, `ModuleIndex`, `Dex`, `Aggregates`, `Records`, `Orphans`, `Outbox`, `FeatureState`, `KV`이다.
- 파사드 게이트 4종은 `TestStoreIsFacadeOnly`, `TestRepositoriesDoNotTouchPool`, `TestStoreMethodSetUnchanged`, `TestOnlyOnePoolIsCreated`다. 모두 `PASS`다. PG 전체 실행에서도 같은 결과였다.
- 실행 뒤 `docker ps -a --filter name=indexer-test-postgres`와 `docker volume ls --filter label=com.0xmhha.indexer.test=postgres`가 모두 비어 있었다. 남은 컨테이너와 볼륨은 없다.
- `x/arc/ingress`의 알려진 호스트 부하 flake(`TestMaintenanceRecoversEachDurableBoundaryWithoutRestartingRaw`)는 이번에 나타나지 않았다.
- `go.mod`와 `go.sum`: `git diff --stat 218e2014 HEAD -- go.mod go.sum`이 0줄이다. `218e2014`는 #284의 부모다. Phase 3A가 시작한 뒤 새 모듈은 없다.

---

## 4. 단계 대조: 계획과 머지

기준은 `plan.md` §7의 표와 `checklist.md`다. PR과 커밋은 `git log`로 찾았다.

| 단계 | 계획 | PR | 커밋 | 판정 |
| --- | --- | --- | --- | --- |
| P3A-0~2 | 증명 도구, 배치 조회, `queueExec` | #284 | `5bc0e5db` | 머지. 계획대로 한 PR이다 |
| P3A-3 | `Pool4Coordinator` 추출 | #301 | `04a12859` | 머지 |
| P3A-4 | `DexAggRepo` | #304 | `402ede5a` | 머지 |
| P3A-5 | `KVRepo`, `CaptureRepo` | #306 | `1a9004bd` | 머지 |
| P3A-6 | `AARepo`, `ContractRepo` | #310 | `c5168e92` | 머지 |
| P3A-7 | `TokenRepo`, `AddressRepo` | #312 | `74cf7283` | 머지 |
| P3A-8 | `TxReceiptLogRepo`, `BlockRepo` | #313 | `01f5ba49` | 머지 |
| P3A-9 | `ReorgRepo`, `OutboxRepo` | #315 | `fd7d8a4a` | 머지 |
| P3A-10 | `ExecutionRepo` 1/3 | #317 | `9a233c3e` | 머지 |
| P3A-11 | `ExecutionRepo` 2/3 | #319 | `fbc23645` | 머지 |
| P3A-12 | `ExecutionRepo` 3/3 | #321 | `55ca71a1` | 머지 |
| P3A-13 | 퍼사드 정리 | #323 | `e06b2506` | 머지 |

- 계획과 다른 점은 순서다. 계획 §7은 P3A-4 이후를 서로 독립이라고 했다. 실제로는 번호 순서대로 머지됐다. 순서를 바꾼 단계는 없다.
- `git show --stat`으로 열두 PR을 하나씩 봤다. `pkg/execution`, `pkg/fetch`, `execwire`, `x`, `pkg/core/port`, `pkg/app/testdata`를 건드린 PR은 0개다.
- 열두 PR 중 `testdata` 아래 파일을 바꾼 것은 #284 하나다. `pkg/storage/postgres/testdata/store-methods.txt`를 새로 만들었다(259줄). 골든과 스냅샷 파일을 바꾼 PR은 없다.
- 현재 `Store`는 본문 있는 메서드가 0개다. 임베딩은 `Pool4Coordinator`와 저장소 12개다(`store.go:59-72`). 비테스트 파일에서 센 메서드 수는 아래와 같다.

| 타입 | 전체 | 공개 |
| --- | --- | --- |
| `Pool4Coordinator` | 26 | 11 |
| `DexAggRepo` | 27 | 26 |
| `KVRepo` | 9 | 9 |
| `CaptureRepo` | 10 | 8 |
| `AARepo` | 52 | 49 |
| `ContractRepo` | 13 | 13 |
| `TokenRepo` | 15 | 14 |
| `AddressRepo` | 44 | 41 |
| `BlockRepo` | 11 | 10 |
| `TxReceiptLogRepo` | 17 | 16 |
| `ReorgRepo` | 10 | 8 |
| `OutboxRepo` | 6 | 6 |
| `ExecutionRepo` | 67 | 49 |
| 합계 | 307 | 260 |

- `testdata/store-methods.txt`는 지금 260줄이다. P3A-13의 `progress.md`가 적은 259와 한 줄 다르다. 늘어난 줄은 `SetKnownTokens(map[common.Address]chains.KnownToken) ()`(236번 줄)이다. #327(Phase 2의 b)이 `Pool4Coordinator`에 더했다. Phase 3A의 회귀가 아니라 예상된 기준 변경이다. Phase 2 마감 검증이 P3A에 미리 알린 항목이다.
- 합계가 306에서 307로 늘어난 것도 같은 한 메서드 때문이다.

---

## 5. 검증서 §3 Phase 3A 행

판정은 충족, 미충족, 미확인 셋이다. 이 행에는 선행 조건 둘, GREEN 기준 셋, 필수 명령 셋이 있다.

### 5.1 선행 Characterization / RED 조건

| 항목 | 판정 | 증거 |
| --- | --- | --- |
| `porttest.Run` 23개 포트, `TestPostgresMatchesPebble`, 기존 골든이 GREEN이다 | 충족 | 3절. `TestPortContracts` 23개 계약 PASS(`contract_test.go:14`), `TestPostgresMatchesPebble` `evm`과 `stablenet` PASS, 골든 3종 PASS |
| RED: `GetTransactions(100)`의 쿼리 수가 100이다 | 충족 | `validation.md` 3절이 옛 루프를 되살려 `TestGetTransactionsOneRoundTrip`이 `expected: 1, actual: 100`으로 실패함을 보였다. `GetReceipts`도 같다. 이번에는 RED를 다시 돌리지 않았다(8절 N5) |

### 5.2 GREEN 수용 기준

| 항목 | 판정 | 증거 |
| --- | --- | --- |
| `GetTransactions(100)`, `GetReceipts(100)`의 SQL이 1회이고 결과가 같다 | 충족 | `tx_receipts.go:116`이 `... WHERE hash = ANY($1)` 쿼리 하나다. `GetReceipts`는 `tx_receipts.go:151`이다. 상한은 `maxHashesPerQuery = 10000`(`tx_receipts.go:75`)이라 10,001개는 2회다. `TestGetTransactionsOneRoundTrip`(`roundtrip_test.go:44`)과 `TestGetReceiptsOneRoundTrip`(`:60`)이 PG에서 PASS다. 결과가 같다는 것은 `TestBatchReadsMatchLoop`(`batch_reference_test.go:97`)과 `BatchReads` 계약이 증명한다. 둘 다 PASS다 |
| 분해 뒤 `porttest.Run`, `TestPostgresMatchesPebble`, 골든의 기댓값이 그대로다 | 충족 | 열두 PR 모두 골든과 `pkg/app/testdata`, `pkg/core/port`의 diff가 0이다(4절). 지금 세 가지가 모두 통과한다(3절). 기댓값 파일을 고친 PR은 없다 |
| `TestPool4NonStarvationUnderQueryEngine`이 통과한다 | 미충족 | 이 이름은 저장소 전체에서 문서 외에 0건이다. 테스트가 없다. 계획 §9의 1번이 "`pkg/query`(3B)가 있어야 쓸 수 있다"며 3B로 넘겼다. 3A에서는 아래 5.4절의 기존 테스트로 풀 불변식을 대신 증명했다 |

### 5.3 필수 검증 명령

| 명령 | 판정 |
| --- | --- |
| `make test-postgres` | 충족. 3절에서 네 패키지가 모두 `ok`다 |
| `make test-ci-postgres-short` | 충족. 이름 붙은 통과 11건, Skip 0건이다 |
| `go test -race ./pkg/storage/postgres/...` | 충족. 이 저장소에서는 PG가 필요하므로 `scripts/test-postgres.sh`를 거쳐 돌렸다. PASS 172와 456, FAIL 0이다 |

### 5.4 불변식을 지키는 증거

계획 §6의 표를 코드로 다시 확인했다.

| 불변식 | 판정 | 증거 |
| --- | --- | --- |
| pool4: 풀은 하나이고 `MaxConns`는 4다 | 충족 | 비테스트 코드의 `pgxpool.New*`는 `store.go:167` 한 곳이다. `TestOnlyOnePoolIsCreated`(`pool_gate_test.go:37`)가 import 이름을 바꾼 호출도 잡는다. `MaxConns != 4` 검사 여섯 곳이 그대로 있다(`exec_confirm.go:24`, `exec_control.go:89`, `exec_parts.go:24`, `exec_publish.go:27`, `exec_rewind.go:52`, `exec_state.go:77`). 값은 모두 `s.pool.Config().MaxConns`로 읽는다 |
| API 예약 1칸이 같은 풀 안에 있다 | 충족 | `ReserveQueryReader`(`query_reader.go:24`)가 `s.pool.Acquire(ctx)`로 기존 풀의 연결 하나를 잡는다. 읽기 전용이거나 `MaxConns < 4`이면 예약하지 않는다(`:36`). 앱은 `MaxConns == 4`일 때만 부른다(`pkg/app/app_api.go:41`). `TestReservedQueryIOCancellation`, `TestExecutionReadSnapshotUsesReservedFourthSlotAndRejectsWrites`, `TestObservationRuntimeUsesPoolFourAndAPIReservation`이 PASS다 |
| 풀을 저장소가 직접 만지지 않는다 | 충족 | `TestRepositoriesDoNotTouchPool`(`coordinator_gate_test.go:45`)이 파일별 직접 사용 횟수를 표(`:19-38`)와 정확히 맞춘다. PASS다 |
| part2 | 충족(구조로) | `semaphore.Weighted`는 `pkg/execution/scheduler.go:34`에 있고 P3A PR의 diff에 `pkg/execution`이 없다(4절) |
| 값은 파라미터로 묶는다 | 충족 | 아래 설명 참고 |
| `undo_track` 범위 | 충족 | `TestEveryTableIsUndoTracked`(`undo_test.go:69`)와 `TestRollbackRestoresEveryTable`이 PG에서 PASS다 |

- 파라미터 묶기는 `fmt.Sprintf`와 문자열 이어붙이기를 훑어 확인했다. 값이 SQL에 들어가는 곳은 없다. 이어붙는 것은 상수 컬럼 목록(`address.go:81` 등), 상수 잠금 식(`executionLockSQL`), `$N` 자리표시자를 만드는 조각(`kv.go:140-149`, `address_index.go:36-50`), `pgx.Identifier{...}.Sanitize()`로 인용한 식별자(`exec_rewind.go:279,294`)다.
- 예외가 하나 있다. `exec_accounts.go:67`의 파티션 DDL은 숫자 경계를 `%d`로 넣는다. DDL은 값 묶기가 안 된다. 입력은 `height > MaxInt64`와 `size` 범위를 먼저 검사한 정수이고 이름은 인용한다(`exec_accounts.go:56-58`, `:64`). 이 코드는 Phase 3A 이전(#213)부터 있었고 #317은 수신자만 바꿨다.
- 값 묶기는 `TestSQLConnectionUsesServerParameterBinding`(`sql_security_test.go:17`)과 `TestSQLInjectionValuesRemainData`(`:44`)가 PG에서 PASS다.

---

## 6. 계획 §10 완료 정의

| 항목 | 판정 | 증거 |
| --- | --- | --- |
| P3A-0~13 PR이 머지됐다 | 충족 | 4절 |
| 5.3의 게이트가 변경 전후 같은 기댓값으로 통과한다. 골든 diff가 0이다 | 충족 | 5.2절 |
| `GetTransactions(100)`, `GetReceipts(100)`의 SELECT가 1회다(RED 100회 포함) | 충족 | 5.1절과 5.2절 |
| `TestStoreMethodSetUnchanged`, `TestOnlyOnePoolIsCreated`, `TestStoreIsFacadeOnly`가 통과한다 | 충족 | 3절 |
| `pkg/execution`, `pkg/fetch`, `execwire`, `x`, `pkg/core/port`의 diff가 0이다 | 충족 | 4절. 열두 PR을 하나씩 확인했다 |
| 단계마다 `progress`, `review`, `validation`이 5요소를 담는다 | 미충족 | `progress`는 P3A-0~2와 3~13 모두 있다. `review`와 `validation`은 P3A-0~2(`review.md`, `validation.md`)와 P3A-3(`review-3.md`, `validation-3.md`)뿐이다. 4~13의 진행 기록은 명령, 건수, Skip을 담았다. 별도 검토와 검증 문서는 없다 |
| 증명하지 않는 범위를 `validation.md`에 쓴다 | 충족 | `validation.md` 7절과 이 문서 8절 |

- 단계 4~13의 독립 검토 기록이 없다는 뜻이다. 그 변경은 지금 트리에 모두 들어 있고 3절의 게이트가 이 트리에서 통과했다. 단계별 중간 상태를 이번에 다시 확인한 것은 아니다. 단계별 PR의 CI는 GitHub에서 돌았지만 이 환경에서 확인하지 못했다(8절 N6).

---

## 7. 체크리스트

- `checklist.md`의 `P3A-0`, `P3A-1`, `P3A-2` 25개 칸이 `[ ]`였다. `P3A-3` 이후는 이미 `[x]`였다.
- 아래 근거로 24개를 `[x]`로 바꿨다.
  - P3A-0: `store.go`의 `newStore`, `counting_test.go`의 `countingTracer`, `store_methods_test.go`, `pool_gate_test.go`, `roundtrip_test.go`가 있고 PASS다. RED 출력과 기준 통과 수(PASS 157, SKIP 1)는 `progress.md`에 있다.
  - P3A-1: `batch_reference_test.go`와 `maxHashesPerQuery`, `BatchReads` 계약이 PASS다. 호출부 확인은 `pkg/api/graphql`이 `make test-ci-short`에서 `ok`다.
  - P3A-2: `queueExec`(`pending.go:223`)와 테스트 셋이 PASS다. 호출 지점 전환과 지점별 왕복 수는 `progress.md`와 `validation.md` 5절에 있다. 오류 시점 차이의 `grep` 결과는 `review.md`에 있다. `opsguard`는 `make test-ci-short`에서 `ok`다.
- 비워 둔 칸은 하나다. P3A-0의 첫 칸 "착수 때 `plan.md` 2장의 숫자(306, 259, 62, 275)를 다시 센다"다. 착수 때 센 기록이 없다. 지금 비테스트 파일 수는 65개이고 메서드는 307개다. 이 칸은 사후에 채울 수 없다.

---

## 8. 확인하지 못한 것

| 번호 | 항목 | 이유 |
| --- | --- | --- |
| N1 | 지연 시간과 처리량 | 재지 않았다. 줄어든 것은 왕복 수뿐이다(`PERF-01` HOLD) |
| N2 | 실제 노드, 공개 RPC, 운영 DB | 쓰지 않았다. 운영 항목은 HOLD다 |
| N3 | `-count=200` 반복 | 돌리지 않았다. Phase 3A는 새 동시성 코드를 만들지 않았다. P3A-3의 대상 지정 반복은 `progress-3.md`가 기록했다. 이번에는 다시 돌리지 않았다 |
| N4 | `make test-race` 전체 | 돌리지 않았다. `-race`는 `pkg/storage/postgres`에만 돌렸다 |
| N5 | RED 재현 | 다시 돌리지 않았다. `validation.md` 3절의 기록을 인용했다 |
| N6 | PR별 GitHub CI | 이 환경에서 볼 수 없다. 머지된 사실만 `git log`로 확인했다 |
| N7 | `make test-ci-short`의 종료 코드 | 3절 설명대로 로그로 확인했다. `echo $?`로 받은 값이 아니다 |
| N8 | `make test-postgres`의 테스트 수 | `-v` 없이 돌려 패키지 `ok`만 있다. 수는 어댑터 패키지를 `-v`로 따로 돌린 값(3절)이 있다 |
| N9 | `AddressRepo.blocks`와 `ContractRepo.blocks`의 우회 | `Store`를 인터페이스 값으로 받는다. 코드로는 확인했고(`store.go:132,135`) 구조 게이트로는 막혀 있지 않다(10절) |

---

## 9. 결정을 코드로 확인

| 결정 | 판정 | 증거 |
| --- | --- | --- |
| P1 D2. P1-g는 P3A 퍼사드 정리 전에 둔다 | 부분 충족 | g1(#318), g2(#320), g3(#322)는 #323 전에 머지됐다. g4(#325)는 #323 뒤에 머지됐다. g4는 `pkg/storage`를 건드리지 않아(`git show --stat`이 0줄) 퍼사드 정리와 충돌하지 않았다. 순서 규칙은 g4에서만 어겼다 |
| P2 D5 메모. P2-b는 P3A의 `assembly.go` 단계 뒤에 시작한다 | 충족 | P2-b(#327)는 #312와 #323보다 뒤다. `assembly.go`, `store.go`, 게이트 테스트, `store-methods.txt` 한 줄만 바꿨다 |
| 계획 §9의 1~3. `TestPool4NonStarvation...`은 3B로 넘긴다. 3B 행의 두 테스트는 3A 범위가 아니다. `queueExec`는 새로 만든다 | 충족 | 앞의 둘은 5.2절. 셋째는 `pending.go:223`에 있다 |
| 설계서: 포트 인터페이스 정리와 `.(port.X)` 단언은 퍼사드 기간에 유지한다 | 충족 | 이번 범위 밖이다. `pkg/core/port`의 diff가 0이다(4절) |

---

## 10. 후속 항목

- **TestPool4NonStarvationUnderQueryEngine은 3B에서 만든다.** 검증서 §2의 INV-1 행도 이 테스트를 요구한다. 3B의 `pkg/query`가 생기면 `plan.md` §9의 1번대로 만든다.
- **`knownTokens`와 `tokenFetcher`를 `TokenRepo`가 갖게 한다.** 지금 두 필드는 `Pool4Coordinator`에 있다(`store.go:98,102`). Phase 2 마감 검증의 후속과 같다. 이 일이 끝나면 `store-methods.txt`에서 `SetKnownTokens`와 `SetTokenMetadataFetcher`가 어느 타입에 있는지 달라진다. 공개 메서드 이름 목록은 그대로다.
- **저장소가 퍼사드를 거쳐 다른 저장소를 부르는 일을 없앤다.** `AddressRepo.blocks`와 `ContractRepo.blocks`에는 조립된 `Store`가 들어간다(`store.go:132,135`). 블록 읽기가 `BlockRepo`와 `TxReceiptLogRepo`로 나뉘어서다. 두 저장소를 묶는 작은 어댑터가 필요하다. README에 이미 같은 항목이 있다(P3A-13 후속).
- **`Store` 구조 게이트에 이 우회를 더한다.** `TestStoreIsFacadeOnly`는 `Store`에 본문 있는 메서드가 없다는 것만 본다. 저장소 필드가 `*Store`를 들고 있는지는 보지 않는다(의견: 위 어댑터 작업과 함께 하는 편이 낫다).
- **단계 4~13의 검토와 검증 문서.** 필요하면 단계별로 소급해 쓰거나, 이 문서를 그 기록으로 삼는다는 결정이 필요하다. 이 문서는 후자를 전제하지 않았다. 이 결정은 뒤에 내렸다(11절).
- **체크리스트의 낡은 한 칸.** 7절의 비워 둔 칸이다.

---

## 11. 단계 4~13의 기록

- 결정: 단계 4~13은 이 마감 검증으로 갈음한다. 사후 검토는 쓰지 않는다.
- 단계 4~13에는 별도 검토 기록과 검증 기록이 없다. 있는 것은 `progress-N.md`뿐이다. 6절의 "미충족" 판정은 그대로다.
- 커밋 10개는 2026-12-22에 main `9b0b1223`의 조상인지 확인했다. 제목은 단계의 내용과 맞는다.

마감 검증이 열 단계에 공통으로 확인한 것은 아래 셋이다.

1. PR이 머지됐다(4절).
2. PR이 `pkg/execution`, `pkg/fetch`, `execwire`, `x`, `pkg/core/port`, `pkg/app/testdata`를 건드리지 않았고 골든과 스냅샷을 바꾸지 않았다(4절).
3. 기준 main `8e541c6c`의 트리에서 게이트가 통과했다(3절). 단계별 중간 트리에서 다시 돌린 것은 아니다.

마지막 열은 공통 확인 밖에서 그 단계에 해당하는 내용이다. 메서드 수는 기준 트리에서 센 값이며 4절의 표에서 옮겼다.

| 단계 | PR | 스쿼시 커밋 | 진행 기록 | 마감 검증이 확인한 것 |
| --- | --- | --- | --- | --- |
| P3A-4 | #304 | `402ede5a` | [progress-4.md](progress-4.md) | `DexAggRepo` 메서드 27개 |
| P3A-5 | #306 | `1a9004bd` | [progress-5.md](progress-5.md) | `KVRepo` 9개, `CaptureRepo` 10개 |
| P3A-6 | #310 | `c5168e92` | [progress-6.md](progress-6.md) | `AARepo` 52개, `ContractRepo` 13개 |
| P3A-7 | #312 | `74cf7283` | [progress-7.md](progress-7.md) | `TokenRepo` 15개, `AddressRepo` 44개 |
| P3A-8 | #313 | `01f5ba49` | [progress-8.md](progress-8.md) | `BlockRepo` 11개, `TxReceiptLogRepo` 17개 |
| P3A-9 | #315 | `fd7d8a4a` | [progress-9.md](progress-9.md) | `ReorgRepo` 10개, `OutboxRepo` 6개 |
| P3A-10 | #317 | `9a233c3e` | [progress-10.md](progress-10.md) | `ExecutionRepo` 67개(10~12 합계). 파티션 DDL 코드는 수신자만 바뀌었다(5.4절) |
| P3A-11 | #319 | `fbc23645` | [progress-11.md](progress-11.md) | `ExecutionRepo` 67개(10~12 합계). 단계 고유 확인은 없다 |
| P3A-12 | #321 | `55ca71a1` | [progress-12.md](progress-12.md) | `ExecutionRepo` 67개(10~12 합계). 단계 고유 확인은 없다 |
| P3A-13 | #323 | `e06b2506` | [progress-13.md](progress-13.md) | `Store`에 본문 있는 메서드 0개(4절), 파사드 게이트 4종(3절) |

- 각 PR의 diff를 줄 단위로 검토한 기록은 없다. `progress-N.md`에 적힌 명령 결과를 마감 검증이 다시 확인한 것도 아니다.
- 단계별 PR의 CI 결과는 확인하지 못했다(8절 N6).
