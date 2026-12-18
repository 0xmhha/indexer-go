# V2-P0-4 세 번째 검토

검토 대상은 브랜치 `fix/api-dos-guards`의 `edd7d0c`다. main `633962e` 위에 있다(merge-base가 main 끝과 같다).
두 번째 검토 커밋 `1b455bc`는 리베이스 뒤 `e506354`가 되었다. `git range-diff`가 둘을 같은 패치로 본다.
그래서 주로 `git diff e506354..HEAD`를 읽었다. 커밋은 `5d577bc`, `89eb91c`, `c41ce36`, `19d8f66`, `6273e05`, `edd7d0c` 여섯 개다.
`git diff 1b455bc..HEAD`에는 그 사이 main에 들어간 다른 작업(v2-p0-5, v2-p0-6, v2-p2, v2-p3a)이 섞여 있어 기준으로 쓰지 않았다.
구현 기록(`progress.md` 18장)은 믿지 않고 코드와 임시 시험으로 다시 확인했다. 임시 시험 파일은 돌린 뒤 지웠다.

## 1. 결론

판정은 **수정 필요**다.

- 두 번째 검토의 R2-M1, R2-M2, R2-m1, R2-m2, R2-m3은 모두 고쳐졌다. 각 수정은 그 자체로 맞다(2장).
- 새로 찾은 major가 하나 있다. 숫자를 문자열로 보낸 변수(`{"l": "1000"}`)를 비용 계산이 읽지 못한다. graphql-go는 이 값을 정수로 바꿔 실행한다(R3-M1).
  `reorgs`는 비용을 50배, 일반 목록은 10배 적게 잡는다. R2-M2와 같은 종류이고 그보다 크다. 고치는 데 몇 줄이면 된다. 이 PR에서 고쳐야 한다.
- 역순 범위를 빈 결과로 바꾼 것은 go-ethereum과 다르다. geth는 오류를 낸다. 오류로 맞추기를 권한다(R3-m1).
- 기존 결함 major 둘을 새로 기록한다. 인트로스펙션 별칭 증폭(R3-M2)과 제한 없는 `offset`(R3-M3)이다. 이 PR을 막지는 않는다. 후속으로 넘긴다.

R3-M1을 고치면 머지 가능으로 본다. R3-m1은 같은 PR에서 고치기를 권하지만 단독으로 머지를 막지는 않는다.

---

## 2. 두 번째 검토 항목 재판정

| 항목 | 판정 | 요약 |
| --- | --- | --- |
| R2-M1 토큰 목록 limit | OK | 2.1 |
| R2-M2 변수 기본값 | OK, 다만 R3-M1이 남는다 | 2.2 |
| R2-m1 헤드 경합 | OK | 2.3 |
| R2-m2 제네시스 `blockHash` | OK | 2.3 |
| 역순 범위 동작 변경 | geth와 다르다 | R3-m1 |
| R2-m3 시험 항진식 | OK, 한계 남음(nit) | 2.4 |
| 문서 | 대체로 맞음, nit 셋 | 4장 |

### 2.1 R2-M1 토큰 목록 limit

- `parseTokenPagination`은 `limit > 0`일 때만 받고 100으로 자른다(`pkg/api/graphql/resolvers_token.go:305-318`). 음수 `offset`은 무시한다(`:311`).
- `searchTokens`는 기본 10이고 위로 100에서 자른다(`resolvers_token.go:81-84`).
- 자르는 곳이 리졸버라서 Pebble과 PostgreSQL 두 저장소 모두에 적용된다. 저장소로 가는 호출은 `ListTokensByStandard`, `GetTokenHolders`, `SearchTokens` 셋뿐이다(`resolvers_token.go:47`, `:88`, `:166`).
- `TestTokenListsClampTheLimit`, `TestTokenListsIgnoreNegativeOffset`, `TestSearchTokensClampsTheLimit`가 저장소가 받은 값을 본다(`resolvers_token_limit_test.go:468-509`).

**PostgreSQL SQL.** 사용자 값은 모두 바인드 인자다.

- 목록 질의는 `limitClause`가 `$n` 자리표시만 붙이고 값은 `args`에 넣는다(`pkg/storage/postgres/page.go:57-73`). 커서 조건도 같다(`:131-152`).
- 정렬 식과 방향은 패키지 안의 `keyCol` 정의에서만 온다(`page.go:162-164`).
- `SearchTokens`는 `LIMIT $2`를 붙이고 값은 인자로 넘긴다(`pkg/storage/postgres/tokens.go:342-348`).

