# 연동 전에 알아야 할 개념

색인한 데이터는 reorg로 바뀔 수 있고, 색인 범위 밖의 데이터는 비어 보일 수 있다.
이 문서는 화면이 잘못된 값을 보여 주지 않도록 알아야 할 다섯 가지를 설명한다.

## 1. Reorg

Reorg가 나면 서버는 갈라진 지점까지 되돌리고 새 체인을 다시 색인한다.
되돌린 블록은 orphan으로 따로 보관한다. 기본 설정에서는 최근 reorg 기록 1,000건까지 남긴다.

| 알 수 있는 곳 | 내용 |
| --- | --- |
| GraphQL `reorgs`, `reorg` | `forkNumber`(두 체인이 공유하는 마지막 블록), 되돌린 블록 목록 |
| GraphQL `orphanedBlock`, `orphanedBlocks`, `orphanedTransaction` | 되돌린 블록과 트랜잭션 |
| GraphQL 구독 `reorg` | reorg가 일어난 시점의 알림 |
| GraphQL 구독 `logs`, JSON-RPC 필터 | 되돌린 로그를 `removed: true`로 다시 전달 |

클라이언트는 다음과 같이 대응한다.

- `forkNumber`보다 높은 블록에서 읽어 둔 값을 버리고 다시 읽는다.
- `removed: true`인 로그는 앞서 받은 같은 로그의 효과를 취소한다. 같은 로그인지는 블록 hash와 `logIndex`로 판단한다. 한 트랜잭션이 새 블록에 다시 들어갈 수 있기 때문이다.
- `newBlock`과 `newTransaction` 구독은 되돌린 블록을 알려 주지 않는다. `reorg`도 함께 구독한다.
- 목록을 커서로 읽던 중이었다면 첫 페이지부터 다시 읽는다.
- `delivery: fast` 알림은 블록을 저장하기 전에 평가한다. 나중에 되돌려질 수 있는 블록의 알림이라고 보고 처리한다.

서버가 자동으로 되돌릴 수 있는 범위는 최근 128블록이다. 더 깊은 reorg가 나면 색인이 멈추고 운영자가 조치할 때까지 옛 데이터를 답한다.
화면은 `latestHeight`가 오래 멈춰 있는지 확인한다.

## 2. 최종성

어느 블록까지 색인할지는 서버 설정 `indexer.finality`가 정한다.

| 값 | 색인하는 블록 |
| --- | --- |
| `head` (기본) | 최신 블록까지. 체인에 따라 reorg가 날 수 있다 |
| `confirmations` | 최신 블록에서 정한 수만큼 뒤까지 |
| `finalized` | 노드가 확정했다고 답한 블록까지 |

- 클라이언트는 요청마다 최종성을 고를 수 없다. JSON-RPC v2는 `safe`, `finalized`, `pending`을 거절한다.
- `latestHeight`는 서버가 마지막으로 색인한 높이다. 체인의 최신 높이보다 낮을 수 있다.
- StableNet은 블록이 추가되는 즉시 확정되는 합의를 쓰므로 `head`가 알맞다.
- reorg가 있는 체인을 `head`로 색인하는 서버에 붙으면 위의 reorg 대응이 필요하다.

## 3. 커서

커서는 서버가 준 값을 그대로 돌려보내는 불투명한 값이다.

- GraphQL은 `pageInfo.endCursor`를 다음 `pagination.after`에 넣는다.
- JSON-RPC는 `nextCursor`를 다음 `after`에 넣는다. 마지막 페이지는 `null`이다.
- 커서는 같은 목록과 같은 필터에서만 쓴다.
- 일부 커서는 블록 번호나 트랜잭션 hash처럼 보인다. 형식에 기대어 직접 만들지 않는다.
- `offset`은 10,000(서버의 `api.max_offset`)까지만 받는다. 깊은 페이지는 커서로 읽는다.
- reorg 뒤에는 로그와 트랜잭션 커서가 `invalid pagination cursor`가 될 수 있다. 첫 페이지부터 다시 읽는다.
- 다음 페이지가 있는지는 `hasNextPage`로 판단한다. 페이지가 비어도 참일 수 있다.
- `scannedThrough`가 있는 목록에서 `hasNextPage`는 이번에 읽은 블록 안의 다음 페이지만 뜻한다. 거짓이어도 목록의 끝이 아니다.

