# V2-P3B 마감 검증

## 1. 결론

- V2-P3B는 미룬 항목([deferred-designs.md](deferred-designs.md))을 빼면 마감할 수 있다.
- [plan.md](plan.md) 11장의 테스트는 모두 있거나 이름이 바뀌어 있고 통과한다. 10장의 불변 계약을 어긴 곳은 찾지 못했다.
- 검증에서 나온 지적은 4건이다. 3건은 이 기록과 함께 고쳤고 1건은 동작에 영향이 없어 그대로 둔다(5장).
- `make test-postgres`는 종료 코드 2다. 실패한 테스트는 없고 `pkg/app`이 끝난 뒤의 고루틴 누수 검사가 실패했다. Phase 3B 이전부터 있던 `pgx` v5.7.5의 문제다(3장).
- 성능은 증명하지 않았다. 6장에 적었다.

---

## 2. 기준과 방법

- 첫 검증은 main `1a53a569`(#412)에서 했다. 대상은 E1, B1, A1, C1, A2, C2, B2, A3, B3이다. 구현에 참여하지 않은 쪽이 코드를 읽고 테스트를 돌렸다.
- C3은 그때 머지 전이라 따로 검토했다. 구현에 참여하지 않은 쪽의 리뷰에서 2건이 나왔고 고친 뒤 머지했다([progress-C3](progress-C3.md)).
- "조정 담당"이라고 적은 것은 C3을 더한 트리에서 실행했다.
- 임시 변형과 테스트는 `-overlay`로만 넣었다. 진행 기록은 증거로 쓰지 않았다.

---

## 3. 게이트와 불변 계약

| 항목 | 판정 | 근거 |
| --- | --- | --- |
| A1 범위 조회 | 충족 | `pkg/api/graphql/block_chunks.go`. `TestScanBlocks`, `TestGraphQLReadsBlockRangesInChunks` |
| A2 주소별 거래 | 충족 | `internal/storage/history/address_page.go`. `TestAddressListReadsUseBatches`, `TestTransactionsByAddressBatchFaults`, `TestFilteredAddressListAcrossGroups` |
| A3 통계 | 충족 | `internal/storage/history/batches.go`. `TestStatisticsReadsUseBatches`, `TestBatchedStatisticsMatchSingleReads`, `TestReceiptRange` |
| B1 컴파일러, INV-6, SEC-09 | 충족 | `pkg/query`. `TestCompilerRejects`, `TestQueryStaticSecurity`, `TestCoreCatalogMatchesSchema`, `FuzzCompile` 5초 |
| B2 실행기 | 충족 | `pkg/storage/postgres/relational.go`. `TestRelationalReader*`, `TestQueryVisibleHeight`, `TestRelationalGate*` race 200회 |
| B3 첫 소비자 | 충족 | `pkg/storage/postgres/address_filter.go`. `TestAddressFilter*`, `TestPostgresMatchesPebble` |
| C1 컬럼 | 충족 | `0026_filter_columns.sql`, `filter_columns.go`. `TestFilterColumns*` |
| C2 백필 | 충족 | `filter_fill.go`, `pkg/fetch/column_fill.go`. `TestFillFilterColumns*`, `TestColumnFill*` |
| C3 남은 필터 | 충족 | `transaction_heights.go`, `address_filter.go`. [progress-C3](progress-C3.md)의 테스트와 변형 검사 |
| D1 확장 마이그레이션 | 충족 | 문서만이다. [plan.md](plan.md) 7장의 표와 v2-p4, v2-p5 계획 |
| E1 blob 요금 | 충족 | `internal/features/balance/balance.go`. `TestUnpricedBlobGas*`, `TestNativeBalancesWithUnpricedBlobGas*`(두 드라이버) |
| INV-1 pool4 | 충족 | `TestPool4NonStarvationUnderQueryEngine` race 200회(`GOMAXPROCS=1`, 기본값, 조정 담당). `TestRepositoriesDoNotTouchPool`, `TestStoreIsFacadeOnly` |
| INV-2 RPC5 | 충족(코드 읽기) | 3B가 더한 RPC는 E1의 잔액 재동기화뿐이고 기존 클라이언트와 상한을 쓴다. `pkg/query`는 표준 라이브러리만 쓴다(`TestQueryPackageUsesOnlyStandardLibrary`) |
| INV-8 HOLD | 충족 | 운영 DB, 노드, 성능 측정을 쓰지 않았다. 일회용 DB의 기능 테스트만 했다 |
| INV-4, 5, 7 | 충족 | `TestOnlyWriter*`, `TestEveryTableIsUndoTracked`, `TestExecutionPublication*`, `TestPortsImportNoImplementation`, `TestOnlyProductsImportChains`, `make check-ast` |

조정 담당이 이 기록의 트리에서 실행한 결과다.

| 명령 | 결과 |
| --- | --- |
| `make test-postgres`의 `pkg/storage/postgres`, `pkg/api`, `x/stablenet/bundle` | 통과 |
| `make test-postgres`의 `pkg/app` | 실패한 테스트 0건. 누수 검사가 고루틴 1개를 보고해 `FAIL`로 끝났다 |
| `go test -short` 전체 패키지, `golangci-lint run`, `make check-ast`, `scripts/check_docs.py` | 통과 |

남은 고루틴은 `pgconn/ctxwatch.(*ContextWatcher).Watch`가 만든 것이다. `Pipeline.getResults`는 응답을 읽다 실패하면 파이프라인을 닫힌 것으로 표시하고 돌아가고, `Close`는 이미 닫힌 파이프라인이면 감시를 멈추지 않는다. 그래서 파이프라인 도중 끊긴 연결마다 하나가 남을 수 있다. 2026-12-24에 Phase 3B의 코드가 없는 트리에서도 같은 보고가 나왔다. v5.8.0의 코드도 같다. 그 뒤 버전은 확인하지 않았다. 버전을 올릴지는 별도 작업에서 정한다. (2026-12-28에 pgx v5.14.1로 올려 고쳤다. `TestCanceledBatchLeavesNoGoroutine`이 취소된 파이프라인을 확인한다. 올린 뒤 `pkg/app`의 PostgreSQL 테스트 전체는 누수 보고 없이 통과했다.)

공개 API는 v0.3.2와 비교했다. Phase 3B는 `pkg/app/testdata/api`를 바꾸지 않았다. v0.3.2 뒤에 없어지거나 바뀐 필드는 찾지 못했다.

[검증서](../../../../analysis/refactoring-v2-verification.md) §3의 Phase 3B 행 가운데 `block_wbft`, `tx_fee_delegation` 조인은 D30으로 미룬 Capability 표에 걸린다. 이번에는 확인할 대상이 없다.

---

## 4. 변형 검사

위험이 큰 여섯 곳을 일부러 망가뜨렸고 모두 테스트가 잡았다.

| 변형 | 실패한 테스트 |
| --- | --- |
| 컴파일러가 값을 바인딩하지 않고 SQL에 넣는다 | `TestCompilerSQL`, `TestFuzzSeedsCompile` |
| 스냅샷 안에서 savepoint를 쓰지 않는다 | `TestRelationalReaderInsideSnapshot` |
| 자리가 없을 때 100ms 뒤에 포기하지 않는다 | `TestAddressFilterFallsBack/no_slot` |
| 덮어쓰기가 필터 컬럼을 갱신하지 않는다 | `TestFilterColumnsMatchData` |
| 디코딩되지 않은 행이 있어도 백필을 끝낸다 | `TestFillFilterColumnsDamagedRow` |
| 가격 없는 blob receipt에서 재동기화를 건너뛴다 | `TestUnpricedBlobGas*` 세 개 |

---

## 5. 지적과 처리

| 지적 | 처리 |
| --- | --- |
| `TestPool4NonStarvationUnderQueryEngine`의 race 200회 기록이 없다 | 조정 담당이 두 설정으로 실행했다. 통과했다. 이 테스트의 대기 확인 오류는 #413이 고쳤다 |
| 작업끼리 겹치는 경우의 테스트가 없다 | 네 개를 더했다. `TestColumnFillAndReorg`(백필 앞과 뒤의 재구성), `TestFilteredAddressListUnderBusyPool`, `TestBatchedReadsInExecutionSnapshot`, `TestReadOnlyStoreDuringColumnFill`(백필 단계마다 읽기). 백필과 롤백은 한 writer의 명령이라 동시에 돌지 않는다 |
| `CLAUDE.md`가 blob 테스트를 다른 파일 항목에 적었다 | 파일 이름을 바로잡았다 |
| `GetBlocks`의 끝 높이가 `MaxInt64`를 넘으면 빈 결과가 된다 | 그대로 둔다. 그 근처 높이는 `bigint` 열에 저장할 수 없거나 실제 체인에 없다. 코드만 읽고 내린 판단이다 |

---

## 6. 증명하지 않은 것

- 운영 DB. 일회용 DB의 기능 테스트까지만 했다(INV-8).
- 큰 표에서 migration 26의 잠금 시간, 백필 시간, WAL과 dead tuple의 양.
- 인덱스의 효과, 질의의 응답 시간과 처리량(`PERF-01`은 HOLD다). `tx_type`에는 인덱스가 없다.
- managed feed와 멀티체인 구성에서 도는 백필.
- StableNet 대납 거래의 실제 디코더로 만든 데이터에서 주소 필터가 Pebble과 같은지.
- 실제 체인의 era1 blob 아카이브.
