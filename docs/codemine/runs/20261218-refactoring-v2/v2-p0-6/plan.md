# V2-P0-6: 동시성, 종료, 설정 버그

기준 main `1d6f8eed13d281355dd34e40d5e2e8302b3f622b`. 작업 보드는
[README](../README.md)다. 근거는 설계서 2.3의 11번과 12번, 4.2의 2번과 5번, 검증서 3장 Phase 0 행과 6.1이다.

## 1. 목적과 범위

종료와 시작 경로의 경합, 자원 누수, 락 보유 지연, 설정 해석 버그를 고친다. 항목은 열두 개 중 열 개를 고치고 두 개는 Phase 6으로 넘긴다.

고친다:

1. `Start`가 `Run`을 기다리지 않고 `Shutdown`을 호출하는 경합
2. `closeAfterFailedStart`의 종료 순서와 누락된 자원 해제
3. `multichain` 인스턴스의 `cancelFunc` 데이터 레이스, `Start`/`Stop` TOCTOU, 추적되지 않는 `trackMetrics` 고루틴
4. `writer.do`가 락을 잡은 채 블로킹 전송을 기다려 `close()`와 다른 `do()`가 지연되는 문제
5. `FilterManager.GetFilter`가 내보내는 `*Filter`의 데이터 레이스
6. `gqlSubServer`의 구독 엔진이 서버 종료 때 멈추지 않는 문제
7. `node.role: ingest`에서 API 서버 설정 검증이 실패하는 문제
8. JSON 로그 형식에서 `log.level`이 무시되는 문제
9. `UnsupportedSettings`가 `source.node_feed_socket`을 빠뜨리는 문제
10. `multichain/config.go`의 값 복사 루프가 기본값을 잃는 문제

Phase 6으로 넘긴다(7장에 이유):

- `Transaction.receipt` 필드의 리졸버 누락
- DB 스냅샷을 잡은 채 외부 RPC를 호출하는 구조(`execution_snapshot.go`)

범위 밖이다.

- `ShutdownCoordinator`로의 구조 통합은 Phase 1이 맡는다. 이 작업은 `Shutdown`과 `closeAfterFailedStart`가 같은 순서의 해제 단계를 쓰게 하는 최소 변경만 한다.
- `trackMetrics`의 설계 변경(이벤트 버스 구독 대신 다른 계측)은 하지 않는다. 고루틴의 소유와 종료만 고친다.
- `writer.go`의 구조(단일 소유 액터, `BeginBlock` 단독 호출)를 바꾸지 않는다. 락 범위만 줄인다.
- 실제 노드, 장기 운전 시험은 하지 않는다(HOLD).

이 샌드박스에서는 Go 모듈 캐시를 쓸 수 없어 `go test`를 돌리지 못했다. 아래 확인은 모두 소스를 읽어 한 것이다.

## 2. 항목별 확인과 수정

### 2.1 `Start`와 `Run`의 종료 경합

- 확인한 결함: `pkg/app/start.go:85-101`. `defer a.Shutdown()`을 걸고 `go func() { errc <- a.Run(ctx) }()`를 띄운 뒤 `select`로 `ctx.Done()` 또는 `errc`를 기다린다.
  `ctx.Done()`가 먼저 오면 `Run`이 끝났는지 확인하지 않고 `return nil`한다. 그 순간 deferred `Shutdown`이 저장소를 닫는데(`app.go:1274-1284`) `Run`의 고루틴은 아직 인덱싱 중일 수 있다.
  주석(`start.go:89-90`)이 "A stop request returns at once, as the process always has"라고 적고 있어 의도된 선택이지만, 닫힌 저장소와 가져오기 루프가 겹친다.
  `Shutdown`이 먼저 `fetcher.Close()`를 부르면(`app.go:1266-1268`) 쓰기 명령은 `ErrWriterClosed`로 끝나지만, `Run`이 쓰는 다른 자원(`followHeads`, `executionFeed`, 멀티체인 매니저)은 보호받지 못한다.
- 수정 방향: 종료 순서를 함수 하나로 분리한다. `runUntilDone(ctx, run func(context.Context) error, shutdown func(), log *zap.Logger, grace time.Duration) error`(비공개).
  `ctx.Done()`가 오면 `Run`이 반환하기를 `grace`(기본 `constants.DefaultShutdownTimeout`, 30초) 동안 기다린 뒤 `shutdown`을 부른다. `grace`가 지나면 경고를 남기고 `shutdown`을 부른다(기다림이 무한이 아니다).
  `Run`이 오류로 먼저 끝나면 지금처럼 오류를 반환하고 `shutdown`을 부른다. `errors.Is(err, context.Canceled)`는 정상 종료로 본다.
  `Start`는 `runUntilDone(ctx, a.Run, a.Shutdown, log, constants.DefaultShutdownTimeout)`을 부른다. 이 함수는 시험에서 가짜 `run`과 `shutdown`, 짧은 `grace`로 부를 수 있다.
  `Run`이 `ctx` 취소 뒤 반환하는지는 `run`(`app.go:1147`)이 `ctx`를 받는 구조라 이미 보장된다. `Run` 내부는 바꾸지 않는다.
