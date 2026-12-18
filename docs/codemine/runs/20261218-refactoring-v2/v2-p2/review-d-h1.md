# V2-P2-d, V2-P2-h1 검토

## 결론

- 판정: **머지 가능**. 기본 동작은 현행과 같다. 보고된 두 동작 차이는 유지해도 된다.
- 수정 필요 항목은 문서 두 건이다(낮음, 머지 비차단). 훅의 동시 호출 요구와 nil 훅 처리를 godoc에 적어야 한다.
- wemixheader 설계 절에 사실과 다른 주장이 두 개 있다. Phase 4 설계 전에 고쳐야 한다(문서, 머지 비차단).
- h1은 RED가 실제로 실패하는 것을 다시 확인했다. 바뀐 것은 타입 `0x7f` 하나뿐이다.

## 1. 기준

- 브랜치 `refactor/evm-profile-hooks`를 로컬 main `50fc3bf` 위로 rebase했다. 충돌 없이 끝났다.
- rebase 뒤 커밋: `f563a7e`(훅), `eb63737`(wemixheader 설계), `4662016`(h1 RED), `fda4659`(h1 GREEN), `325af74`(진행 기록).
- 진행 기록(`progress-d-h1.md`)의 해시는 rebase 전 값이다(`4313892`, `8e61af6`, `3a8aa86`, `1aeb0e3`). 내용은 같다.
- 구현자 보고를 믿지 않고 `git diff main...HEAD`와 소스를 직접 읽었다.

---

## 2. 기본값이 현행 동작을 그대로 재현하는가

판정: **OK**.

### 헤더

- `DecodeHeaderRLP`(`pkg/chains/evm/header.go:144-153`)는 크기 검사(64 KiB) 뒤에 `p.headerDecoder`를 호출한다. 크기 검사는 훅 앞에 남아 있다.
- 기본 훅 `defaultHeaderDecoder`(`hooks.go:77-94`)는 main의 `DecodeHeaderRLP` 본문과 순서까지 같다. `decodeHeader` → `headerNumber` → `headerToModel` → `hashHeader` → `Ext.Set(headerFieldsKey)` 순이다.
- EIP-7928/7843 접미 필드 처리(`decodeHeader`, `header.go:158-193`)와 해시(`hashHeader`, `encodeHeader`, `header.go:55-102`)는 바뀌지 않았다.
- 커스텀 해시 규칙이 추가 필드를 거부하는 검사(`header.go:56-58`)도 그대로다. 기본 훅이 `hashHeader`를 호출하므로 바이너리 경로에서도 같은 오류가 난다.
- 근거 테스트: `header_test.go:70-84`(접미 필드 바이너리 경로, 필드 수 초과 거부, JSON 경로의 커스텀 해시 거부)가 수정 없이 통과한다.

### 본문과 Size

- `defaultBodyDecoder`(`hooks.go:98-151`)는 main `DecodeBlockRLP`의 본문 부분을 옮긴 것이다. 오류 문구도 같다.
- `Size`는 `rlp.ListSize(len(header)+len(content))`(`hooks.go:107`)로 main과 같다. 그래서 본문 훅이 인코딩된 헤더를 받는다.
- 오류 문구의 블록 번호는 main에서 `head.Number`(`*big.Int`)였고 지금은 `b.Number`(`uint64`)다. `headerNumber`가 먼저 범위를 확인하므로 출력 문자열은 같다.

### 영수증

- JSON: `defaultReceiptDecoder`(`hooks.go:154-160`)는 main의 `types.Receipt.UnmarshalJSON` + `gethconv.ReceiptFromGeth`와 같다. 호출 위치는 `evm.go:348-349`의 `parallelFor` 안이다.
- 바이너리: `defaultBinaryReceiptDecoder`(`hooks.go:165-182`)가 상태, 누적 가스, 블룸, 로그 주소·토픽·데이터를 채운다. `DeriveReceipts`(`binary.go:175-198`)가 나머지를 채운다.
- 필드 대조: `Type`, `GasUsed`, `TxHash`, `TxIndex`, `BlockHash`, `BlockNumber`, 로그의 위치 필드가 main과 같은 값이다. `EffectiveGasPrice` 계산 시점에 `r`이 로그와 위치를 이미 갖는 점도 같다.
- `Logs`는 길이 0으로 만든 비-nil 슬라이스다(`hooks.go:173`). main과 같다.
- 비잔티움 이전 상태 루트를 실패로 보는 규칙(`hooks.go:175-177`)도 그대로다. D9(h2)에서 다룬다.

