# V2-P2: Chain Capability 추출, KnownToken 격리, execwire 통합

기준 main `1d6f8eed13d281355dd34e40d5e2e8302b3f622b`, 브랜치 `docs/v2-implementation-specs`에서 확인했다.
상위 문서는 [설계서 §2.1, §5.2, §7 Phase 2](../../../../analysis/refactoring-v2-design.md)와
[검증서 §3 Phase 2, §4.2](../../../../analysis/refactoring-v2-verification.md)다.
대상 체인 저장소(`go-wemix`, `go-wbft`, `go-stablenet`)는 읽기만 했다.

줄 번호와 `wc -l`은 모두 위 기준 커밋에서 직접 확인했다. 이 환경에서는 Go 빌드 캐시에 쓸 수 없어 빌드와 테스트는 돌리지 못했다.
미확인 항목은 본문에 "미확인"으로 적었다.

## 1. 성격과 규칙

Phase 2는 행위 보존 리팩토링이다. 저장 형식과 외부 출력을 바꾸지 않는다.

- `TestGoldenKeyspaceStableNet`(`pkg/app/golden_test.go:204`), `pkg/app/testdata/golden/*`, `testdata/api/*`, `pkg/storage` 계약 테스트의 기댓값은 바꾸지 않는다.
- 동작이 바뀌는 항목은 이 문서의 §4 "수정(fix)" 구역에 따로 두고, 항목마다 RED 테스트를 먼저 쓴다. 리팩토링 PR에 섞지 않는다.
- 새 외부 패키지는 추가하지 않는다. 새 모듈 의존도 만들지 않는다(§2의 모듈 경계 참고).
- 모든 하위 작업은 PR 하나다. 브랜치 이름은 `refactor/v2-p2-<소문자 id>-<내용>`을 쓴다.
- 새 동시성 코드가 생기면 새 케이스만 `-run`으로 지정해 `GOMAXPROCS=1 go test -race -count=200`을 한 번 통과한다. 이 Phase에서 새 동시성 코드가 예상되는 곳은 없다.

## 2. 모듈 경계(go.mod를 직접 읽어 확인)

저장소에는 `go.mod`가 6개 있다.

| 모듈 | 경로 | 주요 의존 |
| --- | --- | --- |
| 루트 | `go.mod` | go-ethereum v1.16.5, `execwire v0.0.0`(`replace => ./execwire`, `go.mod:125`) |
| execwire | `execwire/go.mod` | `go.uber.org/goleak v1.3.0`뿐. 표준 라이브러리 전용이다 |
| StableNet 실행기 | `x/stablenet/executor/go.mod` | `execwire v0.0.0`, go-ethereum v1.10.26(go-stablenet 포크 대응), `x/sys v0.30.0`, 루트 모듈을 요구하지 않는다 |
| 예제 | `examples/receipts/go.mod`, `examples/chainprofile/go.mod` | 루트 모듈을 `replace`로 사용 |
| astgraph | `tools/astgraph/go.mod` | 별도 |

여기서 나오는 제약은 다음과 같다.

1. `pkg/chains/capabilities/*`는 루트 모듈에 둔다. 실행기 모듈은 루트 모듈도, go-ethereum v1.16.5도 쓸 수 없으므로 capability를 import하지 못한다. WBFT와 `0x16` 디코더의 중복 제거는 루트 모듈 안에서만 일어난다.
2. `execwire/cowstore`는 execwire 모듈에 들어간다. 따라서 표준 라이브러리만 쓸 수 있고 go-ethereum을 import할 수 없다. `x/sys/unix` 대신 표준 `syscall`을 써야 한다. 이미 `execwire/retention/supervisor_unix.go`와 `execwire/spool/lock_unix.go`가 execwire 모듈 안에서 unix 코드를 쓰므로(execwire의 `go.mod`에 `x/sys`가 없다) `syscall` 사용은 선례가 있다. 새 모듈 의존을 execwire에 넣는 일은 하지 않는다.
3. `execwire/nativecfg/stablenet.go`는 `x/stablenet/executor/nodebackend/runtime.go:10`(실행기 모듈)과 `x/stablenet/preflight/product.go:8`(루트 모듈)이 함께 import한다. 이 파일을 루트 모듈의 `x/stablenet`로 옮기면 실행기 모듈이 루트 모듈에 의존해야 해서 불가능하다. §3의 V2-P2-g를 보라.

## 3. 하위 작업 목록과 순서

| ID | 내용 | 변경 패키지 | 위험 | 선행 |
| --- | --- | --- | --- | --- |
| V2-P2-a | `capabilities/feedelegation` 추출, 단일 등록, 옵션 주입 | `pkg/chains/capabilities/feedelegation`(신규), `x/stablenet`, `pkg/chains`(테스트) | 중간 | 없음 |
| V2-P2-b | KnownToken 격리 | `pkg/chains`, `x/stablenet/systemcontracts`, `internal/storage/history`, `pkg/storage`, `pkg/storage/postgres/assembly.go`, `pkg/app` | 높음(결정 D5) | P3A와 조율 |
| V2-P2-c | `capabilities/wbft` 추출, WBFT RLP 복제 통합, Anzeon 파라미터화 | `pkg/chains/capabilities/wbft`(신규), `x/stablenet`, `x/stablenet/consensus`, `pkg/testchain` | 중간 | V2-P2-a(같은 `x/stablenet/profile.go`) |
| V2-P2-d | `evm.Profile` 훅 5개 추가, wemixheader 설계 문서 | `pkg/chains/evm` | 낮음 | P0-5(`evm.go`) |
| V2-P2-e1 | `token.transfers`의 `b.GethReceipts` 제거 | `internal/features/token` | 낮음 | P1-c(`pkg/fetch`) |
| V2-P2-e2 | `systemcontracts` 기능의 `b.GethReceipts` 제거 | `x/stablenet/features/systemcontracts`, `x/stablenet/systemcontracts` | 중간 | P0-5(`codec.go`) |
| V2-P2-e3 | `wbft` 기능의 `b.Geth` 제거 | `x/stablenet/features/wbft`, `x/stablenet/consensus` | 중간 | V2-P2-c |
| V2-P2-e4 | `aa.*`의 `b.Geth`/`GethReceipt` 제거 | `internal/features/aa`, `pkg/fetch/userop.go`, `pkg/fetch/setcode.go`, `pkg/feature` | 높음 | e1~e3 |
| V2-P2-e5 | `fetchedBlock.geth`와 `BlockToGeth` 제거 | `pkg/fetch`, `pkg/events` | 높음(결정 D6) | 보류 권고 |
| V2-P2-f1 | `execwire/cowstore`에 동일한 말단 코드 추출 | `execwire/cowstore`(신규), `x/arc/nativestore`, `x/stablenet/executor/nodestore` | 중간 | 없음 |
| V2-P2-f2 | 저장소 핵심 흐름(`store.go`) 통합 | 위와 같음 | 높음(결정 D7) | 보류 권고 |
| V2-P2-g | `nativecfg` 이동 | `execwire/nativecfg`, `x/stablenet` | 높음(결정 D8) | 결정 후 |
| V2-P2-h1 | 수정: EIP-2718 경계 `0x7f` | `pkg/chains/evm/binary.go` | 낮음 | V2-P2-d |
| V2-P2-h2 | 보류: pre-Byzantium 영수증, 블롭 가스 가격 | `pkg/core/model`, `pkg/chains/evm` | 계약 변경 | 결정 D9 |

설계서가 Phase 2에 넣은 "`blob_supply.go` Prague/Fulu 지원"과 "`BytecodeSize` 수정"은 이 Phase에서 하지 않는다. 이유는 §5에 있다.

## 4. 하위 작업 상세

### V2-P2-a: `capabilities/feedelegation`

**확인한 사실**

