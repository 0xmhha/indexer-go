# V2-P0-5: 수집 무결성과 데이터 정합성

기준 main `1d6f8eed13d281355dd34e40d5e2e8302b3f622b`. 작업 보드는
[README](../README.md)다. 근거는 설계서 2.3의 7~10번, 5.8 TB-1과 검증서 5.1의 SEC-08(`strict_decoding` 제외)이다.

## 1. 목적과 범위

악의적이거나 오작동하는 RPC 노드가 DB를 오염시키는 경로와, 저장된 값이 틀리는 버그 네 가지를 닫는다.

1. JSON-RPC 수집 경로에서 헤더의 `TxRoot`, `ReceiptRoot`, `Bloom`, `GasUsed`를 검증한다(알려진 트랜잭션 유형에 한함).
2. 블록 번호가 없거나 `uint64` 범위를 넘는 헤더를 거부한다.
3. PostgreSQL에서 `GetWBFTBlockExtraByHash`가 항상 `ErrNotFound`를 반환하는 버그를 고친다.
4. `BytecodeSize`가 주소 길이 `20`으로 저장되는 버그를 고친다.
5. StableNet 시스템 컨트랙트 바이너리 코덱의 경계 패닉과 길이 오버플로를 고친다.

범위 밖이다.

- `strict_decoding`(미지원 트랜잭션 유형 거부)은 이 작업에 넣지 않는다. 현행 기본 동작(`DecodeOpaque` 수용, `evm.go:231-235`)을 바꾸는 계약 변경이라
  별도 항목이다(설계서 5.8 TB-1). 이 작업에서 `Opaque` 트랜잭션이 있는 블록은 TxRoot 검증만 건너뛴다.
- P2P, nodefeed, era1 경로의 검증은 건드리지 않는다. 그쪽은 이미 `DeriveSha`로 검증한다
  (`pkg/chainfeed/evmdata/data.go:108`, `internal/source/nodefeed/source.go:352`). 이 작업은 JSON-RPC 경로만 맡는다.
- uncle 해시와 출금(withdrawals) 루트 검증은 하지 않는다. 본문에 uncle 헤더가 없어(`rpcBlock.Uncles`는 해시 목록) 계산할 수 없고, 출금 루트는 설계서가 정한 이번 단계 목록(TxRoot, ReceiptRoot, Bloom, GasUsed)에 없다. 다음 단계로 남긴다.
- 컨트랙트의 실제 배포 코드 크기는 구하지 않는다(3.4를 본다). 상태 조회가 필요해 `allow_pruned_state` 계약과 얽힌다.

## 2. 확인한 현행 상태

| 항목 | 확인 위치와 내용 |
| --- | --- |
| 커밋먼트 미검증 | `pkg/chains/evm/evm.go:157-210`(`DecodeBlock`)은 `head.TxHash`를 `model.Block.TxRoot`로 옮기기만 하고(`headerToModel`, `:303-304`) 트랜잭션 목록에서 다시 계산하지 않는다. `pkg/source/rpc/rpc.go:240-250`(`checkReceipts`)은 영수증 개수와 `TxHash`, `BlockHash`만 맞춘다. `DeriveSha`, `CreateBloom` 호출이 이 경로에 없다. 같은 검색에서 `DeriveSha`는 `pkg/chainfeed/evmdata`, `internal/source/nodefeed`, `x/stablenet/executor`에만 나온다. |
| 헤더 해시 검증 | `p.verifyHeaderHash`가 켜져 있으면 헤더로 계산한 해시가 보고된 해시와 같은지 본다(`evm.go:174-182`). 그러나 이는 헤더만 본다. 헤더가 정직해도 본문(트랜잭션)과 영수증(로그)은 바꿔치기할 수 있다. |
| 위조 로그 주입 경로 | `rpc.go:150-205`가 `eth_getBlockReceipts`를 받아 `checkReceipts`만 거친다. 영수증에 가짜 `Transfer` 로그를 넣어도 헤더 해시, 트랜잭션 해시 대조를 통과한다. 이 판단은 코드를 읽어서 한 것이고 위조 응답으로 실행해 보지는 않았다. 구현 단계의 RED 시험이 증명한다. |
| 블록 번호 | `evm.go:307`의 `h.Number.Uint64()`. 3.2를 본다. |
| WBFT 해시 조회 | `x/stablenet/consensus/store.go:99-112`가 `storage.BlockHashIndexKey`로 `s.db.Get`을 부른다. 이 키는 Pebble 저장소가 `pebble_model.go:39`에서 쓰는 내부 키다. PostgreSQL의 `port.KV`에는 이 키가 없어 항상 `ErrNotFound`다. `Backend`(`store.go:22-25`)가 이미 `port.BlockReader`(`GetBlockByHash`)를 포함한다. |
| `BytecodeSize` | `internal/features/address/address.go:81`의 `len(contract.Bytes())`. `contract`는 `common.Address`라서 항상 20이다. |
| 코덱 | `x/stablenet/systemcontracts/codec.go:202-297`(`DecodeProposal`), `:437-480`(`DecodeValidatorChangeEvent`), `:553-611`(`DecodeMemberChangeEvent`). 3.5를 본다. |

