# V2-P0-6 진행 기록

브랜치 `fix/shutdown-concurrency-config`, 기준 main `57dfb0e`. push와 PR은 하지 않았다.

## 커밋

| 순서 | 커밋 | 항목 |
| --- | --- | --- |
| 1 | `7fda15d` fix: warn about source.node_feed_socket in multichain mode | 2.9 |
| 2 | `1b42f03` fix: keep chain defaults applied during manager config validation | 2.10 |
| 3 | `35e66b4` fix: honor log level with the json log format | 2.8 |
| 4 | `c0ba99a` fix: allow health-only api config for ingest role | 2.7 |
| 5 | `37edfae` fix: wait for run to return before shutting the app down | 2.1 |
| 6 | `43bbd9d` fix: release app resources in shutdown order after a failed start | 2.2 |
| 7 | `14619ca` fix: stop a chain instance that is still starting | 2.3 (취소 처리와 트래커 join을 한 커밋에 담았다) |
| 8 | `0b86d96` fix: do not hold the writer lock while waiting to send | 2.4 |
| 9 | `8a2f6f0` fix: return a snapshot from the filter manager | 2.5 |
| 10 | `8e5da94` fix: stop the graphql subscription engine with the api server | 2.6 |
| 11 | `977ecac` test: wait for the metrics subscription before publishing in the tracker test | 시험 보정 |

## 끝낸 항목과 증거

모든 RED는 시험이 컴파일된 상태에서 값이나 레이스로 실패한 것이다. 컴파일 실패는 RED로 세지 않았다.

### 2.9 `source.node_feed_socket` 경고

- RED: `TestUnsupportedSettingsNamesNodeFeedSocketInMultiChain`는 경고 0개(기대 1개), `TestUnsupportedSettingsListsEveryIgnoredMultiChainSetting`는 6개(기대 7개)로 실패했다.
- 수정: 맵과 이름 목록을 순서 있는 한 목록으로 합쳤다. 기존 여섯 항목의 출력 순서는 그대로다.
- GREEN: `go test ./internal/config` 통과.

### 2.10 `ManagerConfig.Validate` 기본값

- RED: `TestManagerConfigValidateAppliesChainDefaults`가 `workers=0 batch=0 timeout=0s adapter=""`로 실패했다.
- 수정: 인덱스로 순회한다.
- `AdapterType`이 빈 채로 남으면 어떻게 읽히는지: `chains.Selectable("")`와 소스 선택(`sourcerpc.Select`)이 빈 문자열을 `auto`와 같게 다룬다(`pkg/chains/profile.go`의 `DetectName`). 그래서 운영 동작은 바뀌지 않는다. `ChainInfo.AdapterType` 표시값만 `auto`로 채워진다.
- GREEN: `go test ./internal/multichain` 통과.

### 2.8 JSON 로그 수준

- RED: `TestNewLoggerHonorsLevelForJSON`(`level: error`인데 Info가 켜져 있음)과 `TestNewLoggerRejectsInvalidLevel`(오류 없음)이 실패했다.
- 수정: `logger.NewProductionWithLevel(level)`을 더했다. `zap.NewProductionConfig()`를 복사해 `Level`만 덮어쓴다. 현행 동작(샘플링, 오류 스택 추적)을 그대로 지켜서 운영 로그량이 늘지 않는다. `NewWithConfig`에 샘플링 필드를 더하는 쪽보다 코드가 작다.
- `NewProduction`은 시험이 쓰고 있어 남겼다(삭제는 Phase 1).
- GREEN: `go test ./cmd/cli ./internal/logger` 통과. 도움말 골든은 바뀌지 않았다.

### 2.7 ingest 역할의 `HealthOnly`

- RED: `TestConfigValidateAllowsHealthOnlyWithoutAPIs`는 "at least one API ... must be enabled"로, `TestIngestRoleStartsHealthOnlyAPIServer`는 `NewApp`이 "failed to create API server: invalid config"로 실패했다.
- 수정: `api.Config.Validate`가 `HealthOnly`이면 API 켜짐 검사를 건너뛴다. `app.go`는 건드리지 않았다.
- 새 시험은 빈 포트를 잡아 쓴다(`NewApp`이 서버를 바로 시작한다). Pebble 저장소로 돌아서 Docker가 필요 없다.
- GREEN: `TestServerHealthOnly`와 새 시험 통과.

### 2.1 `Start`와 `Run`의 종료 경합

