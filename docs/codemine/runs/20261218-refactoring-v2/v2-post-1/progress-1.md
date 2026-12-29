# V2-POST-1 진행 1: T1, T2

[plan.md](plan.md)의 T1과 T2를 했다. T3부터는 하지 않았다.

RPC 소스는 아직 `VerifyCommitments`를 호출하지 않는다. 따라서 수집 동작은 바뀌지 않았다.
변조된 RPC 블록은 지금도 전처럼 저장된다.

## 바꾼 것

| 파일 | 내용 |
| --- | --- |
| `pkg/chains/commitment.go` | 공유 규칙과 `VerifyCommitments` |
| `pkg/chains/commitment_test.go` | 항목별 불일치, 모르는 유형, 빈 블록, 영수증 인코딩 |
| `x/arc/commitment_test.go` | 기록한 testnet 블록 5개 |
| `x/stablenet/commitment_test.go` | 기록한 블록 5개. 33번에 0x16 거래가 있다 |
| `pkg/chainfeed/evmdata/data.go` | `ListRoot`, `CheckGasUsed`, `CheckBloom`을 쓴다 |
| `pkg/chainfeed/evmdata/data_test.go` | 결함이 하나인 거부 사례와 오류 문자열 |

## 정한 것

- **영수증 개수.** 거래 수와 영수증 수가 다르면 `receipt_root` 불일치로 거부한다. 루트를 건너뛰는 블록도 같다.
  계획에는 없는 사전 조건이다. 영수증 타입을 거래와 짝지으려면 개수가 같아야 한다.
- **없는 거래.** 거래 목록의 nil 항목은 `tx_root` 불일치다.
- **0번 블록.** 거래가 없는 0번 블록은 `gas_used`를 비교하지 않는다. `Skipped`에도 넣지 않는다.
  `Skipped`는 확인하지 못한 값을 알리는 자리인데, 이 값은 실행 결과가 아니다.
- **`CheckLogsBloom`의 블록 번호.** 인자가 영수증뿐이라 영수증의 번호를 쓴다. `VerifyCommitments`는 블록 번호로 덮어쓴다.
- **`EncodeReceipt`의 구조.** `pkg/core/gethconv`를 거치지 않고 자체 구조체로 RLP를 만든다.
  `pkg/chains`가 `pkg/core/model`만 import하는 상태를 유지한다.
- **0x16의 비교 기준.** go-ethereum은 모르는 타입의 영수증을 타입 바이트만 쓴다.
  테스트는 type 2의 인코딩에서 타입 바이트를 바꿔 기대값으로 쓴다. 33번 블록의 영수증 루트도 같은 형식을 확인한다.
- **`evmdata`의 순서.** nil 영수증과 bloom 길이를 모든 영수증에 먼저 본다.
  결함이 둘 이상인 입력은 보고하는 오류가 달라질 수 있다. 거부하는 입력은 같다(plan.md 3.2).
- **`trieValues`.** `evmdata`에서 지우고 `pkg/chains`로 옮겼다.

## RED와 GREEN

### T1 RED

구현 전에는 컴파일이 실패했다. 결함의 증거는 아니고 규칙이 없었다는 뜻이다.

```
pkg/chains/commitment_test.go:53:24: undefined: chains.VerifyCommitments
pkg/chains/commitment_test.go:53:56: undefined: chains.CommitmentRules
x/arc/commitment_test.go:32:29: undefined: chains.CheckLogsBloom
FAIL	github.com/0xmhha/indexer-go/pkg/chains [build failed]
FAIL	github.com/0xmhha/indexer-go/x/arc [build failed]
FAIL	github.com/0xmhha/indexer-go/x/stablenet [build failed]
```

### T2 이전 전

동작 보존 작업이라 RED가 없다. `data.go`를 고치기 전에 거부 사례 11개가 통과했다.

```
--- PASS: TestDecodeRefusalMessages (0.00s)
ok  	github.com/0xmhha/indexer-go/pkg/chainfeed/evmdata	0.611s
```

### GREEN

이전 뒤에 같은 사례가 그대로 통과한다. 아래 명령이 종료 코드 0으로 끝났다.

```
go test -p 2 -count=1 ./pkg/chains/... ./pkg/chainfeed/... ./pkg/source/... ./pkg/execution/... ./x/arc/... ./x/stablenet/...
ok  	github.com/0xmhha/indexer-go/pkg/chains	1.377s
ok  	github.com/0xmhha/indexer-go/pkg/chainfeed/evmdata	1.100s
ok  	github.com/0xmhha/indexer-go/pkg/source/facts	5.259s
ok  	github.com/0xmhha/indexer-go/pkg/execution	2.928s
ok  	github.com/0xmhha/indexer-go/x/arc	0.387s
ok  	github.com/0xmhha/indexer-go/x/stablenet	0.908s
```

그 밖의 확인이다.

- `gofmt -l pkg x`: 출력이 없다.
- `go vet`(`pkg/chains/...`, `evmdata`, `x/arc`, `x/stablenet`): 통과했다.
- `golangci-lint`(같은 패키지): `0 issues.`
- `make check-ast`: `0 new violations, 0 baseline entries gone`
- `python3 -B scripts/check_docs.py`: `0 errors`
- 체인 식별자 한도(`TestChainIdentifierLimits`): 파일을 고치지 않고 통과했다.

## 독립 검토에서 고친 것

기능 결함은 나오지 않았다. 조건을 지워도 통과하는 테스트가 셋 있어 사례를 고치거나 더했다. 고친 뒤에는 세 조건을 각각 지운 코드가 모두 실패한다.

- 영수증 타입: 헤더의 `receipt_root`까지 바뀐 타입에 맞춰야 타입 비교만 남는다.
- 오류의 블록 번호: 영수증이 다른 번호를 가질 때도 블록의 번호를 쓴다.
- 0번 블록: 거래가 있으면 `gas_used`를 비교한다.

`ListRoot`에 빈 항목을 넘기면 안 된다는 것과 `VerifyCommitments`의 예외를 주석에 적었다.

## 확인하지 않은 것

- 실제 노드의 블록. 저장소의 기록 블록과 `testchain` 블록만 봤다.
- `-race`. 새 동시성 코드가 없다.
- 전체 테스트, `make test-postgres`, `make test-examples`. T3과 T4에서 필요하다.
- plan.md의 파일:줄 전부. T1, T2에 쓰는 곳만 코드에서 확인했다. 그래서 착수 전 항목은 남겨 두었다.
- 검증 비용. T5의 일이다.
