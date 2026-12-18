# V2-P0-6 검증

검증자는 구현자와 다른 서브에이전트다. 기준은 [검증서](../../../../analysis/refactoring-v2-verification.md) 3장의 Phase 0 행과 6.1, 그리고 [plan.md](plan.md) 3장과 8장이다.
브랜치 `fix/shutdown-concurrency-config`를 로컬 `main`(`d4b08d0`)으로 리베이스한 뒤 검증했다. 리베이스 충돌은 없었다.
Go와 Docker 명령은 샌드박스에서 캐시 lock을 쓸 수 없어 샌드박스 밖에서 실행했다(알려진 이유). 로컬 Go는 `go1.26.12`다.

## 1. 결론

검증은 통과하지 못했다. `make test-ci-short`와 `go test -race -short ./internal/multichain`가 실패한다.
원인은 `review.md` 3.3의 D1이다. 시작 중 정지 경로가 `Stop`이 끝나기 전에 상태를 `Stopped`로 바꿔, 새 `Start`가 끼어든다.

계획이 정한 `GOMAXPROCS=1 -race -count=200` 다섯 게이트는 모두 통과했다. 그러나 이 게이트는 D1을 잡지 못한다. 한 CPU에서는 경합 창이 거의 열리지 않는다.
구현자의 `progress.md`는 `make test-ci-short` 통과와 `go test -race ./internal/multichain` 통과를 적었다. 이 검증에서는 둘 다 재현되지 않았다. 간헐 실패이므로 구현자의 실행에서 우연히 통과했을 수 있다(확인 안 됨).

그 밖의 검사(빌드, vet, lint, PostgreSQL smoke, 다른 패키지)는 통과했다.

---

## 2. 실행한 명령과 결과

| 명령 | 결과 | 시간 |
| --- | --- | --- |
| `go build ./...` | 통과 | 10초 |
| `go vet ./...` | 통과 | 2초 |
| `GOTOOLCHAIN=go1.26.8 make lint` | 통과, `0 issues.` | 13초 |
| `make test-ci-short` | **실패**(exit 2). 루트 모듈 `ok` 106개, `FAIL` 1개(`internal/multichain`, `panic: sync: WaitGroup is reused before previous Wait has returned`, `instance.go:181`) | 241초 |
| `make test-ci-postgres-short` | 통과. `durable core smoke: 11 actual named passes; no skipped cases` | 10초 |
| `GOMAXPROCS=1 go test -race -count=200 -run '^(TestRunUntilDoneJoinsRunBeforeShutdown\|TestRunUntilDoneGivesUpAfterGrace\|TestRunUntilDoneReturnsRunError\|TestRunUntilDoneTreatsCanceledAsNormalStop\|TestFailedStartReleasesRPCProxy\|TestReleaseStepsOrderMatchesShutdownContract)$' ./pkg/app` | 통과 | 65초 |
| `GOMAXPROCS=1 go test -race -count=200 -run '^(TestStopDuringStartLeavesNoZombie\|TestConcurrentStartStopHasNoRace\|TestStopJoinsMetricsTracker)$' ./internal/multichain` | 통과 | 52초 |
| `GOMAXPROCS=1 go test -race -count=200 -run '^(TestWriterDoAfterCloseBeganReturnsClosedImmediately\|TestWriterCloseDrainsQueuedCommands\|TestWriterNoSendOnClosedChannel\|TestWriterDoHonorsContextWhileQueueFull)$' ./pkg/fetch` | 통과 | 33초 |
| `GOMAXPROCS=1 go test -race -count=200 -run '^(TestGetFilterReturnsSnapshot\|TestConcurrentPollAndSetPollPointHasNoRace)$' ./pkg/api/jsonrpc` | 통과 | 36초 |
| `GOMAXPROCS=1 go test -race -count=200 -run '^(TestServerStopClosesSubscriptionEngine\|TestChainRoutesStopClosesSubscriptionEngine\|TestSubscriptionServerCloseIsIdempotent)$' ./pkg/api` | 통과 | 9초 |
| `go test -race -short ./pkg/fetch ./internal/multichain ./pkg/api/...` | **실패**(exit 1). `internal/multichain`만 FAIL. `pkg/fetch`, `pkg/api`, `pkg/api/graphql`, `pkg/api/jsonrpc`는 ok | 16초 |
| `go test -count=1 ./internal/config ./cmd/cli ./internal/logger` | 통과 | 3초 |
| `go test -short -count=30 -run '^TestConcurrentStartStopHasNoRace$' ./internal/multichain`(재현, 레이스 빌드 없이) | **실패**. 30회 중 `--- FAIL` 2회 뒤 같은 `WaitGroup` panic | 20초 |
| `scripts/test-postgres.sh -run '^(TestFailedStartReleasesRPCProxy\|TestIngestRoleStartsHealthOnlyAPIServer\|TestAPIProcessesServeTheIndex\|TestAPIProcessManagesNotifications\|TestReleaseStepsAreSafeWithNothingOpened\|TestReleaseStepsOrderMatchesShutdownContract)$' -v ./pkg/app`(추가 확인) | 통과, 6개 PASS | 17초 |
| `betterleaks git . --log-opts="main..HEAD"` | `no leaks found` | 1초 미만 |

