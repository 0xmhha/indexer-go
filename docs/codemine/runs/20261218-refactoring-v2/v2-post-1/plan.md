# V2-POST-1: RPC 블록의 커밋먼트 검증

기준 main `7951f5e1`. 작업 보드는 [README](../README.md), 실행 목록은 [checklist](checklist.md)다.
[P0-5 계획서](../v2-p0-5/plan.md) 3.1절의 초안은 참고만 했다. 아래 설명과 파일:줄은 기준 main에서 다시 확인했다.

## 1. 결정과 범위

2026-12-29에 정했다(D32).

- RPC로 읽은 블록은 저장하기 전에 `TxRoot`, `ReceiptRoot`, `Bloom`, `GasUsed`를 다시 계산해 헤더와 비교한다.
- 하나라도 다르면 블록을 거부한다. 아무것도 저장하지 않고 같은 높이를 다시 시도한다. 지금의 `ErrInconsistentReceipts`와 같은 취급이다.
- 다시 계산하는 규칙은 원본 인코딩 경로(`pkg/chainfeed/evmdata`)와 공유한다.
- 거래 유형을 모두 아는 profile(`stablenet`, `arc`)은 모르는 유형의 거래가 있는 블록을 거부한다(3.4). 그러지 않으면 `type` 필드 하나만 바꿔도 루트 검사가 꺼진다. generic `evm` profile은 루트만 건너뛴다.
- 다른 노드에 물어보는 방식은 고르지 않았다. 나중에 더할 수 있다. 경고만 남기고 저장하는 방식도 고르지 않았다.

범위 밖이다.

- 출금 루트와 uncle 해시(5.3).
- 영수증의 파생 필드(5.4).
- declared 모드, era1 경로, IPC 피드(2절).
- 설정 항목 `strict_decoding`. 코드에 아직 없고 이번에도 만들지 않는다(3.4).

## 2. 지금 확인하는 것

| 경로 | 지금 확인하는 것 | 확인하지 않는 것 |
| --- | --- | --- |
| 블록 디코딩 `Profile.DecodeBlock` | 헤더 해시(`pkg/chains/evm/evm.go:215`), 거래 해시(`:285`)와 sender, 0x16의 해시(`pkg/chains/capabilities/feedelegation/decode.go:100`) | 거래 목록이 헤더의 `TxRoot`와 맞는지 |
| 모르는 거래 유형 | 없다. 노드가 준 해시와 sender를 그대로 쓰고 `Opaque`를 켠다(`evm.go:276`, `:313-337`) | 전부 |
| 배치 읽기 `BlockWithReceipts`(`pkg/source/rpc/rpc.go:143`) | 요청한 높이(`:129`), 영수증 개수, `TxHash`, `BlockHash`(`checkReceipts`, `:246`) | 영수증 루트, bloom, 누적 가스, 로그 |
| 블록별 `eth_getBlockReceipts`와 거래별 영수증(`Receipts`, `:223`, `receiptsJSON`, `:260`) | 위와 같다 | 위와 같다 |
| 거래가 없는 블록(`rpc.go:200`, `:224`) | 영수증을 읽지 않고 빈 목록을 돌려준다 | 헤더의 루트와 `GasUsed`가 정말 빈 값인지 |
| `Block`, `BlockAt`(`rpc.go:118`, `pkg/fetch/fetched.go:116`) | 블록 디코딩의 검사 | 영수증을 읽지 않는다 |
| `HashAt`(`rpc.go:100`) | 해시만 읽는다 | 해당 없음 |
| declared 모드(`pkg/source/rpc/logs.go:60`, `:109`, `:170`) | 헤더 해시, 로그의 블록 해시와 번호 | 거래 목록을 비우고 디코딩하므로(`:175`) 루트를 계산할 수 없다 |
| replay(`rpc.record_dir` 기록) | RPC 경로를 그대로 지난다 | RPC 경로와 같다 |
| era1(`internal/source/era/source.go:95`) | 영수증 개수와 타입(`DeriveReceipts`) | 헤더의 루트 |
| 원본 인코딩(`evmdata.DecodeBounded`, `pkg/chainfeed/evmdata/data.go:250`) | 거래 루트와 uncle, 출금 루트, 영수증 타입, 영수증 루트, 누적 가스, bloom(`:335-379`) | 없다 |
| IPC 피드(`internal/source/nodefeed/source.go:178`, `:185`) | 거래 루트와 영수증 루트 | 이 계획에서 다루지 않는다 |

거래와 그 영수증을 함께 빼면 개수와 해시 대조를 통과한다. 로그를 바꿔도 통과한다.
이 작업의 RED 테스트가 두 경우를 현행 코드에서 먼저 보인다.

## 3. 설계

### 3.1 공유 규칙의 위치

`pkg/chains` 패키지에 `commitment.go`를 더한다. 새 패키지를 만들지 않는다.

- `pkg/source`와 `pkg/chainfeed`는 체인에 중립인 디렉터리다(`pkg/chains/coupling_test.go:17`).
  `pkg/chains/` 아래의 어떤 패키지도 import할 수 없다(`coupling_check_test.go:15`, `:62`). `pkg/chains` 자체는 import할 수 있다.
- `make check-ast`에서 `pkg/chains`는 capabilities 컨텍스트다(`scripts/check_ast_boundaries.py:43`). ingestion은 이 컨텍스트를 import할 수 있다.
  `pkg/chains`는 kernel(`pkg/core/model`)만 import하면 되고 지금도 그렇다. 게이트와 기준선은 바꾸지 않는다.
