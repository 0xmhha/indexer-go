# V2-P1-a, V2-P1-b 독립 검토

## 1. 대상과 결론

- 브랜치 `refactor/remove-gqlgen-and-eventbus`를 main `50fc3bf`(V2-P0-6 머지) 위로 rebase했다. 충돌은 없었다.
- rebase 뒤 커밋은 `40f1874`(P1-a), `aa995a1`(P1-b), `6709f01`(진행 기록), `e020943`(go mod tidy)이다.
- 구현자의 기록을 믿지 않고 코드, `git grep`, `go list`, 모듈 캐시 소스로 다시 확인했다.
- 판정은 **머지 가능**이다. 수정 필요 항목은 없다. 낮은 등급의 기록 사항과 범위 밖 항목만 남는다.

---

## 2. 제거한 심볼이 남아 있지 않은지

### P1-a: gqlgen, `schema.graphql`, `tools/tools.go`

- `git grep -E 'gqlgen|schema\.graphql|tools/tools\.go|make generate|make tools|99designs|gqlparser'`의 일치는 `docs/analysis`, `docs/codemine`, `go.sum` 밖에서 0건이다.
- 대상에는 `.github/workflows/ci.yml`, `Dockerfile`, `deployments/*/Dockerfile.draft`, `scripts/`, `Makefile`, `AGENTS.md`, `CONTRIBUTING.md`, `README.md`, `docs/CI.md`가 들어 있다.
- `//go:generate` 지시는 저장소에 없다.
- `make -n generate`는 `No rule to make target 'generate'`로 끝난다.
- `make -n tools`는 `Nothing to be done for 'tools'`다. 같은 이름의 `tools/` 디렉터리가 있기 때문이다. plan 4절 a의 GREEN 문구("No rule")와 글자는 다르지만 실행되는 레시피가 없으므로 깨진 타깃은 아니다.
- `make help`에 `generate`, `tools`, `gqlgen`이 나오지 않는다.
- `pkg/api/graphql`에는 `schema_*.go` 16개가 남아 있고, 런타임 스키마는 이 파일들이 만든다. `TestSchemaSnapshot`이 `-update` 없이 통과했다(validation-ab.md 2절).
- 판정: OK.

### P1-b: `internal/eventbus`, go-redis, kafka-go, `pkg/api/health.go`

- `git grep -E 'internal/eventbus|go-redis|kafka-go|segmentio|NewHealthChecker|DetailedHealth|ComponentHealth|ChainHealth|HealthMetrics|DependencyHealth'`의 남은 일치는 아래뿐이다.
  - `internal/multichain/health.go:12`의 `HealthChecker`와 `internal/multichain/manager.go:61`의 호출: plan이 말한 별개 타입이고 살아 있는 코드다.
  - `docs/ARCHITECTURE.md:92`: 제거 사실을 적은 새 문장이다.
  - `tools/astgraph/coupling.py:45`: 시드 목록 문자열 `internal/eventbus.NewLocalEventBus`. 같은 줄의 `pkg/adapters/factory.NewFactory`처럼 이미 없는 시드다. `coupling.py:46-47`이 없는 시드를 `(missing)`으로 출력하므로 스크립트가 깨지지 않는다.
  - `verification/native-preflight/gates.log:24,158,357,491`: 과거 실행 로그다.
- `pkg/api/server.go:392`의 `EventBusHealthInfo`는 `health.go`와 별개이고 그대로 남아 있다.
- 여섯 모듈 모두 `go build ./...`, `go vet ./...`가 통과한다. vet은 테스트 파일도 컴파일하므로 테스트에 남은 참조도 없다.
- `Makefile:28`의 `GOGET` 변수는 지운 `tools` 타깃만 쓰던 것이라 이제 쓰이지 않는다. 동작에 영향은 없다.
- 판정: OK. `coupling.py:45`와 `GOGET`은 낮은 등급 기록으로 둔다.

---

## 3. 마지막 커밋 `e020943`(go mod tidy)

### main이 tidy 상태가 아니었다는 근거

main에서 오프라인 `go mod tidy -diff`는 실패한다. `tools/tools.go`(빌드 태그 `tools`)가 gqlgen을 import하는데 gqlgen 소스가 모듈 캐시에 없기 때문이다. 그래서 직접 비교 대신 아래 세 사실로 판단했다.

