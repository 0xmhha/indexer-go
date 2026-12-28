# V2-P3B: 목록 조회와 `pkg/query` (계약 변경, 기능 설계)

기준 main `9e6388ae`(2026-12-24). 상위 문서는 [설계서 5.3·6·7 Phase 3](../../../../analysis/refactoring-v2-design.md)과 [검증서 3·4.3·5 SEC-09](../../../../analysis/refactoring-v2-verification.md)다. 선행 작업 [V2-P3A](../v2-p3a/plan.md)와 [V2-P6](../v2-p6/closing-validation.md)은 끝났다.

**2026-12-24에 사용자가 이 범위(13장 1번)를 확정하고 구현을 승인했다.** 첫 번째 계획의 "확인하지 않았다" 항목은 네 문서로 닫았다. [facts-a 인코딩](facts-a-encoding.md), [facts-b JSON과 undo](facts-b-json-undo.md), [facts-c 러너와 질의 실행](facts-c-runner-query.md), [facts-d 소비처](facts-d-consumers.md)다. 성능 측정은 `PERF-01` HOLD라 하지 않는다. 이 문서의 SQL 문장 수는 일회용 DB에서 센 것이고 시간이 아니다.

## 1. 한눈에 보는 결론

- 첫 번째 계획은 PostgreSQL 저장 구조를 전부 바꾸는 14개 작업이었다. 뒤 단계가 실제로 요구하는 것은 그중 `pkg/query`와 확장 마이그레이션 둘뿐이다(2장).
- 그래서 3B를 네 묶음으로 다시 나눈다. A는 스키마를 바꾸지 않고 목록 조회의 SQL 수를 줄인다. B는 지금 있는 컬럼으로 `pkg/query`를 만든다. C는 지금 Go에서 거르는 필터에 필요한 컬럼 네 개를 더한다. D는 확장 마이그레이션의 형태를 정하고, 첫 소유자가 생길 때 만든다. 여기에 D9가 넘긴 blob 요금 처리 하나(E1, 8장)를 따로 더한다.
- 파티셔닝, `jsonb` 전환, 내장 배열 제거, `undo_by_height` 확대, Capability 표, contract 단계는 미룬다. 설계는 [deferred-designs.md](deferred-designs.md)에 남긴다. 다시 시작하는 조건은 9장이다.
- 미룬 것 가운데 되돌릴 수 없는 작업이 모두 들어 있다. 남은 A~E는 이전 데이터를 지우거나 인코딩을 바꾸지 않는다.

## 2. 왜 다시 나누는가

뒤 단계의 계획과 `docs/API.md`에서 3B를 요구하는 문장을 모두 찾았다([facts-d 1장](facts-d-consumers.md)).

| 3B의 부분 | 요구하는 곳 | 이 계획 |
| --- | --- | --- |
| `pkg/query` | P5-12, P6-5와 P6-7의 나머지, P7-6, P7-8, P7-10 | 묶음 B |
| 네임스페이스 마이그레이션 | P4-21, P5-10. P7-4는 번호 마이그레이션으로도 된다 | 묶음 D |
| 승격 컬럼 | 현행 필터의 금액, 메서드, 타입, 가스. P4의 `parent_beacon_root` 하나 | 묶음 C(네 개만) |
| 목록 조회 푸시다운 | P6의 다중 조건 조회 | 묶음 A와 B |
| `jsonb`, 파티셔닝, 배열 제거, undo 확대, Capability 표 | 찾지 못했다 | 미룸 |

요구가 없다는 것이 가치가 없다는 뜻은 아니다. 저장 공간과 롤백 비용이 줄 수 있다. 다만 그 크기는 측정하지 않았고, 비용(표 전체 재작성, 되돌릴 수 없는 단계)은 분명하다.

## 3. 설계를 바꾼 사실

