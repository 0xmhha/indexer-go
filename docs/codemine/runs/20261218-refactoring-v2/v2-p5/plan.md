# V2-P5: Derived 3-Tier 파이프라인

기준 main `1d6f8eed13d281355dd34e40d5e2e8302b3f622b`, 브랜치 `docs/v2-implementation-specs`.
상위 정본은 [설계서 §5.4, §6, §7 Phase 5](../../../../analysis/refactoring-v2-design.md)와
[검증서 §3 Phase 5, §4.4](../../../../analysis/refactoring-v2-verification.md)다.

이 문서는 구현 문서다. 이번 차수에서는 구현하지 않는다. 사용자가 검토한 뒤 다음 차수에 구현한다.

## 1. 목적

블록 밖에서 만드는 가공 데이터를 세 계층으로 정리한다. 각 계층의 실행 시점, 트랜잭션, 되돌리기 방식은 서로 다르다.

- Tier 1 (`pkg/feature`): 블록 트랜잭션 안에서 도는 결정적 핸들러. 앞 핸들러의 산출물을 메모리로 넘긴다.
- Tier 2 (`pkg/declared`): 사용자가 선언한 이벤트 테이블. 지금은 해시 키 EAV다. 실제 PostgreSQL 테이블로 바꾼다.
- Tier 3 (`internal/projection`): 커밋 뒤에 도는 비동기 워커. 하드코딩된 목록과 50ms 폴링을 레지스트리와 깨움 신호로 바꾼다.

수집 경로의 계약(pool4, part2, API 예약 1, 일곱 writer, RPC5, 두 번의 EVM 실행, final canonical → generation fence → COMMIT → exact ACK)은 바꾸지 않는다.

## 2. 현재 코드에서 확인한 사실

모두 HEAD(`1d6f8ee`)에서 파일을 열어 확인했다.

### 2.1 Tier 1

| 주제 | 확인한 사실 | 위치 |
| --- | --- | --- |
| 핸들러 호출 | 파이프라인은 같은 `*feature.Block` 하나를 모든 핸들러에 순서대로 넘긴다. | `pkg/feature/feature.go:505-515` |
| `Block` 생성처 | 운영 코드에서 두 곳이다. 라이브 경로 `featureBlock()`와 백필 `writeBackfillBlock`. | `pkg/fetch/fetched.go:135-137`, `pkg/fetch/writer.go:340` |
| 실행 순서 | `Requires`와 `Follower.After`가 같은 위상 정렬 입력이다. `After`는 상대가 켜져 있을 때만 간선이 된다. | `pkg/feature/feature.go:332-346` |
| `agg.candles` | `dex.trades`를 `Requires`로 갖는다. 블록 안에서 `ListDexTradesInBlock`을 읽고 캔들마다 `GetDexCandle`을 읽는다. | `internal/features/agg/candles.go:58,96,107` |
| `agg.timeseries` | `Follower`(`After: dex.trades`)다. `dex` 시리즈가 켜졌을 때 `ListDexTradesInBlock`을 읽고, 점마다 `GetSeriesPoint`를 읽는다. | `internal/features/agg/timeseries.go:58,177,196` |
| `dex.trades` | 거래를 `SaveDexTrade`로 쓰는 중에 `GetDexMarket`, `GetDexOrder`를 읽는다. 읽기와 쓰기가 섞인다. | `internal/features/dex/trades.go:82,174,183` |
| 거래 순서 | PostgreSQL은 `ORDER BY log_index`, Pebble은 블록 접두사 키 순서다. 둘 다 로그 순서다. | `pkg/storage/postgres/dex.go:68-71`, `pkg/storage/pebble_dex.go:206-226` |
| 쓰기 대기열 | PostgreSQL 블록 트랜잭션은 쓰기를 모았다가 다음 다른 문장이나 커밋 전에 한 번에 보낸다. 읽기 문장 앞에서 대기열이 비워진다. | `pkg/storage/postgres/pending.go:11-24,64-83` |
| 백필 | 백필은 `backfill.Only(name)`로 기능 하나만 담은 파이프라인을 쓴다. 앞선 기능의 산출물이 같은 `Block`에 없다. | `pkg/feature/state.go:223-231`, `pkg/fetch/recover.go:139,171-190` |
| 쓰기 계획 | 실행 모드의 `WriterPlan`은 기능 단위마다 체크포인트를 쓴다. 단위 사이에 문장이 끼어든다. | `pkg/feature/writers.go:92-122` |
| 결정성 검사 | `RequireDeterministic`은 네 경로다(처음부터, 한 번 더, 중간 정지 후 재시작, 나중에 켜서 백필). 재편성은 검사하지 않는다. | `pkg/feature/featuretest/featuretest.go:43-97` |
| `Geth` 사용처 | 운영 코드 네 곳이다. `token.transfers`, `aa`, `stablenet.wbft`, `stablenet.system_contracts`. | `internal/features/token/transfers.go:98`, `internal/features/aa/aa.go:53,132,154`, `x/stablenet/features/wbft/wbft.go:80`, `x/stablenet/features/systemcontracts/systemcontracts.go:60` |
| `Geth` 변환 | `fetch` 패키지는 같은 변환을 이벤트 발행에도 쓴다(`NewBlockEvent(fb.geth)`). `Block`에서 `Geth`를 빼도 변환 비용은 남는다. | `pkg/fetch/index_block.go:99`, `pkg/fetch/fetcher_events.go:46` |
| `BytecodeSize` | `len(contract.Bytes())`는 주소 길이 20이다. | `internal/features/address/address.go:81` |
| `token.holders` | 쓰기 함수 `ProcessERC20TransferForHolders`와 `UpdateTokenHolder`를 운영 코드에서 호출하는 곳이 없다. 호출은 테스트와 저장소 내부뿐이다. 그래도 GraphQL `tokenHolders`는 이 테이블을 읽는다. | `pkg/storage/pebble_token_holder.go:319`, `pkg/storage/postgres/tokens.go:113`, `pkg/api/graphql/resolvers_token.go:165,174` |
| 홀더 되돌리기 | `token_holders`, `token_holder_stats`는 이미 `undo_track` 대상이다. | `pkg/storage/postgres/migrations/0006_reorgs.sql:93-94` |
| 내부 트랜잭션 | `SaveInternalTransactions`를 호출하는 운영 코드가 없다. `internalTransactions` 조회는 항상 빈 결과를 낸다. | `pkg/storage/pebble_address_index.go:836`, `pkg/storage/postgres/address.go:134`, `pkg/api/graphql/resolvers_address.go:380,422` |
| 호출 트레이스 | 실행 모드에는 이미 `exec_call_frames`가 있다. 호출 프레임을 영구 저장하고 `ExecutionCallReader`로 읽는다. | `docs/EXECUTION_CALL_TRACES.md`, `pkg/core/port/execution_calls.go:34-48` |
| `dex.orderbook` | 블록 핸들러가 없는 기능이다. `Register`는 설정만 검사한다. 서비스는 `pkg/app/orderbook.go`가 만들고 전역 `sync.Map`에 붙인다. | `internal/features/dex/orderbook/service.go:99-113,488-495`, `pkg/app/orderbook.go:19-50` |

