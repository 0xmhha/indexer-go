# P6-19 브라우저 WS 티켓 인증 검토

## 판정

머지 가능.

티켓이 stream 연결 밖에서 인증에 쓰이는 경우는 시험한 조합에서 나오지 않았다. 1회용, 만료, 상한, 로그 비노출도 설명대로 동작했다. 남은 지적은 모두 낮음이다. 문서 한 곳은 머지 전에 고치기를 권한다.

## 지적

### 낮음 1. 오류 본문 설명이 실제와 다르다

`docs/API.md:166`

문서는 `{"error":"unauthorized",...}` 본문을 `enable_api_key_auth: true`에서 key 없이 보낸 요청에만 적용한다고 쓴다. 실제로는 모르는 key를 헤더로 보낸 발급 요청도 이 본문을 받는다. key 필수 설정을 켜든 끄든 같다. 이때 응답에는 `Cache-Control: no-store`가 없고 `code` 필드도 없다. 본문의 `code`로 분기하는 client는 이 경우를 놓친다. "모르는 key는 인증 middleware의 본문을 받는다"를 더하면 된다.

### 낮음 2. GET 제한을 지키는 시험이 없다

`pkg/api/ws_ticket.go:44`, `pkg/api/ws_ticket_test.go:163`

`r.Method != http.MethodGet` 조건을 지워도 시험이 모두 통과한다. 시험의 POST 요청에는 upgrade 헤더가 없다. upgrade 헤더를 붙인 POST가 401이고 티켓이 남는지 확인하는 항목이 필요하다. 지금 코드는 맞게 동작한다.

### 낮음 3. digest 저장을 지키는 시험이 없다

`internal/api/middleware/ticket.go:101`, `:110`

map key를 SHA-256 대신 티켓 문자열의 앞 32바이트로 바꿔도 시험이 모두 통과한다. 설계가 "메모리에는 digest만 둔다"이므로 저장된 key가 `sha256.Sum256(ticket)`인지 확인하는 단언이 있으면 된다.

### 참고. 동시 사용 안전성 설명의 범위

`internal/api/middleware/ticket.go:36`, `:84`

`TicketStore`는 동시 사용에 안전하다고 쓴다. 난수 읽기는 lock 밖이다. 기본값 `crypto/rand`는 안전하다. 주입한 `io.Reader`는 그 자체가 안전해야 한다. 서버는 nil만 넘기므로 지금은 문제가 없다.

### 참고. 기존 요청과 달라지는 응답

의도한 변경으로 본다. `ticket` 인자가 있는 stream upgrade에만 해당한다.

- key와 `ticket`을 함께 보낸 요청은 전에는 연결됐고 지금은 400이다. 모르는 key와 `ticket`도 401에서 400으로 바뀐다.
- key 없이 `ticket`만 보낸 요청은 전에는 401, 403, 404, 500 중 하나였다. 지금은 401 `invalid or expired ticket`이다.
- `/v1/auth/ws-ticket` 경로가 새로 생겼다. 그래서 POST 아닌 요청이 404 대신 405를 받는 구성이 있다.
- 티켓은 체인 존재 확인보다 먼저 소비된다. 없는 체인으로 연결하면 404이고 그 티켓은 다시 쓸 수 없다.

## 한 일과 결과

### HEAD와 비교

같은 요청 표를 HEAD 사본과 작업 트리의 server router에 보냈다. 설정은 key 필수, 스코프 설정, 단일과 멀티체인, declared, REST, CORS, role(all, api, ingest)의 조합이다. 경로는 trailing slash, 중복 slash, 인코딩한 slash와 dot, 없는 chain id를 포함한다. 요청은 설정마다 method 4종, 질의 7종, 헤더 9종이다. 결과는 양쪽 각각 약 160만 줄이고 status, header, body를 비교했다.

차이는 세 종류였다.

- `/v1/auth/ws-ticket`
- `ticket` 인자가 있는 stream upgrade
- `OPTIONS /api`의 `Allow` 헤더 순서. router의 순회 순서 차이이고 이번 변경과 관계없다.

### 유효한 티켓으로 다른 경로 호출

role `all`의 모든 조합에서 유효한 티켓과 가짜 티켓의 응답을 약 170만 쌍 비교했다. method는 GET, POST, PUT, DELETE, HEAD, OPTIONS, upgrade다.

