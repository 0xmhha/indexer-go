# V2-P1-g1 진행 기록: multiChainSupervisor 추출

## 1. 결론

- 멀티체인 코드를 비공개 타입 `multiChainSupervisor`로 옮겼다. 동작은 바꾸지 않았다.
- 결정 D2(후보 B)대로 `App.multichainManager` 필드를 감독자로 옮겼다. `App`은 `multichain *multiChainSupervisor` 하나만 가진다.
- 테스트 참조는 기계적 치환으로만 고쳤다. 43줄이다. 기댓값은 하나도 바꾸지 않았다.
- `chainAppConfig`의 복사는 얕다. 공유되는 참조를 테스트로 특성화했다. 운영 코드에서 공유 참조를 쓰는 곳은 찾지 못했다. 그래서 잠재 위험으로 보고 P0-6 후속 후보로 올린다(5절).
- 종료 순서는 그대로다. 해제 단계는 접근 경로만 바뀌었다.

## 2. 브랜치와 커밋

- 브랜치: `refactor/multichain-supervisor`. 기준은 `origin/main` 503dff52다(#316 포함).
- 커밋 셋을 만들었고 푸시는 하지 않았다.
  - `test: characterize chain config sharing in chainAppConfig`
  - `refactor: extract multiChainSupervisor from App`
  - `docs: record v2-p1-g1 progress`
- 첫 커밋은 바꾸기 전 코드에서 통과하는 특성화 테스트다.
- 감독자 테스트는 타입과 같은 커밋에 넣었다. 따로 커밋하면 그 커밋이 컴파일되지 않아 bisect가 깨진다.
  - RED는 커밋 전에 확인했다. 테스트만 넣은 상태의 `go vet ./pkg/app/` 결과는 `undefined: newMultiChainSupervisor`였다.

## 3. 옮긴 것과 남긴 것

### 감독자로 옮긴 것

| 이전 | 이후 |
| --- | --- |
| 필드 `App.multichainManager` | `multiChainSupervisor.manager` |
| `(*App).initMultiChainManager` 본문 | `(*multiChainSupervisor).initManager` |
| `(*App).chainAppConfig` | `(*multiChainSupervisor).chainAppConfig` |
| `(*App).newChainIndexer`의 체인 설정, 프로필 이름, 체인 id 검사 | `(*multiChainSupervisor).newChainIndexer` |

- 감독자는 `*config.Config`, `*zap.Logger`, 자식 App 생성 함수(`chainAppFactory`), 실패 정책(`multichain.FailurePolicy`)을 받는다.
- 생성자는 `newMultiChainSupervisor`다. 매니저는 만들지 않는다. `initManager`가 만든다.

### App에 남긴 것

- `initMultiChain`: 감독자를 조립하고 `initManager`를 부른다. 매니저가 만들어졌을 때만 `a.multichain`에 둔다. 그래서 `a.multichain != nil`은 옛 `a.multichainManager != nil`과 같은 뜻이다.
- `newSupervisor`: `a.config`, `a.logger`, `a.newChainApp`, `a.chainFailure`로 감독자를 만든다.
- `newChainApp`: 옛 `newChainIndexer`의 앞부분이다. `newApp`을 부르고 `rawObserver`, `observation`을 넘기고 `attachPostgresStats(a.opsMonitor)`를 붙인다. 순서는 그대로다.
  - 이 단계는 `enableGapMode`, `checkChain`, `rawObserver`, `observation`, `opsMonitor`를 읽는다. 다섯 필드 모두 다른 모듈도 쓴다(`app_bootstrap.go`, `app_run.go`, `operations.go`). 그래서 `App`에 남기고 생성 함수로 감쌌다.
  - 메서드 값이라 필드는 호출할 때 읽는다. 옛 `a.newChainIndexer` 메서드 값과 같다.
- `chainFailure`: `haltRun`, `latchFailure`, `config.Operations`를 쓴다. 정지 래치는 루트 App의 일이다. 그래서 `App` 메서드로 두고 정책으로 넘긴다.
- 매니저 시작(`app_run.go`), 종료 해제 단계(`app_shutdown.go`), 종료 통계 로그, API 연결(`app_api.go`)은 자리를 옮기지 않았다. `a.multichainManager`를 `a.multichain.manager`로 바꾼 것이 전부다. 모드 분기는 g3, 종료 목록은 g4가 다룬다.

### 패키지 함수로 남긴 것

- `chainDBPath`, `chainFeatures`, `orDefault`는 `App` 메서드가 아니었다. 다른 파일도 쓴다(`store.go:115`, `managed_feed.go:109`). 그래서 패키지 함수로 둔다.
- `chainIndexer`, `chainNotifications`는 자식 App과 매니저를 잇는 어댑터 타입이다. 그대로 `app_multichain.go`에 있다.
- 계획에 있던 `chainFeatureOverrides`는 P1-e에서 이미 지웠다.

## 4. 테스트 참조 치환

- 바뀐 줄은 43줄이다. 14개 파일이다. 그중 1줄은 이 작업의 첫 커밋이 더한 특성화 테스트다. 기존 테스트는 42줄이다.
- 규칙은 넷이다. `perl` 한 번으로 바꿨다.

| 치환 | 줄 수 |
| --- | --- |
| `.multichainManager` → `.multichain.manager` | 25 |
| `X.chainAppConfig(` → `X.newSupervisor().chainAppConfig(` | 14(15회) |
| `.initMultiChainManager()` → `.initMultiChain()` | 2 |
| `X.newChainIndexer(` → `X.newSupervisor().newChainIndexer(` | 2 |

- 예
  - `multichain_test.go`: `ci, err := app.multichain.manager.GetChain("ok")`
  - `prepared_state_test.go`: `require.True(t, a.newSupervisor().chainAppConfig(cc).RPC.CoalesceReads)`
  - `observation_test.go`: `first, e := a.newSupervisor().newChainIndexer(t.Context(), ...)`
- 더한 줄과 지운 줄이 각각 43줄이다. 치환 밖의 변경은 없다.

## 5. 깊은 복사 특성화

### 방법

- `chain_app_config_copy_test.go`를 바꾸기 전 코드로 먼저 커밋했다.
- 리플렉션으로 `config.Config`의 모든 필드를 채운다. 비공개 필드도 채운다. 체인 항목 둘도 모두 채운다. 둘째 체인은 피드가 없다.
- 체인 항목은 매니저가 넘기는 방식 그대로 값 복사로 넘긴다.
- 두 설정을 같이 걸으며 같은 맵, 포인터, 슬라이스 배열을 가리키는 경로를 모은다. 목록 전체를 기댓값으로 고정한다. 새 참조 필드가 생기면 테스트가 실패한다.
- 변이 검사: `chainAppConfig`에서 `API.TrustedProxies`만 복제하게 바꾸면 두 테스트가 모두 실패했다. 되돌렸다.

### 결과

`chainAppConfig`(`app_multichain.go:136-176`)는 `cfg := *s.config`로 구조체를 한 번 복사한다. 바꿔 넣지 않은 참조는 모두 공유된다.

| 경로 | 전역과 공유 | 다른 체인과 공유 |
| --- | --- | --- |
| `API.AllowedOrigins`, `API.TrustedProxies`, `API.Keys`, `API.KeyScopes` | 예 | 예 |
| `AccountAbstraction.EntryPointAddresses` | 예 | 예 |
| `EventBus.Redis`, `EventBus.Kafka` | 예 | 예 |
| `Indexer.AtomicBlock`, `Indexer.ProfileSource` (`*bool`) | 예 | 예 |
| `Notifications.OperatorLabels`, `Notifications.Webhook.AllowedHosts` | 예 | 예 |
| `legacyEventBusEnv` | 예 | 예 |
| 전역에만 있는 기능 절의 `Enabled`, `settings.Alias`, `settings.Content` | 예 | 예 |
| `WindowStorage.Volumes`, `WindowStorage.Windows` | 피드가 있는 체인만 | 피드가 있는 체인끼리 |
| `RPC.FallbackEndpoints`, `Source.Feed`, 체인 기능 절의 `Enabled` | 전역의 체인 항목과 공유 | 아니오 |

- 체인 항목 공유는 두 단계에서 생긴다. `initManager`의 `slices.Clone`(`app_multichain.go:67`)이 항목을 얕게 복사한다. `chainAppConfig`가 그 항목의 슬라이스와 포인터를 그대로 넣는다(`:145`, `:148`).
- 기능 맵은 `chainFeatures`(`app_multichain.go:116-128`)가 새로 만든다. 그래서 키를 더해도 새지 않는다. 그러나 값 안의 `Enabled` 포인터와 `settings` 노드는 공유된다. 함수 주석의 "chains never share or change the shared sections"는 맵에만 맞다.
- 새로 만드는 것: 기능 맵, `Source`, `MultiChain`, `Operations`, 피드 없는 체인의 `WindowStorage`. `Database`는 참조 필드가 없다.
- `TestChainAppConfigMutationLeaks`가 실제로 새는 것을 보인다.
  - 자식의 슬라이스 원소, 맵 항목, `*bool` 쓰기는 전역과 다른 체인에 보인다.
  - 자식의 `RPC.FallbackEndpoints[0]` 쓰기는 전역의 체인 항목에 보인다.
  - 전역 쓰기는 이미 만든 자식에 보인다.
  - 기능 맵 키 추가와 값 필드 쓰기는 새지 않는다.

### 판정

- 운영 코드에서 자식 설정의 공유 참조를 쓰는 곳은 찾지 못했다.
  - `pkg/app`, `internal/config`, `internal/multichain`에서 설정 필드 대입을 `grep`했다. 값 필드 대입(`EventBus.*BufferSize`, `RPC.Endpoint`)과 새 맵에 대한 `Features[name]` 대입뿐이었다.
  - 공유 슬라이스의 원소 대입, 제자리 정렬도 저장소 전체에서 찾지 못했다.
  - `x/arc/preflight/managed.go:102`는 `WindowStorage` 맵에 쓴다. 이 경로는 사전 점검 설정이고 `chainAppConfig`의 결과가 아니다. 호출 경로는 끝까지 따라가지 않았다(미확인).
- 그래서 지금은 버그가 아니라 잠재 위험이다. g1에서는 고치지 않았다.
- P0-6 후속 후보: 자식 설정을 깊게 복사하거나 공유 참조를 읽기 전용으로 다룬다는 계약을 문서와 테스트로 정한다. 고치면 특성화 테스트의 기댓값이 바뀌므로 그 PR에서 기댓값을 함께 바꾼다.

## 6. 게이트

| 항목 | 결과 |
| --- | --- |
| `go build ./...`, `go vet ./...` | 통과 |
| `GOTOOLCHAIN=go1.26.8 make lint` | 0 issues |
| `pkg/app` 전체, 바꾸기 전(06b9c0c6) | PASS, 300초. `go test -c`로 만든 바이너리를 `-test.count=1`로 돌렸다 |
| `go test -count=1 ./pkg/app/`, 바꾼 뒤 | ok, 298.5초 |
| `scripts/test-postgres.sh ./pkg/app -v -run 'MultiChain\|Multichain\|Chain\|Shutdown\|Observation'` | ok, 34.7초. PASS 43건, SKIP 2건(`TestLiveRPCMultiChainIsolation`, `TestReindexClearsAllChainData`), FAIL 0건 |
| `GOMAXPROCS=1 go test -race -count=200` (17개 테스트) | ok, 197.7초, `DATA RACE` 0건 |
| 기본 GOMAXPROCS `go test -race -count=200` (같은 17개) | ok, 260.9초, `DATA RACE` 0건 |
| `make check-ast` | 154개 패키지, 새 위반 0건, 사라진 기준선 0건 |
| `go test ./pkg/chains -run TestChainIdentifierLimits` | ok. 한도는 바꾸지 않았다 |
| `python3 scripts/check_docs.py` | 오류 0건 |

- 종료 테스트 넷은 모두 통과했다. `TestReleaseStepsOrderMatchesShutdownContract`, `TestOperationsShutdownJoinsStatsBeforeStoreClose`, `TestManagedFeedAppShutdownJoinsBeforeDBClose`는 Pebble과 PostgreSQL 둘 다에서 돌았다. `TestObservationAppMultiChainOwnedPostgresShutdown`은 PostgreSQL에서만 돈다(Pebble에서는 SKIP).
- race 대상은 race 한 번에 1초 안에 끝나는 테스트만 골랐다.
  - 새 테스트: `TestMultiChainSupervisorWithoutApp`, `TestMultiChainSupervisorChainAppConfigWithoutApp`, `TestMultiChainSupervisorManagerError`, `TestChainAppConfigSharesWithGlobal`, `TestChainAppConfigMutationLeaks`
  - 기존 테스트: `TestMultiChainManagerChainConfigs`, `TestChainAppConfigMapsEveryChainField`, `TestChainFailurePolicy`, `TestReleaseStepsOrderMatchesShutdownContract`, `TestMultiChainConfigValidation`, `TestMultiChainRejectsInvalidFallbackEndpoints`, `TestMultiChainConfigLoads`, `TestMultiChainFailsOverToFallbackEndpoints`(0.26초), `TestMultiChainRejectsWrongChainID`(0.29초), `TestMultiChainAppliesTheChainCheck`(0.31초), `TestOperationsShutdownJoinsStatsBeforeStoreClose`, `TestChainAppsHaveNoOwnMonitor`
  - 2초가 넘는 멀티체인 테스트(`TestMultiChainIndexesEachChainIntoItsOwnDatabase`, `TestMultiChainDeclaredMode`, `TestMultiChainNotifications` 등)는 race 반복에서 뺐다. 전체 실행과 PostgreSQL 실행에서 한 번씩 돌았다.
- 커밋 전에 추가한 줄에서 `/Users/`, `/home/`, `/var/folders`, `/private/tmp`, `.local`, 호스트 이름을 찾았다. 0건이다. `betterleaks git . --pre-commit --staged`도 커밋마다 0건이다.

## 7. 확인하지 않은 것

- 실제 노드와 실제 멀티체인 운영 설정으로는 돌리지 않았다. 모두 `pkg/testchain`과 일회용 PostgreSQL이다.
- `TestLiveRPCMultiChainIsolation`은 외부 RPC 대상 파일이 필요해서 SKIP이다.
- 2초가 넘는 멀티체인 테스트는 race 200회 반복을 하지 않았다.
- `x/arc/preflight/managed.go:102`의 `WindowStorage` 맵 쓰기가 `chainAppConfig` 결과에 닿지 않는지는 호출 경로를 끝까지 따라가지 않았다.
- 공유 참조를 쓰는 곳을 찾은 `grep`은 대입과 정렬 형태만 본다. 함수 인자로 넘겨 안에서 고치는 경우는 다 보지 못했다.