- RED 시험: `pkg/app/start_shutdown_test.go`(신규).
  - `TestRunUntilDoneJoinsRunBeforeShutdown`: 가짜 `run`이 `ctx` 취소 뒤에도 신호 채널이 풀릴 때까지 블록한다. 시험이 `ctx`를 취소하고 일정 시간(`require.Never`로 짧게) `shutdown`이 불리지 않음을 확인한 뒤 신호를 풀면 그제야 불린다. 현재 코드는 취소 즉시 `shutdown`을 부르므로 실패한다(RED 증명은 `Start`의 현행 순서를 같은 가짜로 재현한 임시 시험으로 한다. 임시 시험은 커밋하지 않는다).
  - `TestRunUntilDoneGivesUpAfterGrace`: `run`이 끝나지 않으면 `grace`(시험에서 50ms) 뒤 `shutdown`이 불리고 함수가 반환한다.
  - `TestRunUntilDoneReturnsRunError`: `run`의 오류를 그대로 반환하고, 그 오류에도 `shutdown`이 한 번 불린다.
  - `TestRunUntilDoneTreatsCanceledAsNormalStop`.
- 동시성 게이트: 위 네 시험을 3장의 명령으로 `-count=200` 한 번에 돌린다.
- GREEN 기준: 위 시험 통과. 기존 `pkg/app`의 시작과 종료 시험(`role_test.go`, `shutdown`을 쓰는 시험)이 통과한다. 프로세스 종료 시험(SIGTERM)이 있으면 30초 안에 끝난다.

### 2.2 `closeAfterFailedStart`의 순서와 누락

- 확인한 결함: `pkg/app/app.go:1467-1493`(`closeAfterFailedStart`)가 `Shutdown`(`:1208-1307`)과 다르다.
  - 순서: `closeAfterFailedStart`는 `eventBus.Stop()`(`:1479-1481`)을 `fetcher.Close()`(`:1482-1484`)보다 먼저 한다. `Shutdown`의 주석(`:1264-1265`)은 "writer와 outbox relay를 먼저 join한 뒤 버스가 받은 이벤트를 비운다. 버스가 종료를 시작한 뒤에는 어떤 생산자도 넣을 수 없다"고 정한다. 정반대 순서다.
  - 누락: `closeAfterFailedStart`는 `rpcProxy.Stop()`, `contractVerifier.Close()`, `apiServer.Stop()`, `notificationService.Stop()`, `multichainManager.Stop()`을 하지 않는다.
    `initAPIServer`(`:916-1014`)는 `initRPCProxy`(`:1032-1049`, `proxy.Start()`로 고루틴을 띄운다)를 하고 `initContractVerifier`를 한 뒤 `api.NewServerWithOptions`를 부른다.
    그 뒤 단계가 실패하면(예: `NewServerWithOptions`의 설정 검증 실패) 프록시 고루틴이 `closeAfterFailedStart`에서 정리되지 않아 같은 프로세스의 다음 시도로 누수된다.
    멀티체인 자식 App(`:696-710`)은 API 서버를 갖지 않아 영향이 적다.
- 수정 방향(최소): 해제 단계를 한 곳에 둔다. `type releaseStep struct{ name string; do func() }`와 `func (a *App) releaseSteps() []releaseStep`(비공개)가 `Shutdown`의 해제 순서를 정의한다. 순서는 다음이며 `Shutdown`의 현행 순서를 그대로 옮긴 것이다.
  `executionFeed`, `managedFeed` → 알림 서비스 → API 서버 → RPC 프록시 → 컨트랙트 검증기 → 멀티체인 매니저 → 오더북 → 운영 모니터 → `records.Detach`, `fetch.DetachProgress` → `fetcher` → `eventBus` → `storage` → `nodeFeed` → `client` → RPC 아카이브 → era 소스.
  각 단계는 해당 자원이 nil이면 아무것도 하지 않는다. `Shutdown`은 `releaseSteps()`를 순서대로 실행하되 지금처럼 30초 제한 컨텍스트와 로그, 마지막 통계 출력을 유지한다.
  `closeAfterFailedStart`는 같은 `releaseSteps()`를 실행한다(제한 컨텍스트는 짧게, 예: 10초). 이로써 두 경로의 순서와 대상이 같다. 설계서 4.2의 5번(결정적 순서 Join)과 Phase 1의 `ShutdownCoordinator`로 가는 첫걸음이다.
  `Shutdown`의 외부 동작(로그 문구 포함)은 바꾸지 않는다. 단계 이름은 로그에 쓰지 않는다(현행 로그 유지).
- RED 시험: `pkg/app/failed_start_test.go`(신규).
  - `TestFailedStartReleasesRPCProxy`: `cfg.Validate()`는 통과하지만 API 서버 설정 검증은 실패하는 구성(예: `cfg.API.Enabled = true`이고 `Validate` 뒤에 `cfg.API.Port = 0`으로 바꾼다. 실제로 막는 값은 `api.Config.Validate`, `pkg/api/config.go:160-163`이다)으로 `NewApp`을 부르면 오류가 나고, 그 뒤 `goleak.VerifyNone(t, goleak.IgnoreCurrent())`가 통과해야 한다. 현재는 프록시 고루틴이 남는다.
    이 시험은 2.7의 `HealthOnly` 수정으로 같은 실패가 사라지지 않게 `API.Port` 쪽을 쓴다.
  - `TestReleaseStepsOrderMatchesShutdownContract`: `releaseSteps()`의 이름 순서가 위 목록과 같고 `fetcher`가 `eventbus`보다, `eventbus`가 `storage`보다 앞이다.
  - 기존 시험 `TestNewApp...` 중 실패 시작 후 재시도(데이터베이스 락 해제)를 검증하는 것이 있으면 그대로 통과해야 한다.
