# V2-P2-e2 리뷰

## 1. 결론

머지 가능하다. 차단 항목은 없다.

- 핸들러는 `b.GethReceipts` 대신 `b.Receipts`를 읽는다(`x/stablenet/features/systemcontracts/systemcontracts.go:60`).
- 파서의 입력 타입만 `*types.Log`에서 `*model.Log`로 바뀌었다. 로직은 그대로다.
- 운영 경로에서 geth 로그는 모델 로그를 필드 그대로 복사한 값이다. 그래서 출력이 바뀔 수 없다.
- 특성화 골든은 옛 코드에서 먼저 만들어졌다. 옛 코드에서도 통과하는 것을 다시 확인했다.
- 개선 권고 1건은 차단 사유가 아니다(6장).

검토 기준: 브랜치 `refactor/systemcontracts-model-receipts`를 main `50fc3bf` 위로 rebase한 뒤 `git diff main...HEAD`를 봤다. rebase는 충돌 없이 끝났다. 커밋은 `0984c7e`(test), `0ecea91`(refactor), `1f06a88`(docs)이다.

---

## 2. 필드 동치

파서가 읽는 `log.` 필드는 `Address`, `Topics`, `Data`, `BlockNumber`, `TxHash`, `TxIndex`, `Index`의 7개다. `grep -ohE "log\.[A-Z][A-Za-z]*" parser.go`로 셌다. `BlockHash`와 `Removed`는 읽지 않는다.

핸들러는 로그에서 `Address`, `Topics`만 읽는다(`systemcontracts.go:68`). 검증자 이벤트의 블록 해시는 바뀌기 전에도 `b.Model.Hash`였다(`systemcontracts.go:90`). 오류 메시지의 `receipt.TxHash`는 geth 영수증에서도 모델의 `TxHash`를 복사한 값이다(`pkg/core/gethconv/gethconv.go:287`).

운영 경로에서 `GethReceipts`는 이렇게 만들어진다.

- `pkg/fetch/fetched.go:43-49`의 `fetchedFromModel`이 `gethconv.ReceiptsToGeth(rs)`를 호출한다.
- `ReceiptToGeth`는 `Logs: LogsToGeth(m.Logs)`로 로그를 옮긴다(`gethconv.go:280-300`).
- `LogToGeth`는 9개 필드를 그대로 복사한다. 다시 계산하는 필드는 없다(`gethconv.go:131-137`).
- `feature.Block`은 같은 `fb.receipts`와 `fb.gethReceipts`를 받는다(`pkg/fetch/fetched.go:136`, `pkg/fetch/writer.go:353-354`).
- 변환 뒤에 두 쪽 로그를 고치는 코드는 `pkg/fetch`와 `pkg/feature`에 없다(대입 패턴 `grep` 0건).

| 필드 | 파서가 읽는가 | 모델과 geth 값 | 판정 |
| --- | --- | --- | --- |
| `Address` | 예 | 복사 | OK |
| `Topics` | 예 | 같은 슬라이스를 공유 | OK |
| `Data` | 예 | 같은 슬라이스를 공유 | OK |
| `BlockNumber` | 예 | 복사 | OK |
| `TxHash` | 예 | 복사 | OK |
| `TxIndex` | 예 | 복사 | OK |
| `Index` | 예 | 복사 | OK |
| `BlockHash` | 아니오 | 복사 | OK |
| `Removed` | 아니오 | 복사 | OK |

plan이 걱정한 해시 차이는 `b.Geth`에서만 생긴다. `BlockToGeth`가 블록 해시를 이더리움 규칙으로 다시 계산하고, `0x16`은 내부 트랜잭션으로 보인다(`pkg/fetch/fetched.go:26-30`). 영수증 쪽 geth 뷰는 해시를 다시 계산하지 않는다. 그래서 WBFT 블록이나 `0x16` 트랜잭션이어도 로그의 `BlockHash`와 `TxHash`는 두 쪽이 같다. 출력이 바뀐 곳은 없다.

판정: OK.

---

## 3. 특성화 골든

### 만든 순서

`testdata/handle_block.golden`은 `0984c7e` 한 커밋에서만 바뀌었다. 이 커밋의 핸들러는 아직 `b.GethReceipts`를 읽는다. 테스트는 `withGethView`로 geth 영수증을 채운 뒤 비교했다. `0ecea91`과 `1f06a88`은 골든을 고치지 않았다(`git diff 0984c7e HEAD -- testdata/` 0줄).

### 다시 돌린 결과

같은 테스트를 세 조합으로 돌렸다. 작업 트리는 끝에 깨끗하게 되돌렸다.

| 조합 | 핸들러가 읽는 것 | 테스트가 채우는 것 | 결과 |
| --- | --- | --- | --- |
| A. `0984c7e` 코드와 테스트 | `GethReceipts` | 모델과 geth 둘 다 | PASS |
| B. `0984c7e` 코드, HEAD 테스트 | `GethReceipts` | 모델만 | FAIL |
| C. HEAD 코드와 테스트 | `Receipts` | 모델만 | PASS |

