# V2-P0-8 검토

검토자는 구현자와 다른 서브에이전트다. 구현 보고(`progress.md`)를 믿지 않고 코드를 직접 읽었다.
대상은 브랜치 `fix/api-offset-cap`의 `b6ac4f4..f2d5d9e`다. 기준은 `origin/main...HEAD` diff다. 줄 번호는 `f2d5d9e` 기준이다.
결정 D16 = A(설정 가능한 `api.max_offset`, 기본 10000, 넘으면 저장소를 읽기 전에 거절, 검증기 하나)를 기준으로 판정했다.

## 1. 결론

수정이 필요하다. 머지를 막는 결함이 하나 있다(3.1의 B1).

B1은 JSON-RPC 검사를 우회하는 길이다. 메서드들은 params를 Go 구조체로 디코드한다. `encoding/json`은 필드 이름을 대소문자 구분 없이 맞춘다.
그래서 `"OFFSET": 10001`, `"Offset": 10001`, `"offſet": 10001`(U+017F)이 모두 `Offset` 필드에 들어간다. 검사는 정확히 `offset`인 키만 본다.
probe 시험으로 재현했다. 세 키 모두 거절되지 않았고, 저장소가 `Page.Offset = 10001`로 읽혔다(`validation.md` 3장).

두 번째로 큰 문제는 배선에 시험이 없다는 점이다(3.2의 M1). `pkg/app/app.go:954` 한 줄을 지워도 시험이 하나도 실패하지 않는다.
그 줄이 없으면 `api.Config.MaxOffset`이 0이 되고, 0은 "끔"이라 GraphQL, JSON-RPC, REST 상한이 모두 꺼진다.

GraphQL과 REST 검사는 단단하다. 시도한 우회 11가지가 모두 막혔거나 실행기가 먼저 거절했다.
잘못 막는 경우(과대 차단)는 찾지 못했다. 게이트는 모두 통과했다.

---

## 2. 항목별 판정

| 항목 | 위치 | 판정 |
| --- | --- | --- |
| 공용 검증기 | `pkg/core/port/page.go:34-59` | OK |
| 설정 | `internal/config/config.go`(`MaxOffset`, 기본값, `INDEXER_API_MAX_OFFSET`, `validate`) | OK |
| GraphQL 문서 검사 | `pkg/api/graphql/offset_limit.go`, `limits.go:422-429` | OK |
| JSON-RPC 검사 | `pkg/api/jsonrpc/offset_limit.go:32`, `:56` | 수정 필요(B1, 머지 차단) |
| REST 검사 | `internal/api/rest/rest.go:445` | OK |
| 배선 | `pkg/app/app.go:954`, `pkg/api/server.go:161,361,374`, `pkg/api/chains.go:209,235,246` | 코드는 맞다. 시험 없음(M1) |
| 문서 | `docs/CONFIG.md`, `docs/API.md`, `docs/FRONTEND_MIGRATION.md`, `CLAUDE.md` | 대체로 맞다. 작은 불일치 2건(4장의 m2) |

---

## 3. 결함

### 3.1 B1(blocker): JSON-RPC 키 대소문자 우회

`checkParamsOffset`는 두 곳에서 키를 정확히 비교한다.

- `pkg/api/jsonrpc/offset_limit.go:32`: params에 `offset` 바이트열도 백슬래시도 없으면 디코드하지 않고 통과시킨다.
- `pkg/api/jsonrpc/offset_limit.go:56`: 디코드한 뒤에도 `k == offsetParam`인 키만 검사한다.

메서드는 params를 `json.Unmarshal`로 구조체에 넣는다(예: `methods_historical.go:24,162,287`, `methods_setcode.go:90,146`, `methods_address.go:57` 외 5곳, `methods_notification.go:29,279`, `x/stablenet/systemcontracts/api/jsonrpc.go:198,308,364`).
`encoding/json`은 키와 태그를 대소문자 구분 없이 맞추고, `ſ`(U+017F)를 `s`로 접는다. 따라서 위 메서드 전부에서 상한을 넘는 offset이 저장소까지 간다.
`x/stablenet/consensus/api/jsonrpc.go:310,414`는 `map`에서 `"offset"`을 꺼내므로 영향이 없다.

