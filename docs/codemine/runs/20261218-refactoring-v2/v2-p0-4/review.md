# V2-P0-4 검토

검토 대상은 브랜치 `fix/api-dos-guards`다. main `cc32c9d` 위로 리베이스했고 충돌은 없었다(커밋 14개).
구현 문서는 읽기만 했다. 판단은 코드와 직접 돌린 시험으로 했다.

## 1. 결론

판정은 **머지 불가**다. blocker 1건, major 3건, minor 9건이 나왔다.

- blocker는 `eth_getLogs` 상한을 `toBlock: "0x0"` 또는 `"earliest"` 하나로 우회하는 경로다.
  저장소 포트에서 `ToBlock 0`은 "최신"을 뜻하는데 새 상한 코드는 이것을 블록 0으로 본다.
  PostgreSQL에서는 범위와 행 상한이 모두 무력하다.
- major는 GraphQL 기본 페이지 크기 반영을 `limit: 0`으로 우회하는 경로,
  `tokens`·`tokenHolders`의 기본값 누락, 전역 필터 상한을 한 클라이언트가 독점하는 문제다.
- 나머지 가드(fragment 메모, 본문 상한, 배치 차감, 필터 ID, 제한기 LRU, CEL 캐시 상한, 스트림 읽기 한도, `/api` 본문 상한)는 의도대로 동작한다.

blocker와 앞의 두 major는 같은 PR에서 몇 줄로 고칠 수 있다. 고친 뒤 RED 시험을 더하면 머지 가능으로 본다.

---

## 2. 결함 목록

### B1 (blocker) `eth_getLogs`, `eth_getFilterLogs` 상한 우회: `toBlock` 0

- 판정: 수정 필요.
- 포트 계약은 `ToBlock`이 0이면 열린 범위(최신까지)라고 정한다(`pkg/core/port/core.go:158-160`).
  두 저장소가 실제로 그렇게 읽는다. Pebble은 `pkg/storage/pebble_logs.go:33-45`, PostgreSQL은 `pkg/storage/postgres/logs.go:117-120`이다.
- 새 코드 `getLogsBounded`(`pkg/api/jsonrpc/methods_logs.go:178-209`)는 `to`를 블록 번호로만 다룬다.
  - `from > to`이면 저장소에 그대로 넘긴다(`:180-182`). 이 경로에는 행 상한도 없다.
  - `from = to = 0`이면 범위 1블록으로 통과한다. 조각 `[0, 0]`이 저장소에서 `[0, 최신]`이 된다.
- `toBlock`은 `parseBlockNumber`가 `"earliest"`, `"0x0"`, `0`을 모두 0으로 바꾼다(`methods_logs.go:226-228`, `:243-256`).
  `blockHash`로 제네시스 블록을 주면 `FromBlock = ToBlock = 0`이 된다(`:56-58`).
  `eth_newFilter`도 같은 파서를 쓰므로 `eth_getFilterLogs`가 같은 경로를 탄다(`methods_filter.go:55-61`, `:359`).
- 재현: 포트 계약대로 동작하는 목 저장소(최신 높이 50,000, 블록당 로그 1개)로 시험을 임시로 돌렸다. 시험 파일은 지웠다.

| 요청 | 결과 | 저장소 읽기 |
| --- | --- | --- |
| `fromBlock 0x1, toBlock 0x0` | 오류 없이 50,000행 반환 | 1회, `[1, 50000]` |
| `fromBlock 0x1, toBlock "earliest"` | 오류 없이 50,000행 반환 | 1회, `[1, 50000]` |
| `fromBlock 0x0, toBlock 0x0` | `-32060`, 하지만 50,001행을 먼저 읽음 | 1회, `[0, 50000]` |
| `fromBlock 0x0, toBlock 0x4e20` | `-32060`, 읽지 않음 | 0회 |
| `eth_newFilter{0x1, earliest}` 후 `eth_getFilterLogs` | 오류 없이 50,000행 반환 | 1회, `[1, 50000]` |

- 영향: PostgreSQL에는 저장소 쪽 범위 검사가 없다. 그래서 위 요청이 전 체인의 로그를 한 번에 메모리에 올린다. 이 가드가 막으려던 경로 그대로다.
  Pebble은 저장소에 원래 10,001블록 검사가 있어 범위는 묶이지만(`pebble_logs.go:47-51`), `from > to` 경로는 행 상한을 거치지 않는다.
