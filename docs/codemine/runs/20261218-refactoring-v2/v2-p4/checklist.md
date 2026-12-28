# V2-P4 체크리스트

[plan.md](plan.md)의 서브 작업별 체크 항목이다. 항목 하나가 커밋 하나 크기다. 구현은 다음 차수에 한다.
기능 항목은 RED 테스트를 먼저 쓰고 실제 실패를 확인한 뒤 고친다. 이전(이동) 항목은 기대값을 바꾸지 않는다.
새 동시성 케이스는 `GOMAXPROCS=1 go test -race -count=200 -run '^(Test...)$'`를 한 번 돌린다(패키지 전체 200회는 돌리지 않는다).
커밋은 영어 Conventional Commits다. `git add -A`를 쓰지 않는다. 새 외부 모듈은 공급망 검토 승인 없이 추가하지 않는다.

## 시작 전 확인

- [ ] Phase 2와 Phase 3B가 머지됐고 `pkg/chains/capabilities/{wbft,wemixheader,feedelegation}`가 있다. 2026-12-22 `9b0b1223` 기준: Phase 2는 머지됐고 `wbft`, `feedelegation`은 있다. Phase 3B는 구현 전이고 `wemixheader`는 없다(Phase 2는 설계만 했다)
- [ ] 사용자가 열린 질문 Q1~Q7에 답했다(특히 Q1, Q2, Q3)
- [ ] 기준 main과 브랜치, 작업 트리 상태를 확인했다. 다른 사람의 변경을 되돌리지 않는다
- [ ] `~/Work/github/chain/*`는 읽기만 한다. 로컬 경로를 `go.mod`나 문서에 커밋하지 않는다
- [ ] 실제 노드·피어·외부 네트워크를 쓰지 않는다. 샌드박스가 루프백 바인딩을 막으면 멈추고 보고한다

## V2-P4-01 체인 골든

- [ ] 골든 생성 규약 README를 쓴다(체인, 커밋 `d49aebda8`/`65663d65f`/`996e7901b`, 실행 명령, 생성기는 저장소 밖)
- [ ] 헤더 RLP와 해시 골든: W 비WBFT, B 전환 직전·직후, B WBFT, S WBFT
- [ ] 포크 ID 골든: 세 체인의 메인넷·테스트넷 설정별 `(head, time) → ID`와 `Next`
- [ ] 상태 메시지와 프로토콜 광고 골든(`"eth"/68`, W `"mir"/66`)
- [ ] BLS 봉인 벡터: 유효, 비트맵 부족, 서명 변조, 봉인 종류 바꿔치기(B 9요소, S 10요소)
- [ ] 골든에 비밀값, 사내 URL, 개인 경로가 없다. betterleaks 스캔

## V2-P4-02 commitment 검사 분리 (행위 보존)

- [ ] `evmdata.DecodeBounded`의 본문·영수증 commitment 검사를 별도 함수로 분리한다
- [ ] 기존 `evmdata`, `capture`, `x/arc/feed` 테스트와 골든이 무변경으로 통과한다
- [ ] 분리한 함수에 표 기반 오류 경로 테스트(루트 불일치, 영수증 수 불일치, 상한 초과)

## V2-P4-03 `pkg/syncnet` 뼈대와 `ethpeer` 이전 (행위 보존)

- [ ] `doc.go`와 `ProtocolProfile`, Arc 프로필(`eth/68`, 10 MiB, `Exact`)
- [ ] `NewEngine` 검증(fail-fast): 앵커, 상한 범위, 프로필 필수값
- [ ] `ethpeer`를 얇은 래퍼로 바꾼다. 공개 API와 오류 값이 같다
- [ ] `x/arc/feed`, `x/arc/ingress`, `x/arc/acceptance` 테스트가 무변경으로 통과한다
- [ ] `goleak.VerifyTestMain`을 `pkg/syncnet`에 추가한다
- [ ] 체인 식별자 한도와 coupling 테스트가 통과한다(`pkg/syncnet`에 체인 이름 0건)

