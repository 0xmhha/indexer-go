# P6-14 스트림 기반 수정 진행 기록

기준 main `507cb745`, 브랜치 `fix/stream-limits`.

## 1. 바꾼 것

### 1.1 `Conn.Take`

`Take`는 큐를 `[:0]`으로 자르기 전에 `clear(c.queue)`로 비운다. 가져간 프레임의 payload가 큐의 배열에 남지 않는다.

`Take`가 돌려주는 슬라이스는 새로 만든 복사본이다. 큐의 배열을 공유하지 않는다. 큐를 읽고 쓰는 곳(`push`, `backfill`, `goLive`, `fail`)은 모두 `conn.mu`를 잡고, 그 배열을 밖으로 내보내지 않는다. 따라서 큐를 비워도 호출자가 읽는 프레임은 바뀌지 않는다.

### 1.2 서버 종료 때 direct 모드 연결 닫기

`SubscriptionServer`는 열린 연결을 엔진 모드와 direct 모드 모두 등록한다. `Close`는 엔진을 멈추고(엔진 연결은 엔진이 닫는다), direct 모드 연결에는 종료 신호를 보낸다. direct 모드 연결은 close 1001(`server shutting down`)을 받는다.

`Close`는 고루틴을 기다리지 않는다. 엔진 모드와 같다. 읽지 않는 클라이언트 때문에 쓰기가 막혀 있으면 `disconnectWait`(1초) 안에 끝난다. 평소의 쓰기 상한 `writeWait`(10초)를 기다리지 않는다.

업그레이드와 `Close`가 겹치면 등록이 거절되고 그 연결은 바로 닫힌다. 검사와 등록을 같은 잠금 안에서 한다.

### 1.3 상한

| 설정 | 환경 변수 | 기본값 | 넘었을 때 |
| --- | --- | --- | --- |
| `api.graphql.max_subscription_connections` | `INDEXER_API_GRAPHQL_MAX_SUBSCRIPTION_CONNECTIONS` | 0 (제한 없음) | 업그레이드 전에 HTTP 429 |
| `api.graphql.max_subscriptions_per_connection` | `INDEXER_API_GRAPHQL_MAX_SUBSCRIPTIONS_PER_CONNECTION` | 0 (제한 없음) | 그 id에 `error`, `TOO_MANY_SUBSCRIPTIONS` |

음수는 설정 검증에서 거절한다.

## 2. 선택과 이유

- **연결 상한은 서버 전체 하나다.** `Server`가 `ConnectionLimit` 하나를 만들어 루트와 체인별 `SubscriptionServer`에 함께 준다. 객체 하나를 넘기면 되므로 체인별로 셀 이유가 없다. 체인 수에 따라 총량이 늘지 않는다.
- **거절은 업그레이드 전 HTTP 429다.** `/v1/subscriptions/stream`이 키의 연결 수를 넘긴 요청을 거절하는 방식과 같게 했다. 본문은 `{"code":"SUBSCRIPTION_REFUSED","error":"too many connections"}`다. 거절에 업그레이드 비용이 들지 않는다.
  - 단점: 브라우저의 WebSocket API는 상태 코드를 알려 주지 않아 1006으로만 보인다. `graphql-ws`(graphql-transport-ws) 클라이언트는 1006을 재시도 대상으로 다루는 것으로 알고 있으나, 클라이언트 소스로 확인하지 않았다. 설계서의 `1008`은 쓰지 않았다. 같은 지식으로는 1008을 받으면 그 클라이언트가 재연결을 멈춘다.
  - 업그레이드 뒤 close 1013은 이유를 전달할 수 있지만 두 엔드포인트의 동작이 달라진다.
- **자리는 업그레이드 전에 잡는다.** 업그레이드가 실패하거나 처리기가 panic하면 `defer`가 돌려준다. 그 뒤로는 `readPump`가 끝날 때 돌려준다.
- **설정 키는 `api.graphql` 아래에 둔다.** GraphQL 상한이 모여 있는 자리다.
- **반복 id는 상한으로 세지 않는다.** 엔진 모드는 지금처럼 "already exists" 오류를 낸다. direct 모드는 지금처럼 새 구독이 이전 구독을 대체한다.
- **direct 모드의 대체된 event loop를 멈춘다.** 버스는 같은 id의 구독을 덮어쓰지만 이전 고루틴은 연결이 끝날 때까지 남았다. 상한이 있어도 같은 id를 반복하면 고루틴이 늘 수 있어서 함께 고쳤다.
- **메트릭은 더하지 않았다.** 구독 서버의 메트릭을 둘 자리가 없다. 연결 거절은 경고 로그로 남는다.

## 3. 기본 설정에서 달라지는 동작

상한은 꺼져 있어 거절되는 요청은 없다.

- 서버를 멈추면 direct 모드 연결도 close 1001로 닫힌다. 전에는 클라이언트가 끊을 때까지 남았다.
- multichain에서 체인이 새 저장소로 다시 시작하면, 다음 요청 때 그 체인의 direct 모드 연결도 닫힌다. 엔진 모드와 같다.
- direct 모드에서 같은 id를 다시 구독하면 이전 event loop는 대기 중인 이벤트를 다 보내고 끝난다. 클라이언트가 받는 메시지는 같다.

