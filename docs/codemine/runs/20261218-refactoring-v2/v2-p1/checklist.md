# V2-P1 checklist

각 항목은 커밋 하나 크기다. 하위 작업 하나가 PR 하나다. 순서와 선행 조건은 [plan.md](plan.md) §2와 §6을 따른다.
구현 서브에이전트는 끝낸 항목을 `progress.md`에 옮기고 이 파일은 고치지 않는다.

## 공통(모든 하위 작업의 시작과 끝)

- [x] 기준 main과 브랜치를 `progress.md`에 적는다. P0 선행 작업의 머지 여부를 확인한다.
- [ ] plan §3 공통 명령을 기준 커밋에서 실행해 GREEN을 기록한다.
- [x] 끝날 때 같은 명령을 다시 실행한다. 골든, 스냅샷, `porttest` 기댓값 파일에 diff가 없는지 `git diff --stat`로 확인한다.
- [x] 새 외부 패키지가 없는지, `go.sum`에서 모듈이 늘지 않았는지 확인한다.
- [x] 비밀값, DSN, 사내 URL, 티켓 번호가 없는지 `grep`한다. `git add`는 경로를 명시한다.

## V2-P1-a gqlgen 제거

- [x] `grep -rn "schema.graphql\|gqlgen"`으로 `docs/`와 `.git/` 밖 일치를 기록한다.
- [x] `pkg/api/graphql/schema.graphql`을 지운다.
- [x] `tools/tools.go`를 지운다.
- [x] `Makefile`의 `generate`, `tools`, `.PHONY` 항목을 지운다.
- [x] `go.mod`에서 gqlgen을 지우고 `go mod tidy`를 실행한다. 새 모듈이 없음을 확인한다.
- [x] `CLAUDE.md` 27, 90, 196행을 고친다.
- [x] `TestSchemaSnapshot`, `TestMethodsStayServed`, `TestFrontendDocuments`를 `-update` 없이 실행한다.
- [x] `go build ./... && go vet ./... && make lint && make build-all`.

## V2-P1-b eventbus 제거

- [x] `internal/eventbus` import가 `pkg/api/health.go` 하나뿐임을 `grep`으로 다시 확인한다.
- [x] `pkg/api/health.go`를 지우고 빌드한다.
- [x] `internal/eventbus/`를 지운다.
- [x] `go mod tidy`로 go-redis와 kafka-go를 지운다. `grep -rn "go-redis\|kafka-go" go.mod go.sum`이 0건이다.
- [x] `CLAUDE.md:45,101`, `docs/ARCHITECTURE.md:92`를 고친다.
- [x] `make test-ci-short`, `make test-examples`, `make build-all`.

## V2-P1-c pending pool 외

- [x] 사용자 결정 D1(Redis/Kafka 설정 키)을 받는다. 결정이 없으면 설정 구조체 항목은 건너뛴다.
- [x] 특성화 테스트: 운영 구성에서 `eth_newPendingTransactionFilter` 뒤 `eth_getFilterChanges`가 빈 배열이다. 지금 코드에서 통과를 확인한다.
- [x] `filter_manager.go`에서 pendingPool 필드와 생성자·setter를 지운다.
- [x] `pending_pool.go`와 `pending_pool_test.go`를 지운다.
- [x] `processBlockMetadata`와 두 호출(`index_block.go:70`, `execution.go:113`)을 지운다.
- [x] D1 후보 1이면 strict YAML 호환 테스트와 경고 테스트를 먼저 쓴다.
- [x] D1에 따라 Redis/Kafka/TLS 설정 구조체와 기본값(`config.go:884-926`), 환경 변수(`:1363-1426`)를 정리한다.
- [x] `pkg/app/testdata/api/jsonrpc-methods.txt`가 바뀌지 않았음을 확인한다.

## V2-P1-d Config 분할

- [x] 68개 환경 변수 골든 테스트를 쓰고 분할 전 코드로 골든을 만든다.
- [x] 기본값 골든 테스트를 쓴다.
- [x] `Validate` 오류 문구 표 테스트에서 빠진 문구를 채운다.
- [x] (커밋 1) 파일 이동만 한다. 본문 변경 0줄, `git diff -M`로 확인한다.
- [x] (커밋 2) `LoadFromEnv`를 도메인별 함수로 나눈다. 호출 순서 불변.
- [x] (커밋 3) `Validate`를 도메인별 `validateX`로 나눈다. 순서와 문구 불변.
- [x] 골든과 `cmd/cli` 도움말·종료 코드 테스트가 같은 파일로 통과한다.

