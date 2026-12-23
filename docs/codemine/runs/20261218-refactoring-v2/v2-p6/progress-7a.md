# 진행 7a: v2 JSON 인코딩 (P6-7 첫 커밋)

## 범위

패키지 `pkg/core/model/jsonv2`와 시험을 만들었다. 이 인코딩을 쓰는 JSON-RPC 메서드와 알림은 아직 없다. v1 출력은 바꾸지 않았다.

## 설계

- 함수는 `Block`, `Transaction`, `Receipt`, `Log` 네 개다. 모두 `json.RawMessage`를 돌려준다.
- 필드 순서를 고정하려고 map 없이 순서대로 쓰는 작은 writer를 썼다.
- 형식 규칙은 [method-names-v2.md](method-names-v2.md)의 "v2 JSON 형식"에 적었다.
- `Receipt`는 트랜잭션을 반드시 받는다. 없으면 `to`를 틀리게 `null`로 쓰게 되기 때문이다. receipt와 트랜잭션의 hash가 다르면 오류다.
- 확장의 JSON 형식은 `model.ExtCodec`의 새 필드 `JSON`(`model.ExtJSON`)에 둔다. 저장 codec의 API는 그대로다.
- 등록한 확장은 `evm.header`와 `stablenet.fee_delegation` 둘이다. Arc는 모델 확장이 없다. Arc의 native 이체 로그는 일반 로그다.

### 확장 형식과 이름

- `RegisterExtCodec`은 `JSON`이 없으면 panic한다. 아무것도 보이지 않는 확장은 `model.NoJSON()`을 쓴다. `ErrNoJSONForm`은 등록하지 않은 key에서만 난다.
- 표준 이름 목록은 `pkg/core/model` 한 곳에 있다(`IsStandardJSONName`). `root`, `blockTimestamp`, `totalDifficulty`도 예약한다. 표준 이름, 빈 이름, 다른 확장의 이름을 선언하면 등록이 panic한다.
- 선언하지 않은 이름이나 같은 이름을 두 번 쓰면 `ErrExtensionField`다.
- JSON으로 `null`인 값은 뺀다. UTF-8이 아니거나 object key가 겹치면 `ErrExtensionValue`다.

## 계획과 다른 점, 직접 정한 것

- `extraData`, `difficulty`, `size`처럼 지시에 목록이 없던 값도 "모르면 뺀다"를 따랐다. `difficulty`, `logsBloom`, `value`, `v`, `r`, `s`가 모델에서 nil이거나 비면 뺀다. 디코더가 만든 값에는 항상 있다.
- opaque 트랜잭션은 `accessList`를 빈 배열로 쓰지 않고 뺀다. 읽은 적이 없는 값이다.
- `maxFeePerGas`와 `maxPriorityFeePerGas`는 타입 0, 1에서 쓰지 않는다. go-ethereum 변환이 이 두 타입의 cap을 `gasPrice`로 채우므로 nil로는 구분할 수 없다. 체인 타입 번호는 쓰지 않았다.
- `blobGasUsed`는 receipt에서 0이면 뺀다. 블록의 `blobGasUsed`는 헤더에 있으면 0도 쓴다.
- `totalDifficulty`는 모델에 없어 인자를 두지 않았다. 나중에 필드를 더할 수 있다.
- fee delegation의 `extensions` 값은 `senderTransactionHash`, `feePayerInvalid`다. fee payer 서명이 없으면(`fv`, `fr`, `fs`가 모두 0) 세 필드를 뺀다.
- `Transaction`의 위치는 `*Location`이다. nil이면 블록 필드 셋이 `null`이다.

## RED

구현 전 `go test ./pkg/core/model/jsonv2/`:

```
pkg/core/model/jsonv2/extension_test.go:26:43: undefined: model.ExtJSON
pkg/core/model/jsonv2/extension_test.go:43:3: unknown field JSON in struct literal of type "github.com/0xmhha/indexer-go/pkg/core/model".ExtCodec
pkg/core/model/jsonv2/jsonv2_test.go:44:39: undefined: jsonv2.Location
pkg/core/model/jsonv2/jsonv2_test.go:62:55: undefined: jsonv2.BlockOptions
```