1. GraphQL `blocksRange`는 50블록에 SQL 51회, `transactions` 범위 조회는 52회, `transactionsByAddress`는 64회를 쓴다. 필터 있는 주소 조회는 50건에 103~116회, `GetAddressStats`는 거래 200건에 601회다([facts-d 2장](facts-d-consumers.md)). 묶어 읽는 포트(`GetBlocks`, `GetTransactions`, `GetReceipts`)는 이미 있다.
2. 예약 연결은 바쁘면 풀에서 다른 연결을 빌린다. `api` 역할에는 예약 연결이 없다. 분석 질의의 동시성 상한은 `pkg/query`가 스스로 지켜야 한다([facts-c 1장](facts-c-runner-query.md)).
3. 그 연결에서 읽기 전용 트랜잭션과 `set_config('statement_timeout', $1, true)`가 동작한다. 만료되면 SQLSTATE 57014이고 연결은 다시 쓸 수 있다. 컨텍스트가 먼저 끝나면 연결이 닫힌다.
4. 파생 표에는 `visible_height` 위의 커밋된 행이 없다. 게시 트랜잭션 안에서 함께 쓰기 때문이다. 코어 네 표만 `exec_visible_*` 뷰로 읽으면 된다.
5. `transactions`와 `receipts`는 `undo_by_height` 표다. 블록 트랜잭션(`indexer.undo`가 켜짐)에서 다른 높이의 행을 `UPDATE`하면 `undo_height_guard`가 거부한다(`0012_undo_by_height.sql`). 컬럼 백필은 undo를 끈 별도 트랜잭션이어야 한다.
6. GraphQL `blocks`의 `miner`와 시각 필터는 지금 페이지 창 안에서만 거른다(`resolvers.go:125-135`). SQL로 옮기면 창 밖의 블록이 나온다. 결과가 달라지는 변경이다.
7. `TopMiners` 같은 순위의 동률 순서는 Go 구현에서도 정해져 있지 않다([facts-d 5장](facts-d-consumers.md)).
8. `i64()`는 범위를 검사하지 않는다. 값은 되돌릴 수 있지만 `MaxInt64`를 넘으면 정렬과 범위 비교가 틀린다.

## 4. 묶음 A: 스키마를 바꾸지 않는 목록 조회

응답은 그대로 두고 SQL 수만 줄인다. 두 드라이버가 모두 이득을 본다.

| 조회 | 지금 | 바꾸는 방법 |
| --- | --- | --- |
| `blocksRange` | 블록마다 `GetBlock` | `GetBlocks`를 구간으로 나눠 호출한다 |
| `transactions` 범위 | 블록마다 `GetBlock` | 같다 |
| `transactionsByAddress` | 거래마다 조회 | `GetTransactions` 한 번 |
| `transactionsByAddressFiltered`, `getTransactionsByAddressFiltered` | 후보마다 거래와 receipt | 후보를 묶어 `GetTransactions`와 `GetReceipts` |
| `GetAddressStats`, 가스와 순위 통계 | 거래나 블록마다 2~3회 | 묶음 읽기. 계산은 `internal/storage/history`에 그대로 둔다 |

규칙은 다음과 같다.

- 구간은 64블록으로 한다. 범위는 최대 10,000블록이므로 한 번에 읽으면 메모리가 그만큼 든다. 지금 `transactions`가 한 블록씩 읽는 이유도 이것이다.
- `blocksRange`는 읽지 못한 블록을 경고하고 건너뛴다. 이 동작을 지킨다. 구간 읽기가 실패하면 컨텍스트 종료가 아닌 한 그 구간만 블록 단위로 다시 읽는다. 한 높이의 장애가 다른 블록의 응답을 바꾸지 않게 하기 위해서다. 전체 장애일 때의 비용은 전 방식에 구간당 읽기 1번을 더한 것이다.
- 통계의 작업량에 상한을 둔다. 상한에 닿았을 때의 응답은 현행 `scannedThrough` 방식을 따른다. 응답에 그 필드가 없는 통계는 값을 바꾸지 않고 시간 제한만 지킨다. 새 거절을 만들지 않는다.
- SQL 문장 수를 테스트로 고정한다. `TestGraphQLReadsReceiptsInOneStatement`의 `statementTracer`를 쓴다.

## 5. 묶음 B: `pkg/query`

**목표.** 여러 표를 잇는 조건 조회를 한 곳에서 안전하게 만든다. 호출자는 SQL이 아니라 질의 구조를 넘긴다. 사용자가 처음 요구한 "조인 질의 모듈"이다.

### 구성

