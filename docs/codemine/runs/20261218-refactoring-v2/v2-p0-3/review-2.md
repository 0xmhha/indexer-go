# V2-P0-3 재검토

첫 검토(`review.md`)는 머지 불가였다. 막는 결함 B1 하나와 major M1, M2가 있었다.
구현자는 리뷰 뒤 커밋 7개로 고쳤다고 기록했다(`progress.md` "리뷰 후 수정"). 그 기록은 믿지 않고 코드와 시험으로 다시 확인했다.

브랜치 `fix/api-scopes-and-ssrf`를 main `b29b71f` 위로 리베이스했다. 충돌은 없었고 HEAD는 `9e7f42f`다.
명령 결과와 임시 시험의 세부는 `validation-2.md`에 있다.

판정: **머지 가능**. B1, M1, M2, m1, m2는 고쳐졌다. 새로 찾은 것은 minor 셋과 nit 둘이다.
MR 전 `/security-review`는 여전히 필요하다(5장).

---

## 1. 항목별 판정

| 항목 | 커밋 | 판정 |
| --- | --- | --- |
| B1 엔드포인트별 Basic auth | `fix: send basic auth per rpc endpoint` | 고쳐짐 |
| M1 `::/96`, `fec0::/10` | `fix: block ipv4-compatible and site-local ipv6 destinations` | 고쳐짐 |
| M2 preflight와 키 인증 순서 | `fix: answer cors preflight before api key auth` | 고쳐짐 (문서 nit n1) |
| m1 오류 문자열의 노드 URL | `fix: redact node urls in errors` | 고쳐짐 |
| m2 SMTP 시험 시간과 오류 종류 | `test: inject smtp timeout` | 고쳐짐 |
| m2 후속 ctx 만료 보고 | `fix: report context expiry in smtp errors` | 고쳐짐 (minor n3) |
| m6 문서 | `docs: describe api key scopes` | 대체로 맞음 (n1) |

---

## 2. B1 `pkg/rpcpool`

### 엔드포인트마다 자기 자격증명을 보낸다

- `attempt`가 `ep.url.User`가 있을 때만 `SetBasicAuth`를 한다(`pkg/rpcpool/pool.go:236-245`). 값은 그 엔드포인트의 userinfo다.
- `Primary()`는 스킴과 호스트만 돌려준다(`pool.go:138`). 그래서 `net/http`의 `Client.send`가 URL userinfo로 헤더를 붙이는 일이 없다. 헤더를 만드는 곳은 `attempt` 하나다.
- 시험 `TestPrimaryUserinfoSendsBasicAuth`, `TestFallbackUsesItsOwnCredentials`, `TestFallbackWithoutUserinfoGetsNoAuthorization`이 노드가 받은 헤더를 비교한다(`pool_auth_test.go:60-94`).

### 원래 실패를 재현했다

같은 세 시험을 `pool.go`만 바꿔 돌렸다.

| `pool.go` | Primary | 자기 자격증명 가진 fallback | userinfo 없는 fallback |
| --- | --- | --- | --- |
| 수정 직전(`fa8be0f^`) | FAIL, `""` | FAIL, 두 노드 모두 `""` | PASS |
| main `b29b71f` | PASS | FAIL, fallback이 primary의 `alice:primary-pass`를 받음 | FAIL, primary의 자격증명을 받음 |
| HEAD | PASS | PASS | PASS |

- 수정 직전 브랜치는 첫 검토의 B1(헤더가 비어 있음)과 같다.
- main은 헤더는 붙지만 primary의 자격증명을 fallback에도 보냈다. 이번 수정이 이 문제도 닫았다.

### 선 위의 URL과 로그

- userinfo가 있으면 URL을 복사해 `User`를 지운 뒤 보낸다(`pool.go:240-242`). 임시 시험이 Transport가 받은 모든 URL에 `User`가 없고 비밀번호 문자열도 없음을 확인했다.
- 로그(`pool.go:202-203`), 상태(`:312`), `errStatus`(`:263`), `New`의 설정 오류(`:124`)는 모두 `urlredact.URL`을 거친다.
- Transport 오류는 URL을 담지 않는다. 바깥 `*url.Error`는 `http.Client`가 `Primary()` 값으로 만든다. 그래서 경로와 질의도 나가지 않는다.

