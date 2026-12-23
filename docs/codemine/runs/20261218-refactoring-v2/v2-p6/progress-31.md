# P6-31 GraphQL query의 실행 시간 상한

## 왜

복잡도 상한은 문서가 요청하는 양을 센다. 저장소가 읽어야 하는 양은 세지 않는다. `http.Server.WriteTimeout`(15초)은 요청의 context를 취소하지 않는다.

## 설계

- 설정은 `api.graphql.max_execution_time`이고 기본값은 12초다. `0s`는 끈다. 음수는 시작할 때 거절한다. 환경 변수는 `INDEXER_API_GRAPHQL_MAX_EXECUTION_TIME`이다. multichain은 체인마다 같은 값을 받는다.
- `Handler.executeParsed`가 query 연산에만 `context.WithTimeoutCause`를 건다. 스냅샷 바깥에서 걸어 연결 대기도 센다. mutation과 구독은 그대로다.
- cause가 상한이면 실행 결과를 버린다. 데이터 없이 오류 하나를 답한다. `extensions.code`는 `QUERY_TIMEOUT`, `extensions.limit`은 `"12s"` 형식이다. 읽지 못한 항목을 오류 없이 빼는 resolver가 있어서 결과 전체를 버린다.
- 클라이언트가 떠났거나 요청의 deadline이 먼저 끝나면 cause가 달라 이전과 같은 응답이다.
- warn 로그를 한 줄 남긴다. query 본문과 변수는 남기지 않는다.
- REST `/v1`은 HTTP 503으로 답한다. 다시 시도할 수 있는 5xx다. 오류 응답이라 ETag가 없고 `no-store`이며 handler cache에도 남지 않는다.
- 상한이 쓰기 타임아웃 이상이면 `pkg/api`의 `NewServer`가 경고한다. 거절하지 않는다.

## context 확인

- Pebble은 `newCtxIter`를 더했다. context가 끝나면 iterator가 멈추고 `Error()`가 context 오류를 돌려준다. 저장 데이터에 비례하는 scan과 `port.KV`의 `NewCursor`가 이것을 쓴다. 체인 코드의 cursor loop는 고치지 않았다.
- 블록 범위를 도는 loop는 블록마다, 그리고 loop가 끝난 뒤에 `ctx.Err()`를 확인한다. 마지막 블록을 읽다 끝난 경우도 오류가 된다.
- context가 살아 있으면 반환값은 전과 같다.

## 확인하지 않고 남긴 loop

블록이나 트랜잭션 하나, 계정 하나, 페이지 하나를 읽는 scan은 그대로 두었다. 범위가 작거나 이미 상한이 있다. context를 받지 않는 내부 함수도 그대로다.

## 계획과 다른 점

- YAML의 정수 `0`은 strict decoder가 거절한다. 다른 시간 설정과 같이 `0s`로 쓴다.
- 쓰기 타임아웃 경고는 `UnsupportedSettings`에 넣지 않았다. 그 경로의 로그 문구는 설정이 무시된다고 말하는데 이 상한은 적용된다.
- checklist에 이 작업의 항목이 없어 표시한 것이 없다.

## 단점

- 상한이 끝나는 순간에 다 만든 응답도 버린다.
- graphql-go는 응답한 뒤에도 goroutine이 남은 필드를 돈다. context를 보지 않는 point read는 끝까지 실행된다. 복잡도 상한이 그 수를 막는다.
- 버려진 goroutine의 resolver가 남기는 로그는 warn 한 줄과 별개로 나올 수 있다.
- 취소된 PostgreSQL 질의의 연결은 닫히고 pool이 새로 연다.

## RED

- `TestExecutionTimeLimit`의 네 경우가 `context deadline exceeded` 또는 `internal error`를 답했다. `TestExecutionTimeLimitOnlyBindsQueries`는 `Should NOT be empty, but was []`였다.
- REST는 `expected: 503, actual: 500`이었다.
- Pebble은 `TestScansStopOnAnEndedContext`의 26개 scan과 `TestCursorStopsWhenItsContextEnds`가 실패했다.
- `TestBlockRangeLoopsStopOnAnEndedContext`는 `expected: 1, actual: 50` 또는 `101`이었다.

## 확인

| 검사 | 결과 |
| --- | --- |
| `gofmt -l`, `go build ./...`, `go vet ./...` | 통과 |
| `go test -race -count=1`(config, rest, pkg/api, graphql, storage, postgres, StableNet consensus와 feedelegation) | 통과 |
| `TestExecutionTimeLimit*` `-race -count=200`, 기본 GOMAXPROCS와 1 | 통과 |
| `TestExecutionReadSnapshotClosesUnderAnAbandonedReader` `-race -count=200`(PostgreSQL), 기본 GOMAXPROCS와 1 | 통과 |
| `go test ./pkg/app ./x/stablenet/bundle -count=1` | 통과 |
| `bash scripts/test-postgres.sh`(기본 패키지) | 통과 |
| `make lint`(go1.26.8), `make check-ast`, `check_docs.py`, `git diff --check` | 0건 |

`subscription.go`의 `endedMessage` 로그는 다른 로그처럼 `publicerror.Log`를 거치도록 한 줄을 바꿨다. 이 줄의 테스트는 더하지 않았다.

## 리뷰 뒤에 고친 것

- 블록 범위 loop가 끝난 뒤에도 context를 확인한다. 마지막 블록에서 끝나는 경우와 일찍 멈추는 경우의 test를 더했다.
- REST는 실행 중에 자체 deadline이 끝나면 오류 없는 결과도 답하지 않고 남기지 않는다.
- `KV.NewCursor`와 `Handler.Execute`의 주석을 지금 동작에 맞췄다.
- 상한 뒤에 오류 없이 끝난 결과를 버리는 것과 `pkg/api`의 음수 거절을 확인하는 test를 더했다.

## 확인하지 않은 것

- 운영 크기 데이터에서 상한에 닿는 시간은 측정하지 않았다.
- `make test-race` 전체는 실행하지 않았다.
