# V2-P0-6 후속 R1 검증

검증자는 구현자와 다른 서브에이전트다. 검토 결과는 [review-r1.md](review-r1.md)에 있다.

- 브랜치: `fix/multichain-failure-status`, 로컬 `main`(`2858a5b`) 위로 리베이스한 HEAD `e5298c2`
- 커밋: 시험 `5afcff6`, 수정 `b0704ea`, 문서 `e5298c2`
- 실행일: 2026-12-18

---

## 1. 결론

지정된 명령이 모두 종료 코드 0으로 끝났다. 실패 0건, 데이터 레이스 보고 0건이다.
새 시험 세 개는 수정 전 코드에서 모두 실패하고 수정 뒤 통과한다.

추가로 돌린 재현 시험 하나는 수정 뒤에도 실패한다(N1). `main`에도 있는 경합이다. 내용과 판정은 review-r1.md 4절에 있다.

---

## 2. 환경

- 호스트를 여러 에이전트가 함께 쓴다. 명령은 하나씩 차례로 돌렸다.
- `go build`, `go vet`, `go test`는 로컬 기본 툴체인 `go1.26.12`로 돌았다. `go.mod`는 `go 1.26.0`, `toolchain go1.26.8`이다.
- `make lint`는 `GOTOOLCHAIN=go1.26.8`로 돌렸다. golangci-lint `v2.14.0`이 같은 툴체인으로 빌드되어 있어 다시 설치하지 않았다. "parallel golangci-lint is running"은 나오지 않아 재시도하지 않았다.
- 기본 GOMAXPROCS는 논리 CPU 10개다.
- 시험 결과를 세려고 `-json`을 붙였다. `pkg/app` 실행에는 캐시를 피하려고 `-count=1`을 붙였다.
- 로그는 `$TMPDIR/r1-review-<이름>.log`(또는 `.json`)에 남겼다. 저장소에는 넣지 않았다.

---

## 3. 실행 결과

`-run` 대상(아래 표의 "대상 11개")은 새 시험 세 개와 생명주기, 실패 정책, 재시작 시험이다.

```
^(TestFactoryFailureAfterStopKeepsStopped|TestRunFailureAfterStopKeepsStopped|TestRunFailureDuringStopKeepsStopping|TestStopDuringStartLeavesNoZombie|TestStartDuringCancelledStartTailIsRefused|TestConcurrentStartStopHasNoRace|TestStopJoinsMetricsTracker|TestCallerCancelDuringStartWithoutStopLeavesStopped|TestFailurePolicySuppressesAutomaticRestart|TestFailurePolicySeesRunFailures|TestAutoRestartRetainsManagerLifetime)$
```

`go test -list`로 이 패턴이 11개를 고르는 것을 확인했다.

| 명령 | 종료 코드 | 통과 | 실패 | Skip | 레이스 | 시간 |
| --- | --- | --- | --- | --- | --- | --- |
| `go build ./...` | 0 | - | - | - | - | 66초 |
| `go vet ./...` | 0 | - | - | - | - | 47초 |
| `GOTOOLCHAIN=go1.26.8 make lint` | 0 | `0 issues.` | - | - | - | 128초 |
| `go test -count=1 ./internal/multichain/...` | 0 | `ok` (패키지 1개) | 0 | 0 | - | 패키지 3.9초 |
| `GOMAXPROCS=1 go test -race -count=200 -run <대상 11개> ./internal/multichain` | 0 | 상위 2,200, 하위 400 | 0 | 0 | 0 | 패키지 62.9초 |
| `go test -race -count=200 -run <대상 11개> ./internal/multichain` (기본 GOMAXPROCS) | 0 | 상위 2,200, 하위 400 | 0 | 0 | 0 | 패키지 75.0초 |
| `go test -race -count=3 ./internal/multichain` | 0 | 상위 330, 하위 96 | 0 | 0 | 0 | 패키지 11.6초 |
| `go test -short -timeout=25m -count=1 ./pkg/app -run 'MultiChain\|Multichain'` | 0 | 11 | 0 | 2 | - | 패키지 13.9초 |