- GREEN 기준: 위 시험 통과. `Shutdown`의 기존 시험과 `role_test.go`가 통과한다. INV-5의 `BeginBlock` 단독 호출 시험(`pkg/fetch/writer_test.go`)이 통과한다.
- 파일 겹침: `pkg/app/app.go`의 `apiConfig` 조립부는 P0-3이 고친다. 이 항목은 `Shutdown`과 `closeAfterFailedStart` 구역만 건드린다.

### 2.3 `multichain` 인스턴스: `cancelFunc` 레이스, `Start`/`Stop` TOCTOU, `trackMetrics`

- 확인한 결함: `internal/multichain/instance.go`.
  - `cancelFunc` 레이스: `:79`에서 `ci.cancelFunc = cancel`을 락 없이 쓰고 `:122`에서 `Stop`이 락 없이 읽는다. 재시작(`Start` 후 `Stop` 후 다시 `Start`)과 동시 `Stop` 호출이 겹치면 `-race`가 잡는다.
  - TOCTOU(좀비): `Start`는 상태를 `StatusStarting`으로 바꾼 뒤 락을 놓고(`:55-63`) 느린 `factory`(`:81`)를 부른다. 그 사이 `Stop`이 들어오면 상태가 `Starting`이라 막히지 않고(`:109-115`) `Stopping`으로 바꾼 뒤 `runningWg.Wait()`가 즉시 끝나고(아직 `Add`되지 않았다. `:101`) `Indexer`가 nil이라 `Close()`할 것이 없으며 `Stopped`로 끝난다.
    `factory`가 돌아오면 `Start`는 이를 모르고 `Indexer`를 채우고 `StatusSyncing`으로 바꾸고 `run`을 띄운다(`:92-102`). 결과는 `Stopped`라고 보고된 체인이 실제로는 돌아가고 닫히지 않는 인덱서다.
  - `trackMetrics`: `run`이 `go ci.trackMetrics(ctx, sub)`(`:300`)를 `runningWg`에 등록하지 않고 띄운다. `run`은 `idx.Run`이 끝나면 `Unsubscribe`하고 `wg.Done()`한다(`:291-296`). `trackMetrics`는 `ctx.Done()`나 채널 닫힘으로 끝나지만
    그 사이 `healthCheck`(`:305` 근처)가 `idx.NodeHeight`와 `IndexedHeight`를 부를 수 있다. `Stop`은 `runningWg.Wait()` 뒤 `idx.Close()`(`:136-140`)를 하므로 닫힌 인덱서에 접근할 수 있다.
- 수정 방향:
  1. `cancelFunc`를 `statusMu`로 보호한다. `Start`는 상태 전환과 같은 임계 구역에서 `runCtx, cancel`을 만들어 `ci.cancelFunc`에 저장한다(`factory` 호출 전). `Stop`은 락 안에서 `cancelFunc`를 읽는다.
  2. `Starting` 중인 `Stop`을 처리한다. `ChainInstance`에 `starting chan struct{}`(시작 중에만 non-nil, `Start`가 끝나면 닫는다)를 둔다. `Stop`은 상태가 `Starting`이면 `cancelFunc`를 부르고 `starting`이 닫히길 컨텍스트 마감까지 기다린 뒤 일반 종료 단계로 간다.
     `Start`는 `factory`에서 돌아오면 락 안에서 `ctx`(= 실행 컨텍스트)가 이미 취소됐는지 확인한다. 취소됐으면 받은 `idx`를 닫고(`idx.Close()`), 상태를 `Stopped`로 두며(실패가 아니다) `ErrChainStopped`급 오류(신규 sentinel, 호출자는 `errors.Is`로 구분)를 반환한다. `Indexer`를 채우지 않는다.
  3. `trackMetrics`를 `runningWg`에 등록한다(`ci.runningWg.Add(1)` 후 `go func(){ defer Done; ci.trackMetrics(...) }()`). `Stop`의 `Wait()`가 두 고루틴을 모두 기다린다. `idx.Close()`는 둘이 끝난 뒤에만 호출된다(`Stop`의 기존 순서 유지).
     `healthCheck`가 `ctx` 취소를 이미 존중하는지 확인하고(`ci.healthCheck(ctx, time.Second)`), 느린 `NodeHeight` 호출이 종료를 막지 않게 같은 `ctx`를 넘긴다.
  4. `Stop`이 `Indexer`를 락 안에서 떼어 내는 기존 코드(`:128-132`)는 유지한다.
- RED 시험: `internal/multichain/instance_lifecycle_test.go`(신규, 기존 `instance_test.go`의 가짜 `Indexer` 패턴 사용).
  - `TestStopDuringStartLeavesNoZombie`: `factory`가 시험이 풀어 줄 때까지 블록한다. `Start`를 고루틴으로 호출하고 `factory`에 진입한 것을 확인한 뒤 `Stop`을 호출한다. `factory`를 풀면, 두 호출이 끝난 뒤 `Status()`는 `Stopped`, `runningIndexer()`는 nil, 가짜 `Indexer`의 `Close`가 정확히 한 번 호출되고, `run` 고루틴이 시작되지 않았다(`Run` 호출 0회). 현재는 상태가 `Syncing`이고 `Close`가 0회여서 실패한다.
  - `TestConcurrentStartStopHasNoRace`: `Start`, `Stop`, `Start`, `Stop`을 여러 고루틴에서 번갈아 호출한다(상태 오류는 허용, 패닉과 `-race` 보고는 불허). 현재는 `-race`가 `cancelFunc`를 보고한다.
  - `TestStopJoinsMetricsTracker`: 가짜 `Indexer`가 이벤트 버스를 갖고, `NodeHeight`가 시험이 풀어 줄 때까지 블록하며, `Close` 이후 `NodeHeight`나 `IndexedHeight`가 불리면 시험 실패를 기록한다. 블록 이벤트를 하나 발행해 `trackMetrics`가 `healthCheck`에 들어가게 한 뒤 `Stop`을 호출한다.
    `Stop`은 `trackMetrics`가 끝나길 기다려야 하므로 `NodeHeight`를 풀어 줄 때까지 반환하지 않고(시험이 일정 시간 뒤 풀어 준다), 풀린 뒤에만 `Close`가 불린다. 현재는 `Close`가 먼저 불려 실패한다.
