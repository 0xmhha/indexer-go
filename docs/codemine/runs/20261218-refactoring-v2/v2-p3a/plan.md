# V2-P3A: PostgreSQL Store 분해와 배치 조회 (행위 보존)

기준 main `1d6f8ee`, 브랜치 `docs/v2-implementation-specs`. 상위 문서는 [설계서 5.3·6·7](../../../../analysis/refactoring-v2-design.md)과 [검증서 2·3·5](../../../../analysis/refactoring-v2-verification.md)다. 작업 규칙은 [보드 README](../README.md)를 따른다.

이 작업은 이번 차수에 구현한다. 저장 형식, 스키마, 포트 시그니처, 외부 관찰 결과를 바꾸지 않는다. 바뀌는 것은 코드 배치와 SQL 왕복 수뿐이다.

## 1. 목표와 범위

| 항목 | 하는 일 |
| --- | --- |
| A. 배치 조회 | `GetTransactions`, `GetReceipts`를 `ANY($1)` 쿼리 하나로 바꾼다 |
| B. 단건 `Exec` 통일 | 결과를 읽지 않는 단건 `Exec`를 쓰기 대기열로 보낸다 |
| C. Store 분해 | `*postgres.Store`를 `Pool4Coordinator`와 Aggregate Repository로 나눈다. 호출부는 그대로 `*Store`를 쓴다 |
| D. 증명 도구 | 쿼리 수를 세는 tracer, 메서드 집합 고정 테스트, 풀 개수 AST 게이트를 추가한다 |

범위 밖은 다음과 같다.

- 스키마, 마이그레이션, 컬럼 승격, 파티셔닝(3B).
- 86개 포트 인터페이스 정리와 `.(port.X)` 단언 제거. 설계서가 "Facade 기간 동안 유지"라고 정했다.
- `pkg/query`, `QueryEngine`, `CapabilityRepo`, `DeclaredRepo`, `AnomalyRepo`.
- Pebble 구현. 이 작업은 `pkg/storage/postgres`만 고친다.

## 2. HEAD에서 확인한 사실

모든 줄 번호는 `1d6f8ee` 기준이다. 구현자는 착수 때 `git rev-parse HEAD`로 기준이 같은지 먼저 확인한다.

### 2.1 Store 규모

- 설계서는 "62개 파일, 306메서드"라고 쓴다. 실측도 비테스트 `.go` 62개, `func (s *Store)` 306개로 같다(`grep -c '^func (s \*Store)'`). 이 가운데 공개 259개, 비공개 47개다. 다른 수신자 이름으로 `*Store` 메서드를 만든 곳은 없다.
- 비테스트 코드는 11,122줄이다. 테스트 파일은 `*_test.go` 54개다.
- `Store` 구조체는 `store.go:56-81`에 있다. 필드는 `pool`, `executionMode`, `schema`, `readOnly`, `writable`, `queryMu`, `queryReader`, `queryClosing`, `orphanRetention`, `logger`, `tokenFetcher`, `genesisMu`, `genesisSource`, `genesisTried`다.
- 풀은 `Open`에서 단 한 번 만든다(`store.go:111`, `pgxpool.NewWithConfig`). 저장소 전체에서 비테스트 코드의 `pgxpool.New*` 호출은 이 한 곳뿐이다.
- 호출부는 세 갈래다. `pkg/app/store.go:23`이 `storage.Storage = (*postgres.Store)(nil)`을 단언한다. `internal/executionops`, `cmd/indexer-inspect`가 `*postgres.Store`를 직접 쓴다. 나머지는 포트 단언(`.(port.X)`)으로 받는다. 비테스트 `.(port.` 사용은 120곳이다(설계서의 118과 2 차이. 같은 grep을 쓰지 않았을 뿐 판정에 영향이 없다).

### 2.2 메서드 분포

파일 기준으로 묶은 값이다. 합이 306이다.

| 묶음 | 파일 | 메서드 수 |
| --- | --- | --- |
| 실행(execution) | `exec_*.go` 31개 파일 | 70 |
| 블록·거래·영수증 | `blocks.go` 26, `block_window.go` 1, `indexing.go` 1 | 28 |
| 로그 | `logs.go` | 7 |
| 주소·토큰·잔액 | `address.go` 18, `historical.go` 20, `tokens.go` 14 | 52 |
| 계정 추상화 | `userop.go` 25, `setcode.go` 17, `module.go` 11 | 53 |
| DEX·집계·레코드 | `dex.go` 17, `agg.go` 6, `records.go` 4 | 27 |
| 아웃박스·리오그 | `outbox.go` 6, `reorg.go` 10 | 16 |
| 컨트랙트(ABI, 검증, 검색) | `contracts.go` | 13 |
| KV·기능 상태 | `kv.go` | 9 |
| 캡처·내구성·용량 | `capture.go` 7, `projection_durability.go` 1, `capacity.go` 2 | 10 |
| 코어(조립·풀) | `store.go` 7, `assembly.go` 9, `query_reader.go` 1, `migrate.go` 2, `pending.go` 2 | 21 |

### 2.3 묶음 사이의 호출 관계

`s.<메서드>(` 호출을 묶음별로 세어 다른 묶음의 메서드를 부르는 곳을 뽑았다(정규식 스크립트, 구현자가 같은 방식으로 다시 만든다). 묶음 사이 호출은 적다.

| 호출하는 쪽 → 호출되는 쪽 | 건수 | 메서드 |
| --- | --- | --- |
| 실행 → 블록 | 12 | `GetBlock`, `GetLatestHeight`, `SetBlock`, `SetLatestHeight`, `SetReceipt`, `metaUint` |
| 아웃박스·리오그 → 블록 | 8 | `GetBlock`, `GetLatestHeight`, `GetReceipt`, `exists`, `metaUint`, `setMetaUint` |
| 주소·토큰 → 블록 | 5 | `GetLatestHeight`, `blockWhere`, `exists`, `metaUint` |
| 코어 → 실행 | 5 | `executionReadBound`, `loadExecutionMode` |
| 코어 → 주소·토큰 | 2 | `HasBalanceRecord`, `SetBalance` |
| 컨트랙트 → 계정 추상화 | 2 | `count` |
| 실행 → 로그 | 2 | `GetLogsByBlock`, `IndexLogs` |
| 주소·토큰 → 실행 | 2 | `executionBalance`, `executionBalanceHistory` |
| 컨트랙트, KV → 블록 | 1+1 | `exists` |
| 실행 → 아웃박스·리오그 | 1 | `archiveOrphan` |
| 로그 → 블록 | 1 | `GetLatestHeight` |

