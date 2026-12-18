# V2-P0-3 검토

브랜치 `fix/api-scopes-and-ssrf`를 main `226c714` 위로 리베이스한 뒤 검토했다. 리베이스는 충돌 없이 끝났다.
검토 대상은 `git diff main...HEAD`의 42개 파일이다. 구현자 기록(`progress.md`)은 믿지 않고 코드를 다시 읽었다.
보안 수정 여섯 건은 수정을 되돌려 시험이 실제로 실패하는지 확인했다(6장).

판정: **머지 불가**. 막는 결함은 B1 하나다. M1과 M2는 같은 차례에 고치기를 권한다.

---

## 1. 결함

### B1 (blocker) `Primary()`가 userinfo 기본 인증을 끊는다

- 위치: `pkg/rpcpool/pool.go:138`. 호출자: `internal/client/client.go:111`(모든 HTTP(S) 노드 접속), `pkg/app/app.go:1578`(RPC 기록 프록시).
- 원인: 기본 인증은 `net/http`의 `Client.send`가 요청 URL의 userinfo로 `Authorization: Basic`을 붙여서 동작했다. Transport는 이 일을 하지 않는다(Go 1.26 `net/http/client.go:251`).
  main에서는 `Primary()`가 `https://user:pass@host/...`를 돌려줘 이 헤더가 붙었다. 풀은 요청을 복제해 URL만 바꾸므로(`pool.go:233-234`) 헤더가 노드까지 갔다.
  이제 `Primary()`가 스킴과 호스트만 돌려줘 헤더가 붙지 않는다. `user:pass@` 형식으로 인증하는 노드는 401을 돌려주고 수집이 멈춘다.
- 확인: 임시 시험(`gethrpc.DialOptions(pool.Primary(), WithHTTPClient(pool))`로 `eth_chainId` 호출)을 돌렸다.
  브랜치는 노드가 받은 `Authorization`이 `""`였다. `Primary()`만 main 코드로 되돌리면 `"Basic dXNlcjpwYXNz"`였다. 시험 파일은 지웠다.
- `progress.md`의 "접속 대상은 달라지지 않는다"는 맞다. 하지만 인증 헤더가 사라지는 점을 놓쳤다.
- 고치는 방향: `attempt`가 `ep.url.User`로 `SetBasicAuth`를 하고 `out.URL`에서는 User를 뺀다. 요청에 이미 `Authorization`이 있으면 두는지 덮는지 정한다.
  이렇게 하면 main에 있던 문제(primary의 자격증명 헤더가 fallback 끝점에도 가고, fallback의 userinfo는 쓰이지 않는다)도 함께 닫힌다.
  회귀 시험은 primary와 fallback 각각 받은 헤더를 확인해야 한다.

### M1 (major) IPv4-compatible 대역(`::/96`)이 막히지 않는다

- 위치: `internal/notifications/destination.go:30-60`, `blockedIP`(`:62`).
- `::127.0.0.1`과 `::a9fe:a9fe`(169.254.169.254)는 `To4()`가 nil이고 `IsLoopback`도 거짓이다. 추가한 네 대역에도 들지 않는다.
  `blockedIP`를 그대로 옮긴 프로그램으로 두 주소 모두 `blocked=false`를 확인했다. `::ffff:127.0.0.1`(IPv4-mapped)은 막힌다.
- 등록 검사(`checkDestination`)와 dial 시점 검사(`Control`, `:84`)가 같은 `blockedIP`를 쓰므로 두 곳 모두 통과한다.
- 실제 접속으로 이어지는지는 OS 설정에 달렸다. Linux에서 sit 터널이 켜져 있으면 `::<IPv4>/96` 주소가 로컬에 붙는다고 알려져 있다. 이 환경에서 직접 확인하지는 않았다(확인 안 됨).
- 고치는 방향: `blockedNets`에 `::/96`을 더하고 시험 표에 두 주소를 넣는다. `fec0::/10`(폐기된 site-local)도 같이 넣을지 정한다(m7).

### M2 (major) `enable_api_key_auth: true`이면 브라우저 preflight가 401이 된다

