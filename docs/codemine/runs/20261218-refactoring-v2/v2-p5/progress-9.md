# V2-P5 진행: P5-9 `declared` v2 컴파일러

## 만든 것

- `TablePlan.Schema()`가 선언한 표를 `TableSchema`로 바꾼다. 열, 기본키, 키별 인덱스를 담는다(`pkg/declared/schema.go`).
- `TableSchema.DDL()`이 표 생성, 인덱스, `undo_by_height_track` 호출을 고정된 순서의 문장으로 낸다.
- `query.QuoteIdentifier`를 더했다. `pkg/query`의 식별자 검사와 인용을 그대로 쓴다.
- 아직 운영 코드에서 호출하는 곳은 없다. `records` 기능, 저장 형식, 결과는 그대로다.

## 타입 대응

| ABI 타입 | 열 타입 | 검사 |
| --- | --- | --- |
| `uintN`, `intN` (8~256, 8의 배수) | `numeric(78,0)` | |
| `address` | `bytea` | 20바이트 |
| `bool` | `boolean` | |
| `bytesN` | `bytea` | N바이트 |
| `bytes` | `bytea` | |
| `string` | `text` | |
| 색인된 `string`, `bytes`, 배열, 튜플 | `bytea` | 32바이트 |
| 배열, 튜플 | `jsonb` | |

그 밖의 타입은 오류다. 오류에는 표, 이벤트, 인자 이름이 들어간다.

## 결정과 이유

| 결정 | 이유 |
| --- | --- |
| 스키마와 DDL을 `pkg/declared`에 둔다 | 문자열만 만들어 저장소를 import하지 않는다. `derived`는 `kernel`인 `pkg/query`를 import할 수 있다 |
| 열 이름은 인자 이름의 소문자다 | `orderId` 같은 이름이 흔한데 `pkg/query`는 소문자만 받는다. 소문자로 바꿔 겹치면 오류다 |
| 앞자리 `_`는 허용한다 | 컨트랙트에서 `_from` 같은 이름이 흔하다 |
| SQL 예약어는 허용한다 | 모든 이름을 인용한다. 계획 5.7.1대로 거절하면 `from`, `to`를 쓰는 `Transfer`가 표가 될 수 없다 |
| 시스템 열 이름과 `undo_height`는 거절한다 | 시스템 열은 인용해도 만들 수 없다. `undo_height`는 `undo_by_height_track`이 더한다 |
| 표 이름은 42바이트까지다 | `declared_<name>_undo_height`가 63바이트를 넘으면 잘려서 다른 표의 인덱스와 겹칠 수 있다 |
| `_undo_height`로 끝나는 표 이름은 거절한다 | 다른 표의 undo 인덱스 이름과 겹친다 |
| 기본키 이름은 `dpk_<name>`이다 | 기본 이름 `<table>_pkey`는 다른 선언 표의 이름이 될 수 있다 |
| 키 인덱스 이름은 `dk_<name>_<순번>`이다 | 줄일 필요가 없고 겹치지 않는다 |
| 색인되지 않은 `string`, `bytes`, 배열, 튜플은 키로 쓸 수 없다 | 긴 값은 B-tree 항목에 들어가지 않아 삽입이 실패하고 색인이 멈춘다 |
| 키는 30필드까지다 | PostgreSQL 인덱스는 32열까지이고 끝에 2열이 붙는다 |
| 지문(fingerprint)은 만들지 않았다 | 원장 체크섬은 DDL 문자열로 P5-10이 만든다. 재빌드 판단에는 `Definition()`을 쓴다 |

DDL은 표 이름, 이벤트, 키로만 정해진다. 컨트랙트를 더해도 같다.

`Schema`의 제한은 v2에만 적용된다. `Compile`은 바꾸지 않았다. 그래서 v1에서 쓰던 표 가운데 다음은 그대로 v2로 옮길 수 없다.

- 이름이 42바이트를 넘거나 `_undo_height`로 끝나는 표.
- 색인되지 않은 `string`, `bytes`, 배열, 튜플을 키로 쓰는 표. 값의 해시에 인덱스를 거는 방법이 있다. 필요해지면 P5-10에서 정한다.

## RED와 GREEN

- RED: `tp.Schema undefined`, `undefined: ColumnType`, `undefined: query.QuoteIdentifier`로 빌드가 실패했다.
- 새 함수라 동작으로 실패하는 RED는 없다.
- GREEN: `pkg/declared`, `pkg/query`, `pkg/features/records`, `pkg/chains` 테스트가 통과했다.
- 퍼즈 `FuzzSchemaSignature`, `FuzzSchemaNames`를 60초씩 돌려 통과했다. 테스트 안의 별도 토크나이저가 DDL을 읽는다.
- 일회용 테스트로 실제 PostgreSQL에서 DDL을 실행했다(커밋하지 않았다). 예약어 471개, 42바이트 표 이름, 30필드 키, `undo_block`을 확인했다.

## 독립 검토

심각한 문제는 나오지 않았다. 검토자가 인용과 검사를 13가지로 망가뜨렸고 모두 테스트가 실패했다. 위의 v1 제한과 아래 메모 끝의 세 항목은 검토에서 나왔다.

## 확인하지 않은 것

- 전체 테스트, `make test-race`, `make test-postgres`는 돌리지 않았다.
- 일회용 테스트의 표는 코어와 같은 스키마에서 만들었다. 확장 원장을 거친 적용은 P5-10에서 확인한다.

## P5-10에 넘기는 메모

- `pkg/storage`는 `pkg/declared`를 import할 수 없다(AST 경계). 행과 열의 타입은 `pkg/core/port`에 두고 `pkg/app`이 옮긴다.
- DDL은 `IF NOT EXISTS`를 쓰지 않는다. 원장이 한 번만 적용한다. 네임스페이스는 표 이름이 알맞다.
- `Decode`는 값을 문자열로 낸다. 정수는 10진수, 주소와 바이트는 `0x` 16진이라 타입 값으로 바꿔야 한다.
- 배열과 튜플의 JSON은 go-ethereum 타입을 그대로 직렬화한 모양이다. `bytes[]`는 base64, `bytes32[]`는 숫자 배열이 된다.
- `text`는 NUL뿐 아니라 잘못된 UTF-8도 거절한다. `jsonb`는 `\u0000`을 거절한다. 모두 행을 건너뛰고 세는 경로가 필요하다.
- 표를 `DROP`하면 `undo_by_height`의 행도 지워야 한다. 남으면 `undo_block`이 실패한다.
- `pkg/query`의 `Kind`에는 `text`와 `jsonb`가 없다.
- `uint8[]`와 `uint8[N]`은 열이 `jsonb`인데 `Decode`는 `0x010203` 같은 16진 문자열을 낸다. JSON이 아니라서 그대로 넣으면 실패한다. `Column`만으로는 구분할 수 없으므로 `Column.Argument`로 `TablePlan.Event.Inputs`의 ABI 타입을 찾거나, 문자열이 아닌 디코딩한 값에서 바꾼다.
- DDL이 같아도 뜻이 다른 선언이 있다. `uint8`을 `int256`으로, `orderId`를 `orderID`로 바꾸거나 이벤트 이름을 바꾼 경우다. 재빌드는 DDL 체크섬이 아니라 `Definition()`으로 판단한다.
- 열이 바뀌는 재빌드에는 `DROP`과 새 원장 항목이 필요하다. 계획 5.7.3의 `TRUNCATE`나 `DELETE`로는 열을 바꿀 수 없다.
