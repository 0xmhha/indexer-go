# P6-18 AST 구독

## 설계

- 구독 문서는 graphql-go parser로 읽는다. 루트 필드는 프래그먼트와 inline fragment를 펼쳐 모은다. 프래그먼트는 한 번만 펼치므로 순환해도 끝난다.
- 옵션 없는 연결은 지금 되는 문서를 계속 받는다. 연산 종류는 검사하지 않는다. 루트 필드가 여럿이면 기존 검색 순서(확장 구독, `newPendingTransactions`, `reorg`, `validatorSet`, `chainConfig`, `newBlock`, `newTransaction`, `logs`)로 고른다. 두 경우는 연결마다 한 번씩 문서 없이 경고한다.
- `payloadFormat: "graphql"` 연결은 문서를 검증하고 graphql-go executor로 실행한다. 별도 투영 코드는 없다.
- 공유: engine에 `AddSharedTopic`을 더했다. publish 때는 이벤트당 값 하나만 만든다. 조회와 실행은 서버의 `renderGroup` 고루틴이 engine lock 밖에서 한다. 같은 (문서 문자열, `operationName`, 선언한 변수)는 한 번만 실행하고, 연결은 결과를 기다리다가 끝나면 그만둔다.
- 읽기: 업그레이드 요청의 context 값(API 예약 reader)을 쓴다. 이벤트 데이터는 자기 snapshot에서 먼저 읽고 반납한 뒤에 문서를 실행한다.
- 쓰기: 실행할 frame은 하나씩 쓰고 그 사이에 pong, error, 끝난 batch, ping을 쓴다. write deadline은 쓰기 직전에 정한다.
- 연결당 `payloadFormat` 구독은 32개까지다.
- 블록과 트랜잭션은 저장소에서 읽어 query resolver와 같은 map을 만든다. outbox의 트랜잭션 이벤트에는 트랜잭션 본문이 없기 때문이다. 저장소에 없으면 이벤트 값만 채우고 나머지는 오류로 답한다.

## 계획과 다른 점

- 필터 인자(literal, 다른 이름의 변수)는 옵션 연결에서만 적용한다. 옵션 없는 연결은 지금까지 무시했으므로, 적용하면 받는 이벤트가 달라진다.
- `newTransaction`의 filter 타입은 새 `TransactionSubscriptionFilter`다. query의 `TransactionFilter`는 구독이 읽는 키와 달라 조용히 무시된다.
- `logs`는 기존 `LogFilter`를 쓴다. `blockNumberFrom/To`는 구독의 `fromBlock/toBlock`으로 옮긴다. `addresses`와 중첩 topic은 옵션 연결에서 쓸 수 없다.
- StableNet `systemContractEvents`는 schema 선언이 없어 `SystemContractEventSub` 타입과 `SystemContractSubscriptionFilter`를 더했다.
- 옵션 없는 연결은 parser가 읽지 못하는 문서도 받는다(리뷰 반영). 주석과 문자열을 뺀 본문에서 옛 순서로 이름을 찾는다. `null` literal은 숫자로 바꿔 parser로 읽는다. 처음 지시의 "읽을 수 없는 문서는 오류"는 이름이 없는 문서에만 적용된다.
- `replayLast`는 인자로 선언하지 않았다. 변수로는 두 방식 모두 동작한다.
- 직접 전달(`subscription_engine: false`)은 `payloadFormat`을 거절하지 않고 같이 지원한다.

## 발견한 것

graphql-go는 parser가 받아들인 일부 문서를 검증하다가 panic한다. fuzz 시험이 찾았다. 구독은 문서를 parse하고 검증하는 곳에서 recover한다. HTTP query는 요청 고루틴의 미들웨어가 recover한다.

## RED (수정 전 코드)

```
TestRedCommentDoesNotDecideKind: expected "newBlock", actual "reorg"
TestRedAliasFragmentVariables:   expected "newBlock", actual "reorg"
TestRedGraphQLPayloadFormat:     expected {"type":"connection_ack","payload":{"payloadFormat":"graphql"}},
                                 actual   {"type":"connection_ack"}
```

## 체크리스트

P6-18의 항목을 모두 끝냈다.

- [x] 주석의 `"reorg"` 오판 RED
- [x] 별칭·프래그먼트·변수 인자 오판 RED
- [x] parser로 한 번 읽고 `operationName`과 루트 프래그먼트 처리
- [x] 옵션 없는 연결은 지금 문서를 계속 받음, 경고 두 가지, 읽을 수 없는 문서만 오류
- [x] `payloadFormat: "graphql"`의 검증, ack, 4400
- [x] 문자열 검색(`contains`, `registeredSubscriptionIn`) 제거
- [x] 옵션 연결만 선택 집합·별칭 투영
- [x] 옵션 연결만 query와 같은 scalar 형식. 다른 연결의 frame은 바이트가 같음
- [x] `chainConfig`, `validatorSet`, `fromSequence`, `filter` 선언
- [x] `graphql-ws` 광고 제거
- [x] 재개와 `SLOW_SUBSCRIBER` 유지
- [x] 문서 reader fuzz

## schema snapshot 변경

추가만 있다. `chainConfig`, `validatorSet`, `systemContractEvents` 필드와 타입 셋, 입력 타입 둘, 모든 구독 필드의 `fromSequence`, `newTransaction(filter:)`다.

## 확인

- `subscriptiontest`: 수정 전에 캡처한 13종 frame과 바이트 단위로 같다(engine, direct).
- `TestSubscriptionFieldsEqualQueryFields`: outbox에서 온 블록·트랜잭션·로그의 필드가 query 결과와 같다(EVM, StableNet, Pebble).
- 공유 실행 시험 `-race -count=200`, `GOMAXPROCS=1`과 기본값 통과.
- fuzz: 40초 실행 4회 통과(마지막 수정 뒤).

확인하지 않은 것: PostgreSQL에서의 동치 시험, 전체 `make test-race`, 옵션 연결의 부하 측정.

리뷰 반영 뒤 확인(`review-18.md`): PostgreSQL에서 `TestSubscriptionRendersUseTheReservedReader`와 `TestSubscriptionFieldsEqualQueryFields` 통과. 새 동시성 시험 `-race -count=200`을 `GOMAXPROCS=1`과 기본값으로 실행했다. `make test-examples`, lint, check-ast, fuzz 통과. 전체 PostgreSQL suite와 부하 측정은 하지 않았다.
