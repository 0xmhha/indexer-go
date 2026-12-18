# V2-P2-c review

대상 브랜치는 `refactor/wbft-capability`다. 검토 중 로컬 main이 `875939b`에서 `2858a5b`로 움직였다. 새 커밋은 문서만 바꿔서 rebase했고 충돌은 없었다. rebase 전후 문서 밖 코드 차이는 0줄이다.
검토한 커밋은 `c82ac38`, `80e439a`, `c114381`, `ddfd1ae`, `d9d5cd8` 다섯 개다.
구현자의 `progress-c.md`를 믿지 않고 `git show main:<file>`과 새 코드를 줄 단위로 대조했다.
옛 구현을 복사한 차등 테스트와 커플링 변이 테스트를 임시 worktree에서 따로 돌렸다. 그 worktree는 지웠다.

## 1. 판정 요약

| 항목 | 판정 |
| --- | --- |
| 헤더 해시 입력(seal 제거, round 0) 바이트 보존 | OK |
| 가스 팁 바이트 보존 | OK |
| epoch info 바이트 보존 | OK |
| `ParseWBFTExtra` 결과와 타입 있는 RLP 보존 | OK |
| 특성화 테스트 커밋 순서와 양쪽 통과 | OK |
| Standard 9요소 레이아웃과 go-wbft 소스 대조 | OK |
| 깨진 extra 처리, panic 없음, 오류 감싸기 | OK |
| 바뀐 오류 문구 한 건의 영향 | OK |
| `wbftDifficulty` 전역 제거와 비교식 동치 | OK |
| `independent.go` 통합(계획 밖) | OK |
| 커플링과 체인 식별자 한도 | OK |
| testchain 인코더 미통합 | OK (동의) |
| 레이아웃 값을 공개 `var`로 둠 | 경미, 수정 권고 |
| `progress-c.md`의 커밋 해시 | 경미, 문서 |
| go-wbft 실제 사용 시 필요한 것 | 범위 밖 (Phase 4) |

머지 판정은 **머지 가능**이다. 바이트 출력이 옛 코드와 같다는 것을 세 가지 근거로 확인했다.
막는 결함은 없다. 경미 2건은 머지를 막지 않는다.

---

## 2. 바이트 보존

### 줄 단위 대조

- **분할기**: `pkg/chains/capabilities/wbft/extra.go:18-27` `SplitExtra`는 `main:x/stablenet/header.go:51-58`과 같다. 오류 문구 두 개(`decode WBFT extra: %w`, `WBFT extra has %d elements, want %d`)도 글자까지 같다.
- **해시 입력**: `extra.go:38-51`은 round 자리(5)에 `rlp.EncodeToBytes(uint32(0))`를 넣는다. 결과는 `0x80`이다. 옛 코드는 `rlpZeroUint = 0x80`을 넣었다(`main:header.go:26,59`). seal 두 자리(6, 7)는 양쪽 모두 `0xc0`이다.
- **해시 규칙**: `extra.go:59-70`은 `main:header.go:34-48`과 같은 순서다. difficulty 검사, 필터 실패 시 평문 해시, `types.CopyHeader` 뒤 `Extra` 교체가 같다.
- **가스 팁**: `extra.go:76-92`는 `main:x/stablenet/anzeon.go:33-47`과 같다. 앞에 `!l.HasGasTip`이면 nil을 돌려주는 줄이 하나 늘었다. StableNet 레이아웃에서는 이 줄을 지나지 않는다.
- **epoch info**: `extra.go:97-107`은 `main:x/stablenet/epoch.go:53-60`의 원시 값 부분과 같다. 자리 9는 `l.epochInfoIndex()`(`layout.go:35`)로 계산하고 StableNet에서 9다. 타입 디코딩과 오류 감싸기는 `x/stablenet/epoch.go:51-58`에 그대로 남았다.
- **타입 있는 RLP**: `pkg/chains/capabilities/wbft/rlp.go:10-117`을 `main:x/stablenet/consensus/parser.go:18-125`와 비교했다. 타입 이름 두 개(`WBFTAggregatedSealRLP`→`AggregatedSealRLP`, `WBFTExtraRLP`→`ExtraRLP`)를 바꾸고 주석을 뺀 뒤 gofmt로 맞추면 95줄이 한 글자도 다르지 않다.
- **별칭**: `x/stablenet/consensus/parser.go:19-28`이 네 타입을 별칭(`=`)으로 둔다. 새 타입이 아니므로 메서드 집합과 변환이 그대로다.
- **x/stablenet 래퍼**: `header.go:13,20`, `anzeon.go:31`, `epoch.go:51`이 `extraLayout = wbft.StableNet`을 넘긴다. 공개 이름 `HeaderHash`, `HeaderGasTip`, `ExtraEpochInfo`는 그대로다.

