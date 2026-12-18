# V2-P2-f2a 검증 기록

## 1. 결론

지정한 검증 명령은 모두 통과했다. 실패와 Skip은 없고, race 경고도 없다.

새 특성화 테스트 중 10초를 넘는 것은 없다. 가장 긴 것은 StableNet 중단·복구 테스트로 3.9~7.8초였다. 그래서 `-short` 가드는 지금 필요 없다. 이 테스트들은 CI 짧은 검사에서도 돈다.

- 대상: 브랜치 `test/native-store-characterization`, 커밋 `76f0f14`(main `b29b71f` 위).
- 환경: darwin/arm64, 로컬 `go1.26.12`, lint는 `GOTOOLCHAIN=go1.26.8`(golangci-lint 2.14.0). 다른 에이전트 약 10개와 호스트를 나눠 썼다.
- 샌드박스 안에서는 Go 캐시를 쓸 수 없어 go와 make 명령은 샌드박스 밖에서 실행했다.
- 로그는 `$TMPDIR/v2-p2-f2a-review-<이름>.log`에 남겼다.

---

## 2. 실행 결과

| 명령 | 위치 | 결과 | 시간 |
| --- | --- | --- | --- |
| `go build ./...`, `go vet ./...` | 루트 | EXIT=0 | 20.8s |
| `go build ./...`, `go vet ./...` | `x/stablenet/executor` | EXIT=0 | 6.9s |
| `GOTOOLCHAIN=go1.26.8 make lint` | 루트 | EXIT=0, `0 issues.`(첫 시도에 통과) | 14s |
| `golangci-lint run ./...` | `x/stablenet/executor` | EXIT=0, `0 issues.`(CI의 모듈별 lint 단계와 같다) | 6s |
| `go test -count=1 ./x/arc/nativestore/...` | 루트 | EXIT=0, 21 통과, 0 실패, 0 Skip | 5.1s |
| `go test -count=1 ./nodestore/...` | `x/stablenet/executor` | EXIT=0, 13 통과, 0 실패, 0 Skip | 28.0s |
| `go test -race -count=3 -run Characterize ./x/arc/nativestore/` | 루트 | EXIT=0, race 경고 0 | 5.5s |
| `go test -race -count=3 -run Characterize ./nodestore/` | `x/stablenet/executor` | EXIT=0, race 경고 0 | 32.4s |
| `go test -short -count=1 -run Characterize` | 두 패키지 | EXIT=0, Arc 9 통과, SN 7 통과, Skip 0 | 2.7s, 16.4s |

- 통과 수는 `-v` 출력의 최상위 `--- PASS` 행을 센 값이다. 하위 테스트는 세지 않았다.
- `make lint`는 루트 모듈만 본다. StableNet 테스트 파일은 별도 모듈이라 CI처럼 그 모듈에서 따로 돌렸다.
- `make test-ci-short`는 지시에 따라 돌리지 않았다.

---

## 3. 새 테스트의 시간

### Arc (`x/arc/nativestore`)

| 테스트 | 비race | race 3회 |
| --- | --- | --- |
| `TestCharacterizeArcFilesAtEachDurableBoundary` | 0.08s | 0.08, 0.08, 0.09s |
| `TestCharacterizeArcInterruptionRecoveryAndRelease`(아홉 훅) | 0.72s | 0.85, 0.92, 1.00s |
| `TestCharacterizeArcPermitMismatchKeepsJournal` | 0.03s | 0.04, 0.04, 0.07s |
| `TestCharacterizeArcRejectsUnsafeLayoutWithoutWriting` | 0.01s | 0.01, 0.01, 0.03s |
| `TestCharacterizeArcCapacityRefusalLeavesJournalNotStage` | 0.01s | 0.01, 0.01, 0.02s |
| `TestCharacterizeArcCheckStartSeesPendingIntentInsideDataDir` | 0.00s | 0.00, 0.00, 0.01s |
| `TestCharacterizeArcLeaseFileAndModes` | 0.00s | 0.00, 0.00, 0.01s |
| `TestCharacterizeArcSourceCloseFailureKeepsCopyPhase` | 0.09s | 0.10, 0.10, 0.11s |
| `TestCharacterizeArcSnapshotNeedsDoneJournalAndHoldsLease` | 0.08s | 0.08, 0.08, 0.09s |

### StableNet (`x/stablenet/executor/nodestore`)

