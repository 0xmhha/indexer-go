# V2-P2-e4 E4-2, E4-3 리뷰

## 1. 결론

머지할 수 있다. 막는 결함은 없다.

- 대상은 브랜치 `refactor/aa-processors-read-model`이다. 기준 main `e2d565e` 위에 `2b8832a`(E4-2), `5cfb22c`(E4-3), `02afbc1`(진행 기록)이 있다.
- 운영 경로의 저장 값은 바뀌지 않았다. aa 골든과 `pkg/app` 골든을 `-update` 없이 통과한다. 두 골든 파일은 diff가 0줄이다.
- 변이 7개를 돌렸고 7개 모두 테스트가 잡았다(4장).
- D11(A), D12(B), D13, D14를 지켰다.
- 낮은 심각도의 문서 지적이 둘 있다. 머지 전후 어느 때 고쳐도 된다.

| ID | 심각도 | 판정 | 내용 |
| --- | --- | --- | --- |
| F1 | 낮음 | 수정 권장 | `BinaryTxDecoder` 주석에 `AuthList` 계약이 없다. `TxDecoder`, `BodyDecoder`에만 더했다 |
| F2 | 낮음 | 수정 권장 | 모델 타입으로 바뀐 공개 함수 몇 개의 doc 주석이 모델 의미를 적지 않는다. `getTransactionSender` 주석은 조금 틀리다 |
| F3 | 정보 | 의도된 변화 | `Raw`를 go-ethereum이 디코드하지 못하는 유형 4 모델은 옛 코드가 건너뛰고 새 코드는 색인한다. 지금 그런 입력을 만드는 디코더는 없다 |
| F4 | 정보 | 기존 동작 | 같은 해시가 둘인 블록의 쌍 만들기는 바뀌지 않았다. 새 테스트는 이 경우를 다루지 않는다 |

---

## 2. 동작 동치

판정: OK. 운영 경로에서 기록되는 값은 모두 옛 값과 같다.

### SetCode (`pkg/fetch/setcode.go`)

| 값 | 옛 읽기 | 새 읽기 | 판단 |
| --- | --- | --- | --- |
| 유형 검사 | `tx.Type() != types.SetCodeTxType` | `tx.Type != setCodeTxType`(`:67`) | 같다. aa는 원래도 모델 유형으로 걸렀다. `aa.go:49`의 `fetch.IsSetCodeTransaction`도 같은 비교다. `TestSetCodeTxTypeMatchesGeth`가 상수 값을 고정한다 |
| 인가 목록 | 뷰 `Raw` 디코드 | `tx.AuthList`(`:71`) | 표준 디코더에서는 같다(3장). F3 |
| 트랜잭션 해시 | `tx.Hash()` | `tx.Hash`(`:79`) | 유형 4는 `ConvertTx`가 `Hash: tx.Hash()`로 채운다(`gethconv.go:176`) |
| 영수증 상태 | `types.ReceiptStatusSuccessful` | `model.ReceiptStatusSuccessful`(`:82`) | 둘 다 1이다(`model.go:122`) |
| `ChainID`, `R`, `S` | `uint256.ToBig()`. 늘 새 값 | `copyBigInt`(`:163-168`). nil이면 0, 아니면 복사 | 같다. nil이 `null`로 저장되는 함정과 값 공유를 막는다. 변이 M5로 확인 |
| `Address`, `Nonce`, `V` | 복사 | 복사 | 같다 |
| 권한자 복원 | `auth.Authority()` | `gethconv.AuthToGeth(auth).Authority()`(`:171-174`) | 같은 서명 해시다. `AuthToGeth`는 nil을 0으로 둔다(`gethconv.go:322-334`). 옛 뷰도 0이었다 |
| R, S 0 검사 | `IsZero()` | `x == nil \|\| x.Sign() == 0`(`:262`) | 같다. 지금도 도달할 수 없는 분기다(설계 규칙 2) |
| 체인 ID 검증 | 하지 않음 | 하지 않음 | 같다 |
| 블록 번호, 해시, 시각, 트랜잭션 인덱스 | 이미 `b.Model`과 `t.Index` | 같다 | 바뀌지 않았다 |

