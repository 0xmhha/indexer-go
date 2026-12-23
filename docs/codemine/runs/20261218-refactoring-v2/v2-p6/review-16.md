# P6-16 마이크로 배칭 검토

## 판정

그대로 병합할 수 있다. 정상 클라이언트에 영향을 주는 결함은 찾지 못했다. 병합 전에 `progress-16.md`의 RED 기록(발견 1)은 고친다. 나머지는 선택이다.

## 발견

### 1. `progress-16.md`의 RED test가 코드에 없다 (문서, 낮음)

3절은 `TestBatchFlushesAtSize`를 실행했다고 적었다. `subscription_batch_test.go`에는 그 이름의 test가 없다. 저장소 검색에서도 그 문서에서만 나온다. 지금 있는 test 이름으로 고치거나, 이름을 바꿨다고 적는다.

### 2. 대기열이 가득 찬 상태의 `connection_init`은 묶기를 켜지 못한다 (낮음, 재현함)

`pkg/api/graphql/subscription_batch.go`의 `handleInit`은 `c.enqueue(nil)`의 반환값을 보지 않는다. 설정은 저장됐지만 표식은 버려진다.

- 조건: 클라이언트가 읽지 않는 동안 제어 메시지 256개가 쌓인 뒤 `connection_init`을 보낸다.
- 첫 `connection_ack`는 버려진다. 여기까지는 `origin/main`과 같다.
- 두 번째 `connection_init`에는 묶음 설정을 담은 `connection_ack`가 온다.
- 그 뒤의 `next`는 배열이 아니라 객체로 온다. ack와 실제 동작이 다르다.
- `writeFrames`가 부를 때마다 `startBatching`이 메시지 대기열을 먼저 비운다.

정상 클라이언트는 이 조건에 닿지 않는다. `enqueue`가 실패하면 `c.batch`를 다시 비우면 해결된다.

### 3. test가 놓치는 변형 4건 (낮음)

변형 22건 중 18건은 test가 잡았다. 남은 4건은 다음과 같다.

| 변형 | 의미 |
| --- | --- |
| `writeFrames`의 `startBatching` 호출 제거 | 배열이 `connection_ack`보다 먼저 나갈 수 있는데 확인하는 test가 없다 |
| `hold`가 frame마다 timer를 새로 시작 | 간격을 첫 메시지부터 잰다는 규칙을 확인하는 test가 없다 |
| 끊김 경로의 flush 기한을 `writeWait`로 변경 | 1초 기한을 확인하는 test가 없다 |
| `clear(b.held)` 제거 | 메모리 유지에만 영향이 있다 |

앞의 둘은 test를 더할 만하다. 두 번째는 수동 timer의 생성 횟수를 세면 된다.

### 4. 연결 종료 로그의 데이터 경합 (기존 결함, 이 변경과 무관)

`subscription.go`의 `cleanup`은 첫 로그에서 잠금 없이 `len(c.subscriptions)`를 읽는다. `endedMessage`의 삭제와 겹치면 race detector가 보고한다. 무작위 test에서 한 번 나왔다. 같은 줄이 `origin/main`에도 있다. 별도 수정으로 다룬다.

### 5. 참고 (코드를 읽어 확인, 재현하지 않음)

첫 `connection_init` 전에 구독한 연결에서 frame을 쓰는 중에 잘못된 값의 `connection_init`이 오면, 4400 close frame이 cork 버퍼에 들어간 채 연결이 닫힐 수 있다. 기존 4408 경로도 같은 구조다. 구독은 ack 뒤에 해야 하므로 고치지 않아도 된다.

발견 1번, 2번, 4번과 3번의 앞 두 건은 리뷰 뒤에 고쳤다. 내용은 `progress-16.md`에 있다.

## 확인한 것

### 묶지 않는 연결

같은 순서의 시나리오를 `origin/main`의 코드와 새 코드에서 실행해 받은 frame을 비교했다. payload 없음, `batchIntervalMs: 0`, 객체가 아닌 payload의 세 가지다. 재개, 보존 구간 오류, `pong`, 두 번째 init, 중복 id, 잘못된 query, `SLOW_SUBSCRIBER`, close를 포함한 798줄이 같았다.

### 순서와 누락

연결 하나에 무작위 일정을 실행하는 test를 만들어 `-race`로 돌렸다. 일정은 구독, `complete`, 같은 id 재구독, `fromSequence`, `ping`, 발행, `reorg`, `removed` 로그, 느린 읽기, 서버 종료, 짧은 읽기 대기(`RETRY_LATER`)를 섞는다. 다섯 번 중 네 번은 묶음 연결이다.

- 마지막 3분 실행: 2032회(묶음 1636회), `next` 871,143건, `SLOW_SUBSCRIBER` 511회. 실패와 race 보고가 없었다.
- 앞선 5분 실행: 3139회 중 1회가 실패했다. 묶지 않는 느린 연결에서 10초 안에 마지막 이벤트가 오지 않았다. test의 시간 제한 때문으로 본다. 아래 "실패 1건의 원인"에 적는다.
- 묶음 연결에서는 유실, 중복, 순서 역전이 없었다. id를 다시 쓴 뒤 이전 구독의 메시지도 오지 않았다. `resumeFrom`보다 작은 sequence는 모두 전달됐다.

