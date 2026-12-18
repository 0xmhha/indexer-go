# V2-P0-3: 인증, 권한, SMTP, SSRF, 로그 마스킹

기준 main `1d6f8eed13d281355dd34e40d5e2e8302b3f622b`. 작업 보드는
[README](../README.md)다. 근거는 설계서 2.3의 3번과 4번, 5.8 TB-3과 TB-4, 검증서 5.1의
SEC-02(권한 부분), SEC-04, SEC-05, SEC-11, SEC-13이다.

## 1. 목적과 범위

쓰기 API(ABI, 컨트랙트 등록, 소스 검증)가 키 없이 열려 있는 문제와, 알림 송신 경로(SMTP, webhook)의
주입과 SSRF 구멍과, 로그에 노드 URL의 비밀이 남는 문제를 닫는다.

수정은 여섯 가지다.

1. 키에 스코프를 붙이고 쓰기 API마다 스코프를 확인한다.
2. `api.EnableAPIKeyAuth`를 설정에 정식으로 연결한다.
3. SMTP 헤더 주입을 막고 SMTP 접속에 타임아웃을 건다.
4. SSRF 차단 목록에 IPv6 특수 대역을 더한다.
5. webhook 사용자 헤더가 시스템 헤더를 덮어쓰지 못하게 한다.
6. 로그에 나가는 노드 URL에서 자격증명, 경로, 쿼리를 지운다(`redactURL`).

범위 밖이다.

- `?api_key=` 질의 인자 인증을 없애는 일은 하지 않는다. 브라우저 WebSocket은 헤더를 보낼 수 없어
  지금은 이 방법이 유일하다. 일회용 티켓(`POST /v1/auth/ws-ticket`)은 설계서 5.6의 Phase 6 항목이다.
  이 작업은 질의 인자가 로그에 남지 않는지만 확인한다(3.6).
  검증서 SEC-13의 "`?api_key=` 거부"는 Phase 6에서 증명한다.
- `AllowedHosts` 포트 분리와 대소문자 정규화(설계서 TB-4)는 하지 않는다. 현재 비교가
  `strings.EqualFold`와 접미사 비교(`webhook.go:66-77`)라서 우회가 아니라 불편이다. 필요하면 Phase 6에서 다룬다.
- 기본 CORS, 보안 헤더(`nosniff` 등), Playground 비활성화 옵션은 이 작업에 넣지 않는다.
- x 확장이 등록하는 변이 JSON-RPC(`RegisterMutationMethod`)의 스코프는 정하지 않는다.
- 검증 로직과 solc는 [P0-2](../v2-p0-2/plan.md)가 맡는다.

## 2. 스코프 모델 결정

설계서 5.8은 스코프 여섯 개(`public_read`, `agent_read`, `notify_write`, `admin_abi`, `admin_verify`, `ops_admin`)를 둔다.
이 작업이 구현하는 범위와 이유는 다음과 같다.

- 구현하는 스코프: `notify_write`, `admin_abi`, `admin_verify`, `ops_admin`. 쓰기와 운영 경로를 막는 데 필요하다.
- `public_read`와 `agent_read`는 상수와 검증에는 넣고(알 수 없는 스코프 오류 방지) 강제 지점은 만들지 않는다.
  읽기 API는 지금처럼 열려 있다. `agent_read`의 강제는 Phase 7(MCP)이 맡는다.
- 설정: `api.key_scopes`(YAML, `label -> [scope, ...]`)를 추가한다. 키 값은 기존 `api.keys`(`label -> key`)에 그대로 둔다.
  스코프가 없는 라벨의 기본값은 `[notify_write]`다. 지금의 알림 API 동작을 유지하기 위해서다.
  `ops_admin`, `admin_abi`, `admin_verify`는 명시적으로 부여해야 한다.
