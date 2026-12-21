# V2-P3A checklist

항목 하나가 커밋 하나 크기다. 끝낸 항목은 `progress.md`에 커밋 해시와 실행 명령을 적는다. 본문 변경 없는 이동 커밋은 `git diff -M --stat`으로 이동 비율을 함께 적는다.

PG 표시는 `scripts/test-postgres.sh`(Docker 일회용 컨테이너) 또는 `INDEXER_TEST_POSTGRES`가 필요하다는 뜻이다.

## P3A-0 증명 도구 (PG)

- [ ] 착수 때 `git rev-parse HEAD`가 `1d6f8ee` 이후 main인지 확인하고 `plan.md` 2장의 숫자(306, 259, 62, 275)를 다시 센다.
- [x] `Open`(`store.go:85-136`)에서 `Store` 조립을 `newStore(pool, schema, opts)`로 뽑는다. 동작 변경 없음.
- [x] 테스트 전용 `countingTracer`(`QueryTracer`와 `BatchTracer`)와 `openCountingStore`를 만든다. 운영 코드의 `queryObserver`는 건드리지 않는다.
- [x] `TestStoreMethodSetUnchanged`와 `testdata/store-methods.txt`(HEAD 기준 공개 메서드 259개)를 만든다.
- [x] `TestOnlyOnePoolIsCreated`(AST)를 만든다.
- [x] RED 테스트를 쓴다. `TestGetTransactionsOneRoundTrip`, `TestGetReceiptsOneRoundTrip`, `TestSingleWritesShareOneBatch`. 실제로 실패하는 출력(100회, 건수만큼)을 `progress.md`에 붙인다.
- [x] HEAD에서 `porttest.Run`, `TestPostgresMatchesPebble`, 골든 3종, 스모크 11개를 돌려 기준 통과 수와 Skip 수를 기록한다.

## P3A-1 배치 조회 (PG)

- [x] 옛 루프 구현을 `batch_reference_test.go`에 복사한다.
- [x] `TestBatchReadsMatchLoop`, `TestBatchReadsFirstErrorByIndex`를 쓴다(중복, 누락, 손상 `data`, 빈 입력, 10,001개).
- [x] `GetTransactions`를 `ANY($1)` 한 쿼리로 바꾼다(`blocks.go:250`). `exec_visible_transactions` 뷰를 쓴다.
- [x] `GetReceipts`를 바꾼다(`blocks.go:268`). `exec_visible_receipts` 뷰를 쓴다.
- [x] `maxHashesPerQuery = 10000` 상수와 doc comment를 쓴다.
- [x] RED 테스트가 GREEN이 되는 출력(1회)을 기록한다.
- [x] `porttest` `BatchReads`, `BatchReadsReportMissing`이 통과한다.
- [x] 호출부 `unbounded_queries.go:147`, `resolvers_address.go:129`의 동작이 그대로임을 `pkg/api/graphql` 테스트로 확인한다.

## P3A-2 queueExec (PG)

- [x] `queueExec`를 `pending.go`에 만든다(`sendBatch`의 `pendingTx` 분기와 같은 방식).
- [x] `TestQueueExecReadsOwnWrites`, `TestQueueExecOutsideBlockTxIsAtomic`, `TestQueueExecErrorFailsCommit`을 쓴다.
- [x] `userop.go:112`를 바꾼다.
- [x] `setcode.go:115`, `setcode.go:202`를 바꾼다.
- [x] `tokens.go:67, 73, 87, 151`을 바꾼다.
- [x] `address.go:138, 309, 317`을 바꾼다.
- [x] 결과를 읽는 `Exec`(`blocks.go:54-59`, `exec_contracts.go:129`, `capture.go:270`)를 바꾸지 않았음을 `git diff`로 확인한다.
- [x] `TestSingleWritesShareOneBatch`가 GREEN이다. 지점별 왕복 전후 수를 표로 기록한다. 늘어난 지점이 0이어야 한다.
- [x] 오류 시점 차이를 호출부에서 찾는다. 오류 문자열이나 메서드 이름에 의존하는 곳을 `grep`으로 확인하고 결과를 기록한다.
- [x] `TestExecutionPublicationPostFreshGenerationFenceAndQueuedError`와 `opsguard` 분류 테스트가 통과한다.

