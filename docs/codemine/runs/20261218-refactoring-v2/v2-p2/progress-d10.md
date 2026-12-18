# D10 진행 기록: 기본 수수료 없는 블록의 StableNet 수수료 대납 가스 가격

## 결정 변경 (2026-12-18, 맨 앞에 둔다)

결정이 B(min 규칙)에서 A(`GasFeeCap` 규칙 유지, nil 가드 유지)로 바뀌었다. 아래 "결정"과 "RED 출력"은 처음 구현의 기록이고, 현재 규칙이 아니다.

이유는 리뷰 H1이다(`review-d10.md`). min 규칙은 노드가 실행하는 규칙이 아니다. go-stablenet 4d17eea018c8 기준이다.

- 0x16의 `gasPrice()`는 `GasFeeCap`이다(`core/types/tx_fee_delegation.go:124`).
- 메시지 가격은 `baseFee != nil`일 때만 덮어쓴다(`core/state_transition.go:177`, `:190-192`).
- Anzeon 영수증은 `msg.GasPrice`를 쓴다(`core/state_processor.go:157-158`).
- `DeriveFields`의 Anzeon 분기는 `baseFee == nil`이면 `GasPrice()`를 쓴다(`core/types/receipt.go:406-409`).
- `effectiveGasPrice`(min)는 비 Anzeon 분기에서만 쓴다(`receipt.go:396-397`).

바뀐 것은 다음과 같다.

- `x/stablenet/feedelegation.go`는 `NoBaseFeeGasFeeCap`으로 되돌렸고 주석에 이유와 위치를 적었다.
- nil 가드와 경계 테스트는 그대로 둔다.
- `TestFeeDelegationNoBaseFeeUsesMinTipFeeCap`을 `TestFeeDelegationNoBaseFeeUsesFeeCap`으로 바꿨다. 모든 케이스가 `GasFeeCap`을 기대한다.
- L1: 등록된 프로필 경로(`profile.go:39`, `DeriveReceipts`, `pkg/chains/evm/binary.go:197`)로 0x16을 base fee 없는 블록에서 확인하는 `TestFeeDelegationNoBaseFeeReceiptsThroughProfile`을 추가했다. 라이브 벡터 블록 33을 쓰고 모델의 tip과 fee cap만 바꾼다.
- 설계 문서의 틀린 전제를 정정했다(`docs/analysis/refactoring-v2-design.md`, `v2-p2/plan.md`의 두 곳).

변이 검사: 규칙을 `NoBaseFeeMinTipFeeCap`으로 잠시 바꾸면 `TestFeeDelegationNoBaseFeeUsesFeeCap/tip_below_fee_cap`과 `TestFeeDelegationNoBaseFeeReceiptsThroughProfile`이 실패한다. 되돌리면 통과한다.

게이트 정정: 앞서 쓴 `-run TestBalance`는 일치하는 테스트가 없었다. 실제 이름은 `TestNativeBalances*`다. 그래서 앞의 "5개 통과"는 `TestBalance`와 무관하다. 이번에는 `TestNativeBalances`로 다시 돌렸다.

| 게이트 | 결과 |
| --- | --- |
| `go build ./...`, `go vet ./...` | 통과 |
| `GOTOOLCHAIN=go1.26.8 make lint` | 0 issues |
| `go test -count=1 ./pkg/chains/... ./x/stablenet/...` | 통과 |
| `go test ./pkg/app -run 'TestGolden\|TestSchemaSnapshot\|TestMethodsStayServed\|TestNativeBalances'` | 통과 (8개, `TestNativeBalancesMatchChainStableNet` 포함) |

golden과 balance 기댓값은 바뀌지 않았다.

---

`decisions/` 폴더가 없어 `v2-p2/`에 쓴다. 브랜치는 `fix/stablenet-no-base-fee-tip`이다.

## 결정

사용자가 2026-12-18에 승인했다. base fee가 없는 블록에서 StableNet 수수료 대납
트랜잭션(0x16)의 유효 가스 가격은 `min(GasTipCap, GasFeeCap)`이다. 이전에는
`GasFeeCap`이었고, 이는 go-wbft의 규칙이다.

근거는 다음과 같다.

- go-stablenet `core/types/tx_fee_delegation.go:133-141`이 baseFee 0으로 `min(tip, feeCap)`을 쓴다.
- 공식 네트워크는 LondonBlock 0이다(`params/config.go:56` 메인넷 8282, `:167` 테스트넷 8283). 이 분기를 타지 않는다.
- 바뀌는 것은 London 이전 설정의 커스텀 StableNet 체인뿐이다.

## 변경

- `x/stablenet/feedelegation.go`: `NoBaseFeeGasFeeCap`에서 `NoBaseFeeMinTipFeeCap`으로 바꿨다.
- `pkg/chains/capabilities/feedelegation/options.go`: `NoBaseFeeGasPrice`에 nil 처리를 넣었다.
- `x/stablenet/anzeon.go`: 수수료 규칙 설명에 base fee 없는 블록의 규칙을 적었다.
- 다른 체인은 건드리지 않았다. go-wbft 쪽 `NoBaseFeeGasFeeCap`은 그대로 동작한다(`TestNoBaseFeeRule`, 경계 케이스 통과).

Anzeon은 `EffectiveGasPrice`(`x/stablenet/anzeon.go:36`)에서 `b.BaseFee == nil`이면
`feeDelegationCapability.NoBaseFeeGasPrice`를 호출한다. 이 함수는 프로필에
`evm.WithEffectiveGasPrice`로 등록되어(`x/stablenet/profile.go:39`) 바이너리
영수증 경로(`pkg/chains/evm/binary.go:197`)에서만 쓰인다.

