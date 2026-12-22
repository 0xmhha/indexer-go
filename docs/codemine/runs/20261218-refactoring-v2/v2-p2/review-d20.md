# V2-P2 D20 독립 검토

기준 커밋 `14bb1f4a`, 브랜치 `refactor/wbft-header-parser`의 커밋 전 변경을 봤다.

## 1. 판정

통과. 반증에 실패했다. blocker와 major는 없다. 운영 동작을 바꾼 곳을 찾지 못했다. 문서에 낮은 지적 3건과 정보 3건이 있다.

## 2. 지적

### 낮음 1. v2-p5 2.1절의 머리말이 새 행과 어긋난다

`v2-p5/plan.md:21`은 표의 모든 행을 `1d6f8ee`에서 확인했다고 적는다. 그런데 `:38-39`의 `Geth` 두 행은 `14bb1f4a` 상태다. `pkg/feature/model_only_test.go`는 옛 기준에 없던 파일이다. 두 행에 확인 기준을 적거나 머리말에 예외를 적는 편이 낫다.

### 낮음 2. 같은 문서에 이미 끝난 일이 남아 있다 (`Geth` 밖)

- `v2-p5/plan.md:40`은 `BytecodeSize`가 `len(contract.Bytes())`라고 적는다. 지금 `internal/features/address/address.go:81`은 `len(tx.Input)`이다.
- `v2-p5/plan.md:159`는 `chains.RegisterKnownToken`을 적는다. D5로 없어진 함수다. Go 코드에 0건이다.

이번 변경이 v2-p5의 낡은 기록을 고치는 것이므로 함께 고치거나 후속으로 남긴다.

### 낮음 3. 테스트가 없는 패키지를 "통과"로 적었다

`v2-p2/progress-d20.md:28`은 `internal/constants`가 통과했다고 적는다. 이 패키지에는 테스트 파일이 없다(`[no test files]`). build와 vet만 통과했다고 적어야 정확하다.

### 정보 1. D20의 panic 조건이 넓게 읽힌다

`README.md:119`는 "`Number`가 없는 헤더에서 panic"이라고 적는다. 정확히는 `Number`가 nil이고 `Extra`가 비어 있지 않을 때다. `Extra`가 비면 오류를 돌려준다(지운 `TestParseWBFTExtraEmptyHeader`가 고정하던 동작).

### 정보 2. v2-p5 체크리스트의 근거가 조금 느슨하다

