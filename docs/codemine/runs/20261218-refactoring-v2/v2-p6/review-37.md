# 리뷰 37: `totalCount`와 `topics`의 뜻, 작은 로그 항목

## 결론

고친 뒤 병합한다. `blocks`의 `totalCount` 설명이 실제 값과 다른 경우가 있다. 로그 항목은 오류가 많은 요청에서 일부가 빠진다.

## 고칠 것

| 심각도 | 위치 | 내용 |
|---|---|---|
| 중간 | `pkg/api/graphql/types_connection.go:40`, `docs/API.md`의 `blocks` 행 | "색인한 블록 전체"가 아니다. `GetBlockCount`는 최신 색인 높이 + 1이다(`pkg/storage/pebble_historical.go:259`, `pkg/storage/postgres/historical.go:421`). `indexer.start_height`가 0보다 크면 색인하지 않은 높이도 센다. 100~105를 저장한 DB에서 6이 아니라 106을 답했다. 설명, 표, `pkg/app/list_meaning_test.go`의 문구를 "최신 색인 높이 + 1(0부터 센 블록 수)"로 바꾼다. |
| 낮음 | 같은 위치, `pkg/api/graphql/resolvers.go:125` | 범위를 벗어난 page는 `totalCount`가 0이다. `offset: 500`과, 번호 범위를 준 `offset: 50`에서 확인했다. "번호 범위와 무관하게"라는 설명과 다르다. 설명에 "page가 범위를 벗어나면 0"을 더한다. |
| 낮음 | `pkg/api/graphql/execution_snapshot.go:125` | handler는 거절 오류를 요청당 10건까지만 기록한다. 전에는 resolver가 건마다 기록했으므로 11번째부터의 message와 필드가 이제 남지 않는다. 저장소 오류를 내는 alias 15개로 확인했다. 항목은 10건과 "5건 더"뿐이다. 상한을 유지한다면 마지막 항목에 빠진 `failure` message를 넣거나 progress에 이 차이를 적는다. |
| 낮음 | `pkg/api/graphql/execution_snapshot.go:91`, `node_split.go:351-363` | 결과를 버리는 경로에서는 거절 오류가 어디에도 남지 않는다. 실행 시간 상한, database 부분 뒤에 끝난 context, node 부분의 `data`가 없는 경우다. `graphql.Execute`도 context가 끝나면 모은 오류를 버린다. 코드로만 확인했다. 버리기 전에 `resolverFailure`를 기록하면 된다. |

## 조치

- `blocks`의 설명, 표, 시험 문구를 "최신 색인 높이 + 1, 끝을 넘은 페이지는 0"으로 바꿨다.
- 기록 상한 10건은 유지한다. 마지막 항목의 `failures`가 빠진 오류의 해석기 메시지를 한 번씩 싣는다.
- 답하지 않는 database 부분의 오류는 버리기 전에 기록한다(`TestSplitLogsTheFailuresItDoesNotAnswer`). 실행이 시간 상한이나 요청 종료로 도중에 끝나면 `graphql.Execute`가 모은 오류를 버리므로 그 오류는 남지 않는다.

## 확인한 것

- **`totalCount` 표**: 행마다 해석기와 저장소 함수를 읽었다. `blocks`를 빼면 표와 스키마 설명이 코드와 맞는다. `transactions`의 필터는 `from`, `to`, `type`이다. `logs`의 두 경우도 맞는다. 다섯 connection 타입을 돌려주는 조회는 설명에 모두 있다.
- **`topics`**: 조회는 위치를 보지 않는다(`matchesLog`, topic 색인의 네 위치). 구독은 위치를 비교하고 `null`은 아무 값이나 허용한다(`parseTopicEntry`, `events.Filter`). 설명과 맞는다.
- **한 번 기록**: 그대로 반환, `%w`, non-null 필드는 test가 통과한다. 코드에서 `resolveFailure`의 결과를 버리는 곳은 없다. REST와 구독의 결과도 `publicErrors`를 지난다. 위의 두 낮은 항목이 예외다.
- **client 응답**: 허용 오류는 같은 값을 돌려준다. 거절 오류는 문구와 wrapping이 같다. `resolverFailure`는 `Unwrap`이 있어 `errors.Is`, `errors.As`, `publicerror.Allowed`의 결과가 같다. `NodeError`는 허용 오류라 resolver가 원인까지 기록한다.
- **`urlredact.Error`**: 원래 오류를 바꾸지 않고 새 값을 만든다. 로그 field와 `HealthStatus.LastError` 문자열에만 쓴다.
- **node 오류 로그**: `pkg/fetch`와 `internal/multichain`의 `zap.Error` 호출을 검색했다. 가리지 않은 것은 reorg 한계, pre-Byzantium, outbox, block pipeline panic이다. node URL이 담길 경로는 찾지 못했다.
- **test**: `TestResolverFailure*`, `TestResolversDoNotLog*`, `TestListFieldDescriptions`가 통과했다. 지적 1~3은 overlay test로 재현했다.

## 확인하지 않은 것

- `-race`, lint, `check-ast`, `check_docs`, PostgreSQL, 전체 test
- 변이 검사
- `x/*/api`의 log-and-return(작업 범위 밖)
- `pkg/fetch`가 반환한 오류를 `pkg/app`과 `cmd`에서 기록하는 곳. `pkg/app/node_state.go:91`의 `zap.Error(err)`도 가리지 않는다(작업 범위 밖).