### primary 자격증명이 fallback으로 가는 길

임시 시험으로 세 경로를 확인했다. 모두 `send` → `attempt`를 지난다.

- 실패 넘김: primary 503, fallback은 자기 것만 받았다.
- 쿨다운 뒤 primary 복귀: 64개 동시 요청에서 각 노드가 받은 헤더는 자기 것 하나뿐이었다.
- 묶음 읽기(`CoalesceReads`)와 배치 거절 뒤 개별 재전송(`coalesce.go:303`, `:331`): fallback 배치가 `-32600`을 받은 뒤 개별 요청 16건이 모두 fallback 자신의 자격증명을 실었다.

### 요청에 이미 `Authorization`이 있을 때

- userinfo가 있는 엔드포인트는 호출자 헤더를 덮어쓴다(`SetBasicAuth`).
- userinfo가 없는 엔드포인트에는 호출자 헤더가 그대로 간다. fallback도 같다. 임시 시험에서 `Bearer` 헤더가 primary에서는 Basic으로 바뀌고 fallback에는 그대로 갔다.
- `net/http`는 호출자 헤더가 있으면 userinfo를 쓰지 않는다. 우선순위가 반대다(n2).
- 지금 헤더를 붙이는 호출자는 `cmd/execution-blobs/main.go:103`(Engine JWT) 하나다. 이 명령은 userinfo가 있는 URL을 거절하고(`:89`) 엔드포인트가 하나뿐이다. 그래서 지금 새는 길은 없다.

### 불변성과 동시성

- `endpoint.url`은 `New`에서 한 번 만들고 바꾸지 않는다(`pool.go:126`). `attempt`는 복사본의 `User`만 지운다.
- userinfo가 없으면 `out.URL`이 `ep.url` 포인터를 그대로 쓴다(`:234`). 이 공유는 main부터 있었다. 표준 Transport는 요청 URL을 고치지 않는다.
- 임시 시험이 사용 뒤에도 `ep.url.User`와 경로·질의가 그대로임을 확인했다. `-race`로 동시 요청 64건을 돌렸고 경합 보고는 없었다.

판정: 고쳐짐.

---

## 3. M1 SSRF 차단 대역

`blockedNets`(`internal/notifications/destination.go:30-61`)와 `blockedIP`(`:64-78`)를 IANA 특수 목적 주소 등록부와 대조했다. 임시 시험으로 주소 50개를 직접 넣어 봤다.

| 요청한 대역 | 막는 곳 | 결과 |
| --- | --- | --- |
| `::/96` (IPv4-compatible) | `blockedNets` `:51` | `::127.0.0.1`, `::a9fe:a9fe`, `::8.8.8.8` 모두 막힘 |
| `::ffff:0:0/96` (IPv4-mapped) | `To4()`로 IPv4 검사(`:65`) | `::ffff:127.0.0.1`, `::ffff:10.0.0.1` 막힘, `::ffff:8.8.8.8` 통과 |
| `64:ff9b::/96`, `64:ff9b:1::/48` (NAT64) | `:41-42` | 대역 전체를 막는다 |
| `fec0::/10` | `:52` | `fec0::1`, `feff::1` 막힘 |
| `fc00::/7` | `IsPrivate` | `fc00::1`, `fd12:3456::1` 막힘 |
| `fe80::/10` | `IsLinkLocalUnicast` | 막힘 |
| `2002::/16` (6to4) | `:47` | 사설 IPv4를 담은 주소와 공인 IPv4를 담은 주소 모두 막는다 |
| `100.64.0.0/10` | `:34` | 막힘 |
| `0.0.0.0/8` | `:33` | 막힘 |
| 멀티캐스트 `224.0.0.0/4`, `ff00::/8` | `IsMulticast` 외 | 막힘 |

그 밖에 `2001::/32`(Teredo), `::ffff:0:0:0/96`(SIIT), `100::/64`, `192.0.0.0/24`, `198.18.0.0/15`, `240.0.0.0/4`도 막힌다.

남은 틈은 내부망에 닿는 대역이 아니다(n4).

