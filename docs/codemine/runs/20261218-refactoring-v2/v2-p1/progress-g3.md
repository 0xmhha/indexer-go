# V2-P1-g3 진행 기록: bootstrapStep 목록과 runtime 구현

## 1. 결론

- `newApp`의 단계 나열을 `bootstrapStep` 목록으로 바꿨다. 모드마다 목록을 고른다. 순서는 한 줄도 바꾸지 않았다.
- `run()`의 모드 분기를 `appRuntime` 인터페이스(`Run(ctx) error`, `Stop()`)로 바꿨다. 새 구현은 셋이다. `multiChainRuntime`, `apiNodeRuntime`, `ingestRuntime`이다. 실행 피드와 관리형 피드는 이미 같은 메서드를 가져서 그대로 쓴다.
- 고르는 순서는 원래 분기 순서 그대로다. 32개 조합을 모두 고정한 표 테스트가 바꾸기 전과 뒤에서 같게 통과한다.
- 결정 D2(후보 B)에 따라 API 노드만 쓰는 필드 `App.streamRelay`를 `apiNodeRuntime.relay`로 옮겼다. 다른 필드는 남겼다(4절).
- 테스트 참조 치환은 2줄이다. 기댓값은 바꾸지 않았다.
- 종료 경로는 건드리지 않았다. `app_shutdown.go`는 바뀌지 않았다.

## 2. 브랜치와 커밋

