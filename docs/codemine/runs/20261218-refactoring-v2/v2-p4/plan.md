# V2-P4: 전파 우선 P2P(`pkg/syncnet`), Go CL 어댑터, `x/wbft`, `x/wemix`

기준 main `1d6f8eed13d2`. 문서 브랜치 `docs/v2-implementation-specs`. 상태는 SPEC이다.
이번 차수에는 구현하지 않는다. 사용자가 이 문서를 검토한 뒤 다음 차수에 구현한다.
상위 정본은 [설계서](../../../../analysis/refactoring-v2-design.md) §2.1, §5.1, §5.2, §6, §7 Phase 4와
[검증서](../../../../analysis/refactoring-v2-verification.md) §3 Phase 4 행, §4.1, §4.2다.
이 문서가 설계서와 다르면 §2의 정정 목록이 우선한다. 체크 항목은 [checklist.md](checklist.md)에 있다.

**재확인.** 작성 기준은 main `1d6f8ee`다. 2026-12-22에 main `9b0b1223`에서 사실을 다시 확인해 낡은 문장을 고쳤다. 설계, 열린 질문, 추천은 바꾸지 않았다. 줄 번호는 구현 전에 다시 확인한다. 다시 확인한 것은 이 저장소의 사실이다. §1의 세 체인 저장소 사실은 다시 확인하지 않았다.

## 0. 선행 조건과 범위

- 선행: Phase 2(capability, 멀티체인 격리, 끝남)와 Phase 3B(PostgreSQL 정규화, 네임스페이스 마이그레이션, 구현 전). Phase 2는 `wemixheader`와 `consensuslayer` 패키지를 만들지 않았다(§6.1).
- 범위 안: `pkg/syncnet`, Go CL 어댑터, `x/wbft`, `x/wemix`, 두 실행기 모듈, `x/stablenet` P2P 피드 모듈.
- 범위 밖: 실제 노드·피어 접속, 배포, 운영 GC, 성능 측정(OPS-02, OPS-05, PERF-01 HOLD).
  모든 테스트는 루프백 모의 피어와 오프라인 픽스처만 쓴다.
- 지킬 계약: INV-1(pool4, part2, API 예약 1, writer 7개), INV-2(RPC5), INV-3(EVM 2회),
  INV-4(final NEW canonical, generation fence, COMMIT, exact ACK), INV-5(단일 writer), INV-6, INV-7, INV-8.
- 성능 수치(전파 후 커밋 p99 50ms 등)는 목표치다. 머지 게이트로 쓰지 않는다.

이 단계의 구현은 새 기능이다. 리팩토링 PR과 기능 PR을 섞지 않는다(Two Hats).
`ethpeer`를 `syncnet`으로 옮기는 PR(V2-P4-03)은 행위를 바꾸지 않는다.

---

## 1. 확인한 사실

근거 표기는 `W`=go-wemix `d49aebda8`, `B`=go-wbft `65663d65f`, `S`=go-stablenet `996e7901b`다.
세 저장소의 커밋은 `git -C <repo> rev-parse --short HEAD`로 확인했다. 경로는 각 저장소 루트 기준이다.
세 저장소를 읽기만 했고 수정하지 않았다. 아래는 모두 코드에서 직접 읽은 사실이다.

### 1.1 P2P 프로토콜

| 항목 | W | B | S |
| --- | --- | --- | --- |
| 모듈 경로 | `github.com/ethereum/go-ethereum` (`go.mod:1`) | 같음 | 같음 |
| `go` 지시자 | 1.19 | 1.23.0 | 1.23.0 |
| 프로토콜 이름 | `"mir"` (`eth/protocols/eth/protocol.go:41`), 별칭 `"eth"` (`:42`) | `"eth"` (`:38`) | `"eth"` (`:38`) |
| 버전 | 68, 66, 65 (`:44`) | 68 (`:42`) | 68 (`:42`) |
| 메시지 코드 수 | v65/66은 23, v68은 17 (`:48`) | 17 (`:46`) | 17 (`:46`) |
| 메시지 상한 | 15 MiB (`:57`) | 15 MiB (`:60`) | 15 MiB (`:60`) |
| 상한 검사 위치 | `eth/protocols/eth/handler.go:254-256` | `handler.go:192`, `handshake.go:91` | B와 같은 구조 |
| 클라이언트 식별자 | `gwemix` (`cmd/gwemix/main.go:57`) | `gwemix` (`cmd/gwemix/main.go:52`) | `gstable` (`cmd/gstable/main.go:52`) |
| 버전 문자열 | 0.11.0-stable | 1.1.0-alpha | 1.1.0-stable |

- RLPx 프레임 상한은 `maxUint24 = 16,777,215`다(B `p2p/rlpx/buffer.go:105`, 검사 `rlpx.go:153`). 즉 16 MiB보다 1바이트 작다.
- W의 v68 협상 규칙: `Match`가 `"mir"`와 `"eth"` 둘 다 v68로 받는다. 광고 이름은 `RepresentativeName`이 `"eth"`를 돌려준다
  (`eth/protocols/eth/handler.go:104-135`, `p2p/protocol.go:69-77`, `p2p/peer.go:373-400`).
  따라서 `"mir"` 이름은 v65와 v66에만 실제로 쓰인다.
- W의 `0x11`~`0x16`(`GetPendingTxs`, `StatusEx`, etcd 멤버 등)은 코드 수가 23인 v65/66에만 있다(`protocol.go:60-110`, `:48`).
  v68은 17이라 이 메시지가 없다.
- 상태 메시지는 세 저장소 모두 `{ProtocolVersion, NetworkID, TD, Head, Genesis, ForkID}`다(W `protocol.go:106-113`, B `:99-106`).
- 재사용할 메시지 코드: `NewBlockHashes=0x01`, `NewBlock=0x07`, `GetReceipts=0x0f` (W `:62-71`, B `:67-77`).
- `NewBlock`의 TD는 100비트 이하여야 한다(B `protocol.go:208-217`). 같은 검사를 복제한다.
- 응답 크기: 서버는 연성 한도 2 MiB, 응답당 최대 1024개를 낸다(B `handler.go:35-51`).
  단일 블록의 영수증은 한도를 넘어 한 블록 단위로 나간다. 105M 가스에서 최악은 약 14.5 MiB다(W `protocol.go:50-57`, B `:48-60`의 주석).
- 포크 ID는 `ChainConfig`의 `*Block`·`*Time` 필드를 리플렉션으로 모아 계산한다. 정렬, 중복 제거, 0 제외 규칙은 EIP-2124와 같다
  (W `core/forkid/forkid.go:215-255`, B/S `forkid.go:242-290`).
  W는 `Next`가 달라도 경고만 하고 필터로 거부한다(`eth/protocols/eth/handshake.go:106-110`).

### 1.2 헤더와 해시

| 항목 | W | B | S |
| --- | --- | --- | --- |
| 헤더 필드 | 표준 15 + `BaseFee` + `Fees`, `Rewards`, `MinerNodeId`, `MinerNodeSig` (`core/types/block.go:72-96`) | W의 필드 + `WithdrawalsHash`, `BlobGasUsed`, `ExcessBlobGas`, `ParentBeaconRoot` (`block.go:67-103`) | 표준 15 + `BaseFee` + Cancun 4개 (`block.go:67-97`) |
| `RequestsHash` | 없음 | 없음 | 없음 |
| 해시 | `Header.Hash()`가 `params.ConsensusMethod == PoW`일 때만 WEMIX 4필드를 뺀 `HeaderLegacy`를 해시한다 (`block.go:172-177`, `wemix/miner/miner.go:88-90`). 기본값은 PoA다 (`cmd/utils/flags.go:1987-1992`) | 난이도가 1이면 `WBFTFilteredHeader`(봉인과 라운드 제거)를 해시한다. 필터가 nil이면 전체를 해시한다 (`block.go:122-133`, `core/types/istanbul.go:257-282`) | B와 같다 (`block.go:120-132`) |
| WBFT `Extra` | 해당 없음 | 9요소: `Vanity, RandaoReveal, PrevRound, PrevPreparedSeal, PrevCommittedSeal, Round, PreparedSeal, CommittedSeal, EpochInfo`. `EpochInfo={Stakers, Validators, BLSPublicKeys, Stabilizing}` (`core/types/istanbul.go:81-103`) | 10요소: B와 같고 `CommittedSeal` 뒤에 `GasTip`. `EpochInfo={Candidates, Validators, BLSPublicKeys}` (`core/types/istanbul.go:81-103`) |
| 봉인 검증 | `MinerNodeSig`는 거버넌스 상태로 검증한다 (`consensus/ethash/consensus.go:335`) | 준비 봉인과 커밋 봉인 둘 다 BLS로 검증한다 (아래) | B와 같다. `verifyAggregatedSeal`과 `PrepareSeal`을 diff로 비교했고 같았다 |

