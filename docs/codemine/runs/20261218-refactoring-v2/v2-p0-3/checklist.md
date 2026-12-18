# V2-P0-3 checklist

항목 하나가 커밋 하나 크기다. 커밋은 영어 Conventional Commits로 쓴다.
RED 시험을 먼저 쓰고 실제로 실패하는 출력을 `progress.md`에 붙인 뒤 수정한다.
컴파일 오류는 RED로 세지 않는다.

## 로그 마스킹

- [ ] `internal/urlredact` 시험(표 기반)을 쓰고 RED를 확인한다.
- [ ] `urlredact.URL`, `urlredact.Error`를 구현한다. (`feat: add url redaction helper for logs`)
- [ ] `pkg/api/chains.go`의 `redactURL`이 새 함수를 부르게 바꾼다. 기존 `chains_redact_test.go`가 그대로 통과한다.
- [ ] `TestStartupLogsDoNotLeakEndpointSecrets`, `rpcpool` 상태 시험을 쓰고 RED를 확인한다.
- [ ] `start.go`, `app.go`, `multichain/instance.go`, `client.go`, `heads.go`, `rpcpool/pool.go`의 로그와 상태 응답을 바꾼다. (`fix: redact node urls in logs and endpoint status`)
- [ ] 남은 지점이 없는지 grep으로 확인한다. `?api_key=` 질의가 로그에 남지 않는 회귀 시험을 넣는다.

## SSRF와 webhook

- [ ] `TestBlockedIPv6SpecialRanges`, `TestCheckDestinationBlocksEmbeddedIPv4`를 쓰고 RED를 확인한다.
- [ ] `blockedNets`에 4개 대역을 더한다. (`fix: block ipv6 transition ranges in webhook destinations`)
- [ ] 리다이렉트와 리바인딩 회귀 시험을 넣는다(처음부터 GREEN이어야 한다).
- [ ] 예약 헤더 시험 셋을 쓰고 RED를 확인한다.
- [ ] `headers.go`와 `Validate`, 전송 경로 두 곳(`webhook.go`, `webhook_verify.go`)을 고친다. (`fix: stop webhook custom headers from overriding system headers`)

## SMTP

- [ ] 헤더 주입 시험과 `buildMessage` CRLF 시험을 쓰고 RED를 확인한다.
- [ ] `Validate`와 `buildMessage`를 고치고 제목을 Q-인코딩한다. (`fix: reject header injection in email notifications`)
- [ ] 무응답 서버 타임아웃 시험을 쓰고 RED를 확인한다.
- [ ] `net.Dialer`, `tls.Dialer`, 세션 데드라인, 평문 경로 교체를 구현한다. (`fix: bound smtp connect and session time`)
- [ ] `GOMAXPROCS=1 go test -race -count=200 -run '^(TestSendMailTimesOutOnSilentServer)$' ./internal/notifications`를 통과시킨다.

## 스코프와 인증

- [ ] 스코프 타입과 `RequireScope`의 단위 시험을 쓴다. (`feat: add api key scopes to middleware`)
- [ ] `api.key_scopes`, `api.enable_api_key_auth` 설정과 검증 시험을 쓰고 RED를 확인한다.
- [ ] 설정 필드와 검증을 구현한다. (`feat: add api key scope configuration`)
- [ ] `TestAPIKeyAuthIsWiredFromConfig`를 쓰고 "연결 없음" 실패를 확인한다. `app.go`에서 연결한다. (`fix: wire api key auth setting into the api server`)
- [ ] JSON-RPC 스코프 시험을 쓰고 RED를 확인한다. `Forbidden` 코드와 `handleMethod` 확인을 넣는다. (`fix: require scopes for abi management methods`)
- [ ] GraphQL 스코프 시험을 쓰고 RED를 확인한다. `requireScope`로 일반화하고 세 변이를 감싼다. (`fix: require scopes for contract mutations`)
- [ ] etherscan 스코프 시험을 쓰고 RED를 확인한다. P0-2가 머지된 뒤 `handleVerifySourceCode` 맨 위에 확인을 넣는다.
- [ ] `/subscribers`와 알림 스트림의 스코프 시험을 쓰고 확인을 넣는다. (`fix: require ops scope for subscriber stats`)
- [ ] `TestSecurityScopesEndToEnd`가 SEC-04 호출 목록 전부 401 또는 403임을 확인한다. 시험 이름은 `TestSec`로 시작한다.
- [ ] 스키마와 JSON-RPC 스냅샷 파일 diff가 0임을 확인한다. `TestMethodsStayServed`가 통과한다.

## 마무리

- [ ] `go build ./... && go vet ./... && GOTOOLCHAIN=go1.26.8 make lint && make test-ci-short`를 돌린다.
- [ ] `docs/CONFIG.md`에 스코프 표와 새 설정 키, 기본 스코프, 키 없는 쓰기 API 거부를 적는다. 문서만 바꾸는 커밋으로 분리한다.
- [ ] `go.mod`, `go.sum` diff가 0줄인지 확인한다.
- [ ] 스테이징 전에 `betterleaks git . --pre-commit --staged`를 돌린다. 시험에 쓴 키와 URL은 가짜 값이어야 한다. 파일은 경로를 지정해 추가한다.
- [ ] `/security-review` 실행이 필요함을 오케스트레이터에게 알린다(인증·권한과 외부 송신 코드 변경).