- 동시성 게이트: 위 세 시험을 3장 명령으로 한 번에 돌린다.
- GREEN 기준: 위 시험 통과. 기존 `instance_test.go`, `manager_test.go`, `restart_test.go`, `health_test.go`가 통과한다. 재시작 정책(`failure_policy_test.go`)과 `restartSuppressed` 동작이 바뀌지 않는다.
- 파일 겹침: `internal/multichain/instance.go:82`의 로그 한 줄은 P0-3이 마스킹한다. 이 작업을 먼저 머지한 뒤 P0-3이 리베이스한다.

### 2.4 `writer.do`의 락 보유 지연

- 확인한 결함: `pkg/fetch/writer.go:85-103`(`do`)가 `w.mu`를 잡은 채(`:93`) `select`로 `w.cmds <- cmd`를 보낸다(`:98-101`). 큐가 가득 차면 전송이 자리가 날 때까지 기다리는 동안 `w.mu`를 쥐고 있다.
  동시에 들어온 다른 `do()`와 `close()`(`:109-117`, `w.mu.Lock()`)는 그 전송이 끝나거나 `ctx`가 취소될 때까지 블록한다.
  설계서가 정리한 대로 영구 교착은 아니다. 전송은 `ctx.Done()`를 보고, 재진입은 `inWriterKey`(`:79`)로 막힌다. 그러나 종료 중인 `close()`가 지연되고, 그 뒤의 `do()`가 `ErrWriterClosed` 대신 오래 기다린다.
  큐를 비우는 `loop`(`:64-69`)는 `w.mu`와 무관해 계속 돈다. 그래서 지연이지 교착이 아니다.
- 수정 방향: 락 안에서는 닫힘 여부만 확인하고 전송은 락 밖에서 한다.
  `w.senders sync.WaitGroup`을 둔다. `do`는 락 안에서 `w.closed`를 확인하고 열려 있으면 `w.senders.Add(1)`을 한 뒤 락을 풀고, 락 밖에서 전송하고 `defer w.senders.Done()`한다.
  `close`는 락 안에서 `closed = true`로 바꾸고 락을 푼 뒤 `w.senders.Wait()`로 진행 중인 전송이 끝나기를 기다리고(`loop`가 계속 비우므로 끝난다), 그 뒤에 `close(w.cmds)`를 한다(닫기는 한 번만, `sync.Once`).
  이렇게 하면 `cmds`를 닫기 전에 모든 전송자가 끝났음이 보장되어 "닫힌 채널에 전송"이 없다. `close` 이후 호출된 `do`는 락 안의 확인으로 즉시 `ErrWriterClosed`를 받는다.
  `loop`, `exec`, `inWriterKey` 재진입 경로, 패닉 복구는 바꾸지 않는다. `BeginBlock` 호출자는 여전히 이 파일뿐이다.
- RED 시험: `pkg/fetch/writer_close_test.go`(신규).
  - `TestWriterDoAfterCloseBeganReturnsClosedImmediately`: 긴 명령으로 `loop`를 막고 큐를 가득 채워 전송자 하나를 큐 앞에서 대기시킨다. `close()`를 고루틴으로 시작한 뒤, 새 `do()`가 1초 안에 `ErrWriterClosed`를 반환해야 한다. 현재는 `w.mu`를 기다려 1초를 넘긴다.
  - `TestWriterCloseDrainsQueuedCommands`: 큐에 넣은 명령이 `close` 뒤에도 모두 실행된다(순서 유지).
  - `TestWriterNoSendOnClosedChannel`: 전송자 여러 개가 대기 중일 때 `close()`가 패닉 없이 끝난다(`-race`).
  - `TestWriterDoHonorsContextWhileQueueFull`: 큐가 가득 찬 채 `ctx`를 취소하면 `do`가 `ctx.Err()`로 돌아온다(기존 동작 보호).
- 동시성 게이트: 위 네 시험을 3장 명령으로 한 번에 돌린다.
- GREEN 기준: 위 시험 통과. `pkg/fetch`의 기존 시험과 `writer_test.go`의 AST 시험(`BeginBlock` 단독 호출)이 통과한다. `goleak`(`pkg/fetch/goleak_test.go`)이 통과한다.

### 2.5 `FilterManager.GetFilter`의 `*Filter` 레이스

- 확인한 결함: `pkg/api/jsonrpc/filter_manager.go:133-142`가 락 안에서 `LastPollAt`을 갱신한 뒤 맵의 `*Filter` 포인터를 그대로 반환한다.
  호출자(`filter_manager.go:380`, `:419`, `:455`와 `methods_filter.go:231`, `:339`)는 락 밖에서 `filter.LastPollBlock`, `filter.LastPollHash`(`reorgSince`, `:176-224`)를 읽는다. 같은 필터를 다른 요청이 `SetPollPoint`(`:156-165`)로 쓰면 데이터 레이스다.
  같은 필터를 동시에 폴링하는 클라이언트나 재시도가 이를 만든다.
