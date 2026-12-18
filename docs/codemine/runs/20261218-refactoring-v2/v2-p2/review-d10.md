# D10 리뷰: 기본 수수료 없는 블록의 StableNet 수수료 대납 가스 가격

대상은 `fix/stablenet-no-base-fee-tip` 브랜치의 `main...HEAD`다. 커밋은 3개다
(`fc9c71e`, `8e53a1e`, `ad9ccf5`). 리뷰어는 프로덕션 코드를 고치지 않았다.

## 판정

수정 필요.

nil 가드와 테스트는 맞게 동작한다. 문제는 규칙 자체다. go-stablenet이 블록을
실행할 때 base fee 없는 0x16 트랜잭션에 실제로 매기는 가격은 `GasFeeCap`이다.
`min(GasTipCap, GasFeeCap)`이 아니다. 이 브랜치는 노드와 다른 값을 만든다.

## 발견 사항

### H1. 높음: 새 규칙이 go-stablenet의 블록 실행과 다르다

결정 D10의 근거는 `core/types/tx_fee_delegation.go:133-141`이다. 이 함수는
baseFee가 nil이면 0으로 두고 `min(tip, feeCap)`을 돌려준다. 그런데 이 함수는
블록 실행에서 쓰이지 않는다. 영수증을 다시 계산하는 `DeriveFields`의 Anzeon이
아닌 분기에서만 쓰인다.

go-stablenet `4d17eea018c8`(v1.0.0-75, 인덱서가 고정한 커밋)에서 확인했다.

- `core/state_transition.go:177`: 메시지 가격은 `tx.GasPrice()`다.
- `core/types/tx_fee_delegation.go:124`: 0x16의 `gasPrice()`는 `GasFeeCap`이다.
- `core/state_transition.go:190-192`: baseFee가 있을 때만 `min(tip+baseFee, feeCap)`으로 바꾼다.
- `core/state_transition.go:279`: 가스 구매는 `GasLimit × msg.GasPrice`다.
- `core/state_transition.go:563`: London 이전 채굴자 몫은 `msg.GasPrice`다.
- `core/state_processor.go:157-158`: Anzeon 체인의 영수증 `EffectiveGasPrice`는 `msg.GasPrice`다.
- `core/types/receipt.go:396-410`: `DeriveFields`의 Anzeon 분기도 baseFee가 nil이면 `txs[i].GasPrice()`, 즉 `GasFeeCap`이다.

`min` 규칙이 쓰이는 Anzeon이 아닌 분기는 0x16을 담을 수 없다.

- `core/types/transaction_signing.go:46-65`: London 이전이고 Anzeon이 아니면 서명자는 EIP-2930 이하다.
- `core/types/transaction_signing.go:468-479`: EIP-2930 서명자는 0x16을 `ErrTxTypeNotSupported`로 거부한다.
- `core/types/transaction_signing.go:294-300`: Anzeon 서명자는 London과 무관하게 0x16을 받는다.

그래서 base fee 없는 블록에 0x16이 들어가는 경우는 Anzeon이 켜진 London 이전
체인뿐이다. 이 경우 노드는 `GasFeeCap`을 매기고 영수증에도 `GasFeeCap`을 쓴다.
옛 규칙(`NoBaseFeeGasFeeCap`)이 노드와 같았다.

인덱서에 미치는 영향은 다음과 같다. 공식 네트워크 8282와 8283은 London이
genesis에서 켜져 있어 영향이 없다.

- 바이너리 경로(era1, nodefeed, evmdata)는 `min`을 계산한다. JSON-RPC 경로는 노드가 준 `GasFeeCap`을 저장한다. 같은 블록이 경로마다 다르게 색인된다.
- `balance.native`는 `pkg/chains/accounting.go:127-147`에서 이 값으로 수수료를 뺀다(`x/stablenet/accounting.go:59`). 대납자에게서 노드보다 적게 빼고, 채굴자에게 적게 더한다.

권고: `8e53a1e`의 규칙 변경을 되돌리고 `NoBaseFeeGasFeeCap`을 유지한다. nil
가드와 경계 테스트는 남길 수 있다. StableNet 테스트의 기댓값은 `GasFeeCap`으로
바꾼다. D10은 이 근거와 함께 사용자에게 다시 올린다.

같은 잘못된 전제가 아래 문서에도 있다. 결정이 바뀌면 함께 고친다.

- `docs/analysis/refactoring-v2-design.md:133`
- `docs/codemine/runs/20261218-refactoring-v2/v2-p2/plan.md:72`, `:354`
- `x/stablenet/anzeon.go:19-22`, `x/stablenet/feedelegation.go:23-25` 주석

### M1. 중간: `TestBalance` 게이트가 테스트를 하나도 실행하지 않는다

`-run 'TestGolden|TestSchemaSnapshot|TestMethodsStayServed|TestBalance'`에서
`TestBalance`로 시작하는 테스트는 `pkg/app`에 없다. 통과한 5개는 schema, methods,
golden 3개다. `progress-d10.md`의 "balance 기댓값은 바뀌지 않았다"는 이 실행으로
뒷받침되지 않는다.

