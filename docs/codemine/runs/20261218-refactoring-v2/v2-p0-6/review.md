# V2-P0-6 검토

검토자는 구현자와 다른 서브에이전트다. 구현 보고(`progress.md`)를 믿지 않고 코드를 직접 읽었다.
대상은 브랜치 `fix/shutdown-concurrency-config`이고, 검토 전에 로컬 `main`(`d4b08d0`)으로 리베이스했다. 충돌은 없었다.
줄 번호는 리베이스 뒤 HEAD 기준이다.

## 1. 결론

계획 2.1~2.10의 열 항목이 모두 들어 있다. 그러나 머지를 막는 결함이 하나 있다(3.3의 D1).

D1은 시작 중인 체인을 Stop이 멈추는 도중에 생긴다. Stop이 끝나기 전에 상태가 `Stopped`가 되어 새 Start가 끼어든다.
그 결과 두 가지가 실제로 재현됐다.

- `make test-ci-short`가 실패한다. `internal/multichain`의 `TestConcurrentStartStopHasNoRace`가 `panic: sync: WaitGroup is reused before previous Wait has returned`(`instance.go:181`)로 패키지를 멈춘다. 같은 시험만 `-count=30`으로 돌리면 30번 중 2번 실패한다.
- `go test -race -short ./internal/multichain`가 `instance.go:180`의 `runningWg` 데이터 레이스와 "indexer 5 closed once" 실패를 보고한다.

계획의 `GOMAXPROCS=1 -race -count=200` 게이트는 이 경합을 잡지 못했다. 구현자 보고와 내 재실행 모두 통과했다. 한 CPU에서는 그 창이 거의 열리지 않기 때문이다.
고칠 위치와 방법은 3.3에 적었다. 이 결함을 고치기 전에는 기본 PR CI(`test-ci-short`)가 실패하므로 머지할 수 없다.

RED 시험 일곱 개를 수정 전 코드로 되돌려 실제로 실패하는 것을 확인했다(4장). 되돌린 파일은 모두 복원했고 작업 트리는 깨끗하다.

---

## 2. 항목별 판정

| 항목 | 위치 | 판정 |
| --- | --- | --- |
| 2.1 Shutdown과 Run | `pkg/app/start.go:87`, `:97-125` | OK |
| 2.2 실패 시작의 해제 순서 | `pkg/app/app.go:1241-1337`, `:1340-1347`, `:1349-1351`, `:1524-1530` | OK |
| 2.3 multichain 인스턴스 | `internal/multichain/instance.go:68-206`, `:341-367` | 수정 필요(D1, 머지 차단) |
| 2.4 writer 락 | `pkg/fetch/writer.go:46-53`, `:90-128` | OK |
| 2.5 필터 스냅샷 | `pkg/api/jsonrpc/filter_manager.go:26-32`, `:141-152` | OK |
| 2.6 구독 엔진 종료 | `pkg/api/graphql/subscription.go:119`, `:153-171`, `:1361-1364`; `pkg/api/server.go:514-516`; `pkg/api/chains.go:72`, `:90-92`, `:239` | OK |
| 2.7 ingest `HealthOnly` | `pkg/api/config.go:181-185` | OK |
| 2.8 JSON 로그 수준 | `cmd/cli/commands.go:131`, `internal/logger/logger.go:65-74` | OK |
| 2.9 `node_feed_socket` 경고 | `internal/config/config.go:1799-1816` | OK |
| 2.10 체인 기본값 | `internal/multichain/config.go:104-109` | OK |

---

## 3. 세부 검토

### 3.1 Shutdown과 Run (2.1)

