# V2-P0-4 세 번째 검증

검증한 커밋은 `fix/api-dos-guards`의 `edd7d0c`다. main `633962e` 위에 있다.
로컬 Go는 `go1.26.12`다. lint만 `GOTOOLCHAIN=go1.26.8`로 돌렸다.
Go 명령은 샌드박스 밖에서 돌렸다. 로그는 `$TMPDIR/v2-p0-4-review3-<이름>.log`에 남겼다.
지시대로 `make test-ci-short`는 돌리지 않았다.

## 1. 실행 결과

| 명령 | 결과 |
| --- | --- |
| `go build ./...` | 통과 |
| `go vet ./...` | 통과 |
| `GOTOOLCHAIN=go1.26.8 make lint` | 통과, `0 issues.` (첫 실행에 통과, 재시도 없음) |
| `go test -count=1 ./internal/lru/... ./internal/api/... ./pkg/api/... ./internal/notifications/...` | 통과, ok 10개, 실패 0, 시험 파일 없는 패키지 2개 |
| `go test -count=1 ./pkg/app -run '^(TestSchemaSnapshot\|TestMethodsStayServed\|TestFrontendDocuments)$' -v` | 통과, 3개 PASS |

시험 뒤 `git status`가 깨끗했다. 스냅샷 파일 diff는 없다.
이번 수정에는 새 동시성 코드가 없어 race 반복은 다시 돌리지 않았다.

## 2. 변이 시험

`TestPageDefaultsMatchResolvers`가 리졸버 변경을 잡는지 봤다. 바꾼 줄은 시험 뒤 `git checkout`으로 되돌렸다.

| 변이 | 결과 |
| --- | --- |
| `resolveReorgs`의 기본값 `reorgsDefaultLimit` → `50` | 실패, `reorgs`: `expected: 20, actual: 50` |
| `resolveTopMiners`의 기본값 `constants.DefaultPaginationLimit` → `50` | 통과(잡지 못함). `review-3.md` R3-n1 |

## 3. 임시 시험

`review-3.md`의 근거다. 시험 파일은 패키지 안에 임시로 만들어 돌린 뒤 지웠다. 커밋하지 않았다.
`pkg/api/graphql`은 프로세스 안에서 돌았다(`httptest.NewRequest`, `httptest.NewRecorder`). `pkg/app`은 `pkg/testchain`의 httptest 서버(루프백)만 썼다.

- `pkg/api/graphql`, 기록하는 저장소 `tokenRecorder`:
  - 문자열 변수: `reorgs` `"1000"` 비용 21에 page 1000, 숫자 1000이면 비용 1,001. `tokens` `{"limit": "100"}` 비용 41에 page 100. `searchTokens` `"100"` 비용 11에 limit 100.
  - 변수 기본값: 두 연산과 `operationName`, fragment, 인라인 객체 안 변수, null 변수, `@skip`, 인라인 fragment. 비용과 page는 `review-3.md` 2.2 표와 같다.
  - 인트로스펙션: 한 번에 비용 7, 응답 25,306바이트. 별칭 714개는 비용 4,998, 요청 45,589바이트, 응답 18,064,814바이트, 1.12초.
- `pkg/app`, 실제 Pebble:
  - 기본 체인(헤드 20)을 색인하고 블록 1~20의 `blockHash`로 `eth_getLogs`를 불렀다. 20개 모두 그 블록의 로그 수와 같았다(로그 있는 블록 12개).
  - 제네시스 `blockHash`는 빈 결과였다.
  - `{"fromBlock":"0x5","toBlock":"0x2"}`와 `{"fromBlock":"0xffff"}`는 오류 없이 빈 결과였다.

## 4. 읽기만 한 외부 코드

모듈 캐시의 소스를 읽기만 했다. 네트워크는 쓰지 않았다.

- graphql-go v0.8.1: `values.go`(변수 기본값, 입력 검증), `scalars.go`(`coerceInt`), `language/parser/parser.go`(상수 기본값).
- go-ethereum v1.16.5: `eth/filters/api.go`, `eth/filters/filter.go`, `eth/filters/filter_system.go`, `rpc/errors.go`, `rpc/json.go`.

## 5. 검증하지 않은 범위

- PostgreSQL 실제 저장소로 돌리지 않았다.
- 인트로스펙션 증폭은 단위 시험 스키마로만 쟀다.
- `offset` 전체 훑기(R3-M3)는 코드로만 확인했다.
- P0-3과 병합한 트리는 빌드하지 않았다.
- `make test-ci-short`, PostgreSQL 시험, 부하 측정은 돌리지 않았다.