- B와 S의 BLS 봉인 검증(`consensus/wbft/engine/engine.go:394-440`, `:1358-1388`):
  봉인자 수가 `QuorumSize() = ceil(N - (N-1)/3)` 이상이어야 한다(`consensus/wbft/validator/default.go:222-229`).
  서명 대상은 `keccak256(WBFTHashWithRoundNumber(round) || sealType)`다(`consensus/wbft/core/core.go:464-468`).
  봉인자 공개키를 집계해 `signature.Verify`로 검증한다. DST는 `BLS_SIG_BLS12381G2_XMD:SHA-256_SSWU_RO_POP_`다(`crypto/bls/blst/signature.go:22`).
- 이 저장소에는 StableNet용 독립 검증이 이미 있다. `x/stablenet/consensus/independent.go`의 `verifyIndependentSeal`은
  `blst`로 FastAggregateVerify를 하고 정족수 `(2N+3)/3`을 쓴다. 이 값은 `ceil(N-(N-1)/3)`과 같다(N=3,4,5,6으로 확인).
  `Extra`가 10요소가 아니면 거부한다(`capabilities/wbft`의 `FilteredExtraForRound`를 `StableNet` 레이아웃으로 호출한다). 등록 지점은 `pkg/chains/consensus.go`의 `RegisterConsensus`다.

### 1.3 WBFT 전환과 체인 정체성

- B의 WEMIX 메인넷/테스트넷 설정은 ChainID 1111/1112다(`params/config.go:46-48`, `:140-142`). W와 같은 체인이다.
- W는 `ProvisionalWBFTBlock`에서 멈추고 B가 이어받는다(W `params/config.go:422-425`, `IsProvisionalWBFT`는 `:646-649`).
  B는 같은 전환을 `DalgonaBlock`으로 부른다. 메인넷 값은 `1_000_000_000` 자리표시자다(B `params/config.go:72`, `:159`).
- B는 전환 전후 합의 엔진을 `DalgonaConsensus`로 나눈다(`consensus/wemix/consensus.go:76-88`).
- 전환 전 WPoA의 난이도는 `FixedDifficulty` 기본값 1이다(W `params/protocol_params.go:191-192`, B `consensus/wpoa/consensus.go:353-354`).
  WBFT 난이도 상수도 1이다(`core/types/istanbul.go:39`). 난이도로는 두 시대를 구분할 수 없다.
- 클라이언트 식별자가 둘 다 `gwemix`다. `web3_clientVersion`만으로는 W와 B를 구분하지 못한다.

### 1.4 전파 동작

- 세 저장소의 `BroadcastBlock`은 `merger.PoSFinalized()`가 참이거나 PoS 헤더면 전파하지 않는다(B `eth/handler.go:602-613`).
  B에서 `FinalizePoS`는 Engine API(`eth/catalyst/api.go:344`)에서만 호출된다. CL이 없는 WBFT 체인은 이 값이 참이 되지 않아 전파 코드가 켜져 있다고 읽는다. 실제 전파는 관찰하지 못했다(HOLD).
- 전파 대상 수: `propagate=true`는 블록을 모르는 피어 중 `int(sqrt(n))`명에게 `NewBlock`을 보낸다(`handler.go:628`).
  나머지는 `propagate=false`일 때 `NewBlockHashes`를 받는다(`:636-641`). 호출은 `:703-704`다.
  따라서 인덱서가 `NewBlock`을 받지 못하고 해시 공지만 받을 수 있다. 두 경로를 모두 구현해야 한다.
- 채굴 블록 이벤트는 `miner/worker.go:853`에서 낸다. 비검증자 노드의 재전파 여부는 확인 안 됨.

### 1.5 확인하지 못한 것

- 작성 때는 업스트림 go-ethereum v1.16.5 소스가 로컬 모듈 캐시에 없었다. `9b0b1223` 재확인 때는 있다. `core/forkid`가 있고 `eth/protocols/eth`에 `ETH69`와 `BlockRangeUpdate`가 나온다. 내용은 아직 읽지 않았으므로 `eth/69`와 `core/forkid` API는 확인 안 됨.
  세 대상 저장소에는 `ETH69`와 `BlockRangeUpdate`가 없음을 grep으로 확인했다.
- Go CL(Prysm 등) 소스와 Beacon API 사양은 로컬에 없다. §5의 CL 항목은 공개 사양을 기억한 것이다.
  구현 전에 사양 릴리스 태그를 고정하고 값을 다시 읽어야 한다.
- 실제 피어의 `NewBlock`/`NewBlockHashes` 송신 빈도와 시점은 관찰하지 못했다(OPS-05 HOLD).

---

## 2. 설계서 정정 목록