- main의 `x/stablenet/consensus/independent.go:16`이 `github.com/supranational/blst/bindings/go`를 직접 import한다. 그런데 main `go.mod`는 blst를 `// indirect`로 적었다. tidy는 이 표시를 항상 고친다.
- main `go.mod`는 `golang.org/x/tools v0.37.0`을 직접 의존으로 적었다. 루트 모듈의 `.go` 파일 중 x/tools를 import하는 곳은 없다. 유일한 사용처 `tools/astgraph/main.go:24`는 별도 모듈이다.
- main의 `go mod graph`에서 `github.com/99designs/gqlgen@v0.17.81`이 `golang.org/x/net@v0.44.0`을 요구한다. main `go.sum:323-324`에도 x/net v0.44.0이 있다. 그러나 main `go.mod`에는 x/net 줄이 없었다.

x/crypto가 오른 경로는 다음과 같다. main에서 x/net v0.44.0은 가지치기된 gqlgen, x/tools 그래프를 통해서만 선택됐다. 그래서 x/net 자신의 `go.mod`(x/crypto v0.42.0 요구)는 읽히지 않았다. tidy가 x/net을 루트 `go.mod`에 적자 그 요구가 읽혀 x/crypto가 v0.42.0으로 선택됐다. tidy는 이미 선택된 x/net 버전을 낮추지 않는다.

### 다른 버전이 바뀌지 않았는지

- 브랜치에서 오프라인 `go mod tidy -diff`는 종료 코드 0이고 diff가 비어 있다. `examples/receipts`, `examples/chainprofile`, `tools/astgraph`도 같다.
- `go list -deps -test -f '{{.Module.Path}} {{.Module.Version}}' ./...`로 빌드에 실제로 들어가는 모듈을 main과 브랜치에서 뽑아 비교했다.
  - 루트: 93개 → 85개. 빠진 것은 go-redis, kafka-go, go-rendezvous, klauspost/compress, pierrec/lz4, xdg-go/pbkdf2, scram, stringprep이다. 버전이 바뀐 것은 `golang.org/x/crypto v0.37.0 → v0.42.0` 하나다.
  - `examples/receipts`, `examples/chainprofile`: 루트와 같은 목록이 빠지고 x/crypto만 바뀌었다.
  - `execwire`, `x/stablenet/executor`, `tools/astgraph`: 차이 없음.
- `go.sum`에 새로 생긴 줄은 x/crypto v0.42.0, `allegro/bigcache`, `mattn/go-colorable v0.1.13`이다. 뒤의 둘은 그래프 검증용 `go.mod` 해시이고 빌드 패키지 목록에는 나오지 않는다.
- examples의 `go.sum`에 생긴 `cpuguy83/go-md2man/v2 v2.0.6`, `golang.org/x/net v0.44.0` 줄도 해시뿐이고 선택 버전은 바뀌지 않았다.

### x/crypto 상향이 동작을 바꾸는지

- 빌드에 들어가는 x/crypto 패키지는 `cryptobyte`, `cryptobyte/asn1`, `curve25519`, `hkdf`, `pbkdf2`, `sha3` 여섯 개다(테스트 포함 목록과 같다).
- 가져오는 곳은 go-ethereum(`sha3` 등), `jackc/pgx/v5/pgconn`(`pbkdf2`, SCRAM 인증), `pion/dtls/v2`다(`go mod why -m golang.org/x/crypto`).
- 모듈 캐시의 v0.37.0과 v0.42.0을 `diff -r`로 비교했다. `pbkdf2`, `sha3`, `hkdf`, `cryptobyte`는 바이트 단위로 같다.
- 다른 곳은 `curve25519/curve25519.go:39`의 panic 메시지 한 줄뿐이다(`"internal error: scalarBaseMult was not 32 bytes"` → `err.Error()`). 정상 경로의 결과는 같다.
- x/crypto는 Go 팀의 공식 모듈이고 새 모듈이 그래프에 들어온 것도 아니다. x/net v0.44.0은 main 그래프와 `go.sum`에 이미 있었다.
- 판정: OK. 이 상향은 받아들일 수 있다.

### plan 문구와의 관계