- 이 기본값 때문에 동작이 바뀌는 곳이 있다. 지금 키 없이 부를 수 있던 `setContractABI`, `deleteContractABI`,
  `registerContract`, `unregisterContract`, `verifyContract`, `verifysourcecode`, `/subscribers`는
  스코프가 있는 키가 있어야 한다. 의도된 변경이며 `docs/CONFIG.md`와 알림 절에 적는다.
- `notifications.operator_labels`(`config.go:571`)의 의미는 바꾸지 않는다. 운영자 라벨이 자동으로 스코프를 얻지는 않는다.
- `api.keys`가 비어 있고 스코프가 필요한 API가 호출되면 항상 거부한다(키가 없으면 어떤 호출도 스코프를 가질 수 없다).
  이로써 키를 설정하지 않은 개발 환경에서는 쓰기 API가 막힌다. 개발용 우회는 두지 않는다.
- `api.enable_api_key_auth`(bool, 기본 `false`)를 추가해 `api.Config.EnableAPIKeyAuth`에 연결한다.
  `true`이면 허용 경로(`/health`, `/version`, `/metrics`) 외 모든 요청이 유효한 키를 요구한다. 키가 없으면 검증 단계에서 오류다.

## 3. 항목별 확인과 수정

### 3.1 `EnableAPIKeyAuth` 연결 (설계서 2.3의 3번)

- 확인한 결함: `EnableAPIKeyAuth`는 `pkg/api/config.go:116-119`에서 선언되고 `pkg/api/server.go:231`에서 읽는다.
  `pkg/app/app.go`의 `apiConfig`(`:938-980`)는 이 필드를 채우지 않는다. 설정 구조체 `APIConfig`(`internal/config/config.go:273`)에도 대응 키가 없다.
  그래서 인증 미들웨어(`APIKeyAuth`)는 운영에서 켤 방법이 없다.
- 수정 방향: `APIConfig`에 `EnableKeyAuth bool \`yaml:"enable_api_key_auth"\``를 추가한다.
  `app.go`의 `apiConfig`에 연결한다. `APIConfig.validate`(`config.go:1711`)에서 `true`인데 `keys`가 없으면 오류로 한다.
  멀티체인 서버(`pkg/api/chains.go`)가 같은 미들웨어 아래에 있는지 확인한다(라우터 전역 `Use`이므로 같아야 한다).
- RED 시험: `internal/config/config_test.go`에 `TestAPIKeyAuthRequiresKeys`(`enable_api_key_auth: true`와 키 없음 → 검증 오류).
  `pkg/app/api_auth_wiring_test.go`(신규)에 `TestAPIKeyAuthIsWiredFromConfig`: 설정을 `true`로 두고 NewApp으로 만든 서버에 키 없이 `GET /graphql`을 보내면 401이다.
  현재는 필드가 없어 컴파일부터 실패한다. 컴파일 실패는 RED로 세지 않는다. 필드만 먼저 추가한 상태에서
  "연결이 없어 키 없이 200"인 실패를 RED로 기록한다.
- GREEN 기준: 두 시험 통과. `false`(기본)일 때 기존 시험이 전부 그대로 통과한다.

### 3.2 스코프 강제 (SEC-02, SEC-04)

- 확인한 결함: 아래 경로가 키 없이 쓰기 또는 운영 정보를 연다.
  - JSON-RPC `setContractABI`, `deleteContractABI`: `pkg/api/jsonrpc/methods.go:99`(스냅샷 우회 목록)와 `:194-201`의 분기. 키 확인(`methods.go:113-118`)은 `notification_` 접두사에만 있다.
  - GraphQL `registerContract`, `unregisterContract`: `pkg/api/graphql/schema_contracts_dynamic.go:52-72`, 리졸버 `resolvers_dynamic_contract.go:224-280`. 확인 없음.
  - GraphQL `verifyContract`: `schema_verification.go`의 `WithMutations`, 리졸버 `resolvers_contract_verification.go:82-121`. 확인 없음. 이미 검증된 주소도 `storeVerificationResult`(`:222-250`)가 덮어쓴다.
  - Etherscan `verifysourcecode`: `internal/api/etherscan/handler.go`의 `handleVerifySourceCode`. 확인 없음.
  - HTTP `/subscribers`: `pkg/api/server.go:279`, `:436-458`. 구독자 정보를 인증 없이 반환한다.
  - 알림 API는 키 존재만 확인한다(`APIKeyFromContext`는 라벨을 반환할 뿐이다). 스코프가 없는 `agent_read` 키로도 `notification_create`를 부를 수 있다.
