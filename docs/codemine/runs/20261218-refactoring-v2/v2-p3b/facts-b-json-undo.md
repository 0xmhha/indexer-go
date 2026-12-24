# V2-P3B 사실 확인 B: JSON-in-bytea와 높이 기준 undo

기준 main `f42c6509`. 범위는 계획 3.2의 5~7번, 4.5, 4.6, 13장 질문 6이다. 줄 번호는 현재 트리 기준이다.

PostgreSQL 실험은 `scripts/test-postgres.sh`(`postgres:16-alpine`)에서 임시 overlay 테스트로 했다. 명령은 `GOFLAGS="-p=2 -overlay=... -v" bash scripts/test-postgres.sh -run 'TestZZFact' ./pkg/storage/postgres`다. 두 테스트가 통과했고 임시 파일은 지웠다.

## 1. JSON을 담은 bytea

### 1.1 계획 4.5의 대상 (원본 바이트를 비교하지 않는 표)

읽기는 `scanJSON`, `getJSON`, `queryJSON`(`page.go:200-231`)이다. 쓰기와 읽기 함수가 있는 파일은 `pkg/storage/postgres`다. SQL이 JSON 안을 읽는 곳은 이 표들에 없다. 예외는 일회성 마이그레이션 `0009_dex_book.sql:25`(`dex_orders.data->>'status'`)다.

| 표 | Go 타입 | 쓰기 | 읽기 |
| --- | --- | --- | --- |
| `contract_verifications` | `port.ContractVerification` | `contracts.go:151-157` | `contracts.go:88` |
| `setcode_authorizations` | `port.SetCodeAuthorizationRecord` | `setcode.go:121-129` | `setcode.go:28-89` |
| `setcode_delegations` | `port.AddressDelegationState` | `setcode.go:157-162` | `setcode.go:141` |
| `user_operations` | `userop.UserOperation` | `userop.go:105-127` | `userop.go:24-70` |
| `bundler_stats`, `factory_stats`, `paymaster_stats`, `smart_accounts` | `userop.*Stats`, `userop.SmartAccount` | `userop.go:196-207` | `userop.go:211-228` |
| `installed_modules` | `port.InstalledModule` | `module.go:132-161` | `module.go:22-103` |
| `module_stats` | `port.ModuleStats` | `module.go:172-177` | `module.go:57,117` |
| `dex_markets`, `dex_trades`, `dex_liquidity`, `dex_orders`, `dex_ticks` | `port.Dex*` | `dex.go:134-215` | `dex.go:21-129` |
| `agg_candles`, `agg_series` | `port.DexCandle`, `port.SeriesPoint` | `agg.go:59-67` | `agg.go:22-49` |
| `records` | `port.Record` | `records.go:53-59` | `records.go:32-44` |

`setcode_stats`, `dex_open_orders`, `record_keys`에는 JSON 컬럼이 없다.

### 1.2 JSON이 들어 있지만 대상에서 뺄 표

| 표와 컬럼 | 이유 |
| --- | --- |
| `abis.abi` | 호출자가 준 ABI 원문이다(`contracts.go:66`). `jsonb`는 공백과 키 순서를 바꾼다. 원문 그대로 돌려주는 계약이 깨진다 |
| `exec_call_frames.data`, `exec_call_orphan_frames.data` | `row_digest`와 재직렬화 바이트를 비교한다(`exec_calls.go:213-222`, `exec_call_range.go:151-162`) |
| `exec_blob_blocks.metadata`, `exec_state_proofs.metadata`, `exec_ingress_payloads.metadata`, `exec_source_owner.policy`, `exec_consensus.policy`, `exec_retention.permit/receipt`, `exec_raw_deletions.evidence` | 실행 증거다. 표본으로 본 곳은 정규 바이트나 digest를 비교한다(`exec_ingress.go:13-18`, `exec_retention.go:35-36`, `exec_raw_deletion.go:48`) |
| `kv.value` | 소유자마다 형식이 다르다. JSON(알림, 수수료 위임, 시스템 컨트랙트 이벤트, WBFT)과 이진값이 섞인다. 4.8이 다룬다 |
| `outbox.data` | `events.MarshalEvent`의 JSON이다(`pkg/events/encoding.go:86`). 단명 큐다 |

