# V2-P1-a, V2-P1-b 진행 기록

## 1. 브랜치와 커밋

- 워크트리: `.claude/worktrees/agent-a4ddd8e6cec2a6523`
- 브랜치: `refactor/remove-gqlgen-and-eventbus` (기준 main 5a986be)
- `aac4bad` refactor: remove unused gqlgen schema and tooling
- `9e6ad85` refactor: remove unwired eventbus package and HealthChecker
- 푸시와 PR은 하지 않았다.

## 2. 참조가 없다는 증거

- gqlgen: 저장소(docs 제외)에서 `schema.graphql`과 `gqlgen`을 grep했다. 일치는 `Makefile`, `tools/tools.go`, `go.mod`/`go.sum`, `CLAUDE.md` 3곳뿐이었다. `execution_snapshot.go`의 일치는 변수명 `schema`다.
- gqlgen 설정 파일(`gqlgen.yml`)은 git에 없다.
- `internal/eventbus` import: `pkg/api/health.go` 하나뿐이었다.
- `health.go`의 심볼(`HealthChecker`, `DetailedHealth` 등)은 `pkg/api` 밖에서 쓰이지 않는다. `internal/multichain`의 `HealthChecker`는 별개 타입이라 그대로 뒀다.
- go-redis, kafka-go는 `internal/eventbus` 안에서만 import됐다.
- go.mod가 있는 모듈은 6개다. 루트, `execwire`, `tools/astgraph`, `examples/receipts`, `examples/chainprofile`, `x/stablenet/executor`.
- 두 example 모듈의 go.mod에 go-redis와 kafka-go가 indirect로 있어 같이 지웠다. gqlgen은 루트에만 있었다.

## 3. 변경 내용

- P1-a: `schema.graphql`, `tools/tools.go` 삭제. `Makefile`의 `generate`, `tools` 타깃과 `.PHONY` 항목 삭제. `go.mod`의 gqlgen require 삭제. `CLAUDE.md` 3곳 수정.
- P1-b: `internal/eventbus/`, `pkg/api/health.go` 삭제. go-redis, kafka-go require 삭제(루트와 examples 2곳). `CLAUDE.md`와 `docs/ARCHITECTURE.md` 수정.
- Redis/Kafka 설정 구조체는 건드리지 않았다(P1-c, 결정 D1).

## 4. 실행한 명령과 결과

- `go build ./...`, `go vet ./...`: 통과.
- 모듈별 `go build ./...`(examples 2개, execwire, x/stablenet/executor, tools/astgraph): 통과.
- `go test ./pkg/api ./internal/multichain`: 통과.
- `TestSchemaSnapshot`, `TestMethodsStayServed`, `TestFrontendDocuments`, `TestGolden`: `-update` 없이 통과. testdata는 바뀌지 않았다.
- `GOTOOLCHAIN=go1.26.8 make lint`: 0 issues.
- `make test-examples`: 통과.
- `make test-ci-short`: 아래 5절.

## 5. 하지 못한 것과 주의

- `go mod tidy`는 오프라인(GOPROXY=off)에서 모듈 그래프를 다 풀지 못한다(go-winio, gohashtree 등 조회 실패). `-e`로 돌리면 go.sum이 약 190줄 잘려서 쓰지 않았다.
- 대신 go.mod의 require와 go.sum의 해당 모듈 줄만 손으로 지웠다. gqlgen, go-redis, kafka-go만 쓰던 전이 의존(go.sum 줄, 일부 indirect require)은 남아 있을 수 있다.
- 네트워크가 되는 환경에서 `go mod tidy`를 한 번 돌려 정리해야 한다. 이것은 확인하지 못했다.
- `go.mod`에서 `fastcache` 줄이 정렬 위치로 옮겨졌다(tidy -e 부작용, 내용 변화 없음).
- `make -n tools`는 "Nothing to be done"이다. `tools/` 디렉터리가 있어서 생기는 현상이며 타깃은 없다.

## 6. make test-ci-short 결과

- 실제 종료 코드는 `EXIT=2`다.
- 실패는 `x/arc/ingress`의 `TestMaintenanceUnfinishedReleaseBlocksStartupAndResume` 하나다(10초 데드라인 초과, `signal: killed`).
- 다른 에이전트가 같은 호스트에서 무거운 테스트를 돌리는 중이었다. 이 영역은 변경하지 않았다.
- 같은 테스트를 단독으로 돌리면 통과한다(`ok x/arc/ingress 4.155s`).
- 첫 번째 전체 실행에서도 같은 패키지의 비슷한 테스트가 데드라인으로 실패했다. 그 로그는 공유 `$TMPDIR/ci.log`를 다른 에이전트가 덮어써서 내 것인지 확인하지 못했다.
- 그 밖의 패키지는 모두 `ok`였다.

## 오케스트레이터 후속

- 구현 뒤 오케스트레이터가 세 모듈에서 `go mod tidy`를 돌려 커밋했다. `golang.org/x/crypto`가 v0.42.0으로 올라간 근거는 `review-ab.md` 3절에 있다.
- 리뷰가 찾은 `Makefile`의 쓰지 않는 `GOGET` 변수를 지웠다.