- 수정 방향(최소 변경):
  1. `internal/api/middleware`에 `Scope` 타입과 상수 여섯 개, `WithAPIKeyScopes(ctx, scopes)`, `HasScope(ctx, scope) bool`, `RequireScope(ctx, scope) error`를 더한다. 오류는 `ErrNoAPIKey`(키 없음)와 `ErrMissingScope`(스코프 없음) 두 sentinel이다.
  2. `APIKeyIdentify`와 `APIKeyAuth`가 라벨에 해당하는 스코프를 컨텍스트에 싣는다. 기존 함수 시그니처는 유지하고(스코프 없음 → 기본 `notify_write`) 스코프를 받는 새 생성자를 더한다. 라벨 → 스코프 맵은 `api.Config`에 `KeyScopes map[string][]string`로 실어 `pkg/app`이 채운다.
  3. 강제 지점마다 확인 한 줄을 넣는다.
     - JSON-RPC: `handleMethod`(`methods.go:112`)의 `notification_` 분기 옆에 `setContractABI`, `deleteContractABI`는 `admin_abi`, `notification_*`는 `notify_write`로 확인한다. 키 없음은 `Unauthorized`(-32001), 스코프 없음은 새 `Forbidden`(-32002)이다(`types.go:30-40`에 상수 추가).
     - GraphQL: `resolvers_notification.go:785`의 `requireAPIKey`를 `requireScope(scope, resolve)`로 일반화한다(알림 필드는 `notify_write`). `registerContract`와 `unregisterContract`는 `admin_abi`, `verifyContract`는 `admin_verify`로 감싼다. 오류 확장 코드는 `UNAUTHENTICATED`(키 없음)와 `FORBIDDEN`(스코프 없음)이다.
     - Etherscan: `handleVerifySourceCode` 맨 위에서 `admin_verify`를 확인한다. 키 없음은 HTTP 401, 스코프 없음은 403이고 본문은 etherscan 형식(`status "0"`)이다. `checkverifystatus`, `getabi`, `getsourcecode`는 열어 둔다.
     - HTTP: `handleSubscribers`는 `ops_admin`을 확인한다(401/403 JSON).
     - 알림 스트림(`pkg/api/subscription_stream.go:71`)은 `notify_write`를 확인한다.
  4. `jsonrpc.Handler`는 `middleware`를 이미 import한다(`methods.go:117`). 새 의존 방향은 없다.
- RED 시험(전부 새 파일, 현재 코드에서 실패해야 한다):
  - `pkg/api/jsonrpc/methods_scope_test.go`: `TestABIMethodsNeedAdminABIScope`. 표 기반으로 (키 없음, 스코프 없는 키, `agent_read` 키, `admin_abi` 키) × (`setContractABI`, `deleteContractABI`). 앞 세 경우는 -32001 또는 -32002, 마지막만 성공이다. 현재는 모두 성공하므로 실패한다.
  - `pkg/api/graphql/scope_test.go`: `TestContractMutationsNeedScope`. `registerContract`, `unregisterContract`, `verifyContract` × 위 네 경우.
  - `internal/api/etherscan/handler_scope_test.go`: `TestVerifySourceCodeNeedsAdminVerify`. 401, 403, 통과 케이스.
  - `pkg/api/server_scope_test.go`: `TestSubscribersNeedsOpsAdmin`.
  - `internal/api/middleware/scope_test.go`: 스코프 파싱과 기본값(`notify_write`).
  - `internal/config/config_test.go`: `TestKeyScopesValidation`(모르는 스코프, 키 없는 라벨의 스코프 항목은 오류).
  - `pkg/app/scope_e2e_test.go`: `TestSecurityScopesEndToEnd`. 실제 `NewApp` 서버에서 SEC-04의 호출 목록(익명, `agent_read` 키로 ABI, 등록, 알림 생성, `/subscribers`)이 전부 401 또는 403이다.