거의 모두 두 종류다. 하나는 `exists`, `metaUint`, `setMetaUint`, `count` 같은 범용 도우미다. 이것들은 코어(Coordinator)로 올린다. 다른 하나는 `GetBlock`, `GetLatestHeight`처럼 블록 묶음의 공개 조회다. 이것은 소비 쪽에 작은 인터페이스를 두어 주입한다.

묶음에서 코어로 들어가는 호출은 `q`, `boundTx`, `inTx`, `write`, `writeKey`, `execLater`, `genesisBalance`, `publishGenesisTried`, `resetGenesisTried`뿐이다(총 275건). 이 아홉 개가 Coordinator의 공개 표면이 된다.

### 2.4 N+1

`blocks.go:250-266`의 `GetTransactions`와 `blocks.go:268-282`의 `GetReceipts`는 해시마다 `GetTransaction`(`blocks.go:184`), `GetReceipt`(`blocks.go:204`)을 부른다. 해시 100개면 쿼리 100번이다. 호출부는 `pkg/api/graphql/unbounded_queries.go:147`과 `pkg/api/graphql/resolvers_address.go:129`다.

읽기는 모두 `exec_visible_transactions`, `exec_visible_receipts` 뷰를 지난다(`migrations/0014_execution.sql:197-202`). 뷰가 `exec_control.visible_height`로 걸러 주므로 배치 쿼리도 같은 뷰를 써야 한다.

포트 계약은 `pkg/core/port/core.go:44-47, 54-56`이다. 읽을 수 없는 해시는 nil 항목으로 남기고, 그 오류 중 첫 번째를 부분 결과와 함께 돌려준다. 계약 시험은 `porttest/blocks.go:111-148`의 `BatchReads`, `BatchReadsReportMissing`이다. Pebble 구현(`pkg/storage/pebble_transactions.go:19-44`)이 같은 규칙을 따른다.

### 2.5 단건 Exec와 쓰기 대기열

- 쓰기 대기열은 `pending.go`가 소유한다. `blockTx.queue`(`pending.go:54`)가 쌓고, `flush`(`pending.go:36`)가 `SendBatch` 한 번으로 보낸다.
- `pendingTx`(`pending.go:28`)는 `Exec`, `Query`, `QueryRow` 앞에서 항상 `flush`를 먼저 부른다(`pending.go:61-78`). 그래서 블록 트랜잭션 안의 읽기는 자기 쓰기를 본다(`TestQueuedWritesReadTheirOwn`, `pending_test.go:17`).
- `execLater`(`pending.go:89`)가 대기열 진입점이다. 블록 트랜잭션이 없으면 풀에서 바로 실행한다.
- `inTx`(`store.go:212`)는 블록 트랜잭션이 묶여 있으면 `tx.q()`(곧 `pendingTx`)를 `fn`에 주고, 없으면 자기 트랜잭션을 연다.
- 설계서가 말한 `queueExec`라는 함수는 HEAD에 없다. 가장 가까운 기존 코드는 `sendBatch`(`blocks.go:442-466`)의 `q.(pendingTx)` 분기다. 이 분기와 같은 방식으로 새 도우미를 만든다.

문제는 `pendingTx.Exec`가 대기열을 먼저 비운다는 점이다. 결과를 읽지 않는 단건 `q.Exec`가 사이에 끼면 그때마다 배치가 끊긴다.

## 3. 설계

### 3.1 구조

같은 `postgres` 패키지 안에서 타입만 나눈다. 하위 패키지로 옮기지 않는다. 비공개 도우미를 공유하고, `*postgres.Store`의 import 경로를 지키기 위해서다.

```go
// Pool4Coordinator owns the one pool and the state every repository shares.
type Pool4Coordinator struct {
    pool *pgxpool.Pool                // 풀은 여기에만 있다
    schema string; readOnly bool; writable []string
    executionMode atomic.Bool
    queryMu sync.Mutex; queryReader *reservedQueryReader; queryClosing bool
    orphanRetention atomic.Uint64
    logger *zap.Logger
    tokenFetcher port.TokenMetadataFetcher
    genesisMu sync.Mutex; genesisSource port.BalanceSource; genesisTried map[common.Address]bool
}

type BlockRepo struct{ *Pool4Coordinator }
type TxReceiptLogRepo struct{ *Pool4Coordinator; blocks blockReader }
// AddressRepo, TokenRepo, AARepo, DexAggRepo, ExecutionRepo, OutboxRepo ...

// Store is the facade. Embedding promotes every repository method, so the
// exported method set and the import path do not change.
type Store struct {
    *Pool4Coordinator
    *BlockRepo; *TxReceiptLogRepo; *AddressRepo; *TokenRepo; *AARepo
    *DexAggRepo; *ExecutionRepo; *OutboxRepo; /* + 아래 3.2의 추가 후보 */
}
```

이 구조를 고른 이유는 세 가지다.

1. 메서드 본문의 수신자 이름을 `s`로 유지하면 `s.q(ctx)`, `s.write()` 같은 호출이 그대로 컴파일된다. 본문 diff가 수신자 줄 하나로 끝난다.
2. 임베딩 승격 덕분에 `*Store`의 공개 메서드 집합이 같다. `var _ port.X = (*Store)(nil)`, `pkg/app/store.go:23`, 118~120곳의 타입 단언이 그대로 성립한다.
3. 같은 이름의 메서드가 두 저장소에 있으면 선택자 모호성 오류로 컴파일이 실패한다. 중복 정의를 컴파일러가 잡아 준다.

