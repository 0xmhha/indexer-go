# V2-P3B 사실 확인 C: 마이그레이션 러너, 파티셔닝, 질의 실행

기준 main `f42c6509`. 실험은 `postgres:16-alpine`(16.16) 일회용 컨테이너에 `go test -overlay`로 했다. 실험 파일은 지웠다. 빌드, 린트, 전체 테스트는 돌리지 않았다. 경로는 따로 적지 않으면 `pkg/storage/postgres/` 아래다.

## 1. 마이그레이션 러너와 풀 (3.1, 3.3)

### 3.1: 사실이 그대로다

- `schema_version`은 `*.go`, `*.sql`에서 0건이다.
- 파일은 25개, 1,100줄이다(`wc -l`). 연속 번호 검사는 `migrate.go:56-60`이다.
- 대기분 전부가 한 트랜잭션이다(`migrate.go:85`). 새 DB 거부는 `:99`, `max(version)`은 `:117`, 정확 일치는 `:137`이다.
- 체크섬은 없다.
- `migrate.go:14-19` 주석은 파일마다 트랜잭션이라고 쓴다. 코드는 그렇지 않다. 5장을 구현할 때 주석도 맞춘다.

### 3.3: 대부분 그대로다

- `MaxConns != 4` 거부는 6곳이다(`exec_state.go:77`, `exec_control.go:89`, `exec_parts.go:24`, `exec_confirm.go:24`, `exec_publish.go:27`, `exec_rewind.go:52`).
- `executionMode`는 `store.go:81`, `BeginBlock` 거부는 `store.go:311-320`이다. 모드를 읽는 곳은 `exec_read.go:17`이다.
- `statement_timeout`, `lock_timeout`, `transaction_timeout`은 코드, SQL, 설정, 스크립트에 0건이다.
- `failure.go`가 새로 생겼다. PostgreSQL 오류는 `port.StoreError`가 된다(`failure.go:19-36`).

### 질의 시간 제한

- GraphQL query 연산은 `max_execution_time`(기본 12초)을 컨텍스트 마감으로 건다(`pkg/api/graphql/execution_snapshot.go:69-74`, `internal/constants/constants.go:63`). SQL 쪽 제한은 아니다.
- 예약 연결의 조회가 컨텍스트로 끊기면 소켓 마감이 걸린다(`query_io.go`). 실험에서 그 연결은 닫혔고 다음 조회는 다른 backend pid를 받았다.
- node_split 경로도 같은 마감 안에서 스냅샷 부분과 노드 부분을 실행한다(`execution_snapshot.go:69-86`).
- `pkg/query`는 호출 경로에 기대지 말고 자기 `statement_timeout`을 걸어야 한다.

### 4.9의 "고정 연결 하나가 이미 동시성 1"은 틀렸다

- `acquire`는 고정 연결이 바쁘면 풀에서 다른 연결을 빌린다(`query_reader.go:138-190`). 실험에서 고정 연결의 rows를 연 채 보낸 두 번째 조회는 다른 pid에서 실행됐다.
- 예약은 `node.role: all`이고 `max_conns == 4`일 때만 생긴다(`pkg/app/app_api.go:47`). 읽기 전용 store는 nil lease를 준다(`query_reader.go:36`). `api` 역할에는 고정 연결이 없다.
- 따라서 분석 쿼리의 동시성 1은 `pkg/query`가 자기 세마포어로 만들어야 한다.

## 2. 예약 연결의 `BEGIN READ ONLY; SET LOCAL statement_timeout` (4.9)

가능하다. 고정 연결을 `acquire`로 받아 `BeginTx`를 열면 된다. `exec_read.go`의 `executionReadConnection`이 같은 방식이다.

| 실험 | 결과 | 연결 |
| --- | --- | --- |
| `SET LOCAL statement_timeout = 100` 뒤 `pg_sleep(2)` | 110ms에 SQLSTATE 57014 | rollback 성공, 같은 pid, 값은 0으로 복귀. 재사용 가능 |
| 트랜잭션 안에서 30ms 컨텍스트 마감 | `i/o timeout`, `context.DeadlineExceeded` 일치 | 닫힘. rollback도 `conn closed`. 다음 획득은 새 pid |
| 트랜잭션 없이 `Exec` 취소 | 같음 | 닫힘, 새 pid |
| `set_config('statement_timeout', $1, true)` | 값 바인딩 가능 | 유지 |
| `READ ONLY`에서 `DELETE` | SQLSTATE 25006 | 유지 |

