# V2-P3A 검증 (P3A-0 ~ P3A-2)

검증 대상은 브랜치 `refactor/postgres-batch-lookups`다. main `226c714` 위로 rebase한 HEAD에서 돌렸다. 모든 Go, make, 스크립트 명령은 샌드박스 밖에서 실행했다. 샌드박스 안에서는 Go 캐시와 Docker를 쓸 수 없기 때문이다. 로컬 Go는 `go1.26.12`이고, lint만 `GOTOOLCHAIN=go1.26.8`로 돌렸다.

## 1. 결과 표

| 명령 | 결과 |
| --- | --- |
| `go build ./...` | 통과 |
| `go vet ./...` | 통과 |
| `GOTOOLCHAIN=go1.26.8 make lint` | `0 issues.` |
| `go test -count=1 ./pkg/storage/... ./pkg/core/...` | `pkg/storage` 시간 초과 1건(아래 2장), 나머지 ok |
| 같은 명령의 `pkg/storage` 재실행(`-timeout=30m`, 1회) | ok 735초. `TestPortContractsCatchBrokenStores` 포함 통과 |
| `./scripts/test-postgres.sh ./pkg/storage/postgres/... -timeout=45m -v` | ok 1703초. 최상위 PASS 169, FAIL 0, SKIP 1(`TestMeasureReservedReaderWake`). 하위 테스트 FAIL 0 |
| `make test-ci-postgres-short` | `durable core smoke: 11 actual named passes; no skipped cases`, EXIT=0 |
| `./scripts/test-postgres.sh ./pkg/app -run '^TestPostgresMatchesPebble$' -timeout=30m` | PASS. evm 702건, stablenet 575건 비교 |
| `make test-ci-short; echo EXIT=$?` | EXIT=0. 테스트가 있는 패키지 121개 ok, FAIL 0. `pkg/app` 475초, `pkg/storage` 141초, `pkg/storage/postgres` 4초(PostgreSQL 없이 Skip) |
| `betterleaks git . --log-opts="main..HEAD"` (1.7.3) | 커밋 14개, 약 56KB, `no leaks found` |

Skip 1건은 `TestMeasureReservedReaderWake`다. 측정용 테스트라 기본으로 건너뛴다. 구현자 기록의 기준 Skip과 같다. Skip을 통과로 세지 않았다.

PostgreSQL 쪽 주요 테스트의 결과는 다음과 같다(전체 실행 로그에서 뽑았다).

| 테스트 | 결과 |
| --- | --- |
| `TestPortContracts/Reader/BatchReads`, `BatchReadsReportMissing` | PASS |
| `TestPortContracts` 전체 | PASS (807초) |
| `TestBatchReadsMatchLoop`, `DuplicatesAreDistinctObjects`, `FirstErrorByIndex`, `SplitLargeInputs`, `EmptyInputDoesNotQuery` | PASS |
| `TestGetTransactionsOneRoundTrip`, `TestGetReceiptsOneRoundTrip` | PASS |
| `TestSingleWritesShareOneBatch`, `TestQueuedSiteRoundTrips` | PASS |
| `TestQueueExecReadsOwnWrites`, `OutsideBlockTxIsAtomic`, `ErrorFailsCommit` | PASS |
| `TestQueuedWritesReadTheirOwn`, `TestQueuedWriteErrorsFailTheCommit` | PASS |
| `TestExecutionPublicationPostFreshGenerationFenceAndQueuedError` | PASS |
| `TestEveryTableIsUndoTracked`, `TestRollbackRestoresEveryTable` | PASS |
| `TestSQLConnectionUsesServerParameterBinding`, `TestSQLInjectionValuesRemainData` | PASS |
| `TestStoreMethodSetUnchanged`, `TestOnlyOnePoolIsCreated`, `TestCountingTracerCountsRoundTrips` | PASS |

`TestQueuedSiteRoundTrips`가 남긴 지점별 왕복 수는 `SaveUserOps x10` 1, `SaveSetCodeAuthorizations x10` 1, `IncrementSetCodeStats` 2, `SaveInternalTransactions` 1, `SaveERC721Transfer x5` 1, `UpdateTokenHolder (new holder)` 2, `ProcessERC20TransferForHolders` 5다. `progress.md`의 "후" 열과 같다.

