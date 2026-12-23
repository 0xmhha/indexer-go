# P6-17 리뷰: 따라잡기 읽기 제한과 읽기 공유

## 판정

**고친 뒤 머지.** 아래 발견은 첫 구현을 대상으로 한다. F1부터 F4와 F6의 앞 두 항목은 고쳤다. 고친 방법과 확인은 `progress-17.md`에 있다.

읽기 상한과 읽기 공유는 의도대로 동작한다. 재접속이 몰릴 때 HEAD보다 읽기가 훨씬 적고 빨리 끝난다.

## 발견

### F1 (높음): live 전환에서 연결이 끊기고 `resumeFrom`이 받지 못한 이벤트를 건너뛴다

- 위치: `pkg/stream/resume.go`의 `catchUp`(`!batch.more`이면 `goLive`)과 `goLive`의 `SlowError{ResumeFrom: s.next}` 분기.
- HEAD는 빈 읽기가 나올 때까지 다시 읽었다. 따라잡는 동안 커밋된 이벤트도 큐 여유를 기다리며 아웃박스에서 전달했다.
- 지금은 덜 찬 읽기 뒤에 pending을 한 번에 큐로 옮긴다. 큐의 저장 프레임과 pending의 합이 버퍼를 넘으면 연결이 끊긴다.
- 그때 `resumeFrom`은 큐에 있던 프레임 다음 번호다. `fail`은 큐를 버린다. `resumeFrom`부터 다시 구독하면 큐에 있던 이벤트를 받지 못한다.
- 재현: 버퍼 8, 저장 이벤트 3개, 읽는 동안 8개를 커밋하고 발행, 클라이언트는 100ms 뒤에 읽는다. HEAD는 1..11을 모두 전달한다. 변경 후는 아무것도 받기 전에 `subscriber too slow; resume from sequence 9`가 난다.
- `resumeFrom` 계산 자체는 HEAD에도 있다. HEAD에서는 그 분기에 거의 닿지 않았다. progress-17의 "전부터 있던 동작"이라는 서술은 고쳐야 한다.
- 제안: pending이 큐에 다 들어가지 않으면 끊지 않는다. pending을 버리고 아웃박스를 다시 읽는다. 끊어야 한다면 `resumeFrom`은 큐에 남은 첫 sequence로 한다.

### F2 (높음): 이벤트가 정리되지 않았는데 `SEQUENCE_TOO_OLD`가 난다

- 위치: `pkg/stream/resume.go`의 `goLive`(`s.overflowed`이면 `false`)와 `catchUp`의 `behind && len(batch.entries) == 0`.
- `behind`는 "`pos` 뒤에 이벤트가 있다"는 뜻으로 쓰인다. overflow는 그 근거가 아니다. 버려진 프레임이 모두 이미 읽은 범위일 수 있다. relay가 커밋보다 늦을 때 그렇다.
- 재현: 버퍼 8, 저장 이벤트 100개, sequence 90에서 재개, 읽는 동안 90..100을 발행한다. 90..100을 받은 뒤 `events from sequence 101 are no longer kept (oldest kept: 0)`가 난다. HEAD는 통과한다.
- 모델 테스트에서 정리를 하지 않은 라운드에도 났다(버퍼 8과 64, 45초에 36건).
- 기본 버퍼 16384에서는 relay가 그만큼 뒤처져야 한다. 버퍼를 작게 설정하면 쉽게 난다.
- 영향: 클라이언트가 불필요하게 snapshot부터 다시 시작한다.
- 제안: 버린 프레임의 가장 큰 sequence를 기록한다. 그 값이 `pos`보다 클 때만 `behind`로 본다.

### F3 (중간): overflow 경로와 서버 배선에 테스트가 없다

아래 줄을 지워도 관련 테스트가 통과한다.

| 지운 것 | 위치 |
| --- | --- |
| `goLive`의 `overflowed` 검사 | `pkg/stream/resume.go` |
| `deliver`의 `overflowed = true` | `pkg/stream/resume.go` |
| `catchUp`의 `overflowed = false` | `pkg/stream/resume.go` |
| `deliver`의 `s.failed` 검사 | `pkg/stream/resume.go` |
| `lastSeqOf`의 읽기 자리 점유 | `pkg/stream/catchup.go` |
| `NewClientConnectionLimit` 배선 | `pkg/api/server.go` |
| `SetInitTimeout`, `SetCatchUpReads` 호출 | `pkg/api/chain_api.go` |
| `MaxSubscriptionConnectionsPerClient` 전달 | `pkg/app/app_api.go` |