## V2-P4-04 `wire`

- [ ] RED: 14 MiB 영수증 응답이 현재 `ErrProtocol`인 것을 확인한다
- [ ] 버전별 메시지 타입과 코드 수 상수. `wire.DefaultMaxMessage`, `wire.WideMaxMessage`(15 MiB)
- [ ] 읽기 전 `msg.Size` 검사. `15 MiB`는 수신, `15 MiB + 1`은 `ErrProtocol`
- [ ] 항목 수 상한. `NewBlockHashes` 최대 256개. TD 100비트 검사
- [ ] 모르는 요청 ID 응답은 `ErrProtocol`. 피어당 동시 요청 상한 4(최대 8)
- [ ] 서버 응답이 `MaxMessageBytes`를 넘지 않는다
- [ ] fuzz: 디코더가 패닉하지 않고 할당이 상한 안이다

## V2-P4-05 `forkid`

- [ ] RED: 현행 정확 일치가 호환 미래 포크를 거부하는 것을 확인한다
- [ ] `Schedule`, `ID(head, time)`, `Filter(remote)`. 정렬, 중복 제거, 0 제외, 제네시스 이전 시간 제외
- [ ] 골든 차등: 세 체인 설정에서 ID와 `Next`가 일치한다
- [ ] 호환 미래 포크 통과, 비호환 체인 거부, 오래된 원격 거부
- [ ] `ForkPolicy=Exact`가 현행 Arc 동작과 같다
- [ ] 업스트림 `core/forkid` 차등은 소스를 확인할 수 있을 때만 한다(`9b0b1223` 재확인 때 모듈 캐시에 소스가 있다). 불가하면 보고하고 항목을 닫지 않는다

## V2-P4-06 `Engine`/`Session`

- [ ] RED: 같은 `Engine`에서 `Subscribe`를 두 번째로 부르면 거부되는 것을 확인한다(래치)
- [ ] 래치를 `Session`으로 옮기고 `Session.Close`가 푼다. `Close`는 여러 번 불러도 안전하다
- [ ] `capture.PipelineTasks`가 `Close`를 불러도 `Engine`이 산다
- [ ] 새 `Session`으로 `p2p.Server` 재기동 없이 이어 간다
- [ ] `TestSessionReuseAfterClose`, `TestEngineCloseJoinsAllGoroutines`: goleak와 `-race` 200회
- [ ] 고루틴마다 종료 신호와 close 소유자가 코드 주석(왜)과 plan §4.7 표에 맞는다

## V2-P4-07 `peerbook`

- [ ] 사건 종류를 typed const로 정의하고 점수 표를 한 곳에 둔다
- [ ] 금지와 해제는 주입한 시계로 계산한다. `time.Now()` 직접 호출 0건
- [ ] 선택은 점수, 진행 중 요청 수, enode ID 순으로 결정적이다
- [ ] `ErrHistoryGap`은 감점하지 않고 구간 가용성만 기록한다
- [ ] 표 기반 테스트: 감점 누적, 금지 만료, 모든 피어 금지 시 `ErrNoPeers`

## V2-P4-08 배치 따라잡기

- [ ] RED: 모의 피어 1이 `ErrHistoryGap`을 내면 현재 스트림이 중단되는 것을 확인한다
- [ ] 헤더 64~128개 묶음, 부모 사슬 검증, 구간별 다중 피어 본문·영수증 파이프라인
- [ ] 결과는 높이 순서다. 진행 중 높이 수는 `2 * workers` 이하다(역압)
- [ ] 피어 1 실패 시 피어 2로 최대 3회 옮겨 완성한다. 같은 피어를 반복하지 않는다
- [ ] `window` 쿼터가 차면 요청을 멈추고 기다린다. 바이트를 버리지 않는다
- [ ] `TestPeerFailoverOnHistoryGap`, `TestCatchUpOrdersByHeight`, `TestBackpressureOnWindowQuota`: `-race` 200회