- `evmdata`는 이미 `pkg/chains`를 import한다.

```go
type Commitment string // "tx_root", "gas_used", "bloom", "receipt_root"

var ErrCommitmentMismatch = errors.New("chains: block data does not match its header")

// gas_used 불일치의 두 원인. CommitmentError.Cause에 담긴다. CommitmentError는
// Is로 ErrCommitmentMismatch와 맞고 Unwrap으로 Cause를 내놓는다.
var (
	ErrDecreasingGas = errors.New("chains: cumulative receipt gas decreases")
	ErrGasUsedTotal  = errors.New("chains: receipt gas does not add up to the header gas used")
)

// 불일치가 아니다. ErrCommitmentMismatch를 감싸지 않는다.
var ErrUnsupportedTxType = errors.New("chains: unsupported transaction type")

type UnsupportedTxTypeError struct { // errors.Is(err, ErrUnsupportedTxType)
	Number uint64
	Type   uint8
	TxHash common.Hash // 노드가 알려 준 값
}

type CommitmentError struct { // errors.Is(err, ErrCommitmentMismatch)
	Number     uint64
	Commitment Commitment
	Reason     string // computed and header values
	Cause      error  // ErrDecreasingGas, ErrGasUsedTotal 또는 nil
}

// 두 경로가 함께 쓰는 규칙
func ListRoot(items [][]byte) common.Hash
func CheckTxRoot(b *model.Block, encoded [][]byte) error
func CheckReceiptRoot(b *model.Block, encoded [][]byte) error
func CheckGasUsed(b *model.Block, rs []*model.Receipt) error // 누적 가스가 줄지 않고 마지막 값이 GasUsed
func CheckBloom(b *model.Block, rs []*model.Receipt) error   // 영수증 bloom의 OR
func CheckLogsBloom(rs []*model.Receipt) error               // 로그로 계산한 bloom이 영수증 bloom과 같다
func EncodeReceipt(typ uint8, r *model.Receipt) ([]byte, error)

// RPC 경로가 호출하는 진입점
type CommitmentReport struct {
	Skipped      []Commitment
	UnknownTypes []uint8
}

type CommitmentRules struct {
	RefuseUnknownTxTypes bool
}

func VerifyCommitments(b *model.Block, rs []*model.Receipt, rules CommitmentRules) (CommitmentReport, error)
```

`VerifyCommitments`는 먼저 3.4의 거부 조건을 본다. 그 다음 `tx_root`, `gas_used`, `bloom`, `receipt_root` 순서로 비교한다.
bloom이나 가스만 어긋나도 오류에 그 이름이 남게 하려는 순서다.

### 3.2 `evmdata`를 옮기는 방법

동작을 바꾸지 않는다.

- `rootBounded`(`data.go:86`)는 항목의 형식 검사를 그대로 두고 마지막의 `DeriveSha`만 `ListRoot`로 바꾼다.
- `DecodeBounded`의 누적 가스와 bloom 반복문을 `CheckGasUsed`, `CheckBloom` 호출로 바꾼다.
- 검사 순서(영수증 타입, 거래 루트와 uncle, 출금, 영수증 루트, 파생, 가스와 bloom)와 오류 문자열은 그대로 둔다.
  nil 영수증과 bloom 길이 검사는 `evmdata`에 남겨 `ErrCaptureIncomplete`, `ErrCaptureInvalid`를 유지한다.
- 지금 `evmdata`의 가스 오류 문자열은 둘이다(`data.go:368`, `:379`). `errors.Is`로 고른다. 오류 문자열은 해석하지 않는다.
  `ErrDecreasingGas`면 `evmdata: decreasing receipt gas`, `ErrGasUsedTotal`이나 bloom 불일치면 `evmdata: gas/bloom mismatch`다.
- 지금은 한 반복문이 영수증마다 nil, 감소, bloom 길이를 차례로 본다. 옮기면 nil과 길이를 모든 영수증에 먼저 본다.
  거부하는 입력은 같다. 결함이 둘 이상인 입력은 보고하는 오류가 달라질 수 있다.
- 영수증 루트는 원본 바이트로 계산한다. `evmdata`는 `EncodeReceipt`를 쓰지 않는다.
- IPC 피드의 `consensusListRoot`(`source.go:334`)는 이번에 옮기지 않는다.

옮기기 전에 거부 사례를 고정하는 테스트를 먼저 더한다. 옮기기 전후에 모두 통과해야 한다.

### 3.3 JSON에서 합의 인코딩을 얻는 방법

**거래.** 다시 인코딩하지 않는다. 모델의 `Transaction.Raw`를 쓴다(`pkg/core/model/model.go:84`).

- 표준 유형은 `gethconv`가 채운다(`pkg/core/gethconv/gethconv.go:187`).
- 0x16은 `feedelegation`이 채운다(`decode.go:168`).
- 둘 다 `Raw`를 만든 필드로 해시를 계산해 노드가 준 해시와 비교한다. 그래서 `Raw`는 검증된 값이다.
- `WithTxDecoder`로 더한 디코더는 정식 인코딩을 `Raw`에 넣어야 검증을 받는다.
- `DecodeOpaque`는 `Raw`를 비운다.

**영수증.** 모델의 `Status`, `CumulativeGasUsed`, `Bloom`, `Logs`(주소, topic, data)로 만든다.

