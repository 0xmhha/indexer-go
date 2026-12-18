# V2-P0-8: 목록 `offset` 상한

기준 main `0b0e9e4`. 작업 보드는 [README](../README.md)다. 근거는 [v2-p0-4 review-3](../v2-p0-4/review-3.md)의 R3-M3이고,
사용자 결정 D16 = A(상한을 두고 상한을 넘으면 거부한다)를 따른다.

## 1. 목적과 범위

목록 API의 `offset`에 상한이 없다. 저장소는 건너뛸 항목을 하나씩 읽고 버린다.

- Pebble: `pkg/storage/page.go:82-98`의 `skip--` 루프
- PostgreSQL: `pkg/storage/postgres/page.go:59-62`의 `OFFSET $n`
- GraphQL 복잡도 계산은 `offset`을 보지 않는다(`limits.go`의 `pageSize`는 `limit`만 읽는다).

요청 하나(별칭으로 곱해지면 여러 개)가 키 범위 전체를 훑을 수 있다. `after` 커서는 깊이와 무관하게 같은 비용이다.

고친다.

- `api.max_offset` 설정(기본 10000, 0 이하는 설정 로드에서 거부)
- GraphQL, JSON-RPC(체인 확장 포함), REST `/v1`에서 상한을 넘는 `offset`을 저장소를 읽기 전에 거부
- 공용 검증기 하나(`port.CheckOffset`)와 기본값 상수 하나(`constants.DefaultMaxOffset`)

범위 밖이다.

- 저장소 계층(`pkg/storage`, `pkg/storage/postgres`, `x/stablenet/*/store.go`)은 바꾸지 않는다.
- GraphQL 복잡도 공식에 `offset`을 넣지 않는다. 상한이 있으면 건너뛰는 비용이 유한하다.
- `unbounded_queries.go`의 `maxUnboundedOffset`(블록 범위 없는 `transactions`/`logs`, 오류 `errOffsetTooDeep`)은 그대로 둔다. 의미가 다르다(범위를 달라는 요청). 기본 상한과 값은 같다.
- Etherscan 호환 `/api`는 `page`/`offset` 파라미터를 읽지 않는다(`internal/api/etherscan/handler.go`에 해당 문자열이 없다). 적용할 곳이 없다.
- `fix/jsonrpc-filter-caps` 브랜치의 `api.jsonrpc` 설정과 `filter_manager.go`는 건드리지 않는다.

## 2. offset 경로 조사

`grep -rn 'Offset:' --include='*.go'`와 `grep -rniE 'offset'`로 찾은 사용자 입력 경로다.

| 경로 | 위치 | 처리 |
| --- | --- | --- |
| GraphQL `pagination.offset` (공용 파서) | `resolver_helpers.go:63-85`, `resolvers_token.go:305-319` | 문서 검사(3.1) |
| GraphQL `reorgs(offset:)` | `resolvers_reorg.go:30`, `schema_reorg.go:18` | 문서 검사 |
| GraphQL 알림 필터 `offset` | `types_notification.go:576`, `resolvers_notification.go:378,424` | 문서 검사 |
| GraphQL 동적 컨트랙트 이벤트 | `resolvers_dynamic_contract.go:105` | 문서 검사 |
| 체인 확장 GraphQL (`graphql.Page`, `graphql.Pagination`, 손으로 읽는 `pagination["offset"]`) | `x/stablenet/consensus/api/*.go`, `x/stablenet/systemcontracts/api/resolvers.go`, `x/stablenet/feedelegation/api/resolvers.go`, `internal/features/{dex,agg}/api`, `pkg/features/records/api` | 문서 검사(확장도 같은 핸들러를 지난다) |
| JSON-RPC `offset` 매개변수 | `methods_historical.go`, `methods_address.go`, `methods_setcode.go`, `methods_notification.go` | `Handler.HandleMethod` 검사(3.2) |
| 체인 확장 JSON-RPC | `x/stablenet/consensus/api/jsonrpc.go:310,414`, `x/stablenet/systemcontracts/api/jsonrpc.go:198,308,364` | `HandleMethod` 검사(등록된 방법도 같은 곳을 지난다) |
| REST `/v1` `offset` 쿼리 | `internal/api/rest/rest.go:93,436` | 매개변수 읽기에서 거부(3.3), 400 |
| Etherscan `/api` | 없음 | 해당 없음 |
| 저장소 내부 호출 | `resolvers_address.go:124`, `resolvers_notification.go:359,397` (`Offset: 0`) | 사용자 입력이 아니다 |

## 3. 수정 방향

### 3.1 GraphQL (문서 검사)

`pkg/api/graphql/limits.go`의 `Limits`에 `MaxOffset int`를 더한다(0이면 끈다). `enabled()`가 `MaxOffset > 0`도 본다.
`checkDocumentLimits`가 깊이, 복잡도 다음에 `documentOffsetOver(doc, variables, max)`를 부른다.

