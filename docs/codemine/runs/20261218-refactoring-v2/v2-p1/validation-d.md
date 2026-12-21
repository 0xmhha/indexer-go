# V2-P1-d 검증: Config 분할

## 1. 기준

- 브랜치 `refactor/split-config`, head `25ea7ece`에서 실행했다. 기준 커밋은 `d492863c`다.
- 로컬 Go는 `go1.26.12`다. 린트만 `GOTOOLCHAIN=go1.26.8`로 돌렸다.
- 새 모듈을 받지 않았다. 모듈은 로컬 캐시만 썼다.
- 실수로 `git fetch --dry-run`을 한 번 실행했다. 출력이 없었고 ref는 바뀌지 않았다. 로컬 `origin/main`의 reflog에서 마지막 갱신은 21:42의 `fetch -q origin`이다. 이 갱신은 이 검토가 한 것이 아니다.
- 변이는 실행 직후 모두 되돌렸다. 매번 `git diff --quiet`로 되돌림을 확인했다.

---

## 2. 게이트 결과

| 명령 | 결과 |
| --- | --- |
| `go build ./...` | 통과 |
| `go vet ./...` | 통과 |
| `GOTOOLCHAIN=go1.26.8 make lint` | `0 issues.`, 종료 코드 0 |
| `go test -count=1 ./internal/config/... ./cmd/...` | 테스트가 있는 7개 패키지 모두 ok(`internal/config`, `cmd/cli`, `cmd/execution-blobs`, `cmd/execution-state-proofs`, `cmd/flags`, `cmd/indexer`, `cmd/indexer-inspect`) |
| `go test -count=1 ./pkg/app/ -run 'Config\|Role\|Help\|Exit\|Validate\|MultiChain'` | ok. PASS 23개, SKIP 4개 |
| `GOFLAGS=-count=1 make test-examples` | 종료 코드 0. `projectarc` ok, `examples/receipts` ok(13.319s) |
| `make check-ast` | 종료 코드 0. 스크립트 테스트 31개 OK, `154 packages, 75 in a context, 674 import edges: 0 new violations, 0 baseline entries gone` |
| `betterleaks git . --log-opts=d492863c..HEAD` | `no leaks found` |

- `pkg/app`의 SKIP 넷은 모두 환경 변수로 켜는 기존 조건부 테스트다.
  - `TestExecutionIngressOwnerRefusesConfigRemovalBeforeRPCAndAPI`
  - `TestLiveRPCMultiChainIsolation`
  - `TestObservationAppMultiChainOwnedPostgresShutdown`
  - `TestRetentionProducerHelper`

---

## 3. 분할 전 코드에서 골든 확인

- `git archive 62bd1fb1`을 스크래치 디렉터리에 풀었다. 이 커밋의 `internal/config` 비테스트 파일은 `config.go`(1,748줄), `execution.go`, `strict.go` 셋뿐이다. 분할 전 코드다.
- 거기서 `go test -count=1 ./internal/config/...`를 `-update` 없이 돌렸다. `ok`였다.
- `git diff 62bd1fb1 HEAD -- internal/config/testdata internal/config/characterization_test.go internal/config/validate_messages_test.go internal/config/config_test.go`는 비어 있다.
- 그래서 같은 골든과 같은 테스트가 분할 전후에 모두 통과한다.
- `env-vars.golden`의 변수 항목은 68개다. `env-errors.golden`은 43개다. `env.go`의 `Errorf`도 43개다.

---

## 4. 이동 증명 재현

| 비교 | 기준(`d492863c` `config.go`) | 분할 후(`c067785e` 비테스트 12개) | 결과 |
| --- | --- | --- | --- |
| import·package·빈 줄을 뺀 정렬 줄 | 1,631 | 1,631 | 같음 |
| 최상위 선언(이름, doc 포함 원문 해시) | 57 | 57 | 차이 0 |
| 선언 밖 주석 | 0 | 0 | 같음 |
| `go doc -all` 출력 | 641줄 | 641줄 | 같음 |
| `Errorf(` 원문(head 기준) | 104 | 104 | 같음 |

- 선언 비교는 `go/parser`로 만든 스크래치 프로그램으로 했다. 저장소에는 넣지 않았다.

