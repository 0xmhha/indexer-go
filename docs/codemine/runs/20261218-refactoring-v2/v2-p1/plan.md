# V2-P1: 데드코드 제거, App·Config 분해, AST 경계 게이트

기준 main `1d6f8eed13d281355dd34e40d5e2e8302b3f622b`, 브랜치 `docs/v2-implementation-specs`에서 확인했다.
상위 문서는 [설계서 §3.2, §4.2, §7 Phase 1](../../../../analysis/refactoring-v2-design.md)과
[검증서 §2, §3 Phase 1, §6.2](../../../../analysis/refactoring-v2-verification.md)다.

이 문서의 줄 번호와 `wc -l` 값은 모두 위 기준 커밋에서 직접 확인한 값이다.
확인하지 못한 것은 "미확인"으로 적었다. 이 환경에서는 Go 빌드 캐시에 쓸 수 없어 `go build`/`go test`를 돌리지 못했다.
따라서 아래 GREEN 기준은 구현 서브에이전트가 실제로 실행해 증명해야 하는 기준이다.

## 1. 성격과 규칙

Phase 1은 행위 보존 리팩토링이다. 외부에서 관찰되는 동작과 저장 형식을 바꾸지 않는다.

- `pkg/app/testdata/golden/*`, `pkg/app/testdata/api/*`, `pkg/app/testdata/frontend/*`, `pkg/chains/testdata/chain-identifiers.txt`(식별자 한도 외 변경 금지), `porttest` 기댓값은 한 줄도 바꾸지 않는다.
- 동작이 바뀌는 항목을 발견하면 그 PR에서 빼고 §7 "결정 대기"에 적는다. 이 문서가 미리 찾은 항목은 §7에 있다.
- 각 하위 작업은 PR 하나다. 브랜치 이름은 `refactor/v2-p1-<소문자 id>-<내용>`을 쓴다.
- 새 외부 패키지는 추가하지 않는다. 의존성은 줄기만 한다.
- 새 동시성 코드는 `-run`으로 새 케이스만 지정해 `GOMAXPROCS=1 go test -race -count=200`을 한 번 통과한다(P1-g의 ShutdownCoordinator가 해당한다).
- 줄 수는 머지 게이트가 아니라 리뷰 지침이다(검증서 Phase 1 행).

## 2. 하위 작업 목록과 순서

| ID | 내용 | 변경 패키지·파일 | 위험 | 선행 |
| --- | --- | --- | --- | --- |
| V2-P1-a | gqlgen, `schema.graphql`, `tools/tools.go` 제거 | `Makefile`, `tools/tools.go`, `go.mod`, `go.sum`, `CLAUDE.md`, `pkg/api/graphql/schema.graphql` | 낮음 | 없음 |
| V2-P1-b | `internal/eventbus`, go-redis, kafka-go, `pkg/api/health.go` 제거 | `internal/eventbus/`, `pkg/api/health.go`, `go.mod`, `go.sum`, `CLAUDE.md`, `docs/ARCHITECTURE.md` | 낮음 | P1-a와 같은 파일(`go.mod`/`CLAUDE.md`)을 건드리므로 직렬 |
| V2-P1-c | `pending_pool.go`, `processBlockMetadata`, 연결 안 된 Redis/Kafka 설정 구조체 | `pkg/api/jsonrpc/`, `pkg/fetch/`, `internal/config/config.go` | 중간(결정 D1) | P1-b, P0-4·P0-6의 `filter_manager.go` 수정 |
| V2-P1-d | `internal/config/config.go` 도메인 파일 분할, `LoadFromEnv` 함수 분해 | `internal/config/` | 중간 | P1-c, P0-6·P0-2·P0-3의 config 수정 |
| V2-P1-e | `app.validateConfig` 중복 제거, `ChainConfig` 단일화 | `pkg/app/app.go`, `pkg/app/start.go`, `internal/config/`, `internal/multichain/config.go`, `pkg/api/chains.go` | 높음(결정 D3) | P1-d, P0-6(`multichain/config.go` 복사 버그) |
| V2-P1-f | AST 경계 게이트(`coupling_test.go` 확장, `scripts/check_ast_boundaries.py`, CI 연결) | `pkg/chains/coupling_test.go`, `pkg/chains/chain_identifiers_test.go`, `scripts/`, `.github/workflows/ci.yml`, `Makefile` | 중간 | P0-1(astgraph 기준선). P1-b 이후면 기준선이 작아진다 |
| V2-P1-g0 | `pkg/app/app.go` 파일 이동만(코드 변경 없음) | `pkg/app/` | 낮음 | P1-e, P0-6 |
| V2-P1-g1 | MultiChainSupervisor 추출 | `pkg/app/` | 중간 | P1-g0 |
| V2-P1-g2 | ManagedFeedAssembler 추출 | `pkg/app/managed_feed.go`, `pkg/app/app.go` | 중간 | P1-g1 |
| V2-P1-g3 | BootstrapPipeline, IngestRuntime, APINodeRuntime 경계 | `pkg/app/` | 높음(결정 D2) | P1-g2 |
| V2-P1-g4 | ShutdownCoordinator, 정상 종료와 실패 시작 정리를 한 경로로 | `pkg/app/app.go`, `pkg/app/start.go` | 높음 | P1-g3, P0-6(반드시 머지된 뒤) |

병렬로 진행할 수 있는 묶음은 §6에 있다.

## 3. 공통 안전망(모든 하위 작업이 시작 전에 GREEN으로 고정)

아래 명령이 기준 커밋에서 통과하는 것을 `progress.md`에 먼저 기록한다. 하나라도 실패하면 작업을 시작하지 않는다.

```bash
go build ./... && go vet ./...
GOTOOLCHAIN=go1.26.8 make lint
make test-ci-short
make test-ci-postgres-short
make test-examples
make test-chain CHAIN=stablenet
make test-chain CHAIN=arc
make test-execwire
```

기존 안전망 중 이번 작업이 직접 기대는 것은 다음이다.

- `pkg/app/golden_test.go:184` `TestGoldenKeyspace`, `:204` `TestGoldenKeyspaceStableNet`: 저장 키 공간을 고정한다.
- `pkg/app/api_snapshot_test.go:65` `TestSchemaSnapshot`, `:121` `TestMethodsStayServed`: GraphQL 스키마와 JSON-RPC 메서드를 고정한다.
- `pkg/chains/coupling_test.go`(99줄), `pkg/chains/chain_identifiers_test.go`: 결합 규칙을 고정한다.
- `internal/config/config_test.go`(`func Test` 30개, `TestLoadFromEnv` 189행 등), `strict.go`의 `DecodeStrict`(`KnownFields(true)`): 설정 계약을 고정한다.
- `pkg/app`의 종료 관련 테스트: `operations_lifecycle_test.go:47` `TestOperationsShutdownJoinsStatsBeforeStoreClose`, `managed_feed_test.go:133` `TestManagedFeedAppShutdownJoinsBeforeDBClose`, `observation_test.go:60` `TestObservationAppMultiChainOwnedPostgresShutdown`.

---

## 4. 하위 작업 상세

### V2-P1-a: gqlgen과 `schema.graphql` 제거

