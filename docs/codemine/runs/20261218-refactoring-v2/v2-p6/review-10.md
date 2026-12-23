# P6-10 리뷰: 영수증 로더와 `addressOverview` 분해

## 판정

**고친 뒤 머지.** 1번은 머지 전에 고쳐야 한다. 정상 범위의 응답, 배치 순서, 동시 요청, 제거된 블록의 영수증에서는 결함을 찾지 못했다.

## 발견 사항

### 1. [높음] 상한을 넘긴 요청의 처리 시간이 오류 수에 비례해 커진다

`pkg/api/graphql/loaders.go:54-69`, `loaders.go:110-122`

상한을 넘긴 해시는 필드가 나올 때마다 `errTooManyReceipts`를 돌려준다. 라이브러리는 필드 하나에 오류 하나를 만든다. 페이지가 없는 목록에는 거래 수의 상한이 없으므로 오류 수에도 상한이 없다. 별칭을 쓰면 더 늘어난다. 오류 하나를 만드는 일은 값을 답하는 일보다 훨씬 비싸다.

측정값(Pebble, 거래 200건짜리 블록)은 다음과 같다.

| 요청 | 시간 | 오류 수 |
| --- | --- | --- |
| 영수증 50,000건, `receipt { status }` | 1.07초 | 0 |
| 영수증 100,000건, 같은 선택 | 23.9초 | 50,000 |

상한은 저장소 읽기를 막는다. 처리 시간은 오히려 상한이 없을 때보다 길어진다.

권고: 상한 오류는 요청당 하나만 만든다. 첫 번째 필드만 오류를 받고 나머지는 `null`로 답하면 된다. 오류 수가 1인지 확인하는 시험을 더한다.

### 2. [중간] 스냅샷이 없는 구성에서는 영수증을 늦게 읽는 만큼 어긋날 수 있다

`pkg/api/graphql/execution_snapshot.go:47-55`, `loaders.go:94-122`, `docs/API.md:92`

`ReadSnapshot`은 실행 모드의 PostgreSQL에서만 트랜잭션을 연다. Pebble과 기본 모드의 PostgreSQL에는 요청 스냅샷이 없다. 배치는 모든 해석기가 끝난 뒤에 읽는다. 그 사이에 재구성이 일어나면 `receipt`가 `null`이 되거나 다른 블록의 영수증이 될 수 있다. 영수증의 `blockHash`를 거래의 `blockHash`와 비교하지 않는다. 다른 `blockHash`를 돌려주는 저장소를 끼우면 그대로 응답에 실린다.

HEAD에도 `transaction`과 `blocksRange`에는 짧은 틈이 있었다. 목록 아래의 `receipt`는 HEAD에서 항상 `null`이었으므로 새로 생긴 경우다.

권고: 거래에 `blockHash`가 있으면 영수증의 `BlockHash`와 비교하고 다르면 `null`로 답한다. `docs/API.md`의 "모든 필드는 같은 읽기 시점의 자료다"는 스냅샷이 있는 구성으로 좁힌다. RPC 필드는 최신 값이라고 쓴다. `loaders.go`의 `receiptLoader` 주석도 같다.

### 3. [중간] 상한 50,000건은 응답 메모리를 묶기에는 크다

`loaders.go:21`

상한 안에서의 측정값이다. 문서 요청 제한은 기본값(depth 15, complexity 5000)이다.

| 선택 (거래 50,000건, 영수증당 로그 2개) | 시간 | 응답 | 힙 증가 최고치 |
| --- | --- | --- | --- |
| `hash`만 | 0.28초 | 3.9MB | 39MB |
| `receipt { status }` | 1.07초 | 1.3MB | 174MB |
| 영수증 전체와 로그 | 1.73초 | 52.5MB | 391MB |
| 영수증 전체와 로그, PostgreSQL | 1.90초 | 52.5MB | 418MB |