단점도 있다.

- 임베딩은 겉으로 분해일 뿐이다. 호출부 의존은 그대로라서 "86개 인터페이스 정리"는 후속 단계의 몫이다.
- 저장소가 `*Pool4Coordinator`를 임베딩하므로 어느 저장소든 `pool`에 직접 닿을 수 있다. 규율은 AST 게이트로 강제한다(5.2의 `TestRepositoriesDoNotTouchPool`).
- 저장소 간 호출을 인터페이스로 주입하면 조립 코드가 `newStore`에 모인다.

### 3.2 설계서 목록과 다른 점

설계서의 3A 저장소는 `BlockRepo`, `TxReceiptLogRepo`, `AddressRepo`, `TokenRepo`, `AARepo`, `DexAggRepo`, `ExecutionRepo`, `OutboxRepo` 여덟 개다. HEAD의 메서드를 여기에 다 넣을 수 없다. 아래 네 묶음(총 41개)이 어디에도 속하지 않는다.

| 묶음 | 메서드 수 | 제안 |
| --- | --- | --- |
| 컨트랙트(ABI, 검증, 검색, `CountAddressTransactions`) | 13 | `ContractRepo`를 추가한다 |
| KV·기능 상태 | 9 | `KVRepo`를 추가한다 |
| 캡처·내구성·용량 | 10 | `CaptureRepo`를 추가한다 |
| 리오그(`reorg.go`) | 10 | `ReorgRepo`를 추가한다. 설계서의 `OutboxRepo`는 `outbox.go` 6개만 맡는다 |

새 이름을 만들지 않고 가장 가까운 저장소에 넣는 대안도 있다. 이 경우 `AddressRepo`가 컨트랙트까지 맡아 비대해지고, `OutboxRepo`가 리오그의 `RollbackTo`(모든 표를 건드린다)를 품게 된다. 추천은 이름을 늘리는 쪽이다. 오케스트레이터가 확정해 주면 3A-5 착수 전에 이 절을 고친다.

### 3.3 저장소별 파일과 메서드 배정

한 파일이 두 저장소에 걸치는 경우는 `blocks.go`와 `address.go`뿐이다. 나머지는 파일 단위로 옮긴다. 구현자는 2.3의 호출 매트릭스를 다시 만들어 배정을 검증한다.

| 저장소 | 파일 |
| --- | --- |
| `Pool4Coordinator` | `store.go`(`q`, `boundTx`, `write`, `writeKey`, `inTx`, `Close`, `BeginBlock`), `config.go`, `query_reader.go`, `pending.go`(`execLater`와 `blockTx`), `migrate.go`, `observe.go`, `read_observe.go`, `query_io.go`, `transaction_io.go`, `page.go`, `assembly.go`의 설정자(`SetLogger`, `Compact`, `SetTokenMetadataFetcher`, `SetGenesisBalanceResolver`, `ClearChainData`), `exec_read.go`의 `loadExecutionMode`, `executionReadBound`, 범용 도우미 `exists`, `count`, `metaUint`, `setMetaUint` |
| `BlockRepo` | `blocks.go`의 `SetBlock`, `GetBlock*`, `blockWhere`, `GetBlocks`, `Has/DeleteBlock`, `Get/SetLatestHeight`, `block_window.go`, `indexing.go` |
| `TxReceiptLogRepo` | `blocks.go`의 거래·영수증 메서드(`SetReceipt`, `GetTransaction(s)`, `GetReceipt(s)`, `GetReceiptsByBlock*`, `GetMissingReceipts`, `HasTransaction`, `HasReceipt`), `logs.go` |
| `AddressRepo` | `address.go`, `historical.go`, `PrefetchBalances`(`pending.go`), `genesisBalance` 등 `assembly.go`의 genesis 도우미, `blocks.go`의 `AddTransactionToAddressIndex`, `GetTransactionsByAddress*` |
| `TokenRepo` | `tokens.go` |
| `AARepo` | `userop.go`, `setcode.go`, `module.go` |
| `DexAggRepo` | `dex.go`, `agg.go`, `records.go` |
| `OutboxRepo` | `outbox.go` |
| `ReorgRepo` (추가) | `reorg.go` |
| `ContractRepo` (추가) | `contracts.go` |
| `KVRepo` (추가) | `kv.go` |
| `CaptureRepo` (추가) | `capture.go`, `projection_durability.go`, `capacity.go` |
| `ExecutionRepo` | `exec_*.go`(`exec_read.go`의 두 도우미는 Coordinator) |

### 3.4 소유자(owner) 포인터 이동

여러 곳이 "이 컨텍스트가 내 Store 것인지"를 포인터 비교로 판단한다. 저장소가 나뉘어도 이 판단은 하나의 Coordinator 기준이어야 한다. 그렇지 않으면 `BeginBlock`이 만든 컨텍스트가 다른 저장소 메서드에서 무시되어 트랜잭션 밖으로 쓰기가 샌다.

바꿀 곳은 다음과 같다. 모두 `owner *Store`나 `owner: s`, `== s` 비교다.

| 위치 | 내용 |
| --- | --- |
| `store.go:182` | `tx.owner == s` |
| `store.go` `BeginBlock` | `&blockTx{owner: s, ...}` |
| `exec_read.go:30, 74, 83, 94` | `v.owner == s`, `executionReadView{owner: s}`, `reader.owner == s` |
| `query_reader.go` | `reservedQueryReader.owner` |
| `exec_raw_deletion.go:20, 131, 152` | `rawDeletionScope.owner` |
| `exec_bootstrap.go:48`, `exec_confirm.go:36`, `exec_control.go:115`, `exec_parts.go:77`, `exec_publish.go:34`, `exec_retention_release.go:55` | `&blockTx{owner: s, ...}` |
| `exec_retention.go:209, 284`, `exec_rewind.go:201`, `exec_state.go:119`, `reorg.go:98` | `&blockTx{owner: s, ...}` (구현 중 추가로 찾은 다섯 곳) |