### 특성화 테스트

- **커밋 순서**: `c82ac38`는 테스트 파일 네 개만 더한다. capability는 다음 커밋 `80e439a`에서 처음 생긴다. `git diff c82ac38 HEAD`로 보면 네 파일은 그 뒤 한 번도 바뀌지 않았다.
- **이동 전 통과**: `c82ac38`를 임시 worktree에 체크아웃해 `TestWBFTExtraCharacterization`, `TestWBFTHashIgnoresSeals`, `TestParseWBFTExtraCharacterization`을 돌렸다. 세 개 모두 PASS다. 이 시점에는 `pkg/chains/capabilities/wbft`가 없다.
- **이동 뒤 통과**: HEAD에서 같은 테스트가 PASS다. 골든 값 25건(`x/stablenet` 17건, `consensus` 8건)이 같은 파일로 양쪽을 통과한다.
- **실블록 근거**: `x/stablenet/stablenet_test.go:42` `TestHeaderHashMatchesLiveBlocks`가 실제 go-stablenet 블록의 보고된 해시와 `HeaderHash`를 비교한다. HEAD에서 PASS다.

### 차등 테스트(내가 따로 돌림)

옛 함수 다섯 개(`filteredExtra`, `HeaderHash`, `HeaderGasTip`, epoch 원시 분기, `independent.go`의 round 필터)와 옛 타입 있는 RLP를 테스트 파일에 복사했다.
무작위 입력 200,000건을 옛 함수와 새 함수에 함께 넣었다. 입력은 요소 0~12개, 바이트 뒤집기, 자르기, 뒤에 붙은 바이트, 순수 잡음을 섞었다.
그중 10요소로 분할되는 입력이 23,753건, difficulty 1인 헤더가 22,359건이었다.

- **비교한 것**: 필터 결과 바이트와 오류 문구, round 필터 결과와 실패 여부, 가스 팁 값과 nil 여부, epoch 원시 바이트, 헤더 해시, 타입 있는 디코딩의 성공 여부와 재인코딩 바이트.
- **결과**: 200,000건 모두 같았다. 디코딩 오류 문구는 rlp가 붙이는 `for <타입>` 앞까지 같았다.
- **difficulty**: nil, 0, -1, 1, 2, `2^64-1`, `2^64`, `2^64+1`, `2^128+1`, `-(2^64+1)`을 두 식에 넣었다. 결과가 모두 같았다(§5).

---

## 3. Standard 9요소 레이아웃과 go-wbft

go-wbft 소스가 로컬에 있다. 커밋 `65663d65f`(2026-12-08)를 읽기만 했다.