**확인한 사실**

- `pkg/api/graphql/schema.graphql`은 3,772줄이다. 이 파일을 읽는 코드는 없다(`go:embed` 없음, `grep` 결과 `pkg/api/graphql/execution_snapshot.go:45`의 일치는 변수명 `schema`일 뿐이다). 런타임 스키마는 `schema_*.go`에서 손으로 만든다(`CLAUDE.md:27`).
- `gqlgen.yml`은 저장소에 없다. `git ls-files`에 gqlgen 설정 파일이 없다.
- `tools/tools.go`(8줄, 빌드 태그 `tools`)는 gqlgen 둘만 import한다(`tools/tools.go:7-8`).
- `go.mod:8`이 `github.com/99designs/gqlgen v0.17.81`을 요구한다.
- `Makefile:180-185` `generate`가 gqlgen을 실행하고, `Makefile:202-206` `tools`가 gqlgen을 설치한다. `Makefile:1` `.PHONY`에 `generate`와 `tools`가 있다.
- `CLAUDE.md:27`(`not gqlgen`), `:90`(`make generate runs gqlgen`), `:196`(`gqlgen is pinned as a tool only`)이 gqlgen을 언급한다.

**안전망**

- 추가 테스트 없음. `TestSchemaSnapshot`이 서빙되는 스키마가 변하지 않았음을 증명한다.
- 새 특성화 확인 하나: `grep -rn "schema.graphql\|gqlgen" --include='*' .`에서 `docs/`와 `.git/` 밖의 일치가 0건인지 PR 설명에 붙인다.

**단계**

1. `pkg/api/graphql/schema.graphql`을 지운다.
2. `tools/tools.go`를 지운다. `tools/` 아래에는 `astgraph`(별도 모듈)만 남는다.
3. `Makefile`에서 `generate`와 `tools` 타깃과 `.PHONY` 항목을 지운다. `lint-install`을 부르던 `tools`의 책임이 필요하면 `lint-install`을 그대로 둔다. `help` 출력에 이 두 항목이 있으면 함께 지운다.
4. `go.mod`에서 gqlgen require를 지우고 `go mod tidy`를 실행한다. 새 require가 생기면 멈추고 보고한다. 오프라인이면 `GOFLAGS=-mod=mod GOPROXY=off go mod tidy`를 쓴다.
5. `CLAUDE.md` 27, 90, 196행을 고친다. 90행은 통째로 지운다.
6. `go.mod`의 `replace`와 별도 모듈(`execwire`, `x/stablenet/executor`, `examples/*`, `tools/astgraph`)이 gqlgen을 쓰지 않는지 각 `go.mod`에서 확인한다(확인한 범위: 루트 `go.mod`만 gqlgen을 갖는다).

**GREEN 기준**

- `go build ./... && go vet ./... && make lint`가 통과한다.
- `make help`와 `make generate`가 더는 gqlgen을 말하지 않고, 깨진 타깃이 없다(`make -n tools`는 "No rule"이어야 한다).
- `TestSchemaSnapshot`, `TestMethodsStayServed`, `TestFrontendDocuments`가 `-update` 없이 통과한다.
- `go.sum`에서 gqlgen과 그 전이 의존만 줄고 다른 모듈 버전은 그대로다(`git diff go.sum`으로 확인).

**범위 밖**

- `docs/analysis/*`의 과거 기록은 고치지 않는다.
- `graphql-go` 자체와 `pkg/api/graphql/types.go` 분할은 Phase 6이다.

---

### V2-P1-b: `internal/eventbus`, go-redis, kafka-go, `HealthChecker` 제거

**확인한 사실**

- `internal/eventbus`는 비테스트 2,404줄과 테스트 2,474줄, 합계 4,878줄이다. 설계서의 "4,878L"은 테스트를 포함한 값이다.
- `internal/eventbus`를 import하는 곳은 `pkg/api/health.go:10`뿐이다(저장소 전체 `grep`, 자기 패키지 제외).
- `pkg/api/health.go`는 383줄이다. 이 파일의 `HealthChecker`(`:82`), `NewHealthChecker`(`:103`), 타입 `DetailedHealth`, `EventBusHealth`, `ComponentHealth`, `ChainHealth`, `HealthMetrics`, `DependencyHealth`는 `pkg/api` 안에서도 `health.go` 밖에서 쓰이지 않는다. `pkg/api/server.go:387`의 `EventBusHealthInfo`는 별개 타입이다. `internal/multichain/health.go`의 `HealthChecker`도 별개다(건드리지 않는다).
- go-redis는 `internal/eventbus/redis_adapter.go:18`에서만, kafka-go는 `kafka_helpers.go`, `kafka_producer.go`, `kafka_eventbus.go`와 그 테스트에서만 import된다. `go.mod:21-22`.
- `internal/eventbus/*`는 `config.EventBusRedisConfig`, `config.EventBusKafkaConfig`, `config.EventBus.Redis/Kafka`를 읽는다(`factory.go:62-101`, `kafka_helpers.go:17,42,72`). 이 설정 구조체의 정리는 P1-c에서 한다.
- `CLAUDE.md:45`(`eventbus/` 목록), `:101`(`internal/eventbus ... not wired`), `docs/ARCHITECTURE.md:92`가 이 패키지를 언급한다.

**안전망**

- 새 테스트 없음. 운영 코드 도달성은 이미 증명돼 있다. `CLAUDE.md:101`이 "wired 아님"을 적고, `import` 검색이 `pkg/api/health.go` 하나만 가리킨다.
- PR 설명에 `python3 tools/astgraph/query.py dead internal/eventbus` 결과(전부 미도달)와 `pkg/api/health.go` 심볼의 `callers` 결과(0건)를 붙인다. astgraph 실행이 어려우면 `grep`으로 대체하고 그렇게 적는다.

**단계**

1. `pkg/api/health.go`를 지운다. 이 파일만 지워도 `internal/eventbus` import가 사라지는지 확인한다.
2. `internal/eventbus/` 디렉터리를 통째로 지운다.
3. `go mod tidy`로 go-redis와 kafka-go와 전이 의존을 지운다. 새 모듈이 생기면 멈춘다.
4. `CLAUDE.md:45`에서 `eventbus/`를 목록에서 빼고 101행을 지운다. `docs/ARCHITECTURE.md:92`를 같은 뜻으로 고친다.
5. `internal/config`의 Redis/Kafka 구조체는 이 PR에서 남긴다. 지우면 P1-c의 결정이 먼저 필요하다.

**GREEN 기준**

- `go build ./... && go vet ./... && make lint`, `make test-ci-short`가 통과한다.
- `go.mod`에 `go-redis`와 `kafka-go`가 없고 `grep -rn "go-redis\|kafka-go" go.mod go.sum`이 0건이다.
- `make build-all`과 `make test-examples`가 통과한다(검증서 Phase 1 행).
- `pkg/api` 테스트와 `pkg/app/api_snapshot_test.go`가 `-update` 없이 통과한다.

**범위 밖**

- `internal/api/websocket`(`/ws` 허브)는 Phase 6이 폐기한다. 이 PR은 건드리지 않는다.
- `internal/multichain/health.go`는 살아 있는 코드다.