- 위치: `pkg/api/server.go:244`(`APIKeyAuth`)가 `:257`(`CORS`)보다 먼저 등록된다. chi는 등록 순서대로 감싼다.
- 브라우저의 CORS preflight(`OPTIONS`)는 `X-API-Key`를 싣지 않는다. 그래서 인증 미들웨어가 CORS 헤더 없이 401을 돌려준다. 다른 출처의 브라우저 클라이언트(indexer-frontend)는 이 설정을 켜면 API를 쓸 수 없다.
- 기본값이 `false`라 기존 배포의 회귀는 아니다. 이 작업이 처음으로 이 설정을 켤 수 있게 했으므로 같이 고치는 것이 맞다.
- 확인: 임시 시험으로 `EnableAPIKeyAuth`, `EnableCORS`, `AllowedOrigins: ["*"]`를 켜고 `Origin`과 `Access-Control-Request-Headers: content-type,x-api-key`를 실은 `OPTIONS /graphql`을 보냈다.
  응답은 `401`이었고 `Access-Control-Allow-Origin`은 비어 있었다. 시험 파일은 지웠다(`validation.md` 4장).
- 고치는 방향: CORS를 인증보다 앞에 두거나, 인증이 `OPTIONS`를 통과시킨다. 401 응답에도 CORS 헤더가 붙어야 브라우저가 오류를 읽는다.

### 작은 결함 (minor)

- m1. 노드 URL이 남는 곳이 셋 있다. `pkg/app/app.go:705`의 체인 ID 불일치 오류는 `cc.RPCEndpoint` 전체를 담는다. 이 오류는 멀티체인 관리자가 로그에 쓰고 `lastError`로 보관한다(`internal/multichain/health.go:83`이 로그에 쓴다).
  `internal/config/config.go:1515`, `:1563`과 `pkg/rpcpool/pool.go:124`는 설정 오류에 원본 URL을 `%q`로 넣는다. 시작 실패 메시지로 나간다.
- m2. SMTP 타임아웃 시험(`email_timeout_test.go:69`, `:77`)은 실제 2초 마감을 기다린다. 하위 시험 둘이라 한 번에 약 4초이고, `-count=200`이 약 800초인 이유다.
  sleep이 아니라 마감을 기다리는 구조라 결정적이다(실패 판정까지 3초 여유). 다만 `assert.Error`만 확인해서 마감 때문에 끝났는지는 보지 않는다.
  마감을 100~200ms로 줄이고 경과 시간 상한과 오류 종류를 확인하기를 권한다. `ctx`에 마감이 없을 때 `smtpSessionTimeout`(30초)이 거는지는 시험이 없다.
- m3. webhook 헤더 값은 CR, LF, NUL만 거절한다(`headers.go:54`). 다른 제어 문자(`\x01`, `\x7f`)는 등록을 통과하고 전송 때 Go가 거절해 매번 실패한다. 주입은 아니다.
  `Te`, `Upgrade`, `Proxy-Authorization`, `Keep-Alive`, `Expect` 같은 hop-by-hop 헤더는 예약 목록에 없다. 해가 큰 것은 찾지 못했다.
- m4. 시험은 거절 코드를 확인하지만 거절된 호출이 상태를 바꾸지 않았는지는 보지 않는다. 예를 들어 거절된 `setContractABI` 뒤 `getContractABI`가 여전히 없음인지 확인하지 않는다.
  e2e 시험은 JSON-RPC 배치와 `/chains/{id}/...` 경로를 다루지 않는다. 코드는 같은 함수를 지나므로 우회는 찾지 못했다(2장).
- m5. `internal/config`가 스코프 이름을 검사하려고 `internal/api/middleware`를 import한다(`config.go:17`, `:1742`). 설정 패키지가 HTTP 미들웨어에 기대는 방향이다. 스코프 타입을 작은 패키지로 떼기를 권한다.
- m6. 문서(`docs/CONFIG.md`)가 "항목이 있으면 기본값을 대신한다"를 명시하지 않는다. `[ops_admin]`만 준 라벨은 알림 API를 잃고, `[]`는 아무 스코프도 없다(`scope.go:80`, `config_test.go`의 "empty list" 경우).
  스트림 절은 아직 "키가 없으면 401"만 적고 403을 적지 않는다. 표의 `registerContract`는 `pkg/app`이 노출하지 않는다는 점도 적으면 좋다.
- m7. `fec0::/10`(폐기된 site-local)이 막히지 않는다. Go의 `IsPrivate`는 이 대역을 포함하지 않는다.
- m8. `TestStartupLogsDoNotLeakEndpointSecrets`는 `logStartupInfo`만 본다. 계획 3.6은 `newApp` 실패 경로도 요구했다. `initClient`, `initRPCProxy`, `followHeads`, `heads.go`의 로그 변경은 시험이 없다.