### 2.2 Tier 2

| 주제 | 확인한 사실 | 위치 |
| --- | --- | --- |
| 저장 방식 | `records`는 `data bytea`(JSON)와 `(tbl, block_number, log_index)` 키다. `record_keys`는 값 해시와 로그 위치다. 해시 일치 조회만 된다. | `pkg/storage/postgres/migrations/0011_records.sql` |
| 필드 표현 | 모든 인자가 문자열이다. 정수는 10진수, 주소와 바이트는 소문자 `0x` 16진, 그 밖은 JSON이다. | `pkg/declared/declared.go:526-561` |
| 정의 비교 | `CompareDefinitions`는 같음, 확장(같은 이벤트와 키에 컨트랙트만 늘어남), 비호환 셋이다. | `pkg/declared/declared.go:152-175` |
| 진화 | 확장이면 처음부터 다시 백필한다. `PartEvolver`가 이를 `feature.PartChange`로 옮긴다. | `pkg/features/records/records.go:84-97`, `pkg/feature/state.go:44-86` |
| 재빌드 | 비호환인데 `features.records.rebuild`에 이름이 있으면 `ResetPart`가 테이블 기록을 지우고 처음부터 백필한다. 없으면 시작이 멈춘다. | `pkg/feature/state.go:64-72`, `pkg/features/records/records.go:132-145`, `pkg/storage/postgres/records.go:72-82` |
| 전역 | `records.attached`가 저장소를 키로 한 전역 `sync.Map`이다. | `pkg/features/records/records.go:188-202` |
| 되돌리기 | `records`와 `record_keys`는 `undo_track`(트리거 기반)이다. 행 단위로 `undo_log`가 쌓인다. | `0011_records.sql` 끝줄 |
| 높이별 되돌리기 | `undo_by_height_track(t)`가 `undo_height` 열, 부분 인덱스, 가드 트리거를 단다. 가드는 다른 높이의 행을 고치거나 지우는 블록 트랜잭션을 거부한다. | `pkg/storage/postgres/migrations/0012_undo_by_height.sql:21-46` |
| 백필의 되돌리기 | 백필 블록은 `SetHeight`를 부르지 않고 끝에 `DropUndo`를 부른다. 백필된 데이터는 재편성으로 되돌아가지 않고, 재편성이 그 블록에 닿으면 멈춘다. | `pkg/fetch/writer.go:332-360`, `pkg/fetch/writer.go:198` |
| 마이그레이션 번호 | 현재 마지막 번호는 `0025`다. | `pkg/storage/postgres/migrations/` |

### 2.3 Tier 3

| 주제 | 확인한 사실 | 위치 |
| --- | --- | --- |
| 프로젝션의 정체 | `internal/projection`은 캡처 네임스페이스의 사실(facts) 워커다. 출력, 커서, outbox가 캡처 저장소에 있고 기능 writer의 undo/outbox와 무관하다. 메인 outbox를 소비하지 않는다. | `internal/projection/summary.go:1-3` |
| 하드코딩 | 지원 이름 셋을 `Supported`가 `==`로 비교한다. 이름마다 `if`로 분기한다. | `internal/projection/summary.go:24-26,40-47` |
| 폴링 | 워커가 머리 높이를 50ms마다 다시 본다. 세 곳이다. | `internal/projection/summary.go:72,155`, `pkg/chainfeed/evmlookup/worker.go:160` |
| 배선 | 프로젝션은 `source.feed.projections`로 켜고, 같은 프로세스 안의 `extraTasks`로 돈다. `Supported`가 설정 검증에도 쓰인다. | `pkg/app/managed_feed.go:62-66,363-365` |
| 깨움 선례 | 캡처 파이프라인의 `pause(ctx, interval, wake)`가 신호 채널을 이미 쓴다. | `pkg/capture/resolved.go:18-25` |
| outbox 신호 | `OutboxBus.Notify()`가 있다. 호출처는 릴레이 하나다. | `pkg/stream/outboxbus.go:81`, `pkg/fetch/outbox.go:125` |
| 역할 | `all`, `ingest`, `api` 세 가지다. `projection` 역할은 없다. | `internal/config/config.go:506-509` |
| `LISTEN` | 코드 어디에도 없다. | `grep LISTEN` |
| `pkg/projection` | 없다. | `ls pkg` |

## 3. 설계서 정정 사항

구현 전에 설계서를 고쳐야 할 곳이다. 설계서 본문은 이 라운드에서 고치지 않았다. 사용자 검토 뒤에 반영한다.

1. **"블록당 mid-tx flush 0회"는 달성할 수 없다.** `agg`가 `ListDexTradesInBlock`을 읽지 않게 만들어도, `dex.trades`가 쓰기 사이에 `GetDexMarket`과 `GetDexOrder`를 읽는다. `agg`는 캔들과 시리즈 점을 읽고 고쳐 쓴다. 이 읽기가 대기열을 비운다.
   게이트를 "`agg`가 `ListDexTradesInBlock`을 호출하는 횟수 0"과 "블록당 대기열 비움 횟수가 줄어듦(측정값 기록)"으로 바꾼다. 0 보장은 약속하지 않는다.