HEAD는 `Block.transactions`의 `receipt`에 `null`을 답했다. 같은 요청의 힙 증가는 약 30MB였다.

`GetReceipts` 50,000건은 Pebble 0.45~0.70초, PostgreSQL 0.21~0.23초였다. PostgreSQL은 문장 하나가 아니라 10,000개씩 5문장이다. 배열 파라미터 하나를 쓰고 한 연결에서 차례로 실행한다. 풀 4에서 문제되는 점은 없다. 저장소에 `statement_timeout` 설정은 없다.

권고: 상한을 10,000건으로 낮춘다. 블록 100개에 거래 100건까지 들어간다. 배치 크기(10,000)는 그대로 둔다. complexity에서 `receipt`를 더 세는 방법은 지금 통과하는 요청을 거절하므로 권하지 않는다.

### 4. [낮음] 배치가 비정상으로 끝나면 오류 없이 `null`이 된다

`loaders.go:94-108`

- `GetReceipts`가 panic하면 첫 필드만 오류를 받는다. 나머지는 오류 없이 `null`이다. `pending`을 먼저 비우기 때문이다.
- 배치 전체가 실패해도 응답에는 오류가 없다. 경고 로그만 남는다. HEAD도 읽기 오류를 `null`로 답했다. 다만 HEAD는 항목 하나에 그쳤고 지금은 전부다. REST는 이 응답에 ETag를 붙이고 1초 동안 보관한다.

### 5. [낮음] 별칭은 `addressOverview`의 읽기를 반복한다

`pkg/api/graphql/resolvers_address.go:100-190`

한 `addressOverview` 안에서 `balance`, `erc20TokenCount`, `verificationInfo`를 두 번씩 별칭으로 고르면 저장소를 두 번씩 읽는다. HEAD는 한 번만 읽었다. 공유 값(`creation`, `history` 등)은 한 번이다. 요청 전체의 최대 비용은 HEAD보다 크지 않다. 모든 값을 `sync.OnceValue`로 감싸면 없어진다.

같은 파일의 `// A field type of its own` 주석은 틀리다. `type field = func() interface{}`는 별칭이다. 정의 타입이었다면 기본 해석기가 호출하지 않는다.

### 6. [낮음] 시험이 잡지 못하는 변경

`loaders.go`를 바꿔 `go test ./pkg/api/graphql`을 실행했다.

| 변경 | 결과 |
| --- | --- |
| 중복 제거 삭제 | 실패함 |
| 상한 삭제, 상한 1 어긋남 | 실패함 |
| 결과 순서 뒤집기 | 실패함 |
| 오류가 있으면 부분 결과 버리기 | 실패함 |
| 미리 넣은 영수증 무시 (`receipt`) | 실패함 |
| 배치에 `context.Background()` 사용 | **통과** |
| 미리 넣은 영수증 무시 (`contractAddress`) | **통과** |
| 길이 확인 삭제 | **통과** |
| `pending`을 읽은 뒤에 비우기 | 통과 (동작이 같다) |

요청 컨텍스트 전달은 스냅샷 일관성의 근거인데 시험이 없다. 제거된 블록의 생성 거래 `contractAddress`도 시험이 없다.

## 확인해서 문제가 없었던 것