- `2001:2::/48`(벤치마킹)은 막지 않는다. 같은 용도의 IPv4 `198.18.0.0/15`는 막는다.
- `3fff::/20`(문서용, RFC 9637)은 막지 않는다. `2001:db8::/32`는 막는다.
- `5f00::/16`(SRv6 SID)과 `192.88.99.0/24`(폐기된 6to4 relay anycast)도 막지 않는다.

검사 시점은 두 곳이다.

- 등록: `checkDestination`이 IP 문자열이면 `blockedIP`를 부른다(`destination.go:134-138`). webhook(`webhook.go:57`)과 Slack(`slack.go:60`)이 부른다.
- dial: `newDeliveryClient`의 `Control`이 실제로 접속하는 주소에 `blockedIP`를 부른다(`destination.go:86-95`). webhook(`webhook.go:41`), Slack(`slack.go:43`), 확인 요청이 이 client를 쓴다.
- 등록 검사는 `0x7f.0.0.1`, `127.1`, `0177.0.0.1` 같은 이름 형태를 통과시킨다(n5). dial 검사가 `127.1`과 `0x7f.0.0.1`을 `127.0.0.1`로 풀어 막는 것을 확인했다. `0177.0.0.1`은 리졸버가 공인 주소 `177.0.0.1`로 풀었다. 내부 주소가 아니다.

판정: 고쳐짐.

---

## 4. M2 CORS와 키 인증

`setupMiddleware`가 CORS를 키 미들웨어보다 먼저 등록한다(`pkg/api/server.go:235` → `:251`, `:258`). CORS는 OPTIONS를 200으로 끝내고 다음 핸들러를 부르지 않는다(`internal/api/middleware/origin.go:68-71`).

임시 시험으로 네 구성 × 여섯 경로 × 일곱 요청을 보냈다. 경로는 `/graphql`, `/rpc`, `/subscribers`, `/v1/subscriptions/stream`, `/health`, 없는 경로다.

- **preflight는 인증하지 않는다.** CORS가 켜져 있으면 OPTIONS는 키가 없어도 200이고 본문은 0바이트다. 허용 출처에만 `Access-Control-Allow-Origin`이 붙는다.
- **틀린 키는 401이다.** POST와 GET에 모르는 키를 실으면 모든 구성에서 401이다. `enable_api_key_auth`에서 키가 없는 POST도 401이다. 401 응답에도 CORS 헤더가 붙어 브라우저가 거절을 읽는다.
- **자격증명은 허용하지 않는다.** 모든 응답에서 `Access-Control-Allow-Credentials`가 비어 있다. `*` 설정은 `*`로 답한다(`origin.go:57-58`).
- **알림 경로 preflight는 새는 것이 없다.** `/v1/subscriptions/stream`, `/subscribers`의 OPTIONS는 본문 없는 200이다. 핸들러에 닿지 않는다.
- **CORS가 꺼져 있으면** OPTIONS도 키 미들웨어를 지나 401이다. 예전과 같다.

모르는 키의 401에는 예외가 둘 있다(n1).

- CORS가 켜져 있으면 모르는 키를 실은 OPTIONS도 200이다. 본문이 없고 핸들러에 닿지 않아 정보는 나가지 않는다.
- `enable_api_key_auth`에서 `/health`, `/version`, `/metrics`는 모르는 키여도 200이다(`auth.go:56-59`). main부터 있던 동작이다.
- 문서 `docs/CONFIG.md:544`와 프로젝트 `CLAUDE.md`는 "모르는 키는 어느 경로든 401"이라고 적는다. 위 예외를 적지 않는다.

판정: 고쳐짐.

---

## 5. m1 노드 URL

바뀐 패키지 12개에서 `Errorf`, `Sprintf`, `zap` 필드 중 URL이나 엔드포인트를 담는 줄을 모두 찾았다. 노드 URL을 그대로 내보내는 곳은 찾지 못했다.