- 시험이 놓친 이유: 새 시험의 목 저장소 `rangeLogStore`(`methods_logs_limit_test.go:26-35`)는 `ToBlock 0`을 블록 0으로 읽는다. 포트 계약과 다르다.
- 고치는 방향: `getLogsBounded` 맨 앞에서 `to == 0`이면 최신 높이로 바꾼다(저장소와 같은 해석). 그다음 범위 검사를 하고, 모든 경로(역순 범위 포함)에 행 상한을 건다.
  목 저장소는 포트 계약대로 `ToBlock 0`을 최신으로 읽게 고치고, 위 표의 다섯 요청을 RED 시험으로 넣는다.

### M1 (major) GraphQL 기본 페이지 크기 우회: 0 이하의 명시적 `limit`

- 판정: 수정 필요.
- `pageSize`(`pkg/api/graphql/limits.go:188-202`)는 명시적 값이 있으면 `clampPage(n)`(`:245`)을 쓴다. 0과 음수는 1이 된다.
- 리졸버는 0 이하를 "생략"으로 본다. `parsePaginationParams`는 `l > 0`일 때만 받는다(`resolver_helpers.go:73-79`). 그래서 10행을 돌려준다.
  `reorgs`는 `limit <= 0`이면 20행이다(`resolvers_reorg.go:31-33`).
  `tokens`, `tokenHolders`는 0 이하를 그대로 저장소에 넘긴다(`resolvers_token.go:300-308`). Pebble은 `limit <= 0`이면 전부 읽는다(`pkg/storage/page_unbounded.go:13-33`, `pebble_token_holder.go:102`, `pebble_token_metadata.go:259`).
- 재현(임시 시험, 지웠다):
  - `blocks { nodes { number } }`는 21, `blocks(pagination: {limit: 0})`는 3, `limit: -5`도 3이다.
  - `tokenHolders(..., pagination: {limit: 0})`는 3이다. 실제로는 그 토큰의 보유자 전부를 읽는다.
  - `TestHandlerRejectsOmittedLimitAliasFlood`의 별칭 100개 쿼리에 `pagination: {limit: 0}`만 붙이면 비용이 800이 된다. 기본 한계 5000에서 그대로 실행됐다(HTTP 200, 데이터 반환).
- 고치는 방향: 명시적 값이 0 이하이면 `defaultPageSize`를 쓴다. `limit <= 0`을 "전부"로 읽는 목록(`tokens`, `tokenHolders`)은 리졸버에서 상한을 거는 것이 맞다. 이 작업에서 못 하면 비용 쪽에서 `maxListMultiplier`로 계산한다.

### M2 (major) `pageDefaults`에 `tokens`, `tokenHolders` 누락

- 판정: 수정 필요.
- `parseTokenPagination`의 기본값은 20이다(`resolvers_token.go:300-303`). `tokens`(`:43`)와 `tokenHolders`(`:156`)가 쓴다.
- `pageDefaults`(`limits.go:210-213`)에는 `reorgs`와 `dynamicContractEvents`만 있다. `progress.md` 4장의 grep 근거에도 이 함수가 빠졌다.
- 재현: `tokens { nodes { address } }`와 `tokenHolders { nodes { holder } }`가 둘 다 21이다. 실제 기본 행 수 20으로 계산하면 41이다. 비용이 절반으로 잡힌다.

### M3 (major) 전역 필터 상한을 한 클라이언트가 독점

- 판정: 범위 밖(설계 결정 필요). 머지를 막지는 않지만 사용자 판단을 받아야 한다.
- 상한 `maxFilters = 4096`은 서버 전체 하나다(`filter_manager.go:123`, `:312`). 호출자 구분이 없다.
- 한 주소로 독점할 수 있다. 기본 속도 제한(초당 100개, 버스트 200)에서 4,096개를 만드는 데 약 39초 걸린다(`(4096-200)/100`). 배치도 항목마다 차감되므로 더 빠르지 않다.
  필터는 5분 동안 조회가 없을 때만 지워진다(`methods.go:39`, `filter_manager.go:354-363`). 4,096개를 살려 두려면 초당 약 14회(`4096/300`) 조회하면 된다. 제한의 14%다.
  그동안 다른 모든 클라이언트의 `eth_newFilter`는 `-32060`을 받는다.
