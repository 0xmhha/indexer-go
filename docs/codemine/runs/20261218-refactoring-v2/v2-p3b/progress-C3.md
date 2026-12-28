# P3B-C3: 필터 컬럼 조회 (PG)

브랜치 `feat/filter-column-queries`, 기준 `1a53a569`(B3 머지 뒤). 대상은 [계획](plan.md) 5장, 6장이다.

## 설계

### 주소 거래 목록

- 조건은 `narrowAddressFilter` 한 곳에서 번역한다. `MinValue`, `MaxValue`, `MethodID`, `MinGasUsed`, `MaxGasUsed`를 더했다. 가스 조건은 receipt를 조인한다. 판정은 지금처럼 `MatchTransaction`이 한다.
- 256비트를 넘는 금액과 `0x`(`0X`)와 16진수 8자리가 아닌 메서드는 Go에 둔다.
- 음수 금액은 `TransactionFilter.Validate`가 먼저 거절한다. 번역기에 따로 검사를 넣지 않았다.
- `FilterColumnsComplete`는 컬럼 조건이 있는 요청만, 질의 전에 한 번 묻는다. 답이 false이거나 실패하면 컬럼 조건만 빠지고 나머지는 SQL로 줄인다. 실패는 `warn` 로그를 남긴다.
- `query.CoreCatalog`에 `tx_type`, `value`, `method_selector`, `gas_used`를 NULL 허용으로 더했다.

### GraphQL `transactions`의 `type`

- 선택 port `port.TransactionHeightReader`를 더했다. `HeightsWithTransactionType(ctx, txType, from, to) (heights, through, ok)`다. `ok`가 false면 아무것도 모르는 것이다. `through` 뒤의 높이는 모른다.
- 오류를 돌려주지 않는다. 저장소가 실패를 로그로 남기고, 끝난 컨텍스트는 블록 읽기가 알린다.
- PostgreSQL은 `transactions`를 질의당 200행, 최대 5번 읽는다. 다음 질의는 마지막 높이의 다음부터라 한 블록의 나머지 행은 읽지 않는다. 커서는 쓰지 않는다. 두 번째 페이지부터는 경과 시간이 예산(`relationalStatementTimeout`과 남은 컨텍스트 시간의 1/4 중 작은 값) 미만일 때만 시작한다. 스냅샷 연결이 끊기지 않도록 짧은 기한의 컨텍스트를 새로 만들지 않는다. 두 번째 이후 페이지가 실패해도 호출자 컨텍스트가 살아 있으면 끝난 페이지의 높이와 `through`를 `ok = true`로 돌려준다.
- resolver는 반환된 높이에서 시작해 반환된 높이에서 끝나는 64높이 이하의 구간을 읽는다. `through`가 `to`보다 작으면 마지막 구간을 `to`까지 늘린다. 따로 시작하면 범위 전체를 읽을 때보다 `GetBlocks`가 1번 늘 수 있기 때문이다. `TestHeightScans`가 무작위 3000건으로 확인한다.
- Pebble은 구현하지 않는다. 운영 코드에서 저장소를 감싸는 타입은 찾지 못했다. multi-chain은 체인의 저장소를 그대로 넘긴다.

### 실행 모드에서 답이 스냅샷보다 새롭지 않은 이유

- 실행 모드에서는 `FillFilterColumns`가 `executionMode`를 보고 바로 끝난다. 그래서 실행 모드 동작 중에는 `filter_columns_pending`이 바뀌지 않는다. (`ClearChainData`는 `executionMode`가 아니라 ingress 소유자만 검사하지만, 오프라인 재색인 전용이며 실행 배타 잠금 아래 `meta`와 `exec_control`을 함께 비운다.)
- 기억한 true(`filterComplete`)는 `filter_columns_pending`이 없을 때의 값이다. 처음부터 비어 있어 migration 26이 항목을 넣지 않았거나, 실행 모드가 되기 전에 백필로 지워진 경우다. 조회 스냅샷(`ReadSnapshot`과 `RelationalRepo.readAlone`의 `REPEATABLE READ`)은 실행 모드에서만 연다.
- 기억하지 않았으면 `FilterColumnsComplete`가 `s.q(ctx)`로 `meta`를 읽는다. `ReadSnapshot` 안에서는 스냅샷 트랜잭션 안에서 실행된다. 스냅샷 밖 호출에서는 `readAlone`이 트랜잭션을 열기 전에 실행된다.
- `BootstrapExecution`은 빈 스키마를 요구하지만 `InitExecution`은 기준 블록이 있는 DB를 받는다. 위 근거는 빈 DB 가정에 기대지 않는다.