- `overflowed`는 HEAD의 누락 결함을 막는 역할이다. 같은 모델 테스트가 HEAD에서는 누락을 13건 냈고 변경 후에는 0건이었다. 이 수정은 테스트로 고정해야 한다.
- 설정 세 개는 `api.Server`를 거치는 테스트가 하나씩 필요하다.
- `endedMessage`의 `Tag` 비교를 지워도 통과한다. 엔진의 `Take`가 같은 경우를 먼저 거르므로 우선순위는 낮다.

### F4 (낮음): 동기 검사가 읽기 고루틴을 오래 막을 수 있다

- 위치: `pkg/stream/resume.go`의 `checkKept`, `pkg/api/graphql/subscription.go`의 `handleSubscribe`.
- 검사 한 번은 읽기를 두 번, `LastOutboxSeq`를 한 번 할 수 있다. 각각 최대 10초를 기다린다. `LastOutboxSeq`의 실행 시간에는 시한이 없다.
- 그동안 그 연결의 `complete`, `ping`, pong이 처리되지 않는다. keep-alive는 기본으로 켜져 있고 pong 대기는 60초다. 한 연결이 재개 구독을 여러 개 연달아 보내고 서버가 바쁘면 연결이 닫힐 수 있다. 코드로만 판단했고 재현하지 않았다.
- `subscription_init_timeout`을 켠 경우, `connection_init`보다 먼저 보낸 재개 구독이 오래 걸리면 뒤의 `connection_init`이 처리되기 전에 4408이 날 수 있다.

### F5 (낮음): 읽기 자리의 몫은 클라이언트별로 나누지 않는다

- 읽기 차례는 FIFO이고 모든 클라이언트가 함께 쓴다. 문서에 `max_subscriptions_per_connection`과 함께 쓰라고 적었다.
- 공유한 읽기가 오류를 내면 함께 기다린 연결이 모두 실패한다. HEAD에서는 각자 읽었다.

### F6 (참고): 기존 동작

- `complete` 뒤에 같은 id로 다시 구독하면 큐에 남은 이전 프레임이 새 구독으로 나갈 수 있다(`Conn.Take`). 코드로만 확인했다.
- 여러 구독이 있는 연결의 `SLOW_SUBSCRIBER`도 `resumeFrom`이 일부 구독의 이벤트를 건너뛸 수 있다. 모델 테스트에서 HEAD와 변경 후 모두 나왔다. 이 변경의 범위는 아니다. 별도 항목으로 남긴다.
- 문서에 reverse proxy 뒤에서는 `api.trusted_proxies`를 설정해야 한다는 말을 더하면 좋다. 설정하지 않으면 모든 클라이언트가 주소 하나로 센다.

## 기본값에서 기존 클라이언트가 보는 변화

| 변화 | 문서 |
| --- | --- |
| 따라잡는 중 정리를 만나면 연결 close 1001 대신 그 id에 `SEQUENCE_TOO_OLD`, 연결 유지 | API.md에 있다. 이전 동작과 달라졌다는 말은 없다 |
| 읽기를 10초 넘게 기다리면 `RETRY_LATER`. 동시 읽기 상한 2는 기본으로 켜진다 | API.md, CONFIG.md에 있다 |
| 저장 프레임이 먼저 나가고 `error`가 뒤에 나간다 | API.md에 있다 |
| F1의 `SLOW_SUBSCRIBER` | 없다 |

클라이언트별 연결 상한과 init 시한은 기본으로 꺼져 있다.

## 확인해서 문제를 찾지 못한 것