- GREEN 기준: 위 시험 전부 통과. `TestMethodsStayServed`(`pkg/app/api_snapshot_test.go:123`)는 `MethodNotFound`만 금지하므로 계속 통과해야 한다. 스키마와 JSON-RPC 메서드 스냅샷 파일 diff는 0이다(필드를 추가하거나 빼지 않는다).
  이 시험들은 `-run TestSec` 접두사 이름으로 모아 Tier 1에서 빠르게 돌릴 수 있게 한다(검증서 6.3). 이름을 `TestSec...`로 시작한다.

### 3.3 SMTP 헤더 주입과 타임아웃 (SEC-05)

- 확인한 결함:
  - `internal/notifications/email.go:131-142`(`isValidEmail`)는 `@`와 `.`의 위치만 본다. `\r\n`이 들어간 주소도 통과한다.
  - `email.go:282-305`(`buildMessage`)가 수신자, 제목, 보내는 이름을 그대로 헤더 줄에 쓴다. 제목은 사용자가 정하는 `EmailSubject`(`types.go:99`)다. `victim@example.com\r\nBcc: attacker@evil.com` 같은 값으로 헤더와 본문을 주입할 수 있다.
  - `email.go:329-340`(`sendMailTLS`)이 `tls.Dial`을 쓴다. 타임아웃과 컨텍스트가 없다. 평문 경로(`email.go:325`)의 `smtp.SendMail`도 접속 타임아웃이 없다. `sendMail`은 `ctx`를 받지만(`:309`) 쓰지 않는다. 응답 없는 서버가 배달 고루틴을 붙잡는다.
- 수정 방향:
  1. 등록 단계(`Validate`, `email.go:106-129`): 수신자와 참조 주소를 `net/mail.ParseAddress`로 파싱하고, 결과 `Address`가 입력(앞뒤 공백 제거)과 같은 것만 허용한다(표시 이름 형식 금지). 모든 값에서 CR, LF, NUL을 거부한다. `EmailSubject`도 같다. 길이 상한은 주소 254, 제목 200이다.
  2. 전송 단계(`buildMessage`): 방어 한 겹을 더한다. 헤더에 쓰는 모든 값에 CR/LF가 있으면 오류를 반환한다(`buildMessage`가 `([]byte, error)`를 반환하게 바꾸고 호출부와 시험을 갱신한다). 제목은 `mime.QEncoding.Encode("UTF-8", subject)`로 인코딩한다.
  3. 접속: `sendMail`이 `net.Dialer{Timeout: smtpDialTimeout}`와 `DialContext(ctx)`를 쓴다. TLS 경로는 `tls.Dialer{NetDialer: ..., Config: ...}.DialContext`다. 연결한 뒤 `conn.SetDeadline`을 `min(ctx 마감, 지금 + smtpSessionTimeout)`으로 건다. 평문 경로는 `smtp.SendMail` 대신 같은 접속 코드와 `smtp.NewClient`로 연결하고 `STARTTLS`를 광고하면 사용한다(`SendMail`과 같은 동작). 두 경로가 `sendMailTLS`의 인증, MAIL, RCPT, DATA 단계를 함수 하나로 공유한다.
  4. 타임아웃 값은 `const smtpDialTimeout = 10 * time.Second`, `const smtpSessionTimeout = 30 * time.Second`다.
