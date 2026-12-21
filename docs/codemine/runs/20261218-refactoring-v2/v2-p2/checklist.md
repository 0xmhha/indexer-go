# V2-P2 checklist

각 항목은 커밋 하나 크기다. 하위 작업 하나가 PR 하나다. 순서와 선행 조건은 [plan.md](plan.md) §3과 §7을 따른다.
구현 서브에이전트는 끝낸 항목을 `progress.md`에 옮기고 이 파일은 고치지 않는다.

## 공통

- [ ] 기준 main과 브랜치, 선행 작업(P0-5, P1-c 등)의 머지 여부를 `progress.md`에 적는다.
- [ ] 시작 전 GREEN 기록: `go build ./... && go vet ./...`, `make test-ci-short`, `make test-chain CHAIN=stablenet`, `make test-chain CHAIN=arc`, `make test-examples`, `make test-execwire`, `make test-executor-stablenet`.
- [ ] 끝날 때 같은 명령을 다시 실행한다. `pkg/app/testdata/**`, `pkg/chains/testdata/**`, `x/**/testdata/**`에 diff가 없다.
- [ ] `go.mod`/`go.sum`(루트, `execwire`, `x/stablenet/executor`)에 새 모듈이 없다.
- [ ] 비밀값, DSN, 사내 URL, 티켓 번호가 없다. `git add`는 경로를 명시한다.

## V2-P2-a feedelegation capability

- [ ] RED: 한 프로세스에서 같은 `0x16`을 두 번 등록하는 구성이 panic하는 테스트를 쓰고 실패를 확인한다.
- [ ] 특성화: `feeDelegationRecord` 인코딩 골든, 확장 키 문자열 고정, `Invalid` 경로 표(feePayer 없음, 서명 불일치, 정상).
- [ ] `pkg/chains/capabilities/feedelegation`을 만든다(디코더, 바이너리 디코더, 확장 코덱, `recoverAddress`).
- [ ] `WithInvalidFeePayerPolicy` 옵션(기본값 없음, 옵션 없으면 오류)과 가스 가격 규칙 두 값을 노출한다.
- [ ] `Register()`가 `sync.Once`로 한 번만 등록하고, 다른 옵션으로 다시 부르면 오류를 돌려준다.
- [ ] `x/stablenet`의 공개 이름을 별칭·래퍼로 유지한다. 참조 파일 수정 0건을 확인한다.
- [ ] RED가 GREEN이 된다. 골든과 `make test-chain CHAIN=stablenet/arc`가 바이트 동일하다.
- [ ] `coupling_test.go`가 `pkg/chains/capabilities`를 중립 패키지에서 import하지 못하게 막는지 확인하는 테스트 하나를 더한다.

## V2-P2-b KnownToken 격리

- [x] 사용자 결정 D5를 받는다. 근거: [README](../README.md) "2026-12-18 V2-P2 D5".
- [x] RED: 두 프로필이 같은 주소에 다른 정의를 두는 멀티체인 테스트.
- [x] 결정한 키로 `RegisterKnownToken`/조회 API를 바꾸고 `x/stablenet/systemcontracts/constants.go:79`의 등록을 옮긴다.
- [x] `history.DescribeToken`이 주입된 조회 함수를 쓰게 한다. `pkg/storage/pebble_helpers.go:18`, `pkg/storage/postgres/assembly.go:36`의 변경은 최소로 하고 P3A에 알린다.
- [x] `known_tokens_test.go`, `porttest`, `token_metadata_test.go`가 통과한다.

## V2-P2-c wbft capability

- [ ] 특성화: `HeaderHash`, `HeaderGasTip`, `ExtraEpochInfo`, `ParseWBFTExtra` 입력 표 골든(요소 수 불일치, 빈 extra, `0x80` GasTip, epoch 블록).
- [ ] `go-wbft`(9필드)와 `go-stablenet`(10필드) 합성 벡터를 만든다. 합성이라는 사실을 기록한다.
- [ ] `capabilities/wbft`에 `Layout`과 `SplitExtra`를 만든다.
- [ ] `header.go`, `anzeon.go`, `epoch.go`의 분할 코드를 `SplitExtra`로 바꾼다.
- [ ] `consensus/parser.go`의 타입 있는 RLP 구조를 capability로 옮긴다.
- [ ] `pkg/testchain/stablenet.go`의 인코더 구조체를 재사용할 수 있는지 판정한다(모양이 다르면 이유를 `progress.md`에 적고 건너뛴다).
- [ ] 기존 `x/stablenet/**` 테스트와 `live_vectors_test.go`가 수정 없이 통과한다.