## 문장 수

| 요청 | 전 | 후 |
| --- | --- | --- |
| 금액이나 메서드 조건의 주소 목록(후보 한 묶음) | 3 | 6 |
| 가스 조건의 주소 목록 | 3 | 6 (receipt 조인) |
| 1..1100 범위, 드문 type(2블록) | `GetBlocks` 18 | 질의 1, `GetBlocks` 2 |
| 같은 범위, 없는 type | `GetBlocks` 18 | 질의 1, `GetBlocks` 0 |
| 같은 범위, 흔한 type | `GetBlocks` 18 | 질의 5, `GetBlocks` 18 |

질의 1번은 begin, 시간 제한, select, rollback의 4문장이다. 프로세스의 첫 요청은 `meta`를 읽는 1문장이 더 있다.

## 보이는 차이

- 디코딩되지 않는 블록에 그 type의 거래가 없으면 `transactions` 조회가 실패하지 않는다.
- 디코딩되지 않는 행을 SQL이 이미 뺐으면 주소 목록이 실패하지 않는다(B3와 같다).
- 높이를 먼저 읽고 블록을 나중에 읽는다. 실행 모드가 아니면 그 사이의 reorg로 새로 type이 생긴 블록은 빠질 수 있다. 전에도 구간마다 따로 읽었다.

## 가정

- `transactions`는 해시가 키다. 같은 해시가 두 canonical 블록에 있으면 뒤 블록의 행만 남는다. 그러면 앞 블록은 type 조회에서 빠진다. EVM 체인에서 해시는 유일하다고 보았다. 데이터로 확인하지는 않았다.

## 계획과 다른 점

- 기존 B3 테스트를 고쳤다. `insertList`가 필터 컬럼을 채운다. `TestAddressFilterFallsBack`은 금액을 Go에 두도록 컬럼 상태를 바꿔 두 번째 질의가 남게 했다. `TestAddressFilterStatements`의 금액, 메서드, 가스 기대값을 바꿨다.
- `testdata/store-methods.txt`에 메서드 1개를 더했다.

## RED

port stub과 테스트만 있는 상태다.

```text
--- FAIL: TestAddressFilterStatements/minimum_value
    expected: []string{"begin", "limit", "narrowed", "rollback", "transactions", "receipts"}
    actual  : []string{"list", "transactions", "receipts"}
--- FAIL: TestTransactionHeights/rare
--- FAIL: TestGraphQLTransactionTypeStatements
    expected: [][2]uint64{{0x5, 0x5}, {0x384, 0x384}}
    actual  : [][2]uint64{{0x1, 0x40}, {0x41, 0x80}, ...}
--- FAIL: TestTransactionTypeInExecutionMode
```

## 변형 검사

`go test -overlay`와 `scripts/test-postgres.sh -overlay`로 변형을 실행했다. `main` 리베이스 전 항목, 리베이스 뒤 여섯 건, 리뷰 수정 뒤 세 건 모두 테스트가 잡았다.

