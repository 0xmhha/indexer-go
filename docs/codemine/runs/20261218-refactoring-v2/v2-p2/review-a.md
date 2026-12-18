# V2-P2-a review

대상 브랜치는 `refactor/feedelegation-capability`다. 검토 전에 로컬 main `50fc3bf`로 rebase했고 충돌은 없었다.
rebase 뒤 커밋은 `477d917`, `52825a6`, `c7b6875`, `43861ca` 네 개다.
구현자의 `progress-a.md`를 믿지 않고 `git show main:<file>`과 새 코드를 줄 단위로 대조했다.

## 1. 판정 요약

| 항목 | 판정 |
| --- | --- |
| 0x16 JSON 디코딩 바이트 보존 | OK |
| 0x16 바이너리 디코딩 바이트 보존 | OK |
| sender·fee payer 복원, 해시 | OK |
| `InvalidFeePayerSignatures` 표시와 집계 | OK |
| 저장 확장 이름과 RLP 인코딩 | OK |
| 유효 가스 가격(BaseFee 있음, 없음) | OK |
| 등록 경로와 오류 처리 | OK |
| 전역 가변 상태 | OK (주석 1건) |
| 새 옵션과 x/stablenet 선택값 | OK |
| Reject 경로 테스트와 안전성 | OK (범위 밖 주석 2건) |
| 오류 접두사·스킴 이름 변경의 외부 영향 | OK |
| `TestCapabilitiesStayChainNeutral` 강도 | OK |
| Golden·API 스냅샷 | OK |
| `TestRegisterOnce` 반복 실행 | 수정 필요 |

머지 판정은 **머지 불가**다. 동작 보존은 확인했다. 다만 새 테스트 하나가 같은 프로세스에서 두 번 돌면 실패한다(§6).
이 테스트를 고친 뒤 해당 패키지만 다시 확인하면 머지할 수 있다.

---

## 2. 디코딩·해시·복원 보존

새 코드와 옛 코드를 줄 단위로 맞췄다. 바뀐 것은 오류 문구 접두사, 함수 수신자, Reject 분기뿐이다.

- **JSON 구조체**: `pkg/chains/capabilities/feedelegation/decode.go:19-62`는 `main:x/stablenet/feedelegation.go:110-153`과 필드, 태그, `missing()` 순서가 같다.
- **JSON 디코더**: `decode.go:73-107`은 `main:feedelegation.go:164-198`과 같다. 해시 비교(`evm.ErrHashMismatch`)와 sender 비교(`evm.ErrSenderMismatch`)의 순서와 감싼 오류도 같다.
- **공통 조립**: `decode.go:115-175`는 `main:feedelegation.go:206-263`과 같다. `senderFields` 순서, `toField`, payload RLP, `0x16` 접두, `Keccak256Hash`, `NewLondonSigner`, fee payer sighash가 모두 같다.
- **모델 필드**: `GasPrice: inner.GasFeeCap`(`decode.go:163`)을 포함해 `model.Transaction` 필드가 같다.
- **바이너리 디코더**: `binary.go:16-60`은 `main:x/stablenet/binary.go:16-60`과 같다. `feeDelegationRLP`의 `rlp:"nil"` 태그와 재인코딩 바이트 비교(`binary.go:55`)가 남아 있다.
- **서명 복원**: `recoverAddress`(`decode.go:188-205`)는 `main:feedelegation.go:276-293`과 한 글자도 다르지 않다.
- **실측 근거**: 새 골든 테스트 `TestFeeDelegationStoredForm`을 옛 `x/stablenet` 구현(main의 `feedelegation.go`, `binary.go`, `anzeon.go`)으로 되돌려 돌렸다. 통과했다. 같은 골든이 새 구현에서도 통과한다.

## 3. Invalid 표시와 저장 형식

- **Invalid 판정**: `decode.go:134-146`의 판정식은 옛 `:225-237`과 같다. fee payer가 없으면 sender를 payer로 두고 Invalid로 표시한다.
- **집계**: AcceptAndMark에서는 옛 코드처럼 `invalidFeePayers.Add(1)`을 한다(`decode.go:151`). Reject에서는 집계하지 않고 오류를 돌려준다(`decode.go:148-150`).
- **카운터 위치**: 카운터가 `x/stablenet`에서 capability로 옮겨졌다(`feedelegation.go:36-41`). 사용처는 `x/stablenet/stablenet_test.go:200,207` 하나다. 메트릭이나 API로 나가지 않는다.
- **확장 이름**: `ExtensionName = "stablenet.fee_delegation"`(`feedelegation.go:20`)이다. 옛 `main:feedelegation.go:54`와 같다.
- **레코드**: `feeDelegationRecord`(`feedelegation.go:47-52`)는 필드 순서와 `rlp:"optional"`이 옛 `:58-63`과 같다. 코덱(`feedelegation.go:54-71`)도 같다.
- **코덱 등록 시점**: 코덱 등록이 `x/stablenet`의 `init()`에서 capability의 `init()`으로 옮겨졌다. capability를 import하는 패키지는 `x/stablenet` 하나라서 링크되는 바이너리가 같다.