## V2-P2-d evm 훅

- [ ] 훅 미지정 동치 테스트와 스파이 훅 호출 테스트를 쓴다.
- [ ] `WithHeaderDecoder`, `WithBodyDecoder`, `WithReceiptDecoder`, `WithBinaryReceiptDecoder`, `WithBlobSchedule`을 추가한다. 기본 동작은 현행과 같다.
- [ ] godoc과 옵션별 테스트를 쓴다.
- [ ] plan.md의 wemixheader 설계 절을 구현 결과에 맞춰 검토한다(코드는 만들지 않는다).
- [ ] `pkg/chains/evm`, `pkg/source/rpc`, `pkg/app` 테스트와 골든이 수정 없이 통과한다.

## V2-P2-e `b.Geth` 소비자 제거

- [ ] 특성화: StableNet `0x16`과 WBFT 헤더 블록에서 `Geth` 뷰 해시가 모델 해시와 다르다는 것을 고정한다(현재 통과).
- [ ] e1: `token.transfers`를 모델 로그로 바꾼다. 로그 순서와 `Index` 동치 테스트를 먼저 쓴다.
- [ ] e2: `systemcontracts` 파서 입력을 모델 로그로 바꾼다(P0-5 머지 뒤).
- [x] e3: `ParseWBFTExtraBytes(extra, number, time, hash)`를 추가하고 `wbft` 기능이 `b.Model.Extra`를 쓰게 한다.
- [ ] e4 (E4-0~E4-4 구현 완료, 머지 대기; `progress-e4-4.md`): `aa.*` 프로세서 입력 타입 설계를 먼저 `progress.md`에 적고 승인 뒤 진행한다.
- [x] e5 (D6 후보 B, `progress-e5.md`): 이벤트 바이트 골든을 먼저 쓰고, 이벤트를 모델로 만들고, `fetchedBlock.geth`와 해시 덮어쓰기를 지웠다.
- [ ] 각 하위 작업 뒤 `grep`으로 해당 소비자의 `b.Geth*` 사용이 0건이다. `TestGolden*`, `porttest`가 통과한다.

## V2-P2-f1 cowstore 말단 추출

- [ ] 두 소비 패키지의 전체 테스트를 먼저 GREEN으로 기록한다.
- [ ] `copyTree`의 소유자 보존 동치 테스트를 소비 패키지에서 먼저 쓴다.
- [ ] `execwire/cowstore`를 만든다. `x/sys/unix` 대신 `syscall`을 쓰고 darwin과 linux 빌드를 확인한다. 막히면 멈추고 보고한다.
- [ ] 두 패키지가 `cowstore`를 호출하게 바꾼다. 센티넬 오류와 문구는 바꾸지 않는다.
- [ ] `make test-execwire`, `make test-executor-stablenet`, `make test-chain CHAIN=arc`가 통과한다.
- [ ] f2는 사용자 결정 D7 전까지 시작하지 않는다.

## V2-P2-g nativecfg

- [ ] 사용자 결정 D8을 받는다. 결정 전에는 파일을 옮기지 않는다.

## V2-P2-h 수정과 보류

- [ ] h1 RED: `WithBinaryTxDecoder(0x7f, d)`의 디코더가 호출되는지 확인하는 테스트를 쓰고 실패를 확인한다.
- [ ] h1 GREEN: `binary.go:181`을 `<=`로 고친다. 골든에 `0x7f` 입력이 없음을 확인한다.
- [x] h2: 결정 D9(축소판)에 따라 비잔티움 이전 영수증을 `ErrPreByzantiumReceipt`로 멈춘다. `PostState` 필드와 블롭 가스 가격은 Phase 3B로 미룬다. 근거는 `progress-h2.md`, `review-h2.md`다.

## Phase 2 마감(검증 서브에이전트)

- [ ] `TestGoldenKeyspaceStableNet`와 `make test-chain CHAIN=stablenet/arc`가 골든 diff 0줄로 통과한다.
- [ ] 멀티체인 공존 테스트(`0x16` 단일 등록, KnownToken 격리)가 통과한다.
- [ ] `execwire/cowstore` 통합 테스트가 통과한다.
- [ ] `coupling_test.go` 확장판이 통과한다(P1-f 선행 시).
- [ ] 검증서 §3 Phase 2 행의 항목마다 증거를 `validation.md`에 적고, 검증하지 않은 범위(`go-wbft`/`go-wemix` 실제 블록)를 명시한다.
