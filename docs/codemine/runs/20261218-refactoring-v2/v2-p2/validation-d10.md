# D10 검증 기록

대상은 `fix/stablenet-no-base-fee-tip`의 `ad9ccf5`다. 리뷰어가 2026-12-18에
다시 실행했다. 외부 네트워크에는 연결하지 않았다.

## 1. RED 재현

프로덕션 파일 셋만 `main`으로 되돌리고 새 테스트를 실행했다. 되돌린 파일은
`pkg/chains/capabilities/feedelegation/options.go`, `x/stablenet/feedelegation.go`,
`x/stablenet/anzeon.go`다. 실행 뒤 `git checkout HEAD --`로 복원했다.
`git status --short`는 비어 있었다.

실패한 하위 테스트는 5개다.

| 테스트 | 결과 |
| --- | --- |
| `TestNoBaseFeeGasPriceBoundaries/min_rule,_nil_tip:_fee_cap` | 패닉 |
| `TestNoBaseFeeGasPriceBoundaries/min_rule,_nil_fee_cap:_unknown` | 패닉 |
| `TestNoBaseFeeGasPriceBoundaries/fee_cap_rule,_nil_fee_cap:_unknown` | 패닉 |
| `TestNoBaseFeeGasPriceBoundaries/other_type,_nil_gas_price:_unknown` | 패닉 |
| `TestFeeDelegationNoBaseFeeUsesMinTipFeeCap/tip_below_fee_cap` | expected 3, actual 100 |

nil pointer dereference가 로그에 4번 나왔다. 나머지 하위 테스트는 옛 코드에서도
통과한다. 회귀를 막는 용도다. `fee cap rule, nil tip` 케이스도 옛 코드에서 통과한다.
옛 `GasFeeCap` 규칙은 tip을 읽지 않기 때문이다.

RED는 구현자의 기록과 같다. 다만 이 RED가 증명하는 것은 "인덱서가 min 규칙을
쓰지 않았다"는 사실뿐이다. min 규칙이 노드와 같다는 증명은 아니다. 리뷰 H1을 본다.

## 2. 게이트

| 게이트 | 결과 |
| --- | --- |
| `go build ./...` | 통과 |
| `go vet ./...` | 통과 |
| `GOTOOLCHAIN=go1.26.8 make lint` | 0 issues |
| `go test -count=1 ./pkg/chains/... ./x/stablenet/...` | 통과. 패키지 15개 ok, 테스트 파일 없는 패키지 7개 |
| `go test -count=1 ./pkg/app -run 'TestGolden\|TestSchemaSnapshot\|TestMethodsStayServed\|TestBalance'` | 통과. 5개 PASS. `TestBalance`에 맞는 테스트는 없다 |
| `go test -count=1 ./pkg/app -run TestNativeBalances` (추가) | 통과. 3개 PASS |
| `make test-ci-short` | 지시대로 실행하지 않았다 |

`pkg/app`에서 통과한 5개는 `TestSchemaSnapshot`, `TestMethodsStayServed`,
`TestGoldenKeyspace`, `TestGoldenKeyspaceStableNet`, `TestGoldenKeysHaveRegisteredOwners`다.
추가로 실행한 3개는 `TestNativeBalancesMatchChainEVM`,
`TestNativeBalancesMatchChainStableNet`, `TestNativeBalancesSurviveNodeErrors`다.

## 3. go-stablenet 대조

로컬에 있는 go-stablenet 사본에서 고정 커밋 `4d17eea018c8`을 `git show`로 읽었다.
`git describe`는 `v1.0.0-75-g4d17eea01`이다. 네트워크는 쓰지 않았다.
인용한 줄은 리뷰 H1에 있다. 같은 줄을 사본의 현재 HEAD `996e7901b`에서도 확인했다.

## 4. 확인하지 않은 것

- 테스트 체인의 StableNet 시나리오에 base fee 없는 블록이 있는지 보지 않았다.
- Anzeon이 켜진 London 이전 체인을 실제로 띄워 비교하지 않았다. 판단은 소스를 읽은 결과다.