- `runUntilDone`은 `defer shutdown()`을 한 번만 건다(`start.go:98`). 어느 경로로 끝나도 `shutdown`은 한 번 불린다.
- `ctx`가 끝나면 `run` 반환을 `grace` 동안 기다린다(`:109-121`). 타이머는 `defer timer.Stop()`으로 정리한다.
- `errc`는 버퍼 1이다(`:100`). 유예가 지나 포기해도 `run` 고루틴은 반환할 때 막히지 않는다. 누수가 없다.
- `Run`을 시작하지 않은 경우: `runUntilDone`은 항상 `run`을 띄운다. `Shutdown`만 직접 부르는 호출처(`determinism.go:26`, `apptest.go:80`, `chainIndexer.Close` `app.go:741`)는 `Run`을 기다리지 않으므로 교착이 없다.
- `Shutdown` 두 번 호출과 동시 호출: `Shutdown` 자체에 재진입 보호가 없다. `storage.Close`가 두 번 불린다. 수정 전 코드도 같았고 이 작업의 호출 경로는 두 번 부르지 않는다. 범위 밖이다.
- 정지 요청 뒤 `run`의 오류는 경고만 남기고 `nil`을 반환한다(`:113-117`). 수정 전에는 오류를 보지도 않고 `nil`을 반환했다. 종료 코드는 같다. 계획에 없던 결정이지만 `progress.md`에 이유가 있고 타당하다.
- 종료 시간: 신호 뒤 최대 `grace` 30초 + `Shutdown` 30초다. Compose의 SIGTERM 120초 안이다.
- 멀티체인 모드에서 `run`은 `multichainManager.Start`가 끝난 뒤에야 `ctx.Done()`을 기다린다(`app.go:1160-1167`). 그래서 이 변경으로 `Shutdown`의 `multichainManager.Stop`은 `Start`가 끝난 뒤에 실행된다. 2.3의 시작 중 정지 경합을 운영 경로에서 한 번 더 줄인다.
- 로그 위치: `Application stopped with error`를 남기고 오류를 반환하는 것은 수정 전과 같다.

### 3.2 실패 시작의 해제 순서 (2.2)

`releaseSteps`(`app.go:1241-1337`)를 수정 전 `Shutdown`(main `app.go:1208-1294`)과 한 줄씩 맞췄다.

| 순서 | 수정 전 Shutdown | releaseSteps | 수정 전 closeAfterFailedStart |
| --- | --- | --- | --- |
| 1 | executionFeed.Stop | execution_feed | 같음 |
| 2 | managedFeed.Stop | managed_feed | 같음 |
| 3 | notificationService.Stop(ctx) | notifications | 없었음 |
| 4 | apiServer.Stop(ctx) | api_server | 없었음 |
| 5 | rpcProxy.Stop | rpc_proxy | 없었음 |
| 6 | contractVerifier.Close | contract_verifier | 없었음 |
| 7 | multichainManager.Stop(ctx) | multichain | 없었음 |
| 8 | closeOrderBook | orderbook | 3번째 |
| 9 | closeOperations | operations | 4번째 |
| 10 | records.Detach, DetachProgress | detach | 5번째 |
| 11 | fetcher.Close | fetcher | eventBus 뒤(역순) |
| 12 | eventBus.Stop | eventbus | fetcher 앞(역순) |
| 13 | 최종 높이 로그, storage.Close | storage | 높이 로그 없음 |
| 14 | nodeFeed.Close | node_feed | 같음 |
| 15 | client.Close | client | 같음 |
| 16 | stopRPCArchive | rpc_archive | 같음 |
| 17 | closeEraSource | era_source | 같음 |