- `SET LOCAL`에는 바인딩 인자를 쓸 수 없다. INV-6을 지키려면 `set_config`를 쓴다.
- `statement_timeout` 만료는 컨텍스트 오류가 아니다. 지금은 일반 store 실패가 된다. 57014를 질의 시간 초과로 바꾸는 코드가 필요하다.
- `statement_timeout`을 컨텍스트 마감보다 짧게 두면 연결이 살아남는다.
- 예약 연결의 `acquire`는 패키지 비공개이고 reader에는 `Begin`이 없다. `pkg/query`가 다른 패키지라면 읽기 트랜잭션을 여는 port가 새로 필요하다.

## 3. 키, 충돌 처리, 파티션 트리거 (4.7)

### 표별 키

| 표 | PK 또는 유니크 | 높이 포함 | `ON CONFLICT` 사용처 |
| --- | --- | --- | --- |
| `blocks` | `number` | 예 | `blocks.go:53` |
| `logs` | `block_number, tx_index, log_index` | 예 | `logs.go:72` |
| `transactions` | `hash` | 아니오 | `blocks.go:91` |
| `receipts` | `tx_hash` | 아니오 | `tx_receipts.go:34` |
| `balance_history` | `id`(bigserial) | 아니오 | 없음(`pending.go:187`, `historical.go:401`) |
| `erc20_transfers` | `tx_hash, log_index` | 아니오 | `address.go:235` |
| `erc721_transfers` | `tx_hash, log_index` | 아니오 | `address.go:313` |
| `address_transactions` | `id`(bigserial) | 아니오 | 없음(`address_index.go:18`) |

- 정의는 `migrations/0001_core.sql`, `0002_address_tokens.sql`, `0005_balances.sql`이다. 8개 표의 다른 인덱스는 유니크가 아니다.
- `address_transactions`에는 `block_number` 컬럼이 없다. 높이 컬럼은 NULL 가능한 `undo_height`뿐이다. 파티션하려면 컬럼 추가와 백필이 필요하다.

### 파티션 표의 트리거 (PostgreSQL 16.16)

- `undo_by_height_track`을 파티션 부모에 그대로 부를 수 있다. `undo_height_guard`는 기존 파티션과 나중에 만든 파티션에 복제된다.
- 다른 블록 행의 `UPDATE`, `DELETE`는 거부된다. `undo_block`은 해당 높이 행만 지운다.
- `undo_track`(행 트리거 `undo_record`)도 동작한다. `undo_log.tbl`에는 부모가 아니라 파티션 이름이 남는다. 되돌리기는 성공했다.
- 기존 `TestEveryTableIsUndoTracked`는 `undo_by_height` 파티션 표를 실패로 본다. 부모는 `relkind='p'`라 목록에 없고, 파티션은 `undo_by_height`에 자기 이름이 없다(`undo_test.go:41-50`). 실험에서 `p_0`, `p_1`이 추적 안 됨으로 나왔다.
- `PK(hash)` 파티션 표는 0A000으로 만들 수 없다. `PK(hash, block_number)`에서 `ON CONFLICT (hash)`는 42P10이다.
- 기존 `logs`는 행 복사 없이 `ATTACH PARTITION`할 수 있었다. 순서는 이름 변경, 부모 생성, 부모 트리거, 범위 `CHECK` 검증, 자식의 같은 이름 트리거 삭제, attach다. 트리거를 남기면 42710으로 실패한다.
- 이름을 바꾼 뒤 `exec_visible_logs`는 옛 표를 계속 가리킨다. 뷰를 다시 만들어야 한다.
- 저장소에는 이미 `PARTITION BY RANGE(height)` 표가 4개 있다(`0014_execution.sql:78,112,132,178`). 파티션은 쓰기 경로에서 만든다(`exec_accounts.go:55-71`). 트리거 추적 대상은 아니다.

### DDL 실험 (4.3, 4.2, 5장)

- `GENERATED ... STORED` 컬럼 추가는 표 파일을 다시 썼다(`pg_relation_filenode` 변경). NULL 허용 컬럼 추가는 바꾸지 않았다. 4.3의 "백필이 필요 없고"는 맞지만 짧은 DDL이 아니다.
- `CREATE INDEX CONCURRENTLY`는 여러 문장 문자열에서 25001로 실패한다. 그 파일은 문장 하나여야 한다.
- 파티션 부모에는 `CONCURRENTLY`를 쓸 수 없다(0A000).
- 한 연결이 세션 advisory lock을 잡고 `CONCURRENTLY`를 실행하는 동안 다른 연결이 `pg_advisory_lock`으로 기다리면 교착이 난다. 기다리던 쪽이 40P01을 받았다. 4.1 규칙 3의 `pg_advisory_xact_lock`은 여러 트랜잭션에 걸칠 수 없다. 세션 잠금을 `pg_try_advisory_lock` 반복으로 얻어야 한다.