- RED 시험: `internal/notifications/email_injection_test.go`(신규).
  - `TestEmailValidateRejectsHeaderInjection`: 표 기반. 수신자, CC, 제목에 `\r\n`, `\n`, `\r`, NUL, 표시 이름 형식, 빈 주소, 길이 초과. 현재 `isValidEmail`은 앞의 `\r\n` 포함 주소를 통과시키므로 실패한다.
  - `TestBuildMessageRejectsCRLF`: 보내는 이름과 제목에 CR/LF가 있으면 오류.
  - `TestSendMailTimesOutOnSilentServer`: 연결만 받고 응답하지 않는 `net.Listener`(시험이 연다. 포트 0)에 TLS 경로와 평문 경로를 각각 보낸다. 컨텍스트 마감 2초 안에 오류로 돌아와야 한다. 현재 코드는 서버가 닫을 때까지 기다리므로 실패한다. 돌아온 뒤 배달 고루틴이 남지 않는지 확인한다(`goleak` 대신 `runtime.NumGoroutine` 비교를 쓰지 않고, 시험 안에서 만든 고루틴의 종료 신호로 확인한다).
- 동시성 게이트: 접속 타임아웃 시험은 새 동시성 경로를 만든다. 다음을 push 전에 한 번 돌린다.
  `GOMAXPROCS=1 go test -race -count=200 -run '^(TestSendMailTimesOutOnSilentServer)$' ./internal/notifications`
- GREEN 기준: 위 시험 통과, 기존 `email_test.go`의 정상 경로 시험 통과(정상 주소와 제목은 그대로 전송된다).

### 3.4 IPv6 특수 대역 SSRF (SEC-11)

- 확인한 결함: `internal/notifications/destination.go:30-48`(`blockedNets`)에 `64:ff9b::/96`, `64:ff9b:1::/48`, `2001:db8::/32`만 있고
  6to4(`2002::/16`), Teredo(`2001::/32`), IPv4-translated(`::ffff:0:0:0/96`), discard(`100::/64`)가 없다. `blockedIP`(`:51-65`)는 IPv4로 환원되는 주소만 IPv4 규칙을 적용한다.
  `2002:7f00:0001::1`(6to4로 감싼 127.0.0.1)은 `To4()`가 nil이라 차단되지 않는다.
- 이미 막혀 있는 것(Not confirmed 처리, 시험으로만 고정): DNS 리바인딩은 dial 시점의 `Control`(`destination.go:72-83`)이 실제 접속 IP를 검사해 막는다. 리다이렉트는 `CheckRedirect`가 `http.ErrUseLastResponse`를 반환해 따르지 않는다(`:96-98`). 이 둘은 현재 코드에서 올바르므로 수정하지 않고 회귀 시험만 더한다.
- 수정 방향: `blockedNets` 목록에 위 네 대역을 더하고 주석에 이유(내부 IPv4를 감싸 SSRF 우회)를 쓴다. 코드 구조는 바꾸지 않는다.
- RED 시험: `internal/notifications/destination_test.go`에 `TestBlockedIPv6SpecialRanges`(표 기반: `2002:7f00:1::1`, `2002:a9fe:a9fe::`, `2001:0:4136:e378:8000:63bf:3fff:fdd2`(Teredo 형식), `::ffff:0:0:1`, `100::1`은 차단. 공인 주소 `2606:4700:4700::1111`은 허용). 앞 목록은 현재 허용되므로 실패한다.
  `TestCheckDestinationBlocksEmbeddedIPv4`: `http://[2002:7f00:0001::1]/`, `http://[2001:0000::]/` → 오류.
  회귀 시험(처음부터 GREEN): `TestDeliveryDoesNotFollowRedirectToLoopback`, `TestDialRejectsRebindToMetadataAddress`(`Resolver`를 주입하거나 로컬 서버를 쓴다. 외부 접속 금지).
- GREEN 기준: 위 시험 통과. `destination_limit_test.go`, `webhook_test.go` 기존 시험이 통과한다.

### 3.5 webhook 예약 헤더

