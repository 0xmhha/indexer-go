# 진행 36: 알림 stream의 `?api_key=` 경고

## 설계

- query의 key를 읽는 곳은 `middleware.requestAPIKey` 하나다. `APIKeyAuth`, `APIKeyIdentify`, `TicketAuth`의 중복 검사가 이 함수를 쓴다.
- `middleware.WarnQueryKey`를 API key middleware 뒤에 둔다. stream upgrade 요청을 query의 key로 인증했을 때 key 라벨마다 한 번 `Warn`을 남긴다. 요청 처리는 바뀌지 않는다.
- 경고한 라벨 집합은 middleware 인스턴스가 가진다. 인증에 성공한 라벨만 들어가므로 설정한 라벨 수를 넘지 않는다. 멀티체인의 모든 체인이 한 집합을 쓴다.
- 대상 판정은 티켓과 같은 `Server.isStreamUpgrade`다.

## 판단한 것

- `X-API-Key` 헤더와 query가 함께 있으면 헤더의 key로 인증하므로 경고하지 않는다.
- `notify_write`가 없어 403이 되는 요청도 key는 받아들였으므로 경고한다.
- upgrade가 아닌 GET은 stream을 열 수 없으므로 경고하지 않는다.
- 다음 릴리스에서 헤더 key와 query `api_key`를 함께 보낸 요청을 거절할지는 정하지 않았다.

## query의 key를 받는 다른 경로

바꾸지 않았다. key를 설정한 서버는 모든 경로에서 `?api_key=`를 받는다(`/graphql`, `/graphql/ws`, `/rpc`, `/api`, `/v1/*`, `/subscribers`, `/chains/{id}/*`). `enable_api_key_auth: true`에서 `/health`, `/version`, `/metrics`는 key를 보지 않는다. `POST /v1/auth/ws-ticket`은 원래 query의 key를 받지 않는다.

## 로그 확인

자식 프로세스에서 서버를 띄우고 전체 출력(zap debug, chi recoverer, 표준 `log`)을 검사했다. 유효한 key, 권한 없는 key, 모르는 key, Origin 거절, upgrade가 아닌 요청, handler panic에서 key와 `api_key=`가 나오지 않았다. 접속 로그와 오류 로그는 경로만 쓰므로 가릴 것이 없었다.

panic은 안쪽의 chi `Recoverer`가 먼저 잡아 stderr에 panic 값과 stack을 쓴다. 구조화 로그의 `panic recovered`는 남지 않는다. 기존 동작이며 바꾸지 않았다.

## RED

구현 전 `go test ./pkg/api -run TestStreamQueryKey` 결과다.

- `TestStreamQueryKeyIsAcceptedAndWarnedOncePerLabel`: `"[]" should have 2 item(s), but has 0`
- `TestStreamQueryKeyWarningIsOfTheServer`: `"[]" should have 1 item(s), but has 0`
- `TestStreamQueryKeyIsInNoOutput`: 출력에 `API key in the query`가 없다. key가 없어야 한다는 검사는 구현 전에도 통과했다.

## 검사

- `gofmt -l`, `go build ./...`, `go vet ./...`: 통과
- `go test -race -count=1 ./internal/api/middleware ./pkg/api`: 통과
- `TestWarnQueryKeyOnceUnderConcurrency`: `-race -count=200`, `GOMAXPROCS=1`과 기본값 모두 통과
- `go test ./pkg/chains`, `go test ./pkg/app -run 'APIKey|Notification|Scope|Snapshot|Stream|Ticket'`: 통과
- `make lint` 0 issues, `make check-ast` 0 new violations, `check_docs.py` 0 errors, `git diff --check` 통과
- 전체 `go test ./...`, PostgreSQL, examples는 돌리지 않았다

## 확인하지 못한 것

- 앞단 proxy의 접속 로그는 서버 밖이라 확인하지 않았다.
- 실제 브라우저 클라이언트로는 확인하지 않았다.