## 3. 항목별 작업

### 3.1 JSON-RPC 커밋먼트 검증 (SEC-08)

- 확인한 결함: 위 표와 같다. 악의적인 RPC가 헤더(해시 포함)를 정직하게 주고 영수증만 바꾸면 바뀐 로그가 `token.transfers`, `balance.native`, 알림까지 흘러간다.
- 수정 방향:
  1. 순수 함수 두 개를 `pkg/chains/evm`에 둔다(새 파일 `commitments.go`).
     - `verifyTxRoot(head *types.Header, txs []*types.Transaction) error`: `types.DeriveSha(types.Transactions(txs), trie.NewStackTrie(nil))`가 `head.TxHash`와 같은지 본다.
     - `VerifyReceipts(b *model.Block, rs []*model.Receipt) error`(공개): (a) 각 영수증의 로그로 `types.CreateBloom`을 다시 계산해 영수증 Bloom으로 삼고, 모든 영수증 Bloom의 OR이 `b.Bloom`과 같은지 본다. (b) 영수증이 있으면 마지막 `CumulativeGasUsed`가 `b.GasUsed`와 같은지, 없으면 `b.GasUsed == 0`인지 본다. (c) 모든 영수증 유형이 알려진 유형(0, 1, 2, 3, 4)이면 `types.DeriveSha(types.Receipts(...))`가 `b.ReceiptRoot`와 같은지 본다. 하나라도 모르는 유형이면 (c)만 건너뛰고 (a), (b)는 그대로 한다.
     - 불일치는 새 sentinel `ErrCommitmentMismatch`로 감싼다(`%w`). 메시지에 블록 번호와 어느 항목이 달랐는지(`tx_root`, `receipt_root`, `bloom`, `gas_used`)를 넣고 값 자체는 짧게(해시 앞 8바이트) 넣는다.
  2. `decodeTx`가 표준 유형일 때 `*types.Transaction`도 돌려주게 한다(`evm.go:219-247`의 `tx` 변수를 그대로 반환). 사용자 정의 디코더(`p.txDecoders`, 예: StableNet 0x16)와 `DecodeOpaque` 경로는 `nil`을 반환한다.
     `decodeTxs`가 모든 항목이 표준이면 `verifyTxRoot`를 부른다. 하나라도 비표준이면 TxRoot 검증을 건너뛴다(비표준 유형의 합의 인코딩을 모른다). 건너뜀은 `Debug` 로그와 카운터에 남기지 않는다(이 작업은 메트릭을 더하지 않는다. `strict_decoding` 항목이 맡는다).
  3. 트랜잭션이 없는 블록도 검사한다. `DecodeBlock`에서 `len(txs) == 0`이면 `TxRoot == types.EmptyTxsHash`, `ReceiptRoot == types.EmptyReceiptsHash`, `Bloom`이 0, `GasUsed == 0`을 확인한다.
     `rpc.go`가 트랜잭션 없는 블록에서는 영수증을 받지 않고 일찍 돌아오기 때문이다(`rpc.go:189-191`).
  4. 영수증 검증은 `checkReceipts`에서 한다. 이 함수는 `pkg/source/rpc`(체인 중립)에 있으므로 `evm`을 import하지 않고 선택 인터페이스를 쓴다:
     `pkg/chains`에 `type CommitmentVerifier interface { VerifyReceipts(b *model.Block, rs []*model.Receipt) error }`를 두고 `evm.Profile`이 구현한다.
     `Source`는 프로필을 타입 단언으로 확인한다. 구현하지 않는 프로필은 지금처럼 동작한다. 영수증 호출 두 곳(`rpc.go:195-200`의 사전 디코딩 경로와 `decodeReceipts`)이 같은 `checkReceipts`를 쓰는지 확인하고 한 곳에서만 부른다.
  5. 켜고 끄는 옵션 `evm.WithCommitmentVerification(on bool)`을 둔다. 기본값은 켜짐이다. 체인 프로필이 실제 노드의 합의 규칙과 다를 때를 위한 탈출구이며, 기본 프로필(`evm`, `stablenet`, `arc`)은 켠다.
     끄는 것은 프로필 코드에서 명시적으로 해야 하고 설정 파일로는 끌 수 없다(우회로를 운영자 설정에 두지 않는다).
  6. 표준 유형의 `types.Transaction`을 JSON에서 만든 뒤 `DeriveSha`용 합의 인코딩(`MarshalBinary`)이 헤더가 가리키는 인코딩과 같은지는 이미 `m.Hash != env.Hash` 검사(`evm.go:240-242`)가 간접으로 보증한다(해시가 인코딩의 해시다). 블롭 트랜잭션의 sidecar는 JSON에 없으므로 합의 인코딩에 영향이 없다.