2. **`ArtifactBag`은 백필과 쓰기 계획에서 비어 있다.** 백필은 기능 하나만 담은 파이프라인이다(`state.go:223`). 이때 `agg.*`는 앞 기능의 산출물을 못 받는다. 산출물이 없을 때 저장소를 읽는 경로를 반드시 남긴다. 두 경로의 결과는 바이트까지 같아야 한다.
3. **"산출물 없음"과 "산출물이 빈 목록"을 구분해야 한다.** `dex.trades`가 돌았고 거래가 0건이면 빈 목록을 `Put`한다. 소비자는 이때 저장소를 읽지 않는다.
4. **Tier 3는 메인 outbox를 소비하지 않는다.** 설계서는 "블록 Commit 이후 Outbox 소비"와 `OutboxBus.Notify()`를 든다. 실제 프로젝션은 캡처 사실 저장소의 머리를 따라간다. 깨움 신호의 출처는 캡처 저장소의 공개(publication) 커밋이다. `OutboxBus.Notify()`는 `pkg/stream`(WebSocket 릴레이)용이고 Phase 6이 쓴다.
5. **`projection` 프로세스는 없다.** 설계서는 "별도 `api`/`projection` 프로세스"를 말한다. 코드에는 `projection` 역할이 없다. `api` 역할은 읽기 전용이라 프로젝션 워커(쓰기)를 돌릴 수 없다. 이번 문서는 프로젝션을 `all`/`ingest`에서만 돌린다. 별도 역할은 열린 질문 5다. 같은 이유로 "별도 프로세스 폴링/`LISTEN`"은 프로젝션이 아니라 `api` 역할의 outbox 릴레이에만 해당하고, Phase 6에서 다룬다.
6. **`LISTEN`을 쓰려면 쓰는 쪽 변경이 필요하다.** 설계서는 받는 쪽(`LISTEN` 연결 1개)만 다룬다. 알림을 보내는 `NOTIFY`(또는 `pg_notify`)는 ingest의 블록 트랜잭션에 문장을 하나 더하는 일이다. 연결은 늘지 않는다. 그러나 커밋 경로가 바뀌고 커밋 직렬화 비용이 생길 수 있다. 확인 못 했다. 성능 측정은 HOLD라서 이번 범위에서는 `NOTIFY`를 넣지 않는다. 열린 질문 4다.
7. **`token.holders`는 새 기능 이름이다.** 지금 등록된 기능에 없다. `Name`, `Requires`, 기본값, `OrderIndependent` 여부(아니다: 누적 잔액)를 정해야 한다.
8. **`internal_transactions`는 쓰는 곳이 없고, 같은 정보의 정본이 따로 있다.** 실행 모드의 `exec_call_frames`가 호출 프레임의 정본이다. 문서는 이를 "두 번째 잔액 투영을 만들지 않는다"는 원칙 아래 둔다(`EXECUTION_CALL_TRACES.md`). 같은 내용을 `internal_transactions`에 한 번 더 쓰면 사본이 둘이 된다. 열린 질문 2다.
9. **`systemcontracts` 크기가 다르다.** 설계서는 5,400줄이라 쓴다. 테스트를 뺀 본체는 4,389줄이고 `api/`를 더하면 7,034줄이다(`x/stablenet/systemcontracts`).
10. **`dex.orderbook` 분리는 작다.** 이미 블록 핸들러가 없고 서비스는 App이 만든다. 남은 일은 계약(`feature.Service`)을 이름 붙이고, App 안의 개별 배선과 전역 `Attach`를 없애는 것이다.
11. **`BytecodeSize`는 이 Phase가 고치지 않는다.** 설계서 §2.3 8번과 Phase 0이 맡는다(`v2-p0-5`). 이 문서는 고쳐졌는지만 확인한다.

## 4. 범위

### 4.1 범위 안

- `ArtifactBag`과 이를 쓰는 `dex.trades`, `agg.candles`, `agg.timeseries`.
- `featuretest`의 다섯 번째 경로(재편성 뒤 재색인).
- `feature.Block`에서 `Geth` 제거(체인 중립 기능 먼저, 체인 전용은 Phase 2 뒤).
- `token.holders` 기능과 `internal_transactions` 읽기 경로.
- `dex.orderbook`의 `feature.Service` 계약.
- `pkg/declared` v2 컴파일러와 PostgreSQL 실테이블, 진화와 재빌드.
- `ProjectionRegistry`, 같은 프로세스 깨움 신호.

### 4.2 범위 밖

- PostgreSQL 정규화, `pkg/query`, `SchemaCatalog` 본체(Phase 3B). Tier 2는 3B가 정할 등록 훅에 연결만 한다.
- 별도 `projection` 역할, `NOTIFY` 발행, `LISTEN` 수신(열린 질문 4, 5). 설계는 §7.4에 둔다. 구현 하위 작업은 보류로 표시했다.
- `x/stablenet/systemcontracts`를 `capabilities/governance`로 줄이는 일. Phase 2가 capability 경계를 정한 뒤 별도 계획을 쓴다(열린 질문 7).
- 이상 감지 워커(Phase 7). 이 문서의 프로젝션 실행기를 쓴다.
- 새 성능 측정. 대기열 비움 횟수와 같은 구조 수치만 기록한다.
- 실제 노드, 피어, 운영 DB.

## 5. 설계

### 5.1 `ArtifactBag` (Tier 1)

`feature.Block`에 비공개 필드로 가방을 둔다. 블록마다 새로 만든 `Block`이 가방을 하나 갖는다. 트랜잭션 재시도는 `Block`을 새로 만들므로 가방도 새로 시작한다(`fetched.go:135`).

```go
// ArtifactKey names one kind of artifact a handler leaves for later handlers.
type ArtifactKey[T any] struct{ name string }

func NewArtifactKey[T any](name string) ArtifactKey[T]
func PutArtifact[T any](b *Block, k ArtifactKey[T], v T)
func GetArtifact[T any](b *Block, k ArtifactKey[T]) (v T, ok bool)
```

- 키는 생산 패키지가 소유한다. `dex.TradesKey`는 `internal/features/dex`에 둔다. 소비자가 생산자 패키지를 import하는 현재 구조(`agg`가 `dex`를 import)와 같다.
- 같은 키를 두 번 `Put`하면 패닉이 아니라 오류다. 핸들러가 오류를 반환한다.
- 가방은 읽기 전용 약속이다. `Put`은 슬라이스를 그대로 담고, 소비자는 수정하지 않는다. 방어 복사를 하지 않는 이유는 거래 목록이 커서 블록당 복사 비용이 생기기 때문이다. 대신 테스트가 소비자 후의 값 동일성을 확인한다.
- `Put`하지 않은 키의 `Get`은 `ok=false`다. 소비자는 이때 기존 저장소 읽기로 돌아간다. 이 경로가 백필과 쓰기 계획에서 쓰인다.
- 가방은 동기화하지 않는다. 한 `Block`은 한 고루틴이 순서대로 처리한다(`feature.go:505-515`). `PrepareWriters`가 준비 단계에서 병렬로 도는 `BlockPreparer`는 가방을 쓰지 않는다. 이를 doc comment에 쓰고 테스트로 막는다.
- 결정성: 가방 내용은 입력 블록과 앞 핸들러 결과로만 정해진다. 키 순서가 필요한 곳은 만들지 않는다.

### 5.2 `dex.trades`와 `agg.*` 연결