- 개수만 세고 크기는 세지 않는다. 필터 하나의 주소 목록은 본문 2 MiB 안에서 약 46,000개(약 0.9 MB)까지 들어간다. 4,096개면 약 3.7 GB다. 이 수치는 계산값이고 측정하지 않았다.
- 제안: 클라이언트 주소별 상한(예: 64개)을 전역 상한과 함께 둔다. 필터 하나의 주소와 토픽 개수에도 상한을 둔다. 앞의 것은 charger처럼 미들웨어가 컨텍스트에 클라이언트 키를 실어 주면 된다.

### minor

- **m1 CEL 캐시 교체로 인한 재컴파일.** 평가 경로가 매번 `compileExpressions`를 부른다(`internal/notifications/expression_errors.go:75-77`). 캐시에서 밀려나면 이벤트마다 다시 컴파일한다.
  활성 설정의 서로 다른 식이 4,096개를 넘거나, 키 소유자가 드라이런(`expression_check.go:166`, 같은 캐시를 쓴다)을 계속 돌려 다른 설정의 항목을 밀어내면 수집 경로의 CPU가 늘어난다. API 키가 있어야 하는 경로다.
  제안: 컴파일한 프로그램을 설정에 붙여 두거나 드라이런은 캐시에 넣지 않는다.
- **m2 charger가 제한기를 다시 찾는다.** `ratelimit.go:152`의 charger는 `AllowN(ip, n)`으로 주소를 다시 조회한다(`:121-123`, `:100-112`). 미들웨어 통과와 차감 사이에 그 주소가 밀려나면 새 버스트를 받는다.
  그 사이에 다른 주소 65,536개가 들어와야 하므로 실제로는 어렵다. 미들웨어가 얻은 `*rate.Limiter`를 그대로 잡아 두면 없어진다.
- **m3 배치 전체의 행 수.** 항목마다 1만 행이지만 100개 배치는 응답을 쓰기 전에 최대 100만 행을 `responses`에 모은다(`pkg/api/jsonrpc/server.go:140-174`). 배치 단위의 행 또는 바이트 예산이 없다. 범위 밖.
- **m4 조각 하나는 상한 없이 읽는다.** 행 수 검사는 1,000블록 조각을 다 읽은 뒤에 한다(`methods_logs.go:197-204`). 계획이 받아들인 한계다(포트 `Limit`은 Phase 3A 이후). 범위 밖.
- **m5 `eth_getFilterChanges`의 범위.** `GetLogsSinceLastPoll`(`filter_manager.go:424-455`)은 마지막 조회 이후 모든 블록을 읽는다. 따라잡기 중에는 5분에 수십만 블록일 수 있다. PostgreSQL은 저장소 범위 검사가 없다. `progress.md` 16장이 범위 밖으로 적었다.
- **m6 문서 미갱신.** 체크리스트의 문서 항목을 하지 않았다(`progress.md` 16장). `docs/CONFIG.md:196-208`은 배치 항목별 차감과 `-32005`, 생략한 `limit`의 기본 페이지 계산, 413 `REQUEST_TOO_LARGE`, `eth_getLogs` 상한과 `-32060`, 필터 상한, `/api` 2 MiB를 말하지 않는다. 저장소 규칙은 기능마다 현재 문서를 고치라고 한다.
- **m7 오류 코드.** `-32005`를 속도 제한, `-32060`을 결과 상한에 썼다(`types.go:40-41`). 계획(3.4, 3.6)대로다. 다만 EIP-1474 표에서 `-32005`는 "Limit exceeded"이고, 로그 결과 상한에 이 코드를 쓰는 제공자가 있다고 알고 있다(이 검토에서 원문은 확인 안 함). 코드로 범위 분할을 판단하는 클라이언트는 `-32060`을 모른다. 메시지 `query returned more than 10000 results`는 흔한 문구와 같아 메시지로 판단하는 클라이언트는 동작한다.
- **m8 `fromBlock` 생략의 호환성.** 이 서버는 `fromBlock` 생략을 제네시스로 읽는다(`methods_logs.go:67-69`, 기존 동작). 블록이 1만 개를 넘는 체인에서는 이런 요청이 이제 `-32060`을 받는다. 문서에 적어야 한다.
- **m9 `/api` 2 MiB.** URL 인코딩한 표준 JSON 입력이 큰 컨트랙트 검증 요청은 2 MiB를 넘을 수 있다(확인 안 됨). 413 응답 문구로 원인은 알 수 있다. 문서에 한도를 적는다.