1. **`Catalog`.** 표, 컬럼과 타입, 허용한 조인, 정렬 키를 담는다. 조립할 때 인스턴스로 만든다. 전역 등록은 쓰지 않는다. 첫 카탈로그는 이미 있는 표 일곱 개다. `blocks`, `transactions`, `receipts`, `logs`, `address_transactions`, `erc20_transfers`, `erc721_transfers`다. 코어 네 표는 뷰 이름으로 읽는다.
2. **`Spec`.** `Root`, `Select`, `Joins`, `Filters`, `OrderBy`, `After`, `Limit`이다. 연산자는 typed 상수이고 첫 소비자가 쓰는 것만 둔다. 같음, 이상, 이하, 목록 포함, NULL 여부다. 집계와 윈도우 함수는 넣지 않는다. 값은 언제나 바인딩 인자다. 원시 SQL을 받는 필드는 없다.
3. **컴파일러.** 카탈로그에 없는 이름과 조인을 거절한다. 조인은 세 표까지다. 정렬은 유일한 키로 끝나야 하고 커서는 그 키로 만든다. PostgreSQL 없이 테스트할 수 있다.
4. **실행기.** PostgreSQL 어댑터에 둔다. 포트는 `port.RelationalReader` 하나이고 선택 포트다. 읽기 전용 트랜잭션을 열고 `statement_timeout`을 건다.

`pkg/query`는 드라이버를 import하지 않는다. `coupling_test`와 `TestPortsImportNoImplementation`의 규칙을 따른다.

### 실행 규칙

- 새 풀을 만들지 않는다. 조회가 새로 가져가는 연결 수를 세마포어로 막는다. 스냅샷 안의 조회는 이미 있는 연결을 쓰므로 거치지 않는다. 색인도 하는 프로세스(`all`, `max_conns=4`)는 1개다. 색인하지 않는 `api` 역할은 `max_conns`의 절반이고 최대 4개다. 기다리는 요청은 자기 컨텍스트가 끝나면 그만둔다.
- 이미 스냅샷 트랜잭션 안이면 트랜잭션을 새로 열지 않는다. savepoint를 만들고 그 안에서 시간 제한을 건다. 만료되면 savepoint로 되돌리므로 같은 요청의 다른 필드는 계속 읽을 수 있다. 끝나면 시간 제한을 원래 값으로 돌린다.
- `statement_timeout`은 2초와 남은 컨텍스트 시간에서 여유를 뺀 값 중 작은 쪽이다. 57014는 저장소 장애가 아니라 질의 시간 초과로 분류한다.
- 한 번에 최대 200행이다. 그 이상은 커서로 잇는다.
- 실행 모드에서는 기존 `ReadSnapshot`의 되감기 검사를 거친다.

### 첫 소비자

소비자 없이 질의 모듈만 만들지 않는다. 첫 소비자는 PostgreSQL의 `GetTransactionsByAddressFiltered`다. 결과가 정해져 있고 `TestPostgresMatchesPebble`이 두 드라이버를 이미 비교하기 때문이다. 방향, 높이, 성공 여부는 지금 있는 컬럼으로 된다. 나머지 필터는 묶음 C가 끝나면 옮긴다.

그다음 소비자는 v2 이름표의 `idx_listBlocks`, `idx_listTransactions` 확장, `idx_listERC20Transfers`, `idx_listERC721Transfers`다. 이 메서드는 두 드라이버에서 같은 답을 해야 한다. Pebble은 지금의 Go 경로로 답한다. 메서드 추가 자체는 P6-7의 나머지 작업이고 3B는 포트까지 만든다.

### Pebble

공통 메서드는 두 드라이버가 모두 답한다. `pkg/query`가 꼭 필요한 기능만 PostgreSQL 전용이다. 그 기능이 생기는 Phase에서 시작할 때 거절한다. 3B에는 그런 기능이 없으므로 거절 코드도 만들지 않는다.

## 6. 묶음 C: 필터 컬럼