## nil 조사

`NoBaseFeeGasPrice`는 `GasTipCap`, `GasFeeCap`, `GasPrice`를 nil 검사 없이 썼다.
nil이면 `Set(nil)`과 `Cmp(nil)`이 패닉한다. 디코더가 nil을 만들 수 있는지 확인했다.

| 경로 | nil 가능 여부 | 근거 |
| --- | --- | --- |
| 0x16 JSON | 불가능 | `decode.go:36-45`가 `maxPriorityFeePerGas`, `maxFeePerGas`가 없으면 거부한다. 모델은 `decode.go:163-165`에서 채운다. |
| 0x16 바이너리(era1) | 불가능 | `binary.go:42-51`이 RLP를 `*big.Int`로 디코딩한다. RLP는 항상 값을 할당한다. |
| 다른 타입의 geth 디코딩 | 불가능 | `gethconv.go:183` 등이 `tx.GasTipCap()`, `GasFeeCap()`, `GasPrice()`를 쓴다. geth는 항상 non-nil을 준다. |
| 알 수 없는 타입(opaque) JSON | 가능 | `evm.go:305-307`이 `*hexutil.Big`을 그대로 변환해 필드가 없으면 nil이다. |

opaque 트랜잭션은 JSON 경로에만 있다. 바이너리 경로는 알 수 없는 타입을
`ErrUnsupportedBinary`로 거부한다(`binary.go:130-132`). 그리고 유효 가스 가격은
바이너리 영수증에서만 계산한다. 그래서 실제 경로에서는 nil이 도달하지 않는다.
그래도 가드는 넣었다.

정한 동작은 다음과 같다. doc comment에도 같은 내용을 적었다.

- 다른 타입의 `GasPrice`가 nil이면 nil을 돌려준다.
- 0x16의 `GasFeeCap`이 nil이면 nil을 돌려준다.
- min 규칙에서 `GasTipCap`이 nil이면 `GasFeeCap`을 돌려준다.
- 0을 만들어 넣지 않는다. nil은 영수증에 "없음"으로 저장된다(`pkg/core/model/codec.go:310`의 `optBig`).

확인하지 못한 것: `LondonEffectiveGasPrice`(`pkg/chains/evm/binary.go:52-57`)와
Anzeon의 base fee 있는 분기(`x/stablenet/anzeon.go`)도 `tx.GasFeeCap`, `tx.GasTipCap`을
검사 없이 쓴다. 이 작업 범위 밖이라 고치지 않았다. 같은 이유로 도달하지 않는다고 본다.

## RED 출력

수정 전 코드에서 실행했다.

StableNet 수준(`test: show stablenet fee delegation ignores the tip without a base fee`, `fc9c71e`):

```
--- FAIL: TestFeeDelegationNoBaseFeeUsesMinTipFeeCap (0.00s)
    --- FAIL: TestFeeDelegationNoBaseFeeUsesMinTipFeeCap/tip_below_fee_cap (0.00s)
            Error:      	Not equal:
            	            	expected: 3
            	            	actual  : 100
FAIL	github.com/0xmhha/indexer-go/x/stablenet
```

feedelegation 경계 케이스(수정 전, 패닉):

```
--- FAIL: TestNoBaseFeeGasPriceBoundaries (0.00s)
    --- FAIL: TestNoBaseFeeGasPriceBoundaries/min_rule,_nil_tip:_fee_cap
    --- FAIL: TestNoBaseFeeGasPriceBoundaries/min_rule,_nil_fee_cap:_unknown
    --- FAIL: TestNoBaseFeeGasPriceBoundaries/fee_cap_rule,_nil_fee_cap:_unknown
    --- FAIL: TestNoBaseFeeGasPriceBoundaries/other_type,_nil_gas_price:_unknown
        Panic value:	runtime error: invalid memory address or nil pointer dereference
        math/big.(*Int).Cmp(...)
```

nil tip, nil fee cap, 다른 타입의 nil gas price 네 케이스가 패닉했다. tip과 fee cap이
같은 경우, tip이 더 큰 경우, GasFeeCap 규칙 유지 케이스는 수정 전에도 통과했다.
이 케이스들은 회귀를 막는 용도다.

## 고정 출력

`go test ./pkg/app -run 'TestGolden|TestSchemaSnapshot|TestMethodsStayServed|TestBalance'`는
5개가 통과했고 실패와 skip은 0개다. golden과 balance 기댓값은 바뀌지 않았다.
테스트 체인의 StableNet 시나리오는 base fee가 있는 블록이어서 이 분기를 타지 않는다고
추정한다. 시나리오의 블록 헤더를 직접 확인하지는 않았다.

## 게이트

| 게이트 | 결과 |
| --- | --- |
| `go build ./...` | 통과 |
| `go vet ./...` | 통과 |
| `GOTOOLCHAIN=go1.26.8 make lint` | 0 issues |
| `go test -count=1 ./pkg/chains/... ./x/stablenet/...` | 통과 |
| `go test ./pkg/app -run 'TestGolden\|TestSchemaSnapshot\|TestMethodsStayServed\|TestBalance'` | 통과 (5개) |
| race count200 | 해당 없음(새 동시성 없음) |
| `make test-ci-short` | 지시대로 실행하지 않음 |

## 커밋

- `fc9c71e` test: show stablenet fee delegation ignores the tip without a base fee
- fix: use the node's min tip rule for stablenet fee delegation without a base fee
- docs: record d10 fee delegation rule change