- `dex.trades`는 블록 끝에 `PutArtifact(b, TradesKey, found)`를 한다. 거래가 없어도 빈 목록을 넣는다.
- `agg.candles`와 `agg.timeseries`(`dex` 시리즈)는 `GetArtifact`가 `ok`이면 그 목록을 쓰고 아니면 `ListDexTradesInBlock`을 읽는다.
- 순서 계약: 가방의 목록은 로그 순서다. 저장소가 돌려주는 순서와 같아야 한다(§2.1). 같은 블록의 `receipts` 순서대로 `SaveDexTrade`가 일어나므로 `receiptTrades`의 출력 순서와 일치한다. 테스트가 두 경로의 목록이 같음을 확인한다.
- 캔들 병합은 이미 순서 무관이다(`merge.go:89-113`). 목록이 같으면 결과도 같다.
- `Requires`와 `After`는 그대로 둔다. 가방이 없어도 앞 기능이 먼저 도는 보장이 필요하다.

### 5.3 `Block.Geth` 제거

- `Block.Geth`, `GethReceipts`, `TxWithReceipt.GethTx`, `GethReceipt`를 지운다(`feature.go:44-52,194-195`).
- `fetchedBlock.geth`는 이벤트 발행이 계속 쓰므로 `fetch` 안에 남는다.
- 체인 중립 먼저: `token.transfers`는 `ReadTransfer(*types.Log, ...)`가 geth 로그를 받는다(`transfers.go:73`). `agg/timeseries.go:161`도 `gethconv.LogToGeth`로 이를 부른다. `ReadTransfer`를 `*model.Log`로 바꾼다. `aa`는 `ProcessSetCodeTransactionAt` 등이 geth 타입을 받으므로 시그니처를 모델 타입으로 바꾸는 별도 작업이 든다.
- 체인 전용(`wbft`, `systemcontracts`)은 Phase 2가 `capabilities/wbft`를 뽑은 뒤에 한다. `wbft.go:80`은 `ParseWBFTExtra(b.Geth.Header())`를 쓴다. StableNet 0x16 해시 드리프트 위험이 있어서 Phase 2의 골든 고정이 선행이다.
- 이 하위 작업은 기능 PR이 아니라 리팩토링 PR이다. 골든, 스냅샷 기댓값을 바꾸지 않는다.

### 5.4 `token.holders`

- 이름 `token.holders`, `Requires: token.transfers`. 기본은 꺼짐이다(열린 질문 1).
- 핸들러는 블록의 ERC-20 전송을 로그 순서대로 `ProcessERC20TransferForHolders`에 넘긴다. 입력은 `token.transfers`가 가방에 넣은 목록을 쓰고, 없으면 `ReadTransfer`로 다시 읽는다(§5.1과 같은 규칙).
- 누적 잔액이라 `OrderIndependent`가 아니다. 백필은 오프라인으로 처음부터 순서대로 돈다. 온라인 백필 대상이 아니다.
- 되돌리기는 이미 `undo_track`이다. 재편성 뒤 값이 원래 값으로 돌아오는지 테스트로 확인한다.
- 이벤트로 계산한 잔액은 `rebasing`, 수수료 부과, 이벤트 없는 민팅 토큰에서 실제 잔액과 다르다. 현재 구현은 음수가 되면 0으로 올린다(`pebble_token_holder.go:344`). 이 보정은 오차를 숨긴다. 보정이 일어난 횟수를 센다(메트릭 또는 `Stats` 필드). 문서에 "이벤트 기반 잔액"이라고 밝힌다. 설정으로 켠 사람에게만 노출한다.
- 제네시스부터 있는 토큰(`chains.RegisterKnownToken`)은 초기 공급량이 이벤트에 없다. 이 경우 음수 보정이 잦다. 알려진 토큰은 보정 횟수를 따로 센다.

### 5.5 `internal_transactions` 읽기 경로

운영 쓰기 경로를 새로 만들지 않는 안을 추천한다(열린 질문 2).

- 실행 모드(`source.execution`)에서는 `internalTransactions` 조회를 `ExecutionCallReader`에서 읽어 `port.InternalTransaction`으로 변환해 답한다. 정본이 하나다.
- 그 외 모드에서는 빈 결과 대신 "수집하지 않음"을 낸다(`INTERNAL_NOT_COLLECTED` 확장 코드). 지금은 빈 배열이 "내부 호출 없음"과 구분되지 않는다. 조용히 비어 있는 상태를 없앤다.
- 변환 규칙: `Internal=true` 프레임만, `Reverted`/`AncestorReverted`는 `Error` 문자열 대신 별도 필드로 낸다. 호출 값이 없는 STATICCALL은 `0`이 아니라 null이다(`EXECUTION_CALL_TRACES.md`). `port.InternalTransaction.Value`는 `*big.Int`이므로 null을 담을 수 있다.
- 기존 `internal_transactions` 테이블과 Pebble 키는 지우지 않는다. 쓰는 곳이 없을 뿐이다. 제거는 Phase 3B의 정규화와 함께 판단한다.

### 5.6 `dex.orderbook`의 `feature.Service`

```go
// Service is a long-running part of a feature that the serving process owns
// (no block handler, no data of its own).
type Service interface {
    Start(ctx context.Context, d ServiceDeps) error
    Close()
}
```

- 기능이 `Register`에서 `r.(ServiceRegistrar).OnService(name, svc)`로 서비스를 등록한다. `dex.orderbook`의 `Register`는 설정 검사 뒤 서비스를 등록한다.
- 서비스는 `api`/`all` 역할의 서빙 프로세스에서만 시작한다. `ingest`에서는 시작하지 않는다(`orderbook.go:20`과 같은 규칙).
- 지금 App이 하는 일(`orderbook.go:19-50`)을 서비스 시작 훅으로 옮긴다. 이벤트 버스 구독, 시장 로드, 계약 호출 의존성은 `ServiceDeps`로 받는다.
- 전역 `orderbook.attached`(`service.go:488`)를 없앤다. GraphQL 확장은 `ServiceDeps`에서 받은 레지스트리 인스턴스를 쓴다. 이 연결은 Phase 6의 `TypeRegistry`와 만난다. 그 전에는 현행 확장 API(`Extension.Storage()`)에 서비스 조회 함수를 하나 더하는 최소 변경으로 간다.
- 범위가 작다. `internal/features/dex/orderbook/` 안의 행위는 바꾸지 않는다.

### 5.7 `pkg/declared` v2 (Tier 2)

#### 5.7.1 컴파일 결과

`declared.Compile`(`declared.go:255`)이 만드는 `TablePlan`에서 `TableSchema`를 뽑는다. 순수 함수이고 DB를 모른다.