- `Shutdown`의 순서, 대상, 로그 문구, 30초 제한(`constants.DefaultShutdownTimeout`)이 그대로다.
- `closeAfterFailedStart`가 같은 목록을 10초 제한으로 실행한다. fetcher를 eventbus보다 먼저 join한다.
- 한 번 실행에서 각 단계는 한 번만 돈다. `newApp`의 `init*` 함수는 실패할 때 이 단계들이 닫는 자원을 스스로 닫지 않는다(`initRPCProxy` `:1032-1056`, `initContractVerifier` `:1059-1110`는 실패하면 필드에 넣지 않는다). 그래서 두 번 해제되는 자원이 없다.
- 새로 더한 단계가 시작 전 자원에 안전한지 확인했다. `NotificationService.Stop`(`internal/notifications/service.go:331-336`)과 `Manager.Stop`(`internal/multichain/manager.go:117-122`)은 실행 중이 아니면 바로 `nil`을 반환한다. `apiServer`는 `initAPIServer`의 마지막에야 채워지고 그 뒤 실패 경로가 없다.
- 멀티체인 자식의 실패 경로(`newChainIndexer`, `app.go:690-712`)도 같은 함수를 쓴다. 자식의 알림 서비스는 시작 전이라 위 확인대로 안전하다.
- 사소한 차이 둘. 실패 시작에서도 `Final statistics`와 `Notification service stopped` 정보 로그가 나온다. 수정 전 `Shutdown`은 30초 컨텍스트를 두 피드를 멈춘 뒤 만들었고, 이제는 그 전에 만든다. 피드의 `Stop`은 컨텍스트를 받지 않으므로 영향이 없다.

### 3.3 multichain 인스턴스 (2.3)

확인한 것:

- `cancelFunc`와 `starting`은 `statusMu` 안에서만 읽고 쓴다(`instance.go:83-89`, `:151-158`). `-race` 보고가 사라졌다.
- `starting` 채널은 `Start`가 만들고 `defer close(starting)`으로 한 번만 닫는다(`:87-90`). `Stop`은 기다리기만 한다(`:169-176`). 채널 소유 규칙에 맞다.
- `runningWg.Add(1)`을 락 안에서 한다(`:120`). `Stop`의 `Wait`가 Add를 놓치지 않는다.
- factory가 오류로 끝났는데 정지 요청이 있으면 실패로 기록하지 않는다(`:98-102`). 재시작 정책이 이 경우를 실패로 세지 않는다.
- `trackMetrics`는 `run` 안의 WaitGroup으로 join된다(`:351-359`). `run`의 `defer runningWg.Done()`(`:342`)이 가장 늦게 실행되므로, `Stop`이 `runningWg.Wait` 뒤 `idx.Close()`를 부를 때 트래커는 이미 끝났다. 계획의 "runningWg에 등록"과 효과가 같고, 인덱서가 스스로 실패한 경우에도 트래커가 남지 않는다. 더 나은 선택이다.
- 락 순서: 이 파일의 락은 `statusMu` 하나다. `fail`, `setStatus`는 락을 놓은 뒤 부른다. 중첩이 없다.
- 고루틴의 종료 경로: `run`은 `runCtx` 취소로, 트래커는 `trackCtx` 취소로 끝난다. `Stop`의 시간 초과 경로가 띄우는 `go func(){ <-done; idx.Close() }()`(`:200`)는 수정 전부터 있었고 `done`이 닫히면 끝난다.
- `ErrChainStopped`는 sentinel이고 `errors.Is`로 구분할 수 있다(`errors.go:15-17`). 재시작 모니터(`manager.go:337-341`)는 이 오류를 "failed to auto-restart chain"으로 로그한다. 동작은 맞고 문구만 어색하다. 범위 밖이다.

**D1 (수정 필요, 머지 차단): Stop이 끝나기 전에 상태가 Stopped가 되어 새 Start가 끼어든다.**

- 위치: `finishStoppedStart`가 `ci.setStatus(StatusStopped)`를 한다(`instance.go:144`). 그런데 이 시점의 `Stop`은 아직 진행 중이다. `starting`이 닫히길 기다린 뒤(`:169-176`) `runningWg.Wait`, `ci.Indexer` 분리, `setStatus(StatusStopped)`를 한다(`:179-204`).
  `:110`의 주석은 "Stop이 상태 변경을 소유한다"고 적지만 코드는 두 곳에서 상태를 바꾼다.