재현(`getBalanceHistory`, 상한 10000, `offset` 자리에 각 키로 10001):

| 키 | 거절 | 저장소가 받은 offset |
| --- | --- | --- |
| `offset` | 예 | 없음 |
| `OFFSET` | 아니오 | 10001 |
| `Offset` | 아니오 | 10001 |
| `offſet` | 아니오 | 10001 |

고칠 방법을 제안한다.

1. `:56`의 비교를 `strings.EqualFold(k, offsetParam)`로 바꾼다. `EqualFold`는 유니코드 단순 접기를 써서 `ſ`도 `s`로 본다.
2. `:32`의 빠른 경로도 대소문자를 무시해야 한다. 예를 들어 `ffset`를 ASCII 대소문자 무시로 찾고, U+017F의 UTF-8 바이트(`0xC5 0xBF`)가 있으면 디코드한다.
3. `offset_limit_test.go`의 `over` 표에 `OFFSET`, `Offset`, `offſet` 세 경우를 더한다. 저장소 읽기 0회를 단언한다.

단점: 빠른 경로가 넓어지면 디코드하는 요청이 조금 늘어난다. 측정한 비용은 3.3에 있다.

### 3.2 M1(major): 배선을 지켜 주는 시험이 없다

층마다 배선을 하나씩 지워 보았다(`validation.md` 4장).
검사 본체를 지우면 시험이 실패한다. 배선을 지우면 실패하는 시험이 없다.

- `pkg/app/app.go:954`의 `MaxOffset:` 줄 삭제: `pkg/app` 지정 시험 모두 통과.
- `pkg/api/server.go:161,361,374`의 단일 체인 배선 삭제: `pkg/api` 시험 모두 통과.
- `pkg/api/chains.go:209,235,246`의 multichain 배선 삭제: `pkg/api`, `pkg/app -run 'Multi|REST|Rest|Offset'` 모두 통과.

`api.Config.MaxOffset`의 0은 "끔"이다(`pkg/api/config.go:49-51,203`). 그래서 배선이 빠지면 조용히 열린다(fail-open).
현재 생산 경로에서 `api.Config`를 만드는 곳은 `pkg/app/app.go:936` 하나뿐이고, 사용자 설정은 0 이하를 거부한다. 지금 당장 열린 길은 없다.
다만 나중에 리팩토링하다 한 줄을 놓치면 아무 시험도 알려 주지 않는다.

제안한다.

1. `pkg/api`에 `NewServerWithOptions`로 서버를 띄우는 시험을 둔다. `MaxOffset`을 작은 값(예: 5)으로 주고 `/graphql`, `/rpc`, `/v1/blocks`, `/chains/{id}/graphql`, `/chains/{id}/rpc`, `/chains/{id}/v1/blocks`가 모두 6을 거절하는지 본다. 기본값(10000)과 다른 값을 써야 생성자 기본값이 배선을 가리지 못한다.
2. `pkg/app`에 `api.max_offset`을 작은 값으로 준 설정으로 App을 띄워 한 경로라도 거절되는지 본다. `app.go:954`를 지키는 유일한 방법이다.
3. 선택: `api.Config`에서 0을 기본값으로 읽고 끄기는 음수로 표현한다(fail-closed). 단점은 기존 `GraphQLMaxDepth`의 "0 = 끔" 관례와 달라진다는 점이다.

### 3.3 m1(minor): JSON-RPC 검사가 큰 params를 한 번 더 디코드한다

params에 `offset`이나 백슬래시가 있으면 `interface{}` 트리로 한 번 더 디코드한다. 측정값(`go1.26.12`, darwin/arm64)이다.

| 입력 | 검사 비용 | 할당 |
| --- | --- | --- |
| `eth_getLogs` 보통 params(약 200바이트) | 44 ns | 0 |
| 1.9 MB params, `offset` 없음 | 43 µs | 0 |
| 1.9 MB params, `offset` 있음 | 14.9 ms | 20 MB, 188,022회 |
| 같은 params의 메서드 디코드(비교용) | 8.4 ms | 304 B |

