# P7-10 진행 기록: Streamable HTTP, 인증, 쿼터

2026-12-30에 [plan.md](plan.md) §5.4와 [checklist.md](checklist.md)의 P7-10을 구현했다.
API 프로세스가 `POST /mcp`를 서빙하며 기본은 꺼져 있다. 도구, 리소스, 프롬프트는 아직 없다. 새 의존성은 없다.

인증은 정적 API key다. 명세의 OAuth 인가가 아니다. 서버는 TLS를 직접 처리하지 않으므로 앞단에서 종료해야 한다.

## 바뀐 것

- `pkg/mcp`: 프레이밍만 맡는 HTTP 전송(`http.go`), key별 한도(`quota.go`), 메트릭(`metrics.go`)
- `pkg/api/mcp.go`: `Origin`, CORS, key, 스코프를 확인하고 전송으로 넘긴다.
- `pkg/app/mcp.go`: 두 전송이 `mcpConfig` 하나로 서버를 만든다.
- `internal/config/mcp.go`: `mcp` 절과 환경 변수 4개

## 설계 결정과 이유

- `/mcp`는 rate limit 바로 뒤의 middleware가 끝까지 처리한다. 공용 CORS와 key middleware를 지나지 않는다.
  공용 key middleware는 `?api_key=`를 받고, origin보다 key를 먼저 보기 때문이다.
- 순서는 origin, URL의 key, key, 스코프, 메서드, 본문이다. 그래서 key 없는 GET은 405가 아니라 401이다.
- `Origin`은 `api.allowed_origins`에 적힌 것만 받는다. 서버 자신의 host도 예외가 아니다.
  host를 비교해 받아 주면 DNS rebinding에서는 origin과 host가 같아 통과하기 때문이다.
- URL의 key는 400이다. 헤더에 올바른 key가 함께 있어도 거절한다.
- 한도는 코어에서 슬롯을 잡기 전에 확인한다. stdio 서버에는 한도를 주지 않는다.
- 한도 오류 코드는 HTTP 상태와 같은 `429`다. 명세는 `-32768`~`-32000` 안에 새 코드를 받지 않으므로 그 밖의 응용 코드를 쓴다.
- 한도를 넘은 `tools/call`의 결과에는 글만 싣는다. `structuredContent`는 도구의 출력 스키마와 맞아야 해서,
  검증하는 클라이언트가 결과를 거부할 수 있다.
- key 하나의 동시 호출 수는 `max(1, 슬롯 - 1)`로 낮춘다. 슬롯이 1이면 호출은 key와 상관없이 하나씩 실행한다.
- 분당 한도는 token bucket이다. 크기가 분당 값이므로 쉰 key는 1분치를 한꺼번에 쓸 수 있다.
- 동시 한도 거절도 분당 호출을 쓰지 않는다. 거절한 호출은 아무것도 소모하지 않는다.
- key 상태는 1024개까지 둔다. 실행 중인 key는 밀어내지 않는다. 모두 실행 중이면 새 key를 거절한다.
- 코어의 동시 실행 수는 연결 풀의 절반(최소 1)이다. `max_conns`가 0이면 DSN과 pgxpool이 정하는 크기를 쓴다.
- `/version`은 바꾸지 않았다. 빌드, 프로토콜, 스키마, 체인 기능을 보이는 곳이고 MCP는 그중 하나가 아니다.

## 상태 코드

명세 문장은 2026-07-28의 Streamable HTTP(SH), 2025-11-25의 전송 문서(OLD)에서 옮겼다.