`owner`의 타입을 `*Pool4Coordinator`로 바꾸고, 비교는 `s.Pool4Coordinator`와 한다. 이 이동은 3A-3에서 메서드를 옮기기 전에 먼저 끝낸다.

### 3.5 저장소 사이 의존

- 범용 도우미는 Coordinator로 올린다.
- 블록 조회가 필요한 저장소(`ExecutionRepo`, `ReorgRepo`, `AddressRepo`)는 소비 쪽 파일에 작은 인터페이스를 선언한다. 예를 들어 `type blockReader interface { GetBlock(ctx, uint64) (*model.Block, error); GetLatestHeight(ctx) (uint64, error) }`다. 조립은 `newStore`가 한다.
- `ExecutionRepo`가 이미 쓰는 패키지 함수(`writeBlockRow`, `writeBlockTransactions`, `sendBatch`)는 저장소 메서드가 아니므로 그대로 둔다.
- 저장소 파일은 `Store`(퍼사드) 타입을 참조하지 않는다.

## 4. 항목별 상세

### 4.1 A. 배치 조회

변경 위치는 `blocks.go:250-282`다. 시그니처는 그대로다.

동작 규칙은 아래와 같다. 하나라도 어기면 `BatchReadsReportMissing`이나 호출부가 깨진다.

1. 입력이 비면 쿼리하지 않고 길이 0인 비nil 슬라이스를 돌려준다(현재도 `make(..., 0)`).
2. 반환 슬라이스 길이는 입력과 같다. 위치는 입력 순서다.
3. 쿼리는 `SELECT hash, data, block_number, tx_index, block_hash FROM exec_visible_transactions WHERE hash = ANY($1)`다. 영수증은 `SELECT tx_hash, data FROM exec_visible_receipts WHERE tx_hash = ANY($1)`다. `$1`은 `[][]byte`다. 문자열을 이어 붙이지 않는다.
4. 같은 해시가 입력에 두 번 나오면 두 위치에 각각 디코딩한 객체를 넣는다(포인터를 공유하지 않는다. 현재도 호출마다 새로 디코딩한다).
5. 못 찾은 위치는 nil이고 오류는 `port.ErrNotFound`다. 디코딩 실패는 그 위치의 오류다. 돌려주는 오류는 입력 인덱스가 가장 낮은 오류다. 현재 루프가 앞에서부터 처음 만난 오류를 돌려주기 때문이다. 쿼리 결과의 행 순서에 기대면 안 된다.
6. 쿼리 자체가 실패하면(연결 끊김, 취소) 모든 위치를 nil로 두고 그 오류를 돌려준다. 현재 루프는 일부만 성공한 채 첫 오류를 돌려줄 수 있다. 일시 실패 때만 달라지고 계약(부분 결과 허용)은 지킨다. 이 차이를 PR 설명에 적는다.
7. 입력이 `maxHashesPerQuery`(상수, 10,000)를 넘으면 잘라 여러 번 쿼리한다. 100개는 항상 한 번이다.
8. 쿼리는 `s.q(ctx)`로 보낸다. 블록 트랜잭션 안에서는 대기열을 한 번 비우고, 예약 읽기 연결이 있으면 그 연결을 쓴다.

한 번의 쿼리는 한 스냅샷을 본다. 현재의 N회 조회는 실행 모드에서 `visible_height`가 호출 도중 올라가면 항목마다 다른 가시 범위를 볼 수 있었다. 배치는 이 틈이 없으므로 같거나 더 일관된 결과다. 일반 RPC 수집 모드는 뷰가 필터를 걸지 않아 차이가 없다.

### 4.2 B. 단건 `Exec` 통일

#### 도우미

```go
// queueExec runs a write whose result is not read inside inTx's fn: queued
// with the block transaction's other writes, or executed in the method's own
// transaction when no block transaction is bound.
func queueExec(ctx context.Context, q querier, sql string, args ...any) error {
    if p, ok := q.(pendingTx); ok { p.t.queue(sql, args...); return nil }
    _, err := q.Exec(ctx, sql, args...)
    return err
}
```

`sendBatch`(`blocks.go:446-452`)와 같은 분기다. 새 외부 의존이 없다. 위치는 `pending.go`다.

#### 대상 지점

결과(`CommandTag`)를 읽지 않는 `q.Exec`만 바꾼다.

| 지점 | 내용 |
| --- | --- |
| `userop.go:112` | `SaveUserOps`의 루프 안 upsert |
| `setcode.go:115` | `SaveSetCodeAuthorizations`의 루프 안 upsert |
| `setcode.go:202` | `IncrementSetCodeStats`의 마지막 upsert(앞의 `QueryRow`는 그대로) |
| `tokens.go:67, 73` | `updateTokenHolder`의 DELETE와 upsert |
| `tokens.go:87` | `addHolderCount` |
| `tokens.go:151` | `ProcessERC20TransferForHolders`의 통계 upsert |
| `address.go:138` | `SaveInternalTransactions`의 DELETE(뒤따르는 `sendBatch`는 이미 대기열이다) |
| `address.go:309, 317` | `SaveERC721Transfer`의 upsert 둘 |

바꾸지 않는 곳은 다음과 같다.

- 결과를 읽는 곳: `blocks.go:54-59`(`tag.RowsAffected()`), `exec_contracts.go:129`, `capture.go:270`.
- 지정 네 파일 밖의 결과 무시 `Exec`: `blocks.go:104`, `module.go:153`, `reorg.go:120, 287, 290`. 설계서의 범위가 네 파일이므로 이번에는 건드리지 않는다. 같은 효과가 날 수 있으니 PR 설명에 후보로 적는다.
- `QueryRow`나 `Query`. 읽기는 대기열을 비워야 한다.

#### 행위 보존 분석