**다른 목록 리졸버.** `limit`을 읽는 리졸버를 모두 grep했다(`pkg/`, `internal/`, `x/`).
0 이하를 그대로 저장소에 넘기는 곳은 없다. 모두 `l > 0` 검사를 하거나 오류를 낸다.
위로 자르지 않는 곳이 셋 있다. 모두 0 이하를 "전부"로 읽는 저장소와는 관계없다.

- `search`(`resolvers_search.go:34-36`): `port.RunSearch`가 정확히 일치하는 항목만 찾는다. 결과 수가 limit이 아니라 일치 수로 묶인다.
- `topFeePayers`(`x/stablenet/feedelegation/api/resolvers.go:83-85`): 집계 비용이 limit과 관계없다.
- 알림 목록(`resolvers_notification.go:373`, `:419`): API 키가 필요하고, 저장소가 0 이하를 100으로 읽는다(`internal/notifications/storage.go:111-114`).

### 2.2 R2-M2 변수 기본값

`queryCost`가 연산마다 `withVariableDefaults`로 기본값을 채우고 fragment 메모를 비운다(`pkg/api/graphql/limits.go:65-75`, `:83-132`).
graphql-go도 변수가 없거나 null이면 기본값을 쓴다(graphql-go v0.8.1 `values.go:92-96`). 두 쪽이 같다.

임시 시험으로 비용과 실제로 저장소가 받은 page를 함께 봤다. 저장소는 기록하는 목(`tokenRecorder`)이다.

| 문서 | 비용 | 저장소가 받은 page |
| --- | --- | --- |
| 연산 A(`{limit: 1}`), B(`{limit: 100}`), `operationName: B`, fragment가 노드 선택 | 401 | 100 |
| 같은 두 연산, fragment가 페이지 필드와 `$p`를 품음 | 401 | 100 |
| `$l: Int = 100`, `pagination: {limit: $l}` (인라인 객체 안의 변수) | 201 | 100 |
| `$p = {limit: 100, offset: 5}`, 변수 `null` | 201 | limit 100, offset 5 |
| `@skip(if: $s)`, `$s = true` | 201 | 호출 없음 |
| `... on Query { tokens(pagination: $p) }`, `$p = {limit: 100}` | 201 | 100 |

- 정수와 객체 기본값, 중첩 객체 기본값, null 변수 모두 실행과 같은 값으로 계산한다.
- 리스트 기본값은 읽지 않는다(`literalValue`가 `false`). 페이지 인자 가운데 리스트 타입은 없다. 타입이 맞지 않는 기본값은 검증이 거절한다.
- 기본값에 변수를 쓸 수 없다. graphql-go 파서가 기본값을 상수로만 읽는다(`language/parser/parser.go:281`).
- 여러 연산이 있으면 비용은 가장 비싼 연산의 값이다. 실행할 연산을 고르면 그 값 이하가 된다. 안전한 방향이다.
- fragment 메모는 연산마다 비운다. 한 연산 안에서는 변수가 고정이므로 메모가 맞다. 메모 키가 fragment 이름이고 비용은 펼치는 자리와 관계없다(`limits.go:199-221`).
- `@include`/`@skip`은 비용이 보지 않는다. 건너뛴 필드도 센다. 더 비싸게 잡으니 안전하다.

남는 우회는 문자열 숫자 변수다(R3-M1). 인트로스펙션은 R3-M2에 적었다.

### 2.3 R2-m1, R2-m2 로그 조회

- 제네시스 `blockHash`는 저장소를 읽지 않고 빈 결과다(`pkg/api/jsonrpc/methods_logs.go:57-62`). EVM 제네시스에는 트랜잭션이 없다.
- 결과를 요청한 해시의 로그만 남긴다(`methods_logs.go:151-154`, `:237-246`).
- 최신 높이는 `to == 0`일 때 한 번만 읽고, 그 뒤 조각마다 범위를 명시한다(`:192-235`). `to == 0`이나 `from > to`면 읽지 않는다(`:202-207`).
- `eth_getFilterLogs`도 같은 `getLogsBounded`를 탄다(`methods_filter.go:359`). `eth_newFilter`는 `blockHash`를 받지 않으므로 해시 거르기는 필요 없다.

**`BlockHash`가 채워져 있는가.** 구현 기록은 이것을 확인하지 않은 가정으로 남겼다. 내가 확인했다.