---

### V2-P1-c: `pending_pool.go`, `processBlockMetadata`, 연결 안 된 설정 구조체

**확인한 사실**

- `pkg/api/jsonrpc/pending_pool.go`는 331줄이다. 운영 코드에서 `NewPendingPool`을 부르는 곳은 없다. 생성자 호출은 `pending_pool_test.go`(282줄)뿐이다. `NewFilterManagerWithPendingPool`과 `SetPendingPool`도 테스트 밖 호출이 없다(`filter_manager.go:91-102`).
- `FilterManager`는 `pendingPool` 필드를 갖고(`filter_manager.go:69`), `:124`, `:466`, `:498`에서 읽는다. `pool == nil`이면 빈 목록을 돌려준다(`:466-474`). 운영에서는 항상 nil이므로 `eth_newPendingTransactionFilter`/`eth_getFilterChanges`는 지금도 빈 배열을 돌려준다(`methods_filter.go:173-189`, `:294`).
- `processBlockMetadata`는 `pkg/fetch/fetcher_processing.go:17`에 있고 본문이 `return nil`뿐이다. 호출은 `pkg/fetch/index_block.go:70`과 `pkg/fetch/execution.go:113` 두 곳이다. 즉 "정리"란 함수와 두 호출을 지우는 일이다. 데드코드가 아니라 비어 있는 단계다.
- `internal/config/config.go`의 연결 안 된 구조체: `EventBusRedisConfig`(`:427`), `EventBusKafkaConfig`(`:457`), `TLSConfig`(`:489`), 그리고 `EventBusConfig.Redis/Kafka` 필드(`:419-422`). 기본값 설정은 `:884-926`(`SetDefaults`), 환경 변수 읽기는 `:1363-1426`(`LoadFromEnv`)에 있다. `WatchlistConfig`(`:390`)와 `ResilienceConfig`(`:396`)는 `UnsupportedSettings`가 쓰므로(`:1789-1794`) 지우지 않는다.
- 설정 로딩은 엄격하다. `LoadFromFile`이 `DecodeStrict`를 거치고(`config.go:1451-1457`), `KnownFields(true)`이므로(`strict.go:17`) 구조체를 지우면 `eventbus.redis:`나 `eventbus.kafka:`가 있는 기존 설정 파일이 로딩에 실패한다.

**결정 D1(사용자 확인 필요): Redis/Kafka 설정 키를 어떻게 하는가**

- 후보 1(추천): 키를 계속 받아들이되 무시한다. `EventBusConfig`의 `Redis`/`Kafka` 필드를 값 없는 자리 표시 타입으로 바꾸고(`yaml.Node` 보관), `UnsupportedSettings`가 `eventbus.redis`/`eventbus.kafka`가 있으면 경고한다. 환경 변수 `INDEXER_EVENTBUS_REDIS_*`/`KAFKA_*`가 설정돼 있으면 경고만 한다. 기존 설정 파일이 깨지지 않고, 비밀번호 같은 필드는 구조체에서 사라진다.
- 후보 2: 키를 지우고 로딩 실패를 감수한다. 구조가 가장 깔끔하지만 설정 계약이 깨진다(검증서 INV 계열이 허용하는 변경인지 확인하지 못했다).
- 후보 3: 이 PR에서 구조체를 남기고 Phase 3 이후에 지운다. 위험은 없지만 데드코드가 남는다.
- 추천 근거: 사실 `configs/*`와 `docs/examples/*`에는 `eventbus.redis`/`kafka` 키가 없다(`grep` 결과 0건, 확인한 범위: `configs`, `docs/examples`). 그러나 외부 배포 설정은 확인할 수 없다.
- 결정이 날 때까지 이 PR은 `processBlockMetadata`와 `pending_pool`만 한다.

**안전망**

- `pending_pool` 제거 전 특성화 테스트 하나를 먼저 추가한다. 운영 구성(`NewFilterManager`)에서 `eth_newPendingTransactionFilter` 후 `eth_getFilterChanges`가 빈 배열을 돌려주는 테스트다. 제거 전후 모두 통과해야 한다. 기존 `pending_pool_test.go`는 제거 대상 코드를 시험하므로 함께 지운다.
- `processBlockMetadata`는 호출이 `return nil`이라 별도 테스트가 필요 없다. `pkg/app` 인덱싱 테스트와 골든 키 공간이 증명한다.
- 설정은 `TestLoadFromEnv`(`config_test.go:189`)와 strict YAML 테스트를 기준선으로 쓴다. D1이 후보 1이면 새 테스트 둘을 먼저 쓴다. `eventbus.redis:`가 있는 YAML이 계속 로딩되는 것, 경고가 나오는 것.

**단계**

1. 특성화 테스트를 추가하고 통과시킨다(RED 없음, 행위 보존).
2. `filter_manager.go`에서 `pendingPool` 필드, `NewFilterManagerWithPendingPool`, `SetPendingPool`을 지운다. `GetPendingTransactionsSinceLastPoll`은 항상 빈 목록을 돌려주도록 단순화하고, `GetPendingPoolSize`는 0을 돌려주는 대신 호출처가 없으면 지운다(호출처를 `grep`으로 확인한다). `PendingTxFilterType`과 `LastPendingTxIndex` 필드는 `eth_newPendingTransactionFilter`가 쓰므로 그대로 둔다.
3. `pending_pool.go`와 `pending_pool_test.go`를 지운다.
4. `processBlockMetadata`와 두 호출(`index_block.go:70`, `execution.go:113`)을 지운다.
5. D1 결정에 따라 설정 구조체를 처리한다.

**GREEN 기준**

- 특성화 테스트와 `pkg/api/jsonrpc`, `pkg/fetch`, `pkg/app` 테스트가 통과한다.
- `pkg/app/testdata/api/jsonrpc-methods.txt`가 바뀌지 않는다.
- `internal/config` 테스트가 통과하고 strict YAML 동작이 D1 결정과 같다.

**충돌**

- `pkg/api/jsonrpc/filter_manager.go`는 Phase 0의 `*Filter` 데이터 레이스 수정(`filter_manager.go:133-142`)과 같은 파일이다. P0-6이 머지된 뒤에 시작한다.

---

### V2-P1-d: Config 파일 분할과 `LoadFromEnv` 분해

**확인한 사실**

- `internal/config/config.go`는 1,827줄이다. 같은 디렉터리의 다른 비테스트 파일은 `execution.go`(85줄)와 `strict.go`(117줄)뿐이다.
- 구성(줄 번호):
  - `Config` 25-49, `FeatureConfig` 51-130(`UnmarshalYAML`, `SetFeatureSettings`, `FeatureSettings`, `FeatureOverrides`).
  - `RPCConfig` 131, `SourceConfig` 153, `DatabaseConfig` 174, `PostgresConfig` 188, `SystemContractsConfig` 200, `LogConfig` 211, `IndexerConfig` 217-270, `APIConfig` 273-311, `APIRateLimitConfig` 312, `APIGraphQLConfig` 320.
  - `MultiChainConfig` 329, `ChainConfig` 345-388, `WatchlistConfig` 390, `ResilienceConfig` 396, `EventBusConfig` 401-426, Redis/Kafka/TLS 427-512.
  - `NodeConfig` 526, `NodeRole` 513, `VerifierConfig` 542, `AccountAbstractionConfig` 558, 알림 구조체 568-698.
  - `NewConfig` 699, `SetDefaults` 743-960(217줄), `LoadFromEnv` 961-1450(`os.Getenv("INDEXER_`가 78회), `LoadFromFile` 1451, `MultiChainMode` 1462, `validateMultiChain` 1472, `Validate` 1520-1710(190줄), `APIConfig.validate` 1711, `Load` 1747, `LoadUnvalidated` 1761, `UnsupportedSettings` 1784, `splitList` 1819.
