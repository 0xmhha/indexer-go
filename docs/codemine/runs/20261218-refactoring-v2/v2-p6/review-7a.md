# 작업 7a 검토: v2 JSON 인코딩

## 결론

병합 전에 고쳐야 한다. 이 형식은 공개한 뒤에 값의 규칙을 바꾸기 어렵다. 1번은 틀린 값이 나간다. 2번부터 5번은 지금 고치는 것이 싸다. 아직 이 패키지를 쓰는 API는 없어서 당장의 사용자 영향은 없다.

## 1. 지적

### 높음

1. **receipt 없는 블록의 `gasPrice`가 fee cap이다** (`pkg/core/model/jsonv2/encode.go:133`).
   - `Block`을 `FullTransactions`로 부르고 `Receipts`를 생략하거나 항목이 nil이면 typed fee market 트랜잭션의 `gasPrice`가 `maxFeePerGas`가 된다.
   - StableNet 기록 블록 33으로 확인했다. 우리는 `0x3d7b59fca000`을 쓴다. 노드는 `0x2b4abd176000`을 답한다.
   - go-ethereum은 채굴된 트랜잭션이면 블록의 `baseFee`로 지불 가격을 계산한다. fee cap은 pending일 때만 쓴다. `method-names-v2.md`의 "go-ethereum의 응답과 같은 규칙"은 사실이 아니다.
   - StableNet은 London 식과 달라서 `baseFee`로 다시 계산해도 틀린다. receipt가 없으면 `gasPrice`를 빼는 것이 "모르는 값을 쓰지 않는다"와 맞다. 알림 본문(P6-23)의 "receipt 없는 트랜잭션"도 같은 문제를 겪는다.

### 중간

2. **선언한 fee payer가 없는 `0x16`에 없는 값을 쓴다** (`pkg/chains/capabilities/feedelegation/decode.go:96`, `:136`, `feedelegation.go:94`). 코드를 읽어 확인했고 실행하지는 못했다.
   - `fv`, `fr`, `fs`는 `bigOrZero`로 0이 된다. JSON에는 `"0x0"`이 나간다.
   - `feePayer`에는 선언하지 않은 sender 주소가 나간다.
   - 소비자는 "선언 없음"과 "sender를 선언했고 서명이 틀림"을 구별할 수 없다.
   - 이 경우의 노드 응답은 확인하지 않았다. 제안은 `fv`, `fr`, `fs`를 빼고 `feePayer`의 뜻("지불한 계정")을 형식 문서에 적는 것이다.
3. **pending 위치를 표현할 수 없다** (`encode.go:33`, `:139`).
   - `Location`은 값 타입이라 비우면 `blockHash`가 0 32바이트, `blockNumber`와 `transactionIndex`가 `"0x0"`이 된다. 실행해 확인했다.
   - pending 트랜잭션 이벤트는 이미 있다 (`pkg/fetch/fetcher_events.go`). go-ethereum은 세 필드를 `null`로 쓴다.
   - 지금 `*Location`(nil이면 `null`)으로 바꾸고 문서에 규칙을 적는 편이 좋다.
4. **노드 비교가 `gasPrice`와 receipt `type`을 비교하지 않는다** (`recorded_test.go:48-50`, `:55`).
   - 경로에서 배열 index를 지운다. 그래서 test chain용 예외 `block.transactions[].gasPrice`, `receipt.type`, `receipt.root`가 StableNet과 Arc 기록에도 적용된다.
   - 변이 2(항상 서명한 `gasPrice`)와 1(receipt type 절단)은 golden이 잡았고 `TestRecordedNodeAnswers`는 통과했다.
   - 예외를 기록 출처별로 나눠야 한다. test chain의 `gasPrice`는 node 값이 `null`일 때만 허용하면 된다.
5. **뒤에 더할 표준 이름을 막지 않았다** (`extensions.go:14`).
   - 문서는 Byzantium 이전 receipt에 `root`를 쓰겠다고 한다. `root`와 `blockTimestamp`는 예약 목록에 없다.
   - 지금 외부 확장이 선언하면, 표준 필드를 더할 때 충돌한다. 두 이름을 예약해야 한다.