`capture_records.value`의 형식은 확인 못 했다. `feature_states.state`는 이미 `jsonb`다(`0001_core.sql`).

### 1.3 `jsonb`를 거치면 달라지는 것

| 항목 | 결과 |
| --- | --- |
| `\u0000` 문자열 | **거부된다.** `ERROR: unsupported Unicode escape sequence (SQLSTATE 22P05)` |
| `big.Int`(JSON 숫자) | 값은 보존된다. `2^256-1`과 그 음수가 `DexTrade` 왕복 뒤 같았다 |
| 키 순서, 공백 | 바이트가 달라진다(실험에서 `bytesEqual=false`). 1.1의 표에서 바이트를 해시하거나 비교하는 코드는 찾지 못했다 |
| 부동소수점, `json.RawMessage` | 1.1의 타입에는 없다 |
| 중복 키 | `json.Marshal`의 struct, map 출력에는 생기지 않는다(추정. 실험하지 않았다) |

`\u0000`이 실제로 들어올 수 있는 곳은 `records`다. `declared.Format`은 `string` 인자를 그대로 돌려준다(`pkg/declared/declared.go:545-546`). 컨트랙트가 낸 값이므로 NUL이 있을 수 있다. 지금의 `bytea`는 받는다. `jsonb` 컬럼에 함께 쓰면 그 블록의 INSERT가 실패한다. backfill의 `convert_from(...)::jsonb`도 실패한다. 손상 데이터가 아니라 정상 JSON이다.

`contract_verifications`의 문자열(소스 등)에 NUL이 올 수 있는지는 확인 못 했다. 나머지 타입의 문자열은 주소, 해시, 10진수, enum, 내부 메시지다(추정).

## 2. `jsonb`의 수혜자

**지금 JSON 안의 필드를 필터하거나 집계하는 질의, API는 없다.** 1.1의 표는 컬럼으로 거르고 `data`를 통째로 디코딩한다.

- `method-names-v2.md`에는 UserOp, DEX, module, records, candle의 `idx_*` 메서드가 없다. `idx_listSetCodeAuthorizations`의 선택자(`txHash`, `target`, `authority`)는 이미 컬럼이다.
- v2-p4, v2-p6, v2-p8 계획에는 이 표들의 JSON 필드를 SQL로 읽는 항목이 없다.
- v2-p5의 declared v2는 `records`를 `jsonb`로 바꾸지 않고 타입 있는 새 표(`declared_<name>`)를 만든다(v2-p5 plan 5.7).
- v2-p7은 `pkg/query` 위의 윈도우 함수와 dossier를 계획한다. 지표 목록이 아직 없다. DEX 금액이 지표가 되면 `dex_trades`의 JSON 필드가 필요할 수 있다(추정). 그 문서는 JSON 필드를 지목하지 않는다.

## 3. 높이 기준 undo

### 3.1 이미 옮긴 표

`0012_undo_by_height.sql:47-50`의 8개다. `blocks`, `transactions`, `receipts`, `logs`, `address_transactions`, `erc20_transfers`, `erc721_transfers`, `balance_history`.

### 3.2 트리거 표 32개

`0006`의 30개에서 위 8개를 빼고 `0008`~`0011`의 10개를 더한 수다. 판정 기준은 "블록이 자기 높이의 행만 쓰는가"다. 가드는 `OLD.undo_height`가 현재 높이와 다르면 UPDATE와 DELETE를 거부한다(`0012:20-32`).