---

## 2. 권한 확인 범위

쓰기나 운영 정보를 여는 진입점을 모두 찾아 확인 위치와 우회 가능성을 봤다. 라우터는 `setupMiddleware`(`server.go:140`) 뒤에 `setupRoutes`(`:143`)를 부른다. 그래서 모든 경로가 같은 미들웨어 아래에 있다.

| 진입점 | 필요 스코프 | 확인 위치 | 우회 검토 | 판정 |
| --- | --- | --- | --- | --- |
| GraphQL 알림 query 6개, mutation 6개 | `notify_write` | `schema_notifications.go:29-156`(`requireAPIKey` → `requireScope`, `resolvers_notification.go:801`, `:815`) | 리졸버마다 감싼다. alias, fragment, 여러 필드도 필드마다 검사한다 | OK |
| GraphQL `checkNotificationExpressions` | `notify_write` | `notification_expressions.go:164` | 같음 | OK |
| GraphQL `registerContract`, `unregisterContract` | `admin_abi` | `schema_contracts_dynamic.go:62`, `:73` | `pkg/app`은 `ContractRegistrationService`를 넘기지 않아 운영 스키마에 없다(`module.go:58`) | OK |
| GraphQL `verifyContract` | 없음(사용자 결정) | `schema_verification.go:48` | 공개 유지를 시험이 고정한다 | OK |
| GraphQL `Extension.AddMutation` | 없음 | 운영 코드 호출 0건 | 확장이 변이를 더하면 스코프가 없다 | 범위 밖 |
| JSON-RPC `notification_*` | `notify_write` | `methods.go:118` | 단일(`server.go:94`), 배치(`:146`), 직접 호출(`:185`) 모두 `HandleMethod` → `handleMethod`를 지난다 | OK |
| JSON-RPC `setContractABI`, `deleteContractABI` | `admin_abi` | `methods.go:122` | 같음. 메서드 이름은 대소문자를 구분하므로 변형은 `MethodNotFound`다 | OK |
| JSON-RPC `RegisterMutationMethod` | 없음 | 운영 코드 호출 0건 | 계획 1장에서 범위 밖 | 범위 밖 |
| JSON-RPC 필터(`eth_newFilter` 등) | 없음 | 공개(이더리움 호환) | 상한은 P0-4 | 범위 밖 |
| etherscan `verifysourcecode` | 없음(사용자 결정) | `internal/api/etherscan` 변경 없음 | | OK |
| `/v1/subscriptions/stream` | `notify_write` | `subscription_stream.go:74` | `/chains/{id}` 경로도 같은 핸들러를 만든다(`chains.go:127`, `:248`) | OK |
| `/graphql/ws`, `/chains/{id}/graphql/ws` | 없음 | 구독 종류만 해석하고 변이를 실행하지 않는다(`subscription.go:576`) | | OK |
| `/ws` 허브 | 없음 | `subscribe`, `unsubscribe`, `ping`만 받는다 | | OK |
| `/subscribers` | `ops_admin` | `server.go:445` | ingest 역할(`HealthOnly`)에서도 등록되고 검사한다 | OK |
| `/chains/{id}/graphql`, `/chains/{id}/rpc` | 위와 같음 | `chains.go:119-124`가 같은 생성자로 만든다 | 전역 미들웨어 아래다 | OK |
| `/health`, `/version`, `/metrics` | 없음 | `AllowedPaths`(`server.go:238-242`) | `/metrics` 공개는 기존 설계다 | 범위 밖 |
| REST `/v1/*`, `/indexing/*`, `/execution/*` | 없음 | GET 읽기 경로다 | | 범위 밖 |

- 모르는 키: `APIKeyIdentifyScoped`와 `APIKeyAuth`가 어느 경로든 401을 돌려준다(`auth.go:79`, `:134`). `TestAPIKeyAuthIsWiredFromConfig`가 확인한다. OK.
- 공개로 바뀐 것: 없다. 새로 연 경로나 검사를 뺀 경로를 찾지 못했다.
- 키 비교: `validateAPIKey`가 `subtle.ConstantTimeCompare`로 모든 키를 순회한다(`auth.go:146-148`). 키 값을 로그에 남기는 곳은 없다. 라벨과 경로만 남는다. `?api_key=` 질의 인자가 로그에 남지 않음을 `auth_log_test.go`가 고정한다. OK.