## 4. RED와 GREEN

구현 전에 시험을 쓰고 실패를 확인했다.

| 시험 | RED |
| --- | --- |
| `TestTakeReleasesTakenFrames` (전달한 프레임, 끝난 구독의 프레임) | 두 경우 모두 "the queue still references a taken frame" |
| `TestConnectionLimit`, `TestFailedUpgradeTakesNoSlot`, `TestConnectionLimitIsShared` | 상한을 넘은 연결이 거절되지 않음 |
| `TestSubscriptionsPerConnectionLimit` (엔진, direct) | 오류 메시지 0건 |
| `TestRepeatedIDKeepsOneEventLoop` | 구독 id 하나에 event loop 20개 |
| `TestSubscriptionServerCloseEndsConnections/direct` | 연결이 열린 채 읽기 시간 초과 |
| `TestCloseEndsAStalledDirectConnection` | `Close` 뒤에 고루틴이 남음 |
| `TestConfigSubscriptionLimits`, `TestValidateMessages`, 환경 변수 시험 | 음수가 통과하고 환경 변수가 반영되지 않음 |
| `TestSubscriptionConnectionLimitIsForTheServer`, `TestAPISubscriptionLimitsAreWiredFromConfig` | 두 번째 연결이 거절되지 않음 |

연결 거절 방식은 처음에 업그레이드 뒤 close 1013으로 구현했다가 429로 바꿨다. 바꿀 때는 시험과 구현을 함께 고쳤으므로 429 단언의 RED는 따로 확인하지 않았다.

GREEN 결과는 다음과 같다.

| 명령 | 결과 |
| --- | --- |
| `go vet ./...`, `go build ./...` | 통과 |
| `go test -race -count=1 ./pkg/stream/... ./pkg/api/... ./internal/config/...` | 통과 |
| `go test ./pkg/app -run 'Config\|Subscription\|TestSchemaSnapshot\|TestGolden\|MultiChain' -count=1` | 통과 |
| `GOTOOLCHAIN=go1.26.8 make lint` | 0 issues |
| `make check-ast` | 0 new violations |
| `python3 -B scripts/check_docs.py` | 0 errors |
| 새 시험 `-race -count=200`, `GOMAXPROCS=1`과 기본값 | 모두 통과 (`pkg/stream`, `pkg/api/graphql`, `pkg/api`) |

설정 golden 파일 5개는 새 키 두 개만큼 갱신했다.

## 5. 확인하지 않은 것과 남은 것

- 전체 시험 묶음, SLO 부하 시험, PostgreSQL 시험은 돌리지 않았다.
- 실제 `graphql-ws` 클라이언트와 브라우저로 429 뒤의 재연결을 확인하지 않았다.
- 처리기 panic 때의 자리 반환은 `defer`로 처리했지만 panic을 주입하는 시험은 없다.
- keepalive를 끈 상태에서 소리 없이 사라진 연결은 TCP keepalive가 알아챌 때까지 자리를 차지한다. 이 지연은 측정하지 않았다.
- 엔진 모드에서 `complete`한 따라잡기 구독의 고루틴은 큐가 비워질 때까지 남을 수 있다. 연결당 상한은 실행 중인 구독만 센다. P6-17의 따라잡기 제한에서 다룰 항목이다.
- `pkg/api/chains.go`는 `NewSubscriptionServer`가 엔진을 띄운 뒤 `SetDirect`를 적용한다. direct 모드에서는 엔진이 잠깐 떴다가 멈춘다. 이 작업에서는 순서를 바꾸지 않았다.
- `graphql-ws` 서브프로토콜을 광고하지만 `start`/`stop` 메시지는 처리하지 않는다. P6-18의 범위다.
- `config.example.yaml`은 main에서도 strict 설정 읽기에 실패한다. 이 작업의 변경과 무관하며 고치지 않았다.

## 리뷰 뒤에 고친 것

[review-14](review-14.md)의 네 건을 다음과 같이 처리했다.

- 발견 1: 대체된 event loop를 취소하지 않고, 채널에 남은 이벤트를 보낸 뒤 끝나게 했다. 버스는 쓰기 잠금 안에서 구독을 바꾸므로 그 뒤에는 이전 채널에 새 이벤트가 오지 않는다. `TestRepeatedIDKeepsQueuedEvents`가 고치기 전 코드에서 실패한다.
- 발견 2: 3절에 적었다. 동작은 바꾸지 않는다.
- 발견 3: `Close`의 주석을 실제 상한에 맞췄다. 동작은 바꾸지 않는다.
- 발견 4: 세 변이를 잡는 테스트를 더했다.

연결 상한은 클라이언트를 구분하지 않는다. 그래서 `docs/CONFIG.md`에 앞단에서 주소별 연결 수를 함께 제한하라고 적었다. 주소별 몫과 `connection_init` 시한은 P6-17에서 다룬다.