- RED 시험:
  - `pkg/chains/evm/commitments_test.go`(신규, 표 기반 순수 함수 시험): `TestVerifyReceiptsRejectsForgedLog`(영수증 로그에 한 건 추가), `TestVerifyReceiptsRejectsForgedBloom`, `TestVerifyReceiptsRejectsGasUsedMismatch`, `TestVerifyReceiptsSkipsRootForUnknownType`(0x16 영수증은 root 건너뜀, bloom과 gasUsed는 검사), `TestVerifyTxRootRejectsDroppedTransaction`, `TestDecodeBlockRejectsNonEmptyRootsForEmptyBlock`, `TestDecodeBlockSkipsTxRootForOpaque`.
    입력은 `pkg/testchain`이 만든 정상 블록(헤더 근거가 `types.NewBlock`로 계산됨, `pkg/testchain/chain.go:348`)을 JSON으로 직렬화해 변조한다. `pkg/chains/evm/testdata`의 실제 Sepolia 헤더(`sepolia-header-11901474.json`)는 헤더 해시 시험에 이미 쓰인다.
  - `pkg/source/rpc/commitment_test.go`(신규): `TestSourceRejectsForgedReceiptLog`. `httptest` 프록시가 `eth_getBlockReceipts` 응답에 가짜 `Transfer` 로그를 한 건 더한다. 현재 코드는 블록과 영수증을 그대로 반환하므로 실패한다.
    `TestSourceRejectsForgedBloomAndGasUsed`, `TestSourceAcceptsHonestNode`(testchain의 모든 시나리오 블록이 통과한다. 이 시험이 현행 시나리오를 깨지 않음을 증명한다).
  - `pkg/app/ingest_integrity_test.go`(신규): `TestForgedReceiptBlockIsNotCommitted`. 위 프록시를 RPC로 삼아 `NewApp`이 한 블록을 처리하게 하면 오류로 멈추고 커서가 그대로이며 위조 로그가 `GetLogs`에 없다(DB 오염 0건).
