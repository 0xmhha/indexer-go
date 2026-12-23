# P6-17 따라잡기 제한과 singleflight 진행 기록

브랜치 `feat/subscription-catch-up-limits`.

## 1. 설계

### 1.1 읽기 제한

- 엔진은 `ReadOutbox`를 동시에 `api.subscription_max_catch_up_reads`개(기본 2)까지만 실행한다. PostgreSQL 풀 4개 중 1개는 API 예약이고 색인도 1개 이상 쓴다. Pebble에도 같은 제한을 적용한다.
- 제한 대상은 읽기 한 번이다. 따라잡기 전체가 아니다. 따라잡기는 클라이언트가 느리게 읽으면 오래 기다린다. 그동안 자리를 잡으면 느린 클라이언트가 다른 클라이언트를 막는다.
- `LastOutboxSeq`도 같은 세마포어 안에서 호출한다. 최신 위치에서 재개하는 구독이 한꺼번에 오면 이 호출도 그만큼 몰린다.
- 상한은 체인(엔진)마다다.

### 1.2 읽기 합치기

- 읽기 위치를 256 sequence 단위로 맞춘다(`after = pos - pos%256`). 같은 단위의 요청은 읽기 하나를 나눠 받는다.
- 합류는 그 읽기가 `ReadOutbox`를 시작하기 전까지만 허용한다. 시작한 뒤에 온 요청은 다음 읽기를 함께 기다린다. 따라서 받은 결과는 항상 요청보다 새롭다.
- 읽기 context는 호출자의 취소와 분리한다. 마지막 대기자가 떠나면 취소한다.
- 읽은 결과는 나눠 쓰며 아무도 고치지 않는다. 이벤트는 구독마다 따로 decode한다. 끝난 읽기는 보관하지 않는다.
- 덜 찬 읽기(256개 미만)는 그 뒤에 이벤트가 없었다는 뜻이다. 이때는 한 번 더 읽지 않는다.
- live 전환은 빈자리로 정한다. 보관한 live 이벤트와 큐의 합이 따라잡기 상한(버퍼의 절반 + 1) 안일 때만 바꾼다. 넘으면 보관분을 클라이언트 속도에 맞춰 넣는다. 읽기 자리는 잡지 않는다. 그동안 온 이벤트는 다시 보관하고 같은 조건을 본다. 버퍼 전체가 아니라 절반을 기준으로 삼은 이유는 전환 직후에도 live 이벤트가 들어갈 자리를 남기기 위해서다.
- 보관분이 넘쳐 버린 가장 큰 sequence를 적는다(`dropped`). 읽은 위치가 그 값을 지나지 못했으면 다시 읽는다. 이미 읽은 이벤트가 버려진 것은 누락이 아니다.

### 1.3 종료와 실패

- 구독마다 자기 cancel을 갖는다. `complete`, 연결 실패, 서버 종료가 따라잡기를 끝낸다.
- 읽기를 10초(차례 포함) 넘게 기다리면 그 구독만 `RETRY_LATER`로 끝낸다. `retryAfterMs`는 5000이다.
- 따라잡는 중에 정리(prune)를 만나면 그 구독만 `SEQUENCE_TOO_OLD`로 끝낸다. 전에는 연결 전체가 닫혔다(close 1001).
- 실패는 `Frame.Err`로 큐에 넣는다. 그 구독의 프레임이 먼저 나가고 오류가 뒤에 나간다.
- 읽은 위치보다 뒤의 이벤트가 있다고 확인됐는데 새로 읽어도 아무것도 없으면 정리(prune)된 것이다. `SEQUENCE_TOO_OLD`로 끝낸다. 반복해서 읽지 않는다.
- 읽기 자체의 오류는 전처럼 연결을 실패시킨다.
- 큐의 빈자리를 기다리는 고루틴은 `Take`가 모두 깨운다. 전에는 신호 하나를 한 고루틴만 받았다. 그 고루틴이 `complete`로 끝나면 다른 따라잡기가 멈출 수 있었다.
- outbox 검사도 따라잡기 고루틴에서 한다. `SubscribeFrom`은 등록만 하고 돌아온다. 연결의 읽기 고루틴은 ping, `complete`, 다른 메시지를 계속 처리한다. 검사 실패는 `Frame.Err`로 온다. 메시지 내용은 같다.
- `SlowError.ResumeFrom`은 연결이 버리는 것 가운데 가장 작은 sequence다. 큐의 프레임, 아직 따라잡는 구독의 위치, 넘친 이벤트를 모두 본다. writer가 이미 가져간 프레임은 오류보다 먼저 전송되므로 세지 않는다. 전송이 실패하면 오류도 가지 않는다.
- graphql은 연결 lock을 잡은 채 엔진에 구독을 등록한다. 등록 전의 구독이 `SLOW_SUBSCRIBER`의 id 목록에 섞이지 않는다.
- 큐의 프레임은 자기 구독을 기억한다. `complete` 뒤에 같은 id를 다시 써도 이전 프레임이 섞이지 않는다. P6-16의 batch에도 같은 방식을 쓸 수 있다.

