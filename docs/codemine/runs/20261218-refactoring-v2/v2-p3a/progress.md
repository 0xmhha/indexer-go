# V2-P3A 진행 기록 (P3A-0 ~ P3A-2, 마감은 맨 아래)

브랜치 `refactor/postgres-batch-lookups`, 처음 기준 main `5a986be`(검토 때 `226c714`로, PR 전에 최신 main으로 rebase했다. 아래 커밋 해시는 처음 값이다). 범위는 `pkg/storage/postgres`와 이 문서뿐이다. P3A-3 이후(Coordinator 추출, 메서드 이동)는 시작하지 않았다.

## 커밋

| 단계 | 커밋 | 내용 |
| --- | --- | --- |
| P3A-0 | `406028a` | `newStore` 추출, `countingTracer`, `TestStoreMethodSetUnchanged`(259개), `TestOnlyOnePoolIsCreated` |
| P3A-0 | `a227ad3` | RED 테스트 3개를 RED 상태로 커밋 |
| P3A-1 | `6b4f0b5` | `GetTransactions`, `GetReceipts`를 `ANY($1)` 쿼리로 바꾼다. 참조 구현과 비교 테스트 포함 |
| P3A-2 | `1fadcfb` | `queueExec`와 테스트 3개(RED 상태로 커밋) |
| P3A-2 | `6796b2f` | `userop.go` 루프 안 upsert |
| P3A-2 | `abab4f5`, `1342a22` | `setcode.go` 루프 안 upsert, 통계 upsert |
| P3A-2 | `d9b10a7`, `6c3f0c0`, `28593e0` | `tokens.go` 보유자 쓰기, 보유자 수, ERC-20 통계 |
| P3A-2 | `f5511cf`, `3c455e3` | `address.go` 내부 거래 DELETE, ERC-721 upsert 둘 |
| P3A-2 | `3f315f7` | 지점별 왕복 수를 고정하는 `TestQueuedSiteRoundTrips` |

## RED 출력 (구현 전)

- `TestGetTransactionsOneRoundTrip`: `expected: 1, actual: 100`
- `TestGetReceiptsOneRoundTrip`: `expected: 1, actual: 100`
- `TestSingleWritesShareOneBatch`: `expected: 0, actual: 32` (블록 트랜잭션 안에서 호출만 했을 때의 왕복)
- `TestQueueExecReadsOwnWrites`, `TestQueueExecErrorFailsCommit`: `queueExec`가 없어 쓰기가 대기열에 쌓이지 않으므로 실패한다.

## 쿼리 수 전후

배치 조회는 해시 100개 기준이다.

| 대상 | 전 | 후 |
| --- | --- | --- |
| `GetTransactions(100)` | 100 | 1 |
| `GetReceipts(100)` | 100 | 1 |
| `GetTransactions(10001)` | 해당 없음 | 2 (`maxHashesPerQuery`=10000) |

`queueExec` 지점은 블록 트랜잭션 안에서 호출 하나와 대기열 전송 한 번의 왕복 합이다(`TestQueuedSiteRoundTrips`). 전은 `queueExec` 본문을 임시로 `Exec`로 바꿔 측정했다.

| 지점 | 전 | 후 |
| --- | --- | --- |
| `SaveUserOps` 10건 | 10 | 1 |
| `SaveSetCodeAuthorizations` 10건 | 10 | 1 |
| `IncrementSetCodeStats` | 2 | 2 |
| `SaveInternalTransactions` | 2 | 1 |
| `SaveERC721Transfer` 5건 | 10 | 1 |
| `UpdateTokenHolder` (새 보유자) | 3 | 2 |
| `ProcessERC20TransferForHolders` | 7 | 5 |

늘어난 지점은 없다. `TestSingleWritesShareOneBatch`는 호출 구간 왕복이 32에서 0이 되고, 커밋까지 합쳐 2회(대기열 배치 1, undo 배치 1)다.

## 오류 시점 차이

블록 트랜잭션 안에서 이 쓰기가 실패하면 오류는 호출이 아니라 다음 문장이나 `Commit`에서 나온다. 메시지는 `postgres: queued write: %w`로 감싸지고 `*pgconn.PgError`는 `errors.As`로 읽힌다(`TestQueueExecErrorFailsCommit`, SQLSTATE `42P01` 확인). 오류 문자열이나 메서드 이름에 의존하는 비테스트 코드를 `grep`으로 찾았고 없었다. 블록 트랜잭션 밖(`inTx`가 연 자기 트랜잭션)에서는 시점이 그대로이고 원자성도 유지된다(`TestQueueExecOutsideBlockTxIsAtomic`).

배치 조회에서 쿼리 자체가 실패하면 모든 항목을 nil로 두고 그 오류를 돌려준다. 옛 루프는 일부만 성공한 채 첫 오류를 돌려줄 수 있었다. 일시 실패 때만 다르고 포트 계약(부분 결과 허용)은 지킨다.

## 바꾸지 않은 곳

결과를 읽는 `Exec`(`blocks.go`, `exec_contracts.go`, `capture.go`)와 지정 파일 밖의 결과 무시 `Exec`(`blocks.go:104`, `module.go:153`, `reorg.go`)는 건드리지 않았다. 후보로 남긴다.

## 실행 기록

## 최종 게이트

모든 명령은 샌드박스 밖(Go 캐시, Docker 때문)에서 실행했다.

