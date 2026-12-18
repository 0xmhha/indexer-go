# V2-P0-3 진행 기록

브랜치 `fix/api-scopes-and-ssrf`, 기준 main `50fc3bf`. push와 PR은 하지 않았다.

## 커밋

| 항목 | 커밋 제목 |
| --- | --- |
| 로그 마스킹 | `feat: add url redaction helper for logs`, `fix: redact node urls in logs and endpoint status` |
| SSRF | `fix: block ipv6 transition ranges in webhook destinations` |
| webhook 헤더 | `fix: stop webhook custom headers from overriding system headers` |
| SMTP | `fix: reject header injection in email notifications`, `fix: bound smtp connect and session time` |
| 스코프 | `feat: add api key scopes to middleware`, `feat: add api key scope configuration`, `fix: wire api key auth setting into the api server`, `fix: require scopes for abi management methods`, `fix: require scopes for contract mutations`, `fix: require ops scope for subscriber stats`, `test: add end-to-end api scope checks` |
| 문서 | `docs: document api key scopes and key auth setting` |

## RED 기록 (수정 전 실제 실패)

- urlredact: 스텁이 입력을 그대로 돌려줘 `TestURL`, `TestErrorRedactsURLErrorAndKeepsChain`이 `should not contain "secret"`로 실패했다.
- rpcpool: `TestEndpointSecretsStayOutOfStatusLogsAndErrors`가 상태 URL과 오류 문자열에 `api_key_123`, `token=x`가 남아 실패했다.
- 시작 로그: `TestStartupLogsDoNotLeakEndpointSecrets`가 `rpc_endpoint=https://user:secret@rpc.example/v2/api_key_123?token=x`로 실패했다.
- IPv6: `TestBlockedIPv6SpecialRanges`가 5개 주소에서 `expected: true actual: false`로 실패했다.
- webhook 헤더: 검증 시험 15건이 `An error is expected but got nil`, 전송 시험이 `X-Webhook-ID` 기대 `notif-1` 실제 `spoof`로 실패했다.
- 이메일: `TestEmailValidateRejectsHeaderInjection` 13건, `TestBuildMessageRejectsCRLF` 5건이 실패했다. `buildMessage` 시그니처를 `([]byte, error)`로 바꾼 뒤(컴파일 오류는 RED로 세지 않았다) 실행했다.
- SMTP 타임아웃: `TestSendMailTimesOutOnSilentServer` tls와 plain이 모두 `sendMail did not return within its context deadline`으로 실패했다.
- 설정: `TestAPIKeyAuthRequiresKeys`와 `TestKeyScopesValidation` 3건이 검증 코드를 뺀 상태에서 실패했다.
- 인증 연결: `TestAPIKeyAuthIsWiredFromConfig`가 키 없는 `GET /graphql`에서 `expected: 401 actual: 200`으로 실패했다(필드만 추가한 상태).
- JSON-RPC: `TestABIMethodsNeedAdminABIScope` 10건이 모두 성공해서 실패했다.
- GraphQL: `TestContractMutationsNeedScope` 8건이 `Should NOT be empty`, `Not equal`로 실패했다.
- HTTP: `TestSubscribersNeedsOpsAdmin` 3건이 200으로, 스트림 시험이 연결 성공으로 실패했다.

## 결정과 계획 대비 차이