- 와이어 형식이 세 체인에서 같다는 설계서 §2.1 주는 `go-wbft`와 `go-stablenet`의 `core/types/tx_fee_delegation.go`에서 확인했고, `go-wemix`는 `core/types/feedelegate_dynamic_fee_tx.go`로 파일 이름이 다르다(내용은 읽지 않았다. 설계서 인용을 따른다).
- `x/stablenet/feedelegation.go`는 293줄, `x/stablenet/binary.go`는 60줄이다. 구성: `FeeDelegationTxType = 0x16`(`:32`), `FeeDelegation` 구조체(`:35`), 서명 이상 수를 세는 전역 `invalidFeePayers`(`:48`), 확장 키 `feeDelegationKey = "stablenet.fee_delegation"`(`:54`), 저장 레코드 `feeDelegationRecord`(`:58`), `init()`이 `chains.RegisterFeeDelegation`과 `model.RegisterExtCodec`을 호출, JSON 디코더 `DecodeFeeDelegationTx`(`:164`), 공통 조립 `feeDelegationTx`(`:206`), `recoverAddress`(`:276`). 바이너리 디코더 `DecodeFeeDelegationTxBinary`는 `binary.go:38`.
- 등록 이름은 `stablenet`(`ID`)이고 중복 등록은 `pkg/chains/feedelegation.go:38-52`에서 panic한다(이름 중복 `:41-45`, 타입 중복 `:46-50`).
- 프로필 연결은 `x/stablenet/profile.go:36-39`다: `WithTxDecoder(FeeDelegationTxType, DecodeFeeDelegationTx)`, `WithBinaryTxDecoder(..., DecodeFeeDelegationTxBinary)`, `WithEffectiveGasPrice(EffectiveGasPrice)`.
- StableNet v1.0.0의 invalid feePayer 예외는 `feeDelegationTx`가 서명이 맞지 않거나 feePayer가 없을 때 거부하지 않고 `Invalid=true`로 표시해 받아들이는 동작이다(`feedelegation.go:206-275`의 `fd.Invalid` 분기와 `invalidFeePayers.Add(1)`).
- `x/stablenet`의 이 심볼들을 참조하는 파일이 많다: `pkg/app/execution_consensus_test.go`, `pkg/app/live_identity_test.go`, `pkg/source/rpc/rpc_test.go`, `pkg/storage/fee_delegation_paths_test.go`, `pkg/storage/pebble_model_test.go`, `pkg/storage/postgres/exec_consensus_test.go`, `x/stablenet/consensus/independent.go`, `x/stablenet/features/wbft/wbft.go`, `x/stablenet/stablenet_test.go`(27곳), `x/stablenet/binary_test.go`(11곳) 등.
- 유효 가스 가격은 영수증 단계 함수이고 디코더가 아니다. `x/stablenet/anzeon.go:50-60` `EffectiveGasPrice`는 `BaseFee == nil`이면 `tx.GasPrice`(= `GasFeeCap`, `feedelegation.go`의 `GasPrice: inner.GasFeeCap` 줄)를 돌려준다. 정정(2026-12-18): 소스의 `effectiveGasPrice`는 `go-wbft`가 `GasFeeCap`(`go-wbft/core/types/tx_fee_delegation.go:133-139`), `go-stablenet`이 `min(tipCap, feeCap)`(`go-stablenet/core/types/tx_fee_delegation.go:133-141`)이다. 그러나 StableNet 노드(4d17eea018c8)의 Anzeon 영수증은 `baseFee == nil`일 때 `GasPrice()`, 곧 `GasFeeCap`을 쓴다(`core/state_transition.go:177`, `:190-192`, `core/state_processor.go:157-158`, `core/types/receipt.go:406-409`). `min` 규칙은 비 Anzeon 분기만 쓴다(`receipt.go:396-397`). 현재 인덱서 코드는 노드와 같다. 이 문서는 현재 동작을 그대로 보존한다.

**RED(문제를 재현하는 테스트, 먼저 쓴다)**

- `pkg/chains/feedelegation_test.go`에 하나를 더한다. 이름이 다른 두 스킴이 같은 타입 `0x16`을 등록하면 panic한다(이미 `:49`가 비슷한 경우를 검사한다). 새 RED는 "체인 둘을 한 프로세스에서 링크하는 상황"을 흉내 낸다. 즉 같은 `feedelegation.Register(opts)`를 서로 다른 옵션으로 두 번 부르는 코드가 panic하지 않고 한 번만 등록되는지 검사한다. 지금은 capability 패키지가 없어 컴파일되지 않으므로, RED 커밋은 `x/stablenet`의 현행 `init()`과 이름이 다른 테스트 스킴을 함께 등록하는 코드가 panic하는 것을 보이는 테스트로 대신하고(컴파일되며 실패한다), GREEN에서 capability 호출로 바꾼다.

**안전망(특성화, 추출 전에 GREEN)**

- `x/stablenet/stablenet_test.go`, `x/stablenet/binary_test.go`(JSON과 바이너리 디코더가 같은 모델을 만드는지), `pkg/storage/fee_delegation_paths_test.go`, `pkg/storage/pebble_model_test.go`, `pkg/storage/postgres/exec_consensus_test.go`, `TestGoldenKeyspaceStableNet`.
- 새 특성화 테스트 셋. (1) `FeeDelegation`을 RLP 저장 레코드로 인코딩한 바이트의 골든(`feeDelegationRecord`, 필드 추가만 허용된다는 주석 `:56`). (2) `Invalid` 경로 셋(feePayer 없음, 서명 불일치, 정상)의 결과 표. (3) 확장 키 문자열 `"stablenet.fee_delegation"`이 바뀌지 않는다는 테스트.

**단계**

1. `pkg/chains/capabilities/feedelegation`을 만든다. 담을 것: `TxType = 0x16`, 데이터 타입, 확장 코덱, JSON·바이너리 디코더, `recoverAddress`. 확장 키 문자열은 `"stablenet.fee_delegation"` 그대로 둔다(저장 형식이다. 이름 변경은 마이그레이션이 필요하므로 이 Phase 밖이다).
2. 옵션 주입: `Option`을 받는 `New(opts ...Option)`. 옵션은 둘이다.
   - `WithInvalidFeePayerPolicy(AcceptAndMark | Reject)`. StableNet은 `AcceptAndMark`. 기본값을 두지 않는다. 옵션 없이 만들면 오류를 돌려 조용한 기본 동작을 막는다.
   - 유효 가스 가격 규칙은 capability가 상수로 가지지 않고, `NoBaseFeeRule`(`GasFeeCap` 규칙, `min(tip, cap)` 규칙) 두 값을 노출한다. StableNet은 현재 코드와 같은 `GasFeeCap` 규칙을 고른다(결정 D10, 2026-12-18: 유지).
3. 단일 등록: 패키지 수준 `Register()`가 `sync.Once`로 `chains.RegisterFeeDelegation`을 한 번만 호출한다. 스킴 이름은 `feedelegation`이다(`chains` 레지스트리의 인메모리 이름이며 저장되지 않는다. 저장되는 것은 확장 키뿐이다). 옵션은 첫 등록에서 고정하고, 다른 옵션으로 다시 부르면 오류를 돌려준다.
4. `x/stablenet`은 얇은 연결로 바꾼다. `FeeDelegationTxType`, `FeeDelegation`, `FeeDelegationOf`, `FeePayerOf`, `DecodeFeeDelegationTx`, `DecodeFeeDelegationTxBinary`, `InvalidFeePayerSignatures`는 같은 이름으로 `x/stablenet`에 남기고 capability를 가리키는 별칭이나 래퍼로 만든다. 위 참조 파일 수정을 0건으로 유지해 P3A와 P1-g의 테스트 충돌을 피한다.
5. `x/stablenet/feedelegation/`(`meta.go`, `stats.go`: 기능 저장소)와 PostgreSQL 확장 마이그레이션·API 등록은 이 Phase 밖이다(Phase 3B 이후).

**GREEN 기준**

- 새 RED 테스트가 GREEN이 된다. 같은 프로세스에서 둘 이상의 프로필이 `0x16` capability를 쓰도록 등록해도 panic이 없다.
- `x/stablenet`, `pkg/storage`, `pkg/app`의 기존 테스트가 수정 없이 통과한다. `TestGoldenKeyspaceStableNet`, `make test-chain CHAIN=stablenet`, `make test-chain CHAIN=arc`가 바이트 동일하게 통과한다.
- 검증서 §3 Phase 2 행의 "StableNet·Arc 골든 100% 바이트 동치"를 `git diff --stat testdata`가 0줄임으로 증명한다.

**범위 밖**

- `fdTypes`를 프로필 범위로 옮기는 일(설계서가 "와이어 형식이 다른 `0x16` 체인이 생길 때"로 미룬다).
- `go-wemix`/`go-wbft` 프로필 추가(Phase 4).

---

### V2-P2-b: KnownToken `(ChainID, Address)` 격리

