# P3B-C1: 필터 컬럼, 뷰, 쓰기 경로

## 설계

- migration `0026_filter_columns.sql`이 NULL 허용 컬럼 네 개를 더한다. `transactions.tx_type integer`, `value numeric`, `method_selector bytea`, `receipts.gas_used numeric(20,0)`이다. 기본값이 없어 표를 다시 쓰지 않는다. 인덱스는 없다.
- `exec_visible_transactions`와 `exec_visible_receipts`는 `CREATE OR REPLACE VIEW`로 다시 만든다. 새 컬럼이 끝에 붙는다. 다른 객체가 이 뷰에 의존하지 않는다. 두 표는 파티션이 아니다.
- 값은 `filter_columns.go`의 `transactionFilterColumns`와 `receiptGasUsed`가 만든다. 일반 쓰기와 실행 모드 writer는 원래 `writeBlockTransactions`와 `SetReceipt`를 함께 쓰므로 한 곳만 고쳤다. `ON CONFLICT DO UPDATE`도 새 컬럼을 갱신한다.
- 불변 비교는 그대로 `data`로 한다. 읽기 코드는 고치지 않았다.

### 메서드 selector 규칙

`port.TransactionFilter`의 현행 규칙을 따른다. 입력이 4바이트 이상이면 앞 4바이트다. 더 짧으면 NULL이다. 수신자는 보지 않는다. 그래서 컨트랙트 생성도 입력이 4바이트 이상이면 init code의 앞 4바이트가 들어간다. `value`가 없는 거래는 현행 `valueOf`처럼 0으로 저장한다.

### 채우지 않은 행을 아는 방법 (C2용)

- migration이 `meta`에 `filter_columns_pending`을 남긴다. 값은 migration 시점에 `transactions`와 `receipts`에 있던 가장 높은 블록 높이다. 8바이트 big endian이다.
- 행이 하나도 없는 DB에는 남기지 않는다. 새 DB는 백필이 필요 없다고 판단된다.
- 항목이 있으면 그 높이 이하의 행이 NULL일 수 있다. 항목이 없으면 모든 행이 채워져 있다.
- C2는 끝 높이를 이 값으로 고정하면 된다. 진행 높이는 C2가 따로 `meta`에 적고, 끝나면 마지막 트랜잭션에서 이 항목을 지운다. C3는 항목이 있으면 컬럼으로 거르지 않는다.
- 실행 모드 DB는 백필하지 않으므로 업그레이드한 DB에는 항목이 남는다.
- reindex는 `meta`를 비운다. 그 뒤의 행은 모두 새 쓰기 경로가 쓰므로 항목이 없는 것이 맞다.
- bootstrap은 데이터가 없는 schema만 받는다. 그런 schema에는 항목이 없다.

### C3가 주의할 점

현행 필터는 `MethodID`를 `0x`와 16진수 8자리 문자열로 대소문자 없이 비교한다. 4바이트가 아닌 값은 아무것도 맞지 않는다. SQL로 옮길 때 같은 결과가 나와야 한다.

## 계획과 다른 점

- 되돌리는 SQL은 체크리스트에서 C2 항목이지만 이번에 만들었다. 작업 지시가 C1에 두었다. 전용 PostgreSQL 운영 문서가 없어 [CONFIG.md의 PostgreSQL 절](../../../../CONFIG.md#postgresql)에 두었다. 테스트는 문서의 SQL을 그대로 읽어 실행한다.
- 이 SQL은 `filter_columns_pending`도 지운다. 남기면 다시 올릴 때 migration의 `INSERT`가 충돌한다.
- `restoreExecutionV16`(테스트 도우미)은 이전 schema를 만들어 migration을 다시 적용한다. 컬럼이 이미 있으면 26이 실패하므로 먼저 문서의 되돌리는 SQL을 실행하게 했다.

## 리뷰 뒤 고친 것

- migration이 표를 먼저, view를 나중에 잠가 조회와 교착할 수 있었다(SQLSTATE 40P01, 재현). 조회와 같은 순서로 view부터 잠근다. `TestFilterColumnsMigrationWithReaders`가 지킨다. 한 트랜잭션에서 여러 view를 읽는 조회와는 여전히 교착할 수 있다. 그때 migration은 되돌려지고 다시 시작하면 된다.
- `value`를 `numeric(78,0)`에서 `numeric`으로 바꿨다. `data`는 어떤 수든 담으므로 컬럼 때문에 블록 쓰기가 실패하지 않게 한다.
- `docs/CONFIG.md`의 새 절을 PostgreSQL 절의 끝으로 옮겼다. 올리기 전에 이전 색인 프로세스를 멈출 것과 되돌리는 SQL을 실행할 역할을 적었다.

## RED

`bash scripts/test-postgres.sh -run TestFilterColumns ./pkg/storage/postgres`, 구현 전이다.

```
--- FAIL: TestFilterColumnsMatchData (4개 하위 테스트 모두)
    ERROR: column "tx_type" does not exist (SQLSTATE 42703)
--- FAIL: TestFilterColumnsPendingHeight
    rows_in_transactions, rows_in_receipts: Should be true / Not equal
--- FAIL: TestFilterColumnsDownScript
```

`TestFilterColumnsDownScript`는 문서에 SQL이 없어 실패했다.

## 검사와 결과

| 검사 | 결과 |
| --- | --- |
| `test-postgres.sh`, `pkg/storage/postgres`의 이름 선택 실행(filter, migrate, undo, bootstrap, execution, schema, read-only, reorg, contract, clear) | 통과, 569초 |
| 같은 패키지의 filter, execution core, bootstrap migration, preblock을 `-race`로 | 통과 |
| `gofmt -l`, `go build ./...`, `go vet ./...` | 문제 없음 |
| `make lint` (go1.26.8) | 0 issues |
| `make check-ast` | 새 위반 0 |
| `scripts/check_docs.py`, `git diff --check` | 통과 |
| `pkg/app`의 `TestPostgresMatchesPebble`, reindex, reorg, 손상 payload 테스트(PostgreSQL) | 통과 |
| 위 이름 선택에서 빠진 `exec_*` 테스트 2개 | 통과 |
| 골든 파일 | 고치지 않았다 |

## 확인하지 않은 것

- `pkg/app` 전체의 PostgreSQL 실행은 하지 않았다. 전체 short 테스트와 `pkg/storage/postgres` 전체(366초)는 리뷰 지적을 고친 뒤 통과했다.
- 운영 DB의 migration 시간과 `ALTER TABLE` 잠금 대기는 측정하지 않았다.
- 이전 빌드의 색인 프로세스가 켜진 채로 새 빌드가 migration하는 경우는 다루지 않는다. 그러면 기록한 높이 위에 NULL 행이 생길 수 있다. 올리기 전에 색인 프로세스를 멈춰야 한다.
- 새 동시성 코드가 없어 반복 race 실행은 하지 않았다.