- 형식은 `rlp([status, cumulativeGasUsed, bloom, logs])`이고, 타입이 있으면 타입 바이트를 앞에 붙인다. status는 성공이 `0x01`, 실패가 빈 값이다.
- go-ethereum의 `Receipts.EncodeIndex`는 쓸 수 없다. 모르는 타입이면 타입 바이트만 쓴다(v1.16.5 `core/types/receipt.go:369-377`). 0x16이 여기에 해당한다.
- 영수증 타입(`model.Receipt.Type`)이 거래 타입과 다르면 `receipt_root` 불일치로 거부한다. `evmdata`의 규칙과 같다. 루트를 비교하는 블록에서만 본다.
- RPC 소스는 비교하기 전에, 타입이 없거나 0인 영수증에 그 거래의 타입을 넣는다. 타입을 빼고 답하는 노드가 있다.
  `receipt_root`는 넣은 타입으로 계산한다. 0이 아닌 다른 타입은 그대로 두어 거부한다. `pkg/chains`의 규칙은 바꾸지 않는다.
  검증을 끈 profile에서도 넣는다.
- `EncodeReceipt`는 다음을 거부한다. `Status`가 0이나 1이 아닌 영수증, 타입이 `0x80` 이상인 값(EIP-2718의 타입 바이트는 `0x7f`까지다), nil 영수증, nil 로그, 길이가 256이 아닌 bloom.

**profile 인터페이스.** 인코딩을 얻는 데는 필요 없다. 지금 모델이 필요한 값을 모두 가지고 있다.
`WithReceiptDecoder`로 바꾼 디코더는 위 네 값을 채워야 한다. 이 조건을 문서와 doc comment에 적는다.

### 3.4 인코딩을 모를 때

모르는 거래는 `Opaque`이거나 `Raw`가 빈 거래다. 처리는 profile이 거래 유형을 모두 아는지에 따라 다르다.

| profile | 모르는 거래가 있는 블록 |
| --- | --- |
| `stablenet`, `arc` | 블록을 거부한다. 아무것도 저장하지 않고 같은 높이를 다시 시도한다 |
| generic `evm`, 선언하지 않은 profile | `tx_root`와 `receipt_root`만 건너뛴다(기본값) |

**선언하는 곳.** `pkg/chains/profile.go`에 `CommitmentProfile`과 나란히 선택 인터페이스 하나를 둔다.

```go
type KnownTxTypesProfile interface{ RefusesUnknownTxTypes() bool }
```

`evm.WithUnknownTxTypesRefused()`를 `stablenet.New()`와 `arc.New()`만 넘긴다(`x/stablenet/profile.go:48`, `x/arc/profile.go:25`).
인터페이스가 없거나 `false`면 건너뛴다. 3.6으로 검증을 끈 profile은 거부도 하지 않는다.

**오류.** `*chains.UnsupportedTxTypeError`다. 이 버전이 읽을 수 없는 유형이라 헤더와 비교하지 못했다는 뜻이다. 그래서 `ErrCommitmentMismatch`와 나눈다.
원인은 둘 가운데 하나다. 체인에 새 유형이 생겼거나 노드의 답이 틀렸다. 오류만으로는 구분할 수 없으므로 문구에 둘 다 담는다.

> chains: block N: this version does not support transaction type 0xNN (tx 0x...): the chain needs a newer indexer or the node's answer is wrong; the block is tried again

`WithTxDecoder`의 디코더가 `Raw`를 채우지 않아도 이 오류가 난다.

**보이는 곳.** `fetchJob`의 오류 로그와 메트릭 `indexer_block_commitment_unsupported_tx_types_total{tx_type}`다. 메트릭은 시도마다 1 늘어난다. 유형 번호는 최대 256가지라 label 값이 제한된다.

**비용.** 새 거래 유형을 더하는 hard fork가 오면 인덱서는 그 유형이 처음 담긴 블록에서 멈춘다. 업그레이드해야 이어 간다. 설정으로 넘어갈 수 없다.
4.1처럼 계속 다시 시도한다. gap recovery에서는 4.4처럼 프로세스가 끝난다.

**지금의 다른 경로와 비교.**

- 원본 인코딩 경로는 모르는 유형을 이미 거부한다(`ErrUnsupportedBinary`, `pkg/chains/evm/binary.go:138`).
- 모르는 헤더 필드 구성도 이미 거부한다. 원본 헤더는 필드 수로 거부한다(`pkg/chains/evm/header.go:193`). JSON 헤더에 해시 대상 필드가 늘면 `ErrHashMismatch`가 난다.
- JSON 거래만 모르는 유형을 받아 왔다. `stablenet`과 `arc`는 이번에 나머지 경로와 같아진다.

**`strict_decoding`과의 관계.** 설계서 5.8 TB-1과 검증서 SEC-08은 모르는 유형을 거부하는 opt-in 설정(기본 `false`)을 별도 항목으로 둔다. P0-5는 넣지 않았고 코드에 없다.
이번 변경은 두 profile에서 같은 거부를 설정 없이 켠다. 설정은 만들지 않는다. 나중에 만든다면 generic `evm`에서 `RefusesUnknownTxTypes`를 켜는 값이 된다.

**외부 profile.**

- `examples/chainprofile`은 `arc.New()`의 `*evm.Profile`을 embed한다. 메서드가 승격되므로 **거부한다**. `Detect`를 바꿔도 같다. 예제에 `_ chains.KnownTxTypesProfile = (*Profile)(nil)`을 더해 드러낸다.
- `chains.Profile` 인터페이스를 필드로 감싸면 선택 인터페이스가 전달되지 않는다. 직접 구현하지 않으면 건너뛴다.
- `evm.New`로 새로 만들고 옵션을 주지 않으면 건너뛴다.
- 만들어진 Arc profile에는 디코더를 더할 수 없다. Arc에 거래 유형을 더하는 프로젝트는 `DecodeBlock`을 덮어써 `Raw`를 채운다. 그러지 않고 받으려면 `RefusesUnknownTxTypes`를 덮어써 `false`를 돌려준다.