**확인한 사실**

- `pkg/chains/known_tokens.go`(40줄)는 주소만 키로 하는 전역 맵이다. `RegisterKnownToken(addr, t)`(`:25`)는 중복 시 panic, `KnownTokenOf(addr)`(`:35`)는 조회한다.
- 등록처는 하나다. `x/stablenet/systemcontracts/constants.go:79`가 `init()`에서 `NativeCoinAdapterAddress`를 등록한다. 테스트 등록은 `pkg/storage/known_tokens_test.go:18,27`.
- 조회처도 하나다. `internal/storage/history/history.go:568`의 `DescribeToken`이 `chains.KnownTokenOf(contract)`를 부른다. 이 함수는 `pkg/storage/pebble_helpers.go:18`과 `pkg/storage/postgres/assembly.go:36`에서 호출된다.
- 저장소(Pebble, PostgreSQL)는 체인 ID를 알지 못한다(`pkg/storage/pebble.go`, `pkg/storage/postgres/store.go`에서 `chainID` 필드를 찾지 못했다).
- StableNet 프로필은 클라이언트 버전 문자열로 감지한다(`x/stablenet/profile.go:25-28`). 체인 ID를 정적으로 갖지 않는다. 그래서 `init()` 시점에 `(ChainID, Address)`를 등록할 수 없다. 반면 Arc는 5042/5042002를 정적으로 갖는다(`x/arc/profile.go:19`).

**결정 D5(사용자 확인 필요): 격리 키와 연결 방식**

- 후보 1(추천): 키를 프로필 ID로 한다. `RegisterKnownToken(profileID, addr, t)`로 등록하고, 앱이 프로필을 고른 뒤 `known func(common.Address)(KnownToken, bool)`를 저장소에 주입한다(`SetKnownTokens`). `history.DescribeToken`은 주입된 함수를 쓴다. 이유: 프로필은 시작할 때 한 번 정해지고(CLAUDE.md "Profile selection"), 멀티체인에서는 체인마다 App과 저장소가 따로이므로 프로필 ID만으로 격리가 충분하다. 단점: 설계서가 말한 "`(ChainID, Address)`"와 문자 그대로 다르다. 같은 프로필의 서로 다른 체인 ID(메인넷과 테스트넷)가 같은 토큰 주소를 다르게 정의하는 경우는 막지 못한다.
- 후보 2: 키를 `(ChainID, Address)`로 한다. 앱이 감지 직후 체인 ID를 알게 된 시점에 프로필이 가진 정의를 그 체인 ID로 등록하는 시작 단계를 추가한다(`pkg/startup`). 설계서와 일치하지만, 등록이 `init()`에서 시작 단계로 옮겨가 전역 가변 상태가 남고 순서 의존이 생긴다.
- 후보 3: 설계서의 `Profile.KnownTokens()`. `chains.Profile` 인터페이스를 넓히지 않고 선택 인터페이스(`chains.KnownTokenProfile`)로 두면 `NativeCoinProfile`(`pkg/chains/evm/evm.go:98-114`)과 같은 패턴이다. 앱이 프로필에서 읽어 저장소에 주입한다. 전역 레지스트리를 없앨 수 있다. 가장 깨끗하지만 `x/stablenet/systemcontracts`의 등록을 `x/stablenet/profile.go`의 옵션으로 옮겨야 해서 변경 범위가 가장 넓다.
- 이 PR의 범위가 `pkg/storage/postgres/assembly.go`(P3A 영역)를 건드린다. 한 줄(`SetKnownTokens` 호출 대신 인자 전달)과 setter 하나이며 P3A와 조율이 필요하다.

**RED**: 두 프로필(테스트용)이 같은 주소에 서로 다른 메타데이터를 등록하는 멀티체인 구성에서 지금은 두 번째 등록이 panic하고(`known_tokens.go:28-30`), 허용하더라도 `DescribeToken`이 어느 체인의 정의인지 구분하지 못한다. 후보에 따라 테스트를 쓴다. 지금은 컴파일되는 형태(후보 1: 인자 없는 현행 API로 두 번 등록 → panic 확인)로 RED를 만든다.

**안전망**: `pkg/storage/known_tokens_test.go`, `x/stablenet/systemcontracts` 테스트, `GetTokenBalances`를 쓰는 `pkg/app/token_metadata_test.go`와 `porttest`.

**GREEN**: 멀티체인 테스트(두 체인이 같은 주소에 서로 다른 토큰 정의)에서 각 체인이 자기 정의만 본다. 단일 체인 동작은 골든과 `porttest`로 동일하다.

---

### V2-P2-c: `capabilities/wbft`

**확인한 사실: WBFT extra 처리가 흩어진 곳**

| 위치 | 하는 일 | 줄 |
| --- | --- | --- |
| `x/stablenet/header.go` | 상수 `extraFields = 10`, `extraRound = 5`, `extraPreparedSeal = 6`, `extraCommittedSeal = 7`, `HeaderHash`(`:34`), `filteredExtra`(`:51`) | `:19-23`, `:51-63`, `:34-48` |
| `x/stablenet/anzeon.go` | `extraGasTip = 8`, `HeaderGasTip`가 RLP 목록을 직접 쪼갬 | `:27`, `:33-47` |
| `x/stablenet/epoch.go` | `extraEpochInfo = 9`, `ExtraEpochInfo`가 같은 목록을 다시 쪼갬 | `:48`, `:52-66` |
| `x/stablenet/consensus/parser.go` | 타입 있는 `WBFTExtraRLP`, `WBFTAggregatedSealRLP`, `EpochInfoRLP`, `ParseWBFTExtra`(`:128`) | `:20-75`, `:92-125`(`ParseWBFTExtra`는 `:128`) |
| `pkg/testchain/stablenet.go` | 같은 모양의 테스트용 인코더 구조체 `wbftExtra`, `wbftSeal`, `wbftEpochInfo` | `:159-185` |

설계서가 말한 "4중 복제"는 위 앞의 네 곳이고, 다섯 번째가 테스트 빌더다. 원시 RLP 목록 분할이 세 곳(`header.go`, `anzeon.go`, `epoch.go`)에서 반복된다.
`x/stablenet/executor`는 별도 모듈이고 이 코드를 복제하지 않는다(`extra` 파싱을 찾지 못했다. 확인한 범위: `rlp.` 호출 전수).

**확인한 사실: 두 체인의 레이아웃 차이**

- `go-wbft/core/types/istanbul.go:81-91`의 `WBFTExtra`는 9개 필드(`GasTip` 없음). `go-stablenet/core/types/istanbul.go:81-92`는 `GasTip`을 포함한 10개 필드다. 현재 인덱서의 `extraFields = 10`은 StableNet 전용이다.
- 두 체인 모두 `WBFTFilteredHeader`/`WBFTFilteredHeaderWithRound`를 가진다(`go-wbft :257,263`, `go-stablenet :263,269`).
- 따라서 "Anzeon `gasTip` 확장 파라미터화"는 레이아웃 값 `Layout{HasGasTip bool}`에서 필드 수(9 또는 10)와 `epochInfo` 위치(8 또는 9)를 계산하는 일이다.

**안전망(먼저)**

- `x/stablenet/stablenet_test.go`, `x/stablenet/epoch_cache_test.go`, `x/stablenet/epoch_prepare_test.go`, `x/stablenet/consensus/parser_test.go`(`TestParseWBFTExtra_*` 다수), `x/stablenet/consensus/independent_test.go`, `x/stablenet/features/wbft/*_test.go`, `x/stablenet/consensus/live_vectors_test.go`(`x/stablenet/testdata/live_vectors.json`), `TestGoldenKeyspaceStableNet`.
- 새 특성화: `HeaderHash`, `HeaderGasTip`, `ExtraEpochInfo`, `ParseWBFTExtra`를 같은 입력 표(정상, 요소 수 불일치, 빈 extra, epoch 블록, GasTip 빈 값 `0x80`, 시드 퍼징 코퍼스)로 돌려 결과를 골든으로 고정한다. 요소 수 불일치와 `0x80` GasTip의 "nil로 취급" 분기(`anzeon.go:36-38`)가 핵심이다.

**단계**