리뷰어가 `-run TestNativeBalances`를 따로 실행했다. 3개가 통과했다. 다만 테스트
체인의 StableNet 시나리오에 base fee 없는 블록이 있는지는 확인하지 않았다.

### L1. 낮음: StableNet 테스트가 프로필 경로를 지나지 않는다

`TestFeeDelegationNoBaseFeeUsesMinTipFeeCap`(`x/stablenet/binary_test.go:158-175`)은
`stablenet.EffectiveGasPrice`를 직접 호출한다. 이 함수는 `Register`로 얻은
`feeDelegationCapability`를 쓰므로 등록된 규칙은 검증한다. 하지만
`evm.WithEffectiveGasPrice(EffectiveGasPrice)`(`x/stablenet/profile.go:39`)에서
`DeriveReceipts`(`pkg/chains/evm/binary.go:197`)로 이어지는 연결은 검증하지 않는다.
그 연결은 `TestBinaryMatchesLiveJSON`이 덮지만 base fee 있는 블록뿐이다.

### L2. 낮음: nil 반환은 받아들일 만하지만 수수료가 조용히 빠질 수 있다

nil의 흐름을 따라갔다.

- `pkg/chains/evm/binary.go:197`이 nil을 `r.EffectiveGasPrice`에 넣는다.
- `pkg/core/model/codec.go:211-216`, `:310`의 `optBig`이 "없음"으로 저장한다. 역참조하지 않는다.
- PostgreSQL은 이 코덱으로 인코딩한 모델을 저장한다. `pkg/storage`에는 `EffectiveGasPrice` 역참조가 없다.
- `pkg/api/graphql/mappers.go:274`, `internal/storage/history/history.go:49`, `x/stablenet/feedelegation/stats.go:112`는 nil을 검사한다.
- `pkg/api/jsonrpc/methods.go:604`는 검사하지 않는다. `fmt.Sprintf("0x%x", nil)`은 패닉하지 않고 `0x<nil>`을 만든다. 이 브랜치 이전부터 있던 동작이다.
- `pkg/chains/accounting.go:127-133`은 nil이면 `tx.GasPrice`로 돌아간다. 0x16의 `GasPrice`는 `GasFeeCap`과 같은 포인터다(`pkg/chains/capabilities/feedelegation/decode.go:163-165`). 둘 다 nil이면 수수료 델타를 만들지 않는다. 잔액이 조용히 틀린다.

error를 돌려주는 편이 더 안전하다. 그러나 `EffectiveGasPriceFunc`(`pkg/chains/evm/binary.go:35`)는
error를 돌려주지 않는다. 바꾸려면 시그니처를 바꿔야 해서 이 작업 범위를 넘는다.
아래 I1대로 지금은 nil이 도달하지 않는다. 그래서 패닉보다 나은 지금 선택을
받아들인다. 후속으로 `DeriveReceipts`가 nil 유효 가격을 오류로 거부하게 할 수 있다.

### I1. 정보: "지금은 nil이 도달하지 않는다"는 주장은 맞다

- 0x16 JSON: `pkg/chains/capabilities/feedelegation/decode.go:40-49`의 `missing()`이 `maxPriorityFeePerGas`, `maxFeePerGas`가 없으면 `:78`에서 거부한다. 기록의 `decode.go:36-45`는 줄 번호가 조금 어긋났다.
- 0x16 RLP: `pkg/chains/capabilities/feedelegation/binary.go:18-30`의 `*big.Int` 필드에는 `rlp:"nil"`이 없다. RLP 디코더는 항상 값을 할당한다.
- geth 타입: `pkg/core/gethconv/gethconv.go:182-184`가 geth 접근자로 세 필드를 채운다.
- opaque: `pkg/chains/evm/evm.go:286-307`만 nil을 남길 수 있다. 바이너리 경로는 모르는 타입을 `pkg/chains/evm/binary.go:128-132`에서 거부한다.
- `DeriveReceipts`의 호출자 셋은 모두 먼저 `DecodeBlockRLP`로 블록을 만든다(`internal/source/era/source.go:100-107`, `internal/source/nodefeed/source.go:162-188`, `pkg/chainfeed/evmdata/data.go:314-354`).

### I2. 정보: 경계 동작

- min 규칙: tip이 작으면 tip, 같으면 그 값, 크면 fee cap이다. 테스트가 세 경우를 모두 덮는다.
- 다른 타입은 `GasPrice` 복사본을 돌려준다. 반환값은 새 값이다(`TestNoBaseFeeGasPriceReturnsACopy`).
- go-wbft 규칙 `NoBaseFeeGasFeeCap`은 바뀌지 않았다. 이 브랜치 이후 프로덕션 사용처는 없다.
- `x/stablenet/feedelegation/stats.go:116-124`와 `internal/storage/history` 폴백은 base fee가 없으면 `tx.GasPrice`(= `GasFeeCap`)를 쓴다. 새 규칙과 어긋난다. H1대로 되돌리면 다시 맞는다.

### 공개 저장소 점검

diff와 커밋 메시지에서 티켓 키, 내부 URL, 로컬 절대 경로를 찾지 못했다.