## V2-P4-09 `gate`

- [ ] RED: 본문 commitment가 틀린 묶음이 현재 `window`에 들어가는 것을 확인한다(C9)
- [ ] 앵커 필수, 앵커 이하 높이 무시, 부모가 트리에 없으면 후보 아님
- [ ] 후보 트리 깊이 128, 노드 수 상한 상수
- [ ] 헤더 해시(주입 `HeaderCodec`), 번호 = 부모 + 1, 본문 commitment, 영수증 루트·누적 가스·bloom 검사
- [ ] 선택 `Verifier`가 있으면 봉인 검증. 없으면 건너뛴다
- [ ] 실패 묶음은 `window`에 쓰지 않는다. 오류에 피어와 원인을 `%w`로 담는다

## V2-P4-10 전파 수신

- [ ] RED: `NewBlock(7)`을 보내면 현재 버려지는 것을 확인한다(`peer.go:276`)
- [ ] `NewBlock` 처리: 후보 → 같은 피어에 `GetReceipts` → 검증 → 세 데이터셋 묶음 append
- [ ] `NewBlockHashes` 처리: 모르는 해시만 비동기로 헤더·본문·영수증 요청. 여러 피어의 같은 공지는 한 번만 요청한다
- [ ] 부모를 모르는 블록은 후보로 올리지 않고 따라잡기를 요청한다
- [ ] 재전파 0건: 모의 피어가 로컬에서 받은 `0x01`, `0x07`을 센다
- [ ] fast tap은 outbox와 `visible_height`에 쓰지 않는다. 느린 구독자는 건너뛰고 건너뛴 수를 센다
- [ ] 비정본 후보는 공개 조회에 나타나지 않는다
- [ ] 감점: 해시·commitment·부모 사슬·서명 실패는 연결을 끊는다
- [ ] `TestAnnounceDedupAcrossPeers` 등 새 케이스 `-race` 200회

## V2-P4-11 어댑터 조립과 피드 모듈

- [ ] `syncnet`의 `chainfeed.Adapter` 구현과 `Capabilities`
- [ ] `feed.Module`의 `Validate`/`Open` 연결. 기존 설정 키 의미 불변. 새 키는 선택 키만
- [ ] 캡처 파이프라인 e2e: 모의 피어 → window → Assemble → facts commit
- [ ] Arc 프로필 경로 결과가 이전 PR과 같다
- [ ] 설정 스냅샷이 바뀌면 의도한 차이만 갱신한다
- [ ] 수집 경로 동치 1차: JSON-RPC 수집과 P2P 수집의 스냅샷 일치(테스트체인 픽스처)

## V2-P4-12 8 MiB 초과 데이터셋 (Q3 결정 후)

- [ ] 결정이 "올리지 않음"이면: `ErrDatasetTooLarge`가 감점 없이 명시적으로 실패한다. 조용히 자르지 않는다
- [ ] 결정이 "올림"이면: 먼저 영향 파일 목록과 저장 형식 호환 계획 문서를 쓰고 사용자 승인을 받는다
- [ ] 8 MiB 경계 테스트(8 MiB, 8 MiB + 1)

## V2-P4-13 `"mir"` v66/65 (선택)

- [ ] 결정이 "제외"이면 이 절을 닫고 다음 차수로 미룬다고 기록한다
- [ ] 포함이면: `"mir"/66`(23코드, 요청 ID 있음), `"mir"/65`(ID 없음)의 와이어 차이를 골든으로 고정한다
- [ ] 모의 W 피어 핸드셰이크와 동기화

## V2-P4-14 `eth/69` (선택)

- [ ] 결정이 "제외"이면 닫는다
- [ ] 포함이면: 업스트림 v1.16.5 소스에서 `BlockRangeUpdate`, bloom 없는 영수증을 먼저 확인한다
- [ ] 영수증 코덱 식별자가 다른 데이터셋으로 추가한다. 기존 `evmdata` 4필드 검사와 충돌하지 않는다