---

## 2. `pkg/storage` 시간 초과

첫 실행에서 `pkg/storage`(Pebble)가 Go 기본 10분 제한에 걸렸다. 걸린 테스트는 `TestPortContractsCatchBrokenStores`(7분 25초 진행 중)다. 이 테스트는 망가진 저장소 여섯 개마다 자식 프로세스로 포트 계약 전체를 돌린다(`pkg/storage/contract_test.go:41-63`). 그동안 같은 호스트에서 PostgreSQL 전체 묶음이 함께 돌고 있었다.

이 브랜치는 `pkg/storage`(Pebble)와 `pkg/core/port`를 바꾸지 않았다. `go list -deps ./pkg/storage`에 `pkg/storage/postgres`가 없다(0건). 그래서 이 실패는 이 변경과 무관한 호스트 부하로 본다. 확인을 위해 다른 무거운 실행이 끝난 뒤 `pkg/storage`만 `-timeout=30m`으로 한 번 더 돌렸다. 결과는 ok 735초다. 패키지 하나만 돌려도 Go 기본 제한 600초를 넘었다. 공유 호스트에서는 이 패키지에 기본 제한이 모자란다는 뜻이다. 이 변경 때문이라는 근거는 없다. `make test-ci-short`는 `-short`라서 이 테스트를 건너뛴다.

---

## 3. RED → GREEN 증거

구현자의 RED 기록을 믿지 않고 다시 만들었다. 현재 HEAD에서 두 곳만 임시로 옛 동작으로 되돌렸다.

- `pending.go`의 `queueExec`에서 `pendingTx` 분기를 지웠다. 모든 호출이 바로 `Exec`된다.
- `blocks.go`의 `GetTransactions`, `GetReceipts` 첫 줄에서 옛 루프 복사본(`referenceGetTransactions`, `referenceGetReceipts`)을 돌려주게 했다.

그 상태로 `./scripts/test-postgres.sh ./pkg/storage/postgres -run '<아래 8개>' -v`를 돌렸다. 끝난 뒤 `git checkout -- pkg/storage/postgres/blocks.go pkg/storage/postgres/pending.go`로 되돌리고 `git status`가 깨끗한 것을 확인했다.

| 테스트 | 옛 동작(RED) | HEAD(GREEN) |
| --- | --- | --- |
| `TestGetTransactionsOneRoundTrip` | FAIL `expected: 1, actual: 100` | PASS |
| `TestGetReceiptsOneRoundTrip` | FAIL `expected: 1, actual: 100` | PASS |
| `TestSingleWritesShareOneBatch` | FAIL `expected: 0, actual: 32` | PASS |
| `TestQueuedSiteRoundTrips` | FAIL `SaveUserOps x10: 10 round trips` (`expected: 1`) | PASS |
| `TestQueueExecReadsOwnWrites` | FAIL `Expected value not to be nil` (`the writes are queued`) | PASS |
| `TestQueueExecErrorFailsCommit` | FAIL 호출에서 바로 `relation "nft_owners" does not exist (SQLSTATE 42P01)` | PASS |
| `TestQueueExecOutsideBlockTxIsAtomic` | PASS | PASS |
| `TestBatchReadsMatchLoop` | PASS | PASS |

마지막 두 개는 두 동작이 같아야 하는 테스트다. 옛 동작에서도 통과해야 맞다.

## 4. 검토용 임시 테스트

검토에서 필요한 두 가지를 임시 변경으로 확인했다. 모두 커밋하지 않았고 끝난 뒤 지웠다.

### 4.1 가드가 위반을 잡는가

AST와 `reflect` 테스트라 PostgreSQL 없이 `go test -count=1 -run '^(TestOnlyOnePoolIsCreated|TestStoreMethodSetUnchanged)$' ./pkg/storage/postgres`로 돌렸다.