### 실패 1건의 원인

test의 시간 제한이 원인으로 보인다. 처음 실패는 기록을 남기지 않아 그 실행 자체는 확인하지 못했다. 같은 seed를 반복한 실행에서는 이벤트 유실이나 깨우기 누락이 없었다.

방법은 이렇다. 수정 전 코드의 사본에서 test binary를 만들었다. 10초 동안 아무것도 오지 않으면 연결 상태와 goroutine dump를 남기게 했다. 프로세스 4개를 26분 동안 돌렸다. GOMAXPROCS는 기본, 1, 2를 섞었다. 하나는 실패했던 seed만 반복했다.

| 항목 | 값 |
| --- | --- |
| 실행한 일정 | 6571회 (실패 seed 반복 774회 포함) |
| 묶지 않는 연결 | 6395회 |
| 유실, 순서 오류, race 보고 | 0건 |
| 마지막 대기가 10초를 넘은 일정 | 170건 (반복 seed에서 139건) |
| 10초 동안 아무것도 오지 않은 경우 | 4건 |

- 실패 seed를 반복하면 774회 중 139회에서 마지막 대기가 10초를 넘었다. 처음 test라면 실패로 기록한다. 모두 끝까지 받았다.
- 10초 무응답 4건은 상태가 같았다. 연결의 frame 대기열과 메시지 대기열이 비었고 클라이언트가 읽지 않은 byte도 없었다. 구독 하나가 재개 중(`catching`)이었다. 따라잡기 goroutine은 저장된 큰 이벤트를 decode하고 있었다. filter에 맞지 않는 구간을 읽는 동안에는 보낼 것이 없다. 4건 모두 뒤에 전달이 이어졌고 누락이 없었다.
- test의 `ping` 응답 15초 제한에 걸린 경우가 9번 있었다. 이때 클라이언트 소켓에는 읽지 않은 byte가 0.2MB에서 3.5MB 있었다. 읽기가 느린 것이다. 뒤의 누락 검사에는 걸리지 않았다.
- 실패가 재현되지 않았으므로 `origin/main`에서는 돌리지 않았다. 따라잡기 코드(`pkg/stream/resume.go`)는 이 변경에서 바뀌지 않았다.

처음 실패한 실행에는 dump가 없다. 그래서 그 1건 자체를 확인한 것은 아니다. 같은 seed에서 같은 모양이 시간 초과로 반복된 것이 근거다.

### `connection_init`

- `1e2`, 아주 큰 수, `10.0`, 간격 0과 범위 밖 크기는 4400으로 닫힌다. close 이유는 50바이트 안팎이고 제한 123바이트 안이다.
- `null`, 배열, 숫자, 문자열, 빈 객체, 대소문자가 다른 필드명은 묶지 않는 ack를 받는다. `-0`은 0이다. 중복 key는 마지막 값을 쓴다.
- 거부 뒤에 이어 보낸 메시지가 있어도 goroutine이 남지 않았다.

### timer, goroutine, 기한

- 읽기를 멈춘 클라이언트에 배열을 쓰는 중에 느린 구독 끊김, 서버 종료, 클라이언트 종료를 일으켰다. 세 경우 모두 연결과 goroutine이 끝났다.
- 코드상 모든 쓰기 앞에서 기한을 새로 정한다. 새 goroutine은 없다.

### `stream.Frame.Tag`

`Take`를 쓰는 제품 코드는 GraphQL 구독뿐이다. `tag`는 구독이 등록된 뒤 바뀌지 않고 잠금 안에서 읽는다. 붙잡은 frame은 `maxBatchSize`개까지이고 보낸 뒤 비운다.

### 문서

`docs/API.md`, `docs/FRONTEND_MIGRATION.md`, `CLAUDE.md`, checklist의 설명은 코드와 맞는다. 추가한 줄에서 로컬 경로, host 이름, 티켓 번호는 찾지 못했다.

### 실행한 검사

- `go test -race -count=1 ./pkg/api/graphql ./pkg/stream`: 통과
- `go test -race -count=30 -run 'TestBatch|TestTakeTags'`: 통과
- `go vet`(두 패키지), `check_docs.py`, `git diff --check`, `gofmt -l pkg`: 통과

## 확인하지 않은 것

- `make lint`, `make check-ast`, `pkg/app` test, PostgreSQL은 실행하지 않았다.
- 구현자의 count 200 실행은 반복하지 않았다.
- 부하와 지연은 측정하지 않았다.
- 브라우저와 graphql-ws 라이브러리로는 확인하지 않았다.
- 무작위 test는 outbox 보존 구간 삭제(`SEQUENCE_TOO_OLD`)를 섞지 않았다. 그 경로는 기존 `TestBatchEndedSubscription`이 확인한다.