| 관점 | 분석 | 판정 |
| --- | --- | --- |
| 읽기 가시성 | `pendingTx`의 세 메서드가 모두 `flush`를 먼저 부른다(`pending.go:61-78`). 대기열에 있는 쓰기는 다음 문장 앞에서 순서대로 나간다 | 보존 |
| 쓰기 순서 | 한 대기열이 FIFO다. 지금은 `Exec`가 대기열을 비운 뒤 실행되므로 전체 순서가 같다. 단 `flush`는 비울 때 더티 잔액 upsert를 대기열 끝에 붙인다(`pending.go:203-217`). 바꾸는 쓰기와 `balances` 사이에 외래키나 트리거 의존이 없는지 확인했다(`REFERENCES`는 `0013`과 `0018` 이후 실행 표에만 있고 이 대상 표와 무관) | 보존 |
| 오류 시점 | 바뀐다. 이제 제약 위반이나 `undo_height_guard` 예외(`0012_undo_by_height.sql`)는 호출 시점이 아니라 다음 문장이나 `Commit`에서 나온다. 메시지는 `postgres: queued write: %w`로 한 번 감싸지만 pgconn 오류 사슬은 `%w`로 남는다 | 차이. 아래 설명 |
| 오류 후 상태 | 블록 트랜잭션에서 한 문장이 실패하면 트랜잭션은 중단 상태다. 호출 시점이 달라도 블록은 롤백된다. `inTx`가 연 자기 트랜잭션에서는 `queueExec`가 `Exec`로 떨어져 시점이 같다 | 보존 |
| 원자성 | 블록 트랜잭션이 없을 때 다문장 메서드(`SaveERC721Transfer` 등)는 `inTx`가 만든 트랜잭션 안에서 실행된다. `queueExec`는 `execLater`와 달리 풀로 빠지지 않는다 | 보존 |
| 부분 적용 | `fn`이 중간에 실패해도 앞서 대기열에 넣은 쓰기는 블록 트랜잭션 안에 남는다. 지금도 앞 `Exec`는 이미 그 트랜잭션에서 실행됐다. 블록 롤백으로 함께 사라진다 | 보존 |
| 실행 모드 | `inTx`는 `executionReadBound`이면 `ErrReadOnly`(`store.go:213-215`), 읽기 전용이면 `write()` 오류를 돌려준다. 이 검사는 `queueExec` 앞이라 그대로다. 실행 파트는 `apply` 뒤에 `bt.flush`를 직접 부른다(`exec_parts.go:94`) | 보존 |
| 호출 수 | 대기열 문장 둘이 이어지면 왕복이 하나 줄어든다. 읽기 바로 앞에 대기열 문장이 하나뿐이면 왕복 수는 같다(배치 1건 + 읽기 1건 = 기존 `Exec` 1건 + 읽기 1건) | 감소 또는 동일 |

오류 시점이 달라지는 영향은 이렇다. 블록 트랜잭션 안에서 이 쓰기들은 실패하면 항상 블록 전체를 실패시킨다. 호출부가 오류 문자열이나 오류를 낸 메서드 이름에 의존하는지 `grep`으로 확인한다. 특히 `opsguard.Classify`는 SQLSTATE를 `errors.As`로 읽으므로 `%w` 사슬이 유지되면 분류가 같다. `TestExecutionPublicationPostFreshGenerationFenceAndQueuedError`(`scripts/ci_postgres_smoke.py:13`)가 지금도 대기열 오류 경로를 덮는다.

호출 수 이득은 크지 않다는 점을 미리 밝힌다. `tokens.go`는 읽기와 쓰기가 번갈아 나온다. 눈에 띄게 줄어드는 곳은 `SaveUserOps`, `SaveSetCodeAuthorizations`(N건 → 1배치), `SaveInternalTransactions`(DELETE+INSERT → 1배치), `SaveERC721Transfer`(2건 → 다음 읽기나 커밋과 합쳐짐)다. 이 이득을 과장하지 않는다.

## 5. "같은 결과, 더 적은 쿼리"를 증명하는 방법

### 5.1 쿼리 수 계수기

pgx v5.7.5에는 `pgx.QueryTracer`(`Exec`/`Query`/`QueryRow`)와 `pgx.BatchTracer`(`SendBatch`)가 있다(`tracer.go`). 현재 `poolConfig`는 `queryObserver`만 꽂는다(`config.go:38`). `queryObserver`는 `BatchTracer`를 구현하지 않는다.

운영 코드는 바꾸지 않는다. 테스트 도우미가 `poolConfig`로 설정을 만든 뒤 `ConnConfig.Tracer`를 계수 tracer로 바꿔 끼운다.

```go
// countingTracer counts round trips: one per Exec/Query/QueryRow, one per SendBatch.
type countingTracer struct{ roundTrips, statements atomic.Int64 }
// TraceQueryStart: roundTrips++, statements++ (SQL "begin"/"commit"은 센 뒤 제외한다)
// TraceBatchStart: roundTrips++;  TraceBatchQuery: statements++
```

- 이 도우미는 `newStore(pool, schema, opts)`가 필요하다. `Open`이 풀을 만든 뒤 `Store`를 조립하는 부분(`store.go:115`)을 이 함수로 뽑는 일이 3A-0의 첫 단계다.
- 스키마는 `openTestStore`로 먼저 만들고(마이그레이션), 계수 풀은 같은 스키마에 붙는다.
- 측정 구간은 `before := tracer.snapshot()`과 `after`의 차이다. 트랜잭션 `begin`, `commit`, 연결 초기화 문장은 SQL 문자열로 걸러낸다.

기존 `ObserveQueries`(`observe.go:27`)는 읽기만 센다. 배치 왕복은 세지 못하므로 쓰기 쪽 증명에는 위 tracer가 필요하다. 읽기 쪽 증명에는 둘 다 쓸 수 있다.

### 5.2 새 테스트