- 사용자 결정에 따라 소스 검증(`verifyContract`, etherscan `verifysourcecode`)은 스코프를 걸지 않았다. 계획 3.2의 `admin_verify` 강제 지점은 만들지 않았고 `admin_verify`는 이름만 예약했다. 공개 상태를 `TestVerifyContractStaysPublic`과 `TestSecurityScopesEndToEnd`로 고정했다. etherscan 쪽 파일은 건드리지 않았다.
- `registerContract`와 `unregisterContract`는 `admin_abi`를 요구한다. 단 `pkg/app`은 `ContractRegistrationService`를 연결하지 않아 운영 서버에는 이 변이가 없다. 그래서 e2e 시험에는 넣지 못했고 GraphQL 단위 시험으로만 확인했다.
- 알림 GraphQL 오류 메시지를 "notification operations need..."에서 "this operation needs..."로 일반화했다. 확장 코드 `UNAUTHENTICATED`는 같다.
- `rpcpool.Pool.Primary()`는 스킴과 호스트만 돌려준다. RPC 클라이언트 오류 문자열에 URL의 비밀이 실려 나가는 길을 막기 위해서다. 요청은 풀이 엔드포인트로 바꿔 보내므로 접속 대상은 달라지지 않는다.
- `isValidEmail`은 기존 규칙에 `net/mail` 파싱을 더했다. 기존 시험의 `user@.com`은 이제 거절이라 기대값을 바꿨다.
- 리다이렉트와 DNS 리바인딩 회귀 시험은 새로 만들지 않았다. `TestDeliveryClientDoesNotFollowRedirects`, `TestDeliveryClientRefusesInternalAddresses`가 이미 같은 것을 확인한다.
- `api.key_scopes`의 환경 변수는 만들지 않았다(계획에 없음).
- `/graphql/ws` 등 다른 WebSocket 경로의 스코프는 만들지 않았다. 알림 스트림만 `notify_write`를 요구한다.

## 실행한 검증

- `go build ./...`, `go vet ./...`: 통과.
- `GOTOOLCHAIN=go1.26.8 make lint`: `0 issues`.
- `TestSchemaSnapshot`, `TestMethodsStayServed`: 통과, `pkg/app/testdata` diff 0줄. `go.mod`, `go.sum` diff 0줄.
- `GOMAXPROCS=1 go test -race -count=200 -run '^(TestSendMailTimesOutOnSilentServer)$' ./internal/notifications`: `ok 803.872s`.
- 같은 명령을 기본 GOMAXPROCS로: `ok 802.511s`.
- `make test-ci-postgres-short`: `EXIT=0`, `durable core smoke: 11 actual named passes; no skipped cases`.
- `make test-ci-short`: `EXIT=2`. 실패는 `x/arc/ingress`의 `TestMaintenanceRecoversEachDurableBoundaryWithoutRestartingRaw/authorization_effects`(`arc native verify: context deadline exceeded`) 하나다. 이 작업은 `x/arc`를 바꾸지 않았다. 호스트 부하 중 10초 마감에 걸린 것으로 보이며(확인 안 됨), 같은 패키지를 `-short -count=1`로 단독 실행하면 `ok 69.645s`다. make가 첫 단계에서 멈춰 `execwire`와 `x/stablenet/executor` 단계가 돌지 않아 따로 `go test -short -count=1`로 돌렸고 둘 다 FAIL 0건이다.

## 하지 않은 것

- `?api_key=` 거부, 일회용 티켓, `AllowedHosts` 정규화, 기본 CORS와 보안 헤더(계획의 범위 밖).
- etherscan `verifysourcecode`와 GraphQL `verifyContract`의 스코프(사용자 결정으로 공개 유지).
- `docs/FRONTEND_MIGRATION.md` 갱신: 읽기 API는 바뀌지 않아 영향이 없다고 보았다(문서에 ABI, 등록, `/subscribers` 언급 없음을 grep으로 확인).
- `/security-review`는 돌리지 않았다. 인증·권한과 외부 송신 코드가 바뀌었으므로 MR 전에 필요하다.

## 리뷰 후 수정

리뷰(`review.md`)의 B1, M1, M2, m1, m2, m6을 고쳤다. 먼저 `git rebase main`(2858a5b)을 했고 충돌은 없었다. 로그는 `$TMPDIR/v2-p0-3-fix-*.log`에 있다.