- 설계서가 말한 파일 이름은 `rpc.go`, `database.go`, `indexer.go`, `api.go`, `notifications.go`, `multichain.go`, `env.go`, `validate.go`다.

**안전망(먼저 쓴다)**

1. **환경 변수 전수 특성화 테스트**: 78개 `INDEXER_*` 변수를 모두 설정하고 `LoadUnvalidated`한 결과 `Config`를 JSON 또는 YAML로 직렬화해 골든 파일 `internal/config/testdata/env-all.golden`과 비교한다. 변수 이름 목록은 `config.go`에서 뽑은 것을 테스트 안에 표로 둔다. 분할 전 코드에서 골든을 만들고, 분할 후 같은 파일로 통과해야 한다.
2. **기본값 특성화 테스트**: `NewConfig()` + `SetDefaults()` 직렬화를 `internal/config/testdata/defaults.golden`으로 고정한다.
3. **검증 오류 문구 표**: `Validate()`가 돌려주는 오류 문자열 전부를 테이블 테스트(입력 조작 → 기대 문구)로 고정한다. 기존 `config_test.go`가 이미 일부를 다룬다. 빠진 문구만 추가한다.
4. 기존 `config_test.go`(976줄), `execution_test.go`, `observation_test.go`, `operations_test.go`, `window_test.go`는 그대로 통과해야 한다.

**단계**

1. **이동만 하는 PR**: 위 구성을 같은 패키지 안에서 파일로 옮긴다. 식별자, 시그니처, 본문, 주석을 바꾸지 않는다.
   - `config.go`: `Config`, `FeatureConfig` 계열, `NewConfig`, `Load*`.
   - `rpc.go`: `RPCConfig`, `SourceConfig`.
   - `database.go`: `DatabaseConfig`, `PostgresConfig`.
   - `indexer.go`: `IndexerConfig`, `LogConfig`, `SystemContractsConfig`, `VerifierConfig`, `AccountAbstractionConfig`, `NodeConfig`, `NodeRole`.
   - `api.go`: `APIConfig`, `APIRateLimitConfig`, `APIGraphQLConfig`, `APIConfig.validate`.
   - `notifications.go`: 568-698.
   - `multichain.go`: `MultiChainConfig`, `ChainConfig`, `MultiChainMode`, `validateMultiChain`, `chainIDPattern`.
   - `eventbus.go`: `EventBusConfig`와 P1-c 결과.
   - `defaults.go`: `SetDefaults`.
   - `env.go`: `LoadFromEnv`, `splitList`.
   - `validate.go`: `Validate`, `UnsupportedSettings`, `isFalse`.
   - `git diff -M`로 이동임을 보일 수 있게 한 커밋에서는 이동만 한다.
2. **분해 PR**: `LoadFromEnv`(490줄)를 도메인별 함수(`loadRPCEnv`, `loadDatabaseEnv` ... )로 나눈다. 호출 순서를 바꾸지 않는다. 환경 변수끼리 서로 값을 덮어쓰는 곳이 있으면 순서를 테스트로 먼저 고정한다. 선언적 환경 변수 바인딩 표(설계서 §3.2 "선언적 env 바인딩 테이블")로의 전환은 이 PR에서 하지 않는다. 78개 변수의 파싱 오류 문구가 각각 달라 동작이 바뀔 위험이 있기 때문이다.
3. `Validate`(190줄)도 같은 방식으로 도메인별 `validateX` 메서드로 나눈다. 검사 순서와 문구를 바꾸지 않는다.

**GREEN 기준**

- 환경 변수 골든, 기본값 골든, 문구 표가 분할 전후 같은 파일로 통과한다.
- `go test ./internal/config/...`, `pkg/app` 설정 관련 테스트, `cmd/cli` 도움말·종료 코드 테스트가 통과한다.
- 공개 API 표면이 그대로다(`go doc ./internal/config` 출력 비교, 내부 패키지지만 `pkg/app`과 `cmd`가 쓴다).

**충돌**

- Phase 0에서 `internal/config/config.go:1805-1808`(`UnsupportedSettings`의 `source.node_feed_socket` 누락)을 고치는 P0-6, 검증기·SMTP 설정을 건드릴 수 있는 P0-2와 P0-3이 모두 이 파일을 만진다. 이들이 머지된 뒤에 이동 PR을 시작한다. 이동 PR은 길게 열어 두지 않고 하루 안에 머지한다(다른 브랜치의 충돌을 줄이기 위해).
- Phase 3A는 `DatabaseConfig`/`PostgresConfig` 필드를 바꿀 수 있다. 3A 설계에 설정 변경이 있는지 `v2-p3a/plan.md`를 읽고 확인한다(이 문서를 쓰는 시점에는 없었다).

---

### V2-P1-e: `validateConfig` 중복 제거와 `ChainConfig` 단일화

**e1. `app.validateConfig`**

확인한 사실:

- `pkg/app/app.go:1314-1351` `validateConfig`는 큐 한도, `state_*`, RPC 엔드포인트, DB 경로, `databases(cfg)`, `workers`, `chunk size`, `ReadOnly`를 검사한다.
- `internal/config.Config.Validate`가 같은 항목을 이미 검사한다(`config.go:1629-1644` 큐·상태·workers·chunk, `:1536-1542` RPC 엔드포인트, `:1578-1584` DB 경로). 오류 문구는 다르다. 예를 들어 app쪽은 `workers must be positive`, config쪽은 `worker count must be positive`다.
- `validateConfig`만 하는 검사는 `databases(cfg)`(스키마 충돌, `pkg/app/store.go:125`)와 `Database.ReadOnly` 거부 둘이다. (`config.Validate`에 `ReadOnly` 검사가 없음을 `grep`으로 확인했다.)
- 호출 경로: `ValidateConfig`(`start.go:46-52`)는 `cfg.Validate()` 다음에 `validateConfig`를 부른다. 즉 이 경로에서는 중복 검사에 도달하기 전에 `config.Validate`가 먼저 실패한다. 직접 호출하는 곳은 `execution.go:29`(앞에서 `cfg.Validate()` 호출), 테스트 `role_test.go:46`, `multichain_test.go:58,244,260`이다.
- 따라서 중복 제거의 관찰 가능한 효과는 `validateConfig`를 `Validate` 없이 직접 부르는 테스트의 오류 문구 하나뿐일 수 있다. `multichain_test.go:260`은 `both map to PostgreSQL schema`를 확인한다(이 문구는 `databases()`에서 오므로 유지된다).

