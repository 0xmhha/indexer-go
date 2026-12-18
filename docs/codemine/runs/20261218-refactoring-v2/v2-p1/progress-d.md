# V2-P1-d 진행 기록

## 1. 브랜치와 커밋

- 브랜치: `refactor/split-config` (기준 `origin/main` d492863c, P1-c #309 포함)
- 커밋 네 개
  - `test: pin config env loading, defaults and validation messages`
  - `refactor: split internal/config into domain files`
  - `refactor: split LoadFromEnv into per-domain loaders`
  - `refactor: split Config.Validate into per-domain checks`
- 푸시와 PR은 하지 않았다.

## 2. 안전망 (분할 전 코드로 만들어 먼저 커밋)

- 환경 변수는 68개다. plan의 78개는 P1-c가 Redis/Kafka 변수를 지우기 전 숫자다.
- `characterization_test.go`가 변수 표 하나(`envVars`)를 기준으로 다섯 가지를 고정한다.
  - `env-vars.golden`: 변수마다 혼자 설정했을 때 바뀌는 `Config` 필드와 값.
  - `env-all.golden`: 68개를 모두 설정한 `Config` 전체.
  - `env-errors.golden`: 값을 파싱하는 43개 변수의 오류 문구 원문.
  - 읽는 순서: 값을 모두 잘못 주고 하나씩 고치면 표 순서대로 오류가 나온다.
  - 표 완전성: 소스가 읽는 변수와 표가 서로 어긋나면 실패한다.
- `defaults.golden`은 `NewConfig()`와 `(&Config{}).SetDefaults()` 전체를 JSON으로 고정한다.
- `validate_messages_test.go`는 `Validate` 오류 경로 67개를 정확한 문구로 고정한다. 65개는 표, 2개는 맵 순회 순서나 다른 패키지 문구에 기대서 따로 검사한다.
- 같은 파일의 `TestValidateCheckOrder`는 인접한 두 경우를 함께 깨뜨려 앞선 검사의 문구가 나오는지 본다. 61쌍이다.
- 테스트 값은 모두 가짜다(`*.test`, `fake-*`, `/fake/...`).

## 3. 순서와 우선순위

- 같은 필드를 쓰는 변수 쌍은 없다. 변수마다 바뀐 필드 경로가 서로 겹치면 테스트가 실패하게 해 두었다.
- 읽는 순서는 오류가 둘 이상일 때 무엇이 먼저 나오느냐로만 드러난다. 위 순서 테스트가 고정한다.
- `LoadFromEnv` 앞부분은 도메인이 섞여 있다(RPC, 인덱서, 이벤트 버스, RPC가 번갈아 나온다). 순서를 바꾸지 않으려고 그 구간을 읽는 순서대로 잘랐다. 그래서 이벤트 버스와 인덱서는 로더가 둘씩이다.
- `Validate`도 같은 이유로 RPC 검사가 `validateRPCEndpoint`, `validateMultiChain`, `validateRPC` 셋으로 나뉜다.
- `Validate`에서 서로 배타적인 세 쌍(`rpc endpoint`과 멀티체인, DB 드라이버 switch)은 순서 쌍 검사에서 뺐다.

## 4. 커밋 1이 이동만 했다는 증거

- 원래 `config.go`에서 `import` 블록과 빈 줄을 뺀 1,631줄을 정렬해 새 파일 열두 개를 합친 결과와 비교했다. 두 목록이 같다.
- 선언은 Go AST로 잘라 글자 그대로 옮겼다. 바뀐 것은 파일마다 새로 쓴 `package`와 `import` 블록뿐이다.
- `git diff -M --stat`은 `config.go` -1,527줄, 새 파일 열한 개 +1,593줄을 보인다.
- 새 파일: `rpc.go`, `database.go`, `indexer.go`, `api.go`, `multichain.go`, `notifications.go`, `eventbus.go`, `removed.go`, `defaults.go`, `env.go`, `validate.go`.
- 이동 뒤 `go build`와 골든이 그대로 통과했다.

## 5. 게이트

- `go build ./...`, `go vet ./...`: 통과
- `make lint`: 0 issues
- `go test ./internal/config/... ./cmd/...`: 전부 ok
- `go test ./pkg/app/ -run 'Config|Role|Help|Exit|Validate|MultiChain'`: ok
- `make test-examples`: ok
- `scripts/check_docs.py`: 오류 0. `make check-ast`: 새 위반 0
- 세 리팩토링 커밋마다 골든을 `-update` 없이 돌려 통과시켰다.

## 6. plan과 다른 점

- 변수 개수가 78개가 아니라 68개다(P1-c 이후).
- 기본값 골든과 환경 변수 골든 파일 이름이 plan과 다르다. `env-all.golden` 외에 변수별 `env-vars.golden`을 더했다.
- `validate.go`의 `UnsupportedSettings`와 `splitList` 위치는 plan 목록을 따랐다. 선언적 환경 변수 표는 만들지 않았다.
- `WatchlistConfig`, `ResilienceConfig`, `RemovedSection`은 plan에 파일이 없어 `removed.go`에 모았다.
- `execution.go`의 `validateExecution`은 옮기지 않았다.
- 이 PR은 실제 파싱 코드를 바꾸지 않았다. 순서 때문에 도메인 하나가 로더 여럿으로 갈라진 것이 plan이 말한 "도메인별 함수"와 다른 유일한 부분이다.
