# P3B-B1 진행 기록: 질의 구조와 컴파일러

기준 main `8be65964`, 브랜치 `feat/query-compiler`. 대상은 [계획](plan.md) 5장의 구조 부분과 검증서 SEC-09다. 실행기는 B2 범위라 만들지 않았다.

## 설계

### 패키지

`pkg/query`는 표준 라이브러리만 import한다. 드라이버도, 모듈의 다른 패키지도 import하지 않는다.

| 파일 | 내용 |
| --- | --- |
| `catalog.go` | `Catalog`, `Table`, `Column`, `Join`, `NewCatalog`의 검증 |
| `core.go` | `CoreCatalog`: 표 일곱 개와 조인 여덟 개. 호출할 때마다 새로 만든다 |
| `spec.go` | `Spec`, `Filter`, `Order`, `Operator`, `Value`, 상한 상수 |
| `compile.go` | `Catalog.Compile`, `Query` |
| `cursor.go` | `Query.Cursor`와 커서 해석 |

전역 등록과 패키지 수준의 가변 상태는 없다. `Spec`에는 SQL을 받는 필드가 없다.

### 카탈로그

- 이름은 `^[a-z_][a-z0-9_]{0,62}$`만 받는다. 표와 뷰 이름은 한 이름 공간이다.
- 컬럼 타입은 `bigint`, `integer`, `bytea`, `numeric`, `boolean`이다.
- `data`와 `logs.topics`는 `Opaque`다. 고르기만 하고 거르거나 정렬하거나 잇지 않는다.
- 표마다 유일 키가 하나 이상 있어야 한다. 키 컬럼은 NULL을 허용하지 않는다. DB에서 실제로 유일한지는 PostgreSQL 테스트가 `pg_index`로 확인한다.
- 조인은 이름을 가진 내부 조인이다. 어느 쪽이 한 행만 잇는지는 유일 키로 계산한다.

### 거절 규칙

- 표는 세 개까지다. 조인은 표를 정확히 하나 더해야 한다. 그래서 반복과 순환이 거절된다.
- 정렬 컬럼은 네 개까지다. NULL 허용 컬럼과 `Opaque` 컬럼, 중복은 거절한다.
- 정렬은 어떤 표의 유일 키로 끝나야 한다. 그 표의 행에서 다른 표의 행이 하나로 정해져야 한다. 일대다 조인이 두 갈래면 거절한다.
- 필터는 16개, `IN` 목록은 200개, `bytea` 값은 64바이트, `numeric` 값은 256비트까지다. `Limit`은 1..200이다.
- 범위 연산자는 `bytea`와 `boolean`에 쓸 수 없다. NULL 검사는 NULL 허용 컬럼에만 쓴다.

### SQL 형태

- 식별자는 카탈로그 이름을 따옴표로 감싼 것이다. 별칭은 언제나 표 이름이다.
- 값은 `Limit`까지 모두 바인딩 인자다. `numeric`은 문자열로 바인딩하고 `::numeric`을 붙인다.
- 고른 `numeric` 컬럼은 `::text`로 읽는다.
- 결과 행은 `Select` 컬럼 뒤에 정렬 컬럼이 붙는다. 실행기는 이 뒤쪽 값으로 `Query.Cursor`를 부른다.
- 다음 쪽이 있는지 알도록 `Limit+1` 행을 읽는다. 넘는 한 행은 버린다.

### 커서

- base64url(버전 1바이트, 질의 형태 해시 16바이트, 정렬 값)이다. 길이가 512를 넘으면 해석하지 않고 거절한다.
- 형태 해시는 `Root`, `Select`, `Joins`, 필터(값 포함), 정렬을 담는다. `After`와 `Limit`은 뺀다.
- 방향이 섞여도 되는 조건 하나를 쓴다. 내림차순 컬럼은 `<`다.

```text
k1 >= v1 AND (k1 > v1 OR (k1 = v1 AND k2 > v2) OR ...)
```

- 맨 앞 비교는 인덱스에 범위를 주려고 되풀이한 것이다. 인덱스를 실제로 타는지는 측정하지 않았다.
- NULL 정렬 컬럼은 거절하므로 비교 결과가 unknown이 되는 경우가 없다.
- 커서에 서명은 없다. 바꾼 커서는 거절되거나 같은 질의의 다른 위치를 읽는다. 값은 바인딩 인자라 SQL은 바뀌지 않는다.

### 표와 뷰

지금 `pkg/storage/postgres`의 읽기는 실행 모드가 아니어도 코어 네 표를 `exec_visible_*` 뷰로 읽는다. 뷰는 `exec_control` 행이 없으면 모든 행을 보여 준다. `Compile`은 뷰가 있는 표를 언제나 뷰로 읽는다. 게시하지 않은 행을 읽는 선택지는 없다. 계획에 그런 행이 필요한 곳이 없다.

### OR 그룹

`Spec.AnyOf`는 OR 그룹 하나다. 비어 있으면 조건이 없고, 있으면 그 가운데 하나는 참이어야 한다. `Filters`와 같은 검사를 받고 `MaxFilters`를 함께 센다. 괄호로 묶은 OR 하나가 된다. 중첩은 없다. 커서의 형태 해시는 두 목록을 길이와 함께 따로 담는다.

첫 소비자의 기본 필터 `from = X OR to = X`(`port.MatchTransaction`)가 이것을 쓴다. 주소 색인에는 수수료 대납자도 들어 있어 AND만으로는 표현할 수 없다.

### 정적 검사

