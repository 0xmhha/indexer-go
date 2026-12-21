# V2-P1 마감 검증

## 1. 결론

- Phase 1은 검증서 §3 Phase 1 행의 항목을 모두 충족한다고 판정한다. 미충족은 0건이다.
- 확인하지 못한 것이 있다. 5절에 이유와 함께 적었다. 어느 것도 Phase 1 완료 조건을 깨지 않는다.
- 낮은 위험의 발견이 있다. `App`에 모듈로 뺄 수 있는 필드 묶음이 남았다(4절). `go.sum` 변화(6절 F1)는 오케스트레이터가 모듈 그래프로 확인해 해소했다.

---

## 2. 기준

- 기준 main은 `edf9d9df`(#325)다. 브랜치 `docs/v2-p1-closing-validation`을 여기서 만들었다.
- 로컬 Go는 `go1.26.12 darwin/arm64`다. lint는 `GOTOOLCHAIN=go1.26.8`로 돌렸다.
- 이 PR은 문서만 바꾼다. 운영 코드와 테스트는 고치지 않았다.
- 네트워크는 쓰지 않았다. Go 모듈은 로컬 캐시에 있던 것을 썼다.
- P2와 P3A의 변경은 범위 밖이다. Phase 1 기준을 깨는지만 봤다.

---

## 3. 마감 게이트 실행 결과

명령은 저장소 루트에서 순서대로 한 번씩 돌렸다. 시간은 벽시계 초다.

| 명령 | 종료 코드 | 시간 | 결과 |
| --- | --- | --- | --- |
| `go build ./... && go vet ./...` | 0 | 18초 | 출력 없음 |
| `GOTOOLCHAIN=go1.26.8 make lint` | 0 | 14초 | `0 issues.` |
| `make test-ci-short` | 0 | 310초 | 패키지 `ok` 127개, `FAIL` 0개, 테스트 파일 없음 45개 |
| `make test-ci-postgres-short` | 0 | 13초 | 이름 붙은 통과 11건, Skip 0건, 실패 0건 |
| `make test-examples` | 0 | 16초 | `examples/chainprofile`, `examples/receipts` 모두 `ok` |
| `make build-all` | 0 | 4초 | `indexer`, `indexer-arc`, `indexer-stablenet` 생성 |
| `make check-ast` | 0 | 3초 | 스크립트 테스트 OK, `154 packages, 75 in a context, 674 import edges: 0 new violations, 0 baseline entries gone` |
| `grep -nE 'go-redis\|kafka-go\|gqlgen' go.mod go.sum` | 1 | 0초 | 0줄 (grep은 일치가 없을 때 1로 끝난다) |

- `make test-ci-short`는 루트, `execwire`, `x/stablenet/executor`, `x/stablenet/nativecfg` 네 모듈을 모두 돈다. `-v`를 쓰지 않아 테스트 단위의 통과·Skip 수는 세지 않았다. 패키지 단위 수만 적는다.
- 같은 로그에서 `pkg/app` 232초, `pkg/storage` 66초, `pkg/chains`, `internal/config`, `internal/multichain`, `cmd/cli`, `pkg/api`가 `ok`다.
- `make test-ci-postgres-short`는 `scripts/test-postgres.sh`를 부른다. 먼저 스크립트를 읽었다. 이름과 라벨을 붙인 컨테이너와 볼륨을 만들고, 끝날 때 둘 다 지운다. `fsync=on`이다.
- 실행 뒤 `docker ps -a --filter name=indexer-test-postgres`와 `docker volume ls --filter label=com.0xmhha.indexer.test=postgres`가 모두 비어 있었다. 남은 컨테이너와 볼륨은 없다.
- `make check-ast`의 규칙은 `--list`로 확인했다. `import-cycles`와 `context-dag`가 구현됐고, `no-background-context`와 `no-sql-concatenation`은 미구현이다. 둘은 각각 요청 컨텍스트 변경과 저장소 쿼리 작업에 딸린 항목이라 Phase 1 범위가 아니다.
- 스냅샷 계열을 `-update` 없이 따로 돌렸다.
  - `go test -count=1 -v ./pkg/app -run '^(TestSchemaSnapshot|TestSchemaSnapshotFullOptions|TestMethodsStayServed|TestFrontendDocuments)$'`
  - 네 개 모두 `PASS`, `ok`, 0.8초다.

---

## 4. 검증서 §3 Phase 1 행

판정은 충족, 미충족, 미확인 셋이다.

### 4.1 선행 Characterization / RED 조건

| 항목 | 판정 | 증거 |
| --- | --- | --- |
| 기존 `pkg/app` E2E, `cmd/cli` 도움말·종료 코드, `config` strict YAML, `astgraph` 기준선이 GREEN이다 | 충족 | 3절의 `make test-ci-short`에서 `pkg/app`, `cmd/cli`, `internal/config`가 `ok`다. 기준선은 `make check-ast`가 `0 baseline entries gone`으로 읽는다 |
| `go.mod`에 `go-redis`, `kafka-go`, `gqlgen`이 없다 | 충족 | 3절의 grep 0줄. `go.mod`와 `go.sum`을 가진 모든 모듈에서 `grep -rnE ... --include=go.mod --include=go.sum .`도 0줄이다 |

### 4.2 GREEN 수용 기준

| 항목 | 판정 | 증거 |
| --- | --- | --- |
| 데드코드 제거 뒤 `go build ./...`, `make build-all`, `make test-examples`가 통과한다 | 충족 | 3절. `internal/eventbus/`, `pkg/api/health.go`, `pkg/api/graphql/schema.graphql`, `tools/tools.go`, `pkg/api/jsonrpc/pending_pool.go`가 모두 없다. #278은 34개 파일에서 9,197줄을 지웠다(`git show --stat b9eba47`) |
| 다섯 실행 토폴로지가 독립 단위 테스트가 가능한 경계로 갈렸다 | 충족 | 아래 표 |
| 정상 종료와 `closeAfterFailedStart`가 `ShutdownCoordinator` 하나를 쓴다 | 충족 | `pkg/app/app_shutdown.go:157-185`. `Shutdown`은 `a.shutdown.close(a.releaseSteps(), constants.DefaultShutdownTimeout)`를, `closeAfterFailedStart`는 `a.shutdown.close(a.releaseSteps(), failedStartReleaseTimeout)`를 부른다. 같은 `releaseSteps()` 칸 17개와 `opened` 검사를 쓴다. 순서·누수 검증은 `validation-g4.md` 2·3절(종료 순서 표 테스트, 변이 시험 X1~X6)과 `progress-g4.md`의 `-race -count=200` 두 번(PASS 200건, `DATA RACE` 0건) |
| `app.validateConfig` 중복 검증이 없다 | 충족 | `pkg/app/app_bootstrap.go:531-540`. 남은 것은 `databases(cfg)`와 `Database.ReadOnly` 거절뿐이다. `Config.Validate`가 하던 필수값 검사는 거기에 한 번만 있다 |
| `ChainConfig` 이중 정의가 없다 | 충족 | `internal/config/multichain.go:36`이 정본이다. `internal/multichain/config.go:14`는 `type ChainConfig = config.ChainConfig` 별칭이다. `internal/constants/chain.go:31`에 이름이 같은 다른 타입이 있다. 4.4절의 D3 항목을 본다 |
| `gqlgen` 제거와 함께 `Makefile`, `tools/tools.go`, `go.mod`/`go.sum`, `CLAUDE.md`를 정리했다. 깨진 Make 타깃이 없다 | 충족 | `tools/tools.go` 없음. `Makefile`에 `generate`, `tools` 타깃 없음(`.PHONY` 1행에도 없다). `CLAUDE.md`, `docs/ARCHITECTURE.md`에서 `gqlgen`, `schema.graphql` 0건. `make build-all`, `make check-ast`, `make lint`, `make test-examples`가 모두 돈다 |
| `check_ast_boundaries.py` 0 위반 | 충족 | 3절. `0 new violations` |
| 기존 E2E, Golden, Snapshot 100% 통과 | 충족 | 3절의 `pkg/app` `ok`와 스냅샷 네 개 `PASS`. 기댓값 파일도 안 바뀌었다. #278~#325 열 개 커밋에서 `pkg/app/testdata/`와 `porttest`의 변경은 0건이다(`git show --stat <커밋> -- pkg/app/testdata pkg/core/port/porttest`). 바뀐 기댓값 파일은 `chain-identifiers.txt` 하나다(#308, 한도 `cmd/indexer 3→4`와 줄 순서). 식별자 정규식을 넓힌 결과이고 plan이 허용한 갱신이다 |
| 파일·함수 줄 수는 게이트가 아니다 | 해당 없음 | 검사하지 않았다. 참고로 `pkg/app/app.go`는 109줄이다(`wc -l`) |

다섯 토폴로지의 경계와 독립 테스트다.

| 토폴로지 | 타입 | 독립 테스트 |
| --- | --- | --- |
| IngestRuntime | `ingestRuntime` (`pkg/app/app_run.go:104`) | `pkg/app/app_runtime_test.go` |
| APINodeRuntime | `apiNodeRuntime` (`pkg/app/role.go:93`) | `pkg/app/app_runtime_test.go`, `run_priority_test.go` |
| MultiChainSupervisor | `multiChainSupervisor` (`pkg/app/app_multichain.go:28`) | `pkg/app/multichain_supervisor_test.go` |
| ManagedFeedAssembler | `managedFeedAssembler` (`pkg/app/managed_feed_assembler.go:42`) | `pkg/app/managed_feed_assembler_test.go` |
| ShutdownCoordinator | `shutdownCoordinator` (`pkg/app/app_shutdown.go:20`) | `pkg/app/release_order_test.go`, `release_steps_test.go` |

- 부트스트랩은 `bootstrapStep` 목록(`pkg/app/app_bootstrap_steps.go:48`)으로 돈다. 우선순위 표 테스트는 `run_priority_test.go`다.

### 4.3 필수 검증 명령

| 명령 | 판정 |
| --- | --- |
| `go build ./... && go vet ./...` | 충족 (3절) |
| `GOTOOLCHAIN=go1.26.8 make lint` | 충족 (3절) |
| `make test-ci-short && make test-ci-postgres-short && make test-examples` | 충족 (3절) |

### 4.4 결정 D1~D4를 코드로 확인

| 결정 | 판정 | 증거 |
| --- | --- | --- |
| D1. Redis·Kafka 설정 키를 받고 내용을 버리며 `UnsupportedSettings`로 경고한다 | 충족 | `internal/config/validate.go:271-275`가 `eventbus.redis`, `eventbus.kafka` 섹션이 있으면 "ignored ... remove the section" 경고를 낸다. `CLAUDE.md` 설정 절이 같은 내용을 적는다. 세부 테스트는 `validation-c.md` |
| D2. `App`은 조립과 순서 조정만 맡는다 | 대체로 충족 | 5절의 필드 목록. `orderBook`은 g4 결정대로 남겼다. 모듈로 뺄 수 있는 묶음이 둘 있다 |
| D3. 정본은 `internal/config.ChainConfig` 하나이고 JSON 태그가 없다 | 충족 | `internal/config/multichain.go`에서 `json:` 태그는 0개다(`grep -c 'json:'`). API는 `pkg/api/chains.go:283`의 `chainResponse`와 `chainResponseOf`(`:300`)로 내보낼 필드만 옮긴다. 별칭 `multichain.ChainConfig`는 같은 타입이다 |
| D4. 빠진 설정 오류 타입이 있고 CLI가 안내를 붙인다 | 충족 | `internal/config/errors.go:20`의 `MissingSettingError{Keys []string}`. `cmd/cli/commands.go:132-155`의 `missingHint`가 `errors.As`로 받아 `cmd/flags`의 `Lookup`에서 플래그 이름과 환경 변수를 찾아 안내를 쓴다. `pkg/app`에는 `--rpc` 안내 문구가 없다 |

- D3의 "`ChainConfig`가 하나"에는 예외가 있다. `internal/constants/chain.go:31`의 `constants.ChainConfig`(YAML 태그, StableOne 기본값)는 별개 타입이다. 저장소 안에서 `internal/constants` 밖의 사용처는 0건이다(`grep`). Phase 1이 말한 이중 정의(`config`와 `multichain`)와는 다른 것이다. 6절 F2에 적었다.

---

## 5. `App` 필드 목록

`pkg/app/app.go:42`. 필드 34개다. 역할 한 줄과 판단을 적는다.

| 필드 | 역할 | 판단 |
| --- | --- | --- |
| `executionFeed` | 실행 모드 피드 서비스 | 조립 대상 |
| `config` | 설정 | 조립 |
| `logger` | 로거 | 조립 |
| `client` | 노드 RPC 클라이언트 | 조립 대상 |
| `profile`, `profileSrc`, `profileErr` | 선택된 체인 프로필, 프로필 소스, 감지 실패 오류 | 조립 대상 |
| `features` | 켜진 feature 파이프라인 | 조립 대상 |
| `storage` | 저장소 | 조립 대상 |
| `eventBus` | 이벤트 버스 | 조립 대상 |
| `fetcher` | 수집기 | 조립 대상 |
| `apiServer` | API 서버 | 조립 대상 |
| `rpcProxy` | 노드 호출 프록시 | 조립 대상 |
| `rpcEndpoint`, `rpcReplay` | RPC 기록·재생 로컬 엔드포인트와 서버 | 소스 자원. 사용처는 `app_archive.go`, 부트스트랩, 종료뿐이다 |
| `eraSource` | era1 아카이브 소스 | 소스 자원 |
| `nodeFeed` | 노드 피드 소스 | 소스 자원 |
| `managedFeed` | 관리형 피드 | 조립 대상 |
| `multichain` | 멀티체인 감독자(`*multiChainSupervisor`) | g1에서 추출한 모듈의 핸들 |
| `notificationService` | 알림 서비스 | 조립 대상 |
| `contractVerifier` | 컨트랙트 검증기 | 조립 대상 |
| `apiNode` | API 프로세스의 변경 스트림 중계(`*apiNodeRuntime`) | g3에서 추출한 모듈의 핸들 |
| `orderBook` | DEX 호가창 서비스 | 실행 중인 서비스 핸들이라 `App`에 남긴다(g4 결정) |
| `opsMonitor` | 용량 감시자 | 운영 감시 묶음 |
| `observation`, `ownObservation` | 관측 런타임과 소유 여부 | 운영 감시 묶음 |
| `rawObserver` | raw 창 사용량 수신 함수 | 운영 감시 묶음 |
| `haltMu`, `haltRun` | 정지 신호 잠금과 취소 함수 | 운영 감시 묶음 |
| `enableGapMode`, `forceAdapterType` | 시작 옵션 | 조립 입력 |
| `checkChain` | 바이너리가 지원하지 않는 체인 거절 함수 | 조립 입력 |
| `bootstrapTrace` | 부트스트랩 단계 이름 기록 함수(시험용) | 조립 보조 |
| `shutdown` | `shutdownCoordinator`(종료 때만 쓰는 핸들, 트레이스) | g4에서 추출한 모듈 |

모듈로 뺄 수 있는 후보다. 둘 다 D2의 g1~g4 범위 밖이라 위반은 아니다.

- **운영 감시 묶음** (`opsMonitor`, `observation`, `ownObservation`, `rawObserver`, `haltMu`, `haltRun`, 그리고 `shutdown.statsDetach`)이다.
  - 사용처가 `operations.go`, `app_run.go`, `app_multichain.go`, `app_bootstrap.go`, `app_shutdown.go`에 흩어져 있다.
  - 필드 여섯 개와 `closeOperations`, 정지 신호 처리가 한 책임이다. 다음 분해 후보로 가장 분명하다.
- **소스 자원 묶음** (`rpcEndpoint`, `rpcReplay`, `eraSource`, `nodeFeed`)이다.
  - 닫을 때와 시작할 때만 쓰는 핸들이라 `App`의 필드보다 소스 어셈블러에 있는 편이 맞다. 우선순위는 낮다.
- `profile`, `profileSrc`, `profileErr`는 부트스트랩이 채우고 `managed_feed_assembler.go`가 읽는다. 지금 위치로 충분하다.

---

## 6. 발견과 후속

| ID | 위험 | 내용 | 제안 |
| --- | --- | --- | --- |
| F1 | 낮음 | #278의 `go.sum`이 `allegro/bigcache`(`h1`과 `/go.mod`)를 새로 담았다. `go.mod`에는 `golang.org/x/net v0.44.0 // indirect`가 새로 생겼고, `golang.org/x/crypto`는 v0.37.0에서 v0.42.0으로, `mattn/go-colorable`은 v0.1.14에서 v0.1.13으로 바뀌었다(`git show b9eba47 -- go.mod go.sum`). 최상위 새 모듈은 없고 `go mod tidy`가 모듈 그래프를 다시 고른 결과다. `x/crypto`는 `validation-ab.md`가 근거를 적었다. `go-colorable`과 `bigcache`는 기록이 없다 | 해소(오케스트레이터 확인, 아래). 체크리스트 두 항목을 체크했다 |
| F2 | 낮음 | `internal/constants/chain.go`의 `ChainConfig`, `DefaultChainConfig`는 쓰는 곳이 없다 | 별도 정리 PR에서 지운다. Phase 1 완료 조건은 아니다 |
| F3 | 낮음 | `execwire`에서 `x/`로 가는 import를 Go 테스트가 못 잡는다(`review-f.md` F4). 모듈 경계가 막으므로 실제 위험은 작다 | 이미 기록된 후속이다 |
| F4 | 낮음 | `App`의 운영 감시 묶음이 남았다(5절) | P2·P3A 뒤 정리 단계에서 다룬다 |

---

## 7. 체크리스트 반영

`checklist.md`에서 확인한 항목만 체크했다.

- **체크함**: 공통 3개(기준 기록, 골든 무변경, 비밀값 grep), P1-a 7개, P1-b 6개, Phase 1 마감 5개.
- **체크하지 않음**
  - 공통 "plan §3 공통 명령을 기준 커밋에서 실행해 GREEN을 기록한다"는 하위 작업마다 기록 여부가 달랐다. g0~g4의 `progress-*.md`에 `make test-ci-short` 기록이 없다. 지금 기준에서 같은 명령이 GREEN임은 3절이 보인다. 그러나 하위 작업별 기록은 확인하지 못했다.
- P1-c~P1-g 항목은 이미 체크돼 있어 건드리지 않았다.
- 체크리스트에 적힌 `CLAUDE.md` 27, 90, 196행 같은 줄 번호는 낡았다. 줄 번호가 아니라 뜻을 확인했다. `CLAUDE.md`와 `docs/ARCHITECTURE.md`에 `gqlgen`, `schema.graphql`, 연결되지 않은 `eventbus` 어댑터를 가리키는 문장은 남아 있지 않다. `CLAUDE.md` 설정 절의 `eventbus.redis`/`eventbus.kafka` 언급은 D1대로 "받되 버린다"는 설명이다.

---

## 8. 확인하지 못한 것

- `make test-ci-short`는 `-short`다. `pkg/app`의 긴 테스트(Skip 처리된 것)와 `-short` 없는 전체 실행은 이번에 돌리지 않았다. `validation-g4.md`에 구현자 기록(322.7초 `ok`)이 있다.
- 마감 때 `-race` 전체 실행은 하지 않았다. 새 동시성 코드는 g4의 `-race -count=200`(`GOMAXPROCS=1`과 기본값 각 한 번)이 근거이고, 이번에 다시 돌리지 않았다.
- `make test-chain CHAIN=stablenet`, `make test-chain CHAIN=arc`, `make test-execwire`는 plan §3의 공통 명령이지만 이번 마감 명령 목록에 없어 돌리지 않았다. `x/stablenet`, `x/arc`의 일부 패키지와 `execwire`는 `make test-ci-short`에서 `ok`다.
- `make test-postgres`(전체 `pkg/app` PostgreSQL 스위트)는 돌리지 않았다. `ci-postgres-short`는 `pkg/storage/postgres`의 11건만 돈다. g4의 PostgreSQL 종료 테스트는 `validation-g4.md`에 있다.
- 테스트 단위의 통과·Skip 수는 `-v` 없이 돌린 `make test-ci-short`에서 세지 못했다.
- 하위 작업별 "기준 커밋에서 GREEN" 기록은 g0~g4에서 확인하지 못했다(7절).
- 커밋마다의 `git add` 경로 명시는 사후에 볼 수 없다. 대신 열 커밋의 파일 목록에 `build/`, 로그, `.env`, 키 파일이 없음을 확인했다.
- 비밀값 점검은 열 커밋의 추가 줄에 대한 정규식 검색이다. 걸린 것은 시험용 가짜 DSN(`fake-user:fake-pass@db.test`)과 패턴을 나열한 문서 줄뿐이었다. 호스트 이름은 0건이다. 히스토리 전체 스캔은 이 검증의 범위가 아니다.
- 실제 노드, 운영 설정, 성능은 보지 않았다. HOLD 항목이다.

## F1 해소 (오케스트레이터 확인)

`edf9d9df`의 모듈 그래프(`go mod graph`, `go mod why -m`)로 확인했다. 두 변화 모두 모듈을 지운 결과이고 새 의존성이 아니다.

- `allegro/bigcache`는 `go.mod`에 없고 `go.sum`에만 있다. `go mod graph`의 간선은 `github.com/VictoriaMetrics/fastcache@v1.13.0 github.com/allegro/bigcache@v1.2.1-0.20190218064605-e24eb225f156` 하나다. fastcache는 #278 전부터 있던 go-ethereum의 간접 의존성이다. `go mod why -m`의 경로는 `pkg/execution/checkpoint` → `go-ethereum/triedb/hashdb` → `fastcache` → `bigcache`(테스트)다. tidy가 이 테스트 경로의 체크섬을 새로 적었다.
- `mattn/go-colorable` v0.1.13은 `go-ethereum@v1.16.5`와 `getsentry/sentry-go@v0.27.0`이 요구하는 버전이다. v0.1.14를 요구하던 모듈은 지운 모듈들 쪽에 있었다. 그래서 MVS가 남은 요구의 최댓값인 v0.1.13을 골랐다.
- 최상위 새 모듈은 0개다. 그래서 공통의 "새 외부 패키지가 없는지" 항목과 P1-a의 "새 모듈이 없음" 항목을 체크했다.
