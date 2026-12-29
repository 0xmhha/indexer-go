# V2-P5 진행: P5-5 `internalTransactions` 읽기 경로

## 바뀐 것

- 실행 모드의 GraphQL `internalTransactions`와 v1 `getInternalTransactions`가 저장한 호출 프레임으로 답한다.
- GraphQL에 `internalTransactionsCollected(transactionHash)`와 `InternalTransactionConnection.collected`를 더했다.
- `InternalTransaction`에 `callValue`, `target`, `reverted`, `ancestorReverted`를 더했다.
- 변환은 `internal/api/executioncalls/internal.go` 한 곳에 있다. 두 API가 함께 쓴다.
- 새 쓰기 경로, 마이그레이션, Pebble 키 변경은 없다.

## 설계 결정과 이유

| 결정 | 이유 |
| --- | --- |
| 거래 해시 조회만 프레임에서 읽는다 | `ExecutionCallReader`는 높이나 거래 해시로 읽는다 |
| 주소별 조회는 그대로 둔다 | 주소 조회는 블록 범위 없이 전체를 본다. 범위 조회는 128블록까지라 전체를 훑어야 한다 |
| 블록별 조회는 다루지 않는다 | 지금 블록별 내부 거래 조회가 없다 |
| 실행 모드 판정은 `ExecutionSnapshotPolicy`로 한다 | PostgreSQL 저장소는 모드와 무관하게 reader를 구현한다 |
| 256개씩 끝까지 읽는다 | 기존 조회에는 page 인자가 없다. 블록당 프레임 상한 4096이 반복을 제한한다 |
| `index`는 거래 안 내부 호출 순서다 | 전역 ordinal은 native 계약(`executionCalls`)에 있다 |
| 새 bool 두 개는 nullable이다 | 옛 테이블의 행은 되돌림 여부를 모른다 |
| v2 JSON-RPC에는 아무것도 더하지 않는다 | 제공 중인 v2 내부 거래 메서드가 없다 |

### `value`와 `to`의 null

GraphQL의 `value`와 `to`는 non-null이다. nullable로 바꾸면 모든 모드의 schema가 바뀌고 snapshot 차이가 추가만이 아니게 된다.
그래서 `value`는 `"0"`, `to`는 zero 주소를 유지하고 `callValue`, `target`을 null로 낸다.
JSON-RPC v1은 타입 제약이 없어 `value`, `to`를 그대로 null로 낸다.

공개 응답은 더하기만 한다는 원칙이 먼저다. 그래서 `STATICCALL`의 GraphQL `value`는 `"0"`으로 남고, 값이 없다는 뜻은 `callValue`가 알린다.

## 리뷰 뒤 고친 것

- GraphQL 요청 하나가 읽는 내부 거래를 10,000개로 제한했다. 영수증 loader와 같은 방식이고 오류는 요청당 하나다.
- 첫 page의 전체 개수로 넘는지 먼저 판단한다. 한 번 넘으면 그 요청은 더 읽지 않는다.
- JSON-RPC batch는 답의 크기 32 MiB에서 멈추므로 따로 제한하지 않았다.
- 손상되거나 빠진 프레임 행은 고정 문구로 답한다. 전에는 `execution: conflicting identity or content`가 client에 나갔다.
- 이 표시는 `port.StoreError`로 한다. client는 `internal error`를 읽고 원인은 서버 로그에 남는다.
- `internalTransactionsCollected`는 nullable이다. 실패해도 같은 응답의 다른 필드는 남는다.
- `value`와 `InternalTransactionConnection.collected`의 설명을 고쳤다.
- fake reader를 쓰는 단위 테스트를 더했다. PostgreSQL이 없는 짧은 CI에서도 돈다.
- `argument_behavior.txt`에 새 조회의 인자를 더했다.

리뷰 항목의 RED는 다음과 같다.

```text
TestExecutionInternalTransactionsFromFrames/damaged_and_missing_rows
    "...execution: conflicting identity or content..." does not contain "\"message\":\"internal error\""
TestInternalTransactionFailures/missing_row
    expected "internal error", actual "execwire: incomplete result"
TestInternalTransactionsPerRequest
    expected 2, actual 4
TestInternalTransactionFailures (collected를 nullable로 바꾸기 전)
    expected {"bad":null,"good":true}, actual null
```

## RED

변경 전 코드에서 `bash scripts/test-postgres.sh -run 'InternalTransactions' -count=1 ./pkg/api`를 실행했다.

```text
--- FAIL: TestExecutionInternalTransactionsFromFrames/graphql_rows
    "[]" should have 4 item(s), but has 0
--- FAIL: TestExecutionInternalTransactionsFromFrames/jsonrpc_rows
    "[]" should have 4 item(s), but has 0
--- FAIL: TestExecutionInternalTransactionsFromFrames/more_calls_than_one_reader_page
    "[]" should have 300 item(s), but has 0
--- FAIL: TestExecutionInternalTransactionsFromFrames/store_failure
    "{\"data\":{\"internalTransactions\":[]}}" does not contain "\"message\":\"internal error\""
--- FAIL: TestInternalTransactionsOutsideExecutionPostgres
    Cannot query field "reverted" on type "InternalTransaction".
```

실행 모드 밖 테스트는 새 필드가 없어 실패했다. 기존 값이 그대로인지 지키는 테스트다.

## GREEN

```text
$ bash scripts/test-postgres.sh -run 'InternalTransactions|ExecutionCall' -count=1 -v ./pkg/api
--- PASS: TestExecutionInternalTransactionsFromFrames (8 subtests)
--- PASS: TestInternalTransactionsOutsideExecutionPostgres
ok  github.com/0xmhha/indexer-go/pkg/api
```

API snapshot은 `-update`로 다시 만들었다. 두 GraphQL snapshot에 각각 6줄이 더해졌고 지운 줄은 없다.

## 확인하지 않은 것

- 실제 노드나 producer가 만든 프레임으로는 확인하지 않았다. 테스트가 만든 프레임만 썼다.
- multichain 구성의 chain별 경로와 `node.role: api` 프로세스는 따로 실행하지 않았다.
- 프레임이 많은 거래의 응답 시간은 측정하지 않았다. 256개마다 개수 질의가 한 번씩 더 나간다.
- 전체 테스트와 race 실행은 하지 않았다.
