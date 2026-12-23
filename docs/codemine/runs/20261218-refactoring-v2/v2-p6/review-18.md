# P6-18 AST 구독 독립 리뷰

## 판정

고친 뒤 머지한다. 옵션 없는 연결의 frame 호환은 확인했다. 옵션 연결의 실행 비용 제어에 고칠 것이 있다.

## 발견

### 높음

1. **예약 읽기를 쓰지 않는다.** 실행이 요청의 context 값을 쓰지 않아 API 예약 reader 대신 공용 pool을 쓴다. pool 4와 API 예약 1 계약에 맞춘다. snapshot을 잡은 채 다른 읽기를 기다리는 구조도 같이 고친다.

### 중간

2. **끝난 구독의 실행을 멈추지 않는다.** `subscription.go:828`의 루프는 가져온 frame을 끝까지 실행한다. 20ms가 걸리는 저장소로 100개를 발행한 임시 시험에서, 연결 닫기, `complete`, 서버 `Close` 뒤에도 100번을 모두 읽었다. frame 사이에서 연결과 구독이 살아 있는지 확인한다.
3. **묶어 쓰기가 실행을 기다린다.** cork 상태(`subscription.go:824`)에서 실행하므로 가져온 frame을 모두 실행한 뒤에야 첫 메시지가 나간다. 결과는 그동안 메모리에 쌓이고 write deadline 하나로 나간다. shared frame은 frame마다 내보낸다.
4. **비용 설명이 실제보다 작다.** 실행 수는 연결이 아니라 서로 다른 구독 문서 수를 따른다. 연결당 구독 수 상한의 기본값은 0(제한 없음)이다. 결과 바이트는 그 frame이 어느 queue에든 남아 있는 동안 유지된다. `docs/API.md`의 "연결 수만큼"을 고친다.
5. **실행기 밖 코드에 recover가 없다.** `payload()`의 `subscriptionSource`와 인코딩은 쓰기 고루틴에서 돈다. panic을 일으키는 입력은 찾지 못했다. recover를 둔다.

### 낮음

6. `loadOnce`의 읽기 실패나 시간 초과가 그 이벤트의 모든 문서에 남는다. 클라이언트는 저장소 실패가 아니라 "the event does not carry ..."를 받는다.
7. query 경로는 시간 제한을 넘긴 결과를 버리고 `QUERY_TIMEOUT`을 준다. 구독 실행은 확인하지 않는다(`subscription_payload.go:339`).
8. 옵션 없는 연결에서 달라진 문서가 있다(아래).
9. 프런트 문서 `OnLogsByTopics`의 `[Hash!]`는 스키마에 없는 타입이라 옵션 연결에서 거절된다. 이전 안내 문서에 없다.

## 옵션 없는 연결의 호환

이전 문자열 검색과 새 reader를 같은 문서로 비교했다.

| 문서 | 이전 | 지금 | 계획의 의도 |
| --- | --- | --- | --- |
| `{ newBlock: logs {...} }` | newBlock | logs | 의도 |
| `{ newBlocks }` | newBlock | 오류 | 의도 |
| 괄호가 맞지 않거나 `{`가 없는 문서, 끝의 `;` | 전달 | 오류 | "읽을 수 없는 문서"로 의도 |
| `{ newBlock {} }`, `newBlock() {...}` | 전달 | 오류 | 위와 같음 |
| `logs(filter: null)` 같은 `null` literal | 전달 | 오류 | 의도 아님. 명세상 맞는 문서인데 parser가 읽지 못한다 |

`pkg/app/testdata/frontend`의 구독 19개는 종류가 모두 같다.

## 확인한 것

- frame 바이트: `subscriptiontest` 통과. engine의 `Payload`와 `Seq`, batch ack의 필드 순서는 코드로 같음을 확인했다.
- 권한: 루트가 구독 필드뿐이라 알림의 보호 필드에 닿지 않는다. 실행 오류는 `publicErrors`를 거친다.
- 실행은 engine lock과 bus 밖에서 한다. 공유 `sync.Once`는 특정 연결의 context를 쓰지 않는다.
- `-race`: `pkg/api/graphql/...`, `pkg/stream`, `pkg/api`, `x/stablenet/systemcontracts/...`, `pkg/app` 통과. 새 동시성 시험 `-race -count=200`, `GOMAXPROCS=1`과 기본값 통과.

## 살아남은 변형

| 변형 | 빠진 시험 |
| --- | --- |
| 공유 실행의 identity에서 변수를 뺌 | 같은 문서, 다른 변수 |
| `publicErrors`를 뺌 | 옵션 연결의 저장소 오류 문구 |
| 트랜잭션의 block hash 비교를 뺌 | reorg 뒤의 트랜잭션 |
| 인자보다 `variables`를 우선함 | 둘 다 준 경우 |
| `blockNumberTo` 이름 변환을 뺌 | 상한 필터 |
| 실행 시간 제한을 뺌 | 느린 실행 |
| query snapshot을 뺌 | snapshot 사용 확인 |
| 실행 뒤 write deadline 갱신을 뺌 | 느린 실행 뒤 쓰기 |
| 검증 오류의 위치 변환을 뺌 | `locations` 값 |
| 등록 구독의 우선순위를 바꿈 | 등록 구독 이름 두 개 |

## 확인하지 않은 것

PostgreSQL 시험, `make lint`, `make check-ast`, fuzz, 부하 측정.

## 반영

| 발견 | 처리 |
| --- | --- |
| 1 예약 읽기 | 업그레이드 요청의 context 값으로 읽고 query snapshot 안에서 실행한다. 이벤트 데이터는 자기 snapshot에서 먼저 읽고 반납한다. PostgreSQL 시험은 pool 3개를 block transaction으로 잡고 확인한다. 수정 전 값(`context.Background()`)으로는 `QUERY_TIMEOUT`이 났다 |
| 2 끝난 구독 | 연결·`complete`·서버 `Close` 뒤에는 새 실행이 없다. 공유 실행은 서버의 context를 쓴다. 기다리는 쪽만 그만둔다. `Close`는 실행을 취소하고 기다린다 |
| 3 묶어 쓰기 | 실행할 frame은 cork하지 않고 하나씩 쓴다. 사이에 대기 메시지, 끝난 batch, ping을 쓴다 |
| 4 비용 | 연결당 32개. 서버 전체 상한은 없다. `docs/API.md`에 실제 비용을 썼다 |
| 5 recover | 읽기·실행 고루틴에서 recover한다. 구독을 `internal error`로 끝내고 stack과 함께 한 번 기록한다 |
| 6 읽기 실패 | `internal error` 또는 `QUERY_TIMEOUT`을 답한다. 캐시하지 않는다. 제한을 넘긴 결과는 버린다 |
| 7 옵션 없는 연결 | parser가 못 읽는 문서는 주석·문자열을 뺀 본문의 이름으로 받는다. `null`은 바꿔서 parse한다. 옛 검색과 비교하는 차분 시험을 뒀다 |
| 8 변형 | `subscription_render_test.go`에 시험을 더했다 |
| 9 `[Hash!]` | `docs/FRONTEND_MIGRATION.md`에 적었다 |

7번의 남는 차이: parse되는 문서에서 이름이 루트 필드가 아닌 곳(별칭, 연산 이름, 없는 필드)에만 있으면 여전히 거절한다. P6-18의 결정이다.