## V2-P4-15 CL 모델과 포트

- [ ] `pkg/core/model/consensus_layer.go`: `BeaconSlot`, `BeaconBlock`, `BlobSidecar`, `DataColumnSidecar`, `FinalityCheckpoint`, `SyncCommitteeUpdate`
- [ ] `port`의 선택 포트와 `ConsensusSource` 인터페이스
- [ ] 슬롯 상태 typed const(`proposed`, `missed`, `orphaned`)
- [ ] 단위 테스트: `missed`는 다음 정본 블록의 `parent_root`에서만 파생된다

## V2-P4-16 Beacon REST + SSE 클라이언트

- [ ] 모의 서버(`httptest`, 루프백)만 쓴다
- [ ] 응답 크기와 SSE 줄 길이 상한. 모든 요청에 timeout과 ctx
- [ ] SSE 재연결: 지수 백오프(시계 주입), 재연결 뒤 REST로 빈 구간을 채운다
- [ ] 체인 파라미터는 고정값에서 읽는다. 노드 응답으로 채우지 않는다
- [ ] 요청 예산은 Q5 결정에 맞춘다. 요청 합치기와 재시도 상한
- [ ] goleak와 `-race` 200회(새 케이스만)

## V2-P4-17 SSZ 검증과 슬롯 사슬

- [ ] 공급망 검토 승인 뒤에만 `fastssz`를 직접 의존으로 승격한다. 코드 생성 도구의 출처와 버전을 기록한다
- [ ] 포크별 `SignedBeaconBlock` 골든(Phase0 ~ Fulu)에서 `HashTreeRoot`가 일치한다
- [ ] 연속 missed slot(100 → 103)에서 갭 오탐 0건
- [ ] 노드가 준 루트와 계산한 루트가 다르면 거부한다
- [ ] CL reorg(`chain_reorg`)가 되돌릴 수 있는 구간만 되감는다
- [ ] 포크 선택은 슬롯과 고정한 일정으로만 한다

## V2-P4-18 Light client 최종성

- [ ] 부트스트랩 루트가 없으면 최종성을 "노드 주장"으로 표시하고 GC 권한을 주지 않는다
- [ ] 동기화 위원회 서명 정족수 검증. 서명 도메인은 고정한 포크 버전과 제네시스 루트로 만든다
- [ ] 정족수 부족, 도메인 오류, 변조 서명 거부 테스트

## V2-P4-19 `BlobSidecar`

- [ ] KZG 증명 검증은 `crypto/kzg4844`를 쓴다
- [ ] 포함 증명 깊이는 사양에서 읽어 골든으로 고정한다
- [ ] 변조한 KZG, 변조한 Merkle 분기를 거부한다
- [ ] Electra 이후 본문 모양 변화에도 같은 깊이가 유지되는지 골든으로 확인한다

## V2-P4-20 PeerDAS (Q6 결정 후)

- [ ] `DataColumnSidecar` 셀 증명과 포함 증명 검증 함수와 골든
- [ ] 취득 경로는 사양 확정 전에는 만들지 않는다

## V2-P4-21 `cl_*` 저장과 JOIN (Phase 3B 이후)

- [ ] 다음 코어 번호의 마이그레이션으로 `cl_beacon_blocks`, `cl_blob_sidecars`, `cl_finality_checkpoints`
- [ ] 되돌림 추적에 새 테이블을 등록한다(`TestEveryTableIsUndoTracked` 통과)
- [ ] `cl_beacon_blocks JOIN blocks JOIN cl_blob_sidecars` 질의. 카탈로그에 표와 조인을 더한다
- [ ] `execution_block_hash`와 `parent_beacon_root` JOIN 키를 구분해 테스트한다
- [ ] 선택 포트가 없는 저장소(Pebble)에서 CL 기능은 명확한 오류로 시작을 거부한다
- [ ] `TestPostgresMatchesPebble`은 CL 포트를 비교에서 뺀다