## 4. 유효 가스 가격

- **BaseFee 있음**: `x/stablenet/anzeon.go:54-58`은 바뀌지 않았다.
- **BaseFee 없음, 0x16 아님**: `NoBaseFeeGasPrice`(`options.go:95-98`)는 옛 코드처럼 `tx.GasPrice`의 복사본을 돌려준다.
- **BaseFee 없음, 0x16**: 옛 코드는 `tx.GasPrice`를, 새 코드는 `tx.GasFeeCap`을 돌려준다(`options.go:102`). 두 값은 같은 포인터다. 디코더가 `GasPrice: inner.GasFeeCap`으로 채우기 때문이다(`decode.go:163`).
- **호출 경로**: 이 함수는 바이너리 영수증 유도(`pkg/chains/evm/binary.go:270`)에서만 불린다. 이 경로의 0x16 트랜잭션은 항상 `DecodeBinary`가 만든다. 따라서 결과 값이 같다.
- **D10**: `x/stablenet`은 `NoBaseFeeGasFeeCap`을 고른다(`x/stablenet/feedelegation.go:30`). go-wbft 규칙이고 현재 동작이다. go-stablenet 규칙(`core/types/tx_fee_delegation.go:133-141`, baseFee를 0으로 두고 `min(tip, feeCap)`)은 `NoBaseFeeMinTipFeeCap`으로 노출만 했다. 결정 D10이 열려 있으므로 맞는 선택이다.

## 5. 등록과 전역 상태

- **호출자**: `feedelegation.Register`를 부르는 프로덕션 코드는 `x/stablenet/feedelegation.go:25-36` 하나다. 패키지 변수 초기화에서 호출한다. 옛 코드는 같은 패키지의 `init()`에서 등록했다. 둘 다 패키지 초기화 시점이라 관찰되는 차이가 없다.
- **오류 처리**: `Register`가 오류를 돌려주면 `mustFeeDelegation`이 panic한다(`x/stablenet/feedelegation.go:32-34`). 충돌을 조용히 버리는 곳은 없다. `chains.RegisterFeeDelegation`은 capability의 `register.go:52` 한 곳에서만 불린다. 그 밖의 호출은 `pkg/chains/feedelegation_test.go`뿐이다.
- **멱등성**: 같은 옵션이면 같은 값을 돌려주고, 다른 옵션이면 `ErrConflictingOptions`를 돌려준다(`register.go:46-51`). 옵션 검증 실패는 잠금 전에 끝나서 아무것도 등록하지 않는다(`register.go:40-43`).
- **전역 상태**: 새 전역은 `registerMu`와 `registered`(`register.go:29-32`)다. `registered`는 처음 한 번만 쓰이고 그 뒤 바뀌지 않는다. `Capability.cfg`는 생성 뒤 바뀌지 않는다. `invalidFeePayers`는 원래 있던 atomic 카운터다.
- **주석**: `Register`는 공개 함수라 초기화 뒤에도 부를 수 있다. 그래도 레지스트리 값은 바뀌지 않으므로 Go 지침의 "init 이후 불변" 조건은 지켜진다. 이 결함은 아니다.

## 6. 옵션과 Reject 경로

- **필수 옵션**: 두 옵션이 모두 필수이고 0 값과 모르는 값을 거부한다(`options.go:70-90`). `TestNewRequiresExplicitOptions`가 검사한다.
- **x/stablenet 선택값**: `AcceptAndMark`과 `NoBaseFeeGasFeeCap`이다(`x/stablenet/feedelegation.go:29-30`). 현재 동작과 같다.
- **Reject 테스트**: `TestInvalidFeePayerPolicy`(`decode_test.go:53-94`)가 정상과 위조 서명을 AcceptAndMark와 Reject 각각으로 디코딩한다. 위조 서명은 Reject에서 `ErrInvalidFeePayer`가 된다. 이 경로는 프로덕션에서 쓰지 않는다.
- **범위 밖 1**: Reject에서는 서명 검사가 해시 검사보다 먼저 실패한다(`decode.go:148-150`이 `:100-105`보다 앞). 위조 서명이면서 해시도 틀린 입력은 `ErrHashMismatch` 대신 `ErrInvalidFeePayer`를 낸다. 거부된다는 결과는 같다.
- **범위 밖 2**: `NoBaseFeeMinTipFeeCap`은 `GasTipCap`이 nil이면 panic한다(`options.go:99`). 디코더는 nil을 만들지 않는다. 이 규칙을 켜는 시점(D10)에 nil 검사를 더해야 한다.