## 4. 이전 바이너리 호환 시험 (6장)

- 최신 태그 `v0.3.1`의 마이그레이션은 13개다(`git ls-tree v0.3.1 pkg/storage/postgres/migrations/`). HEAD의 조상도 아니다. 25개 스키마를 열면 "newer than this build"로 거부한다. 태그는 "이전 바이너리"가 될 수 없다. 기준은 expand 직전 main 커밋이어야 한다.
- 6장의 "이전 커밋의 테스트 바이너리로 같은 스키마를 열어 `porttest.Run`"은 그대로는 안 된다. 테스트는 매번 임의 스키마를 새로 만든다(`postgres_test.go:33-48`, `contract_test.go:16`). 옛 트리에 시험 파일을 덧씌워야 한다.

| 방법 | 비용 | 증명하는 것 | 증명 못 하는 것 |
| --- | --- | --- | --- |
| 옛 커밋 worktree에 overlay 시험을 넣고 `go test -c` | 옛 트리 빌드, 덧씌울 시험 유지 | 옛 store의 port 읽기·쓰기 | 앱 시작과 설정 경로 |
| 고정 SQL 시나리오 재생 | 가장 싸다 | 적어 둔 SQL | 옛 코드의 실제 SQL. 시간이 지나면 어긋난다 |
| 옛 커밋의 `indexer`를 CI에서 빌드해 `pkg/testchain`에 붙임 | 빌드 한 번 추가. CI는 `fetch-depth: 2`라 커밋을 따로 받아야 한다(`ci.yml:32`) | 시작 검사, 수집, API, 리오그까지 실제 동작 | 실행 모드, 시나리오 밖의 port |

추천(의견): 셋째 방법이다. 새 빌드가 색인하고, 옛 바이너리가 같은 스키마(`INDEXER_DB_POSTGRES_SCHEMA`)에서 이어 색인하고 읽은 뒤, 새 빌드가 다시 연다. 기준 커밋 SHA는 고정한다. 빌드 시간은 재지 않았다.

### 옛 바이너리의 새 표 처리 (4.1, 4.2, 6장)

- `ClearChainData`(reindex)는 `schema_migrations`, `undo_by_height`, 보존 표, `kv` 말고는 모든 표를 비운다(`assembly.go:128-176`). 되돌림 창에서 옛 바이너리가 reindex하면 `schema_ledger`와 `schema_backfills`도 비운다.
- 새 빌드도 두 표를 `schemaTables`, `untracked`, `emptyExecutionBootstrap`의 제외 목록에 넣어야 한다. 빠지면 bootstrap이 빈 스키마가 아니라고 거부한다(`exec_bootstrap.go:143-186`).
- 원장이 비워진 뒤에도 26번 이후를 다시 적용하다 실패하지 않아야 한다. 옛 reindex를 금지하거나 마이그레이션을 멱등으로 쓴다.

## 5. 실행 모드 가시성 (9장)

- 뷰는 `blocks`, `transactions`, `receipts`, `logs`, `meta`뿐이다(`0014_execution.sql:194-208`). `address_transactions`, 전송, 잔고, holder, DEX, 집계, records, AA, `kv`에는 없다. 읽기는 기반 표를 직접 읽는다.
- 그 파생 표에는 `visible_height` 위의 커밋된 행이 없다. 파생 쓰기는 `CommitExecution` 트랜잭션 안에서 `visible_height` 갱신과 함께 커밋된다(`exec_publish.go:104-189`, `pkg/fetch/execution.go:89-128`). 일반 `BeginBlock`은 거부된다(`store.go:315-320`).
- rewind는 `rewinding=true`를 먼저 커밋하고(`exec_rewind.go:178`), 한 트랜잭션에서 높이마다 `undo_block`과 `visible_height` 갱신을 한다(`exec_rewind.go:240-307`). 그 사이 스냅샷 읽기는 거부한다.
- 미공개 행이 먼저 쓰이는 곳은 7개 writer의 표다. 그중 질의 대상은 코어 4개이고 뷰가 있다.
- 여러 SQL을 한 시점으로 읽으려면 `ReadSnapshot`이 필요하다(`exec_read.go:35`).
- 따라서 9장 2번의 "조건을 빠뜨리면 미공개 행이 샌다"는 파생 표에는 맞지 않는다. 표마다 뷰(질문 11)는 지금 불변식에서는 필요 없다. 앞으로 part writer나 backfill이 publication 밖에서 파생 표를 쓰면 다시 필요하다.