- stream 밖에서 티켓 때문에 인증이 달라진 응답은 없었다. 표에 잡힌 201과 429의 차이는 key당 상한 16개가 찬 결과다.
- 티켓을 `X-API-Key`나 Bearer로 보내도 key로 취급하지 않았다.
- 모든 호출 뒤에도 처음 티켓으로 stream이 열렸다.
- 티켓 인자 두 개는 401이고, 빈 값과 모르는 값도 401이다. 티켓과 key를 함께 보내면 400이고 티켓은 남는다.

### 1회용, 만료, 상한

- 한 티켓을 32개 연결이 동시에 쓰는 시험을 200회 했다. 매번 하나만 101이었다.
- 한 key로 동시에 200번 발급하면 16번 201, 184번 429였다.
- key 300개로 채우면 남은 티켓은 4,096개에서 멈췄다. 한 key 라벨은 16개를 넘지 못한다. 전체를 채우려면 key가 256개 이상 필요하다.
- 만료 경계는 주입한 시계를 쓰는 기존 시험과 mutation으로 확인했다.

### 스코프, 라벨, 연결 수

`notify_write` 없는 key는 발급에서 403이다. 티켓의 신원은 발급 때의 라벨과 스코프다. 연결 수 상한은 기존 시험에서 라벨 기준으로 429가 됐다.

### 로그

debug 수준의 capture logger로 발급, 연결, 재사용, 만료, 잘못된 upgrade, 거절된 Origin, 잘못된 key, redeem 뒤 panic을 실행했다. 티켓과 key 180개 값은 logger 기록과 시험 출력에 나오지 않았다. panic stack 출력에도 없었다. 요청 로그는 `URL.Path`만 쓴다. 티켓을 담는 metric label은 없다. 발급 handler의 응답에는 `no-store`가 붙는다.

### CORS와 Origin

- 허용한 Origin의 preflight와 응답에는 CORS 헤더가 붙고, 그 밖의 Origin에는 붙지 않는다.
- upgrade는 허용 Origin과 Origin 없는 요청이 101, 그 밖이 403이다. 403이어도 티켓은 소비된다. 문서와 같다.

### mutation

| 바꾼 것 | 결과 |
| --- | --- |
| 사용 뒤 삭제 제거, 조회와 삭제 사이에서 lock 분리 | 실패함 |
| 만료 검사 제거, 경계 포함, 수명 2배, 만료 청소 제거 | 실패함 |
| key당 상한, 전체 상한, 라벨별 수 감소 제거 | 실패함 |
| 스코프를 기본값으로 저장, 발급 스코프 검사 제거 | 실패함 |
| 발급과 사용의 digest 불일치, 고정 난수 | 실패함 |
| 모든 upgrade 허용, decode한 경로 비교, suffix 비교, upgrade 검사 제거, chain id의 slash 허용 | 실패함 |
| 티켓과 key 동시 허용, 티켓 두 개 허용, 인증 건너뛰기 제거 | 실패함 |
| 발급에서 질의 key 허용, `no-store` 제거, 티켓을 로그에 기록 | 실패함 |
| GET 제한 제거 | 통과함 (낮음 2) |
| digest 대신 티켓 앞부분을 map key로 사용 | 통과함 (낮음 3) |

### 그 밖의 검사

- `go test -race -count=1 ./internal/api/middleware ./pkg/api`: 통과
- `TestTicketConcurrentRedeemSucceedsOnce`: `-race -count=200`, 기본 `GOMAXPROCS`와 1에서 통과
- `go vet`(두 패키지), `gofmt -l`, `git diff --check`, `scripts/check_docs.py`: 문제 없음

원본 파일은 고치지 않았다. 실험은 `go test -overlay`와 HEAD 사본에서 했다. 이 문서만 추가했다.

## 확인하지 않은 것

- 실제 브라우저의 연결과 preflight
- 실제 `App` 배선을 통한 조합 시험. role별 배선은 `pkg/app/app_api.go`를 읽어 확인했다.
- `pkg/app` 시험, PostgreSQL 시험, `go build ./...`, `make lint`, `make check-ast`
- 앞단 proxy와 여러 프로세스 배포
- 장시간 부하에서의 메모리 사용량. 상한은 개수로만 확인했다.
