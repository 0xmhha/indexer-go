# V2-POST-1 진행 2: T3

[plan.md](plan.md)의 T3을 했다. T4, T5, T6은 시작하지 않았다.

이제 RPC로 읽은 블록은 네 값을 헤더와 비교한 뒤에 저장한다.
하나라도 다르면 읽기가 실패하고, 기존 재시도 경로가 같은 높이를 다시 읽는다.

## 착수 전 확인

plan.md의 파일:줄을 기준 커밋에서 하나씩 출력해 대조했다. 모두 설명과 맞는다.
`evmdata/data.go`의 줄만 T2 때문에 밀렸다. 계획의 기준 `7951f5e1`에서는 맞는다.

## 바꾼 것

| 파일 | 내용 |
| --- | --- |
| `pkg/testchain/tamper.go` | 응답을 고치는 proxy. 단일 호출과 배치를 다룬다 |
| `pkg/testchain/chain.go` | 타입 1(access list) 거래를 만들 수 있다 |
| `pkg/app/commitment_log_test.go` | 앱의 logger 연결과 declared 모드 로그 |
| `pkg/source/rpc/rpc.go` | 검증 호출, `SetLogger`, 유형별 한 번 경고 |
| `pkg/source/rpc/metrics.go` | 메트릭 세 개 |
| `pkg/source/rpc/commitment_test.go` | plan.md 8.1의 source 테스트 |
| `pkg/chains/profile.go` | `CommitmentProfile`, `KnownTxTypesProfile` |
| `pkg/chains/evm/evm.go` | `WithCommitmentCheck`, `WithUnknownTxTypesRefused`, `TxDecoder`의 `Raw` 조건 |
| `pkg/chains/evm/hooks.go` | `WithReceiptDecoder`가 채워야 하는 값 |
| `pkg/chains/commitment.go` | bloom 불일치의 문구를 줄였다 |
| `x/stablenet/profile.go`, `x/arc/profile.go` | 모르는 유형을 거부한다 |
| `examples/chainprofile` | 인터페이스 확인 줄 |
| `pkg/app/app_bootstrap.go` | source에 logger를 연결한다 |
| `pkg/app/declared.go` | 검증하지 않는다는 시작 로그 |

검증은 `decodeReceipts`, 배치 경로, 빈 블록의 두 조기 반환에서 한다.
`decodeBlock`, `Block`, `BlockAt`에는 넣지 않았다. 설정, 플래그, 저장 형식, RPC 요청 수는 그대로다.

## 정한 것

- **bloom 문구.** bloom 두 개를 그대로 쓰면 한 줄이 1,000자를 넘는다.
  다른 바이트 수, 첫 위치, 그 위치의 두 값만 쓴다. 전체 값은 오류에 따로 담지 않는다.
- **`unverified` 메트릭.** 검증을 통과해 받은 블록만 센다.
  거부한 시도는 `mismatches`가 세므로 두 번 세지 않는다.
- **경고 시점.** 모르는 유형의 경고는 판정 전에 남긴다. 다른 값이 어긋나 거부한 블록에서도 유형을 알 수 있다.
- **끈 profile의 경고.** `SetLogger`에서 남긴다. source마다 한 번이다.
  `internal/executionops`의 source는 logger를 연결하지 않으므로 경고가 없다. 검증은 한다.
- **declared 모드 로그.** 기존 시작 로그와 따로 Info 한 줄을 남긴다.

계획에 적지 않은 것은 위의 다섯 가지다.

## 독립 검토 뒤에 고친 것

- **타입 없는 영수증.** 타입 1부터 4까지의 거래에서 영수증이 `type`을 빼면 거부했다. 전에는 타입 0으로 저장했다.
  이제 RPC 소스가 거래의 타입을 넣은 뒤 비교하고, 그 타입을 저장한다. 0이 아닌 다른 타입은 거부한다.
  검증을 끈 profile에서도 넣는다. declared 모드는 영수증을 디코딩하지 않고 로그로 만들므로 바꾸지 않았다.
- **경고 문구.** 다른 값이 어긋나 블록을 거부해도 참인 문장으로 바꿨다.
  유형 때문에 거부하는 profile은 경고를 남기지 않는다. 테스트로 확인했다.
- **테스트 추가.** `Raw` 없는 비 opaque 거래, app의 logger 연결, declared 모드 로그.
- **문서.** plan.md 3.3, 5.2, 5.4, 7절, 8절과 checklist.md를 고치고 T3b를 더했다.

타입 없는 영수증과 문구는 고치기 전에 실패했다.

