# 통계에서 거래와 receipt 짝짓기

## 배경

저장소는 갖고 있지 않은 receipt를 목록에서 빼고 돌려준다. gas 통계와 상위 주소 목록은 `receipts[i]`를 `Transactions[i]`의 것으로 읽었다.
그래서 receipt 하나가 없으면 그 뒤의 거래가 모두 옆 거래의 gas를 받았다. `TopMiners`는 전부터 해시로 짝지었고 가격 규칙만 달랐다. 대상은 `internal/storage/history`다.

## 바꾼 것

- `eachPaid`가 거래를 `TxHash`가 같은 receipt와 짝짓는다. receipt가 없는 거래는 통계에서 뺀다.
- 위치가 모두 맞으면 map을 만들지 않는다. 처음 어긋난 거래부터 map으로 찾는다. 목록의 nil receipt는 건너뛴다.
- `GasStatsByBlockRange`, `GasStatsByAddress`, `TopAddressesByGasUsed`, `TopAddressesByTxCount`, `TopMiners`가 `eachPaid`를 쓴다.
- `TopMiners`의 수수료는 `ReceiptGasPrice`로 계산한다. 주소별 통계와 같은 가격이다.
- `TokenBalances`는 topic이 정확히 3개인 Transfer log만 센다. 자기 자신에게 보낸 전송은 더하고 뺀다.
- `history`는 `internal/features/token`을 import하지 않고 topic 수를 직접 검사한다. 저장소 계층이 feature에 기대지 않게 하기 위해서다.

`GasStats.TransactionCount`는 지금처럼 블록의 receipt 수다. 평균 gas price의 기준(fee cap)도 바꾸지 않았다.
GraphQL 설명은 그대로 맞아서 schema를 바꾸지 않았다.

## 이전과 값이 달라지는 경우

| 값 | 조건 | 차이 |
|---|---|---|
| 주소별 gas, 수수료, 거래 수, 상위 목록 | 블록에 없는 receipt가 있거나 순서가 다르다 | 각 거래가 자기 receipt의 값을 받는다 |
| `averageGasPrice` | 위와 같다 | receipt가 있는 거래의 가격만 평균한다 |
| `topMiners.totalRewards` | effective gas price가 거래의 `GasPrice`와 다르다 | 실제로 낸 가격으로 계산한다 |
| `topMiners.totalRewards` | `GasPrice`가 없다 | 전에는 0이었고 이제 수수료를 센다 |
| `topMiners.totalRewards` | receipt에 effective price가 없고 fee cap이 `GasPrice`와 다르다 | fee cap으로 계산한다 |
| `tokenBalances` | 자기 자신에게 보낸 전송이 있다 | 전에는 금액만큼 늘었고 이제 변하지 않는다 |
| `tokenBalances` | data가 32바이트 이상인 topic 4개짜리 Transfer log가 있다 | ERC-20 금액으로 세지 않는다 |

통계는 조회할 때 계산하므로 다시 색인할 필요가 없다. effective price가 fee cap보다 낮은 체인에서는 `totalRewards`가 전보다 작다.

## 테스트

- `internal/storage/history/receipts_test.go`는 `ReceiptRangeReader`가 있는 경우와 없는 경우를 모두 돌린다.
- port 계약에 `GasStats/MissingReceipt`를 더하고, `FeesUseEffectiveGasPrice`에 miner 수수료를 더했다. 두 driver가 함께 지킨다.

구현 전에는 다음이 실패했다.

- receipt가 처음이나 중간에 없는 경우, 순서가 다른 경우
- nil receipt(panic)
- effective price가 `GasPrice`와 다른 경우, `GasPrice`가 없는 경우, fee cap만 있는 경우
- 자기 전송, topic 4개짜리 log
- Pebble port 계약의 `MissingReceipt`와 miner 수수료

마지막 receipt가 없는 경우는 구현 전에도 통과했다. 위치가 어긋나지 않기 때문이다.

## 결과

| 명령 | 결과 |
|---|---|
| `go test -p 2 ./internal/storage/history ./pkg/storage ./pkg/core/port/... ./pkg/api/graphql/...` | 통과 |
| `scripts/test-postgres.sh`로 `./pkg/storage/postgres`, `./pkg/app`의 계약과 통계 테스트 | 통과 |
| `go test ./pkg/app -run 'Golden\|Snapshot\|Stat\|Histor'` | 통과, golden 변화 없음 |
| `golangci-lint` (history, core/port) | 0 issues |
| `make check-ast` | 새 위반 0건 |