| 표 | 판정 | 근거 |
| --- | --- | --- |
| `dex_trades`, `dex_liquidity` | **후보** | PK `(block_number, log_index)`. upsert는 같은 블록만 만난다(`dex.go:165-178`) |
| `setcode_authorizations` | **후보** | PK `(tx_hash, auth_index)`. 정규 체인에서 거래는 한 블록에만 있다. 쓰는 곳은 `pkg/features/aa/setcode.go:132`뿐이다 |
| `user_operations` | 조건부 후보 | PK `hash`(`userop.go:115-121`). 해시가 블록마다 다르다는 보장은 EntryPoint 컨트랙트에 달렸다 |
| `records`, `record_keys` | 지금은 불가 | 라이브 쓰기는 삽입뿐이다. 그러나 정의 확장 backfill이 기존 행을 upsert한다(3.3) |
| `internal_transactions` | 제외 유지 | `tx_hash`로 지운다(`address.go:140`). 운영 코드의 호출자는 없다 |
| `contract_creations` | 불가(보수적) | PK가 주소다(`address.go:58`). 같은 주소가 다시 생성되는 체인이면 다른 높이의 행을 갱신한다(추정) |
| `nft_owners` | 불가 | 주인 갱신 upsert(`address.go:320`) |
| `token_holders`, `token_holder_stats` | 불가 | 갱신과 삭제(`tokens.go:71-156`). 운영 코드의 호출자는 없다 |
| `token_metadata` | 불가 | upsert와 삭제(`tokens.go:282,297`) |
| `setcode_delegations`, `setcode_stats` | 불가 | 주소별 상태 갱신(`setcode.go:162,214`) |
| `bundler_stats`, `factory_stats`, `paymaster_stats`, `smart_accounts` | 불가 | 읽고 더해 다시 쓴다(`pkg/features/aa/userop.go:277-364`) |
| `installed_modules`, `module_stats` | 불가 | 제거가 옛 설치 행을 갱신한다(`module.go:149-161`). 통계는 갱신한다 |
| `dex_markets`, `dex_orders`, `dex_open_orders`, `dex_ticks` | 불가 | 최신 상태를 갱신하거나 지운다(`dex.go:148-215`) |
| `agg_candles`, `agg_series` | 불가 | 버킷에 병합한다(`agg.go:59-67`) |
| `balances`, `meta`, `kv`, `feature_states` | 불가 | 키별 갱신(`pending.go:214`, `store.go`, `kv.go:37,55,251`) |
| `abis`, `contract_verifications` | 불가 | API가 쓰고 지운다(`contracts.go:66-166`) |

### 3.3 backfill은 높이를 설정하지 않는다

`writeBackfillBlock`은 `BeginBlock` 뒤에 `SetHeight`를 부르지 않는다(`pkg/fetch/writer.go:345-386`). `indexer.undo`는 켜져 있다. 그래서 높이가 기록된 행을 backfill이 다시 쓰면 가드가 거부한다.

`records`를 임시로 `undo_by_height_track`에 올려 확인했다. 높이 5에서 쓴 레코드를 높이 없는 블록 트랜잭션에서 다시 쓰자 `undo by height: block  may not change a row of records written by block 5`로 실패했다. 트랜잭션 밖의 `DeleteRecords`는 통과했다.

이미 옮긴 8개 표와 3.2의 후보는 backfill이 처리하지 않은 블록만 쓰므로 이 경로를 만나지 않는다(추정. `records`의 정의 확장 같은 재처리가 없다).

## 4. `exec_call_range.go`의 런타임 변환

