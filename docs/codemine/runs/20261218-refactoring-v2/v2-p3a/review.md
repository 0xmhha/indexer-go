# V2-P3A 검토 (P3A-0 ~ P3A-2)

검토 대상은 브랜치 `refactor/postgres-batch-lookups`다. 검토 전에 `git rebase main`(main `226c714`)을 했고 충돌 없이 끝났다. 줄 번호는 rebase 뒤의 HEAD 기준이다. 구현자의 기록은 믿지 않고 코드와 실행으로 다시 확인했다.

## 1. 판정 요약

| 항목 | 판정 |
| --- | --- |
| A. 대기열로 옮긴 쓰기 8곳 | OK |
| B. 오류가 드러나는 시점과 롤백 | OK |
| C. 배치 조회 | OK |
| D. 가드 테스트 두 개 | OK (우회 경로 하나는 낮음 등급으로 기록) |
| E. 풀과 연결 사용 | OK |
| F. 문서 | 수정 필요 (낮음, 머지를 막지 않는다) |

막는 결함은 없다. 머지 가능으로 판정한다. 근거는 아래 장과 [validation.md](validation.md)에 있다.

---

## 2. 대기열로 옮긴 쓰기

### 2.1 바뀐 곳

`queueExec`는 `pending.go:223`에 있다. 질의자가 `pendingTx`이면 `blockTx.queue`에 넣고, 아니면 바로 `Exec`한다. 바꾼 곳은 다음과 같다. 계획 4.2의 표와 같다.

| 위치 | 문장 |
| --- | --- |
| `userop.go:112` | `user_operations` upsert(루프) |
| `setcode.go:115` | `setcode_authorizations` upsert(루프) |
| `setcode.go:202` | `setcode_stats` upsert |
| `tokens.go:67`, `tokens.go:73` | `token_holders` DELETE, upsert |
| `tokens.go:87` | `token_holder_stats` 보유자 수 upsert |
| `tokens.go:150` | `token_holder_stats` 전송 수 upsert |
| `address.go:138` | `internal_transactions` DELETE |
| `address.go:309`, `address.go:317` | `erc721_transfers`, `nft_owners` upsert |

결과를 읽는 `Exec`(`blocks.go` 행 수 확인, `exec_contracts.go`, `capture.go`)는 diff에 없다. 지정 파일 밖의 결과 무시 `Exec`(`module.go`, `reorg.go`, `blocks.go`)도 그대로다.

### 2.2 같은 트랜잭션 안의 읽기가 자기 쓰기를 보는가

본다. 근거는 세 가지다.

1. `pendingTx`의 `Exec`, `Query`, `QueryRow`는 모두 `flush`를 먼저 부른다(`pending.go:61-80`). 블록 트랜잭션 안에서 `s.q(ctx)`(`store.go:170`)와 `inTx`의 `fn`(`store.go:226-227`)이 받는 질의자는 항상 `pendingTx`다.
2. 위 표의 일곱 개 표를 읽거나 쓰는 비테스트 코드는 `address.go`, `setcode.go`, `tokens.go`, `userop.go` 네 파일뿐이다(`grep` 결과, `exec_*.go`, `reorg.go`, `outbox.go`에는 없다). 네 파일의 읽기는 모두 `s.q(ctx)`나 `q`를 지난다(`address.go:79,126,194,268,349,382`, `tokens.go:59,160,205,217,299,329,331,349`, `setcode.go:94,161,188`).
3. 대기열을 거치지 않고 원래 `pgx.Tx`를 직접 쓰는 곳은 실행 모드 경로(`exec_accounts.go:159`, `exec_contracts.go:281`, `exec_storage.go:284,295`의 `CopyFrom`)와 `reorg.go:120`의 `undo_block`, `Commit`의 `recordUndo`(`store.go:326-344`, `flush` 뒤)뿐이다. 어느 것도 위 일곱 개 표를 읽지 않는다.

읽기와 쓰기가 번갈아 나오는 함수도 순서가 같다. `ProcessERC20TransferForHolders`(`tokens.go:112-155`)는 받는 쪽 잔액을 읽기 전에 보내는 쪽 쓰기를 `flush`한다. 그래서 보내는 쪽과 받는 쪽이 같아도 읽는 값이 예전과 같다. `IncrementSetCodeStats`(`setcode.go:184-209`)는 블록 시각을 먼저 읽고 마지막에만 쓴다.

### 2.3 `indexer.height`, undo 트리거, `undo_height_guard`

순서가 예전과 같다.