| 테스트 | 비race | 비race `-short` | race 3회 |
| --- | --- | --- | --- |
| `TestCharacterizeStableNetFilesAtEachDurableBoundary` | 0.77s | 0.97s | 0.86, 0.87, 1.67s |
| `TestCharacterizeStableNetInterruptionRecoveryAndRelease`(다섯 훅) | 3.93s | 7.79s | 4.58, 4.77, 6.91s |
| `TestCharacterizeStableNetPermitMismatchKeepsJournal` | 0.64s | 1.75s | 0.82, 0.87, 1.05s |
| `TestCharacterizeStableNetRejectsUnsafeLayoutWithoutWriting` | 1.76s | 3.92s | 1.85, 1.95, 2.03s |
| `TestCharacterizeStableNetCapacityRefusalLeavesJournalNotStage` | 0.32s | 0.55s | 0.28, 0.29, 0.53s |
| `TestCharacterizeStableNetCheckStartReadsOnlyTheJournal` | 0.30s | 0.58s | 0.25, 0.26, 0.30s |
| `TestCharacterizeStableNetLeaseIsExclusiveAndModeAgnostic` | 0.28s | 0.52s | 0.23, 0.24, 0.24s |

- 같은 테스트가 실행마다 최대 두 배까지 달랐다. 호스트를 나눠 쓴 부하 때문으로 본다(확인 안 됨).
- 참고로 기존 `TestCompactEveryDurableBoundaryRecoversSamePermit`는 같은 실행에서 9.57s였다. 이 작업의 테스트가 아니므로 판단하지 않았다.

---

## 4. CI 짧은 검사와 `-short` 가드

- 사실: `make test-ci-short`는 `cd x/stablenet/executor && go test -short -count=1 -timeout=5m ./...`를 돈다(`Makefile:89`). 새 테스트에는 `testing.Short()` 가드가 없다. 그래서 PR CI의 짧은 검사에서 모두 돈다. `-short`로 직접 돌려 Skip 0을 확인했다.
- 사실: 전체 검사(`full=true`)는 `make test-executor-stablenet`으로 `-race -count=1`을 한 번 더 돈다(`ci.yml:162-168`, `Makefile:130`).
- 판정: 프로젝트 규칙은 10초 이상인 테스트에 `-short` 가드를 붙이라고 한다. 측정한 최댓값은 7.79s다. 지금은 가드가 필요 없다.
- 주의: 리뷰 6절에서 SN 중단 테스트를 아홉 훅으로 늘리는 안을 다뤘다. 그렇게 하면 7~14초로 늘어 기준을 넘을 수 있다. 그때는 늘린 네 훅에 가드를 붙인다.

---

## 5. 변이 증거

검토 worktree에서 직접 바꾸고 지정 테스트만 돌린 뒤 `git checkout -- <file>`로 되돌렸다. 매번 `git status --short`가 비어 있었다.

| 변이 | 테스트 | 결과 |
| --- | --- | --- |
| Arc `CheckStart`에서 `.execution-retention-pending` 검사 삭제 | `TestCharacterizeArcCheckStartSeesPendingIntentInsideDataDir` | FAIL, `pending intent ignored: <nil>` |
| Arc `compact`에서 `source.Close()`와 `swap` 쓰기 순서 교환 | `TestCharacterizeArcSourceCloseFailureKeepsCopyPhase` | FAIL, `Marker:swap`, 기대 `Marker:copy` |
| SN `takeLease`를 `LOCK_SH`로 | `TestCharacterizeStableNetLeaseIsExclusiveAndModeAgnostic` | FAIL, `second run owner admitted: <nil>` |

- 두 번째 변이를 넣고 Arc 패키지 전체를 돌렸다. 이 특성화 테스트 하나만 실패했다(13.2s).

---

## 6. Arc `Release` sync 계측

리뷰 5절의 근거다. `$TMPDIR` 아래 버리는 worktree에서만 했고, 끝난 뒤 `git worktree remove --force`와 `git worktree prune`으로 지웠다. 검토 worktree는 건드리지 않았다.

| 단계 | 결과 |
| --- | --- |
| 두 패키지의 `syncDir`이 받은 경로를 기록하게 바꾸고, `Compact` 뒤 `Release`만 실행 | Arc FAIL: sync 목록 `[<parent>/native]`, 마커는 `<parent>`에서 지워짐. SN PASS: sync 목록이 마커의 디렉터리 |
| 같은 worktree에서 Arc `store.go:452`를 `syncDir(filepath.Dir(marker))`로 바꿈 | 계측 테스트 포함 Arc 패키지 전체 `ok`(8.5s) |

---

## 7. 검증하지 않은 범위

- 실제 전원 손실이나 크래시 실험은 하지 않았다.
- linux에서 돌리지 않았다. darwin/arm64에서만 실행했다.
- `make test-ci-short`, `make test-chain CHAIN=arc`, `make test-executor-stablenet`은 돌리지 않았다. 운영 코드 변경이 없고 지시 범위 밖이다.
- `GOMAXPROCS=1 -race -count=200`은 돌리지 않았다. 새 테스트는 동시성 코드를 추가하지 않는다.