- RPC 영수증은 로그에 `blockHash`가 있다. era1처럼 영수증을 유도하는 경로도 로그마다 `BlockHash`를 넣는다(`pkg/chains/evm/binary.go:192-193`).
- Pebble 코덱과 PostgreSQL 열이 둘 다 `BlockHash`를 저장하고 읽는다(`pkg/core/model/codec.go:290`, `pkg/storage/postgres/logs.go:76`, `:177`).
- 임시 e2e 시험: `pkg/testchain` 기본 체인(헤드 20)을 실제 Pebble로 색인했다. 블록 1~20의 해시로 `eth_getLogs`를 불렀다.
  로그가 있는 블록 12개를 포함해 20개 모두 그 블록의 로그 수와 같았다. 제네시스 해시는 빈 결과였다. PostgreSQL로는 돌리지 않았다.

### 2.4 R2-m3 시험

`TestPageDefaultsMatchResolvers`(`limits_test.go:436`)는 이제 항진식이 아니다.

- 스키마 `Query`의 페이지 필드가 모두 `pageFields`(`:376`)에 있어야 한다.
- `tokens`, `tokenHolders`, `searchTokens`, `reorgs`는 limit을 빼고, 또 0으로 실행해 저장소가 받은 값을 `defaultPageSize`와 비교한다.

변이를 하나 다시 해 봤다. `resolveReorgs`의 기본값을 `reorgsDefaultLimit`에서 50으로 바꾸면 `reorgs` 하위 시험이 `expected: 20, actual: 50`으로 실패했다. 되돌렸다.

한계도 확인했다(nit, R3-n1).

- `resolveTopMiners`의 기본값을 50으로 바꿔도 시험은 통과했다. `generic` 필드는 리졸버를 실행하지 않고 `defaultPageSize`만 본다. 구현 기록이 적은 한계와 같다.
- `Subscription.newPendingTransactions`의 `limit`은 목록에 없다. `Query`만 훑는다.

---

## 3. 새로 찾은 결함

### R3-M1 (major, 이 PR에서 수정 필요) 문자열 숫자 변수를 비용이 읽지 못한다

- 비용 계산의 `number`는 `float64`, `int`, `json.Number`만 읽는다(`limits.go:363-381`). 문자열이면 `ok`가 거짓이다.
  그러면 `intValue`, `objectField`(`:333-361`)가 값을 못 읽고, `pageSize`가 기본 페이지로 계산한다(`:248-262`).
- graphql-go의 `Int`는 문자열 변수를 `strconv.ParseFloat`로 읽어 정수로 바꾼다(graphql-go v0.8.1 `scalars.go`의 `coerceInt`, `case string`).
  변수 검증도 같은 함수(`ParseValue`)로 하므로 `"1000"`은 유효한 `Int`다(`values.go`의 `isValidInputValue`, `case *Scalar`).
- 임시 시험 결과다. 실제 핸들러로 실행했고 오류는 없었다.

| 문서와 변수 | 비용 | 저장소가 받은 값 |
| --- | --- | --- |
| `reorgs(limit: $l)`, `{"l": "1000"}` | 21 | 1000 |
| 같은 문서, `{"l": 1000}` (숫자) | 1,001 | 1000 |
| `tokens(pagination: $p)`, `{"p": {"limit": "100"}}` | 41 | 100 |
| `searchTokens(limit: $l)`, `{"l": "100"}` | 11 | 100 |

- 배율은 필드의 리졸버 상한을 기본 페이지로 나눈 값이다. 일반 목록 10배(100/10), `tokens` 5배, `searchTokens` 10배, `dynamicContractEvents` 10배(1000/100), `reorgs` 50배(1000/20)다.
- 예: `transactions(pagination: $p)` 별칭 70개에 `{"p": {"limit": "100"}}`이면 R2-M2의 시험과 같은 7,000행이 기본 상한 5,000 아래에서 실행된다. R2-M2를 고친 효과가 없어진다.
- main의 `number`도 같다. 기존 결함이다. 하지만 이 PR이 문서에 "변수 기본값도 계산한다"고 새로 약속했으므로 같은 PR에서 막아야 맞다.
  - 사실: R2-M2는 열 배 차이로 major였다(`review-2.md` 3장). 이 결함은 최대 50배다.
  - 의견: 수정이 몇 줄이다.