- plan 4절 a GREEN은 "다른 모듈 버전은 그대로"이고, 단계 4는 "새 require가 생기면 멈추고 보고한다"이다.
- 이 커밋은 x/crypto 버전을 바꾸고 `require golang.org/x/net v0.44.0 // indirect` 줄을 새로 만들었다. 글자로는 두 문구에 어긋난다.
- 다만 둘 다 main 그래프가 이미 고른 버전을 `go.mod`에 드러낸 결과다. 사용하는 코드가 같다는 것도 위에서 확인했다. 오케스트레이터가 이미 보고한 변경이므로 차단 사유로 보지 않는다.
- `go.mod:31`의 x/net이 별도 `require` 블록에 있고, `go.mod:92`의 blst가 직접 의존인데 indirect 블록 안에 있다. tidy 출력 그대로이며 모양만의 문제다.

---

## 4. 결정 D1: Redis/Kafka 설정 키 유지

- 이 브랜치는 `internal/config`를 건드리지 않았다(`git diff --stat main...HEAD -- internal/config` 출력 없음).
- `internal/config/config.go:420-423`의 `EventBus.Redis`, `EventBus.Kafka` 필드와 `:427` `EventBusRedisConfig`, `:457` `EventBusKafkaConfig`가 남아 있다.
- 기본값(`:884`, `:906`)과 환경 변수 읽기(`:1363` 이후 `INDEXER_EVENTBUS_REDIS_*`)도 남아 있다. 기존 설정 파일은 strict YAML에서도 그대로 읽힌다.
- `UnsupportedSettings`(`config.go:1784-1788`)는 `eventbus.type`이 `local`이 아니면 경고한다.
- 판정: OK. `eventbus.redis.enabled: true`에 `type: local`이면 경고가 없다. 이것은 main과 같은 동작이고 D1의 세부 구현은 P1-c 범위다.

---

## 5. 문서 수정

- `CLAUDE.md:27`: "not gqlgen"을 지웠다. 정확하다.
- `CLAUDE.md:45`: `eventbus/`와 "(eventbus: Local/Redis/Kafka adapters, not wired)"를 지웠다. 정확하다.
- `make generate` 문단과 "`internal/eventbus` ... not wired" 항목을 지웠다. 정확하다.
- `CLAUDE.md:193`: "(gqlgen is pinned as a tool only)"를 지웠다. 정확하다.
- `CLAUDE.md:147`의 "`eventbus.type` other than local ... reported at startup"은 바꾸지 않았고 여전히 맞다.
- `docs/ARCHITECTURE.md:92`: "연결되지 않았던 Redis/Kafka 어댑터(`internal/eventbus`)는 제거했다"로 고쳤다. 사실과 맞다.
- 판정: OK.

---

## 6. 낮은 등급 기록과 범위 밖

| 항목 | 위치 | 판정 |
| --- | --- | --- |
| 진행 기록이 rebase와 tidy 이전 상태를 적고 있다(기준 `5a986be`, "tidy를 하지 못했다", 전이 의존이 남았을 수 있다) | `v2-p1/progress-ab.md:5`, `:37-41` | 낮음. `e020943`으로 해소됐다. 오케스트레이터가 갱신하면 된다 |
| 쓰이지 않는 `GOGET` 변수 | `Makefile:28` | 낮음. 동작 영향 없음 |
| astgraph 시드에 지운 함수 이름이 남음 | `tools/astgraph/coupling.py:45` | 범위 밖. P1-f에서 함께 정리할 수 있다 |
| `docs/CONFIG.md`가 Redis/Kafka 백엔드를 고를 수 있는 것처럼 적고 있다 | `docs/CONFIG.md:405`, `:426-449` (`:23`은 연결 안 됨을 적음) | 범위 밖. main부터 있던 문구이고 D1 문서화는 P1-c에서 한다 |
| `make -n tools`가 "No rule"이 아니라 "Nothing to be done" | `tools/` 디렉터리 | 낮음. 레시피가 없으므로 깨진 타깃이 아니다 |

---

## 7. 종합 판정

- P1-a: OK.
- P1-b: OK.
- `e020943` tidy: OK. x/crypto 상향은 사용하는 코드가 같아 받아들인다.
- D1: OK.
- 문서: OK.
- 머지 판정: **머지 가능**. 단 PR CI의 short 테스트 job이 통과해야 한다.
- 로컬 `make test-ci-short`는 `x/arc/ingress` helper timeout 하나로 `EXIT=2`였다. 부하 때문이라는 근거는 `validation-ab.md` 3절에 있다.