- 문서의 모든 정의(연산과 fragment)에서 이름이 `offset`인 인자와 객체 필드를 찾는다. 값이 정수 리터럴이면 바로, 변수이면 변수 값(기본값 포함)으로 비교한다.
- 변수 값에 들어 있는 객체(`pagination: $p`)는 `offset` 키를 재귀로 찾는다.
- 넘으면 `limitError{code: OFFSET_TOO_LARGE, offset, limit}`를 낸다. HTTP 200, 기존 `QUERY_TOO_*`와 같은 형식이다.
- 이유: 리졸버는 `parsePaginationParams`, `parseTokenPagination`, 확장마다 손으로 쓴 파서로 흩어져 있다(5곳 이상). 요청 문서를 한 번 보는 쪽이 한 곳이고, 앞으로 생기는 확장도 덮는다.
- 단점: 인자 이름 `offset`으로 찾기 때문에 페이지 크기가 아닌 `offset` 인자가 생기면 같이 막힌다. 현재 스키마에는 없다(2장 표).
- REST는 `Handler.Execute`로 한계 검사 없이 고정 문서를 실행하므로 이 검사를 지나지 않는다(3.3).

### 3.2 JSON-RPC

`jsonrpc.Handler`에 `maxOffset`을 두고 `SetMaxOffset`(Server에도)을 더한다. `HandleMethod` 맨 앞에서 `params`를 훑는다.

- 이스케이프(`\`)도 `offset` 문자열도 없으면 건너뛴다(비용 0).
- 아니면 `json.Decoder.UseNumber`로 읽어 어느 깊이든 `offset` 키의 수를 `port.CheckOffset`으로 본다.
- 넘으면 `-32602` `InvalidParams`, 메시지는 `port.CheckOffset`의 것, `data`에 `{code: OFFSET_TOO_LARGE, offset, limit}`.
- `HandleMethod`는 단일 요청, 배치, 체인 확장 방법이 모두 지나는 곳이다.

### 3.3 REST

`internal/api/rest`의 `variables`가 `kindOffset`을 읽을 때 상한을 본다. 상한은 `Handler`의 `SetMaxOffset`으로 받는다.
넘으면 HTTP 400 `{"error": "invalid offset: ..."}`. `blocks`, `transactions`에는 `after`가 없으므로 메시지는 `after` 또는 블록 범위를 권한다.

### 3.4 설정과 배선

- `internal/constants`: `DefaultMaxOffset = 10000`
- `internal/config`: `APIConfig.MaxOffset` (`api.max_offset`), 기본값, 환경 변수 `INDEXER_API_MAX_OFFSET`, `Validate`에서 0 이하 거부
- `pkg/api.Config.MaxOffset`(0이면 끔), `Validate`는 음수만 거부, `DefaultConfig`는 기본값
- `pkg/app/app.go`에서 `MaxOffset`을 넘긴다. `pkg/api/server.go`, `chains.go`가 GraphQL `Limits`, JSON-RPC, REST에 전달한다.

## 4. RED 조건

각 시험은 지금 코드에서 상한을 넘은 요청이 통과해 단언이 실패한다(컴파일은 되게 해 둔다).

| 시험 | RED 상태 |
| --- | --- |
| `TestPort_CheckOffset` | `port.CheckOffset` 없음. 빈 구현으로 실패를 확인한다 |
| `TestHandlerRejectsOffsetOverCap` (literal, variable, `pagination` 객체 변수, fragment) | 오류 없이 실행된다 |
| `TestHandlerAcceptsOffsetAtCap` | 상한과 같은 값은 통과(처음부터 GREEN이어야 하며 회귀 방지) |
| `TestHandlerCursorPageAtDepthStillWorks` | `after` 커서와 큰 `offset` 없는 요청은 통과 |
| `TestJSONRPCOffsetOverCap` (일반 방법, 배치, 체인 확장) | 오류 없이 실행된다 |
| `TestStablenetExtensionOffsetOverCap` (GraphQL, JSON-RPC) | 오류 없이 실행된다 |
| `TestRESTOffsetOverCap` | 200 |
| `TestConfig_MaxOffset` | 필드 없음. 기본값 10000, 0과 음수 거부, YAML과 환경 변수 |

## 5. GREEN 기준

- 위 시험이 모두 통과한다. 상한과 같은 `offset`은 통과하고 하나 위는 거부된다.
- 상한을 넘은 요청에서 저장소 읽기 횟수가 0이다(스텁 저장소 호출 수로 확인).
- `TestFrontendDocuments`, `TestSchemaSnapshot`, `TestMethodsStayServed`가 그대로 통과한다.
- `go build ./...`, `go vet ./...`, `make lint`, 지정한 `go test` 범위가 통과한다.
- 새 동시성 코드는 없다. 공유 상태는 시작할 때 한 번 정하는 정수뿐이다.

## 6. 클라이언트에 보이는 변화

- `offset`이 10000을 넘는 목록 요청은 오류가 된다. GraphQL은 `extensions.code = OFFSET_TOO_LARGE`, JSON-RPC는 `-32602`, REST는 400이다.
- 번호로 깊은 페이지를 읽던 클라이언트는 `after`/`pageInfo.endCursor`(JSON-RPC `nextCursor`)로 넘어가야 한다.
- `blocks`의 `offset`도 같은 상한을 받는다(저장소 비용은 작지만 계약을 하나로 맞춘다).
- 운영자는 `api.max_offset`으로 값을 바꾼다.

## 7. 위험

- 번호 매기기 UI가 10000번째 행 너머를 보여 주던 곳이 깨진다. `docs/FRONTEND_MIGRATION.md`에 적는다. 문서 `documents.json`의 변수는 고정값이 아니므로 현재 시험은 영향이 없다.
- 변수 객체 안의 `offset` 키는 쓰이지 않아도 검사한다(과대 포함). 거부가 필요 이상으로 일어날 수 있으나 상한 이하 값은 영향이 없다.