- RED: `runUntilDone`을 현행 순서(취소 즉시 shutdown)로 먼저 만들고 시험을 돌렸다. `TestRunUntilDoneJoinsRunBeforeShutdown`이 "Condition satisfied"(run이 끝나기 전에 shutdown 호출)로 실패했다. 이 임시 구현은 커밋하지 않았다.
- 수정: `runUntilDone(ctx, run, shutdown, log, grace)`. 취소 뒤 `run` 반환을 `grace`(`constants.DefaultShutdownTimeout`)까지 기다린 뒤 `shutdown`을 한 번 부른다. 유예가 지나면 경고만 남긴다.
- 편차: 계획은 "정지 요청 뒤 run의 오류는 로그만 남기고 nil 반환"을 명시하지 않았다. 현행이 정지 요청을 정상 종료로 다뤄 와서(종료 코드 보존) 같게 유지했다. run이 ctx 취소 전에 오류로 끝나면 현행처럼 오류를 반환한다.
- GREEN: 시험 네 개 통과.

### 2.2 `closeAfterFailedStart`와 해제 순서

- RED: `TestFailedStartReleasesRPCProxy`(`API.Port = 0`으로 `NewApp`이 "failed to create API server"로 실패)가 `goleak`에서 `internal/rpcproxy`의 worker와 cache 고루틴 누수로 실패했다. 옛 `app.go`로 되돌려 다시 확인했다.
- 수정: `releaseSteps()`가 열일곱 단계의 이름 있는 목록을 정의한다. `Shutdown`과 `closeAfterFailedStart`가 `runReleaseSteps`로 같은 목록을 실행한다. 순서는 `Shutdown` 현행(fetcher, eventbus, storage)이다. 실패 경로는 10초 제한이다. `Shutdown`의 로그 문구와 30초 제한은 그대로다.
- `TestReleaseStepsOrderMatchesShutdownContract`는 새 함수라 RED를 따로 만들지 못했다(옛 코드에서는 컴파일되지 않는다). 대신 위 누수 시험으로 증명했다.
- `goleak` 검증 전에 시험 노드(`srv.Close()`)를 닫는다. 클라이언트의 유휴 연결이 남기 때문이다.
- GREEN: `Shutdown|Release|FailedStart|ChainCheck|Reopen|Retry|Role|RunUntil` 시험 `-short -race` 통과.

### 2.3 multichain 인스턴스

- RED: `TestStopDuringStartLeavesNoZombie`("Stop returned while the factory was still building"), `TestStopJoinsMetricsTracker`(트래커가 읽는 동안 Stop이 반환), `TestConcurrentStartStopHasNoRace`(`-race`가 `instance.go:78/79`와 `:122/123`의 `cancelFunc` 레이스를 보고, `-count=30`에서 9회 실패)가 실패했다.
- 수정: `cancelFunc`와 새 `starting` 채널을 `statusMu`로 보호했다. `Stop`은 시작 중이면 취소하고 `starting`이 닫히길 기다린다. `Start`는 factory가 돌아온 뒤 `Stopping`을 보면 받은 인덱서를 닫고 `Stopped`로 두며 새 sentinel `ErrChainStopped`를 반환한다. `runningWg.Add`는 락 안에서 한다.
- `trackMetrics`는 `run` 안의 `sync.WaitGroup`으로 join한다(`run`이 반환하기 전에 트래커가 끝난다). 계획의 "`runningWg`에 등록"과 같은 효과이고, 인덱서가 스스로 실패해 `ctx`가 취소되지 않는 경우에도 트래커가 새지 않는다. 그래서 계획과 다른 구현을 골랐다.
- 시험 보정(커밋 11): 트래커 시험이 구독 전에 이벤트를 발행해 `GOMAXPROCS=1`에서 간헐 실패했다. 구독이 생길 때까지 `Eventually`로 기다리게 했다.
- GREEN: `go test -race ./internal/multichain` 통과.

### 2.4 writer 락

- RED: `TestWriterDoAfterCloseBeganReturnsClosedImmediately`가 "do blocked after close began"으로 실패했다. 대기 중인 `do`가 `w.mu`를 쥐어서 새 `do`가 락에서 멈췄다. 나머지 세 시험은 옛 코드에서도 통과한다(회귀 방지용).
- 수정: `do`가 락 안에서 닫힘 확인과 `senders.Add(1)`만 하고 락 밖에서 전송한다. `close`는 `closed`를 세운 뒤 `sync.Once` 안에서 `senders.Wait()` 다음에 채널을 닫는다. 채널의 소유자는 `close` 하나다.
- 대기 지점 관측은 `Done()` 호출을 알려 주는 컨텍스트로 했다. `time.Sleep`을 쓰지 않았다.
- `BeginBlock` 단독 호출 AST 시험과 `pkg/fetch` goleak은 `go test -race -short ./pkg/fetch`로 통과했다.