안전망: `ValidateConfig` 전체에 대한 입력→오류 문구 표 테스트를 먼저 쓴다(config 검사 우선 순서를 고정). 그런 다음 `validateConfig`를 `databases(cfg)`와 `ReadOnly` 두 검사로 줄인다. 줄인 뒤에도 표가 그대로 통과해야 한다.

GREEN: 표 테스트, `role_test.go`, `multichain_test.go`, `cmd/cli` 종료 코드 테스트가 통과한다. 사용자에게 보이는 문구가 `--rpc flag` 안내를 포함한 줄(`app.go:1332`)을 잃지 않는지 확인한다. 이 안내문이 `config.Validate`의 문구(`RPC endpoint is required`)로 대체되는 순서인지 표로 증명하고, 바뀐다면 결정 D4로 올린다.

**e2. `ChainConfig` 단일화**

확인한 사실:

- `internal/config.ChainConfig`(`config.go:345-388`, 20여 필드)와 `internal/multichain.ChainConfig`(`config.go:13-58`)가 따로 있다. 필드 차이: config쪽만 `Features`를 갖는다. multichain쪽만 JSON 태그를 갖고 `NodeFeedSocket`, `FallbackEndpoints`, `Feed`를 `json:"-"`로 가린다(API로 내보낼 때 URL 비밀 노출 방지, `chains_redact_test.go`가 있다).
- `pkg/app/app.go:541-566`이 필드별 복사를 한다. 이때 `Workers`, `BatchSize`, `RPCTimeout`에 전역 기본값을 `orDefault`로 채운다(`:559,562-563`).
- 의존 방향: `internal/multichain`은 `internal/config`를 import하지 않고, `internal/config`는 `internal/multichain`을 import하지 않는다(`go list -deps` 확인 시도는 환경 제약으로 실패했고, 두 패키지 import 선언을 직접 읽어 확인했다). 따라서 어느 쪽을 정본으로 해도 순환은 생기지 않는다.
- multichain 쪽 검증은 이름·chain_id 필수, `adapter_type` 선택 가능성, 큐 한도(`multichain/config.go:130-170`)다. config 쪽 검증은 HTTP URL, `node_feed_socket`, 중복 id(`config.go:1472-1515`)다. 둘 다 같은 항목(큐 한도, id 형식)을 일부 겹쳐 검사한다.
- Phase 0의 P0-6이 `multichain/config.go:104-107`(값 복사 루프로 기본값 변이 유실)을 고친다.

결정 D3(사용자 확인 필요): 정본 위치와 JSON 계약.

- 후보 1(추천): 정본을 `internal/config.ChainConfig`로 한다. `multichain`이 `config.ChainConfig`를 import한다. JSON 태그와 `json:"-"`를 정본으로 옮기고 `Features`에도 `json:"-"`를 붙인다. 이유: 설정이 정본이고 `multichain`은 소비자다. 의존 방향이 자연스럽다.
- 후보 2: 새 소규모 패키지 `internal/multichain/spec`(값 객체)에 `ChainSpec`을 두고 둘 다 import한다. 설계서가 말한 "단일 정규 `ChainSpec`"에 가깝다. 패키지가 하나 늘어난다.
- 위험: `pkg/api`가 `multichain.ChainConfig`를 JSON으로 내보낸다. API 응답 필드가 하나라도 바뀌면 `TestFrontendDocuments`와 REST 응답 테스트가 깨진다. `Features`와 `Feed`가 새어 나오지 않는 것을 테스트로 먼저 고정해야 한다.

안전망(먼저 쓴다): (1) `multichain.ChainConfig`의 JSON 직렬화 골든(필드 이름과 숨김 필드). (2) `chainAppConfig`(`app.go:640-684`)와 `initMultiChainManager`의 필드 매핑을 모든 필드가 채워진 입력으로 비교하는 테스트. 기존 `node_feed_test.go:243`, `prepared_state_test.go:184-216`이 일부를 본다.

GREEN: 두 타입이 하나가 되고, `grep -rn "multichain.ChainConfig"`가 사라지거나 별칭 하나만 남는다. API JSON 골든과 프런트엔드 문서 검증이 `-update` 없이 통과한다. 복사 코드(`app.go:541-566`)가 `orDefault` 적용만 남는다.

**충돌**: P0-6(`multichain/config.go`, `instance.go`)이 먼저 머지돼야 한다. 같은 PR에서 e1과 e2를 하지 않는다.

---

### V2-P1-f: AST 경계 게이트

**확인한 사실**

- `pkg/chains/coupling_test.go`(99줄)의 `chainNeutral`(`:19-23`)에는 `chainfeed`, `window`, `capture`, `feed`, `fetch`, `api`, `source`, `feature`, `features`, `storage`, `events`, `core`, `rpcpool`, `startup`, `../internal`, `../cmd/cli`, `../cmd/flags`가 있다. `execution`, `nodefeed`, `stream`, `declared`, `../execwire`는 없다.
- `pkg/execution`, `pkg/nodefeed`, `pkg/stream`, `pkg/declared`, `execwire/`에서 `x/`나 `pkg/chains/<profile>`을 import하는 비테스트 코드는 없다(`grep` 결과 0건). 즉 목록 확장은 도입 시점에 GREEN이다. 그래서 RED는 "목록에 없는 디렉터리에 위반을 넣으면 현재 테스트가 놓친다"는 증명 테스트로 만든다.
- `execwire/`는 별도 모듈(`execwire/go.mod`, 의존은 `goleak`뿐)이다. 루트 모듈의 테스트가 파일 시스템으로 읽는 것은 가능하지만 `execwire`는 루트 모듈을 import할 수 없으므로 검사가 항상 통과한다. 의미는 "같은 규칙을 파일 수준에서도 고정한다"에 한정된다.
- `TestOnlyProductsImportChains`(`:58-99`)가 `x/` 간 import를 막는다. 이 규칙은 Phase 2가 `pkg/chains/capabilities`를 도입해도 유지된다.
- `chain_identifiers_test.go:26`의 정규식에 `arc`, `wemix`, `beacon`을 단순 추가하면 안 된다. `(?i)arc`는 `search`, `archive`, `march`와 겹쳐 오탐이 폭증한다. 식별자 단위 단어 경계(`\barc\b`나 camelCase 분해 뒤 토큰 비교)가 필요하다.
- `pkg/chains/chain_identifiers_test.go:56-62`는 `pkg/chains/<하위>/...` 디렉터리를 모두 건너뛴다. 따라서 Phase 2의 `pkg/chains/capabilities/*`는 이 테스트의 집계에서 자동 제외된다.
- `tools/astgraph`는 별도 모듈(`tools/astgraph/go.mod`)이고 `main.go -dir ../.. -out out`으로 `out/graph.json`을 만든다(`main.go:141-143`). 노드와 간선(`import`, `call`, `ref` 등)이 있다. CI는 이 모듈을 린트만 한다(`.github/workflows/ci.yml:88-93`). 정책 검사는 없다.
- `scripts/`에는 `check_docs.py`, `ci_scope.py`, `ci_postgres_smoke.py`가 있다. `check_docs.py`는 `ci_scope`의 `changed`를 쓴다.