### 블롭 가스 가격

- 기본값은 `blobSchedule == nil`이다(`evm.go:140-143`에서 채우지 않음). `binary.go:204`의 조건 때문에 `BlobGasPrice`는 nil로 남는다.
- `TestDeriveReceiptsBlobTx`(`binary_test.go:97-130`)가 nil을 계속 단언한다.

### 테스트 공백(기존, 이번 변경과 무관)

- 바이너리 경로에서 커스텀 해시 규칙이 추가 필드를 거부하는 테스트는 없다. `header_test.go:84`는 JSON 경로만 본다. 코드 경로는 바뀌지 않았다.
- `TestHooksDefaultEquivalence`(`hooks_test.go:25-73`)는 새 코드의 두 설정끼리 비교한다. main 코드와의 동치는 기존 테스트, 골든, 체인 테스트가 증명한다. 테스트 체인에는 접미 필드와 블롭 트랜잭션이 없다.

---

## 3. 보고된 두 동작 차이

### 3.1 헤더 해시가 본문 구조 검사보다 먼저 계산된다

판정: **OK, 유지 권고**.

호출자 전수(`grep DecodeBlockRLP`, 모든 모듈):

| 호출자 | 오류 처리 |
| --- | --- |
| `internal/source/nodefeed/source.go:162` | 그대로 반환 |
| `internal/source/era/source.go:100`, `:120`(`HashAt`, 빈 본문) | 그대로 반환 |
| `pkg/chainfeed/evmdata/data.go:315` | 그대로 반환 |
| 테스트 래퍼(`pkg/source/facts/materialized_test.go:127`, `pkg/chainfeed/evmdata/captured_test.go:64`, `data_test.go:66`) | 위임만 한다 |

- 오류 문자열이나 종류로 분기하는 호출자는 없다. 로그·메트릭·API 오류 매핑에서도 이 문구를 쓰는 곳을 찾지 못했다(`grep "evm: "`, `strings.Contains(err` 검색).
- 보안: 받아들이는 입력의 집합은 같다. 두 검사가 모두 실행되고 둘 다 통과해야 블록이 나온다. 바뀌는 것은 둘 다 틀린 입력에서 어느 오류를 먼저 보고하느냐뿐이다.
- 비용: 해시는 이미 끝까지 디코딩한 헤더를 한 번 더 Keccak하는 일이다. 헤더 크기에 선형이고 디코딩 비용과 같은 차수다. 커스텀 해시(WBFT 필터)도 헤더 크기에 선형이다.
- 크기 상한: 캡처 경로는 `DecodeBounded`가 헤더 64 KiB와 본문 구조를 먼저 검사한다(`data.go:250-268`). era와 nodefeed는 상한이 없지만 main에서도 헤더 전체를 먼저 디코딩했다. 이번 순서 변경으로 공격자가 얻는 비대칭은 없다.
- 유지하는 이유: 되돌리려면 헤더 훅과 본문 훅의 경계를 다시 쪼개야 한다. 그러면 WEMIX처럼 헤더 해시 규칙을 훅이 소유하는 설계가 깨진다.

### 3.2 헤더 오류가 항상 `evm: decode header RLP:`로 감싸진다

판정: **OK, 유지 권고**.

- main에서는 `decodeHeader` 오류만 감쌌다. `headerNumber`와 `hashHeader` 오류는 그대로 나갔다. 지금은 `binary.go:69-72`에서 셋 다 `%w`로 감싼다.
- `errors.Is(err, ErrInvalidHeaderNumber)`는 그대로 동작한다. `number_test.go:69`(`TestDecodeBlockRLPRejectsOversizedNumber`)가 통과한다.
- `ErrHashMismatch`는 바이너리 헤더 경로에서 나오지 않는다(해시를 비교하지 않고 계산만 한다). 비교하는 호출자는 블록 식별자를 직접 비교하고 자체 오류를 만든다(`nodefeed/source.go:166-168`, `data.go:319-321`).
- 문구를 비교하는 테스트는 `header_test.go:83`(`"unsupported header field count"`, `ErrorContains`)뿐이다. 접두가 붙어도 통과한다.
- `DecodeHeaderRLP`는 main처럼 감싸지 않는다. 두 진입점의 문구 차이는 main부터 있었다.

