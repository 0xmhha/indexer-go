# 값 형식 요약

GraphQL은 큰 정수를 10진 문자열로, JSON-RPC의 결과는 0x 16진 문자열로 답한다.
같은 값이라도 프로토콜마다 형식이 다르므로 변환 함수를 프로토콜별로 둔다. REST는 GraphQL 형식과 같다.

## 1. 결과 형식

| 값 | GraphQL (REST) | JSON-RPC v1 | JSON-RPC v2 |
| --- | --- | --- | --- |
| 블록 번호, gas, 금액 | 10진 문자열 `"21000"` | 0x 16진 `"0x5208"` | 0x 16진, 앞에 0을 붙이지 않는다 |
| 트랜잭션 nonce | 10진 문자열 | 0x 16진 | 0x 16진 |
| 트랜잭션 type | 정수 `2` | 0x 16진 | 0x 16진 |
| 시각 (`timestamp`) | Unix 초, 10진 문자열 | Unix 초, 0x 16진 | Unix 초, 0x 16진 |
| hash | 0x와 소문자 hex 64자리 | 같음 | 같음 |
| 주소 | 0x와 대소문자 섞인 형식(EIP-55) | 대소문자 섞인 형식 | 소문자 |
| 바이트 (`input`, `data`) | 0x hex | 0x hex | 0x hex |

- JSON-RPC v1 열은 블록, 트랜잭션, receipt, 로그 결과가 기준이다. 다른 v1 메서드는 형식이 다를 수 있다.
- 예외가 있다. v1의 `feePayerSignatures[].v`는 10진 문자열이고 `authorizationList`의 0은 `"0x"`일 수 있다. GraphQL의 블록 `nonce`와 트랜잭션 `r`, `s`는 0x 16진이다.
- 주소는 대소문자를 무시하고 비교한다.
- 큰 정수는 JavaScript의 `number`로 바꾸지 않고 `BigInt`로 다룬다.
- 스키마의 타입 이름은 `String`이다. `BigInt`라는 scalar는 없다.
- `eth_getBlockBy*`, `eth_getTransaction*`, `eth_getBalance` 같은 표준 읽기 메서드는 `/rpc`에서도 v2 형식으로 답한다. `eth_getLogs`와 필터 메서드는 경로를 따른다. `/rpc`에서는 v1, `/rpc/v2`에서는 v2 형식이다.
- 알림의 `createdAt` 같은 시각은 RFC 3339 문자열이다.
- 알림 본문은 설정의 `payloadVersion`에 따라 다르다. `v2`는 JSON-RPC v2 형식을 따른다.

### 구독의 값

`payloadFormat`을 지정하지 않은 `/graphql/ws` 구독은 위 표를 따르지 않는다.

- 블록 번호, `logIndex`, `transactionIndex`가 JSON 숫자로 온다.
- `newBlock`의 `timestamp`도 JSON 숫자다. 블록 시각이 아니라 서버가 이벤트를 만든 시각이므로, 블록 시각은 블록을 조회해 읽는다.
- `newPendingTransactions`는 `type`이 `"0x2"` 같은 문자열이고 `nonce`와 `gas`가 JSON 숫자다.

`connection_init`에서 `payloadFormat: "graphql"`을 고르면 스키마의 형식으로 받는다.

## 2. 입력 형식

| 값 | GraphQL | JSON-RPC v1 | JSON-RPC v2 |
| --- | --- | --- | --- |
| 블록 번호 | 10진 문자열 | 메서드마다 다르다 | 0x 16진. 일부는 `latest`, `earliest`도 받는다 |
| `limit` | 정수 | 정수 | 정수 |
| 주소, hash | 0x hex | 0x hex | 0x와 정확한 길이 |

- GraphQL의 주소·hash 인자는 대부분 형식을 검사하지 않는다. 길이가 틀리면 다른 값으로 조회하므로 보내기 전에 확인한다.
- v1 `getBlock`의 `number`는 10진 문자열이나 JSON 숫자다. 다른 메서드의 인자는 `/openrpc.json`에서 확인한다.
- `addressBalance`의 `blockNumber: "0"`은 0번 블록이 아니라 최신이다.
- v2는 설명에 없는 파라미터 이름을 거절한다.

## 3. 커서와 페이지

| 프로토콜 | 요청 | 응답 | 기본·최대 `limit` |
| --- | --- | --- | --- |
| GraphQL (대부분의 목록) | `pagination: {limit, after}` | `pageInfo {hasNextPage endCursor}` | 10·100 |
| REST | `limit`, `offset`. `after`는 주소의 거래 목록만 | `pageInfo.hasNextPage`. `endCursor`는 주소의 거래 목록만 | 10·100 |
| JSON-RPC v2 `idx_listTransactions` | `after`, `limit` | `nextCursor` (끝은 `null`) | 20·100 |

`limit`이 최대를 넘으면 GraphQL은 100으로 줄이고 REST는 400으로 거절한다.
커서의 규칙은 [CONCEPTS의 커서](CONCEPTS.md#3-커서)를 본다.

## 4. 구독의 순서 번호

GraphQL 구독의 `next` 메시지에는 `extensions.sequence`가 있을 수 있다. 서버가 이벤트를 보관할 때만 붙는다.

1. `{ streamSequence }`를 읽는다. `null`이면 재개를 쓸 수 없다.
2. 필요한 상태를 조회한다.
3. `fromSequence`를 읽은 값에 1을 더해 구독한다.
4. 다시 연결할 때는 구독마다 마지막으로 받은 `sequence`에 1을 더한다. 받은 것이 없는 구독은 처음 값을 다시 쓴다.

- 한 연결의 구독들은 서로 다른 위치에 있을 수 있다. 연결 전체의 최댓값을 쓰면 이벤트를 빠뜨린다.
- 1번과 2번 사이의 변경은 조회 결과와 이벤트에 모두 나타날 수 있다. 같은 변경을 두 번 적용해도 결과가 같게 처리한다.