**건너뛰는 profile의 규칙.**

> 블록에 모르는 거래가 하나라도 있으면 그 블록의 `tx_root`와 `receipt_root`를 비교하지 않는다. `gas_used`와 `bloom`은 비교한다. 이때 영수증마다 로그로 bloom을 다시 계산해 영수증의 bloom과도 비교한다.

- 모르는 유형은 영수증의 합의 형식도 알 수 없다. 표준 형식에 필드를 더한 체인에서는 정상 블록의 루트가 맞지 않는다. generic profile은 그런 체인도 읽으므로 거부하지 않는다.
- `gas_used`와 `bloom`은 모든 영수증 JSON에 있는 표준 필드만 쓴다.
- 루트를 비교한 블록에서는 영수증의 bloom과 로그가 함께 루트에 묶인다. 루트를 건너뛰면 영수증 bloom의 OR만으로는 로그가 헤더와 이어지지 않는다. 그래서 `CheckLogsBloom`을 이 블록에만 더한다.
- 그래도 로그의 data, 로그의 개수와 순서, 거래 목록은 헤더와 맞는지 확인되지 않는다. bloom은 주소와 topic이 들어 있을 수 있다는 것만 말해 준다. 노드가 거래를 모르는 유형으로 알려 주는 경우에도 같다. 문서에 그대로 적는다.

운영자는 다음으로 안다.

- 메트릭 `indexer_block_commitment_unverified_total{commitment}`가 블록마다 늘어난다.
- 거래 유형마다 source에서 한 번 경고 로그를 남긴다. 높이와 유형 번호를 담는다. 멀티체인은 체인마다 source가 따로다.
  `rpc.Source`에는 logger가 없으므로 `SetLogger`를 더하고 `pkg/app/app_bootstrap.go:90` 뒤에서 연결한다.
- 경고한 유형의 기록은 `rpc.Source`의 `sync.Map`이고 `LoadOrStore`로 쓴다. 여러 fetch goroutine이 함께 읽고 쓴다. logger는 fetch가 시작하기 전에 한 번만 설정한다.

declared 모드는 루트를 비교할 수 없고 거래도 읽지 않는다. 거부도 하지 않는다. 시작할 때 그 사실을 한 번 기록한다.

### 3.5 호출 위치

`pkg/source/rpc/rpc.go`의 한 함수가 `checkReceipts` 다음에 `VerifyCommitments`를 호출한다. 다음 세 곳이 그 함수를 지난다.

- 배치 경로의 마지막 `checkReceipts`.
- `decodeReceipts`(`:236`). 블록별 읽기와 거래별 fallback이 여기를 지난다.
- 거래가 없는 블록의 조기 반환(`:200`, `:224`). 빈 루트, 빈 bloom, 가스 0인지 확인한다.

`decodeBlock`(`:129`)에는 넣지 않는다. declared 모드의 헤더가 거래 목록을 비운 채 이 함수를 지난다.
`Block`과 `BlockAt`에도 넣지 않는다. 이 결과는 저장하지 않고, 헤더 해시는 이미 확인한다.

### 3.6 끄는 방법

2026-12-29에 정했다. profile에서 코드로만 끌 수 있게 한다. 설정 항목은 만들지 않는다.

- `evm.WithCommitmentCheck(false)`와 선택 인터페이스 `chains.CommitmentProfile`(`VerifiesCommitments() bool`)을 둔다.
- 인터페이스를 구현하지 않은 profile은 검증한다. 기본값은 켜짐이다.
- `evm`, `stablenet`, `arc`는 끄지 않는다.
- 꺼진 profile로 시작하면 경고 로그를 남긴다.

근거는 셋이다.

1. 규칙이 다른 체인을 붙이려면 어차피 profile 코드를 써야 한다.
2. 설정 항목은 장애를 넘기려고 끄고 다시 켜지 않는 일이 생긴다.
3. 헤더 해시 검사도 같은 방식이다(`WithHeaderHashCheck`, `pkg/chains/evm/evm.go`).

비용도 있다. 이미 빌드한 바이너리에서 정상 블록이 거부되면 운영자는 끌 수 없다.
새 빌드를 받을 때까지 그 높이에서 멈춘다.

## 4. 불일치가 났을 때

### 4.1 흐름

- 오류는 `*chains.CommitmentError`이고 `source: block N:`로 감싼다. `rpc` 소스가 돌려주므로 writer까지 가지 않는다.
- `fetchJob`(`pkg/fetch/scheduler.go:158`)이 `MaxRetries`번 다시 읽는다. 대기 시간은 `RetryDelay`의 2배씩이다(`:163`).
  앱의 값은 3번이고, 지연은 5초, `chunk_size: 1`이면 200ms다(`pkg/app/app_bootstrap.go:446-461`).
- 모두 실패하면 파이프라인은 가장 낮은 실패 높이에서 멈춘다. 그 아래 블록은 저장된다.
- live loop는 `Failed to fetch batch`를 기록하고 `RetryDelay` 뒤에 같은 batch를 처음부터 다시 읽는다(`pkg/fetch/fetcher.go:403`).
  저장한 블록은 writer가 건너뛴다(`pkg/fetch/writer.go:193`). 한 주기는 기본 지연에서 약 40초다.
