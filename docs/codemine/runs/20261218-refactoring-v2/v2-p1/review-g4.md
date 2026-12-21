# V2-P1-g4 독립 검토: shutdownCoordinator

## 1. 대상과 결론

- 브랜치 `refactor/shutdown-closers`, head `3f54bdbc`이다. 기준은 `origin/main` `d40188b2`(#322)다.
- 검토 범위는 `d40188b2..3f54bdbc`의 세 커밋이다. 특성화 테스트 `8f79bf3a`, 리팩터 `2d684a4d`, 기록 `3f54bdbc`이다.
- 구현자 기록(`progress-g4.md`)을 믿지 않고 옛 `app_shutdown.go`와 새 파일을 문장 단위로 다시 맞췄다.
- 판정은 **머지 가능**이다. 동작이 달라진 곳을 찾지 못했다.
- 필수 수정은 없다. 권장은 두 건이다. 계획 편차를 결정 기록에 남기는 일(R1)과 테스트 한 경우를 더하는 일(R2)이다.
- 나머지는 정보 수준이다(R3~R6).
- 실행 결과는 `validation-g4.md`에 있다.

---

## 2. 발견 사항

### R1 (권장, 문서): 계획 편차가 진행 기록에만 있다

- 계획서 g4 문단(`v2-p1/plan.md:349`)은 아직 "등록 순서의 역순으로 닫는 `closers` 목록"을 요구한다.
- 구현은 역순 등록이 아니다. 계약 순서의 고정 칸 17개에 `opened` 검사를 붙였다. 이 편차는 `progress-g4.md` 4절에만 있다.
- README 결정 기록에도, 계획서에도 없다. 다음 단계의 구현자가 계획서를 읽으면 역순 목록으로 다시 고치려 할 수 있다.
- 권고: README 결정 기록에 한 줄을 더한다. 예시는 다음과 같다.
  - "2026-12-21 V2-P1-g4 편차: `closers`는 역순 등록 목록이 아니라 `releaseSteps()`의 고정 칸과 `opened` 검사로 둔다. 역순은 종료 순서를 바꾸므로 g4가 요구한 순수 구조 변경이 아니게 된다. 칸 순서의 변경은 따로 검토한다."
- 계획서 g4 문단 끝에도 "실제 구현은 README 결정 V2-P1-g4 편차를 따른다"를 붙인다.
- 같은 김에 `progress-g4.md` 4절의 작은 오류 하나를 고친다. 역순이면 깨지는 것 목록에 `rpc_archive`가 있다. 그러나 `rpc_archive`는 저장소보다 먼저 만들어진다(`app_bootstrap_steps.go:119-120`). 역순이면 저장소 뒤에 닫히고, 이는 계약과 같다. 나머지 항목(`operations`, `client`, `node_feed`, `era_source`, 알림과 API, 프록시와 검증기)은 맞다. 결론은 바뀌지 않는다.

### R2 (권장, 테스트): `ownObservation`만으로 열리는 경우가 고정되지 않았다

- 위치: `pkg/app/app_shutdown.go:126-128`(`operations` 칸의 `opened`), `pkg/app/operations.go:40-55`.
- `opened`는 세 항의 합이다. `statsDetach != nil || ownObservation || opsMonitor != nil`이다. `closeOperations`가 일을 하는 세 분기와 정확히 같다. 코드는 맞다.
- 그러나 `ownObservation` 항을 지운 변이(X5)가 Pebble과 PostgreSQL 모두에서 살아남았다.
- 이 항만 참인 상태는 실패 시작에서만 생긴다. `operations.observation`만 켜고(capacity 없음) 저장소 열기가 실패하는 경우다. 성공한 시작에서는 PostgreSQL 저장소가 `statsDetach`를 채우므로 다른 항이 칸을 연다.
- 이 항이 빠지면 실패 시작이 관측 런타임을 멈추지 않는다. 지금 이를 잡는 테스트가 없다.
- 기존 `TestObservationAppAssemblyAndNeverRunClose`는 `closeOperations`를 직접 부른다. `opened`를 거치지 않는다.
- 권고: `TestFailedStartReleaseOrder`에 경우 하나를 더한다. `appObservationConfig()` 기반 설정에 열 수 없는 DSN을 주고, 기대값을 `[]string{stepOperations}`로 둔다. 넣지 않아도 머지는 막지 않는다.

### R3 (정보): `detach` 칸이 저장소가 없을 때 건너뛴다

- 옛 코드는 `records.Detach(a.storage)`와 `fetch.DetachProgress(a.storage)`를 조건 없이 불렀다(`d40188b2:pkg/app/app_shutdown.go:102-105`).
- 새 코드는 `a.storage != nil`일 때만 부른다(`app_shutdown.go:129-132`).
- 저장소가 nil이면 옛 호출은 `sync.Map.Delete(nil)`이었다(`pkg/features/records/records.go:202`, `pkg/fetch/finality.go:84`).
- nil 키로 붙이는 운영 경로가 없다. `records.Attach`(`pkg/app/records.go:20`)와 `fetch.AttachProgress`(`app_bootstrap_steps.go:148`)는 저장소 단계가 성공한 뒤에만 돈다. 관리형 피드(`managed_feed.go:295`)는 `a.storage`를 읽어 만든 피드에서만 붙인다.
- 그래서 관찰할 수 있는 차이는 없다. 다만 "nil 검사를 옮겼을 뿐"이 아니라 무동작 호출 두 개를 없앤 것이다.

### R4 (정보): 특성화 표는 `opened`를 고정할 뿐, 옛 guard와의 일치를 고정하지 않는다

- `opened`는 특성화 커밋 `8f79bf3a`에서 처음 생겼다. 그 커밋에서는 추적에만 쓰였고, 각 칸 안의 옛 guard가 실제 동작을 정했다.
- 그래서 표가 옛 코드에서 통과한 것은 "`opened`가 기록하는 칸"이 표와 같다는 뜻이다. `opened`가 옛 guard보다 좁으면 표는 그 차이를 보지 못한다. R2가 그 예다.
- 그래서 17칸 모두를 눈으로 맞췄다(3.1절). 다른 차이는 없다.

### R5 (정보): `rpcRecorder`와 `orderBook`의 배치

- `rpcRecorder`는 조정자로, 짝인 `rpcEndpoint`는 `App`에 남았다. `stopRPCArchive`(`app_archive.go:59-70`)는 두 곳을 함께 읽는다. 한 자원의 두 핸들이 두 구조체에 나뉘었다. `rpcEndpoint`를 `initClient`가 읽으므로 옮길 수 없는 것은 맞다.
- `orderBook`은 운영 코드에서 생성(`orderbook.go:50`)과 종료(`orderbook.go:56-61`)만 쓴다. D2를 글자 그대로 적용하면 옮길 대상이다.
- 그래도 남긴 판단은 받아들일 만하다. 조회는 `orderbook.Attach`/`Lookup`(전역 맵)을 거치고, 테스트 5줄(`orderbook_test.go:88-89`, `dex_reorg_test.go:104,106`, `release_order_test.go:179`)이 필드로 서비스를 본다. 실행 중인 서비스를 조정자가 들면 조정자가 "닫을 핸들"을 넘어선다.
- 권고: R1의 결정 기록에 "`orderBook`은 실행 중 서비스라 `App`에 둔다"를 함께 적는다.

### R6 (정보): 두 번째 `Shutdown`은 여전히 일부 자원을 다시 닫는다

- 닫은 뒤 nil로 두는 필드는 `orderBook`, `rpcEndpoint`, `rpcRecorder`, `eraSource` 넷이다. 그래서 두 번째 `Shutdown`에서 `orderbook`, `rpc_archive`, `era_source` 칸만 빠진다.
- 나머지 칸(`storage.Close`, `closeOperations`의 `statsDetach`와 `opsMonitor.Close`, `client.Close` 등)은 두 번째에도 다시 돈다.
- 옛 코드와 같다. 이번 변경의 위험이 아니다. 표 `wantReleaseAgain`이 이 현재 동작을 그대로 고정한다.

---

## 3. 확인한 것

### 3.1 칸별 `opened`와 옛 guard

옛 몸체(`d40188b2:pkg/app/app_shutdown.go:49-143`)와 새 `opened`/`do`(`app_shutdown.go:88-153`)를 맞췄다.

| 칸 | 옛 guard | 새 `opened` | guard 밖에서 하던 일 | 판정 |
| --- | --- | --- | --- | --- |
| `execution_feed` | `executionFeed != nil` | 같음 | 없음 | 같다 |
| `managed_feed` | `managedFeed != nil` | 같음 | 없음 | 같다 |
| `notifications` | `notificationService != nil` | 같음 | 없음. 로그 둘 다 guard 안 | 같다 |
| `api_server` | `apiServer != nil` | 같음 | 없음 | 같다 |
| `rpc_proxy` | `rpcProxy != nil` | 같음 | 없음. 로그 guard 안 | 같다 |
| `contract_verifier` | `contractVerifier != nil` | 같음 | 없음 | 같다 |
| `multichain` | `multichain != nil` | 같음 | 없음 | 같다 |
| `orderbook` | `closeOrderBook` 안 `orderBook != nil` | 같음. 안쪽 guard도 남음 | 없음 | 같다 |
| `operations` | `closeOperations` 안 세 분기 | 세 분기의 합 | 없음. 세 분기 모두 조건부 | 같다(R2) |
| `detach` | 없음(무조건) | `storage != nil` | `Delete(nil)` 두 번 | 관찰 차이 없음(R3) |
| `fetcher` | `fetcher != nil` | 같음 | 없음 | 같다 |
| `eventbus` | `eventBus != nil` | 같음 | 없음 | 같다 |
| `storage` | `storage == nil`이면 반환 | `storage != nil` | 없음. 최종 높이 로그는 guard 뒤 | 같다 |
| `node_feed` | `nodeFeed != nil` | 같음 | 없음 | 같다 |
| `client` | `client != nil` | 같음 | 없음 | 같다 |
| `rpc_archive` | `stopRPCArchive` 안 두 분기 | `rpcEndpoint != nil \|\| rpcRecorder != nil` | 없음 | 같다 |
| `era_source` | `closeEraSource` 안 `eraSource != nil` | 같음. 안쪽 guard도 남음 | 없음 | 같다 |

- 플래그나 두 번째 필드를 보는 guard는 `operations`와 `rpc_archive` 둘이다. 둘 다 `opened`가 분기들의 합과 정확히 같다.
- 여러 guard를 하나로 합쳐 일부만 하던 일을 전부 하게 된 칸은 없다. `operations`와 `rpc_archive`는 `opened`가 칸을 열 뿐이고, 안쪽 분기는 그대로 남았다.
- 인터페이스 필드(`executionFeed`, `notificationService`, `contractVerifier`)는 같은 식을 쓴다. typed-nil의 동작도 그대로다.
- `opened`는 목록을 만들 때가 아니라 그 칸이 돌 직전에 평가된다. 옛 guard도 칸이 돌 때 읽었다. 앞 칸이 뒤 칸의 필드를 바꾸는 경우에도 결과가 같다.
- 리팩터 커밋(`8f79bf3a..2d684a4d`)의 `releaseSteps` 변화는 안쪽 guard 12개를 지운 것뿐이다. 남은 `opened`는 특성화 커밋 그대로다.

### 3.2 오류, 제한 시간, 로그, 조인

- 칸마다 오류를 로그로 남기고 다음 칸으로 간다. 문구는 한 글자도 바뀌지 않았다.
- 컨텍스트는 옛 `runReleaseSteps`처럼 `context.WithTimeout(context.Background(), timeout)` 하나다. 모든 칸이 공유하고 `close`가 끝날 때 `cancel`한다.
- `Shutdown`은 30초(`constants.DefaultShutdownTimeout`), 실패 시작은 10초(`failedStartReleaseTimeout`)다. 그대로다.
- 저장소 칸의 최종 높이 조회는 옛 코드처럼 `context.Background()`를 쓴다.
- `Shutdown`의 앞뒤 로그와 멀티체인 체인 통계는 그대로다. 실패 시작은 옛 코드처럼 로그가 없다.
- 순서가 그대로이므로 조인도 그대로다. 통계 분리(`operations`, 9번)는 저장소(13번)보다 먼저다. 관리형 피드 `Stop`(2번)과 실행 피드 `Stop`(1번)은 저장소보다 먼저다. `fetcher`(11번)는 `eventbus`(12번)보다 먼저다.
- 새 고루틴이나 락은 없다. 조정자는 호출한 고루틴에서 순서대로 닫는다.

### 3.3 필드와 nil 역참조

- `statsDetach`의 사용처는 `operations.go:72,78,82,90-91`(등록과 해제)과 테스트뿐이다. `rpcRecorder`의 사용처는 `app_archive.go:51,64-68`뿐이다. `pkg/app` 밖에는 없다.
- `App.shutdown`은 값 필드다(`app.go:103`). `close`는 포인터 수신자지만 `a.shutdown`은 `*App`을 거쳐 주소를 얻을 수 있다.
- 영값이 동작한다. `trace`가 nil이면 추적하지 않는다. `statsDetach`와 `rpcRecorder`가 nil이면 해당 `opened`가 거짓이 된다.
- 경우별 확인:
  - 테스트의 `App` 리터럴: `shutdown`을 주지 않으면 영값이다. `TestReleaseStepsAreSafeWithNothingOpened`가 빈 `App`에서 실패 시작 정리를 부르고 통과한다.
  - 멀티체인 자식 App: `newChainApp`(`app_multichain.go:206`)이 `releaseTrace` 없는 `StartOptions`로 `newApp`을 부른다. 추적되지 않는다.
  - 가장 이른 실패: `preflightExecution`, `preflightFeeds` 실패는 App을 만들기 전에 반환한다. 그 뒤의 첫 실패(`operations`)는 모든 필드가 nil인 채 정리한다. 표의 `fails at operations`가 빈 기록을 확인한다.
  - `newApp`을 거치지 않은 App: 운영 코드의 다른 리터럴은 `managed_feed.go:81`의 `(&App{config: c}).featureOverrides()` 하나다. 종료를 부르지 않는다.

### 3.4 추적 지점

- `releaseTrace`는 `StartOptions`의 비공개 필드다(`start.go:47-50`). `newApp`이 조정자에 담는다(`app_bootstrap.go:45`). 패키지 변수는 없다. g3 R1의 권고와 같은 방식이다.
- 추적은 `Shutdown` 또는 `closeAfterFailedStart`를 부른 고루틴에서 동기로 불린다.
- `release_order_test.go`의 테스트는 `t.Parallel()`을 부르지 않는다. 테스트마다 자기 `releaseRecorder`를 쓰고, 기록기는 뮤텍스로 보호된다. 병렬로 돌아도 공유 상태가 없다.
- `GOMAXPROCS=1 -race -count=3`에서 `DATA RACE` 0건이었다(`validation-g4.md`).

### 3.5 설계 판단

- 역순 등록을 버린 근거는 타당하다. 계획서 g4 문단 스스로 이 PR을 "두 경로를 한 목록으로 합치는 순수 구조 변경"으로 정했다. 역순은 순서를 바꾸므로 그 조건을 어긴다.
- 역순이 순서를 바꾸는 것도 사실이다. 운영 감시는 맨 먼저 만들어지지만 저장소보다 먼저 닫혀야 한다(`TestOperationsShutdownJoinsStatsBeforeStoreClose`). `client`, `node_feed`, `era_source`는 저장소 뒤에 만들어지지만 저장소 뒤에 닫힌다.
- 고정 칸과 `opened`는 계획의 뜻을 지킨다. 두 경로는 한 함수(`shutdownCoordinator.close`)와 한 목록(`releaseSteps()`)을 쓴다. 두 경로가 다시 갈라지려면 `close`를 다른 목록으로 부르는 코드를 새로 써야 한다.
- 필드 기반 칸을 남긴 이유(테스트가 생성 뒤 필드를 대입함, 닫은 뒤 nil로 두는 필드)도 코드와 맞다.
- 단점도 있다. "만들 때 등록한다"가 아니라 "칸이 필드를 읽는다"이므로, 새 자원을 더하는 사람은 칸을 직접 넣어야 한다. 빠뜨려도 컴파일러가 알려 주지 않는다. 이는 옛 코드와 같은 한계다.
- 조정자의 이름에 비해 하는 일이 작다. 목록 실행, 핸들 둘, 추적 하나다. 목록 자체는 여전히 `App`의 메서드다. D2의 "App은 조립과 순서 조정만"과는 맞는다. 순서 정의가 조립 쪽에 남기 때문이다.
- 메서드 이름 `close`는 내장 함수와 같다. lint는 문제 삼지 않았다. 바꾸지 않아도 된다.

### 3.6 테스트 치환

- 3개 파일 5줄이다. `operations_lifecycle_test.go:57`, `observation_test.go:47,88,89`, `operations_test.go:88`이다. 기대값은 바뀌지 않았다.
- `release_steps_test.go`, `failed_start_test.go`는 바뀌지 않았다.

---

## 4. 남은 일

- R1: README 결정 기록과 계획서 g4 문단에 편차를 적는다. `progress-g4.md` 4절의 `rpc_archive` 항목을 고친다. 문서만 바뀌므로 런타임 재실행은 필요 없다.
- R2: 관측 전용 실패 시작 경우를 `TestFailedStartReleaseOrder`에 더할지 정한다. 추천은 더하는 것이다. 설정은 `database.driver: postgres`와 `max_conns: 4`를 요구한다(`operations.go:25`). 열 수 없는 DSN이면 서버 없이도 저장소 단계에서 실패할 것으로 본다. 다만 이 경로를 실제로 돌려 보지는 않았다(확인 안 됨).
- 둘 다 머지를 막지 않는다.