범위 밖 후속으로 하나 더 적는다. 리졸버가 1,000보다 큰 `limit`을 그대로 받는 목록이 있다. `searchTokens`(`resolvers_token.go:80-83`), `topFeePayers`(`x/stablenet/feedelegation/api/resolvers.go:82-85`), `tokens`·`tokenHolders`다. 비용은 1,000으로 묶이지만 실제 행은 더 많다. 기존 결함이다.

---

## 3. 가드별 판정

| 가드 | 판정 | 근거 |
| --- | --- | --- |
| fragment 메모 | OK | 아래 3.1 |
| `/graphql` 본문 1 MiB | OK | 아래 3.2 |
| 기본 페이지 크기 | 수정 필요 | M1, M2 |
| `eth_getLogs` 범위·행 | 수정 필요 | B1 |
| 배치 항목별 차감, `ctx.Err()` | OK | 아래 3.4 |
| 필터 ID 128비트 | OK | 아래 3.5 |
| 활성 필터 상한 | 범위 밖(결정 필요) | M3 |
| 제한기 LRU | OK | 아래 3.6, m2 |
| CEL 캐시 LRU | OK (후속 m1) | 아래 3.7 |
| 스트림 읽기 한도 4 KiB | OK | 아래 3.8 |
| `/api` 본문 2 MiB | OK | 아래 3.9 |

### 3.1 fragment 메모와 순환

- 메모는 fragment 이름 단위다(`limits.go:151-161`). fragment 비용은 펼친 위치와 무관하다. 바깥 필드의 배수는 `Field` 분기가 곱한다(`:128-136`). 타입 조건도 fragment마다 고정이다(`:156`).
- 순환을 만나면 `cyclic`을 켜고 이후 모든 spread를 건너뛴다(`:142-150`). 그래서 순환 문서의 비용은 낮게 나온다. 순환 하나를 앞에 두고 30단 폭탄을 붙인 문서는 비용이 1이었다.
- 그래도 실행되지 않는다. `serveRequest`는 한계 검사 뒤 항상 검증을 돌린다(`request.go:53-75`). 위 문서는 검증에서 278µs 만에 `Cannot spread fragment "C1" within itself via C2`로 거절됐다(임시 시험).
- WebSocket 구독(`/graphql/ws`)은 문서를 실행하지 않는다. 구독 이름만 골라 이벤트 버스에 붙는다(`subscription.go:597-680`). 읽기 한도 4,096바이트도 원래 있다(`:363`).
- REST `/v1`은 고정 문서를 쓰고 `limit`을 1~100으로 검사한다(`internal/api/rest/rest.go:430-433`).
- 멀티체인 `/chains/{id}/graphql`은 같은 `Handler`를 쓰므로 같은 검사를 거친다(`pkg/api/chains.go:119`).
- introspection 필드(`__schema`, `__type`)는 루트 타입의 필드 목록에 없어 배수 1로 남는다. 스키마 크기로 묶이고 깊이 상한 15가 걸린다. 기존 동작이다.

### 3.2 `/graphql` 본문 상한

- `serveRequest` 첫 줄에서 `MaxBytesReader`로 감싼다(`request.go:28-30`). 읽기 오류는 한계 설정과 무관하게 항상 본다(`:115-127`).
- JSON, 폼, `application/graphql` 모두 같은 본문을 읽으므로 우회 경로가 없다. GET 질의 문자열은 `MaxHeaderBytes` 1 MiB가 묶는다(`internal/constants/constants.go:31-32`, `pkg/api/config.go:136`).
- 파싱 전에 막는다(`:31` 다음에 `:45` 파싱).

### 3.3 기본 페이지 크기의 근거 확인

`progress.md` 4장이 든 줄을 모두 열어 봤다.

| 필드 | 인용 | 실제 기본값 | 일치 |
| --- | --- | --- | --- |
| 일반 `pagination` | `resolver_helpers.go:64-67` | 10 | 예 |
| `topMiners`, `topAddressesByGasUsed`, `topAddressesByTxCount` | `resolvers_historical.go:328,649,709` | 10(최대 100) | 예 |
| `search` | `resolvers_search.go:33` | 10 | 예(32행) |
| `recentSetCodeTransactions` | `resolvers_setcode.go:282` | 10(최대 100) | 예 |
| `searchTokens` | `resolvers_token.go:80` | 10 | 예 |
| `reorgs` | `resolvers_reorg.go:29-33` | 20 | 예 |
| `dynamicContractEvents` | `resolvers_dynamic_contract.go:96` | 100(최대 1000) | 예 |
| `executionCalls` | `schema_execution_calls.go:32` | 스키마 기본값 50 | 예 |
| `tokens`, `tokenHolders` | 인용 없음 | 20 | 누락(M2) |

