# V2-P3B 미룬 설계 (첫 번째 계획의 본문)

**이 문서는 지금 계획이 아니다.** 지금 계획은 [plan.md](plan.md)다. 2026-12-24에 범위를 다시 나누면서, 미룬 작업의 설계를 잃지 않으려고 첫 계획의 본문을 그대로 남겼다. 다시 시작하는 조건은 [plan.md 9장](plan.md#9-미룬-것과-다시-시작하는-조건)에 있다.

아래 본문에서 틀린 것으로 확인된 문장은 다음과 같다. 근거는 [facts-a](facts-a-encoding.md), [facts-b](facts-b-json-undo.md), [facts-c](facts-c-runner-query.md), [facts-d](facts-d-consumers.md)다.

1. 4.1 규칙 3: `pg_advisory_xact_lock`으로는 여러 트랜잭션을 묶지 못한다. 세션 잠금을 `pg_try_advisory_lock` 반복으로 얻는다. `CONCURRENTLY` 파일은 문장 하나여야 한다.
2. 4.1, 6장: 이전 바이너리의 reindex가 새 원장 표를 비운다. 새 표는 reindex, bootstrap, undo의 제외 목록에 들어가야 한다.
3. 4.2, 4.3: 기존 행을 채우는 `UPDATE`는 `indexer.undo`가 켜진 블록 트랜잭션에서 `undo_height_guard`가 거부한다.
4. 4.3: `block_time` 생성 컬럼은 표 전체를 다시 쓴다.
5. 4.4: `model.Log`는 `logs` 컬럼으로 복원된다. part digest와 ACK는 `data` 바이트에 묶여 있지 않다. 대신 블록 조립에 `block_hash` 조건과 한 시점 읽기가 필요하다. `EncodingVersion`은 올리지 않고 PostgreSQL 전용 버전 값을 쓴다.
6. 4.5: 대상에서 `contract_verifications`가 빠졌다. `abis`와 `records`는 빼야 한다. `jsonb`는 `\u0000`이 든 정상 JSON을 거부한다. `exec_call_range.go:139`는 생성 컬럼이나 표현식 인덱스로 풀 수 없다.
7. 4.6: 후보는 `dex_trades`, `dex_liquidity`, `setcode_authorizations`다. `records`, `record_keys`는 안 된다.
8. 4.7: 트리거는 PostgreSQL 16.16의 파티션 표에서 동작한다. `address_transactions`에는 높이 컬럼이 없다. 기존 `logs`는 행을 옮기지 않고 `ATTACH`할 수 있다.
9. 4.8: 체인 패키지에 블록 트랜잭션의 SQL을 주는 포트가 먼저 필요하다. 값의 형식이 여러 가지라 이전에는 Go 디코더가 필요하다.
10. 4.9: 고정 연결은 동시성 1을 보장하지 않는다. 바쁘면 풀에서 다른 연결을 빌린다.
11. 4.10: Go 구현의 동률 순서는 정해져 있지 않다. SQL로 옮길 규칙이 없다.
12. 6장: 태그 `v0.3.1`은 이전 바이너리로 쓸 수 없다. 고정한 main 커밋을 빌드해야 한다.
13. 9장: 파생 표에는 `visible_height` 위의 커밋된 행이 없다. 표마다 뷰를 만들 필요가 없다.

---

## 첫 번째 계획의 본문

기준 main `1d6f8ee`. 상위 문서는 [설계서 5.3·6·7 Phase 3](../../../../analysis/refactoring-v2-design.md)과 [검증서 3·4.3·5 SEC-09](../../../../analysis/refactoring-v2-verification.md)다. 선행 작업은 [V2-P3A](../v2-p3a/plan.md)이고 끝났다(DONE, [마감 검증](../v2-p3a/closing-validation.md)).

**이 문서는 이번 차수에 구현하지 않는다.** 사용자가 검토하고 13장의 질문에 답한 뒤 다음 차수에 구현한다. 설계서 7장의 "계약 변경" 규칙에 따라 구현 전에 이 문서가 합의돼야 한다. 13장의 질문이 닫히기 전에는 `checklist.md`의 어떤 항목도 시작하지 않는다.

모든 `file:line`은 `1d6f8ee` 기준이다. 아래 "재확인"에서 고친 참조만 예외다. 숫자 성능 목표는 쓰지 않는다. 벤치마크는 `PERF-01` HOLD라 하지 않았다.

**재확인.** 작성 기준은 main `1d6f8ee`다. 2026-12-22에 main `9b0b1223`에서 사실을 다시 확인해 낡은 문장을 고쳤다. 설계, 열린 질문, 추천은 바꾸지 않았다. 줄 번호는 구현 전에 다시 확인한다.

## 1. 한눈에 보는 결론

- 설계서는 "기존 `schema_version`에서 `schema_migrations`로 무손실 이관"이라고 쓴다. HEAD에는 `schema_version` 표가 없다. 이미 `schema_migrations(version, name, applied_at)`가 있다(`migrate.go:89-92`). 그래서 이 작업은 이름 바꾸기가 아니라 이미 쓰는 표에 네임스페이스를 얹는 일이다. 3장 1번에 이유가 있다.
- 업그레이드는 한 번의 마이그레이션으로 끝낼 수 없다. 현재 러너는 모든 대기 마이그레이션을 한 트랜잭션에서 실행한다(`migrate.go:80-115`). 대형 표의 컬럼 승격과 백필은 이 방식으로 하면 오래 잠그고 `CREATE INDEX CONCURRENTLY`도 못 쓴다. expand, backfill, contract 세 단계로 나눈다(5장).
- `blocks.data`, `receipts.data`는 SQL로 읽을 수 없다. 버전 바이트 뒤에 RLP다(`pkg/core/model/codec.go:187-193`). 승격 컬럼 백필은 Go 작업이어야 한다.
- 표를 높이로 파티션하면 `transactions`, `receipts`의 `hash` 단독 PK와 `ON CONFLICT(hash)`가 깨진다(`blocks.go:91`). 파티셔닝은 표마다 가부를 가르고, 일부는 하지 않는 것을 추천한다(4.7).
- Pebble은 건드리지 않는다. 관계형 전용 기능은 Pebble에서 시작 시 설정 오류로 거부한다(8장).
- 실행 수집 모드(`exec_control` 행이 있는 DB)에만 `visible_height`가 있다. 일반 모드에서 `pkg/query`는 가시성 조건을 넣지 않는다(9장).
- 되돌리기는 단계마다 다르다. expand 단계까지는 이전 바이너리로 돌아갈 수 있게 설계한다. contract 단계 이후는 백업 복원만 가능하다(6장).

## 2. 범위

| 항목 | 설계서 근거 | 이 문서 |
| --- | --- | --- |
| 네임스페이스 마이그레이션 레지스트리 | 5.3 항목 1 | 4.1 |
| 코어 컬럼 승격 | 5.3 항목 2 | 4.3 |
| `blocks.data`, `receipts.data`의 내장 배열 제거 | 같음 | 4.4 |
| JSON-in-`bytea`를 `jsonb`로 | 같음 | 4.5 |
| `undo_by_height` 확대 | 같음 | 4.6 |
| 범위 파티셔닝 | 같음 | 4.7 |
| Capability 확장 표와 `x/stablenet` kv 의존 제거 | 7장 Phase 3B | 4.8 |
| `pkg/query` | 5.3 항목 4 | 4.9 |
| `history`, `unbounded_queries` SQL 푸시다운 | 같음 | 4.10 |

범위 밖은 다음과 같다. 구현은 3A 이후의 별도 작업이다.

- `CapabilityRepo`의 WBFT, FD, WEMIX, CL 데이터 수집 로직. 3B는 표와 저장소 계약만 다룬다. CL 표(`cl_beacon_blocks`, `cl_blob_sidecars`)는 Phase 4다.
- `declared` v2 실표(Phase 5), `anomalies` 표(Phase 7).
- 디스크 포맷, 운영 DB 프로비저닝, 운영 마이그레이션 실행(`OPS-01`~`OPS-06` HOLD). 이 설계는 로컬 일회용 DB에서 검증하는 범위까지만 정한다.
- Read Replica 풀. 별도 `node.role: api` 프로세스로만 분리한다(설계서 5.3 항목 4).

## 3. HEAD에서 확인한 사실 (설계서 가정과 다른 점 포함)

### 3.1 마이그레이션 러너

1. `schema_version` 표는 어디에도 없다. `grep -rn schema_version`이 코드와 SQL에서 0건이다. 러너는 처음부터 `schema_migrations(version integer PRIMARY KEY, name text, applied_at timestamptz)`를 쓴다(`migrate.go:89-92`).
2. 마이그레이션 파일은 `migrations/NNNN_*.sql` 25개(0001~0025), 합 1,100줄이다. 번호는 1부터 빈틈 없이 이어져야 한다(`migrate.go:56-60`). 이 제약이 네임스페이스마다 다시 필요하다.
3. 대기 마이그레이션 전부와 기록 `INSERT`가 하나의 `pgx.BeginFunc` 트랜잭션에 들어간다(`migrate.go:85`의 `pgx.BeginFunc`). 첫머리에 `pg_advisory_xact_lock(migrateLock)`로 직렬화한다.
4. 쓰기 프로세스는 DB 버전이 빌드보다 새로우면 시작을 거부한다(`current > len(ms)`, `migrate.go:99`). 읽기 전용 프로세스는 `checkVersion`이 **정확히 같은** 버전을 요구한다(`v != want`, `migrate.go:137`). 즉 읽기 전용 프로세스는 DB 버전이 빌드와 다르면 어느 쪽이든 뜨지 못한다. 새 바이너리의 api 프로세스는 마이그레이션이 끝나기 전에 뜰 수 없다.
5. 체크섬이 없다. 이미 적용된 파일이 바뀌었는지 DB는 알지 못한다. "한 번 낸 마이그레이션은 고치지 않는다"는 규약뿐이다(`migrate.go:15-19`).

### 3.2 코어 표와 인코딩

1. `blocks`, `transactions`, `receipts`는 질의용 컬럼 몇 개와 `data bytea`를 가진다(`migrations/0001_core.sql`). `data`는 `model.Encode*`가 만든 `버전 1바이트 + RLP`다. `blockRecord.Transactions`(`codec.go:127`)와 `receiptRecord.Logs`(`codec.go:56`)가 내장 배열이다. 같은 거래가 `transactions` 표에도 있으므로 중복 저장이다.
2. 디코더는 버전 바이트가 다르면 거부한다(`codec.go:195-202`). 새 인코딩에 새 버전 바이트를 쓰면 이전 바이너리는 읽다가 오류로 멈춘다. 오래된 DB를 잘못 읽는 사고를 막는 장치이며, 이 설계는 그것을 되돌림 차단 장치로 쓴다.
3. 읽기는 모두 정적 뷰 `exec_visible_blocks`, `exec_visible_transactions`, `exec_visible_receipts`, `exec_visible_logs`를 지난다(`0014_execution.sql:197-206`). 뷰는 `SELECT b.* FROM blocks b WHERE ...`다. PostgreSQL은 뷰를 만들 때 `*`를 그때의 컬럼 목록으로 펼친다. **기반 표에 컬럼을 추가해도 뷰에는 나타나지 않는다.** 뷰를 다시 만들어야 하고, 뷰가 걸려 있으면 `ALTER COLUMN TYPE`도 막힌다.
4. `transactions`는 `hash`가 단독 PK다. `writeBlockTransactions`가 `ON CONFLICT(hash)`를 쓴다(`blocks.go:91`). `receipts`는 `tx_hash`가 PK이고 `ON CONFLICT (tx_hash)`다(`TxReceiptLogRepo.SetReceipt`, `tx_receipts.go:34`). `logs`의 PK는 `(block_number, tx_index, log_index)`다.
5. `transactions`, `receipts`, `blocks`, `logs`, `address_transactions`, `erc20_transfers`, `erc721_transfers`, `balance_history`는 이미 `undo_by_height` 표다(`0012_undo_by_height.sql`). 나머지 가변 표는 `undo_record` 트리거로 `undo_log`에 JSON을 쌓는다.
6. JSON을 `bytea`에 담은 표는 `user_operations`, `bundler_stats` 등 `0003`의 표, `dex_*`(`0008`), `agg_*`(`0010`), `records`(`0011`), `exec_call_frames`(`0018`)다. 런타임에 `convert_from(data,'UTF8')::jsonb`를 쓰는 곳은 `exec_call_range.go:139` 한 곳이다.
7. `exec_call_frames`는 `row_digest`(32바이트)와 `data`(1~262,144바이트 CHECK)를 가진다(`0018_execution_calls.sql:19-20`). `row_digest`가 `data`의 정확한 바이트에 묶여 있다면 `jsonb`로 바꾸는 순간 바이트가 달라진다. 실행 증거 표(`exec_*`, `state_*`)는 이 전환의 대상에서 뺀다(4.5).

### 3.3 스토어와 풀

1. 풀은 하나이고 `MaxConns`는 호출부가 정한다. 실행 쓰기 경로는 `MaxConns != 4`면 거부한다(`exec_parts.go:24` 등 6곳).
2. `ReserveQueryReader`(`query_reader.go:24-51`)가 API용 연결 하나를 고정한다. `statement_timeout`을 쓰는 코드는 HEAD에 없다(`grep -rn statement_timeout`이 0건).
3. 실행 모드는 `Pool4Coordinator.executionMode`(`store.go:81`, `exec_read.go`)가 `exec_control` 행 유무로 정한다. 이 모드에서 `Pool4Coordinator.BeginBlock`은 `ErrInvalidData`를 돌려준다(`store.go:311-317`). `Store`는 `Pool4Coordinator`와 저장소 타입들(`BlockRepo`, `TxReceiptLogRepo`, `AddressRepo`, `ExecutionRepo` 등)을 묶는 퍼사드다(V2-P3A).

### 3.4 체인 패키지와 history

1. `x/stablenet/consensus`(`store.go:23`), `x/stablenet/feedelegation`(`meta.go:65`), `x/stablenet/systemcontracts`(`store.go:22`)가 `port.KV`로 저장한다. 키 접두사는 `/data/feedelegation/`, `/index/feedelegation/payer/`(`meta.go:20-21`), `/data/wbft/*`, `/index/wbft/signers/*`(`consensus/keys.go:13-18`), `/meta/wbft/`(`consensus/store.go:319`의 주석)다. 시스템 컨트랙트의 키는 확인하지 않았다. PostgreSQL에서는 `kv` 표(`0001_core.sql`)에 들어간다.
2. `pkg/storage/pebble`의 골든 키스페이스(`pkg/app/testdata/golden/keyspace-stablenet.txt`)가 이 키들을 고정한다. Pebble 쪽 키는 바꾸지 않는다.
3. `internal/storage/history/history.go`가 `GasStatsByBlockRange`(83), `TopMiners`(240), `TopAddressesByGasUsed`(158), `TopAddressesByTxCount`(197), `AddressStats`(471), `TokenBalances`(368)를 블록 순회로 계산한다.
4. `pkg/api/graphql/unbounded_queries.go`는 `maxUnboundedScan = 10000`(23), `maxUnboundedOffset = 10000`(17), `logIndexWindow = 10000`(27)로 Go 쪽에서 블록을 훑는다. 응답에 `scannedThrough`를 싣는다.

## 4. 기능별 설계

### 4.1 네임스페이스 마이그레이션 레지스트리

**목표.** 코어, 실행, 체인 Capability, 선언형 표가 각자 마이그레이션 목록을 갖고, 적용 기록이 체크섬을 포함한다.

**권장안(M2): 새 원장 표를 만들고 기존 `schema_migrations`는 동결한다.**

```sql
CREATE TABLE schema_ledger (
    namespace  text        NOT NULL,
    version    integer     NOT NULL,
    name       text        NOT NULL,
    checksum   bytea       NOT NULL,     -- SHA-256(마이그레이션 파일 바이트)
    applied_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (namespace, version)
);
```

업그레이드 때 `schema_migrations`의 행 25개를 `namespace='core'`로 복사한다. 체크섬은 업그레이드 시점의 내장 파일에서 계산한다. 과거에 실제로 실행된 바이트와 같은지는 증명할 수 없다. 이 사실을 문서와 로그에 "기준선 체크섬(가정)"으로 남긴다. 이후 마이그레이션부터는 실제 실행 바이트의 체크섬이다.

`schema_migrations`는 지우지 않고 갱신도 하지 않는다(코어 26번부터는 원장에만 쓴다). 이유가 둘이다.

- 이전 바이너리는 `schema_migrations`의 최댓값 25를 보고 "내 스키마 버전"이라고 판단해 열린다. expand 단계 동안 이전 바이너리로 돌아갈 수 있게 한다(6장).
- contract 단계에서 `schema_migrations`에 `version=9999` 같은 방벽 행을 넣는다. 이전 바이너리는 `current > len(ms)`로 시작을 거부한다(`migrate.go:99`). 되돌릴 수 없는 시점을 DB가 스스로 강제한다.

**대안(M1): 기존 표를 제자리에서 `ALTER`.** `namespace` 컬럼 추가, PK를 `(namespace, version)`으로 교체한다. 표가 하나라서 단순하다. 하지만 이전 바이너리의 `SELECT COALESCE(max(version),0) FROM schema_migrations`(`migrate.go:117`)가 모든 네임스페이스의 최댓값을 읽는다. 다른 네임스페이스의 버전이 25를 넘는 순간 이전 바이너리가 새 스키마로 오인한다. 되돌림 창이 닫히므로 추천하지 않는다. 사용자가 되돌림 창을 포기한다면 M1이 더 간단하다.

**러너 규칙.**

1. 네임스페이스마다 1부터 빈틈 없는 번호(기존 규칙을 유지).
2. 네임스페이스는 의존을 선언한다(`cap.*`와 `declared.*`는 `core`에 의존). 적용 순서는 위상 정렬이다.
3. 적용 중 같은 `pg_advisory_xact_lock`을 쓴다. 한 마이그레이션 파일이 한 트랜잭션이다. 지금처럼 전체를 한 트랜잭션에 넣지 않는다(5장의 이유).
4. 시작 때 모든 적용 기록의 체크섬을 내장 파일과 비교한다. 다르면 시작을 거부한다(fail-closed). 읽기 전용 프로세스는 DDL 없이 거부 오류만 낸다.
5. 원장에 있는데 이 바이너리에 등록되지 않은 네임스페이스가 있으면, 쓰기 프로세스는 거부한다. 읽기 전용 프로세스의 처리는 13장 질문 5다.
6. 모든 마이그레이션이 만든 표는 `undo_track` 또는 `undo_by_height_track`을 부른다. 기존 `TestEveryTableIsUndoTracked`(`undo_test.go:69`)가 그대로 이를 강제한다.
7. `declared.<table>` 네임스페이스는 Phase 5가 동적으로 등록한다. 3B는 등록 API만 둔다.

`SchemaVersion()`(`migrate.go:66`)의 비테스트 호출부는 `checkVersion`(`migrate.go:137`) 하나뿐이다. 테스트는 `store_test.go:44, 84`가 쓴다. 특히 `store_test.go:84`는 `schema_migrations`에 `future` 버전을 직접 넣어 "DB가 더 새롭다" 거부를 시험한다. 원장 도입 때 이 테스트를 원장 기준으로 다시 쓴다.

### 4.2 expand, backfill, contract

한 번에 바꾸지 않는다. 릴리스 세 번으로 나눈다.

| 단계 | 하는 일 | 이전 바이너리로 돌아갈 수 있는가 |
| --- | --- | --- |
| 1. expand | 새 컬럼(NULL 허용), 새 표, 새 인덱스(CONCURRENTLY), 뷰 재생성. 새 바이너리는 쓰기 때 승격 컬럼을 채운다 | 가능. 이전 바이너리는 컬럼을 채우지 않고 NULL을 남긴다 |
| 2. backfill | Go 작업이 기존 행의 승격 컬럼을 높이 구간 단위로 채운다. 진행 상황을 `schema_backfills`에 기록한다 | 가능. 단 되돌린 동안 쓴 행은 NULL이라 다음 backfill이 다시 채운다 |
| 3. contract | `NOT NULL` 제약, 내장 배열 제거(새 인코딩 버전 바이트), 옛 인덱스 삭제, 방벽 행 기록 | **불가.** 백업 복원만 |

`schema_backfills(namespace text, name text, next_height bigint, done boolean, updated_at timestamptz, PRIMARY KEY(namespace,name))`는 재개 가능한 진행 기록이다. `done`이 아니면 `pkg/query`와 새 읽기 경로는 해당 컬럼을 쓰지 않는다. 쓰려 하면 "승격 컬럼 미완" 오류로 거부한다(fail-closed).

3단계의 경계는 사용자가 정한다(13장 질문 2). 3단계를 별도 릴리스로 미룰 수 있게 설계한다.

### 4.3 코어 컬럼 승격

설계서의 컬럼을 그대로 쓴다. HEAD 컬럼과 겹치는지 확인한 결과를 함께 적는다.

| 표 | 이미 있는 컬럼(`0001_core.sql`) | 추가 컬럼 |
| --- | --- | --- |
| `blocks` | `number, hash, parent_hash, time, miner, data` | `gas_limit bigint`, `gas_used bigint`, `base_fee_per_gas numeric(78,0)`, `state_root bytea`, `tx_count int`, `blob_gas_used bigint`, `excess_blob_gas bigint`, `parent_beacon_root bytea`, `block_time timestamptz` |
| `transactions` | `hash, block_number, tx_index, block_hash, from_addr, to_addr, data` | `nonce bigint`, `value numeric(78,0)`, `gas_limit bigint`, `gas_price numeric(78,0)`, `max_fee_per_gas numeric(78,0)`, `max_priority_fee_per_gas numeric(78,0)`, `tx_type smallint`, `method_selector bytea`, `input_size int` |
| `receipts` | `tx_hash, block_number, tx_index, block_hash, status, contract_address, data` | `gas_used bigint`, `cumulative_gas_used bigint`, `effective_gas_price numeric(78,0)`, `blob_gas_used bigint`, `blob_gas_price numeric(78,0)`, `logs_count int` |

규칙은 다음과 같다.

- `bigint`는 부호 있는 64비트다. Go의 `uint64` 값은 범위를 검사한 뒤 넣는다. 현재도 `i64(v)`(`store.go`의 `int64(v)` 변환)가 검사 없이 변환한다. 승격 컬럼은 검사한다. 범위를 넘으면 쓰기를 거부하는지, NULL로 두는지는 13장 질문 7이다.
- `numeric(78,0)`은 uint256(최대 78자리)을 담는다. 기존 코드가 `value::text`와 `numeric(...)`를 쓰는 방식과 같다(`address.go`의 `numeric()` 도우미).
- `blocks.time`(bigint, 초)이 이미 있다. `block_time timestamptz`는 파생값이다. 하나가 소스, 하나가 파생이어야 한다. 소스는 `time`으로 두고 `block_time`은 생성 컬럼(`GENERATED ALWAYS AS (to_timestamp(time)) STORED`)으로 만든다. 백필이 필요 없고 불일치가 생기지 않는다. 이 선택은 13장 질문 7에 묶는다.
- `tx_count`와 `logs_count`는 자식 행 수와 어긋나면 안 된다. 쓰기 경로가 같은 트랜잭션에서 채우고, backfill 뒤 대조 쿼리로 검증한다.
- 쓰기 경로(`writeBlockRow`, `writeBlockTransactions`, `SetReceipt`)는 `model` 값에서 컬럼을 계산한다. 계산 함수는 `pkg/core/model`이 아니라 PostgreSQL 저장소 쪽에 둔다. 체인 중립 코어에 PG 컬럼 지식이 새면 안 된다.
- 체인 고유 필드(WBFT, 수수료 위임)는 코어 표에 넣지 않는다. 4.8의 확장 표다.
- `method_selector`는 입력 앞 4바이트다. 입력이 4바이트 미만이면 NULL이다.

**뷰.** `exec_visible_*` 네 뷰를 `CREATE OR REPLACE VIEW`로 다시 만든다. 이 명령은 컬럼을 끝에만 추가할 수 있다. 컬럼 순서를 바꾸지 않는다. 뷰 재생성은 expand 단계의 마지막 문장이다. 새 읽기 코드는 컬럼 이름을 명시한다(`SELECT *` 금지).

### 4.4 내장 배열 제거

**변경.** `blocks.data`에서 `Transactions`를, `receipts.data`에서 `Logs`를 뺀다.

- `model`에는 헤더 전용 인코딩이 없다. Pebble은 지금처럼 `EncodeBlock`(전체)를 쓴다. PostgreSQL 쪽은 새 함수(예: `EncodeBlockHeader`, `DecodeBlockHeader`)가 필요하다. 새 버전 바이트 2를 쓴다. 이전 바이너리는 `ErrEncodingVersion`으로 읽기를 거부한다(3.2의 2번).
- 읽기 경로가 바뀐다. `GetBlock(height)`는 헤더 행과 `transactions`(블록 번호로 `tx_index` 순서)를 읽어 `model.Block`을 조립한다. `GetBlocks(start,end)`는 범위 쿼리 3개(블록, 거래, 필요하면 영수증)다. N+1이 생기면 3A의 목표와 어긋나므로 쿼리 수 테스트를 둔다.
- 영수증은 `logs` 표에서 `(block_number, tx_index)`로 조립한다. `logs` 표의 컬럼으로 `model.Log`를 완전히 복원할 수 있는지가 전제다. `Removed`, 토픽 4개 초과 여부, 확장(`Ext`) 필드가 `logs` 컬럼에 다 있는지 구현 착수 때 필드 단위로 대조한다. 못 담는 필드가 있으면 이 항목은 `logs`에 컬럼을 더하거나, 해당 영수증 필드만 `data`에 남기는 방식으로 바꿔야 한다. 아직 대조하지 않았다.
- 실행 수집 모드의 `blocks`, `transactions`는 서로 다른 writer가 따로 쓴다(`blocks.go:47-48`의 주석, `writeBlockRow`와 `writeBlockTransactions`). 불변 가드가 `blocks.data=EXCLUDED.data`를 비교한다(`blocks.go:50-53`). 내장 거래 배열이 빠지면 블록 `data`의 정체성이 달라진다. 이 비교와 실행 파트 digest가 `data` 바이트에 묶여 있는지 확인해야 한다. 확인하기 전에는 실행 모드 DB에서 4.4를 켜지 않는다(13장 질문 3).

이 항목은 contract 단계(4.2의 3)에 속한다. 되돌릴 수 없다.

### 4.5 JSON-in-bytea를 jsonb로

대상은 `user_operations`, `bundler_stats`, `factory_stats`, `paymaster_stats`, `smart_accounts`, `installed_modules`, `module_stats`, `setcode_*`, `dex_*`, `agg_*`, `records`다.

- 방식은 expand 단계에서 `data_jsonb jsonb` 컬럼을 추가하고, 쓰기 경로가 둘 다 채운다. backfill이 기존 행을 `convert_from(data,'UTF8')::jsonb`로 채운다. 이 변환은 SQL만으로 된다. contract 단계에서 `data`를 삭제하고 필요하면 이름을 바꾼다.
- Go의 `json.Marshal` 출력은 유효한 UTF-8 JSON이다. `convert_from`이 실패하는 행(손상 데이터)은 backfill이 건너뛰고 기록한다. 그 수가 0이 아니면 contract로 가지 않는다.
- `jsonb`는 키 순서와 공백, 중복 키를 보존하지 않는다. `data`를 원본 그대로 `port` 타입으로 읽어 돌려주는 코드가 `jsonb`의 정규화된 출력으로 바뀌어도 결과가 같은지 `porttest`로 확인한다. `json.Unmarshal`에는 영향이 없다고 추정하지만 `big.Int`를 JSON 문자열이 아닌 숫자로 쓰는 필드가 있으면 `jsonb`의 숫자 정규화가 값을 바꿀 수 있다. 필드 목록을 구현 착수 때 대조한다. 확인하지 않았다.
- **제외.** `exec_*`, `state_*` 표는 대상이 아니다. `exec_call_frames.row_digest`처럼 정확한 바이트에 묶인 증거가 있다(3.2의 7번). 이 표들에서 `exec_call_range.go:139`의 런타임 변환은 `data`에 대한 생성 컬럼 또는 표현식 인덱스(`(convert_from(data,'UTF8')::jsonb->>'From')`)로 푼다. `data`를 건드리지 않는다.
- 정규화 컬럼(예: `user_operations.sender`)은 이미 있다(`userop.go:112`의 컬럼 목록). 이 작업에서 새 정규화 컬럼을 더하지는 않는다. `jsonb`로 바꾸는 이유는 SQL 쪽 필터와 집계를 가능하게 하는 것이다.

### 4.6 `undo_by_height` 확대

- 현재 `undo_by_height` 표는 8개다(3.2의 5번). 설계서는 "append-only 표 전면"을 요구한다. 이번 확대의 후보는 `internal_transactions`를 제외한 삽입 전용 표다. `internal_transactions`는 `SaveInternalTransactions`가 다른 블록의 거래 행을 지울 수 있어 제외한다(`postgres-undo-design.md` 3장 A, `address.go:138`). 새 확장 표(4.8)는 처음부터 `undo_by_height_track`을 쓴다.
- 기존 표를 옮기는 방식은 `0012`와 같다. `undo_by_height_track(t)`가 컬럼과 인덱스를 추가하고 트리거를 바꾼다. 이미 있는 행의 `undo_height`는 NULL이다. 128블록 창 안의 옛 행은 `undo_log`가 되돌린다(`0012_undo_by_height.sql` 머리말).
- 이 변환은 128블록 창이 지난 뒤에 비로소 완전해진다. 확대를 적용한 직후의 128블록은 두 방식을 함께 쓴다. `TestRollbackRestoresEveryTable`에 "확대 직후 롤백" 변형을 추가한다.
- 대상 표를 정하려면 표마다 "다른 블록의 행을 갱신하거나 지우는가"를 코드로 확인해야 한다. 이 확인은 하지 않았다. 13장 질문 6에서 대상 목록을 받는다.

### 4.7 범위 파티셔닝

설계서는 대용량 표에 `PARTITION BY RANGE(height)`와 `BRIN(block_time)`을 표준화하라고 한다. HEAD의 키 구조가 표마다 달라 일괄 적용이 안 된다.

| 표 | PK(`0001`, `0012`) | 파티션 키를 PK에 포함 | 비고 |
| --- | --- | --- | --- |
| `blocks` | `number` | 예 | 가능. 행 수가 적어 이득이 작다 |
| `logs` | `(block_number, tx_index, log_index)` | 예 | 가능. 가장 큰 표 중 하나 |
| `transactions` | `hash` | 아니오 | `ON CONFLICT(hash)`(`blocks.go:91`)와 `hash` 단독 조회(`TxReceiptLogRepo.GetTransaction`, `tx_receipts.go:44`)가 깨진다 |
| `receipts` | `tx_hash` | 아니오 | 같음(`tx_receipts.go:34`) |
| `balance_history`, `erc20_transfers`, `address_transactions` | 확인 필요 | 확인 필요 | `address_transactions`는 `id bigserial` PK다(`0001_core.sql`) |

PostgreSQL은 파티션 표의 유니크 제약이 파티션 키를 포함해야 한다. `transactions`를 `block_number`로 파티션하려면 PK를 `(hash, block_number)`로 바꿔야 한다. 그러면 전역 유일성이 사라진다. 리오그 후 같은 해시가 다른 높이에 다시 들어올 때, 옛 높이 행은 `undo_by_height`가 먼저 지우므로 중복이 생기지 않는다고 추정한다. 하지만 `hash` 단독 조회(영수증 조회, `GetTransaction`)는 모든 파티션의 인덱스를 훑게 된다. 해시를 높이로 바꾸는 별도 표(`tx_locator`)가 필요하다.

추천은 `logs`부터 단계적으로 하는 것이다. `transactions`와 `receipts`는 파티셔닝하지 않거나 `tx_locator` 설계를 별도 합의한 뒤 한다. 판단 근거가 되는 데이터 크기와 쿼리 패턴은 `PERF-01`이 풀리기 전에는 측정하지 못한다. 그래서 이 결정은 13장 질문 4로 올린다.

기존 표를 파티션 표로 바꾸는 방법은 `ALTER`로 안 된다. 새 파티션 표를 만들고 행을 옮기고 이름을 바꾼다. 이 과정은 대용량에서 가장 오래 걸리는 단계다(7장). 그 사이 쓰기를 막아야 하는지는 마이그레이션 방식에 달렸다.

- 트리거: 파티션 표의 행 단위 `BEFORE` 트리거(`undo_height_guard`)가 지원되는 PostgreSQL 최소 버전은 확인하지 않았다. 운영 초안과 테스트 이미지는 16이다(`scripts/test-postgres.sh`의 `postgres:16-alpine`). 지원 최소 버전을 문서로 못 박는다(13장 질문 8).
- 뷰: `exec_visible_*` 뷰는 새 표를 가리키도록 다시 만든다(4.3).
- 파티션 생성: 높이 구간이 계속 늘어난다. 새 파티션을 누가 언제 만드는지(수집 프로세스의 첫 쓰기 때 미리 만들기, 또는 기본 파티션)를 정해야 한다. 쓰기 경로에서 DDL을 하면 안 된다. 그래서 선행 생성 작업이 필요하다. 이것은 새 운영 책임이다.
- `BRIN(block_time)`: 높이에 따라 시간이 단조 증가하는 표에서만 효과가 있다. `logs`에는 `block_time` 컬럼이 없다(4.3은 `blocks`에만 추가).

### 4.8 Capability 확장 표와 `x/stablenet` kv 의존 제거

설계서의 ER 그림이 `block_wbft`, `block_wemix`, `tx_fee_delegation`, `cl_*`를 든다. 3B는 StableNet이 지금 `kv`에 담는 것(수수료 위임 메타, WBFT 통계, 시스템 컨트랙트 이벤트)을 표로 옮기는 데 집중한다.

**원칙.**

1. 표는 `cap.<name>` 네임스페이스의 마이그레이션이 만든다. 코어는 이 표들을 모른다.
2. 확장 표는 코어 표를 가리키는 외래키 없이 `block_number`, `tx_hash`를 값으로 가진다. 외래키는 리오그 롤백과 배치 쓰기 순서를 복잡하게 하고, 실행 모드의 독립 writer와 맞지 않는다. 조인은 질의 엔진이 한다. 설계서의 ER 그림은 `FK`를 말하지만 HEAD의 기존 표(`dex_*` 등)도 외래키를 쓰지 않는다. 13장 질문 9에서 확인한다.
3. 새 표는 처음부터 `undo_by_height_track`을 쓴다.
4. 체인 패키지는 `port.KV` 대신 새 포트(예: `port.FeeDelegationStore`, `port.WBFTStore`)에 의존한다. Pebble 구현은 기존 `kv` 키를 그대로 쓰는 어댑터다. PostgreSQL 구현은 확장 표를 쓴다. 두 구현이 같은 포트 계약 테스트를 통과해야 한다(`porttest`에 새 계약을 추가).
5. Pebble의 키스페이스와 골든 파일은 바뀌지 않는다.

**이전.** 기존 DB의 `kv` 접두사를 확장 표로 옮기는 backfill이 필요하다. 이 backfill은 키 문자열을 파싱한다. 키 형식은 `x/stablenet/consensus/keys.go`와 `x/stablenet/feedelegation/meta.go`가 정한다. 파싱 불가한 키는 건너뛰고 기록하며, 0이 아니면 contract로 가지 않는다. contract 단계에서 옛 `kv` 행을 지우는지 남기는지는 13장 질문 10이다.

**멀티체인.** 확장 표의 네임스페이스는 체인별 스키마(`<schema>_<id>`)마다 따로 적용된다. 한 바이너리가 여러 체인을 서비스해도 표는 스키마별로 존재한다. `INV-7`에 따라 코어 코드가 특정 체인 표를 import하지 않는다. 확장 표 접근은 `x/<chain>` 안의 저장소만 한다.

### 4.9 `pkg/query`

설계서의 구조를 따른다. 구현 순서를 3단계로 쪼갠다.

1. **`SchemaCatalog`.** 코어와 활성 Capability가 `EntityDef`(허용 표, 컬럼과 타입, 허용 인덱스, `JoinEdge` 방향과 조건, 최대 행 수, 기본 정렬)를 등록한다. 등록은 `init()`이 아니라 조립 시점에 인스턴스로 한다(전역 가변 상태 금지). 활성 Capability는 프로필이 정한다.
2. **`QuerySpec`.** 호출자는 SQL 문자열이 아니라 AST(`Root`, `Select[]`, `Joins[]`, `Filters[]`, `OrderBy`, `Cursor`, `Limit`, `MaxCost`)를 낸다. 값은 모두 바인딩 인자다.
3. **`SQLCompiler`.** 카탈로그 검증, 허용된 조인 에지만 컴파일, 깊이 3 제한, 식별자는 `pgx.Identifier.Sanitize()`, 값은 `$1..$N`, 키셋 커서, 실행 모드 가시성(9장), `statement_timeout`.

**연결 사용.** 새 풀을 만들지 않는다. 짧은 단일 쿼리는 `ReserveQueryReader`의 고정 연결에서 실행한다. 설계서는 `all` 모드의 분석 쿼리에 `statement_timeout <= 2s`, `LIMIT <= 200`, 동시성 1을 요구한다. 고정 연결 하나가 이미 동시성 1이다(`reservedQueryReader.gate`, `query_reader.go`의 `gate chan struct{}` 크기 1). `SET LOCAL statement_timeout`은 트랜잭션 안에서만 의미가 있으므로, 고정 연결에서 읽기 전용 트랜잭션을 열 수 있는지 확인해야 한다. `ReadSnapshot`은 이미 `RepeatableRead, ReadOnly` 트랜잭션을 연다(`exec_read.go`). 같은 방식을 쓸 수 있다고 보지만 쿼리 리더 경로에서 확인하지 않았다.

**정적 SQLi 가드.** `pkg/query/sql_static_security_test.go`가 AST로 `pkg/query`에서 `fmt.Sprintf`, 문자열 `+`로 SQL을 만드는 곳을 찾는다. 식별자는 `Sanitize()` 결과만 허용한다. 기존 `sql_security_test.go`(`pkg/storage/postgres`)와 같은 방식의 확장이다.

**호출자.** GraphQL, JSON-RPC, REST, MCP, Anomaly가 이 엔진을 부른다. 3B는 엔진과 한두 개의 내부 소비자(`history`, `unbounded_queries`)까지다. 외부 API 변경은 Phase 6이다.

**Pebble.** `pkg/query`는 PostgreSQL 전용이다. Pebble에서 이 엔진을 켜는 설정은 시작 때 거부한다(8장).

### 4.10 `history`와 `unbounded_queries` 푸시다운

- `history`의 여섯 함수를 PostgreSQL 집계 SQL로 대체한다. Pebble 백엔드는 기존 `history`를 그대로 쓴다. `internal/storage/history`는 두 구현이 공유하는 코드다(`CLAUDE.md`의 Storage 항목). 푸시다운은 `port` 구현(`AddressRepo.GetGasStatsByBlockRange` 등, `historical.go`)에서 한다. `history` 패키지 자체는 건드리지 않는다.
- 결과가 같아야 한다. `TestPostgresMatchesPebble`이 이 포트들도 비교한다(`dumpPorts`). 푸시다운 뒤에도 같은 기댓값이다. 단 집계에서 동률 처리 순서와 `big.Int` 반올림이 Go 구현과 같은지 확인해야 한다. `TopMiners` 등에서 동률 키의 정렬이 결정적이어야 한다(Go 구현의 정렬 규칙을 SQL `ORDER BY`에 그대로 옮긴다).
- `unbounded_queries.go`는 PostgreSQL일 때만 `QueryEngine` 경로를 쓴다. `scannedThrough`, 10,000블록 제한 응답 계약(`CLAUDE.md`의 Pagination)은 유지한다. 구현이 달라도 응답이 같아야 한다. 계약이 바뀌는 것은 Phase 6이다.

## 5. 기존 DB 업그레이드 경로

데이터가 쌓인 DB(마이그레이션 25까지, 블록 N개)를 새 빌드로 올리는 순서다. 한 단계씩 다른 릴리스에서 진행할 수 있다.

| 순서 | 단계 | 실행 주체 | 잠금과 영향 | 실패 시 |
| --- | --- | --- | --- | --- |
| 0 | 백업. 일회용이 아닌 DB는 업그레이드 전 `pg_basebackup` 또는 논리 백업을 받는다 | 운영자 | 없음 | 중단 |
| 1 | 수집(ingest) 프로세스 중지. 읽기 전용 api 프로세스는 이전 바이너리로 계속 서비스 | 운영자 | 수집 중단 | 시작 전이므로 영향 없음 |
| 2 | 새 바이너리를 쓰기 모드로 시작. 원장 표 생성, `schema_migrations` 25행을 `core`로 복사(체크섬 계산), 모든 체크섬 비교 | 러너 | 짧은 DDL | 트랜잭션 롤백. 이전 바이너리로 재시작 가능 |
| 3 | expand 마이그레이션. 새 컬럼, 새 표, 인덱스(CONCURRENTLY), 뷰 재생성. 파일 하나가 트랜잭션 하나, CONCURRENTLY는 트랜잭션 밖 | 러너 | 인덱스 생성 중 쓰기는 계속된다. `ALTER TABLE ... ADD COLUMN`은 짧은 `ACCESS EXCLUSIVE` | 실패 파일 이전까지 적용됨. 재시작하면 이어서 |
| 4 | 수집 재개. 새 쓰기는 승격 컬럼을 채운다 | 새 바이너리 | 쓰기 비용이 늘어난다 | |
| 5 | backfill 작업. 높이 구간 단위로 승격 컬럼을 채운다 | 새 바이너리의 백그라운드 | 행 갱신으로 WAL, 블로트, 인덱스 갱신 | 재개 가능. `schema_backfills.next_height` |
| 6 | 검증. 승격 컬럼 대 `data` 디코딩 결과 대조, `tx_count` 대 행 수, JSON 변환 실패 0 | 검증 도구 | 읽기만 | 불일치면 contract 금지 |
| 7 | api 프로세스를 새 바이너리로 교체 | 운영자 | | |
| 8 | contract. 사용자 승인 뒤. `NOT NULL`, 새 인코딩 전환, 옛 컬럼과 인덱스 삭제, 방벽 행 | 러너 | `SET NOT NULL`은 전체 스캔 | 이후 되돌림은 백업 복원 |

3단계 이전의 모든 단계는 같은 DB를 이전 바이너리로 다시 열 수 있어야 한다(6장). 이를 `TestExpandStageOldBinaryCompatible`이 증명한다(11장).

읽기 전용 api 프로세스는 `checkVersion`이 정확한 일치를 요구하므로(3.1의 4번) 2~3단계 사이에는 이전 바이너리 api가 새 DB를 열지 못할 수 있다. 새 `checkVersion`은 `schema_migrations`가 아니라 원장을 보되, 이전 바이너리는 여전히 `schema_migrations`를 본다. expand 단계 동안 `schema_migrations`의 최댓값이 25로 남으므로 이전 api는 계속 열린다. 이것이 M2를 추천하는 두 번째 이유다.

멀티체인은 체인별 스키마마다 이 순서를 따로 밟는다. 네 체인을 한 PostgreSQL에 두는 운영 초안(`docs/OPERATIONS_DRAFT.md`)에서는 체인 하나씩 올릴 수 있어야 한다. 한 체인의 backfill이 다른 체인의 `pool4`를 쓰지 않는다. 풀이 체인별이기 때문이다.

## 6. 롤백

| 시점 | 방법 | 데이터 손실 | 조건 |
| --- | --- | --- | --- |
| 2단계 실패 | 트랜잭션이 롤백된다. 이전 바이너리로 재시작 | 없음 | |
| 3~6단계(expand와 backfill) | 새 바이너리를 중지하고 이전 바이너리로 재시작 | 없음. 단 되돌린 동안 쓴 행은 승격 컬럼이 NULL이라 다음 backfill이 채운다 | `schema_migrations` 최댓값이 25로 남고, 새 컬럼이 NULL 허용이며, 이전 SQL이 새 표를 건드리지 않아야 한다 |
| 3~6단계 중 새 표만 지우고 싶을 때 | 확장 표를 `DROP`하는 down 스크립트를 따로 둔다. 자동 down은 만들지 않는다 | 확장 표의 데이터는 `kv`에 아직 남아 있으므로 없음 | 4.8의 contract 전 |
| 8단계(contract) 이후 | 업그레이드 전 백업으로 복원하고 이후 수집은 다시 한다(RPC 재수집) | 백업 이후의 수집분. 재수집으로 복구 | 백업이 있어야 한다 |

contract 단계는 자동으로 실행하지 않는다. 사용자가 명시 플래그(예: `--schema-contract`)로 허용해야 한다. 이 플래그의 이름과 형태는 13장 질문 2다.

이전 바이너리로의 복귀를 `TestExpandStageOldBinaryCompatible`이 검증한다. 방법은 새 마이그레이션 적용 후 이전 커밋의 테스트 바이너리로 같은 스키마를 열어 `porttest.Run`의 쓰기·읽기 계약을 돌리는 것이다. 이전 커밋의 코드를 어떻게 테스트에 끌어오는지(별도 모듈 vendoring, 또는 고정 SQL 시나리오 재생)는 구현 착수 때 정한다. 지금 정하지 못한 열린 설계다.

## 7. 예상 소요 시간 요인

숫자는 쓰지 않는다. `PERF-01`이 HOLD라 측정하지 않았다. 아래 요인이 시간을 정한다. 운영 DB에 적용하기 전에 같은 크기의 사본에서 먼저 재 보아야 한다는 뜻이다. 그 측정 자체가 `PERF-01` 범위라서 사용자 승인이 필요하다.

| 요인 | 무엇이 시간을 키우는가 |
| --- | --- |
| 행 수 | backfill은 `blocks`, `transactions`, `receipts` 행 수에 비례한다. 행마다 `data`를 Go로 디코딩하고 `UPDATE`한다 |
| `UPDATE`의 WAL과 블로트 | PostgreSQL의 `UPDATE`는 새 행 버전을 쓴다. 표 전체를 한 번 다시 쓰는 것과 같다. 디스크, WAL 보관, autovacuum 부하가 커진다 |
| 인덱스 수 | 승격 컬럼에 인덱스를 거는 시간과, 이후 모든 갱신이 인덱스를 함께 갱신하는 비용 |
| `data` 크기 | `receipts.data`는 로그를 내장해 크다. 디코딩과 TOAST 읽기 비용 |
| backfill 구간 크기와 쉬는 시간 | 한 번에 많이 하면 빠르지만 수집과 API가 풀을 놓고 다툰다. `pool4`는 늘리지 못한다(INV-1) |
| `pool4` 공유 | backfill은 같은 풀의 일반 연결을 쓴다. 수집과 API 예약 1을 굶기지 않게 동시 1개로 제한한다 |
| 파티션 전환 | 새 표 생성, 행 이동, 이름 교체. 행 이동은 표 전체 복사다. 이동 중 쓰기를 막으면 그만큼 수집이 멈춘다 |
| `SET NOT NULL` | 전체 스캔(4.2의 3단계). 검증 제약을 먼저 `NOT VALID`로 걸고 `VALIDATE`하면 잠금을 줄일 수 있다 |
| kv 이전 | `kv` 접두사 스캔과 키 파싱. Pebble 골든 키스페이스 크기에 비례한다 |
| 체인 수 | 체인별 스키마마다 따로, 하나씩 |

가장 큰 불확실성은 backfill과 파티션 전환이다. 둘 다 표 크기에 선형이고, 수집이 계속되는 동안 풀 4개를 나눠 써야 한다. 그래서 이 설계는 backfill을 백그라운드 재개형으로 만들고 수집을 멈추지 않는 것을 기본으로 한다.

## 8. Pebble 호환

Pebble은 폐기하지 않는다(설계서 5.3 항목 5). 이 설계의 어느 것도 Pebble 키스페이스, `porttest.Run`의 Pebble 실행, `keyspace*.txt` 골든을 바꾸지 않는다.

- 공통 포트(`pkg/core/port`)는 Pebble과 PostgreSQL이 모두 구현한다. 4.8의 새 포트는 두 구현을 둔다.
- 관계형 전용 기능은 PostgreSQL만 지원한다. 목록은 `pkg/query`, Capability 표 사이의 교차 조인, `declared` v2(Phase 5), 읽기 전용 `node.role: api`, MCP와 AI 분석 플레인(Phase 7)이다.
- Pebble에서 이 기능을 켜면 시작 때 설정 오류로 거부한다. 기존 패턴은 `pkg/app/store.go:47-49`다(읽기 전용인데 PostgreSQL이 아니면 오류). 같은 위치에서 `features`와 `api` 설정을 검사해 거부한다. 거부 메시지는 어느 기능이 왜 PostgreSQL을 요구하는지 쓴다.
- 요청 시점이 아니라 시작 때 거부한다. 요청마다 실패하는 것보다 설정 오류가 빨리 드러난다.
- `history`와 `unbounded_queries`는 Pebble에서 기존 경로를 유지한다(4.10). 응답 계약이 두 백엔드에서 같다.
- `TestPostgresMatchesPebble`은 공통 포트 범위에서 계속 통과해야 한다. 관계형 전용 쿼리는 이 비교에 넣지 않는다.

## 9. 실행 모드 `visible_height`와의 관계

`visible_height`는 `exec_control` 행이 있는 DB에만 있다(`0014_execution.sql:12`). 일반 RPC 수집 모드의 가시성 경계는 블록 트랜잭션 `COMMIT`이다. 따라서 `pkg/query`는 일반 모드에서 가시성 조건을 넣지 않는다.

실행 모드에서의 규칙은 이렇다.

1. 코어 4개 표는 이미 정적 뷰가 막는다(`exec_visible_*`). `pkg/query`는 코어 표를 뷰 이름으로 읽는다. 조건을 이중으로 넣지 않는다.
2. 뷰가 없는 파생 표(`address_transactions`, `erc20_transfers`, `tx_fee_delegation`, `block_wbft`, `declared_*`)는 선택지가 둘이다. (가) 표마다 `exec_visible_<table>` 뷰를 만든다. (나) `SQLCompiler`가 `WHERE height <= $N`을 붙인다. `$N`은 읽기 스냅샷 안에서 `exec_control.visible_height`를 읽은 값이다. 뷰 쪽이 정적이라 우회하기 어렵지만 표마다 뷰를 유지해야 한다. 컴파일러 쪽은 유연하지만 조건을 빠뜨리면 미공개 행이 샌다. 추천은 (가)이고, (나)는 뷰가 없는 표에 대한 방어선으로 함께 쓴다. 13장 질문 11이다.
3. 스냅샷 안에서 `visible_height`를 한 번 읽고 같은 값을 모든 조건에 쓴다. `ReadSnapshot`이 이미 `RepeatableRead, ReadOnly` 트랜잭션을 연다(`exec_read.go`). 같은 경로를 쓴다.
4. 롤백 중(`Rewinding`)에는 읽기를 막는다(`executionStatePoint`, `exec_visible_state.go:11-26`). `pkg/query`도 같은 검사를 거친다.
5. 일반 모드에서는 `exec_control` 행이 없어 `visible_height` 조회가 필요 없다. `Pool4Coordinator.executionMode`(atomic) 값으로 분기한다. 모드는 시작 때 정해지고 중간에 켜지지 않는다(`exec_read.go`의 주석 "never hot-enabled").
6. `exec_*`, `state_*` 증거 표는 `pkg/query`의 카탈로그에 넣지 않는다. 이 표들은 기존 `ExecutionRepo` 읽기 API로만 읽는다.

## 10. 불변 계약 보존

| 계약 | 3B의 위험 | 지키는 방법 |
| --- | --- | --- |
| INV-1 pool4, part2, API 예약 1, 7 writers | backfill, 분석 쿼리, 새 `LISTEN`이 풀을 소모 | 새 풀 없음. backfill은 일반 연결 동시 1개. 분석 쿼리는 예약 연결의 동시성 1. `TestPool4NonStarvationUnderQueryEngine`(검증서 4.3)을 3B에서 만든다. 50개 동시 요청과 7-writer 실행이 교착 없이 끝나야 한다 |
| INV-2 RPC5 | 없음. 이 작업은 RPC를 부르지 않는다 | `pkg/query`에서 RPC 호출 0건을 AST로 확인 |
| INV-3 EVM 2회 | 없음 | |
| INV-4 fresh → fence → COMMIT → ACK | 4.4가 실행 모드의 `blocks.data` 비교에 영향 | 4.4는 실행 모드 DB에서 켜지 않는다. 13장 질문 3 |
| INV-5 BeginBlock 단일 호출자, 128블록 undo | 4.6의 undo 방식 전환 | `TestEveryTableIsUndoTracked`, `TestRollbackRestoresEveryTable` 확대 변형 |
| INV-6 바인딩 SQL, 인용 식별자 | 새 SQL 컴파일러가 가장 큰 위험 | SEC-09(검증서 5장). `sql_static_security_test.go` |
| INV-7 체인 중립 코어 | 확장 표 접근 코드가 코어로 샌다 | `coupling_test.go`, `chain_identifiers_test.go`. 확장 표 저장소는 `x/<chain>` 안에 둔다 |
| INV-8 HOLD | 운영 DB 적용, 성능 측정 | 이 설계는 로컬 일회용 DB 검증까지만 요구한다 |

## 11. 검증 계획

[검증서 3장 3B 행, 4.3, 5장 SEC-09](../../../../analysis/refactoring-v2-verification.md)를 구체화한다. 성능 수치는 게이트가 아니다.

| 테스트 | 증명하는 것 | RED |
| --- | --- | --- |
| `TestLedgerUpgradeFromSchemaMigrations` | 25행짜리 `schema_migrations` DB가 원장으로 이관된다. 행 수, 이름, 순서가 같다. 두 번째 열기는 변경 0 | 원장 없음 |
| `TestLedgerChecksumDriftRefusesStart` | 적용된 파일 바이트가 다르면 시작을 거부한다. 읽기 전용은 DDL 없이 거부한다 | 비교 없음 |
| `TestLedgerNamespaceOrderAndGaps` | 네임스페이스별 연속 번호, 의존 순서, 빈틈 거부 | |
| `TestExpandStageOldBinaryCompatible` | expand 뒤에도 이전 빌드가 같은 DB를 열고 쓰기·읽기 계약을 통과한다 | |
| `TestBackfillResumable` | backfill을 중간에 끊고 재개해도 결과가 같다. 같은 높이를 두 번 처리해도 멱등이다 | |
| `TestPromotedColumnsMatchData` | 승격 컬럼이 `data` 디코딩 결과와 같다. `tx_count`, `logs_count`도 맞다 | NULL |
| `TestViewsExposePromotedColumns` | 뷰 재생성 뒤 새 컬럼이 보인다 | 뷰에 컬럼 없음(3.2의 3번) |
| `TestEmbeddedArraysRemovedRoundTrip` | 새 인코딩의 `GetBlock`, `GetBlocks`, `GetReceipt*`가 `porttest`와 `TestPostgresMatchesPebble`을 통과한다. `GetBlocks(0..99)`의 쿼리 수가 상수다 | 해당 없음 |
| `TestJSONBBackfillZeroFailures` | JSON 변환 실패 행 0, `porttest`의 AA, Dex, Aggregates, Records 계약 통과 | |
| `TestUndoByHeightExpansion` | 확대 직후 128블록 롤백이 모든 표를 복원한다 | |
| `TestEveryTableIsUndoTracked` | 새 표가 모두 추적된다(기존 테스트) | |
| `TestCapabilityStoreContract` | `porttest`의 새 계약을 Pebble(kv 어댑터)과 PostgreSQL(확장 표)이 모두 통과한다 | |
| `TestKVBackfillToCapabilityTables` | 골든 키스페이스 샘플을 PostgreSQL `kv`에 넣고 이전 후 표 내용이 포트 읽기와 같다 | |
| `TestQueryCompilerRejectsInjection` | SEC-09 (a): `"; DROP TABLE blocks;--`, 허용되지 않은 컬럼, 깊이 5 순환 조인을 카탈로그가 거부 | 엔진 없음 |
| `TestQueryStaticSecurity` | SEC-09 (b): 문자열 결합 SQL을 넣은 픽스처에서 AST 스캐너가 실패 | |
| `TestQueryJoinRoundTrips` | 검증서 4.3의 5개 조인이 각각 SQL 1회 | 해당 없음 |
| `TestQueryVisibleHeightExecutionOnly` | 실행 모드에서 `visible_height` 위 행이 안 보이고, 일반 모드에서는 조건이 없다 | |
| `TestQueryUnavailableOnPebbleFailsAtStartup` | Pebble에서 관계형 전용 기능을 켜면 시작이 거부된다 | |
| `TestPool4NonStarvationUnderQueryEngine` | `MaxConns=4`에서 7-writer 실행과 동시 50개 쿼리가 교착 없이 끝난다 | |
| `TestHistoryPushdownMatchesGoImplementation` | 푸시다운 결과가 Go 구현과 같다(동률 포함) | |

실행 명령은 검증서와 같다.

```bash
./scripts/test-postgres.sh                  # 전체
make test-ci-postgres-short
go test -race ./pkg/query/... ./pkg/storage/postgres/...
```

## 12. 하위 작업 분할 (제안)

13장이 닫힌 뒤 PR로 나눈다. 번호는 순서다.

| ID | 내용 | 단계 | 비고 |
| --- | --- | --- | --- |
| P3B-0 | 3A 완료 확인(DONE). 열린 설계 3건(6장의 구버전 바이너리 테스트, 4.4의 로그 필드 대조, 4.5의 숫자 필드 대조)을 스파이크로 닫는다 | 설계 | 코드는 버린다 |
| P3B-1 | 원장과 체크섬, 네임스페이스 러너, 읽기 전용 검사 | expand | 기존 25개 이관 |
| P3B-2 | 마이그레이션 트랜잭션 분리(CONCURRENTLY 지원), `schema_backfills`와 백필 러너 | expand | |
| P3B-3 | 코어 컬럼 expand + 뷰 재생성 + 쓰기 경로 채우기 | expand | 3A의 저장소 분해 위에서 `BlockRepo`, `TxReceiptLogRepo`만 고친다 |
| P3B-4 | 코어 컬럼 backfill과 검증 도구 | backfill | |
| P3B-5 | JSON-in-bytea 컬럼과 backfill | expand, backfill | 실행 증거 표 제외 |
| P3B-6 | `undo_by_height` 확대 | expand | 대상은 13장 질문 6 |
| P3B-7 | Capability 포트 계약과 Pebble 어댑터, 확장 표(StableNet), kv backfill | expand, backfill | 포트가 먼저. `x/stablenet`의 kv 의존을 포트로 바꾼다 |
| P3B-8 | `pkg/query` 카탈로그, AST, 컴파일러, 정적 가드 | 신규 | 소비자 없이 단독 |
| P3B-9 | `pkg/query` 실행(예약 연결, 타임아웃, 실행 모드 가시성) + `TestPool4NonStarvationUnderQueryEngine` | 신규 | |
| P3B-10 | `history`, `unbounded_queries` 푸시다운 | 신규 | |
| P3B-11 | 시작 때 Pebble 거부 | 신규 | |
| P3B-12 | 파티셔닝(`logs`부터) | 별도 승인 | 13장 질문 4 |
| P3B-13 | contract 단계: 내장 배열 제거, NOT NULL, 옛 컬럼 삭제, 방벽 행 | contract | 명시 승인 후 별도 릴리스 |

P3B-1~11은 expand와 backfill만이다. 이전 바이너리로 돌아갈 수 있다. P3B-12, 13이 되돌릴 수 없다.

## 13. 사용자에게 받을 결정

주제 하나씩 대화로 받는 것을 원칙으로 한다. 아래는 목록이다. 각 항목의 추천은 이 문서의 해당 절에 있다.

1. **원장 방식.** 새 `schema_ledger`를 두고 `schema_migrations`를 동결하는 방식(M2, 추천)과 제자리 `ALTER`(M1). M2는 이전 바이너리 복귀를 지키고 contract 방벽을 만든다. M1은 단순하지만 복귀 창이 닫힌다(4.1).
2. **contract 단계.** 같은 릴리스에서 자동으로 하는지, 별도 릴리스에서 명시 플래그로만 하는지(추천). 플래그 이름과 형태도 정한다(4.2, 6장).
3. **실행 모드 DB의 4.4.** `blocks.data`의 내장 거래 배열 제거를 실행 모드 DB에서 허용하는지, 일반 모드 DB에만 적용하는지. 불변 가드와 digest 확인이 먼저다(4.4). 추천은 확인 전까지 일반 모드만이다.
4. **파티셔닝 범위.** `logs`만, `logs`와 `blocks`, 또는 `transactions`/`receipts`까지(`tx_locator` 필요). 추천은 `logs`만이다. 크기와 쿼리 패턴을 `PERF-01` 없이는 못 재기 때문이다(4.7).
5. **원장에 모르는 네임스페이스가 있을 때 읽기 전용 프로세스.** 거부하는지(안전), 아는 네임스페이스만 검사하고 여는지(롤링 업그레이드에 유리)(4.1).
6. **`undo_by_height` 확대 대상 표.** 표마다 "다른 블록의 행을 갱신하는가"를 코드로 확인한 뒤 목록을 받는다(4.6). 확인은 아직 하지 않았다.
7. **컬럼 값 범위 정책.** `uint64`가 `bigint` 범위를 넘으면 쓰기를 거부하는지 NULL로 두는지. `block_time`을 생성 컬럼으로 하는지(추천)(4.3).
8. **PostgreSQL 최소 지원 버전.** 파티션 표의 행 트리거와 `NOT VALID` 제약 등이 요구하는 버전을 문서로 정한다. 지금 문서화된 것은 16이다(4.7).
9. **확장 표의 외래키.** 설계서의 ER 그림은 FK를 가리키지만 기존 표는 FK가 없다. 추천은 FK 없음이다(4.8).
10. **kv 이전 뒤 옛 행.** contract 단계에서 `kv`의 옛 접두사 행을 지우는지, 남겨 두는지. 남기면 이전 바이너리로 복귀가 가능하지만 중복 저장이다(4.8).
11. **실행 모드의 파생 표 가시성.** 표마다 뷰(추천)인지 컴파일러 조건인지(9장).
12. **운영 DB 적용 전 사본 측정.** 7장의 요인을 사본에서 재는 일은 `PERF-01` 범위다. 허용하는지, 허용한다면 어떤 크기의 사본인지. 허용하지 않으면 운영 적용 전 "소요 시간 미측정"을 그대로 남긴다.

## 14. 단점과 위험

- 이 설계는 릴리스 세 번이 필요하다. 한 번에 끝내는 것보다 운영 부담이 크다. 대신 expand까지는 되돌릴 수 있다.
- 원장을 새로 두면 확인할 표가 둘이다. 이전 바이너리 복귀를 지키는 대가다.
- 승격 컬럼은 쓰기마다 계산과 저장 비용을 더한다. 읽기 쪽 이득은 `pkg/query`가 쓸 때 생긴다. 측정하지 않았으므로 크기를 말하지 않는다.
- `jsonb`는 `bytea`보다 저장 공간이 클 수 있다. 같은 이유로 측정하지 않았다.
- 파티셔닝은 가장 큰 불확실성이다. 키 제약 때문에 `transactions`와 `receipts`에는 맞지 않을 가능성이 높다.
- 4.4, 4.5의 필드 대조와 4.6의 대상 확인은 하지 않았다. 구현 전에 스파이크로 닫아야 한다. 결과에 따라 범위가 줄 수 있다.
- 정적 SQLi 가드와 카탈로그는 새 공격 표면이다. 컴파일러 버그는 곧 SQL 인젝션이다. 그래서 검증서가 SEC-09를 별도로 둔다.