| 표 | 컬럼 | 쓰는 필터 |
| --- | --- | --- |
| `transactions` | `tx_type integer` | GraphQL `transactions`의 `type`, 수수료 위임 여부 |
| `transactions` | `value numeric` | 최소, 최대 금액 |
| `transactions` | `method_selector bytea` | 메서드. 입력이 4바이트보다 짧으면 NULL |
| `receipts` | `gas_used numeric(20,0)` | 최소, 최대 가스 |

첫 번째 계획의 나머지 컬럼은 넣지 않는다. 쓰는 필터가 없다. 필요해지면 같은 방법으로 하나씩 더한다.

- `gas_used`는 `numeric(20,0)`이라 `uint64` 전 범위를 담는다. 거절과 NULL 가운데 고를 필요가 없다. 실행 상태 표도 nonce에 이 타입을 쓴다.
- NULL은 `method_selector`에서 정상 값이기도 하다. 그래서 "아직 채우지 않은 행"은 컬럼 값이 아니라 백필 상태로 판단한다.
- 새 컬럼은 NULL 허용으로 더한다. 표를 다시 쓰지 않는다. `exec_visible_transactions`와 `exec_visible_receipts`는 컬럼을 끝에 더해 다시 만든다.
- 새 블록은 쓰기 경로가 채운다. 실행 모드 writer도 같은 함수를 쓴다. 불변 비교는 지금처럼 `data`로 한다.
- 기존 행은 `data`를 Go로 디코딩해 채운다. 높이 구간마다 트랜잭션 하나이고, 진행 높이를 같은 트랜잭션에 적는다. undo를 끈 트랜잭션이고 행을 늘리거나 지우지 않는다. `Fetcher.Exec`(`pkg/fetch/writer.go`)로 단일 writer에서 실행해 수집, 롤백과 겹치지 않게 한다. `BeginBlock`은 undo를 켜므로 쓰지 않는다. `undo_height`를 건드리지 않으므로 그 뒤의 롤백은 지금처럼 행을 지운다.
- 진행 상태는 `meta` 표에 둔다. 새 표를 만들지 않으므로 reindex, bootstrap, undo 검사가 그대로다. 끝 높이는 시작할 때의 최신 높이로 고정한다. 그 위의 블록은 쓰기 경로가 이미 채운다.
- `transactions`와 `receipts`의 `ON CONFLICT DO UPDATE`도 새 컬럼을 갱신한다. 리오그 뒤 같은 거래가 다시 들어오는 경우다.
- 실행 모드 DB의 기존 행은 이번에 채우지 않는다. 완료되지 않은 DB에서는 지금의 Go 경로로 답한다.
- 백필이 끝나기 전에는 필터를 SQL로 옮기지 않는다. 지금 경로가 답한다. 그래서 응답이 달라지는 시점이 없다.
- `CREATE INDEX`는 처음에는 넣지 않는다. 주소 조회는 `address_transactions`가 좁힌다. 인덱스가 필요한지는 측정이 허용될 때 정한다.

**되돌리기.** 지금 러너는 번호가 하나라도 더 큰 DB를 이전 바이너리가 여는 것을 거절한다. 마이그레이션 26부터도 이 규칙을 그대로 둔다. 되돌리려면 컬럼과 뷰를 되돌리는 SQL을 운영자가 실행한다. 이 SQL을 문서에 두고 일회용 DB에서 테스트한다.

## 7. 묶음 D: 확장 마이그레이션

첫 번째 계획은 기존 기록을 새 원장으로 옮기려 했다. 그럴 이유가 약하다. 코어는 지금 번호 방식으로 충분하고, Phase 4와 7의 표도 번호로 더할 수 있다. 원장이 필요한 것은 체인 패키지나 선언형 표가 자기 DDL을 소유할 때다.

- 코어의 `schema_migrations`와 `checkVersion`은 그대로 둔다.
- 확장 기록은 `schema_extension_migrations(namespace, version, name, checksum, applied_at)`에 둔다. 코어 뒤에 네임스페이스 순서대로 적용한다. 체크섬이 다르면 시작을 거절한다.
- 등록하지 않은 네임스페이스가 DB에 있으면 쓰기 프로세스는 거절한다. 읽기 전용 프로세스는 아는 것만 검사하고 경고한다.
- 이 표는 reindex, bootstrap, undo 검사의 제외 목록에 들어가야 한다.
- 체인 패키지가 블록 트랜잭션 안에서 자기 표에 쓰려면 SQL 포트가 필요하다. 지금은 없다.

