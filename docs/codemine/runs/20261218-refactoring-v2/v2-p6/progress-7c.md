# 진행 7c: `idx_*` 핵심 메서드 (P6-7)

## 범위

v2에만 `idx_getLatestHeight`, `idx_getBlock`, `idx_getTransaction`, `idx_getReceipt`, `idx_listTransactions`를 더했다. v1의 응답과 메서드 목록은 바꾸지 않았다.

## 설계

- 코드는 `pkg/api/jsonrpc/methods_idx.go`에 있다. 요청마다 이름 있는 `Req` 타입을 둔다.
- 블록, 트랜잭션, receipt를 읽고 쓰는 일은 `model_read.go`가 한다. 이 파일과 시험은 병행 작업(`eth_*`)의 것을 그대로 복사했다. SHA-256은 `0c5144b0c02b5a3a439069ea72411cb149c79b44bb465799bac7f9b852976844`(`model_read.go`), `f62371bccf3e7685d2d31e059b620e39e9f564ac9ca44ed700e0fec9f8252e4d`(시험)이다.
- `idx_getBlock`은 선택자 `number`, `hash`, `timestamp` 중 정확히 하나를 받는다. OpenRPC가 이 제약을 표현하지 못해 Summary와 설명에 적었다.
- `timestamp`는 `GetBlockByTimestamp`의 뜻을 그대로 따른다. 모든 블록이 더 앞서면 마지막 블록이다.
- `idx_listTransactions`는 `AddressTransactionsNewestFirst`로 해시를 읽고 `GetTransactions`, `GetReceipts`로 묶어 읽는다.
- `GetTransactions`는 읽지 못한 항목이 있으면 오류를 함께 준다. 그래서 `null` 항목을 답하지 않는다. `ErrNotFound`이거나 receipt의 블록이 다르면 index, 트랜잭션, receipt를 한 번 더 읽는다. 그래도 같으면 `-32603`이다. Pebble에는 snapshot이 없어 읽는 사이의 rollback을 이렇게 넘긴다.
- receipt가 없는 트랜잭션은 `gasPrice`만 빠진다.

## 계획과 다른 점, 직접 정한 것

- 오류 코드 `AddressIndexIncomplete`(`-32053`)를 새로 더했다. `-32050`대는 저장한 데이터의 상태를 알리는 코드다. `data`는 `null`이다. 이유는 오류 코드 표와 `docs/API.md`에 적었다.
- index 완전성 검사는 GraphQL의 `addressIndexFor`와 같은 조건이다. 그 함수는 비공개라 `jsonrpc`에 다시 썼다. API가 feature 패키지를 link하지 않도록 이름 `address.index`도 상수로 다시 두었다. 시험이 `address.Name`과 같은지 확인한다.
- feature 상태를 읽다가 저장소가 실패하면 "완전하지 않음"이 아니라 `-32603`이다. GraphQL은 이때 블록을 훑는다.
- `after`의 빈 문자열은 `-32602`다. 저장소는 빈 문자열을 첫 페이지로 읽는다.
- 선택 인자의 `null`은 생략과 같다.
- `idx_listTransactions`는 fee payer만인 트랜잭션도 준다. v1의 `getTransactionsByAddressFiltered`는 from과 to만 본다.
- 공용 시험을 조금 고쳤다. `spec_test.go`(메서드 수, dispatch 표, v2 전용 메서드는 v2로 호출, `idx_getBlock`의 최소 파라미터), `versions_test.go`(v2 목록과 문서에 `idx_*`가 있음)다.

## RED

`idxSpecs()`를 registry에서 뺀 상태의 `go test ./pkg/api/jsonrpc -run TestIdx`다. 시험보다 구현을 먼저 써서, 등록을 빼고 실패를 확인했다.

```
--- FAIL: TestIdxGetLatestHeight
    Expected nil, but got: &jsonrpc.Error{Code:-32601, Message:"method 'idx_getLatestHeight' not found"}
--- FAIL: TestIdxResults
    Expected nil, but got: &jsonrpc.Error{Code:-32601, Message:"method 'idx_getBlock' not found"}
--- FAIL: TestIdxListTransactionsDefaultLimit
    Expected nil, but got: &jsonrpc.Error{Code:-32601, Message:"method 'idx_listTransactions' not found"}
--- FAIL: TestIdxInvalidParams
    expected: -32602
    actual  : -32601
```

## 확인

| 검사 | 결과 |
| --- | --- |
| `gofmt -l .` | 출력 없음 |
| `go build ./...`, `go vet ./...` | 통과 |
| `go test -race -count=1 ./pkg/api/jsonrpc` | 통과 |
| `go test -race ./pkg/app` (`TestRPCIdx`, `TestMethodsStayServed`, `TestDiscover`, `TestSchemaSnapshot`, `TestMultiChainIndexesEach`) | 통과 |
| PostgreSQL `scripts/test-postgres.sh -run TestRPCIdx ./pkg/app` | 통과 |
| `GOTOOLCHAIN=go1.26.8 make lint` | 0 issues |
| `make check-ast` | 새 위반 0건 |
| `python3 -B scripts/check_docs.py`, `git diff --check` | 통과 |

동시성 코드를 더하지 않아 `count=200` 반복은 하지 않았다.

## 확인하지 않은 것

- `pkg/app` 전체와 저장소 전체 시험은 돌리지 않았다.
- StableNet `0x16`은 `jsonrpc` 시험에서만 확인했다. test chain 시나리오의 end-to-end 비교는 fee delegation 트랜잭션을 전제하지 않는다.
- execution mode의 snapshot과 함께 읽는 경로는 따로 시험하지 않았다.
- `golden`의 v1 메서드 목록(`jsonrpc-methods.txt`)은 v2 전용 이름이 없어 바뀌지 않는다. v2 OpenRPC 문서의 snapshot 파일은 없다.

## 리뷰 반영

- `limit`과 `fullTransactions`가 `null`을 받는다는 것을 OpenRPC에도 표시했다.
- 읽는 사이에 다른 트랜잭션으로 바뀐 경우, 항목이 비어 있는 경우, receipt 개수가 다른 경우의 시험을 더했다.
- 목록 비교에 recipient 주소도 넣었다.