6. **확장의 잘못을 응답할 때에야 안다** (`extensions.go:32`, `pkg/core/model/extension_json.go:66`).
   - `gasPrice` 같은 표준 이름을 선언해도 등록은 성공한다. 실행해 확인했다.
   - JSON 형식이 없는 확장도 마찬가지다. 그 값이 붙은 블록의 v2 응답 전체가 오류가 된다. hash만 달라는 블록 응답은 트랜잭션 확장의 영향을 받지 않는다.
   - 조용히 빼지 않고 오류를 내는 선택은 맞다고 본다. 다만 API를 붙일 때 시작 단계에서 `model.RegisteredExtKeys`를 검사해야 한다. 저장소 안 시험은 외부 module의 확장을 보지 못한다.

### 낮음

7. **확장 값 검사가 없다** (`writer.go:141`). `Nested`에 `json.RawMessage`를 주면 중복 key와 잘못된 UTF-8이 그대로 나간다. 확인한 출력은 `utf8.Valid`가 false였다. `Top` 값이 nil이면 `"이름":null`, `Nested`가 typed nil이면 `"키":null`이다. `ExtJSONValue`의 "없는 값은 뺀다"와 다르다. 지금 있는 두 확장은 해당하지 않는다.
8. **`senderHash`라는 이름** (`feedelegation.go:78`). 값은 서명까지 포함한 내부 EIP-1559 트랜잭션의 hash다. sender가 서명한 hash로 읽힐 수 있다. 공개 전이 바꿀 마지막 기회다. 예: `senderTransactionHash`. `feePayerInvalid`는 선언 없음까지 뜻하므로 그대로 둘 만하다.
9. **선언 ingest의 receipt는 지어낸 값을 가진다** (`pkg/fetch/sparse.go:117`, `pkg/source/rpc/logs.go:94`, `internal/source/era/logs.go:75`). 로그만 담은 receipt라 `gasUsed`가 0이고, 앞의 두 곳은 `status`가 성공이다. 저장하지 않으므로 지금은 나가지 않는다. 이 receipt를 이 패키지에 넘기면 안 된다.

## 2. go-ethereum v1.16.5와의 차이

| 항목 | go-ethereum | jsonv2 | 문서 |
| --- | --- | --- | --- |
| receipt 없는 채굴 트랜잭션의 `gasPrice` | `baseFee`로 계산 | fee cap | 틀리게 적혀 있다 (1번) |
| 로그의 `blockTimestamp` | 항상 있음 | 없음 | 시험의 예외 표에만 있다. 형식 문서에도 적어야 한다 |
| `size` | 항상 있음 | 0이면 뺌 | 있음 |
| `effectiveGasPrice` 모름 | `null` | 뺌 | 일반 규칙에 있음 |
| type 3의 `blobGasUsed`, `blobGasPrice` | 항상 있음 (값이 없으면 `null`) | 0이나 nil이면 뺌 | 일반 규칙에 있음. era1은 가격을 모른다 |
| `root` | pre-Byzantium에 있음 | 없음 | 있음 |
| pending의 블록 필드 | `null` | 표현 불가 | 없음 (3번) |

나머지는 코드를 대조해 같다고 봤다. type 0~4의 조건부 필드, 비보호 legacy의 `chainId` 생략, type 1~4의 `yParity`, typed `accessList`의 빈 배열, `authorizationList`, `blobVersionedHashes`, contract 생성의 `to`와 `contractAddress`, `withdrawals`의 nil과 빈 배열, `uncles`가 해당한다. `totalDifficulty`는 v1.16.5도 header에 쓰지 않는다.

## 3. 그 밖에 본 것

