# 진행 기록 v2b: 색인 데이터와 실행 데이터의 `idx_*`

## 결론

v2에 `idx_*` 메서드 11개를 더하고 `eth_getBalance`를 모든 경로에 더했다. v1의 기존 응답은 그대로이며 v1 메서드 목록은 `eth_getBalance` 하나가 늘었다.

## 바꾼 것

- 색인 데이터 5개: 트랜잭션 수, 시간 범위의 블록, 잔액 이력, 컨트랙트 생성과 목록.
- 실행 데이터 5개: 내부 호출, 주소의 호출, 계정, storage, code.
- 컨트랙트 두 메서드는 `ContractCreation` 모양을 함께 쓴다. 호출 두 목록은 호출 객체가 같다.
- v1의 호출 조회 오류 매핑을 함수로 빼서 두 버전이 함께 쓴다.
- 잔액 2개: `eth_getBalance`, `idx_getBalance`. 저장한 것으로만 답한다(D37). 새 저장소 메서드는 없다.

## 설계에서 고른 것

- `idx_countTransactions`는 통계 slot을 쓴다. 실행 수집 모드의 PostgreSQL은 행을 세기 때문이다. v1 `getTransactionCount`는 그대로다.
- 실행 상태가 담지 않는 요청은 `-32054`이고 `data.feature`는 `execution.state`다. 기능을 켜서 해결되는 일이 아니라 `balance.native`라고 하지 않았다.
- 실행 수집 모드가 아닌 저장소에서 호출 목록 둘은 `-32051`, 상태를 읽는 셋은 `-32054`(`execution.state`)다.
- `idx_getBalance`는 잔액을 읽기 전후에 블록 hash를 비교한다. 다르면 한 번 다시 하고, 또 다르면 오류다.
- 컨트랙트 객체에는 `contractAddress`를 넣었다. 없으면 목록의 항목을 구별할 수 없다.

## 남은 것

- blob 수수료를 모르는 지불자는 첫 기록이 블록 뒤의 잔액일 수 있다. 가스 가격이 0이라 그 블록에 다른 변화가 없는 경우다. 그보다 앞선 블록의 답이 어긋난다. 코드를 읽고 추정한 것이며 시험하지 않았다.
- 실행 수집 모드는 기능 상태를 기록하지 않는다. 그래서 `address.index`를 요구하는 메서드는 그 모드에서 항상 거절한다.
- `idx_listBlocks`의 시간 색인 검사는 가장 낮은 블록들이 빠진 경우만 알아낸다. 중간의 빈 구간은 모른다.
- `idx_listExecutionCalls`의 `data.missing`은 v1처럼 10진 문자열이다.