- `SetHeight`(`store.go:285-290`)도 `set_config('indexer.height', ...)`를 대기열에 넣는다. 대기열은 FIFO다. 바뀐 쓰기 W보다 먼저 실행되는 `set_config`는 W를 호출하기 전에 부른 `SetHeight`뿐이다. 예전에는 W의 `Exec`가 대기열을 먼저 비우고 실행됐으므로 같은 집합이다.
- `indexer.undo`는 `BeginBlock`이 바로 실행한다(`store.go:276`). 대기열과 무관하다.
- 일반 수집은 `BeginBlock` 직후 `SetHeight`를 부른다(`pkg/fetch/writer.go:207-211`). 실행 공개는 `apply` 전에 `bt.SetHeight`를 부른다(`exec_publish.go:119`). 실행 파트는 `apply` 전에 `set_config`를 직접 실행한다(`exec_parts.go:74`).
- `erc721_transfers`는 높이 기준 undo 표다(`migrations/0012_undo_by_height.sql:47-50`). `undo_height` 기본값과 `undo_height_guard`는 문장 실행 시점의 `indexer.height`를 읽는다. 위 순서가 같으므로 값과 거부 조건도 같다. 다른 높이의 행을 고치면 예외가 나는 것도 같다. 시점만 다음 문장이나 `Commit`으로 늦어진다.
- 나머지 여섯 표는 트리거 기반 undo 표다(`migrations/0006_reorgs.sql:91-99`). 트리거는 행이 바뀔 때 실행되므로 문장이 대기열에서 나갈 때 기록된다. `Commit`은 `flush` 뒤에 `recordUndo`를 부른다(`store.go:311-318`). 따라서 기록이 높이를 받기 전에 빠지는 일은 없다.

### 2.4 아웃박스와 실행 모드 순서

- 일반 수집의 아웃박스 쓰기(`outbox.go:21-45`)는 `lastOutboxSeq`를 `bt.q()`로 읽으므로 그 앞에서 대기열이 비워진다. 아웃박스와 바뀐 표 사이에 의존은 없다.
- 실행 파트는 `apply` 뒤에 `bt.flush`를 부른 다음 `exec_parts`, `exec_cursors`를 쓴다(`exec_parts.go:94-101`).
- 실행 공개는 `apply` 뒤의 `INSERT INTO exec_publications`(`bt.q().Exec`, `exec_publish.go:131`)가 대기열을 비우고, 이어서 `bt.flush`, `recordUndo`, `fresh`, generation fence, `COMMIT` 순서로 간다(`exec_publish.go:131-158`). 이 순서는 바뀌지 않았다. 대기열 오류는 `fresh` 전에 실패한다(`TestExecutionPublicationPostFreshGenerationFenceAndQueuedError`, `exec_publish_test.go:108`).

### 2.5 한 배치 안의 같은 키

문제없다. pgx 배치는 대기열의 각 항목을 별도 문장으로 순서대로 보낸다. 같은 트랜잭션에서 뒤 문장은 앞 문장의 결과를 본다. `ON CONFLICT DO UPDATE command cannot affect row a second time`(21000)은 한 문장 안의 여러 행에만 해당한다. 바뀐 곳은 모두 한 행짜리 문장이다.

기존 테스트는 같은 키가 한 배치에 두 번 들어가는 경우를 값까지 확인하지 않았다. 그래서 검토용 임시 테스트를 PostgreSQL에서 한 번 돌렸다(커밋하지 않았다). 블록 트랜잭션 하나에 아래를 넣고 커밋한 뒤 값을 읽었다. 결과는 [validation.md](validation.md) 4장에 있다.

- 같은 `(tx_hash, log_index)`, 같은 `(contract, token_id)`의 `SaveERC721Transfer` 두 번
- 같은 해시 두 개를 담은 `SaveUserOps` 한 번
- 같은 `(tx_hash, auth_index)` 두 개를 담은 `SaveSetCodeAuthorizations` 한 번
- 같은 거래의 `SaveInternalTransactions` 두 번(DELETE와 INSERT가 한 대기열에 섞인다)
- 같은 토큰의 `ProcessERC20TransferForHolders` 두 번(`addHolderCount`와 전송 수 upsert가 같은 키로 한 배치에 들어간다)

### 2.6 통계 증가(read-modify-write)