---

## 4. 훅 API 설계

### nil 훅

판정: **수정 필요(낮음, 문서)**.

- `WithHeaderDecoder(nil)` 같은 nil 인자는 기본값을 nil로 덮는다(`hooks.go:46-73`). 디코딩할 때 nil 함수 호출로 panic한다.
- `WithBlobSchedule(nil)`만 안전하다. `binary.go:204`가 nil을 확인한다.
- 기존 `WithTxDecoder`, `WithBinaryTxDecoder`, `WithEffectiveGasPrice`도 같은 식이라 새 결함은 아니다.
- 훅이 `(nil, nil)`을 돌려주는 경우도 막지 않는다. 헤더 훅이면 `bodyDecoder`에서, 바이너리 영수증 훅이면 `binary.go:179`에서 nil 역참조 panic이 난다. JSON 영수증 훅이면 nil 영수증이 결과 슬라이스에 그대로 들어간다.
- 권고: godoc에 "nil 인자는 허용하지 않는다", "오류가 nil이면 결과는 nil이 아니다"를 적는다. 또는 옵션에서 nil이면 기본값을 유지한다.

### 오류 전파

판정: **OK**.

- 헤더 훅 오류는 `%w`로 감싼다(`binary.go:71`). 본문 훅 오류는 그대로 반환한다(`binary.go:73-75`).
- 영수증 훅 오류는 블록 번호와 인덱스를 붙여 감싼다(`binary.go:176-177`, `evm.go:350-351`).
- `hooks_test.go:111-121`이 헤더와 본문 훅 오류의 `errors.Is` 전파를 확인한다.

### 전역 상태

판정: **OK**.

- 훅은 `Profile` 인스턴스 필드다(`evm.go:59-63`). 옵션은 `New` 안에서만 적용된다. 생성 뒤에 바뀌지 않는다.
- 기본 헤더·본문 훅은 `p`에 묶인 메서드 값이다(`evm.go:140-141`). 그래서 `WithHeaderHasher`와 옵션 순서가 섞여도 기본 훅이 같은 프로필의 해시 규칙을 쓴다.

### 동시성

판정: **수정 필요(낮음, 문서)**.

- `ReceiptDecoder`는 한 호출 안에서 `parallelFor`로 동시에 호출된다(`evm.go:348-349`).
- 기본 본문 훅도 트랜잭션 디코더를 `parallelFor`로 부른다(`hooks.go:137`). 사용자 본문 훅은 같은 일을 하려면 스스로 병렬화해야 한다.
- 수집 워커가 여러 블록을 동시에 디코딩하므로 다섯 훅 모두 동시 호출된다.
- 이 요구가 godoc에 없다(`hooks.go:16-42`). 기존 `TxDecoder`, `BinaryTxDecoder` 문서에도 없다(`grep -i concurren` 결과 0건).
- 권고: 타입 문서에 "동시에 호출된다. 공유 상태를 쓰면 스스로 동기화한다"를 한 줄 넣는다.

### 기타(낮음)

- 커스텀 헤더 훅은 `headerNumber` 검사와 "모르는 레이아웃 거부"를 스스로 해야 한다. 기본 훅만 이 검사를 한다(`hooks.go:82`, `header.go:166-167`). godoc에 적으면 좋다.
- `BlobSchedule`이 같은 `*big.Int`를 여러 영수증에 돌려주면 영수증끼리 포인터를 공유한다(`binary.go:205-206`). 복사본을 돌려 달라고 적으면 좋다.

---

## 5. wemixheader 설계 절 대조

대조 소스: `~/Work/github/chain/go-wemix`(`d49aebda8`), `~/Work/github/chain/go-wbft`(`65663d65f`). 읽기만 했다.