3B에서는 이 형태를 정하는 데서 멈춘다. 구현은 첫 소유자인 P5-10이 한다. 자기 표를 소유하는 체인 패키지가 먼저 생기면 그 작업이 한다. `cl_*`(P4-21)는 코어 번호를 쓰므로 소유자가 아니다. 쓰는 곳 없이 만든 러너는 검증할 수 없다.

### 첫 소유자가 만들 것

| 항목 | 내용 | 지금 코드에서 맞출 곳 |
| --- | --- | --- |
| 누가 쓰나 | 표의 모양이 코어 릴리스와 따로 바뀌는 쪽만 쓴다. 선언형 표(`declared_<name>`)와 체인 패키지가 소유한 표다. 코어가 함께 배포하는 표(P7-4의 이상 탐지 표, 코어 번호로 만드는 `cl_*`)는 코어 번호를 쓴다. | `pkg/storage/postgres/migrations/` |
| 원장 | 코어 migration이 `schema_extension_migrations`를 만든다. 기본 키는 `(namespace, version)`이다. | 다음 코어 번호 |
| 네임스페이스 | 등록하는 쪽이 정한 소문자 식별자다. 만드는 표의 이름은 그 네임스페이스로 시작한다. 코어 표나 다른 네임스페이스의 표를 고치는 문장은 넣지 않는다. | `pkg/query`의 식별자 규칙과 같은 패턴 |
| 등록 | 저장소를 열 때 값으로 받는다. 선언형 표의 DDL은 설정에서 계산해 저장소를 열기 전에 만든다. 전역 등록은 쓰지 않는다. 같은 네임스페이스나 같은 번호가 둘이면 여는 단계에서 거절한다. | `postgres.Options`(`Catalog`와 같은 방식) |
| 적용 | 코어 migration이 커밋된 뒤 네임스페이스, 번호 순서로 적용한다. 하나가 트랜잭션 하나다. 지금의 락은 트랜잭션이 끝나면 풀린다. 그래서 트랜잭션마다 `migrateLock`을 다시 잡고, 잡은 뒤에 원장을 다시 읽어 이미 적용됐는지 본다. | `migrate.go`의 `Migrate`(`pg_advisory_xact_lock`) |
| 검사 | 적용한 항목의 체크섬이 다르면 쓰기 프로세스와 읽기 전용 프로세스 모두 거절한다. 모르는 네임스페이스는 쓰기 프로세스만 거절한다. 읽기 전용 프로세스는 경고한다. | 쓰기는 `Migrate`, 읽기 전용은 `checkVersion`. `Open`이 도는 동안에는 로거가 없다(`SetLogger`가 뒤에 온다). 경고를 남기려면 `Options`로 로거를 받는다 |
| undo | 새 표마다 `undo_track` 또는 `undo_by_height_track`을 부른다. | `TestEveryTableIsUndoTracked`를 확장을 등록한 저장소로도 실행한다. 원장은 `undo_test.go`의 `untracked`에 더한다 |
| 지우기와 부트스트랩 | 원장은 데이터가 아니다. reindex가 지우지 않고, 빈 스키마 검사가 세지 않는다. 확장 표의 행은 체인 데이터라 reindex가 지운다. | `assembly.go`의 `schemaTables`, `exec_bootstrap.go`의 `emptyExecutionBootstrap` |
| 질의 | 확장 표를 조인하려면 코어 표와 확장 표로 카탈로그를 만들어 `Options.Catalog`로 넘긴다. | `query.NewCatalog`. `query.CoreCatalog`는 완성된 카탈로그를 주고 `Catalog`는 `Tables()`만 공개한다. 코어의 조인을 다시 쓰려면 조인을 읽는 메서드를 더한다 |
| 되돌리기 | 확장을 끈 바이너리는 쓰기로 열 수 없다. 확장마다 표와 원장 행을 지우는 SQL을 문서에 두고 테스트한다. | migration 26의 되돌리기 SQL과 같은 방식 |

