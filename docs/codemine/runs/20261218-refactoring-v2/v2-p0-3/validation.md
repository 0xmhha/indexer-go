# V2-P0-3 검증

브랜치 `fix/api-scopes-and-ssrf`를 main `226c714` 위로 리베이스한 HEAD `b688d68`에서 검증했다.
로컬 Go는 go1.26.12다. lint만 `GOTOOLCHAIN=go1.26.8`로 돌렸다. 호스트는 다른 에이전트 여럿과 함께 쓰는 중이었다.
로그는 모두 `$TMPDIR/v2-p0-3-review-<이름>.log`에 있다(이 기록에는 파일 이름만 적는다).

요약: 정해진 명령은 `make test-ci-short` 하나를 빼고 모두 통과했다. `make test-ci-short`는 `x/arc/ingress` 시험 하나가 마감 초과로 실패했다.
이 패키지는 바뀐 패키지를 하나도 import하지 않는다. 한 번 다시 돌렸고 다른 하위 시험이 같은 마감 초과로 실패했다(2장).
건너뛴 `execwire`와 `x/stablenet/executor` 단계는 따로 돌려 통과했다.
코드 결함은 검증 명령이 아니라 임시 시험으로 드러났다(4장). 판정은 `review.md`를 따른다.

---

## 1. 명령 결과

| 명령 | 결과 | 세부 | 로그 |
| --- | --- | --- | --- |
| `git rebase main` | 성공 | 커밋 15개, 충돌 없음 | 없음 |
| `go build ./...` | EXIT 0 | 1분 17초 | `build` |
| `go vet ./...` | EXIT 0 | 23초 | `vet` |
| `GOTOOLCHAIN=go1.26.8 make lint` | EXIT 0 | `0 issues.` | `lint` |
| `go test -count=1 ./internal/api/... ./pkg/api/... ./internal/notifications/... ./pkg/rpcpool/...` | EXIT 0 | ok 10개, 시험 파일 없음 2개, FAIL 0개 | `pkgtests` |
| `go test -count=1 ./pkg/app -run '^(TestSchemaSnapshot\|TestMethodsStayServed\|TestFrontendDocuments\|TestSecurityScopesEndToEnd\|TestAPIKeyAuthIsWiredFromConfig\|TestStartupLogsDoNotLeakEndpointSecrets)$'` | EXIT 0 | 6개 중 6개 PASS, `pkg/app/testdata` 변경 0 | `snapshot` |
| `make test-ci-short` | EXIT 2 | ok 108개, FAIL 1개(`x/arc/ingress`), 시험 파일 없음 42개 | `ci-short` |
| `betterleaks git . --log-opts="main..HEAD"` | EXIT 0 | 약 65.85 KB, `no leaks found` | `betterleaks` |

- `internal/rpcpool`은 없는 경로라 빼고 돌렸다. 풀은 `pkg/rpcpool`에 있다.
- 패키지 시험 시간: `internal/notifications` 67.5초, `internal/api/websocket` 7.4초, `pkg/api/graphql` 5.4초. 나머지는 4초 미만이다.
- `make test-ci-short`는 첫 단계(`go test -short ./...`)에서 멈췄다. 그래서 뒤의 `execwire`와 `x/stablenet/executor` 단계는 돌지 않았다. 두 단계는 2장에서 따로 돌렸다.
- 실행 시각: `make test-ci-short`는 15:15:53에 시작해 15:25:17에 끝났다(9분 24초).

---

## 2. `x/arc/ingress` 실패

`make test-ci-short`에서 실패한 시험은 `TestMaintenanceRecoversEachDurableBoundaryWithoutRestartingRaw/cow_complete` 하나다.
`maintenance_test.go:193`의 `ErrorIs`가 원하는 오류 대신 `arc native verify: context deadline exceeded`를 받았다. 패키지 전체는 219초 걸렸다.

이 변경과 관계가 있는지 의존성으로 확인했다.

- `go list -test -deps ./x/arc/ingress`는 패키지 483개를 낸다.
- 이 브랜치가 운영 코드를 바꾼 패키지 12개(`internal/api/middleware`, `internal/client`, `internal/config`, `internal/multichain`, `internal/notifications`, `internal/urlredact`, `pkg/api`, `pkg/api/graphql`, `pkg/api/jsonrpc`, `pkg/app`, `pkg/rpcpool`, `pkg/source/rpc`) 중 어느 것도 그 안에 없다.
- 이 시험이 띄우는 자식 프로세스도 같은 시험 바이너리(`os.Args[0]`)를 다시 실행한다(`transition_test.go:39`, `client_test.go:69`). 그래서 자식도 바뀐 코드를 싣지 않는다.

`go test -short -count=1 -timeout=10m ./x/arc/ingress`를 한 번만 다시 돌렸다. 다시 실패했다(`arc-rerun`).

- 이번에는 다른 하위 시험 `authorization_effects`가 `maintenance_test.go:197`에서 실패했다. 오류는 같은 `arc native verify: context deadline exceeded`다. 패키지는 152초 걸렸다.
- 다시 돌린 직후 호스트 부하 평균은 16.51, 13.44, 11.39였다. CPU는 10개다.
- 하위 시험이 바뀌고 오류가 매번 마감 초과라서 부하에 민감한 시험으로 본다. 이 변경과 무관하다는 근거는 의존성 분석이다. main에서 같은 부하로 돌려 비교하지는 않았다(확인 안 됨).
- 부하 없는 호스트나 CI에서 이 패키지가 통과하는지 머지 전에 봐야 한다.

`make test-ci-short`가 건너뛴 두 단계는 따로 돌렸다.