- 확인한 결함: `internal/notifications/webhook.go:117-123`과 `webhook_verify.go:58-60`이 시스템 헤더(`Content-Type`, `User-Agent`, `X-Webhook-ID`, `X-Event-Type`)를 먼저 설정한 다음
  사용자 헤더(`WebhookHeaders`)를 `req.Header.Set`으로 덮어쓴다. 서명 헤더(`SignatureHeader`, 기본 `X-Signature-256`)는 그 뒤에 설정되어 안전하지만, 서명 헤더 이름을 사용자 헤더로 미리 채워도 마지막 `Set`이 이긴다. `X-Webhook-ID: spoof`로 수신자가 중복 제거에 쓰는 ID를 위조할 수 있다. `Validate`(`webhook.go:52-80`)는 헤더를 검사하지 않는다. 헤더 이름과 값의 CR/LF도 검사하지 않는다(Go의 `net/http`가 전송 단계에서 잘못된 필드를 거부하므로 주입은 아니다).
- 수정 방향: 새 파일 `internal/notifications/headers.go`에 `reservedWebhookHeader(name, signatureHeader string) bool`을 둔다.
  예약 목록은 `Content-Type`, `Content-Length`, `Host`, `User-Agent`, `Transfer-Encoding`, `Connection`, `X-Event-Type`, `X-Webhook-*`(접두사), 설정된 서명 헤더 이름이다. 비교는 `http.CanonicalHeaderKey` 뒤에 한다.
  - 등록 단계(`Validate`): 예약 헤더 이름과 토큰 문자가 아닌 이름, CR/LF가 든 값은 오류로 거부한다.
  - 전송 단계: 이미 저장된 설정을 위해 예약 헤더는 건너뛰고 나머지를 적용한다. 건너뛴 이름은 `Warn` 로그에 이름만 남긴다(값은 남기지 않는다).
  - `Authorization`과 사용자 정의 `X-*` 헤더는 허용한다(수신 서비스 인증에 필요하다).
- RED 시험: `internal/notifications/webhook_headers_test.go`(신규). `TestWebhookValidateRejectsReservedHeaders`(표 기반, 대소문자 변형 포함), `TestWebhookDeliverDoesNotOverrideSystemHeaders`(목 수신 서버가 받은 `X-Webhook-ID`가 알림 ID와 같다. 현재는 사용자가 준 값이다), `TestWebhookVerifyDoesNotOverrideSystemHeaders`(`webhook_verify.go` 경로).
- GREEN 기준: 위 시험 통과, `webhook_test.go`, `webhook_verify_test.go` 통과.

### 3.6 로그 URL 마스킹 `redactURL` (SEC-13)

- 확인한 결함: 노드 URL이 그대로 로그에 나간다. 많은 공급자가 URL 경로나 쿼리에 API 키를 넣는다.
  - `pkg/app/start.go:115`(`rpc_endpoint`), `pkg/app/app.go:257`, `:1054`, `:1203`(WS)
  - `internal/multichain/instance.go:82`
  - `internal/client/client.go:141`
  - `pkg/source/rpc/heads.go:30`
  - `pkg/rpcpool/pool.go:199`, `:249`, `:298`은 `url.Redacted()`를 쓴다. 이것은 비밀번호만 `xxxxx`로 바꾸고 경로와 쿼리는 남긴다. 예 `https://user:secret@rpc.example/v2/api_key_123`의 `api_key_123`이 로그와 상태 응답(`EndpointStatus.URL`)에 남는다.
  - `*url.Error`는 오류 문자열에 요청 URL을 넣는다. `zap.Error(err)`로 같은 URL이 나간다(`heads.go:30`, `pool.go:199`).
  - 이미 안전한 곳: `pkg/api/chains.go:283`의 `redactURL`은 스킴과 호스트만 남긴다. 이 동작이 기준이다.