### UserOperation (`pkg/fetch/userop.go`)

- `UserOpBundle.Receipt`가 `*model.Receipt`가 됐다(`:71`). 본문은 필드 이름이 같아 바뀌지 않았다.
- 읽는 값은 `log.Address`, `Topics`, `Data`, `Index`, `receipt.TxHash`다. `LogToGeth`, `ReceiptToGeth`는 이 값을 복사만 한다(`gethconv.go:131-137`, `:280-300`). 그래서 같다.
- 실패 영수증도 지금처럼 읽는다. 상태 검사를 더하지 않았다.
- 번들러는 원래도 모델 `t.Tx.From`이었다(`aa.go:131`). 바뀌지 않았다.

### 모듈 (`pkg/fetch/module.go`)

- `block.Number`, `block.Time`은 `BlockToGeth`가 그대로 복사하던 값이다(`gethconv.go:218`, `:221`).
- 영수증 전부를 순서대로 돌고 실패 영수증만 건너뛴다(`:54-57`). 옛 동작과 같다.
- `block == nil` 검사는 남았다. 옛 코드는 뷰가 없으면 nil이라 아무것도 하지 않았다. 새 코드는 `b.Model`을 받으므로 뷰 없는 블록도 처리한다. 운영 블록에는 늘 뷰가 있어 차이가 없다.

### `aa.go`

`ProcessSetCodeTransactionAt`, `UserOpBundle`, `ProcessModuleEventsFromBlock`에 모델 값만 넘긴다. `core/types` import가 없어졌다.

### 호출처 없는 도우미 (D12)

- `ProcessSetCodeTransaction`, `ProcessUserOpsFromBlock`의 블록 해시는 이제 `Model.Hash`다. 옛 코드의 go-ethereum 해시는 WBFT 블록에서 틀렸다. 의도된 수정이고 운영 호출처가 없다.
- `ProcessSetCodeTransactionBatch`는 warn-and-continue를 유지하고 doc 주석에 적었다(`setcode.go:264-267`). `TestProcessSetCodeTransactionBatchWarnsAndContinues`가 고정한다.
- `CalculateSetCodeIntrinsicGas`, `GetSetCodeGasBreakdown`은 `tx.Data()`, `tx.AccessList()` 대신 `tx.Input`, `tx.AccessList`를 읽는다. `ConvertTx`가 같은 값을 채운다(`gethconv.go:185`, `:192-194`).

### `getTransactionSender`와 모델 `From`

옛 함수는 서명에서 발신자를 복원했다. 새 함수는 모델 `From`을 돌려준다(`fetcher.go:431-435`). 이 함수를 부르는 곳은 운영 호출처가 없는 `ProcessUserOpsFromBlock`뿐이다. 운영의 ERC-4337 경로는 원래도 모델 `From`을 썼다.

소스별로 모델 `From`이 채워지는지 확인했다.

| 소스 | 경로 | `From` |
| --- | --- | --- |
| RPC JSON | `evm.go:256` `RecoverTx` | 복원한다. 실패하면 디코드 오류다. 노드가 알린 `from`과 다르면 `ErrSenderMismatch`다(`evm.go:263-264`) |
| replay | `replay.NewServer`로 HTTP를 흉내 내고 같은 RPC 소스가 디코드한다(`pkg/app/app.go:1547-1553`) | RPC와 같다 |
| era1, nodefeed(바이너리) | `DecodeBlockRLP` → `decodeTxBinary` → `RecoverTx`(`binary.go:139`, `internal/source/era/source.go:100`, `internal/source/nodefeed/source.go:162`) | 복원한다 |
| StableNet `0x16` | `feedelegation/decode.go:129` `types.Sender(NewLondonSigner)` | 발신자를 복원한다. 대납자가 아니다. 옛 뷰는 같은 필드로 `DynamicFeeTx`를 다시 만들었으므로 옛 복원값도 같았다(코드 읽기로 판단) |
| Arc | 기본 디코더만 쓴다(`x/arc/profile.go:16-21`) | RPC, 바이너리와 같다 |
| 불투명 유형 | `DecodeOpaque`(`evm.go:288-312`) | 노드가 알린 `from`을 그대로 쓴다. 옛 복원은 다시 만든 뷰 트랜잭션이라 틀린 값이 나왔을 것이다 |
| 저장된 블록(백필) | 코덱이 `From`을 저장하고 읽는다(`codec.go:82`, `:373`) | 처음 디코드한 값과 같다 |