- acquisition queue를 쓰면 queue를 버리고 저장한 cursor부터 다시 시작한다(`pkg/fetch/acquisition.go:295`, `:320`).
- 노드가 올바르게 답하면 다음 시도에서 이어 간다. 프로세스를 다시 시작할 필요가 없다.
- `ErrPreByzantiumReceipt`와 달리 멈추지 않고 계속 시도한다.

### 4.2 보이는 곳

- `fetchJob`의 오류 로그에 높이, 시도 횟수, 어긋난 항목, 계산값과 헤더값이 남는다.
- 메트릭 `indexer_block_commitment_mismatches_total{commitment}`를 더한다. 시도마다 1 늘어난다.
- 3.4의 거부도 흐름은 같다. 메트릭과 오류 문구만 다르다.
- `/health`는 바꾸지 않는다. 지금도 수집 상태를 담지 않는다(`pkg/api/server.go`의 `handleHealth`). 정지는 색인 높이가 머무는 것으로 보인다.

### 4.3 RPC pool

`rpcpool`은 연결 실패, 타임아웃, 429, 5xx에서만 다음 endpoint로 넘어간다(`pkg/rpcpool/pool.go:262`).
HTTP 200에 담긴 틀린 내용은 성공으로 본다(`:193`). 그래서 재시도도 같은 primary로 간다.
여러 노드를 묶은 load balancer 뒤라면 다음 시도가 다른 노드에 닿을 수 있다.

`rpc.record_dir`로 기록하면 틀린 답도 남는다. 같은 호출은 뒤의 기록이 앞의 것을 대신한다(`internal/source/replay/archive.go:406`).
재시도가 성공한 기록은 다시 재생할 수 있다.

### 4.4 다른 호출자

| 호출자 | 영향 |
| --- | --- |
| gap recovery | 같은 파이프라인이다. 3번의 round가 모두 실패하면 오류를 반환하고 프로세스가 끝난다(`pkg/fetch/fetcher_gaps.go:195`, `:216`) |
| 상태 준비(prefetch), acquisition | 검증을 통과한 블록만 받는다 |
| 저장소에서 읽는 feature 백필 | 노드를 읽지 않는다(`pkg/fetch/backfill.go:31`). 영향이 없다 |
| declared 모드의 수집과 백필 | 로그 경로다. 검증하지 않는다 |
| `BlockAt` 호출자(StableNet의 epoch와 WBFT) | 영수증을 읽지 않는다. 영향이 없다 |
| 컨트랙트 검증 서비스 | 블록을 읽지 않는다 |
| 멀티체인 | 체인마다 파이프라인이 따로다. 한 체인이 멈춰도 나머지는 진행한다 |

## 5. 정상 블록을 거부할 수 있는 경우

### 5.1 저장소의 증거

2026-12-29에 임시 프로그램으로 저장소의 기록 데이터를 계산했다. 아직 테스트는 없다. 첫 작업이 테스트로 남긴다.

| 데이터 | 내용 | 결과 |
| --- | --- | --- |
| `x/arc/testdata`(testnet 5블록) | 거래 30건, 타입 0과 2 | 네 값이 모두 일치 |
| `x/stablenet/testdata/live_vectors.json` 33번 블록 | 타입 2 하나와 0x16 하나 | 네 값이 모두 일치 |
| 같은 파일의 0, 1, 5, 100번 블록 | 거래 없음 | 빈 루트, 빈 bloom, 가스 0 |

`pkg/testchain`은 `types.NewBlock`으로 블록을 만든다(`pkg/testchain/chain.go:367`). 그래서 루트가 맞는다.

### 5.2 항목별 판단

| 경우 | 판단 |
| --- | --- |
| Arc의 system 거래와 영수증 | 기록된 블록은 맞는다. 거래 없이 system 영수증이 있는 블록, blob 거래, 앞으로의 hard fork는 실제 노드로만 확인할 수 있다 |
| StableNet의 헤더 규칙 | 해시 규칙만 다르다. 루트는 33번 블록에서 표준과 같다. 실패한 거래, 컨트랙트 생성, 다른 유형은 기록 데이터에 없고 `testchain`으로만 확인한다 |
| 비잔티움 이전 영수증 | 디코딩이 먼저 `ErrPreByzantiumReceipt`로 멈춘다(`pkg/chains/evm/hooks.go:188`). 동작이 바뀌지 않는다. 거래 없는 이전 블록은 빈 루트라 통과한다 |
| 표준 규칙을 따르지 않는 체인을 `evm` profile로 읽는 경우 | 저장소에 증거가 없다. 영수증 루트나 bloom에 system 거래를 빼거나 더하는 체인은 첫 그런 블록에서 멈춘다. 전용 profile에서 3.6으로 끈다 |
| `stablenet`, `arc`에 새 거래 유형이 생기는 hard fork | 정상 블록을 거부한다. 업그레이드할 때까지 그 높이에서 멈춘다(3.4). 새 유형의 지원을 hard fork 전에 배포해야 한다 |
| 거래 없는 블록 | 헤더가 빈 값이 아니면 거부한다. 지금은 통과한다 |
| 빈 루트 자리에 0 해시를 쓰는 체인 | 거부한다. 빈 목록의 루트는 0 해시가 아니다. 거래 없는 블록과 0번 블록도 같다. 전용 profile에서 3.6으로 끈다 |
| genesis | 거래가 없는 0번 블록은 `gas_used`를 비교하지 않는다. genesis 파일이 `gasUsed`를 정할 수 있고 실행 결과가 아니기 때문이다. `VerifyCommitments`에만 둔다 |

