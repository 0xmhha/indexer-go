# 진행 기록: 클라이언트 한 곳의 작업에서 난 panic

## 결론

HTTP 처리기가 띄운 고루틴 가운데 클라이언트 하나의 입력이나 저장 항목 하나를 다루는 곳은 panic에서 복구한다. panic이 나면 그 작업만 끝나고 프로세스는 계속 돈다. panic이 없을 때의 동작은 바뀌지 않는다.

## 복구하는 곳과 클라이언트가 보는 것

| 곳 | 클라이언트가 보는 것 |
|---|---|
| Etherscan 검증 작업 | 그 작업이 `Fail`, 메시지는 `Verification failed: internal error` |
| 구독 연결의 읽기, 쓰기, 직접 전달 고루틴 | 연결이 코드 1011, 사유 `internal error`로 닫힌다 |
| 이어받는 구독 (`catchUp`) | 그 구독만 `failed to create subscription` 오류로 끝난다 |
| 공유 outbox 읽기 (`fly`) | 기다리던 구독이 읽기 실패를 받는다. 아래에 적는다 |
| 알림 전달 | 실패한 시도 한 번이다. 저장된 오류는 `internal error`이고 한도를 넘으면 포기한다 |
| 알림 fast path | 그 블록의 남은 fast 알림은 만들지 않고 다음 블록으로 간다 |
| 알림 재시도, 설정 다시 읽기, 이력 정리 | 그 회차만 버리고 다음 회차를 실행한다 |
| change stream 묶음 처리 | 묶음의 오류다. 1초 뒤 같은 묶음을 다시 처리한다 |
| event bus 알림 처리 | 그 이벤트만 버린다 |

- `fly`의 실패를 첫 확인에서 받은 구독은 그 구독만 끝난다. 읽는 도중에 받은 구독은 다른 읽기 오류처럼 연결이 코드 1001로 닫힌다.
- panic은 error 수준으로 stack과 함께 한 번 남긴다. panic 값은 기존 복구 코드처럼 로그에만 남기고 클라이언트에게는 보내지 않는다.
- 이어받는 구독이 끝날 때는 고정 문구를 담은 warn 로그가 하나 더 남는다.

## 바꾼 것

- `internal/recovered`에 `Stack` 로그 필드를 두고 `pkg/fetch`의 `panicStack`을 옮겼다.
- `stream.EngineConfig`에 `Logger`를 더했다. 엔진이 띄운 고루틴의 panic을 남기는 데 쓴다.
- 구독을 등록할 때 잡는 연결 lock을 `defer`로 푼다. 이 lock 아래에서 history를 다시 보내며 filter와 encoder가 실행된다.

lock 문제는 고치기 전에도 있었다. 다시 보내기에서 panic이 나면 정리 코드가 그 lock을 기다려 연결이 멈췄다.

## 그대로 둔 lock

아래 구간은 `defer` 없이 lock을 잡는다. 그 안에서 클라이언트 데이터를 해석하거나 encoder와 filter를 실행하지 않아 바꾸지 않았다.

- 구독 연결의 `mu`: `failedMessage`, `endedMessage`, `writeDisconnect`, batch `flush`, `handleComplete`, 직접 전달의 구독 등록.
- `stream.Conn.mu`: `backfill`, `goLive`, `deliver`, `push`, `fail`, `failSubscription`, `Subscribe`, `SubscribeFrom`, `Unsubscribe`, `register`.
- 그 밖에 `outboxSource.mu`(`sharedRead`, `fly`), `sharedEvent.mu`(`render`, `execution`, 자료 읽기), `engineMu`, 알림의 `mu`, `exprMu`, `inflightMu`, `Streams.send`.

## 빼 둔 고루틴

- 구독 엔진의 bus 고루틴, event bus, outbox relay, fetcher와 writer, multichain, capture, execution, dex/orderbook: 공유 상태를 가지므로 따로 설계해야 한다. (구독 엔진은 2026-12-29에 따로 처리했다. `Engine.Publish`에서 구독의 필터, topic의 인코더, 이벤트 종류의 key 함수만 복구하고, 엔진 자신의 panic은 복구하지 않는다.)
- `/v1/subscriptions/stream`의 읽기 고루틴: 메시지를 읽고 버리기만 한다.
- 초기화 시간 초과 타이머, 쓰기 마감 감시, `Stop`의 대기 고루틴: 클라이언트 데이터를 다루지 않는다.
- JSON-RPC filter 정리, rate limiter 정리, RPC 캐시 정리: 주기 작업이며 이번 범위가 아니다.
- RPC 프록시 대기열의 고루틴: 요청을 옮기기만 한다.
- 구독의 읽기와 실행(`renderGroup`): 이미 복구한다.

## 남은 한계

- fast path는 블록 단위로 복구한다. 설정 하나가 계속 panic을 내면 같은 블록의 다른 설정도 알림을 잃는다.
- change stream 항목 하나가 계속 panic을 내면 알림 소비가 그 묶음에서 멈추고 1초마다 로그를 남긴다.
- 알림 전달은 `Handler.Deliver`의 panic만 시도 실패로 센다. 그 밖의 저장소 호출은 복구하지 않는다.
- 읽기 고루틴이 panic을 내는 순간 쓰기 고루틴이 socket을 다시 cork하면 클라이언트가 1011 대신 연결 끊김만 볼 수 있다.

## 검사

- 새 시험 15개는 고치기 전 코드에서 실패한다. 14개는 프로세스가 죽고, 다시 보내기 시험은 연결이 lock에서 멈춘다.
- 새 시험은 `-race -count=200`을 `GOMAXPROCS=1`과 기본값에서 통과했다.
- `internal/api/etherscan`, `internal/verification`, `internal/notifications`, `pkg/stream`, `pkg/api`, `pkg/fetch`의 `-race`가 통과했다.
- lint와 `make check-ast`가 통과했다.
