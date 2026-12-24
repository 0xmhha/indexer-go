# P3B-A2 주소별 거래 목록의 묶음 읽기

## 설계

- 필터 있는 목록의 페이지 계산을 `internal/storage/history/address_page.go`의 `AddressTransactionPage` 하나로 모았다. 두 드라이버는 목록을 읽는 함수만 넘긴다.
- 후보는 한 번에 최대 256건을 읽는다. 첫 묶음은 건너뛸 수, 페이지 크기, 다음 페이지 확인용 1건을 더한 수다.
- 모든 후보가 맞으면 더 읽지 않는다. 필터가 거른 후보가 있으면 다음 묶음은 앞 묶음의 두 배가 된다. 상한은 같다.
- 묶음마다 `GetTransactions` 1번, `GetReceipts` 1번을 호출한다. 묶음 사이에서 컨텍스트를 확인한다.
- 묶음에서 빠진 항목만 차례가 왔을 때 하나씩 다시 읽어 원인을 확인한다. 페이지에 필요 없는 뒤쪽 항목의 오류는 보고하지 않는다.
- 묶음 읽기가 실패해도 결과는 바뀌지 않는다. 컨텍스트가 끝난 경우를 빼면 빠진 항목을 하나씩 읽고, 그 읽기의 오류가 결정한다. 장애라면 첫 개별 읽기에서 실패한다.
- Pebble은 `scanPage`로 색인을 묶음 단위로 읽는다. 커서 형식은 그대로다.
- `transactionsByAddress`는 `GetTransactions` 1번으로 읽는다. 못 읽은 거래는 지금처럼 로그를 남기고 뺀다(`pkg/api/graphql/address_batches.go`).
- 블록 시각은 두 resolver가 같은 함수를 쓴다. 선택 포트 `port.BlockTimeReader`를 더했다. 떨어진 높이도 1문장으로 읽는다(`exec_visible_blocks`의 `number = ANY($1)`, 최대 10,000개).
- 포트가 없는 저장소(Pebble)와 호출 실패는 지금처럼 높이마다 `GetBlock`을 호출한다.
- 포트 계약은 `porttest`의 `BlockTimes`다. `*Store`의 메서드 목록(`testdata/store-methods.txt`)에 `GetBlockTimes`가 늘었다.
- 운영 경로의 GraphQL 저장소는 `*postgres.Store` 그대로다. 감싸는 타입이 없어 타입 단언이 성립한다.

## 계획과 다른 점

- 계획에 없던 선택 포트 `port.BlockTimeReader`를 더했다. 주소의 블록은 대개 떨어져 있어 `GetBlocks`로는 묶이지 않는다.
- 사용자 문서(`docs/API.md`, `docs/CONFIG.md`, `docs/EXTENDING.md`)는 고치지 않았다. 응답이 같다. `CLAUDE.md`에 한 문장을 더했다.

## 달라질 수 있는 동작

- 실행 모드의 조회 스냅샷은 읽기 트랜잭션 하나다. 그 안에서 SQL 문장이 실패하면 뒤의 개별 읽기도 실패한다. 전에도 개별 읽기 하나가 실패하면 뒤가 모두 실패했다.
- PostgreSQL의 블록 시각은 `time` 컬럼에서 읽는다. 블록 본문이 디코딩되지 않아도 시각은 나온다.
- Pebble의 필터 목록은 묶음마다 반복자를 새로 연다. PostgreSQL은 전부터 묶음으로 읽었다.
- 필터가 후보를 거르는 조회는 페이지가 끝난 뒤의 후보를 최대 한 묶음 더 읽을 수 있다.

## RED

`TestAddressListReadsUseBatches`(PG, 50건)를 고치기 전에 실행했다.

```
transactionsByAddress          "64" is not less than or equal to "3"
transactionsByAddressFiltered  "116" is not less than or equal to "4"
port                           "103" is not less than or equal to "3"
```

리뷰 전 수정에서는 블록을 떨어뜨려 놓고 다시 실행했다. 두 GraphQL 조회가 15문장과 16문장이었다.
묶음 실패 테스트도 고치기 전에는 빈 목록과 오류를 냈다.
고친 뒤 문장 수는 3, 4, 3이며 테스트가 같은 값으로 고정한다.

## 테스트

- `TestAddressTransactionPageGroups`, `TestAddressTransactionPageErrors`: 묶음 크기, 페이지 뒤의 오류, 빠진 항목, 저장소 장애, 컨텍스트 종료.
- `TestTransactionsByAddressBatchFaults`: 못 읽은 거래와 블록, 묶음 실패, 블록 시각 포트의 유무와 실패.
- `porttest`의 `BlockTimes`: 없는 높이, 중복, 빈 입력, 상한.
- `TestFilteredAddressListAcrossGroups`: 1,500건에 걸친 선택적 필터의 커서와 offset.

## 검사 결과

| 검사 | 결과 |
| --- | --- |
| `gofmt -l`, `go build ./...`, `go vet ./...` | 문제 없음 |
| `go test -race -count=1`: `internal/storage/history`, `pkg/api/graphql`, `pkg/storage`, `pkg/core/port`, `pkg/storage/postgres`(DSN 없음) | 통과 |
| `go test ./pkg/api/jsonrpc` | 통과 |
| PG 지정 테스트: `TestPortContracts`, `TestReceiptBatchErrors`, `TestAddressListReadsUseBatches` | 통과 |
| PG `pkg/app`: `TestRESTMatchesFrontendQueries`, `TestPostgresMatchesPebble`, `TestUnbounded*` | 통과 |
| Pebble `pkg/app`: 위 항목과 스키마 스냅샷, 골든, 메서드 목록 | 통과 |
| `make lint` | 0 issues |
| `make check-ast` | 새 위반 0 |
| `scripts/check_docs.py`, `git diff --check` | 통과 |

새 동시성 코드는 없다. `count=200`은 실행하지 않았다.

## 확인하지 않은 것

- PostgreSQL 전체 묶음과 `make test-race` 전체는 실행하지 않았다.
- 응답 시간은 측정하지 않았다(INV-8).

## 리뷰 뒤 고친 것

- Pebble에서 `Offset`이 음수면 panic이 났다. 이전 코드처럼 0으로 본다. API는 음수를 미리 거르므로 저장소를 직접 부르는 코드만 해당했다.
- 컨텍스트가 끝난 뒤의 오류는 묶음 읽기의 오류가 아니라 컨텍스트의 오류다.
- 알고 두는 차이: 거르는 비율이 높은 필터에서는 후보를 한 번에 최대 256건까지 메모리에 둔다. 이전에는 한 건씩이었다. 상한은 건수이고 바이트가 아니다.
- 이전 코드와 무작위 데이터로 비교했다(별도 리뷰). Pebble 10,595쪽, PostgreSQL 2,147쪽의 결과, 커서, 오류가 같았다.
