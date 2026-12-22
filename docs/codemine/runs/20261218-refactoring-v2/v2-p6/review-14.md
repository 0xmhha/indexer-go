# P6-14 스트림 기반 수정 검토

대상은 `507cb745` 위의 커밋 전 변경(브랜치 `fix/stream-limits`)이다.

## 판정

**발견 1을 고치고 머지하기를 권한다.** 연결 자리 계산, `Close`, `Take`에서는 결함을 찾지 못했다. 다만 기본 설정의 direct 모드에서 받는 메시지가 달라진다.

## 발견

### 1. [중] direct 모드에서 같은 id를 다시 구독하면 대기 중이던 이벤트가 사라진다

- 위치: `pkg/api/graphql/subscription.go`의 `handleSubscribe`, `old.cancelFunc()` (859행 부근)
- 조건: `api.subscription_engine: false`이고, `complete` 없이 같은 id로 다시 `subscribe`하며, 이전 구독의 채널에 아직 처리하지 않은 이벤트가 있다. 구독 상한 설정과는 무관하다.
- 원인: 버스는 이전 채널을 닫지 않는다. 전에는 이전 event loop가 남은 이벤트를 모두 보냈다. 지금은 취소되어 버린다.
- 재현: 블록 이벤트 100건을 발행하고 바로 다시 구독하기를 30회 반복했다. 현재 코드는 3,000건 중 2,293건을 받지 못했다. `old.cancelFunc()`만 뺀 코드는 0건이었다. 부하를 몰아준 시험이라 실제 유실량은 이보다 작을 것이다(측정하지 않았다).
- `progress-14.md` 3절의 "클라이언트가 받는 메시지는 같다"는 사실과 다르다.
- 제안: 대체된 event loop는 채널에 남은 것을 비차단으로 비운 뒤 끝낸다. 유실을 허용한다면 3절을 고친다.

### 2. [하] 체인 재시작 때도 direct 모드 연결이 닫힌다

- 위치: `pkg/api/chains.go`의 `lookup` → `old.stop()` → `SubscriptionServer.Close`
- 체인이 새 저장소로 다시 시작한 뒤 그 체인에 요청이 오면, 이제 direct 모드 연결도 close 1001로 닫힌다. 사유 문구는 `server shutting down`이다.
- 엔진 모드와 같아지는 방향이다. `progress-14.md` 3절은 서버 종료만 적었다. 코드로 확인했고 시험으로 재현하지는 않았다.

### 3. [하] 막힌 쓰기의 1초 상한이 항상 지켜지지는 않는다

- 위치: `pkg/api/graphql/subscription.go`의 `writePump`, 마감 시간을 당기는 고루틴
- 그 고루틴은 소켓 마감 시간을 한 번만 당긴다. gorilla는 쓸 때마다 마감 시간을 다시 설정한다. 당긴 뒤에 `writeWait`로 새 쓰기를 시작해 막히면 최대 10초가 걸린다.
- `Close`는 기다리지 않으므로 종료가 늦어지지는 않는다. 연결과 고루틴이 더 오래 남는다. `Close`의 doc comment가 말하는 상한보다 길 수 있다.
- 엔진 모드에 이미 있던 구조다. 코드를 읽어 판단했고 재현하지 않았다.

### 4. [하] 시험이 잡지 못하는 변이

| 변이 | 의미 |
| --- | --- |
| `Close`의 `if s.closed { return }` 제거 | direct 연결이 남은 채 두 번 호출하면 채널을 두 번 닫아 panic한다. 시험이 없다. |
| `forget`의 `delete(s.clients, c)` 제거 | 끝난 연결이 계속 쌓인다. 시험이 없다. |
| `chains.go`에서 연결당 상한을 0으로 전달 | multichain의 연결당 상한 배선을 확인하는 시험이 없다. |

### 참고

- 상한이 가득 차면 허용되지 않은 Origin과 WebSocket이 아닌 요청도 403, 400 대신 429를 받는다. 자리가 남으면 전과 같다(403, 400, 자리 사용 0). 상한을 켠 경우에만 달라진다.

## 확인해서 문제가 없던 것

- **자리 계산:** 상한 5에 동시 접속 20개를 두 전달 방식에서 반복했다. 일부는 접속 중에 `Close`를 두 번 동시에 호출했다. 관찰한 최댓값은 5였고, 끝난 뒤 자리와 연결 목록은 0이었다.
- **교착:** `engineMu`를 잡은 채 부르는 경로에서 거꾸로 잠금을 잡는 곳을 찾지 못했다.
- **`Take`:** 돌려주는 슬라이스는 복사본이다. 큐를 다시 할당해도 영향이 없고, 느린 구독자 판정과 재개 위치 계산도 그대로다.
- **구독 상한:** 한 연결의 `subscribe`와 `complete`는 `readPump` 하나가 처리하므로 경합하지 않는다. 실패한 구독은 자리를 쓰지 않는다.
- **설정:** `api.graphql` 절은 strict 읽기를 통과한다. 환경 변수와 음수 거절, role `api`와 declared 모드의 배선에서 문서와 어긋난 곳을 찾지 못했다. role과 모드는 코드로만 확인했다.

## 실행한 검사

| 검사 | 결과 |
| --- | --- |
| `gofmt -l pkg internal`, `go vet`(대상 패키지) | 통과 |
| `go test -race -count=1 ./pkg/stream/... ./pkg/api/... ./internal/config/...` | 통과 |
| 배선 시험 `TestAPISubscriptionLimitsAreWiredFromConfig` | 통과 |
| 새 시험 `-race -count=200`, `GOMAXPROCS=1`과 기본값 (`pkg/stream`, `pkg/api/graphql`, `pkg/api`, `pkg/app`, `internal/config`) | 모두 통과 |
| `go test -overlay` 변이 19개 | 15개 검출, 4개 생존 |

생존한 4개 중 3개는 발견 4의 표에 있다. 나머지 하나(등록 거절 때 `client.stream.Close()` 제거)는 `Close`가 엔진을 닫으면서 그 연결도 끝내므로 동작이 같다.

## 확인하지 않은 것

- lint, 전체 시험 묶음, PostgreSQL 시험, SLO 부하 시험
- 실제 `graphql-ws` 클라이언트와 브라우저의 429 처리
- 처리기 panic 주입