- 경합: 상태가 `Stopped`가 된 순간부터 `Stop`이 끝날 때까지 다른 `Start`가 `:70`의 검사를 통과한다. 그 `Start`의 factory가 빨리 끝나면 `Indexer`를 채우고 `run`을 띄운다(`:115-124`).
  이어서 `Stop`이 그 `Indexer`를 떼어 내고(`:187-190`), 자기가 취소하지 않은 `run`을 `runningWg.Wait`로 기다리다 `ctx` 마감에 걸리고, 상태를 `Stopped`로 바꾼다(`:204`).
  결과는 이 작업이 막으려던 것과 같다. 상태는 `Stopped`, `Indexer`는 nil인데 두 번째 인덱서가 돌고 닫히지 않는다.
- 재현 1(결정적): 커밋하지 않은 시험으로 확인했다. 첫 `Start`가 "chain instance stopped while starting"을 로그하는 순간 두 번째 `Start`를 부르게 했다(`zap.Hooks`).
  `Stop`이 끝난 뒤 `status=stopped indexerNil=true b.runs=1 b.closes=0`이었다. 두 번째 인덱서가 돌고 있는데 상태는 `Stopped`이고 아무도 닫지 않는다. 시험 파일은 지웠다.
- 재현 2(CI): 같은 창에서 `WaitGroup` 재사용이 일어난다. 두 번째 `Start`가 `runningWg.Add(1)`을 하는 동안, 첫 `Stop`이 띄운 `runningWg.Wait` 고루틴(`:180-183`)이 아직 깨어나는 중일 수 있다.
  다른 `Stop`이 두 번째 run을 끝내 카운터가 0이 된 직후 세 번째 `Start`가 `Add`하면 Go 런타임이 `panic: sync: WaitGroup is reused before previous Wait has returned`를 낸다. `-race`에서는 같은 자리가 데이터 레이스로 보고된다.
  `TestConcurrentStartStopHasNoRace`가 이 경로를 밟아 `make test-ci-short`와 `go test -race -short`가 실패한다(`validation.md` 2장).
- 실제로 일어날 수 있는 경로: `Start`와 `Stop`은 패키지 밖에 공개되어 있지 않다. `Manager.Stop`이 재시작 모니터를 취소만 하고 join하기 전에 인스턴스를 멈추므로(`manager.go:131-144`), 모니터가 `checkAndRestartFailedChains`의 `Start`(`:337`)를 막 시작한 경우가 운영의 유일한 경로다. 운영에서 일어날 확률은 낮다.
  그러나 새 시험이 이 경로를 일으켜 기본 CI가 간헐 실패하므로 머지를 막는다.
- 참고: `Stop`이 `ctx` 마감으로 빠지는 경로(`:197-201`)도 `Wait` 고루틴을 남긴 채 상태를 `Stopped`로 바꾼다. 그 뒤의 `Start`가 같은 `WaitGroup` 재사용을 일으킬 수 있다. 이 경로는 수정 전부터 있었다(main `instance.go:136-150`). 아래 수정은 이 경로를 넓히지 않는다.
- 고치는 방법(이 순서로 한 커밋):
  1. `Start`는 factory 뒤 취소 여부를 상태 대신 실행 컨텍스트로 판단한다. `if runCtx.Err() != nil || ci.status == StatusStopping`(계획 2.3의 2번 문구와 같다).
  2. 정지된 시작 경로(`finishStoppedStart`)는 `idx.Close()`만 하고 상태를 바꾸지 않는다. 상태는 `Stopping`으로 남고, `Stop`이 `:204`에서 `Stopped`로 바꾼다.
  3. `Stop`이 `starting` 대기에서 시간 초과로 빠질 때(`:172-174`) `return nil` 앞에서 `ci.setStatus(StatusStopped)`를 한다. 늦게 돌아온 `Start`는 1번의 `runCtx.Err()`로 정지를 알아채므로 상태를 건드릴 필요가 없다.
  4. RED 시험: 재현 1을 시험으로 남긴다. 고친 뒤에는 두 번째 `Start`가 `Stopping` 때문에 `ErrChainAlreadyRunning`으로 거부되어야 한다. 그리고 `Stop` 뒤 실행 중인 인덱서가 없어야 한다.
  5. 게이트: `GOMAXPROCS=1`만으로는 이 경합을 잡지 못한다. 고친 뒤 `GOMAXPROCS=1 go test -race -count=200`에 더해 기본 GOMAXPROCS로 `go test -race -count=200 -run '^TestConcurrentStartStopHasNoRace$' ./internal/multichain`과 `go test -short -count=200 -run` 같은 패턴(레이스 빌드 없이)을 한 번씩 돌린다.