| 테스트 | 증명하는 것 | RED(착수 전 기대값) | GREEN |
| --- | --- | --- | --- |
| `TestGetTransactionsOneRoundTrip` | 해시 100개 `GetTransactions`의 SELECT가 1회 | 100 | 1 |
| `TestGetReceiptsOneRoundTrip` | 위와 같음. 영수증 | 100 | 1 |
| `TestBatchReadsMatchLoop` | 같은 데이터에서 배치 결과가 기존 루프 구현(테스트 안의 참조 구현)과 항목별로 같다. 중복 해시, 누락, 디코딩 실패(손상된 `data`), 빈 입력, 10,001개 입력을 포함한다 | 해당 없음(참조와 비교) | 일치 |
| `TestBatchReadsFirstErrorByIndex` | 누락과 디코딩 오류가 섞이면 입력 인덱스가 가장 낮은 오류를 돌려준다 | 해당 없음 | 통과 |
| `TestSingleWritesShareOneBatch` | 블록 트랜잭션 안에서 `SaveUserOps` 10건, `SaveSetCodeAuthorizations` 10건, `SaveInternalTransactions`, `SaveERC721Transfer` 5건을 부르고 `Commit`할 때 쓰기 왕복이 대기열 한 배치로 끝난다 | 건수만큼 | 1 |
| `TestQueueExecReadsOwnWrites` | 대기열에 넣은 쓰기를 같은 트랜잭션의 다음 읽기가 본다 | 해당 없음 | 통과 |
| `TestQueueExecOutsideBlockTxIsAtomic` | 블록 트랜잭션 밖에서 `SaveERC721Transfer` 둘째 문장이 실패하면 첫 문장도 남지 않는다 | 해당 없음 | 통과 |
| `TestQueueExecErrorFailsCommit` | 대기열 안 쓰기가 실패하면 `Commit`이 실패하고 아무것도 남지 않는다. `errors.As(*pgconn.PgError)`로 SQLSTATE가 보인다 | 해당 없음 | 통과 |
| `TestStoreMethodSetUnchanged` | `reflect`로 `*Store`의 공개 메서드 이름·시그니처를 `testdata/store-methods.txt`와 비교한다. 3A-0에서 HEAD 기준으로 생성하고 이후 수정하지 않는다. 259개 | 해당 없음 | 동일 |
| `TestOnlyOnePoolIsCreated` | AST로 `pkg/storage/postgres`의 비테스트 코드에서 `pgxpool.New*` 호출이 `store.go`의 한 곳뿐임을 확인한다 | 해당 없음 | 1건 |
| `TestRepositoriesDoNotTouchPool` | AST로 저장소 파일(Coordinator 파일 제외)이 `.pool`을 직접 참조하지 않음을 확인한다. 현재 직접 참조 목록을 3A-3에서 세어 허용 목록으로 고정한다(실행 파트 파일의 `s.pool.Begin`, `MaxConns` 검사 포함) | 해당 없음 | 허용 목록과 동일 |

`TestBatchReadsMatchLoop`의 "기존 루프 구현"은 테스트 파일에 옛 코드를 복사해 둔다. 3A-1이 머지된 뒤에도 남겨 회귀 기준으로 쓴다.

테스트 이름 `TestPool4NonStarvationUnderQueryEngine`은 이 작업에서 만들지 않는다(6장).

### 5.3 같은 결과임을 보이는 게이트

변경 전후에 아래가 모두 같은 기댓값으로 통과해야 한다. 기댓값 파일을 고치는 diff가 있으면 그 PR은 반려한다.

- `porttest.Run`(`pkg/storage/postgres/contract_test.go:12`). `porttest/porttest.go:57-72`의 계약 목록 전체를 PostgreSQL에서 실행한다.
- `TestPostgresMatchesPebble`(`pkg/app/postgres_test.go:76`). `evm`, `stablenet` 두 시나리오가 모든 읽기 포트를 비교한다.
- `TestEveryTableIsUndoTracked`(`undo_test.go:69`)와 `TestRollbackRestoresEveryTable`.
- `pkg/app/testdata/golden/keyspace*.txt`, `graphql.json`. 파일 해시가 변하지 않는다.
- `scripts/ci_postgres_smoke.py`의 11개 케이스(`make test-ci-postgres-short`).

## 6. 불변 계약을 지키는 방법

| 계약 | 3A에서 위험한 지점 | 지키는 방법 |
| --- | --- | --- |
| pool4(`MaxConns=4`) | 저장소가 풀을 새로 만들 수 있다 | `TestOnlyOnePoolIsCreated`. `exec_parts.go:24`, `exec_state.go:77`, `exec_control.go:89`, `exec_confirm.go:24`, `exec_publish.go:27`, `exec_rewind.go:52`의 `MaxConns != 4` 검사는 줄 단위로 그대로 둔다 |
| part2 | `semaphore.NewWeighted(2)`는 `pkg/execution/scheduler.go:75`에 있다. 이 패키지 밖이다 | 3A의 diff에 `pkg/execution/`가 없어야 한다(`git diff --stat` 경로 검사) |
| API 예약 1 | `query_reader.go`가 Coordinator로 옮겨진다 | 파일 내용은 변경하지 않고 `owner` 타입만 바꾼다. `TestReservedQueryIOCancellation`, `TestExecutionReadSnapshotUsesReservedFourthSlotAndRejectsWrites`, `TestObservationRuntimeUsesPoolFourAndAPIReservation`이 통과해야 한다 |
| 일곱 writer | `ExecutionRepo` 이동 중 순서가 바뀔 수 있다 | 3A-11은 `exec_*.go`의 본문을 바꾸지 않는다. 수신자와 `owner`만 바꾼다. 이동 전후 `exec_publish.go:93-163`, `exec_parts.go`의 호출 순서를 diff로 확인한다 |
| final canonical → fence → COMMIT → ACK | `exec_publish.go`, `exec_confirm.go` | 같은 방식. 스모크 11개와 `exec_rewind_concurrency_test.go`를 `-race`로 한 번 돌린다 |
| `BeginBlock` 단독 호출자 | `pkg/fetch/writer.go` | `pkg/fetch/writer_test.go`의 AST 테스트. 3A는 `pkg/fetch`를 바꾸지 않는다 |
| 파라미터 바인딩 | 새 SQL이 문자열을 이어 붙일 수 있다 | `sql_security_test.go`. 새 쿼리는 `$N` 바인딩만 쓴다 |

