# V2-P3A 진행 기록 (P3A-9)

브랜치 `refactor/postgres-store-p3a-9`, 기준 main `01f5ba49`(P3A-8, #313). 범위는 `pkg/storage/postgres`와 이 문서뿐이다. P3A-10 이후는 시작하지 않았다.

## 한 일

- `reorg.go`의 메서드를 `*ReorgRepo`로, `outbox.go`의 메서드를 `*OutboxRepo`로 옮겼다. `Store`가 둘 다 임베딩한다.
- 파일은 옮기지 않았다. 수신자와 아래 본문 변경만 있다.
- `archiveOrphan`은 소비 쪽 인터페이스 `orphanArchiver`를 두었다.

## 옮긴 것

`grep -c '^func (s \*ReorgRepo)'`처럼 파일마다 센 값이다.

| 파일 | 수신자 | 개수 |
| --- | --- | --- |
| `reorg.go` | `*ReorgRepo` | 10 |
| `outbox.go` | `*OutboxRepo` | 6 |

두 파일에 `func (s *Store)`는 남지 않았다(0). `TestStoreMethodSetUnchanged`는 `testdata/store-methods.txt` 수정 없이 통과한다. 같은 이름의 메서드가 저장소 사이에 없어서 모호한 선택자는 생기지 않았다.

## 남긴 것과 이유

- **`orphanRetention`**: 필드가 코디네이터에 있다. `SetOrphanRetention`이 포트 밖에서 `pkg/app`이 단언하는 메서드라 그대로 두었다. `ReorgRepo`는 코디네이터를 임베딩해서 읽는다.
- **`s.pool.Begin`**: `undoBlock`의 한 곳이다. `.pool` 표의 `reorg.go: 1`은 그대로이고 표는 고치지 않았다.
- **`metaUint`, `setMetaUint`, `exists`, `resetGenesisTried`, `write`, `inTx`, `execLater`**: 코디네이터 메서드라 그대로다.

## 소비 쪽 인터페이스

`reorg.go`에 선언했다. `ReorgRepo`는 `Store`를 들지 않는다. 블록과 영수증을 읽는 저장소가 둘로 갈려 있어서 인터페이스도 둘이다.

```go
type ReorgRepo struct {
	*Pool4Coordinator
	blocks   reorgBlockReader
	receipts reorgReceiptReader
}

type reorgBlockReader interface {
	GetLatestHeight(ctx context.Context) (uint64, error)
	GetBlock(ctx context.Context, height uint64) (*model.Block, error)
}

type reorgReceiptReader interface {
	GetReceipt(ctx context.Context, hash common.Hash) (*model.Receipt, error)
}

type orphanArchiver interface {
	archiveOrphan(txCtx context.Context, tx pgx.Tx, h uint64, rec *port.Reorg, first bool) (*port.OrphanedBlock, error)
}

var _ orphanArchiver = (*ReorgRepo)(nil)
```

`OutboxRepo`는 코디네이터만 임베딩한다(`type OutboxRepo struct{ *Pool4Coordinator }`).

## `archiveOrphan` 호출자

호출자는 `exec_rewind.go`의 `resumeExecutionRewind` 한 곳이다. 아직 `*Store`의 메서드이므로 `Store`에 `orphans orphanArchiver` 필드를 두고 `newStore`가 `ReorgRepo`를 넣는다. P3A-11에서 `ExecutionRepo`가 이 필드를 그대로 가져가면 된다. 이 줄이 `exec_*.go`의 유일한 변경이다.

## `newStore` 변경

```diff
 	blocks := &BlockRepo{Pool4Coordinator: c}
+	receipts := &TxReceiptLogRepo{Pool4Coordinator: c, blocks: blocks}
+	reorgs := &ReorgRepo{Pool4Coordinator: c, blocks: blocks, receipts: receipts}
 	s := &Store{ ...
-		TokenRepo: tokens, BlockRepo: blocks, TxReceiptLogRepo: &TxReceiptLogRepo{Pool4Coordinator: c, blocks: blocks}}
+		TokenRepo: tokens, BlockRepo: blocks, TxReceiptLogRepo: receipts,
+		ReorgRepo: reorgs, OutboxRepo: &OutboxRepo{Pool4Coordinator: c}, orphans: reorgs}
```

`Store` 구조체에는 `*ReorgRepo`, `*OutboxRepo`, `orphans orphanArchiver`가 추가됐다.

## 본문 변경

수신자 줄과 `var _ ... = (*Store)(nil)` 두 줄(`(*ReorgRepo)(nil)`, `(*OutboxRepo)(nil)`로)을 빼면 아래뿐이다.

```diff
 reorg.go (RollbackTo)
-	latest, err := s.GetLatestHeight(ctx)
+	latest, err := s.blocks.GetLatestHeight(ctx)
-	if fork, err := s.GetBlock(ctx, to); err == nil {
+	if fork, err := s.blocks.GetBlock(ctx, to); err == nil {
-		b, err := s.GetBlock(ctx, h)
+		b, err := s.blocks.GetBlock(ctx, h)
 reorg.go (archiveOrphan)
-	b, err := s.GetBlock(txCtx, h)
+	b, err := s.blocks.GetBlock(txCtx, h)
-		r, err := s.GetReceipt(txCtx, t.Hash)
+		r, err := s.receipts.GetReceipt(txCtx, t.Hash)
 exec_rewind.go (resumeExecutionRewind)
-			ob, err := s.archiveOrphan(bound, tx, h, rec, h == marker.From.Height)
+			ob, err := s.orphans.archiveOrphan(bound, tx, h, rec, h == marker.From.Height)
```

`outbox.go`는 수신자 줄 외에 본문 변경이 없다.

## 게이트

변경 전(`01f5ba49`)과 변경 후 모두 `scripts/test-postgres.sh`의 일회용 컨테이너에서 같은 명령으로 돌렸다.

| 항목 | 변경 전 | 변경 후 |
| --- | --- | --- |
| 특성 테스트 PASS (하위 포함) | 388 | 388 |
| 리오그 E2E PASS (14개 테스트와 하위) | 16 | 16 |
| FAIL, SKIP | 0, 0 | 0, 0 |
| 통과 이름 집합 | | 두 묶음 모두 변경 전과 같다 |

특성 테스트는 `TestRollbackRestoresEveryTable`, `TestEveryTableIsUndoTracked`, `TestPortContracts`, `TestPostgresMatchesPebble`이다(`./pkg/storage/postgres ./pkg/app`). 리오그 E2E는 `pkg/app`의 `TestDEXReorg`, `TestDEXReorgWithoutOutbox`, `TestFilterChangesAcrossReorg`, `TestLiveLoopRollsBackReorg`, `TestReorgBeyondUndoStops`, `TestRestartAfterReorgRecovers`, `TestReorgEventsAndOrphans`, `TestAcquisitionQueueReorgDiscardsPreparedFork`, `TestAcquisitionQueueReorgBelowConfiguredStart`, `TestManagedRequiredParentReorg`, `TestManagedStateProofsReorg`, `TestExecutionAppFrozenWBFTIPCReorgRestartAndLostACK`, `TestManagedFeedAppReorgToMissingBootstrap`, `TestManagedFeedIndependentWorkerReorg`다.

| 명령 | 결과 |
| --- | --- |
| `go build ./...`, `go vet ./...` | 통과 |
| `GOTOOLCHAIN=go1.26.8 make lint` | 0 issues |
| `go test -count=1 ./pkg/storage/...` | ok (`pkg/storage` 127초) |
| `test-postgres.sh ./pkg/storage/postgres/... -timeout=45m` | ok, 232초 |
| race, `GOMAXPROCS=1`, `-count=200` | ok, 257초 |
| race, 기본 `GOMAXPROCS`, `-count=200` | ok, 240초 |
| `betterleaks git . --pre-commit --staged` | no leaks found |

race 대상은 `TestRollbackRestoresEveryTable`, `TestUndoByHeightGuard`, `TestExecutionRewindRejectsMissingUndoWrongRootAndLegacyBypass`다. `pkg/storage/postgres` 패키지에 `test-postgres.sh`로 돌렸다.

## 돌리지 않은 것

- 아웃박스 릴레이 쪽 `pkg/stream` race는 돌리지 않았다. 이 패키지는 인터페이스 뒤에서 호출하고, 이번 변경은 PostgreSQL 아웃박스 메서드의 수신자만 바꿨다.
- 골든 파일과 `scripts/ci_postgres_smoke.py`는 돌리지 않았다. 머지 전 CI가 덮는다.