그대로 맞다. `setcode_stats`, `token_holder_stats`의 증가는 Go에서 읽어 더하지 않는다. SQL 안에서 `setcode_stats.as_target_count + EXCLUDED.as_target_count`, `greatest(token_holder_stats.holder_count + $2, 0)`, `token_holder_stats.transfer_count + 1`로 계산한다(`setcode.go:202-208`, `tokens.go:87-90`, `tokens.go:150-154`). 문장 순서가 같으므로 결과도 같다. Go에서 값을 읽어 다시 쓰는 곳(`tokenBalance` 뒤의 `updateTokenHolder`)은 읽기가 대기열을 먼저 비운다.

### 2.7 인자 별칭

대기열은 인자를 나중에 인코딩한다. 호출자가 반환 뒤에 인자를 바꾸면 값이 달라질 수 있다. 바뀐 열 곳의 인자는 `Bytes()` 복사본, `String()` 결과, 정수, `json.Marshal` 결과뿐이다(`numeric`는 `address.go:36`에서 문자열을 돌려준다, `optionalAddr`는 `userop.go:88`에서 복사본을 돌려준다). 호출자 메모리를 가리키는 인자는 없다.

---

## 3. 오류가 드러나는 시점과 롤백

### 3.1 블록 트랜잭션 안

대기열 쓰기가 실패하면 다음 문장이나 `Commit`이 `postgres: queued write: %w`(`pending.go:47`)로 실패한다. 이때 블록은 항상 롤백된다.

- `flush`는 보내기 전에 `t.pending = nil`로 대기열을 비운다(`pending.go:41-42`). 실패한 배치를 다시 보내지 않는다.
- PostgreSQL 트랜잭션은 실패한 문장 뒤로 중단 상태다. 그 뒤 문장은 모두 실패하고 `COMMIT`은 롤백으로 끝난다. 그래서 중간 호출자가 오류를 버려도 부분 커밋은 생기지 않는다.
- `blockTx.Commit`은 `flush` 실패 시 `Rollback`하고 오류를 돌려준다(`store.go:311-314`).
- 일반 수집은 `Commit` 오류를 돌려주고 `committed`를 부르지 않는다(`pkg/fetch/writer.go:241-248`). 커서(`SetLatestHeight`는 같은 트랜잭션의 대기열 쓰기다)와 아웃박스는 함께 롤백된다.
- 실행 공개는 대기열 오류가 `fresh`와 `COMMIT` 전에 나오므로 `defer bt.Rollback()`(`exec_publish.go:35`)으로 끝나고 exact ACK가 없다.
- `%w` 사슬이 남아 `errors.As(*pgconn.PgError)`로 SQLSTATE를 읽을 수 있다(`TestQueueExecErrorFailsCommit`, `42P01`). `opsguard`는 `errors.As`로 SQLSTATE를 읽는다(`internal/opsguard/halt.go:55-59`).

오류 문자열이나 메서드 이름에 기대는 비테스트 코드는 없다(`grep "queued write\|err.Error() ==\|strings.Contains(err.Error()"`). 저장소 밖에서 `pgconn`을 보는 곳은 `internal/opsguard`뿐이다.

### 3.2 블록 트랜잭션 밖

시점과 원자성이 예전과 같다. `inTx`는 블록 트랜잭션이 없으면 `pgx.BeginFunc`로 자기 트랜잭션을 연다(`store.go:229`). 이때 `q`는 `pgx.Tx`라서 `queueExec`가 바로 `Exec`한다. `TestQueueExecOutsideBlockTxIsAtomic`은 옛 동작에서도 새 동작에서도 통과한다(validation.md 3장). 같은 결과라는 뜻이다.

### 3.3 남는 차이 (낮음, 기록만)

- 대기열 오류를 다른 메서드의 읽기가 받는다. 그래서 오류 메시지 앞쪽이 그 메서드의 문맥으로 바뀐다. 예를 들어 `SaveUserOps`의 실패가 `update ERC-4337 stats of block ...: postgres: queued write: ...`로 보일 수 있다. 원인 SQLSTATE는 사슬에 남는다.
- 중간 호출자가 읽기 오류를 버리면 원래 SQLSTATE 대신 `25P02`(중단된 트랜잭션)가 `Commit`에 나온다. 이 경우 `opsguard`가 디스크 가득 참(53100)을 용량 오류로 분류하지 못할 수 있다. 블록 경로에서 읽기 오류를 버리는 호출자는 찾지 못했다. 기존 `execLater`, `sendBatch` 대기열도 같은 성질을 가지므로 이 PR이 새로 만든 위험은 아니다.

---

## 4. 배치 조회

### 4.1 SQL과 바인딩

