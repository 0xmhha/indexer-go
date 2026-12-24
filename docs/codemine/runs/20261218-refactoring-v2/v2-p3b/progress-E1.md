# P3B-E1 blob 요금

## 재현

era1 archive로 색인하면 재현된다. era1 receipt에는 consensus 필드만 있다. blob 일정을 주는 profile이 없어 `BlobGasPrice`가 비고, `balance.native`가 blob 요금을 뺀 채 계산한다.

구현 전 `go test ./pkg/app -run UnpricedBlobGas`의 실패다(발췌).

```
indexed native balances differ from the chain
0x1efF... after block 1: indexed 99999958000000000000, chain 99999564784000000000
0x2B5A... after block 1: indexed 99999915999999998993, chain 99999129567999998993
0xe1AB... after block 2: indexed 999915999999999991, chain 999129567999999991
```

era1 경로, `state_prefetch`, backfill, reorg 네 경우가 모두 실패했다. reorg 사례는 처음에 새 branch가 옛 head보다 짧아 다른 이유로 실패했다. branch를 늘린 뒤 같은 잔액 차이로 실패했다.

## 설계

- 거래와 receipt를 직접 본다. blob hash가 있는 거래의 receipt가 `BlobGasUsed > 0`이고 `BlobGasPrice`가 nil인 거래의 `chains.GasPayer`를 모은다. `pkg/chains` 인터페이스는 바꾸지 않았다.
- 블록의 잔액 변화를 모두 적용한 뒤 기존 `resync`를 호출한다. 음수 잔액으로 걸린 계정과 합쳐 계정당 한 번만, 주소 순서로 실행한다.
- 거래별 history 행은 그대로 남는다. 마지막에 블록 처리 후 잔액을 담은 행이 하나 더 붙는다. 그 앞의 행은 blob 요금만큼 큰 값을 가진다.
- 처음 보는 계정은 기존대로 블록 직전 잔액을 읽고, 블록 처리 후 잔액을 한 번 더 읽는다.
- 상태가 없으면 블록이 실패한다. `allow_pruned_state: true`면 경고하고 요금이 빠진 값을 남긴다. 노드가 응답하지 않으면 설정과 관계없이 실패한다.
- 실패한 거래도 blob 요금을 내므로 `Status`를 보지 않는다.
- execution 모드는 `applyExecutionBalances`로 먼저 빠지므로 영향이 없다.
- `state_prefetch` 경로도 같은 `applyDeltas`를 쓴다. 블록 처리 후 잔액은 writer에서 읽는다.
- 가격이 있는 receipt에는 노드 조회가 늘지 않는다.

## 계획과 다른 점

- 계획은 로그 수준을 정하지 않았다. 가격이 없어 맞춘 경우는 Debug로 남긴다. blob 거래마다 Warn이 쌓이지 않게 하려는 것이다. 맞추지 못한 경우는 Warn이다. 로그에 `cause` 필드를 더했다.
- `pkg/testchain`을 고쳤다. blob 거래를 만들 수 없었다. `TxSpec.NoBlobGasPrice`, 상수 `BlobGasPrice`, `BlobTx` 지원을 더했다.

## 체인 profile

- `x/stablenet`과 generic EVM은 `TxFeeDeltas`를 쓴다. payer의 잔액을 노드 값으로 맞추므로 회계 규칙이 달라도 결과는 노드와 같다.
- `x/arc`의 노드는 blob 거래를 pool에 받지 않는다(`x/arc/blobs.go`). 과거 블록에 없다는 증명은 아니다. 있다면 같은 규칙이 적용된다.
- StableNet 노드가 blob 거래를 받는지는 확인하지 않았다.

## 리뷰 뒤 고친 것

- 다른 타입의 거래가 receipt에 blob gas를 적는 체인이 있을 수 있어 blob 거래만 대상으로 좁혔다.
- 음수 잔액으로 걸린 계정은 원인을 그대로 두고 Warn으로 남긴다.
- 이미 색인한 구간은 고쳐지지 않는다는 점과 중간 이력의 값을 `docs/CONFIG.md`에 적었다.

## 검사

| 검사 | 결과 |
|---|---|
| `go build ./...`, `go vet ./...`, `gofmt -l` | 통과 |
| `go test -race` balance, testchain | 통과 |
| `go test -race ./pkg/app -run` (blob, 잔액, 상태, backfill, golden, era) | 통과 |
| PostgreSQL `scripts/test-postgres.sh -run` (blob, 잔액, 상태, backfill) | 통과 |
| `make lint` | 0 issues |
| `make check-ast` | 새 위반 0 |
| `scripts/check_docs.py`, `git diff --check` | 통과 |

새 동시성 코드는 없어 count=200은 돌리지 않았다.

## 확인하지 않은 것

- 전체 PostgreSQL suite. 전체 short 테스트는 리뷰 지적을 고친 뒤 통과했다.
- 실제 체인의 blob 블록을 담은 era1 파일. 테스트 chain으로만 확인했다. go-ethereum이 공개하는 era1은 merge 이전 구간이라 blob 블록이 없다. 어떤 체인의 export가 blob 블록을 담는지는 확인하지 않았다.
- 대용량 backfill에서 늘어나는 조회 시간.