### 3.4 writer 락 (2.4)

- `do`는 락 안에서 `closed` 확인과 `senders.Add(1)`만 하고, 전송은 락 밖에서 한다(`writer.go:95-111`). 두 분기 모두 `senders.Done()`을 한 번 부른다.
- `close`는 락 안에서 `closed = true`만 하고, `closeOnce` 안에서 `senders.Wait()` 뒤 `close(w.cmds)`를 한다(`:117-128`). 모든 `Add`는 `closed = true`보다 먼저 일어나므로 `WaitGroup`의 Add/Wait 순서 규칙을 지킨다. 닫힌 채널에 보내는 일이 없다.
- 채널을 닫는 곳은 `close` 하나다. 채널 소유 규칙에 맞다.
- 명령 순서: 한 호출자의 명령은 응답을 기다리므로 순서가 그대로다. 여러 호출자가 가득 찬 큐에서 기다리면, 수정 전에는 락 획득 순서였고 지금은 채널의 전송 대기열 순서다. 둘 다 도착 순서이고 계약이 정한 순서는 원래 없었다.
- `ctx` 취소: 큐가 가득 찬 채 취소되면 `ctx.Err()`를 반환한다(`:108-110`). `TestWriterDoHonorsContextWhileQueueFull`이 이를 지킨다.
- 단일 writer 계약: `loop`, `exec`, `inWriterKey`, 패닉 복구는 바뀌지 않았다. `BeginBlock` AST 시험은 `test-ci-short`에서 통과했다.
- writer 명령 안에서 `close`를 부르면 교착하는 것은 수정 전과 같다(`<-w.stopped`). 범위 밖이다.

### 3.5 필터 스냅샷 (2.5)

- `GetFilter`가 락 안에서 구조체 사본을 반환한다(`filter_manager.go:141-152`). 없는 필터는 `nil, false`로 전과 같다.
- 사본이 충분히 깊은지 확인했다. `Filter`의 필드 중 공유되는 것은 `LogFilter *port.LogFilter` 하나다. `port.LogFilter`의 `Addresses`, `Topics` 슬라이스는 `NewFilter` 뒤 아무도 쓰지 않는다.
  `filter_manager.go:408-413`은 새 `port.LogFilter`를 만들어 슬라이스를 읽기만 하고, `methods_filter.go:349`는 저장소에 넘긴다. Pebble과 PostgreSQL 저장소의 `GetLogs`에서 필터 필드에 쓰는 코드를 찾지 못했다(`grep`로 확인).
  그래서 얕은 복사로 충분하다. doc comment(`:26-32`)가 이 전제를 적는다.

### 3.6 구독 엔진 종료 (2.6)

