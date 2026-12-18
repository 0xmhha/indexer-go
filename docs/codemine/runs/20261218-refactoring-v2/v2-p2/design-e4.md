# V2-P2-e4 설계: 계정 추상화 기능을 모델 영수증으로 옮긴다

기준 main `cc32c9d`(#279). 이 문서는 설계만 담는다. 운영 코드와 테스트는 바꾸지 않았다.

2026-12-18에 사용자 결정 D11~D14를 반영했다. E4-0은 #287(`2a9ba13`)로 머지됐다. E4-1은 없앴고, 도우미 변환은 E4-2로 들어갔다. 5장의 Q1~Q4는 모두 답을 받았다.

계정 추상화 기능 셋(`aa.eip7702`, `aa.erc4337`, `aa.erc7579`)은 지금 `feature.Block`의 go-ethereum 뷰(`Geth`, `GethReceipts`, `GethTx`, `GethReceipt`)를 읽는다. 이 문서는 그 읽기를 모델(`Model`, `Receipts`, `Tx`, `Receipt`)로 옮기는 순서를 정한다. 마지막에는 `pkg/feature`에서 뷰 필드를 지운다.

요약은 다음과 같다.

- 세 기능이 뷰에서 읽는 값은 모두 모델에 있다. 모델에 필드나 확장을 더하지 않는다.
- 그래서 저장 형식은 바뀌지 않는다. Pebble 키와 값, PostgreSQL 열, 골든 키 공간이 그대로다.
- 작업은 네 단계(E4-0, E4-2, E4-3, E4-4)다. E4-1은 D12로 없어졌고 번호는 다른 문서가 가리키므로 비워 둔다. 공개 API는 `pkg/fetch`(E4-2)와 `pkg/feature`(E4-3, E4-4)에서 바뀐다.
- 보드가 적은 "e1~e3 선행"은 마지막 단계 E4-4에만 걸린다. E4-4는 e3가 머지된 뒤에 한다(D13). E4-0은 끝났고 E4-2, E4-3은 지금 시작할 수 있다.
- 사용자 결정 넷(D11~D14)은 모두 받았다(5장). E4 뒤에 순수 이동 PR 하나가 따로 붙는다(D14).

`v2-p2/plan.md`의 e4 설명 중 두 곳을 이 문서가 고친다.

- "`internal/userop`과 `pkg/fetch` 두 곳의 디코더가 바뀐다"는 틀렸다. `internal/userop`과 `internal/module`은 go-ethereum `core/types`를 가져오지 않는다(`grep` 0건). 바뀌는 곳은 `pkg/fetch`의 프로세서뿐이다.
- "`pkg/api`의 어댑터까지 영향이 있는지는 미확인"은 확인했다. 프로세서 생성자와 `fetch.SetCodeIndexer`, `UserOpIndexer`, `ModuleIndexer`를 쓰는 곳은 `internal/features/aa/aa.go` 하나다(`grep` 결과 `aa.go:42,47,113,126,130,132,147,152`). `pkg/api`는 영향이 없다.

---

## 1. geth 뷰와 geth 타입을 쓰는 곳

범위는 `internal/features/aa`, `pkg/feature`, `pkg/fetch/setcode.go`, `pkg/fetch/userop.go`, `pkg/fetch/module.go`와 그 테스트다. `userop.go`가 부르는 `pkg/fetch/fetcher.go`의 도우미도 넣었다. 다음 명령으로 찾고 파일을 읽어 확인했다.

```
grep -rnE '\.Geth\b|GethReceipts|GethTx|GethReceipt\b|Geth:' --include='*.go' .
grep -rln 'go-ethereum/core/types' internal/features/aa pkg/feature pkg/fetch internal/userop internal/module
```

### 기능 쪽: `internal/features/aa/aa.go`

이 패키지에는 테스트 파일이 없다. 프로세서는 `pkg/fetch`에 있다(`aa.go:3-4`의 패키지 주석).

| 위치 | 읽는 값 | 비고 |
| --- | --- | --- |
| `aa.go:12` | `core/types` import | `:50`의 상수 하나 때문에 남는다 |
| `aa.go:50` | `types.SetCodeTxType` | 모델 필드 `t.Tx.Type`과 비교한다. 뷰가 아니라 상수다 |
| `aa.go:53` | `t.GethTx`, `t.GethReceipt` | `ProcessSetCodeTransactionAt`에 넘긴다. 블록 번호·해시·시각은 이미 `b.Model`에서 읽는다 |
| `aa.go:132` | `t.GethReceipt` | `fetch.UserOpBundle.Receipt`에 넣는다. 번들러는 이미 모델 `t.Tx.From`이다 |
| `aa.go:154` | `b.Geth`, `b.GethReceipts` | `ProcessModuleEventsFromBlock`에 넘긴다 |

### 공개 타입: `pkg/feature/feature.go`

| 위치 | 내용 |
| --- | --- |
| `feature.go:19` | `core/types` import |
| `feature.go:48-49` | `Block.Geth *types.Block`, `Block.GethReceipts types.Receipts` |
| `feature.go:194-195` | `TxWithReceipt.GethTx *types.Transaction`, `GethReceipt *types.Receipt` |
| `feature.go:212-215` | `pairTransactions`가 `b.Geth.Transactions()`를 읽는다 |
| `feature.go:219` | `!ok \|\| i >= len(gethTxs) \|\| ri >= len(b.GethReceipts)`이면 쌍을 버린다. 그래서 뷰가 없는 블록은 쌍이 0개다 |
| `feature.go:224` | `GethTx: gethTxs[i], GethReceipt: b.GethReceipts[ri]` |

`Transactions()`를 부르는 운영 코드는 `internal/features/aa/aa.go:49`, `:129`와 `internal/features/address/address.go:51` 셋이다. `address`는 모델 필드만 읽는다(`address.go:51-87`). 하지만 쌍을 만드는 조건이 뷰에 묶여 있어 뷰가 없으면 아무것도 색인하지 않는다.

### 운영 경로 프로세서: `pkg/fetch`

`ProcessSetCodeTransactionAt`(`setcode.go:49-150`)

| 위치 | 읽는 geth 값 |
| --- | --- |
| `setcode.go:51-52` | 인자 `*types.Transaction`, `*types.Receipt` |
| `setcode.go:59` | `tx.Type()`, `types.SetCodeTxType` |
| `setcode.go:63` | `tx.SetCodeAuthorizations()` |
| `setcode.go:66`, `:71` | `tx.Hash()` |
| `setcode.go:74` | `receipt.Status`, `types.ReceiptStatusSuccessful` |

`extractAuthorizationRecord`(`setcode.go:153-203`)와 `validateAuthorization`(`setcode.go:208-235`)

| 위치 | 읽는 geth 값 |
| --- | --- |
| `setcode.go:154`, `:209` | 인자 `types.SetCodeAuthorization` |
| `setcode.go:169` | `auth.Address` |
| `setcode.go:170` | `auth.ChainID.ToBig()` (`uint256` → 새 `*big.Int`) |
| `setcode.go:171` | `auth.Nonce` |
| `setcode.go:172` | `auth.V` |
| `setcode.go:173-174` | `auth.R.ToBig()`, `auth.S.ToBig()` |
| `setcode.go:179` | `auth.Authority()` (서명에서 권한자 주소 복원) |
| `setcode.go:218` | `auth.Nonce == ^uint64(0)` |
| `setcode.go:223` | `auth.R.IsZero() \|\| auth.S.IsZero()` |

`ProcessUserOps` 경로(`userop.go:74-291`)

| 위치 | 읽는 geth 값 |
| --- | --- |
| `userop.go:76` | `UserOpBundle.Receipt *types.Receipt` |
| `userop.go:142-151` | `detectEntryPointTx(*types.Receipt)`: `receipt.Logs`, `log.Topics[0]`, `log.Address` |
| `userop.go:154-291` | `parseUserOpsFromReceipt(*types.Receipt, ...)`: `log.Address`, `log.Topics`, `log.Data`, `log.Index`(`:223`, `:276`), `receipt.TxHash`(`:222`, `:265`) |

`ProcessModuleEventsFromBlock`(`module.go:39-103`)

| 위치 | 읽는 geth 값 |
| --- | --- |
| `module.go:41-42` | 인자 `*types.Block`, `[]*types.Receipt` |
| `module.go:44` | `block == nil \|\| len(receipts) == 0`이면 아무것도 하지 않는다 |
| `module.go:48-49` | `block.NumberU64()`, `block.Time()`. 블록 해시는 읽지 않는다 |
| `module.go:55` | `receipt.Status != types.ReceiptStatusSuccessful` |
| `module.go:59-72` | `log.Topics`, `log.TxHash`, `log.Index` |
| `module.go:113`, `:174` | `processModuleInstalled`, `processModuleUninstalled`의 인자 `*types.Log`. `log.Data`, `log.Address`, `log.TxHash`를 읽는다 |

`ProcessModuleEventsFromBlock`은 쌍이 아니라 블록의 영수증 전부를 돈다(`module.go:54`). `ProcessUserOps`는 영수증 상태를 보지 않는다(`userop.go:94-111`). 두 동작은 지금 그대로 고정한다.

### 호출처가 없는 geth 타입 함수

아래 함수는 운영 코드에서 부르는 곳이 없다. 마지막 두 줄은 비공개 함수다. 이름마다 `grep -rln`으로 확인했다. 부르는 곳은 정의 파일의 테스트이거나 이 표의 다른 함수뿐이었다.

| 위치 | 함수 | 호출처 |
| --- | --- | --- |
| `setcode.go:36-44` | `ProcessSetCodeTransaction` (`block.Hash()`를 쓴다) | `setcode.go:250`, `setcode_test.go` |
| `setcode.go:238-259` | `ProcessSetCodeTransactionBatch` (저장 오류를 경고로 삼킨다, `:250-255`) | `setcode_test.go` |
| `setcode.go:263-307` | `ExtractSetCodeAuthorizationsFromTx` | `setcode_test.go` |
| `setcode.go:310` | `IsSetCodeTransaction` | `setcode_test.go` |
| `setcode.go:315` | `GetSetCodeAuthorizationCount` | `setcode_test.go` |
| `setcode.go:324-371` | `CalculateSetCodeIntrinsicGas` | `setcode_test.go` |
| `setcode.go:417-469` | `SetCodeGasBreakdown`, `GetSetCodeGasBreakdown` | `setcode_test.go` |
| `userop.go:52-70` | `ProcessUserOpsFromBlock` (`block.Hash()`, `getTransactionSender`) | 없음 |
| `fetcher.go:427-436` | `getTransactionSender` (`types.Sender`) | `userop.go:66`, `fetcher_helpers_test.go:98-130` |
| `fetcher.go:415-423` | `buildReceiptMap(types.Receipts)` | `fetcher_helpers_test.go:48-93` |

`CalculateSetCodeTxStats`와 `SetCodeTxStats`(`setcode.go:374-414`)도 테스트만 쓴다. 이 둘은 geth 타입이 아니므로 e4 범위 밖이다.

### 테스트

| 위치 | geth 사용 | 쓰는 이유 |
| --- | --- | --- |
| `pkg/fetch/aa_errors_test.go:43-48` | `types.NewTx(&types.SetCodeTx{...})`, `types.Receipt` | `ProcessSetCodeTransactionAt` 입력 |
| `pkg/fetch/aa_errors_test.go:113-137` | `types.NewBlockWithHeader`, `types.Receipt`, `types.Log` | `ProcessModuleEventsFromBlock` 입력 |
| `pkg/fetch/setcode_test.go` | geth 트랜잭션과 블록(`:174-213`) | 호출처 없는 함수의 테스트 |
| `pkg/fetch/fetcher_helpers_test.go:48-130` | `types.Receipts`, 서명한 geth 트랜잭션 | `buildReceiptMap`, `getTransactionSender`의 테스트 |
| `internal/features/address/creation_test.go:34-35`, `:49-50` | `b.Geth`, `b.GethReceipts` | `pairTransactions`가 쌍을 내게 하려고 빈 뷰를 채운다 |
| `pkg/app/userop_entrypoints_test.go` | geth로 만든 테스트 체인 | 뷰를 읽지 않는다. 끝에서 끝 동작 확인용이다 |

### 뷰를 채우는 곳

운영에서 `feature.Block`을 만드는 곳은 둘이다(`feature.Block{` `grep`, 테스트 제외).

- `pkg/fetch/fetched.go:136` `featureBlock()`. 실시간 색인, 상태 준비, 실행 모드 쓰기가 모두 이 함수를 거친다(`fetched.go:130-132`, `prepare.go:27`, `execution.go:109,117`).
- `pkg/fetch/writer.go:353-355` 백필.

두 곳 모두 `fetchedFromModel`(`fetched.go:44-50`)이 만든 `fb.geth`, `fb.gethReceipts`를 넣는다. 이벤트도 같은 뷰를 쓴다(`index_block.go:99`, `fetcher_events.go:42,46`, `fetched.go:80-110`). 이벤트 쪽은 e5 범위다.

---

## 2. 모델 대응값과 동치

### gethconv가 뷰를 만드는 방식

뷰의 값이 모델에서 그대로 복사되는지, 다시 계산되는지를 먼저 정리한다.

- 블록 헤더: `BlockToGeth`(`gethconv.go:207-249`)가 헤더를 새로 만든다. `Number`(`:218`)와 `Time`(`:221`)은 복사한다. 블록 해시는 go-ethereum 규칙으로 다시 계산한다(`:249`). WBFT 블록에서는 모델 해시와 다르다. aa 기능은 운영 경로에서 뷰의 블록 해시를 읽지 않는다.
- 트랜잭션: `BlockToGeth`는 모델 트랜잭션마다 `TxToGeth`를 하나씩 부른다(`:236-241`). `TxToGeth`(`:255-277`)는 `Raw`를 `UnmarshalBinary`로 디코드한다(`:258`). 성공하면 같은 트랜잭션이다. 실패하면 `DynamicFeeTx`(`:267`)나 `LegacyTx`(`:273`)로 다시 만든다. 이때 유형과 해시가 모델과 달라진다. StableNet `0x16`이 이 경우다.
- 인가 목록: 뷰의 인가 목록은 `Raw`를 디코드해서 얻는다. 모델 `AuthList`를 복사하지 않는다. 모델 `AuthList`는 `ConvertTx`(`:169-205`)가 채운다. `ConvertTx`는 같은 geth 트랜잭션에서 `Raw`(`:170`, `:187`)와 `AuthList`(`:195-199`)를 함께 만든다. 그래서 표준 체인 디코더를 거친 유형 4 트랜잭션은 두 값이 일치한다.
- 영수증: `ReceiptToGeth`(`:280-300`)가 `Status`(`:283`), `TxHash`(`:286`), `Logs`(`:294`)를 복사한다. 다시 계산하는 값은 없다. `ReceiptsToGeth`(`:312-318`)는 길이와 순서를 그대로 둔다.
- 로그: `LogToGeth`(`:131-137`)가 `Address`, `Topics`, `Data`, `TxHash`, `Index`를 포함한 9개 필드를 복사한다. `Topics`와 `Data`는 슬라이스를 공유한다.

### 쓰는 곳별 대응표

| 옛 읽기 | 모델 값 | gethconv 동작 | 동치 조건 |
| --- | --- | --- | --- |
| `tx.Type()` (`setcode.go:59`) | `Transaction.Type` (`model.go:62`) | 유형 4는 `Raw` 디코드로 같은 값. `0x16`은 2로 바뀜 | aa가 이미 모델 유형으로 거른다(`aa.go:50`). 프로세서에는 모델 유형 4만 온다 |
| `tx.SetCodeAuthorizations()` (`:63`) | `Transaction.AuthList` (`model.go:78`, 원소 `model.go:111-117`) | `Raw`에서 디코드 | `Raw`와 `AuthList`가 같은 트랜잭션에서 나왔을 때 같다. 5장 Q1(결정 D11: `AuthList`) |
| `tx.Hash()` (`:66`, `:71`) | `Transaction.Hash` (`model.go:61`) | 유형 4는 `Raw`에서 계산한 같은 값 | `ConvertTx`가 `Hash: tx.Hash()`로 채운다(`gethconv.go:176`) |
| `receipt.Status` (`:74`, `module.go:55`) | `Receipt.Status` (`model.go:128`), 상수 `model.ReceiptStatusSuccessful` (`model.go:122`) | 복사(`:283`) | 항상 같다 |
| `auth.Address`, `Nonce`, `V` (`:169`, `:171-172`, `:218`) | `SetCodeAuthorization.Address`, `Nonce`, `V` | 복사 | 항상 같다 |
| `auth.ChainID.ToBig()`, `R.ToBig()`, `S.ToBig()` (`:170`, `:173-174`) | `SetCodeAuthorization.ChainID`, `R`, `S` (`*big.Int`) | `ConvertTx`가 `ToBig()`로 채운다(`:197`) | 새 코드는 nil이 아닌 새 값을 만든다. 아래 규칙 1 |
| `auth.R.IsZero() \|\| auth.S.IsZero()` (`:223`) | 같은 필드 | 해당 없음 | 규칙 2 |
| `auth.Authority()` (`:179`) | 저장된 값이 아니라 계산이다 | 해당 없음 | `gethconv.AuthToGeth(a).Authority()`. 규칙 3 |
| `receipt.Logs` (`userop.go:143`, `:170`, `:210`, `module.go:59`) | `Receipt.Logs` (`model.go:136`) | 복사(`:294`, `:131-137`) | 항상 같다 |
| `log.Address`, `Topics`, `Data`, `TxHash`, `Index` | `Log` 같은 이름 필드 (`model.go:147-157`). `Index`는 둘 다 `uint` | 복사 | 항상 같다 |
| `receipt.TxHash` (`userop.go:222`, `:265`) | `Receipt.TxHash` (`model.go:138`) | 복사(`:286`) | 항상 같다 |
| `block.NumberU64()`, `block.Time()` (`module.go:48-49`) | `Block.Number`, `Block.Time` | 복사(`:218`, `:221`) | 항상 같다 |
| `b.GethReceipts` 전체 (`aa.go:154`) | `b.Receipts` | 길이와 순서 유지(`:312-318`) | 항상 같다 |
| `t.GethTx`, `t.GethReceipt` 쌍 (`aa.go:53`, `:132`) | `t.Tx`, `t.Receipt` | 같은 인덱스의 변환본 | 규칙 6 |

### 새 코드가 지킬 규칙

1. **큰 정수는 nil이 아닌 새 값으로 복사한다.** 옛 코드의 `ToBig()`는 항상 새 `*big.Int`를 돌려준다. 기록은 JSON으로 저장된다(`pkg/storage/pebble_setcode.go:474`, `pkg/storage/postgres/setcode.go:111`). `*big.Int` nil은 `null`로, 0은 `0`으로 직렬화된다. 그래서 `chainId`가 0인 인가(모든 체인용)가 `null`로 바뀌면 저장 값이 달라진다. 새 코드는 `x == nil`이면 `new(big.Int)`, 아니면 `new(big.Int).Set(x)`를 쓴다. 모델 값을 그대로 가리키지 않는다.
2. **R, S의 0 검사는 `x == nil || x.Sign() == 0`으로 옮긴다.** 이 분기(`setcode.go:223`)는 지금 도달할 수 없다. `Authority()`가 먼저 `crypto.ValidateSignatureValues`를 부르고(go-ethereum v1.16.5 `core/types/tx_setcode.go:120`), 이 함수가 1보다 작은 R, S를 거부한다(`crypto/crypto.go:289-290`). 그러면 `recovery_failed`로 끝난다(`setcode.go:180-187`). 그래도 동작을 바꾸지 않으려고 검사를 남긴다.
3. **권한자 복원은 `gethconv.AuthToGeth(a).Authority()`로 한다.** GraphQL이 이미 같은 방법을 쓴다(`pkg/api/graphql/mappers.go:195-210`). `AuthToGeth`(`gethconv.go:322-334`)는 nil `ChainID`, `R`, `S`를 0으로 둔다. 모델 값이 go-ethereum `uint256`에서 왔으므로 범위를 넘지 않는다.
4. **유형 상수는 go-ethereum `types.SetCodeTxType`을 그대로 쓴다.** 모델 패키지에는 트랜잭션 유형 상수가 없다(`pkg/core/model`에서 `TxType` `grep` 0건). GraphQL과 JSON-RPC도 이 상수를 모델 필드와 비교한다(`mappers.go:195`, `pkg/api/jsonrpc/methods.go:523`). 상수만 쓰므로 `aa.go`와 `setcode.go`는 `core/types` import를 유지한다. 영수증 상태 상수는 `model.ReceiptStatusSuccessful`로 바꾼다.
5. **모듈 처리는 `b.Receipts`를 순서대로 돈다.** 쌍이 아니라 전부다. 실패 영수증만 건너뛴다. UserOperation 처리는 영수증 상태를 보지 않는 지금 동작을 유지한다. 이 단계에서 동작을 "고치지" 않는다.
6. **쌍은 모델 해시로만 만든다.** 운영에서 뷰의 트랜잭션 수는 모델과 같다. `BlockToGeth`가 모델 트랜잭션마다 하나씩 넣고(`gethconv.go:236-241`), `TxToGeth`는 오류를 내지 않는다(`:255-277`). 영수증 수도 같다(`:312-318`). 그래서 `feature.go:219`의 길이 조건은 운영에서 쌍을 버린 적이 없다. 차이는 뷰 없이 만든 테스트 블록에서만 생긴다.

### 모델에 없는 값

없다. 세 기능이 읽는 값은 위 표의 모델 필드로 모두 채워진다. 권한자 주소는 저장된 값이 아니라 서명에서 계산하는 값이다. 모델에 필드를 더할 이유가 아니다.

다만 인가 목록의 정본이 `Raw`에서 `AuthList`로 바뀐다. 두 값이 다를 수 있는 경우는 사용자 디코더가 유형 4를 직접 만들 때뿐이다. 지금 등록된 사용자 트랜잭션 디코더는 StableNet `0x16`의 둘이다(`x/stablenet/profile.go:37-38`). 블록 본문 디코더를 바꾼 프로필은 없다(`WithBodyDecoder`, `WithHeaderDecoder` `grep`에서 `pkg/chains/evm/hooks.go` 정의 밖 0건). 기본 본문 디코더는 `decodeTxBinary`를 거쳐 `RecoverTx`를 부른다(`hooks.go:143-156`, `binary.go:122-135`). JSON 경로도 `RecoverTx`를 부른다(`evm.go:254`). 이 정본 변경은 5장 Q1에서 결정을 받았다(D11, A).

### 저장 형식 영향

바뀌지 않는다. 근거는 다음과 같다.

- 저장 코드(`pkg/storage`, `pkg/storage/postgres`)를 고치지 않는다.
- 기록 타입(`pkg/core/port/setcode.go:12-37`, `internal/userop`, `port.InstalledModule`)을 고치지 않는다.
- 기록에 들어가는 값은 2장 표대로 옛 값과 같다. 큰 정수의 nil과 0 차이는 규칙 1로 막는다.
- 모델 코덱이 `Raw`와 `AuthList`를 둘 다 저장한다(`pkg/core/model/codec.go:91`, `:363-368`, `:396-408`). 저장된 블록에서 백필해도 같은 입력을 얻는다.

E4-2~E4-4가 바이트 그대로 지켜야 하는 골든 줄은 다음과 같다.

| 기능 | `pkg/app/testdata/golden/keyspace.txt` 줄 |
| --- | --- |
| `aa.eip7702` (블록 7, 인가 1개) | 78-81, 351-354 |
| `aa.erc4337` (블록 8, EntryPoint v0.7) | 22, 82, 113, 411-414 |
| `aa.erc7579` (블록 9 설치, 블록 11 해제) | 50-51, 348-350 |

`keyspace-stablenet.txt`에는 aa 데이터 키가 없다(`setcode`, `userop`, `module`, `bundler`, `smartaccount` `grep` 0건). 그래서 StableNet 모양 입력(`0x16`, WBFT 해시)은 E4-0의 기능 골든이 고정한다.

---

## 3. 단계

한 단계가 커밋 하나다. 단계마다 다음 세 조합으로 증명한다. e2 리뷰(`review-e2.md`)의 방법과 같다.

- A: 옛 코드와 옛 테스트가 통과한다.
- B: 옛 코드에 새 테스트를 얹으면 실패한다. 컴파일 실패도 실패로 친다.
- C: 새 코드와 새 테스트가 통과한다. 골든은 `-update` 없이 통과한다.

| 단계 | 커밋 제목 | 공개 API 변경 | 저장 형식 | 선행 조건 |
| --- | --- | --- | --- | --- |
| E4-0 | `test: pin account abstraction feature storage` | 없음 | 없음 | 없음 |
| E4-2 | `refactor: read the model in account abstraction processors` | **`pkg/fetch` 시그니처 변경**(도우미 열한 개 포함), `pkg/chains/evm` 문서 계약 | 없음 | E4-0(머지됨, #287). D11, D12 반영 |
| E4-3 | `refactor: pair feature transactions without the go-ethereum view` | **`pkg/feature` 동작 변경** | 없음 | E4-2 |
| E4-4 | `refactor: drop the go-ethereum view from feature blocks` | **`pkg/feature` 공개 필드 삭제** | 없음 | E4-3, e1과 e3 머지(e3를 기다린다). D13 |

저장 형식을 바꾸는 단계는 없다. 모든 단계의 GREEN에 "골든 키 공간과 E4-0 골든이 `-update` 없이 통과"가 들어간다. 공개 API를 바꾸는 단계는 굵게 표시했다. CLAUDE.md는 어떤 패키지도 호환성을 약속하지 않는다고 적는다. 그래도 `pkg/feature`는 확장 지점이므로 PR 설명에 바뀐 점을 적는다.

### E4-0 특성화 테스트 (테스트만)

옛 코드에서 먼저 쓰고 통과시킨다. 이후 단계는 이 골든을 다시 만들지 않는다.

**새 파일**: `internal/features/aa/handler_test.go`, `internal/features/aa/testdata/handle_block.golden`.

**실행 방법**

1. `storage.NewPebbleStorage(storage.DefaultConfig(t.TempDir()))`로 저장소를 연다.
2. 시나리오의 모델 블록을 `SetBlock`(`pkg/storage/pebble_model.go:21`)으로 먼저 저장한다. 이유가 있다. `IncrementSetCodeStats`는 저장된 블록의 시각을 읽고, 없으면 벽시계로 떨어진다(`pebble_setcode.go:570`, `:597-602`). 먼저 저장해야 값이 결정적이다.
3. `feature.Build([]string{EIP7702, ERC4337, ERC7579}, feature.Deps{Storage: db})`로 운영과 같은 파이프라인을 만든다. `Settings`가 nil이면 알려진 EntryPoint만 쓴다(`feature.go:107-112`, `aa.go:78-80`).
4. 뷰는 손으로 만들지 않는다. 운영과 같은 `gethconv.BlockToGeth`, `gethconv.ReceiptsToGeth`로 채운다. e2 리뷰가 지적한 수동 복사의 한계를 피한다.
5. `Pipeline.HandleBlock`(`feature.go:505`)을 한 번 부른다.
6. aa 접두사만 덤프한다. `/data/setcode/`, `/index/setcode/`, `/data/module/`, `/index/module/`, `/data/userop/`, `/index/userop/`, `/data/bundler/`, `/data/factory/`, `/data/paymaster/`, `/data/smartaccount/`(`pkg/storage/schema.go:90-146`). 블록 키는 빼야 한다. 형식은 e1의 `handle_block.golden`처럼 `키 = 값`의 16진수다. `-update` 플래그로만 다시 쓴다.

**시나리오 블록**: 번호 100, 시각 1,700,000,000. 모델 해시는 go-ethereum 규칙과 다른 임의 값이다. `Extra`는 97바이트로 둔다(WBFT 헤더처럼 32바이트를 넘는다). 계정은 `testchain.NewAccount(n)`(`pkg/testchain/chain.go:30`)로 만든다. 로그 `Index`는 블록 안에서 0부터 차례로 붙인다. 영수증의 `TxHash`, `TxIndex`도 채운다.

| # | 트랜잭션 | 영수증 | 고정하는 동작 |
| --- | --- | --- | --- |
| 0 | 유형 4. geth `SetCodeTx`를 서명해 `gethconv.RecoverTx`로 모델을 만든다. 인가 넷: (a) 체인 1, 대상 T1 서명, (b) 체인 0, 대상 0 주소 서명, (c) 서명 없음(R=S=0), (d) 논스 2^64-1 서명 | 성공 | 적용과 위임 설정, 위임 해제, `chainId` 0의 직렬화, `recovery_failed`와 권한자 통계 생략, `nonce_overflow` |
| 1 | 유형 4, 인가 하나 | 실패 | `Applied=false`, `Error=""` |
| 2 | 유형 `0x16` 모델을 직접 만든다. `ChainID`, `GasTipCap`, `GasFeeCap`, `From`(번들러)을 채우고 `Raw`는 go-ethereum이 디코드하지 못하는 `0x16` 바이트열로 둔다 | 성공. EntryPoint v0.7에서 `AccountDeployed`(팩토리, 페이마스터), `UserOperationRevertReason`, 페이마스터가 있는 `UserOperationEvent`, 페이마스터가 없는 `UserOperationEvent`, 토픽 3개인 잘못된 `UserOperationEvent`. 다른 주소가 낸 `UserOperationEvent` 하나 | 번들러는 모델 `From`, 팩토리와 리버트 사유 연결, 잘못된 로그와 다른 주소 로그 무시, `BundleIndex`, `UserLogsStartIndex` |
| 3 | 레거시 | 성공. 알려지지 않은 주소의 `UserOperationEvent`만 | EntryPoint 거래로 보지 않는다 |
| 4 | 레거시 | 성공. `ModuleInstalled`(M1), 데이터 32바이트인 `ModuleInstalled`, `ModuleUninstalled`(M1), 설치 기록이 없는 `ModuleUninstalled`(M2) | 설치, 잘못된 로그 건너뛰기, 해제, `port.ErrNotFound` 건너뛰기(`module.go:79-88`, `pebble_module.go:33`, `:376-379`) |
| 5 | 레거시 | 실패. `ModuleInstalled`(M3)와 EntryPoint v0.7의 `UserOperationEvent` | 모듈은 실패 영수증을 건너뛰고, UserOperation은 지금처럼 색인한다 |
| 6 | 레거시 | 없음 | 쌍이 없으면 SetCode와 UserOperation이 보지 않는다 |
| 영수증만 | 블록에 없는 `TxHash` | 성공. `ModuleInstalled`(M4) | 모듈은 쌍이 아니라 영수증 전부를 돈다 |

**뷰 손실 특성화**: 같은 파일에 `TestGethViewDiffersFromModel`을 둔다. `gethconv.BlockToGeth`를 직접 불러 다음을 단언한다. 보드가 P2-e 공통 RED로 요구한 "뷰 해시 드리프트"(`plan.md:216`)를 이 테스트가 처음으로 채운다(`grep`으로 기존 테스트 없음 확인).

- 뷰 블록 해시가 모델 해시와 다르다.
- 2번(`0x16`)의 뷰 트랜잭션은 유형이 `types.DynamicFeeTxType`이고 해시가 모델과 다르다.
- 0번(유형 4)의 뷰 트랜잭션 해시는 모델과 같다. 뷰의 `SetCodeAuthorizations()`는 모델 `AuthList`의 각 원소를 `gethconv.AuthToGeth`로 바꾼 값과 필드마다 같다. E4-2가 기대는 `Raw`와 `AuthList`의 일치를 고정한다.

**체인 디코더 특성화**: `pkg/chains/evm/evm_test.go:122`의 `checkTx`는 `AuthList`의 길이만 본다. 이를 원소마다 `ChainID`, `Address`, `Nonce`, `V`, `R`, `S`를 비교하도록 넓힌다. JSON 경로(`:77`)와 바이너리 경로(`:228`)가 함께 쓰는 함수다. 기본 시나리오의 블록 7이 유형 4를 담는다(`pkg/testchain/scenario.go:130-146`).

**RED**: 특성화이므로 실패하는 RED가 아니다. 옛 코드에서 통과해야 한다(A).

**GREEN**: 세 테스트가 main에서 통과한다. `-count=2`로 두 번 돌려 결과가 같다. `updateStats`는 맵을 돌지만(`userop.go:294-391`) 저장되는 최종 값은 순서와 무관하다고 본다. 이 판단은 코드만 읽은 것이라 `-count=2`로 확인한다.

**위험**: 낮다. 운영 코드를 바꾸지 않는다.

### E4-1 (없어졌다)

결정 D12(B)로 호출처 없는 geth 도우미를 지우지 않고 모델 타입으로 바꿔 공개로 남긴다. 변환은 E4-2가 한다. 번호는 다른 문서와 커밋 기록이 가리키므로 다시 매기지 않는다.

### E4-2 프로세서가 모델을 읽는다

**바꾸는 것**

- D12: 1장 "호출처가 없는 geth 타입 함수" 표의 도우미를 모델 타입으로 바꾸고 공개로 남긴다. 같은 파일의 시그니처 변경과 함께 한다.
  - `ProcessSetCodeTransaction`, `ProcessUserOpsFromBlock`: 블록 해시는 `block.Hash()`가 아니라 모델 블록의 해시를 쓴다. go-ethereum 규칙으로 다시 계산하지 않는다.
  - `ProcessSetCodeTransactionBatch`: 저장 오류를 경고로 남기고 계속하는 동작을 그대로 둔다. 운영 경로와 다른 동작임을 doc comment에 적는다.
  - `ExtractSetCodeAuthorizationsFromTx`, `IsSetCodeTransaction`, `GetSetCodeAuthorizationCount`, `CalculateSetCodeIntrinsicGas`, `SetCodeGasBreakdown`, `GetSetCodeGasBreakdown`와 비공개 `getTransactionSender`, `buildReceiptMap`도 모델 타입을 받게 바꾼다.
  - 이 함수들의 테스트(`setcode_test.go`, `fetcher_helpers_test.go`)도 모델 타입으로 바꾼다. 지우지 않는다.
- `pkg/fetch/setcode.go`: `ProcessSetCodeTransactionAt(ctx, tx *model.Transaction, receipt *model.Receipt, blockNumber uint64, blockHash common.Hash, blockTimestamp uint64, txIndex uint64)`. 본문은 2장 대응표와 규칙 1~4를 따른다. `extractAuthorizationRecord`와 `validateAuthorization`은 `model.SetCodeAuthorization`을 받는다.
- `pkg/fetch/userop.go`: `UserOpBundle.Receipt *model.Receipt`. `detectEntryPointTx`와 `parseUserOpsFromReceipt`는 `*model.Receipt`를 받는다. 본문은 필드 이름이 같아 그대로다.
- `pkg/fetch/module.go`: `ProcessModuleEventsFromBlock(ctx, block *model.Block, receipts []*model.Receipt)`. 이름과 nil 검사(`:44`)는 유지한다. `block.Number`, `block.Time`, `model.ReceiptStatusSuccessful`을 쓴다. 두 내부 함수는 `*model.Log`를 받는다.
- `internal/features/aa/aa.go`: `:53`은 `t.Tx`, `t.Receipt`를, `:132`는 `t.Receipt`를, `:154`는 `b.Model`, `b.Receipts`를 넘긴다.
- `pkg/fetch/aa_errors_test.go`: 입력만 모델 타입으로 바꾼다. 단언은 그대로 둔다.
- 새 단위 테스트 `TestSetCodeRecordCopiesBigInts`(`pkg/fetch`): `ChainID`가 nil인 모델 인가는 기록에서 0이 되고 JSON에 `"chainId":0`으로 나온다. 프로세서가 끝난 뒤 모델의 `R`을 바꿔도 기록 값은 그대로다.
- `pkg/chains/evm/hooks.go:29-33`의 `BodyDecoder` 주석과 `evm.go:83`의 `WithTxDecoder` 주석에 한 문장을 더한다. "유형 4 트랜잭션은 `AuthList`를 채워야 한다. 기능은 `Raw`를 다시 디코드하지 않는다." D11(A)에 따라 한다.

**RED**: B 조합이다. 옛 코드 위에 모델 타입의 `aa_errors_test.go`, 도우미 테스트와 새 단위 테스트를 얹으면 컴파일되지 않는다. 도우미의 블록 해시가 모델에서 나오는지는 `ProcessUserOpsFromBlock`과 `ProcessSetCodeTransaction`의 단위 테스트로 단언한다. 동치는 E4-0 골든이 증명한다. 골든은 A와 C에서 모두 `-update` 없이 통과해야 한다.

**GREEN**

- `go test ./internal/features/aa/ ./pkg/fetch/ ./pkg/chains/evm/`
- `go test ./pkg/app -run 'TestGolden|TestIndexIsDeterministic|TestConfiguredEntryPoints|TestMultiChainEntryPoints'`
- `go test ./pkg/storage -run 'TestPortContracts'`
- `make lint`
- `grep -nE 'types\.(Block|Transaction|Transactions|Receipt|Receipts|Log|SetCodeAuthorization)\b' pkg/fetch/setcode.go pkg/fetch/userop.go pkg/fetch/module.go internal/features/aa/aa.go`가 0건이다. `types.SetCodeTxType`은 허용한다.

**위험**: 중간이다. 실수하기 쉬운 곳은 셋이다.

- 큰 정수의 nil과 0. 규칙 1과 새 단위 테스트가 막는다.
- 모델 값을 기록이 그대로 가리키는 것. 같은 테스트가 막는다.
- 도우미를 옮기다 동작을 바꾸는 것. 배치 도우미의 경고 후 계속은 그대로 두고 문서로만 알린다.
- 동작을 "고치는" 것. UserOperation의 실패 영수증 처리, 모듈의 전체 영수증 순회를 바꾸지 않는다. E4-0 골든의 5번과 "영수증만" 줄이 막는다.

### E4-3 쌍을 모델로만 만든다

**바꾸는 것**: `pairTransactions`(`feature.go:207-228`)는 모델 해시로 영수증을 찾으면 쌍을 만든다. 뷰가 있고 인덱스가 범위 안이면 `GethTx`, `GethReceipt`를 지금처럼 채운다. 없으면 nil로 둔다. `TxWithReceipt`와 `Transactions()`의 주석(`feature.go:188-199`)을 맞춘다. 트랜잭션은 영수증이 없을 때만 빠진다고 적는다.

**RED**

1. `pkg/feature`에 `TestTransactionsWithoutGethView`를 쓴다. 뷰 없는 블록에 트랜잭션 셋과 순서가 섞인 영수증 둘을 둔다. 쌍 둘이 모델 인덱스 순서로 나오고 `Index`가 모델 인덱스이며 `GethTx`가 nil인지 본다. 옛 코드는 쌍을 0개 내므로 실패한다.
2. `internal/features/aa`에 `TestHandleBlockGoldenModelOnly`를 쓴다. E4-0과 같은 시나리오를 `Geth`, `GethReceipts` 없이 돌리고 같은 골든 파일과 비교한다. E4-2 코드에서는 쌍이 없어 SetCode와 UserOperation 키가 빠지므로 실패한다. 모듈 키는 E4-2부터 모델로 나오므로 이 실패는 패닉 없이 골든 불일치로 나온다.

호환 테스트 `TestTransactionsKeepGethViewWhenPresent`도 함께 둔다. 뷰가 있으면 `GethTx`, `GethReceipt`가 같은 인덱스로 채워지는지 본다. 이 테스트는 바꾸기 전후 모두 통과한다. E4-4에서 지운다.

**GREEN**: RED 두 테스트와 호환 테스트가 통과한다. `internal/features/address/creation_test.go`가 고치지 않고 통과한다. E4-2의 `pkg/app` 명령이 통과한다.

**위험**: 낮다. 운영 블록에는 늘 뷰가 있고(1장 "뷰를 채우는 곳"), 길이가 같아 쌍이 바뀌지 않는다(규칙 6). 뷰 없는 블록을 만드는 테스트는 `pkg/feature`, `internal/features/{agg,balance,dex}`, `x/stablenet/features/systemcontracts`, `pkg/features/records`에도 있다. 이 테스트들은 `address`나 aa 기능을 돌리지 않는다(`grep`으로 확인). 그래서 쌍이 새로 생겨도 단언이 바뀌지 않는다.

### E4-4 `feature.Block`에서 geth 뷰를 지운다 (D13, 완료: `progress-e4-4.md`)

**선행 조건**: e1(`token.transfers`, `transfers.go:98`, #283으로 머지됨)과 e3(`wbft`, `wbft.go:80`, #295로 머지됨)이 머지됐다. 저장소 전체에서 `grep -rnE '\.Geth\b|GethReceipts|GethTx|GethReceipt\b' --include='*.go' internal x pkg`가 `pkg/feature`, `pkg/fetch/fetched.go`, `pkg/fetch/writer.go`, 그리고 E4-3의 호환 테스트 밖에서 0건이다.

**바꾸는 것**

- `pkg/feature/feature.go`: `Block.Geth`, `GethReceipts`(`:48-49`), `TxWithReceipt.GethTx`, `GethReceipt`(`:194-195`), 뷰 처리(`:212-215`, `:224`), import(`:19`)를 지운다. `Block` 주석(`:38-43`)에서 뷰 설명을 뺀다.
- `pkg/fetch/fetched.go:136`과 `pkg/fetch/writer.go:354`에서 두 인자를 뺀다. `fb.geth`와 `fb.gethReceipts`는 이벤트가 쓰므로 남긴다(e5).
- `internal/features/address/creation_test.go:34-35`, `:49-50`과 `core/types` import를 지운다.
- `internal/features/aa/handler_test.go`: 뷰를 채우던 E4-0 변형을 지우고 모델만 쓰는 변형을 남긴다. 골든 파일은 그대로다. `TestGethViewDiffersFromModel`은 `gethconv`를 직접 부르므로 남는다.
- E4-3의 호환 테스트를 지운다.

**RED**: `pkg/feature`에 `TestBlockCarriesNoGethView`를 쓴다. `reflect`로 `Block`과 `TxWithReceipt`의 필드를 돈다. 포인터와 슬라이스는 원소 타입까지 벗긴다. 그 타입의 패키지 경로가 `github.com/ethereum/go-ethereum/core/types`인 필드가 없어야 한다고 단언한다. 옛 코드에서는 `Geth` 필드 때문에 실패한다. 이후 회귀도 막는다.

**GREEN**

- `go build ./...`, `make test-examples`
- `go test ./pkg/feature/ ./pkg/fetch/ ./internal/features/... ./x/stablenet/features/...`
- E4-2의 `pkg/app`, `porttest` 명령
- `grep -rnE '\.Geth\b|GethReceipts|GethTx|GethReceipt\b' --include='*.go' internal x pkg/feature`가 0건
- `grep -n 'go-ethereum/core/types' pkg/feature/*.go`가 테스트 밖에서 0건

**위험**: 중간이다. 공개 확장 지점의 필드를 지운다. 머지 전 다른 브랜치가 이 필드를 쓰면 컴파일이 깨진다. 선행 조건의 `grep`을 머지 직전에 다시 돌린다.

### 결정 뒤의 단계 순서

- D11(A): E4-2의 인가 정본은 `AuthList`다.
- D12(B): E4-1이 없어지고 도우미 변환이 E4-2에 들어갔다. 도우미의 테스트도 모델 타입으로 바뀐다.
- D13(A): 뷰 필드는 E4-4에서 지운다. e3가 머지된 뒤에 한다.
- D14(D): E4-4 뒤에 별도 순수 이동 PR이 하나 붙는다(아래).

### E4 뒤 별도 PR: aa 프로세서를 `pkg/features/aa`로 옮긴다 (D14)

상태(2026-12-18): 구현했다. 결과는 `progress-d14.md`에 있다. 아래는 설계 당시의 계획이다. 구현은 `buildReceiptMap`과 `getTransactionSender`도 함께 옮겼다(프로세서만 쓰는 도우미라서).

E4-4까지 끝난 뒤에 한다. 순수 이동이다. 로직과 시그니처를 바꾸지 않는다.

- 대상: `pkg/fetch`의 `setcode.go`, `userop.go`, `module.go`와 그 테스트, D12가 공개로 남긴 도우미.
- 새 위치: `pkg/features/aa`. `internal`이 아니라 공개 패키지다. D12의 공개 도우미를 밖에서 계속 가져다 쓸 수 있다.
- `internal/features/aa/aa.go`의 호출처를 새 패키지로 바꾼다. `pkg/fetch`의 aa 공개 API는 이 PR에서 사라진다.
- 증명: `git diff -M`으로 이동만 있음을 보인다. E4-0 골든이 `-update` 없이 통과한다. 새 패키지가 `pkg/fetch`를 거꾸로 가져오지 않는지 AST 경계 게이트(`coupling_test.go`)로 확인한다.
- 이 PR의 커밋 제목 후보: `refactor: move account abstraction processors to pkg/features/aa`.

---

## 4. 다른 작업과의 관계

### e5와 결정 D6

사용자는 D6에서 `fetchedBlock.geth`를 이번 차수에 없애기로 정했다. 순서는 e1~e4 뒤, P1-c 뒤다. 먼저 아웃박스 이벤트 바이트 골든을 만든다(보드 README "사용자 결정 기록", 2026-12-18 V2-P2 D6).

- e4는 이벤트와 아웃박스를 건드리지 않는다. `fetched.go:80-110`, `fetcher_events.go:42,46`, `index_block.go:99`는 그대로다.
- E4-4가 e5보다 먼저다. `featureBlock()`(`fetched.go:136`)이 `fb.geth`를 넘기는 동안 e5는 `fb.geth`를 지울 수 없다.
- E4-4 뒤 `fb.geth`를 읽는 곳은 위 세 이벤트 경로뿐이다. e5의 범위가 `pkg/fetch`와 `pkg/events`로 줄어든다.
- `gethconv.BlockToGeth`는 `pkg/source/facts/client.go:20`도 쓴다. 그래서 e5가 이 함수를 지운다고 단정할 수 없다. e5가 지우면 E4-0의 `TestGethViewDiffersFromModel`도 e5가 함께 정리한다.

### e1, e3

E4-4만 e1과 e3에 걸린다. E4-0~E4-3은 e1(`internal/features/token`)이나 e3(`x/stablenet/features/wbft`, `x/stablenet/consensus`)과 파일이 겹치지 않는다. e1은 브랜치 `refactor/token-transfers-model-receipts`에 있고 아직 머지되지 않았다. e3는 P2-c(`refactor/wbft-capability`, 머지 전)에 기대며 브랜치가 아직 없다.

### P2-d (#276 머지됨)

P2-d는 `BodyDecoder` 같은 훅을 더했다. 훅 계약(`hooks.go:29-33`)은 트랜잭션의 `BlockHash`, `BlockNumber`, `Index`만 요구하고 `AuthList`는 말하지 않는다. E4-2부터 aa는 `AuthList`를 정본으로 읽는다. 그래서 E4-0이 디코더 동치 테스트를 넓히고, E4-2가 훅 주석에 계약을 적는다. 기본 디코더는 이미 `AuthList`를 채우므로 코드 변경은 없다.

### P2-a 수수료 위임 `0x16` (PR #275 대기)

P2-a는 `0x16` 디코더를 `pkg/chains/capabilities/feedelegation`으로 옮긴다. 모델 `From`은 복원한 발신자로 그대로다(main `x/stablenet/feedelegation.go:247`, 브랜치 `decode.go:159`). aa는 e4 전후 모두 모델 `From`을 번들러로 쓴다(`aa.go:132`). 대납자는 `feature.DelegatedFeePayer`로 따로 읽으며 aa는 쓰지 않는다. P2-a의 코드 변경 파일은 `pkg/chains/capabilities/feedelegation`, `pkg/chains/coupling_test.go`, `x/stablenet` 셋이다. e4와 겹치지 않는다. E4-0의 `0x16` 트랜잭션은 손으로 만든 모델이라 디코더 위치와 무관하다. 순서 제약은 없다.

### P1-c

P1-c는 `pkg/fetch`의 `fetcher_processing.go`, `index_block.go:70`, `execution.go:113`을 바꾼다(`v2-p1/plan.md` P1-c 절). e4의 파일과 겹치지 않는다. 보드의 "P1-c 먼저"(`plan.md:362`)는 e5의 `fetched.go` 때문이다.

### P3A

P3A는 `pkg/storage/postgres`의 `setcode.go`, `userop.go`, `module.go`를 바꾼다. e4는 저장 코드를 바꾸지 않는다. E4-0 골든은 Pebble만 고정한다. 두 작업이 같은 시기에 머지되면 `make test-postgres`의 `TestPostgresMatchesPebble`로 PostgreSQL 쪽 동치를 한 번 확인한다.

### P5 문서

`v2-p5/plan.md` 5.3과 `v2-p5/checklist.md`의 P5-6, P5-7은 aa 시그니처 변경과 뷰 필드 삭제를 다시 적고 있다. e4가 이 항목을 대신한다. P5 문서는 다른 작업 폴더라 여기서 고치지 않았다. 오케스트레이터가 정리해야 한다.

---

## 5. 사용자 결정

결정은 넷이다. 모두 2026-12-18에 사용자가 답했다. 아래 질문과 후보는 결정 당시 그대로 남긴다.

### Q1. SetCode 인가 목록의 정본

**결정(2026-12-18, D11): A.** `AuthList`를 읽는다.

**상황**: 지금 aa는 뷰를 거쳐 `Raw`를 디코드한 인가 목록을 읽는다(2장). 모델에는 `AuthList`가 따로 있다. 둘은 지금 모든 디코더에서 일치한다. 하지만 정본을 하나로 정해야 E4-2의 코드와 훅 계약이 정해진다.

| 후보 | 고르면 달라지는 것 | 장점 | 단점 |
| --- | --- | --- | --- |
| A. `AuthList`를 읽는다 | 디코더 계약에 "유형 4는 `AuthList`를 채운다"가 들어간다 | 뷰와 재디코드가 사라진다. API가 보여 주는 값과 저장 값이 같은 필드에서 나온다 | 사용자 디코더가 `AuthList`를 빼먹으면 인가가 색인되지 않는다 |
| B. 프로세서가 `Raw`를 `gethconv.TxToGeth`로 디코드한다 | `pkg/fetch`가 geth 트랜잭션 디코드를 계속 품는다 | 사용자 디코더가 무엇을 하든 옛 동작과 같다 | 트랜잭션마다 다시 디코드한다. e4의 목적(모델만 읽기)을 절반만 이룬다. `Raw`가 없는 모델은 조용히 건너뛴다 |
| C. 둘을 비교하고 다르면 블록을 실패시킨다 | 프로세서가 불일치 오류를 낸다 | 디코더 버그를 잡는다 | 불일치 하나로 색인이 멈춘다. 디코더 검증은 프로필의 책임인데 기능이 떠맡는다 |

추천: A.

1. 사실: GraphQL이 이미 `tx.AuthList`와 `gethconv.AuthToGeth(auth).Authority()`로 인가와 권한자를 보여 준다(`pkg/api/graphql/mappers.go:195-210`).
2. 사실: 모델 코덱이 `AuthList`를 저장하므로 백필 입력도 같다(`pkg/core/model/codec.go:363-368`, `:396-408`).
3. 사실: 유형 4를 만드는 디코더는 기본 JSON 경로(`evm.go:234-265`)와 바이너리 경로(`binary.go:122-135`)뿐이고 둘 다 `RecoverTx`로 `AuthList`를 채운다. 사용자 디코더는 `0x16` 둘뿐이다(`x/stablenet/profile.go:37-38`).
4. 사실 기반 의견: 위 세 사실 때문에 A는 오늘 동작을 바꾸지 않는다. 그리고 저장 기록과 API 응답이 같은 필드에서 나오게 만든다. 남는 위험은 계약 문서와 E4-0의 디코더 테스트로 줄인다.

B가 나은 조건: 유형 4를 직접 디코드하는 외부 프로필이 있고 그 코드를 고칠 수 없다면 B가 낫다. 그런 프로필은 저장소 안에 없다. 저장소 밖은 확인 안 됨.

### Q2. 호출처 없는 geth 타입 함수

**결정(2026-12-18, D12): B.** 모델 타입으로 바꿔 공개로 남긴다. 후보 A(삭제)는 고르지 않았다. 그래서 E4-1이 없어졌고 변환은 E4-2에 들어갔다. 블록 해시는 모델에서 가져오고, 배치 도우미는 경고 후 계속하는 동작을 문서에 적고 유지한다.

**상황**: `pkg/fetch`에 운영 코드가 부르지 않는 geth 타입 함수가 열한 개 있다(1장 표, 비공개 `getTransactionSender`, `buildReceiptMap` 포함). 이 중 둘은 설계가 틀렸다. `ProcessUserOpsFromBlock`은 go-ethereum 규칙의 블록 해시를 기록한다. `ProcessSetCodeTransactionBatch`는 저장 오류를 경고로 삼킨다.

| 후보 | 고르면 달라지는 것 | 장점 | 단점 |
| --- | --- | --- | --- |
| A. 지운다 | E4-1이 생긴다. `pkg/fetch` 공개 함수가 줄어든다 | 틀린 해시와 오류 삼킴을 다시 부를 길이 없어진다. `grep` 관문이 0건이 된다 | 가스 계산 도우미처럼 나중에 쓸 만한 코드도 사라진다. 필요하면 모델 타입으로 새로 써야 한다 |
| B. 모델 타입으로 바꾼다 | E4-2가 커진다 | 공개 함수가 남는다 | 쓰는 곳 없는 코드를 옮기고 시험하는 비용이 든다. 틀린 설계도 함께 남는다 |
| C. 그대로 둔다 | 변화 없음 | 변경이 가장 작다 | 해당 파일에 geth 타입이 남는다. 틀린 함수를 계속 부를 수 있다 |

추천: A.

1. 사실: 이름마다 `grep`한 결과 호출처는 테스트이거나 같은 표의 다른 함수뿐이다. `examples/` 모듈도 쓰지 않는다(1장 표).
2. 사실: `ProcessUserOpsFromBlock`은 `block.Hash()`를 넘긴다(`userop.go:69`). 같은 패키지의 주석은 이 해시가 WBFT 블록에서 틀린다고 적는다(`userop.go:79-81`, `setcode.go:46-48`).
3. 사실: `ProcessSetCodeTransactionBatch`는 오류를 경고로 남기고 계속한다(`setcode.go:250-255`). 운영 경로는 저장 오류가 블록을 실패시켜야 한다고 적는다(`setcode.go:99-100`).
4. 사실 기반 의견: 쓰는 곳이 없고 둘은 운영 규칙과 어긋난다. 옮기는 것보다 지우는 편이 설계 의도에 맞다.

B가 나은 조건: 외부 프로젝트가 이 함수를 쓴다고 알려져 있다면 B가 낫다. 확인 안 됨.

### Q3. `feature.Block`의 뷰 필드를 어디서 지우나

**결정(2026-12-18, D13): A.** E4-4(마지막 단계)에서 지운다. e3 머지 뒤에 한다.

**상황**: D6로 `fetchedBlock.geth`는 e5에서 지운다. 그 전에 `pkg/feature`의 공개 필드를 누가 지울지 정해야 한다.

| 후보 | 고르면 달라지는 것 | 장점 | 단점 |
| --- | --- | --- | --- |
| A. e4의 마지막 단계(E4-4) | e1, e3 머지를 기다린다 | 기능 API 변경이 기능 이관과 같이 간다. e5는 이벤트와 아웃박스만 다룬다 | e3가 늦으면 E4-4도 늦는다 |
| B. e5에서 `fetchedBlock.geth`와 함께 | e4는 E4-3에서 끝난다 | 뷰를 지우는 PR이 하나다 | 아웃박스 바이트 위험이 있는 PR에 확장 API 삭제가 섞인다. 되돌릴 때 함께 되돌아간다 |
| C. 필드를 남기고 nil로만 둔다 | 필드는 남고 값이 사라진다 | 외부 코드가 컴파일된다 | 읽는 쪽이 컴파일이 아니라 실행 중에 nil을 만난다. 더 나쁜 실패다 |

추천: A.

1. 사실: 보드 결정 D6는 e5 범위를 이벤트 생성의 모델 전환과 `fetchedBlock.geth` 삭제로 적고, 아웃박스 바이트 골든을 먼저 요구한다(README 사용자 결정 기록).
2. 사실: CLAUDE.md는 어떤 패키지도 호환성을 약속하지 않는다고 적는다.
3. 사실 기반 의견: 아웃박스 바이트를 지키는 PR과 확장 API를 지우는 PR은 변경 이유가 다르다. 나누면 각 PR의 검증 기준이 하나가 된다.

B가 나은 조건: e5의 아웃박스 바이트 골든이 먼저 머지되어 e5의 위험이 이미 낮고, PR 수를 줄이는 편이 더 중요하다면 B가 낫다. e3가 늦어지는 경우는 B로도 풀리지 않는다. e5도 `wbft.go:80`의 `b.Geth` 때문에 e3를 기다려야 한다.

### Q4. 프로세서를 `internal/features/aa`로 옮기나

**결정(2026-12-18, D14): D.** 아래 후보에 없던 안이다. E4가 끝난 뒤 별도 순수 이동 PR로 새 공개 패키지 `pkg/features/aa`로 옮긴다. `internal`이 아니므로 D12가 공개로 남긴 도우미를 밖에서 계속 쓸 수 있다. 후보 B(e4 뒤 별도 PR)와 같은 순서이고 도착지만 다르다.

**상황**: 프로세서는 블록 수집 패키지 `pkg/fetch`에 있다. 쓰는 곳은 `internal/features/aa` 하나다(`grep`, 이 문서 첫머리). `aa.go:3-4`도 "프로세서는 아직 `pkg/fetch`에 있다"고 적는다.

| 후보 | 고르면 달라지는 것 | 장점 | 단점 |
| --- | --- | --- | --- |
| A. e4 안에서 옮긴다 (E4-1 뒤 순수 이동 단계) | `pkg/fetch`의 aa 공개 API가 한 번에 사라진다 | 공개 API 변경이 한 번이다. E4-2의 형식 변경이 내부 패키지에서 일어난다 | e4 범위가 커진다. 이동과 형식 변경이 같은 PR 안에 있어 리뷰가 길어진다 |
| B. e4 뒤 별도 PR로 옮긴다 | e4는 `pkg/fetch` 안에서 형식만 바꾼다 | 각 PR의 변경 이유가 하나다. 이동은 `git diff -M`으로 로직 변경 없음을 보이기 쉽다 | `pkg/fetch` 공개 API가 두 번 바뀐다 |
| C. 옮기지 않는다 | 변화 없음 | 변경이 없다 | 블록 수집 패키지가 기능 코드와 `internal/userop`, `internal/module` 의존을 계속 품는다 |

추천: B.

1. 사실: 프로세서 생성자와 저장 인터페이스를 쓰는 곳은 `internal/features/aa/aa.go` 하나다(`aa.go:42-152`).
2. 사실 기반 의견: 쓰는 곳이 하나뿐이라 `pkg/fetch` API가 두 번 바뀌어도 고칠 호출처는 하나다. 이 비용은 작다.
3. 의견: 형식 변경의 동치는 E4-0 골든이 증명한다. 같은 PR에 이동이 섞이면 리뷰어가 로직 변경을 이동과 구별하기 어렵다.

A가 나은 조건: 외부 프로젝트가 `pkg/fetch`의 aa API를 쓰고 있어 API 변경 횟수를 줄여야 한다면 A가 낫다. 확인 안 됨.

---

## 6. 확인하지 못한 것

- 새 테스트를 실행하지 않았다. 설계 단계라 RED와 GREEN은 구현 단계에서 처음 증명한다.
- `updateStats`의 맵 순회가 저장 값에 영향을 주지 않는다는 판단은 코드만 읽은 것이다. E4-0의 `-count=2`로 확인한다.
- 저장소 밖 프로젝트가 지우거나 바꾸는 `pkg/fetch`, `pkg/feature` 심볼을 쓰는지는 확인 안 됨.
- PostgreSQL에서 실행하지 않았다. 저장 코드가 바뀌지 않으므로 필수 확인 항목으로 두지 않았다.
- `go build ./...`는 `cc32c9d`에서 한 번 통과했다. 테스트 스위트는 돌리지 않았다.