- 수정 방향: `GetFilter`가 락 안에서 구조체 사본을 만들어 `*Filter`(사본의 주소)를 반환한다. `LogFilter`는 `port.LogFilter` 포인터라서 생성 뒤 바뀌지 않는다는 전제에 의존한다. 생성 후 불변임을 `Filter` doc comment에 적고, 사본이 얕은 복사임을 명시한다.
  갱신은 항상 `SetPollPoint`/`UpdateLastPollBlock`(락 안)으로만 한다. 사본을 바꿔도 맵에 반영되지 않는다는 점을 doc comment에 적는다.
  `GetLogsSinceLastPoll`과 `GetBlockHashesSinceLastPoll`은 사본을 쓰므로 변경 없이 레이스가 사라진다. 호출자 코드는 바꾸지 않는다.
- RED 시험: `pkg/api/jsonrpc/filter_manager_race_test.go`(신규).
  - `TestGetFilterReturnsSnapshot`: `GetFilter`로 받은 값을 바꿔도 이후 `GetFilter`의 값이 그대로다(현재는 같은 포인터라 바뀐다).
  - `TestConcurrentPollAndSetPollPointHasNoRace`: 같은 필터 ID로 `GetLogsSinceLastPoll`과 `SetPollPoint`를 여러 고루틴에서 동시에 부른다(`-race`). 현재는 `-race`가 `LastPollBlock`을 보고한다.
- 동시성 게이트: 위 두 시험을 3장 명령으로 돌린다.
- GREEN 기준: 위 시험 통과, 기존 필터 시험 통과.
- 파일 겹침: [P0-4](../v2-p0-4/plan.md)가 같은 파일의 `generateID`를 바꾼다. 이 항목을 먼저 머지한다.

### 2.6 구독 엔진이 서버 종료 때 멈추지 않음

- 확인한 결함: `pkg/api/server.go:477-517`(`Stop`, `stopBackground`)이 `gqlSubServer`(`:39`, 생성 `:319`)를 정리하지 않는다. `graphql.SubscriptionServer`에는 공개 `Close`/`Stop`이 없다(공개 메서드는 `SetOutbox`, `SetCheckOrigin`, `SetDirect`, `ServeHTTP`, `SetEventBus`, `Handler`뿐이다).
  엔진은 `bus.Subscribe`로 이벤트 버스에 구독을 걸고 고루틴을 띄운다(`pkg/api/graphql/subscription.go:123-148`). `stopEngine`(`:154`)은 `SetDirect(true)` 안에서만 불린다(`:88`).
  `http.Server.Shutdown`은 하이재킹된 WebSocket 연결을 닫지 않으므로 `/graphql/ws` 연결이 열린 채 남는다. 멀티체인 경로(`pkg/api/chains.go:224`)도 체인마다 `SubscriptionServer`를 만들고 `chainHandlers.stop()`이 이를 정리하는지 확인이 필요하다(`chains.go:256-263`은 `h.stop()`을 부른다).
  이벤트 버스가 서버보다 오래 살면(멀티체인의 체인 제거, 시험) 엔진 구독과 고루틴이 남는다.
- 수정 방향: `SubscriptionServer.Close()`를 공개 메서드로 더한다. 내용은 `stopEngine()`을 부르고, 이후 새 연결과 엔진 재시작을 거부하는 `closed` 플래그를 세운다(`subscriptionEngine()`이 닫힌 뒤에는 `nil`을 반환). 여러 번 불러도 안전하다.
  `Server.stopBackground`에서 `gqlSubServer.Close()`를 호출한다. `chainHandlers`가 `*SubscriptionServer`를 보관(지금은 `sub.Handler()`만 보관, `chains.go:236`)하게 바꿔 `stop()`이 `Close()`를 부르게 한다.
  `Close`는 열린 연결을 닫는 `engine.Close()`를 거친다. 직접 구독(`direct`) 연결은 `Handler`의 연결 추적으로 닫는 경로가 있는지 확인하고, 없으면 이 작업에서는 엔진 쪽만 정리하고 직접 구독 연결 추적은 남는 위험으로 보고한다.
- RED 시험: `pkg/api/server_subscription_stop_test.go`(신규).
  - `TestServerStopClosesSubscriptionEngine`: 이벤트 버스를 연결한 서버로 `/graphql/ws`에 연결하고(엔진 모드) 서버를 `Stop`한 뒤 `bus.GetAllSubscriberInfo()`에 `graphql-engine/` 구독이 남지 않고 클라이언트 연결이 닫힌다. 현재는 구독이 남는다.
  - `TestChainRoutesStopClosesSubscriptionEngine`: 멀티체인 경로 같은 시험.
  - `TestSubscriptionServerCloseIsIdempotent`.
- 동시성 게이트: 위 세 시험을 3장 명령으로 돌린다. `pkg/api/goleak_test.go`가 이미 있어 누수는 거기서도 잡힌다.
- GREEN 기준: 위 시험 통과. 기존 `subscription_*_test.go`가 통과한다. `pkg/api/goleak_test.go`의 서버 종료 시험이 통과한다.

### 2.7 `node.role: ingest`의 `HealthOnly` 검증 실패

