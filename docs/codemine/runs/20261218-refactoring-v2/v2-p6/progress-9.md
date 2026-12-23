# P6-9 진행 기록: GraphQL 인자 검증 도우미

브랜치 `feat/graphql-argument-errors`, 기준 `0fed5b59`.
계획은 [plan.md](plan.md) 6.6절, 항목은 [checklist.md](checklist.md)의 P6-9다.

## 설계

- `arguments.go`에 도우미를 모았다. `argRequired`, `argNonEmpty`, `argAddress`, `argAddressLenient`, `argHashLenient`, `argUint`, `argUintLenient`, `argBigInt`, `argBigIntLenient`다.
- 거절은 `argumentError`다. 메시지는 해석기가 쓰던 그대로고 `extensions.code`와 `extensions.argument`를 더한다.
- graphql-go v0.8.1은 해석기가 `ExtendedError`를 직접 돌려줄 때만 `extensions`를 남긴다. 문맥을 붙이는 곳(`failed to parse filter`)은 `refuseWith`를 쓴다.
- 기존 확장 오류 타입(`errAPIKeyRequired`, `errScopeRequired`)은 코드가 고정돼 있어 재사용하지 않았다.
- input 객체의 필드는 `filter.fromBlock`처럼 점으로 잇는다.
- 순서 검사(`startNumber > endNumber`, 블록 범위)는 아래쪽 경계 인자를 이름으로 쓴다.
- 알림 필터(`parseNotifyFilter`)의 오류는 모두 입력 오류라서 `input.filter`로 표시한다.

## 계획과 다른 점

- `argBytes`는 만들지 않았다. 대상 해석기에는 GraphQL 경계에서 바이트를 해석하는 인자가 없다. `methodId`, `params`, `abi`는 문자열 그대로 넘긴다.
- 엄격한 `argHash`는 만들지 않았다. 지금 해시를 거절하는 해석기가 없다. 쓰는 곳이 없는 코드가 된다.
- `argUint`를 더했다. 블록 번호와 시각은 `uint64`라서 `argBigInt`로는 지금 동작을 지킬 수 없다.
- `notification_expressions.go`는 지정 목록 밖이다. `block.number`, `block.time` 거절 두 곳만 고쳤다.

## 현행 입력 형식

옛 코드로 83개 사례, 132개 (사례, 인자) 짝에 입력을 넣어 저장소·서비스·노드에 넘어간 값과 오류 메시지를 `testdata/argument_behavior.txt`(2,230줄)에 고정했다. 이 파일은 옮긴 뒤에도 바뀌지 않았다.

### 주소와 해시

| 입력 | 관대(대부분) | 엄격(`tokenBalances`, `contractCall`) |
| --- | --- | --- |
| `0x`·`0X` 접두, 접두 없음, 대소문자, 틀린 체크섬 | 받는다 | 받는다 |
| 빈 문자열, `0x`, `hello`, `-1`, `+1`, 앞 공백 | 받고 0 값이 된다 | 거절한다 |
| 짧음(`0x1234`, `0x1`) | 받고 앞을 0으로 채운다 | 거절한다 |
| 긺 | 받고 앞을 자른다 | 거절한다 |
| 끝 글자가 16진수가 아님, 뒤 공백 | 받고 한 자리 밀린 값이 된다 | 거절한다 |
| 빠짐, 문자열이 아님 | 필수 인자는 거절한다 | 거절한다 |

해시 인자는 모두 관대하다.

### 정수

| 입력 | `argUint` | `argBigInt` |
| --- | --- | --- |
| `0`, `7`, `007`, `10` | 받는다 | 받는다 |
| `+1`, `-1` | 거절한다 | 받는다 |
| 빈 문자열, `0x10`, `1.5`, `1e3`, 공백, `1_000`, `abc` | 거절한다 | 거절한다 |
| `18446744073709551615` | 받는다 | 받는다 |
| 그보다 큰 값 | 거절한다 | 받는다 |

| 인자 | 처리 |
| --- | --- |
| `number`, `blockNumber`(`liveBalance` 제외), `startNumber`, `endNumber`, `fromBlock`, `toBlock`(`topMiners` 제외), `fromTime`, `toTime`, `timestamp`, `id`(reorg), `filter.fromBlock`, `filter.toBlock`, `input.blockNumber` | `argUint` |
| `tokenId`, `liveBalance.blockNumber`, `filter.minValue`, `filter.maxValue` | `argBigInt` |
| `blockFilter`·`transactionFilter`·`logFilter`의 범위, `topMiners`의 범위, `filter.minGasUsed`, `filter.maxGasUsed` | 숫자가 아니면 무시(`argUintLenient`) |
| `transactionsByAddressFiltered`의 `filter.fromTime`, `filter.toTime` | 숫자가 아니면 무시(`argBigIntLenient`) |