### 1.4 연결 상한과 시한

| 설정 | 환경 변수 | 기본값 | 넘었을 때 |
| --- | --- | --- | --- |
| `api.subscription_max_catch_up_reads` | `INDEXER_API_SUBSCRIPTION_MAX_CATCH_UP_READS` | 2 (0도 2) | 대기 |
| `api.max_subscription_connections_per_client` | `INDEXER_API_MAX_SUBSCRIPTION_CONNECTIONS_PER_CLIENT` | 0 (제한 없음) | HTTP 429 |
| `api.subscription_init_timeout` | `INDEXER_API_SUBSCRIPTION_INIT_TIMEOUT` | 0 (제한 없음) | close 4408 |

클라이언트 주소는 `ClientIP` middleware가 context에 넣은 값이다. 없으면 연결 상대의 host다. 체인 전체를 합쳐 센다.

## 2. 계획과 다른 점

- 계획의 "동시 `catchUp` 수 제한"은 읽기 수 제한으로 바꿨다. 이유는 1.1이다.
- 계획의 링 캐시는 두지 않았다. 차례를 기다리는 읽기에 요청이 모이므로 캐시의 수명과 크기를 정할 필요가 없다.
- 작업 지시의 "오래된 읽기 결과를 만나면 자기 읽기를 한 번 더 한다"는 1.2의 합류 규칙으로 바꿨다. 실행 중인 읽기에는 합류하지 않으므로 오래된 결과를 받는 경로가 없다. 단점은 실행 중인 읽기가 있을 때 같은 위치의 읽기가 한 번 더 생길 수 있다는 것이다. 다만 `from`이 그 읽기 뒤에 커밋된 경우는 `LastOutboxSeq`를 본 뒤 한 번 더 읽는다.
- `RETRY_LATER`와 `SEQUENCE_TOO_OLD`는 모두 `Frame.Err`로 온다. 전에는 `SubscribeFrom`이 바로 돌려줬다.

## 3. RED

`TestManyResumesReadTheOutboxWithinTheLimit`를 기존 API만 써서 먼저 작성했다.

```
catchup_test.go:119:
    Error:      "444" is not less than or equal to "2"
    Messages:   concurrent ReadOutbox calls
```

첫 구현의 다른 테스트는 구현 뒤에 작성했다. RED를 따로 확인하지 않았다.

리뷰(`review-17.md`)를 반영할 때는 테스트를 먼저 작성했다(`golive_test.go`).

| 대상 | 수정 전 실패 |
| --- | --- |
| F1 늦게 읽는 클라이언트 | `subscriber too slow; resume from sequence 9` |
| F1b 따라잡는 구독 | `resumeFrom` 기대 3, 실제 11 |
| F1b 뒤에 들어간 오래된 프레임 | 기대 10, 실제 11 |
| F2 늦은 relay | `events from sequence 101 are no longer kept (oldest kept: 0)` |
| 동기 검사 | `SubscribeFrom did not return` |
| id 재사용 | 새 구독이 이전 프레임을 받음 |

F3의 테스트는 코드가 맞아서 RED가 없다. 대신 코드를 하나씩 바꿔 실패하는지 확인했다. dropped 검사, dropped 기록, failed 검사, `lastSeqOf`의 자리, 빈자리 조건, server의 client별 상한, chain의 두 setter, app의 client별 상한 전달이 모두 잡힌다. `app_api.go`의 읽기 수와 init 시한 전달 가운데 읽기 수는 app 수준에서 관찰할 방법이 없어 테스트가 없다.