1. `pkg/chains/capabilities/wbft`에 `Layout`(`StableNet = 10필드`, `Standard = 9필드`)과 원시 분할기 `SplitExtra(extra, layout) ([]rlp.RawValue, error)`를 만든다. 하나의 분할기가 `header.go`, `anzeon.go`, `epoch.go`의 세 구현을 대체한다.
2. 타입 있는 `ExtraRLP`/`AggregatedSealRLP`/`EpochInfoRLP`와 `DecodeRLP` 구현을 `consensus/parser.go`에서 옮긴다. `consensus`는 이 패키지를 import한다.
3. `FilteredExtra`, `HeaderGasTip`, `ExtraEpochInfo`를 레이아웃을 받는 함수로 만든다. `x/stablenet`은 `Layout`만 고르는 얇은 래퍼를 둔다. 공개 이름은 그대로 둔다.
4. `pkg/testchain/stablenet.go`의 `wbftExtra` 계열은 capability의 인코딩 타입을 쓰도록 바꾼다. 단 이 타입은 `common.Address` 대신 `[]byte` 등 모양이 다르다(`parser.go:41`의 `CandidateRLP.Addr`은 `[]byte`, `testchain`은 `common.Address`). 모양이 다르면 이 단계는 하지 않고 §6에 이유를 적는다.
5. `go-wbft` 레이아웃의 시험 벡터: 실제 `go-wbft` 블록은 가지고 있지 않다(HOLD: 실제 노드 접속 금지). `go-wbft` 소스의 구조체 정의로 손으로 만든 합성 벡터만 쓴다. 합성이라는 사실을 `validation.md`에 적고 "실제 go-wbft 블록으로 검증하지 않았다"로 남긴다.

**GREEN 기준**: 위 안전망과 특성화 테스트가 수정 없이 통과한다. `x/stablenet`에 RLP 목록 분할 코드가 한 곳(capability)으로만 남는다. `x/stablenet`의 공개 이름이 유지된다.

**범위 밖**

- BLS 집계 서명·Diligence 검증기, `block_wbft`/`wbft_epochs`/`wbft_validator_activity` PostgreSQL 스키마와 API(Phase 3B와 4), `HybridHeaderHasher`(Phase 4).
- `x/stablenet/consensus/store.go`의 PostgreSQL 버그(P0-5 소유).

---

### V2-P2-d: `evm.Profile` 훅과 wemixheader 설계

**확인한 사실**

- `pkg/chains/evm/evm.go:41-58`의 `Profile`은 옵션을 `WithExecutionJournals`, `WithDetect`, `WithFeatures`, `WithTxDecoder`, `WithHeaderHashCheck`, `WithHeaderHasher`, `WithNativeAccounting`, `WithNativeCoinContract`(`:64-100`)로 받고, `binary.go`가 `WithBinaryTxDecoder`(`:40`), `WithEffectiveGasPrice`(`:46`)를, `blobs.go:7`이 `WithBlobCapability`를 더한다. 설계서가 말한 `WithHeaderDecoder`, `WithBodyDecoder`, `WithReceiptDecoder`, `WithBinaryReceiptDecoder`, `WithBlobSchedule`은 없다.
- 헤더 처리는 `header.go`에 있다. `DecodeHeaderRLP`(`:144`), `decodeHeader`(`:169`, 21개 업스트림 필드 뒤 두 개의 접미 필드를 허용), `encodeHeader`(`:69`), `hashHeader`(`:55`). 본문은 `binary.go`의 `DecodeBlockRLP`(`:69`), 영수증은 `DeriveReceipts`(`:205`)다.
- WEMIX 헤더는 접미 필드 방식으로 처리할 수 없다. `go-wemix/core/types/block.go`의 `Header`는 `BaseFee` 바로 뒤에 `Fees`, `Rewards`, `MinerNodeId`, `MinerNodeSig`가 있고(`rlp:"optional"`), `go-wbft`는 그 뒤에 `WithdrawalsHash`, `BlobGasUsed` 등이 이어진다. 필드가 중간에 끼므로 `decodeHeader`의 "21개 뒤 접미" 가정이 맞지 않는다.

**훅 설계(코드 변경은 훅의 자리와 기본 동작까지만)**

| 훅 | 시그니처(초안) | 기본값 | 이 PR에서 하는 일 |
| --- | --- | --- | --- |
| `WithHeaderDecoder` | `func(raw []byte) (*model.Block, common.Hash, error)` | 현행 `decodeHeader` + `hashHeader` | 기본 경로를 이 훅의 기본 구현으로 감싼다. 동작 동일 |
| `WithBodyDecoder` | `func(b *model.Block, body []byte) error` | 현행 `DecodeBlockRLP` 본문 부분 | 같음 |
| `WithReceiptDecoder` | JSON 영수증 디코더 | 현행 | 자리만 만들고 기본값 사용 |
| `WithBinaryReceiptDecoder` | `func(enc []byte) (*model.Receipt, error)` | 현행 `receiptRLP` | 같음 |
| `WithBlobSchedule` | `func(b *model.Block) (*big.Int, bool)` | nil(현행: 블롭 가스 가격 비움) | 훅만 추가. 기본값이 nil이므로 출력이 달라지지 않는다. 사용은 §4의 h2(결정 D9) |

- 기본 구현이 현행 코드와 같다는 것을 `pkg/chains/evm`의 기존 테스트(`binary_test.go` 4개, `evm_test.go`, `header_test.go`, `checkpoint_test.go`, `decode_bench_test.go`)가 증명한다.
- **wemixheader는 이 Phase에서 설계 문서로만 남긴다.** 코드는 만들지 않는다. 이유: `go-wemix` 프로필이 없고(Phase 4), 이를 검증할 `go-wemix` 블록도 없으며(HOLD), 설계서가 이 단계를 "설계"로 적었다. `plan.md`의 이 절에 다음을 적는다. (1) 필드 위치(`BaseFee` 뒤 4개, `go-wbft`는 그 뒤 Cancun 4개). (2) `WithHeaderDecoder`가 접미 방식이 아니라 전체 헤더를 디코딩해야 한다는 점. (3) 모델 확장(`evm.header` 확장처럼 `wemix.header` 확장 키)이 필요하고, 확장 키 추가는 저장 형식 추가이므로 Phase 4 설계 승인이 필요하다는 점.

**안전망**: 위 기존 테스트에 더해, 훅을 지정하지 않은 `evm.New("x")`가 지정한 것과 같은 결과를 내는지 보는 동치 테스트. 훅을 지정했을 때 호출되는지 보는 테스트(스파이 훅).

**GREEN**: 기존 `pkg/chains/evm`, `pkg/source/rpc`, `pkg/app` 테스트와 `TestGolden*`가 수정 없이 통과한다. 새 옵션이 모두 문서(godoc)와 테스트를 가진다.

**충돌**: P0-5가 `pkg/chains/evm/evm.go:157-295,307`(헤더 commitment 검증, `h.Number == nil` 방어)를 고친다. 같은 파일이므로 P0-5 머지 뒤에 시작한다.

**wemixheader 설계(구현 결과 반영, 코드는 만들지 않는다)**

구현한 훅의 실제 시그니처는 초안과 다르다. 초안의 `WithHeaderDecoder`는 `(*model.Block, common.Hash, error)`를 돌려주려 했으나, 해시 규칙이 레이아웃에 묶여 있어 해시를 `Block.Hash`에 담아 돌려주는 쪽이 단순하다. 헤더 길이를 쓰는 `Size` 계산 때문에 본문 훅도 인코딩된 헤더를 받는다.

| 훅 | 구현한 시그니처 | 기본값 |
| --- | --- | --- |
| `WithHeaderDecoder` | `func(raw []byte) (*model.Block, error)` (헤더 필드, 확장, `Hash`를 채운 헤더 전용 블록) | 업스트림 21필드 + 접미 2필드 읽기와 `hashHeader` |
| `WithBodyDecoder` | `func(b *model.Block, header, body []byte) error` (`Uncles`, `Withdrawals`, `Transactions`, `Size`를 채움) | 업스트림 본문 |
| `WithReceiptDecoder` | `func(raw json.RawMessage) (*model.Receipt, error)` | go-ethereum 영수증 JSON |
| `WithBinaryReceiptDecoder` | `func(enc []byte) (*model.Receipt, error)` (타입 바이트 없는 합의 인코딩. 상태, 누적 가스, 블룸, 로그 주소·토픽·데이터만 채움) | 업스트림 영수증 |
| `WithBlobSchedule` | `func(b *model.Block) (*big.Int, bool)` | nil. 바이너리 영수증의 블롭 트랜잭션에만 쓰이고, 없으면 `BlobGasPrice`는 nil이다 |

