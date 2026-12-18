# V2-P2-e3 리뷰

## 1. 결론

머지 가능하다. 차단 항목은 없다.

- `wbft` 기능은 `b.Geth.Header()` 대신 모델 값 네 개를 넘긴다(`x/stablenet/features/wbft/wbft.go:80`).
- 운영 경로에서 geth 헤더는 모델에서 만든 사본이다. 그래서 `Extra`, `Number`, `Time`은 같은 값이다.
- 해시는 옛 코드도 마지막에 `b.Model.Hash`로 덮어썼다. 저장되는 값은 바뀌지 않는다.
- 호출 지점의 해시나 시각을 바꾸면 `TestGoldenKeyspaceStableNet`이 실패한다. 안전망이 실제로 동작한다.
- minor 2건과 info 3건은 차단 사유가 아니다(5장).

검토 기준: 브랜치 `refactor/wbft-feature-reads-model`, 커밋 `6609dda`, 기준 `origin/main` `e2d565e`. `git diff origin/main...HEAD`를 봤다.

---

## 2. 필드 동치

파서가 헤더에서 읽는 값은 `Extra`, `Number`, `Time`, 해시 네 가지다. 옛 `ParseWBFTExtra` 본문에서 `header.`로 시작하는 참조를 모두 셌다. `ParentHash`, `Coinbase`, `MixDigest` 같은 다른 필드는 읽지 않았다. 그래서 새 함수에서 빠진 입력은 없다.

운영 경로에서 `b.Geth`는 이렇게 만들어진다.

- `pkg/fetch/fetched.go:45`가 `gethconv.BlockToGeth(b)`로 geth 블록을 만든다.
- `BlockToGeth`는 `Number: new(big.Int).SetUint64(m.Number)`, `Time: m.Time`, `Extra: m.Extra`로 헤더를 채운다(`pkg/core/gethconv/gethconv.go:208-222`).
- `feature.Block`은 같은 `fb.block`과 `fb.geth`를 받는다(`pkg/fetch/fetched.go:136`, `pkg/fetch/writer.go:354`).

| 값 | 옛 경로 | 새 경로 | 판정 |
| --- | --- | --- | --- |
| `Extra` | `b.Geth.Header().Extra`, 즉 `m.Extra`의 복사본 | `b.Model.Extra` | 같은 바이트 |
| `Number` | `big.Int`를 `SetUint64(m.Number)`로 만든 뒤 `Uint64()` | `b.Model.Number`(`uint64`) | 왕복 손실 없음 |
| `Time` | `m.Time` 복사 | `b.Model.Time`(`uint64`) | 같은 값 |
| 해시 | `header.Hash()`(이더리움 규칙)를 계산한 뒤 `b.Model.Hash`로 덮어씀 | `b.Model.Hash` | 최종 값 같음 |

### Extra는 원본 그대로다

모델의 `Extra`는 노드가 준 헤더 extra 전체다. `pkg/chains/evm/evm.go:329`의 `headerToModel`이 `Extra: h.Extra`로 옮긴다. 모델 필드 주석도 "raw header extra data"다(`pkg/core/model/model.go:34`).

seal을 지운 extra는 해시 계산에만 쓴다. `wbft.FilteredExtra`와 `FilteredExtraForRound`는 새 슬라이스를 만들어 돌려준다(`pkg/chains/capabilities/wbft/extra.go:31-50`). 호출자는 해시 계산(`extra.go:63`)과 seal 검증(`x/stablenet/consensus/independent.go:286`)뿐이다. 모델의 `Extra`를 바꾸는 코드는 없다.

### 해시는 모델 해시다

모델 `Hash`는 "as reported by the chain"이다(`pkg/core/model/model.go:21`). StableNet 프로필의 WBFT 해시 규칙으로 검증된 값이다. 옛 코드의 `header.Hash()`는 이더리움 규칙 해시였고, 바로 다음 줄에서 버려졌다. 새 코드는 이 계산을 하지 않는다. 저장되는 `BlockHash`는 둘 다 `b.Model.Hash`다.

`wbft.go`에서 `b.Geth` 참조는 0건이다(`grep -n "b.Geth" x/stablenet/features/wbft/*.go`).

---

## 3. 오류 경로

`nil` 헤더와 빈 extra의 오류 문구는 그대로다.

- `nil` 헤더: `ParseWBFTExtra`가 위임 전에 `"header cannot be nil"`을 돌려준다(`x/stablenet/consensus/parser.go:32-34`).
- 빈 extra: `ParseWBFTExtraBytes`가 `"header extra data is empty"`를 돌려준다(`parser.go:42-44`).
- RLP 오류와 후보 주소 길이 오류도 문구와 `%w` 래핑이 같다.
- 기존 `TestParseWBFTExtra_NilHeader`, `TestParseWBFTExtra_EmptyExtra`가 수정 없이 통과한다.

다만 `Number`가 `nil`인 헤더는 동작이 바뀌었다. 5장 minor 1에 적었다.

---

## 4. 테스트 강도

