# P6-16 마이크로 배칭

## 1. 설계

`/graphql/ws` 연결이 `connection_init` payload의 `batchIntervalMs`(0..250)와 `maxBatchSize`(1..200)로 선택한다. 간격만 주면 크기는 200이다. 간격이 없거나 0이면 지금과 같다.

- 묶음 연결의 `connection_ack`는 받아들인 두 값을 payload로 싣는다.
- `next` 메시지는 JSON 배열 text frame 하나로 나간다. 메시지가 하나여도 배열이다. 그 밖의 메시지는 객체다.
- `writePump`가 engine에서 frame을 바로 꺼내 붙잡는다. 크기가 차거나 첫 frame을 붙잡은 뒤 간격이 지나면 보낸다. 새 고루틴은 없고 쓰기 루프의 timer 하나를 쓴다.
- 객체 메시지, 구독 종료 오류, `SLOW_SUBSCRIBER`, 서버의 close 앞에서 붙잡은 것을 먼저 쓴다. 그래서 `resumeFrom`보다 작은 sequence는 모두 전달된다.
- 보낼 때 구독 포인터(`Frame.Tag`)를 비교해 `complete`한 구독의 frame을 버린다. 이를 위해 `stream.Conn.Take`가 모든 frame에 `Tag`를 채운다.
- 잘못된 값은 close 4400이고 이유에 필드 이름이 있다.
- 두 번째 `connection_init`은 지금처럼 `connection_ack`로 답한다. 묶음 연결이면 첫 설정을 다시 싣는다. payload는 보지 않는다.
- `api.subscription_engine: false`는 값을 검사만 하고 payload 없는 ack를 보낸다. 직접 전달은 `next`와 다른 메시지가 한 queue를 지나고 구독을 구별할 정보가 없어서 묶지 않는 쪽이 단순하다.
- 새 서버 설정은 없다.

`connection_ack`는 메시지 queue에 표식(nil)으로 넣는다. 쓰기 루프는 ack를 쓰는 자리에서 묶기를 시작한다. 그래서 ack 앞에 배열이 나가지 않는다.

## 2. 계획과 다른 점

- 체크리스트의 `latest`/`none`은 만들지 않았다. 이벤트를 생략하는 합치기를 넣지 않기로 한 뒤의 결정(D27)을 따랐다.
- `maxBatchSize`는 `batchIntervalMs`가 없어도 값을 검사한다. 범위 밖이면 닫는다. 범위 안이면 아무것도 바뀌지 않는다.
- `null`, `10.0` 같은 값은 정수가 아니므로 거부한다.

## 3. RED

구현 전에 실행했다. 이름은 실행할 때의 것이고 지금 코드에는 없다. 같은 동작은 `TestBatchResume`이 확인한다.

```
--- FAIL: TestBatchFlushesAtSize
    Messages: an array, not {"id":"l","type":"next","payload":{...},"extensions":{"sequence":1}}}
```

## 4. 확인

- `GOMAXPROCS=1 go test -race -count=200 -run '^(TestBatch.*)$' ./pkg/api/graphql`와 기본 GOMAXPROCS: 통과
- `TestTakeTagsFramesWithTheirSubscription` race count 200(CPU1, 기본): 통과
- `go test -race -count=1 -p 2 ./pkg/api/graphql ./pkg/stream`: 통과
- `go test ./pkg/app -run 'Subscri|Stream|Sequence|Resume|Reorg|APISnapshot|Frontend|MultiChain'`: 통과
- `gofmt`, `go build ./...`, `go vet ./...`, `make lint`, `make check-ast`, `check_docs.py`, `git diff --check`: 통과

시간이 중요한 test는 test가 끝내는 timer(`newBatchTimer`)를 쓴다. 실제 timer는 test 하나가 확인한다. 패키지의 goleak `TestMain`이 그대로 적용된다.

리뷰 뒤에 고친 것은 다음과 같다.

- 대기열이 가득 차 `connection_ack`를 버리면 묶기도 켜지 않는다. 다음 `connection_ack`에는 설정이 없다(`TestBatchAckDropped`).
- `connection_ack`보다 배열이 먼저 나가지 않는 것과, 간격을 첫 메시지부터 세는 것을 확인하는 test를 더했다(`TestBatchAckBeforeFrames`, `TestBatchIntervalStartsAtTheFirstMessage`).
- 연결을 정리할 때 구독 수를 잠금 안에서 읽는다. 이전부터 있던 경합이다.

## 5. 확인하지 않은 것

- 부하와 지연 측정(`make test-slo`)은 실행하지 않았다. 묶음이 처리량을 얼마나 바꾸는지는 모른다.
- PostgreSQL, 전체 test, `make test-race`는 실행하지 않았다.
- 브라우저 클라이언트로는 확인하지 않았다.
- 한 배열의 크기 상한은 바이트가 아니라 개수다. 큰 이벤트 200개면 배열 하나가 그만큼 커진다.