- `v2-p5/checklist.md:79`의 StableNet 골든은 #282가 아니라 Phase 0의 것이다. #282는 `capabilities/wbft`다.
- `:83`이 인용한 `v2-p2/validation.md`의 게이트는 `b3b29587`(#328 앞)에서 돌았다. #328 뒤에는 D6만 다시 확인했다고 그 문서가 적는다. Phase 2 기록으로는 맞다.

### 정보 3. 옛 이름이 남은 문서

- `v2-p2/checklist.md:35`의 미완료 항목이 `ParseWBFTExtra`를 적는다. `v2-p2/plan.md`, `progress-e3.md`, `progress-e4-4.md`, `review-e3.md`, `validation-e3.md`에도 있다. 모두 그때의 기록으로 읽힌다.
- `docs/analysis/refactoring-v2-design.md:375`는 `b.Geth` 제거를 할 일로 적는다. v2-p5가 상위 정본으로 링크하는 설계 문서다.
- `docs/analysis/chain-profile-design.md:355`의 `storage.ParseWBFTExtra`는 이번에 지운 함수가 아니다.

사용자 문서에는 지운 이름이 현재 상태처럼 남은 곳이 없다.

## 3. 확인 항목별 결과

1. **남은 운영 코드.** `parser.go`의 diff는 함수 삭제, `types` import 삭제, 주석 두 곳이다. `ParseWBFTExtraBytes` 본문과 다른 함수는 바뀌지 않았다. `chain.go`는 타입 셋과 함수 하나를 지웠을 뿐이다. 추적 파일의 Go 코드에서 `ParseWBFTExtra`, `ConsensusConfig`, `TokenConfig`, `constants.ChainConfig`, `constants.DefaultChainConfig` 참조는 0건이다. 남은 `ChainConfig`, `DefaultChainConfig`는 `internal/config`, `internal/multichain`, go-ethereum `params`의 다른 타입이다. 모든 모듈과 build tag 파일이 이 검색 범위에 든다.
2. **테스트.** 실제 헤더, 고정 입력 8건, 정상 값, 에폭, 잘못된 길이, 잘못된 RLP의 번호, 시각, extra는 옛 헤더 값과 같다. 해시는 특성화에서는 `h.Hash()` 그대로다. 실제 헤더와 나머지는 빈 값으로 바뀌었고 옛 테스트도 해시를 검사하지 않았다. 고정 기대값 파일은 바뀌지 않았다. 지운 세 테스트는 지운 함수의 nil 헤더 분기, 빈 헤더 분기, 위임 줄만 지켰다. 남은 동작의 검사는 잃지 않았다.
3. **v2-p5의 완료 표시.** #274, #282, #283, #295, #296, #298, #300, #328이 `git log`에 있고 내용이 맞다. `agg`의 `LogToGeth` 호출은 #283에서 없어졌다. `wbft.go`, `featureBlock()`, `NewBlockEvent`가 모델 값을 쓰는 것을 코드로 확인했다. v2-p6, v2-p7, v2-p8에는 `Geth` 언급이 없다. v2-p5 안에 `Block.Geth` 작업을 남은 일로 적은 줄은 없다.
4. **README의 사실.**
   - panic: 옛 `parser.go`를 overlay로 되돌리고 `&types.Header{Extra: []byte{1}}`을 넘겼다. nil 포인터 panic이 났다.
   - 빈 가스 팁: `ParseWBFTExtraBytes`는 nil이 아닌 0, `wbft.GasTip(b, wbft.StableNet)`은 nil이었다.
   - 쓰지 않는 이름: 적힌 이름은 `internal/constants` 밖에서 참조가 없다. 나머지 상수는 `x/stablenet`이 일부를 쓴다. `DefaultMinParticipationRate`, `DefaultConfirmationBlocks`와 함수 넷의 사용 여부는 README가 주장하지 않는다.
   - 해시 차이: 코드 주석과 기존 `review-e3.md` info 2가 같은 내용이다. 실제 헤더로 다시 재현하지는 않았다.
5. **식별자 상한.** `TestChainIdentifierLimits`는 수가 상한보다 작아도 실패하고 상한을 낮추라고 한다. 3에서 2로 낮춘 것은 의도한 갱신이고 테스트가 통과한다.
6. **공개 저장소 위생.** 추가한 줄과 `progress-d20.md`에서 로컬 절대 경로, 티켓 번호 꼴, IP, 사내 도메인, 도구 표기, 이모지를 찾지 못했다. 호스트 이름도 diff에 없다.

## 4. 실행한 것

| 명령 | 결과 |
| --- | --- |
| `go vet ./x/stablenet/consensus/... ./x/stablenet/features/... ./internal/constants ./pkg/chains` | 종료 0 |
| `go test -count=1` (같은 범위) | `consensus`, `features/systemcontracts`, `features/wbft`, `pkg/chains` `ok`. `features/feedelegation`, `internal/constants`는 테스트 파일 없음 |
| `go test -race -coverprofile ./x/stablenet/consensus` | 통과. `parser.go`의 함수 6개 모두 100% |
| 변이: 해시를 빈 값으로 | `TestParseWBFTExtraCharacterization`, `TestParseWBFTExtra_ValidData` 실패 |
| 변이: 빈 extra 검사 제거 | `..Characterization`, `..EmptyExtra` 실패 |
| 변이: 시각을 0으로 | `..Characterization`, `..WithEpochInfo` 실패 |
| 변이: 블록 번호를 0으로 | `..Characterization`, `..ValidData` 실패 |
| 임시 probe: nil `Number`(옛 코드), 빈 가스 팁 | 3절 4번 |

변이와 probe는 `$TMPDIR`의 파일과 `go test -overlay`로 돌렸다.

## 5. 확인하지 않은 것

- lint, `make check-ast`, 전체 테스트, `x/stablenet` 루트와 `bundle` 테스트는 돌리지 않았다(부하를 피하라는 범위 제한). `progress-d20.md`의 해당 결과는 확인하지 않았다.
- 저장소 밖 모듈이 지운 이름을 쓰는지는 확인하지 않았다.
- D20을 누가 승인했는지는 확인하지 않았다.
- v2-p5 2절의 `Geth` 밖 행과 줄 번호는 전수 대조하지 않았다. 낮음 2의 두 건은 눈에 띈 것이다.