- 고치는 방법: `number`가 실행기와 같은 변환을 쓴다. `graphql.Int.ParseValue(v)`가 `int`를 돌려주면 그 값을 `maxListMultiplier`로 자른다. `nil`이면 `ok` 거짓이다(그 값은 실행기도 거절한다).
  이렇게 하면 `bool`(`true`는 1)과 문자열 지수 표기(`"1e3"`)도 실행기와 같게 읽는다.
- RED 시험: 위 표의 문자열 세 줄이 숫자로 보낸 경우와 같은 비용인지 본다. 별칭 70개 문자열 변수 요청이 `QUERY_TOO_COMPLEX`인지 본다.

### R3-M2 (major, 기존 결함, 후속) 인트로스펙션 별칭 증폭

- `__schema`, `__type`은 루트 타입 필드 목록에 없어 `fieldDefinition`이 `nil`이다(`limits.go:170-178`). 그 아래 `types`, `fields`는 리스트지만 배수 1이다.
- 첫 검토는 이것을 "스키마 크기로 묶인다"고 보고 넘겼다(`review.md` 123행). 별칭 하나만 보면 맞지만, 별칭을 늘리면 배수로 커진다. 그 판단을 고친다.
- 임시 시험(단위 시험 핸들러의 스키마, 상한 깊이 15, 복잡도 5,000):
  - `{ __schema { types { name fields { name args { name } } } } }` 하나: 비용 7, 응답 25,306바이트, `name` 840개.
  - 같은 선택을 별칭 714개로 반복: 비용 4,998로 통과. 요청 45,589바이트, 응답 18,064,814바이트, 1.12초.
- 키가 필요 없다. 실서버 스키마는 확장이 붙어 더 크다. 실서버 크기로는 재지 않았다.
- 고치는 방법 후보: 인트로스펙션 리스트 필드에 스키마 타입 수를 배수로 매기거나, 한 문서에서 `__schema`를 한 번만 허용한다. 클라이언트 영향이 있어 후속으로 둔다.

### R3-M3 (major, 기존 결함, 후속·결정 필요) `offset`에 상한이 없다

- 리졸버는 `offset >= 0`만 본다(`resolver_helpers.go:80-82`, `resolvers_token.go:311-313`). 상한이 없다.
- Pebble `scanPage`는 `offset`만큼 항목을 하나씩 넘긴다(`pkg/storage/page.go:82-98`). PostgreSQL은 `OFFSET $n`이다(`postgres/page.go:59-62`). 둘 다 넘긴 만큼 읽는다.
- 비용 계산은 `offset`을 보지 않는다. `blocks(pagination: {limit: 1, offset: 2000000000})`는 비용이 몇이지만 키 범위 전체를 훑는다. 별칭으로 곱해진다.
- 코드로만 확인했다. 큰 데이터로 시간을 재지 않았다.
- 고치려면 `offset` 상한(예: 10,000)을 두거나 비용에 넣어야 한다. 번호로 페이지를 넘기던 클라이언트가 깊은 페이지를 못 읽게 된다. API 계약 변경이라 사용자 결정이 필요하다.

### R3-m1 (minor, 같은 PR에서 수정 권장) 역순 범위는 geth처럼 오류여야 한다

- 이 브랜치는 `from > to`를 저장소에 넘기지 않고 빈 결과로 답한다(`methods_logs.go:202-207`). 문서도 그렇게 적었다(`API.md:114`, `CONFIG.md:229-230`, `FRONTEND_MIGRATION.md:41`).
- go-ethereum v1.16.5는 오류를 낸다(모듈 캐시에서 읽기만 했다).
  - `eth_getLogs`: 명시한 두 번호가 역순이면 `errInvalidBlockRange`(`eth/filters/api.go:463-465`).
  - 최신 해석 뒤 역순이거나 `toBlock`이 헤드를 넘으면 같은 오류(`eth/filters/filter.go:223-225`). `fromBlock`만 헤드 위에 준 경우도 여기서 오류다.
  - 메시지는 `"invalid block range params"`(`api.go:40`)다. 코드가 없는 오류라 기본 코드 `-32000`으로 나간다(`rpc/errors.go:61`, `rpc/json.go:126`).
  - `eth_newFilter`도 역순 범위를 만들 때 거절한다(`filter_system.go:347`).
