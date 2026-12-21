# V2-P1-g3 독립 검토: bootstrapStep 목록과 모드 runtime

## 1. 대상과 결론

- 브랜치 `refactor/bootstrap-runtimes`, head `c1cc9195`이다. 기준은 `origin/main` `4a8b35fe`(#320)다.
- 검토 범위는 `4a8b35fe..c1cc9195`의 세 커밋이다. 특성화 테스트 `8543e30d`, 리팩터 `cbc652e0`, 기록 `c1cc9195`이다.
- 구현자 기록(`progress-g3.md`)을 믿지 않고 옛 코드와 새 코드를 문장 단위로 다시 맞췄다.
- 판정은 **머지 가능**이다. 동작이 달라진 곳을 찾지 못했다.
- 필수 수정은 없다. 권장 수정은 한 건이다. 전역 테스트 훅을 주입으로 바꾸는 일이다(R1).
- 나머지는 낮음과 정보 수준이다. 테스트가 못 잡는 곳을 적어 둔다(R2~R5).
- 실행 결과는 `validation-g3.md`에 있다.

---

## 2. 발견 사항

### R1 (권장): `bootstrapTrace`가 패키지 전역 가변 변수다

- 위치: `pkg/app/app_bootstrap_steps.go:39`(`var bootstrapTrace`), `:42`(`traceBootstrapStep`), `pkg/app/bootstrap_steps_test.go:41-42`.
- 지금 쓰는 방식으로는 레이스가 없다. 근거는 3.4절에 적었다.
- 그러나 사용자 Go 지침은 전역 가변 상태를 피하고, 테스트 seam은 처음부터 주입하라고 한다. 같은 패키지의 `backfillCommitHook`(`app_archive.go:74`)이 선례이지만 선례도 같은 부채다.
- 위험은 앞으로 생긴다. 훅을 건 테스트가 멀티체인 매니저를 실제로 돌리면 자식 App의 `newApp`(`app_multichain.go:207`)이 다른 고루틴에서 훅을 읽는다. 그러면 `-race`가 잡는 데이터 레이스가 된다.
- 권고(작은 수정): `StartOptions`에 비공개 필드 `bootstrapTrace func(string)`을 둔다. `newApp`이 이를 `App`에 담고 `runBootstrap`이 인자로 받는다. 밖에서는 이 필드를 볼 수 없다. 자식 App은 빈 `StartOptions`로 만들어져 추적되지 않는다. 바뀌는 줄은 운영 코드 6줄 안팎, 테스트 1곳이다.
- 단점: `StartOptions`에 테스트 전용 필드가 하나 생긴다. 선례 `backfillCommitHook`과 방식이 갈린다.

### R2 (낮음): 새 `Stop`은 아직 운영에서 불리지 않는다

- 위치: `pkg/app/app_run.go:70-73`(`appRuntime.Stop`), `:138`, `pkg/app/role.go:128`, `pkg/app/app_multichain.go:300`.
- `appRuntime.Stop`을 부르는 운영 코드가 없다. 셋은 빈 함수다. 옛 코드에도 이 일을 멈추는 길은 컨텍스트 취소뿐이었다. 그래서 동작 차이는 없다.
- 계획서 g3 문단이 `Stop()`을 요구했고, 어디에 연결할지는 g4가 정한다. 지금은 쓰이지 않는 인터페이스 메서드다.
- `TestRuntimeStopSemantics`의 "Stop이 Run을 끝내지 않는다" 확인(`app_runtime_test.go:126-130`)은 `Stop` 직후 비차단 `select` 한 번이다. `Stop`이 Run을 비동기로 끝내도 이 검사는 놓칠 수 있다. 빈 `Stop`에는 충분하다. g4에서 `Stop`에 내용을 넣으면 이 검사를 다시 써야 한다.

### R3 (낮음): 부트스트랩의 모드 판정 순서 하나가 고정되지 않았다

- 위치: `pkg/app/app_bootstrap_steps.go:74`(`MultiChainMode`), `:79`(`RoleAPI`).
- 두 `case`를 맞바꾼 변이(M5)가 살아남았다. 멀티체인과 `node.role api`를 함께 켠 설정을 쓰는 테스트가 없다.
- 이 조합은 `internal/config/validate.go:258`이 거부한다. `Start`는 검증된 설정을 전제한다. 그래서 운영 경로에서는 닿지 않는다.
- 다만 `newApp`과 공개 `NewApp`은 스스로 검증하지 않는다. 검증을 거치지 않은 설정이면 옛 코드처럼 멀티체인이 먼저여야 한다.
- 권고: `TestBootstrapStepsMultiChainRole`에 `cfg.Node.Role = config.RoleAPI` 한 줄짜리 경우를 더한다. 기대값은 `wantMultiChainSteps`다. 넣지 않아도 머지는 막지 않는다.

### R4 (정보): 단계 테스트는 이름을 고정하고 내용은 고정하지 않는다

- `bootstrap_steps_test.go`는 단계 이름의 순서를 본다. 이름 뒤의 함수가 맞는지는 보지 않는다.
- 이름은 그대로 두고 `client`와 `notification_chain`의 함수만 맞바꾼 변이(M4)를 넣었다. `-short` 전체에서 실패한 테스트는 `TestBootstrapStepsIngestRole` 하나였다. 실패 경우(`fails at client`)의 기록이 달라져서 잡혔다.
- 기능 테스트는 하나도 실패하지 않았다. `configureNotificationsForChain`이 `a.profile == nil`이면 아무것도 하지 않기 때문이다(`app_bootstrap.go:221`). Arc 네이티브 발행자를 토큰 전송 알림에서 빼는 일이 조용히 사라진다.
- 그래서 이름과 함수의 짝을 눈으로 확인했다. 19개 이름 모두 옛 호출과 1:1로 맞다(3.2절).

### R5 (정보): 알림 서비스 시작은 우선순위 표 밖에 있다

- 위치: `pkg/app/app_run.go:57-62`.
- 표 테스트의 App은 모두 `notificationService`가 nil이다. 알림 시작은 표가 보지 않는다.
- 색인 프로세스에서만 알림 시작을 빼는 변이(M1)는 `TestMultiChainNotifications`만 잡았다. 단일 체인 색인 프로세스의 알림 시작을 보는 `-short` 테스트는 없었다.
- 이 코드는 리팩터 전후 같은 자리, 같은 조건이다. 이번 변경의 위험은 아니다.

---

## 3. 확인한 것

### 3.1 `run()` 우선순위

- 옛 `run()`(`4a8b35fe:pkg/app/app_run.go:51-100`)과 새 `run()` + `selectRuntime` + 각 `Run`을 문장 단위로 맞췄다.
- 분기 전 부작용은 같다. 로그 `Starting indexing...`, 알림 서비스 시작, 오류 감싸기 `failed to start notification service`가 그대로 `run()`에 있다.
- 분기 조건과 순서가 같다. multichain → 실행 피드 → `apiNode != nil || fetcher == nil` → 관리형 피드 → 기본 ingest다.
- 옛 조건 `streamRelay != nil`과 새 조건 `apiNode != nil`은 같은 뜻이다. `apiNode`를 대입하는 곳은 `role.go:72` 하나이고, 옛 `streamRelay` 대입과 같은 자리다(`Join` 전).
- 각 분기의 몸체도 같다.
  - multichain: 로그, `Start`, 오류 감싸기 `failed to start multi-chain manager`, `<-ctx.Done()`, `ctx.Err()`.
  - 실행 피드, 관리형 피드: 같은 객체의 `Run`을 그대로 부른다.
  - API 노드: 로그 `Serving the API`, 릴레이 없음이면 대기, 있으면 1초 재시작 루프. 문장이 같다.
  - ingest: `StartRelay`, 갭 복구 분기와 선언 모드 거부 오류, `followHeads`, 로그, `fetcher.Run`. 문장이 같다.
- 분기 뒤 부작용은 없다. 옛 코드도 분기에서 바로 반환했다.
- 모든 모드가 하던 일을 일부 모드만 하게 된 곳, 또는 그 반대는 없다.
- 값을 읽는 시점: 새 runtime은 `selectRuntime` 때 `fetcher`, `manager`, `enableGapMode`를 복사한다. 옛 코드는 분기 안에서 읽었다. 그 사이에 이 값을 바꾸는 코드가 없다.

### 3.2 `newApp` 단계 순서

- 옛 `newApp`(`4a8b35fe:pkg/app/app_bootstrap.go:31-140`)과 `initAPINode`(`4a8b35fe:pkg/app/role.go:29-65`)를 새 목록과 한 줄씩 맞췄다.
- ingest 16단계, api 13단계, multichain 4단계 모두 호출 순서와 오류 처리가 같다.
- 이름과 함수의 짝: `rpc_archive`→`startRPCArchive`, `storage`→`initStorageOnly`, `event_bus`→`initEventBus`, `notifications`→`initNotificationService`(감싸기 문구 같음), `client`→`initClient`, `notification_chain`→`configureNotificationsForChain`, `connection`→`testConnection`, `storage_complete`→`completeStorageInit`, `fetcher`→`initFetcher`, `notification_stream`→`streamNotifications`, `genesis_resolver`→`SetGenesisBalanceResolver`, `change_stream`→`initChangeStream`, `order_book`→`initOrderBook`, `records`→`initRecords`, `attach_progress`→`fetch.AttachProgress`, `api_server`→`initAPIServer`. 모두 옛 호출과 같다.
- 조건부 단계도 같다. `attach_progress`는 단계 안에서 `a.fetcher != nil`을 본다. `api_server`는 단계 안에서 `a.config.API.Enabled`를 본다. 둘 다 옛 코드처럼 그 단계가 돌 때 읽는다.
- API 모드의 로그 순서도 같다. `Single-chain mode` 다음에 `verifier.enabled` 경고가 나오고, 그 뒤 `storage`가 시작된다.
- 옛 코드의 두 번째 검사 `if !cfg.MultiChainMode()`가 사라졌다. 어떤 단계도 `MultiChain`을 바꾸지 않으므로 같은 값이다. 설정에 쓰는 곳은 `managed_feed.go:104`와 `app_multichain.go:172`뿐이고 둘 다 복사본이다.
- 컨텍스트는 옛 코드처럼 `context.Background()` 하나다.
- 메서드 값(`a.initStorageOnly` 등)은 목록을 만들 때 수신자만 묶는다. 호출은 단계가 돌 때 한다.

### 3.3 모드 판정이 `initOperations` 앞으로 온 것

결론: 동작이 같다. 증명은 아래와 같다.

- 모드 판정은 `a.config.MultiChainMode()`와 `a.config.NodeRole()` 두 개만 읽는다(`internal/config/multichain.go:82`, `internal/config/indexer.go:89`). 둘 다 순수 함수다. 로그도, 오류도, 쓰기도 없다.
- `bootstrapSteps()`는 클로저와 메서드 값만 만든다. 그 안에서 아무것도 호출하지 않는다. 그래서 운영 초기화 전에 생기는 부작용이 없다.
- `initOperations`(`pkg/app/operations.go:18-57`)가 읽는 것은 `a.config.Operations`, `a.config.Database`, `a.logger`다. 쓰는 것은 `a.opsMonitor`, `a.rawObserver`, `a.observation`, `a.ownObservation`뿐이다. 모드 판정은 이 필드를 읽지 않는다.
- `Operations.WithDefaults`(`internal/opsguard/config.go:74`)와 `observeconfig.Config.WithDefaults`(`internal/observeconfig/config.go:47`)는 값 수신자다. `Capacity`와 `Observation` 포인터도 복사본으로 바꿔 담는다. 원래 설정을 건드리지 않는다.
- `opsguard.NewMonitor`와 `observation.New`는 복사본을 받는다. 두 패키지와 `pkg/app` 운영 코드에 `os.Setenv`가 없다.
- 모드를 정하는 필드에 쓰는 운영 코드는 `defaults.go:163`, `env.go:510`(설정을 읽을 때)뿐이다.
- 그래서 잘못된 설정에서 먼저 나오는 오류도 같다. 모드 판정은 오류를 낼 수 없으므로 첫 오류는 여전히 `operations` 단계의 것이다. `fails at operations` 세 경우(ingest, api, multichain)가 이를 확인한다.

### 3.4 종료와 nil

- `app_shutdown.go`는 `4a8b35fe..c1cc9195`에서 한 줄도 바뀌지 않았다.
- 옛 `streamRelay`는 종료 경로에서 쓰인 적이 없다(`git grep streamRelay 4a8b35fe`: `app.go`, `app_run.go`, `role.go`만). 릴레이는 Ephemeral 버스를 읽을 뿐 닫을 자원이 없다. 그래서 `apiNode.relay`로 옮겨도 해제 단계가 닿을 필요가 없다.
- `apiNode`를 읽는 운영 코드는 `selectRuntime`(`app_run.go:85-87`) 하나이고 nil 검사 뒤에 쓴다. `Shutdown`, `closeAfterFailedStart`, 통계 로그는 `apiNode`를 읽지 않는다. API가 아닌 모드에서 nil 역참조가 생길 길이 없다.
- `change_stream`의 `Join`이 실패하면 `apiNode`는 대입된 채로 `newApp`이 실패한다. 옛 `streamRelay`와 같다. 실패한 App은 버려진다.
- 실행 피드와 관리형 피드는 같은 객체를 runtime으로 돌려준다. 해제 단계 `stepExecutionFeed`, `stepManagedFeed`가 그대로 닫는다.

### 3.5 `bootstrapTrace`의 레이스 여부

- 훅을 거는 곳은 `traceBootstrap`(`bootstrap_steps_test.go:37-44`) 하나다. 이를 쓰는 테스트 셋은 `t.Parallel()`을 부르지 않는다.
- Go는 최상위 병렬 테스트를 직렬 테스트가 모두 끝난 뒤에 재개한다. `t.Parallel()` 앞부분은 직렬로 돈다. 그래서 `pkg/app`의 병렬 테스트 11개 파일이 훅과 겹치지 않는다.
- 훅을 건 테스트 안에서 `newApp`은 같은 고루틴에서 돈다. 멀티체인 `starts` 경우도 매니저를 시작하지 않으므로 자식 App을 만들지 않는다.
- 남은 위험은 R1에 적었다. 미래의 테스트가 훅을 건 채 매니저를 돌리는 경우다.

### 3.6 우선순위 표가 분기를 가려내는지

- 다섯 분기의 흔적이 서로 겹치지 않는다. 로그 두 종류, 실행 프로브의 호출 수, 오류 문자열 두 종류다.
- `ranBranches`가 흔적을 모두 모아 정확히 하나인지 본다. 두 분기가 같은 흔적을 남길 수 없다.
- 릴레이가 있는 API 노드는 버스 `Consume` 호출 수로 한 번 더 가린다. 그래서 runtime이 릴레이를 버리면(M6) 잡힌다.
- 피연산자 순서만 바꾼 `fetcher == nil || apiNode != nil`(M2a)은 살아남는다. 두 식이 순수해서 의미가 같은 변이다. 테스트의 빈틈이 아니다.
- 기본 분기와 관리형 피드는 맞바꿀 수 없다. 기본 분기가 `default`이기 때문이다.

### 3.7 D2와 테스트 참조

- D2(필드까지 옮김)에 따라 `streamRelay`만 옮겼다. 남긴 필드의 이유(`progress-g3.md` 6절)는 사용처 grep과 맞다.
- 테스트 참조 치환 2줄도 확인했다. `live_latency_test.go:74`, `run_priority_test.go:145`다. 기대값은 바뀌지 않았다.
- `bootstrap_steps_test.go`와 `run_priority_test.go`의 표는 리팩터 커밋에서 바뀌지 않았다(`git diff 8543e30d cbc652e0`).

---

## 4. 남은 일

- R1을 이 브랜치에서 고칠지, 선례 `backfillCommitHook`과 함께 나중에 고칠지 정해야 한다. 추천은 이 브랜치에서 고치는 것이다. 바뀌는 줄이 적고 g4가 같은 파일을 다시 연다.
- R3의 테스트 한 줄은 선택이다.
- R2는 g4에서 `Stop`에 내용을 넣을 때 검사를 다시 쓴다.