- 상위 2,200은 11개 × 200회다. 하위 400은 `TestFailurePolicySuppressesAutomaticRestart`의 하위 시험 2개 × 200회다.
- 상위 330은 패키지의 시험 110개 × 3회다.
- `pkg/app`의 Skip 2개와 이유:
  - `TestLiveRPCMultiChainIsolation`: `set -live-rpc-targets to a JSON file`. 외부 RPC 대상이 없으면 건너뛴다.
  - `TestObservationAppMultiChainOwnedPostgresShutdown`: `owned PostgreSQL functional fixture only`.
- `pkg/app`에서 통과한 시험: `TestControlledRPCMultiChainIsolation`, `TestMultiChainAppliesTheChainCheck`, `TestMultiChainDeclaredMode`, `TestMultiChainNotifications`, `TestMultiChainIndexesEachChainIntoItsOwnDatabase`, `TestMultiChainRejectsWrongChainID`, `TestMultiChainConfigValidation`, `TestMultiChainFailsOverToFallbackEndpoints`, `TestMultiChainRejectsInvalidFallbackEndpoints`, `TestMultiChainEntryPoints`, `TestMultiChainConfigLoads`.

---

## 4. RED → GREEN

`$TMPDIR` 아래에 HEAD로 임시 worktree를 만들었다. 수정 커밋 `b0704ea`의 `instance.go` 패치를 `git apply -R`로 거꾸로 적용했다.
`diff`로 결과 파일이 시험 커밋 `5afcff6`의 `instance.go`와 같은 것을 확인했다. 그 위에서 `go test -count=1 -race -v -run <새 시험 3개>`를 돌렸다. 확인 뒤 `git worktree remove --force`로 지웠다.

| 시험 | 수정 전 (RED) | 수정 뒤 (GREEN) |
| --- | --- | --- |
| `TestFactoryFailureAfterStopKeepsStopped` | FAIL `Target error should be in err chain: expected: "chain was stopped while starting"`, `in chain: "chain factory-fail: failed to initialize block source: failure racing a stop"` | PASS (3장의 모든 실행) |
| `TestRunFailureAfterStopKeepsStopped` | FAIL `expected: "stopped"`, `actual: "error"` | PASS |
| `TestRunFailureDuringStopKeepsStopping` | FAIL `expected: "stopping"`, `actual: "error"`, `the failure replaced Stopping` | PASS |

수정 전 실행에서도 데이터 레이스 보고는 0건이었다. 실패는 상태 값 때문이지 레이스 때문이 아니다.

---

## 5. 추가 재현 (N1)

지정 목록 밖의 명령이다. 검토 질문("남은 경합이 있는가")에 답하려고 같은 임시 worktree에서만 돌렸다. 시험 파일은 커밋하지 않았고 worktree와 함께 지웠다.

| 코드 | 명령 | 결과 |
| --- | --- | --- |
| 수정 뒤 (HEAD) | `go test -count=1 -race -run '^TestReviewReproOldRunFailureAfterRestart$'` | FAIL `expected: "syncing"`, `actual: "error"` |
| 수정 뒤 (HEAD) | 같은 시험 `-count=20` | 20회 모두 FAIL, `status=error policyCalls=1 lastErrorSet=true`, 레이스 0건 |
| 수정 전 | 같은 시험 `-count=1` | FAIL, 같은 값 |

이전 세대 run의 늦은 실패가 새 Start의 `Syncing`을 `Error`로 덮고 정책을 부른다. 수정 전에도 같으므로 이 브랜치의 퇴행은 아니다.

---

## 6. 검증하지 않은 범위

- `make test-ci-short`는 돌리지 않았다. GitHub CI가 맡는다.
- `pkg/app`은 `-short`와 이름 패턴으로 고른 멀티체인 시험만 돌렸다. 전체 `pkg/app`과 PostgreSQL 드라이버(`INDEXER_TEST_DRIVER=postgres`)는 돌리지 않았다.
- 외부 RPC 대상이 필요한 `TestLiveRPCMultiChainIsolation`과 소유 PostgreSQL 픽스처가 필요한 시험은 Skip이다.
- review-r1.md 4절의 N1 수정 제안과 6절의 로그 제안은 코드로 실행해 보지 않았다.
- 실제 노드, 운영 halt 잠금 파일, 재시작 모니터의 실제 주기 동작은 시험하지 않았다. 단위 시험의 대역으로만 봤다.
- 남은 프로세스는 없다. 백그라운드로 돌린 `pkg/app` 실행은 종료 코드 0으로 끝났다. 임시 worktree는 지웠고 `git worktree list`에 남지 않았다.