| 경우 | 상태, 코드 | 근거 |
| --- | --- | --- |
| 목록에 없는 `Origin` | 403 | SH: "If the `Origin` header is present and invalid, servers **MUST** respond with HTTP 403 Forbidden." |
| key 없음, 모르는 key | 401 | SH: "Servers **SHOULD** implement proper authentication for all connections." |
| `agent_read` 없음 | 403 | 이 서버의 결정 |
| URL의 key | 400 | 이 서버의 결정 |
| POST가 아님 | 405, `Allow: POST` | SH: "HTTP GET or DELETE to the MCP endpoint: respond with `405 Method Not Allowed`." |
| 세션 헤더 | 무시 | SH: "An `Mcp-Session-Id` header on a request: ignore it, and do not mint or echo session IDs." |
| `Content-Type`이 JSON이 아님 | 415 | 이 서버의 결정 |
| `Accept`가 JSON을 제외 | 406 | SH는 클라이언트가 두 형식을 적으라고만 한다. 서버는 JSON만 주므로 제외할 때만 거절한다. |
| 본문이 상한 초과 | 413 | 이 서버의 결정 |
| 읽을 수 없는 메시지, 배치, `jsonrpc`가 `"2.0"`이 아님 | 400, `-32700`이나 `-32600` | SH: "If the server cannot accept it, it **MUST** return an HTTP error status code" |
| 알림 수락 | 202, 본문 없음 | SH: "If the server accepts it, the server **MUST** return HTTP status code `202 Accepted` with no body." |
| 헤더 없음, 중복, 불일치, 잘못된 문자 | 400, `-32020` | SH: "servers **MUST** return HTTP status `400 Bad Request` and **MUST** include a JSON-RPC error response" |
| 지원하지 않는 버전 | 400, `-32022` | SH: "it **MUST** respond with `400 Bad Request` and an `UnsupportedProtocolVersionError`" |
| `2026-07-28` 헤더에 `_meta` 버전 없음(알림 포함) | 400, `-32020` | 헤더와 본문의 불일치다. 위 SH 문장을 따른다. |
| 현행 개정의 모르는 메서드 | 404, `-32601` | SH: "it **MUST** respond with `404 Not Found` and a JSON-RPC error with code `-32601`" |
| `_meta`에 capability 없음 | 400, `-32602` | 메서드를 실행하기 전의 거절이다. SH는 `400`을 현행 서버의 검증 실패에 쓴다. |
| 이전 개정의 모르는 헤더 버전 | 400, `-32022` | OLD: "If the server receives a request with an invalid or unsupported `MCP-Protocol-Version`, it **MUST** respond with `400 Bad Request`." |
| 헤더도 `_meta` 버전도 없음 | 400, `-32020` | SH: "A server that does not support such clients **MUST** reject a request without the header" |
| 이전 개정의 모르는 메서드 | 200, `-32601` | OLD에서 404는 끝난 세션을 뜻한다. |
| 실행한 메서드의 오류 | 200 | SH: "the server **MUST** return either `Content-Type: application/json` (a single JSON object) or" SSE |
| 한도 초과 `tools/call` | 200, `isError` | 도구 오류는 결과로 답한다. |
| 한도 초과 `resources/read`, `prompts/get` | 429, `429`, `Retry-After` | 이 서버의 결정 |

`initialize`는 헤더 없이 받는다. 알림에는 `MCP-Protocol-Version`(현행 개정이면 `_meta` 버전도)만 요구한다.
SH가 "header requirements for notification POSTs are not defined by this revision"라고 적었기 때문이다.
이전 개정 헤더가 붙은 클라이언트 응답은 202로 받고 버린다.

## RED와 GREEN

RED는 구현 전 코드에서 key 없는 `GET`, `POST /mcp`를 보냈다. 둘 다 `expected: 401, actual: 404`였다.
나머지 새 코드의 RED는 컴파일 실패라 동작을 보이지 못한다. 구현 뒤에 코드를 하나씩 망가뜨려 확인했다.
`*` 허용, URL key 검사, 스코프 검사, `Mcp-Name` 대조, 중복 헤더, 실행 중 key의 방출, 거절한 호출의 환불,
슬롯 앞의 한도, 쓰기 시한 연장, 연결 종료 전파, 메서드 라벨, `agent_read` key 검사, 이전 개정의 404다.
모두 테스트가 실패했다.

GREEN에서는 한도와 헤더 테스트를 `-race -count=200`으로 `GOMAXPROCS=1`과 기본값에서 돌렸다.
`FuzzHeaderValue`는 30초 돌렸다. 조립된 `api` 프로세스의 두 개정 순서는 PostgreSQL에서 통과했다.

## 검토 뒤에 고친 것

검토에서 `agent_read` key 없이 들어오는 길과 key가 남는 로그는 나오지 않았다. 지적받은 동작을 위 내용대로 고쳤다.
RED는 고치기 전 코드에서 확인했다. 버전 헤더만 있는 `initialize`, `ping`, 알림이 200이나 202였고,
`jsonrpc` 없는 응답이 202였고, 서버 host의 origin이 200이었고, key 하나의 동시 호출 수가 슬롯 수와 같았다.
검토의 변형이 살아남던 곳에는 테스트를 더했다. 변형을 다시 적용하면 모두 실패한다.

## 확인하지 않은 것

- 실제 MCP 클라이언트와 브라우저를 연결하지 않았다.
- reverse proxy와 TLS 뒤의 동작을 확인하지 않았다. 브라우저에서 쓰려면 origin을 `api.allowed_origins`에 적어야 한다.
- 2025-03-26 클라이언트는 받지 않는다.
- 전체 테스트 묶음은 돌리지 않았다.

## P7-11에 넘기는 것

- 도구, 리소스, 프롬프트는 `pkg/app/mcp.go`의 `mcpConfig`에 한 번만 등록한다. 지금은 store를 받지 않으므로 인자를 더한다.
- 도구의 SQL은 `pkg/query`의 2초 제한 아래에서 돌아야 한다. 도구를 붙일 때 확인한다.
- 도구가 `Principal.Scopes`를 다시 확인할 필요는 없다. `/mcp`는 `agent_read` key만 들여보낸다.
