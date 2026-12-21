# V2-P3A 진행 기록 (P3A-11)

브랜치 `refactor/postgres-store-p3a-11`, 기준 main `9a233c3e`(P3A-10, #317). 범위는 `pkg/storage/postgres`와 이 문서뿐이다. P3A-12는 시작하지 않았다.

## 한 일

- 쓰기 파트·공개·확인·부트스트랩·되감기 파일 7개의 `func (s *Store)`를 `func (s *ExecutionRepo)`로 바꿨다. 파일은 옮기지 않았다.
- 임시 이음매 `executionLifecycle` 인터페이스와 `lifecycle` 필드를 지웠다. 두 메서드가 `ExecutionRepo`로 왔으므로 직접 호출한다.
- `orphans orphanArchiver` 필드를 `Store`에서 `ExecutionRepo`로 옮겼다. `resumeExecutionRewind`가 쓴다.
- `executionBlocks`에 `SetBlock`을 더했다. `exec_bootstrap.go`가 `BlockRepo.SetBlock`을 부른다.

## 옮긴 것

`grep -c '^func (s \*ExecutionRepo)'`로 파일마다 센 값이다.

| 파일 | `*ExecutionRepo` 메서드 | 패키지 함수(그대로) |
| --- | --- | --- |
| `exec_parts.go` | 1 (`WriteExecutionPart`) | 0 |
| `exec_publish.go` | 1 (`CommitExecution`) | 0 |
| `exec_confirm.go` | 1 (`ConfirmExecution`) | 0 |
| `exec_bootstrap.go` | 3 (`ExecutionBootstrapStatus`, `BootstrapExecution`, `executionFullCoverage`) | 1 |
| `exec_reorg_check.go` | 2 | 1 |
| `exec_rewind.go` | 5 (`ExecutionRewindStatus`, `rewindWriteAllowed`, `BeginExecutionRewind`, `ResumeExecutionRewind`, `resumeExecutionRewind`) | 3 |
| `exec_rewind_state.go` | 1 | 0 |
| 합계 | 14 | 5 |

- `ExecutionRepo` 메서드는 P3A-10의 33개에 14개를 더해 47개다.
- `exec_*.go`에서 `*Store`로 남은 메서드는 20개다. P3A-12 대상이다: `exec_retention.go` 8, `exec_raw_deletion.go` 4, `exec_ingress.go` 3, `exec_ingress_archive.go` 2, `exec_inspection.go` 1, `exec_raw_coverage.go` 1, `exec_retention_release.go` 1.
- 3/3 파일은 건드리지 않았다. 이 파일들이 옮겨진 메서드를 부르는 곳은 `Store`가 `*ExecutionRepo`를 임베딩해 그대로 닿는다.

## 이음매

- **지운 것**: `executionLifecycle`(`rewindWriteAllowed`, `executionFullCoverage`)와 `ExecutionRepo.lifecycle` 필드. 호출 5곳(`exec_consensus`, `exec_contracts`, `exec_state`, `exec_storage` 2곳)이 `s.lifecycle.x`에서 `s.x`로 돌아왔다.
- **옮긴 것**: `Store.orphans`가 `ExecutionRepo.orphans`가 됐다. 타입은 `orphanArchiver`(`reorg.go`) 그대로다.
- **새로 만든 것**: 없다. 옮긴 메서드가 3/3 파일의 `*Store` 메서드를 부르는 곳이 없어 임시 인터페이스를 더하지 않았다(컴파일로 확인했다).

## `newStore` 변경

```diff
 type Store struct {
 	...
 	*ExecutionRepo
-
-	// orphans is how the execution rewind archives the blocks it rolls
-	// back (the ReorgRepo); ExecutionRepo takes it as a field.
-	orphans orphanArchiver
 }
-		ReorgRepo: reorgs, OutboxRepo: &OutboxRepo{Pool4Coordinator: c}, orphans: reorgs}
+		ReorgRepo: reorgs, OutboxRepo: &OutboxRepo{Pool4Coordinator: c}}
-	// The execution methods that moved take blocks and receipts through
-	// consumer interfaces, and the rewind and coverage checks of the files
-	// still on Store (executionLifecycle) until those move too.
-	s.ExecutionRepo = &ExecutionRepo{Pool4Coordinator: c, blocks: blocks, receipts: receipts, lifecycle: s}
+	// The execution methods that moved take blocks, receipts and the orphan
+	// archive through consumer interfaces.
+	s.ExecutionRepo = &ExecutionRepo{Pool4Coordinator: c, blocks: blocks, receipts: receipts, orphans: reorgs}
```

## 본문 변경

수신자와 이음매 호출을 빼면 4줄이다. 모두 `Store`의 임베딩으로 `BlockRepo`에 닿던 호출이다. 호출 대상과 인자는 같다.

```diff
 exec_bootstrap.go
-				if e = s.SetBlock(bound, b); e != nil {
+				if e = s.blocks.SetBlock(bound, b); e != nil {
-				return s.SetLatestHeight(bound, m.Ref.Height)
+				return s.blocks.SetLatestHeight(bound, m.Ref.Height)
 exec_publish.go
-		if err := s.SetLatestHeight(bound, p.Ref.Height); err != nil {
+		if err := s.blocks.SetLatestHeight(bound, p.Ref.Height); err != nil {
 exec_rewind.go
-	if err := s.SetLatestHeight(bound, marker.Target.Height); err != nil {
+	if err := s.blocks.SetLatestHeight(bound, marker.Target.Height); err != nil {
```

`s.orphans.archiveOrphan(...)`(`exec_rewind.go` 251번 줄)은 줄을 바꾸지 않았다. 필드가 `Store`에서 `ExecutionRepo`로 옮겨 가서 같은 표기로 닿는다.

수신자 변경은 14줄이다(위 표의 메서드 14개). 이음매 호출 복원은 5줄이다(앞 절). 코멘트와 `exec_repo.go` 선언 변경은 `git diff -M`로 본다.

## 공개 순서 증명

`git diff -M -U0 pkg/storage/postgres/exec_publish.go`의 결과는 두 곳뿐이다.

```diff
@@ -17 +17 @@
-func (s *Store) CommitExecution(...
+func (s *ExecutionRepo) CommitExecution(...
@@ -128 +128 @@
-		if err := s.SetLatestHeight(bound, p.Ref.Height); err != nil {
+		if err := s.blocks.SetLatestHeight(bound, p.Ref.Height); err != nil {
```

- 128번 줄은 `apply(bound)` 바로 다음의 같은 위치다. `fresh(bound)`보다 앞이고, 호출 대상과 인자가 같다.
- `fresh(bound)` 호출(148번 줄)부터 `tx.Commit`, `bt.done = true`, 반환까지 163번 줄까지 변경이 0이다.
- 순서는 그대로 마지막 정본 읽기(`fresh`), 세대 펜스(`scanActiveExecutionControl` 재확인), `COMMIT`이다. 정확한 ACK는 이 함수 밖의 호출자가 한다.
- `exec_parts.go`, `exec_confirm.go`는 수신자 줄 한 곳만 바뀌었다.

## 테스트 표

- `TestStoreMethodSetUnchanged`는 수정 없이 통과한다. `testdata/store-methods.txt`도 그대로다.
- `TestRepositoriesDoNotTouchPool`은 수정 없이 통과한다. 파일 사이로 `.pool` 직접 접근이 옮겨 가지 않았다.

## 게이트

변경 전(`9a233c3e`, 별도 worktree)과 변경 후를 같은 명령으로 `scripts/test-postgres.sh`에서 돌렸다.

| 항목 | 변경 전 | 변경 후 |
| --- | --- | --- |
| 특성 테스트 PASS (하위 포함) | 388 | 388 |
| `Test.*Execution.*` PASS (하위 포함) | 140 | 140 |
| FAIL, SKIP | 0, 0 | 0, 0 |
| 통과 이름 집합 | | 두 묶음 모두 변경 전과 같다 |

특성 테스트는 `TestPortContracts`, `TestPostgresMatchesPebble`, `TestRollbackRestoresEveryTable`, `TestEveryTableIsUndoTracked`이다(`./pkg/storage/postgres ./pkg/app`).

| 명령 | 결과 |
| --- | --- |
| `make test-ci-postgres-short` | 11개 이름 PASS, skip 0 |
| `go build ./...`, `go vet ./...` | 통과 |
| `GOTOOLCHAIN=go1.26.8 make lint` | 0 issues |
| `go test -count=1 ./pkg/storage/...` | ok (`pkg/storage` 177초) |
| `test-postgres.sh ./pkg/storage/postgres/... -timeout=45m` | ok, 185초 |
| `test-postgres.sh ./pkg/storage/postgres/... -race` | ok, 182초 |
| race, `GOMAXPROCS=1`, `-count=200` | ok, 683초 |
| race, 기본 `GOMAXPROCS`, `-count=200` | ok, 830초 |

`-count=200` 대상은 수신자를 바꾼 7개다. `TestExecutionRewindReadAdmissionFence`(`exec_rewind_concurrency_test.go`), `TestExecutionPublicationSevenPartsFreshAndAtomicVisibility`, `TestExecutionPublicationFailureNeverPublishesOrLeavesFeature`, `TestExecutionPublicationIncompleteAndGenerationRejectedBeforeCallbacks`, `TestExecutionPublicationPostFreshGenerationFenceAndQueuedError`, `TestExecutionConfirmationLostACKAndCanonicalOlderGeneration`, `TestExecutionConfirmationFreshFailureFenceAndUnpublished`.

## 돌리지 않은 것

- 골든 파일 갱신과 `pkg/app` 전체 PostgreSQL 스위트는 돌리지 않았다. 특성 테스트 4개만 돌렸다. 머지 전 CI가 덮는다.
- 되감기 오류 주입 테스트(`exec_rewind_fault_test.go`)는 `-count=200`에서 뺐다. 일반 `-race` 한 번은 통과했다.