---

## 3. 스코프 설정과 오류 코드

- 파싱: `api.key_scopes`(라벨 → 이름 목록)를 `config.go:1735-1746`이 검사한다. 모르는 이름과 `api.keys`에 없는 라벨은 시작할 때 오류다. `pkg/api`의 `Config.Validate`(`server.go:81`)도 한 번 더 파싱한다. OK.
- 기본값: 항목 없는 라벨은 `[notify_write]`다(`scope.go:39`, `:80`). 항목이 있으면 그 목록만 갖는다. 키 없는 요청은 어떤 스코프도 없다(`scope.go:97`). 기본 거부다. OK.
- 연결: `app.go:973-974`가 `EnableAPIKeyAuth`와 `KeyScopes`를 넘긴다. `api.Config`를 만드는 곳은 이곳 하나다. 멀티체인과 `node.role: api`도 같은 경로를 쓴다. OK.
- 오류 코드: 키 없음은 GraphQL `UNAUTHENTICATED`, JSON-RPC `-32001`, HTTP 401이다. 스코프 없음은 `FORBIDDEN`, `-32002`, 403이다. `-32002`는 다른 곳에서 쓰지 않는다. OK.
- 정보 노출: 403 메시지는 필요한 스코프 이름만 알린다. 다른 소유자의 설정은 여전히 `ForCaller`가 감춘다. 이 작업은 소유자 분리를 건드리지 않았다. OK.
- 응답 본문 모양은 경로마다 다르다(미들웨어 `{"error":"unauthorized",...}`, `/subscribers` `{"error":...}`, 스트림 `writeStreamError`). 기존 방식을 따른 것이라 결함으로 세지 않는다.

---

## 4. 송신 경로

### SMTP

- 헤더 주입: 등록 때 수신자와 참조를 길이, CR/LF/NUL, `net/mail` 파싱 결과와 원문 일치로 검사한다(`email.go:150-166`). 제목은 CR/LF/NUL과 200바이트 상한을 검사한다(`:169`). OK.
- 전송 때 두 번째 방어: 보내는 이름, 보내는 주소, 제목, 수신자, 참조에 줄바꿈이 있으면 메시지를 만들지 않는다(`:333`). 제목은 Q-인코딩한다(`:346`). `MAIL`, `RCPT`는 `net/smtp`가 다시 검사한다. OK.
- 기존 저장 설정: 주소 형식은 등록과 수정 때만 검사한다(`channels.go:53`). 전송 때는 줄바꿈만 본다. 그래서 `user@.com`처럼 이제 거절되는 주소를 가진 설정도 전송은 예전처럼 시도한다. 그 설정을 수정할 때만 거절된다. 표시 이름 형식(`Name <a@b>`)은 main에서도 `RCPT`에서 실패했을 것이다(실제 서버로 확인하지는 않았다).
- 타임아웃: 접속은 `ctx`와 10초 중 이른 쪽(`:389`, `:391`)으로 끝난다. TLS 핸드셰이크도 같은 마감 안에 있다. 세션은 `ctx` 마감과 30초 중 이른 쪽으로 `SetDeadline`을 건다(`:402`). `ctx`가 취소되면 `context.AfterFunc`가 연결을 닫아 막힌 읽기와 쓰기를 끝낸다(`:406`). STARTTLS 핸드셰이크도 같은 데드라인 안에 있다(`:419`). OK.
- 평문 경로를 `smtp.SendMail`에서 직접 세션으로 바꿨다. STARTTLS 광고 시 사용, 인증, `MAIL`, `RCPT`, `DATA` 순서는 같다. `PlainAuth`는 암호화되지 않은 원격 연결에 자격증명을 보내지 않는 기존 동작을 유지한다. OK.

### Webhook

