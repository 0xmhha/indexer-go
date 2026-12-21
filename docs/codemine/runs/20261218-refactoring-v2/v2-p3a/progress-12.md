# V2-P3A 진행 기록 (P3A-12)

브랜치 `refactor/postgres-store-p3a-12`, 기준 main `4a8b35fe`(#320). 범위는 `pkg/storage/postgres`와 이 문서뿐이다. P3A-13은 시작하지 않았다.

## 한 일

- 남은 실행 모드 파일 7개의 `func (s *Store)`를 `func (s *ExecutionRepo)`로 바꿨다. 파일은 옮기지 않았다.
- 본문은 한 줄도 바꾸지 않았다. 수신자 줄 20개가 전부다.
- 새 이음매는 없다. `newStore`도 바꾸지 않았다.
- `exec_repo.go`의 타입 주석만 현재 상태에 맞게 고쳤다(코드 변경 없음).
- 이로써 `exec_*.go`(테스트 제외)에 `func (s *Store)`가 0개다.

## 옮긴 것

`grep -c '^func (s \*ExecutionRepo)'`로 센 값이다.

| 파일 | 옮긴 메서드 |
| --- | --- |
| `exec_retention.go` | 8 |
| `exec_raw_deletion.go` | 4 |
| `exec_ingress.go` | 3 |
| `exec_ingress_archive.go` | 2 |
| `exec_inspection.go` | 1 |
| `exec_raw_coverage.go` | 1 |
| `exec_retention_release.go` | 1 |
| 합계 | 20 |

- `ExecutionRepo` 메서드는 P3A-11의 47개에 20개를 더해 모두 67개다(`exec_*.go` 30개 파일, 테스트 제외).
- 호출하는 쪽은 `Store`가 `*ExecutionRepo`를 임베딩하므로 그대로 닿는다.

## 이음매

- 새로 만든 것이 없다. 옮긴 메서드가 다른 저장소의 `Store` 메서드를 부르는 곳이 없어 컴파일이 수정 없이 통과했다.
- `s.blocks`, `s.receipts`, `s.orphans`로 바꾼 호출도 없다.

## 본문 변경

0줄이다. `git diff -U0`의 변경 40줄(+20/-20)은 모두 수신자 줄이다. 형태는 다음 하나뿐이다.

```diff
-func (s *Store) X(...
+func (s *ExecutionRepo) X(...
```

## 테스트 표

- `TestStoreMethodSetUnchanged`는 수정 없이 통과한다. `testdata/store-methods.txt`도 그대로다.
- `TestRepositoriesDoNotTouchPool`은 수정 없이 통과한다. `.pool` 표를 바꾸지 않았다.

## 게이트

변경 전(`4a8b35fe`)과 변경 후를 같은 명령으로 `scripts/test-postgres.sh`에서 돌렸다.

| 항목 | 변경 전 | 변경 후 |
| --- | --- | --- |
| 특성 테스트 PASS (하위 포함) | 388 | 388 |
| `Test.*Execution.*` PASS (하위 포함) | 140 | 140 |
| FAIL, SKIP | 0, 0 | 0, 0 |
| 통과 이름 집합 | | 두 묶음 모두 변경 전과 같다 |

- 체크리스트의 테스트 파일 4개(`exec_retention_test.go`, `exec_raw_deletion_test.go`, `exec_ingress_test.go`, `exec_inspection_test.go`)에는 최상위 테스트가 21개 있다. 변경 후 PostgreSQL에서 하위 포함 42 PASS, FAIL과 SKIP 0이다. 같은 21개가 변경 전에도 통과했다.
- `make test-ci-postgres-short`: 11개 PASS, skip 0.
- `go build ./...`, `go vet ./...`: 통과.
- `GOTOOLCHAIN=go1.26.8 make lint`: 0 issues.
- `go test -count=1 ./pkg/storage/...`: ok.
- `test-postgres.sh ./pkg/storage/postgres/... -timeout=45m`: ok, 298초.
- 같은 명령에 `-race`: ok, 236초.
- race, `GOMAXPROCS=1`, `-count=200`: ok, 1026초.
- race, 기본 `GOMAXPROCS`, `-count=200`: ok, 987초.

`-count=200` 대상은 수신자를 바꾼 8개다. `TestExecutionRetentionDurablePermitRequiresFinalFresh`, `TestExecutionRetentionSupervisorRequiresLivePendingPermit`, `TestExecutionRetentionDrainsReadLeaseAndCancel`, `TestExecutionRetentionPendingFenceAndExactCompletion`, `TestExecutionRawDeletionPendingBlocksOtherMaintenance`, `TestExecutionRawDeletionCommitsAuthorizationBeforeCallbackAndRequiresExactCompletion`, `TestExecutionIngressOwnerPinsPolicyBeforeNativeAndRejectsDowngrade`, `TestExecutionIngressArchiveAtomicRollbackAndExactPublicationCoverage`.

뺀 13개는 시간 때문이다. 최상위 테스트 21개 중 위 8개만 200번 돌렸다. 나머지 13개는 변경 후 일반 실행과 `-race` 한 번씩은 통과했다.

- `TestExecutionIngressArchiveRequiredInTheSameBoundBlocksPart`
- `TestExecutionIngressInspectionKeepsPendingRawEvidenceAndRejectsIncompleteArtifact`
- `TestExecutionIngressInspectionObservesPendingAndCancellation`
- `TestExecutionIngressInspectionUsesExistingReadOnlySnapshot`
- `TestExecutionIngressInspectionUsesReservedReaderAndReturnsItsLoan`
- `TestExecutionIngressOwnerBindsActualIdentityOnceAndPreservesOnFailure`
- `TestExecutionIngressOwnerBlocksLegacyClearAfterConfigRemoval`
- `TestExecutionIngressOwnerCannotAdoptExistingUnpublishedParts`
- `TestExecutionIngressOwnerRefusesMissingPinnedRowAndInvalidAdoption`
- `TestExecutionMatchedBackupRequiresExactLivePermitPublicationAndFinalFresh`
- `TestExecutionRawDeletionRefusesUnpublishedForkCorruptionAndWrongACK`
- `TestExecutionRetentionRefusesPartialOrUnverifiedBaseline`
- `TestExecutionRetentionRejectedEvidenceAndFreshRollback`

## 돌리지 않은 것

- `pkg/app` 전체 PostgreSQL 스위트와 골든 갱신은 돌리지 않았다. 특성 테스트 4개만 돌렸다. 머지 전 CI가 덮는다.