| 항목 | 커밋 | RED (수정 전 실제 실패) | GREEN |
| --- | --- | --- | --- |
| B1 엔드포인트별 Basic auth | `fix: send basic auth per rpc endpoint` | `TestPrimaryUserinfoSendsBasicAuth` expected `Basic YWxpY2U6ZmFrZS1wYXNz` actual 빈 값. `TestFallbackUsesItsOwnCredentials` 두 노드 모두 빈 값. `TestUserinfoStaysOutOfErrorsAndLogs`는 `ftp://alice:fake-pass@host/...` 엔드포인트 오류 문구에 `fake-pass`, `key_123` 포함 | `pkg/rpcpool` ok. 새 시험 4개 `-race -count=200`을 `GOMAXPROCS=1`과 기본값으로 통과 |
| M1 `::/96`, `fec0::/10` | `fix: block ipv4-compatible and site-local ipv6 destinations` | `TestBlockedIPv4CompatibleAndSiteLocal` 5개 주소 expected true actual false. 등록 시험과 dial 시험(`TestDeliveryClientRefusesIPv4CompatibleAndSiteLocalAtDial`)도 실패 | `internal/notifications` ok |
| M2 CORS를 인증보다 먼저 | `fix: answer cors preflight before api key auth` | `TestCORSPreflightIsAnsweredBeforeAPIKeyAuth` OPTIONS가 expected 200 actual 401, `Access-Control-Allow-Origin` 빈 값 | `pkg/api` ok. 키 없는 POST는 401이고 그 응답에도 CORS 헤더가 붙는다 |
| m1 오류 문구의 URL | `fix: redact node urls in errors` | `TestValidationErrorsDoNotEchoURLSecrets` ws_endpoint, fallback_endpoints 오류에 `fake-pass` 포함 | `internal/config` ok. `app.go`의 chain id 오류, 설정 검증 오류 5곳, `rpcpool.New` 오류를 `urlredact.URL`로 바꿨다 |
| m2 SMTP 타임아웃 시험 | `test: inject smtp timeout` | 핸들러에 `dialTimeout`, `sessionTimeout` 필드를 넣고 시험을 먼저 바꾸자 `handler timeouts` tls와 plain이 `sendMail did not return within its limit`으로 실패(필드를 아직 쓰지 않은 상태) | 시험 한 번이 0.1초 한도로 돈다. 오류가 마감 초과(`context.DeadlineExceeded` 또는 `net.Error.Timeout()`)인지 확인한다 |
| m2 후속 | `fix: report context expiry in smtp errors` | 새 시험으로 `-race -count=200 GOMAXPROCS=1`을 돌리자 200회 중 45회 실패: `context deadline/plain`에서 `use of closed network connection`이 올라왔다. 컨텍스트 취소가 연결을 닫는 경쟁이었다 | 컨텍스트가 끝났으면 오류에 `ctx.Err()`를 감싼다. 같은 명령이 `GOMAXPROCS=1`과 기본값 모두 통과(약 82초) |
| m6 문서 | `docs: describe api key scopes` | (문서) | 항목이 있으면 기본값을 대신한다, 스트림은 `notify_write` 없으면 403, `registerContract`는 `admin_abi`이고 현재 `pkg/app`이 연결하지 않는다는 점, CORS 사전 요청 순서를 `docs/CONFIG.md`에 적었다 |

### 리뷰 후에도 남긴 것

- m3, m4, m5, m8은 후속으로 남긴다.
  - m5: `internal/config`가 스코프 이름 검사를 `internal/api/middleware`에 기대는 의존 방향. 스코프 타입을 작은 패키지로 떼는 일이다.
  - m8: 시작 로그 시험이 `logStartupInfo`만 본다. `initClient`, `initRPCProxy`, `followHeads`, `heads.go`의 로그 변경 시험이 없다.
  - m3과 m4는 `review.md`의 해당 항목을 따른다.
- m7(`fec0::/10`)은 M1에 함께 넣어 고쳤다.
- `rpcpool`은 호출자가 직접 붙인 `Authorization` 헤더를 지우지 않는다. 엔드포인트에 사용자 정보가 있을 때만 그 정보로 덮어쓴다.

### 후속 n5 보충: 8진수 IPv4 표기

- `0177.0.0.1` 같은 이름을 DNS 조회 없이 로컬에서 확인했다. macOS에서 Go 리졸버(cgo 순서)는 `getaddrinfo`가 앞의 0을 10진수로 읽어 177.0.0.1로 푼다. 그래서 전달은 공개 주소로 간다.
- glibc의 `inet_aton`은 8진수로 읽어 127.0.0.1이 되고, dial 검사가 막는다. Linux에서는 dial 단계에서 거절된다.
- 어느 쪽이든 내부 주소로 가는 SSRF는 아니다. 그래도 등록 검사는 정규형이 아닌 IPv4 표기(8진수, 16진수, 축약형)를 거절해야 한다. 이것이 n5의 후속 작업이다.