## 6. 네임스페이스 원장이 먼저 필요한가 (4.1, 질문 1, 5)

- Phase 4(CL 표), Phase 7(`anomalies`)은 지금처럼 코어 26번 이후로 추가할 수 있다. 원장은 선행 조건이 아니다. Arc 전용 `exec_*` 표도 코어 번호에 있다.
- 원장이 필요한 때는 체인 패키지가 자기 SQL을 소유하거나, 선언형 표가 실행 중에 생길 때다. 선언형 표는 파일 번호 목록이 아니라 표별 정의 기록이 필요하다(추정, Phase 5 설계 확인 안 함).
- 체인 패키지 소유에는 러너 말고 하나가 더 필요하다. `pkg/storage/postgres`는 블록 트랜잭션에 묶인 SQL 핸들을 밖에 내주지 않는다(`Store`의 공개 메서드 확인). 4.8의 "`x/<chain>` 안의 저장소"는 그 port 없이는 만들 수 없다.

| 항목 | M2(계획) | 최소안(M3) |
| --- | --- | --- |
| 코어 | 25행을 원장으로 복사, 이후 원장에만 기록 | `schema_migrations`와 `checkVersion` 그대로 |
| 확장 | 같은 원장의 다른 네임스페이스 | `schema_extension_migrations(namespace, version, name, checksum)`만 추가 |
| 러너 | 원장 기준으로 다시 씀 | `Options`로 `{namespace, fs.FS}` 목록을 받아 코어 뒤에 적용 |
| 기준선 체크섬 | "가정" 값이 생긴다 | 생기지 않는다. 코어 체크섬은 없다 |
| contract 방벽 | `schema_migrations`에 방벽 행 | 같은 방법을 쓸 수 있다 |
| 단점 | 이관 코드와 테스트 재작성 | 기록 표가 둘. 코어 파일 변조는 못 잡는다 |

의견: 코어 체크섬이 요구사항이 아니면 M3를 먼저 하고, 첫 확장 소유자가 생길 때 넣는다. 두 안 모두 위 4장의 reindex와 bootstrap 처리가 필요하다.

## 확인 못 함

- PostgreSQL 16보다 낮은 버전의 파티션 트리거 지원. 질문 8의 최소 버전 근거는 16.16 실험뿐이다.
- 실패한 `CONCURRENTLY`가 남기는 invalid 인덱스 처리. 실험하지 않았다.
- 실제 데이터 크기에서의 잠금 시간(`PERF-01`).

## 계획에 반영할 것

1. 4.9: "고정 연결 하나가 이미 동시성 1"을 지우고, `pkg/query` 자체 세마포어와 nil lease 경로를 적는다.
2. 4.9: `set_config`로 `statement_timeout`을 걸고, 컨텍스트 마감보다 짧게 두며, 57014 분류와 읽기 트랜잭션 port를 추가한다.
3. 4.1: 잠금을 `pg_try_advisory_lock` 반복의 세션 잠금으로 바꾸고, `CONCURRENTLY` 파일은 문장 하나라고 적는다.
4. 4.1, 6장: 새 기록 표를 reindex·bootstrap·undo 제외 목록에 넣고, 옛 바이너리 reindex 위험을 적는다.
5. 4.1, 13장 질문 1: M3를 후보로 추가하고, 원장이 Phase 4·7의 선행 조건이 아니라고 적는다.
6. 4.3: `block_time` 생성 컬럼은 표를 다시 쓴다고 고친다(질문 7의 추천 근거 갱신).
7. 4.7: PK 표의 "확인 필요"를 3장 표로 채우고, `address_transactions`는 높이 컬럼이 없다고 적는다.
8. 4.7: 16에서 트리거 동작 확인, `TestEveryTableIsUndoTracked` 수정 필요, `ATTACH PARTITION` 대안과 기존 파티션 표 4개를 적는다.
9. 6장, 11장: 태그가 아닌 고정 커밋의 `indexer` 바이너리로 호환 시험을 한다고 정한다.
10. 9장, 질문 11: 파생 표는 publication 트랜잭션이 보호하므로 뷰를 더하지 않는 것을 추천으로 바꾼다.
11. 4.8: 체인 패키지용 SQL 핸들 port가 필요하다고 적는다.