- 브랜치: `refactor/bootstrap-runtimes`. 기준은 `origin/main` 4a8b35fe다(#316, #318, #320 포함).
- 커밋 셋을 만들었고 푸시는 하지 않았다.
  - `test: pin run mode priority and bootstrap step order`
  - `refactor: run bootstrap steps and mode runtimes from lists`
  - `docs: record v2-p1-g3 progress`
- 리뷰 뒤 커밋 둘을 더했다(11절). 리뷰 기록 커밋 ff1d0675 위에 쌓았다.
  - `refactor: inject bootstrap trace hook`
  - `docs: record v2-p1-g3 review follow-ups`
- 첫 커밋은 바꾸기 전 코드에서 통과한다. 단독으로 컴파일된다.
- 새 runtime의 단위 테스트(`app_runtime_test.go`)는 타입과 같은 커밋에 넣었다. 따로 커밋하면 그 커밋이 컴파일되지 않는다.

---

## 3. 새로 더한 관찰 지점

`run()`의 우선순위 표 테스트에는 새 관찰 지점이 필요 없었다. 분기마다 이미 겉으로 드러나는 흔적이 있다.

| 분기 | 흔적 |
| --- | --- |
| multichain | 로그 `Starting multi-chain manager`, 오류 `context.Canceled` |
| 실행 피드 | 기존 테스트의 `executionServiceProbe`가 `Run` 호출을 센다 |
| API 노드 | 로그 `Serving the API`. 릴레이가 있으면 버스의 `Consume` 호출 1회 |
| 관리형 피드 | 이미 멈춘 `managedFeed`의 오류 `feed: application run is single-use` |
| 기본 ingest | 선언 모드에서 갭 복구를 거부하는 오류 `--gap-recovery reads whole blocks` |

- 취소된 컨텍스트로 `a.run`을 부른다. 그래서 어느 분기도 기다리지 않는다.
- 모든 흔적을 모아서 정확히 하나만 나왔는지 본다. 앞 분기가 뒤 분기의 값을 건드리지 않았다는 것도 같이 확인된다.

`newApp`의 단계 순서 테스트에는 관찰 지점을 하나 더했다.

- `app_bootstrap_steps.go`의 패키지 변수 `bootstrapTrace func(step string)`과 `traceBootstrapStep(name)`이다.
- 첫 커밋에서는 옛 `newApp`과 `initAPINode`의 각 호출 바로 앞에 `traceBootstrapStep`을 넣었다. 리팩터 뒤에는 목록 실행기 `runBootstrap`이 단계마다 부른다.
- 운영에서는 변수가 `nil`이다. 그러면 `traceBootstrapStep`은 `nil` 비교 한 번만 하고 돌아간다. 오류, 부작용, 제어 흐름이 없다. 그래서 동작이 바뀌지 않는다.
- 리뷰 뒤 패키지 변수를 없앴다. 지금은 `StartOptions`의 비공개 필드 `bootstrapTrace`가 `App.bootstrapTrace`로 들어가고, `(*App).traceBootstrapStep`이 그 필드를 읽는다(11절).

---

## 4. 모드 우선순위 표

`run_priority_test.go`의 `runPriority`가 다섯 조건의 32개 조합을 모두 적는다. 규칙으로 줄이면 아래와 같다. 위 행이 먼저 적용된다.

| 순서 | 조건 | 분기 | 조합 수 |
| --- | --- | --- | --- |
| 1 | `multichain != nil` | multichain | 16 |
| 2 | `executionFeed != nil` | 실행 피드 | 8 |
| 3 | 릴레이가 있거나 `fetcher == nil` | API 노드 | 6 |
| 4 | `managedFeed != nil` | 관리형 피드 | 1 |
| 5 | 그 밖 | 기본 ingest | 1 |

- 옛 코드의 조건 `a.streamRelay != nil`은 새 코드에서 `a.apiNode != nil`이다. `apiNode`는 릴레이를 만들 때만 대입된다. 그래서 두 조건은 같은 뜻이다.
- 새 코드는 `selectRuntime`(`app_run.go`)의 `switch`가 이 순서로 고른다. 알림 서비스 시작은 모드와 무관해서 `run()`에 그대로 두었다.

---

## 5. 모드별 단계 목록

`bootstrapSteps`가 모드를 고르고 목록을 이어 붙인다. 고르는 조건과 순서는 옛 `if/else`와 같다. 멀티체인 모드가 먼저이고, 그 다음 `node.role api`이고, 나머지가 색인 프로세스(`ingest`, `all`)다.

### 색인 프로세스(ingest, all)

1. `operations`: `initOperations`
2. `mode`: 로그 `Single-chain mode`
3. `rpc_archive`: `startRPCArchive`
4. `storage`: `initStorageOnly`
5. `event_bus`: `initEventBus`
6. `notifications`: `initNotificationService`
7. `client`: `initClient`
8. `notification_chain`: `configureNotificationsForChain`
9. `connection`: `testConnection`
10. `storage_complete`: `completeStorageInit`
11. `fetcher`: `initFetcher`
12. `notification_stream`: `streamNotifications`
13. `order_book`: `initOrderBook`
14. `records`: `initRecords`
15. `attach_progress`: fetcher가 있으면 `fetch.AttachProgress`
16. `api_server`: `api.enabled`이면 `initAPIServer`

### API 프로세스(api)

1. `operations`
2. `mode`: 로그 `Single-chain mode`, 그리고 `verifier.enabled` 경고
3. `storage`
4. `event_bus`
5. `notifications`
6. `client`
7. `connection`
8. `genesis_resolver`: 저장소에 제네시스 잔액 조회기를 단다
9. `change_stream`: `initChangeStream`(옛 `initAPINode`의 뒷부분)
10. `order_book`
11. `records`
12. `attach_progress`
13. `api_server`

### 멀티체인 모드

1. `operations`
2. `mode`: 로그 `Multi-chain mode enabled`
3. `multichain`: `initMultiChain`
4. `api_server`

### 순서가 같다는 근거

- 첫 커밋의 테스트가 옛 코드에서 위 목록을 기록했다. 리팩터 뒤에도 같은 테스트가 바뀌지 않고 통과한다.
- 실패 단계 뒤의 단계가 돌지 않는 것도 고정했다. 기록이 실패 단계에서 끝나야 한다.

| 모드 | 실패시킨 단계 | 방법 |
| --- | --- | --- |
| ingest | `operations` | `operations.capacity`만 있고 `halt_file`이 없다 |
| ingest | `storage` | Pebble 경로가 파일이다 |
| ingest | `client` | 아무도 듣지 않는 루프백 포트 |
| ingest | `fetcher` | 없는 `source.era_dir` |
| api | `operations` | 위와 같다 |
| api | `storage` | Pebble로 읽기 전용 프로세스를 연다 |
| api | `client` | 루프백 포트(PostgreSQL에서만) |
| multichain | `operations` | 위와 같다 |
| multichain | `multichain` | 체인 id가 겹친다 |

- 모드 선택은 이제 `operations` 단계 전에 한 번 한다. 옛 코드는 `initOperations` 뒤에 골랐다. `initOperations`는 `config.Operations`와 `config.Database`만 읽고 설정을 쓰지 않는다. 그래서 고르는 결과가 같다.
- 옛 코드의 두 번째 검사 `if !cfg.MultiChainMode()`도 같은 값이다. 어느 단계도 `MultiChain`을 바꾸지 않는다. `initManager`는 체인 목록을 복제해서 쓴다.
- `api.enabled` 검사는 단계 안에 두었다. 옛 코드처럼 그 단계가 돌 때 읽는다.
- 오류 감싸기 문구도 그대로다. `failed to initialize multi-chain manager`, `failed to initialize notification service`다.

---

## 6. 옮긴 필드와 남긴 필드

### 옮긴 것

| 이전 | 이후 |
| --- | --- |
| 필드 `App.streamRelay` | `apiNodeRuntime.relay`. `App`은 `apiNode *apiNodeRuntime`을 가진다 |
| `(*App).initAPINode` | `(*App).apiNodeSteps`와 `(*App).initChangeStream` |
| `(*App).runAPINode` | `(*apiNodeRuntime).Run` |
| `run()`의 멀티체인 분기 | `(*multiChainRuntime).Run` |
| `run()`의 기본 분기 | `(*ingestRuntime).Run` |
| `(*App).followHeads` | `(*ingestRuntime).followHeads` |

- `streamRelay`는 API 노드 모듈(`role.go`)만 썼다. 부트스트랩 단계 `change_stream`이 대입하고 API 노드 runtime이 읽는다. 그래서 runtime으로 옮겼다.
- `apiNode`는 릴레이를 만들 때만 대입된다. g1의 `App.multichain`과 같은 자리다.
- 각 runtime은 `App` 없이 만드는 생성자를 가진다. `newMultiChainRuntime`, `newAPINodeRuntime`, `newIngestRuntime`이다. `TestRuntimesWithoutApp`이 셋 모두 확인한다.

### 남긴 것

| 필드 | 남긴 이유 |
| --- | --- |
| `multichain` | 종료 단계 `stepMultichain`, `Shutdown`의 통계 로그, `app_api.go`가 쓴다 |
| `executionFeed` | 종료 단계, `execution.go`, `execution_drain.go`, `execution_maintenance.go`가 쓴다 |
| `managedFeed` | 종료 단계, `app_multichain.go`, `managed_feed_assembler.go`가 쓴다 |
| `fetcher` | 10개 파일이 쓴다 |
| `notificationService` | 모드와 무관하게 `run()`이 시작한다. `app_api.go`, 종료 단계도 쓴다 |
| `enableGapMode` | `app_multichain.go`가 자식 App에 넘긴다. ingest runtime은 생성 때 값을 받는다 |
| `config`, `logger` | 거의 모든 파일이 쓴다 |

- runtime은 이 값들을 고를 때 생성자 인자로 받는다. `selectRuntime`은 `run()` 안에서 부른다. 옛 코드가 분기에서 필드를 읽던 시점과 같다.

### Stop

- `App`에는 `Stop`이 없고 `Shutdown`은 바꾸지 않았다. 종료 단계 목록도 그대로다.
- 실행 피드와 관리형 피드는 runtime으로 그 객체를 그대로 돌려준다(`TestSelectRuntimeReturnsTheModesService`가 `require.Same`으로 확인). 그래서 `Stop`의 멱등성, `Run` 전 호출, `Run`과의 동시 호출이 원래 구현 그대로다. 관리형 피드는 기존 `TestManagedFeedJoinAndStop`, 실행 피드는 `TestExecutionAppSelectsOnlyExecutionServiceAndStopsIt`가 계속 확인한다.
- 새 runtime 셋의 `Stop`은 아무것도 하지 않는다. 옛 코드에도 이 일을 멈추는 길은 컨텍스트 취소뿐이었다. 매니저와 fetcher는 지금처럼 종료 단계(`stepMultichain`, `stepFetcher`)가 닫는다. `Stop`을 무엇에 연결할지는 g4가 정한다.
- `TestRuntimeStopSemantics`가 새 runtime마다 확인한다. `Run` 전에 두 번, `Run` 중에 네 번 동시에, `Run` 뒤에 한 번 불러도 `Run`은 컨텍스트가 끝날 때만 끝난다.

---

## 7. 테스트 참조 치환

- 2줄이다. 2개 파일이다. 그중 1줄은 이 작업의 첫 커밋이 더한 테스트다. 기존 테스트는 1줄이다.
- 기존 테스트에 `streamRelay`, `initAPINode`, `runAPINode` 참조는 없었다.

| 파일 | 이전 | 이후 |
| --- | --- | --- |
| `live_latency_test.go` | `app.followHeads(runCtx)` | `app.ingest().followHeads(runCtx)` |
| `run_priority_test.go` | `a.streamRelay = r` | `a.apiNode = newAPINodeRuntime(r, a.logger)` |

- `run_priority_test.go`의 치환은 필드 대입을 모은 도우미 `setRelay` 한 줄이다. 표 `runPriority`와 판정 코드는 바뀌지 않았다.
- `bootstrap_steps_test.go`는 한 글자도 바뀌지 않았다.

---

## 8. 변이 검사

순서를 일부러 바꾸고 새 테스트를 돌렸다. 모두 실패했다. 매번 되돌리고 `cmp`로 원본과 같은지 확인했다.

| 변이 | 실패한 테스트 |
| --- | --- |
| 우선순위: 실행 피드 ↔ API 노드 | `TestRunRolePriority` 32건 중 6건 |
| 우선순위: multichain ↔ 실행 피드 | `TestRunRolePriority` 32건 중 8건 |
| 우선순위: API 노드 ↔ 관리형 피드 | `TestRunRolePriority` 32건 중 3건 |
| ingest 단계: `storage_complete` ↔ `fetcher` | `ingest`, `all`, `fails_at_fetcher` |
| ingest 단계: `client` ↔ `notification_chain` | `ingest`, `all`, `fails_at_client`, `fails_at_fetcher` |
| 공통 단계: `order_book` ↔ `records` | `ingest`, `all` |
| api 단계: `storage` ↔ `event_bus` | `TestBootstrapStepsAPIRole/fails_at_storage` |

- 실패 수가 다른 것은 바뀐 두 분기가 겹치는 조합 수가 다르기 때문이다.
- 마지막 분기(기본 ingest)는 `default`라서 앞 분기와 맞바꿀 수 없다.

---

## 9. 게이트

| 항목 | 결과 |
| --- | --- |
| `go build ./...`, `go vet ./...` | 통과 |
| `GOTOOLCHAIN=go1.26.8 make lint` | 0 issues |
| `go test -count=1 ./pkg/app/`, 바꾸기 전(8543e30d, 특성화 테스트 포함) | ok, 372.9초 |
| `go test -count=1 ./pkg/app/`, 바꾼 뒤 | ok, 333.9초 |
| `scripts/test-postgres.sh ./pkg/app -v -run 'Role\|Pipeline\|Golden\|MultiChain\|ManagedFeed\|Execution\|Shutdown\|API'` | ok, 201.6초. PASS 94건, SKIP 5건, FAIL 0건 |
| `go test ./pkg/app -run TestGolden`(`-update` 없음) | ok. 3건 통과, 골든 파일 변경 0건 |
| `GOMAXPROCS=1 go test -race -count=200` (27개 테스트) | ok, 145.5초. PASS 5400건(27×200), `DATA RACE` 0건 |
| 기본 GOMAXPROCS `go test -race -count=200` (같은 27개) | ok, 159.1초. PASS 5400건, `DATA RACE` 0건 |
| `make check-ast` | 154개 패키지, 새 위반 0건, 사라진 기준선 0건 |
| `go test ./pkg/chains -run TestChainIdentifierLimits` | ok. 한도는 바꾸지 않았다 |

- 바꾸기 전 실행은 특성화 테스트를 커밋한 상태에서 돌렸다. 리팩터는 그 뒤에 시작했다.
- PostgreSQL의 SKIP 5건: 골든 3건은 Pebble 키 공간 비교라서 PostgreSQL에서 건너뛴다. `TestLiveRPCMultiChainIsolation`은 외부 RPC 대상 파일, `TestMeasureManagedFeedPoolLoad`는 측정용 환경 변수가 필요하다.
- PostgreSQL 실행에서 새 테스트 `TestBootstrapStepsAPIRole/serves`가 돌았다. API 프로세스의 전체 단계 목록은 여기서만 확인된다.
- 종료 테스트는 모두 통과했다. `TestReleaseStepsOrderMatchesShutdownContract`, `TestOperationsShutdownJoinsStatsBeforeStoreClose`, `TestManagedFeedAppShutdownJoinsBeforeDBClose`는 Pebble과 PostgreSQL 둘 다에서 돌았다. `TestObservationAppMultiChainOwnedPostgresShutdown`은 PostgreSQL에서 돌았다.
- race 대상은 race 한 번에 1초 안에 끝나는 테스트만 골랐다.
  - 새 테스트: `TestRunRolePriority`, `TestRuntimesWithoutApp`, `TestSelectRuntimeReturnsTheModesService`, `TestRuntimeStopSemantics`, `TestBootstrapStepsIngestRole`(0.25초), `TestBootstrapStepsAPIRole`, `TestBootstrapStepsMultiChainRole`
  - 기존 테스트: `TestExecutionAppSelectsOnlyExecutionServiceAndStopsIt`, `TestReleaseStepsOrderMatchesShutdownContract`, `TestOperationsShutdownJoinsStatsBeforeStoreClose`, `TestManagedFeedJoinAndStop`, `TestRunUntilDone*` 4건, `TestCapacityHaltEndsRunAndLatches`, `TestIngestRoleStartsHealthOnlyAPIServer`, `TestFailedStartReleasesRPCProxy`, `TestStartupRejectsUnsafeModes`, `TestExecutionRuntime*` 6건, `TestObservationAppAssemblyAndNeverRunClose`, `TestStartupLogsDoNotLeakEndpointSecrets`
  - 뺀 테스트: `TestManagedFeedAppShutdownJoinsBeforeDBClose`(race 4.0초), `TestAPIProcessesServeTheIndex`, `TestAPIProcessManagesNotifications`(PostgreSQL 필요, 2~6초), 그 밖의 실제 앱 색인 테스트. 전체 실행과 PostgreSQL 실행에서 한 번씩 돌았다.
- 커밋 전에 추가한 줄에서 `/Users/`, `/home/`, `/var/folders`, `/private/tmp`, `.local`, 호스트 이름을 찾았다. 0건이다. `betterleaks git . --pre-commit --staged`도 커밋마다 0건이다.

## 10. 확인하지 않은 것

- `TestLiveHeadLatency`는 실제 RPC가 필요해서 건너뛰었다. 치환한 `app.ingest().followHeads(runCtx)` 줄은 컴파일만 확인했다.
- `connection` 단계만 실패시키는 경우는 만들지 못했다. `client.NewClient`의 핑이 같은 `eth_chainId`를 부르므로 `client` 단계가 먼저 실패한다.
- `notification_stream`, `storage_complete`, `genesis_resolver`, `change_stream`, `order_book`, `records`, `attach_progress`, `api_server`의 실패는 따로 재현하지 않았다. 실패 처리는 모든 단계가 같은 `runBootstrap`을 지난다.
- 우선순위 표의 32개 조합 중 운영에서 생기는 것은 일부다. 나머지는 대역(stand-in)으로만 확인했다.
- API 프로세스의 전체 단계 목록은 PostgreSQL에서만 확인된다. Pebble 실행에서는 `serves`가 SKIP이다.
- `docs/codemine/runs/20261218-refactoring-v2/v2-p7/plan.md:57`이 옛 이름 `initAPINode`(`role.go:42-45`)를 가리킨다. P1 범위 밖이라 고치지 않았다.
- 실제 노드, 실제 운영 설정으로는 돌리지 않았다. 모두 `pkg/testchain`과 일회용 PostgreSQL이다.

---

## 11. 리뷰 후속

### R1. 관찰 지점 주입

- 패키지 변수 `bootstrapTrace`를 지웠다. 테스트 관찰 지점은 전역이 아니라 주입해야 한다는 Go 규칙 때문이다.
- `StartOptions`에 비공개 필드 `bootstrapTrace func(step string)`을 더했다. `newApp`이 받는 옵션이 `StartOptions`라서 이 구조체를 그대로 썼다.
- `newApp`이 그 값을 `App.bootstrapTrace`에 둔다. `runBootstrap`과 `traceBootstrapStep`은 `App` 메서드가 되어 그 필드를 읽는다.
- 멀티체인의 자식 App은 `newChainApp`이 새 `StartOptions`로 만든다(`app_multichain.go:207`). 그래서 자식은 관찰 지점을 받지 않는다.
- 운영 경로는 그대로다. 필드가 `nil`이면 아무것도 하지 않는다. 비공개 필드라 패키지 밖에서는 설정할 수 없다.
- 테스트는 `newTracedApp`이 옵션에 기록 함수를 넣는다. 기대 단계 목록과 표 값은 바뀌지 않았다. 이제 전역 상태가 없으므로 병렬 실행 제약도 없다.

### R3. 모드 선택 순서 고정

- `TestBootstrapStepsMultiChainRole`에 `before the api role` 경우를 더했다. 멀티체인을 켜고 `node.role`을 `api`로 둔다. 기대값은 `wantMultiChainSteps`다.
- 설정 검증은 이 조합을 거부한다(`internal/config/validate.go:259`). 그래서 기존 `fails at multichain` 경우처럼 검증을 통과한 설정을 받은 뒤 값을 바꾼다. `newApp`은 검증하지 않는다.
- 변이 M5: `bootstrapSteps`에서 api 경우를 멀티체인 경우 앞으로 옮겼다. 새 경우만 실패했다(`Received unexpected error`). 되돌리고 `cmp`로 원본과 같은지 확인했다. 원래 코드에서는 통과한다.

### 게이트

| 항목 | 결과 |
| --- | --- |
| `go build ./...`, `go vet ./...` | 통과 |
| `GOTOOLCHAIN=go1.26.8 make lint` | 0 issues |
| `go test -count=1 ./pkg/app -run 'Priority\|Bootstrap\|Runtime\|Role\|ReleaseSteps\|Shutdown\|Golden'` | ok, 20.2초. PASS 28건, SKIP 3건, FAIL 0건 |
| `go test -count=1 -short ./pkg/app/` | ok, 184.3초 |
| `GOMAXPROCS=1 go test -race -count=200` (부트스트랩과 runtime 테스트 7개) | ok, 53.3초. PASS 1400건(7×200), `DATA RACE` 0건 |
| 기본 GOMAXPROCS `go test -race -count=200` (같은 7개) | ok, 51.3초. PASS 1400건, `DATA RACE` 0건 |

- SKIP 3건은 외부 바이너리나 PostgreSQL이 필요한 테스트다. `TestSeedPriority3E6OptInIndexerIPC`, `TestCheckpointBootstrapToolThenExecutionPublication`, `TestObservationAppMultiChainOwnedPostgresShutdown`이다.
- 이번 후속은 PostgreSQL로 다시 돌리지 않았다. 바뀐 것은 관찰 지점 전달뿐이고, `serves` 경우는 이번에 확인하지 않았다.