- `Close`는 `engineMu` 안에서 `closed`를 세우고 엔진을 멈춘다(`subscription.go:159-164`). 여러 번 불러도 안전하다. 닫힌 뒤 `subscriptionEngine`은 nil을 반환한다(`:119`).
- 락 순서: `engineMu` 안에서 버스 `Unsubscribe`와 `engine.Close`를 부르는 것은 기존 `stopEngine`과 같다. 버스 쪽에서 `engineMu`를 잡는 경로는 없다.
- `Server.stopBackground`(`server.go:514-516`)와 `chainHandlers.stop`(`chains.go:90-92`)이 `Close`를 부른다. `chainRoutes.lookup`이 체인 재시작으로 옛 핸들러를 버릴 때(`chains.go:183-185`)도 `stop`을 거치므로 옛 엔진이 이제 닫힌다.
- 남는 창(낮음, 범위 밖): `Handler`의 닫힘 검사(`:1361`)를 통과한 요청이 업그레이드 뒤 `ServeHTTP`의 `subscriptionEngine()`(`:266`)에 닿기 전에 `Close`가 끝나면, 그 연결은 엔진 없이 직접 구독으로 처리된다. 업그레이드된 연결은 `http.Server.Shutdown`이 기다리지 않기 때문이다. 이 연결은 아래 직접 구독 문제와 같은 성격이다.

**구현자가 보고한 미해결 항목: 직접 구독(`direct`) 연결을 `Close`가 추적하지 않는다.**

- 확인: 맞다. `subscriptionClient`는 서버의 목록에 등록되지 않는다. 직접 구독 연결은 클라이언트가 끊거나 버스가 멈춰 구독 채널이 닫힐 때까지 남는다.
- 심각도: 낮다. 직접 구독은 `api.subscription_engine: false`로 켜는 되돌림 경로이고 기본값이 아니다. 단일 프로세스에서는 `Shutdown`이 곧 프로세스 종료로 이어진다.
  영향이 남는 곳은 멀티체인의 체인 재시작(옛 핸들러 교체)과, 서버를 여러 번 만들고 멈추는 시험이다.
- 귀속: 이 작업의 범위(엔진 종료)를 넘는다. 연결 추적은 구독 서버의 연결 수명 관리를 새로 만드는 일이다. 통합 WebSocket을 다루는 Phase 6(V2-P6) 또는 goleak 게이트를 넓히는 V2-P0-1에서 다루는 것이 맞다. V2-P0-1이 `pkg/api` 계열 goleak에서 이 연결을 만나면 그때 막힌다.

### 3.7 설정과 로그 (2.7~2.10)

- 2.7: `HealthOnly`이면 "하나 이상의 API" 검사를 건너뛴다(`config.go:183`). 다른 검증은 그대로다. `app.go`를 건드리지 않았다.
  관찰(범위 밖): ingest 역할도 `initAPIServer`에서 RPC 프록시와 컨트랙트 검증기를 만든다(`app.go:921-933`). 이 서버는 그 API를 내보내지 않으므로 프록시 worker가 쓰이지 않고 돈다. 수정 전에는 ingest+API 조합이 시작조차 못 해 드러나지 않았다.
- 2.8: `NewProductionWithLevel`은 `zap.NewProductionConfig()`를 복사하고 `Level`만 덮어쓴다(`logger.go:68-74`). 샘플링과 오류 스택 추적이 그대로라 로그량이 늘지 않는다. 빈 수준 문자열은 zap이 info로 읽는다. 오류는 `%w`로 감싼다.
- 2.9: 맵과 이름 목록을 순서 있는 한 목록으로 합쳤다(`config.go:1799-1816`). 기존 여섯 항목의 순서가 같고 `source.node_feed_socket`이 여섯 번째 자리에 들어간다. 이중 정의가 사라져 재발할 수 없다.
- 2.10: 인덱스로 순회한다(`multichain/config.go:104-109`). 운영 경로에서 실제로 달라지는 값은 `AdapterType`이 빈 문자열에서 `auto`로 채워지는 것뿐이다. `newChainIndexer`(`app.go:690-694`)는 `auto`를 빈 문자열로 바꾸므로 프로필 선택은 같다.
  눈에 보이는 차이는 `GET /chains`와 `ChainInfo.AdapterType`이 빈 값 대신 `auto`를 보이는 것이다. `pkg/app/testdata`에는 이 값이 없고(`grep`), `test-ci-short`의 `pkg/app`과 `pkg/api`가 통과했다.