`GetTransactions`(`blocks.go:287`)와 `GetReceipts`(`blocks.go:328`)는 `exec_visible_transactions`, `exec_visible_receipts` 뷰에 `hash = ANY($1)`, `tx_hash = ANY($1)` 하나를 보낸다. `$1`은 `[][]byte`다(`hashBytes`). 문자열을 이어 붙이지 않는다. 뷰와 열은 단건 `GetTransaction`(`blocks.go:184`), `GetReceipt`(`blocks.go:204`)와 같다.

### 4.2 결과 순서와 누락 보고

예전 루프와 같다.

- 두 표의 기본 키가 `hash`, `tx_hash`다(`migrations/0001_core.sql:26,37`). 뷰는 행을 더하지 않는다(`migrations/0014_execution.sql:197-202`). 그래서 해시마다 행은 0개나 1개다. 맵으로 모아도 `QueryRow`와 같은 행을 고른다.
- 결과는 입력 위치에 넣는다. 없는 위치는 nil이고 `port.ErrNotFound`, 디코딩 실패는 그 위치의 오류다. `firstError`(`blocks.go:365`)는 입력 순서로 처음 만난 오류를 남긴다. 행 순서에 기대지 않는다.
- 같은 해시가 두 번 오면 위치마다 따로 디코딩한다. 포인터를 공유하지 않는다(`TestBatchReadsDuplicatesAreDistinctObjects`).
- 빈 입력은 쿼리하지 않고 길이 0인 비nil 슬라이스를 돌려준다(`TestBatchReadsEmptyInputDoesNotQuery`).
- `TestBatchReadsMatchLoop`는 옛 루프 복사본(`batch_reference_test.go:18-49`)과 항목, 위치, 오류 문자열을 모두 비교한다. 경우는 빈 입력, 중복, 앞·뒤 누락, 누락만, 손상, 누락과 손상의 두 순서, 역순이다.

### 4.3 10,000 경계

`hashChunks`(`blocks.go:255-265`)는 `len > maxHashesPerQuery`일 때만 자른다. 10,000개는 쿼리 하나, 10,001개는 둘이다. `offset`이 덩어리마다 늘어나 위치가 맞는다. `TestBatchReadsSplitLargeInputs`가 9,999번과 10,000번 위치, 왕복 2회를 확인한다. 운영 호출자는 256개(`pkg/api/graphql/unbounded_queries.go:30`)와 최대 10,000개(`pkg/api/graphql/resolvers_address.go:124`)를 보내므로 언제나 쿼리 하나다.

### 4.4 쿼리 실패

쿼리가 실패하면 모든 위치를 nil로 두고 그 오류를 돌려준다(`blocks.go:305-307`, `blocks.go:342-344`). 예전 루프는 일부를 채운 채 첫 오류를 돌려줄 수 있었다. 포트 계약(읽지 못한 항목은 nil, 첫 오류 반환)은 지킨다. 호출자 영향은 다음과 같다.

- `unbounded_queries.go:147`은 오류가 있으면 결과를 버린다. 영향 없다.
- `resolvers_address.go:129`는 오류를 버리고 부분 결과로 보낸 수와 받은 수를 센다. 일시 실패 때 예전에는 일부만 센 값이, 지금은 0이 나온다. 둘 다 틀린 값이고 일시 실패 때만 생긴다. 낮음 등급으로 기록한다. 계획 4.1의 6번 규칙이 이 차이를 이미 허용했다.
- 덩어리가 둘 이상이고 둘째 쿼리가 실패하면 첫째 덩어리의 `ErrNotFound` 대신 쿼리 오류가 나온다. 운영 호출자는 덩어리가 하나라서 닿지 않는다.

한 쿼리가 한 스냅샷을 보므로 실행 모드에서 가시 높이가 호출 도중 바뀌어도 항목마다 다른 범위를 보지 않는다. 같거나 더 일관된 결과다.

---

## 5. 가드 테스트

### 5.1 `TestStoreMethodSetUnchanged`

위반을 잡는다. `testdata/store-methods.txt`의 259개 이름은 main의 `func (s *Store) [A-Z]` 259개와 같다(정렬 후 `diff` 0). 검토 중 `func (s *Store) ReviewProbe() {}`를 임시 파일에 넣자 `+ReviewProbe() ()` diff로 실패했다. 파일을 지운 뒤 다시 통과했다. `reflect`는 승격된 메서드도 세므로 P3A-3 이후의 임베딩에도 맞는 방식이다.