| 대상 | 변형 | 시점 | 결과 |
| --- | --- | --- | --- |
| `address_filter.go` | `MinValue` 비교 방향 반전, 경계 1 어긋남, 조건 제거 | `main` 리베이스 전 | 실패 |
| `address_filter.go` | `MaxValue` 비교 방향 반전, 경계 1 어긋남, 조건 제거 | `main` 리베이스 전 | 실패 |
| `address_filter.go` | 금액 비트 상한 255로 축소 | `main` 리베이스 전 | 실패 |
| `address_filter.go` | `MethodID` 조건 제거 | `main` 리베이스 전 | 실패 |
| `address_filter.go` | `MinGasUsed` 비교 방향 반전, 조건 제거 | `main` 리베이스 전 | 실패 |
| `address_filter.go` | `MaxGasUsed` 비교 방향 반전, 조건 제거 | `main` 리베이스 전 | 실패 |
| `address_filter.go` | `value` 조건에서 `filled()` 확인 생략 | `main` 리베이스 전 | 실패 |
| `address_filter.go` | `MaxValue`에서 `filled()` 확인 생략 | 리뷰 수정 뒤 | 실패 (`TestAddressFilterColumnsNotFilled/not_filled_max_value`, `no_answer_max_value`) |
| `address_filter.go` | `MethodID`에서 `filled()` 확인 생략 | 리뷰 수정 뒤 | 실패 (`TestAddressFilterColumnsNotFilled/not_filled_method`, `no_answer_method`) |
| `address_filter.go` | `MinGasUsed`에서 `filled()` 확인 생략 | 리베이스 뒤 | 실패 (`TestAddressFilterColumnsNotFilled`) |
| `address_filter.go` | `MaxGasUsed`에서 `filled()` 확인 생략 | 리베이스 뒤 | 실패 (`TestAddressFilterColumnsNotFilled`) |
| `address_filter.go` | `methodSelector`가 `"0X"` 접두사 거절 (`strings` import 제거) | 리베이스 뒤 | 실패 (`TestAddressFilterColumnsMatchPebble/method_0XaBcDeF01`) |
| `address_filter.go` | `methodSelector`가 접두사 검사 생략 (`strings` import 제거) | 리베이스 뒤 | 실패 (`TestAddressFilterColumnsMatchPebble/method_00abcdef01`) |
| `transaction_heights.go` | `tx_type` 조건 무시 | `main` 리베이스 전 | 실패 |
| `transaction_heights.go` | `from` 배타적 비교, `to` 배타적 비교 | `main` 리베이스 전 | 실패 |
| `transaction_heights.go` | 페이지 상한 뒤 `through`를 `to`로 반환 | `main` 리베이스 전 | 실패 |
| `transaction_heights.go` | 다음 페이지 시작에서 높이 1 건너뜀 | `main` 리베이스 전 | 실패 |
| `transaction_heights.go` | 컬럼 완료 상태(`FilterColumnsComplete`) 무시 | `main` 리베이스 전 | 실패 |
| `transaction_heights.go` | `txType`의 `int32` 범위 검사 제거 | 리베이스 뒤 | 실패 (`TestTransactionHeights/type_above_the_column`, `type_below_the_column`; 반환값은 `pkg/query` 거절로 같으나 경고 로그 1건 발생) |
| `transaction_heights.go` | `typeHeights`가 다음 커서가 있는 페이지도 완료로 처리 | 리베이스 뒤 | 실패 (`TestTransactionHeights/five_pages`, `five_pages,_ending`, `statements`, `a_failed_page`) |
| `transaction_heights.go` | `typeHeights`가 `QueryRows(context.Background(), ...)` 호출 | 리뷰 수정 뒤 | 실패 (`TestTransactionTypeInExecutionMode`) |
| `transaction_scan.go` | 65블록 묶음, 나머지 구간 분리 읽기, 나머지 구간 생략 | `main` 리베이스 전 | 실패 |
| `transaction_scan.go` | `skips`가 목록 높이도 건너뜀, `through` 뒤도 건너뜀, 검사 제거 | `main` 리베이스 전 | 실패 |

## 검사와 결과

리뷰 수정 뒤 실행한 결과다.

