# P6-31 검토: GraphQL query의 실행 시간 상한

## 결론

합의한 설계대로 동작한다. 병합을 막을 결함은 찾지 못했다. 아래 지적은 모두 낮은 등급이다. 이 가운데 1번과 4번은 병합 전에 고치는 편이 좋다. 둘 다 주석만 바꾸면 된다.

## 1. 지적

1. `pkg/core/port/core.go`의 `KV.NewCursor`와 `Cursor` 주석에 새 계약이 없다. 이제 context가 끝나면 cursor가 멈추고 `Error()`가 오류를 돌려준다. 저장소 안의 호출자는 모두 `Error()`를 확인한다. 확장 코드가 확인하지 않으면 일부 결과를 전체로 읽는다.
2. 블록 범위 loop 몇 곳은 반복 시작에서만 context를 확인한다. `internal/storage/history/history.go`의 `GasStatsByBlockRange`, `TopMiners`, `TokenBalances`, StableNet의 `proposerCounts`와 fee delegation `scan`이다. 마지막 블록을 읽는 중에 context가 끝나면 일부 결과가 오류 없이 나온다. 앞의 두 함수는 probe로 확인했다. 상한이 끝낸 query는 결과를 버리므로 영향이 없다. 상한이 아닌 이유로 context가 끝난 경우에만 해당한다. `eachBlock`처럼 loop 뒤에서 `ctx.Err()`를 돌려주면 된다.
3. REST 공유 실행에는 30초 자체 deadline이 있다. 상한을 끄거나 30초보다 길게 두면 이 deadline이 먼저 끝난다. 이때 읽기 오류를 삼키는 resolver의 결과는 200으로 1초 동안 cache될 수 있다. 코드를 읽어 판단했고 실행하지 않았다. 기본 설정에서는 상한이 먼저 끝난다.
4. `pkg/api/graphql/handler.go`의 `Execute` 주석은 요청 상한 없이 실행한다고 말한다. 이제 실행 시간 상한은 적용된다.
5. `progress-31.md`의 "context 확인" 절은 범위를 읽는 경로를 이름으로 나열한다. 공개 문서의 중립 표현 기준으로는 줄이는 편이 좋다.
6. `subscription.go`의 로그 한 줄 변경은 이 작업과 관계가 없고 테스트가 없다.

지적 1번부터 5번까지와 3장의 살아남은 변이는 리뷰 뒤에 고쳤다. 내용은 `progress-31.md`에 있다. 6번의 한 줄은 그대로 둔다.

## 2. 확인한 것

| 항목 | 방법 | 결과 |
| --- | --- | --- |
| 상한 전 응답 | 기준 commit을 overlay로 되돌려 같은 문서를 비교했다. test chain 2개, Pebble, root field 148개, 서로 다른 문서 802개(오류 없는 응답 696개) | 동일하다 |
| scan 비용 | 50만 key를 5회씩 반복했다 | 빈 반복만 약 13.7ms에서 17.0ms로 늘었다(key당 약 7ns). 값을 decode하는 scan에서는 비중이 작다 |
| timeout 경합 | 임의 상한으로 3,200번씩 3회, `-race` | 응답은 전체 결과 또는 `QUERY_TIMEOUT` 하나뿐이다. data race가 없다 |
| PostgreSQL | 버려진 reader가 있는 snapshot 200개를 병렬로 끝냈다. 이어서 handler query 800개를 실행했다 | 연결이 모두 돌아오고 pool을 계속 쓸 수 있다. 저자의 테스트 2개도 통과한다 |
| 설정 | YAML과 환경 변수 probe | `0s`는 끈다. 음수는 거절한다. YAML `0`은 거절하며 `rpc.timeout`과 같다. 환경 변수 `0`은 허용한다 |
| mutation, 구독, batch | 코드와 저자 테스트 | mutation은 상한을 받지 않는다. 구독 경로는 query를 실행하지 않는다. batch 실행 경로는 없다 |
| REST | 코드와 저자 테스트 | 503, `no-store`, ETag 없음, cache 없음이다. `Retry-After`는 없다. chain별 `/v1`은 같은 handler를 쓴다 |
| 문서 | `check_docs.py`, `git diff --check` | 통과한다 |

상한 직전에 끝난 완전한 결과도 버린다. snapshot을 닫는 시간까지 상한에 들어간다. 다시 요청하면 되므로 문제로 보지 않는다.

## 3. 변이 검사

overlay로 19개를 넣었다. 15개를 test가 잡았고 4개가 살아남았다. 스냅샷 대기를 상한 밖으로 옮긴 변이는 test가 실패하지 않고 멈추는 방식으로 잡힌다.

| 살아남은 변이 | 뜻 |
| --- | --- |
| 결과에 오류가 있을 때만 `QUERY_TIMEOUT`으로 바꾼다 | 상한 뒤에 오류 없이 완성된 결과를 버리는지 보는 test가 없다. graphql-go가 context 종료를 먼저 골라 test가 통과한다 |
| `eachBlock`의 loop 뒤 `ctx.Err()`를 지운다 | loop 안 확인이 대신 잡는다. 마지막 블록에서 끝나는 경우의 test가 없다 |
| `eachBlock`의 loop 안 확인을 지운다 | loop 뒤 확인이 대신 잡는다. 일찍 멈추는지 보는 test가 없다 |
| `pkg/api` 설정의 음수 거절을 지운다 | `pkg/api` 경로의 test가 없다. `internal/config`의 거절은 test가 있다 |

## 4. 확인하지 않은 것

- 운영 크기 데이터에서의 시간은 측정하지 않았다.
- PostgreSQL에서 예약 연결을 기다리는 중에 상한이 끝나는 경우는 실행하지 않았다.
- multichain 구성의 REST 503은 실행하지 않았다.
- lint, `check-ast`, 전체 test는 다시 실행하지 않았다.