- 동시성: `decodeTxs`는 이미 `parallelFor`로 병렬 디코딩한다(`evm.go:350-363`). `*types.Transaction` 슬라이스는 인덱스별로 채워지므로 추가 락이 필요 없다. 새 공유 상태는 없다. 병렬 경로(트랜잭션 32개 이상, `parallelDecodeMin`)에서 결과가 직렬과 같은지 `TestDecodeBlockParallelAndSerialAgree`(신규)로 확인한다.
- GREEN 기준: 위 시험 통과. `TestSourceAcceptsHonestNode`와 기존 `pkg/app` end-to-end(StableNet, Arc 시나리오 포함)가 통과한다. `TestGolden*`, `TestPostgresMatchesPebble`의 기댓값은 바뀌지 않는다.
- 남는 위험: 실제 메인넷과 테스트넷 노드에 대한 검증(`TestLiveRPCFramework` 등 opt-in)은 이 샌드박스와 이번 범위(HOLD)에서 돌리지 못한다. 체인마다 헤더의 `ReceiptHash`가 geth 규칙과 다르면 정상 블록이 거부된다.
  완화책은 두 가지다. 비표준 영수증 유형은 root 검증을 건너뛰고, 프로필 옵션으로 끌 수 있다. 오케스트레이터는 머지 전에 사용자가 opt-in live 시험을 직접 돌릴지 정하게 한다.

### 3.2 블록 번호 방어

- 확인한 결함: `pkg/chains/evm/evm.go:307`(`headerToModel`)의 `h.Number.Uint64()`. 호출 경로가 둘이다.
  - JSON 경로(`DecodeBlock`): `types.Header`의 JSON 해석기가 `number` 필드 누락을 거부하는 것으로 알고 있으나, go-ethereum 모듈 소스를 이 샌드박스에서 열지 못해 확인하지 못했다. 거부한다면 nil 패닉은 이 경로에서 닿지 않는다.
    그러나 `number`가 `uint64`를 넘는 큰 값(`0x10000000000000001`)이면 `big.Int.Uint64()`가 하위 64비트를 조용히 반환한다. 블록 번호가 1이 되어 다른 높이의 데이터로 취급된다.
  - 바이너리 경로(`DecodeBlockRLP`, `binary.go:69-...`)도 `headerToModel`을 쓴다. 같은 오버플로가 가능하다.
  - 이미 막혀 있는 곳: `header.go:131`, `:152`는 `h.Number == nil || !h.Number.IsUint64()`를 검사한다. `DecodeBlock`과 `DecodeBlockRLP`만 빠져 있다.
- 수정 방향: `header.go`의 검사를 `headerNumber(h *types.Header) (uint64, error)` 함수로 뽑아 세 곳(`header.go` 두 곳, `DecodeBlock`, `DecodeBlockRLP`)이 같은 것을 쓴다. `DecodeBlock`은 `headerToModel`을 부르기 전에, 해시 검증 전에 확인한다(해시 계산이 `Number`를 쓰기 때문이다).
  `headerToModel`은 번호를 인자로 받거나 검증된 헤더만 받는다고 doc comment에 적는다.
- RED 시험: `pkg/chains/evm/evm_test.go`에 `TestDecodeBlockRejectsOversizedNumber`(`number: 0x10000000000000001` → `ErrInvalidHeaderNumber`(신규 sentinel)). 현재는 오류 없이 번호 1을 반환하므로 실패한다.
  `TestDecodeBlockRejectsMissingNumber`(`number` 필드 없음 또는 `null`)는 방어선이 이미 있으면 처음부터 통과한다. 그 경우 "회귀 시험으로 분류"라고 `progress.md`에 적고 설계서의 nil 패닉 주장은 Not confirmed로 보고한다.
  `TestDecodeBlockRLPRejectsOversizedNumber`(RLP 인코딩한 큰 번호).
- GREEN 기준: 위 시험 통과, 기존 `evm_test.go`, `header_test.go`, `binary_test.go` 통과.

### 3.3 `GetWBFTBlockExtraByHash` PostgreSQL 버그