**안전망·RED**

1. 목록 확장 RED: `coupling_test.go`에 임시로 `pkg/execution/` 밑에 `pkg/chains/stablenet` 같은 금지 import를 넣은 픽스처 파일을 두면(테스트 안에서 임시 디렉터리로 구성) 현재 테스트는 놓치고, 확장한 테스트는 잡는다. 실제로는 테스트가 파싱 함수를 `checkImports(root string)`로 분리해 임시 디렉터리 픽스처에 호출하도록 리팩토링하고, 위반 픽스처에서 오류가 나는 것을 확인한다.
2. `check_ast_boundaries.py` 특성화: 현재 저장소의 `graph.json`에서 위반 목록을 뽑아 `scripts/testdata/ast_boundaries.baseline.json`으로 고정한다(허용 위반 목록). 목표는 신규 위반 0건이다. 기준선에 이미 있는 위반은 숫자로 고정하고 줄이는 방향으로만 갱신한다.

**단계**

1. `coupling_test.go`: 검사 함수를 분리하고 `chainNeutral`에 `execution`, `nodefeed`, `stream`, `declared`, `../execwire`를 더한다. `x/<chain>` 간 import 금지는 그대로다.
2. `chain_identifiers_test.go`: 정규식 확장은 별도 커밋으로 한다. 단어 경계 기반으로 `arc`, `wemix`, `beacon`을 더하고, 한도 파일은 `-update`로 갱신하되 PR 설명에 패키지별 증감표를 붙인다. 이 커밋은 한도 숫자만 바꾸는 것이어야 한다(운영 코드 변경 0).
3. `scripts/check_ast_boundaries.py`: 입력은 `tools/astgraph/out/graph.json`. 규칙은 검증서 §6.2의 항목 중 이번 PR에서 구현할 것만 한다.
   - 순환 패키지 import 0건(그래프의 `import` 간선으로 계산).
   - Bounded Context 단방향 DAG 위반(설계서 §4.1 표). 컨텍스트별 패키지 경로 매핑은 스크립트 상단 표로 둔다. 아직 존재하지 않는 패키지(`pkg/query`, `pkg/syncnet`, `pkg/mcp`, `pkg/ai`, `pkg/anomaly`, `pkg/projection`)는 매핑에만 적어 두고 없어도 오류가 아니다.
   - 요청 처리 경로의 `context.Background()` 호출 0건과 SQL 문자열 결합 0건은 이 PR에서 구현하지 않는다. 각각 P0-4와 P3A가 소유하는 규칙이므로 규칙 이름만 `--list`에 "미구현"으로 둔다(결정 필요 없음, 문서에 적는다).
4. CI 연결: `.github/workflows/ci.yml`의 코드 변경 작업에 한 단계를 더한다. `tools/astgraph` 그래프 생성에 수 초면 되는지 측정해 PR 설명에 적는다. 게이트는 `python3 -B scripts/check_ast_boundaries.py --baseline ...` 한 번이며 `-race`나 반복 실행은 넣지 않는다. `make check-ast`를 `Makefile`에 더한다.
5. `scripts/ci_scope.py`가 새 스크립트 변경을 코드 변경으로 보는지 확인한다(미확인: `ci_scope.py`의 분류 규칙을 읽지 않았다).

**GREEN 기준**

- 확장한 `coupling_test.go`가 통과하고 위반 픽스처에서는 실패한다.
- `check_ast_boundaries.py`가 기준선에 대해 신규 위반 0건으로 끝나고, 위반 픽스처 그래프에서는 실패 코드로 끝난다(`scripts/test_check_ast_boundaries.py`로 고정).
- CI에서 해당 단계가 1분 안에 끝난다(측정값을 기록한다).

**충돌과 의존**

- P0-1이 `tools/astgraph` 결합도 기준선을 만든다. 같은 기준선 파일을 쓰도록 P0-1의 경로를 확인한다. P0-1 문서가 아직 없으면(`v2-p0-1/` 없음) 이 PR이 기준선 형식을 정하고 P0-1이 따르게 한다고 오케스트레이터에게 알린다.
- `.github/workflows/ci.yml`은 P0-1(goleak)과 P3A도 건드릴 수 있다. 단계 하나만 추가해 충돌을 줄인다.
- P1-b가 머지된 뒤 기준선을 만들면 `internal/eventbus` 위반이 기준선에 들어가지 않는다.

---

### V2-P1-g: `pkg/app` 분해

**확인한 사실**

- `pkg/app/app.go`는 1,570줄이다. 함수 구성(줄 번호): `newApp` 124-235(112줄), `initNotificationService` 407-522(116줄), `initMultiChainManager` 541-590, `chainAppConfig` 640-684, `newChainIndexer` 685-714, `chainIndexer` 715-766, `initFetcher` 767-915(149줄), `initAPIServer` 916-1032(117줄), `initRPCProxy` 1033, `initContractVerifier` 1062, `Run` 1113-1146, `run` 1147-1199, `Shutdown` 1208-1312(105줄), `validateConfig` 1314, `clearDataFolder` 1353, `reindexData` 1378, `closeAfterFailedStart` 1467-1498, `startRPCArchive` 1510, `stopRPCArchive` 1555.
- `App` 구조체는 `app.go:59-117`에 필드 약 30개를 가진다.
- 같은 패키지에 이미 나뉜 파일이 있다. `managed_feed.go`(566줄, `initManagedFeed` 146-370 약 225줄, `buildFactsFetcher` 371), `role.go`(95줄, `initAPINode`, `runAPINode`), `execution*.go`, `operations.go`, `orderbook.go`, `records.go`, `declared.go`, `store.go`(197줄), `start.go`(126줄).
- 테스트가 `App` 필드에 직접 접근하는 횟수(`pkg/app/*_test.go` 전체 `grep`): `app.fetcher` 189, `app.storage` 168, `a.storage` 82, `a.managedFeed` 33, `app.multichainManager` 21, `a.apiServer` 21 등 약 400회. 필드를 하위 구조체로 옮기면 이 참조를 모두 고쳐야 한다.
- 종료 경로가 둘이다. `Shutdown`(`:1208`)은 execution feed → managed feed → notification → API → RPC proxy → verifier → multichain → order book → operations → records detach → fetcher close → event bus → storage → node feed/client → archive → era 순서로 닫는다. `closeAfterFailedStart`(`:1467`)는 notification, API, RPC proxy, verifier, multichain를 닫지 않고 order book 이후만 정리하며, fetcher close와 event bus stop의 순서가 `Shutdown`과 반대다(`:1475-1482` 대 `Shutdown`의 `fetcher.Close` 다음 `eventBus.Stop`). 이 차이는 Phase 0의 P0-6가 고치는 버그(`app.go:1478-1483`)다.
- `start.go:87-101`(`Shutdown`과 `Run`의 레이스)도 P0-6 소유다.

**결정 D2(사용자 확인 필요): 필드를 옮기는가**