| 주장(plan.md 201-219줄) | 결과 | 근거 |
| --- | --- | --- |
| `go-wemix/core/types/block.go:71-102`가 `Header` 정의다 | 확인함 | `type Header struct`가 71줄, 닫는 괄호가 102줄 |
| 업스트림 15필드(`ParentHash`~`Nonce`) 뒤에 `BaseFee`가 온다 | 확인함 | `block.go:72-89` |
| `BaseFee` 바로 뒤에 `Fees`(`*big.Int`), `Rewards`, `MinerNodeId`, `MinerNodeSig`(`[]byte`)가 `rlp:"optional"`로 온다 | 확인함 | `block.go:91-95` |
| `go-wbft`는 그 뒤에 `WithdrawalsHash`, `BlobGasUsed`, `ExcessBlobGas`, `ParentBeaconRoot`를 붙인다 | 확인함 | `go-wbft/core/types/block.go:87-103` |
| `WithdrawalsHash`가 WEMIX에서 **8번째** 선택 필드가 된다 | **틀림** | 선택 필드는 `BaseFee`, `Fees`, `Rewards`, `MinerNodeId`, `MinerNodeSig`, `WithdrawalsHash` 순이다. 6번째다(전체 21번째, 인덱스 20) |
| `Header.Hash()`가 PoW면 `HeaderLegacy`, 아니면 전체 헤더를 해시한다(`block.go:172-177`) | 확인함 | 줄 번호와 분기가 맞다 |
| 해시 규칙이 **높이 구간마다** 달라진다 | **틀림** | go-wemix의 분기는 `wemixminer.IsPoW()`다(`wemix/miner/miner.go:88-90`). 이는 프로세스 설정 `params.ConsensusMethod`를 본다(`cmd/utils/flags.go:1988-2041`, 기본 PoA). 블록 높이가 아니다. go-wbft는 헤더마다 `Difficulty == 1`(WBFT)이면 `WBFTFilteredHeader`(시일 제거)를, 아니면 전체 헤더를 해시한다(`go-wbft/core/types/block.go:123-133`, `istanbul.go:39`, `:257-281`). go-wbft에는 `HeaderLegacy` 분기가 없다 |
| `WithHeaderHasher`(`*types.Header -> Hash`)로는 표현할 수 없다 | 확인함 | 결론은 맞다. 이유는 높이 구간이 아니라 `types.Header`에 WEMIX 필드가 없어서다 |
| 현행 `decodeHeader`는 21개 뒤 접미 최대 2개를 가정한다 | 확인함 | `header.go:50`, `:165-167` |
| `model.NewExtKey`, `model.RegisterExtCodec`으로 확장 키를 둔다 | 확인함 | `header.go:23-42`가 같은 방식이다 |
| 메인넷 높이별 해시 규칙 전환점 | 확인 못함 | 실제 블록이 없다(HOLD). 위 소스로 보면 전환점이 높이가 아니라 설정·난이도라서 질문 자체를 다시 써야 한다 |

설계 절에 빠진 점(문서 수정 권고, 머지 비차단):

- `WithHeaderDecoder`는 RLP 경로만 바꾼다. RPC JSON 경로 `DecodeBlock`(`evm.go:171-225`)은 여전히 `types.Header`로 읽고 `hashHeader`로 비교한다. 체크포인트용 `EncodeHeaderJSON`(`header.go:106-142`)도 같다. WEMIX를 RPC로 수집하려면 JSON 헤더 훅이나 `DecodeBlock` 대체가 따로 필요하다.
- 기본 본문 훅은 엉클 해시를 `p.headerHash`(`types.Header` 기준)로 계산한다(`hooks.go:113-116`). WEMIX 엉클이 있으면 본문 훅도 바꿔야 한다.
- 앞 절(plan.md 193줄)의 "`go-wbft`는 그 뒤 Cancun 4개"는 부정확하다. `WithdrawalsHash`는 Shanghai(EIP-4895)다.

---

## 6. h1: EIP-2718 경계 `0x7f`

판정: **OK**.

### RED 재현

- `fda4659`의 `binary.go` 변경만 `git apply -R`로 되돌리고 새 테스트를 돌렸다. 결과는 FAIL이다.