- 컴파일러: 문자열 결합과 SQL 타입으로의 변환은 `newIdentifier`, `quoteIdentifier`, `builder.bind`, `builder.write`에서만 한다. `fragment`와 `identifier`에 다른 이름(별칭, 새 타입)을 주지 않는다. `Query.SQL`은 builder의 문자열로만 채운다.
- 사용처: `.SQL`은 `Query`, `QueryRow`, `Exec`, `Prepare`, `Queue` 호출의 직접 인자로만 쓴다. 이름만 보는 검사라 그 밖의 쓰임은 전부 보고한다.

## B2, B3로 넘기는 것

- 실행기가 `query.ErrInvalidCursor`를 `port.ErrInvalidCursor`로 감싸야 한다. 그러지 않으면 API가 잘못된 커서를 서버 오류로 답한다.
- 필터의 기본 `ToBlock`은 `MaxUint64`다. `Uint`는 `bigint` 컬럼에서 이 값을 거절한다. 그때는 그 필터를 빼야 한다.
- `transaction_receipt`는 내부 조인이다. 지금 경로(`history.AddressTransaction`)는 receipt가 없는 거래도 필터에 맞으면 돌려준다. 성공 여부처럼 receipt가 필요한 조건이 없을 때 조인하면 그런 거래가 빠진다.
- `page.Offset`에 해당하는 것이 `Spec`에 없다. Offset 요청은 지금 경로로 답하거나 따로 정해야 한다.
- `address_transactions`와 전송 표에는 보이는 행만 주는 뷰가 없다. 지금의 읽기도 같다.
- `scripts/check_ast_boundaries.py`는 `pkg/query`를 persistence에 둔다. `port`(kernel)가 import하려면 kernel로 옮기고 `TestPortsImportNoImplementation`의 허용 목록에 넣어야 한다.
- 정렬 값은 실행기가 스캔해서 `Int`, `Bytes`, `Numeric`, `Bool`로 만들어 `Query.Cursor`에 넘긴다.

## 계획과 다른 점

| 항목 | 내용 | 이유 |
| --- | --- | --- |
| OR 그룹 | `Spec`에 `AnyOf`를 더했다 | 첫 소비자의 기본 필터가 OR다 |
| `port` 비의존 | 커서 오류는 `port.ErrInvalidCursor`가 아니라 `query.ErrInvalidCursor`다 | B2의 `port.RelationalReader`가 `query.Spec`을 받으면 `port`가 `query`를 import한다. 반대 방향이 있으면 순환이다 |
| 정적 검사 | 구문 검사 대신 `go/types`로 타입을 확인한다 | 문자열 결합과 정수 덧셈을 구분해야 한다. 표준 라이브러리만 쓴다 |
| 스키마 비교 | 카탈로그에서 DB 방향만 확인한다 | 카탈로그에 없는 컬럼은 질의가 지목할 수 없다. 반대 방향까지 요구하면 C1이 컬럼을 더할 때 깨진다 |

## RED

구현 전 `go test ./pkg/query`의 출력이다.

```text
github.com/0xmhha/indexer-go/pkg/query: no non-test Go files in .../pkg/query
FAIL	github.com/0xmhha/indexer-go/pkg/query [build failed]
```

이 RED는 패키지가 없다는 것만 보인다. 그래서 검사기가 실제로 잡는지는 따로 확인했다.

- SEC-09 (b): `testdata/static/`의 문자열 결합, 타입 변환, 포매팅, 컴파일 결과 수정 픽스처에서 검사기가 위반을 센다.
- 스키마 비교: 카탈로그의 `transactions.to_addr`를 NOT NULL로 바꾸면 두 PostgreSQL 테스트가 실패했다.

```text
expected: postgres.column{Type:"bytea", Nullable:false}
actual  : postgres.column{Type:"bytea", Nullable:true}
Messages:   transactions.to_addr
--- FAIL: TestCoreCatalogMatchesSchema
query: invalid query: filter on "transactions"."to_addr": the column is never null
--- FAIL: TestCompiledQueriesAreAccepted
```

리뷰 뒤의 변경도 테스트를 먼저 고쳤다. `AnyOf`와 `Compile(spec)`은 컴파일 실패였고, 새 검사기 픽스처는 다음처럼 실패했다.

```text
--- FAIL: TestQueryStaticSecurity/fixture_types.go    "[]" should have 3 item(s), but has 0
--- FAIL: TestQueryStaticSecurity/fixture_assign.go   "[]" should have 3 item(s), but has 0
--- FAIL: TestQueryStaticSecurity/fixture_exempt.go   "[]" should have 3 item(s), but has 0
--- FAIL: TestQueryStaticSecurity/fixture_user.go
```

## 검사와 결과

| 검사 | 결과 |
| --- | --- |
| `go test -race -count=1 -cover ./pkg/query` | 통과, 97.3% |
| `FuzzCompile` 60초 | 실패 없음 |
| PostgreSQL 테스트 세 개(`-race`) | 통과 |
| `gofmt -l`, `go build ./...`, `go vet` | 통과 |
| `make lint`(go1.26.8) | 0 issues |
| `make check-ast` | 새 위반 0 |
| `check_docs.py`, `git diff --check` | 통과 |

## 확인하지 않은 것

- 저장소의 테스트는 쪽 이어 읽기를 데이터에 실행하지 않는다. 별도 리뷰에서 실제 PostgreSQL로 약 89,000쪽을 읽어 단순 정렬과 같았다고 전달받았다. B2의 실행기 테스트가 저장소 안에 남겨야 한다. 데이터에 실행한 테스트는 `AnyOf`와 NULL `to_addr` 하나다.
- 새 동시성 코드가 없어 race 200회는 돌리지 않았다.
- `pkg/app` 테스트와 전체 PostgreSQL 모음은 돌리지 않았다. 제품 코드의 호출 경로는 바뀌지 않았다.
- 성능은 측정하지 않았다.