### 2.5 필터 스냅샷

- RED: `TestGetFilterReturnsSnapshot`(복사본이 아니라 같은 포인터)와 `TestConcurrentPollAndSetPollPointHasNoRace`(`-race`가 `filter_manager.go:178/191`의 `LastPollBlock`, `LastPollHash`를 보고)가 실패했다.
- 수정: `GetFilter`가 락 안에서 얕은 복사본을 반환한다. `Filter` doc comment에 소유와 불변 전제를 적었다. 없는 필터는 `nil, false`로 이전과 같다.
- GREEN: `go test -race ./pkg/api/jsonrpc` 통과.

### 2.6 구독 엔진 종료

- RED: `TestServerStopClosesSubscriptionEngine`과 `TestChainRoutesStopClosesSubscriptionEngine`가 "engine's bus subscription outlived the server"로 실패했다.
- 수정: `SubscriptionServer.Close()`를 더했다. 엔진을 멈추고 `closed`를 세워 엔진이 다시 뜨지 않게 하며, 닫힌 뒤 `Handler`는 503을 낸다. 여러 번 불러도 안전하다. `Server.stopBackground`와 `chainHandlers.stop`이 부른다.
- `TestSubscriptionServerCloseIsIdempotent`는 `Close`가 없던 코드에서 컴파일되지 않아 RED를 따로 만들지 못했다. 위 두 시험이 RED를 증명한다.
- 직접 구독(`direct`) 연결: `Close`는 엔진 쪽만 정리한다. `direct` 모드의 연결은 추적하지 않아 클라이언트가 끊을 때까지 남는다. 후속 항목이다(남은 위험).
- GREEN: `go test -race ./pkg/api/...` 통과.

## `-count=200` 게이트

모두 `GOMAXPROCS=1 go test -race -count=200 -run '<새 시험>' <패키지>` 한 번씩이다.

| 패키지 | 결과 |
| --- | --- |
| `./pkg/api/jsonrpc` | ok, 61.5초 |
| `./pkg/api` | ok, 3.3초 |
| `./pkg/fetch` | ok, 7.9초 |
| `./internal/multichain` | ok, 41.8초 (보정 커밋 뒤) |
| `./pkg/app` | ok, 56.3초 (`TestFailedStartReleasesRPCProxy` 포함, 20분 예산 안) |

multichain 게이트의 첫 시도는 트래커 시험의 간헐 실패(커밋 11에서 고침)로 중단했고, 고친 뒤 처음부터 다시 돌려 통과했다. 부분 합산은 하지 않았다.

## 실행한 명령

| 명령 | 결과 |
| --- | --- |
| `go build ./...` | 통과 |
| `go vet ./...` | 통과 |
| `make lint` | 0 issues |
| `make test-ci-short` | 통과(EXIT=0, FAIL 0건). `pkg/app` 골든과 API 스냅샷 시험 포함 |
| `go test -race -short ./pkg/fetch` | 통과 |
| `go test -race ./internal/multichain ./pkg/api/...` | 통과 |
| `go.mod`, `go.sum` diff | 0줄 |

Go 명령은 샌드박스에서 캐시 락이 막혀 `dangerouslyDisableSandbox`로 돌렸다(알려진 이유).

## 넘긴 항목(Phase 6)

- `Transaction.receipt` 필드의 리졸버 누락
- DB 스냅샷을 잡은 채 외부 RPC를 호출하는 구조(`execution_snapshot.go`)

## 하지 않은 것과 남은 위험

- `make test-ci-postgres-short`: Docker PostgreSQL이 필요해 이 환경에서 돌리지 않았다. 이 작업이 건드린 경로의 시험은 Pebble로 돈다.
- 직접 구독(`direct`) 연결 추적과 종료: 2.6의 남은 위험이다.
- 골든과 스냅샷 파일은 고치지 않았다. `make test-ci-short`의 `pkg/app` 골든 시험이 통과했다.
- `betterleaks`: 커밋마다 staged 스캔을 하지 못했다. 커밋을 모두 만든 뒤 `betterleaks git . --log-opts="main..HEAD"`로 브랜치 전체를 스캔했고 "no leaks found"였다. push 전에 오케스트레이터가 staged 스캔 규칙대로 한 번 더 돌린다.