| ABI 타입 | 열 타입 | 비고 |
| --- | --- | --- |
| `uintN`, `intN` | `numeric(78,0)` | uint256 최댓값은 78자리다. `intN`은 부호가 있어도 78자리 안이다. |
| `address` | `bytea` (20바이트) | `CHECK (octet_length(col) = 20)` |
| `bool` | `boolean` | |
| `bytesN` | `bytea` | 길이 검사 |
| `bytes` | `bytea` | 크기 상한은 열린 질문 3 |
| `string` | `text` | NUL 문자 처리를 정해야 한다(§5.7.5) |
| 색인된 동적 타입 | `bytea` (32바이트 해시) | 값이 아니라 토픽 해시다(`declared.go:515-523`) |
| 배열, 튜플 | `jsonb` | 정렬, 범위 조회는 안 된다 |

- 고정 열: `block_number bigint`, `log_index bigint`, `tx_hash bytea`, `address bytea`, `block_time bigint`. 기본키 `(block_number, log_index)`. 한 테이블이 한 이벤트라서 기존 `(tbl, block_number, log_index)`에서 `tbl`이 빠진다.
- 선언한 키마다 복합 B-tree 인덱스를 만든다(키 필드 순서, 끝에 `block_number, log_index`).
- 식별자는 `declared_<name>`과 열 이름 모두 `quoteIdent`로 인용하고, 화이트리스트 패턴(`namePattern`)을 통과한 이름만 쓴다. 이벤트 인자 이름은 사용자 입력이므로 예약어, 고정 열 이름과 충돌하면 컴파일 오류다. 값은 모두 바인딩이다(INV-6).
- 테이블 이름 길이는 PostgreSQL 식별자 한도(63바이트)를 넘으면 컴파일 오류다. 접두사 `declared_`를 뺀 이름 한도를 `Compile`이 검사한다.

#### 5.7.2 되돌리기

- 새 테이블은 `CREATE TABLE`으로 만든 뒤 `undo_by_height_track`을 부른다. 기존 함수는 `ALTER TABLE ... ADD COLUMN undo_height`를 하므로(`0012:37-43`) 생성 직후에 부르면 된다. 열 정의에 `undo_height`를 미리 넣지 않는다.
- 라이브 블록의 삽입은 `undo_height`가 블록 높이로 채워진다. 재편성 때 `undo_block(h)`가 그 높이의 행을 지운다.
- 같은 로그를 다시 쓰는 `SaveRecord`(교체)는 같은 높이에서만 일어나야 한다. 가드는 다른 높이의 행을 고치면 거부한다(`0012:21-34`). 백필은 `SetHeight`를 안 부르고 `undo_height`가 NULL이다. NULL과 NULL은 가드를 통과한다. 이 동작이 지금 `records`의 백필 동작과 같음을 테스트로 고정한다.
- 백필된 행은 재편성으로 지워지지 않는다(`DropUndo`). 지금도 같다(§2.2). 이 한계를 유지하고 문서에 쓴다.

#### 5.7.3 진화와 재빌드

현행 의미를 그대로 옮긴다.

| 변경 | 현행 동작 | v2 동작 |
| --- | --- | --- |
| 같음 | 아무것도 안 함 | 같다. 정의 문자열 형식은 바꾸지 않는다. |
| 컨트랙트만 늘어남(확장) | 처음부터 다시 백필, 기존 레코드는 그대로 덮어씀 | 같다. 테이블은 그대로, 행은 `ON CONFLICT (block_number, log_index) DO UPDATE`로 덮는다. |
| 그 밖의 변경(비호환) | 시작 거부. `rebuild`에 이름이 있으면 `ResetPart` 뒤 처음부터 백필 | 같다. 시작 거부와 `rebuild`는 그대로다. |
| 이벤트 인자 추가, 타입 변경 | 비호환이다(이벤트 서명이 바뀐다) | 비호환이다. 열을 `ALTER`로 고치는 길은 만들지 않는다. |

- 정의 문자열(`TableDefinition`)에 스키마 버전을 더하지 않는다. 문자열을 바꾸면 기존 데이터베이스 전부가 비호환이 된다. 대신 v2 테이블은 `declared_<name>` 이름 자체가 새 저장소다.
- **v1에서 v2로 옮기기.** v1 `records`에 있는 테이블을 v2로 바꿀 때의 처리는 열린 질문 6이다. 추천은 "자동 이전하지 않고, v2 활성은 새 테이블로 처음부터 백필, v1 행은 건드리지 않음"이다.
- `ResetPart`: 현행은 `DELETE`로 행을 지운다. v2 테이블의 `DELETE`는 가드 때문에 다른 높이의 행을 지울 수 없다(`undo_height_guard`는 `indexer.undo='on'`이고 높이가 다르면 예외). 실제로 어떤 방식이 되는지는 RED 테스트로 확인한다. 후보는 (a) `TRUNCATE`(행 트리거를 타지 않는다, 테이블 락이 필요하다), (b) 그 트랜잭션에서 undo를 끄는 것이다. 결정은 구현 직전 RED 결과로 한다. 어느 쪽이든 재빌드 도중 중단되면 새 정의가 기록된 채 백필이 재개되어야 한다(`recover.go:105-135`의 동작과 같다).
- `TRUNCATE`를 고르면 읽기 쪽이 테이블 락을 기다린다. API 예약 연결이 오래 막히지 않게 재빌드는 시작 시점(백필 오프라인 구간)에서만 한다. 온라인 재빌드는 하지 않는다. 지금도 `rebuild`는 오프라인 백필 잡이다.

#### 5.7.4 저장소 포트

- `port.RecordWriter`/`RecordReader`는 v1용으로 그대로 둔다(Pebble이 쓴다).
- 새 선택 포트 `port.DeclaredTableStore`(PostgreSQL만 구현한다). 열 정의를 받아 테이블을 만들고(`EnsureDeclaredTable`), 타입 있는 행을 쓴다(`SaveDeclaredRow`), 지운다(`ResetDeclaredTable`). 읽기는 범위, 정렬, 키 조회를 지원한다(`ListDeclaredRows`).
- 선택 포트는 타입 단언으로 얻는다(`CLAUDE.md`의 Ports 규칙). 구현하지 않는 저장소면 §5.7.6의 fail-closed다.
- 테이블 생성은 DDL이다. `Register`가 아니라 시작 단계(`pkg/startup`)에서 한다. 마이그레이션 번호 방식과의 관계는 §6.1의 Phase 3B 의존으로 다룬다. Phase 3B의 `schema_migrations` 레지스트리가 정해지기 전에는 시작 시 `CREATE TABLE IF NOT EXISTS`를 어드바이저리 락 아래에서 실행한다. 3B가 이를 흡수한다.