본문은 2 MiB로 막혀 있으므로 최악도 메서드 자체 비용의 약 2.8배(메서드 디코드 + 검사)에 그친다. 머지를 막을 문제는 아니다.
줄이려면 `json.Decoder.Token`으로 흘려 읽으며 `offset` 키의 값만 보는 방식이 있다. 단점은 코드가 길어진다는 점이다.

---

## 4. 작은 지적

- **m2 문서 불일치.** `docs/CONFIG.md:219`는 "음수 offset은 0으로 읽는다"고 쓴다. REST `/v1`는 음수를 400으로 거절한다(`internal/api/rest/rest.go:442-443`, 기존 동작). `x/stablenet/systemcontracts/api/jsonrpc.go:198`은 음수를 그대로 저장소에 넘긴다(기존 동작).
  또 `api.max_offset`을 10000보다 크게 올려도 블록 범위 없는 `transactions`/`logs`는 여전히 10000에서 멈춘다(`unbounded_queries.go:53,189`, `errOffsetTooDeep`). 이 점을 CONFIG.md에 한 줄 적으면 좋다.
- **m3 오류의 offset 값.** int32를 넘는 GraphQL 변수, int64를 넘거나 소수인 JSON-RPC 수는 `extensions.offset`/`data.offset`에 `9223372036854775807`로 나온다(`pkg/api/graphql/offset_limit.go:159,180,184`, `pkg/api/jsonrpc/offset_limit.go:85`). 클라이언트가 보낸 값과 다르고 JavaScript에서 정밀도를 잃는다. 동작에는 영향이 없다.
- **m4 REST 안내 문구.** `/v1/blocks`, `/v1/transactions`는 `after`를 받지 않는다(`rest.go:96`). 오류 문구는 `after`를 먼저 권한다. 블록 범위도 함께 권하므로 틀린 안내는 아니다.
- **i1 여러 연산 문서.** GraphQL 검사는 `operationName`과 상관없이 문서의 모든 연산을 본다. 실행하지 않을 연산의 offset 때문에 거절될 수 있다. 보수적인 쪽이라 문제로 보지 않는다.
- **i2 주석 위치.** `pkg/core/port/page.go:29-32`의 커서 설명 주석 바로 아래에 새 타입이 들어갔다. 빈 줄이 있어 doc comment로 붙지는 않는다. 읽을 때 헷갈릴 수 있다.

---

## 5. 우회 시도

### GraphQL

모두 `OFFSET_TOO_LARGE`로 막혔거나 검증 단계가 먼저 거절했다.

- 객체 기본값 `query($p: PaginationInput = {offset: 10001})`: 막힘
- 이름이 `offset`이 아닌 변수 `$skip`: 막힘
- 실수 변수 `10001.0`, 문자열 변수 `"1e5"`, 객체 변수 안의 문자열 `"10001"`: 막힘
- `@include(if: $t)`가 붙은 필드, 인라인 fragment, 별칭과 fragment: 막힘
- 연산 두 개 중 offset 없는 쪽을 고를 때: 막힘(i1)
- 알림 필터 `notificationSettings(filter: {offset: 10001})`: 막힘
- 문자열 리터럴 `offset: "10001"`, 실수 리터럴 `offset: 10001.0`: 검증 단계가 `invalid value`로 거절. 리졸버는 돌지 않음
- enum, 리스트, 지시자 인자로 offset을 넘기는 길: 스키마에 그런 인자가 없다. 사용자 정의 스칼라(`NewScalar`)도 없다.
- 구독(`/graphql/ws`): 쿼리 리졸버를 실행하지 않고 문자열로 구독 종류만 고른다(`subscription.go:963-993`). `fromSequence`는 outbox를 읽고 offset을 쓰지 않는다.

### JSON-RPC

- 대소문자를 바꾼 키: **우회됨**(B1)
- 배열(위치) params: offset을 위치로 받는 메서드가 없다. 배열을 쓰는 `methods_abi.go`, `methods_filter.go`, `methods_logs.go`, `methods.go`의 `eth_*`에는 offset 필드가 없다.
- 16진 문자열 `"0x2711"`: 검사는 넘기지만 메서드 디코드가 `-32602`로 거절한다. 저장소는 읽히지 않았다.
- `1e9`: 검사가 실수로 읽어 거절한다.
- 이스케이프한 키 `"\u006fffset"`: 거절(구현 시험에 있다).
- `/chains/{id}/rpc`: `chains.go:246`에서 같은 검사를 배선한다. 코드는 맞지만 시험이 없다(M1).
- WebSocket JSON-RPC: 없다. `HandleMethod`를 부르는 곳은 `server.go:95,160,210` 세 곳이고 모두 HTTP 또는 직접 호출이다. `/ws` 허브는 이벤트를 받지 않는다.

