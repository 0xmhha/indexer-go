# V2-P0-6 후속 R1 진행 기록

리뷰어가 브랜치를 `main`으로 리베이스했다. 이 문서의 해시 중 `1e33703`, `7d14ad1`, `9b7f0e1`은 리베이스 전 값이고 새 값은 각각 `5afcff6`, `b0704ea`, `e5298c2`다.

## 1. 문제

`internal/multichain/instance.go`의 시작 실패 경로와 실행 실패 경로가 `Stopped`나 `Stopping` 상태를 `Error`로 덮었다.
덮은 뒤 실패 정책이 불리므로, 자동 재시작이 켜져 있으면 사용자가 정지한 체인이 다시 시작될 수 있었다.

## 2. RED (커밋 5afcff6)

`instance_failure_status_test.go`에 시험 세 개를 추가했다. `time.Sleep`으로 순서를 맞추지 않고, 채널과 로그 훅으로 순서를 고정한다.

| 시험 | 상황 | 수정 전 결과 |
| --- | --- | --- |
| `TestFactoryFailureAfterStopKeepsStopped` | Stop이 시작 대기에서 포기해 `Stopped`가 된 뒤 factory가 실패 | `ErrChainStopped`가 아니라 factory 오류가 반환됨 |
| `TestRunFailureAfterStopKeepsStopped` | 실행 실패를 기록하기 직전에 Stop이 포기하고 `Stopped`가 됨 | `expected: "stopped" actual: "error"` |
| `TestRunFailureDuringStopKeepsStopping` | 실행 실패를 기록하기 직전에 Stop이 체인을 `Stopping`으로 잡음 | `expected: "stopping" actual: "error"` |

## 3. 수정 (커밋 b0704ea)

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

## 6. 리뷰 후속 (N1과 사소한 항목)

| 항목 | 커밋 | 내용 |
| --- | --- | --- |
| N1 RED | `572afec` | `TestStaleRunFailureKeepsNewStart`. 이전 세대 run이 실패를 기록하기 직전에 Stop이 포기하고 새 Start가 `Syncing`이 된 뒤 실패가 기록된다. 수정 전 결과: `expected "syncing" actual "error"` |
| N1 수정 | `f9d7e50` | run이 자기 ctx를 `fail`에 넘기고, `fail`은 락 안에서 ctx가 이미 취소됐으면 실패를 버린다. Stop은 `Stopped`를 쓰기 전에 run을 취소하므로 취소된 run은 이전 세대다 |
| factory 오류 로그 | `a96f98b` | 정지된 시작 분기에서 factory 오류를 `zap.Error(err)`로 남긴다. `TestFactoryFailureWithCallerCancelIsLogged`가 `Stopped`, `ErrChainStopped`, 로그를 확인한다. 수정 전에는 로그가 없어 실패한다 |
| 주석 | `3c6d3b4`, `a96f98b` | `FailurePolicy`와 `finishStoppedStart` 주석이 정지, 대체된 실행의 실패는 보고하지 않는다고 적는다. `FailurePolicy`는 그 체인의 Stop을 직접 부르지 말라는 말도 더했다 |