블록 트랜잭션 안에서 확장 표에 쓰는 SQL 포트는 이 표에 넣지 않았다. 선언형 표는 PostgreSQL 어댑터 안의 구현(`port.DeclaredTableStore`)이 쓰므로 필요 없다. 체인 패키지가 자기 표에 직접 써야 할 때 그 작업에서 정한다.

## 8. D9: `PostState`와 blob gas price

D9는 두 가지를 3B에서 정하도록 넘겼다([facts-a 6장](facts-a-encoding.md)).

**`PostState`.** 계속 거절한다. 저장은 어렵지 않다. RLP 꼬리의 선택 필드로 옛 데이터와 호환된다. 문제는 의미다. 비잔티움 이전 receipt에는 성공 여부가 없는데, 잔액 계산과 통계와 AA가 모두 `Status`를 본다. 성공을 모르는 채 저장하면 잔액이 틀린다. 지원 대상 체인은 제네시스부터 비잔티움이다. 그런 체인을 지원하기로 할 때 실행으로 성공 여부를 얻는 설계와 함께 한다.

**blob gas price.** 저장 형식은 이미 있다. 노드 JSON으로 읽으면 값이 온다. binary 소스는 체인 프로필이 `WithBlobSchedule`을 줘야 계산하는데, 주는 프로필이 없다. 그래서 값이 비고, `TxFeeDeltas`(`accounting.go`)는 비용에서 blob 요금을 뺀 채 계산한다. 잔액이 조용히 틀리는 것이 문제다.

- `balance.native`는 `BlobGasUsed > 0`인데 가격이 없으면 그 블록의 잔액을 어림하지 않는다. 가스를 낸 계정(`chains.GasPayer`)만 기존 `resync`로 노드 잔액에 맞춘다. blob 요금은 소각되므로 받는 쪽과 블록 생산자는 관계없다. 노드에 상태가 없으면 블록이 실패한다. `allow_pruned_state: true`면 경고하고 넘어간다. 다른 잔액 읽기와 같은 규칙이다.
- 요금 일정은 프로필이 준다. 일정을 확인한 체인부터 하나씩 더한다. 이번에 추측한 일정을 넣지 않는다.
- 구현 전에 이 상황을 재현하는 테스트를 먼저 쓴다. 지금 결론은 코드를 읽은 것이고 실행해 보지 않았다.

## 9. 미룬 것과 다시 시작하는 조건

| 작업 | 얻는 것 | 비용 | 다시 시작하는 조건 |
| --- | --- | --- | --- |
| 범위 파티셔닝 | 오래된 구간을 싸게 지운다 | 뷰와 undo 검사를 고쳐야 한다. `transactions`와 `receipts`는 키가 맞지 않는다 | 보존 기간을 정하거나 `PERF-01`이 풀려 크기를 측정했을 때 |
| `jsonb` 전환 | JSON 안의 값을 SQL로 거른다 | 두 번 저장하는 기간, NUL 문자열 처리 | JSON 안의 값을 조건으로 쓰는 질의가 생겼을 때. 그때도 컬럼 하나로 되는지 먼저 본다 |
| 내장 배열 제거 | 저장 공간 | 되돌릴 수 없다. 블록 읽기가 두 표 조립으로 바뀐다 | 크기를 측정해 이득을 확인했을 때 |
| `undo_by_height` 확대 | 롤백 기록이 줄어든다 | 표마다 전환 직후 롤백 검증 | 쓰기 비용이 문제로 측정됐을 때. 후보는 세 표다 |
| Capability 표 | StableNet 이력을 SQL로 거른다 | 새 포트, SQL 포트, Go 디코더로 이전 | StableNet 이력에 `kv`로 답할 수 없는 조건 조회가 필요할 때. 묶음 D가 먼저다 |
| 순위와 통계의 집계 SQL | 문장 수가 1이 된다 | 동률 순서와 float 계산을 새로 정한다 | 묶음 A 뒤에도 시간 제한에 걸리는 통계가 있을 때 |

## 10. 불변 계약