실제 노드 확인은 HOLD다. 조건이 풀리면 `TestLiveRPCFramework`와 `TestLiveRPCStorageParity`를 검증을 켠 채 돌린다.

### 5.3 출금 루트와 uncle 해시

둘 다 넣지 않는다. D32가 정한 값은 넷이다.

- 출금 루트는 모델의 `Withdrawals`로 계산할 수 있다. 후속 항목으로 남긴다.
- uncle 해시는 JSON 블록이 uncle의 해시만 주므로 계산할 수 없다.

### 5.4 루트가 보장하지 않는 값

다음은 합의 인코딩에 없고 블록에서 정해지지도 않는다. 노드가 준 값을 그대로 저장한다.

- 영수증의 `gasUsed`, `effectiveGasPrice`, `contractAddress`, `blobGasUsed`, `blobGasPrice`.
- 블록의 `size`.

영수증의 `transactionHash`와 `blockHash`도 루트에는 없다. 이 둘은 `checkReceipts`가 블록과 대조한다.
출금 목록과 uncle 해시는 5.3에 있다.

영수증과 로그의 위치 값은 합의 인코딩에 없지만 블록에서 정해진다. 2026-12-30에 다음과 같이 정했다(T3b).

- 검증하는 profile은 일곱 값을 노드의 답과 상관없이 검증한 블록에서 가져온다. 영수증의 `blockNumber`, `transactionIndex`와 로그의 `blockNumber`, `blockHash`, `transactionHash`, `transactionIndex`, `logIndex`(블록 안의 누적 순번)다.
- 검증에 성공한 뒤에 바꾼다. 두 루트를 건너뛴 블록도 같다. era1, node feed, execution 모드는 이미 같은 번호를 쓴다.
- 다른 값이 있었으면 `indexer_block_position_values_replaced_total{field}`를 블록과 필드마다 한 번 늘리고, 필드마다 프로세스에서 한 번 경고한다. 거부한 블록은 세지 않고 기록하지 않는다.
- `removed: true`인 로그는 모든 profile에서 `ErrInconsistentReceipts`로 거부하고 다시 읽는다. 검증을 꺼도 같다. 빠진 값이 아니라 블록이 canonical이 아니라는 뜻이기 때문이다. custom 디코더의 nil 영수증과 nil 로그도 거부한다.
- 영수증의 `transactionHash`, `blockHash`가 틀리면 전처럼 거부한다.
- 검증을 끈 profile은 노드의 위치 값을 유지한다. 새 설정은 없다.
- `gasUsed`와 `contractAddress`는 체인마다 규칙이 달라 별도 작업이다.
- 값을 영수증에 직접 쓰므로 디코더는 호출자 것인 영수증과 로그를 돌려준다. `Profile.DecodeReceipts`와 `evm.WithReceiptDecoder`의 doc comment에 적었다.
- declared 모드는 노드의 번호를 유지하고 검증하지 않는다. `removed: true`는 거부한다.

로그의 `transactionHash`가 아예 없으면 go-ethereum의 영수증 디코딩이 전처럼 먼저 거부한다. 빠진 값을 채우지 않는다.
`gasUsed`와 `contractAddress`는 검증한 값에서 다시 계산할 수 있다. 별도 작업으로 한다(7절의 3번).

## 6. 비용과 저장된 블록

블록마다 다음이 더해진다. 서명 복구는 없다.

- 거래 `Raw`의 trie 해시 한 번.
- 영수증의 RLP 인코딩과 trie 해시 한 번.
- 영수증 bloom의 OR 한 번.

`BlockWithReceipts` 안에서 돌므로 fetch goroutine(`pkg/fetch/scheduler.go:81`, `acquisition.go:124`)에서 실행된다. writer goroutine이 아니다.
파이프라인 메트릭의 fetch 단계 시간에 포함된다.

`pkg/source/rpc/commitment_bench_test.go`에 `BenchmarkVerifyCommitments`를 둔다.
거래 0, 100, 1,000건 블록을 `testchain`으로 만들고, 같은 블록의 영수증 디코딩 시간과 나란히 본다.
목표 수치는 정하지 않는다. 결과만 기록한다.

**이미 저장한 블록은 다시 검증하지 않는다.** 검증이 필요하면 reindex해야 한다. 업그레이드 문서에 적는다.
저장 형식과 마이그레이션은 바뀌지 않는다.

## 7. 열린 질문

1번부터 4번은 2026-12-29에, 5번은 2026-12-30에 정했다.

| 번호 | 질문 | 결정 |
| --- | --- | --- |
| 1 | 끄는 방법을 설정에도 둘 것인가 | 두지 않는다(3.6) |
| 2 | `stablenet`, `arc`는 모르는 유형의 블록을 거부할 것인가 | 거부한다(3.4) |
| 3 | 5.4의 파생 필드도 비교할 것인가 | 별도 작업으로 한다. `logIndex`, `transactionHash`, `gasUsed`를 먼저 본다 |
| 4 | 출금 루트, declared 모드의 헤더 bloom 포함 검사, era1 루트 검증 | 별도 작업으로 한다 |
| 5 | 로그 번호가 블록 안의 누적 순번이 아닌 체인에서 `logIndex`를 어떻게 할 것인가 | 검증하는 profile은 순번을 쓴다. 다른 번호를 쓰는 체인은 검증을 끈다(5.4) |

## 8. 작업