목록마다의 순서와 거절 조건은 [API 안내의 Pagination](../API.md#pagination) 아래 절에 있다.

## 4. `scannedThrough`

`scannedThrough`가 있으면 서버가 요청한 범위를 다 읽지 않고 답했다는 뜻이다.
GraphQL `transactions`와 `logs`에만 있다. 블록을 차례로 읽는 조회는 한 요청에 10,000블록까지 읽는다.

| 조회 | `scannedThrough`의 뜻 | 이어 읽기 |
| --- | --- | --- |
| `transactions` | 읽은 가장 낮은 블록 | `filter.blockNumberTo`를 `scannedThrough - 1`로 |
| `logs` | 읽은 가장 높은 블록 | `filter.blockNumberFrom`을 `scannedThrough + 1`로 |

- 10,000블록을 넘는 범위를 주면 `transactions`는 최신 쪽만, `logs`는 오래된 쪽만 읽는다.
- 순서를 지킨다. 먼저 `hasNextPage`가 거짓이 될 때까지 같은 범위를 커서로 읽는다. 그다음 커서를 빼고 블록 범위를 바꾼다.
  페이지가 남았는데 범위부터 바꾸면 그 사이의 결과를 빠뜨린다.
- `transactions`의 `scannedThrough`가 1이면 `blockNumberTo`에 `"0"`을 넣지 않는다. 0은 "상한 없음"이라 최신 블록부터 다시 읽는다.
- `blockNumberFrom`과 `blockNumberTo`는 10진 문자열로 보낸다. `"0x10"`처럼 읽을 수 없는 값은 오류 없이 무시되고 그 제한이 없는 조회가 된다.
- REST `/v1/transactions`의 응답에는 `scannedThrough`가 없다. 범위를 주지 않거나 10,000블록보다 넓게 주면 최신 쪽만 읽고 그 사실을 알리지 않는다. 끝까지 읽어야 하면 GraphQL을 쓴다.
- `scannedThrough`가 `null`이 아닌 동안에는 "결과 없음"을 화면에 확정해 보여 주지 않는다.

## 5. 부분 커버리지

빈 결과는 "체인에 없다"일 수도 있고 "서버가 수집하지 않았다"일 수도 있다.

| 원인 | 보이는 모습 |
| --- | --- |
| 서버가 0번보다 높은 블록부터 색인했다 | 그 전의 블록과 거래가 없다 |
| 기능이 꺼져 있다 (예: `token.holders`) | 오류 없이 빈 목록 |
| `address.index`가 꺼졌거나 다 채우지 못했다 | `idx_listTransactions`는 `-32053` |
| 메서드가 읽는 기능이나 색인이 요청 범위를 담지 못한다 | JSON-RPC `-32054`, `data.feature` |
| 호출 trace를 수집하지 않았다 | `-32051`, 또는 `collected: false` |
| 잔액 기록이 없는 계정 | `eth_getBalance`는 `-32000`. GraphQL `addressBalance`는 `0`이나 genesis 잔액을 답할 수 있고, 실행 수집 모드에서는 오류를 답한다 |

구분하는 방법은 다음과 같다.

- `GET /version`의 기능 목록에서 필요한 기능이 켜져 있는지 확인한다.
- 내부 거래처럼 `collected` 필드가 있는 결과는 그 값을 먼저 본다.
- 어느 블록부터 색인했는지 확인할 수 없으면 "데이터 없음" 대신 "색인된 데이터 없음"으로 표시한다.
- GraphQL `addressBalance`의 값만으로는 기록이 있는지 알 수 없다. 기록이 필요하면 `eth_getBalance`로 확인한다.