StableNet 확장(`x/stablenet/consensus/api`, `systemcontracts/api`, `feedelegation/api`)은 모두 기본 10이다. 표 불필요가 맞다.

### 3.4 배치 차감과 클라이언트 종료

- 크기 검사 뒤, 실행 전에 `len(batch)-1`을 한 번에 차감한다(`server.go:135-138`). 형식이 틀린 항목도 차감된다. 일부만 실행하지 않는다.
- 항목마다 `ctx.Err()`를 본다(`:143-146`). `eth_getLogs` 항목 안에서는 조각마다 본다(`methods_logs.go:188-190`).
- 제한기는 라우터 전체에 `Use`로 걸린다(`pkg/api/server.go:222-224`). 그래서 `/chains/{id}/rpc`도 charger를 받는다.
- 제한기가 꺼져 있으면 `ChargeFrom`이 항상 허용한다(`charger.go:19-24`).
- 버스트보다 큰 배치는 언제나 429다(`AllowN`의 동작). 기본값(버스트 200, 배치 최대 100)에서는 문제가 없다. 버스트를 99 아래로 설정한 운영에서는 큰 배치가 항상 거절된다. 문서에 적을 일이다(m6).

### 3.5 필터 ID

- `crypto/rand`에서 16바이트를 읽어 `0x` + 32자리로 만든다(`filter_manager.go:322-334`). 읽기 실패는 오류로 돌려준다.
- 이미 있는 ID면 한 번 더 뽑고, 그래도 겹치면 오류다. 기존 필터를 덮어쓰지 않는다.
- `nextID`와 8비트 절단이 없어졌다. 순차 추측도 막힌다.

### 3.6 제한기 LRU

- `GetOrAdd`는 조회와 삽입을 한 뮤텍스 안에서 한다(`internal/lru/lru.go:73-86`). 같은 주소가 버킷을 둘 갖지 않는다. `getLimiter`는 `Get` 실패 뒤 `GetOrAdd`로 첫 버킷을 지킨다(`ratelimit.go:100-112`).
- 교체로 자기 버킷을 초기화하려면, 마지막 요청 뒤에 다른 주소 65,536개가 들어와야 한다. 주소 하나로는 불가능하다.
  주소를 65,537개 이상 가진 공격자는 원래 주소마다 버스트를 받는다. 교체가 더 주는 이득은 한 바퀴가 2초(버스트 200 / 초당 100)보다 짧을 때뿐이다. 즉 초당 32,768개 이상의 새 주소가 필요하다.
  정상 사용자는 밀려나도 새 버스트를 받으므로 거절이 늘지 않는다.
- 클라이언트 주소 해석은 바뀌지 않았다. `extractClientIP`는 연결 상대 주소만 본다(`ratelimit.go:170-176`). 전달 헤더는 앞 단계의 `ClientIP`가 `trusted_proxies`일 때만 반영한다.
- TTL 정리는 LRU 끝에서 멈춘다(`:91-96`). 접근 순서와 `lastAccess`가 같은 순서라 맞다.
- 모든 요청이 뮤텍스 하나를 지난다. 부하 영향은 측정하지 않았다(보류 항목).
- 상한까지 찼을 때 메모리는 항목당 수백 바이트로 보아 수십 MB 이하로 추정한다. 측정하지 않았다.

### 3.7 CEL 캐시

- `sync.Map`을 용량 4,096의 LRU로 바꿨다(`expression.go:68-84`). 식 길이는 원래 2,048자로 묶인다(`:50`). 항목 수와 항목 크기가 모두 묶인다.
- 동시 컴파일 중복은 결과가 같아 안전하다. 교체 뒤 재컴파일 비용은 m1에 적었다.

### 3.8 알림 스트림 읽기 한도

- `Upgrade` 직후 `SetReadLimit(4 KiB)`이다(`pkg/api/subscription_stream.go:98`). 초과하면 gorilla가 1009로 닫고 읽기 고루틴이 끝난다(`:147-155`). `pkg/api`의 goleak 시험이 통과했다.
- 멀티체인 경로(`/chains/{id}/v1/subscriptions/stream`)도 같은 핸들러다(`chains.go:127`).

### 3.9 `/api` 본문 상한