A는 골든이 옛 코드의 출력이라는 것을 보인다. B는 HEAD 테스트가 핸들러가 무엇을 읽는지 구별한다는 것을 보인다. C는 새 코드가 같은 출력을 낸다는 것을 보인다.

### 무엇을 고정하는가

- 시나리오는 영수증 4개다. 그중 하나는 빈 영수증이다(`handler_test.go:35-70`).
- 로그 종류: Mint, MemberAdded, MemberRemoved, 제거 표시된 Burn이 있다.
- 걸러져야 할 로그도 있다. 다른 컨트랙트 로그, 토픽 없는 로그, 토픽이 모자란 Mint와 MemberAdded가 들어 있다.
- Pebble에 저장된 모든 키와 값을 hex로 적는다(`handler_test.go:137-140`). `total_supply`(`03df` = 991)도 들어 있다.
- 발행된 시스템 컨트랙트 이벤트와 검증자 이벤트를 모두 적는다. 데이터 맵은 키를 정렬해 적으므로 결과가 결정적이다(`handler_test.go:83-103`).

판정: OK.

### 한계

- 블록이 StableNet 모양이 아니다. WBFT 헤더도 `0x16` 트랜잭션도 없다(`handler_test.go:72-81`). 다만 2장에서 본 대로 영수증 뷰는 해시를 다시 계산하지 않는다. 그래서 StableNet 모양 블록이어도 이 변경의 차이를 더 드러내지 못한다.
- 옛 테스트의 `withGethView`는 `gethconv.ReceiptsToGeth`를 부르지 않고 같은 복사를 손으로 썼다. 운영 변환을 직접 거치지는 않았다. 복사 내용은 `LogToGeth`와 같다.
- 거버넌스 제안, 블랙리스트, 승인 계정 이벤트는 이 골든에 없다. 이 경로는 `parser_test.go`가 타입만 바꾼 채 그대로 검사한다.
- 실제 경로는 `TestGoldenKeyspaceStableNet`이 보완한다. 이 골든에는 `/data/syscontracts/` 키 4개와 `/index/syscontracts/` 키 4개가 값 해시와 함께 있다(`pkg/app/testdata/golden/keyspace-stablenet.txt`). 이 시나리오에 WBFT 헤더나 `0x16`이 시스템 컨트랙트 로그를 내는지는 확인하지 않았다.

판정: 범위 밖(개선 권고, 6장).

---

## 4. 남은 geth 타입과 공개 API

### geth 타입

`x/stablenet/systemcontracts`와 `x/stablenet/features/systemcontracts`에서 `core/types`, `types.Log`, `GethReceipts`를 `grep`했다. 테스트 파일까지 포함해 0건이다. D6에서 `fetchedBlock.geth`를 지워도 이 두 패키지는 영향을 받지 않는다.

판정: OK.

### 공개 API

바뀐 공개 시그니처는 `(*SystemContractEventParser).ParseAndIndexLogs` 하나다(`x/stablenet/systemcontracts/parser.go:70`). 나머지 바뀐 메서드는 모두 비공개다.

호출처를 저장소 전체(`examples/` 별도 모듈 포함)에서 찾았다.

- 운영 호출처: `x/stablenet/features/systemcontracts/systemcontracts.go:64` 하나.
- 테스트 호출처: `x/stablenet/systemcontracts/parser_test.go`뿐이다.
- `x/stablenet/systemcontracts/api`, `x/stablenet/bundle`, `pkg/app/balance_test.go`는 이 패키지를 import하지만 이 메서드를 쓰지 않는다.
- `examples/` 아래에는 이 패키지를 쓰는 곳이 없다.

`parser_test.go`의 변경을 `types.Log`를 `model.Log`로 바꿔 정규화하면 줄이 모두 짝을 이룬다. import 한 줄만 다르다. 단언은 바뀌지 않았다. `parser.go`도 같은 방법으로 확인했다.

판정: OK.

---

## 5. 제거된 로그

파서는 `Removed`를 읽지 않는다(`parser.go` 전체에서 `log.Removed` 0건). 핸들러도 걸러 내지 않는다. 그래서 제거 표시된 로그도 바뀌기 전처럼 처리된다. 골든의 Burn(log=5)이 저장되고 발행된 것이 그 증거다.

제거된 로그를 처리하는 것이 옳은지는 이 작업의 범위가 아니다. 노드에서 받은 영수증에는 보통 `removed: true`가 없다. 이 판단은 확인하지 않은 추정이다.

판정: OK(동작 보존).

---

## 6. 개선 권고

차단 사유가 아니다. 다른 작업에서 다룰 수 있다.

1. StableNet 모양 골든. WBFT 헤더와 `0x16` 트랜잭션을 가진 블록에서 시스템 컨트랙트 로그를 내는 시나리오를 `pkg/testchain`에 두면 좋다. 그러면 e5(D6)에서 이벤트 생성을 모델로 옮길 때 같은 블록으로 아웃박스 바이트를 비교할 수 있다.

참고로 `0ecea91`이 `withGethView`를 지운 것은 옳다. 골든을 옛 코드에서 만든 증거는 `0984c7e` 커밋에 남아 있다.