- 확인한 결함: 2장 표와 같다. 호출 경로는 GraphQL(`x/stablenet/consensus/api/resolvers_wbft.go:66`)과 JSON-RPC(`x/stablenet/consensus/api/jsonrpc.go:89`)다. PostgreSQL 배포에서 해시로 WBFT 정보를 조회하면 항상 "없음"이다.
- 수정 방향: `Store.GetWBFTBlockExtraByHash`가 `s.db.GetBlockByHash(ctx, blockHash)`를 부르고 그 블록의 `Number`로 `GetWBFTBlockExtra`를 부른다. `ErrNotFound`는 그대로 `port.ErrNotFound`로 돌려준다. `storage.BlockHashIndexKey`와 `storage.DecodeUint64` import를 지운다(Pebble 내부 키 의존 제거).
- RED 시험: `x/stablenet/consensus/store_test.go`에 `TestGetWBFTBlockExtraByHashUsesBlockReader`. `Backend` 가짜 구현이 `Get`은 `BlockHashIndexKey`에 대해 `ErrNotFound`를 주고 `GetBlockByHash`는 블록을 주게 만들면(PostgreSQL 모양) 현재 코드는 `ErrNotFound`를 반환해 실패한다.
  `TestGetWBFTBlockExtraByHashUnknownHash`(블록이 없으면 `ErrNotFound`). 기존 `TestPebbleStorage_GetWBFTBlockExtraByHash`는 그대로 통과해야 한다.
  PostgreSQL 실물 검증: `x/stablenet/bundle/e2e_test.go`에 해시로 조회하는 시험을 더한다(`make test-postgres`에서 `INDEXER_TEST_DRIVER=postgres`로 돈다. Pebble에서도 돈다).
- GREEN 기준: 위 시험 통과, `make test-postgres`에서 새 e2e 시험이 `PASS`(Skip이 아님을 `-v`로 확인).

### 3.4 `BytecodeSize`

- 확인한 결함: `internal/features/address/address.go:81`. `len(contract.Bytes())`는 주소 20바이트의 길이다. 모든 컨트랙트 생성 기록이 `bytecodeSize: 20`을 가진다. 그 값을 GraphQL(`resolvers_address.go:790`)과 JSON-RPC(`methods_address.go:530`)가 노출한다.
  `port.ContractCreation.BytecodeSize`의 주석은 "배포된 바이트코드 크기"다(`pkg/core/port/address_index.go:17`).
- 수정 방향: 블록 데이터만으로 알 수 있는 값을 쓴다. 생성 트랜잭션(`tx.To == nil`)의 입력 길이 `len(tx.Input)`(init code 크기)다. 배포된 런타임 코드 크기는 상태 조회(`eth_getCode`)가 필요해 이 작업에 넣지 않는다(1장).
  주석 한 줄로 의미를 바로잡는다: 필드의 doc comment를 "생성 트랜잭션 입력(init code)의 바이트 수"로 고치고 `address.go`의 `// simplified, as before` 주석을 지운다.
  JSON 필드 이름 `bytecodeSize`와 타입(`int`)은 바꾸지 않는다. 의미가 바뀌는 점은 `docs/`의 해당 API 설명에 한 줄로 적는다.
- RED 시험: `internal/features/address/creation_test.go`에 `TestCreationRecordsInputLengthAsBytecodeSize`. 입력이 4,096바이트인 생성 트랜잭션의 `SaveContractCreation` 호출 인자 `BytecodeSize`가 4096이어야 한다. 현재는 20이므로 실패한다. 기존 `creationProbe`를 확장해 인자를 기록한다.
- 기존 DB: 이미 저장된 `20` 값은 자동으로 바뀌지 않는다. 재색인이 필요하다고 문서에 적는다(마이그레이션을 만들지 않는다. 디스크 포맷과 운영 DB는 HOLD다).
- GREEN 기준: 위 시험 통과, `porttest`의 `BytecodeSize` 고정값(100, 200 등)은 저장소 왕복 시험이므로 영향이 없다. `TestGolden*`이 바뀌지 않는지 확인한다(`pkg/app/testdata/golden`에 이 값이 있으면 보고하고 멈춘다. 기대 파일을 마음대로 갱신하지 않는다).

### 3.5 `systemcontracts/codec.go` 경계 패닉과 오버플로