- 후보 1(추천): `App`의 필드는 그대로 두고, 메서드를 새 파일과 새 비공개 타입으로 옮긴다. 새 타입은 필요한 의존만 인터페이스나 작은 구조체로 받는다. 테스트의 400개 참조가 그대로 유효하고 PR 충돌이 거의 없다. 단점은 `App`이 여전히 많은 필드를 가진다.
- 후보 2: 설계서 문구대로 필드를 `IngestRuntime`/`APINodeRuntime`으로 옮긴다. 구조는 깔끔하지만 테스트 참조 약 400곳을 고쳐야 하고 `pkg/app`을 건드리는 모든 병렬 브랜치와 충돌한다.
- 후보 1이 검증서의 "독립 단위 테스트 가능한 경계" 기준(Phase 1 행)을 만족하는지가 관건이다. 만족 기준을 이 문서에서는 "새 타입마다 `App` 없이 만든 생성자 테스트가 하나 이상 있다"로 정한다.

**하위 단계**

g0. 파일 이동만. 함수 본문을 바꾸지 않고 `app.go`를 책임별 파일로 옮긴다: `app_bootstrap.go`(`newApp`, `init*`), `app_run.go`(`Run`, `run`, `followHeads`), `app_shutdown.go`(`Shutdown`, `closeAfterFailedStart`), `app_multichain.go`(541-766), `app_api.go`(`initAPIServer`, `initRPCProxy`, `initContractVerifier`), `app_data.go`(`clearDataFolder`, `reindexData`), `app_archive.go`(`startRPCArchive`, `stopRPCArchive`). 안전망은 컴파일과 기존 테스트 전체다. `git diff -M`으로 이동만임을 보인다.

g1. MultiChainSupervisor. 대상은 `initMultiChainManager`(`:541`), `chainDBPath`, `chainFeatureOverrides`, `chainFeatures`, `chainAppConfig`(`:640`), `newChainIndexer`(`:685`), `chainIndexer`(`:715-766`), `chainNotifications`. 이 코드는 `App` 필드를 거의 읽지 않고 `a.config`, `a.logger`, `a.chainFailure`, `a.opsMonitor`만 쓴다(확인한 범위: 541-766줄). 새 비공개 타입 `multiChainSupervisor`가 `*config.Config`, `*zap.Logger`, 자식 App 생성 함수, 실패 정책을 받는다. 안전망: 기존 `multichain_test.go`, `multichain_declared_test.go`, `node_feed_test.go:243`, `prepared_state_test.go:209-216`, `observation_test.go:77-81`, `operations_test.go:25`, `multichain_notification_test.go`. 새 테스트: `App` 없이 `multiChainSupervisor`를 만들어 `chainAppConfig`가 전역 설정에서 자식 설정을 깊은 복사하는지(맵과 슬라이스 별칭 없음) 확인한다. 설계서의 "`chainAppConfig` 깊은 복사"는 현재 복사가 얕다면 행동 변경이 될 수 있다. 얕은 복사로 공유되는 필드(`Features` 맵 등)를 먼저 찾아 테스트로 특성화하고, 결과가 버그이면 P1이 아니라 P0-6의 후속으로 올린다(미확인: 현재 복사 깊이를 읽지 않았다. 구현 에이전트가 `app.go:640-684`를 읽고 판정한다).

g2. ManagedFeedAssembler. 대상은 `managed_feed.go`의 `initManagedFeed`(`:146`, 약 225줄)와 `initFetcher` 분기(`app.go:767-770`). 225줄 함수를 단계별 순수 함수로 나누고 `managedFeed` 구조 조립을 `managedFeedAssembler`로 분리한다. 안전망은 `managed_feed_test.go`(`:133` `TestManagedFeedAppShutdownJoinsBeforeDBClose` 포함), `feed_telemetry_test.go`, `execution_*_test.go`다. `INV-1`~`INV-4`(pool4, RPC5, 두 번의 EVM 실행, final canonical → fence → COMMIT → ACK)를 건드리는 순서를 바꾸지 않는다.

g3. BootstrapPipeline, IngestRuntime, APINodeRuntime. `newApp`(`:124-235`)의 단계 나열을 `bootstrapStep` 목록으로 바꾸고 모드별(`multichain`, `api`, `ingest/all`)로 목록을 고른다. 현재 `newApp`은 세 가지 `if/else`로 모드를 가르고 단계 사이 의존이 암묵적이다(`initStorageOnly` → `initEventBus` → `initNotificationService` → `initClient` → `testConnection` → `completeStorageInit` → `initFetcher` → `streamNotifications`). 목록으로 만들 때 순서를 한 줄도 바꾸지 않는다. `run()`(`:1147`)도 같은 모드 분기를 `runtime` 인터페이스(`Run(ctx) error`, `Stop()`)의 구현 셋으로 바꾼다. 안전망은 `role_test.go`, `pipeline_test.go`, `golden_test.go`다. 위험이 높은 이유: `run()`의 분기 순서(`multichain` → `executionFeed` → `streamRelay||fetcher==nil` → `managedFeed` → 기본)가 곧 모드 우선순위이고, 어느 하나만 순서가 바뀌어도 역할(`ingest`/`api`)이 뒤섞인다. 분기 우선순위 표 테스트를 먼저 쓴다.

g4. ShutdownCoordinator. 등록 순서의 역순으로 닫는 `closers` 목록을 만들고, 컴포넌트가 만들어질 때마다 닫는 함수를 등록한다. `Shutdown`과 `closeAfterFailedStart`가 같은 목록을 쓴다. 이 하위 작업은 동작이 바뀌는 곳이 있다. 지금 `closeAfterFailedStart`가 닫지 않는 것(notification, API, RPC proxy, verifier, multichain)이 닫히게 된다. 이는 P0-6의 수정 내용과 같다. 그러므로 P0-6이 먼저 머지돼 정상 종료 순서가 확정되고 실패 시작이 같은 순서를 쓰게 된 뒤에, 이 PR이 "두 경로를 한 목록으로 합치는 순수 구조 변경"으로 남는다. P0-6이 두 경로의 순서를 이미 같게 만들어 놓지 않았다면 이 PR을 시작하지 않는다. 안전망: 종료 순서를 기록하는 테스트(`closers`에 이름 기록 후 비교)를 먼저 쓴다. 새 동시성 코드가 있으면 새 케이스만 `-run`으로 지정해 `GOMAXPROCS=1 go test -race -count=200`을 통과한다. 구현은 역순 등록 대신 계약 순서의 고정 칸(`releaseSteps()`)에 `opened` 검사를 붙여 종료 순서를 그대로 지켰다. 이유는 [progress-g4.md](progress-g4.md) 4절과 README 결정 V2-P1-g4에 있다.

**GREEN 기준(g 전체)**

- 하위 작업마다 §3 공통 안전망이 통과한다. D2는 후보 2(필드 이동)로 정해졌다(보드 README 결정 기록). 테스트 참조는 기계적 치환만 하고 기댓값은 바꾸지 않는다.
- `app.go`는 `App` 구조체, `NewApp`, 공개 API만 남는다. 줄 수는 지침이다.
- `ShutdownCoordinator` 순서 테스트가 정상 종료와 실패 시작 둘 다 같은 순서를 확인한다.

---

## 5. 하위 작업별 안전망 요약