재검토의 R1도 테스트를 먼저 썼다. 오류를 받기 전에 연결이 끊긴 `SEQUENCE_TOO_OLD` 구독의 `resumeFrom`이 기대 2, 실제 21이었다. `failSubscription`이 구독의 위치를 지우지 않게 고쳤다. 다시 구독하면 `SEQUENCE_TOO_OLD`를 다시 받는다. 같은 `resumeFrom`을 쓰는 다른 구독도 그때 snapshot부터 시작할 수 있다.

재검토에서 살아남은 변경 일곱 가지에도 테스트를 더했다(`golive_test.go`).

## 4. 검사

| 검사 | 결과 |
| --- | --- |
| `go build ./...`, `go vet ./...`, `gofmt -l` | 통과 |
| `go test -race` (`pkg/stream`, `pkg/api`, `pkg/api/graphql`, `internal/config`) | 통과 |
| `go test ./pkg/app` (구독, stream, snapshot, golden, multichain, role) | 통과 |
| 새 동시성 테스트 CPU1과 기본, race, 200회 (500개 재개는 10회) | 통과. model 테스트는 첫 200회(기본 GOMAXPROCS)에서 한 번 실패해 고친 뒤 다시 돌렸다 |
| `make lint`, `make check-ast`, `check_docs.py`, `git diff --check` | 0 issues, 새 위반 0, 오류 0, 통과 |

model 테스트의 실패는 테스트 결함이었다. 앞 구독이 넘쳐 이미 끊긴 연결에서 다음 `SubscribeFrom`이 `SlowError`를 돌려준 것을 오류로 셌다.

config golden은 새 설정 세 개만 늘었다. 환경 변수 표의 기대 개수는 70에서 73이 됐다.

첫 구현 때 버퍼가 4인 테스트의 `SLOW_SUBSCRIBER`를 테스트 결함으로 보고 버퍼를 늘렸다. 그 판단은 틀렸다. 리뷰의 F1과 같은 결함이었다. CPU1에서는 `RETRY_LATER` 테스트의 읽기 자리가 먼저 비었다.

`TestResumeWhileEventsArrive`가 부하에서 한 번 실패했다. 수정 전 코드로 다시 돌려 한 번 재현했다. 마지막으로 받은 항목이 오류 프레임이었다. 그때 테스트는 오류 내용을 찍지 않았다. 오류를 찍게 고친 뒤에는 재현하지 못했다. 구독 하나뿐인 테스트라 `RETRY_LATER`보다 F2의 `SEQUENCE_TOO_OLD`일 가능성이 높다. 확정은 아니다.

`TestEngineGapDisconnectsAll`은 기대를 바꿨다. 프레임 1, 2를 가져가지 않은 연결의 `resumeFrom`은 3이 아니라 1이다. 3이면 버려진 1, 2를 놓친다.

`TestResumeAfterDisconnect`가 CI에서 한 번 실패했다. 큐가 16칸인데 따라잡은 직후 이벤트 20건이 한꺼번에 올 수 있었다. 순서를 고정하면 main에서도 같은 오류가 난다. 이 시험과 `TestResumeWhileEventsArrive`의 이벤트 수와 버퍼를 늦게 읽어도 넘치지 않는 값으로 고쳤다.

## 5. 확인하지 않은 것과 남은 것

- `make test-postgres`는 실행하지 않았다. 저장소 코드는 고치지 않았다. 실제 PostgreSQL 풀에서 500개 재개는 측정하지 않았다.
- `pkg/app` 전체와 전체 test suite는 실행하지 않았다.
- 리뷰의 3초 정지 시나리오(버퍼 2,048, 초당 1,000건)는 구독자 500명에서 main보다 나쁘다. main은 0명, 이 브랜치는 500명이 끊긴다. 구독자 1명이면 둘 다 끊기고, 20명이면 main 3명, 이 브랜치 20명이 끊긴다. main은 부하가 크면 빈 읽기를 만나지 못해 live로 바뀌지 않는다. 이 브랜치는 따라잡으면 live가 되고, 그 뒤 3초 동안 쌓이는 3,000건은 버퍼를 넘는다. 정지가 없으면 측정한 조합에서 끊긴 구독자가 없다. 따라잡은 구독이 넘칠 때 outbox 읽기로 되돌리는 방법이 있지만 live 연결의 동작이 바뀌므로 하지 않았다.
- 읽기 하나가 실패하면 그 읽기를 기다린 구독이 모두 실패한다.
