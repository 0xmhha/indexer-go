# V2-P0-6 후속 R1 진행 기록

## 1. 문제

`internal/multichain/instance.go`의 시작 실패 경로와 실행 실패 경로가 `Stopped`나 `Stopping` 상태를 `Error`로 덮었다.
덮은 뒤 실패 정책이 불리므로, 자동 재시작이 켜져 있으면 사용자가 정지한 체인이 다시 시작될 수 있었다.

## 2. RED (커밋 1e33703)

`instance_failure_status_test.go`에 시험 세 개를 추가했다. `time.Sleep`으로 순서를 맞추지 않고, 채널과 로그 훅으로 순서를 고정한다.

| 시험 | 상황 | 수정 전 결과 |
| --- | --- | --- |
| `TestFactoryFailureAfterStopKeepsStopped` | Stop이 시작 대기에서 포기해 `Stopped`가 된 뒤 factory가 실패 | `ErrChainStopped`가 아니라 factory 오류가 반환됨 |
| `TestRunFailureAfterStopKeepsStopped` | 실행 실패를 기록하기 직전에 Stop이 포기하고 `Stopped`가 됨 | `expected: "stopped" actual: "error"` |
| `TestRunFailureDuringStopKeepsStopping` | 실행 실패를 기록하기 직전에 Stop이 체인을 `Stopping`으로 잡음 | `expected: "stopping" actual: "error"` |

## 3. 수정 (커밋 7d14ad1)

- `fail`이 같은 락 안에서 상태를 보고, `Stopping`이나 `Stopped`면 기록하지 않고 정책도 부르지 않는다.
- 아니면 같은 락 안에서 `lastError`, `lastErrorAt`, `Error`를 쓰고, 락을 푼 뒤 `notifyFailure`로 정책만 부른다.
- factory 실패 경로는 성공 경로와 같은 판단(`runCtx.Err() != nil`, 상태가 `Starting`이 아님, 다른 Start가 대체함)을 락 안에서 한다. 정지된 시작이면 `ErrChainStopped`를 돌려준다.
- 쓰는 곳이 없어진 `stopRequested`를 지웠다.

## 4. 게이트

| 게이트 | 종료 코드 |
| --- | --- |
| `GOMAXPROCS=1 go test -race -count=200` (새 시험 + 생명주기 시험) | 0 |
| `go test -race -count=200` (같은 시험, 기본 GOMAXPROCS) | 0 |
| `go test -race -count=3 ./internal/multichain` | 0 |
| `go build ./...` | 0 |
| `go vet ./...` | 0 |
| `make lint` | 0 (0 issues) |
| `go test ./internal/multichain/...` | 0 |
| `go test ./pkg/app/...` 1차 | 1: 기본 10분 timeout (`TestManagedRequiredParentReorg` 실행 중, 호스트 부하) |
| `go test ./pkg/app/...` 2차 (`-timeout 25m`) | 0 (863초, 호스트 부하) |
| `make test-ci-short` | 2: `x/arc/ingress`만 실패 (아래) |
| `go test -short ./x/arc/ingress` 재실행 | 1: 같은 계열 실패 |

## 5. x/arc/ingress 실패

- `make test-ci-short`에서 `TestMaintenanceRecoversEachDurableBoundaryWithoutRestartingRaw`가 `arc native verify: context deadline exceeded`와 `signal: killed`로 실패했다.
- 재실행에서는 `TestMaintenanceLiveRunDrainsAndResumesBothOwnedWorkers`가 `context deadline exceeded`로 실패했다.
- `go list -deps ./x/arc/ingress`에 `internal/multichain`이 없다(0건). 이 수정의 영향 범위 밖이다.
- 원인은 확인하지 못했다. 호스트 부하(load 6~10) 아래의 시간 초과로 보이지만 `main`에서 같은 시험을 돌려 비교하지는 않았다.
- `make test-ci-short`의 나머지 패키지는 모두 `ok`였다.