구현 뒤 처음 돌렸을 때 go-ethereum이 타입 0, 1의 JSON을 다른 hash로 읽었다. 시험 자료의 receipt 가격이 서명한 `gasPrice`와 달랐기 때문이다. 아래 "`gasPrice` 규칙"을 정하게 된 사정이다.

## 확인

- 골든: legacy(보호, 비보호), 타입 1~4, contract 생성, StableNet `0x16`, Arc native 이체 로그, pre-London, post-Prague, EIP-7928 헤더, removed 로그.
- go-ethereum `UnmarshalJSON`으로 타입 0~4의 트랜잭션 hash와 receipt의 consensus 인코딩, 헤더 hash를 비교했다. EIP-7928 헤더는 go-ethereum이 새 필드를 모르므로 evm 프로필로 다시 decode해 hash를 확인했다.
- 노드 응답 비교: StableNet `live_vectors.json`, Arc testnet 기록 5블록, sepolia 헤더, `pkg/testchain` 응답. 차이는 `recorded_test.go`의 `knownDifferences` 한 표에 있다. 예외는 기록 출처별로 나눴다. StableNet 기록의 차이는 `totalDifficulty`와 우리가 더한 `extensions`, Arc 기록의 차이는 `blockTimestamp`뿐이다.
- `FuzzEncode` 30초(약 33만 회)와 검토 반영 뒤 20초(약 17만 회)에서 panic이 없었다.
- 검토에서 살아남은 변이 6개와 "receipt 없는 `gasPrice`를 fee cap으로 쓰기" 변이를 `-overlay`로 넣어 시험이 모두 잡는 것을 확인했다.
- 참고 benchmark(Apple M4, 트랜잭션 200개, `pkg/api/jsonrpc`의 `BenchmarkBlockEncoding`): v1 약 1.15 ms, 25,000 allocs. v2 약 0.22~0.33 ms, 1,800 allocs. v1은 저장소 없이 재서 receipt 조회가 빠져 있다.

| 검사 | 결과 |
| --- | --- |
| `gofmt -l`, `go build ./...`, `go vet ./...` | 통과 |
| `go test -race -count=1` (`pkg/core/model/...`, `pkg/chains`, `pkg/chains/evm`, `pkg/chains/capabilities/feedelegation`, `pkg/api/jsonrpc`) | 통과 |
| `go test -count=1` (`x/stablenet/...`, `x/arc`) | 통과 |
| `go test -count=1 pkg/storage/...` | 검토 반영 전에 통과. 반영 뒤에는 저장 코드가 바뀌지 않아 다시 돌리지 않았다 |
| `make test-examples` | 통과 |
| `go test ./pkg/app -run 'Golden\|APISnapshot\|Snapshot\|Chains'` | 통과, golden 변경 없음 |
| `make lint` (go1.26.8) | 0건 |
| `make check-ast` | 새 위반 0건 |
| `check_docs.py`, `git diff --check` | 통과 |

새 동시성 코드는 없어 `-count=200`은 돌리지 않았다. PostgreSQL 시험과 `make test` 전체는 돌리지 않았다.

## 확인하지 못한 것

- StableNet 노드가 legacy 트랜잭션의 `gasPrice`로 무엇을 답하는지 확인하지 않았다. 기록에는 타입 `0x2`, `0x16`만 있다.
- `0x16` 말고 다른 chain 확장이 붙은 receipt의 노드 응답은 없다.
- `testdata/execution`의 실행 fixture는 RLP 자료라 JSON 비교에 쓰지 않았다.

## `gasPrice` 규칙

- 타입 0과 1은 서명한 값이다. go-ethereum의 `newRPCTransaction`과 같다.
- 나머지 타입에서 채굴된 트랜잭션은 receipt의 `effectiveGasPrice`다. receipt나 그 값이 없으면 뺀다.
- pending 트랜잭션은 fee cap이다.

검토 반영의 RED는 `undefined: model.NoJSON`, `undefined: jsonv2.ErrExtensionValue`, `undefined: model.IsStandardJSONName`, `cannot use nil as jsonv2.Location value`였다. 컴파일 실패라서 개별 시험의 실패 문구는 없다.