- 읽기 합류: 읽기를 시작하기 전에만 합류한다. map에서 지우는 일과 합류가 같은 lock 아래에 있다. 등록이 첫 읽기보다 앞선다.
- 대기자 하나의 취소나 시한은 다른 대기자에게 영향이 없다. 마지막 대기자가 떠나면 읽기가 취소된다. 공유 결과를 고치는 곳은 없다.
- 세마포어는 모든 경로에서 반납된다. 엔진 lock을 잡고 기다리는 곳은 없다. 상한 1에서도 진행한다.
- `Take`의 `space` close: 조건 확인과 채널 생성이 같은 lock 아래에 있어 신호를 잃지 않는다. busy loop는 없다.
- 연결 상한: 주소는 `ClientIP` middleware 값을 쓴다. 업그레이드 실패와 연결 종료에서 반납한다. 모든 체인이 `ConnectionLimit` 하나를 나눠 쓴다.
- init 시한: `connection_init`을 받으면 멈춘다. timer는 고루틴을 띄우기 전에 설정한다.
- 설정: 음수는 거절한다. 읽기 상한 0은 2다. 읽기 상한은 엔진(체인)마다다.

## 실행한 것

| 실행 | 결과 |
| --- | --- |
| 모델 테스트(임시, seed 고정, 난수 pacing, 60초와 45초). 정리, `complete`, 재접속, 느린 클라이언트, 엔진 종료 포함 | 누락, 중복, 순서 뒤바뀜, 정지 0건. F2 재현 |
| 같은 모델을 HEAD에 맞춰 실행(45초) | 누락 13건, 잘못된 동기 `SEQUENCE_TOO_OLD` 61건. 변경 후에는 둘 다 0건 |
| F1, F2 재현 테스트 | 변경 후 실패, HEAD 통과 |
| mutation 24개 | 위 F3 |
| `gofmt -l`, `git diff --check` | 통과 |
| 새 테스트 `-race -count=200`, GOMAXPROCS 1과 기본 (500 재개 테스트 제외) | `pkg/stream`, `pkg/api/graphql` 통과, goleak 포함 |
| 500 재개 테스트 `-race -count=10`, GOMAXPROCS 1과 8 | 통과 |
| `TestResumeWhileEventsArrive` `-race -count=60`, GOMAXPROCS 1 | 변경 후와 HEAD 모두 통과 |

500 클라이언트 재접속 비교. 놓친 이벤트 약 3,000개, 쿼리 5ms와 연결 3개를 흉내 낸 메모리 아웃박스를 썼다.

| 버퍼, 초당 이벤트 | 읽기 수 (HEAD → 변경) | 가장 늦은 완료 (HEAD → 변경) | `SLOW_SUBSCRIBER` |
| --- | --- | --- | --- |
| 16384, 1000 | 11990 → 123 | 21.9s → 2.2s | 둘 다 0 |
| 16384, 5000 | 27617 → 151 | 50.9s → 2.2s | 둘 다 0 |
| 2048, 1000 | 11976 → 102 | 21.8s → 2.1s | 둘 다 0 |
| 512, 1000 | 11994 → 134 | 21.1s → 2.2s | 둘 다 0 |
| 2048, 1000, 클라이언트가 3초 멈춤 | 11989 → 122 | HEAD 22.0s | HEAD 0, 변경 500 |
| 2048, 5000, 3초 멈춤 | 27614 → 391 | 51.1s → 4.5s | 둘 다 0 |
| 16384, 5000, 3초 멈춤 | 27619 → 136 | 51.2s → 3.8s | 둘 다 0 |

바로 읽는 클라이언트에서는 `SLOW_SUBSCRIBER`가 늘지 않았다. 멈추는 클라이언트의 결과는 조건에 민감하다. HEAD는 따라잡기가 길어 멈춘 시점에도 아웃박스에서 읽고 있었다. 변경 후는 이미 live였을 수 있다.

## 확인하지 않은 것

- 500 재개 테스트의 200회 반복. 기존 테스트까지 함께 고른 첫 실행은 다른 작업이 도는 환경에서 20분 시한을 넘겼다. 그 실행에서 `TestResumeWhileEventsArrive`가 한 번 실패했다. 오류 문구는 남기지 못했다. 단독 60회에서는 다시 나지 않았다.
- PostgreSQL에서의 실행. 실제 풀에서 500개 재개.
- `pkg/app` 전체, 전체 test suite, `make lint`, `make check-ast`, `check_docs.py`.
- F4, F5의 재현과 측정.
- 종료 중 저장소를 닫은 뒤에도 남은 읽기 고루틴이 도는 경우.

## 재검토

### 판정

