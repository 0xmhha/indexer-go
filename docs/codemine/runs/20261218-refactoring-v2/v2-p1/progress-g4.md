# V2-P1-g4 진행 기록: 종료 조정자(shutdownCoordinator)

## 1. 결론

- 선행 조건을 확인했다. P0-6(#273)이 이미 두 종료 경로를 한 목록 `releaseSteps`로 합쳐 두었다. 닫는 대상과 순서가 같다. 그래서 작업을 진행했다.
- 먼저 종료 순서 기록 테스트를 썼다. 모드별 정상 종료 9가지와 실패 시작 11가지를 고정했다. 이 커밋은 옛 코드에서 통과한다.
- 리팩터는 종료 코드를 `shutdownCoordinator` 타입으로 모았다. `Shutdown`과 `closeAfterFailedStart`는 같은 `a.shutdown.close(a.releaseSteps(), ...)`를 부른다.
- 닫는 함수 목록은 등록 순서의 역순이 아니다. 현재 종료 계약의 순서를 그대로 둔다(4절).
- D2에 따라 종료만 쓰는 필드 2개를 조정자로 옮겼다. `statsDetach`, `rpcRecorder`다. 테스트 치환은 3개 파일 5줄이다.
- `appRuntime.Stop`은 바꾸지 않았다. 종료가 그것을 필요로 하지 않는다.
- 변이 4건을 넣었다. 모두 테스트가 실패했다. 매번 되돌렸다.

## 2. 브랜치와 커밋

- 브랜치: `refactor/shutdown-closers`. 기준은 `origin/main` d40188b2(#322)다.
- 커밋 셋이다. 푸시하지 않았다.
  - `test: pin release order after shutdown and failed start`
  - `refactor: close app resources through a shutdown coordinator`
  - `docs: record v2-p1-g4 progress`
- 첫 커밋은 옛 코드에 관찰 지점만 더한다. 옛 코드에서 Pebble과 PostgreSQL 모두 통과한다.

---

## 3. 선행 조건 확인(0단계)

main d40188b2의 `pkg/app/app_shutdown.go`를 읽었다. 두 경로는 같은 함수 `runReleaseSteps`로 같은 `releaseSteps()`를 실행한다.

| 항목 | `Shutdown` | `closeAfterFailedStart` |
| --- | --- | --- |
| 실행 함수 | `runReleaseSteps(DefaultShutdownTimeout)` | `runReleaseSteps(failedStartReleaseTimeout)` |
| 닫는 대상 | 17단계 | 같은 17단계 |
| 순서 | 아래 목록 | 같다 |
| 제한 시간 | 30초 | 10초 |
| 앞뒤 로그 | `Shutting down...`, 멀티체인 체인 통계, `Application stopped` | 없다 |
| 호출처 | `Start`(`runUntilDone`), `chainIndexer.Close`, `determinism.go` | `newApp`의 defer, `newChainIndexer`의 체인 id 실패, `newChainApp`의 통계 연결 실패 |

17단계 순서는 다음과 같다.

1. `execution_feed` 2. `managed_feed` 3. `notifications` 4. `api_server` 5. `rpc_proxy` 6. `contract_verifier` 7. `multichain` 8. `orderbook` 9. `operations` 10. `detach` 11. `fetcher` 12. `eventbus` 13. `storage` 14. `node_feed` 15. `client` 16. `rpc_archive` 17. `era_source`

- 계획서가 적은 옛 차이(실패 시작이 알림, API, RPC 프록시, 검증기, 멀티체인을 닫지 않음)는 P0-6 커밋 `fix: release app resources in shutdown order after a failed start`가 없앴다. #273으로 머지됐다.
- 다른 점은 제한 시간과 앞뒤 로그뿐이다. 닫는 대상과 순서는 같다. 그래서 "생길 수 없는 구성 요소" 논증도 필요 없었다.

---

## 4. closers 목록의 설계

### 무엇을 바꿨나

- `shutdownCoordinator`(`app_shutdown.go`)를 더했다. `App.shutdown` 필드로 값을 가진다.
- 조정자는 `close(steps, timeout)` 하나로 목록을 실행한다. 제한 시간 컨텍스트를 만들고 순서대로 돈다.
- `releaseStep`에 `opened func() bool`을 더했다. 구성 요소가 만들어졌는지 답한다. 만들어지지 않은 닫는 함수는 건너뛴다.
- 그래서 각 닫는 함수 안의 nil 검사 12곳을 지웠다. 검사는 `opened` 한 곳에만 있다.
- 실패 시작은 만들어진 것만 닫는다. 이것이 "만들 때 등록한다"의 이 코드에서의 뜻이다.

### 역순 등록을 쓰지 않은 이유

현재 계약의 순서가 생성 순서의 역순과 다르다. 색인 프로세스의 생성 순서는 `operations`, `rpc_archive`, `storage`, `event_bus`, `notifications`, `client`, `fetcher`(피드, 노드 피드, era 포함), `order_book`, `records`/`attach_progress`, `api_server`(RPC 프록시, 검증기)다. 역순이면 다음이 깨진다.

- `operations`가 맨 마지막에 닫힌다. 계약은 저장소를 닫기 전에 통계 표본 수집을 떼야 한다(`TestOperationsShutdownJoinsStatsBeforeStoreClose`).
- `client`, `node_feed`, `era_source`가 저장소보다 먼저 닫힌다. 계약은 저장소 뒤에 닫는다.
- `rpc_archive`는 저장소보다 먼저 만들어진다(`app_bootstrap_steps.go:119-120`). 그래서 역순이어도 저장소 뒤에 닫히고, 이 칸은 깨지지 않는다(리뷰 R1).
- 알림 서비스가 API 서버보다 뒤에 닫힌다. 계약은 알림이 먼저다.
- RPC 프록시와 검증기의 순서가 뒤바뀐다.

그래서 목록은 계약 순서의 고정 칸으로 남는다. 칸 이름과 순서는 `releaseSteps()`가 정한다. 등록은 그 칸의 구성 요소가 만들어지는 것이다.

### 필드 기반 칸을 남긴 이유

- `TestReleaseStepsOrderMatchesShutdownContract`는 빈 `App`에서 17칸 전부를 기대한다. 칸이 등록될 때만 생기면 이 테스트를 바꿔야 한다.
- 여러 테스트가 `App` 리터럴에 필드를 넣고 `Shutdown`을 부른다. `TestOperationsShutdownJoinsStatsBeforeStoreClose`(`storage`, `opsMonitor`), `TestExecutionAppSelectsOnlyExecutionServiceAndStopsIt`(`executionFeed`), `mixed_pool_measure_test.go:277`(`apiServer`를 생성 뒤에 대입)이다. 생성 함수에서만 등록하면 이들은 아무것도 닫지 않는다.
- 생성 뒤 지우는 필드가 있다. `closeEraSource`, `closeOrderBook`, `stopRPCArchive`는 닫은 뒤 nil로 둔다. 필드를 읽는 칸이라 두 번째 `Shutdown`에서 다시 닫지 않는다.

### 그대로 지킨 것

- 멱등성: 두 번째 `Shutdown`은 지금처럼 목록 전체를 다시 돈다. 닫은 뒤 nil로 두는 세 칸(`rpc_archive`, `era_source`, `orderbook`)만 빠진다. 새 테스트가 이를 확인한다.
- 오류 처리: 지금처럼 칸마다 로그를 남기고 계속한다. 모아서 반환하지 않는다.
- 조인: 통계 분리가 저장소 닫기보다 먼저다. 관리형 피드의 `Stop`이 DB 닫기보다 먼저다. 칸 순서가 그대로라 그대로다.
- `Shutdown`의 로그 문구와 30초, 실패 시작의 10초.

---

## 5. 고정한 순서

`release_order_test.go`가 고정한다. 관찰 지점은 `StartOptions`의 비공개 필드 `releaseTrace`다. g3 R1과 같은 방식이다. 패키지 변수는 없다. 실행된 닫는 함수만 기록한다.

### 정상 시작 뒤 Shutdown

| 모드 | 순서 |
| --- | --- |
| ingest(API 꺼짐) | detach, fetcher, eventbus, storage, client |
| all + API + 알림 + 검증기 | notifications, api_server, rpc_proxy, contract_verifier, detach, fetcher, eventbus, storage, client |
| RPC 녹화 + 운영 감시 | operations, detach, fetcher, eventbus, storage, client, rpc_archive |
| era 아카이브 | detach, fetcher, eventbus, storage, client, era_source |
| 오더북 | orderbook, detach, fetcher, eventbus, storage, client |
| 멀티체인(API 켜짐) | api_server, multichain |
| 관리형 피드 | managed_feed, detach, fetcher, eventbus, storage, client |
| API 프로세스(PostgreSQL) | detach, eventbus, storage, client |
| 실행 피드(PostgreSQL) | execution_feed, detach, fetcher, eventbus, storage, client |

- 각 경우 두 번째 `Shutdown`도 확인한다. 기대값은 첫 순서에서 `rpc_archive`, `era_source`, `orderbook`을 뺀 것이다.

### 실패 시작

| 실패 지점 | 닫는 순서 |
| --- | --- |
| operations | 없음 |
| storage | 없음 |
| storage(운영 감시와 녹화 뒤) | operations, rpc_archive |
| storage(관측만 켬, 닫힌 루프백 PostgreSQL 포트) | operations |
| client(알림 켜짐) | notifications, detach, eventbus, storage |
| fetcher(없는 era 디렉터리) | detach, fetcher, eventbus, storage, client |
| API 서버(포트 0) | rpc_proxy, detach, fetcher, eventbus, storage, client |
| multichain(체인 id 중복) | 없음 |
| 멀티체인 API 서버(포트 0) | multichain |
| 관리형 피드(없는 키 파일) | detach, eventbus, storage, client |
| API 프로세스 client(PostgreSQL) | detach, eventbus, storage |

- 모든 경우에 기록이 계약 순서의 부분열인지도 확인한다(`requireContractOrder`).

---

## 6. 옮긴 필드와 남긴 필드

### 옮긴 것

| 이전 | 이후 | 이유 |
| --- | --- | --- |
| `App.statsDetach` | `shutdownCoordinator.statsDetach` | 운영 코드에서 쓰는 곳은 등록(`attachPostgresStats`)과 해제(`closeOperations`)뿐이다 |
| `App.rpcRecorder` | `shutdownCoordinator.rpcRecorder` | 쓰는 곳은 등록(`startRPCArchive`)과 해제(`stopRPCArchive`)뿐이다 |
| 첫 커밋의 `App.releaseTrace` | `shutdownCoordinator.trace` | 종료 관찰 지점이다 |

### 남긴 것

| 필드 | 남긴 이유 |
| --- | --- |
| `orderBook` | 운영 코드는 종료에서만 읽지만, 실행 중인 서비스 핸들이다. 테스트가 이 필드로 오더북을 조회한다(`orderbook_test.go`, `dex_reorg_test.go`). 조정자를 조회 서비스의 주인으로 만들지 않았다 |
| `eraSource` | `declared.go`가 읽는다 |
| `rpcEndpoint` | `initClient`가 읽는다 |
| `nodeFeed` | `initFetcher`의 기능 의존성, `node_state.go`가 읽는다 |
| `rpcProxy`, `contractVerifier` | `app_api.go`가 API 설정에 넘긴다 |
| `opsMonitor`, `observation`, `ownObservation` | `Run`이 감시 고루틴을 띄울 때 읽는다 |
| `executionFeed`, `managedFeed`, `multichain`, `apiServer`, `notificationService`, `fetcher`, `eventBus`, `storage`, `client` | 실행, API, 런타임 선택이 쓴다 |

---

## 7. 테스트 참조 치환

3개 파일, 5줄이다. 기댓값은 바꾸지 않았다.

| 파일 | 이전 | 이후 |
| --- | --- | --- |
| `operations_lifecycle_test.go` | `statsDetach: m.AttachPostgresStats(s)` | `shutdown: shutdownCoordinator{statsDetach: m.AttachPostgresStats(s)}` |
| `observation_test.go` | `statsDetach: detach` | `shutdown: shutdownCoordinator{statsDetach: detach}` |
| `observation_test.go`(2줄) | `one.statsDetach`, `two.statsDetach` | `one.shutdown.statsDetach`, `two.shutdown.statsDetach` |
| `operations_test.go` | `a.statsDetach != nil` | `a.shutdown.statsDetach != nil` |

- `release_steps_test.go`, `managed_feed_test.go`, `failed_start_test.go`, `app_runtime_test.go`는 한 글자도 바뀌지 않았다.

---

## 8. appRuntime.Stop

- 바꾸지 않았다. 종료 목록은 매니저와 fetcher를 칸(`multichain`, `fetcher`)으로 닫는다. runtime의 `Stop`을 부를 자리가 없다.
- 그래서 `TestRuntimeStopSemantics`도 그대로다.

---

## 9. 변이 검사

`app_shutdown.go`를 바꾸고 관련 테스트를 돌렸다. 매번 되돌리고 `cmp`로 원본과 같은지 확인했다.

| 변이 | 실패한 테스트 |
| --- | --- |
| M1: 이웃 칸 `fetcher` ↔ `eventbus` | `TestReleaseStepsOrderMatchesShutdownContract`, `TestShutdownReleaseOrderByMode` 6건, `TestFailedStartReleaseOrder` 2건 |
| M2: 이웃 칸 `notifications` ↔ `api_server` | `TestReleaseStepsOrderMatchesShutdownContract`, `TestShutdownReleaseOrderByMode/all_with_api...` |
| M3: 실패 시작에서만 `storage` 칸을 뺀다 | `TestFailedStartReleaseOrder` 4건, `TestFailedStartReleasesRPCProxy` |
| M4: 실패 시작에서만 `rpc_proxy` 칸을 뺀다 | `TestFailedStartReleaseOrder/fails_at_api_server`, `TestFailedStartReleasesRPCProxy` |

---

## 10. 게이트

| 항목 | 결과 |
| --- | --- |
| `go build ./...`, `go vet ./...` | 통과 |
| `GOTOOLCHAIN=go1.26.8 make lint` | 0 issues |
| `go test -count=1 ./pkg/app/`, 바꾸기 전(첫 커밋 상태) | ok, 316.9초 |
| `go test -count=1 ./pkg/app/`, 바꾼 뒤 | ok, 322.7초 |
| `scripts/test-postgres.sh ./pkg/app -v -run 'Shutdown\|Release\|Role\|ManagedFeed\|Execution\|MultiChain\|Bootstrap\|Priority\|Runtime\|API'`, 바꾼 뒤 | ok, 200.2초. 최상위 PASS 103건, SKIP 2건, FAIL 0건. 하위 포함 PASS 228건 |
| 새 테스트만 PostgreSQL, 첫 커밋 상태 | ok. `api`, `execution_feed`, `TestFailedStartReleasesAPIProcess` 포함 모두 통과 |
| `GOMAXPROCS=1 go test -race -count=200`(아래 세 묶음) | 모두 ok, `DATA RACE` 0건 |
| 기본 GOMAXPROCS `go test -race -count=200`(같은 세 묶음) | 모두 ok, `DATA RACE` 0건 |
| `make check-ast` | 154개 패키지, 새 위반 0건, 사라진 기준선 0건 |
| `go test ./pkg/chains -run TestChainIdentifierLimits` | ok |

race 묶음과 결과다.

| 묶음 | 대상 | CPU1 | 기본 |
| --- | --- | --- | --- |
| A | 기존 빠른 종료 테스트 8개: `TestReleaseStepsOrderMatchesShutdownContract`, `TestReleaseStepsAreSafeWithNothingOpened`, `TestOperationsShutdownJoinsStatsBeforeStoreClose`, `TestExecutionAppSelectsOnlyExecutionServiceAndStopsIt`, `TestFailedStartReleasesRPCProxy`, `TestObservationAppSharesCapacitySamplerAndChildClose`, `TestObservationAppAssemblyAndNeverRunClose`, `TestRuntimeStopSemantics` | PASS 2400건(하위 포함), 43초 | PASS 2400건, 21초 |
| B | `TestShutdownReleaseOrderByMode`의 하위 6개(관리형 피드, api, 실행 피드 제외) | PASS 1400건, 89초 | PASS 1400건, 83초 |
| C | `TestFailedStartReleaseOrder`의 하위 9개 전부 | PASS 2000건, 183초 | PASS 2000건, 239초 |

- 뺀 것: `TestShutdownReleaseOrderByMode/managed_feed`(2.1초), `TestManagedFeedAppShutdownJoinsBeforeDBClose`(race 약 4초), `/api`와 `/execution_feed`, `TestFailedStartReleasesAPIProcess`, `TestObservationAppMultiChainOwnedPostgresShutdown`(PostgreSQL 필요). 전체 실행과 PostgreSQL 실행에서 한 번씩 돌았다.
- 새 동시성 코드는 없다. 조정자는 호출한 고루틴에서 순서대로 닫는다.
- 바꾸기 전 전체 실행은 첫 커밋 내용으로 시작했다. 실행 중에 리팩터 편집을 시작했지만, 테스트 바이너리는 그 전에 컴파일됐다. 중간 상태는 컴파일되지 않으므로 통과 결과는 첫 커밋 상태의 것이다.
- 커밋 전에 추가한 줄에서 `/Users/`, `/home/`, `/var/folders`, `/private/tmp`, `.local`, 호스트 이름을 찾았다. 0건이다. `betterleaks git . --pre-commit --staged`도 커밋마다 0건이다.

## 11. 확인하지 않은 것

- `node_feed` 칸이 열린 모드는 고정하지 않았다. 노드 피드 소켓 상대가 필요하다. 칸의 코드는 nil 검사를 `opened`로 옮긴 것뿐이다.
- 멀티체인 자식 App의 종료 순서는 기록하지 않았다. 자식은 관찰 지점을 받지 않는다. 기존 `TestObservationAppMultiChainOwnedPostgresShutdown`이 PostgreSQL에서 자식 종료를 확인한다.
- 실행 피드의 실패 시작은 고정하지 않았다.
- 실제 노드와 운영 설정으로는 돌리지 않았다.

---

## 12. 리뷰 후속

### R1. 고정 칸 결정 기록

- README 결정 기록에 `2026-12-21 V2-P1-g4` 한 줄을 더했다. 계획서 g4 문단 끝에 이 결정을 가리키는 문장을 붙였다.
- 4절의 "역순이면 깨지는 것" 목록에서 `rpc_archive`를 뺐다. 이 칸은 저장소보다 먼저 만들어져 역순이어도 계약과 같다.

### R2. 관측만 켠 실패 시작

- `TestFailedStartReleaseOrder`에 `fails at storage with observation only`를 더했다. 기대값은 `[operations]`다.
- 설정은 `appObservationConfig()`에 아무도 듣지 않는 루프백 포트의 PostgreSQL DSN을 준다. 저장소 열기가 실패하고, `operations` 칸은 `ownObservation` 항만으로 열린다.
- RED: `operations` 칸의 `opened`에서 `ownObservation` 항을 지운 변이(X5)에서 새 경우만 실패했다. 기대 `[operations]`, 실제 `nil`이다.
- GREEN: 변이를 되돌리고 `git diff --quiet`로 원본과 같음을 확인했다. 실제 코드에서 11개 경우가 모두 통과한다.
- 이 커밋은 테스트만 바꾼다. 운영 코드는 바뀌지 않았다.

| 항목 | 결과 |
| --- | --- |
| `go build ./...`, `go vet ./...` | 통과 |
| `GOTOOLCHAIN=go1.26.8 make lint` | 0 issues |
| `go test -count=1 ./pkg/app -run 'Shutdown\|Release\|FailedStart\|Operations\|Observation'` | ok, 9.2초. 최상위 PASS 13건, SKIP 3건(PostgreSQL 전용), FAIL 0건 |
| `go test -count=1 -short ./pkg/app/` | ok, 195.5초 |
| 새 경우 `GOMAXPROCS=1 go test -race -count=200` | ok, PASS 200건, `DATA RACE` 0건 |
| 새 경우 기본 GOMAXPROCS `go test -race -count=200` | ok, PASS 200건, `DATA RACE` 0건 |
| `python3 scripts/check_docs.py` | 0 errors(파일 4개, 상대 링크 126개) |
| 추가한 줄의 유출 검색, `betterleaks --staged` | 0건 |

