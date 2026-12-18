# V2-P0-4 재검토 (리뷰 후 수정)

검토 대상은 브랜치 `fix/api-dos-guards`의 `783323f`다. 로컬 main `b29b71f` 위로 리베이스했고 충돌은 없었다(커밋 22개).
첫 검토(`review.md`)가 반려한 B1, M1, M2를 고쳤다는 구현 기록(`progress.md` 17장)은 믿지 않고 코드와 임시 시험으로 다시 확인했다.
임시 시험 파일은 돌린 뒤 지웠고 커밋하지 않았다. 줄 번호는 이 브랜치 기준이다.

검토 중에 로컬 main이 `5bc0e5d`(#282~#284)로 앞으로 갔다. 이 브랜치와 겹치는 파일은 없고 `git merge-tree`도 충돌 없이 끝났다(6장).

## 1. 결론

판정은 **머지 불가**다.

- B1은 고쳐졌다. `toBlock` 0을 최신 높이로 바꾼 뒤 범위를 검사하고, 첫 조각을 읽기 전에 거절한다.
- M2는 고쳐졌다. 다만 시험이 `reorgs`와 `dynamicContractEvents`의 리졸버 변경은 잡지 못한다(minor).
- M1은 반만 고쳐졌다. 비용 계산은 맞게 바뀌었다. 하지만 `tokens`, `tokenHolders`, `searchTokens`는 0 이하의 `limit`에서 여전히 저장소 전체를 읽는다.
  비용은 20행(또는 10행)으로 잡히므로, 키 없이 보낸 요청 하나가 별칭 100개로 전체 읽기 100번을 시킬 수 있다. 이 PR에서 고쳐야 한다(R2-M1).
- 새로 찾은 major가 하나 있다. 연산 정의의 변수 기본값(`query($p: PaginationInput = {limit: 100})`)을 비용 계산이 보지 않는다(R2-M2). 기존 결함이다.

R2-M1을 고치면 머지 가능으로 본다. R2-M2는 같은 PR에서 고치기를 권하지만 단독으로 머지를 막지는 않는다.

---

## 2. 반려 항목 재판정

| 항목 | 판정 | 요약 |
| --- | --- | --- |
| B1 `eth_getLogs` `toBlock` 0 우회 | OK | 2.1 |
| B1 남은 점: 제네시스 `blockHash` | 수정 필요(minor, 기존 결함) | 2.1, R2-m2 |
| B1 남은 점: 헤드 경합 | OK(이론상 창만 남음, minor) | 2.1, R2-m1 |
| B1 `eth_getFilterChanges` | 범위 밖(첫 검토 m5) | 2.1 |
| M1 비용 계산 | OK | 2.2 |
| M1 리졸버가 전부 읽는 목록 | 수정 필요 | R2-M1 |
| M2 `pageDefaults` 누락 | OK | 2.3 |
| M2 시험이 리졸버 변경을 잡는가 | 수정 필요(minor) | 2.3, R2-m3 |
| 문서 | 수정 필요(minor) | 4장 |

### 2.1 B1 로그 조회 상한

**`toBlock` 0의 해석.** 포트는 `ToBlock` 0을 "최신까지"로 정한다(`pkg/core/port/core.go:158-160`).
`getLogsBounded`는 `to == 0`이면 최신 높이를 읽어 `to`로 쓴다(`pkg/api/jsonrpc/methods_logs.go:182-190`).
범위 검사는 그 뒤에 한다(`:198-200`). 첫 조각 읽기(`:212`)보다 앞이다. 판정 OK.

**입력별 결과.** 최신 높이 50,000, 블록당 로그 1개인 계약 준수 목 저장소로 임시 시험을 돌렸다.

| 요청 | 결과 | 저장소 읽기 |
| --- | --- | --- |
| `toBlock "0x0"`, `"earliest"`, 숫자 `0`, 문자열 `"0"` | `-32060` | 0회 |
| `fromBlock 0x0, toBlock "latest"` / `"pending"` | `-32060` | 0회 |
| `{}`, `{fromBlock: 0x1}` (필드 생략) | `-32060` | 0회 |
| `toBlock -1` (숫자) | `-32060` | 0회 |
| `fromBlock 0x20, toBlock 0x10` (역순) | 저장소 응답 그대로, 행 상한 적용 | 1회 `[32, 16]` |
| `fromBlock 0xc351, toBlock 0x0` (역순, 최신 위) | 빈 결과 | 1회 `[50001, 0]` |
| 제네시스 `blockHash`, 최신 50,000 | `-32060` | 0회 |
| 제네시스 `blockHash`, 최신 500 | **블록 0~500의 로그 501개** | 1회 `[0, 500]` |

역순 범위는 실제 두 저장소가 오류로 답한다(`pkg/storage/pebble_logs.go:28-31`, `pkg/storage/postgres/logs.go:107-109`). 그래서 실서버에서는 `-32603`이다. 기존 동작이다.

**필터 메서드.** `eth_getFilterLogs`는 같은 `getLogsBounded`를 탄다(`methods_filter.go:359`). OK.
`eth_getFilterChanges`는 다른 경로다. `GetLogsSinceLastPoll`이 마지막 조회 다음 블록부터 현재 높이까지 저장소를 직접 읽는다(`filter_manager.go:443-448`).
여기서는 `ToBlock`이 0이 될 수 없다(`:440-442`에서 먼저 돌아간다). 그래서 B1 우회는 없다.
범위와 행 상한이 없는 문제는 첫 검토 m5 그대로다. 호출자가 범위를 고를 수 없고 5분 동안 색인된 블록 수로 묶인다. 범위 밖으로 둔다.

**헤드 경합.** `to`를 한 번 정하면 조각마다 `FromBlock`, `ToBlock`을 명시해 넘긴다(`:206-211`). 최신 높이가 그 사이에 올라가도 범위가 넓어지지 않는다.
임시 시험에서 첫 조회 9,000, 다음 조회 60,000을 돌려주는 저장소로 확인했다. 9,001행만 읽었고 가장 큰 `ToBlock`은 9,000이었다.
예외가 둘 있다(R2-m1).

- 최신 높이가 0일 때(색인 전이거나 제네시스만 있을 때) `to`가 0으로 남는다. 조각 `[0, 0]`이 저장소에서 다시 열린 범위가 된다.
- 역순 경로(`:191-197`)는 원래 필터를 넘긴다. `toBlock`이 0이었다면 저장소가 `[from, 그때의 최신]`을 읽는다.

높이를 0에서 50,000으로, 16에서 50,000으로 바꾸는 목으로 돌리면 둘 다 5만 행가량을 다 읽은 뒤에 `-32060`을 냈다.
실제로는 두 조회 사이 몇 마이크로초 동안 색인된 블록만 더 읽힌다. 행 상한도 뒤에서 막는다. 그래서 minor다.

**제네시스 `blockHash`.** 포트 `LogFilter`에는 블록 해시 조건이 없다(`core.go:154-171`). 저장소는 블록 번호로만 거른다.
`blockHash` 분기는 `FromBlock = ToBlock = 블록 번호`를 넣는다(`methods_logs.go:47-59`). 제네시스면 둘 다 0이고, 0은 "최신까지"로 읽힌다.

- 10,000블록 이하 체인: **다른 블록의 로그를 제네시스 로그로 돌려준다.** 거절이 아니라 틀린 응답이다(위 표).
- 10,001블록 이상 체인: `-32060`으로 거절한다.

이 결함은 이 브랜치 전부터 있었다. main의 `blockHash` 분기는 같고(diff 없음), 저장소에 `{0, 0}`을 그대로 넘겨 전 범위를 읽었다.
이 브랜치는 큰 체인에서 이것을 거절로 바꿨을 뿐이다. `TestGetLogsGenesisBlockHashIsBounded`(`methods_logs_limit_test.go:157-166`)는 이 거절을 기대값으로 굳힌다.

가장 작은 수정은 `blockHash` 분기에서 블록 번호가 0이면 빈 목록을 돌려주는 것이다. EVM 제네시스 블록에는 트랜잭션이 없어서 로그도 없다.
(이 저장소에 블록 0에 로그를 쓰는 경로가 없는지는 확인 안 함.) 방어로 결과를 `log.BlockHash == hash`로 한 번 더 거르면 다른 블록 로그가 섞일 수 없다.
같은 수정으로 R2-m1의 첫 예외도 닫으려면 `getLogsBounded`에서 정해진 `to`가 0이면 저장소를 읽지 않고 빈 목록을 돌려준다.
시험은 기대값을 `-32060`에서 빈 결과로 바꾼다.

**시험 저장소.** `rangeLogStore`는 이제 `ToBlock` 0을 최신으로 읽는다(`methods_logs_limit_test.go:38-41`). OK.
실제 저장소와 다른 점이 둘 남는다. `to`가 최신을 넘으면 PostgreSQL은 최신으로 자른다(`postgres/logs.go:117-120`). 두 저장소 모두 역순 범위는 오류다.
그래서 `TestGetLogsInvertedRangeIsRowBounded`(`:169-176`)는 실서버에서 일어나지 않는 경로를 시험한다. nit다.

### 2.2 M1 0 이하 `limit`의 비용

`explicitPage`가 0 이하를 그 필드의 기본 페이지로 계산한다(`pkg/api/graphql/limits.go:207-212`). `limit`/`first`와 `pagination.limit` 두 곳 모두 거친다(`:188-202`).

| 입력 | `blocks { nodes { number } }` 비용 |
| --- | --- |
| 변수 `{"limit": 0}`, `-5`, `-1e300` | 21 |
| 변수 `{"limit": "0"}`(문자열), `null` | 21 |
| 인라인 `limit: 0`, `-5` | 21 (구현자 시험) |

- 큰 음수 정수 리터럴은 `Sscan`이 실패해 1,000으로 본다(`:292-296`). 더 비싸게 잡으니 안전하다.
- 페이지 인자는 `Query` 필드와 `Subscription.newPendingTransactions`에만 있다(`pkg/app/testdata/api/graphql-schema.txt:849-976`, `:1063`). 연결 타입 안에는 페이지 인자가 없다.
  그래서 페이지 안의 페이지는 별칭과 fragment로만 겹치고, 배수 곱셈은 기존 시험이 다룬다.

리졸버가 0 이하를 실제로 어떻게 읽는지 모든 페이지 필드를 열어 봤다.

| 리졸버 | 0 이하일 때 | 근거 |
| --- | --- | --- |
| `parsePaginationParams`, `graphql.Page`, `graphql.Pagination` 사용 필드 (core, dex, agg, records, StableNet `resolvers_wbft.go:177`) | 10행 | `resolver_helpers.go:63-90`, `extension.go:166-181` |
| StableNet 직접 파싱 (`resolvers_consensus.go:165,222`, `resolvers_wbft.go:292,373`, `systemcontracts/api/resolvers.go:228,482,555`) | 10행 | `l > 0`일 때만 받음 |
| `topMiners`, `topAddressesBy*`, `search`, `recentSetCodeTransactions`, `topFeePayers` | 10행 | `l > 0` 검사 |
| `reorgs` | 20행 | `resolvers_reorg.go:29-33` |
| `dynamicContractEvents` | 100행 | `resolvers_dynamic_contract.go:96-104` |
| `executionCalls` | 오류 | `schema_execution_calls.go:35-38` |
| **`tokens`, `tokenHolders`** | **전부 읽음** | `resolvers_token.go:302-316`가 값을 그대로 넘김 |
| **`searchTokens`** | **전부 반환** | `resolvers_token.go:80-83`가 값을 그대로 넘김 |

비용 계산 자체는 OK다. 하지만 세 필드는 R2-M1로 남는다.

### 2.3 M2 공유 상수와 시험

- `pageDefaults`에 `tokens`, `tokenHolders`가 들어갔다(`limits.go:220-225`).
- 상수 세 개를 리졸버와 함께 쓴다(`limits.go:230-237`, `resolvers_token.go:303`, `resolvers_reorg.go:32`, `resolvers_dynamic_contract.go:96`). OK.
- `tokens { nodes { address } }`는 이제 41이다(구현자 시험, 임시 시험 모두).

`TestPageDefaultsMatchResolvers`(`limits_test.go:357-367`)가 잡는 것과 못 잡는 것은 다음과 같다.

- 잡는다: `parsePaginationParams`와 `parseTokenPagination`의 기본값이 바뀌는 경우. 두 함수를 직접 부른다(`:358-359`).
- 못 잡는다: `resolveReorgs`가 `reorgsDefaultLimit` 대신 `50`을 쓰게 바뀌는 경우. 시험은 `pageDefaults`를 같은 상수로 만든 맵과 비교할 뿐이다(`:360-366`). 항진식이다.
  `dynamicContractEvents`도 같다.
- 못 잡는다: 자기 기본값을 가진 새 페이지 필드가 생기는 경우.

시험을 실제로 만드는 방법이다(R2-m3).

1. 필드마다 `limit`을 뺀 문서를 스키마로 실행하고, 저장소 목이 받은 `port.Page.Limit`(또는 `limit` 인자)을 기록한다.
   `reorgs`는 `GetReorgs`, `dynamicContractEvents`는 그 저장소 호출, 토큰 목록은 `ListTokensByStandard`, `GetTokenHolders`다.
2. 기록한 값이 `defaultPageSize(필드 이름, 필드 정의)`와 같은지 본다.
3. 스키마의 `Query` 필드 가운데 `limit`/`first`/`pagination` 인자를 가진 것을 모두 모아, 1의 표에 없는 필드가 있으면 실패시킨다. 새 필드가 생기면 표에 넣기 전까지 실패한다.

덧붙여 `TestQueryCostTokenListsUseTheirDefault`(`limits_test.go:369-375`)는 `tokenHolders(tokenAddress: ...)`를 쓴다. 스키마의 인자 이름은 `token`이다. 비용 계산은 검증을 하지 않아 통과한다. nit다.

---

## 3. 새로 찾은 결함

### R2-M1 (major, 이 PR에서 수정 필요) 토큰 목록의 0 이하·과대 `limit`이 전체 읽기다

- `parseTokenPagination`은 `limit`을 검사 없이 넘긴다(`resolvers_token.go:302-316`). 음수 `offset`도 그대로다.
- 저장소는 `limit <= 0`을 "전부"로 읽는다. Pebble은 `scanPageOrAll`과 `scanLoadedPage`가 1,024개씩 끝까지 읽고 항목마다 보유자 레코드를 따로 읽는다(`pkg/storage/page_unbounded.go:13-33`, `pebble_token_holder.go:87-110`).
  PostgreSQL은 `defaultAll: true`다(`pkg/storage/postgres/tokens.go:182`, `:316`).
- `searchTokens`도 값을 그대로 넘긴다(`resolvers_token.go:80-83`). PostgreSQL은 `limit > 0`일 때만 `LIMIT`을 붙인다(`postgres/tokens.go:347-350`).
- 비용은 `tokenHolders(token: X, pagination: {limit: 0}) { nodes { holder } }` 하나가 41이다(임시 시험). 별칭 100개면 4,100이라 기본 상한 5,000 안에서 실행된다.
  그 요청 하나가 토큰 X의 보유자 색인 전체 읽기를 100번 시킨다. 키가 필요 없는 경로이고 기본 속도 제한은 주소당 초당 100개다.
- `limit`이 1,000을 넘는 경우도 같다. 비용은 1,000행으로 잘리지만 리졸버는 그 값을 그대로 쓴다. 첫 검토가 범위 밖으로 적은 기존 결함과 같은 줄이다.
- main에도 있던 결함이다. 이 브랜치가 더 나쁘게 만들지는 않았다. 그래도 이 PR에서 고쳐야 한다고 판단한다.
  - 사실: 첫 검토 M1의 고치는 방향이 "리졸버에서 상한을 거는 것이 맞다"였다(`review.md` 2장 M1). 구현 기록은 이것을 하지 않았다고 적었다(`progress.md` 17장 M1 "남는 점").
  - 사실 기반 의견: 이 PR의 목적은 GraphQL 비용 우회를 막는 것이다. 비용을 맞게 계산해도 리졸버가 그 값을 따르지 않으면 상한이 무의미하다.
  - 의견: 수정이 몇 줄이다. 따로 미룰 이유가 없다.
- 고치는 방법: `parseTokenPagination`이 `l > 0`일 때만 받고 `maxListMultiplier`(1,000) 또는 `DefaultMaxPaginationLimit`(100)으로 자른다. `offset`은 `o >= 0`일 때만 받는다.
  `searchTokens`도 `l > 0`이 아니면 10, 위로는 같은 상한을 쓴다. 비용 계산의 기본 페이지와 맞게 된다.
- 단점: `limit: 0`을 "전부"로 쓰던 클라이언트가 20행만 받는다. `pkg/app/testdata/frontend/documents.json`에는 리터럴 `limit: 0`이 없다. 변수로 0을 보내는지는 확인 안 함.
  문서에 동작 변경을 적어야 한다.
- RED 시험: 목 저장소가 받은 `port.Page.Limit`이 `limit: 0`, `-1`, `1000000`에서 모두 양수이고 상한 이하인지 본다.

### R2-M2 (major, 이 PR에서 수정 권장, 기존 결함) 연산 변수의 기본값을 비용이 보지 않는다

- 비용 계산은 요청 본문의 `variables`만 읽는다(`limits.go:273-301`, `request.go:55`). 변수가 없으면 `ok`가 거짓이라 기본 페이지로 계산한다.
- graphql-go는 변수가 없거나 null이면 연산 정의의 기본값을 쓴다(graphql-go v0.8.1 `values.go:92-95`).
- 임시 시험 결과다.
  - `query Q($p: PaginationInput = {limit: 100})`에 `transactions(pagination: $p) { nodes { 6개 필드 } }` 별칭 100개: 변수를 안 보내면 7,100, 같은 값을 보내면 70,100이다. 열 배 적게 잡는다.
    별칭 70개면 4,970으로 실행되고 실제로는 7,000행을 만든다.
  - `query($l: Int = 1000)`의 `reorgs(limit: $l)` 별칭 50개: 비용 1,050, 실제 최대 50,000행이다.
  - R2-M1을 고치지 않으면 `$p: PaginationInput = {limit: 1000000}`으로 토큰 목록 전체 읽기도 된다.
- main에서는 변수가 없으면 배수 1이었다. 이 브랜치가 기본 페이지로 올려서 차이가 줄었다. 기존 결함이다.
- 고치는 방법: `queryCost`가 연산마다 `op.VariableDefinitions`의 `DefaultValue`(AST)를 모은다. `intValue`와 `objectField`에서 요청 변수가 없거나 nil이면 그 AST 값을 읽는다. 15줄 안팎과 시험 하나다.
- 이 PR에서 고치지 않으면 README 후속 목록에 넣는다.

### minor

- **R2-m1 헤드 경합의 남은 창.** 2.1에 적었다. 정해진 `to`가 0이면 읽지 않고 빈 목록을 돌려주고, 역순 범위는 저장소에 넘기지 않고 빈 목록이나 `-32602`로 답하면 닫힌다.
  역순을 저장소에 넘기지 않으면 실서버에서 나던 `-32603`과 Error 로그도 없어진다.
- **R2-m2 제네시스 `blockHash`가 다른 블록 로그를 돌려준다.** 2.1에 적었다. 기존 결함이고 DoS가 아닌 정확성 문제다. 3줄 수정이라 이 PR에 넣기를 권한다.
- **R2-m3 `TestPageDefaultsMatchResolvers`가 항진식이다.** 2.3에 적었다.
- **R2-m4 IPv6 주소 단위 제한.** 제한기는 연결 상대 주소 문자열 하나를 키로 쓴다(`ratelimit.go:135`, `:170-176`). IPv6 /64 하나를 가진 클라이언트는 주소를 계속 바꿔 매번 새 버스트를 받는다.
  65,536개 상한 때문에 메모리는 묶인다. 기존 동작이고 범위 밖이다. 후속으로 IPv6는 /64로 묶는 것을 제안한다.

---

## 4. 문서 대조

`docs/CONFIG.md:213-232`, `docs/API.md:99-114`, `docs/FRONTEND_MIGRATION.md:33-41`을 코드와 맞춰 봤다.

| 문서 값 | 코드 | 일치 |
| --- | --- | --- |
| `/graphql` 1 MiB, 413, `REQUEST_TOO_LARGE` | `request.go:21`, `:83-90` | 예 |
| `/api` 2 MiB, 413, `status "0"` | `etherscan/handler.go:131`, `:143-150`, `:629-631` | 예 |
| JSON-RPC 본문 2 MiB(파싱 오류), 배치 100(`InvalidRequest`) | `jsonrpc/server.go:41-48`, `:121-126` | 예 |
| 배치 429, `Retry-After: 1`, `-32005` | `server.go:135-138`, `:178-186`, `types.go:40` | 예 |
| 로그 10,000블록·10,000행, 필터 4,096, `-32060` | `methods_logs.go:162-172`, `filter_manager.go:312`, `types.go:41` | 예 |
| `toBlock` 0·`earliest`는 최신까지 | `methods_logs.go:182-190` | 예 |
| 제한기 주소 65,536 | `ratelimit.go:19` | 예 |
| CEL 캐시 4,096 | `notifications/expression.go:71` | 예 |
| 스트림 4 KiB, close 1009 | `subscription_stream.go:29`, `:98`, gorilla v1.5.0 `conn.go:925` | 예 |

어긋나는 곳이다. 모두 minor다.

- `CONFIG.md:214-215`는 0 이하 `limit`을 "그 리졸버가 돌려주는 기본 행 수로 계산한다"고 쓴다. 계산은 맞지만 `tokens`, `tokenHolders`, `searchTokens`의 리졸버는 기본 행이 아니라 전부를 돌려준다. R2-M1을 고치면 맞게 된다.
- `API.md:101`은 "값은 고정"이라고 쓰지만 표의 깊이·복잡도는 설정값이다(`api.graphql.max_depth`, `max_complexity`, `internal/config/config.go:322-325`, `:736-737`).
- 기본 행 목록(`CONFIG.md:215`, `FRONTEND_MIGRATION.md:37`)에 `executionCalls`가 없다. 스키마 기본 50이고 비용은 최소 128로 잡는다(`limits.go:262-266`).
- `FRONTEND_MIGRATION.md:39`의 제목 "`eth_getLogs` and filters"는 `eth_getFilterChanges`도 묶인다고 읽힌다. 그 메서드에는 상한이 없다.
- P0-3을 합치면 `API.md` 표에 `-32002`(스코프 없음)를 더해야 한다.

---

## 5. 그 밖의 바뀐 파일

첫 검토 뒤에 바뀐 파일은 `limits.go`, `limits_test.go`, 리졸버 세 개, `methods_logs.go`, `methods_logs_limit_test.go`, 문서 셋이다(`git diff --stat 661109f..HEAD`).
위에 적은 것 말고 새 결함은 찾지 못했다.

- `explicitPage`는 스키마 없는 `QueryCost`(`def == nil`)에서 0 이하를 1로 본다(`limits.go:241-244`). 예전과 같다.
- `pageDefaults`는 필드 이름만 키로 쓴다. 지금 스키마에서 `tokens`, `reorgs` 같은 이름의 페이지 필드는 `Query`에만 있어 겹치지 않는다.
- `getLogsBounded`의 `uint64` 계산은 넘치지 않는다. 범위 검사 전에 `from <= to`가 보장되고, 조각 끝이 `to`에 닿으면 `start`를 늘리기 전에 돌아간다(`:220-223`).

첫 검토에서 OK였던 파일(`lru.go`, `ratelimit.go`, `charger.go`, `filter_manager.go`, `expression.go`, `request.go`, `server.go`, `etherscan/handler.go`, `subscription_stream.go`)도 다시 읽었다. 위 R2-m4 말고 새로 적을 것은 없다.
첫 검토의 M3(클라이언트별 필터 상한)는 여전히 사용자 결정 대기다.

---

## 6. P0-3 브랜치와의 충돌

`git merge-tree --write-tree fix/api-scopes-and-ssrf HEAD`의 결과다. P0-3 쪽은 `9e7f42f`이고 `b29b71f` 위에 있다.

- 충돌 1건: `pkg/api/jsonrpc/types.go`. 두 쪽이 `Unauthorized` 줄 뒤 같은 자리에 상수를 넣는다.
  - P0-3: `Forbidden = -32002`.
  - 이 브랜치: `RateLimited = -32005`, `LimitExceeded = -32060`.
  - 해결: 세 줄을 모두 남긴다. 코드 순서대로 `Forbidden`, `RateLimited`, `LimitExceeded`로 둔다.
- 자동 병합 3건: `docs/CONFIG.md`, `pkg/api/jsonrpc/methods_extended_test.go`, `pkg/api/subscription_stream.go`.
  병합 결과의 `subscription_stream.go`는 스코프 검사(P0-3) 뒤에 `SetReadLimit`(이 브랜치)이 함께 있다. 의미 충돌은 없다.
- P0-3 diff에 이 브랜치가 시그니처를 바꾼 `FilterManager.NewFilter` 호출이 없다. 그래서 자동 병합 뒤 컴파일이 깨질 곳은 찾지 못했다. 병합한 트리를 실제로 빌드하지는 않았다.
- 새 main `5bc0e5d`와도 `git merge-tree`를 돌렸다. 충돌이 없고, main이 바꾼 파일과 이 브랜치가 바꾼 파일 사이에 겹치는 것이 없다.

---

## 7. 확인하지 않은 것

- PostgreSQL 실제 저장소로 R2-M1과 B1 경로를 재현하지 않았다. 코드와 목 저장소로만 확인했다.
- R2-M2에서 리졸버가 실제로 기본값 100을 받는지는 실행 경로로 재지 않았다. graphql-go의 코드(`values.go:92-95`)로만 확인했다.
- 블록 0에 로그를 쓰는 저장 경로가 없는지는 찾지 않았다.
- P0-3과 병합한 트리는 빌드하지 않았다.
- `make test-ci-short`는 지시대로 돌리지 않았다.
