# V2-P1-g2 진행 기록: managedFeedAssembler 추출

## 1. 결론

- `initManagedFeed`(약 225줄)를 13단계의 단계 함수와 비공개 타입 `managedFeedAssembler`로 나눴다. 동작은 바꾸지 않았다.
- 단계의 순서는 원래 코드의 순서 그대로다. 특성화 테스트가 오류 순서와 부작용 순서를 고정한다. 단계 순서를 바꾼 변이 넷은 모두 이 테스트에 걸렸다(5절).
- 결정 D2(후보 B)에 따라 옮길 `App` 필드를 찾았다. 관리형 피드만 쓰는 필드는 없었다. 그래서 옮긴 필드는 0개이고 테스트 참조 치환도 0건이다(3절, 4절).
- 종료 순서는 그대로다. `app_shutdown.go`는 바꾸지 않았다.

## 2. 브랜치와 커밋

- 브랜치: `refactor/managed-feed-assembler`. 기준은 `origin/main` 5df333fd다(#316, #318 포함).
- 커밋 셋을 만들었고 푸시는 하지 않았다.
  - `test: characterize managed feed assembly and error order`
  - `refactor: split managed feed assembly into steps`
  - `docs: record v2-p1-g2 progress`
- 첫 커밋은 바꾸기 전 코드에서 통과하는 특성화 테스트다. 단독으로 컴파일된다.
- 단계 함수의 단위 테스트는 타입과 같은 커밋에 넣었다. 따로 커밋하면 그 커밋이 컴파일되지 않는다.

## 3. 단계와 옮긴 것

### 단계 목록

`managedFeedAssembler.assemble`이 아래 순서로 단계를 부른다. 괄호 안은 그 단계의 부작용이다. "순수"는 부작용이 없다는 뜻이다.

1. `openProgram`: `feed.Open`(키 파일 읽기, 노드에서 제네시스와 앵커 해시 조회).
2. `checkNode`: 프로필 감지 오류, 체인 id(RPC `eth_chainId`), 프로필 id를 차례로 확인한다.
3. 저장소가 `port.CaptureDatabase`인지 확인한다(순수).
4. `openCapture`: 캡처 상태를 읽고 최종성 정책 변경을 거부한 뒤 `Initialize`(DB 쓰기)한다. 판정은 순수 함수 `finalityPolicyID`, `finalityConflict`가 한다.
5. `stateStreamDescriptors`: 상태 증명 스트림 서술자를 만든다(순수).
6. `bindStateStream`: `BindRequiredSupplement`, `InitializeSupplementStream`(DB 쓰기).
7. `prepareWindow`: 원시 창을 준비한다. 안에서 아래 순서로 돈다.
   - `OptionsFor`, `windowBinding`(순수)
   - `windowBound`: 기록된 바인딩을 읽는다(`CaptureView`).
   - `openWindow`: 볼륨 초기화, 창 생성 또는 열기, 닫기(파일 시스템).
   - `recordWindowBinding`: 바인딩을 기록한다(`CaptureUpdate`).
8. `newManagedFeed`: `managedFeed`와 캡처 세션을 만든다(순수).
9. `buildFirst`: 첫 투영 fetcher를 만든다(facts 소스, fetcher, `Recover`).
10. `attachTelemetry`: 텔레메트리를 만들고 RPC 풀에 붙인다(설정이 있을 때만).
11. `configureProjection`: 아래를 차례로 한다. 실패하면 `assemble`이 첫 fetcher를 닫는다.
    - `projectionDescriptor`(순수)
    - `addStateTasks`: 상태 증명 공급자, 상태 투영 초기화(DB 쓰기)
    - `addCallTraceTask`: 호출 추적 스트림 초기화(DB 쓰기), 공급자
    - `ConfigureProjection`(DB 쓰기)
12. `addProjectionTasks`: 독립 투영 작업을 더한다(순수).
13. `m.projection = m.project`.

- 그 뒤 `App.initManagedFeed`가 결과를 `a.managedFeed`, `a.fetcher`에 둔다. 원래 코드의 마지막 줄과 같다.
- 실패 시 정리 순서도 원래와 같다. 첫 fetcher를 먼저 닫고, 그 다음 지연 실행이 텔레메트리를 떼고 닫는다.
  - 원래 코드는 `a.managedFeed != m`으로 성공을 판정했다. 지금은 `assemble` 끝의 `assembled = true`로 판정한다. 대입과 반환 사이에 실패할 곳이 없으므로 같다.
- 바인딩 키 문자열은 상수 `feedWindowBindingKey`로 뺐다. 값은 `app/feed-window/v1` 그대로다.

### 조립기가 받는 값

- `newManagedFeedAssembler`가 `App`에서 값을 복사해 조립기를 만든다. `config`, `feed`(`*a.config.Source.Feed`의 복사), `logger`, `client`, `profile`, `profileSrc`, `profileErr`, `storage`, `observeRaw`, `buildFetcher`다.
- 원래 코드는 이 필드를 함수 안에서 읽었다. 값으로 받아도 같은 이유는 이렇다.
  - 이 필드는 `newApp`의 단계에서만 대입된다(`app_bootstrap.go:163-220`, `:289`, `:414`). 모두 `initFetcher` 전이다.
  - 테스트도 생성 뒤에 이 필드를 다시 대입하지 않는다. `grep`으로 확인했다.
- `buildFetcher`는 메서드 값 `a.buildFactsFetcher`다. 재시작 때 호출 시점의 `App` 필드를 읽는 동작이 그대로다.
- 투영 작업 클로저는 `a.profileSrc` 대신 조립 때의 `profileSrc`를 잡는다. 위 이유로 같은 값이다.

### 옮긴 App 필드

- 없다. D2는 "그 모듈이 쓰는 `App` 필드를 새 타입으로 옮긴다"이다. 관리형 피드 조립이 읽는 필드는 모두 다른 모듈도 쓴다.

| 필드 | 다른 사용처 |
| --- | --- |
| `config`, `logger` | 거의 모든 파일 |
| `client` | `execution.go`, `app_bootstrap.go`, `role.go`, `orderbook.go`, `app_shutdown.go`, `app_api.go` |
| `profile`, `profileSrc` | `execution.go`, `app_bootstrap.go`, `node_state.go`(`profileSrc`) |
| `profileErr` | `app_bootstrap.go` |
| `storage` | 12개 파일 |
| `rawObserver`(`observeRaw` 경유) | `app_multichain.go`, `operations.go` |
| `eventBus`, `notificationService`(`buildFactsFetcher`) | `app_bootstrap.go`, `app_api.go`, `app_shutdown.go` 외 |

- `App.managedFeed`는 남겼다. 이 필드는 모듈 자체의 손잡이다. g1의 `App.multichain`과 같은 자리다. `app_run.go:82`, `app_shutdown.go:57`의 해제 단계, `app_multichain.go:257/265`가 읽는다.
- `buildFactsFetcher`는 `App` 메서드로 남겼다. 계획의 g2 대상이 아니다. 또 `eventBus`, `notificationService`, `defaultFeatures`, `featureOverrides`를 재시작 때마다 읽는다. 옮기려면 이 공유 필드를 조립기에 묶어야 한다.

## 4. 테스트 참조 치환

- 0건이다. 기존 테스트 파일은 하나도 바뀌지 않았다.
- 기존 테스트가 쓰는 이름은 `a.managedFeed.<필드>`뿐이다. `managedFeed` 구조체와 `App.managedFeed`가 그대로라서 고칠 곳이 없다.
- `initManagedFeed`를 직접 부르는 테스트는 없다. 이름도 그대로 두었다.

## 5. 순서가 같다는 근거

### 특성화 테스트(바꾸기 전 코드로 먼저 커밋)

`managed_feed_assembly_test.go`

- `TestManagedFeedAssemblyResult`: 최소, 전체, 필수 상태 증명 세 구성으로 조립 결과를 고정한다.
  - `managedFeed`의 모든 필드, 캡처 세션 전체, `extraTasks` 수(0, 6, 1)를 본다.
  - 첫 fetcher가 `a.fetcher`인지 본다.
  - 기록된 창 바인딩 바이트와 투영 서술자 JSON을 본다.
- `TestManagedFeedInitErrorOrder`: 입력 둘을 함께 틀리게 하면 앞 단계의 오류가 나오는지 본다. 실패한 시작이 남긴 것(캡처 상태, 볼륨 메타데이터, 창 디렉터리, 바인딩, 서술자)도 본다. 15개 경우다.
  - 새 DB: 앵커 → 체인 id → 프로필. 이 셋은 아무것도 남기지 않는다. 캡처 상태도 만들지 않는다.
  - 기존 DB: 프로필 → 상태 증명 스트림 → 바인딩 → 창 열기 → 호출 추적 스트림 → 서술자 기록.
  - 새 볼륨 경로로 바인딩이 어긋나면 그 볼륨은 초기화되지 않고 창도 생기지 않는다.
  - 호출 추적이 충돌하면 서술자가 그대로다. 대조 경우(`descriptor-rewritten`)는 충돌이 없으면 서술자가 다시 쓰인다는 것을 보인다.
  - 10초를 넘어서 `-short`에서는 건너뛴다. 하위 테스트는 각자 체인, 서버, DB, 볼륨을 가지므로 병렬로 돈다(약 7.5초).

### 변이 검사

단계 순서를 일부러 바꾸고 `TestManagedFeedInitErrorOrder`를 돌렸다. 넷 모두 실패했다. 되돌렸다.

| 변이 | 실패한 경우 |
| --- | --- |
| 프로필 확인을 체인 id 확인 앞으로 | `chain-id-before-profile` |
| 창 준비를 상태 증명 스트림 앞으로 | `state-stream-before-window-open` |
| 서술자 기록을 호출 추적 앞으로 | `call-traces`, `call-traces-before-descriptor` |
| 호출 추적 초기화를 창 준비 앞으로 | `window-open-before-call-traces` |

### 코드 대조

- `managed_feed.go`의 변경은 삭제 231줄뿐이다. `initManagedFeed`와 쓰지 않게 된 import 여섯 줄이다.
- `preflightFeeds`, `buildFactsFetcher`, `Run`, `Stop`, `project`는 바이트 단위로 그대로다.
- 새 파일의 단계는 원래 함수의 문장을 순서대로 옮겼다. 바뀐 것은 세 가지다.
  - 지역 변수를 인자로 넘겼다.
  - 텔레메트리 부착 뒤의 `m.first.Close()` 여섯 곳을 `configureProjection` 실패 한 곳으로 모았다. 원래 그 여섯 곳은 상태 증명, 호출 추적, 서술자 기록의 실패 경로였다. 텔레메트리 단계의 두 곳은 `attachTelemetry` 안에 그대로 있다.
  - 위 텔레메트리 판정이다.

### 불변식

- 조립은 INV-1~INV-4를 건드리지 않는다.
  - INV-1(pool4): PostgreSQL 풀은 `store.go`가 연다.
  - INV-2(RPC5): `preflightFeeds`가 확인하고 클라이언트 풀이 지킨다.
  - INV-3(EVM 두 번 실행): 실행 피드(`execution*.go`)의 일이다.
  - INV-4(최종 canonical → 세대 펜스 → COMMIT → 정확한 ACK): `Run`의 투영 경로와 facts 소스의 일이다.
- 이 코드는 모두 바꾸지 않았다. 조립이 부르는 순서도 위와 같이 그대로다.

## 6. 게이트

| 항목 | 결과 |
| --- | --- |
| `go build ./...`, `go vet ./...` | 통과 |
| `GOTOOLCHAIN=go1.26.8 make lint` | 0 issues(특성화 커밋, 리팩터 뒤 두 번) |
| `pkg/app` 전체, 바꾸기 전(e58038db, 특성화 테스트 포함) | PASS, 334.6초. `go test -c` 바이너리를 `-test.count=1`로 돌렸다 |
| `pkg/app` 전체, 바꾼 뒤 | PASS, 332.9초. 같은 방법이다 |
| `scripts/test-postgres.sh ./pkg/app -v -run 'ManagedFeed\|Feed\|Execution\|Shutdown'` | ok, 131.7초. PASS 68건, SKIP 3건, FAIL 0건 |
| `make test-ci-postgres-short` | 11건 통과, SKIP 0건 |
| `GOMAXPROCS=1 go test -race -count=200` (13개 테스트) | ok, 11.1초, `DATA RACE` 0건 |
| 기본 GOMAXPROCS `go test -race -count=200` (같은 13개) | ok, 16.6초, PASS 2600건, `DATA RACE` 0건 |
| `make check-ast` | 154개 패키지, 새 위반 0건, 사라진 기준선 0건 |
| `go test ./pkg/chains -run TestChainIdentifierLimits` | ok. 한도는 바꾸지 않았다 |

- PostgreSQL의 SKIP 3건은 환경 변수나 외부 바이너리가 필요한 측정 테스트다. `TestMeasureManagedFeedPoolLoad`, `TestNodeFeedRecordedMeasurement`, `TestNodeFeedRustProducerInterop`이다.
- 종료 테스트는 모두 통과했다. `TestReleaseStepsOrderMatchesShutdownContract`, `TestOperationsShutdownJoinsStatsBeforeStoreClose`, `TestManagedFeedAppShutdownJoinsBeforeDBClose`는 Pebble과 PostgreSQL 둘 다에서 돌았다. `TestObservationAppMultiChainOwnedPostgresShutdown`은 PostgreSQL에서 돌았다.
- race 대상은 race 한 번에 1초 안에 끝나는 테스트만 골랐다.
  - 새 테스트: `TestManagedFeedAssemblerWithoutApp`, `TestManagedFeedAssemblerCopiesAppValues`, `TestManagedFeedFinalityConflict`, `TestManagedFeedStateStreamDescriptors`, `TestManagedFeedWindowBindingFormat`, `TestManagedFeedProjectionDescriptor`, `TestManagedFeedNewManagedFeedSession`
  - 기존 테스트: `TestManagedFeedJoinAndStop`, `TestManagedFeedPreflightBeforeIO`, `TestManagedFeedConfigurationRoundTrip`, `TestManagedFeedTelemetryValidation`, `TestManagedCallTraceConfigValidation`, `TestReleaseStepsOrderMatchesShutdownContract`
- race 반복에서 뺀 테스트는 실제 앱을 띄우는 것들이다. race 한 번에 3~19초 걸렸다. 전체 실행과 PostgreSQL 실행에서 한 번씩 돌았다.
  - 새 테스트: `TestManagedFeedAssemblyResult`(6.7초), `TestManagedFeedInitErrorOrder`(병렬 하위 테스트)
  - 기존 테스트: `TestManagedFeedAppShutdownJoinsBeforeDBClose`(4.0초), `TestManagedFeedAppCaptureProjectionRestart`, `TestManagedFeedAppReorgToMissingBootstrap`, `TestManagedFeedMissingRawIsNeverRecreated`, `TestManagedFeedRestartFromBootstrapCursor`, `TestManagedFeedBackfillOutsideCoverageRejected`, `TestManagedFeedReportsRawUsage`, `TestManagedFeedFourChainIsolation`, `TestManagedFeedIndependentWorker*`, `TestManagedFeedTelemetryReadonlyRestart`, `TestManagedFeedFeatureProgressRollsBackOnFailure`, `TestManagedState*`, `TestManagedCallTrace*`(설정 검증 제외)
- 커밋 전에 추가한 줄에서 `/Users/`, `/home/`, `/var/folders`, `/private/tmp`, `.local`, 호스트 이름을 찾았다. 0건이다. `betterleaks git . --pre-commit --staged`도 커밋마다 0건이다.

## 7. 확인하지 않은 것

- 텔레메트리 생성이나 부착이 실패하는 경로는 테스트로 재현하지 못했다. 잘못된 수신 간격은 `feed.Config.Validate`가 사전 점검에서 먼저 거부한다. 부착 실패도 만들 방법을 찾지 못했다. 이 경로는 코드 대조로만 확인했다.
- 최종성 정책 충돌, `create_window`와 이미 진행된 캡처 상태의 충돌, 상태 투영 초기화 충돌은 전체 앱으로 재현하지 않았다. 앞의 것은 순수 함수 단위 테스트로만 고정했다.
- 첫 fetcher 생성 단계 안의 오류 순서는 이 작업에서 바꾸지 않았고 새로 고정하지도 않았다(`buildFactsFetcher`는 그대로다).
- `make test-ci-postgres-short`의 11건은 `pkg/storage/postgres`의 실행 발행 경로다. 관리형 피드 조립은 들어 있지 않다. 조립은 위 PostgreSQL 실행으로 확인했다.
- 실제 노드, 실제 피어, 실제 운영 설정으로는 돌리지 않았다. 모두 `pkg/testchain`과 일회용 PostgreSQL이다.