- `jsonv2`의 시험이 아닌 코드는 체인 이름을 쓰지 않는다. 주석에 "some chains"만 있다.
- 호출마다 새 buffer를 만든다. 돌려주는 `json.RawMessage`는 pool이나 모델 slice를 공유하지 않는다. 큰 정수는 그대로 16진수로 쓴다.
- `JSON()`과 `RegisteredExtKeys()`는 lock을 잡고 읽는다. 이름 검사는 등록 lock 안에서 한다. 등록 순서는 어느 쪽이 panic하는지만 바꾼다.
- Arc는 모델 확장이 없다. opaque 트랜잭션은 `accessList`, `yParity`를 뺀다. node가 `nonce`나 `gas`를 주지 않으면 0이 된다.
- removed 로그와 `idx_*` 봉투는 지금 형태로 된다. 봉투에 필드를 더하는 것은 호환된다.

## 4. 변이 검사

`-overlay`로 24개를 넣었다. 18개를 시험이 잡았고 6개가 살아남았다.

| 살아남은 변이 | 뜻 |
| --- | --- |
| `feePayerInvalid`를 항상 false | 서명이 틀린 위임의 시험이 없다. 가장 먼저 더해야 한다 |
| opaque에도 `yParity`를 쓴다 | opaque 시험 값의 `v`가 nil이다 |
| `BlobFeeCap`이 있고 hash가 없을 때 `blobVersionedHashes` 생략 | 이 조합의 시험이 없다 |
| 빈 `AuthList`를 `[]`로 쓴다 | 빈 slice의 시험이 없다 |
| 짧은 bloom을 padding하지 않는다 | 256바이트보다 짧은 bloom의 시험이 없다 |
| 확장 정렬 제거 | 확장이 둘 붙은 값의 시험이 없다. 순서가 map 순회를 따르게 된다 |

golden은 모든 필드와 순서를 문자열로 비교한다. 다만 golden은 구현이 만든 값이라 옳은 값인지는 노드 비교에 달려 있다. 노드 비교는 4번의 구멍이 있다. StableNet 기록의 트랜잭션은 `0x2`와 `0x16` 둘뿐이다.

## 5. 확인하지 않은 것

- go-stablenet의 소스. 선언 없는 `0x16`과 legacy `gasPrice`를 노드가 어떻게 답하는지 모른다.
- `-race`, fuzz, lint, `check-ast`, `pkg/app` 시험, PostgreSQL, benchmark는 다시 실행하지 않았다. `./pkg/core/model/jsonv2/`만 `-p 2`로 실행했고 통과했다.

## 반영

| 지적 | 처리 |
| --- | --- |
| 1 receipt 없는 `gasPrice` | 채굴된 fee market 트랜잭션은 receipt나 `effectiveGasPrice`가 없으면 뺀다. pending만 fee cap이다. `eth_*`는 receipt를 항상 줘야 한다고 형식 문서에 적었다 |
| 2 선언 없는 `0x16` | `fv`, `fr`, `fs`가 모두 0이면 뺀다. `feePayer`는 지불한 계정이라고 문서에 적었다 |
| 3 pending 위치 | `*Location`으로 바꿨다. nil이면 `null`이다 |
| 4 노드 비교의 구멍 | 예외를 기록 출처별로 나눴다. test chain의 `gasPrice`는 node 값이 `null`일 때만 허용한다 |
| 5 예약 이름 | `root`, `blockTimestamp`를 예약했다. 목록은 `pkg/core/model`로 옮겼다 |
| 6 등록 검사 | 표준 이름과 형식 없는 확장은 등록이 panic한다. `model.NoJSON()`을 더했다. API 시작 단계의 검사는 필요 없어졌다 |
| 7 확장 값 검사 | `null` 값은 뺀다. UTF-8과 중복 key를 검사한다 |
| 8 `senderHash` | `senderTransactionHash`로 바꿨다 |
| 9 선언 ingest receipt | `Receipt`의 doc comment에 넘기지 말라고 적었다. 코드로 막지는 않았다 |
| 변이 6개 | 시험을 더했고 모두 잡는다 |

로그에 `blockTimestamp`가 없다는 것도 형식 문서에 적었다. 노드의 선언 없는 `0x16` 응답은 여전히 확인하지 않았다.
