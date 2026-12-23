# P6-19 브라우저 WS 티켓 인증

브라우저는 WebSocket 요청에 헤더를 붙일 수 없다. API key를 일회용 티켓으로 바꾸고 `/v1/subscriptions/stream?ticket=`으로 연결한다.

## 설계

- `middleware.TicketStore`(`internal/api/middleware/ticket.go`)가 티켓을 보관한다. 티켓은 `crypto/rand` 32바이트의 base64url이다. 메모리에는 SHA-256, key 라벨, 스코프, 만료 시각만 둔다.
- 수명은 30초 상수다. 만료 시각과 같은 순간부터 거절한다. 시계와 난수원은 주입할 수 있다.
- 상한은 전체 4,096개, key 라벨당 16개다. 만료된 티켓은 발급할 때 지운다. 백그라운드 goroutine은 없다.
- 사용은 lock 안에서 지우는 것으로 처리한다. 동시에 두 번 쓰면 하나만 성공한다.
- `TicketAuth` middleware는 key middleware보다 먼저 실행한다. stream 경로의 WebSocket upgrade만 처리한다. 성공하면 key와 같은 신원을 context에 넣고, `APIKeyAuth`는 그 표시가 있는 요청만 통과시킨다. 인증 없이 통과하는 경로는 새로 생기지 않는다.
- 경로는 router가 비교하는 값(`EscapedPath`)과 정확히 같아야 한다. 루트 stream과 `/chains/{id}` stream만 해당한다.
- 티켓과 API key를 함께 보내면 400이고 티켓은 남는다. 어느 신원을 쓸지 조용히 고르지 않기 위해서다. 티켓 인자가 있으면 반드시 유효해야 한다.
- `POST /v1/auth/ws-ticket`(`pkg/api/ws_ticket.go`)은 `X-API-Key`나 Bearer의 key만 본다. 서버에 stream endpoint가 있을 때만 등록한다. 멀티체인에서도 루트에만 둔다.
- stream의 JSON 오류 함수는 `middleware.WriteCodedError`로 옮겼다. 응답 형식은 같다.

## 계획과 다른 점

- `connection_init.payload`로는 티켓을 받지 않는다. 알림 stream에는 `connection_init`이 없다. `/graphql/ws`에는 key가 필요한 구독이 없다.
- `?api_key=` 거부는 하지 않았다. 사용자 결정 사항이라 checklist에 남겼다.
- `pkg/api/testdata/route-table.txt`에 stream이 있는 구성마다 `POST /v1/auth/ws-ticket` 한 줄이 늘었다.
- CORS는 바꾸지 않았다. 지금 설정이 `POST`와 `X-API-Key` preflight를 허용한다. 시험으로 확인했다.

## RED

구현 전 `go test ./pkg/api -run TestStreamTicket`의 결과다. 계획은 404를 예상했지만 REST의 `/v1/*`가 받아 405였다.

```
--- FAIL: TestStreamTicketOpensTheStreamOnce/keys_required
    expected: 201
    actual  : 405
    Messages: map[error:method not allowed]
```

## 확인

- `gofmt -l`, `go build ./...`, `go vet ./...`
- `go test -race -count=1 ./pkg/api ./internal/api/middleware`
- `TestTicketConcurrentRedeemSucceedsOnce`: `GOMAXPROCS=1`과 기본값에서 각각 `-race -count=200`
- `go test ./pkg/app -count=1 -run 'Notification|MultiChain|APIKey|Snapshot|Scope|Golden'`
- 실제 `App` 배선 확인: `TestNotificationStream`의 연결 하나를 티켓으로 바꿔 임시로 실행해 통과했다. 그 변경은 되돌렸다.
- `GOTOOLCHAIN=go1.26.8 make lint`, `make check-ast`(새 위반 0건), `python3 -B scripts/check_docs.py`, `git diff --check`

## 확인하지 않은 것

- 실제 브라우저에서의 연결
- PostgreSQL 시험과 전체 `go test ./...`
- 여러 프로세스 뒤에 load balancer를 둔 배포

## 리뷰 반영

`review-19.md`의 낮음 세 건을 고쳤다.

- 문서: 모르는 key를 보낸 발급 요청도 인증 middleware의 본문을 받는다고 적었다.
- 시험: upgrade 헤더를 붙인 POST가 401이고 티켓이 남는지, 저장소가 digest만 두는지 확인한다. 리뷰에서 통과했던 mutation 두 개가 이제 실패한다.
- 주석: `NewTicketStore`에 주입하는 시계와 난수원은 동시 사용에 안전해야 한다고 적었다.