행위 보존에서 달라진 점은 두 가지다. 첫째, `DecodeBlockRLP`에서 헤더 해시 계산이 본문 구조 검사보다 먼저 일어난다. 둘 다 오류를 내는 입력에서는 보고되는 오류가 달라질 수 있다. 정상 입력의 결과는 같다. 센티넬 오류(`ErrHashMismatch`, `ErrInvalidHeaderNumber`)는 `%w`로 이어져 `errors.Is`가 그대로 동작한다. 이 센티넬을 바이너리 경로에서 검사하는 외부 호출자는 `grep`으로 찾지 못했다. 둘째, 헤더 디코딩 오류가 항상 `evm: decode header RLP:`로 감싸진다.

WEMIX 헤더(`go-wemix/core/types/block.go:71-102`, `go-wbft/core/types/block.go`에서 확인):

1. 필드 위치. WEMIX `Header`는 업스트림 15필드(`ParentHash`~`Nonce`) 뒤에 `BaseFee`가 오고, 그 바로 뒤에 WEMIX 필드 `Fees`(`*big.Int`), `Rewards`, `MinerNodeId`, `MinerNodeSig`(모두 `[]byte`)가 `rlp:"optional"`로 이어진다. `go-wbft`는 이 네 필드 뒤에 `WithdrawalsHash`, `BlobGasUsed`, `ExcessBlobGas`, `ParentBeaconRoot`를 붙인다. 업스트림에서 `BaseFee` 다음 자리인 `WithdrawalsHash`가 WEMIX(`go-wbft`)에서는 6번째 선택 필드가 된다(`BaseFee`, `Fees`, `Rewards`, `MinerNodeId`, `MinerNodeSig` 다음).
2. 해시. 규칙은 높이가 아니라 다음으로 정해진다.
   - `go-wemix`의 `Header.Hash()`는 프로세스 설정 `params.ConsensusMethod`가 PoW면 `HeaderLegacy`(WEMIX 필드가 없는 형태)를, 아니면 전체 헤더를 RLP 해시한다(`block.go:172-177`, `wemix/miner/miner.go:88`). 한 노드 안에서는 모든 높이에 같은 규칙이 쓰인다.
   - `go-wbft`의 `Header.Hash()`는 헤더마다 `Difficulty`가 `WBFTDefaultDifficulty`와 같으면 `WBFTFilteredHeader`(seal을 뺀 형태)를, 아니면 전체 헤더를 해시한다(`core/types/block.go:123-133`). `HeaderLegacy` 분기는 없다.
   - 따라서 체인별 프로필은 설정값(WEMIX 합의 방식) 또는 헤더 필드(WBFT difficulty)로 해시 규칙을 고른다. 이 선택은 `WithHeaderDecoder` 안에서 한다.
3. 훅이 해야 할 일. 현행 `decodeHeader`는 "21개 뒤의 접미 필드 최대 2개"를 가정한다. WEMIX는 필드가 중간에 끼므로 이 가정이 맞지 않는다. 그래서 `WithHeaderDecoder`가 접미 방식이 아니라 전체 헤더를 직접 읽고 위 규칙으로 해시를 계산해 `Block.Hash`를 채워야 한다.
   `WithHeaderDecoder`는 RLP 경로만 바꾼다. RPC JSON 블록(`DecodeBlock`, `evm.go:171`), `EncodeHeaderJSON`, 엉클 해시는 여전히 프로필의 헤더 해셔를 쓴다. Phase 4에서 이 경로들도 함께 설계해야 한다. `types.Header`에 WEMIX 필드가 없으므로 모델의 `Block`로 바로 옮기는 것이 이 훅의 존재 이유다.
4. 모델 확장. WEMIX 네 필드는 `model.Block`에 자리가 없다. `evm.header` 확장(`headerFieldsKey`)처럼 `wemix.header` 확장 키를 `model.NewExtKey`로 등록하고 `model.RegisterExtCodec`으로 코덱을 둬야 한다. 확장 키 추가는 저장 형식에 새 항목을 더하는 일이므로 Phase 4 설계 승인이 필요하다. 이 Phase에서는 만들지 않는다.
5. 검증 한계. 실제 `go-wemix` 블록이 없어서(HOLD) 위 레이아웃은 소스 읽기로만 확인했고, 합성 벡터는 Phase 4에서 `go-wemix` 소스로 인코딩해 만든다. 미확인: WEMIX 메인넷이 PoW 설정에서 다른 합의 방식으로 바뀐 시점과 그때의 해시 연속성.

---

### V2-P2-e: `b.Geth`/`b.GethReceipts` 소비자 제거

**확인한 사실**

- `pkg/feature/feature.go:39-49`가 `Block.Geth`(`*types.Block`)와 `GethReceipts`를 "아직 옮기지 않은 코드용 go-ethereum 뷰"로 둔다. `TxWithReceipt`는 `GethTx`, `GethReceipt`도 갖는다(`:190-196`, `pairTransactions` `:210-230`).
- 소비자(비테스트 코드 전수 `grep`):
  - `internal/features/token/transfers.go:98` `b.GethReceipts`의 로그를 `ReadTransfer(log *types.Log, ...)`(`:73`)에 넘긴다.
  - `x/stablenet/features/systemcontracts/systemcontracts.go:60` `b.GethReceipts`의 로그를 `ParseAndIndexLogs`에 넘긴다.
  - `x/stablenet/features/wbft/wbft.go:80` `consensus.ParseWBFTExtra(b.Geth.Header())`.
  - `internal/features/aa/aa.go:53` `p.ProcessSetCodeTransactionAt(ctx, t.GethTx, t.GethReceipt, ...)`, `:130-132` `fetch.UserOpBundle{Receipt: t.GethReceipt}`, `:154` `p.ProcessModuleEventsFromBlock(ctx, b.Geth, b.GethReceipts)`.
- `fetchedBlock`(`pkg/fetch/fetched.go:26-49`)는 매 블록 `gethconv.BlockToGeth`와 `ReceiptsToGeth`로 geth 뷰를 만든다. 이 뷰는 이벤트도 만든다. `pkg/fetch/index_block.go:99` `events.NewBlockEvent(fb.geth)`, `pkg/fetch/fetcher_events.go:42` `events.NewTransactionEvent(p.gethTx, ...)`, `:46` `fb.gethReceipts`. 그래서 기능 소비자를 모두 옮겨도 `fb.geth`와 변환은 남는다.
- `pkg/core/gethconv/gethconv.go:255-259` `TxToGeth`는 `Raw`가 있으면 `UnmarshalBinary`를 시도한다. go-ethereum v1.16.5는 `0x16`을 몰라 이 경로가 실패하고 다른 경로로 만든다. 그리고 `wbft.go:87-90`의 주석이 "go-ethereum 뷰는 해시를 이더리움 규칙으로 다시 계산한다. WBFT 블록은 체인이 보고한 해시로 식별한다(D16)"고 적는다. 즉 뷰가 손실이 있다는 것은 이미 알려져 있다.

**RED(특성화이며 실패하는 RED가 아니다)**: StableNet `0x16` 트랜잭션과 WBFT 헤더를 가진 블록에서 `Geth` 뷰의 해시가 모델 해시와 다르다는 것을 단언하는 테스트를 먼저 쓴다. 이 테스트는 현재 통과한다(결함을 재현한다). e1~e4가 끝나 소비자가 없어진 뒤에도 뷰는 남으므로(e5 보류) 테스트는 그대로 둔다. 검증서의 "b.Geth 제거 전 `0x16` 해시 드리프트 재현" 항목은 이렇게 충족한다.

**하위 작업**