#### 5.7.5 입력 방어

- `string` 인자는 신뢰할 수 없는 컨트랙트가 낸다. PostgreSQL `text`는 NUL(`\x00`)을 못 담는다. 삽입이 실패하면 색인이 멈춘다. 지금의 `records`는 JSON `bytea`라 문제가 없다. v2는 NUL을 만나면 그 행을 건너뛰고 경고를 남기거나(현행 "디코딩 실패는 경고 후 건너뜀"과 같은 정책), `bytea`로 담는다. 추천은 건너뛰고 세는 것이다. RED 테스트를 먼저 쓴다.
- `bytes`/`string` 길이 상한, 배열 원소 수 상한은 열린 질문 3이다. 상한이 없으면 한 이벤트가 행 하나를 임의로 키운다.
- 컴파일 단계에서 지원하지 않는 타입은 시작 거부다(조용히 JSON으로 바꾸지 않는다).

#### 5.7.6 Pebble 동작 (fail closed)

- v2 활성(`features.records.v2: true` 같은 명시 설정, 이름은 구현 때 정한다)에서 저장소가 `port.DeclaredTableStore`를 구현하지 않으면 시작이 실패한다. 오류는 "declared tables v2 need the PostgreSQL driver"로 고정한다.
- 활성하지 않았다면 v1이 그대로 돈다. Pebble의 `/rec/` 저장은 그대로다. 같은 설정이 Pebble에서는 v1, PostgreSQL에서는 v2로 조용히 다르게 동작하는 일을 막는다. v2는 명시 설정으로만 켠다.
- 범위, 정렬, JOIN을 약속하는 API(`SchemaCatalog` 노출)는 v2에서만 열린다. v1 테이블은 해시 일치 조회만 한다고 문서에 쓴다.

#### 5.7.7 DI

- `records.attached`(`records.go:188`)와 `Attach/Lookup/Detach`를 없앤다. GraphQL 확장이 계획(`Plan`)을 얻는 길을 `Extension`에 명시 주입으로 바꾼다. `pkg/app/records.go`가 지금 이를 붙인다.
- `SchemaCatalog` 노출은 Phase 3B가 만드는 카탈로그에 `declared_<name>` 테이블을 등록하는 훅 하나다. 3B 전에는 훅 인터페이스만 정의하고 연결하지 않는다.

### 5.8 `ProjectionRegistry` (Tier 3)

#### 5.8.1 레지스트리

`pkg/projection`을 만든다. `internal/projection`의 `Supported`와 분기(`summary.go:24-47`)를 대체한다.

```go
type Descriptor struct {
    Name       string
    Definition string // part of the cursor identity
    Run        func(ctx context.Context, d Deps) error
}

type Registry struct { /* instance; no package-level state */ }
func (r *Registry) Register(Descriptor) error   // duplicate name is an error
func (r *Registry) Supported(name string) bool
func (r *Registry) Tasks(names []string, d Deps) ([]Task, error)
```

- 레지스트리는 인스턴스다. 전역 등록(`init()`)은 쓰지 않는다. `pkg/app`이 기본 셋(summary, lookup, search)을 등록해 만든다.
- 기존 세 워커는 동작을 바꾸지 않고 `Descriptor`로 감싼다. `managed_feed.go:62-66`의 설정 검증은 `Registry.Supported`를 쓴다.
- 체크포인트는 지금 캡처 저장소의 워커 커서(`InitializeWorker`, `CommitWorker`)를 그대로 쓴다. 새 커서 저장소를 만들지 않는다. 설계서의 `projection_cursors`는 새 테이블이 아니라 이 기존 커서의 이름으로 읽는다. (Phase 7은 이 체크포인트를 쓴다.)
- 워커가 쓰는 출력은 기존 `CommitWorker`의 JSON이다(`MaxWorkerOutput` 상한). 정규화 출력 테이블은 이번 범위 밖이다(열린 질문 8).

#### 5.8.2 깨움 신호

- 신호 인터페이스: `Waker`는 `Wait(ctx, max time.Duration) error`다. 신호가 오거나 `max`가 지나면 돌아온다. 신호를 놓쳐도 `max` 뒤 다시 확인한다. 폴링은 안전 폴백이다.
- 같은 프로세스: 캡처 저장소가 공개(publication)를 커밋하면 신호를 보낸다. 보내는 곳은 커밋이 성공한 뒤 한 곳이다. 채널은 버퍼 1로 합친다. 블로킹하지 않는다(`OutboxBus.Notify`와 같은 모양, `outboxbus.go:81-91`).
- 지금 50ms 폴링 세 곳(`summary.go:72,155`, `worker.go:160`)을 `Waker.Wait(ctx, 50*time.Millisecond)`로 바꾼다. 최대 대기를 같게 두므로 최악의 지연은 현행과 같고 평균이 줄어든다. 폴링 간격을 더 늘리는 변경은 이 PR이 아니다.
- 깨움 지연 < 50ms는 목표치이고 게이트가 아니다(검증서 §3 Phase 5).
- 캡처 저장소의 어느 커밋이 "머리가 움직였다"에 해당하는지는 구현 때 `facts.Source.Head`가 읽는 값을 따라 확인한다. 확인 못 했다. 하위 작업 P5-14의 첫 RED가 이를 고정한다.

#### 5.8.3 `LISTEN`/`NOTIFY` (보류)

받는 쪽 설계 제약만 적는다. 구현은 열린 질문 4 뒤에 한다.

- `LISTEN` 연결은 그 프로세스의 `max_conns` 예산 안에서 1개를 산입한다. `ingest`/`all`의 pool4 안에서는 열지 않는다(INV-1).
- 대기 복제본(standby)에는 알림이 전파되지 않는다. 복제본에 붙은 프로세스는 폴링만 쓴다. 시작할 때 `pg_is_in_recovery()`로 확인한다.
- 알림 payload는 비워 둔다(높이만, 8,000바이트 한도 밖). 깨우기만 하고 데이터는 DB에서 읽는다. 알림을 잃어도 폴링이 덮는다.
- 보내는 쪽은 §3의 6번을 따른다. 블록 트랜잭션에 문장을 더하는 변경이므로 사용자 결정 없이는 하지 않는다.
- 프로젝션 워커는 쓰기를 하므로 `api` 역할(읽기 전용)에서 돌 수 없다. 그래서 이 깨움은 프로젝션이 아니라 Phase 6의 `api` 역할 WebSocket 릴레이에 쓰인다.

## 6. 의존성과 선행 조건

### 6.1 Phase 의존