| # | 설계서 | 읽은 결과 | 조치 |
| --- | --- | --- | --- |
| C1 | §2.1, §5.1: `"mir"` v65/66/68, 별칭 `"eth"` | `"mir"`는 v65/66 이름이다. v68은 노드가 `"eth"`로 광고하고 `"mir"`와 `"eth"`를 모두 받는다(§1.1) | 로컬은 `"eth"/68`을 광고하면 W와 맞는다. `"mir"/66`, `"mir"/65`는 선택 작업(V2-P4-13)으로 분리한다 |
| C2 | §2.1: W 해시는 표준 RLP Keccak256 | PoW 모드에서만 WEMIX 4필드를 뺀다. 기본 PoA에서는 4필드를 포함한 전체 RLP를 해시한다(§1.2) | 사실 기반 의견: 인덱서는 W 계열 비WBFT 헤더를 "와이어 RLP의 keccak256"으로 해시하면 두 경우를 모두 맞춘다. PoW 시대 헤더는 4필드가 와이어에 없기 때문이다. 골든으로 검증한다 |
| C3 | §5.2: WBFT `Extra` 코덱을 "Anzeon `gasTip` 유무"로 매개변수화 | B는 9요소이고 `EpochInfo`에 `Stabilizing`이 있다. S는 10요소이고 `Candidates`를 쓴다(§1.2) | `capabilities/wbft` 레이아웃 매개변수에 요소 수, `EpochInfo` 모양, 봉인 위치를 모두 넣는다. 레이아웃 분리는 `pkg/chains/capabilities/wbft`에 있다(`Standard` 9요소, `StableNet` 10요소). `x/stablenet`은 `StableNet`만 쓰므로 B 헤더에 필터 해시를 적용하지 않는다. `Standard`는 합성 벡터로만 검증됐고 `EpochInfo` 타입은 `StableNet` 모양만 있다(`capabilities/wbft/doc.go`) |
| C4 | §2.1, §5.2: "WPoA→WBFT 하이브리드 해시" | 난이도 1이 두 시대에 같아서 난이도로 분기할 수 없다. B의 `Header.Hash()`는 `Extra` 디코딩 실패에 기대어 WPoA를 우회한다(§1.3) | `HybridHeaderHasher`는 `DalgonaBlock` 높이로 분기한다. `Extra` 디코딩 성공 여부로 분기하지 않는다 |
| C5 | §5.1: "WBFT는 2/3+ BLS 집계 서명" | 정족수는 `ceil(N-(N-1)/3)`이고 준비 봉인과 커밋 봉인 둘 다 검증한다. 서명 대상은 라운드가 들어간 필터 해시다(§1.2) | 정확한 식으로 고정한다. 이미 있는 `chains.ConsensusVerifier`(`independent.go`)를 재사용한다 |
| C6 | §5.1: 서명 검증을 전파 블록 후보 조건에 넣음 | W와 B의 WPoA 구간 `MinerNodeSig`는 거버넌스 상태가 있어야 검증된다. 헤더만으로는 검증하지 못한다(§1.2) | 이 구간의 후보 조건은 앵커, 부모 해시 사슬, 해시, 본문·영수증 commitment다. 생산자 서명은 INV-4의 fresh canonical 단계가 보장한다 |
| C7 | §2.1: go-ethereum은 `NewBlock` + CL SSE | 읽은 세 저장소는 `PoSFinalized`면 전파를 끈다(§1.4). 업스트림은 확인 안 됨 | 사실 기반 의견: 병합 이후 이더리움은 EL 전파를 기대하지 않는다. 머리 발견은 CL SSE `head`로 하고 EL은 배치 조회로 채운다 |
| C8 | §5.1, §4.1: "15 MiB 프레임 정상 처리" | 데이터셋 하나가 8 MiB를 넘으면 12곳 이상에서 거부된다(§3.3). 영수증 응답은 최대 약 14.5 MiB다 | 전송 상한만 올리면 부족하다. 결정이 필요하다(열린 질문 Q3) |
| C9 | §5.1: "검증 전 바이트는 `window`에 넣지 않는다(현행 정책 유지)" | 현행은 반대다. `ethpeer.fetch`는 헤더 높이와 keccak만 보고 세 데이터셋을 넘긴다. 본문과 영수증 commitment는 `window.Append` 뒤 `Assemble`에서 검증한다(`peer.go:435-449`, `capture/pipeline.go:108`, `:204`) | 정책 유지가 아니라 새 동작이다. `syncnet`에 append 전 게이트를 만든다(V2-P4-09) |
| C10 | §5.1: 포크 필터는 표준 `forkid.Filter` | 세 체인의 포크 ID는 체인 고유 `ChainConfig` 필드(Pangyo, Applepie, Brioche, Croissant, Dalgona, Boho, ProvisionalWBFT)를 포함한다(§1.1). 업스트림 `forkid.NewFilter`는 업스트림 `*params.ChainConfig`를 받아 쓸 수 없다 | 저장소 안에 EIP-2124를 구현하고 체인 모듈이 `ForkSchedule`(블록 목록, 시간 목록, 제네시스 시간)을 주입한다 |
| C11 | §5.1: 버전 `[69, 68, 66, 65]` | 대상 체인 중 69는 없다. W는 68, 66, 65, B와 S는 68뿐이다(§1.1) | 69는 범용 go-ethereum 프로필 전용이고 선택 작업이다. 업스트림 소스가 없어 확인 안 됨 |
| C12 | §5.1: `HeaderHasher`를 새로 주입 | 이미 `chains.HeaderCodec.DecodeHeaderRLP`가 있다(`pkg/chains/profile.go:52-58`). 다만 `evm.Profile`의 기본 디코더는 업스트림 `types.Header`의 위치 필드를 가정해 W와 B 헤더를 읽지 못한다(`pkg/chains/evm/header.go`의 `decodeHeader`) | 새 인터페이스를 만들지 않는다. `WithHeaderDecoder` 훅은 Phase 2에서 생겼다(`pkg/chains/evm/hooks.go`). `wemixheader` capability는 Phase 2에서 설계만 했고 코드가 없다. 둘이 필수 선행이다 |
| C13 | §7 Phase 4: `x/wbft`, `x/wemix`를 "코어 수정 0줄"로 추가 | 코어 쪽 수정이 필요하다. `cmd/indexer/main.go`의 `otherProducts`, `main_test`, `pkg/chains/testdata/chain-identifiers.txt`, `Makefile`의 executor 타깃, CI 모듈 루프(`.github/workflows/ci.yml:61`, `:83`, `:158`), 피드 설정 스키마 | 필요한 코어 수정 목록을 §6.5에 고정한다. "0줄"은 체인 고유 분기가 없다는 뜻으로 고쳐 읽는다 |
| C14 | §2.1: `x/wemix`와 `x/wbft`를 서로 다른 체인처럼 기술 | 같은 체인(1111/1112)의 두 클라이언트 시대다. 식별자도 같다(§1.3) | 프로필 구조를 사용자가 정해야 한다(열린 질문 Q1) |

---

## 3. 현행 코드와의 관계

### 3.1 `pkg/chainfeed/ethpeer`

- `ethpeer.Client`는 `chainfeed.Adapter`다. RLPx 서버 하나를 소유하고 정적 피어 목록만 쓴다(`NoDiscovery`, `peer.go:163`).
- 요청은 피어당 1건이다(`connection.token`, 용량 1). 피어는 맵 순회로 아무거나 고른다(`peer.go:358`).
- 전파 메시지 `1, 2, 7, 8`은 버린다(`peer.go:276-281`). 상태 검사는 `Fork`가 정확히 같아야 한다(`:208`).
- 메시지 상한은 10 MiB다(`:32`, `:241`). 헤더 해시는 `keccak256`으로 고정이다(`:391`, `:429`).
- `subscribed` 래치는 한 번 켜지면 꺼지지 않는다(`:117`, `:476`). `capture.PipelineTasks`는 receive가 끝나면
  어댑터 전체를 닫는다(`capture/pipeline.go:61-63`). 그래서 재개마다 `p2p.Server`를 다시 띄워야 한다.
- 이 어댑터는 서버 역할도 한다. `ObserveCaptured`로 facts에 커밋된 참조만 `serve`로 내준다(`peer.go:583-740`).
  미검증 원본은 내주지 않는다. 이 성질을 유지한다.
- 사용처는 `x/arc/feed`, `x/arc/ingress/round.go`, Arc 수락 테스트다. Arc 동작(10 MiB, 정확한 포크 일치, v68)은 바뀌면 안 된다.

### 3.2 `pkg/window`, `pkg/capture`

- 흐름은 `adapter.Subscribe` → `raw.AppendWait` → `assembler.Assemble` → `facts.Commit`이다(`capture/pipeline.go:80-230`).
  `window`는 높이당 해시가 하나일 때만 `Candidate`를 내준다. 가용성 힌트일 뿐 정본 판정이 아니다(`window/candidate.go:10-14`).
- `window` GC는 `Finalized.Number`와 `WithDeletePermit` 펜스로 막혀 있다(`window/gc.go`, `capture/gc.go`).
  이 단계는 GC 규칙을 바꾸지 않는다. 수집 속도가 올라 쿼터가 차면 `AppendWait`가 기다린다. `syncnet`은 요청을 멈추고 기다린다.
  바이트를 버리거나 쿼터를 넘겨 쓰지 않는다.
- 단일 writer와 최종 canonical 확인은 그대로다. 전파가 빨라져도 공개는 INV-4 뒤에만 일어난다.
- 최종 canonical 확인은 공유 RPC 풀을 쓴다. P2P는 HTTP가 아니라 RPC5에 들지 않는다.
  그래서 따라잡기 속도는 P2P 수집이 아니라 이 확인의 RPC5 상한이 정한다. 측정은 하지 않았다(PERF-01).

### 3.3 8 MiB 데이터셋 상한

데이터셋 바이트에 8 MiB를 걸어 둔 곳이다(모두 확인함).

`capture/store.go:329`, `capture/pipeline.go:48,56`, `capture/projection_read.go:101,112`, `capture/objects.go:203`,
`capture/rows.go:87`, `chainfeed/evmdata/data.go:130,200,245`, `evmdata/captured.go:68`,
`chainfeed/ethpeer/peer.go:473,487,493`, `chainfeed/evmblob/supplier.go:102`, `evmtrace/supplier.go:94`,
`evmstate/supplier.go:74`, `x/arc/ingress/config.go:31`, `x/arc/ingress/runtime.go:63`.