- e1 `token.transfers`: `ReadTransfer`를 `*model.Log`로 바꾸거나 모델 로그를 받는 함수를 더한다(`ReadTransfer`의 공개 사용처는 `internal/features/token` 안과 테스트이므로 `grep`으로 확인한다. 미확인). `b.Receipts`의 `model.Log`(`Index`, `TxHash`, `BlockNumber` 보유)를 쓴다. 안전망: `internal/features/token` 테스트, `pkg/app/state_projection_test.go`와 골든 키 공간, `porttest`의 ERC-20/721 계약. 로그 순서와 `Index` 값이 같다는 동치 테스트를 새로 쓴다.
- e2 `systemcontracts`: `sc.SystemContractEventParser.ParseAndIndexLogs`가 `[]*types.Log`를 받는다. `gethconv.LogsToGeth`(`gethconv.go:140`)가 이미 있다. 파서의 입력 타입을 `[]*model.Log`로 바꾸는 쪽을 추천한다. 파서는 5,400줄 중 `x/stablenet/systemcontracts/codec.go:226-297`을 포함하므로 P0-5가 같은 파일을 만진다. P0-5가 같은 패키지의 `codec.go`를 고치므로 이 하위 작업은 P0-5 머지 뒤에 한다.
- e3 `wbft` 기능: `ParseWBFTExtra(header *types.Header)`를 `ParseWBFTExtraBytes(extra []byte)`로 하나 더 만들고 `b.Model.Extra`를 넘긴다. 기존 시그니처는 `independent.go`와 테스트가 쓰므로 유지한다. 안전망: `parser_test.go`, `features/wbft/*_test.go`.
- e4 `aa.*`: 가장 크다. `ProcessSetCodeTransactionAt`, `ProcessModuleEventsFromBlock`, `fetch.UserOpBundle.Receipt`가 geth 타입을 받는다(`pkg/fetch/setcode.go`, `pkg/fetch/userop.go`, `pkg/api`의 어댑터까지 영향이 있는지는 미확인). 이 프로세서의 입력을 모델 타입으로 바꾸려면 `internal/userop`과 `pkg/fetch` 두 곳의 디코더가 바뀐다. 위험이 높고 `aa.*`의 외부 동작(저장 키, 이벤트)을 `TestGolden*`와 `pkg/app/userop_entrypoints_test.go`로만 고정할 수 있다. 하위 작업 하나로 나눠 설계 검토를 거친 뒤 진행한다.
- e5 `fetchedBlock.geth` 제거: 이벤트 생성이 geth 타입에 묶여 있어(`events.NewBlockEvent(*types.Block)`) 이를 모델 기반으로 바꾸는 일은 `pkg/events`의 공개 API와 아웃박스에 저장되는 이벤트 인코딩(`events.MarshalEvent`, CLAUDE.md "Events are encoded with ...")에 닿는다. 아웃박스 바이트가 바뀌면 안 된다.

**결정 D6(사용자 확인 필요)**: e5를 이번 Phase에서 하는가. 추천은 "하지 않는다"이다. e1~e4까지 하면 기능 코드가 geth 뷰를 쓰지 않게 되고, 남은 변환은 이벤트용 한 곳이다. 이 변환은 Phase 6의 통합 WebSocket과 `pkg/stream` 정리와 함께 지우는 편이 안전하다. 반대로 지금 하면 매 블록 변환 비용(설계서가 지적)이 사라지지만 아웃박스 인코딩 동치를 증명해야 한다.

**GREEN(e1~e4 공통)**: 해당 소비자가 `b.Geth`/`b.GethReceipts`/`GethTx`/`GethReceipt`를 읽지 않는다(`grep` 0건). `TestGoldenKeyspace*`, `pkg/app` 전체, `porttest`가 수정 없이 통과한다.

**충돌**: e1은 `pkg/feature/feature.go`는 건드리지 않는다. e4와 e5가 `pkg/feature/feature.go`와 `pkg/fetch/fetched.go`를 만진다. P1-c가 `pkg/fetch`의 `processBlockMetadata`를 지우므로(`index_block.go:70`, `execution.go:113`) P1-c 뒤에 시작한다.

---

### V2-P2-f: `execwire/cowstore`

**확인한 사실**

| 파일 | `x/arc/nativestore` | `x/stablenet/executor/nodestore` | 차이 |
| --- | --- | --- | --- |
| `store.go` | 529줄 | 527줄 | `diff`로 약 292줄이 다르다 |
| `files.go` | 223줄 | 220줄 | 7줄 다르다 |
| `capacity_unix.go` | 44줄 | 42줄 | 12줄 다르다 |
| `ownership_unix.go` | 46줄 | 31줄 | 17줄 다르다(Arc만 `PrivateFile` 추가) |
| `inspection.go` | 12줄 | 12줄 | 미확인(같은 크기) |
| 합계 | 비테스트 파일 합계 약 1,620줄(설계서 1,622줄과 일치) | 비테스트 파일 합계 약 1,180줄(설계서 1,183줄과 일치) | |

- `x/arc/nativestore`는 비테스트 파일이 `backup.go`(421), `files.go`, `store.go`, `view.go`(209), `unmanaged_run.go`(81), `capacity_unix.go`, `ownership_unix.go`, `view_unix.go`, `exclusive.go`, `inspection.go` 등이다. `x/stablenet/executor/nodestore`는 `database.go`(336, go-ethereum `rawdb`/`pathdb`/`triedb`에 의존), `store.go`, `files.go` 등이다.
- 동일한 말단 코드(`files.go` 중 `copyTree`와 `readJSON`, `sealed`, `syncDir`, `sameDir`, `capacity_unix`의 `Statfs` 기반 여유 용량, `ownership_unix`의 `regular`)와 달리 `store.go`는 두 가지가 구조부터 다르다.
  - Arc는 마커 파일이 데이터 디렉터리의 부모에 있다(`.<base>.execution-retention`, `x/arc/nativestore/store.go:96`). StableNet은 데이터 디렉터리 안(`fenceName`, `nodestore/store.go:26,69`)에 있고 경로도 `<DataDir>/indexer-stablenet/chaindata`다.
  - Arc는 `Adapter`(`Lock`/`Prune`/`Verify`)와 `RunLeaseBinder`로 네이티브 라이브러리를 호출하고, StableNet은 go-ethereum `rawdb`를 직접 연다.
  - Arc는 보류 의도(`.execution-retention-pending`) 검사(`CheckStart` 안)와 공유 락 `LOCK_SH`/전용 락 `LOCK_EX`의 이원 리스(`takeRunLease`, `takeLease`)를 가지며 StableNet은 전용 락 하나다.
- 이 두 패키지는 보존·압축 영역(INV-6의 E3 lease/permit/GC 펜스, TTL 해제 금지)이다. 운영 GC 활성화는 HOLD다. 단 이번 작업은 코드 정리이며 GC를 켜지 않는다.
- execwire에는 이미 `retention`(`retention.go`, `artifact.go`, `backup.go`, `supervisor*.go`)과 `spool`이 있다. `cowstore`는 같은 모듈 안 형제 패키지가 된다.

**V2-P2-f1(추천 범위)**: 같은 코드만 옮긴다.

- 대상: `copyTree`(+소유자 보존 매개변수), `readJSON`/`sealed`, `syncDir`/`sameDir`, 여유 용량 검사(`CheckCapacity`의 `Statfs` 부분), `regular`/`PrivateFile`. 단 `ErrUnsafe`/`ErrPending`/`ErrCapacity`는 패키지별 오류 문구(`arc native store: ...` 대 `nodestore: ...`)가 달라 호출자가 구분할 수 있으므로 `cowstore`에 공통 센티넬을 두고 각 패키지가 `fmt.Errorf("%w")`로 감싸 문구를 유지하거나, 현행 센티넬을 각 패키지에 남긴다. 오류 문구를 바꾸는 쪽이면 테스트 기댓값이 바뀐다. 이 PR은 센티넬과 문구를 바꾸지 않는다.
- `x/sys/unix`는 execwire 모듈에 없으므로 `syscall`로 옮긴다(`Statfs`, `Flock`, `Open` 플래그 `O_NOFOLLOW` 등이 모두 `syscall`에 있다. darwin과 linux에서 `Statfs_t`의 필드 이름과 타입 차이가 있다. 구현 에이전트가 두 OS에서 빌드를 확인한다). 이것이 어렵다고 판단되면 멈추고 §7 D7과 같은 형태로 보고한다. execwire/go.mod에 `x/sys`를 더하는 일은 하지 않는다.
- 새 파일은 `execwire/cowstore/{copy.go, sealed.go, capacity_unix.go, capacity_other.go, regular_unix.go, regular_other.go, doc.go}`다. `execwire`는 이 패키지 목록이 `execwire/README.md`에 있는지 확인하고 갱신한다(미확인).
- 두 소비 패키지는 위 함수를 `cowstore.`로 호출하도록 바꾼다. 소유 테스트(`store_test.go`, `view_test.go`, `backup_test.go`, `native_test.go` 등)는 수정 없이 통과해야 한다.