## 리뷰 반영 (D1)

리뷰의 D1(Stop이 끝나기 전에 상태가 Stopped가 되어 새 Start가 끼어든다)을 고쳤다.

### RED

`TestStartDuringCancelledStartTailIsRefused`(`internal/multichain/instance_lifecycle_test.go`)를 추가했다. 취소된 시작이 "chain instance stopped while starting"을 로그하는 순간(`zap.Hooks`) 두 번째 `Start`를 부른다. 로그 훅이 순서를 고정하므로 `time.Sleep`으로 맞추지 않는다.
`zap.NewNop`은 훅을 실행하지 않아 활성 코어(`discardCore`)를 쓴다.

수정 전 코드의 결과:

```
--- FAIL: TestStartDuringCancelledStartTailIsRefused (0.10s)
    instance_lifecycle_test.go:163:
        Error:      	Expected error with "chain is already running" in chain but got nil.
        Messages:   	a Start during the Stop is refused
FAIL	github.com/0xmhha/indexer-go/internal/multichain	0.645s
```

두 번째 `Start`가 통과했다는 뜻이다. 리뷰가 본 좀비(status=stopped, 인덱서 분리, run 미종료)의 원인이 그대로 드러났다.

### 수정 (`internal/multichain/instance.go`)

- `Start`(`:112`): factory 뒤 취소 여부를 `runCtx.Err() != nil || status == StatusStopping`으로 판단한다.
- `finishStoppedStart`(`:148-156`): `idx.Close()`만 하고 상태를 바꾸지 않는다. Stop이 진행 중이면 상태는 `Stopping`으로 남고 Stop이 끝에서 `Stopped`로 바꾼다(`:215`).
- `Stop`의 `starting` 대기 시간 초과 경로(`:181-185`): `return nil` 앞에서 `Stopped`로 바꾼다. 늦게 돌아온 `Start`는 `runCtx.Err()`로 정지를 알아채고 상태를 건드리지 않는다.
- 호출자 ctx만 끝난 경우(Stop 없음)는 아무도 `Starting`을 벗어나게 하지 않으므로, 이 경우에 한해 `Start`가 `Stopped`로 바꾼다(`:117-119`). 조건은 상태가 `Starting`이고 `ci.starting`이 자기 채널일 때다. 새 `Start`가 이미 들어왔으면 건드리지 않는다.
- 락 순서: 락은 `statusMu` 하나다. `Start` 주석에 적었다.
- 건드리지 않은 것: `Stop`의 ctx 마감 경로(`:208-212`)는 수정 전부터 `Wait` 고루틴을 남긴 채 `Stopped`로 바꾼다. 이 경로는 넓히지 않았다.

### 게이트

패턴 `^(TestManagerConfigValidateAppliesChainDefaults|TestStopDuringStartLeavesNoZombie|TestStartDuringCancelledStartTailIsRefused|TestConcurrentStartStopHasNoRace|TestStopJoinsMetricsTracker)$`

| 명령 | 결과 |
| --- | --- |
| `GOMAXPROCS=1 go test -race -count=200 -run <패턴> ./internal/multichain` | ok, 62.3초 |
| `go test -race -count=200 -run <패턴> ./internal/multichain` | ok, 62.4초 |
| `go test -count=200 -run <패턴> ./internal/multichain` | ok, 61.0초 |
| `go test -race -short ./internal/multichain ./pkg/app -run 'Multi\|Chain\|Instance'` | ok (1.7초, 8.4초) |
| `go test -race -short ./internal/multichain` | ok, 4.7초 |
| `go build ./...`, `go vet ./...` | 통과 |
| `GOTOOLCHAIN=go1.26.8 make lint` | 0 issues |
| `make test-ci-short; echo EXIT=$?` 첫 실행 | EXIT=2. `pkg/api`의 `TestServerStopClosesSubscriptionEngine`가 한 번 실패했다(연결이 닫히지 않아 i/o timeout) |
| `make test-ci-short; echo EXIT=$?` 재실행 | EXIT=0, FAIL 0건 |