`window`는 최대 64 MiB까지 허용한다(`window/options.go:98`). 이 상한을 올리는 일은 캡처 행과 저장 형식을 건드리므로 계약 변경이다.
이 문서의 기본 설계는 **전송 상한은 15 MiB로 올리고, 데이터셋이 8 MiB를 넘으면 `ErrDatasetTooLarge`로 명시적으로 실패**시키는 것이다.
실패는 피어 감점이 아니다. 조용히 자르지 않는다. 상한을 올릴지는 Q3에서 결정한다.

---

## 4. `pkg/syncnet` 설계

### 4.1 패키지 구조

| 패키지 | 책임 | 순수 여부 |
| --- | --- | --- |
| `pkg/syncnet` | `Engine`(수명이 긴 서버와 피어 집합), `Session`(`chainfeed.Adapter` 구현), 설정 검증 | 아님 |
| `pkg/syncnet/wire` | 버전별 메시지 타입, 경계가 있는 디코드, 크기 상수, 프로토콜 오류 | 순수 |
| `pkg/syncnet/forkid` | EIP-2124 ID 계산과 필터. 입력은 `ForkSchedule` | 순수 |
| `pkg/syncnet/peerbook` | 피어 점수, 금지, 구간 가용성, 선택 | 순수(시계 주입) |
| `pkg/syncnet/gate` | append 전 검증: 앵커, 부모 사슬, 후보 트리, commitment 검사 | 순수 |
| `pkg/syncnet/synctest` | 루프백 모의 피어(테스트 전용 공개 패키지, `featuretest`와 같은 방식) | 테스트 |

- `pkg/syncnet`과 하위 패키지는 `x/<chain>`과 체인 식별자를 import하지 않는다(INV-7, `TestChainIdentifierLimits`).
  테스트에도 체인 이름 문자열을 쓰지 않는다. 체인 값은 모두 주입한다.
- `pkg/testchain/eth_peer.go`의 `EthPeerServer`는 `synctest`로 확장한다(`NewBlock` 송신, 이름·버전 선택, 큰 프레임, 지연·실패 주입).

### 4.2 `ProtocolProfile`

```go
// 의사 코드. 필드와 검증 규칙을 고정하는 용도다.
type ProtocolProfile struct {
    Offers         []Offer          // {Name, Version, Length}. 광고 순서가 선호 순서다
    MaxMessageBytes int             // 기본 10 MiB, 상한 16 MiB-1 미만(RLPx 프레임)
    ForkSchedule   forkid.Schedule  // 체인 모듈이 소유
    ForkPolicy     ForkPolicy       // Exact(Arc 현행) | EIP2124
    HeaderCodec    chains.HeaderCodec
    Verifier       chains.ConsensusVerifier // 선택. nil이면 서명 검증 없음
}
```

- 값 검증은 `NewEngine`에서 한 번 한다(fail-fast). `MaxMessageBytes`는 `1 <= x < 16 MiB - 1`이어야 한다.
  15 MiB는 `15 << 20`이다. 상수는 `wire.DefaultMaxMessage`, `wire.WideMaxMessage`로 둔다.
- 프로필 값은 체인 모듈이 소유한다. 운영 설정 파일이 상한을 올릴 수 없다. 설정은 값을 고르지 않고 프로필 이름만 고른다.
- Arc 프로필은 `Offers=[{eth,68,17}]`, 10 MiB, `ForkPolicy=Exact`로 현행과 같다.
- 프로필 예: W 계열은 `[{eth,68,17}]`로 시작한다(C1). B와 S는 `[{eth,68,17}]`, 15 MiB다.

### 4.3 와이어 계층(`wire`)

- 읽기 전에 `msg.Size`를 `MaxMessageBytes`와 비교한다(`msg.Size > max`이면 `ErrMessageTooLarge`). 할당은 그 뒤다.
- 15 MiB 이하는 받는다. `15 MiB + 1`은 `ErrProtocol`이다. 16 MiB 이상은 RLPx 계층이 먼저 끊는다.
- 디코드는 항목 수 상한을 둔다(`evmdata.Items` 재사용). `NewBlockHashes` 길이는 상수 `MaxAnnouncements`(256)로 제한한다.
- 요청 ID는 피어마다 `map[id]*pending`으로 관리한다. 모르는 ID의 응답은 `ErrProtocol`이다(현행 동작 유지).
  피어당 동시 요청 수는 `MaxInflightPerPeer`(기본 4, 상한 8)다. 토큰은 채널 세마포어로 센다.
- 서버로 응답할 때도 `MaxMessageBytes`를 넘기지 않는다. 항목을 줄이고 `softResponseLimit`(2 MiB) 규칙을 따른다.

### 4.4 포크 필터(`forkid`)

- `Schedule{Genesis common.Hash, GenesisTime uint64, Blocks []uint64, Times []uint64}`. 정렬, 중복 제거, 0 제외, 제네시스 이전 시간 제외는
  체인 구현과 같은 규칙이다(§1.1).
- `ID(head, time)`과 `Filter(remote)`를 구현한다. 오류는 `ErrRemoteStale`, `ErrLocalIncompatibleOrStale` 두 값을 쓴다.
- `ForkPolicy=Exact`는 현행 의미(정확히 같아야 함)를 유지한다. Arc는 이 정책이다.
- 차등 검증: 업스트림 `core/forkid`를 테스트에서만 import해 메인넷, Sepolia, Holesky 설정으로 같은 ID가 나오는지 본다.
  업스트림 API를 아직 읽지 않았으므로 이 항목은 구현 때 가능 여부를 먼저 확인한다(확인 안 됨).
- 체인 고유 포크 목록(Pangyo 등)은 체인 모듈이 `ForkSchedule`로 준다. 값은 §7.2의 골든에서 가져온다.
  자리표시자 포크(`1_000_000_000`)도 `Next`에 들어가므로 일정에 포함한다. 클라이언트 버전이 다르면 일정이 달라지므로
  일정은 "감사한 클라이언트 커밋"에 묶어 둔다.

### 4.5 전파 수신과 신뢰 경로

전파는 블록을 더 빨리 발견하는 운반 최적화다. canonical 권한을 주지 않는다(설계서 §5.1).

1. **앵커가 먼저다.** `NewEngine`은 인증된 앵커(체크포인트 블록, 제네시스, 허용 피어 목록, 포크 정책)를 필수로 받는다.
   없으면 생성에 실패한다. 앵커보다 낮거나 같은 높이는 무시한다.
2. **후보 트리.** 검증된 팁과 후보를 잇는 메모리 트리를 둔다. 깊이는 최대 128(undo 윈도와 같다), 노드 수는 상수로 제한한다.
   부모가 트리에 없는 블록은 후보가 되지 못한다. 대신 따라잡기 요청을 낸다.
3. **`NewBlock`(0x07).** 경계 디코드, TD 100비트 검사, `HeaderCodec`로 해시 계산(주입), 번호 = 부모 + 1,
   본문 commitment(txRoot, uncleHash, withdrawalsRoot)를 확인한다. 통과하면 후보다. 이어서 같은 피어에 `GetReceipts`를 낸다.
4. **`NewBlockHashes`(0x01).** 모르는 해시만 모아 `GetBlockHeaders`와 `GetBlockBodies`를 비동기로 낸다. 그 뒤는 3번과 같다.
   같은 해시를 여러 피어가 공지해도 요청은 한 번만 낸다(요청 합치기).
5. **영수증 commitment.** `GetReceipts` 응답의 영수증 루트, 누적 가스(`CumulativeGasUsed == GasUsed`), logs bloom을 헤더와 대조한다.
   모두 통과해야 세 데이터셋을 한 묶음으로 `window.AppendWait`에 넣는다. 실패한 묶음은 쓰지 않는다.
   검증은 `evmdata`의 commitment 검사를 재사용한다(V2-P4-02에서 함수로 분리, 행위 보존).