- 확인한 결함: `pkg/app/app.go:965-971`이 `RoleIngest`일 때 `apiConfig.HealthOnly = true`로 두고 `EnableGraphQL`, `EnableJSONRPC`, `EnableWebSocket`, `EnableREST`를 모두 `false`로 만든다.
  `api.NewServerWithOptions`(`pkg/api/server.go:79`)가 `config.Validate()`를 부르고 `pkg/api/config.go:178-180`이 "하나 이상의 API가 켜져 있어야 한다"로 거부한다. `Validate`는 `HealthOnly`를 보지 않는다.
  따라서 `API.Enabled`가 true인 ingest 프로세스는 시작할 때 오류가 난다. 기존 시험(`pkg/app/role_test.go`)은 `cfg.API.Enabled = false`로 이 경로를 건너뛴다(`roleConfig`, `:40`대)라서 놓쳤다. 단위 시험 `TestServerHealthOnly`(`server_test.go:443`)는 `DefaultConfig()`에서 API를 켠 채 `HealthOnly`만 더하므로 검증을 통과한다. 그래서 모든 API가 꺼진 조합은 시험에 없다.
- 수정 방향: `Config.Validate`가 `HealthOnly`이면 "하나 이상의 API" 검사를 건너뛴다. 이 변경은 `pkg/api/config.go` 한 곳이고 `app.go`는 건드리지 않는다(P0-3과 `app.go` 구역이 겹치지 않게 한다).
- RED 시험: `pkg/api/config_test.go`에 `TestConfigValidateAllowsHealthOnlyWithoutAPIs`(`HealthOnly`와 모든 API 꺼짐 → 오류 없음, `HealthOnly` 아니면 기존 오류). `pkg/app/role_ingest_api_test.go`(신규) `TestIngestRoleStartsHealthOnlyAPIServer`: Pebble 저장소, `node.role: ingest`, `API.Enabled = true`로 `NewApp`이 성공하고 `GET /health`는 200, `/graphql`은 404다. 현재는 `NewApp`이 오류로 실패한다.
- GREEN 기준: 위 시험 통과. `TestServerHealthOnly`와 `role_test.go`가 통과한다.

### 2.8 JSON 로그 형식에서 `log.level` 무시

- 확인한 결함: `cmd/cli/commands.go:129-134`(`newLogger`). `Format`이 `json` 또는 `production`이면 `logger.NewProduction()`(`internal/logger/logger.go:60-63`)을 반환한다. 이 함수는 `zap.NewProductionConfig()`(고정 `info` 수준)를 쓰고 `l.Level`을 읽지 않는다.
  `log.format`의 허용값은 `json`과 `console`이고(`config.go:1624-1627`) 기본값은 `json`이다(`config.go:758`). 그래서 기본 설정에서 `log.level: debug`나 `error`가 적용되지 않는다. 콘솔 형식만 `l.Level`을 쓴다.
- 수정 방향: JSON 경로도 `logger.NewWithConfig(&logger.Config{Level: l.Level, Encoding: "json", Development: false})`를 쓴다. `NewWithConfig`는 수준 파싱 오류를 반환하므로 `newLogger`가 오류를 그대로 전달한다. 설정 검증이 잘못된 수준을 이미 거른다(`config.go:1612-1618`).
  `NewProduction`은 다른 호출처가 없으면 남겨 둔다(삭제는 Phase 1 데드코드 정리).
  샘플링은 `NewWithConfig`가 켜지 않는다. 운영 로그량이 늘 수 있는지 `progress.md`에 보고한다(`zap.NewProductionConfig`는 샘플링을 켠다).
  필요하면 `NewWithConfig`에 샘플링을 `Config` 필드로 더하는 대신 이번에는 현행 동작(샘플링 있음)과 같게 하려고 `zap.NewProductionConfig()`를 복사해 `Level`만 덮어쓰는 방식을 쓴다. 구현자는 둘 중 코드가 더 작은 쪽을 고르고 이유를 적는다.
- RED 시험: `cmd/cli/cli_test.go`에 `TestNewLoggerHonorsLevelForJSON`(`format: json`, `level: error` → `logger.Core().Enabled(zapcore.InfoLevel)`이 false이고 `ErrorLevel`은 true), `TestNewLoggerJSONDefaultLevelIsInfo`, `TestNewLoggerRejectsInvalidLevel`. 첫 시험이 현재 실패한다.
- GREEN 기준: 위 시험 통과. `cmd/cli`의 도움말 골든(`testdata/help.txt`)과 종료 코드 시험이 바뀌지 않는다.

### 2.9 `UnsupportedSettings`의 `source.node_feed_socket` 누락

- 확인한 결함: `internal/config/config.go:1801-1815`. 멀티체인 모드에서 무시되는 설정을 `ignored` 맵으로 정의하는데 `source.node_feed_socket`(`:1805`)은 맵에만 있고 경고 이름 목록(`:1807`)에 없다. 그래서 경고가 나가지 않는다.
  멀티체인에서는 체인별 `multichain.chains[].node_feed_socket`(`config.go:347`)만 쓰이고 최상위 값은 읽지 않는다(`:1533`은 단일 체인 모드에서만 검증한다).
- 수정 방향: 이름 목록에 `"source.node_feed_socket"`을 더한다. 중복 목록을 없애려고 `ignored`를 `[]struct{name string; set bool}` 순서 있는 목록으로 바꾸는 편이 낫다(맵과 목록의 이중 정의가 원인이다). 출력 순서가 지금과 같아야 한다.
- RED 시험: `internal/config/config_test.go`에 `TestUnsupportedSettingsNamesNodeFeedSocketInMultiChain`(멀티체인 설정에 `source.node_feed_socket`을 주면 경고 목록에 이름이 있다). 현재는 없어서 실패한다. `TestUnsupportedSettingsListsEveryIgnoredMultiChainSetting`: 맵에 있는 모든 이름이 경고에 나온다(이중 정의 재발 방지).
- GREEN 기준: 위 시험 통과, 기존 `UnsupportedSettings` 시험 통과.