| 계약 | 이 계획의 위험 | 지키는 방법 |
| --- | --- | --- |
| INV-1 pool4, part2, API 예약 1 | 질의와 백필이 풀을 쓴다 | 새 풀 없음. 색인하는 프로세스의 질의 동시성 1. 백필은 writer 명령이라 동시 1개. `TestPool4NonStarvationUnderQueryEngine` |
| INV-2 RPC5 | 재동기화가 잔액을 읽는다 | 기존 클라이언트와 상한을 쓴다. `pkg/query`에는 RPC가 없다 |
| INV-4 fresh, fence, COMMIT, ACK | 실행 모드 writer가 컬럼을 더 쓴다 | 순서와 비교 조건을 바꾸지 않는다. 기존 실행 테스트 전체 |
| INV-5 단일 호출자, 128블록 undo | 백필이 undo를 끈다 | 행을 늘리거나 지우지 않는다. 백필 도중과 직후의 롤백 테스트 |
| INV-6 바인딩 SQL | 컴파일러가 SQL 문자열을 만든다 | SEC-09. 식별자는 카탈로그 상수에서만 온다 |
| INV-7 체인 중립 | 카탈로그에 체인 표가 들어갈 수 있다 | 첫 카탈로그는 코어 표뿐이다. `coupling_test` |
| INV-8 HOLD | 백필 시간, 인덱스 효과 | 일회용 DB의 기능 검증까지만 한다 |

## 11. 검증 계획

| 테스트 | 증명하는 것 |
| --- | --- |
| `TestListReadsUseBatches` | 묶음 A의 조회마다 SQL 문장 수 상한. 고치기 전에는 실패한다 |
| 기존 GraphQL, JSON-RPC 응답 테스트와 스냅샷 | 묶음 A에서 응답이 같다. 읽지 못한 블록을 건너뛰는 동작도 고정한다 |
| `TestCompilerRejects`, `FuzzCompile` | SEC-09 (a). 카탈로그에 없는 이름, 조인 네 개, 순환, 유일하지 않은 정렬 |
| `TestQueryStaticSecurity` | SEC-09 (b). 문자열을 이어 SQL을 만드는 코드를 넣은 픽스처에서 검사기가 실패한다 |
| `TestQueryTimeoutKeepsConnection`, `TestQueryTimeoutKeepsSnapshot` | 57014 뒤 연결을 다시 쓰고, 오류 종류가 시간 초과다. 스냅샷 안에서 만료돼도 다음 읽기가 된다 |
| `TestPool4NonStarvationUnderQueryEngine` | `max_conns=4`에서 writer 7개와 동시 질의 50개가 끝난다. `GOMAXPROCS=1`과 기본값으로 race 200회 |
| `TestQueryVisibleHeight` | 실행 모드에서 게시하지 않은 코어 행이 보이지 않는다 |
| `TestPostgresMatchesPebble` | 첫 소비자의 결과가 Go 구현과 같다. 필터 조합을 표로 늘린다 |
| `TestFilterColumnsMatchData` | 새 행과 채운 행의 컬럼이 디코딩한 값과 같다. `MaxUint64`와 짧은 입력을 넣는다 |
| `TestFilterBackfillResumes`, `TestRollbackDuringFilterBackfill` | 끊고 이어도 같고, 도중에 롤백해도 표가 맞는다 |
| `TestFilterColumnsDownScript` | 되돌리는 SQL 뒤에 이전 스키마와 같다 |
| `TestBlobFeeWithoutPriceIsNotGuessed` | 가격이 없는 blob receipt에서 잔액이 노드와 같거나 오류다 |

검증서 §4.3의 다섯 조인 가운데 `cl_*`와 `declared_*`가 든 것은 그 표를 만드는 Phase에서 확인한다.

## 12. 하위 작업