6. **서명 검증(선택).** 프로필에 `Verifier`가 있으면 봉인을 검증한다. WBFT 체인은 `chains.ConsensusVerifier`를 쓴다. 없으면 건너뛴다.
   W와 B의 WPoA 구간은 건너뛴다(C6).
7. **재전파 금지.** 받은 `NewBlock`과 `NewBlockHashes`를 다른 피어에 보내지 않는다. 서버 역할은 facts에 커밋된 참조의 요청 응답뿐이다.
   로컬에서 `NewBlockHashes`나 `NewBlock`을 먼저 보내는 코드도 만들지 않는다.
8. **미확정 고속 알림(fast tap).** 3번 직후 헤더와 트랜잭션 해시만 `Tap` 인터페이스로 내보낸다. 구독자 연결은 이 단계의 범위 밖이다.
   `Tap`은 durable outbox와 DB 가시성에 아무것도 쓰지 않는다. 느린 구독자는 건너뛰고 건너뛴 수를 센다.
9. **확정.** window에 들어간 뒤는 현행 파이프라인이다. 영수증·실행 완성, 최종 canonical 확인, generation fence, COMMIT, exact ACK는 바꾸지 않는다.
   비정본 후보는 공개 높이와 조회에 나타나지 않는다. 같은 높이에 해시가 둘이면 `ResolveCanonical`이 푼다(현행).
10. **감점.** 해시, commitment, 부모 사슬, 서명 중 하나가 어긋나면 `peerbook`에 `Misbehavior`를 기록하고 연결을 끊는다.
    프루닝으로 데이터가 없는 것(`ErrHistoryGap`)은 악의가 아니므로 감점하지 않고 그 피어의 구간 가용성만 낮춘다.

### 4.6 배치 따라잡기와 피어 점수

- 팁보다 뒤처지면 `GetBlockHeaders(Amount = 64..128)`로 헤더 묶음을 받는다. 서버 상한은 1024다(§1.1).
  헤더를 부모 사슬로 검증한 뒤 구간을 나눠 여러 피어에 `GetBlockBodies`와 `GetReceipts`를 파이프라인으로 낸다.
- 결과는 높이 순서로 내보낸다. 현행 `fetch` 스케줄러와 같은 방식이다. 동시 진행 수는 `2 * workers` 이하로 제한한다(역압).
- 구간 요청은 실패하면 다른 피어로 최대 `MaxRetriesPerRange`(3)번 옮긴다. 같은 피어를 반복하지 않는다.
- `peerbook` 점수는 typed const 사건으로 갱신한다: `EventUseful`, `EventTimeout`, `EventSlow`, `EventHistoryGap`, `EventInvalidCommitment`,
  `EventProtocolViolation`. 값은 상수 표 한 곳에 둔다. 금지 시간은 시계를 주입해 계산한다.
- 선택 규칙은 결정적이다. 점수 높은 순, 같으면 진행 중 요청이 적은 순, 같으면 enode ID 순이다(맵 순회에 기대지 않는다).
- 모든 피어가 막히면 따라잡기는 대기하고 `ErrNoPeers`를 노출한다. 조용히 폴링으로 내려가지 않는다.

### 4.7 재사용 가능한 수명주기

- `Engine`은 `p2p.Server`, 피어 집합, `peerbook`, 앵커 트리를 소유하고 한 번만 시작한다.
- `Session`은 `chainfeed.Adapter`다. `Subscribe` 래치는 `Session`에 있고 `Session.Close`가 풀어 준다.
  `capture.PipelineTasks`가 receive 끝에 `Close`를 불러도 `Engine`은 살아 있다.
  reorg 에포크 전환은 새 `Session`을 만들어 `p2p.Server` 재기동 없이 이어 간다.
- `Engine.Close`만 서버를 멈춘다. `Session.Close`는 여러 번 불러도 안전해야 한다.
- 소유권 표:

| 고루틴 또는 채널 | 소유자 | 종료 신호 | close 주체 |
| --- | --- | --- | --- |
| 피어별 `run`(p2p가 호출) | `p2p.Server` | 연결 끊김, `Engine` ctx | p2p |
| 피어별 응답 라우터 | `Engine` | 피어 ctx | 해당 `run` |
| 따라잡기 스케줄러 | `Session` | `Session` ctx | `Session` |
| 후보 알림 채널 | `Session` | `Session` ctx | `Session`만 close |

- 모든 대기에는 ctx와 timeout이 있다. `time.Sleep`으로 동기화하지 않는다. 시각과 난수는 주입한다.

### 4.8 오류 계약

`ErrProtocol`, `ErrClosed`, `ErrHistoryGap`, `ErrNoData`는 현행 의미를 유지한다. 새 오류는 `ErrMessageTooLarge`,
`ErrDatasetTooLarge`, `ErrNoAnchor`, `ErrNoPeers`, `ErrForkRejected`, `ErrCommitment`다.
중간 계층은 `%w`로 감싸 돌려주고 로그는 소유 경계 한 곳에서만 남긴다. 비밀과 enode 키는 로그와 오류에 쓰지 않는다.

### 4.9 설정과 모듈 연결

- `pkg/feed.Module`의 `Validate`와 `Open`을 따른다. 체인 모듈이 프로필을 소유하고 `Open`이 `ethpeer` 대신 `syncnet.Engine`을 연다.
- `chainfeed.PeerSettings`와 `feed.Config`의 기존 키(`network_id`, `fork_hash`, `fork_next`, `key_file`, `peers`, `listen_addr`) 의미는 바뀌지 않는다.
  `ForkPolicy=EIP2124`인 프로필에서 `fork_hash`와 `fork_next`는 선택 교차 확인값이 된다. 새 키가 필요하면 선택 키로만 추가하고
  YAML 스냅샷을 갱신한다. 기본값이 기존 동작을 바꾸지 않아야 한다.
- 피어 주소는 정적이다. 디스커버리를 켜지 않는다. 피어 수 상한 8은 유지한다.

---

## 5. Go Consensus Layer 어댑터

패키지: `pkg/chains/capabilities/consensuslayer`(아직 없다. Phase 2는 뼈대를 만들지 않았다), 모델은 `pkg/core/model/consensus_layer.go`, 포트는 `pkg/core/port`.
이 절의 사양 값(엔드포인트, 상수, 깊이)은 공개 사양을 기억한 것이다. 확인 안 됨. 구현 전에 사양 릴리스 태그를 고정하고 값을 다시 읽는다.

### 5.1 신뢰 모델

- Beacon 노드는 신뢰할 수 없는 소스다. EL의 RPC와 같다.
- 체인 파라미터(포크 버전, 제네시스 검증자 루트, 슬롯 시간, 위원회 크기)는 코드나 설정에 고정한다. 노드의 `config/spec` 응답으로 채우지 않는다.
- 최종성: 신뢰 가능한 부트스트랩 루트(약한 주관성 체크포인트)가 있어야 light client로 검증한다.
  없으면 노드가 말한 finalized는 "노드 주장"이며 GC 권한을 주지 않는다(`source.FinalizedReader`와 같은 규칙).
  CL 체크포인트 입력은 OPS-02와 같은 HOLD 입력이다.
- CL 쪽 HTTP는 EL RPC5와 별개 체인 신원인지 사용자가 정한다(Q5). 기본 설계는 CL 엔드포인트용 별도 `rpcpool.Pool`이다.

### 5.2 모델: 희소 슬롯

- `BeaconSlot{Slot, Status(proposed|missed|orphaned), BlockRoot, ParentRoot, StateRoot, ProposerIndex, ExecutionBlockHash, ExecutionBlockNumber}`.
  `BeaconBlock`, `BlobSidecar`, `DataColumnSidecar`, `FinalityCheckpoint`, `SyncCommitteeUpdate`를 같은 파일에 정의한다.