**안전망**: `x/arc/nativestore`(`store_test.go`, `backup_test.go`, `binding_test.go`, `exclusive_test.go`, `view_test.go`)와 `x/stablenet/executor/nodestore`(`store_test.go`, `native_test.go`) 전체, `make test-execwire`, `make test-executor-stablenet`, `make test-chain CHAIN=arc`. 새 특성화: `copyTree`의 소유자 보존 여부를 두 값으로 호출해 결과 트리를 비교하는 테스트(현행 Arc `copyTreeWithOwner(..., false)`와 StableNet 동작이 같은지)를 소비 패키지 쪽에서 먼저 쓴다.

**GREEN**: 위 모든 테스트가 통과하고 `cowstore`에 대한 단위 테스트(두 소비자의 기존 `copyTree`/용량 테스트를 옮겨 와 재사용)가 통과한다. 두 소비 패키지의 말단 중복이 사라진다(`wc -l`로 줄어든 값을 `progress.md`에 기록).

**V2-P2-f2(권고: 이번 차수에 하지 않는다)**

- `store.go` 두 파일(529줄/527줄)을 `Layout`(마커·스테이지·백업 경로 계산)과 `DiskOps`(`openDisk`/`checkDisk`)로 통합하려면 `paths()`, `CheckStart`, `compact`, `Release`를 템플릿 메서드로 만들어야 한다. 차이가 292줄이고 둘 다 permit/fence/락 의미를 가지므로 통합 중 한 줄 실수가 소실이나 중복 해제로 이어진다.
- 결정 D7: 사용자가 이 위험을 받아들이는지 묻는다. 추천은 f1만 하고 f2는 "StableNet 보존 경로와 Arc 보존 경로의 의도적 차이를 설계서로 먼저 정리한 뒤" 다음 차수에 다시 판단하는 것이다. 반대로 지금 하면 약 500줄 중복이 사라진다.

---

### V2-P2-g: `execwire/nativecfg/stablenet.go` 이동

**확인한 사실**

- `execwire/nativecfg/stablenet.go`는 96줄이고 패키지 설명이 "StableNet executor file schema"다. 이 파일만 있다.
- 사용처는 `x/stablenet/executor/nodebackend/runtime.go:10`, `capacity.go:5`(실행기 모듈), `x/stablenet/preflight/product.go:8`, `product_test.go:13`(루트 모듈) 넷이다.
- 두 모듈이 모두 쓰므로(§2의 3) 설계서가 말한 "`x/stablenet`로 이동"은 그대로 할 수 없다. 루트 모듈의 `x/stablenet`로 옮기면 실행기 모듈이 루트 모듈(go-ethereum v1.16.5, 대량 의존)을 요구해야 하고 그것은 현 구조의 설계 목적(IPC 경계로 EVM 라이브러리를 격리)을 깬다.

**결정 D8(사용자 확인 필요)**

- 후보 1(추천): 지금은 옮기지 않는다. 대신 `coupling_test.go`에서 `execwire/nativecfg`를 "StableNet 전용으로 명시한 예외"로 목록에 올려 INV-7의 의도(체인 중립 `execwire`)와의 차이를 문서화한다. 위험이 없다. 단점: `execwire`에 StableNet 이름이 남는다.
- 후보 2: `x/stablenet/nativecfg`를 표준 라이브러리 전용의 새 모듈(`go.mod`)로 만들고 루트와 실행기가 모두 `replace`로 쓴다. 이름은 올바른 위치가 되지만 모듈이 하나 늘고 CI 단계(`ci.yml`의 모듈별 vet/lint, `Makefile`의 `test-executor-stablenet`)와 `go.sum`/`go.work` 처리가 늘어난다. 새 외부 패키지는 아니다.
- 후보 3: `x/stablenet/executor/nativecfg`로 옮기고(실행기 모듈), 루트의 `x/stablenet/preflight`가 필요한 필드만 자체 정의로 복제한다. 복제가 생긴다.
- 결정 전에는 이 하위 작업을 시작하지 않는다.

---

### V2-P2-h: 수정(fix)과 보류

이 구역의 항목은 리팩토링이 아니다. 항목마다 RED를 먼저 쓰고 PR을 따로 만든다.

**h1. EIP-2718 경계 `0x7f`**

- `pkg/chains/evm/binary.go:181`의 `if enc[0] < 0x7f`는 사용자 정의 바이너리 디코더 조회에서 타입 `0x7f`를 제외한다. EIP-2718의 타입 범위는 `0x00`~`0x7f`다. 영향은 타입 `0x7f`에 `WithBinaryTxDecoder`를 등록한 경우뿐이다.
- RED: `WithBinaryTxDecoder(0x7f, d)`를 등록한 프로필이 `0x7f` 접두 인코딩을 디코딩할 때 `d`가 호출된다는 테스트. 지금은 호출되지 않고 `ErrUnsupportedBinary`가 나서 실패한다.
- GREEN: `<=`로 고친다. 기존 `binary_test.go`가 통과한다.
- 관찰 가능한 변화는 `0x7f` 타입 하나뿐이고 골든에 그런 입력이 없다는 것을 `grep`으로 확인한다.

**h2. 보류(결정 D9): pre-Byzantium 영수증과 블롭 가스 가격**

- pre-Byzantium: `DeriveReceipts`는 `PostStateOrStatus`가 1바이트 `0x01`일 때만 성공으로 본다(`binary.go`의 `len(dec.PostStateOrStatus) == 1 && dec.PostStateOrStatus[0] == 1` 분기). 32바이트 상태 루트 영수증은 실패(`Status` 0)로 기록된다. `model.Receipt`에는 `PostState` 필드가 없다(`pkg/core/model/model.go:128` 부근에서 `Status`, `BlobGasPrice`만 확인). 고치려면 모델 필드와 저장 코덱(`codec.go`)을 추가해야 하므로 저장 형식 변경이다. Phase 3B 이후의 계약 변경으로 옮기는 것을 권고한다.
- 블롭 가스 가격: `pkg/core/model/model.go:133`이 "소스가 계산할 수 없으면 nil(era1: 미지원)"로 정의하고, `CLAUDE.md`가 era1 블롭 가스 가격을 의도적으로 비운다고 적는다(`binary.go:267-272`의 주석도 같다). 이를 채우는 일은 `WithBlobSchedule`(P2-d의 훅)에 포크별 스케줄을 공급하는 신규 기능이다. 체인별 스케줄 데이터와 소스 간 동치 증명이 필요하다. 이번 Phase 밖으로 옮긴다.
- 결정 D9: 두 항목을 Phase 3B 이후 별도 설계로 옮겨도 되는지 묻는다. 추천은 옮기는 것이다.
- D9 결과(후보 C, 축소판 h2): 비잔티움 이전 영수증은 `ErrPreByzantiumReceipt`로 멈춘다. 거부는 영수증 디코딩(`DecodeReceipts`, `DeriveReceipts`)에서 하므로 영수증 Status를 쓰지 않는 경로도 같은 높이에서 멈춘다. declared 모드가 era1을 읽는 경로(`internal/source/era/logs.go`의 `BlockWithReceipts`, `Headers`)와 `evmstate`, `evmblob` 공급자가 그렇다. 이 동작은 바꾸지 않았고 허용 여부는 사용자 판단이다. 대상 체인은 제네시스부터 비잔티움이라 영향이 없다. 센티널 주석(`pkg/chains/profile.go`)과 `docs/CHAIN_CUSTOMIZATION.md`에 적었다.

**이 Phase에서 하지 않는 설계서 항목**

- `pkg/execution/blob_supply.go`의 Cancun 전용 제한(Prague `requestsHash`, 6개 초과 블롭, Fulu `engine_getBlobsV2` 지원): 파일 `:32`가 "Cancun only is deliberate: other forks need their own audited contract"라고 적고 `:90`이 Cancun 시간 범위를 강제한다. 이 제한을 푸는 일은 감사된 새 계약이 필요한 기능이며 의도적인 보안 결정이다. 리팩토링이나 단순 수정이 아니다. 이번 Phase에서 제외하고 사용자 결정으로 올린다.
- `BytecodeSize` 수정(`internal/features/address/address.go:81`): 설계서 §2.3의 8번이며 P0-5 소유다. Phase 2에서 하지 않는다.

---