- POST에서 `ParseForm` 전에 감싼다(`internal/api/etherscan/handler.go:142-151`). 초과하면 413과 `NOTOK` 응답이다.
- 이후 `handleVerifySourceCode`의 `ParseForm`과 `FormValue`도 같은 본문을 읽으므로 우회 경로가 없다. multipart는 원래 파싱하지 않는다.

---

## 4. 시험 검증

### 4.1 RED가 진짜인지

수정 코드를 일부러 되돌리고 새 시험을 돌렸다. 확인한 뒤 `git checkout`으로 되돌렸다. 여섯 가드 모두 실패했다.

| 되돌린 것 | 실패한 시험 | 실패 내용 |
| --- | --- | --- |
| fragment 메모 조회 4줄(`limits.go:151-154`) | `TestQueryCostFragmentDAGIsLinear`, `TestHandlerRejectsFragmentBombQuickly` | 50ms, 200ms 안에 끝나지 않음 |
| `MaxBytesReader` 3줄(`request.go:28-30`) | `TestRequestBodyOverLimitIs413`, `TestRequestBodyLimitAppliesWithoutComplexityLimits` | 413 기대, 200 |
| 배치 차감 인자(`server.go:135`를 0으로) | `TestBatchChargesPerItem` | 429 기대, 200 |
| `getLogsBounded` 호출(`readLogs`로) | `TestGetLogsRejectsRangeOverLimit`, `TestGetLogsChunkedResultEqualsSingleCall` | 오류 없음, 한 번에 읽음 |
| `SetReadLimit` 1줄 | `TestStreamClosesOnOversizedClientFrame` | 5초 i/o timeout, 연결 유지 |

`TestRequestBodyAtLimitIsServed`는 되돌린 코드에서도 통과했다. 경계 보호용이라 맞다.

### 4.2 race 표본 재실행

구현자의 `-count=200` 주장을 표본으로 다시 확인했다. 둘 다 통과했다.

- `GOMAXPROCS=1 go test -race -count=50 -run '^(TestCacheConcurrentAccess|TestCacheGetOrAddKeepsFirstValue|TestCacheRemoveOldestWhile)$' ./internal/lru`: ok 1.6s.
- `GOMAXPROCS=1 go test -race -count=50 -run '^(TestRateLimiter_Concurrent|TestLimiterMapIsBounded|TestLimiterKeepsRecentAddresses|TestRateLimitInstallsChargerForTheClient|TestRateLimiter_Cleanup)$' ./internal/api/middleware`: ok 34.8s.

### 4.3 시험이 비어 있는 곳

- 로그 상한 시험의 목 저장소가 포트 계약과 달라 B1을 놓쳤다.
- 비용 시험이 0 이하의 명시적 `limit`을 다루지 않아 M1을 놓쳤다.
- 필터 상한 시험은 전역 개수만 본다. 한 호출자의 독점은 시험하지 않는다.

---

## 5. P0-3과 겹치는 줄

P0-3 브랜치 `fix/api-scopes-and-ssrf`와 비교했다. 줄 번호는 main 기준이다.

- `pkg/api/jsonrpc/types.go`: 이 브랜치는 39행(`Unauthorized`) 뒤에 2줄을 넣는다(`RateLimited = -32005`, `LimitExceeded = -32060`, 새 파일의 40-41행).
  P0-3은 같은 자리에 `Forbidden = -32002` 1줄을 넣는다. 텍스트 충돌이 반드시 난다. 세 줄을 모두 남기면 된다.
- `pkg/api/subscription_stream.go`: 이 브랜치는 25행 뒤 const 블록에 4줄(새 파일 26-29행)과 93행 뒤 `conn.SetReadLimit(streamReadLimit)` 1줄(새 파일 98행)을 넣는다.
  P0-3은 73행 뒤에 스코프 검사 4줄을 넣는다. 겹치는 hunk가 없어 자동 병합될 것으로 본다(병합은 해 보지 않았다).
- `internal/api/middleware/`: 이 브랜치는 `ratelimit.go`와 새 `charger.go`, P0-3은 `auth.go`와 새 `scope.go`다. 파일이 겹치지 않는다.

---

## 6. 확인하지 않은 것

- PostgreSQL에서 B1을 실제로 재현하지 않았다. 코드(`postgres/logs.go:107-151`)와 포트 계약을 따르는 목으로만 확인했다.
- 제한기 뮤텍스의 부하 영향, LRU와 CEL 캐시의 실제 메모리는 측정하지 않았다.
- M3의 3.7 GB는 계산값이다.
- EIP-1474의 `-32005` 정의는 원문을 열어 보지 않았다.
