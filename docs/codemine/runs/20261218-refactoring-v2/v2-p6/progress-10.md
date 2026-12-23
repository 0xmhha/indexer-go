# P6-10 진행: 영수증 로더와 `addressOverview` 분해

## 실험 결과

`TestThunksOfSiblingFieldsCollectBeforeTheFirstRuns`로 확인했다. graphql-go v0.8.1은 요청의 모든 해석기를 실행한 뒤에 첫 thunk를 호출한다. 서로 다른 목록 항목 아래의 필드도 같다. 그래서 선행 로딩 없이 thunk로 배치를 모은다.

## 설계

- `loaders.go`의 `receiptLoader`를 `executeParsed`가 요청 컨텍스트에 넣는다. 스냅샷 안에서 만든다. `/graphql`과 REST가 같은 경로를 쓴다. 전역 상태, 고루틴, 타이머는 없다.
- `Transaction.receipt`와 생성 거래의 `contractAddress`에 해석기를 달았다. 두 필드는 같은 배치를 쓴다.
- `transactionToMap`은 영수증을 읽지 않는다. `"receipt": nil` 기본값을 없앴다.
- 제거된 블록의 거래에는 그 블록의 영수증을 미리 넣는다. 정본 체인의 영수증을 읽지 않는다.
- 배치 조회가 실패하면 `null`로 답하고 경고를 한 번 남긴다(아래 "리뷰 반영").
- `GetReceipts`(PostgreSQL, Pebble)는 `ErrNotFound`가 아닌 첫 오류를 우선한다. 포트 주석과 `porttest.ReceiptBatchErrors`에 계약을 넣었다.
- `addressOverview`의 값은 `sync.OnceValue` 함수다. 기본 해석기가 선택된 필드의 함수만 호출한다. 같은 자료를 쓰는 필드는 한 번만 읽는다.
- `contractInfo.name`의 검증 정보 조회는 `context.Background()` 대신 요청 컨텍스트를 쓴다. 이제 같은 스냅샷에서 읽는다.
- 한 요청의 영수증은 서로 다른 거래 10,000건까지다.

## 계획과 다른 점

- 하나씩 다시 읽는 fallback은 넣지 않았다. 배치 결과에 읽을 수 있는 항목이 이미 모두 들어 있다.
- `ReceiptsByBlock`, `TxByHash`, `TokenMetadataByAddr`, 체인 전용 로더는 만들지 않았다. 그 자료를 부모마다 읽는 중첩 필드가 지금 없다.
- `limits.go`는 바꾸지 않았다. `receipt`와 하위 필드는 페이지 행마다 이미 센다. 페이지가 없는 `Block.transactions`의 비용을 올리면 지금 통과하는 요청이 거절된다. 대신 로더에 상한을 두었다.
- resolver를 따로 커밋하지 않았다. 커밋하지 않고 작업 트리에 남긴다.
- `blocksRange(includeReceipts)`의 개별 조회를 없앴다. 인자는 결과를 바꾸지 않는다. 스키마 설명은 그대로 두었다(스냅샷 유지).

## RED

```
TestNestedReceiptsAreReadInOneBatch: receipt가 null (Should be true)
TestAddressOverviewReadsOnlySelectedFields:
  expected: map[string]int{"GetAddressBalance":1}
  actual  : GetAddressBalance:1 GetContractCreation:1 GetContractVerification:1 GetERC20TransfersByAddress:2
            GetInternalTransactionsByAddress:2 GetTokenMetadata:1 GetTransactionsByAddress:1
TestReceiptBatchErrors/missing_first: Target error should not be in err chain
TestGraphQLReadsReceiptsInOneStatement (HEAD): expected 1, actual 50 / expected 1, actual 250
```

## SQL 문 수 (PostgreSQL, 블록 50개, 거래 200건)

| 쿼리 | 전체 SQL (전 → 후) | 영수증 SQL (전 → 후) | 영수증 응답 (전 → 후) |
| --- | --- | --- | --- |
| `blocks(limit:50)`의 거래와 영수증 | 51 → 2 | 50 → 1 | 0 → 200 |
| `blocksRange(includeReceipts: true)` | 301 → 52 | 250 → 1 | 200 → 200 |

수치는 `graphql_batching_test.go`의 pgx tracer 로그다. 전 수치는 HEAD를 풀어 같은 시험을 실행했다.

## HEAD와 비교

`pkg/testchain`의 기본 시나리오를 색인한 뒤 GraphQL과 REST 요청 168건의 응답을 HEAD와 비교했다. 임시 시험이며 남기지 않았다. 11건은 시험이 없는 필드 이름을 쓴 요청이다. 나머지 차이는 모두 `receipt`가 `null`에서 값으로 바뀐 것이다(231곳). `addressOverview`와 `contractAddress`는 같다.

REST에서 달라지는 것은 `GET /v1/addresses/{address}/transactions`의 `data.transactionsByAddress.nodes[].receipt`뿐이다. `null`이 `{status, contractAddress}`가 된다. ETag는 본문에서 계산하므로 한 번 바뀐다.