## 5. 하위 작업별 안전망 요약

| 하위 작업 | 기존 테스트로 고정 | 먼저 쓸 새 테스트 |
| --- | --- | --- |
| a | `x/stablenet` 테스트, `pkg/storage` 팬 델리게이션 테스트, `TestGoldenKeyspaceStableNet`, `make test-chain CHAIN=stablenet/arc` | 단일 등록 RED, 저장 레코드 바이트 골든, 확장 키 문자열 고정, `Invalid` 표 |
| b | `known_tokens_test.go`, `porttest`, `token_metadata_test.go` | 두 프로필이 같은 주소에 다른 정의를 두는 멀티체인 테스트 |
| c | `x/stablenet/consensus/*_test.go`, `features/wbft`, `live_vectors_test.go` | extra 4개 함수의 입력 표 골든, `go-wbft` 레이아웃 합성 벡터 |
| d | `pkg/chains/evm/*_test.go`, `pkg/source/rpc` | 훅 미지정 동치 테스트, 스파이 훅 호출 테스트 |
| e1~e4 | 기능 테스트, `TestGolden*`, `porttest` | `Geth` 뷰 해시 드리프트 특성화, 로그 순서·`Index` 동치 |
| f1 | 두 `*store` 패키지 전체 테스트, `make test-execwire`, `make test-executor-stablenet` | `copyTree` 소유자 보존 동치 |
| h1 | `binary_test.go` | `0x7f` 훅 호출 RED |

## 6. 발견한 문제(이 문서를 쓰며 확인한 사실)

- **유효 가스 가격 불일치(정정, 2026-12-18)**: 처음에는 `x/stablenet/anzeon.go`의 `BaseFee == nil` 분기(`GasFeeCap`)가 `go-stablenet`의 `min(tipCap, feeCap)`(`go-stablenet/core/types/tx_fee_delegation.go:133-141`)과 다르다고 적었다. 노드를 다시 읽으니 틀린 전제였다. Anzeon 영수증은 `baseFee == nil`이면 `GasPrice()`(= `GasFeeCap`)를 쓰고(`core/types/receipt.go:406-409`), `min` 규칙은 비 Anzeon 분기만 쓴다(`receipt.go:396-397`). 결정 D10은 `GasFeeCap` 규칙 유지로 끝났다.
- **`execwire/nativecfg` 이동 불가**: 두 모듈이 함께 쓴다(§2, D8).
- **`blob_supply` Cancun 제한은 의도된 보안 결정**(P2에서 제외).
- **`b.Geth` 제거의 실제 범위**: 기능 소비자 4곳 외에 이벤트 생성이 같은 뷰를 쓴다(D6).
- **`go-wbft` 레이아웃 검증 자료 없음**: 실제 블록이 없다. 합성 벡터뿐이다.
- **`x/stablenet/executor`는 별도 모듈**: capability를 쓸 수 없다. 실행기 쪽 WBFT 처리 중복은 없다고 확인했으나(`rlp.` 호출 전수), 실행기 모듈의 `x/stablenet/executor/wbft_test.go`가 무엇을 하는지는 읽지 않았다.

## 7. 병렬 실행 가능 여부와 충돌

**서로 겹치지 않는 묶음(같은 시점에 병렬 가능)**

- {P2-a: `x/stablenet/feedelegation.go`, `binary.go`, 새 `capabilities/feedelegation`} ∥ {P2-f1: `execwire/cowstore`, `x/arc/nativestore`, `nodestore`} ∥ {P2-d: `pkg/chains/evm`}.
- {P2-e1: `internal/features/token`} ∥ {P2-f1}.

**직렬이어야 하는 쌍**

- P2-a → P2-c: 둘 다 `x/stablenet/profile.go`의 옵션 목록을 바꾼다. 같은 패키지의 다른 파일이지만 프로필 파일은 하나다.
- P2-c → P2-e3: `consensus/parser.go`.
- P2-d → P2-h1: 같은 패키지 `pkg/chains/evm`.
- P2-e1~e4 → P2-e5: e5는 보류 권고.
- P2-b는 P3A와 직렬(또는 조율): `pkg/storage/postgres/assembly.go`.

**Phase 0과의 충돌**(설계서 §2.3 파일 목록 기준. `v2-p0-*/plan.md`는 이 문서를 쓰는 시점에 없었다)

| P0 작업 | 겹치는 P2 하위 작업 | 파일 |
| --- | --- | --- |
| P0-5 | P2-d, P2-h1 | `pkg/chains/evm/evm.go:157-295,307` |
| P0-5 | P2-e2 | `x/stablenet/systemcontracts/codec.go:226-297,467,587` |
| P0-5 | P2-c | `x/stablenet/consensus/store.go:99-112`(같은 패키지, 다른 파일) |
| P0-1 | 전체 | `TestSchemaSnapshot` 전체 모듈 스냅샷. P2는 스키마를 바꾸지 않으므로 스냅샷이 그대로여야 한다 |
| P0-2·3·4·6 | 없음 | P2는 API·검증기·동시성 파일을 만지지 않는다 |

**Phase 1과의 충돌**

- P1-c(`pkg/fetch` `processBlockMetadata`)와 P2-e4/e5(`pkg/fetch/fetched.go`): P1-c가 먼저다.
- P1-f(`coupling_test.go` 확장): P2가 `pkg/chains/capabilities`를 더하면 `chainNeutral` 규칙은 이미 `pkg/chains/` 접두 import를 금지한다. 규칙이 맞는지 확인하는 테스트 하나를 P2-a에 더한다. `chain_identifiers_test.go:56-62`는 `pkg/chains/<하위>/...` 디렉터리를 건너뛰므로 capability는 식별자 집계에서 자동 제외된다.
- P1-g(`pkg/app` 분해): P2가 `pkg/app` 테스트를 수정하지 않도록(별칭 유지) 설계했으므로 충돌이 없다.

**Phase 3A와의 충돌**

- P2-b: `pkg/storage/postgres/assembly.go:36`, `pkg/storage/pebble_helpers.go:18`.
- P2-a, P2-c가 `x/stablenet` 별칭을 유지하므로 `pkg/storage/postgres/exec_consensus_test.go`, `pkg/storage/pebble_model_test.go`, `pkg/storage/fee_delegation_paths_test.go`는 수정이 없다. 그러나 P3A가 이 테스트들을 옮기거나 고치면 별칭 이름(`stablenet.FeeDelegation*`)에 의존하게 되므로 P3A 문서에서 이 이름을 바꾸지 않도록 알려야 한다.

## 8. 결정 대기 요약

- **D5**: KnownToken 격리 키와 저장소 연결 방식(P2-b). 추천은 프로필 ID 키와 주입이다.
- **D6**: `fetchedBlock.geth` 제거(P2-e5)를 이번 차수에 하는가. 추천은 하지 않는다.
- **D7**: `store.go` 통합(P2-f2)을 하는가. 추천은 하지 않는다.
- **D8**: `nativecfg` 이동 방식(P2-g). 추천은 이동하지 않고 예외로 문서화한다.
- **D9**: pre-Byzantium 영수증과 블롭 가스 가격을 Phase 3B 이후로 옮기는가. 추천은 옮긴다.
- **D10**: StableNet 유효 가스 가격 `BaseFee == nil` 규칙의 불일치를 어떻게 하는가. (결정됨, 2026-12-18: `GasFeeCap` 규칙 유지. README 사용자 결정 기록 참고.)
- 이 Phase에서 제외한 설계서 항목: `blob_supply` Prague/Fulu, `BytecodeSize`(P0-5), 와이어 형식이 다른 `0x16`의 프로필 범위 이관.

## 9. 완료 정의

- 하위 작업마다 `progress.md`에 브랜치, 커밋, 실행한 명령과 결과를 적는다.
- 하위 작업마다 `review.md`가 이 문서 대비 누락과 오구현을 확인하고, `validation.md`가 검증서 §3 Phase 2 행의 기준(`TestGoldenKeyspaceStableNet`, `make test-ci-short`, `make test-chain CHAIN=stablenet`, `make test-chain CHAIN=arc`, `make test-examples`, `coupling_test.go` 확장판)을 실행한 결과와 증거를 적는다.
- 검증하지 않은 범위(`go-wbft`/`go-wemix` 실제 블록, 실제 노드, 운영 GC)는 `validation.md`에 "검증하지 않음"으로 남긴다.
