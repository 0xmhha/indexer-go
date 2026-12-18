# V2-P0-3 재검증

리뷰 뒤 수정을 검증한 기록이다. 판정은 `review-2.md`를 따른다.

브랜치 `fix/api-scopes-and-ssrf`를 main `b29b71f` 위로 리베이스한 HEAD `9e7f42f`에서 돌렸다.
로컬 Go는 go1.26.12다. lint만 `GOTOOLCHAIN=go1.26.8`로 돌렸다.
호스트는 다른 에이전트와 함께 쓰는 중이었다. race 실행 직후 부하 평균은 15.60, 12.19, 11.97이었다(CPU 10개).
로그는 모두 `$TMPDIR/v2-p0-3-review2-<이름>.log`에 있다. 이 기록에는 이름만 적는다.

요약: 정해진 명령은 모두 통과했다. `make test-ci-short`는 지시대로 돌리지 않았다.

---

## 1. 명령 결과

| 명령 | 결과 | 세부 | 로그 |
| --- | --- | --- | --- |
| `git rebase main` | 성공 | 커밋 24개, 충돌 없음. 기준 `2858a5b` → `b29b71f` | 없음 |
| `go build ./...` | EXIT 0 | 10초 | `build` |
| `go vet ./...` | EXIT 0 | 캐시 적중 | `vet` |
| `GOTOOLCHAIN=go1.26.8 make lint` | EXIT 0 | `0 issues.`, 첫 시도에 잠금 없음 | `lint` |
| `go test -count=1 ./pkg/rpcpool/... ./internal/notifications/... ./pkg/api/... ./internal/api/... ./internal/config/...` | EXIT 0 | ok 11개, 시험 파일 없음 2개, FAIL 0개, 63초 | `pkgtests` |
| `go test -count=1 -v ./pkg/app -run '^(TestSchemaSnapshot\|TestMethodsStayServed\|TestAPIKeyAuthIsWiredFromConfig\|TestSecurityScopesEndToEnd\|TestStartupLogsDoNotLeak.*)$'` | EXIT 0 | 5개 중 5개 PASS, `pkg/app/testdata` 변경 0 | `app` |

- `TestStartupLogsDoNotLeak`의 실제 이름은 `TestStartupLogsDoNotLeakEndpointSecrets`다(`pkg/app/redact_log_test.go:15`).
- 패키지 시험 시간은 `internal/notifications` 60.1초, `internal/api/websocket` 9.3초, `pkg/api/graphql` 5.4초다. 나머지는 5초 미만이다.

---

## 2. 동시성 반복

새 시험만 `-run`으로 골랐다. 패키지 전체는 반복하지 않았다.

| 대상 | `-run` | GOMAXPROCS | 결과 | 시간 | 로그 |
| --- | --- | --- | --- | --- | --- |
| `pkg/rpcpool` | `TestPrimaryUserinfoSendsBasicAuth`, `TestFallbackUsesItsOwnCredentials`, `TestFallbackWithoutUserinfoGetsNoAuthorization`, `TestUserinfoStaysOutOfErrorsAndLogs` | 1 | ok, `-race -count=200` | 2.1초 | `race-rpcpool-p1` |
| `pkg/rpcpool` | 같음 | 기본 | ok | 2.1초 | `race-rpcpool-def` |
| `internal/notifications` | `TestSendMailTimesOutOnSilentServer` | 1 | ok, `-race -count=200` | 82.9초 | `race-smtp-p1` |
| `internal/notifications` | 같음 | 기본 | ok | 82.7초 | `race-smtp-def` |

- 구현자는 수정 전 이 SMTP 시험이 200회 중 45회 실패했다고 적었다. 이번에는 두 실행 모두 실패 0회다.

---

## 3. B1 RED 재현

`pkg/rpcpool/pool.go` 하나만 다른 판으로 바꾸고 새 시험 세 개를 돌렸다. 그 뒤 `git checkout`으로 복원하고 다시 돌렸다. 작업 트리는 깨끗했다.

| `pool.go` | `TestPrimaryUserinfoSendsBasicAuth` | `TestFallbackUsesItsOwnCredentials` | `TestFallbackWithoutUserinfoGetsNoAuthorization` | 로그 |
| --- | --- | --- | --- | --- |
| 수정 직전 `fa8be0f^` | FAIL, actual `""` | FAIL, 두 노드 모두 `""` | PASS | `red-prefix` |
| main `b29b71f` | PASS | FAIL, fallback이 `alice:primary-pass`를 받음 | FAIL, `Should be empty` | `red-main` |
| HEAD | PASS | PASS | PASS | `green-b1` |

- 수정 직전 결과가 첫 검토의 B1이다. 노드가 받은 Basic 헤더가 비어 있었다.
- main 결과는 primary 자격증명이 fallback으로 가던 기존 문제다. 로그의 Basic 값은 시험용 가짜 값이고, 디코드해 확인했다.

---

## 4. 임시 시험

검토 중 의심한 동작을 임시 시험으로 확인했다. 시험 파일은 저장소에 남기지 않았다. 매번 옮기거나 지운 뒤 `git status`가 깨끗한지 봤다.
모든 자격증명은 `alice:fake-pa` 같은 가짜 값이다.