## P3A-3 Coordinator 추출 (PG, race)

- [x] `Pool4Coordinator`를 만들고 `Store`가 임베딩한다. 필드를 옮긴다.
- [x] `owner` 타입과 비교를 바꾼다: `store.go:182`, `BeginBlock`, `exec_read.go:30, 74, 83, 94`, `query_reader.go`, `exec_raw_deletion.go:20, 131, 152`, `exec_bootstrap.go:48`, `exec_confirm.go:36`, `exec_control.go:115`, `exec_parts.go:77`, `exec_publish.go:34`, `exec_retention_release.go:55`.
- [x] `exists`, `count`, `metaUint`, `setMetaUint`를 Coordinator로 올린다.
- [x] `MaxConns != 4` 검사 6곳(`exec_parts.go:24`, `exec_state.go:77`, `exec_control.go:89`, `exec_confirm.go:24`, `exec_publish.go:27`, `exec_rewind.go:52`)의 줄이 그대로임을 `git diff`로 확인한다.
- [x] `TestRepositoriesDoNotTouchPool`을 만들고 현재 직접 `.pool` 참조 목록을 허용 목록으로 고정한다.
- [x] 전체 테스트 파일이 컴파일된다(`go vet ./pkg/storage/postgres/`).
- [x] 대상 지정 `GOMAXPROCS=1 go test -race -count=200 -run '^(TestReservedQueryIOCancellation|TestExecutionReadSnapshotReservedSlotParallelCancelAndRewind|TestGenesisLookup)$' ./pkg/storage/postgres`를 한 번 통과한다.

## P3A-4 DexAggRepo (PG)

- [x] `dex.go`, `agg.go`, `records.go`의 수신자를 `*DexAggRepo`로 바꾼다. 본문 변경 0.
- [x] `Store`에 임베딩을 추가한다. `TestStoreMethodSetUnchanged` 통과.
- [x] 5.3 게이트 통과. 특히 `porttest`의 Dex, Aggregates, Records.

## P3A-5 KVRepo, CaptureRepo (PG)

- [x] `kv.go`(9)를 `*KVRepo`로. `exists` 호출은 Coordinator 도우미로 바뀐다.
- [x] `capture.go`, `projection_durability.go`, `capacity.go`(10)를 `*CaptureRepo`로.
- [x] 캡처 테스트(`capture_test.go`, `capture_batch_test.go`, `capture_publication_test.go`, `projection_durability_test.go`)가 통과한다.
- [x] 5.3 게이트 통과. 특히 `porttest` KV, FeatureState.

## P3A-6 AARepo, ContractRepo (PG)

- [x] `userop.go`, `setcode.go`, `module.go`(53)를 `*AARepo`로.
- [x] `contracts.go`(13)를 `*ContractRepo`로. `count` 호출은 Coordinator 도우미.
- [x] 5.3 게이트 통과. 특히 `porttest` UserOp, SetCode, ModuleIndex, ABI, Verification, Search.

## P3A-7 TokenRepo, AddressRepo (PG)

- [x] `tokens.go`(14)를 `*TokenRepo`로.
- [x] `address.go`, `historical.go`(38)와 `PrefetchBalances`, genesis 도우미를 `*AddressRepo`로.
- [x] `executionBalance`, `executionBalanceHistory` 호출을 소비 쪽 인터페이스로 바꾼다. 퍼사드를 import하지 않는다.
- [x] `TestGenesisLookup`, `TestTokenMetadataFetched`, `TestTransactionCount`, `TestPrefetchBalances`가 통과한다.
- [x] 5.3 게이트 통과.

## P3A-8 TxReceiptLogRepo, BlockRepo (PG)