`From`이 0일 수 있는 곳은 `gethconv.ConvertTx`를 직접 부른 모델과 손으로 만든 모델뿐이다. 운영 코드에서 `ConvertTx`를 직접 부르는 곳은 없다(`grep` 0건, `RecoverTx` 안에서만 부른다).

---

## 3. `AuthList`가 채워지는지 (D11)

판정: OK. 유형 4를 만드는 모든 경로가 `AuthList`를 채운다.

- `AuthList`를 채우는 곳은 `gethconv.ConvertTx` 하나다(`gethconv.go:195-199`). `RecoverTx`가 이 함수를 부른다(`:159`).
- JSON 경로: 등록된 `TxDecoder`가 없으면 go-ethereum으로 디코드한 뒤 `RecoverTx`를 부른다(`evm.go:245-256`). go-ethereum v1.16.5는 유형 4를 지원하므로 `DecodeOpaque`로 가지 않는다.
- 바이너리 경로: `binaryTxDecoders`에 없으면 `RecoverTx`다(`binary.go:126-139`). era1과 nodefeed가 이 경로다.
- 사용자 디코더: `WithTxDecoder`, `WithBinaryTxDecoder`를 쓰는 곳은 StableNet `0x16` 둘뿐이다(`x/stablenet/profile.go:37-38`). 유형 4가 아니다. `WithBodyDecoder`, `WithHeaderDecoder`를 쓰는 프로필은 없다.
- 저장된 블록: 코덱은 처음부터 `AuthList`를 저장했다(`codec.go:91`, `:363-368`, `:396-408`). 이 필드는 코덱을 만든 커밋 `2c0daaf`부터 있었다(`git log -S AuthList`). 그래서 옛 데이터베이스에서 백필해도 인가가 빠지지 않는다.
- 변이 M3로 확인했다. `ConvertTx`의 `AuthList` 논스만 1 늘리면 aa 골든과 `TestGoldenKeyspace`가 실패한다. E4-0 리뷰 때는 프로세서가 `Raw`를 읽어 이 변이가 골든을 통과했다. 이제 골든이 `AuthList`를 직접 본다.

F1: `BinaryTxDecoder` 주석(`binary.go:33-35`)에는 계약 문장이 없다. 이 타입으로 유형 4를 등록하면 `RecoverTx`를 거치지 않는다. `TxDecoder`(`evm.go:40-43`)와 `BodyDecoder`(`hooks.go:31-37`)에 넣은 문장을 여기에도 넣기를 권한다.

F3: 유형 4 모델의 `Raw`가 비었거나 go-ethereum이 디코드하지 못하면 옛 뷰는 유형 2나 0으로 다시 만들어졌다(`gethconv.go:256-276`). 옛 프로세서는 그 트랜잭션을 건너뛰었다. 새 프로세서는 `AuthList`를 색인한다. 지금 그런 모델을 만드는 디코더는 없다. D11(A)이 고른 방향과 맞는다.

---

## 4. E4-3 쌍 만들기

판정: OK.