뮤턴트 네 개로 안전망을 시험했다. 매번 원본으로 되돌렸고 `git status --short`가 비어 있는 것을 확인했다.

| 뮤턴트 | 위치 | 실패한 테스트 | 판정 |
| --- | --- | --- | --- |
| M1: `BlockHash: common.Hash{}` | `ParseWBFTExtraBytes` 본문 | `TestParseWBFTExtraCharacterization` | 잡힘 |
| M1 같은 변경 | 같은 곳 | `TestParseWBFTExtraBytesMatchesHeader`는 통과 | 이 테스트로는 못 잡음 |
| M2: 해시 인자를 `common.Hash{}`로 | `ParseWBFTExtra` 위임 줄 | 특성화 테스트와 `MatchesHeader` 둘 다 | 잡힘 |
| M3: 해시 인자를 `b.Model.ParentHash`로 | `wbft.go:80` | `TestGoldenKeyspaceStableNet` | 잡힘 |
| M4: 시각 인자를 `0`으로 | `wbft.go:80` | `TestGoldenKeyspaceStableNet` | 잡힘 |

M3와 M4에서 `x/stablenet/...` 단위 테스트는 실패하지 않았다. 호출 지점은 `pkg/app` 골든만 지킨다.

---

## 5. 발견 사항

### minor 1. `Number`가 nil인 헤더에서 panic한다

`x/stablenet/consensus/parser.go:35`는 위임 전에 `header.Number.Uint64()`와 `header.Hash()`를 먼저 계산한다. 옛 코드는 extra 길이와 RLP를 먼저 검사했다. 그래서 `Number`가 없는 헤더에서 결과가 다르다.

임시 테스트로 `ParseWBFTExtra(&types.Header{})`를 실행했다.

- `origin/main`: `err: header extra data is empty`
- `6609dda`: `runtime error: invalid memory address or nil pointer dereference`

운영 경로는 이 함수를 호출하지 않는다. 호출자는 테스트뿐이다(`grep -rn "ParseWBFTExtra(" --include='*.go'`). 그래서 지금 영향은 없다. 다만 공개 함수라서 다른 모듈이 부를 수 있다. 고친다면 `header.Number == nil`일 때 오류를 돌려주면 된다. 이 경우 새 오류 문구를 정해야 한다.

### minor 2. 동치 테스트는 위임 줄만 검사한다

`TestParseWBFTExtraBytesMatchesHeader`(`parse_characterization_test.go:115-123`)는 표 8건 전부에서 값과 오류를 `require.Equal`로 비교한다. 오류도 비교하는 것은 맞다.

하지만 `ParseWBFTExtra`가 이제 `ParseWBFTExtraBytes`를 그대로 호출한다. 두 쪽이 같은 본문을 지나므로 본문의 변경은 이 테스트로 잡을 수 없다(M1). 이 테스트가 지키는 것은 위임 줄의 인자 순서뿐이다(M2). 본문은 기존 특성화 테스트가 지킨다. 테스트 주석이 "model-fed parser가 header parser와 같은 결과를 낸다"고만 쓰여 있어 실제보다 강해 보인다. 차단 사유는 아니다.

### info 1. 계획과 시그니처가 다르다

`plan.md:248`과 `checklist.md:56`은 `ParseWBFTExtraBytes(extra []byte)`라고 썼다. 구현은 `(extra, number, time, hash)`를 받는다. 파서가 번호, 시각, 해시도 읽으므로 구현 쪽이 맞다. 계획의 "`independent.go`가 기존 시그니처를 쓴다"는 문장도 사실과 다르다. `independent.go`는 `ParseWBFTExtra`를 호출하지 않는다.

### info 2. `ParseWBFTExtra`의 해시는 체인 해시가 아니다

`ParseWBFTExtra(header)`는 `header.Hash()`, 즉 이더리움 규칙 해시를 `BlockHash`에 넣는다. StableNet 블록에서는 체인이 보고하는 해시와 다르다. 이 변경 전부터 그랬다. 옛 `wbft.go`에는 이 차이를 설명하는 주석이 있었는데 이번에 함께 지워졌다. 남은 호출자가 테스트뿐이라 지금 문제는 없다. 함수 주석에 이 점을 적어 두면 다음 사용자가 헷갈리지 않는다.

### info 3. 체크리스트가 갱신되지 않았다

`checklist.md:56`의 e3 항목이 아직 `[ ]`다. 머지 뒤 상태 갱신 때 함께 고치면 된다.

---

## 6. 공개 저장소 점검

추가된 줄에서 티켓 키 패턴, 로컬 절대 경로, 사내 도메인을 찾았다. 0건이다.

```
git diff origin/main...HEAD | grep '^+' | grep -nE "[A-Z]{2,}[0-9]*-[0-9]+|/Users/|/home/|atlassian|certik|bounty|WM[0-9]"
```

커밋 제목은 `refactor: parse WBFT extra from model header fields`다. Conventional Commits 형식이고 귀속 문구가 없다. 지워진 줄에 있던 내부 결정 번호 참조는 이번 변경으로 코드에서 빠졌다.