- 확인한 결함: 가변 길이 필드 뒤에서 남은 길이를 검사하지 않고 슬라이스한다. 앞쪽의 최소 길이 검사(`:203`, `:438`, `:554`)는 고정 필드만 센다.
  - `DecodeProposal`: `proposalIDLen`(`:222`)은 `offset+int(len) > len(data)`로 검사하지만(`:226`) `uint64`를 `int`로 바꾸면 64비트에서 `2^63` 이상이 음수가 된다. 음수이면 검사가 통과하고 `data[offset : offset+int(len)]`가 패닉한다.
    `callDataLen`(`:247-252`)은 통과하면 `make([]byte, callDataLen)`이 거대한 크기로 할당될 수 있다(`uint64` 그대로 넣는다). `memberVersionLen`(`:259-263`)도 같다.
    `proposal.Proposer`(`:236`), `ActionType`(`:240`)은 가변 필드 뒤에서 `data[offset:offset+20]`, `data[offset:offset+32]`를 검사 없이 읽는다. `RequiredApprovals` 등 `uint32` 필드와 `Status`(`:272-285`), `hasExecutedAt := data[offset]`(`:289`)도 같다.
  - `DecodeValidatorChangeEvent`: `actionLen`(`:458-464`)이 같은 오버플로이고, 가변 `action` 뒤의 `hasOldValidator := data[offset]`(`:467`)는 `offset == len(data)`일 때 패닉한다.
  - `DecodeMemberChangeEvent`: `:580-587`이 같다.
  - 입력은 로컬 DB에 저장된 값이다. 외부에서 직접 오지 않으므로 심각도는 "저장소 손상 또는 다른 버전이 쓴 값을 읽을 때의 패닉과 OOM"이다. 설계서의 "높음"을 그대로 따르되 위협은 이렇게 한정한다.
- 수정 방향(최소 변경이되 한 곳에서 검사한다): `codec.go`에 비공개 커서 타입을 둔다.
  `type reader struct{ data []byte; off int }`와 메서드 `next(n int) ([]byte, error)`(남은 길이 확인), `u8()`, `u32()`, `u64()`, `lenPrefixed() ([]byte, error)`(`uint64` 길이를 읽고 `n > uint64(len(remaining))`이면 오류, 그 뒤에 `int`로 변환).
  세 디코더를 이 커서로 다시 쓴다. 인코딩 형식과 오류 문구(`data too short`, `invalid ... length`)는 가능한 한 유지한다. 모든 읽기는 오류를 반환한다. `make`는 `lenPrefixed`가 이미 남은 길이 이하임을 확인한 뒤에만 한다.
  남은 바이트가 있는 입력(후행 데이터)은 지금처럼 허용한다(형식 변경을 피한다). 허용 여부를 시험으로 고정한다.
- RED 시험: `x/stablenet/systemcontracts/codec_bounds_test.go`(신규).
  - `TestDecodersNeverPanicOnTruncation`: 정상 인코딩 세 종류를 만든 뒤 길이 0부터 `len-1`까지 모든 접두를 자른 입력을 디코더에 넣는다. `require.NotPanics`이고 오류(또는 유효한 결과)여야 한다. 현재는 일부 길이에서 패닉하므로 실패한다.
  - `TestDecodersRejectHugeLengthFields`: 길이 필드를 `0xFFFFFFFFFFFFFFFF`, `1<<63`, `1<<32`, `남은 길이+1`로 바꾼 입력. 오류여야 하고 할당이 입력 크기를 넘지 않는다(`testing.AllocsPerRun` 대신 바이트 상한을 `runtime.MemStats`로 비교하지 않는다. 플레이키하다. 대신 오류 반환과 소요 시간 < 100ms로 단언한다).
  - `TestDecodersAcceptValidRoundTrip`: 기존 인코더 왕복. 표 기반.
  - 원시 Go fuzz 타깃 `FuzzDecodeSystemContractCodec`(`codec_fuzz_test.go`)을 시드 코퍼스(정상 인코딩, 위 변조본)와 함께 둔다. 일반 `go test`는 시드만 돌린다. 30초 `-fuzz` 실행은 Tier 3 몫이라 이 작업의 게이트가 아니다.
- GREEN 기준: 위 시험 통과, 기존 `codec_test.go`, `events_test.go`, `parser_test.go` 통과. 저장소 코덱의 키 순서 시험(`key_order_test.go`)과 충돌 시험이 바뀌지 않는다.

## 4. Not confirmed

- 3.2의 "`h.Number == nil` 패닉": JSON 경로에서 nil에 닿는지 확인하지 못했다(go-ethereum 소스를 열지 못했다). 닿지 않을 가능성이 높다. 확인된 결함은 범위를 넘는 번호의 조용한 절단이다.
  RED 시험이 결과를 알려 준다.