첫 실행의 실패는 D1과 무관하다. 이 수정은 `internal/multichain`만 바꾼다. 같은 시험을 단독으로 세 번 돌리면 모두 통과했다. 전체 시험을 병렬로 돌릴 때 dial 직후 `Stop`이 연결 등록보다 먼저 도는 창으로 보이지만 원인은 확인하지 못했다(확인 안 됨). 리뷰 3.6의 "남는 창"과 같은 계열이다. 후속으로 시험을 `Eventually`로 기다리게 하는 것을 검토할 만하다.

## 리뷰 반영 (간헐 실패)

`make test-ci-short`에서 `TestServerStopClosesSubscriptionEngine`가 한 번 실패한 원인을 찾아 고쳤다.

### 원인: 제품 경쟁 상태다

- `Handler`는 닫힘을 검사한 뒤 `ServeHTTP`로 넘긴다. `ServeHTTP`는 업그레이드를 끝내고 나서야 `subscriptionEngine()`을 부른다.
- 이 사이에 `Close`가 끝나면 `subscriptionEngine()`은 닫힘 때문에 nil을 돌려준다. 연결은 `stream` 없이 직접 구독 경로로 남고 아무도 닫지 않는다.
- 시험만의 문제가 아니다. dial이 돌아온 시점에 서버 쪽 `Connect`가 끝났다는 보장이 없어서 시험이 이 창을 연 것이다.
- 증거 1: 수정 전 코드에서 시험 바이너리를 6개 동시에 `GOMAXPROCS=2`, 각 400회 돌리자 2400회 중 14회 실패했다(`stayed open ... i/o timeout`). `-count=300` 단독 실행은 통과했다.
- 증거 2: 수정 후 같은 부하에서 2400회 중 0회 실패했다.

### 수정과 RED/GREEN

- `ServeHTTP`가 엔진을 얻은 뒤 엔진이 nil이고 서버가 닫혔으면 연결에 going-away 닫기 프레임을 보내고 끊는다. 닫힘은 되돌아가지 않으므로 이 판정은 `Close` 순서와 무관하게 맞다.
- 엔진을 얻은 뒤 `Close`가 오는 경우는 `Engine.Connect`가 이미 연결을 실패 처리한다.
- 결정적 시험 `TestSubscriptionUpgradeAfterCloseIsClosed`(`pkg/api/graphql/subscription_close_test.go`)는 `SetCheckOrigin` 콜백 안에서 `Close`를 불러 `Close`를 업그레이드 안으로 넣는다. 수정 전에는 10초 i/o timeout으로 실패(RED), 수정 후 통과(GREEN).
- 직접 구독(`direct`) 연결 추적은 이번에도 범위 밖이다.

### 2번: 호출자 ctx 취소 분기 시험

- `TestCallerCancelDuringStartWithoutStopLeavesStopped`를 추가했다. 팩토리가 도는 중 호출자 ctx를 취소하고 `Stop`은 부르지 않는다.
- 이후 상태는 `Stopped`, 인덱서는 한 번 닫히고 실행되지 않았다. 다음 `Start`는 성공한다.
- 분기(`ci.status == StatusStarting && ci.starting == starting`)를 `false &&`로 임시로 막으면 `Starting`에 머물러 실패했다(RED). 복원 후 통과했다.

### 게이트

| 명령 | 결과 |
| --- | --- |
| `GOMAXPROCS=1 go test -race -count=200 -run '^TestSubscriptionUpgradeAfterCloseIsClosed$' ./pkg/api/graphql` | ok 1.605s |
| `go test -race -count=200 -run '^TestSubscriptionUpgradeAfterCloseIsClosed$' ./pkg/api/graphql` | ok 1.559s |
| `GOMAXPROCS=1 go test -race -count=200 -run '^TestServerStopClosesSubscriptionEngine$' ./pkg/api` | ok 2.697s |
| `go test -race -count=200 -run '^TestServerStopClosesSubscriptionEngine$' ./pkg/api` | ok 2.379s |
| `GOMAXPROCS=1 go test -race -count=200 -run '^TestCallerCancelDuringStartWithoutStopLeavesStopped$' ./internal/multichain` | ok 1.506s |
| `go test -race -count=200 -run '^TestCallerCancelDuringStartWithoutStopLeavesStopped$' ./internal/multichain` | ok 1.373s |
| `go build ./...`, `go vet ./...` | 통과 |
| `GOTOOLCHAIN=go1.26.8 make lint` | 0 issues |
| `make test-ci-short; echo EXIT=$?` 1회차, 2회차 | EXIT=0, EXIT=0 (각 FAIL 0건, ok 120개) |