- [x] `blocks.go`를 블록 부분과 거래·영수증 부분의 두 파일로 가른다. 가르기 전 커밋에서 파일 이동만 한다.
- [x] 블록 메서드와 `block_window.go`, `indexing.go`를 `*BlockRepo`로.
- [x] 거래·영수증 메서드와 `logs.go`(7)를 `*TxReceiptLogRepo`로. 블록 조회가 필요하면 `blockReader` 인터페이스를 주입한다.
- [x] `AddTransactionToAddressIndex`, `GetTransactionsByAddress*`는 `AddressRepo`에 둔다.
- [x] `TestTransactionCount`, `TestQueryObservations`가 통과한다.
- [x] 5.3 게이트 통과.

## P3A-9 ReorgRepo, OutboxRepo (PG)

- [x] `reorg.go`(10)를 `*ReorgRepo`로. `outbox.go`(6)를 `*OutboxRepo`로.
- [x] `archiveOrphan`(`ExecutionRepo`가 부름)의 소비 쪽 인터페이스를 둔다.
- [x] `TestRollbackRestoresEveryTable`, `TestEveryTableIsUndoTracked`와 리오그 E2E(`pkg/app`)가 통과한다.

## P3A-10 ExecutionRepo 1/3 (PG, race)

- [x] 상태·읽기·가시성 파일의 수신자만 `*ExecutionRepo`로 바꾼다. `git diff -M`에서 본문 변경은 소비 쪽 인터페이스 호출 14줄뿐이다(progress-10).
- [x] `exec_read.go`의 `loadExecutionMode`, `executionReadBound`는 Coordinator에 남긴다.
- [x] `go test -race ./pkg/storage/postgres/...` 통과.

## P3A-11 ExecutionRepo 2/3 (PG, race)

- [x] 쓰기 파트·공개·확인·되감기 파일을 옮긴다. 수신자 외 본문 변경은 소비 쪽 인터페이스 호출 4줄뿐이다(progress-11).
- [x] `exec_publish.go:93-163`의 `fresh → fence → COMMIT` 순서 diff가 0이다. 구간 안의 변경은 128번 줄 한 곳이고 `fresh` 앞의 `apply` 쪽이다(progress-11).
- [x] `make test-ci-postgres-short`의 11개 전원 통과, Skip 0.
- [x] `go test -race ./pkg/storage/postgres/...` 통과(`exec_rewind_concurrency_test.go` 포함).
- [x] 임시 이음매 `executionLifecycle`을 지우고 `orphans`를 `ExecutionRepo`로 옮긴다.

## P3A-12 ExecutionRepo 3/3 (PG, race)

- [x] 보존·수집·원본 삭제·검사 파일을 옮긴다. 본문 변경 0.
- [x] `exec_retention_test.go`, `exec_raw_deletion_test.go`, `exec_ingress_test.go`, `exec_inspection_test.go` 통과.

## P3A-13 퍼사드 정리 (PG, race)

- [x] `TestStoreIsFacadeOnly`: `store.go` 밖과 안 모두에서 본문 있는 `(s *Store)` 메서드가 0건이다(`Open`, `Close` 제외).
- [x] `TestStoreMethodSetUnchanged`가 `testdata/store-methods.txt` 수정 없이 통과한다.
- [x] `TestPostgresMatchesPebble`, 골든 3종, `porttest.Run`, 스모크 11개, `go test -race ./pkg/storage/postgres/...`를 마지막으로 한 번 더 통과한다.
- [x] `git diff --stat main...HEAD`에 `pkg/execution/`, `pkg/fetch/`, `execwire/`, `x/`, `pkg/core/port/`가 없다.
- [x] `docs/ARCHITECTURE.md`의 PostgreSQL Store 설명을 새 구조로 고친다. `CLAUDE.md`는 오케스트레이터가 고친다.
- [x] `progress.md`에 5요소(Tested Source, 명령, 건수와 Skip, RED→GREEN, 증명하지 않는 범위)를 쓴다.