## V2-P4-22 `x/wbft`

- [ ] Q1 결정을 먼저 plan.md에 반영한다
- [ ] 프로필: 프로토콜 `eth/68` 15 MiB, 포크 일정(`DalgonaBlock` 포함)
- [ ] `HybridHeaderHasher`가 `DalgonaBlock` 높이로 분기한다. 난이도나 `Extra` 디코딩 성공 여부로 분기하지 않는다
- [ ] 9요소 `Extra` 레이아웃을 capability 매개변수로 주입한다. 전환 경계 골든 통과
- [ ] `chains.RegisterConsensus`에 B 프로토콜 등록. 정족수 `ceil(N-(N-1)/3)`, 준비·커밋 봉인 둘 다 검증
- [ ] 코어 수정: `otherProducts`, `main_test`, 식별자 한도, coupling, 설정 스냅샷
- [ ] 번들과 `cmd/indexer-wbft`. `x/wemix`, `x/stablenet` import 0건
- [ ] `make build-all`이 새 바이너리를 만든다

## V2-P4-23 `x/wemix`

- [ ] 프로필: ChainID 1111/1112, `eth/68`, 포크 일정(`ProvisionalWBFTBlock` 포함)
- [ ] 헤더 `wemixheader`. 해시는 와이어 RLP의 keccak256. 골든 통과
- [ ] 봉인 검증은 하지 않는다(거버넌스 상태 필요). 후보 조건은 §4.5의 1~5번이다
- [ ] `ProvisionalWBFTBlock` 이후 요청에 `x/wbft` 사용 안내 오류
- [ ] 코어 수정과 번들, `cmd/indexer-wemix`

## V2-P4-24 `x/stablenet/feed`

- [ ] `syncnet` 사용, `eth/68`, 15 MiB, 포크 일정(`ApplepieBlock`, `BohoBlock`, 시간 포크)
- [ ] 기존 `TestGoldenKeyspaceStableNet`과 StableNet 골든이 무변경이다
- [ ] 재전파 0건과 앵커 필수가 같은 테스트로 통과한다

## V2-P4-25 실행기 모듈 (Q2 입력 후)

- [ ] `x/wbft/executor/go.mod`, `x/wemix/executor/go.mod`에 공개 replace 대상을 고정 버전으로 쓴다. 로컬 경로 금지
- [ ] 독립 빌드, `go vet`, 오프라인 EXR1 replay 테스트가 통과한다
- [ ] 루트 `go.mod`와 `go.sum`이 변하지 않는다
- [ ] `Makefile` `test-executor-<chain>` 타깃과 CI 모듈 루프를 추가한다. 실제 노드를 띄우지 않는다

## V2-P4-26 공존·동치·차등

- [ ] 네 번들을 한 테스트 바이너리에 blank import: `0x16`, KnownToken, GraphQL, JSON-RPC, 마이그레이션 네임스페이스 충돌 0건
- [ ] `TestOnlyProductsImportChains`: 교차 import 0건
- [ ] 수집 경로 동치: JSON-RPC 대 P2P 대 Era1/replay 최종 스냅샷 일치
- [ ] `0x16` 공유 픽스처가 세 체인에서 바이트 동일하게 왕복한다
- [ ] 실행 명령: `make build-all`, `go test -race ./pkg/syncnet/... ./pkg/chains/... ./x/...`
- [ ] 새 케이스 `GOMAXPROCS=1 go test -race -count=200 -run '^(...)$' ./pkg/syncnet/...` 한 번
- [ ] 성능 수치는 기록만 하고 게이트로 쓰지 않는다
- [ ] 검증 서브에이전트가 `validation.md`에 통과·실패·Skip 수와 검증하지 못한 범위를 쓴다