### 2.10 `multichain/config.go`의 값 복사로 기본값 손실

- 확인한 결함: `internal/multichain/config.go:104-107`. `for i, chain := range c.Chains { if err := chain.Validate() ... }`에서 `chain`은 슬라이스 요소의 복사본이다. `ChainConfig.Validate`(포인터 수신자, `:129`)가 복사본에 `AdapterType`, `Workers`, `BatchSize`, `RPCTimeout` 기본값을 써 넣지만(`:154-172`) 원본 `c.Chains[i]`에는 반영되지 않는다.
  운영 경로에서는 `pkg/app/app.go:540-565`가 `Workers`, `BatchSize`, `RPCTimeout`을 전역값으로 미리 채워(`orDefault`) 영향이 거의 없다. 실제로 사라지는 값은 `AdapterType`의 기본 `auto`(`chains.DetectName`)다. 이 값이 비어 남으면 이후 코드가 빈 문자열을 어떻게 읽는지 구현자가 확인한다.
  `ManagerConfig`를 직접 만드는 사용처와 시험에서는 `Workers`, `BatchSize`, `RPCTimeout`도 사라진다. 낮은 심각도 항목이다.
- 수정 방향: 인덱스로 순회한다. `for i := range c.Chains { chain := &c.Chains[i]; ... }`.
  `GetEnabledChains`(`:176-183`)가 값 복사본을 반환하는 것은 읽기 전용이라 그대로 둔다.
- RED 시험: `internal/multichain/config_test.go`에 `TestManagerConfigValidateAppliesChainDefaults`(`Workers`, `BatchSize`, `RPCTimeout`, `AdapterType`이 비어 있는 체인 → `Validate()` 뒤 `c.Chains[0]`이 `4`, `100`, `30s`, `chains.DetectName`). 현재는 0과 빈 문자열이라 실패한다.
- GREEN 기준: 위 시험 통과. 기존 `config_test.go`, `manager_test.go` 통과. `pkg/app`의 멀티체인 시험(`TestControlledRPCMultiChainIsolation` 등)이 통과한다.

## 3. 동시성 게이트

새 동시성 코드는 2.1~2.6이다. push 전에 수정한 케이스만 `-run`으로 지정해 패키지별로 한 번씩 돌린다. 패키지 전체를 200회 돌리지 않는다.

```bash
GOMAXPROCS=1 go test -race -count=200 \
  -run '^(TestRunUntilDoneJoinsRunBeforeShutdown|TestRunUntilDoneGivesUpAfterGrace|TestRunUntilDoneReturnsRunError|TestRunUntilDoneTreatsCanceledAsNormalStop|TestFailedStartReleasesRPCProxy|TestReleaseStepsOrderMatchesShutdownContract)$' ./pkg/app
GOMAXPROCS=1 go test -race -count=200 \
  -run '^(TestStopDuringStartLeavesNoZombie|TestConcurrentStartStopHasNoRace|TestStopJoinsMetricsTracker)$' ./internal/multichain
GOMAXPROCS=1 go test -race -count=200 \
  -run '^(TestWriterDoAfterCloseBeganReturnsClosedImmediately|TestWriterCloseDrainsQueuedCommands|TestWriterNoSendOnClosedChannel|TestWriterDoHonorsContextWhileQueueFull)$' ./pkg/fetch
GOMAXPROCS=1 go test -race -count=200 \
  -run '^(TestGetFilterReturnsSnapshot|TestConcurrentPollAndSetPollPointHasNoRace)$' ./pkg/api/jsonrpc
GOMAXPROCS=1 go test -race -count=200 \
  -run '^(TestServerStopClosesSubscriptionEngine|TestChainRoutesStopClosesSubscriptionEngine|TestSubscriptionServerCloseIsIdempotent)$' ./pkg/api
```

`TestFailedStartReleasesRPCProxy`는 `NewApp`을 200번 돌려서 시간이 길다. 한 호출의 예산(20분)을 넘으면 그 시험만 `-count=50`으로 나누지 않고 보고한다
(부분 분할 합산은 인정하지 않는다. 검증서 6.1). 이 경우 시험을 `NewApp` 없이 `releaseSteps()` 단위로 줄이는 방법을 먼저 검토한다.

## 4. Not confirmed

없다. 열 항목 모두 현재 HEAD에서 읽어 확인했다. 단서는 둘이다.

- 2.1은 설계서가 지적한 "Shutdown과 Run 레이스"가 의도된 동작("A stop request returns at once")의 부작용으로 확인됐다. 결함이라기보다 종료 순서 설계 오류다.
- 2.4는 설계서가 이미 "영구 교착이 아니라 지연"으로 정정한 항목이고 이 확인과 같다.
- `go test`를 이 샌드박스에서 돌리지 못해 레이스 보고(`-race`)를 직접 보지 못했다. 위 RED 판단은 코드 읽기다. 구현 단계의 RED 실행이 최종 확인이다.

## 5. 관련 불변 계약과 건드리면 안 되는 것

