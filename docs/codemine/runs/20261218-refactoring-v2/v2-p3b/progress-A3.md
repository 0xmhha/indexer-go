# P3B-A3 통계의 묶음 읽기

## 설계

- 높이로 읽는 통계는 `internal/storage/history/batches.go`의 `eachHeight`를 함께 쓴다. 대상은 가스 통계 네 개, `TopMiners`, `TokenBalances`다.
- 한 구간은 64높이다. 구간마다 `GetBlocks` 1번과 영수증 1번을 읽는다. 구간 사이와 높이마다 컨텍스트를 확인한다.
- 영수증 구간 읽기는 선택 인터페이스 `history.ReceiptRangeReader`다. PostgreSQL의 `GetReceiptsByBlockRange`가 구현한다. `GetReceiptsByBlockNumber`와 같은 조인을 높이 범위로 1문장에 실행한다.
- 이 인터페이스가 없는 저장소(Pebble)는 전과 같이 높이마다 읽는다. Pebble은 전부터 키를 하나씩 읽어 묶어도 이득이 없다.
- 구간 읽기는 64높이보다 긴 구간을 `port.ErrBatchTooLarge`로 거절한다.
- `int64`의 최댓값을 넘는 높이가 든 구간은 높이별로 읽는다. 컬럼이 `bigint`라 범위 조건이 그 경계를 넘지 못한다.
- 블록이 하나도 없는 구간에서는 영수증을 묻지 않는다.
- 구간 읽기가 실패하면 그 구간만 높이별로 다시 읽는다. 읽지 못한 기록 하나는 전과 같은 높이에만 영향을 준다.
- `AddressStats`는 주소 목록을 256건씩 모은다. 거래와 영수증은 A2의 `readAddressGroup`을 다시 쓴다. 블록 시각은 `port.BlockTimeReader`로 읽는다.
- 묶음에서 빠진 거래, 영수증, 블록 시각은 하나씩 다시 읽는다. 못 읽으면 전처럼 뺀다.
- `AddressStats`의 인자 타입은 `port.BlockReader`에서 `TransactionBatchReader`로 바뀌었다. 두 저장소는 이미 만족한다.
- `*Store`의 메서드 목록에 `GetReceiptsByBlockRange`가 늘었다. `store.go`는 고치지 않았다.
- `NetworkMetrics`는 전부터 1문장이라 그대로다.

## 문장 수

`TestStatisticsReadsUseBatches`의 값이다. 높이 150개, 거래 600건이다.

| 통계 | 전 | 후 |
| --- | --- | --- |
| 범위 가스, 주소 가스, 상위 가스, 상위 거래 수 | 300 | 6 |
| 상위 생성자 | 301 | 7 |
| 토큰 잔액(토큰 없음) | 151 | 4 |
| 주소 통계 | 1803 | 12 |
| 네트워크 지표 | 1 | 1 |

토큰 잔액은 결과의 계약마다 메타데이터를 따로 읽는다. 거래나 영수증 읽기가 아니라서 그대로 두었다.

## 계획과 다른 점

- 작업량 상한은 더하지 않았다. 이 통계들의 응답에는 `scannedThrough`가 없다. 계획 4장은 이 경우 시간 제한만 지키라고 한다.
- "두 드라이버에 같은 코드" 가운데 영수증 구간 읽기는 PostgreSQL만 구현한다.

## 달라질 수 있는 동작

- PostgreSQL의 주소 통계는 블록 시각을 `time` 컬럼에서 읽는다. 블록 본문이 디코딩되지 않아도 첫 거래와 마지막 거래 시각에 들어간다. A2의 `blockTimestamp`와 같다.
- `AddressStats`는 묶음을 처리한 뒤 컨텍스트가 끝났으면 오류를 낸다. 전에는 마지막 거래들을 읽는 중에 끝나면 빠진 값을 오류 없이 낼 수 있었다.
- 메모리에 두는 양은 블록 1개에서 64개, 거래 1건에서 256건으로 늘었다. 상한은 건수이고 바이트가 아니다.
- 실행 모드의 조회 스냅샷은 읽기 트랜잭션 하나다. 그 안에서 SQL 문장이 실패하면 뒤의 개별 읽기도 실패한다.

## RED

고치기 전에 실행한 `TestStatisticsReadsUseBatches`의 실패다.

```
gas_by_range    expected: 6   actual: 300
gas_by_address  expected: 6   actual: 300
top_by_gas      expected: 6   actual: 300
top_by_count    expected: 6   actual: 300
top_miners      expected: 7   actual: 301
token_balances  expected: 4   actual: 151
address         expected: 12  actual: 1803
```

`batches_test.go`의 단위 테스트는 구현 뒤에 썼다. 고치기 전 실패 기록은 없다.

## 테스트

- `TestStatisticsReadsUseBatches`(PG): 통계마다 문장 수.
- `TestBatchedStatisticsMatchSingleReads`(PG): 무작위 데이터 2벌. 두 드라이버에서 묶음 결과가 하나씩 읽은 결과와 같다. 손상된 블록, 영수증, 거래와 지워진 거래 행을 포함한다.
- `TestStatisticsOfGroups`: 없는 블록, 손상된 기록, 묶음 실패, 최대 높이 근처.
- `TestEachHeightOnce`: 높이마다 한 번씩 순서대로 읽고, 구간이 64높이를 넘지 않는다.
- `TestReceiptRange`, `TestStatisticsAcrossInt64`(PG): 구간 읽기의 답과 상한, `int64` 경계.
- `TestStatisticsEndBetweenGroups`, `TestAddressStatsGroups`: 컨텍스트 종료, 묶음 실패, 시각 포트의 유무.

## 검사 결과

| 검사 | 결과 |
| --- | --- |
| `gofmt -l`, `go build ./...`, `go vet ./...` | 문제 없음 |
| `go test -race -count=1`: `internal/storage/history`, `pkg/storage/postgres`(DSN 없음) | 통과 |
| `go test -race -count=30 ./internal/storage/history` | 통과 |
| PG 지정 테스트: 위 두 테스트, `TestPortContracts`, `TestAddressListReadsUseBatches`, 저장소 구조 검사 | 통과 |
| `pkg/app`: 골든, 스냅샷, `TestRESTMatchesFrontendQueries`, `TestFrontendDocuments`, `TestUnbounded*` 지정 실행(Pebble) | 통과 |
| `make lint`, `make check-ast` | 0 issues, 새 위반 0 |
| `scripts/check_docs.py`, `git diff --check` | 통과 |

HEAD의 `history.go`를 overlay로 함께 빌드해 새 코드와 한 번 비교했다. 무작위 데이터 6벌, 손상과 삭제를 포함해 2,664번의 비교가 모두 같았다. 블록 본문을 손상한 뒤의 주소 통계만 비교에서 뺐다. 이 테스트는 남기지 않았다.

처음 쓴 단위 테스트는 상위 1건을 비교해 동률에서 흔들렸다. 전체 목록을 주소순으로 비교하게 고쳤다.

## 확인하지 않은 것

- `pkg/app`의 PostgreSQL 실행은 `TestPostgresMatchesPebble`, `TestRESTMatchesFrontendQueries`만 했다. 둘 다 통과했다.
- PostgreSQL 전체 묶음과 `make test-race` 전체는 실행하지 않았다.
- 응답 시간과 메모리는 측정하지 않았다(INV-8).
- 실행 모드 DB에서 통계를 따로 실행하지 않았다. 새 문장은 `exec_visible_*` 뷰를 읽는다.
