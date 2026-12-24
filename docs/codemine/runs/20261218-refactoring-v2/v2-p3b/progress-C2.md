# P3B-C2: 필터 컬럼 백필 (PG)

## 설계

### 한 단계

`postgres.Store.FillFilterColumns`가 트랜잭션 하나로 다음을 한다.

- `filter_columns_pending`(끝 높이)과 `filter_columns_filled`(진행)를 읽는다. 앞 항목이 없으면 읽기 한 번으로 끝난다.
- 아직 안 본 높이 가운데 행이 있는 가장 낮은 높이부터 시작한다. 높이 1만 개, 표마다 500행을 넘지 않게 자른다. 500행보다 큰 블록은 통째로 채운다.
- `data`를 디코딩해 writer와 같은 함수(`transactionFilterColumns`, `receiptGasUsed`)로 값을 만든다. 표마다 bound `UPDATE` 하나를 실행한다.
- 진행 높이와 디코딩하지 못한 행 수를 `filter_columns_filled`(8바이트 big endian 둘)에 적는다. 끝에 닿고 손상 행이 없으면 두 항목을 지운다.

### undo trigger와 rollback

- `transactions`와 `receipts`는 높이 단위 undo 표다. migration 0012가 `undo_record` trigger를 없앴다. `UPDATE`는 `undo_log`에 아무것도 남기지 않는다.
- `undo_height_guard`는 `indexer.undo = 'on'`일 때만 거절한다. 백필 트랜잭션은 `SET LOCAL indexer.undo = 'off'`다.
- `UPDATE`는 `undo_height`를 바꾸지 않는다. 그 뒤의 rollback은 그 높이의 행을 지금처럼 지운다. 다시 들어온 블록은 쓰기 경로가 채운다.
- 예외가 하나 있다. migration 0012 이전 빌드가 남긴 `undo_log`의 갱신, 삭제 기록은 옛 행을 컬럼 없이 되살린다. 첫 단계 전에 확인하고, 그런 기록이 있는 동안은 채우지 않고 기다린다. 기록은 128블록 뒤에 사라진다.

### 손상 행

디코딩하지 못한 행은 NULL로 두고, 단계마다 표별로 `warn` 로그 한 줄을 남긴 뒤 지나간다. 끝에 닿아도 `filter_columns_pending`을 지우지 않는다. 그래서 `FilterColumnsComplete`는 false이고 지금의 Go 경로가 답한다. 다시 시작하면 쓰기 없이 경고를 한 번 남긴다. 다시 시도하려면 `filter_columns_filled`를 지운다. 매번 처음부터 다시 훑지 않게 하려는 것이다.

### job

- `Fetcher.StartColumnFill(ctx)`가 goroutine 하나를 띄운다. 돌려주는 `stop`은 취소하고 기다린다.
- 단계마다 `Fetcher.Exec` 명령 하나다. 단계 사이에 최소 100ms, 단계가 writer를 잡은 시간 이상 쉰다.
- 실패와 panic은 10초 뒤에 다시 한다. 진행 로그는 1분에 한 번, 마지막에 한 줄이다.
- 선택 port `port.ColumnFiller`를 type assertion으로 얻는다. Pebble은 구현하지 않는다.
- 연결 지점은 `ingestRuntime.Run`(live loop, gap recovery, multi-chain의 각 체인)과 managed feed의 projection loop다. 각각 두 줄이다. managed feed는 fetcher를 닫기 전에 job을 멈춘다.

### C3용 helper

`postgres.Store.FilterColumnsComplete(ctx)`다. false인 동안은 매번 `meta`를 읽고, 한 번 true면 기억한다. 조회를 시작하기 전에 호출한다.

## 계획과 다른 점

- 체크리스트의 "되돌리는 SQL"은 C1이 만들었다. 이번에는 `filter_columns_filled` 삭제를 더했다. 남기면 다시 올렸을 때 행을 건너뛴다. 테스트가 이 항목을 넣고 확인한다.
- 계획의 "진행 높이"에 손상 행 수를 함께 적는다.
- managed feed는 작업 지시에 없지만 연결했다. 빼면 그 DB는 완료되지 않는다.
- rollback이 옛 행을 되살리는 경우(위)는 계획에 없었다.

## RED

`bash scripts/test-postgres.sh -run TestFillFilterColumns ./pkg/storage/postgres`, stub 상태다.

```
--- FAIL: TestFillFilterColumnsUpgrade
--- FAIL: TestFillFilterColumnsSteps
    expected: port.ColumnFillStep{State:1, Rows:16, Height:0x1, End:0x3, Damaged:0x0}
    actual  : port.ColumnFillStep{State:0, Rows:0, Height:0x0, End:0x0, Damaged:0x0}
--- FAIL: TestFillFilterColumnsReorg
--- FAIL: TestFillFilterColumnsBesideIngest
--- FAIL: TestFillFilterColumnsCanceled    Condition never satisfied
--- FAIL: TestFillFilterColumnsDamagedRow
```

`go test ./pkg/fetch -run TestColumnFill`, stub 상태다. `expected: 3 actual: 0`(단계 호출 수) 등으로 실패했다.

`TestColumnFillRunsBesideIngest`(PostgreSQL)는 `ingestRuntime`의 호출을 빼면 `Condition never satisfied`와 NULL 행 22개로 실패했다.

## 검사와 결과

| 검사 | 결과 |
| --- | --- |
| PostgreSQL `-race`: `pkg/app`의 column fill, managed, port 비교, reindex, reorg 이름 선택 | 통과, 241초 |
| PostgreSQL `-race`: `pkg/storage/postgres`의 fill, filter 컬럼 | 통과 |
| `-race -count=200 -run '^TestColumnFill' ./pkg/fetch`, `GOMAXPROCS=1`과 기본값 | 통과 |
| `gofmt -l`, `go build ./...`, `go vet ./...` | 문제 없음 |
| `go test -race -count=1` `pkg/fetch`, `pkg/core/port`, `pkg/storage/postgres`(DB 없이), `pkg/app`(Pebble) | 통과 |
| `make lint` (go1.26.8) | 0 issues |
| `make check-ast` | 새 위반 0 |
| `scripts/check_docs.py`, `git diff --check` | 통과 |
| 골든 | `store-methods.txt`에 메서드 2개를 의도해서 더했다. 다른 골든은 고치지 않았다 |

## 확인하지 않은 것

- 큰 DB에서 걸리는 시간, 수집 지연에 주는 영향, `UPDATE`가 남기는 dead tuple은 측정하지 않았다.
- managed feed에서 job이 실제로 행을 채우는 것을 보는 테스트는 없다. 기존 managed 테스트가 통과하는 것만 확인했다.
- multi-chain에서 채우는 테스트는 따로 없다. 체인마다 같은 `ingestRuntime`을 쓴다.

## 리뷰 뒤 고친 것

- `filter_columns_filled`가 남은 DB를 다시 올리면 앞쪽 행을 건너뛰고 완료로 표시했다(재현). migration 26이 이 항목을 지운다. 이 migration은 아직 릴리스에 없다.
- 다른 세션이 옛 행을 잠그면 writer가 끝없이 기다렸다. 단계의 `lock_timeout`은 1초이고, 실패한 단계는 10초 뒤에 다시 한다.
- 손상 행마다 한 줄이던 로그를 단계마다 표별 한 줄로 줄였다.
- C3는 조회할 스냅샷을 열기 전에 `FilterColumnsComplete`를 불러야 한다.