- `pairTransactions`(`feature.go:210-232`)는 모델 해시로 영수증을 찾으면 쌍을 만든다. 뷰가 있고 두 인덱스가 범위 안이면 `GethTx`, `GethReceipt`를 채운다.
- 순서: 모델 트랜잭션 순서다. `Index`는 모델 인덱스다. `TestTransactionsWithoutGethView`가 영수증 순서를 섞어 확인한다.
- 영수증 없음: 쌍에서 빠진다. 같은 테스트가 확인한다. aa 골든의 6번 트랜잭션도 같다.
- 뷰가 있을 때: `TestTransactionsKeepGethViewWhenPresent`가 같은 인덱스로 채워지는지 본다.
- 운영 영향: 운영 블록은 늘 뷰를 가진다(`fetched.go:136`, `writer.go:353-355`). 뷰 길이는 모델과 같다(`gethconv.go:235-242`, `ReceiptsToGeth`). 그래서 운영의 쌍은 바뀌지 않는다.
- 뷰를 아직 읽는 운영 코드는 `x/stablenet/features/wbft/wbft.go:80`의 `b.Geth.Header()` 하나다. 쌍을 쓰지 않으므로 E4-3과 무관하다.

F4: 같은 해시의 트랜잭션이 둘이면 `byHash`는 마지막 영수증을 가리킨다. 두 트랜잭션이 같은 영수증과 짝이 된다. 이 동작은 main과 같다. 새 테스트는 이 경우를 고정하지 않는다. 정상 체인에서는 생기지 않는 입력이다.

---

## 5. 골든과 변이

골든 파일 두 곳(`internal/features/aa/testdata/handle_block.golden`, `pkg/app/testdata/**`)은 `git diff origin/main...HEAD`가 0줄이다.

변이는 하나씩 넣고 테스트를 돌린 뒤 `git checkout -- <파일>`로 되돌렸다. 매번 `git status --porcelain`이 비었다.

| ID | 변이 | 잡은 테스트 |
| --- | --- | --- |
| M1 | `setcode.go:71` 인가를 첫 개만 남긴다 | `TestHandleBlockGolden`, `TestHandleBlockGoldenModelOnly` |
| M2 | `aa.go:133` UserOperation 블록 해시를 `ParentHash`로 바꾼다 | aa 골든 둘, `TestGoldenKeyspace` |
| M3 | `gethconv.go:197` `AuthList` 논스 +1 | aa 골든 둘, `TestGethViewDiffersFromModel`, `TestGoldenKeyspace` |
| M4 | `feature.go:222` 쌍에 뷰 조건을 되살린다 | `TestTransactionsWithoutGethView`, `TestHandleBlockGoldenModelOnly` |
| M5 | `copyBigInt`가 복사하지 않고 원본을 돌려준다 | `TestSetCodeRecordCopiesBigInts` |
| M6 | `module.go:55` 실패 영수증도 처리한다 | aa 골든 둘 |
| M7 | `getTransactionSender`가 0 주소를 돌려준다 | `TestGetTransactionSender_Valid`, `TestProcessUserOpsFromBlockUsesModelHashAndSender` |

M1은 `TestGoldenKeyspace`를 통과했다. `pkg/app` 시나리오의 블록 7은 인가가 하나뿐이다. aa 골든이 잡으므로 공백은 아니다. M5도 골든은 통과했다. 값 공유는 직렬화 값을 바꾸지 않기 때문이다. 단위 테스트가 이 몫을 맡는다.

---

## 6. 공개 API

### `pkg/fetch` 시그니처 변경