```
--- FAIL: TestReceiptWithoutTypeTakesTheTransactionType/block_receipts/verified/absent
    Error: Received unexpected error:
--- FAIL: TestReceiptWithoutTypeTakesTheTransactionType/block_receipts/not_verified/absent
    expected: []byte{0x0, 0x1, 0x2, 0x3, 0x4}
    actual  : []byte{0x0, 0x0, 0x0, 0x0, 0x0}
--- FAIL: TestUnknownTypeWarningWhenTheBlockIsRefused
```

나머지 새 테스트는 기존 동작을 지키는 것이라 처음부터 통과했다.
조건이나 줄을 지우면 실패하는지 확인했다. `Raw` 길이 검사, 0일 때만 넣는 조건, `SetLogger`, declared 로그의 네 가지다.

## RED와 GREEN

### RED

구현 전에는 다섯 사례가 두 영수증 경로에서 모두 오류 없이 통과했다. 열 건 모두 같은 형태다.

```
--- FAIL: TestSourceRefusesAlteredBlock (0.01s)
    --- FAIL: TestSourceRefusesAlteredBlock/block_receipts/one_log_changed (0.00s)
        Error: Expected error with "chains: block data does not match its header" in chain but got nil.
    ...
    --- FAIL: TestSourceRefusesAlteredBlock/per_transaction_receipts/block_emptied (0.00s)
FAIL	github.com/0xmhha/indexer-go/pkg/source/rpc	0.505s
```

나머지 테스트는 새 기호를 쓰므로 이전 코드에서 컴파일되지 않는다.
그래서 구현을 하나씩 지워 실패하는지 확인했다.

| 지운 것 | 실패한 테스트 |
| --- | --- |
| 검증 전체 | 거부를 기대하는 테스트 전부 |
| 배치 경로의 빈 블록 검증 | `block_emptied`, 빈 블록의 네 사례 |
| `Receipts`의 빈 블록 검증 | 거래별 `block_emptied`, 빈 블록의 네 사례 |
| 배치 경로의 영수증 검증 | 배치의 네 사례, 유형, 영수증 타입 |
| 한 번 경고 조건 | `TestUnknownTypeWarnedOnceConcurrently` |

`TestSourceAcceptsHonestScenarios`와 `TestDeclaredHeadersAreNotVerified`는 검증이 없어도 통과한다.
정상 블록을 거부하지 않는지 보는 회귀 테스트다.

### GREEN

```
ok  	github.com/0xmhha/indexer-go/pkg/source/rpc	2.932s
```

## 확인

모두 통과했다. `-short`는 쓰지 않았다.

- `gofmt -l`: 출력이 없다.
- `go vet`: `pkg/source/rpc`, `pkg/chains/...`, `pkg/testchain`, `x/arc`, `x/stablenet`, `pkg/app`, `examples/chainprofile`.
- `golangci-lint`: 예제를 뺀 위 패키지에서 `0 issues.`
- `go test -p 2`: `pkg/source/...`, `pkg/fetch/...`, `pkg/chains/...`, `pkg/chainfeed/...`, `pkg/testchain/...`, `x/...`, `internal/source/...`.
- `go test ./internal/executionops/`.
- `pkg/app`은 이름으로 골라 두 번 돌렸다. golden, declared, era, node feed, balance, 알림 payload, 멀티체인 등이다.
- `go test -race ./pkg/source/rpc/`.
- 한 번 경고 테스트를 `-race -count=200`으로 `GOMAXPROCS=1`과 기본값에서 돌렸다.
- `make test-examples`, `make check-ast`, `python3 -B scripts/check_docs.py`.

기존 테스트의 기댓값, golden, snapshot은 바꾸지 않았다. 정상 블록을 거부한 기존 fixture는 없었다.

고친 뒤에 다시 돌렸고 모두 통과했다.

- `gofmt`, `go vet`, `golangci-lint`.
- `go test -race`: `pkg/source/...`, `pkg/chains/...`.
- `go test -p 2`: `x/arc`, `x/stablenet`, `pkg/fetch/...`.
- `go test ./pkg/app -run 'Commitment|Declared|Golden|Defect'`.
- `make test-examples`, `make check-ast`, `check_docs.py`, 한 번 경고의 `-count=200` 두 가지.

한 번 경고 테스트의 `-count=200`이 한 번 실패했다. 로컬 포트가 모자라 연결하지 못한 것이다.
테스트와 proxy가 연결 수를 제한하고 다시 쓰게 고쳤다. 그 뒤 두 설정에서 이어 돌려 통과했다.

## 확인하지 않은 것

- 실제 노드의 블록.
- `pkg/app` 전체 테스트와 `make test-postgres`.
- 거부한 블록이 앱에서 저장되지 않는지. T4의 일이다.
- 검증 비용. T5의 일이다.
