# 진행 기록: 토큰 전송, set code, ABI의 `idx_*`

## 결론

v2에 `idx_*` 메서드 13개를 더했다. v1 응답과 GraphQL은 바뀌지 않았고 OpenRPC v2 문서에는 메서드와 모양이 늘기만 했다.

## 바꾼 것

- 토큰 전송 5개: ERC-20과 ERC-721의 조회와 목록, ERC-721 소유자.
- set code 4개: authorization 조회와 목록, 주소 요약, 블록의 set code 트랜잭션.
- ABI 4개: 저장, 조회, 삭제, 로그 decode.

## 설계에서 고른 것

- 태운 ERC-721 토큰은 zero 주소, 모르는 토큰은 `null`이다. 둘을 구별할 수 있고 v1과 같다.
- `idx_listSetCodeTransactions`는 색인이 아니라 저장한 블록에서 읽는다. 기능이 필요 없고 읽지 못한 항목이 조용히 빠지지 않는다.
- `txHash`의 authorization 목록은 트랜잭션의 목록과 개수를 맞춰 본다. 다르면 오류다.
- `idx_getSetCodeInfo`는 저장소 오류를 0으로 답하지 않는다. `lastActivityTimestamp`는 뺐다.
- `idx_decodeLog`에서 찾지 못한 경우는 `null`, 맞지 않는 입력은 `-32602`다. 새 오류 코드는 없다.
- ABI 저장은 v1이 받던 뒤에 다른 글자가 붙은 JSON을 거절한다. 그대로 받으면 조회가 실패한다.

## 남은 것

- 저장한 ABI는 호출할 때마다 다시 해석한다. 상한인 1 MiB에서 약 50ms이며, 이 크기는 admin key만 저장할 수 있다. 해석 결과는 캐시하지 않는다.
- authorization의 `applied`와 `idx_getSetCodeInfo`의 `delegationTarget`은 색인기의 판단이 맞게 될 때까지 뺀다. 나중에 더할 수 있다.
- 보류한 이름: `idx_countSetCodeTransactions`, `idx_listContractABIs`, `blockNumber` 없는 `idx_listSetCodeTransactions`.
- 색인기는 실패한 트랜잭션의 authorization을 적용하지 않은 것으로 기록한다. EIP-7702는 트랜잭션이 되돌려져도 위임을 남긴다. v1도 같으며 고치지 않았다.
- Pebble 목록은 읽지 못한 항목을 건너뛴다. 마지막 페이지에서는 알아낼 수 없다.