순서대로 한다. RED 출력을 남긴 뒤 구현한다.

| 순서 | 작업 | 수정 파일 | 완료 기준 |
| --- | --- | --- | --- |
| T1 | 공유 규칙 | `pkg/chains/commitment.go`, `commitment_test.go`, `x/arc/commitment_test.go`, `x/stablenet/commitment_test.go` | 항목별 오류가 나온다. 5.1의 기록 블록이 통과한다. 처음 실패는 컴파일 오류라 결함의 증거는 아니다 |
| T2 | `evmdata` 이전 | `pkg/chainfeed/evmdata/data.go`, `data_test.go` | 결함이 하나인 거부 사례의 결과와 오류 문자열이 이전 전후에 같다 |
| T3 | RPC 소스 연결, profile 옵션, 메트릭, 로그 | `pkg/testchain/tamper.go`, `pkg/source/rpc/{rpc.go,metrics.go,commitment_test.go}`, `pkg/chains/profile.go`, `pkg/chains/evm/evm.go`, `x/{stablenet,arc}/profile.go`, `examples/chainprofile/pkg/chains/projectarc/profile.go`, `pkg/app/{app_bootstrap.go,declared.go}` | 아래 RED가 GREEN이 된다. 기존 `pkg/source/rpc`, `pkg/fetch`, `pkg/app` 테스트의 기댓값을 바꾸지 않는다. `make test-examples`가 통과한다 |
| T3b | 위치 값을 블록에서 가져온다 | `pkg/source/rpc/{rpc.go,commitment_test.go}` | 노드가 위치 값을 다르게 답해도 블록의 값이 저장된다. T5보다 먼저 한다 |
| T4 | 앱 테스트 | `pkg/app/commitment_test.go` | 두 드라이버에서 통과한다 |
| T5 | 벤치마크 | `pkg/source/rpc/commitment_bench_test.go` | 결과를 `validation.md`에 적는다 |
| T6 | 문서 | `docs/CHAIN_CUSTOMIZATION.md` 3절, `docs/CONFIG.md`, `docs/UPGRADE.md`(외부 profile의 기본 비교와 끄는 방법 포함), `docs/analysis/refactoring-v2-design.md` 5.8, `docs/analysis/refactoring-v2-verification.md` SEC-08, `CLAUDE.md`, `checklist.md` | `python3 -B scripts/check_docs.py` 통과 |

T3b의 결정은 5.4에 있다. 구현은 `pkg/source/rpc/positions.go`이고, `removed`와 nil 항목의 거부는 `checkReceipts`에 있다.

`T6`의 `docs/UPGRADE.md`에는 다음을 적는다.
외부 profile도 기본으로 비교한다. `WithHeaderHashCheck(false)`로 헤더 해시 검사를 끈 profile도 같다.
끄려면 `evm.WithCommitmentCheck(false)`를 주거나 `chains.CommitmentProfile`에서 `false`를 돌려준다.

### 8.1 RED 테스트

`pkg/testchain/tamper.go`는 `testchain` 서버 앞에 두는 proxy다. 단일 호출과 배치의 응답을 고친다.

`pkg/source/rpc/commitment_test.go`의 `TestSourceRefusesAlteredBlock`은 표 테스트다. 각 사례를 배치 경로와 거래별 영수증 경로에서 돌린다.
거래별 경로는 `DisableMethod("eth_getBlockReceipts")`로 만든다.

| 사례 | proxy가 고치는 것 | 기대하는 항목 |
| --- | --- | --- |
| 로그 하나 변경 | 한 영수증의 로그 data | `receipt_root` |
| 거래 삭제 | 블록에서 거래를 빼고 영수증에서도 뺀다 | `tx_root` |
| bloom 변경 | 한 영수증의 `logsBloom` | `bloom` |
| 가스 변경 | 마지막 영수증의 `cumulativeGasUsed` | `gas_used` |
| 블록 비움 | 거래 목록을 `[]`로 | `tx_root` |

현행 코드는 모든 사례를 오류 없이 받는다. 이 출력이 RED다.

같은 파일에 다음도 둔다.

- `TestSourceAcceptsHonestScenarios`: 기본, load, DEX, StableNet 시나리오의 모든 블록.
- `TestOpaqueTransactionSkipsRoots`: 두 루트만 건너뛰고 bloom과 가스는 거부한다. 영수증의 bloom은 그대로 두고 로그의 주소만 바꾼 사례도 `bloom`으로 거부한다. 메트릭이 는다.
- `TestUnknownTxTypeRefusedOrSkipped`: proxy가 거래 하나의 `type`을 `0x77`로 바꾼다. `stablenet`과 `arc`는 `ErrUnsupportedTxType`이고 `ErrCommitmentMismatch`가 아니다. 문구에 유형 번호가 있고 메트릭이 는다. `evm`은 블록을 받고 두 루트를 건너뛴다.
- `TestSourceRefusesAlteredEmptyBlock`: 번호가 1 이상이고 거래가 없으며 `transactionsRoot`가 빈 값인 블록이다. proxy가 `receiptsRoot`, `logsBloom`, `gasUsed`를 하나씩 바꾼다. 그대로면 `ErrHashMismatch`에서 끝나므로, 바꾼 헤더를 `types.Header`로 읽어 `Hash()`를 다시 계산하고 응답의 `hash`를 그 값으로 쓴다. 기대하는 항목은 차례로 `receipt_root`, `bloom`, `gas_used`다. 다음 블록의 parent hash는 맞지 않으므로 source 수준에서 그 높이만 읽는다.
- `TestSourceRefusesReceiptTypeChange`: proxy가 영수증 하나의 `type`만 바꾼다. `receipt_root`다.
- `TestSourceChecksRereadReceipts`: proxy가 배치의 `eth_getBlockReceipts`에 `null`로 답하고 다시 읽을 때 바꾼 영수증을 준다(`rpc.go:209`). `receipt_root`다. 두 번째도 `null`이어서 거래별로 읽는 경우도 둔다.
- `TestUnknownTypeWarnedOnceConcurrently`: `evm` source에서 goroutine 32개가 모르는 유형의 블록을 함께 읽는다. 경고는 유형마다 한 번이다. `GOMAXPROCS=1 go test -race -count=200`으로 돌린다.
- `TestProfileCanTurnCommitmentCheckOff`: 끄면 루트 비교와 모르는 유형 거부가 모두 없다.
- declared 모드의 `Headers`가 그대로 동작한다.