| 명령 | 결과 | 세부 | 로그 |
| --- | --- | --- | --- |
| `cd execwire && go test -short -count=1 -timeout=5m ./...` | EXIT 0 | ok 7개, 시험 파일 없음 1개 | `execwire` |
| `cd x/stablenet/executor && go test -short -count=1 -timeout=5m ./...` | EXIT 0 | ok 6개, 시험 파일 없음 3개 | `snexec` |

---

## 3. 시험이 진짜 RED였는지

수정을 하나씩 되돌리고 해당 시험을 돌렸다. 그다음 `git checkout`으로 파일을 복원하고 다시 돌렸다. 끝난 뒤 작업 트리는 깨끗했다.

| 되돌린 수정 | 시험 | 되돌린 상태 | 복원 뒤 | 로그 |
| --- | --- | --- | --- | --- |
| `blockedNets` 네 대역 | `TestBlockedIPv6SpecialRanges` 등 | FAIL, `expected: true actual: false` | PASS | `red-ipv6`, `green-ipv6` |
| JSON-RPC `admin_abi` 검사 | `TestABIMethodsNeedAdminABIScope` | FAIL, `Expected value not to be nil` 10건 | PASS | `red-rpcabi`, `green-rpcabi` |
| webhook 헤더 검사와 적용 | `TestWebhookValidateRejectsReservedHeaders`, `TestWebhookDeliverDoesNotOverrideSystemHeaders` | FAIL, `Validate` 15건 오류 없음, 수신 헤더가 `spoof`와 `text/plain` | PASS | `red-webhookhdr`, `green-webhookhdr` |
| `/subscribers` 스코프 검사 | `TestSubscribersNeedsOpsAdmin` | FAIL, 401과 403 기대에 200 | PASS | `red-subscribers`, `green-subscribers` |
| 이메일 주소와 제목 검사 | `TestEmailValidateRejectsHeaderInjection` | FAIL, `An error is expected but got nil` | PASS | `red-email`, `green-email` |
| GraphQL 등록 변이 감싸기 | `TestContractMutationsNeedScope` | FAIL, `FORBIDDEN` 기대에 `""` | PASS | `red-gqlscope`, `green-gqlscope` |

여섯 건 모두 수정이 없으면 실패하고 수정이 있으면 통과했다. 시험이 수정한 동작을 실제로 붙잡는다.

---

## 4. 임시 시험

검토 중 의심한 동작을 임시 시험으로 확인했다. 시험 파일은 저장소에 남기지 않았다. 매번 지운 뒤 `git status`가 깨끗한지 봤다.

### 노드 URL의 기본 인증 (`review.md` B1)

- 방법: `pkg/rpcpool`에 임시 시험을 두었다. `user:pass@`를 붙인 로컬 `httptest` 노드로 풀을 만들고 `gethrpc.DialOptions(pool.Primary(), rpc.WithHTTPClient(pool))`로 `eth_chainId`를 불렀다.
- 브랜치: 노드가 받은 `Authorization`이 비어 있었다. FAIL(`basicauth-branch`).
- `Primary()`만 main 코드로 되돌린 경우: `Basic dXNlcjpwYXNz`를 받았다. PASS(`basicauth-main`).
- 결론: 이 브랜치에서 userinfo로 인증하는 노드는 인증 헤더를 받지 못한다.

### IPv6 차단 목록 (`review.md` M1, m7)

- 방법: 브랜치의 `blockedNets`와 `blockedIP`를 그대로 옮긴 독립 프로그램을 돌렸다. 옮긴 내용이 원본(`destination.go:28-80`)과 같은지 대조했다(`ipv6probe`).

| 주소 | 뜻 | 결과 |
| --- | --- | --- |
| `::127.0.0.1` | IPv4-compatible 루프백 | `blocked=false` |
| `::a9fe:a9fe` | IPv4-compatible 169.254.169.254 | `blocked=false` |
| `::ffff:127.0.0.1` | IPv4-mapped 루프백 | `blocked=true` |
| `::ffff:169.254.169.254` | IPv4-mapped 메타데이터 | `blocked=true` |
| `fec0::1` | 폐기된 site-local | `blocked=false` |
| `2002:7f00:1::1` | 6to4 | `blocked=true` |
| `64:ff9b::7f00:1` | NAT64 | `blocked=true` |

- 이 주소로 실제 접속이 되는지는 확인하지 않았다. OS 설정(Linux sit 터널 등)에 달렸다.

### CORS preflight (`review.md` M2)

- 방법: `pkg/api`에 임시 시험을 두었다. `EnableAPIKeyAuth`, `EnableCORS`, `AllowedOrigins: ["*"]`, 키 하나로 서버를 만들었다.
  `Origin`, `Access-Control-Request-Method: POST`, `Access-Control-Request-Headers: content-type,x-api-key`를 실은 `OPTIONS /graphql`을 보냈다.
- 결과: 상태 `401`, `Access-Control-Allow-Origin` 없음. FAIL(`cors`).
- 결론: 키 인증을 켜면 다른 출처의 브라우저는 preflight에서 막힌다.

---

## 5. 확인하지 않은 것

- `/security-review`는 돌리지 않았다. 인증·권한, 외부 연동 코드가 바뀌었으므로 MR 전에 필요하다.
- 실제 SMTP 서버와 외부 webhook 대상에는 접속하지 않았다. 모든 시험은 로컬 `httptest`와 로컬 리스너만 썼다.
- `make test-postgres`(PostgreSQL 위의 `pkg/app` 전체)는 돌리지 않았다.
- `-race`, `GOMAXPROCS=1`, `-count=200`은 다시 돌리지 않았다. `email_timeout_test.go`의 약 800초는 코드로 계산한 값이다(하위 시험 2개 × 2초 마감 × 200회).
- 부하가 없는 상태의 `x/arc` 전체 시험은 돌리지 않았다.