`-update-store-methods` 플래그로 파일을 다시 쓸 수 있다. 이후 PR에서 이 파일의 diff는 리뷰로 막아야 한다(정보).

### 5.2 `TestOnlyOnePoolIsCreated`

위반을 잡는다. 임시 파일에 `pgxpool.New(ctx, "")`를 넣자 `"zz_review_probe.go: pgxpool.New"`가 더해져 실패했다.

한계도 확인했다(낮음). 패키지 이름을 바꿔 가져오면(`pp "github.com/jackc/pgx/v5/pgxpool"`, `pp.New`) 통과한다. 게이트가 식별자 이름 `pgxpool`만 보기 때문이다(`pool_gate_test.go:37`). `pgx.ConnectConfig` 같은 단일 연결도 세지 않는다(`Open`의 스키마 생성 연결, `store.go:99`, 기존 동작). P3A-3에서 `TestRepositoriesDoNotTouchPool`을 만들 때 import 경로(`ImportSpec.Path`)로 판정하도록 고치기를 권한다.

---

## 6. 풀과 연결

- 운영 코드에 새 풀이 없다. `pgxpool.New*`는 `store.go:118` 한 곳이다. `newStore`(`store.go:86`)는 풀을 받기만 한다.
- `openCountingStore`(`counting_test.go`)는 테스트 전용 두 번째 풀(`MaxConns: 4`)을 만들고 `t.Cleanup`에서 닫는다. 운영 `poolConfig`와 `queryObserver`는 그대로다.
- `queueExec`는 연결을 새로 잡지 않는다. 블록 트랜잭션은 원래 자기 연결 하나를 커밋까지 잡는다. 왕복만 줄어든다.
- 배치 조회는 해시마다 연결을 잡던 것을 덩어리마다 한 번으로 바꿨다. 행은 `collectStored`에서 모두 읽고 닫은 뒤 디코딩한다(`blocks.go:373-384`). 그래서 디코딩 동안 연결을 잡지 않는다. 연결을 잡는 총 시간은 줄지만, 한 번 잡는 시간은 최대 10,000행을 읽는 동안으로 늘어난다(정보). 실행 모드의 API 읽기는 예약 연결(`query_reader.go:241`)이나 실행 읽기 뷰(`exec_read.go:143`)를 쓰므로 나머지 슬롯에 영향이 없다.
- `pkg/execution`, `pkg/fetch`, `execwire`, `x/`, `pkg/core/port`, `pkg/app/testdata`의 diff는 0이다(`git diff --stat main...HEAD -- <경로>`). `MaxConns != 4` 검사 6곳도 바뀌지 않았다.

---

## 7. 문서

- `progress.md`의 커밋 해시와 "기준 main `5a986be`"는 rebase 전 값이다. 지금 브랜치는 `226c714` 위에 있고 해시가 모두 바뀌었다(낮음, 수정 필요). 오케스트레이터가 push 전에 고치면 된다.
- 계획 5.2는 `TestBatchReadsMatchLoop`에 10,001개 입력을 넣으라고 했다. 구현은 이 경우를 `TestBatchReadsSplitLargeInputs`로 따로 두고 몇 위치만 본다. 덩어리 경계의 위치 계산은 확인되므로 막지 않는다(정보).
- 계획 5.2의 `TestSingleWritesShareOneBatch` 기대값 "1"은 "호출 구간 0, 커밋까지 2"로 바뀌었다. `Commit`이 대기열 배치와 undo 배치를 따로 보내기 때문이다(`store.go:311-318`). 편차가 `progress.md`에 적혀 있다.

## 8. 범위 밖 관찰

- `undoBlock`(`reorg.go:116-123`)은 롤백 훅을 부른 뒤 원래 트랜잭션으로 `undo_block`을 실행한다. 훅이 대기열에 넣은 쓰기는 `undo_block` 뒤의 `bt.Commit`에서 나간다. 지금 롤백 훅은 `dex.trades`의 읽기(`internal/features/dex/trades.go:95`)와 아웃박스 기록뿐이고, 바뀐 8곳을 부르지 않는다. P3A-9에서 이 순서를 문서로 남기기를 권한다.
- `exec_retention.go:209,284`와 `exec_retention_release.go:55`는 `blockTx`를 묶지만 `apply` 뒤에 `flush`하지 않는다. 그 안에서 대기열 쓰기가 생기면 사라진다. 지금 `apply`는 파일 저널과 보존 정리라서 바뀐 8곳과 무관하다. 기존 성질이다.