- main에서 이 경로는 실제 저장소 오류로 `-32603`이었다. 빈 결과로 바꾸면 클라이언트가 잘못된 범위를 "로그 없음"으로 받는다. 오류로 두면 기존 동작과도 가깝다.
- 권고: 해석한 범위가 `from > to`이면 저장소를 읽지 않고 `-32000`, `"invalid block range params"`를 돌려준다.
  `-32000`은 이 저장소에서 `FilterNotFound`와 같은 값이지만, geth도 필터 없음을 `-32000`으로 낸다. 메시지로 구분된다.
  `eth_newFilter`도 명시한 역순 범위를 거절한다. 색인된 블록이 없는 경우(`to == 0`)는 지금처럼 빈 결과가 맞다. geth도 `[0, 0]`을 빈 결과로 답한다.
- 단점: `fromBlock`을 노드 헤드에 맞춰 보내는 클라이언트는 색인이 뒤처진 동안 오류를 받는다. geth도 같은 경우 오류를 내므로 호환성 면에서는 문제가 아니다.

### nit

- **R3-n1** `TestPageDefaultsMatchResolvers`가 `generic` 필드의 리졸버 기본값과 `Subscription` 페이지 필드를 보지 않는다. 2.4에 적었다.
- **R3-n2** 문서 세 곳. 4장에 적었다.

---

## 4. 문서 대조

`docs/CONFIG.md:212-235`, `docs/API.md:99-114`, `docs/FRONTEND_MIGRATION.md:33-43`을 코드와 맞춰 봤다.

| 문서 내용 | 코드 | 일치 |
| --- | --- | --- |
| 기본 페이지 10, 토큰·reorgs 20, `dynamicContractEvents` 100 | `limits.go:280-297`, `constants.go:134` | 예 |
| 변수 기본값을 계산한다 | `limits.go:65-107` | 예(null도 같다) |
| 토큰 목록 0 이하 기본, 100에서 자름, 음수 offset 0 | `resolvers_token.go:81-84`, `:305-318` | 예 |
| 깊이·복잡도·속도 제한은 설정값 | `internal/config/config.go`의 `api.graphql.*`, `api.rate_limit` | 예 |
| 역순·빈 체인·제네시스 해시는 빈 결과 | `methods_logs.go:57-62`, `:202-207` | 예(R3-m1로 바뀔 수 있음) |
| `eth_getFilterChanges`는 범위 상한 없음 | `filter_manager.go:424` 경로 | 예 |

어긋나는 곳이다. 모두 nit다(R3-n2).

- `CONFIG.md:215`, `FRONTEND_MIGRATION.md:37`은 `executionCalls`를 50으로 적는다. 비용은 최소 128행으로 잡는다(`limits.go:320-327`).
- `CONFIG.md:218`의 "프래그먼트는 이름마다 한 번만 계산한다"는 이제 "연산마다"다(`limits.go:71`).
- `FRONTEND_MIGRATION.md:40`의 "Page with `after` or `offset`"은 `searchTokens`에 맞지 않는다. 그 필드에는 둘 다 없다.

---

## 5. 브랜치 전체

- `git diff main...HEAD`는 42개 파일이다. merge-base가 main 끝이므로 리베이스 충돌은 없다.
- 빌드, vet, lint, 지정된 단위 시험, 스키마·메서드·프론트엔드 스냅샷이 모두 통과했다(`validation-3.md`).
- 새 동시성 코드는 이번 수정에 없다. race 반복은 다시 돌리지 않았다.
- 공개 저장소 점검: 코드·문서 diff에 이슈 번호, 사내 URL, 로컬 절대 경로가 없다.
  - `10.0.0.1~3`은 제한기 시험의 가짜 클라이언트 주소다(`internal/api/middleware/ratelimit_test.go`). 서버 주소가 아니다.
  - 기록 문서의 `SEC-06` 같은 ID는 main에 이미 있는 이 저장소의 분석 문서 ID다(`docs/analysis/refactoring-v2-verification.md`).
  - 브랜치 이름과 커밋 메시지에도 티켓 키와 도구 서명이 없다.

---

## 6. 확인하지 않은 것

- PostgreSQL 실제 저장소로 `blockHash` 거르기와 토큰 limit을 돌리지 않았다. 코드와 Pebble로만 확인했다.
- R3-M2는 단위 시험 스키마로만 쟀다. 실서버 스키마 크기로 재지 않았다.
- R3-M3은 코드로만 확인했다.
- P0-3 브랜치와 병합한 트리는 빌드하지 않았다.
- `make test-ci-short`는 지시대로 돌리지 않았다.