### REST와 Etherscan

- REST `/v1`: `offset`을 읽는 곳은 `rangeParams` 하나다(`rest.go:96`). 대소문자가 다른 쿼리 키는 읽지 않는다.
- Etherscan `/api`: `internal/api/etherscan`에 `offset`, `page` 문자열이 없다. 해당 없음을 확인했다.

---

## 6. 과대 차단

이름이 `offset`이면서 페이지와 무관한 인자나 키는 없다.

- GraphQL 입력 필드 `offset`은 `PaginationInput`(`types.go:689`), 알림 필터 두 곳(`types_notification.go:546,576`), `reorgs(offset:)`(`schema_reorg.go:18`)뿐이다. 모두 페이지다.
- `records(where:)`는 `field`/`value` 쌍이라(`pkg/features/records/api/api.go:62-69`) 이벤트 인자 이름이 `offset`이어도 키가 되지 않는다.
- JSON-RPC의 `offset` 필드와 키는 모두 페이지다. `pkg/events/contract_registration.go:219`의 `ContractEventFilter.Offset`도 페이지다.
- 알림 `condition`(CEL) 문자열 안의 `offset` 글자는 디코드를 일으킬 뿐 거절하지 않는다.

---

## 7. `unbounded_queries.go`와의 관계

충돌이나 중복 메시지는 없다. 문서 검사가 먼저 돌므로 기본값에서는 `errOffsetTooDeep`에 닿지 않는다.
운영자가 `api.max_offset`을 10000보다 크게 올리면 블록 범위 없는 `transactions`/`logs`만 10001부터 `errOffsetTooDeep`("requires a block range")를 낸다. 이 오류에는 `extensions.code`가 없다. 문서에 적을 일이다(m2).

---

## 8. 머지 겹침

`origin/fix/jsonrpc-filter-caps`는 원격에 없어 로컬 브랜치(`a1a67f9`)와 `git merge-tree`로 비교했다.
충돌하는 파일은 6개다. 모두 같은 자리에 서로 다른 줄을 더한 충돌이라 두 쪽을 다 남기면 된다.

| 파일 | 충돌 내용 |
| --- | --- |
| `docs/API.md` | "설정으로 바꾼다" 문장. 두 설정을 한 문장에 합친다 |
| `internal/config/config.go` | `NewConfig` 기본값, `LoadFromEnv`, `validate` 세 곳 |
| `internal/config/config_test.go` | 부분 `Config{}` 리터럴 5곳과 새 시험 함수 |
| `pkg/api/chains.go` | `SetMaxOffset`과 `SetMaxFiltersPerClient` |
| `pkg/api/config.go` | 필드, `DefaultConfig`, `Validate` |
| `pkg/app/app.go` | `api.Config` 리터럴(정렬 폭이 달라 덩어리 충돌) |

주의할 점이 둘 있다.

- `config_test.go`의 부분 리터럴은 두 필드를 모두 넣어야 한다. 한쪽만 남기면 다른 쪽 `validate`가 0을 거부해 "valid config" 시험이 실패한다.
- 두 브랜치의 `api.Config` 0 의미가 다르다. `MaxOffset` 0은 끔이고, `JSONRPCMaxFiltersPerClient` 0은 오류다. 한 구조체 안에서 규칙이 갈린다(M1의 제안 3과 함께 정할 일).

현재 `origin/main`(`5677f3b`)과는 충돌하지 않는다.

---

## 9. 위생

- diff와 커밋 메시지에 티켓 번호, 로컬 절대 경로, 사내 도메인이 없다. `V2-P0-8`, `D16`은 이 저장소의 계획 문서가 쓰는 작업 식별자다.
- 커밋 제목은 Conventional Commits 형식이다.