표의 `\|`는 표 안에서 `|`를 쓰려고 이스케이프한 것이다. 실제 명령은 `|`다.

`-count=200` 다섯 호출은 각각 한 번에 돌렸다. 부분 분할 합산은 하지 않았다.

### `go test -race -short` 실패 내용

```text
WARNING: DATA RACE
Write at 0x00c0004a01b0 by goroutine 234:
Previous read at 0x00c0004a01b0 by goroutine 227:
  ...TestConcurrentStartStopHasNoRace.func2()  instance_lifecycle_test.go:133   (ci.Start → runningWg.Add)
Goroutine 234 (running) created at:
  ...(*ChainInstance).Stop()  instance.go:180                                   (runningWg.Wait 고루틴)
--- FAIL: TestConcurrentStartStopHasNoRace (10.00s)
    instance_lifecycle_test.go:144: expected: int(1) actual: int32(0)  indexer 5 closed once
    testing.go:1712: race detected during execution of test
```

`indexer 5 closed once` 실패는 D1의 좀비와 같다. 다섯 번째로 만든 인덱서가 돌았는데 아무도 닫지 않았다.

### `make test-ci-short`가 돌리지 못한 범위

`make test-ci-short`의 첫 줄(루트 모듈)이 실패하면 make가 멈춘다. 그래서 `execwire`와 `x/stablenet/executor` 모듈의 short 시험은 이번에 실행되지 않았다. 이 작업은 두 모듈을 건드리지 않는다.

---

## 3. RED 증명

수정을 되돌려 시험이 실제로 실패하는지 확인했다. 결과는 `review.md` 4장에 있다. 일곱 개 시험 묶음이 수정 전 코드에서 값, 레이스, 또는 goleak으로 실패했다. 컴파일 실패는 세지 않았다.
되돌린 파일은 모두 복원했고 `git status --short`가 깨끗했다.

## 4. 기타 확인

- `go.mod`, `go.sum` 변경 0줄이다(`git diff --stat main...HEAD -- go.mod go.sum`).
- 골든과 스냅샷(`testdata`) 변경 0줄이다. `test-ci-short`의 `pkg/app`(212초)이 통과했으므로 골든과 API 스냅샷 시험도 통과했다.
- `writer_test.go`의 `BeginBlock` 단독 호출 AST 시험과 `pkg/fetch` goleak은 `test-ci-short`와 `go test -race -short ./pkg/fetch`에서 통과했다.
- PostgreSQL 컨테이너와 볼륨은 스크립트가 지웠다. 실행 뒤 `indexer-test-postgres` 이름의 컨테이너와 테스트 라벨 볼륨이 남지 않았다.

## 5. D1 재현 시험(커밋하지 않음)

`internal/multichain`에 임시 파일로 넣어 돌리고 지웠다. 첫 `Start`의 factory를 막아 두고 `Stop`을 부른다. 첫 `Start`가 "chain instance stopped while starting"을 로그하는 순간(`zap.Hooks`) 두 번째 `Start`를 부른다.

```text
=== RUN   TestProbeStartDuringStopTail
    zz_probe_test.go:54: status=stopped indexerNil=true b.runs=1 b.closes=0
    zz_probe_test.go:56: zombie: chain reported stopped while the second start's indexer runs unclosed
--- FAIL: TestProbeStartDuringStopTail (0.35s)
```

고친 뒤에는 이 시험을 RED 시험으로 남기는 것을 권한다(`review.md` 3.3의 고치는 방법 4번).

## 6. 검증하지 않은 범위

- `make test-race`(전체 레이스)는 이 작업의 게이트가 아니라 돌리지 않았다.
- 실제 노드, 장기 운전, SIGTERM 프로세스 종료 시간 측정은 HOLD 범위라 하지 않았다.
- `execwire`, `x/stablenet/executor`의 short 시험은 2장의 이유로 이번에 실행되지 않았다.
- 직접 구독(`direct`) 연결이 남는 문제는 시험으로 재현하지 않았다. 코드 읽기로만 확인했다(`review.md` 3.6).
- 기본 GOMAXPROCS(10)에서 새 동시성 시험 전체를 200회 돌리지는 않았다. `internal/multichain`만 위의 30회 재현을 했다.

---

## 7. 재검증

첫 검증 뒤의 수정(`07ecfc6`, `ec73cbe`, `df78f8c`, `ea0f8e2`)을 다시 검증했다. 검증자는 구현자와 다른 서브에이전트다.
브랜치를 로컬 `main`(`5a986be`)으로 리베이스한 뒤 실행했다. 커밋 17개가 충돌 없이 올라갔다.
Go와 Docker 명령은 샌드박스에서 캐시 lock을 쓸 수 없어 샌드박스 밖에서 실행했다(알려진 이유). 로컬 Go는 `go1.26.12`다.

### 7.1 결론