- **구조체**: go-wbft `core/types/istanbul.go:81-91` `WBFTExtra`는 9개 필드다. 순서는 `VanityData`, `RandaoReveal`, `PrevRound`, `PrevPreparedSeal`, `PrevCommittedSeal`, `Round`, `PreparedSeal`, `CommittedSeal`, `EpochInfo`다. `GasTip`은 없다.
- **인코딩 순서**: `istanbul.go:106-118` `EncodeRLP`가 위 순서 그대로 목록을 쓴다. 디코딩(`:121-141`)도 같은 순서다.
- **capability와 대조**: `layout.go:4-9`의 자리(round 5, preparedSeal 6, committedSeal 7)와 `doc.go:10-12`의 Standard 목록이 위 순서와 같다. epoch info는 마지막 자리 8이다(`layout.go:35`). **일치한다.**
- **필터 규칙**: go-wbft `istanbul.go:263-282` `WBFTFilteredHeaderWithRound`는 `PreparedSeal`과 `CommittedSeal`을 nil로, `Round`를 주어진 값으로 바꾼다. `PrevPreparedSeal`과 `PrevCommittedSeal`은 그대로 둔다. capability(`extra.go:47-49`)도 같은 세 자리만 바꾼다. nil seal은 go-wbft에서 `0xc0`으로 인코딩되고 capability도 `0xc0`을 넣는다.
- **해시 규칙**: go-wbft `core/types/block.go:123-133` `Header.Hash()`는 difficulty가 `WBFTDefaultDifficulty`(=1, `istanbul.go:39`)이면 필터한 헤더를 해시한다. 필터가 실패하면 평문 해시다. capability `extra.go:59-70`과 같은 분기다. seal 서명 해시는 `block.go:172-174` `WBFTHashWithRoundNumber`로 round를 넣는다. `FilteredExtraForRound`와 같은 규칙이다.
- **go-stablenet 대조**: go-stablenet(커밋 `996e7901b`) `core/types/istanbul.go:81-92`는 `CommittedSeal` 뒤에 `GasTip`을 둔 10개 필드다. `WBFTFilteredHeaderWithRound`(`:269-288`)와 `Header.Hash()`(`block.go:121-131`)는 go-wbft와 같은 규칙이다.
- **검증 수준**: Standard 레이아웃은 합성 벡터로만 검사했다(`extra_test.go:15-17`). 실제 go-wbft 블록으로는 검증하지 않았다. 계획 §P2-c 5단계대로다.

---

## 4. 깨진 extra와 오류

- **요소 수**: `SplitExtra`가 길이를 먼저 검사한다(`extra.go:23-25`). 그 뒤의 인덱스 5, 6, 7, 8, `Elements()-1`은 9와 10 두 길이 모두에서 범위 안이다. `Layout`은 bool 하나라 9나 10 말고 다른 길이가 나올 수 없다. 영값도 유효한 Standard다.
- **너무 짧음, 잘림, 목록 아님, 빈 값**: `rlp.DecodeBytes`가 오류를 낸다. panic하지 않는다. 특성화 표의 `truncated`, `not a list`, `empty bytes`, `empty list`와 차등 테스트가 이 경로를 지난다.
- **뒤에 붙은 바이트**: `rlp.DecodeBytes`가 거부한다(`trailing bytes` 골든).
- **과대 입력**: 크기 상한은 없다. 옛 코드도 없었다. extra 크기는 헤더를 받은 소스가 정한다. 동작 차이가 아니다.
- **오류 감싸기**: `SplitExtra`와 `FilteredExtraForRound`는 `%w`로 감싼다(`extra.go:21,45`). `GasTip`과 `EpochInfo`는 오류를 nil로 바꾼다. 옛 함수와 같은 계약이다. `ExtraEpochInfo`의 타입 디코딩 오류는 `x/stablenet/epoch.go:57`에서 `%w`로 감싼다.
- **nil 헤더**: `HeaderHash(nil)`은 옛 코드처럼 panic한다. 호출자는 nil을 넘기지 않는다. 동작 차이가 아니다.

### 바뀐 오류 문구 한 건

- **무엇이 바뀌나**: rlp는 디코딩 실패 문구 끝에 대상 Go 타입 이름을 붙인다. 타입이 capability로 옮겨져 `*consensus.WBFTAggregatedSealRLP`가 `*wbft.AggregatedSealRLP`로 바뀐다.
- **문구를 맞춰 보는 곳**: 저장소 전체에서 `for struct`, `failed to decode WBFT extra`, 옛 타입 경로 문자열을 찾았다. 맞춰 보는 곳은 새 특성화 테스트(`parse_characterization_test.go:79`)뿐이다. 그 테스트는 ` for struct` 앞까지만 고정한다.
- **오류가 가는 곳**: 프로덕션 호출자는 `x/stablenet/features/wbft/wbft.go:80` 하나다. 오류를 로그에 남기고 블록을 건너뛴다(`:81-88`). 저장하거나 API로 내보내지 않는다.
- **판정**: 영향 없다.

---

## 5. `wbftDifficulty` 제거

옛 식은 `h.Difficulty == nil || h.Difficulty.Cmp(wbftDifficulty) != 0`이었다(`main:header.go:35`). 새 식은 `h.Difficulty == nil || !h.Difficulty.IsUint64() || h.Difficulty.Uint64() != 1`이다(`extra.go:60`).