| 이름 | 옛 타입 | 새 타입 |
| --- | --- | --- |
| `(*SetCodeProcessor).ProcessSetCodeTransaction` | `*types.Transaction`, `*types.Receipt`, `*types.Block` | `*model.Transaction`, `*model.Receipt`, `*model.Block` |
| `(*SetCodeProcessor).ProcessSetCodeTransactionAt` | `*types.Transaction`, `*types.Receipt` | `*model.Transaction`, `*model.Receipt` |
| `(*SetCodeProcessor).ProcessSetCodeTransactionBatch` | `[]*types.Transaction`, `[]*types.Receipt`, `*types.Block` | `[]*model.Transaction`, `[]*model.Receipt`, `*model.Block` |
| `ExtractSetCodeAuthorizationsFromTx` | `*types.Transaction` | `*model.Transaction` |
| `IsSetCodeTransaction` | `*types.Transaction` | `*model.Transaction` |
| `GetSetCodeAuthorizationCount` | `*types.Transaction` | `*model.Transaction` |
| `CalculateSetCodeIntrinsicGas` | `*types.Transaction` | `*model.Transaction` |
| `GetSetCodeGasBreakdown` | `*types.Transaction` | `*model.Transaction` |
| `(*UserOpProcessor).ProcessUserOpsFromBlock` | `*types.Block`, `types.Receipts` | `*model.Block`, `[]*model.Receipt` |
| `UserOpBundle.Receipt` (필드) | `*types.Receipt` | `*model.Receipt` |
| `(*ModuleProcessor).ProcessModuleEventsFromBlock` | `*types.Block`, `[]*types.Receipt` | `*model.Block`, `[]*model.Receipt` |

`SetCodeGasBreakdown`은 타입 정의가 그대로다. 비공개 `buildReceiptMap`, `getTransactionSender`도 모델 타입이 됐다.

### `pkg/feature`

시그니처 변경은 없다. `Block.Transactions()`가 뷰 없이도 쌍을 낸다. `TxWithReceipt`와 `Transactions()`의 주석을 고쳤다. 필드 삭제는 D13대로 E4-4로 미뤘다.

### `pkg/chains/evm`

`TxDecoder`, `BodyDecoder` 주석에 `AuthList` 계약을 더했다. `BinaryTxDecoder`는 빠졌다(F1).

### doc 주석 (F2)

- `ProcessSetCodeTransaction`, `ProcessSetCodeTransactionAt`, `ProcessSetCodeTransactionBatch`, `ProcessUserOps`는 새 의미를 적었다.
- `ProcessUserOpsFromBlock`(`userop.go:50-51`)은 블록 해시가 모델 값이고 번들러가 모델 `From`이라는 점을 적지 않는다. 두 점은 D12가 정한 계약이다.
- `IsSetCodeTransaction`, `GetSetCodeAuthorizationCount`(`setcode.go:339`, `:344`)는 모델 `Type`과 `AuthList`를 본다는 점을 적지 않는다.
- `ProcessModuleEventsFromBlock`(`module.go:38`)은 실패 영수증을 건너뛰고 쌍이 아닌 영수증 전부를 돈다는 점을 적지 않는다. main부터 그랬다.
- `getTransactionSender`(`fetcher.go:431-432`)는 "프로필이 복원하지 못하면 0 주소"라고 적는다. 실제 프로필은 복원에 실패하면 디코드 오류를 낸다. 불투명 유형은 노드가 알린 값을 쓴다. 0 주소는 `From`을 채우지 않은 모델에서만 나온다.

---

## 7. 위생

- 커밋 제목 셋은 Conventional Commits 형식이다. 본문에 귀속 문구가 없다.
- Go 코드 diff에 티켓 번호, 내부 결정 ID, 로컬 경로가 없다. 옛 주석의 `D16` 참조는 오히려 지워졌다. `grep -E '[A-Z]{2,}[0-9]*-[0-9]+'`에 걸린 것은 `EIP-7702`뿐이다.
- `progress-e4-2.md`에는 `D11`~`D14`, `E4-2` 같은 작업 식별자가 있다. 이 폴더의 다른 기록 문서와 같은 관례다.
- `progress-e4-2.md:17`의 "열 개 함수"는 D12의 열한 이름과 셈이 다르다. 타입 `SetCodeGasBreakdown`을 뺀 셈으로 보인다. 내용은 맞다.
