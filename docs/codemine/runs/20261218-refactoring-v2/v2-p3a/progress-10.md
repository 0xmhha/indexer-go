# V2-P3A 진행 기록 (P3A-10)

브랜치 `refactor/postgres-store-p3a-10`, 기준 main `fd7d8a4a`(P3A-9, #315). 범위는 `pkg/storage/postgres`와 이 문서뿐이다. P3A-11 이후는 시작하지 않았다.

## 한 일

- 상태·읽기·가시성 파일 16개의 `func (s *Store)`를 `func (s *ExecutionRepo)`로 바꿨다. `Store`가 `*ExecutionRepo`를 임베딩한다.
- `ExecutionRepo` 타입은 새 파일 `exec_repo.go`에 둔다. 파일은 옮기지 않았다.
- `loadExecutionMode`, `executionReadBound`는 `exec_read.go`에 남기고 `*Pool4Coordinator` 수신자 그대로다. `ExecutionSnapshotsEnabled`도 코디네이터 메서드라 그대로다.

## 옮긴 것

`grep -c '^func (s \*ExecutionRepo)'`로 파일마다 센 값이다.

| 파일 | `*ExecutionRepo` | 이동 후 `*Store` |
| --- | --- | --- |
| `exec_core.go` | 3 | 0 |
| `exec_control.go` | 4 | 0 |
| `exec_read.go` | 2 (`ReadSnapshot`, `executionReadConnection`) | 0 |
| `exec_state.go` | 3 | 0 |
| `exec_visible_state.go` | 4 | 0 |
| `exec_accounts.go` | 2 | 0 |
| `exec_balance.go` | 3 | 0 |
| `exec_storage.go` | 2 | 0 |
| `exec_contracts.go` | 2 | 0 |
| `exec_proofs.go` | 1 | 0 |
| `exec_proofs_read.go` | 1 | 0 |
| `exec_blobs.go` | 1 | 0 |
| `exec_blobs_read.go` | 1 | 0 |
| `exec_calls.go` | 2 | 0 |
| `exec_call_range.go` | 1 | 0 |
| `exec_consensus.go` | 1 | 0 |
| 합계 | 33 | 0 |

`exec_read.go`에는 `*Pool4Coordinator` 메서드 3개가 남는다(`loadExecutionMode`, `executionReadBound`, `ExecutionSnapshotsEnabled`).

## 남긴 것과 이유

- **2/3, 3/3 파일**: `exec_bootstrap`, `exec_confirm`, `exec_parts`, `exec_publish`, `exec_reorg_check`, `exec_rewind*`, `exec_retention*`, `exec_ingress*`, `exec_raw_*`, `exec_inspection`은 그대로 `*Store`다.
- **`exec_call_orphans.go`**: 메서드가 없고 패키지 함수뿐이라 바꿀 것이 없다. 계획서 3개 묶음 어디에도 이름이 없다.
- **`orphans` 필드**: `Store`에 그대로 있다. 호출자 `resumeExecutionRewind`가 `exec_rewind.go`(2/3)에 있어서 P3A-11에서 옮긴다.
- **`.pool` 표**: 파일 사이로 직접 접근이 옮겨가지 않아 고치지 않았다. `TestRepositoriesDoNotTouchPool`은 수정 없이 통과한다.
- **`testdata/store-methods.txt`**: 수정하지 않았다. 같은 이름의 메서드가 저장소 사이에 없어 모호한 선택자는 없다.

## 소비 쪽 인터페이스

`exec_repo.go`에 선언했다. `ExecutionRepo`는 `Store`를 타입으로 들지 않는다.

```go
type ExecutionRepo struct {
	*Pool4Coordinator
	blocks    executionBlocks
	receipts  executionReceipts
	lifecycle executionLifecycle
}

type executionBlocks interface {
	GetBlock(ctx context.Context, height uint64) (*model.Block, error)
	GetLatestHeight(ctx context.Context) (uint64, error)
	SetLatestHeight(ctx context.Context, height uint64) error
}

type executionReceipts interface {
	SetReceipt(ctx context.Context, r *model.Receipt) error
	GetLogsByBlock(ctx context.Context, blockNumber uint64) ([]*model.Log, error)
	IndexLogs(ctx context.Context, logs []*model.Log) error
}

type executionLifecycle interface {
	rewindWriteAllowed(ctx context.Context) error
	executionFullCoverage(ctx context.Context, height uint64) (bool, error)
}
```

`executionLifecycle`의 두 메서드는 2/3 파일(`exec_rewind.go`, `exec_bootstrap.go`)에 있고 아직 `*Store` 메서드다. 이 인터페이스 값으로 `Store` 자신이 들어간다. `AddressRepo`의 `execution: s`와 같은 방식이다. P3A-11에서 두 메서드가 `ExecutionRepo`로 오면 이 인터페이스와 필드를 지운다.

## `newStore` 변경

```diff
 type Store struct {
 	...
 	*OutboxRepo
+	*ExecutionRepo
 
+	// The execution methods that moved take blocks and receipts through
+	// consumer interfaces, and the rewind and coverage checks of the files
+	// still on Store (executionLifecycle) until those move too.
+	s.ExecutionRepo = &ExecutionRepo{Pool4Coordinator: c, blocks: blocks, receipts: receipts, lifecycle: s}
 	s.AddressRepo = &AddressRepo{...}
```

## 본문 변경

수신자 줄을 빼면 14줄이다. 모두 `Store`의 다른 메서드를 부르던 호출이다.

```diff
 exec_blobs_read.go
-		b, e := s.GetBlock(ctx, height)
+		b, e := s.blocks.GetBlock(ctx, height)
 exec_consensus.go
-	if err := s.rewindWriteAllowed(ctx); err != nil {
+	if err := s.lifecycle.rewindWriteAllowed(ctx); err != nil {
 exec_contracts.go
-		full, e := s.executionFullCoverage(ctx, height)
+		full, e := s.lifecycle.executionFullCoverage(ctx, height)
 exec_control.go
-		block, err := s.GetBlock(bound, cfg.Anchor.Height)
+		block, err := s.blocks.GetBlock(bound, cfg.Anchor.Height)
-		if h, err := s.GetLatestHeight(bound); err == nil && h != cfg.Anchor.Height {
+		if h, err := s.blocks.GetLatestHeight(bound); err == nil && h != cfg.Anchor.Height {
-		if err := s.SetLatestHeight(bound, cfg.Anchor.Height); err != nil {
+		if err := s.blocks.SetLatestHeight(bound, cfg.Anchor.Height); err != nil {
 exec_core.go
-		if err := s.SetReceipt(ctx, r); err != nil {
+		if err := s.receipts.SetReceipt(ctx, r); err != nil {
-	existing, err := s.GetLogsByBlock(ctx, height)
+	existing, err := s.receipts.GetLogsByBlock(ctx, height)
-	return s.IndexLogs(ctx, logs)
+	return s.receipts.IndexLogs(ctx, logs)
 exec_proofs_read.go
-		block, e := s.GetBlock(ctx, in.Height)
+		block, e := s.blocks.GetBlock(ctx, in.Height)
 exec_state.go
-		anchor, err := s.GetBlock(bound, b.Ref.Height)
+		anchor, err := s.blocks.GetBlock(bound, b.Ref.Height)
-		full, e := s.executionFullCoverage(ctx, height)
+		full, e := s.lifecycle.executionFullCoverage(ctx, height)
 exec_storage.go
-		full, e := s.executionFullCoverage(ctx, height)
+		full, e := s.lifecycle.executionFullCoverage(ctx, height)
-					full, e := s.executionFullCoverage(ctx, c.Anchor.Height)
+					full, e := s.lifecycle.executionFullCoverage(ctx, c.Anchor.Height)
```

호출 대상과 인자는 같다. 이 호출들은 이전에 `Store`의 임베딩으로 `BlockRepo`, `TxReceiptLogRepo`, `Store`의 메서드에 닿았고 지금은 같은 값에 필드로 닿는다.

## 게이트

변경 전(`fd7d8a4a`)과 변경 후를 같은 명령으로 `scripts/test-postgres.sh`의 일회용 컨테이너에서 돌렸다.

| 항목 | 변경 전 | 변경 후 |
| --- | --- | --- |
| 특성 테스트 PASS (하위 포함) | 387 | 387 |
| `Test.*Execution.*` 140개 이름 PASS | 140 | 140 |
| FAIL, SKIP | 0, 0 | 0, 0 |
| 통과 이름 집합 | | 두 묶음 모두 변경 전과 같다 |

특성 테스트는 `TestPortContracts`, `TestPostgresMatchesPebble`, `TestRollbackRestoresEveryTable`이다(`./pkg/storage/postgres ./pkg/app`). 실행 테스트는 `pkg/storage/postgres`의 `_test.go`에서 `grep`한 `Test*Execution*` 이름 전체(PASS 140은 하위 테스트 포함)다.

| 명령 | 결과 |
| --- | --- |
| `go build ./...`, `go vet ./...` | 통과 |
| `GOTOOLCHAIN=go1.26.8 make lint` | 0 issues |
| `go test -count=1 ./pkg/storage/...` | ok (`pkg/storage` 93초) |
| `test-postgres.sh ./pkg/storage/postgres/...` | ok, 161초 |
| `test-postgres.sh ./pkg/storage/postgres/... -race` | ok, 174초 |
| race, `GOMAXPROCS=1`, `-count=200` | ok, 643초 |
| race, 기본 `GOMAXPROCS`, `-count=200` | ok, 579초 |

`-count=200` 대상은 수신자를 바꾼 가시성·읽기 테스트 7개다. `TestExecutionVisibleStateUsesPublishedHistoryAndReportsCoverage`, `TestExecutionReadHidesUnpublishedCoreEveryLookup`, `TestExecutionReadSnapshotRetainsVisibleGenerationDuringPublication`, `TestExecutionReadSnapshotReservedSlotParallelCancelAndRewind`, `TestExecutionReadSnapshotUsesReservedFourthSlotAndRejectsWrites`, `TestExecutionReadSnapshotClosesAbandonedRowsAndRejectsRetainedContext`, `TestExecutionReadSnapshotCancellationJoinsActiveSQL`다.

## 돌리지 않은 것

- 골든 파일과 `scripts/ci_postgres_smoke.py`의 스모크 11개는 돌리지 않았다. 머지 전 CI가 덮는다.
- `pkg/app` 전체 PostgreSQL 스위트는 특성 테스트 3개만 돌렸다.
