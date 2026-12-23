# 21c. 최근 목록의 offset 페이지

## 결함

GraphQL `userOperations`(sender 없음)는 `limit`건만 읽고 그 안에서 `offset`을 버렸다. 2쪽부터 비거나 짧았고 `hasNextPage`도 틀렸다.

## 호출자 점검

- `userOperations`: 결함이 있었다. 고쳤다.
- `installedModules`(필터 없음): `offset`을 아예 쓰지 않아 모든 쪽이 1쪽과 같았다. 고쳤다.
- `recentSetCodeTransactions`(GraphQL)와 JSON-RPC: `offset` 인자가 없다. 다만 `limit * 2`건의 authorization을 읽는데 저장소가 100건에서 잘라 `limit`이 50보다 크면 결과가 적었다. 저장소 상한을 200으로 올렸다.

## 설계

- `GetRecentUserOps`와 `GetRecentModuleEvents`가 `port.Page`를 받고 다음 cursor를 돌려준다. 이웃 목록과 같은 `scanPage`와 `listQuery`를 쓴다.
- Pebble은 index key만 넘기며 건너뛴다. 레코드는 쪽에 든 것만 읽는다. PostgreSQL은 `OFFSET`과 `LIMIT`으로 쪽과 한 행만 돌려받는다.
- 한 쪽은 최대 100건이다(기존 상한).
- 처음 설계(offset + limit + 1건을 읽고 resolver에서 자름)는 리뷰를 받고 버렸다. 건너뛰는 레코드까지 decode해서 읽기 비용이 컸다.
- cursor가 함께 생겼다. 두 목록의 `endCursor`가 채워지고 `after`를 받는다. schema 필드는 더하지 않았다.

## RED

- 첫 결함: `TestRecentListPagesByOffset`이 offset 40에서 0건을 받았다.
- port 변경: porttest가 `assignment mismatch: 3 variables but s.GetRecentModuleEvents returns 2 values`로 compile에 실패했다.

## 테스트

- `TestRecentOffsetPageDecodesOnlyItsRecords`(Pebble): 쪽 밖의 레코드를 읽을 수 없게 만들고 경고가 없음을 확인한다.
- `TestRecentOffsetPageReturnsOnlyItsRows`(PostgreSQL): 반환 행 수가 `limit + 1`이다.
- porttest: 쪽 상한, 기본 limit, cursor, 다른 목록의 cursor 거절, 한 블록 안의 여러 operation.
- `TestRecentListPagesByOffset`: offset과 cursor로 이은 쪽이 전체 목록과 같다.

## 달라진 golden

- `testdata/argument_behavior.txt`의 6줄: 저장소 인자가 건수에서 `port.Page`가 됐다.
- `pkg/storage/postgres/testdata/store-methods.txt`의 2줄: 두 method의 signature가 바뀌었다.

## 확인

- 통과: `go build ./...`, `go vet ./...`, `gofmt -l`
- 통과: `-race` `pkg/storage`, `pkg/core/port`, `pkg/api`, `pkg/api/graphql`, `pkg/api/jsonrpc`
- 통과: PostgreSQL(일회용) `pkg/storage/postgres`
- 통과: `pkg/app` 관련 테스트, `make lint` 0건, `make check-ast` 0건, `check_docs.py`, `git diff --check`

## 확인하지 않은 것

- 전체 `go test ./...`, PostgreSQL의 `pkg/app` 전체

## 남은 문제

authorization이 셋 이상인 거래가 섞이면 최근 SetCode 거래는 `limit`보다 적게 답할 수 있다.