`MaxConns != 4` 검사는 풀 크기가 4가 아니면 실행 쓰기를 거부하는 기존 가드다. 이 검사가 Coordinator 값(`s.pool.Config().MaxConns`)을 같은 식으로 읽는지 확인한다. 값을 다른 곳에 복사해 읽으면 안 된다.

## 7. 하위 작업 순서와 PR 크기

각 PR은 단독으로 컴파일되고 5.3의 게이트를 통과한다. PR 하나는 되도록 메서드 60개 이하, 변경 줄 1,500줄 이하로 자른다. 이동은 파일 이동과 수신자 변경만 하고 본문을 고치지 않는다. 이렇게 해야 `git diff -M`이 이동으로 인식한다.

PostgreSQL 필요 여부의 의미는 이렇다. "필요"는 `scripts/test-postgres.sh`(일회용 컨테이너, Docker 필요) 또는 `INDEXER_TEST_POSTGRES`가 있어야 한다는 뜻이다. 없으면 대부분 테스트가 `t.Skip`된다. Skip을 통과로 보고하지 않는다.

| ID | 내용 | 주요 파일 | PG 필요 | 비고 |
| --- | --- | --- | --- | --- |
| P3A-0 | 증명 도구. `newStore` 추출, `countingTracer`, `TestStoreMethodSetUnchanged`와 `testdata/store-methods.txt`, `TestOnlyOnePoolIsCreated`, RED 테스트 4개(100→1, 쓰기 배치)를 RED 상태로 커밋 | `store.go`, 새 `*_test.go` | 필요 | RED 커밋은 일부러 실패한다. 같은 PR에 GREEN 커밋(P3A-1, 2)을 잇는다 |
| P3A-1 | 4.1 배치 조회 구현. 참조 구현 복사본, `maxHashesPerQuery` 상수 | `blocks.go` | 필요 | RED→GREEN 증거를 `progress.md`에 기록 |
| P3A-2 | 4.2 `queueExec`와 대상 지점 전환 | `pending.go`, `userop.go`, `setcode.go`, `tokens.go`, `address.go` | 필요 | 지점별로 커밋을 나눈다 |
| P3A-3 | Coordinator 추출. 필드 이동, `owner` 타입 변경(3.4), 범용 도우미 이동, `TestRepositoriesDoNotTouchPool` | `store.go`, `exec_*.go`(owner), `query_reader.go`, `pending.go`, `blocks.go`(`exists`, `metaUint`) | 필요 | 메서드는 아직 `*Store`에 둔다. `Store`가 `*Pool4Coordinator`를 임베딩 |
| P3A-4 | `DexAggRepo`(dex, agg, records, 27) | `dex.go`, `agg.go`, `records.go` | 필요 | 묶음 밖 호출이 없다. 첫 이동이라 방식을 확정한다 |
| P3A-5 | `KVRepo`(9), `CaptureRepo`(10) | `kv.go`, `capture.go`, `projection_durability.go`, `capacity.go` | 필요 | `kv.go`의 `exists` 호출은 Coordinator 도우미로 바꾼다. `CaptureRepo`는 `capture_*_test.go`가 `-race`로 통과해야 한다 |
| P3A-6 | `AARepo`(userop, setcode, module, 53), `ContractRepo`(13) | `userop.go`, `setcode.go`, `module.go`, `contracts.go` | 필요 | `count` 도우미는 P3A-3에서 올라가 있다 |
| P3A-7 | `TokenRepo`(14), `AddressRepo`(address, historical + genesis 도우미, 38) | `tokens.go`, `address.go`, `historical.go`, `assembly.go` | 필요 | `genesisBalance`, `executionBalance*` 호출은 소비 쪽 인터페이스로 주입한다. `TestGenesisLookup`, `TestTokenMetadataFetched` 확인 |
| P3A-8 | `TxReceiptLogRepo`, `BlockRepo`(blocks.go 분할, logs, block_window, indexing) | `blocks.go`, `logs.go`, `block_window.go`, `indexing.go` | 필요 | 의존받는 호출이 가장 많은 묶음이라 늦게 옮긴다. `blocks.go`를 두 파일로 가른다(`blocks.go`, `transactions.go`) |
| P3A-9 | `ReorgRepo`(10), `OutboxRepo`(6) | `reorg.go`, `outbox.go` | 필요 | `RollbackTo`는 모든 표를 건드린다. `TestRollbackRestoresEveryTable`, 리오그 E2E |
| P3A-10 | `ExecutionRepo` 1/3: 상태·읽기·가시성(`exec_core`, `exec_control`, `exec_read`, `exec_state`, `exec_visible_state`, `exec_accounts`, `exec_balance`, `exec_storage`, `exec_contracts`, `exec_proofs*`, `exec_blobs*`, `exec_calls`, `exec_call_range`, `exec_consensus`) | `exec_*.go` | 필요 | 본문을 바꾸지 않는다 |
| P3A-11 | `ExecutionRepo` 2/3: 쓰기 파트·공개·확인·되감기(`exec_parts`, `exec_publish`, `exec_confirm`, `exec_bootstrap`, `exec_rewind*`, `exec_reorg_check`) | `exec_*.go` | 필요 | INV-1, INV-4 위험이 가장 크다. 스모크 11개, 동시성 테스트 `-race` 1회 |
| P3A-12 | `ExecutionRepo` 3/3: 보존·수집·원본 삭제(`exec_retention*`, `exec_ingress*`, `exec_raw_*`, `exec_inspection`) | `exec_*.go` | 필요 | |
| P3A-13 | 퍼사드 정리. `Store`는 임베딩과 `Open`/`Close`만 남긴다. 남은 `(s *Store)` 본문 메서드 0건을 AST로 확인. 문서 갱신(`docs/ARCHITECTURE.md`의 Store 설명, 이 작업의 `progress.md`) | `store.go` | 필요 | 새 AST 게이트 `TestStoreIsFacadeOnly` |