- 문장은 `exec_call_range.go:139`다. `WHERE height=$1 AND ordinal>=$2 AND (...->>'From'=$3 OR ...->>'To'=$3) [AND epoch=$5] ORDER BY ordinal LIMIT $4`다. 수집된 높이마다 한 번 실행한다.
- `EXPLAIN`은 `exec_call_frames_pkey`의 Index Scan이고 From/To는 Filter였다. 한 높이의 행은 최대 4,096개다(`0018` CHECK).
- `((convert_from(data,'UTF8')::jsonb->>'From'))` 인덱스는 **만들 수 없다.** `functions in index expression must be marked IMMUTABLE (42P17)`. `convert_from`은 `STABLE`이다.
- 같은 식의 생성 컬럼도 **안 된다.** `generation expression is not immutable (42P17)`.
- `IMMUTABLE`로 선언한 SQL 함수로 감싸면 인덱스는 생성됐다. 불변성은 선언자가 보증하는 것이다. 플래너가 쓰는지는 확인하지 않았다.
- 추천: 인덱스를 만들지 않는다. PK가 이미 높이 범위를 좁힌다. 필요해지면 writer가 `from_addr`, `to_addr` 컬럼을 채운다. `data`와 `row_digest`는 그대로다.
- `data`의 문자열에 NUL이 있으면 지금의 `::jsonb` 변환도 실패한다. `Error` 문자열에 NUL이 올 수 있는지는 확인 못 했다(실행기 내부 메시지라고 추정).

## 5. 계획의 틀리거나 낡은 문장

- 3.2의 6번 "JSON을 `bytea`에 담은 표는 ... `exec_call_frames`(`0018`)다": `contract_verifications`(`0004`), `exec_call_orphan_frames`(`0021`), `abis`, 1.2의 실행 메타데이터, `kv`, `outbox`가 빠졌다.
- 4.5의 대상 목록: `contract_verifications`가 빠졌다. `setcode_*`에는 `data`가 없는 `setcode_stats`가, `dex_*`에는 `dex_open_orders`가 섞인다.
- 4.5 "`convert_from`이 실패하는 행(손상 데이터)": NUL이 든 정상 JSON도 `jsonb`가 거부한다.
- 4.5 "생성 컬럼 또는 표현식 인덱스 ... 로 푼다": 둘 다 그대로는 생성되지 않는다.
- 4.5 "`big.Int` ... 숫자 정규화가 값을 바꿀 수 있다 ... 확인하지 않았다": 값은 바뀌지 않는다(1.3).
- 4.5 "`userop.go:112`의 컬럼 목록": 현재 `userop.go:115-117`이다.
- 4.5 "`jsonb`로 바꾸는 이유는 SQL 쪽 필터와 집계를 가능하게 하는 것이다": 그 필터와 집계를 쓰는 곳이 아직 없다(2장).
- 4.6, 13장 질문 6, 14장의 "확인은 하지 않았다": 3장으로 확인했다.

## 계획에 반영할 것

1. 3.2의 6번: JSON 표 목록을 1.1과 1.2로 바꾼다.
2. 4.5: 수혜자가 없으므로 `jsonb` 전환(P3B-5)을 소비자가 생길 때까지 미루는 것을 추천안으로 올린다. 대가는 나중에 별도 expand와 backfill이 필요하다는 점이다.
3. 4.5: 전환을 유지한다면 대상에 `contract_verifications`를 더하고 `abis`를 명시적으로 뺀다.
4. 4.5: `records`는 `jsonb` 대상에서 뺀다. NUL 문자열을 담아야 하고 v2-p5가 타입 있는 새 표를 만든다.
5. 4.5, 11장: 남는 대상에도 NUL 처리 정책과 NUL 입력 테스트를 둔다.
6. 4.5: `exec_call_range.go:139`는 변환을 그대로 둔다. "생성 컬럼 또는 표현식 인덱스" 문장을 지운다.
7. 4.6: 1차 확대 대상은 `dex_trades`, `dex_liquidity`, `setcode_authorizations`로 한다. `user_operations`는 해시 유일성 조건을 정한 뒤 넣는다.
8. 4.6: "backfill은 높이를 설정하지 않아 기존 행을 다시 쓰면 거부된다"를 전제로 적는다. `records`, `record_keys`는 뺀다.
9. 4.6, 11장: 후보마다 backfill, 재시도, 확대 직후 롤백 테스트를 둔다.
10. 13장 질문 6: 열린 확인이 아니라 7번의 목록을 추천으로 바꾼다.
11. 12장 P3B-0: 4.5의 숫자 필드 대조 스파이크를 닫힌 것으로 표시한다.