- **nil**: 두 식 모두 첫 항에서 평문 해시로 간다.
- **음수**: `IsUint64`는 부호가 있으면 false다. 옛 `Cmp`도 1과 다르다. 둘 다 평문이다.
- **2^64 이상**: `IsUint64`가 false다. 옛 `Cmp`도 다르다. 둘 다 평문이다.
- **0~2^64-1**: `Uint64() != 1`은 `Cmp(1) != 0`과 같다.
- **실측**: §2 차등 테스트의 경계값 10개에서 두 식이 같았다.
- **전역 상태**: `*big.Int` 전역 하나가 사라졌다. 다른 패키지가 이 값을 바꿀 수 있던 위험도 사라졌다.

---

## 6. `independent.go` 통합

계획 표에 없던 네 번째 복제다. `main:x/stablenet/consensus/independent.go:285-293`을 `independent.go:286-291`로 바꿨다.

- **옛 코드**: 10요소가 아니면 `ErrIndependent`. 자리 5에 `rlp.EncodeToBytes(round)`, 자리 6과 7에 `0xc0`. 인코딩 오류는 버렸다.
- **새 코드**: `wbft.FilteredExtraForRound(h.Extra, wbft.StableNet, round)`가 같은 세 자리를 같은 값으로 바꾼다. 실패하면 `ErrIndependent`다.
- **round 타입**: `verifyIndependentSeal`의 `round`는 `uint32`다(`:262`). capability 인자도 `uint32`라서 인코딩 바이트가 같다.
- **오류 차이**: 옛 코드가 버리던 인코딩 오류를 새 코드는 `ErrIndependent`로 바꾼다. `[]rlp.RawValue`와 `uint32` 인코딩은 실패하지 않으므로 관찰되는 차이가 없다.
- **실측**: 차등 테스트에서 무작위 round 200,000건이 같은 바이트를 냈다. `TestSeedPriority3E6CryptographicConsensus`(`independent_test.go:15`)가 실제 BLS 서명을 이 경로로 검증하고 PASS다. 필터 바이트가 하나라도 달랐다면 서명 검증이 실패했을 것이다.
- **판정**: 동치다. 계획 밖 변경이지만 "목록 분할은 한 곳" GREEN 기준에 맞는다.

---

## 7. 커플링

- **capability import**: `pkg/chains/capabilities/wbft`의 비테스트 import는 표준 라이브러리와 go-ethereum(`common`, `core/types`, `rlp`)뿐이다. x/, 프로필, `pkg/app`, `cmd/`를 import하지 않는다.
- **사용처**: capability를 import하는 프로덕션 파일은 `x/stablenet/header.go`, `anzeon.go`, `epoch.go`, `consensus/parser.go`, `consensus/independent.go` 다섯 개다. 모두 x/ 아래다.
- **변이 시험**: 임시 worktree에서 capability에 `x/stablenet`을 import하는 파일을, `pkg/testchain`에 capability를 import하는 파일을 넣었다. `TestCapabilitiesStayChainNeutral`이 두 위반을 모두 잡고 FAIL했다(`coupling_test.go:133`, `:162`). 파일은 지웠다.
- **체인 식별자**: `TestChainIdentifierLimits`는 `pkg/chains/<하위>/...`를 세지 않는다(`chain_identifiers_test.go:63`). capability와 x/는 대상이 아니다. `testdata/chain-identifiers.txt`는 바뀌지 않았고 테스트는 PASS다.
- **x/arc**: `go list -deps -test ./x/arc/...`에 `capabilities/wbft`와 `x/stablenet`이 없다.

---

## 8. testchain 인코더를 통합하지 않은 것

**동의한다.** 이유는 세 가지다.