| 의존 | 이유 | 영향받는 하위 작업 |
| --- | --- | --- |
| Phase 0 `v2-p0-5` | `BytecodeSize` 수정. 이 문서는 확인만 한다. | 없음(확인) |
| Phase 1 | `pkg/app`이 쪼개진 뒤 `orderbook.go`, `records.go`, `managed_feed.go`의 위치가 바뀐다. | P5-8, P5-12, P5-14 |
| Phase 2 | `capabilities/wbft` 추출, StableNet 골든 고정. `Block.Geth` 제거의 체인 전용 부분이 기다린다. | P5-7 |
| Phase 3A | `GetReceipts` 등 배치 조회. 이 Phase의 하위 작업은 직접 쓰지 않는다. | 없음 |
| Phase 3B | `schema_migrations`, `SchemaCatalog`, `pkg/query`. | P5-10(DDL 방식), P5-12(카탈로그 훅) |
| Phase 4 | 설계서의 흐름도는 P4를 P5의 선행으로 둔다. Go CL 어댑터는 이 문서의 어떤 하위 작업에도 필요하지 않다. 코드로 확인한 이유가 없어서 선행으로 두지 않는다. | 없음 |

설계서 흐름도(`P4 --> P5`)의 근거를 찾지 못했다. 사용자 판단이 필요하면 열린 질문 9다.

### 6.2 새 외부 의존성

없다. 모두 표준 라이브러리, `go-ethereum/accounts/abi`, `pgx`, 현재 `go.mod`의 것으로 한다. `README` 규칙에 따라 의존성을 추가하지 않는다.

### 6.3 먼저 할 수 있는 일

Phase 3B와 무관하게 시작할 수 있다: P5-1, P5-2, P5-3, P5-4, P5-6(체인 중립 부분), P5-9, P5-14, P5-15.

## 7. 하위 작업 (PR 단위)

PR 하나는 한 묶음만 다룬다. 리팩토링과 기능을 섞지 않는다.

| ID | 내용 | 종류 | 선행 | 규모 |
| --- | --- | --- | --- | --- |
| P5-1 | `ArtifactBag` 코어(`pkg/feature`) | 기능 | 없음 | 소 |
| P5-2 | `dex.trades` Put, `agg.candles`/`agg.timeseries` Get과 저장소 폴백 | 기능 | P5-1 | 중 |
| P5-3 | `featuretest` 다섯 번째 경로(재편성 뒤 재색인), 가방 동치 검사 | 테스트 | 없음 | 소 |
| P5-4 | `token.holders` 기능 | 기능 | P5-1(가방 사용 시) | 중 |
| P5-5 | `internalTransactions`를 `ExecutionCallReader`로 읽기, "수집 안 함" 표시 | 기능 | 열린 질문 2 | 중 |
| P5-6 | `Block.Geth` 제거 a: `token.transfers`, `agg`, `aa` | 리팩토링 | 없음 | 중 |
| P5-7 | `Block.Geth` 제거 b: `wbft`, `systemcontracts` | 리팩토링 | Phase 2 | 소 |
| P5-8 | `feature.Service`와 `dex.orderbook` 이전, 전역 `Attach` 제거 | 리팩토링 | Phase 1 | 소 |
| P5-9 | `declared` v2 컴파일러: `TableSchema`, 타입 매핑, 식별자 검증(DB 없음) | 기능 | 없음 | 중 |
| P5-10 | PostgreSQL `declared_<name>` 생성, 타입 있는 쓰기, `undo_by_height`, 포트 계약 | 기능 | P5-9, 3B(DDL 방식) | 대 |
| P5-11 | v2 진화와 재빌드(`PartEvolver`, `PartRebuilder` 동치) | 기능 | P5-10 | 중 |
| P5-12 | `records.attached` 제거(DI), 카탈로그 등록 훅 | 리팩토링 | P5-10, Phase 1 | 소 |
| P5-13 | Pebble fail-closed, v2 명시 설정 | 기능 | P5-10 | 소 |
| P5-14 | `pkg/projection` 레지스트리, 기존 세 워커 이전 | 리팩토링 | Phase 1 | 중 |
| P5-15 | 깨움 신호(`Waker`), 50ms 폴링 세 곳 대체 | 기능 | P5-14 | 중 |
| P5-16 | opt-in `LISTEN`, `NOTIFY` 발행 | 보류 | 열린 질문 4, 5 | - |
| P5-17 | `x/stablenet/systemcontracts` 축소 | 보류 | Phase 2, 열린 질문 7 | - |

각 하위 작업은 [checklist.md](checklist.md)의 같은 번호 절을 따른다.

## 8. RED와 GREEN

### 8.1 게이트 (머지를 막는 것)

검증서 §3 Phase 5에 맞춰 정정했다(정정 1).

1. **가방 경로 동치.** 가방 경로와 저장소 폴백 경로가 같은 입력에서 바이트까지 같은 키 공간을 만든다. `featuretest`의 다섯 경로 모두 통과한다(`RequireDeterministic` 네 경로와 재편성 경로).
2. **읽기 제거.** `agg`가 가방에서 받는 블록에서 `ListDexTradesInBlock` 호출 횟수가 0이다. 호출 횟수를 세는 저장소 래퍼로 확인한다.
3. **대기열 비움 횟수 기록.** 블록당 비움 횟수를 전후로 기록한다. 줄어드는 것이 기대이고 0은 요구하지 않는다. 숫자는 `validation.md`에 쓴다(게이트 아님).
4. **`token.holders`.** 처리 뒤 재시작, 재편성에서 잔액과 보유자 수 드리프트가 0이다.
5. **Tier 2.** `declared_<name>`의 생성, 타입 매핑, 범위와 정렬 조회, 코어 테이블과의 SQL JOIN, 확장과 재빌드, 128블록 재편성 되돌리기. 모두 PostgreSQL 테스트다.
6. **Pebble fail-closed.** v2를 켠 설정이 Pebble에서 시작 오류를 낸다. v1 설정은 변함없이 돈다.
7. **Tier 3.** 신호로 프로젝션이 깨어나 완료한다. 신호를 막은 폴백 경로(`max` 대기)도 완료한다. 워커 재시작과 중복 전달에서 같은 출력이 나온다. 깨움 지연은 기록만 한다.
8. **연결 예산.** 새 풀이나 연결을 만들지 않는다. 프로젝션과 선언 테이블 쓰기는 기존 풀과 part2 안에 있다.

### 8.2 RED 우선 목록

