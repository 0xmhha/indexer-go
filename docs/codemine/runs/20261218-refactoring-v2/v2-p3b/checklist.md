# V2-P3B checklist (다음 차수 구현용)

이번 차수에는 구현하지 않는다. 사용자가 [plan.md 13장](plan.md#13-사용자에게-받을-결정)에 답한 뒤 시작한다. 항목 하나가 커밋 하나 크기다. PG 표시는 `scripts/test-postgres.sh`가 필요하다는 뜻이다.

## 착수 전 게이트

- [ ] 13장 질문 1~12에 사용자 결정이 기록됐다. 결정 기록 위치를 `progress.md`에 둔다.
- [x] V2-P3A가 DONE이다(저장소 분해가 먼저다). 2026-12-22에 main `9b0b1223`에서 확인했다.
- [ ] 로컬 일회용 DB만 쓴다. 운영 DB 적용과 사본 측정은 질문 12의 답이 없으면 하지 않는다.

## P3B-0 스파이크 (코드는 버린다)

- [ ] 4.4: `model.Log`의 모든 필드가 `logs` 컬럼으로 복원되는지 필드 단위로 대조한다. 못 담는 필드를 표로 남긴다.
- [ ] 4.4: 실행 모드의 `blocks.data` 불변 비교(`blocks.go:50-53`)와 실행 파트 digest가 `data` 바이트에 묶여 있는지 `execwire`와 `exec_*.go`에서 확인한다.
- [ ] 4.5: `data`에 JSON을 담는 표마다 `big.Int`, 키 순서, 중복 키 때문에 `jsonb` 왕복이 값을 바꾸는 필드가 있는지 대조한다.
- [ ] 4.6: `undo_by_height` 후보 표마다 "다른 블록의 행을 갱신하거나 지우는가"를 코드로 확인한다.
- [ ] 6장: 이전 바이너리 호환 테스트를 어떻게 구성할지 정한다.
- [ ] 4.9: 예약 연결에서 읽기 전용 트랜잭션과 `SET LOCAL statement_timeout`이 되는지 확인한다.
- [ ] 4.7: `balance_history`, `erc20_transfers`, `address_transactions`의 PK와 파티션 키 포함 여부를 확인한다.
- [ ] 스파이크 결과에 따라 `plan.md`를 고치고 사용자에게 다시 확인받는다.

## P3B-1 원장과 러너 (PG)

- [ ] RED: `TestLedgerUpgradeFromSchemaMigrations`, `TestLedgerChecksumDriftRefusesStart`, `TestLedgerNamespaceOrderAndGaps`.
- [ ] `schema_ledger` 표와 25행 이관(기준선 체크섬은 "가정"으로 표시).
- [ ] 네임스페이스 등록 API(의존 선언, 위상 정렬, 번호 연속 검사).
- [ ] 시작 때 체크섬 비교와 거부. 읽기 전용은 DDL 없이 거부.
- [ ] `checkVersion`을 원장 기준으로 바꾼다. `store_test.go:44, 84`를 원장 기준으로 다시 쓴다.
- [ ] `schema_migrations`는 갱신하지 않는다(M2일 때). 동결을 테스트로 고정한다.
- [ ] `TestEveryTableIsUndoTracked`가 모든 네임스페이스에서 통과한다.

## P3B-2 마이그레이션 트랜잭션 분리와 백필 러너 (PG)

- [ ] 파일 하나가 트랜잭션 하나. `CREATE INDEX CONCURRENTLY`는 트랜잭션 밖 단계로 선언한다.
- [ ] `schema_backfills` 표와 재개 가능한 백필 러너. 높이 구간 크기와 동시 1개 제한.
- [ ] `TestBackfillResumable`(중단, 재개, 멱등).
- [ ] 백필이 `pool4`의 API 예약 1과 수집을 굶기지 않는지 `TestPool4NonStarvationUnderQueryEngine`의 변형으로 확인한다.

## P3B-3 코어 컬럼 expand (PG)

- [ ] RED: `TestViewsExposePromotedColumns`(뷰에 컬럼 없음).
- [ ] `blocks`, `transactions`, `receipts`에 NULL 허용 컬럼 추가 마이그레이션. 인덱스는 CONCURRENTLY.
- [ ] `exec_visible_*` 네 뷰를 `CREATE OR REPLACE VIEW`로 재생성(컬럼은 끝에만 추가).
- [ ] 쓰기 경로(`writeBlockRow`, `writeBlockTransactions`, `SetReceipt`)가 승격 컬럼을 채운다. 계산 함수는 저장소 쪽에 둔다.
- [ ] 범위 초과 정책(질문 7)을 구현하고 테스트한다.
- [ ] `TestExpandStageOldBinaryCompatible` 통과.
- [ ] `porttest.Run`, `TestPostgresMatchesPebble`, 골든 3종 무변경.

## P3B-4 코어 컬럼 backfill (PG)

- [ ] 높이 구간 단위로 `data`를 디코딩해 컬럼을 채운다.
- [ ] `TestPromotedColumnsMatchData`(컬럼 대 디코딩 값, `tx_count`, `logs_count`).
- [ ] 검증 도구: 불일치 행 수를 출력한다. 0이 아니면 contract 금지.

## P3B-5 JSON-in-bytea (PG)

- [ ] 대상 표 목록에서 `exec_*`, `state_*`를 제외했음을 테스트로 고정한다.
- [ ] `data_jsonb` 컬럼 추가, 쓰기 이중 기록, SQL 백필(`convert_from`).
- [ ] 변환 실패 행을 건너뛰고 기록한다. `TestJSONBBackfillZeroFailures`.
- [ ] `exec_call_range.go:139`의 런타임 변환을 표현식 인덱스 또는 생성 컬럼으로 대체한다. `data`와 `row_digest`는 바꾸지 않는다.

## P3B-6 undo_by_height 확대 (PG)

- [ ] 질문 6에서 받은 표 목록만 전환한다.
- [ ] `TestUndoByHeightExpansion`: 확대 직후 128블록 롤백이 모든 표를 복원한다.
- [ ] `TestRollbackRestoresEveryTable`에 확대 직후 변형을 추가한다.

## P3B-7 Capability 포트와 확장 표 (PG)

- [ ] 새 포트(`FeeDelegationStore`, `WBFTStore` 등)와 `porttest` 계약을 추가한다.
- [ ] Pebble 어댑터(기존 `kv` 키 그대로). 골든 `keyspace-stablenet.txt` 무변경.
- [ ] `cap.<name>` 네임스페이스 마이그레이션(처음부터 `undo_by_height_track`).
- [ ] PostgreSQL 구현은 `x/stablenet` 안에 둔다(INV-7). `coupling_test.go` 통과.
- [ ] `x/stablenet`이 `port.KV` 대신 새 포트에 의존한다.
- [ ] kv backfill과 `TestKVBackfillToCapabilityTables`. 파싱 불가 키 수를 기록한다.
- [ ] `TestCapabilityStoreContract`가 Pebble과 PostgreSQL에서 통과한다.

## P3B-8 `pkg/query` 정의 (PG 불필요한 부분 있음)

- [ ] `SchemaCatalog`, `EntityDef`, `JoinEdge`, `QuerySpec` AST, `SQLCompiler`(인스턴스 주입, 전역 등록 금지).
- [ ] RED: `TestQueryCompilerRejectsInjection`(SEC-09 a). 컴파일 단위 테스트는 PG 없이 돈다.
- [ ] `TestQueryStaticSecurity`(SEC-09 b)와 `sql_static_security_test.go`. PG 없이 돈다.
- [ ] 식별자는 `pgx.Identifier.Sanitize()`, 값은 100% 바인딩. 문자열 결합 0건.
- [ ] `pkg/query`에서 RPC 호출 0건을 AST로 확인한다.

## P3B-9 `pkg/query` 실행 (PG)

- [ ] 예약 연결에서 실행, `SET LOCAL statement_timeout`, `LIMIT` 상한, 동시성 1.
- [ ] 실행 모드 가시성(질문 11의 결정대로). 일반 모드에서는 조건을 넣지 않는다.
- [ ] `TestQueryJoinRoundTrips`(검증서 4.3의 5개 조인이 SQL 1회).
- [ ] `TestQueryVisibleHeightExecutionOnly`.
- [ ] `TestPool4NonStarvationUnderQueryEngine`. 신규 동시성 케이스만 `-run`으로 지정한 `GOMAXPROCS=1 -race -count=200` 한 번.

## P3B-10 푸시다운 (PG)

- [ ] `AddressRepo`의 `GetGasStatsByBlockRange`, `GetTopMiners`, `GetTopAddressesByGasUsed`, `GetTopAddressesByTxCount`, `GetAddressStats`, `GetTokenBalances`를 집계 SQL로 바꾼다. `internal/storage/history`는 건드리지 않는다.
- [ ] `TestHistoryPushdownMatchesGoImplementation`(동률 정렬 포함).
- [ ] `unbounded_queries.go`가 PostgreSQL일 때만 엔진을 쓴다. `scannedThrough` 응답 계약 무변경.
- [ ] `TestPostgresMatchesPebble` 무변경.

## P3B-11 Pebble 거부 (PG 불필요)

- [ ] `pkg/app/store.go:47-49` 패턴으로 시작 때 설정 오류를 낸다. 메시지에 기능과 이유를 쓴다.
- [ ] `TestQueryUnavailableOnPebbleFailsAtStartup`.
- [ ] Pebble 골든, `porttest.Run`(Pebble), `TestPortContractsCatchBrokenStores` 무변경.

## P3B-12 파티셔닝 (별도 승인)

- [ ] 질문 4의 범위만. `logs`부터.
- [ ] 새 파티션 표, 행 이동, 이름 교체, 뷰 재생성. 이동 중 쓰기 정책을 정한다.
- [ ] 파티션 선행 생성 작업(쓰기 경로에서 DDL 금지).
- [ ] `undo_height_guard` 트리거가 파티션 표에서 동작하는지 PostgreSQL 최소 버전(질문 8)에서 확인한다.
- [ ] 파티션 정의와 인덱스 존재를 구조 테스트로 고정한다. `EXPLAIN` 결과는 목표치(비게이트)로만 기록한다.

## P3B-13 contract (명시 승인, 별도 릴리스)

- [ ] 승격 컬럼 `NOT NULL`(`NOT VALID` 후 `VALIDATE`), 내장 배열 제거(새 인코딩 버전 바이트 2), 옛 컬럼과 인덱스 삭제.
- [ ] `schema_migrations` 방벽 행.
- [ ] 명시 플래그 없이는 실행되지 않음을 테스트한다.
- [ ] 실행 모드 DB의 4.4 허용 여부는 질문 3의 결정을 따른다.
- [ ] 업그레이드 전 백업이 있음을 러너가 확인할 수 있는지(없으면 경고만)는 질문으로 올린다.

## 마무리

- [ ] `progress.md`, `review.md`, `validation.md`에 [검증서 7.1](../../../../analysis/refactoring-v2-verification.md)의 5요소를 쓴다.
- [ ] 증명하지 않는 범위를 쓴다: 운영 DB 적용, 대용량 소요 시간, `EXPLAIN` 성능.