## V2-P1-e 검증 중복 제거와 ChainConfig 단일화

- [x] P0-6 머지를 확인한다.
- [x] `ValidateConfig` 입력→문구 표 테스트를 쓴다.
- [x] `validateConfig`를 `databases(cfg)`와 `ReadOnly` 검사로 줄인다. D4 해당 문구를 확인한다.
- [x] 사용자 결정 D3을 받는다.
- [x] `multichain.ChainConfig` JSON 골든과 필드 매핑 전수 테스트를 쓴다(통과 확인).
- [x] 단일 타입으로 합치고 `app.go:541-566` 복사 코드를 `orDefault` 적용만 남긴다.
- [x] 검증 규칙 둘을 합치되 검사 순서와 문구를 유지한다.
- [x] `chains_redact_test.go`, 프런트엔드 검증, REST 응답 테스트가 `-update` 없이 통과한다.

## V2-P1-f AST 경계 게이트

- [x] `coupling_test.go`의 검사 함수를 분리하고 위반 픽스처 테스트를 쓴다(확장 전 코드에서 놓치는 것을 확인).
- [x] `chainNeutral`에 `execution`, `nodefeed`, `stream`, `declared`, `../execwire`를 더한다.
- [x] 식별자 정규식을 단어 경계로 확장하고 한도 파일을 갱신한다. 운영 코드 변경 0임을 확인한다.
- [x] `scripts/check_ast_boundaries.py`와 기준선 파일, 스크립트 테스트를 쓴다.
- [x] 순환 import 0건과 컨텍스트 DAG 규칙을 구현한다. 미구현 규칙은 `--list`에 표시한다.
- [x] `.github/workflows/ci.yml`에 단계 하나, `Makefile`에 `check-ast`를 더한다. 소요 시간을 측정해 기록한다.
- [x] `ci_scope.py`가 새 스크립트 변경을 코드 변경으로 분류하는지 확인한다.

## V2-P1-g App 분해

- [x] 사용자 결정 D2를 받는다. 후보 B로 정했다(README 결정 기록 2026-12-18 V2-P1 D2).
- [x] (g0) 파일 이동만 한다. `git diff -M`으로 확인하고 `pkg/app` 전체 테스트를 통과한다.
- [x] (g1) `multiChainSupervisor`를 추출한다. `App` 없이 만드는 테스트와 깊은 복사 특성화를 먼저 쓴다.
- [x] (g2) `initManagedFeed`를 단계 함수와 `managedFeedAssembler`로 나눈다.
- [x] (g3) 모드 분기 우선순위 표 테스트를 먼저 쓴다. `bootstrapStep` 목록과 `runtime` 구현으로 바꾼다.
- [x] (g4) P0-6 머지와 두 종료 경로의 순서 일치를 확인한다.
- [x] (g4) 종료 순서 기록 테스트를 먼저 쓴다. 새 케이스만 `-run`으로 지정해 `GOMAXPROCS=1 go test -race -count=200`을 한 번 통과한다.
- [x] (g4) `closers` 목록을 도입하고 `Shutdown`과 `closeAfterFailedStart`가 같은 목록을 쓰게 한다.
- [x] 종료 테스트 3종(`TestOperationsShutdownJoinsStatsBeforeStoreClose`, `TestManagedFeedAppShutdownJoinsBeforeDBClose`, `TestObservationAppMultiChainOwnedPostgresShutdown`)이 통과한다.

## Phase 1 마감(검증 서브에이전트)

- [x] `go build ./... && go vet ./...`, `GOTOOLCHAIN=go1.26.8 make lint`.
- [x] `make test-ci-short && make test-ci-postgres-short && make test-examples`.
- [x] `go.mod`에 go-redis, kafka-go, gqlgen이 없다.
- [x] `check_ast_boundaries.py` 신규 위반 0건.
- [x] 검증서 §3 Phase 1 행의 항목마다 증거를 `validation.md`에 적는다.