- INV-1: PostgreSQL 풀과 파트, writer 개수를 바꾸지 않는다. `writer.go` 수정은 락 범위뿐이다.
- INV-4: `final NEW canonical → fence → COMMIT → exact ACK` 순서에 닿지 않는다. 종료 단계의 `Fetcher.Close()`가 writer와 relay를 join한 뒤 버스를 멈추는 순서를 유지한다(2.2에서 순서를 `closeAfterFailedStart`에도 적용한다).
- INV-5: `pkg/fetch/writer.go`가 `BeginBlock`의 유일한 호출자라는 AST 시험(`writer_test.go`)을 바꾸지 않는다. 128블록 undo와 outbox 원자성에 영향이 없다.
- INV-7: `internal/multichain`이 `x/<chain>`을 import하지 않는다.
- INV-8: 실제 노드, 장기 운전 시험을 하지 않는다.
- `Shutdown`의 로그 문구와 30초 제한을 바꾸지 않는다. 종료 시 데이터베이스 락이 풀리는 계약을 유지한다.
- 골든, 스냅샷, 포트 계약 기댓값을 바꾸지 않는다.

## 6. 다른 P0 작업과의 겹침

| 파일 | 겹치는 작업 | 조정 |
| --- | --- | --- |
| `pkg/api/jsonrpc/filter_manager.go` | P0-4(`generateID`, `NewFilter` 시그니처) | 이 작업의 2.5를 먼저 머지한다. |
| `internal/multichain/instance.go` | P0-3(`:82` 로그 한 줄) | 이 작업을 먼저 머지한다. |
| `pkg/app/app.go` | P0-3(`apiConfig` 조립부와 로그 세 줄) | 구역이 다르다(이 작업은 `Shutdown`/`closeAfterFailedStart`와 새 `releaseSteps`). |
| `pkg/app/start.go` | P0-3(`logStartupInfo` `:115`) | 구역이 다르다. |
| `pkg/api/server.go` | P0-2(`stopBackground` 한 줄), P0-3(`handleSubscribers`, 미들웨어) | 이 작업은 `stopBackground`에 `gqlSubServer.Close()`를 더한다. P0-2와 같은 함수이므로 마지막에 리베이스한다. |
| `internal/config/config.go` | P0-3(`APIConfig`, `validate`) | 구역이 다르다(이 작업은 `UnsupportedSettings`). |
| `pkg/api/config.go` | P0-3(`EnableAPIKeyAuth` 검증은 이미 있음, 변경 없음) | 이 작업만 `Validate`의 API 켜짐 검사를 고친다. |
| goleak(P0-1) | `internal/multichain`, `pkg/app`, `pkg/api/jsonrpc`의 goleak은 이 작업 뒤에 통과한다. | P0-1 체크리스트에 순서가 있다. |

## 7. Phase 6으로 넘기는 항목

- `Transaction.receipt` 리졸버 누락: `pkg/api/graphql/types.go:330-332`의 필드는 `Resolve`가 없고 기본 해석기가 `mappers.go:144`의 `"receipt": nil`을 읽는다. 일부 경로(`resolvers.go:323`, `:373`, `resolvers_historical.go:163`)만 영수증을 채운다.
  결함은 실재한다(`transactions { nodes { receipt } }`가 `null`). 그러나 필드 해석기를 붙이면 행마다 DB 조회가 늘어(N+1) INV-1의 풀 예산과 API 예약 슬롯에 부담을 준다. 설계서 5.6의 DataLoader와 함께 고쳐야 한다. 이 작업에서는 고치지 않고 Phase 6의 RED 조건("Transaction.receipt == null")으로 둔다.
- DB 스냅샷 점유 중 외부 RPC 호출: `execution_snapshot.go:45-59`의 `executeParsed`가 읽기 작업 전체를 `port.WithQuerySnapshot`으로 감싼다. `rpcProxy` 필드(`resolvers_rpcproxy.go`)는 그 안에서 `s.rpcProxy.ContractCall` 등 노드를 호출한다. 구조는 설계서와 같다.
  최소 안전 수정은 없다. RPC 프록시 필드가 든 작업을 스냅샷 밖에서 실행하면 같은 요청 안의 다른 필드와 일관성이 깨진다. 타입 수준 분리(`TxManager.WithinReadSnapshot`과 `RPCProxy` 경계, 설계서 4.2의 3번)가 필요해 Phase 6이 맡는다.

## 8. 검증 명령

```bash
go build ./... && go vet ./...
go test -count=1 ./pkg/app ./pkg/fetch ./internal/multichain ./pkg/api/... ./internal/config ./cmd/cli
GOTOOLCHAIN=go1.26.8 make lint
make test-ci-short
make test-ci-postgres-short     # 2.2, 2.7이 pkg/app 시작 경로를 건드리므로 확인
```

- PostgreSQL이 필요하다: `make test-ci-postgres-short`(핵심 스모크 11종, Skip 0). 2.2와 2.7이 `NewApp` 경로를 건드린다.
- 3장의 `-count=200` 다섯 호출을 모두 통과시킨다.
- 증거: RED 실패 출력(`-race` 보고 포함), GREEN 통과 출력, `-count=200` 결과, 스냅샷과 골든 diff 0.
- `-race` 전체(`make test-race`)는 이 작업의 게이트가 아니다. 수정 케이스의 로컬 게이트만 필수다. 필요하면 오케스트레이터가 `full=true` 자격 실행에서 확인한다.

## 9. 남는 위험

- 2.1의 대기 시간(30초)이 종료 신호를 받은 프로세스의 종료를 늦출 수 있다. 오케스트레이터와 컨테이너의 종료 제한(`SIGTERM`/120초, `docs/OPERATIONS_CAPACITY_DRAFT.md`)보다 짧아 허용된다.
- 2.6의 직접 구독(`direct`) 연결이 `Close`에서 닫히지 않을 수 있다. 확인 결과를 `progress.md`에 적고 남으면 후속 항목으로 보고한다.
- 2.8에서 샘플링 유무로 로그량이 달라질 수 있다.