### rpcpool (`probe-rpcpool`)

`-race -count=1`로 돌렸다. 네 시험 모두 PASS다.

| 시험 | 확인한 것 | 결과 |
| --- | --- | --- |
| 선 위의 URL | `Config.Transport`로 받은 요청 URL에 `User`가 없고 비밀번호 문자열이 없다. 사용 뒤 `ep.url`의 userinfo와 경로·질의가 그대로다 | PASS |
| 호출자 `Authorization` | primary(userinfo 있음)는 Basic으로 덮였다. fallback(userinfo 없음)은 `Bearer caller-tok`를 그대로 받았다 | 기록 (n2) |
| 쿨다운과 동시성 | primary 503에서 32건, 쿨다운 뒤 primary 복구에서 32건을 동시에 보냈다. 각 노드는 자기 자격증명만 받았다 | PASS |
| 묶음 읽기와 배치 거절 | `CoalesceReads`, fallback이 배치에 `-32600`. fallback은 배치 1건 뒤 개별 16건을 모두 자기 자격증명으로 받았다 | PASS |

### CORS와 키 인증 (`probe-cors`)

구성 넷(키 인증+목록 출처, 키 인증+`*`, 식별 모드+목록 출처, 키 인증+CORS 꺼짐)에 경로 여섯, 요청 일곱을 보냈다. 168건이다.

- CORS가 켜져 있으면 OPTIONS 72건 중 72건이 200, 본문 0바이트다. 모르는 키를 실어도 같다.
- 모르는 키를 실은 POST와 GET은 키 인증 모드의 허용 경로(`/health`)를 빼고 모두 401이다.
- `Access-Control-Allow-Credentials`는 168건 모두 비어 있다.
- CORS가 꺼져 있으면 OPTIONS는 `/health`(405)를 빼고 401이다.

### SSRF (`probe-notif`, `probe-dial`)

- `blockedIP`에 주소 50개를 넣었다. 결과는 `review-2.md` 3장의 표와 같다. 막히지 않은 것은 `8.8.8.8`, `::ffff:8.8.8.8`, `2606:4700:4700::1111`, `192.88.99.1`, `2001:2::1`, `3fff::1`, `5f00::1`이다.
- `checkDestination`은 `0x7f.0.0.1`, `127.1`, `0177.0.0.1`, `[fe80::1%25en0.x]`, `localtest.me`를 통과시킨다. `2130706433`은 거절한다.
- 같은 이름으로 `newDeliveryClient`가 dial하게 했다. `127.1`, `0x7f.0.0.1`, `[::127.0.0.1]`, `[::ffff:127.0.0.1]`, `[2002:7f00:1::1]`, `[fe80::1%25en0.x]`, `localhost`는 모두 `errBlockedDestination`이었다.
- `0177.0.0.1`은 리졸버가 공인 주소 `177.0.0.1`로 풀었다. dial 검사는 이를 허용했고, 이 시험이 그 주소의 9번 포트로 HTTP GET 한 건을 보냈다(2초 뒤 타임아웃). 내부 주소가 아니다. 의도한 접속은 아니었다.

### SMTP (`probe-notif`)

- 임시 SMTP 서버가 RCPT에 `550`을 답했다. ctx 마감 10초. 오류는 `failed to add recipient ...: 550 ...`이고 `DeadlineExceeded`도 `Canceled`도 아니다. `*textproto.Error` 코드 550이 남았다.
- 서버가 RCPT 뒤 연결을 닫았다. 오류는 `EOF`이고 ctx 오류가 붙지 않았다.
- 응답 없는 서버에 ctx를 100ms 뒤 취소했다. 오류는 `context canceled`를 감쌌고 약 0.1초에 끝났다.

### 노드 URL 마스킹 (`probe-client`)

`internal/client.NewClient`에 userinfo, 경로 키, 질의 토큰을 모두 넣은 엔드포인트를 주었다.

| 경우 | 비밀 문자열 노출 |
| --- | --- |
| 닫힌 포트, fallback도 닫힌 포트 | 없음 |
| 노드가 401 답 | 없음 |
| `ws://` 주 엔드포인트에 fallback | 없음 |
| `ws://` 닫힌 포트 | 없음 |

검사한 문자열은 사용자 이름, 비밀번호, 경로 키, 토큰 값이다. 오류 문자열과 모든 로그 항목의 필드를 합쳐 찾았다.

---

## 5. 확인하지 않은 것

- `make test-ci-short`는 지시대로 돌리지 않았다.
- `make test-postgres`와 `pkg/app` 전체 시험은 돌리지 않았다.
- `/security-review`는 돌리지 않았다. `review-2.md` 9장의 항목을 MR 전에 봐야 한다.
- 실제 SMTP 서버, 실제 RPC 공급자, 외부 webhook에는 접속하지 않았다. 4장의 `177.0.0.1` 한 건은 예외다.
- Linux에서 `::/96` 주소가 실제로 로컬에 닿는지는 이번에도 확인하지 않았다. 지금은 차단 목록에 있으므로 판정에 영향이 없다.
- `betterleaks`는 이 문서 커밋의 staged 파일에만 돌렸다.