검증을 통과했다. `make test-ci-short`가 두 번 모두 EXIT=0이다. 첫 검증에서 실패한 `internal/multichain`도 통과한다.
새 동시성 시험과 바뀐 시험은 `GOMAXPROCS=1`과 기본 GOMAXPROCS에서 각각 `-race -count=200`을 통과했다.
병렬 부하 재현은 2400회 중 0회 실패했다. 판정은 **머지 가능**이다. `review.md` 5.4의 R1은 머지 비차단이다.

### 7.2 실행한 명령과 결과

| 명령 | 결과 | 시간 |
| --- | --- | --- |
| `git rebase main` | 충돌 없음, 17개 커밋 | 1초 미만 |
| `go build ./...` | 통과 | - |
| `go vet ./...` | 통과 | - |
| `GOTOOLCHAIN=go1.26.8 make lint` | `0 issues.` | - |
| `make test-ci-short; echo EXIT=$?` 1회차 | EXIT=0, `ok` 120개, FAIL 0건 | 273초 |
| `make test-ci-short; echo EXIT=$?` 2회차 | EXIT=0, `ok` 120개, FAIL 0건. `execwire`와 `x/stablenet/executor`까지 실행됐다 | 282초 |
| `make test-ci-postgres-short` | EXIT=0, `durable core smoke: 11 actual named passes; no skipped cases` | - |
| 6개 동시 실행, `GOMAXPROCS=2`, 각 `-test.count=400 -test.run '^TestServerStopClosesSubscriptionEngine$'`(`./pkg/api`, `-race -c`로 한 번 빌드) | 2400회 중 실패 0회(각 PASS 400) | 4초 |
| `betterleaks git . --log-opts="main..HEAD"` | `no leaks found` | 1초 미만 |

PostgreSQL 컨테이너와 볼륨은 스크립트가 지웠다. 실행 뒤 `indexer-test-postgres` 이름의 컨테이너가 남지 않았다.

### 7.3 동시성 게이트

각 줄은 `go test -race -count=200 -run '<패턴>' <패키지>`를 한 번에 돌린 결과다. 분할 합산은 하지 않았다.

| 패키지 | 패턴 | `GOMAXPROCS=1` | 기본 GOMAXPROCS |
| --- | --- | --- | --- |
| `./internal/multichain` | `^(TestManagerConfigValidateAppliesChainDefaults\|TestStopDuringStartLeavesNoZombie\|TestStartDuringCancelledStartTailIsRefused\|TestConcurrentStartStopHasNoRace\|TestStopJoinsMetricsTracker\|TestCallerCancelDuringStartWithoutStopLeavesStopped)$` | ok 62.3초 | ok 62.4초 |
| `./pkg/api` | `^(TestServerStopClosesSubscriptionEngine\|TestChainRoutesStopClosesSubscriptionEngine\|TestSubscriptionServerCloseIsIdempotent)$` | ok 3.4초 | ok 3.0초 |
| `./pkg/api/graphql` | `^TestSubscriptionUpgradeAfterCloseIsClosed$` | ok 1.8초 | ok 1.5초 |
| `./pkg/fetch` | `^(TestWriterDoAfterCloseBeganReturnsClosedImmediately\|TestWriterCloseDrainsQueuedCommands\|TestWriterNoSendOnClosedChannel\|TestWriterDoHonorsContextWhileQueueFull)$` | ok 8.3초 | ok 5.0초 |
| `./pkg/api/jsonrpc` | `^(TestGetFilterReturnsSnapshot\|TestConcurrentPollAndSetPollPointHasNoRace)$` | ok 20.4초 | ok 12.6초 |
| `./pkg/app` | `^(TestRunUntilDoneJoinsRunBeforeShutdown\|TestRunUntilDoneGivesUpAfterGrace\|TestRunUntilDoneReturnsRunError\|TestRunUntilDoneTreatsCanceledAsNormalStop\|TestFailedStartReleasesRPCProxy\|TestReleaseStepsOrderMatchesShutdownContract)$` | ok 49.1초 | ok 48.6초 |

표의 `\|`는 표 안에서 `|`를 쓰려고 이스케이프한 것이다. 실제 명령은 `|`다. 시간은 `go test`가 보고한 패키지 시간이다.

### 7.4 RED 증명

수정을 되돌려 새 시험 세 개가 실패하는 것을 확인했다. 결과는 `review.md` 5.5에 있다. 되돌린 파일은 모두 복원했고 `git status --short`가 비어 있었다.

### 7.5 검증하지 않은 범위

- `make test-race`(전체 레이스)는 이 작업의 게이트가 아니라 돌리지 않았다.
- 실제 노드, 장기 운전, SIGTERM 종료 시간 측정은 HOLD 범위라 하지 않았다.
- `review.md` 5.4의 R1은 커밋하지 않은 시험으로만 재현했다. 그 시험은 실행 뒤 지웠다.
- 직접 구독(`direct`) 연결이 `Close` 뒤에 남는 문제는 이번에도 범위 밖이다. 시험으로 재현하지 않았다.