```
--- FAIL: TestBinaryTxDecoderCoversType0x7f (0.00s)
    binary_test.go:145:
        Error:      	Received unexpected error:
                    	evm: unsupported in binary decoding: transaction type 0x7f
FAIL	github.com/0xmhha/indexer-go/pkg/chains/evm	0.493s
```

- `git checkout -- pkg/chains/evm/binary.go`로 되돌린 뒤 같은 테스트가 PASS했다. 작업 트리는 깨끗하다.

### 바뀐 범위

- 바뀐 줄은 `binary.go:123` 하나다(`<` → `<=`). 조회 결과가 달라지는 첫 바이트는 `0x7f`뿐이다.
- `0x7f`에 디코더를 등록하지 않은 프로필은 main과 같은 `ErrUnsupportedBinary`를 낸다. 테스트 후반(`binary_test.go:149-151`)이 확인한다.
- 현재 등록은 StableNet `0x16` 하나다(`x/stablenet/profile.go:38`). 실제 동작이 바뀌는 프로필은 없다.

### 상한 쪽 오분류 가능성

- `decodeTxBinary`의 입력은 `txEncodings`(`binary.go:96-120`)가 만든다. 리스트 항목은 첫 바이트가 `0xc0` 이상이다. 바이트 문자열 항목은 내용(`val`)이 넘어오므로 첫 바이트가 아무 값이나 될 수 있다.
- 첫 바이트 `0x80`~`0xff`는 `<= 0x7f` 조건에 걸리지 않는다. 그래서 커스텀 디코더로 가지 않고 main과 같이 go-ethereum `UnmarshalBinary`로 간다. `UnmarshalBinary`는 `b[0] > 0x7f`를 레거시 RLP로 읽는다(go-ethereum v1.16.5 `core/types/transaction.go:181-191`).
- 결론: `0x80`~`0xbf`가 새로 잘못 분류되는 경로는 없다. `WithBinaryTxDecoder`가 `uint8`라 `0x80` 이상을 등록할 수는 있지만, 그런 등록은 main에서도 지금도 쓰이지 않는다.
- 골든·테스트 데이터에 `0x7f` 입력이 없다는 구현자 주장은 다시 세지 않았다. 골든 테스트가 `-update` 없이 통과하는 것으로 갈음한다.

---

## 7. 범위 밖(기존 결함, 이번 변경과 무관)

- JSON 경로 `decodeTx`가 트랜잭션 타입을 `uint8(*env.Type)`로 자른다(`evm.go:241`). 타입 `0x116`이 `0x16` 디코더로 간다. StableNet 디코더가 해시를 비교하므로(`x/stablenet/feedelegation.go:192`) 거부될 가능성이 높지만 확인하지 않았다. 후속 항목으로 남긴다.
- 바이트 문자열에 감싼 레거시 트랜잭션(내용 첫 바이트 `0xc0` 이상)을 바이너리 경로가 받아들인다(`binary.go:110-114` → `UnmarshalBinary`). 비정규 인코딩이다. h1은 이 경로를 바꾸지 않는다. 커밋먼트 검증(V2-POST-1, HOLD) 설계 때 함께 본다.
- `DecodeBlockRLP`에는 헤더 크기 상한이 없다. `DecodeHeaderRLP`와 캡처 경로에만 있다. main부터 같다.

## 리뷰 뒤 수정

- 훅 godoc에 두 가지를 적었다. 훅은 여러 고루틴에서 동시에 호출되므로 동시 사용에 안전해야 한다. 오류가 없으면 nil이 아닌 값을 돌려주고, nil 훅을 넘기면 안 된다.
- `WithHeaderDecoder` godoc에 RLP 경로만 바꾼다는 점을 적었다. RPC JSON 블록과 엉클 해시는 프로필의 헤더 해셔를 쓴다.
- plan.md의 wemixheader 절을 소스로 다시 확인해 고쳤다.
  - `WithdrawalsHash`는 `go-wbft`에서 6번째 선택 필드다.
  - 해시 규칙은 높이 구간이 아니다. `go-wemix`는 `params.ConsensusMethod`로, `go-wbft`는 헤더의 `Difficulty`로 고른다.
  - JSON 경로가 이 훅으로 덮이지 않는다는 점을 더했다.