- `missed`는 "다음 정본 블록의 `parent_root`가 그 슬롯을 건너뛴다"는 관찰에서 파생한다. 저장 시점에 확정이 아니다.
  reorg로 뒤집힐 수 있으므로 되돌릴 수 있는 구간 안에서만 쓴다. 최종성 이전에는 `missed`를 정본으로 말하지 않는다.
- EL 연결 키: `cl_beacon_blocks.execution_block_hash = blocks.hash`.
  `blocks.parent_beacon_root`(EIP-4788)는 부모 슬롯의 비콘 블록 루트이므로 같은 슬롯의 루트가 아니다. JOIN 키를 둘로 구분한다.

### 5.3 단계

1. **Beacon REST + SSE.** 헤더와 블록 조회(SSZ 바이트), 최종 체크포인트 조회, SSE 토픽 `head`, `block`, `finalized_checkpoint`,
   `chain_reorg`, `blob_sidecar`. 응답 크기와 SSE 줄 길이에 상한을 둔다. 재연결은 지수 백오프와 상한이 있다(시계 주입).
   `Last-Event-ID`가 없다고 가정하고 재연결 뒤에는 REST로 빈 구간을 채운다.
2. **SSZ 검증.** `fastssz`로 포크별 `SignedBeaconBlock`을 디코드하고 `HashTreeRoot`를 계산해 `parent_root` 사슬을 확인한다.
   노드가 준 루트를 믿지 않는다. 포크 선택은 슬롯과 고정한 포크 일정으로만 한다.
3. **Light client 최종성.** 부트스트랩 → 업데이트 → 동기화 위원회 서명 정족수 확인 → 최종 체크포인트. 서명 도메인은 고정한 포크 버전과 제네시스 루트로 만든다.
4. **`BlobSidecar`.** KZG 증명과 `kzg_commitment_inclusion_proof`(본문 Merkle 분기)를 검증한다. 증명 깊이 같은 상수는 사양에서 읽어 골든으로 고정한다.
   KZG 검증은 이미 쓰는 `go-ethereum/crypto/kzg4844`를 우선한다(`pkg/chainfeed/evmblob/proof/blob.go:16`).
5. **PeerDAS(Fulu).** `DataColumnSidecar`의 셀 증명과 포함 증명을 검증한다. 취득 방식과 범위는 사양 확정 뒤에 정한다(Q6).
6. **저장.** `cl_*` 테이블은 코어 번호 마이그레이션으로 만든다. 코어와 함께 배포하고 모양이 따로 바뀌지 않기 때문이다. 컨센서스 레이어 표를 특정 체인 패키지가 소유하게 되면 확장 마이그레이션을 쓴다. 형태는 정해졌고 첫 소유자가 구현한다(D30, [3B 계획 7장](../v2-p3b/plan.md)). EL-CL JOIN은 `pkg/query`를 쓴다. Pebble에는 구현하지 않는다.
   선택 포트가 없으면 CL 기능은 명확한 오류로 시작을 거부한다. CL reorg는 되돌릴 수 있는 구간을 되감는다.

libp2p GossipSub, discv5는 범위 밖이다(Q4). `ConsensusSource` 포트 뒤에 자리만 남긴다.

---

## 6. 체인 프로필

### 6.1 Phase 2 선행 산출물(이 단계가 소비)

Phase 2에서 생긴 것: `pkg/chains/capabilities/{feedelegation, wbft}`, `evm.Profile`의 `WithHeaderDecoder`, `WithBodyDecoder`,
`WithReceiptDecoder`, `WithBinaryReceiptDecoder`, `WithBlobSchedule`, 공유 `0x16` 등록, 프로필이 토큰을 정의하는 `chains.KnownTokenProfile`(`(ChainID, Address)` 전역 키를 대신한다).
생기지 않은 것: `pkg/chains/capabilities/wemixheader`. Phase 2는 설계만 남겼고([V2-P2 계획](../v2-p2/plan.md)의 V2-P2-d), `wemix.header` 모델 확장 키는 저장 형식 추가라 Phase 4 설계 승인이 필요하다고 적었다.
없으면 V2-P4-21 이후는 시작하지 못한다. 거버넌스·시스템 컨트랙트 Feature는 Phase 5 범위다. 이 단계의 프로필에는 넣지 않는다.

### 6.2 `x/wbft`

- 체인: ChainID 1111/1112(B 설정). `ProtocolProfile`은 `[{eth,68,17}]`, 15 MiB, EIP-2124, 일정에 `DalgonaBlock`과 Cancun 시간 포크를 포함한다.
- 헤더: `wemixheader`(4필드) + Cancun 4필드. 해시는 `DalgonaBlock` 이전은 와이어 RLP의 keccak256, 이후는 `wbft` capability의
  필터 해시(9요소 `Extra`, 라운드 0, 봉인 제거)다(C2, C3, C4).
- 합의 검증: `chains.RegisterConsensus`에 B 레이아웃용 프로토콜을 등록한다. 정족수와 서명 대상은 §1.2를 따른다.
  신뢰 정책(앵커 헤더, 적용·다음 검증자 집합)은 OPS-02 입력이다. 정책이 없으면 서명 검증은 꺼지고 후보 조건은 §4.5의 1~5번까지다.
- 포함: `x/wbft/{profile.go, bundle, cmd/indexer-wbft}`. 번들은 `x/wemix`나 `x/stablenet`을 import하지 않는다.

### 6.3 `x/wemix`

- 체인: ChainID 1111/1112, 클라이언트 W. `ProtocolProfile`은 먼저 `[{eth,68,17}]`이고 `"mir"` v66/65는 V2-P4-13에서 더한다.
- 헤더: `wemixheader` 4필드. 해시는 와이어 RLP의 keccak256(C2). 서명 검증은 하지 않는다(C6).
- `ProvisionalWBFTBlock` 이후 블록은 W가 만들지 않는다. 이 높이 이후를 요청받으면 `x/wemix` 프로필은 거부하고
  `x/wbft`를 쓰라는 오류를 낸다(열린 질문 Q1의 결정에 따라 달라진다).

### 6.4 `x/stablenet` 피드 모듈

- 현재 `x/stablenet`에는 P2P 피드 모듈이 없다(`x/stablenet` 목록에 `feed`가 없다). `syncnet`을 쓰는 `x/stablenet/feed`를 추가한다.
  `[{eth,68,17}]`, 15 MiB, EIP-2124, 일정은 S의 `ApplepieBlock`, `BohoBlock`, 시간 포크를 포함한다.
- 헤더 해시는 기존 `x/stablenet.HeaderHash`를 쓴다. 기존 골든(`TestGoldenKeyspaceStableNet`)은 바뀌지 않는다.

### 6.5 실행기 모듈(`x/wbft/executor`, `x/wemix/executor`)

- 세 클라이언트 모두 모듈 경로가 `github.com/ethereum/go-ethereum`이라 루트 모듈에서 둘 이상을 `replace`하지 못한다.
  실행기는 별도 `go.mod`로 둔다. 현행 `x/stablenet/executor/go.mod:97`이 같은 방식이다(`github.com/stable-net/go-stablenet` 고정 버전으로 replace).
- 현행 StableNet 실행기가 고정한 커밋은 `4d17eea018c8`이고 로컬 S 저장소는 `996e7901b`다. 실행기는 감사한 커밋에 묶고 로컬 HEAD를 따르지 않는다.
- W와 B 실행기의 replace 대상(공개 저장소 주소와 고정 버전)은 이 문서에 쓸 수 없다. 사용자 입력이 필요하다(Q2).
  로컬 경로를 `go.mod`에 커밋하지 않는다(내부 경로 노출 금지).
- 실행기 범위는 EXR1 오프라인 replay 스텁과 독립 빌드, `go vet`, 기존 `execwire` 계약 테스트까지다.
  실제 노드 기동은 하지 않는다. `Makefile`에 `test-executor-<chain>` 타깃과 CI 모듈 루프를 추가한다.

### 6.6 코어 수정 목록(C13)