- SEC-08의 "미지원 `txType: 0x77` → `Opaque` 수용 + 경고·메트릭 기록": 현행은 수용만 하고 경고와 메트릭이 없다. 경고와 메트릭, 그리고 `strict_decoding`은 별도 계약 변경 항목이라 이 작업에 넣지 않았다.
- "`DecodeOpaque`의 무검증 해시·송신자 수용"(설계서 TB-1)은 확인된 사실이다(`evm.go:268-295`). 같은 이유로 이 작업은 건드리지 않는다.

## 5. 관련 불변 계약과 건드리면 안 되는 것

- INV-3: 실행 저널과 잔액 정본을 건드리지 않는다. 이 작업은 수집 단계의 검증이다.
- INV-4: `final NEW canonical → fence → COMMIT → exact ACK` 순서에 영향이 없다. 검증 실패는 블록이 쓰기 단계에 도달하기 전에 오류로 끝난다.
- INV-5: `pkg/fetch/writer.go`의 `BeginBlock` 단독 호출을 건드리지 않는다. 검증 실패 블록은 쓰기 명령에 들어가지 않는다.
- INV-7: `pkg/source/rpc`는 체인 중립이다. `evm`이나 `x/<chain>`을 import하지 않는다(선택 인터페이스로만 연결한다). `x/stablenet/consensus`가 `pkg/storage`의 Pebble 키를 더는 쓰지 않게 되는 방향이라 결합이 줄어든다.
- INV-2: 검증은 이미 받은 응답을 검사할 뿐 RPC 호출을 늘리지 않는다.
- 골든(`pkg/app/testdata/golden`), 스키마와 메서드 스냅샷, 포트 계약(`porttest`) 기댓값을 바꾸지 않는다.
- `strict_decoding`을 코드나 설정에 넣지 않는다.

## 6. 다른 P0 작업과의 겹침

이 작업의 파일은 다른 P0 작업과 겹치지 않는다.

| 파일 | 비고 |
| --- | --- |
| `pkg/chains/evm/*`, `pkg/chains/profile.go`, `pkg/source/rpc/rpc.go` | 이 작업만 고친다. |
| `x/stablenet/consensus/store.go`, `x/stablenet/systemcontracts/codec.go` | 이 작업만 고친다. |
| `internal/features/address/address.go`, `pkg/core/port/address_index.go`(주석) | 이 작업만 고친다. |
| `pkg/app/ingest_integrity_test.go` | 신규 파일이다. |

단, `pkg/app`의 시험 시간이 길어서 P0-3, P0-6의 `pkg/app` 시험과 같은 CI 실행을 공유한다. 병렬 브랜치 사이에 충돌은 없다.

## 7. 검증 명령

```bash
go build ./... && go vet ./...
go test -count=1 ./pkg/chains/... ./pkg/source/... ./x/stablenet/consensus/... ./x/stablenet/systemcontracts/... ./internal/features/address/...
go test -count=1 ./pkg/app -run '^(TestForgedReceiptBlockIsNotCommitted|TestGolden|TestSchemaSnapshot|TestMethodsStayServed)'
make test-chain CHAIN=stablenet
make test-chain CHAIN=arc
make test-postgres        # 3.3의 PostgreSQL e2e와 TestPostgresMatchesPebble
GOTOOLCHAIN=go1.26.8 make lint
make test-ci-short
```

- PostgreSQL이 필요하다: 3.3의 e2e 시험과 `TestPostgresMatchesPebble`(`make test-postgres`는 일회용 컨테이너와 `fsync=on`을 쓴다).
- `-count=200`: 새 공유 상태가 없으므로 해당하지 않는다. 3.1의 병렬 디코딩 일치 시험은 `-race`로 한 번 돌린다(`go test -race -run '^TestDecodeBlockParallelAndSerialAgree$' ./pkg/chains/evm`).
- 증거: RED 실패 출력, GREEN 통과 출력, `TestSourceAcceptsHonestNode`가 모든 시나리오를 통과한 것, `make test-postgres`의 `-v` 출력(Skip 0).
- 실행하지 않는 것: opt-in live RPC 시험(`TestLiveRPCFramework` 등)은 HOLD라 돌리지 않는다. 이 범위를 `validation.md`에 "검증하지 않은 범위"로 적는다.