P3A-4 이후 PR은 서로 독립이라 순서를 바꿔도 컴파일된다. 의존이 큰 P3A-8을 늦추는 순서만 지킨다. P3A-0, 1, 2, 3은 이 순서를 지켜야 한다. 앞 단계의 테스트 도구와 `owner` 이동이 뒤 단계의 전제다.

PostgreSQL 없이 확인되는 것은 AST 테스트(`TestOnlyOnePoolIsCreated`, `TestRepositoriesDoNotTouchPool`, `TestStoreIsFacadeOnly`), `reflect` 테스트(`TestStoreMethodSetUnchanged`)와 `go build ./... && go vet ./...`뿐이다. 나머지 판정은 모두 PG가 필요하다. Docker가 없는 환경이면 구현자는 보고에 "PG 미실행"을 적고 해당 PR을 REVIEW로 올리지 않는다.

### 7.1 각 PR의 실행 명령

```bash
go build ./... && go vet ./pkg/storage/...
GOTOOLCHAIN=go1.26.8 make lint
./scripts/test-postgres.sh ./pkg/storage/postgres/...
./scripts/test-postgres.sh ./pkg/app -run '^(TestPostgresMatchesPebble|TestGoldenKeyspace|TestGoldenKeyspaceStableNet)$'
make test-ci-postgres-short
go test -race ./pkg/storage/postgres/...        # P3A-3, 10, 11, 12, 13
```

`scripts/test-postgres.sh`는 인자를 그대로 `go test`에 넘기므로(`$pkgs`) `-run`도 쓸 수 있다. 일회용 컨테이너는 스크립트가 만들고 지운다. 다른 프로젝트의 컨테이너와 볼륨은 건드리지 않는다.

새 동시성 코드는 만들지 않는다. 따라서 `-count=200`은 기본으로 요구하지 않는다. 다만 Coordinator의 `queryMu`, `genesisMu`, `executionMode` 접근 경로를 옮기는 P3A-3에서는 `TestReservedQueryIOCancellation`, `TestExecutionReadSnapshotReservedSlotParallelCancelAndRewind`, `TestGenesisLookup`을 대상으로 `GOMAXPROCS=1 go test -race -count=200 -run '^(...)$' ./pkg/storage/postgres` 한 번을 돌린다(보드 README의 "새 동시성 코드" 조건을 안전 쪽으로 해석한 것).

## 8. 위험과 대응

| 위험 | 영향 | 대응 |
| --- | --- | --- |
| 임베딩 승격이 비공개 필드를 가려 테스트가 깨진다 | 컴파일 실패 | 테스트가 쓰는 `s.pool`, `s.boundTx`, `s.execLater`는 Coordinator 필드·메서드라 승격으로 접근된다. P3A-3에서 전체 테스트 컴파일을 먼저 확인한다 |
| 같은 이름 메서드가 두 저장소에 생긴다 | 선택자 모호 | 컴파일러가 잡는다. 도우미 이름은 Coordinator로 올려 한 곳에 둔다 |
| `owner` 비교를 빠뜨린다 | 블록 트랜잭션 밖으로 쓰기가 샌다 | 3.4 표의 모든 지점을 체크리스트에 넣는다. `TestQueuedWritesReadTheirOwn`, `TestQueuedWriteErrorsFailTheCommit`이 잡는다 |
| 배치 읽기가 디코딩 오류 순서를 바꾼다 | 호출부가 다른 오류를 본다 | 4.1의 5번 규칙과 `TestBatchReadsFirstErrorByIndex` |
| `queueExec`가 오류 시점을 늦춰 로그가 달라진다 | 운영자가 보는 메시지 변화 | 4.2의 분석. 설계 문서와 PR 설명에 기록 |
| PR이 커져 리뷰가 어렵다 | 오구현 누락 | 7장 크기 제한. 이동 PR은 본문 변경 금지 |
| `ExecutionRepo` 이동 중 실행 모드 가드 변경 | INV-1, INV-4 위반 | P3A-10~12는 `git diff -M`에서 본문 줄 변경 0을 요구한다 |

## 9. 검증서와 어긋난 점(오케스트레이터 확인 필요)

구현자가 검증서를 그대로 따르면 막히는 곳이다. 이 작업은 아래 판단으로 진행한다.

1. [검증서 3장](../../../../analysis/refactoring-v2-verification.md)의 3A GREEN 기준에 `TestPool4NonStarvationUnderQueryEngine`이 있다. 이 테스트는 HEAD에 없고, `pkg/query`(3B)가 있어야 쓸 수 있다. `grep -rn TestPool4`가 0건이다. 3A에서는 기존 풀 테스트(6장의 표)와 `TestOnlyOnePoolIsCreated`로 INV-1을 증명하고, 이 테스트는 3B에서 만든다.
2. 같은 표의 3B 행이 `TestGoldenPostgresSnapshot`, `TestVisibleHeightFencesDerivedTables`를 요구한다. 둘 다 HEAD에 없다. 3A 범위가 아니다.
3. 설계서는 `queueExec`를 기존 함수처럼 쓴다. HEAD에는 없다(2.5). 이 작업이 새로 만든다.

## 10. 완료 기준(DONE)

- P3A-0~13 PR이 머지됐다.
- 5.3의 모든 게이트가 변경 전후 같은 기댓값으로 통과한다. 골든·스냅샷 파일 diff가 0이다.
- `GetTransactions(100)`, `GetReceipts(100)`의 SELECT가 1회다(RED 100회 증거 포함).
- `TestStoreMethodSetUnchanged`, `TestOnlyOnePoolIsCreated`, `TestStoreIsFacadeOnly`가 통과한다.
- `pkg/execution/`, `pkg/fetch/`, `execwire/`, `x/`, `pkg/core/port/`의 diff가 0이다.
- `progress.md`, `review.md`, `validation.md`가 [검증서 7.1](../../../../analysis/refactoring-v2-verification.md)의 5요소를 담는다. Skip과 PG 미실행 사유를 숫자로 적는다.
- 증명하지 않는 범위를 `validation.md`에 쓴다. 지연 시간 개선은 측정하지 않는다(`PERF-01` HOLD). 줄어드는 것은 쿼리 수뿐이다.