| 파일 | 수정 |
| --- | --- |
| `cmd/indexer/main.go` `otherProducts` | `indexer-wemix`, `indexer-wbft` 항목 추가. `main_test`가 프로필 감지 규칙과 같은지 확인 |
| `pkg/chains/testdata/chain-identifiers.txt`, `chain_identifiers_test.go` | `wemix`, `wbft`, `arc`, `beacon` 검사는 이미 있다(`wbft`는 정규식, 나머지는 단어 단위 `chainWords`). 남은 일은 한도 갱신 |
| `pkg/chains/coupling_test.go` | 새 `x/<chain>`과 `pkg/syncnet` 스캔. 체인 간 import 0건 |
| `Makefile`, `.github/workflows/ci.yml` | 실행기 모듈 타깃과 모듈 루프 |
| 피드 설정 | §4.9. 선택 키만 |

`CHAINS=$(notdir $(wildcard x/*))`이므로 `make build-all`은 새 `x/<chain>/cmd/indexer-<chain>`을 자동으로 만든다.

---

## 7. 새 외부 의존성

모든 항목은 **구현 전에 공급망 검토가 필요하다**. 이 문서 작업에서는 설치하지 않았고 네트워크도 쓰지 않았다.
유지 상태는 `go.mod`, `go.sum`의 버전으로만 알 수 있다. 그 이상(릴리스 일자, 유지보수자, 알려진 취약점)은 확인 안 됨.

| 목적 | 후보 모듈 | 현재 상태 | 비고 |
| --- | --- | --- | --- |
| SSZ 디코드와 `HashTreeRoot` | `github.com/ferranbt/fastssz` v0.1.4 | 루트 `go.mod:59` `// indirect`. B와 S는 v0.1.2(`go.mod:27`) | 직접 의존으로 승격. 코드 생성 도구(`sszgen`)가 추가 도구 의존이다 |
| BLS12-381 | `github.com/supranational/blst` v0.3.16 | 루트 `go.mod`에 이미 직접 의존이다. `x/stablenet/consensus/independent.go`가 import한다. B와 S도 v0.3.16(`go.mod:63`) | cgo다. 직접 표기는 끝났다. 기존 사용이므로 신규 모듈은 아니다 |
| KZG | `go-ethereum/crypto/kzg4844` | 이미 사용(`evmblob/proof/blob.go:16`). 내부적으로 `c-kzg-4844/v2` v2.1.3(`go.mod:61`)와 `go-eth-kzg` v1.4.0(`go.mod:54`) | 새 모듈 없음. 셀 증명(PeerDAS) 지원 여부는 업스트림 소스가 없어 확인 안 됨 |
| 해시 가속 | `prysmaticlabs/gohashtree` v0.0.4-beta, `minio/sha256-simd` v1.0.0 | `gohashtree`는 `go.sum`에만, `sha256-simd`는 `go.mod`에 `// indirect`로 있음 | `fastssz`의 하위 의존. 직접 쓰지 않는다 |
| libp2p, discv5 | `go-libp2p` 등 | `go.sum`에 없음 | 이 단계에서는 추가하지 않는다(Q4) |
| Beacon 클라이언트 라이브러리(Prysm 타입 등) | 없음 | `go.sum`에 없음 | 추가하지 않는다. REST와 SSE는 표준 라이브러리로 직접 구현한다 |

`ethereum/go-ethereum` v1.16.5 자체는 이미 의존이다. 작성 때는 로컬 캐시에 소스가 없어 읽지 못했다. 지금은 있다(§1.5).

---

## 8. 테스트 전략과 RED 조건

원칙: 루프백 모의 피어와 오프라인 픽스처만 쓴다. 실제 노드, 실제 피어, 외부 네트워크는 쓰지 않는다.
샌드박스에서 로컬 포트 바인딩이 막히면 구현자가 보고하고 멈춘다. 우회하지 않는다.

### 8.1 골든 생성 규약

- 체인 고유 값(헤더 RLP, 포크 ID, 상태 메시지, 봉인 벡터)은 체인 저장소 코드로 계산해 JSON 골든으로 저장한다.
- 생성기는 저장소 밖 임시 모듈에서 `replace`로 로컬 체크아웃을 가리켜 한 번 실행한다. 커밋하는 것은 골든과
  `README`(체인, 커밋, 실행 명령)뿐이다. 루트 모듈 테스트는 체인 코드를 import하지 않고 골든만 읽는다.
- 골든은 W `d49aebda8`, B `65663d65f`, S `996e7901b`에 묶는다. 커밋이 바뀌면 골든을 다시 만든다.

### 8.2 RED 목록(검증서 §3 Phase 4 행)

| 조건 | 현재 결과 | GREEN 기준 |
| --- | --- | --- |
| `NewBlock(7)` 송신 | 버려져 진행 없음(`peer.go:276`) | 폴링 주기를 기다리지 않고 후보, 영수증 요청, window, 커밋까지 도달 |
| 14 MiB 영수증 응답 | `ErrProtocol`(10 MiB 상한) | 15 MiB 이하 수신. 8 MiB 초과 데이터셋은 `ErrDatasetTooLarge`(Q3에 따라) |
| `15 MiB + 1` 프레임 | 해당 없음 | `ErrProtocol`로 즉시 차단 |
| W형 모의 피어(v68, `"eth"` 광고) | 핸드셰이크 실패하지 않음(이미 `"eth"`) | v68 핸드셰이크와 동기화 성공. `"mir"` v66/65는 V2-P4-13 |
| W 헤더 RLP | `evm.Profile`이 읽지 못함(C12) | `wemixheader` 코덱으로 해시 일치 |
| B WBFT 헤더 | `x/stablenet` 필터가 9요소 `Extra`를 못 거름(C3) | 9요소 레이아웃으로 해시 일치 |
| 전환 경계 블록 | 해당 없음 | `DalgonaBlock` 직전과 직후 해시가 골든과 일치 |
| 앵커 없이 전파 블록 | 해당 없음 | `NewEngine`이 `ErrNoAnchor`로 실패 |
| 부모 사슬 불일치, commitment 불일치 | 해당 없음 | window에 쓰지 않고 피어 감점 |
| 재전파 | 해당 없음 | 모의 피어가 로컬에서 받은 `0x01`, `0x07`이 0건 |
| fast tap | 해당 없음 | outbox 기록 0건, 공개 높이 불변 |
| 비정본 후보 | 해당 없음 | `visible_height`와 공개 조회에 나타나지 않음 |
| 연속 missed slot(예: 100 → 103) | 해당 없음 | 갭 오탐 0건, `missed` 파생 |
| 포함 증명 변조 | 해당 없음 | KZG와 Merkle 분기 위조를 거부 |

### 8.3 동시성 케이스

새 동시성 케이스는 `-run`으로 지정해 한 번만 `GOMAXPROCS=1 go test -race -count=200`을 돌린다. 패키지 전체 200회는 돌리지 않는다.
예정된 이름: `TestSessionReuseAfterClose`, `TestEngineCloseJoinsAllGoroutines`, `TestPeerFailoverOnHistoryGap`,
`TestCatchUpOrdersByHeight`, `TestAnnounceDedupAcrossPeers`, `TestBackpressureOnWindowQuota`.
`pkg/syncnet`과 하위 패키지에 `goleak.VerifyTestMain`을 둔다.

### 8.4 동치 검증

- 수집 경로 동치(Source Parity): 같은 체인 픽스처에서 JSON-RPC 수집, P2P `syncnet` 수집, Era1/replay 수집의 PostgreSQL 스냅샷이 같다.
- 저장소 동치: `TestPostgresMatchesPebble` 무회귀. CL 선택 포트는 PostgreSQL 전용이므로 비교 대상에서 뺀다.
- 공존: 네 번들(`wemix`, `wbft`, `stablenet`, `arc`)을 한 테스트 바이너리에 blank import해도 `0x16`, KnownToken,
  GraphQL, JSON-RPC, 마이그레이션 네임스페이스 충돌이 0건이다. `TestOnlyProductsImportChains`는 교차 import 0건이다.