- 수정 방향: 새 패키지 `internal/urlredact`를 만든다(`internal/` 아래 공용 코드이며 "util" 이름은 쓰지 않는다).
  - `URL(raw string) string`: 스킴과 호스트(포트 포함)만 반환한다. 파싱 실패나 호스트 없음은 `"<redacted>"`다.
  - `Error(err error) error`: `*url.Error`와 감싼 오류에서 URL 필드를 `URL(...)` 결과로 바꾼 오류를 반환한다. 원인 체인(`errors.Is/As`)은 유지한다.
  - 위 로그 지점을 모두 바꾼다. `pkg/api/chains.go`의 `redactURL`은 새 함수를 부르는 한 줄로 바꾼다(결과는 같아야 한다. 기존 `chains_redact_test.go` 통과).
  - `rpcpool`의 `EndpointStatus.URL`과 `errStatus.endpoint`도 `urlredact.URL`을 쓴다.
  - 구현 후 `grep -rn 'zap.String("[a-z_]*", *[a-zA-Z.]*\(Endpoint\|URL\)' pkg internal cmd x`로 남은 지점이 없는지 확인한다.
  - `api_key` 질의 인자: 미들웨어가 로그에 남기는 것은 `r.URL.Path`뿐이다(`internal/api/middleware/auth.go:60-82`, `:121`). 질의 문자열을 로그에 쓰지 않는다. 이 사실을 시험으로 고정한다.
- RED 시험: `internal/urlredact/urlredact_test.go`(신규, 표 기반). `https://user:secret@rpc.example/v2/api_key_123?token=x` → `https://rpc.example`.
  `pkg/app/redact_log_test.go`(신규) `TestStartupLogsDoNotLeakEndpointSecrets`: `zaptest/observer`로 로그를 잡고 자격증명 포함 `RPC.Endpoint`로 `logStartupInfo`와 `newApp` 실패 경로를 돌린 뒤 모든 로그 항목의 필드와 메시지에 `secret`, `api_key_123`이 0회 나타난다. 현재 `start.go:115`가 그대로 출력하므로 실패한다.
  `pkg/rpcpool/pool_redact_test.go`: 상태 응답과 오류 문자열에 `api_key_123`이 없다.
  `internal/api/middleware/auth_log_test.go`: `?api_key=secret` 요청의 모든 로그 항목에 `secret`이 없다(처음부터 GREEN일 수 있다. 그 경우 회귀 시험으로 분류한다).
- GREEN 기준: 위 시험 통과. SEC-13의 "로그 출력에 `secret`/`api_key_123` 0회 출현"을 충족한다.
  `?api_key=` 거부는 이 작업의 범위 밖이다(1장).

## 4. 동시성 게이트

새 동시성 코드는 3.3의 SMTP 접속 타임아웃 경로뿐이다. 3.3에 적은 명령을 한 번 돌린다.
스코프 확인과 마스킹은 요청마다 읽기만 하는 순수 함수라 별도 게이트가 없다.
패키지 전체 200회는 돌리지 않는다.

## 5. 관련 불변 계약과 건드리면 안 되는 것

- INV-2: 이 작업은 물리 HTTP 시도를 늘리지 않는다. `rpcpool`은 마스킹만 바꾸고 재시도, 페일오버, 속도 제한 코드를 건드리지 않는다.
- INV-6: SQL을 건드리지 않는다. 알림 저장 키와 owner 의미(`notifications.ForCaller`)를 바꾸지 않는다.
- INV-8: 새 외부 패키지가 없다(`net/mail`, `mime`, `net`, `crypto/tls`는 표준 라이브러리다). 실제 SMTP 서버나 외부 호스트에 접속하는 시험을 만들지 않는다.
- GraphQL 스키마 스냅샷과 JSON-RPC 메서드 목록 스냅샷(`pkg/app/testdata/api/`)의 diff는 0이어야 한다.
- `api.keys`의 형식(`label -> key`)과 환경 변수 `INDEXER_API_KEYS`를 바꾸지 않는다. 키 길이 검사(24자)도 그대로다.
- 알림 API의 소유자 분리와 `operator_labels` 동작을 바꾸지 않는다.

