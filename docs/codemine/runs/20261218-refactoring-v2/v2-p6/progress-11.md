# P6-11 진행 기록: 스냅샷과 외부 RPC 분리

## 1. 설계

- 실행 snapshot이 켜져 있고(`port.ExecutionSnapshotPolicy`) 선택한 query에 노드 필드가 있을 때만 나눈다. 그 밖의 query는 전과 같은 경로를 쓴다.
- 최상위 노드 필드 4개(`contractCall`, `transactionStatus`, `internalTransactionsRPC`, `liveBalance`)는 정의하는 곳에서 `markNodeQuery`로 표시한다. 문서를 DB 필드 문서와 노드 필드 문서로 나눈다. 두 문서는 요청의 AST 노드를 그대로 쓰므로 이름, directive, 오류 위치가 같다.
- DB 문서는 snapshot 안에서 실행한다. 노드 문서는 snapshot을 닫은 뒤 실행한다.
- `addressOverview`의 `currentBalance`, `nonce`, `isContract`는 snapshot 안에서 자리표시 값을 내고 응답 경로를 기록한다. snapshot을 닫은 뒤 노드에 물어 그 경로에 넣는다. 주소와 필드마다 요청당 한 번 묻는다.
- 실행 시간 상한은 두 부분을 감싼 context 하나다. 두 부분 사이와 노드 호출 사이에 요청이 끝났는지 본다.

## 2. 계획과 다른 점

- plan.md는 표시를 `graphql.Field`의 메타 맵에 둘 수도 있다고 했다. graphql-go의 필드 정의에는 메타 값이 없어 `Schema`의 집합에 둔다.
- 값 자리에 자리표시 객체를 두는 방식은 쓸 수 없다. scalar 직렬화가 객체를 바꾼다. 그래서 응답 경로를 기록한다.
- 노드 필드만 고른 query는 snapshot을 잡지 않는다. rewind 중에도 노드의 답이 나간다. 전에는 rewind 오류였다.
- 응답 `data`는 map이라 JSON key 순서는 전과 같다. 오류 배열은 DB 부분, 노드 부분 순서다. 전에도 형제 필드의 실행 순서는 정해져 있지 않았다.

## 3. RED

구현 전에 `TestNodeCallsHoldNoSnapshot` 등이 실패했다.

```
Error:      Should be zero, but was 1
Messages:   node asked with a snapshot open: { x: contractCall(...) { rawResult decoded } }
```

PostgreSQL 시험은 `executeParsed`를 이전 코드로 돌리면 노드를 기다리는 동안 `{ latestHeight }`가 `internal error`였고, 붙잡힌 query는 `context deadline exceeded`였다.

## 4. 확인한 내용

- 숨은 노드 호출: `tokenBalances`만 해당한다. 저장소의 `GetTokenBalances`가 metadata 없는 token마다 `TokenMetadataFetcher`를 snapshot 안에서 부른다. REST `address/tokens`도 같은 저장소 경로를 탄다. 이번에는 바꾸지 않았다(§5).
- 저장소를 읽는 노드 필드: `contractCall`은 `abi`가 없으면 `GetContractVerification`을 읽는다. snapshot 밖에서 연결을 그 조회 동안만 빌린다. 실행 상태가 아니라 rewind 중에도 같은 답이다.
- 확장 필드(`x/`, `internal/features/*/api`)에는 노드 호출이 없다. `dexOrderBook`은 메모리의 book을 읽는다.
- 자리표시 값은 밖으로 나가지 않는다. 세 필드는 전에도 오류를 내지 않았고 실패하면 `null`이나 `false`다. 부모가 `null`이 되면 노드에 묻지 않는다.

## 5. 남긴 것: `tokenBalances`

가장 작은 설계는 다음과 같다.

1. `pkg/core/port`에 context 표시를 둔다. 표시가 있으면 `history.DescribeToken`은 fetcher를 부르지 않고 metadata가 없는 계약 주소를 모은다.
2. type 필터는 metadata를 채운 뒤에 걸어야 한다. resolver가 `tokenType` 없이 읽고 직접 거른다.
3. snapshot을 닫은 뒤 fetcher로 읽어 결과 행을 채우고 저장한다.

port, 저장소, resolver가 함께 바뀌어 같은 방식의 작은 변경이 아니다. 저장이 snapshot 밖으로 나가면 동작도 달라진다.

## 6. 검사와 결과

- `gofmt -l`, `go build ./...`, `go vet ./...`, `git diff --check`: 문제 없음.
- `GOTOOLCHAIN=go1.26.8 make lint` 0건, `make check-ast` 새 위반 0건, `scripts/check_docs.py` 오류 0건.
- `go test -race -count=1`: `pkg/api/graphql`, `pkg/api`, `internal/api/rest`, `internal/rpcproxy` 통과.
- `pkg/app`의 GraphQL, REST, API, snapshot 관련 시험 통과.
- 새 동시성 시험 `-race -count=200`: `GOMAXPROCS=1`과 기본값에서 통과. PostgreSQL 시험도 `scripts/test-postgres.sh`로 같은 두 조건에서 통과.
- 생성한 문서 400개를 노드 상태 3가지, 높이 조회 성공과 실패 2가지에서 비교했다. `extensions.snapshot`을 빼면 `data`와 오류(순서 제외)가 같다.
- `pkg/app`, `pkg/storage/postgres` 전체 시험은 돌리지 않았다.

## 7. 확인하지 않은 것

- 실제 노드와 실제 실행 수집 데이터로는 돌리지 않았다.
- 성능은 재지 않았다. 나누는 query는 높이 조회 1번이 늘어난다.
- `tokenBalances`가 snapshot 안에서 metadata를 저장하려는 동작은 시험하지 않았다.