| ID | 내용 | 선행 | 크기 |
| --- | --- | --- | --- |
| P3B-A1 | `blocksRange`와 `transactions` 범위의 구간 읽기 | 없음 | 소 |
| P3B-A2 | 주소별 거래 목록의 묶음 읽기(GraphQL, JSON-RPC, 포트) | 없음 | 중 |
| P3B-A3 | 주소, 가스, 순위 통계의 묶음 읽기와 작업량 상한 | 없음 | 중 |
| P3B-B1 | `Catalog`, `Spec`, 컴파일러, 정적 검사 | 없음 | 중 |
| P3B-B2 | `port.RelationalReader`와 실행기 | B1 | 중 |
| P3B-B3 | 첫 소비자: 주소별 거래 필터(기존 컬럼) | A2, B2 | 중 |
| P3B-C1 | 컬럼 마이그레이션, 뷰, 쓰기 경로 | 없음 | 중 |
| P3B-C2 | 백필과 진행 상태, 되돌리는 SQL | C1 | 중 |
| P3B-C3 | 남은 필터를 질의로 옮김. GraphQL `transactions` 범위 조회의 `type`도 포함 | B3, C2 | 중 |
| P3B-D1 | 확장 마이그레이션 형태 확정(문서) | 없음 | 소 |
| P3B-E1 | 가격 없는 blob receipt의 잔액 처리(8장) | 없음 | 소 |

A1~A3, B1, C1, E1은 파일이 거의 겹치지 않아 동시에 할 수 있다. A2와 A3은 `historical.go`를 함께 고치므로 파일 단위로 나눈다. 작업마다 PR 하나, 독립 리뷰 하나다. 가장 틀리기 쉬운 것은 B2다. 스냅샷, 시간 제한, 연결 상한이 한 곳에서 만난다. 그다음은 C1과 C2다.

## 13. 결정

첫 번째 계획의 질문 12개는 범위를 줄이면서 대부분 사라졌다. 아래는 2026-12-24에 다른 모델(antigravity)과 논의해 합의한 추천이다(D30). 1번은 같은 날 사용자가 확정했다.

1. **범위.** A~D와 E1만 하고 나머지는 9장의 조건까지 미룬다(추천). 대안은 첫 번째 계획 전체다.
2. **`pkg/query`의 크기.** 표 일곱 개와 소비자 하나로 시작한다(추천). 대안은 소비자마다 SQL을 직접 쓰는 것이다. 그 편이 작지만 Phase 7이 요구하는 질의 구조가 남지 않는다.
3. **필터 컬럼.** 네 개만 더한다(추천). 대안은 컬럼 없이 Go 필터를 계속 쓰는 것이다. 마이그레이션이 없어지는 대신 금액과 메서드 조건은 계속 후보를 읽어서 거른다.
4. **`blocks`의 `miner`, 시각 필터.** 현행 GraphQL은 그대로 두고 v2의 `idx_listBlocks`에서만 전체를 거른다(추천). 대안은 현행 동작을 고치는 것이다.
5. **되돌리기.** 지금 러너의 규칙을 유지하고 되돌리는 SQL을 문서로 준다(추천). 대안은 이전 바이너리가 새 스키마를 열 수 있게 원장을 새로 만드는 것이다.
6. **확장 마이그레이션.** 형태만 정하고 첫 소유자가 만든다(추천). 대안은 3B에서 먼저 만드는 것이다.
7. **`PostState`.** 계속 거절한다(추천).
8. **가격 없는 blob receipt.** 가스를 낸 계정을 노드 잔액으로 맞춘다. `allow_pruned_state`를 따른다(추천). 대안은 지금처럼 두고 문서에 밝히는 것이다.
9. **`api` 역할의 질의 동시성.** `max_conns`의 절반, 최대 4개다(추천). 1개로 고정하면 느린 질의 하나가 조회 전용 프로세스 전체를 기다리게 한다.

## 14. 단점과 위험

- 설계서 §5.3이 말한 정규화의 상당 부분을 하지 않는다. 저장 공간의 중복이 남는다.
- 미룬 작업을 나중에 하면 데이터가 더 커진 뒤다. 백필과 표 재작성이 오래 걸린다.
- 필터 컬럼을 네 개로 줄이면 나중에 컬럼이 더 필요할 때 백필을 다시 한다.
- `pkg/query`는 새 공격 표면이다. 컴파일러의 결함이 SQL 인젝션이 된다. 그래서 이름은 카탈로그에서만 오고 퍼즈 테스트를 둔다.
- 색인하는 프로세스에서는 느린 질의 하나가 다음 질의를 최대 2초 기다리게 한다.
- StableNet 이력은 `kv`에 남는다. SQL로 조인할 수 없다.
- 백필 시간은 측정하지 않았다. 행 수에 비례하고, 고치는 행마다 새 버전과 WAL이 생긴다.