| 명령 | 결과 |
| --- | --- |
| `go build ./...`, `go vet ./...` | 통과 |
| `GOTOOLCHAIN=go1.26.8 make lint` | 0 issues |
| `./scripts/test-postgres.sh ./pkg/storage/postgres/... -timeout=45m` | PASS 169, FAIL 0, SKIP 1 (`TestMeasureReservedReaderWake`, 기준과 같은 Skip) |
| 기준(RED 3개 제외, 이 작업 시작 시점) 같은 명령 | PASS 157, FAIL 0, SKIP 1. 1172초 걸려 기본 20분 제한에 근접했다 |
| `./scripts/test-postgres.sh ./pkg/app -run '^TestPostgresMatchesPebble$'` | PASS. evm 702건, stablenet 575건 비교. 기준과 같다 |
| `go test ./pkg/app -run '^TestGolden'` (Pebble) | PASS 3. 골든 파일 diff 0 |
| `go test ./pkg/api/... ./pkg/core/...` | 모두 ok |
| `make test-ci-postgres-short` | `durable core smoke: 11 actual named passes; no skipped cases`, EXIT=0 |
| `make test-ci-short; echo EXIT=$?` | EXIT=0 |
| `betterleaks git . --pre-commit --staged` | 커밋마다 no leaks found |

PostgreSQL 테스트는 모두 `scripts/test-postgres.sh`의 일회용 컨테이너에서 돌렸고, 끝난 뒤 컨테이너와 볼륨이 남지 않았다. Skip을 통과로 세지 않았다.

기준 `porttest`의 `BatchReads`, `BatchReadsReportMissing`은 배치 구현 뒤에도 통과한다.

## 편차와 메모

- `TestSingleWritesShareOneBatch`는 계획의 "쓰기 왕복 1"이 아니라 "호출 구간 0, 커밋까지 2"로 단언한다. 커밋이 대기열 배치 1회와 undo 배치 1회를 따로 보내기 때문이다.
- `TestSingleWritesShareOneBatch`의 RED 단계에서 단언이 실패하면 열린 블록 트랜잭션이 연결을 잡아 `Close`가 멈췄다. 테스트에 `t.Cleanup(tx.Rollback)`을 넣었다.
- 계획 5.2의 `TestQueueExecReadsOwnWrites` 등은 대기열 상태(`boundTx(...).pending`)를 직접 확인한다.
- 이 단계에서 `pkg/execution`, `pkg/fetch`, `execwire`, `x/`, `pkg/core/port`는 바꾸지 않았다. `MaxConns != 4` 검사 6곳도 그대로다.
- P3A-3(Coordinator), 메서드 이동은 시작하지 않았다.


## 검토 뒤 정리

- 풀 가드 `TestOnlyOnePoolIsCreated`가 식별자 `pgxpool`만 보던 것을 import 경로로 판정하게 고쳤다. 이름을 바꾼 import(`pp "github.com/jackc/pgx/v5/pgxpool"`)와 dot import도 잡는다.

## P3A 마감 (P3A-13)

P3A-3부터 P3A-13까지의 기록은 `progress-3.md`부터 `progress-13.md`에 있다. 여기에는 마감 상태만 적는다.

### Tested Source

- 브랜치 `refactor/postgres-store-facade`, 마지막 커밋 `501209e0`(문서 커밋 앞의 코드 상태는 `e522cd52`). 기준 main `55ca71a1`(#321).
- 기준 main에서는 `Store`에 본문 있는 메서드가 `Search` 하나 남아 있었다.

### 명령

- `go build ./...`, `go vet ./...`, `GOTOOLCHAIN=go1.26.8 make lint`
- `scripts/test-postgres.sh ./pkg/storage/postgres/... -timeout=45m -v` (일반과 `-race`)
- `scripts/test-postgres.sh ./pkg/app -run '^TestPostgresMatchesPebble$'`
- `go test ./pkg/app -run '^(TestGoldenKeyspace|TestGoldenKeyspaceStableNet|TestGoldenKeysHaveRegisteredOwners)$'`
- `make test-ci-postgres-short`, `go test -count=1 ./pkg/storage/...`, `make check-ast`

### 건수와 Skip

- 일반 실행: PASS 627, FAIL 0, SKIP 1. `-race`도 같다.
- SKIP 1건은 `TestMeasureReservedReaderWake`다. 기준 때부터 있던 Skip이다.
- `TestPortContracts`(PG)는 변경 전후 모두 PASS 383이다.
- 스모크는 11개 PASS, skip 0이다. 골든 3종은 Pebble에서 PASS 3이다(PG 드라이버에서는 의도적으로 Skip).

### RED에서 GREEN

- `TestStoreIsFacadeOnly`가 `Search`가 `Store`에 있는 커밋에서 `Should be empty, but was [contracts.go: Search]`로 실패했다.
- `Search`를 옮긴 뒤 통과한다. `TestStoreMethodSetUnchanged`와 `TestRepositoriesDoNotTouchPool`은 수정 없이 통과한다.

### 증명하지 않은 것

- `-count=200` 반복은 P3A-13에서 돌리지 않았다. 새 동시성 코드가 없다.
- `pkg/app` 전체 PostgreSQL 스위트와 실제 노드·peer를 쓰는 검증은 돌리지 않았다.
- 이 작업은 동작 보존 리팩토링이다. 성능을 새로 측정하지 않았다.
- `ContractRepo`와 `AddressRepo`는 조립된 `Store`를 인터페이스 값으로 받는다. `Store`를 타입으로 들고 있지는 않지만 실제 값은 `*Store`다.

### 저장소별 메서드 수

`grep -h "^func (.* \*\?<타입>) "`로 비테스트 파일에서 센 값이다.

| 타입 | 전체 | 공개 |
| --- | --- | --- |
| `Pool4Coordinator` | 25 | 10 |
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
| `Store` | 0 | 0 |
| 합계 | 306 | 259 |

- 공개 메서드 합계 259는 `testdata/store-methods.txt`의 259줄과 같다.