- **thunk**: 오류와 panic은 `null`과 해당 경로의 오류가 된다. 프로세스는 죽지 않는다. fragment, 별칭, `@include`, 변수, introspection, `mutation { __typename }`을 확인했다. `/graphql`과 REST가 같은 `executeParsed`를 쓴다. 구독은 스키마를 실행하지 않는다.
- **요청 분리**: 로더는 `executeParsed`마다 새로 만든다. 요청 24개를 동시에 보내는 시험을 `-race`로 3회 실행했다. 경합이 없었다. REST의 singleflight는 응답 바이트만 공유한다.
- **제거된 블록**: 두 드라이버 모두 영수증이 하나라도 없으면 보관에 실패한다. 그래서 `ob.Receipts`는 거래와 순서가 맞는다.
- **`GetReceipts` 계약**: 저장소 안의 호출자는 로더 하나뿐이다. fetch, verifier, feature, etherscan, JSON-RPC는 이 메서드를 호출하지 않는다. 두 드라이버 모두 부분 결과를 남긴다.
- **차등 비교**: HEAD와 같은 자료로 GraphQL 37건과 REST 3건을 Pebble과 PostgreSQL에서 비교했다. 차이는 모두 `receipt`가 `null`에서 값으로 바뀐 것이다.
  - `blocksRange(includeReceipts: true)`는 HEAD와 같다. 인자를 생략하거나 `false`를 주면 이제 영수증이 나온다. "인자가 결과를 바꾸지 않는다"는 설명은 맞다.
  - `addressOverview`는 전체 선택과 필드 하나씩의 선택 모두 같다. RPC 프록시가 없는 구성이다.
  - REST `/v1/addresses/{address}/transactions`는 45건 기준 13,927바이트에서 15,722바이트가 됐다. ETag가 바뀐다. `overview`와 `transactions`는 바이트와 ETag가 같다.
- **`addressOverview`의 부분 오류**: HEAD는 부분 조회의 오류를 모두 삼키고 기본값을 답했다. 지금도 같다. 달라진 것은 panic이다. HEAD는 객체 전체가 `null`이었고 지금은 그 필드만 오류가 된다.
- **기존 시험 수정**: 네 곳은 새 호출 경로와 새 오류 우선순위를 따른 것이다. 동작 변화를 감추는 수정은 찾지 못했다. `everyOverviewField`는 golden의 호출 순서를 유지한다.
- **`contractInfo.name`**: 요청 컨텍스트로 읽는다.

## 실행한 것과 결과

| 실행 | 결과 |
| --- | --- |
| `go build ./...`, `go vet ./...`, `gofmt -l pkg`, `git diff --check` | 통과 |
| `go test -race -count=1` (`pkg/api/graphql`, `internal/api/rest`, `pkg/core/port`, `pkg/storage`) | 통과 |
| `TestFrontendDocuments`, `TestGolden*` (`pkg/app`) | 통과 |
| `GOTOOLCHAIN=go1.26.8 make lint` | 0건 |
| `make check-ast` | 새 위반 0 |
| `scripts/check_docs.py` | 오류 0 |
| PostgreSQL: 어댑터 전체 `-race -timeout=20m` | 통과 (1,157초). 기본 10분 제한으로 먼저 실행한 것은 시간 초과였다 |
| PostgreSQL: `pkg/app`, `pkg/api`, `x/stablenet/bundle` (`INDEXER_TEST_DRIVER=postgres`) | 통과. 작업자가 실행하지 않은 범위다 |
| 임시 시험: thunk 실패, 동시 요청, 차등 비교, 비용 측정 | 위 발견 사항에 적었다 |

PostgreSQL은 `scripts/test-postgres.sh`와 같은 방식의 일회용 컨테이너를 썼다. 끝난 뒤 컨테이너와 volume을 지웠다. 실험 코드는 `-overlay`와 임시 복사본으로만 실행했다. 소스 파일은 바꾸지 않았다.

## 확인하지 않은 것

- 실행 모드 PostgreSQL에서의 GraphQL 영수증 배치 일관성은 직접 시험하지 않았다. 코드로만 확인했다.
- 실제 재구성과 요청을 동시에 실행하지 않았다. 2번은 코드와 저장소 대역으로 확인했다.
- RPC 프록시를 연결한 `addressOverview`는 비교하지 않았다.
- PostgreSQL로 실행하는 상한 초과 요청 100,000건은 측정하지 않았다. 60,000건으로 측정했다(오류 10,000개, 3.98초).
- 측정은 다른 작업이 함께 도는 장비에서 했다. 시간은 대략의 값이다.