### 3.8 범위 밖 변경, 오류, 로그, 누수

- 범위 밖 동작 변경: 3.2의 실패 시작 로그 두 줄, 3.7의 `AdapterType` 표시값 외에는 찾지 못했다. 골든과 API 스냅샷 파일은 바뀌지 않았다(`git diff main...HEAD --stat`에 `testdata` 없음).
- 오류 감싸기: 새 오류는 sentinel(`ErrChainStopped`)이거나 `%w`로 감쌌다.
- 로그: 새 코드는 로그 후 오류를 반환하지 않는다. `runUntilDone`의 오류 로그는 수정 전과 같은 자리다.
- 고루틴 누수: 새 고루틴은 `runUntilDone`의 `run` 고루틴(버퍼 채널로 반환), `run`의 트래커(`trackCtx`로 종료)다. 둘 다 멈추는 경로가 있다. 시험의 고루틴(`lifecycleIndexer`의 `bus.Run`)은 `Close`에서 `bus.Stop`으로 끝난다.
- `go.mod`, `go.sum` 변경 없음. 새 외부 패키지 없음.
- 고정 `time.Sleep` 대신 `require.Eventually`, `require.Never`, 채널 신호를 쓴다(검증서 6.1의 3번).

---

## 4. RED 증명

수정 전 코드로 파일을 잠시 되돌려 시험을 돌렸다. 매번 `git checkout HEAD -- <파일>`로 복원했고 마지막에 `git status --short`가 비어 있었다.

| 되돌린 것 | 시험 | 수정 전 결과 |
| --- | --- | --- |
| `pkg/fetch/writer.go`(main판) | `TestWriterDoAfterCloseBeganReturnsClosedImmediately` | FAIL, `do blocked after close began` |
| `pkg/api/jsonrpc/filter_manager.go`(main판) | `TestGetFilterReturnsSnapshot`, `TestConcurrentPollAndSetPollPointHasNoRace`(`-race`) | FAIL, `Not equal`, `DATA RACE` `filter_manager.go:178`, `:191`, `:224` |
| `internal/multichain/instance.go`(main판) | `TestStopDuringStartLeavesNoZombie` | FAIL, `Stop returned while the factory was still building the indexer` |
| 같음 | `TestConcurrentStartStopHasNoRace`(`-race`) | FAIL, `DATA RACE` `instance.go:78/79`, `:122/123` |
| 같음 | `TestStopJoinsMetricsTracker` | FAIL, `Stop returned or closed the indexer while the tracker was reading` |
| `pkg/api/config.go`(main판) | `TestConfigValidateAllowsHealthOnlyWithoutAPIs` | FAIL, `at least one API ... must be enabled` |
| `pkg/api/server.go`(main판) | `TestServerStopClosesSubscriptionEngine` | FAIL, `the engine's bus subscription outlived the server` |
| `closeAfterFailedStart`를 수정 전 본문으로 | `TestFailedStartReleasesRPCProxy` | FAIL, goleak이 `internal/rpcproxy.(*PriorityQueue).DequeueWithTimeout` 고루틴을 보고 |
| `runUntilDone`의 유예 대기를 지운 판 | `TestRunUntilDoneJoinsRunBeforeShutdown` | FAIL, `Condition satisfied`(run 반환 전 shutdown) |

`TestReleaseStepsOrderMatchesShutdownContract`와 `TestSubscriptionServerCloseIsIdempotent`는 새 함수를 부르므로 수정 전 코드에서 컴파일되지 않는다. RED로 세지 않는다.
writer의 나머지 세 시험은 수정 전에도 통과하는 회귀 방지 시험이다(구현자 보고와 같다).