**R1을 고친 뒤 머지.** R1과 아래 변이의 테스트는 그 뒤에 반영했다(`progress-17.md`). F1과 F2는 고쳐졌다. 모델 테스트에서 다시 나오지 않았다.

### R1 (중간): 오류 프레임이 큐에 있는 `SEQUENCE_TOO_OLD` 구독을 `resumeFrom`이 건너뛴다

- 위치: `pkg/stream/resume.go`의 `failSubscription`. `TooOldError`면 `s.next = 0`으로 둔다.
- 그 오류 프레임을 writer가 가져가기 전에 연결이 넘치면 큐가 버려진다. `lowestUndelivered`는 이 구독을 세지 않는다.
- 클라이언트는 오류를 받지 못한다. 모든 구독을 `resumeFrom`부터 다시 구독하면, 그 구독은 아직 보관 중인 이벤트를 건너뛴다. snapshot이 필요하다는 것도 알 수 없다.
- 재현: 20개 가운데 5까지 정리하고 2에서 재개한다. 오류 프레임이 큐에 있는 동안 다른 구독을 넘치게 한다. `resumeFrom`이 21로 나온다. 6..20은 보관 중이다.
- 제안: `s.next = 0`과 그 분기를 지운다. 구독의 위치가 남으면 다시 구독할 때 `SEQUENCE_TOO_OLD`를 다시 받는다. 지운 상태에서 `pkg/stream`, `pkg/api/graphql` 테스트와 모델 테스트가 통과했다. 대신 같은 `resumeFrom`을 쓰는 다른 구독도 snapshot부터 시작할 수 있다.

### 확인해서 문제를 찾지 못한 것

- 누락, 중복, 순서 뒤바뀜, 정지, 잘못된 `SEQUENCE_TOO_OLD`, 빠진 `SEQUENCE_TOO_OLD`: 별도로 만든 모델에서 0건이다.
- lock 순서: graphql 연결 lock, `pubMu`, `Engine.mu`, `Conn.mu` 순서만 있다. 엔진에서 graphql lock을 잡는 경로는 없다. `endedMessage`는 `Take` 뒤에 lock 없이 호출된다.
- goroutine: 통과한 실행에서 goleak에 걸린 것이 없다.
- 아무것도 고르지 않는 필터, 드문 필터, 버퍼 1과 2: 모두 진행하고 끝난다.

### mutation

`resume.go`, `engine.go`를 한 줄씩 바꿔 `pkg/stream`, `pkg/api/graphql`을 돌렸다. 의미가 있는데 살아남은 것은 다음과 같다.

| 바꾼 것 | 놓치는 것 |
| --- | --- |
| `s.next = 0` 삭제 | R1 |
| `dropped >= s.next`를 `>`로 | 버린 이벤트가 바로 다음 번호 하나인 경우의 누락 |
| `behind = false` 삭제 | 256개로 꽉 찬 읽기 뒤의 잘못된 `SEQUENCE_TOO_OLD` |
| `goLive`의 빈자리 계산에서 `len(c.queue)` 삭제, 상한을 `Buffer`로 | 다른 구독이 채운 큐에서의 F1 |
| `len(rest) > 0` 삭제 | 큐가 찬 상태의 빈 보관분 |
| `lowestUndelivered`에서 `s.failed` 삭제 | `RETRY_LATER` 프레임이 큐에 있을 때의 `resumeFrom` |
| `backfill`의 `ctx.Done` 삭제 | `complete` 뒤 goroutine이 다음 `Take`까지 남는다 |

`deliver`에서 pending 전체의 최대값을 구하는 반복문을 지워도 통과한다. 발행은 sequence 순서라 넘친 이벤트의 번호가 보관분보다 항상 크다. sequence가 없는 이벤트가 넘칠 때만 차이가 난다.

### 실행

- 모델 테스트(임시, seed 1000부터와 50000부터, 약 7분). 연결마다 필터가 다른 구독 1~5개, 버퍼 1~8192, 늦는 relay, 정리, `complete`와 id 재사용, 느리거나 멈추는 클라이언트, 엔진 종료. `-race` 90초 실행은 R1의 줄을 지운 상태였다.
- 확인하지 않은 것: `RETRY_LATER`는 모델에서 거의 나오지 않았다. sequence가 없는 이벤트, replay, PostgreSQL, WebSocket을 거치는 모델은 다루지 않았다.