---

## 5. 변이 시험

각 변이는 파일 하나를 고치고 `go test -count=1 ./internal/config/`를 돌린 뒤 `git checkout`으로 되돌렸다.

| 번호 | 변이 | 결과 | 실패한 테스트 |
| --- | --- | --- | --- |
| M1 | 디스패처에서 `loadOutboxEnv`와 `loadPollEnv` 순서를 바꾼다 | 잡힘 | `TestLoadFromEnvErrorOrder` |
| M2 | `"chunk size must be positive"` 문구를 바꾼다 | 잡힘 | `TestValidateMessages/chunk_size`, `TestValidateCheckOrder/chunk_size_before_eventbus_type`, 기존 `TestConfigValidation/invalid_chunk_size` |
| M3 | `INDEXER_API_MAX_OFFSET` 읽기 블록을 지운다 | 잡힘 | `TestEnvVarTableMatchesSource`, `TestLoadFromEnvGolden`, `TestLoadFromEnvErrorsGolden`, `TestLoadFromEnvErrorOrder`, 기존 `TestConfig_MaxOffset` |
| M4 | 디스패처에서 `validateLog`와 `validateIndexer` 순서를 바꾼다 | 잡힘 | `TestValidateCheckOrder/log_format_before_queue_limits` |
| M5a | `env.go`에 `os.Getenv("INDEXER_NEW_TEST_VAR")`를 더한다 | 잡힘 | `TestEnvVarTableMatchesSource` |
| M5b | `api.go`에 같은 `os.Getenv`를 더한다 | **놓침** | 없음(review-d D1) |
| M5c | `env.go`에 `os.LookupEnv("INDEXER_NEW_TEST_VAR")`를 더한다 | **놓침** | 없음(review-d D1) |
| M6 | `validateIndexer` 안에서 workers와 chunk size 검사를 바꾼다 | 잡힘 | `TestValidateCheckOrder/workers_before_chunk_size` |
| M7 | 디스패처에서 `validateRPCEndpoint`와 `validateMultiChain`을 바꾼다 | 통과 | 동등 변이다. 두 검사는 `MultiChainMode()`로 배타적이다 |
| M8 | `validateExecution` 안에서 풀 검사와 rate 검사를 바꾼다 | **놓침** | 없음(review-d D2) |
| M9 | `INDEXER_WORKERS` 오류의 `%w`를 `%v`로 바꾼다 | 놓침 | 문구가 같아 관찰되지 않는다(review-d 참고) |
| M10 | `validateMultiChain` 안에서 id 형식 검사와 중복 검사를 바꾼다 | **놓침** | 없음(review-d D2) |
| M11 | `loadFinalityEnv` 안에서 `INDEXER_CONFIRMATIONS`와 `INDEXER_ORPHAN_RETENTION` 읽기를 바꾼다 | 잡힘 | `TestLoadFromEnvErrorOrder` |

- 요청받은 네 가지(M1, M2, M3, M4)는 모두 잡혔다.
- 놓친 M8과 M10은 이 PR이 바꾸지 않은 함수 내부 순서다. M5b와 M5c는 표 완전성 검사의 범위 문제다.
- 순서 쌍 무의미 여부는 임시 테스트 `zz_vacuity_probe_test.go`로 셌다. 61쌍 중 21쌍이다. 실행 뒤 파일을 지웠다.
- 마지막 변이 뒤 `git status --short`가 비어 있었다.

---

## 6. 머지 준비

| 항목 | 결과 |
| --- | --- |
| 로컬 `origin/main` | `c5168e92`(#310) |
| `git merge-tree --write-tree origin/main HEAD` | 종료 코드 0, 트리 `578c1dcb`, 충돌 없음 |
| #310이 바꾼 경로 | `pkg/storage/postgres`와 `docs/codemine/.../v2-p3a`. `internal/config`와 `v2-p1`은 건드리지 않는다 |
| 병합 트리에서 `go build ./...` | 통과 |
| 병합 트리에서 `go vet ./internal/config/ ./pkg/app/` | 통과 |
| 병합 트리에서 `go test -count=1 ./internal/config/...` | ok |