- 첫 검토가 짚은 세 곳은 고쳐졌다. `pkg/app/app.go:705`, `internal/config/config.go:1513`, `:1516`, `:1520`, `:1560`, `:1564`, `pkg/rpcpool/pool.go:124`.
- 임시 시험으로 `internal/client.NewClient`에 `http://alice:<가짜>@<닫힌 포트>/v2/key_123?token=<가짜>`와 같은 형태의 fallback을 주었다. 오류 문자열과 로그 전체에 사용자 이름, 비밀번호, 경로 키, 질의 토큰이 없었다.
- 노드가 401을 답하는 경우, `ws://` 주 엔드포인트에 fallback을 준 경우, `ws://` 접속 실패도 같았다.
- `urlredact.Error`는 첫 `*url.Error`만 고친다(`internal/urlredact/urlredact.go:30-37`). 지금 호출 경로에서 노드 URL을 담은 다른 오류 형태는 찾지 못했다.

범위 밖이지만 비슷한 것이 하나 있다(5.1).

### 5.1 webhook 목적지 URL (main부터, 범위 밖)

- `webhook.go:141`과 `slack.go:108`은 `request failed: %v`로 `*url.Error`를 담는다. 이 오류에는 목적지 URL 전체가 들어간다.
- 이 문자열은 알림의 오류로 저장된다(`service.go:940`). Slack webhook URL은 경로 자체가 비밀이다.
- 노드 URL이 아니고 main에도 있다. 이 작업의 결함으로 세지 않는다. `/security-review`에서 볼 항목으로 남긴다.

판정: 고쳐짐.

---

## 6. m2 SMTP

### 시험

- 마감은 100ms다(`email_timeout_test.go:56`). 하위 시험 넷이 0.1초 안팎으로 끝난다.
- 오류가 마감 초과인지 확인한다. `context.DeadlineExceeded` 또는 `net.Error.Timeout()`이다(`:92`). 경과 시간이 2초 미만인지도 본다(`:94`).
- "handler timeouts"는 마감 없는 ctx로 핸들러 seam(`dialTimeout`, `sessionTimeout`)만 쓴다(`:60-63`). 그래서 ctx에 마감이 없을 때 세션 한도가 거는 경로를 시험한다.

### ctx 만료 보고가 진짜 오류를 가리지 않는다

- `sendMail`의 defer는 `ctx.Err() != nil`일 때만 감싼다(`internal/notifications/email.go:378-382`). ctx가 살아 있으면 오류를 바꾸지 않는다.
- 임시 SMTP 서버로 확인했다. ctx 마감이 10초 남은 상태에서 RCPT에 `550`을 받으면 오류는 `failed to add recipient ...: 550 ...`다. `errors.Is(err, context.DeadlineExceeded)`는 거짓이고 `*textproto.Error` 코드 550이 남는다.
- 서버가 RCPT 뒤 연결을 닫으면 오류는 `EOF`이고 ctx 오류로 바뀌지 않는다.
- ctx를 100ms 뒤 취소하면 `context canceled: failed to create client: ...`로 끝난다. 약 0.1초였다.

판정: 고쳐짐. 좁은 경합 하나는 n3에 적는다.

---

## 7. 새로 찾은 것

### n1 (minor) 문서가 OPTIONS 예외를 적지 않는다

- `docs/CONFIG.md:162`는 "CORS 사전 요청(OPTIONS)은 키 없이 CORS가 먼저 답한다"고 적는다. `enable_cors: true`일 때만 맞다. 꺼져 있으면 401이다.
- CORS는 preflight만이 아니라 모든 OPTIONS에 200을 준다. 모르는 키를 실어도 같다(4장).
- `docs/CONFIG.md:544`와 `CLAUDE.md`의 "모르는 키는 어느 경로든 401"에 OPTIONS와 허용 경로 예외를 적기를 권한다.

### n2 (minor) 호출자 `Authorization`의 우선순위가 `net/http`와 반대다

- userinfo가 있는 엔드포인트는 호출자 헤더를 덮고, 없는 엔드포인트(fallback 포함)에는 호출자 헤더를 보낸다(`pool.go:236-245`).
- 호출자가 붙인 헤더는 모든 엔드포인트를 위한 것으로 보는 설계다. `progress.md`에 적혀 있다. 지금 호출자 중 문제가 되는 곳은 없다(2장).
- 이 규칙을 `Primary()` 또는 `attempt`의 주석과 시험으로 고정하기를 권한다. 나중에 호출자가 엔드포인트별 토큰을 헤더로 붙이면 fallback에 그대로 간다.