빈 문자열이면 `liveBalance.blockNumber`는 최신 블록을 읽는다. `filter.minGasUsed`, `filter.maxGasUsed`, `fromTime`, `toTime`은 무시한다.

## 다음 스키마 버전에서 엄격하게 할 후보

1. `argAddressLenient`를 쓰는 모든 주소 인자. `filter.miner`, `filter.from`, `filter.to`, `filter.address`, `filter.contract`, `account`, `sender`를 포함한다.
2. `argHashLenient`를 쓰는 모든 해시 인자와 `filter.topics`. reorg의 `hash`는 빠져도 0 해시로 조회한다.
3. `input.address`(`registerContract`). 검사 없이 등록 서비스가 변환한다.
4. `argUintLenient`, `argBigIntLenient`가 무시하는 값.
5. `filter.fromTime`, `filter.toTime`의 음수와 64비트를 넘는 값. 지금은 절댓값의 아래 64비트를 쓴다.
6. `liveBalance.blockNumber`의 음수. 지금 `-1`은 노드의 `pending`이 된다.
7. `tokenId`, `filter.minValue`, `filter.maxValue`의 음수.

## RED

옛 코드에서 새 시험만 돌렸다(`go test -overlay`로 옮긴 파일을 `HEAD`로 되돌렸다).

```text
--- FAIL: TestArgumentRefusalsCarryExtensions
    block number=<nil> ("invalid block number"): extensions map[], want INVALID_ARGUMENT for "number"
    block number=7 ("invalid block number"): extensions map[], want INVALID_ARGUMENT for "number"
    613 refusals without the expected extensions
--- FAIL: TestArgumentRefusalResponses
    --- FAIL: TestArgumentRefusalResponses/number
    --- FAIL: TestArgumentRefusalResponses/startNumber
    --- FAIL: TestArgumentRefusalResponses/address
    --- FAIL: TestArgumentRefusalResponses/filter.toBlock
```

같은 조건에서 `TestArgumentBehaviour`는 통과했다.

## 시험 파일

- `argument_behavior_test.go`: 위 파일과 비교한다. 동작을 바꿀 때만 `-update-arguments`로 다시 만든다.
- `argument_recorder_test.go`: 넘어온 값을 기록하는 저장소와 알림 서비스다.
- `argument_refusal_test.go`: 모든 거절의 `extensions`, 응답까지의 전달, `FuzzArguments`다.

## 검사와 결과

| 검사 | 결과 |
| --- | --- |
| `gofmt -l`, `go build ./...`, `go vet ./...` | 통과 |
| `go test -race -count=1 ./pkg/api/graphql` | 통과 |
| `go test ./pkg/app`(`Snapshot`, `FrontendDocuments`, `GraphQL`, `Notification`, `REST`) | 통과. 스냅샷 파일 변경 0 |
| `go test ./internal/api/... ./x/stablenet/...` | 통과 |
| `FuzzArguments` 30초(약 70만 회) | 실패 없음 |
| `GOTOOLCHAIN=go1.26.8 make lint` | 0건 |
| `make check-ast` | 새 위반 0 |
| `scripts/check_docs.py`, `git diff --check` | 통과 |

새 동시성 코드가 없어 200회 반복 시험은 돌리지 않았다. 전체 `go test ./...`도 돌리지 않았다.

`pkg/api/graphql` 시험을 한 번은 부하가 큰 상태(load 28)에서 돌렸다. 구독 시험이 `can't assign requested address`로 실패했다. 이어서 세 번 다시 돌려 모두 통과했다.

## 확인하지 않은 것

- `resolvers_contract_verification.go`는 다른 작업이 다시 쓰고 있어 건드리지 않았다. 그 파일의 거절에는 `extensions`가 없다.
- `subscription.go`의 인자, `schema_execution*.go`의 `executionAccount`·`executionCalls` 인자, `x/<chain>`과 `internal/features/*/api`의 확장 해석기는 대상이 아니다.
- 커서 거절(`invalid pagination cursor`)은 그대로다.
- PostgreSQL 시험은 돌리지 않았다. 저장소 코드는 바꾸지 않았다.

## 리뷰 반영

`review-9.md`의 지적을 이렇게 고쳤다.

- 문서: `extensions`가 붙는 범위와 붙지 않는 조회(컨트랙트 검증, 실행 조회, 구독, 확장)를 나눠 적었다. 범위가 뒤집혔을 때의 `argument` 이름도 적었다. `CLAUDE.md`도 같다.
- 시험: `transactions`의 블록 범위 거절과 알림 설정 수정의 필터 거절을 더했다. 리뷰에서 통과했던 mutation 두 개가 이제 실패한다.
- `notification_expressions.go`의 정수 해석도 공통 도우미를 쓴다. 메시지는 같다.
- `argument_behavior.txt`는 그대로 둔다. 줄이면 입력별 결과를 잃는다.