- 실행기 모듈: 각자 `go.mod`에서 독립 빌드, `go vet`, 오프라인 EXR1 replay 테스트가 통과하고 루트 `go.mod`를 바꾸지 않는다.

### 8.5 실행 명령(검증서)

```
make build-all
go test -race ./pkg/syncnet/... ./pkg/chains/... ./x/...
GOMAXPROCS=1 go test -race -count=200 -run '^(TestSessionReuseAfterClose|TestPeerFailoverOnHistoryGap|...)$' ./pkg/syncnet/...
```

---

## 9. 서브 작업 분할

PR 하나는 커밋 몇 개 크기다. 의존은 선행 PR 번호나 Phase다. P2는 Phase 2, P3B는 Phase 3B다.

| ID | 내용 | 의존 | 비고 |
| --- | --- | --- | --- |
| V2-P4-01 | 체인 골든 생성과 저장(헤더, 포크 ID, 핸드셰이크, 봉인) | 없음 | 데이터만 커밋. 체인 코드 import 없음 |
| V2-P4-02 | `evmdata` commitment 검사를 함수로 분리 | P2 | 행위 보존. 기존 테스트가 기준 |
| V2-P4-03 | `pkg/syncnet` 뼈대와 `ethpeer` 이전 | P2 | 행위 보존. Arc 수락 테스트 무변경 |
| V2-P4-04 | `wire`: 버전별 메시지, 15 MiB, 경계 디코드 | 03 | RED: 14 MiB, `15 MiB + 1` |
| V2-P4-05 | `forkid`: EIP-2124와 `Exact` 정책 | 01, 03 | 순수 |
| V2-P4-06 | `Engine`/`Session` 분리와 래치 해제 | 03 | 동시성 200회 |
| V2-P4-07 | `peerbook`: 점수, 금지, 선택 | 03 | 순수, 시계 주입 |
| V2-P4-08 | 배치 따라잡기 스케줄러 | 04, 06, 07 | 동시성 200회 |
| V2-P4-09 | `gate`: 앵커, 후보 트리, commitment 선검증 | 02, 04 | 순수 |
| V2-P4-10 | 전파 수신(`NewBlock`, `NewBlockHashes`), fast tap, 재전파 금지 | 06, 08, 09 | 동시성 200회 |
| V2-P4-11 | `syncnet` 어댑터 조립, `feed.Module`, 설정, 캡처 e2e | 05, 10 | Arc 프로필 무변경 확인 |
| V2-P4-12 | 8 MiB 초과 데이터셋 처리(Q3 결정 반영) | 11, 사용자 결정 | 결정에 따라 크기가 크게 달라진다 |
| V2-P4-13 | `"mir"` v66/65 지원 | 04, 사용자 결정(Q7) | 선택 |
| V2-P4-14 | `eth/69`와 영수증 코덱 변형 | 04, 사용자 결정(Q7) | 선택. 업스트림 소스 확인 필요 |
| V2-P4-15 | CL 모델과 `ConsensusSource` 포트 | P2 | 순수 |
| V2-P4-16 | Beacon REST + SSE 클라이언트(모의 서버) | 15 | 경계, 재연결, 예산 |
| V2-P4-17 | SSZ 검증, 슬롯 사슬, missed slot, CL reorg | 15, 16 | `fastssz` 승격(검토 필요) |
| V2-P4-18 | Light client 최종성 | 17 | `blst` |
| V2-P4-19 | `BlobSidecar` KZG와 포함 증명 | 17 | `kzg4844` |
| V2-P4-20 | PeerDAS `DataColumnSidecar` | 19, 사용자 결정(Q6) | 사양 고정 후 |
| V2-P4-21 | `cl_*` 테이블, EL-CL JOIN, API | 17, P3B | 선택 포트. Pebble 제외 |
| V2-P4-22 | `x/wbft` 프로필, 번들, 바이너리, 코어 수정 | 01, 05, 11, P2, Q1 | `HybridHeaderHasher`, 봉인 검증 등록 |
| V2-P4-23 | `x/wemix` 프로필, 번들, 바이너리 | 01, 11, P2, Q1 | |
| V2-P4-24 | `x/stablenet/feed` 모듈 | 11 | 기존 골든 무회귀 |
| V2-P4-25 | 실행기 모듈 `x/wbft/executor`, `x/wemix/executor` | 22, 23, Q2 | 사용자 입력 전에는 시작 못 함 |
| V2-P4-26 | 공존·결합 테스트, 수집 경로 동치, 차등 검증 | 22, 23, 24, 11 | 검증 서브에이전트가 `validation.md`를 쓴다 |

의존 그림: 01, 02, 03 → 04, 05, 06, 07 → 08, 09 → 10 → 11 → 22, 23, 24 → 26. CL은 15 → 16 → 17 → 18, 19, 21 이고 22와 독립이다.
CL을 EL보다 먼저 구현하지 않는다. 사용자가 CL을 뒤로 미루면 15~21을 통째로 다음 차수로 옮겨도 EL 작업은 영향이 없다.

---

## 10. 범위 밖과 HOLD

- 실제 피어 접속, 실제 `NewBlock` 빈도 관찰, 배포, 운영 GC, 성능 측정(OPS-02, OPS-05, PERF-01).
- libp2p GossipSub, discv5, Prysm gRPC.
- 거버넌스·시스템 컨트랙트 Feature(Phase 5), OpenRPC와 API 버전(Phase 6).
- 디스크 포맷 변경. 단 Q3에서 8 MiB 상한을 올리기로 하면 그 결정과 호환 계획을 별도 문서로 먼저 쓴다.

## 11. 열린 질문

판단이 필요한 것만 둔다. 확인 가능한 사실은 위에서 직접 확인했다.

- **Q1. W와 B의 프로필 구조.** 두 클라이언트는 같은 체인(1111/1112)이고 식별자가 둘 다 `gwemix`다.
  `x/wbft` 하나가 두 시대를 높이 분기로 모두 읽을 수 있다. 추천: `x/wbft` 하나가 전체 이력을 소유하고, `x/wemix`는 W 노드와 연결할 때의
  피어 프로필만 둔다. 이유는 프로필 둘이 같은 ChainID로 감지에서 충돌하고(§1.3), 해시 규칙은 한쪽이 다른 쪽을 포함하기 때문이다.
  두 프로필을 모두 유지하는 쪽이 낫다면 `--adapter`로만 선택하고 자동 감지는 끈다.
- **Q2. W와 B 실행기의 replace 대상.** 공개 저장소 주소와 고정 버전을 알려 주면 `go.mod`를 쓴다. 정해지기 전에는 V2-P4-25를 시작하지 않는다.
- **Q3. 8 MiB 데이터셋 상한.** 추천: 이번 단계에서는 올리지 않고 `ErrDatasetTooLarge`로 명시 실패한다.
  이유는 캡처 행과 저장 형식을 건드리는 계약 변경이고, 105M 가스에서 14.5 MiB 응답은 거의 가득 찬 블록에서만 생기기 때문이다.
  올려야 한다면 영향 파일(§3.3) 전체와 호환 계획을 먼저 쓴다.
- **Q4. libp2p·discv5.** 추천: 이번 차수에서 제외하고 Beacon REST와 SSE만 한다. 의존 규모가 크고 `go.sum`에 없다.
- **Q5. CL 엔드포인트의 요청 예산.** 추천: EL RPC5와 별개 풀로 두고 같은 5 요청/초를 기본값으로 한다. SSE는 연결 하나다.
- **Q6. PeerDAS 범위.** 검증 함수만 만들지, 취득 경로까지 만들지 정해야 한다. 추천: 검증 함수와 골든까지만 하고 취득은 사양 확정 뒤로 미룬다.
- **Q7. 선택 작업 포함 여부.** `"mir"` v66/65(V2-P4-13)와 `eth/69`(V2-P4-14)를 이번 구현 차수에 넣을지 정해야 한다.
  추천: 둘 다 제외한다. 대상 체인의 현행 노드는 모두 v68을 지원하고, 69는 업스트림 소스를 확인하지 못했다.