| 검사 | 결과 |
| --- | --- |
| `gofmt -l pkg` | 통과 (출력 없음) |
| `go build ./...` | 통과 |
| `go vet ./...` | 통과 |
| `make lint` | 통과 (0 issues) |
| `make check-ast` | 통과 (31 tests OK, 새 위반 0, 사라진 기준 항목 0) |
| `python3 -B scripts/check_docs.py` | 통과 |
| `git diff --check` | 통과 |
| `go test -p 2 -race -count=1 ./pkg/api/graphql ./pkg/core/port ./pkg/storage/postgres` | 통과 |
| `bash scripts/test-postgres.sh -run 'TestAddress\|Relational\|TestTransaction\|TestGraphQL\|FilterColumns\|TestStore' ./pkg/storage/postgres` | 통과 |
| `bash scripts/test-postgres.sh -count=5 -run 'TestTransactionHeights\|TestTransactionTypeInExecutionMode\|TestAddressFilterColumnsNotFilled' ./pkg/storage/postgres` | 통과 |
| `bash scripts/test-postgres.sh -timeout 30m ./pkg/storage/postgres/...` (`main` 위로 다시 옮긴 뒤) | 통과 |
| `bash scripts/test-postgres.sh -run 'MatchesPebble\|MatchesFrontend\|ColumnFill\|FilterColumn' ./pkg/app` (같은 시점) | 통과 |
| `go test -short` 전체 패키지 (같은 시점) | 통과 |

## 리뷰 뒤 고친 것

- `typeHeights`가 여러 페이지에 걸쳐 호출자 시간을 다 쓰지 않도록 페이지 루프 예산을 두었다. 두 번째 페이지부터 경과 시간이 `min(relationalStatementTimeout, 남은 시간/4)` 이상이면 멈추고 지금까지 찾은 높이와 `through`를 돌려준다. 실행 모드 스냅샷 연결이 닫히지 않도록 짧은 기한의 컨텍스트는 만들지 않는다.
- 두 번째 이후 페이지가 실패해도 호출자 컨텍스트가 살아 있으면 끝난 페이지의 높이와 `through`를 `ok = true`로 돌려준다. 슬롯 부족은 로그를 남기지 않고, 그 밖의 실패는 한 번 경고한다. 첫 페이지 실패나 종료된 컨텍스트는 전처럼 `ok = false`다. 페이지가 한 블록 안에서 끝나도 정렬 순서상 그 블록까지가 모두 결정되므로 `through`는 그 블록을 완전히 덮는다. `port.TransactionHeightReader` 주석도 이에 맞춰 보완했다.
- `TestTransactionHeights`에 첫 페이지 실패, 이후 페이지 슬롯 부족(로그 없음), 이후 페이지 호출자 취소(`ok = false`), 기한과 느린 페이지 예산 중단, 한 블록에 일치 거래 200건 초과 사례를 더했다. `TestGraphQLTransactionTypeMatchesBlockScan`에 이후 페이지 실패 시 응답 동일성 비교를 더했다.
- `TestAddressFilterColumnsNotFilled`에 `MaxValue`와 `MethodID` 사례 및 `method_selector` 미포함 검증을 더했다.
- `TestTransactionTypeInExecutionMode`가 스냅샷이 열린 동안 새 블록을 게시하고 스냅샷 안 높이가 유지되는지 확인하도록 고쳐 `QueryRows(context.Background(), ...)` 변형을 잡는다.
- `CLAUDE.md`에서 migration 0026의 낡은 문구("and no reader uses yet")를 빼고 높이 읽기의 예산과 부분 반환 동작을 반영했다.
- `docs/API.md`에 `type` 최적화 적용 조건(필터 컬럼 완료, 높이 읽기 성공, 저장소가 답한 구간 한정)을 적었다.

## 확인하지 않은 것

- 성능은 측정하지 않았다. `tx_type`에 인덱스가 없어 드문 type의 질의는 범위의 거래 행을 모두 지난다. 2초 안에 끝나지 않으면 전처럼 읽는다.
- 새 고루틴이 없어 race 200회는 돌리지 않았다.