- **규칙**: `TestCapabilitiesStayChainNeutral`의 둘째 반복(`coupling_test.go:146-170`)이 `pkg/chains` 밖의 capability import를 막는다. §7 변이 시험에서 `pkg/testchain`이 실제로 걸렸다. 통합하려면 규칙에 예외를 열어야 한다.
- **모양**: `pkg/testchain/stablenet.go:164-167`의 `wbftCandidate.Addr`는 `common.Address`이고 capability `CandidateRLP.Addr`는 `[]byte`다. 계획 4단계는 모양이 다르면 하지 말라고 적었다.
- **교차 확인**: testchain은 운영 디코더와 따로 쓴 인코더다. 같은 타입을 쓰면 인코더와 디코더가 함께 틀려도 테스트가 통과한다. 두 `Addr` 모양은 RLP로는 같은 20바이트 문자열이라 지금 인코딩도 맞다.

---

## 9. 경미한 지적

### 레이아웃 값이 공개 `var`다 (경미, 수정 권고)

- **위치**: `layout.go:19-24`의 `Standard`, `StableNet`은 공개 패키지 변수다. `x/stablenet/header.go:13`의 `extraLayout`도 변수다.
- **문제**: import한 어느 패키지든 `wbft.StableNet = wbft.Layout{}`로 바꿀 수 있다. 그러면 모든 프로필의 해시 규칙이 바뀐다. `progress-c.md`의 "전역 가변 상태는 없다"는 엄밀히 맞지 않다.
- **현재 위험**: 저장소 안에서 이 값에 대입하는 곳은 없다(선언 한 줄뿐).
- **권고**: `type Layout uint8`과 typed const, 또는 값을 돌려주는 함수로 바꾸면 불변이 된다. 머지를 막지 않는다.

### `progress-c.md`의 커밋 해시 (경미, 문서)

- `progress-c.md`는 rebase 전 해시(`2b50881`, `803542d`, `0748505`, `5f4ea7e`)와 기준 브랜치 `refactor/feedelegation-capability`를 적었다. 지금 해시는 `c82ac38`, `80e439a`, `c114381`, `ddfd1ae`이고 기준은 main `2858a5b`다.

---

## 10. 범위 밖 (Phase 4에서 볼 것)

- **go-wbft epoch info 모양**: go-wbft `istanbul.go:98-103`의 `EpochInfo`는 `Stakers`, `Validators`, `BLSPublicKeys`, `Stabilizing` 네 필드다. capability `EpochInfoRLP`(`rlp.go:39-43`)는 StableNet 모양 세 필드다. 원시 값을 돌려주는 `EpochInfo`는 go-wbft에도 쓸 수 있다. 타입 디코딩은 go-wbft용 모양이 따로 필요하다. `doc.go:20`이 타입 모양은 StableNet용이라고 적었으므로 지금 문서와 맞다.
- **go-wbft 헤더 해시**: go-wbft `Header`는 `BaseFee` 뒤에 `Fees`, `Rewards`, `MinerNodeId`, `MinerNodeSig`를 가진다(`block.go:88-91`). `wbft.HeaderHash`는 go-ethereum `types.Header`를 받으므로 이 필드를 해시에 넣지 못한다. Standard 레이아웃만으로는 go-wbft 블록 해시를 재현할 수 없다. wemixheader 설계(P2-d)와 `HybridHeaderHasher`가 맡을 일이다.
- **원시 치환과 노드의 타입 재인코딩**: 노드는 extra를 타입으로 디코딩한 뒤 다시 인코딩한다. 디코딩이 실패하면 평문 해시를 쓴다(go-stablenet `block.go:121-131`). capability는 원시 요소를 치환하므로 요소 수만 맞으면 필터 해시를 낸다. 요소 타입이 틀린 10요소 extra에서는 둘이 다르다. 옛 코드도 같았으므로 회귀가 아니다. 이런 블록은 해시 불일치로 프로필이 보고한다.
- **빈 가스 팁의 두 의미**: `rlp:"nil"`은 `*big.Int`에 효과가 없다. go-ethereum v1.16.5 `rlp/decode.go:161-162`가 `*big.Int`를 포인터 처리(`:169-170`)보다 먼저 다루기 때문이다. 그래서 `ParseWBFTExtra`는 빈 팁을 `0`으로 돌려주고(`parse_characterization_want_test.go:9`, `tip=0`) `HeaderGasTip`은 nil로 돌려준다. `rlp.go:85-87` 주석은 빈 팁도 nil이 된다고 읽힌다. 옛 코드의 동작과 주석을 그대로 옮긴 것이다. 의미를 맞출지는 별도 판단이 필요하다.
