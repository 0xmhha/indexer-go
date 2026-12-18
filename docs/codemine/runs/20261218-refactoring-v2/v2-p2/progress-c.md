# V2-P2-c progress

## 브랜치와 커밋

- 브랜치: `refactor/wbft-capability` (기준 `refactor/feedelegation-capability`, P2-a 위에 쌓았다)
- `2b50881` test: WBFT extra의 해시, 가스 팁, epoch info, 파싱 결과를 고정한다(옛 코드에서 뽑은 골든).
- `803542d` refactor: `pkg/chains/capabilities/wbft`를 만든다(레이아웃 매개변수 포함).
- `0748505` refactor: `x/stablenet`과 `consensus`가 capability를 쓴다.
- `5f4ea7e` refactor: 독립 seal 검증의 네 번째 복제를 capability로 바꾼다.
- 이 문서 커밋은 별도다.

## RED 증거

- 특성화 테스트를 옛 코드에서 먼저 썼다. `PRINT_CHARACTERIZATION=1`로 입력 17건(`x/stablenet`)과 8건(`consensus`)의 결과를 뽑아 `*_want_test.go`에 고정했다. 이동 전 GREEN을 확인하고 커밋했다(`2b50881`).
- 입력은 정상, 다른 라운드와 seal, epoch 블록, GasTip 빈 값과 0, 앞자리 0이 붙은 GasTip, GasTip 자리에 목록, epoch 자리 `0x80`, 깨진 epoch, 9개와 11개 요소, 빈 목록, 빈 바이트, 목록이 아닌 값, 잘린 값, 뒤에 붙은 바이트다.
- 새 패키지는 코드를 먼저 만들고 테스트를 뒤에 썼다. 이 단계의 RED는 새 패키지가 없던 상태의 빌드 실패뿐이다. 동작 RED는 없다. 동작을 바꾸지 않는 작업이라 특성화 골든이 그 역할을 한다.

## 옮긴 것

- `pkg/chains/capabilities/wbft`(신규)
  - `Layout{HasGasTip}`, `Standard`(9요소), `StableNet`(10요소).
  - `SplitExtra`, `FilteredExtra`, `FilteredExtraForRound`, `HeaderHash`, `GasTip`, `EpochInfo`(원시 요소).
  - `ExtraRLP`, `AggregatedSealRLP`, `CandidateRLP`, `EpochInfoRLP`와 `EncodeRLP`/`DecodeRLP`. 타입 있는 모양은 StableNet 레이아웃이다.
- `x/stablenet/header.go`, `anzeon.go`, `epoch.go`는 `extraLayout = wbft.StableNet`을 고르고 capability를 부르는 얇은 래퍼다. 공개 이름(`HeaderHash`, `HeaderGasTip`, `ExtraEpochInfo`)은 그대로다. Anzeon 유효 가스 가격 규칙과 AccountManager 상수는 체인 고유라 `x/stablenet`에 남겼다.
- `x/stablenet/consensus/parser.go`의 RLP 타입 네 개는 별칭이다. `x/stablenet/consensus/independent.go`의 seal 검증이 쓰던 네 번째 복제(10요소 분할과 라운드 설정)를 `FilteredExtraForRound`로 바꿨다.
- 목록 분할 코드는 `x/stablenet` 아래에서 capability 한 곳만 남았다. `[]rlp.RawValue`로 extra를 쪼개는 곳은 `SplitExtra`뿐이다.
- 전역 가변 상태는 없다. 레이아웃 `Standard`, `StableNet`은 리뷰 지적에 따라 공개 변수에서 typed const(`type Layout uint8`)로 바꿨다. `HasGasTip`은 필드에서 메서드가 됐다. 쓰던 `wbftDifficulty`(`*big.Int` 전역)는 `IsUint64() && Uint64() == 1` 비교로 바꿔 없앴다. 새 동시성 코드가 없어 `-race -count=200`은 돌리지 않았다.
- `TestCapabilitiesStayChainNeutral`는 `capabilities` 아래 전체를 훑으므로 새 패키지가 자동으로 대상이다. 수정하지 않았다.

## 계획과 다른 점

- `pkg/testchain/stablenet.go`의 인코더 구조체(`wbftExtra` 계열)는 capability 타입으로 바꾸지 않았다. 이유가 두 가지다.
  - coupling 규칙이 `pkg/chains` 밖 패키지의 capability import를 막는다. `pkg/testchain`을 예외로 풀어야 한다.
  - testchain은 운영 디코더와 독립인 인코더라서, 같은 타입을 쓰면 교차 확인이 약해진다. 주소 모양(`common.Address`와 `[]byte`)도 다르다.
- 계획에 없던 네 번째 복제(`independent.go`)를 찾아 통합했다.
- 기존 테스트 `epoch_cache_test.go`가 비공개 상수 `extraFields`, `extraEpochInfo`를 쓴다. 기존 테스트를 고치지 않으려고 새 테스트 파일 `x/stablenet/extra_layout_test.go`에 상수를 두고 레이아웃과 같은지 검사한다. 기존 테스트 파일 수정은 0건이다.

## 동작 차이

- 바이트 출력의 차이는 없다. 특성화 골든 25건과 `TestGoldenKeyspaceStableNet`, `live_vectors_test.go`가 수정 없이 통과한다.
- 오류 문구가 한 가지 달라진다. `WBFTExtraRLP`를 디코딩하다 실패하면 rlp 라이브러리가 대상 타입 이름을 문구 끝에 붙인다(`for struct {... *consensus.WBFTAggregatedSealRLP ...}`). 타입이 capability로 옮겨져 `wbft.AggregatedSealRLP`로 바뀐다. 오류 종류와 앞부분은 같고, 특성화 테스트는 `" for struct"` 앞까지만 고정한다.
- D10(BaseFee 없는 StableNet 유효 가스 가격)은 건드리지 않았다. P2-a의 `NoBaseFeeGasFeeCap` 선택이 그대로다.

## 검증하지 못한 것

- `go-wbft`(9요소) 레이아웃은 합성 벡터로만 검사했다. 실제 go-wbft 블록은 가지고 있지 않아 실제 블록으로 검증하지 않았다. `doc.go`와 테스트 주석에 적었다.

## 실행한 명령과 결과

게이트 표는 최종 보고에 있다. 로그는 `$TMPDIR/v2-p2-c-*.log`다.

- `go build ./...`: 0. `go vet ./...`: 0. `GOTOOLCHAIN=go1.26.8 make lint`: 0 issues.
- `go test -count=1 ./pkg/chains/... ./x/stablenet/... ./pkg/testchain/...`: 0.
- 골든 네 개(`TestGoldenKeyspace`, `TestGoldenKeyspaceStableNet`, `TestSchemaSnapshot`, `TestMethodsStayServed`): 모두 PASS. `testdata` 변경 없음.
- `make test-chain CHAIN=stablenet`: 0.
- `make test-ci-short`: EXIT=0.

## 전체 실행

`make test-ci-short`를 한 번 돌려 EXIT=0이었다. `x/arc/ingress`, `x/arc/collector`, `x/arc/nativeops` 시간 초과는 이번에는 나오지 않았다.

- 이 문서의 커밋 해시와 기준 브랜치는 rebase 전 값이다.