## 고친 기존 시험

- `argument_behavior_test.go`: `addressOverview`의 모든 값을 읽는 감싸개를 더했다. golden 파일은 그대로다.
- `lazy_blocks_test.go`: 로더가 있는 컨텍스트와 `GetReceipts`를 쓴다.
- `handler_test.go`: 목 저장소의 `GetReceipts`가 해시마다 결과를 돌려준다.
- `batch_reference_test.go`: 영수증 배치의 새 오류 우선순위를 기대한다.

## 검사와 결과

| 검사 | 결과 |
| --- | --- |
| `gofmt -l`, `go build ./...`, `go vet ./...` | 통과 |
| `go test -race -count=1` (`pkg/api/graphql`, `internal/api/rest`, `pkg/core/port/...`, `pkg/storage`) | 통과 |
| `-race` PostgreSQL 어댑터 전체 (`scripts/test-postgres.sh ./pkg/storage/postgres/`) | 통과 |
| `go test ./pkg/app ./x/stablenet/... ./pkg/api/...` | 통과. golden과 스냅샷 파일 변경 0 |
| `GOTOOLCHAIN=go1.26.8 make lint` | 0건 |
| `make check-ast` | 새 위반 0 |
| `scripts/check_docs.py`, `git diff --check` | 통과 |

## 확인하지 않은 것

- `make test-postgres` 전체(PostgreSQL로 실행하는 `pkg/app`, `pkg/api`, bundle)는 실행하지 않았다.
- 새 동시성 시험이 없어 200회 반복은 실행하지 않았다. 로더는 한 요청의 실행 고루틴만 쓰고 mutex로 보호한다.
- WebSocket 구독은 스키마 해석기를 실행하지 않고 payload를 직접 보낸다. 이번 변경이 닿지 않는다.
- 상한에서의 응답 크기와 메모리는 직접 측정하지 않았다(`review-10.md`의 측정은 이전 상한 기준이다).
- `pkg/api/graphql/resolvers_userop.go`와 그 schema, 시험 파일은 건드리지 않았다.

## 리뷰 반영

`review-10.md`의 지적을 이렇게 고쳤다.

- 로더가 만드는 오류는 요청당 하나다. 상한을 넘긴 거래와 끝난 요청 컨텍스트가 같은 규칙을 쓴다. 상한을 넘긴 해시는 저장하지 않는다.
- 상한은 10,000건이고 `int` 타입 상수다.
- 배치가 실패하거나 panic하거나 개수가 다르면 `null`로 답하고 `errors`에는 넣지 않는다. 경고를 한 번 남긴다. 기존의 읽기 오류와 같고, 오류를 붙이면 `data`를 버리는 클라이언트가 거래까지 잃기 때문이다.
- 요청 컨텍스트가 끝나면 thunk는 더 읽지 않는다.
- 배치에서 읽은 영수증의 `BlockHash`가 거래의 `blockHash`와 다르면 `null`이다. 어느 한쪽에 블록 해시가 없으면 비교하지 않는다. 색인 때 영수증과 블록의 해시 일치를 이미 검사한다(`pkg/source/rpc`). 부모 해석기가 미리 넣은 영수증은 비교하지 않는다.
- `addressOverview`의 별칭은 부모마다 한 번만 읽는다.
- 살아남았던 변경 셋(배치 컨텍스트, 제거된 블록의 `contractAddress`, 길이 확인)에 시험을 더했다. 상한 오류 반복, 컨텍스트 종료, 블록 비교까지 여섯 가지 변경을 넣어 시험이 모두 실패하는 것을 확인했다.

RED(고치기 전): `TestOverTheReceiptCapIsOneError`, `TestEndedRequestStopsReadingReceipts`(`context.Canceled`가 없음), `TestFailedReceiptBatchAnswersNull`(panic, 개수 불일치), `TestReceiptsOfAnotherBlockAnswerNull`, `TestAddressOverviewAliasesReadOnce`(`GetAddressBalance` 2회)가 실패했다.

남은 것: 배치 실패 때 REST는 `null`이 든 응답을 ETag와 함께 1초 보관한다. 기존의 읽기 오류 처리와 같다.

리뷰 반영 뒤 검사:

- `gofmt`, `go build`, `go vet`, `make lint`, `make check-ast`, `check_docs.py`, `git diff --check`가 통과했다.
- `-race`: `pkg/api/graphql`, `internal/api/rest`, `pkg/core/port`, `pkg/storage`가 통과했다. `pkg/app`, `pkg/api`, `x/stablenet/bundle` 시험도 통과했다.
- PostgreSQL 어댑터의 `-race` 전체 실행은 두 번 모두 20분 제한에 걸렸다. 걸리기 전까지 실패한 시험은 없었다. 실행 시점의 장비 부하가 높았다. 영수증 관련 시험만 `-race`로 다시 실행해 통과했다. 리뷰 반영에서는 저장소 코드를 바꾸지 않았고, 반영 전 전체 실행은 통과했다.