| 하위 작업 | 기존 테스트로 고정 | 먼저 쓸 새 특성화 테스트 |
| --- | --- | --- |
| a | `TestSchemaSnapshot`, `TestMethodsStayServed`, `TestFrontendDocuments` | 없음(`grep` 0건 증명) |
| b | `pkg/api` 테스트, 스냅샷 | 없음(astgraph/`grep` 증명) |
| c | `pkg/api/jsonrpc`, `pkg/fetch`, `pkg/app` | 운영 구성의 `eth_newPendingTransactionFilter` → 빈 배열, D1 후보 1이면 strict YAML 호환 |
| d | `internal/config` 전체, `cmd/cli` | 78개 환경 변수 골든, 기본값 골든, 검증 문구 표 |
| e1 | `role_test.go`, `multichain_test.go` | `ValidateConfig` 문구 표 |
| e2 | `chains_redact_test.go`, `multichain_test.go`, 프런트엔드 검증 | `ChainConfig` JSON 골든, 필드 매핑 전수 테스트 |
| f | `coupling_test.go`, `chain_identifiers_test.go` | 위반 픽스처, 기준선 스크립트 테스트 |
| g0 | 컴파일, `pkg/app` 전체 | 없음 |
| g1 | `multichain_*_test.go` | `App` 없이 만드는 `multiChainSupervisor` 테스트, 깊은 복사 특성화 |
| g2 | `managed_feed_test.go` | 단계 함수 단위 테스트 |
| g3 | `role_test.go`, `pipeline_test.go`, 골든 | 모드 분기 우선순위 표 |
| g4 | 종료 테스트 3종 | 종료 순서 기록 테스트(+ 새 케이스 CPU1/race/count200) |

## 6. 병렬 실행 가능 여부와 충돌

**서로 다른 파일만 건드려 병렬로 진행할 수 있는 묶음**

- {P1-a} ∥ {P1-f}. 파일이 겹치지 않는다(`Makefile`은 a가 `generate`/`tools`, f가 새 타깃이라 줄이 다르지만 같은 파일이므로 병합 충돌 가능성이 낮은 정도다).
- {P1-d} ∥ {P1-f} ∥ {P1-g0}. 각각 `internal/config`, `scripts`·`pkg/chains`, `pkg/app`만 건드린다. 단 d는 P0 머지가 선행이고 g0는 P1-e와 P0-6이 선행이다.

**직렬이어야 하는 쌍**

- P1-a → P1-b: `go.mod`, `go.sum`, `CLAUDE.md`가 겹친다.
- P1-b → P1-c: 설정 구조체의 소비자(`internal/eventbus`)가 사라져야 구조체 정리를 판단할 수 있다.
- P1-c → P1-d: 구조체를 지운 뒤에 파일을 나눈다.
- P1-d → P1-e → P1-g0 → g1 → g2 → g3 → g4: `internal/config`와 `pkg/app/app.go`가 겹친다.

**Phase 0과의 충돌**

| P0 작업(설계서 §2.3, §7 Phase 0 기준) | 겹치는 P1 하위 작업 | 겹치는 파일 |
| --- | --- | --- |
| P0-6 | P1-c | `pkg/api/jsonrpc/filter_manager.go:133-142` |
| P0-6 | P1-d | `internal/config/config.go:1805-1808` |
| P0-6 | P1-e2 | `internal/multichain/config.go:104-107` |
| P0-6 | P1-g0~g4 | `pkg/app/app.go:965-971`(`RoleIngest` `HealthOnly`), `:1478-1483`(`closeAfterFailedStart`), `pkg/app/start.go:87-101` |
| P0-2, P0-3 | P1-d, P1-g | `internal/config`(검증기·SMTP 설정이 있다면), `pkg/app/app.go:1062` `initContractVerifier`, `:407` `initNotificationService` |
| P0-4 | P1-c | `pkg/api/jsonrpc/methods_logs.go`, `server.go`, `filter_manager.go:283-289` |
| P0-1 | P1-f | `tools/astgraph` 기준선, `goleak` 테스트 파일(`pkg/app`), `.github/workflows/ci.yml` |
| P0-5 | 없음 | `pkg/chains/evm`, `pkg/source/rpc`, `x/stablenet/*`, `internal/features/address`. P1은 만지지 않는다 |

`v2-p0-*/plan.md`는 이 문서를 쓰는 시점에 없었다. 위 표는 설계서 §2.3과 §7에 적힌 파일 목록으로 추정한 것이다. 오케스트레이터가 P0 문서를 받은 뒤 파일 목록을 다시 대조해야 한다.

**Phase 3A와의 충돌**

- P3A는 `pkg/storage/postgres`만 다룬다. P1은 이 디렉터리를 건드리지 않는다. 겹칠 수 있는 곳은 `internal/config`의 `DatabaseConfig`/`PostgresConfig`(P1-d의 `database.go`)와 `pkg/app/store.go`(P1-g가 건드리지 않음)뿐이다.

## 7. 결정 대기와 위험 표시

- **D1**: Redis/Kafka 설정 키를 받아들이고 무시할지, 지울지(P1-c). 추천은 받아들이고 경고하는 것이다.
- **D2**: `App` 필드를 옮길지(P1-g). 추천은 옮기지 않는 것이다. 이유는 테스트 참조 약 400곳과 병렬 브랜치 충돌이다.
- **D3**: `ChainConfig` 정본 위치와 JSON 계약(P1-e2). 추천은 `internal/config`다.
- **D4**: `validateConfig` 중복 제거로 `--rpc flag` 안내문이 사라지면 안내문을 어디에 둘지(P1-e1).
- **위험 높음**: P1-e2(API 응답 JSON 계약), P1-g3(모드 우선순위), P1-g4(종료 순서, P0-6 의존). 이 셋은 한 PR에 다른 작업을 섞지 않는다.
- **설계서와 다른 점**: 설계서는 `processBlockMetadata`를 "데드코드"로 말하지만 두 곳에서 호출되는 빈 단계다. 데드코드 제거가 아니라 빈 호출 제거이며 `execution.go:113`은 실행 모드 경로이므로 INV-4 순서 밖에 있는지 확인한 뒤 지운다(`execution.go:113`의 호출은 `PrepareWriters` 다음, `publish` 앞이다. 빈 함수이므로 순서 영향이 없다고 읽었지만 구현 에이전트가 다시 확인한다).
- **설계서와 다른 점 둘째**: `internal/eventbus` 4,878줄 중 절반은 테스트다. "9,000+ LOC 데드코드"의 운영 코드 몫은 이보다 작다.

## 8. 완료 정의

- 하위 작업마다 `progress.md`에 브랜치, 커밋, 실행한 명령과 결과, 변경 패키지를 적는다.
- 하위 작업마다 `review.md`가 이 문서 대비 누락·오구현을 확인하고, `validation.md`가 §3 명령의 통과 수와 RED→GREEN 증거를 적는다.
- Phase 1이 끝났다는 판정은 검증서 §3 Phase 1 행의 GREEN 기준을 모두 확인한 뒤에만 한다. 미확인 항목은 `validation.md`에 "검증하지 않은 범위"로 남긴다.