### n3 (minor) ctx가 끝나기 직전의 진짜 SMTP 오류에 ctx 오류가 붙을 수 있다

- 서버가 550을 답한 직후, defer가 돌기 전에 ctx 마감이 지나면 `context deadline exceeded: failed to add recipient ...`가 된다(`email.go:379-380`).
- 원래 오류는 체인에 남는다(`%w: %w`). `internal/notifications`에는 ctx 오류로 분기하는 코드가 없다. 그래서 지금은 영향이 없다.

### n4 (nit) IANA 대역 일관성

3장의 `2001:2::/48`, `3fff::/20`, `5f00::/16`, `192.88.99.0/24`다. 내부 주소에 닿는 대역은 아니다.

### n5 (nit, main부터) 등록 검사의 이름 형태

`0x7f.0.0.1`, `127.1` 같은 이름은 등록을 통과한다. dial 검사가 막으므로 SSRF는 아니다. 등록 때 거절하면 사용자가 더 일찍 안다.

### 시험 범위

- 새 `pkg/rpcpool` 시험은 묶음 읽기, 쿨다운 뒤 복귀, 호출자 헤더, 동시 요청을 다루지 않는다. 이번 검토의 임시 시험으로만 확인했다. 묶음 읽기와 호출자 헤더 두 경우는 회귀 시험으로 남기기를 권한다.
- M2 시험(`server_cors_auth_test.go`)은 모르는 키와 CORS 꺼짐을 다루지 않는다.

---

## 8. 다른 바뀐 파일

리뷰 뒤 커밋이 바꾼 파일을 모두 다시 읽었다. `pool.go`, `destination.go`, `server.go`, `config.go`, `app.go`, `email.go`, `CONFIG.md`와 그 시험들이다.
첫 검토 범위의 나머지 파일(`scope.go`, `auth.go`, `methods.go`, `resolvers_notification.go`, `headers.go`, `webhook.go`)은 리뷰 뒤 바뀌지 않았다.

- `WithAPIKeyLabel`만 쓰고 스코프를 싣지 않는 운영 경로가 있으면 그 키는 기본 스코프를 얻는다(`scope.go:101-104`). 운영 코드에서 그렇게 부르는 곳은 없다(시험만 쓴다).
- `pkg/api/chains.go:288-296`의 `redactURL`은 `urlredact.URL`을 감싸고 빈 문자열을 돌려준다. 동작은 예전과 같다.
- CONFIG.md의 스코프 표, 기본값, 오류 코드(`-32002`, 403, `FORBIDDEN`), 스트림 403, `/subscribers` 401과 403은 코드와 맞다(`scope.go:39`, `:80-85`, `jsonrpc/types.go:40`, `subscription_stream.go:69-77`, `server.go:447-452`).
- `m3`, `m4`, `m5`, `m8`은 구현자가 후속으로 남겼다. 이번 판정을 막지 않는다.

---

## 9. `/security-review`에서 볼 것

인증·권한, 외부 송신, 노드 자격증명 처리가 바뀌었다. MR 전에 돌려야 한다. 아래를 특히 본다.

1. `pkg/rpcpool/pool.go:233-245`: 엔드포인트별 자격증명과 호출자 `Authorization`의 우선순위(n2).
2. `pkg/api/server.go:235-260`과 `origin.go:49-76`: CORS를 인증 앞에 둔 순서. OPTIONS 단락과 `*` 응답.
3. `internal/notifications/destination.go`: 차단 대역과 등록·dial 두 단계 검사.
4. `webhook.go:141`, `slack.go:108`: 목적지 URL이 오류 문자열로 저장되는 것(5.1, main부터).
5. 스코프 강제 지점 전체(첫 검토 2장 표). 특히 확장이 더하는 GraphQL 변이와 JSON-RPC 메서드는 스코프가 없다.

---

## 10. 남은 결정

- n1, n2의 문서와 시험 보강을 이 PR에 넣을지 후속으로 돌릴지 정한다. 둘 다 머지를 막지 않는다.
- `/security-review` 실행 여부는 보드에 적힌 대로 사용자 결정이다.