| 임시 변경 | `TestOnlyOnePoolIsCreated` | `TestStoreMethodSetUnchanged` |
| --- | --- | --- |
| 없음 | PASS | PASS |
| 새 파일에 `func (s *Store) ReviewProbe() {}`와 `pgxpool.New(ctx, "")` | FAIL (`"zz_review_probe.go: pgxpool.New"` 추가) | FAIL (`+ReviewProbe() ()`) |
| 새 파일에 `pp "github.com/jackc/pgx/v5/pgxpool"`로 바꿔 가져와 `pp.New` | PASS (우회됨) | 대상 아님 |

`testdata/store-methods.txt`의 이름 259개는 main의 `func (s *Store) [A-Z]` 259개와 정렬 후 같다.

### 4.2 한 배치 안의 같은 키

`TestReviewDuplicateKeysInOneQueue`를 임시 파일로 넣고 PostgreSQL에서 한 번 돌렸다. 결과는 PASS다. 블록 트랜잭션 하나에서 아래를 대기열에 넣고 커밋한 뒤 값을 읽었다.

| 넣은 것 | 확인한 값 |
| --- | --- |
| 같은 `(tx_hash, log_index)`와 같은 `(contract, token_id)`의 `SaveERC721Transfer` 두 번 | 소유자와 전송의 `To`가 둘째 값 |
| 같은 해시 두 개의 `SaveUserOps` | `Sender`가 둘째 값 |
| 같은 `(tx_hash, auth_index)` 두 개의 `SaveSetCodeAuthorizations` | `TargetAddress`가 둘째 값 |
| 같은 거래의 `SaveInternalTransactions` 두 번 | 내부 거래 1건, `Type`이 둘째 값 |
| 같은 토큰의 `ProcessERC20TransferForHolders` 두 번(0→a, a→b) | 보유자 수 1, 전송 수 2, 보유자는 b 한 명, 잔액 5 |

커밋 직전 대기열이 비어 있지 않은 것도 확인했다. 즉 마지막 쓰기들이 실제로 한 배치로 나갔다.

## 5. 쿼리 수

| 대상 | 옛 동작 | HEAD |
| --- | --- | --- |
| `GetTransactions(100)` | 100 | 1 |
| `GetReceipts(100)` | 100 | 1 |
| `GetTransactions(10001)`, `GetReceipts(10001)` | 해당 없음 | 2 |
| 블록 트랜잭션 안에서 네 메서드 호출 구간 | 32 | 0 (커밋에서 대기열 배치 1, undo 배치 1) |

지연 시간은 측정하지 않았다(`PERF-01` HOLD). 줄어든 것은 왕복 수뿐이다.

## 6. 바뀌지 않은 범위

- `git diff --stat main...HEAD -- pkg/execution pkg/fetch execwire x pkg/core/port pkg/app/testdata`는 0줄이다. 골든과 스냅샷 파일은 바뀌지 않았다.
- `MaxConns != 4` 검사 6곳은 diff에 없다.

## 7. 검증하지 않은 범위

- `-race`는 돌리지 않았다. 이 단계에 새 동시성 코드가 없다(계획 7.1은 P3A-3, 10~13에만 `-race`를 요구한다).
- `make test-postgres`의 `pkg/app`, `pkg/api`, `x/stablenet/bundle` 전체 PostgreSQL 실행은 돌리지 않았다. `pkg/app`은 `TestPostgresMatchesPebble`만 돌렸다.
- 골든 테스트(`TestGolden*`)는 따로 돌리지 않았다. `make test-ci-short`의 `pkg/app` 실행에 포함된다. 골든 파일 diff가 0인 것은 6장에서 확인했다.
- 운영 데이터, 실제 노드, 성능 측정은 범위 밖이다.

## 8. 남은 자원

검증이 끝난 뒤 `docker ps -a --filter name=indexer-test-postgres`와 `docker volume ls --filter label=com.0xmhha.indexer.test=postgres`의 결과는 둘 다 0건이다. 임시 파일(`zz_review_probe.go`, `zz_review_dupkeys_test.go`)과 임시 코드 변경은 모두 지웠다.