### `TestRegisterOnce` 반복 실행 (수정 필요)

`register_test.go:34`는 등록 전 상태를 가정한다. `require.False(t, chains.IsFeeDelegationType(feedelegation.TxType))`다.
첫 실행이 프로세스 전역 레지스트리에 등록하므로 두 번째 실행에서 이 단정이 실패한다.
`go test -count=2 ./pkg/chains/capabilities/feedelegation`로 재현했다. `register_test.go:34`에서 "a failed Register registers nothing"으로 실패한다.

`Register`는 `sync.Mutex`를 쓰는 새 동시성 코드다. 작업 보드는 새 동시성 코드에 `-count=200` 게이트를 요구한다. 이 테스트로는 그 게이트를 통과할 수 없다.
고치는 방법은 둘 중 하나다. 첫 단정을 "실패한 호출 전후로 `IsFeeDelegationType` 값이 같다"로 바꾼다. 또는 등록 여부를 가정하지 않는 순서로 테스트를 다시 쓴다.
고친 뒤 `-run '^TestRegisterOnce$'`로 `GOMAXPROCS=1 -race -count=200`과 기본 GOMAXPROCS `-race -count=200`을 한 번씩 돌린다.

---

## 7. 오류 문구와 스킴 이름

- **오류 접두사**: `stablenet:`이 `feedelegation:`으로 바뀌었다. 저장소 전체에서 옛 문구를 grep했다. 테스트는 `ErrorContains(err, "nonce")`(`x/stablenet/stablenet_test.go:243`)처럼 접두사 없는 부분만 본다. API 스냅샷과 testdata에는 이 문구가 없다.
- **영향 범위**: 이 오류는 수집이 멈출 때 로그에 나온다. 저장 키, 메트릭 레이블, API 응답 필드에는 들어가지 않는다. 운영자가 로그 문구로 경보를 건다면 문구가 달라진다. 확인 안 됨이며, 저장소 안에는 그런 규칙이 없다.
- **스킴 이름**: `stablenet`이 `feedelegation`으로 바뀌었다(`register.go:12`). `chains.FeeDelegationScheme.Name`은 `pkg/chains/feedelegation.go:41-52`의 중복 검사와 panic 문구에만 쓰인다. 저장하거나 밖으로 내보내지 않는다.
- **이름 충돌**: 다른 레지스트리의 같은 문자열(`stablenet.fee_delegation` 기능 이름, GraphQL 확장, 키스페이스 소유자)은 바뀌지 않았다.

## 8. coupling 테스트 강도

`TestCapabilitiesStayChainNeutral`(`pkg/chains/coupling_test.go:101-171`)이 실제로 실패하는지 임시 파일 두 개로 확인했다.

- capability 안에 `import _ ".../x/arc"` 파일을 두었다. `coupling_test.go:133`에서 실패했다.
- `internal/constants`에 capability를 import하는 파일을 두었다. `coupling_test.go:162`에서 실패했다.
- 두 파일을 지운 뒤 `git status`가 깨끗함을 확인했다. 원래 테스트는 통과한다.
- 한계: 금지 목록은 `x/`, `pkg/app`, `cmd/`, `internal/multichain`뿐이다. capability가 `internal/config` 같은 다른 엔진 패키지를 import해도 걸리지 않는다. 현재 그런 import는 없다. 이번 범위의 요구는 충족한다.

## 9. Golden·스냅샷

- `git diff --stat main -- '*testdata*'`는 0줄이다.
- `TestGoldenKeyspace`, `TestGoldenKeyspaceStableNet`, `TestSchemaSnapshot`, `TestMethodsStayServed`가 모두 통과했다(`validation-a.md`).

## 10. 범위 밖 관찰

- 새 골든 `TestFeeDelegationStoredFormInvalidFlag`(`x/stablenet/feedelegation_stored_test.go:73-85`)는 테스트 안의 복제 구조체만 디코딩한다. 프로덕션 코덱이 옛 레코드를 읽는지는 직접 보지 않는다. 옛 레코드 호환은 기존 저장 테스트가 간접으로 덮는다.
- `progress-a.md`는 기준 main을 `5a986be`로 적었다. rebase 뒤 기준은 `50fc3bf`다.