## 6. 다른 P0 작업과의 겹침

| 파일 | 겹치는 작업 | 조정 |
| --- | --- | --- |
| `internal/api/etherscan/handler.go` | P0-2 | 이 작업은 `handleVerifySourceCode` 맨 위의 확인 몇 줄, P0-2는 잡 등록과 `processVerification`이다. P0-2를 먼저 머지한다. |
| `pkg/api/server.go` | P0-2(`stopBackground` 한 줄), P0-6(구독 서버 정리) | 이 작업은 `handleSubscribers`와 미들웨어 연결부(`:231-250`)만 건드린다. 함수가 달라 충돌은 작다. |
| `pkg/app/app.go` | P0-6(`closeAfterFailedStart` 등) | 이 작업은 `apiConfig` 조립부(`:938-980`)와 로그 두 줄(`:257`, `:1054`, `:1203`)이다. P0-6의 `HealthOnly` 수정은 `pkg/api/config.go`에서 하도록 정했으므로 `app.go`의 같은 블록은 겹치지 않는다. |
| `pkg/app/start.go` | P0-6(`Start` 종료 순서) | 이 작업은 `logStartupInfo`(`:115`)만 건드린다. |
| `internal/config/config.go` | P0-6(`UnsupportedSettings`, `:1805`) | 다른 구역이다. 이 작업은 `APIConfig`와 `validate`다. |
| `internal/multichain/instance.go` | P0-6 | 이 작업은 `:82`의 로그 한 줄이다. P0-6을 먼저 머지한 뒤 리베이스한다. |
| `internal/api/middleware/*` | P0-4(`ratelimit.go`) | 이 작업은 `auth.go`와 새 `scope.go`다. 파일이 다르다. |
| `pkg/api/jsonrpc/types.go`, `methods.go` | P0-4(`types.go`에 `-32060` 상수 추가 가능) | 상수 한 줄 추가라 충돌은 작다. |
| `pkg/api/graphql/resolvers_notification.go` | 없음 | 이 작업이 소유한다. |

## 7. 검증 명령

```bash
go build ./... && go vet ./...
go test -count=1 ./internal/api/middleware ./internal/notifications ./internal/urlredact ./internal/config ./pkg/rpcpool ./pkg/api/... ./internal/api/etherscan
go test -count=1 ./pkg/app -run '^(TestSec|TestSchemaSnapshot|TestMethodsStayServed|TestAPIKeyAuthIsWiredFromConfig|TestSecurityScopesEndToEnd|TestStartupLogsDoNotLeakEndpointSecrets)'
GOMAXPROCS=1 go test -race -count=200 -run '^(TestSendMailTimesOutOnSilentServer)$' ./internal/notifications
GOTOOLCHAIN=go1.26.8 make lint
make test-ci-short
```

- PostgreSQL: 필요 없다. `make test-ci-postgres-short`는 실행하지 않아도 된다. 다만 `pkg/app`의 스코프 e2e 시험은 Pebble로 돈다.
- 문서: `docs/CONFIG.md`에 `api.key_scopes`, `api.enable_api_key_auth`, 스코프 표, 키 없는 쓰기 API 거부를 적는다(문서만 바꾸는 커밋으로 분리). `docs/FRONTEND_MIGRATION.md`에 영향이 있는지 확인한다.
- 증거: RED 실패 출력, GREEN 통과 출력, 스냅샷 diff 0, 3.3의 `-count=200` 결과.

## 8. 남는 위험

- 기본 스코프가 `notify_write`라서 기존 배포가 쓰기 API를 쓰고 있었다면 갑자기 막힌다. 알림 키 외에는 운영자가 `api.key_scopes`로 스코프를 줘야 한다는 점을 릴리스 노트에 적는다.
- `?api_key=`는 접속 로그와 프록시 로그에 남을 수 있다(`docs/CONFIG.md:538`에 이미 적혀 있다). Phase 6의 티켓 방식이 들어오기 전까지의 잔여 위험이다.