- SSRF: 추가한 네 대역(`2002::/16`, `2001::/32`, `::ffff:0:0:0/96`, `100::/64`)은 등록과 dial 시점이 같은 `blockedIP`를 쓴다. 리다이렉트는 따르지 않고(`destination.go` `CheckRedirect`), 프록시 환경 변수도 쓰지 않는다. DNS 리바인딩은 dial 시점 검사가 막는다(`TestDeliveryClientRefusesInternalAddresses`). OK. 단 M1, m7.
- 헤더 덮어쓰기: 예약 헤더는 등록 때 거절하고(`webhook.go:65`), 저장된 설정은 전송 때 건너뛴다(`webhook.go:125`, `webhook_verify.go:58`). 서명 헤더는 사용자 헤더 뒤에 설정된다. `Host`, `Content-Type`, `Content-Length`, `Transfer-Encoding`, `Connection`, `User-Agent`, `X-Event-Type`, `X-Webhook-*`, 설정된 서명 헤더가 예약이다(`headers.go:18-43`). 비교는 정규화한 이름으로 한다. OK. 단 m3.
- 헤더 이름은 HTTP 토큰 문자만 허용한다. 건너뛴 헤더는 이름만 로그에 남는다. OK.

---

## 5. 로그 마스킹

- `urlredact.URL`은 스킴과 호스트만 남긴다. `urlredact.Error`는 `*url.Error`의 URL을 바꾸고 원인 체인을 유지한다. 중간 래퍼는 체인에서 빠지지만 지금 호출자 중 그것에 기대는 곳은 없다. OK.
- 바꾼 로그 지점: `start.go:139`, `app.go:258`, `:1057`, `:1206`, `instance.go:97`, `client.go:114`, `:122`, `:142`, `heads.go:32`, `pool.go:203`, `:253`, `:302`. 남은 `zap` 필드를 검색했고 더 찾지 못했다. 오류 문자열 세 곳은 m1이다.
- `EndpointStatus`(`pool.go:297`)는 운영 코드에서 API로 나가지 않는다. 메트릭 레이블에도 노드 URL이 없다.
- `Primary()` 호출자는 셋이다(`client.go:111`, `app.go:1578`, 시험들). 모두 풀을 Transport로 쓰므로 접속 대상은 그대로다. 인증 헤더는 B1이다.

---

## 6. 시험이 진짜 RED였는지

수정을 하나씩 되돌리고 해당 시험을 돌린 뒤 되돌린 파일을 복원했다. 복원 뒤 다시 돌려 통과를 확인했다. 작업 트리는 깨끗하다.

| 되돌린 수정 | 시험 | 되돌린 상태 결과 | 복원 뒤 |
| --- | --- | --- | --- |
| `blockedNets` 네 대역 | `TestBlockedIPv6SpecialRanges` 등 | FAIL, `expected: true actual: false` | PASS |
| JSON-RPC `admin_abi` 검사 | `TestABIMethodsNeedAdminABIScope` | FAIL, `Expected value not to be nil` 10건 | PASS |
| webhook 헤더 검사와 적용 | `TestWebhookValidateRejectsReservedHeaders`, `TestWebhookDeliverDoesNotOverrideSystemHeaders` | FAIL, 수신 `X-Webhook-ID`가 `spoof`, `Content-Type`이 `text/plain` | PASS |
| `/subscribers` 스코프 검사 | `TestSubscribersNeedsOpsAdmin` | FAIL, 401과 403 기대에 200 | PASS |
| 이메일 주소와 제목 검사 | `TestEmailValidateRejectsHeaderInjection` | FAIL, `An error is expected but got nil` | PASS |
| GraphQL 등록 변이 감싸기 | `TestContractMutationsNeedScope` | FAIL, `FORBIDDEN` 기대에 `""` | PASS |

- webhook 시험은 수신 서버가 실제로 받은 헤더 값을 비교한다. 마스킹 시험은 로그 항목 전체에서 비밀 문자열이 없는지 본다. 행위를 확인하는 시험이다.
- 스코프 시험은 거절 코드와, 허용 경우에는 오류가 없음을 본다. 거절 뒤 상태가 그대로인지는 보지 않는다(m4).

---

## 7. 범위 밖으로 남긴 것

- `?api_key=` 질의 인증, 일회용 티켓, `AllowedHosts` 정규화, 기본 CORS와 보안 헤더는 계획 1장대로 하지 않았다.
- main에서 primary 끝점의 기본 인증 헤더가 fallback 끝점에도 실려 간다. B1을 권한 방향으로 고치면 함께 닫힌다.
- 네트워크별 NAT64 접두사(운영자가 정한 `/96`)는 목록으로 막을 수 없다.
- `/metrics`는 `enable_api_key_auth`에서도 키 없이 열린다. 기존 설계다.
- `/security-review`는 돌리지 않았다. 인증·권한, 외부 API 연동 코드가 바뀌었으므로 MR 전에 필요하다.
