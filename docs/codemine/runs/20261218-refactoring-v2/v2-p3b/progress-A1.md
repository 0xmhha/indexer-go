# P3B-A1 진행 기록: 범위 조회

## 설계

`pkg/api/graphql/block_chunks.go`의 `scanBlocks`가 높이 범위를 읽는다. 저장소의 `GetBlocks`를 한 번에 최대 64블록씩 호출한다. 두 드라이버에 같은 코드다.

- 호출자는 높이마다 블록 또는 읽지 못한 이유를 받는다. 저장된 블록이 없으면 `port.ErrNotFound`다.
- 구간 읽기가 실패하면 그 구간만 블록 단위로 다시 읽는다. 실패는 그 높이에만 전달한다. 호출자가 멈춘 뒤의 높이는 읽지 않는다.
- 높이마다 컨텍스트 종료를 확인한다.
- 첫 구간 크기는 호출자가 정하고, 다음부터 두 배씩 늘려 64에서 멈춘다.

| 조회 | 첫 구간 | 방향 |
| --- | --- | --- |
| `blocksRange` | 64 | 오름차순 |
| `transactions` 범위 | 64 | 오름차순 |
| `transactions` 범위 없음(`recentTransactions`) | 1 | 내림차순 |

`recentTransactions`는 페이지가 차면 멈춘다. 첫 구간을 1로 두어 최신 블록 하나로 페이지가 차는 경우에는 전과 같이 한 블록만 읽는다. 다음 묶음은 지금까지의 블록당 일치 수로 어림한 남은 필요량을 넘지 않는다. 어림이 계속 낮아도 묶음은 읽은 블록 수의 1/4까지는 커진다. 그래서 `TestUnboundedTransactionsReadOnlyWhatThePageNeeds`의 상한(필요한 블록 수에 2를 더한 값)을 그대로 지킨다. 처음 구현은 두 배씩만 늘려 이 테스트에서 상한 27을 넘는 31블록을 읽었다.

## 계획과 다른 점

- 계획에 없던 `recentTransactions`(`unbounded_queries.go`)도 같은 함수로 바꿨다. 응답과 `scannedThrough`는 그대로다. 문장 수는 10,000블록 탐색에서 최대 10,000개에서 162개로 준다(계산값).
- `transactions` 범위 조회에는 "페이지가 차면 멈춤"을 넣지 않았다. 이 경로는 `totalCount`와 `hasNextPage`를 일치 목록 전체에서 만든다. 일찍 멈추면 응답이 달라진다.
- `earliestLogs`와 `collectLogsFromBlockRange`는 블록이 아니라 receipt를 읽으므로 바꾸지 않았다.
- `resolvers_address.go`의 `blockTime`은 첫 블록과 마지막 블록 두 개를 따로 읽는다. 범위 반복이 아니라서 바꾸지 않았다.
- `indexedTransactions`는 흩어진 높이의 블록 시각을 하나씩 읽는다. 연속 구간이 아니라서 바꾸지 않았다.

## 달라지는 동작

- 응답은 전과 같다. 한 높이가 실패하면 `blocksRange`는 그 블록만 빼고, 범위 `transactions`는 그 높이를 오류에 적는다. 범위 없는 `transactions`는 읽지 않는 높이 때문에 실패하지 않는다.
- 저장소 전체 장애일 때의 비용은 전 방식에 구간당 읽기 1번을 더한 것이다.
- 처음 구현은 `DecodeError`일 때만 다시 읽었다. 리뷰에서 응답이 달라진다고 지적되어 고쳤다. 계획 4절의 "저장소 장애일 때 블록마다 다시 시도하지는 않는다"를 함께 고쳤다.

## 테스트 변경

- `testdata/argument_behavior.txt`: `blocksRange` 7줄에 `GetBlocks` 호출이 더해졌다. 이 테스트의 저장소는 모든 읽기에 실패하므로 그 뒤의 `GetBlock` 나열은 전과 같다.
- `context_scan_test.go`, `execution_timeout_test.go`: 가짜 저장소에 `GetBlocks`를 추가했다.
- `handler_test.go`: 가짜 `GetBlocks`가 끝 높이가 `uint64` 최댓값이면 끝나지 않는 반복이었다. 고쳤다.

## RED

PostgreSQL에서 구현 전에 `TestGraphQLReadsBlockRangesInChunks`를 실행했다.

```
--- FAIL: TestGraphQLReadsBlockRangesInChunks/blocksRange          expected: 2  actual: 100
--- FAIL: TestGraphQLReadsBlockRangesInChunks/transactions_in_range expected: 3  actual: 130
--- FAIL: TestGraphQLReadsBlockRangesInChunks/recent_transactions   expected: 8  actual: 131
```

`block_chunks_test.go`는 구현 전에 `undefined: blockScan`, `undefined: scanBlocks`로 컴파일에 실패했다.

리뷰 뒤 추가한 테스트도 고치기 전에 실패했다.

```
blocksRange drops only that block          expected: 99  actual: 36
a full page does not fail below it         Should be empty, but was [internal error]
the ranged scan names the height           actual: "failed to get block 1: failed to get block 50: down"
the reread stops with the context          expected context canceled, got nil
```

`TestRecentTransactionsStopsAtTheScanLimit`는 기존 동작을 고정한다. `scannedThrough`를 설정하지 않는 변형과 `lowest+1`부터 읽는 변형에서 실패하는 것을 확인했다.

## 검증

| 검사 | 결과 |
| --- | --- |
| `gofmt -l`, `go build ./...`, `go vet ./...` | 통과 |
| `go test ./pkg/api/...` | 통과 |
| `go test -race` `pkg/api/graphql/...` | 통과 |
| PG: 구간 읽기와 receipt 문장 수 테스트 2개 | 통과 |
| `make lint`(go1.26.8) | 0 issues |
| `make check-ast` | 새 위반 0 |
| 전체 short 테스트(`pkg/app` 포함) | 통과 |
| `check_docs.py`, `git diff --check` | 통과 |
| `go test ./pkg/app` 관련 테스트 | 통과 |

## 확인하지 않은 것

- PostgreSQL 전체 테스트 묶음은 실행하지 않았다.
- 실행 시간과 메모리는 측정하지 않았다. 확인한 것은 SQL 문장 수다.
- 새 동시성 코드가 없어 200회 반복 실행은 하지 않았다.