| RED 테스트 | 실패해야 하는 현행 동작 |
| --- | --- |
| `agg.candles`가 가방에서 받은 목록을 쓴다 | 현재는 저장소를 읽는다. 읽기 횟수 > 0 |
| 가방 없는 백필에서 같은 결과 | 가방 도입 후 폴백을 빼먹으면 `agg`가 거래를 놓친다 |
| 빈 목록과 "없음"의 구분 | `dex.trades`가 거래 0건일 때 `agg`가 쓸데없이 읽는다 |
| 재편성 뒤 재색인 결과가 처음과 같다 | `RequireDeterministic`에 이 경로가 없다 |
| `token.holders` 전송 뒤 잔액 | 지금은 기록하는 코드가 없어서 `GetTokenHolders`가 빈 결과다 |
| 재편성 뒤 `token.holders` 복원 | 새 기능이라 아직 없다 |
| 실행 모드 `internalTransactions` | 지금은 항상 빈 목록이다 |
| `declared` 범위 조회, SQL JOIN | 해시 일치 조회뿐이다 |
| 이벤트 인자 이름이 고정 열과 충돌 | 컴파일 단계 검사가 없다 |
| `string` 인자에 NUL | v2 삽입 실패로 색인이 멈춘다 |
| v2를 Pebble에서 켜기 | 조용히 v1로 동작한다 |
| 프로젝션 신호 | 신호가 없어서 평균 지연이 폴링 간격의 절반이다 |
| 알 수 없는 프로젝션 이름 | `Supported` 하드코딩 |

### 8.3 명령

```
go test -race ./pkg/feature/... ./pkg/declared/... ./pkg/projection/... ./internal/features/... ./internal/projection/...
make test-postgres
make test-examples
GOMAXPROCS=1 go test -race -count=200 -run '^(Test<신규 동시성 케이스>)$' ./pkg/projection/...
```

신규 동시성 코드는 `Waker`와 레지스트리뿐이다. 그 케이스만 `-run`으로 지정한다. 패키지 전체 200회는 돌리지 않는다.

## 9. 불변 계약 확인

| 계약 | 이 Phase에서 지키는 방법 |
| --- | --- |
| INV-1 풀 | 새 풀과 새 연결이 없다. `LISTEN`은 보류이고 허용하더라도 pool4 밖이다. `declared_<name>` 쓰기는 기존 블록 트랜잭션 안이다. |
| INV-2 RPC5 | 이 Phase는 노드를 새로 부르지 않는다. 내부 트랜잭션은 노드 trace RPC가 아니라 저장된 프레임을 읽는다. |
| INV-3 | 호출 프레임을 두 번째 잔액 투영으로 쓰지 않는다. |
| INV-4 | 프로젝션은 공개된 사실만 읽는다. 완료, ACK, GC 권한이 없다. |
| INV-5 | 새 `BeginBlock` 호출이 없다. 모든 쓰기는 기존 writer 명령 안이다. |
| INV-6 | 모든 값은 바인딩. 식별자는 화이트리스트와 인용. `declared` DDL도 같은 규칙이다. |
| INV-7 | `pkg/declared`와 `pkg/projection`은 `x/<chain>`을 import하지 않는다. |
| INV-8 | 실제 노드, 피어, 운영 DB 접속이 없다. 성능 측정은 구조 수치만 쓴다. |

## 10. 열린 질문 (판단이 필요한 것)

1. **`token.holders` 기본값.** 이벤트로 계산한 잔액은 실제 잔액과 다를 수 있다. 기본을 꺼 둘까?
   추천: 꺼 둔다. 켠 사람에게만 노출한다. 지금 GraphQL `tokenHolders`가 항상 빈 결과를 내는 상태보다는 낫지만, 틀린 숫자를 내는 쪽이 더 나쁠 수 있다.
2. **내부 트랜잭션의 정본.** 새 쓰기 경로를 만들지 않고 `exec_call_frames`를 읽는 안(§5.5)으로 갈까, 같은 내용을 `internal_transactions`에 한 번 더 쓸까?
   추천: 읽기 경로로 간다. 정본이 하나이고 노드 trace RPC가 필요 없다. 단점은 실행 모드가 아니면 데이터가 없다는 것이다. "수집 안 함"으로 분명히 표시한다. 일반 RPC 모드에서도 필요하면 RPC trace 워커(`CALL_TRACES.md`)가 이미 있다.
3. **`bytes`/`string`/배열 상한.** 선언 테이블의 가변 길이 열에 크기 상한을 둘까? 상한을 넘으면 행을 건너뛰고 센다. 상한은 얼마로 할까(예: `bytes` 64 KiB, 배열 원소 256개)?
   추천: 상한을 둔다. 값은 구현 때 설정으로 받고 기본은 위 값으로 한다.
4. **`LISTEN`/`NOTIFY`.** 보내는 쪽이 ingest 커밋 경로를 바꾼다. 도입할까?
   추천: 이번에는 하지 않는다. 성능 측정이 HOLD라서 커밋 직렬화 비용을 확인할 수 없다. 폴링만으로 `api` 역할은 이미 `poll_interval`(기본 50ms)로 돈다. 측정 해제 뒤에 다시 묻는다.
5. **`projection` 역할.** 프로젝션을 별도 프로세스에서 돌릴 역할을 새로 만들까?
   추천: 만들지 않는다. `all`/`ingest`에서 돌린다. 새 역할은 설정 검증, 멀티체인 제한, 읽기 전용 스토어와의 관계를 모두 다시 정해야 한다.
6. **v1에서 v2로 이전.** 이미 쌓인 `records` 테이블을 v2로 옮길 때 자동 이전할까?
   추천: 자동 이전하지 않는다. v2를 명시 설정으로 켜면 새 테이블이 처음부터 백필된다. 이전 중 실패 시 두 저장소가 어긋나는 위험이 없다. 단점은 백필 시간이 든다는 것이다.
7. **`systemcontracts` 축소.** 설계서 Phase 5에 있으나 Phase 2의 capability 경계가 먼저다. 이번 Phase에서 빼고 Phase 2 뒤에 따로 계획할까?
   추천: 뺀다.
8. **프로젝션 출력 정규화.** `capture_records` JSON을 정규화 테이블로 바꾸는 일은 3B의 정규화와 얽힌다. 이번에 하지 않고 3B 뒤로 미룰까?
   추천: 미룬다. 기존 출력 형식이 `MaxWorkerOutput` 상한과 검증을 함께 갖고 있어서, 바꾸려면 캡처 저장소 계약을 다시 열어야 한다.
9. **설계서의 P4 → P5 선행.** 이 문서의 어떤 하위 작업도 Phase 4를 필요로 하지 않는다. 설계서 흐름도에서 이 간선을 뺄까?
   추천: 뺀다.