`pkg/app/commitment_test.go`의 `TestAlteredBlockIsNotStoredAndRetried`는 다음을 확인한다.

1. proxy가 높이 N의 로그를 고친다. 앱을 `chunk_size: 1`로 띄운다.
2. 색인 높이가 N-1에 머문다. N의 블록, 영수증, 로그, 주소 색인, outbox 이벤트가 없다.
3. proxy가 N을 두 번 넘게 받는다.
4. proxy를 정상으로 돌린다. 색인이 head까지 가고 저장한 결과가 정직한 노드와 같다.
5. fast path(`fetch.BlockTap`)는 거부한 블록을 받지 않는다. 고친 로그에 맞는 `delivery: fast` stream 설정을 둔다(`pkg/app/live_notification_test.go:129`의 방식). 고친 data의 알림은 한 번도 오지 않는다. 복구한 뒤 N의 알림은 정직한 data로 온다.

acquisition queue를 켠 사례를 하나 더 둔다. PostgreSQL은 `make test-postgres`로 돌린다.

**기존 테스트의 모르는 유형.** `Opaque`와 16진 `type` 값을 `*_test.go`에서 검색했다. `stablenet`이나 `arc` profile에 모르는 거래를 흘리는 테스트는 찾지 못했다. 아래는 `Opaque`를 쓰는 테스트이며 `rpc` 소스의 검증을 지나지 않는다.

- `pkg/chains/evm/evm_test.go:157` `TestUnknownTypeIsKeptOpaque`: `evm.New`의 `DecodeBlock`만 부른다.
- `pkg/chains/evm/binary_test.go:137`: 원본 인코딩 경로다.
- `pkg/execution/blobs_test.go:148`, `pkg/chainfeed/evmblob/blob_test.go:163`: 모델의 `Opaque`를 직접 켠다.
- `pkg/core/model/jsonv2/jsonv2_test.go:227`, `:294`: 모델 값의 JSON 형식이다.

### 8.2 다른 작업과의 관계

| 작업 | 관계 |
| --- | --- |
| V2-P4-02(commitment 검사 분리) | 이 작업이 함수를 분리한다. P4-02는 uncle과 출금 루트 검사를 더 옮길지만 남는다 |
| V2-P4-16 앞뒤의 전파 검증 | 여기서 만든 함수를 쓴다 |
| V2-P4-00, P4의 `x/wbft` | `pkg/chains/evm`의 JSON 헤더 연결점을 함께 고친다. 새 체인은 골든 블록으로 네 값을 확인해야 한다 |
| V2-P5 | `pkg/fetch`의 feature 입력을 고친다. 겹치는 파일이 없다 |
| V2-P7 | fast tap은 검증을 통과한 블록만 받는다. 충돌이 없다 |
| V2-P8 | `docs/CHAIN_CUSTOMIZATION.md`, `docs/CONFIG.md`를 함께 고칠 수 있다. 문서 충돌만 본다 |

### 8.3 독립 검토에서 깨뜨려 볼 것

- 검증을 지나지 않고 저장에 닿는 RPC 경로가 있는가. fallback, `perTxReceipts` 전환 직후, 영수증이 `null`인 응답, 빈 블록을 본다.
- 정상 블록이 거부되는가. access list, blob, set-code, 0x16, 실패한 거래, 생성 거래, 로그 0건, 32건 이상의 병렬 디코딩을 본다.
- `evmdata`가 받는 입력과 거부하는 입력이 전과 같은가.
- `EncodeReceipt`의 결과가 원본 인코딩과 byte 단위로 같은가.
- 노드의 큰 입력이나 `null` 항목에서 panic이 나는가.
- 불일치가 cursor, outbox, fast path 알림에 흔적을 남기는가.
- 건너뛴 블록이 메트릭과 로그에 빠짐없이 보이는가.
- `stablenet`, `arc`에서 모르는 거래가 저장에 닿는 길이 있는가.
- 오류 문자열이 API 응답으로 나가는가.

## 9. 확인하지 않은 것

- 실제 노드 응답. 5.2의 "실제 노드로만" 항목 전부다.
- 기존 테스트 가운데 손으로 만든 블록이 새 검사에 걸리는 것이 있는지. 테스트 묶음은 돌리지 않았다. `rpc` 소스를 쓰는 테스트는 대부분 `testchain`이나 기록 블록을 쓴다.
- 비용의 크기. 측정하지 않았다.
- 실제 StableNet과 Arc 노드가 geth와 등록한 디코더 밖의 거래 유형을 보내는지. 보낸다면 3.4에 따라 그 블록에서 멈춘다.
