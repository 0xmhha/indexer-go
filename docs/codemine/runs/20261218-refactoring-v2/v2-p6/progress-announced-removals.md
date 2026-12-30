# 진행: v0.4.0에서 예고한 두 가지를 없앤다

## 알림 stream의 `?api_key=`

- `middleware.WarnQueryKey`를 지우고 `middleware.RefuseQueryKey`를 둔다. CORS와 rate limit 뒤, `TicketAuth`와 API key middleware 앞이다.
- 대상은 `Server.isStreamPath`다. upgrade가 아닌 요청과 `GET`이 아닌 요청도 거절한다. 티켓은 전처럼 `isStreamUpgrade`만 쓴다.
- 판정은 `middleware.HasQueryKey`다. 이름만 있고 값이 빈 질의, `;`로 나눈 질의, escape한 이름도 거절한다.
- key를 읽지 않으므로 유효한 key와 모르는 key의 응답이 같다. 티켓도 쓰지 않는다.
- 거절은 로그에 따로 남기지 않는다. 접속 로그에는 경로만 남는다.

## `api.enable_websocket`

- 설정 필드, 플래그, 값 읽기, "이 설정만 켜면 거절" 검사를 없앤다.
- 설정 파일의 키는 strict decoder가 모르는 키로 거절한다. `--websocket`은 모르는 플래그다.
- `INDEXER_API_WEBSOCKET`은 값을 읽지 않고 이름만 경고한다. 없앤 Redis, Kafka 변수와 같은 방식이다.
- 이를 위해 `legacyEventBusEnv`를 `removedEnv`로 바꿨다.

## RED

구현 전 결과다.

- `TestStreamRefusesKeyInTheURL`: `expected: 401, actual: 101` (단일 체인과 멀티체인)
- `TestRemovedWebSocketHubSettings/file_true`: `An error is expected but got nil.`
- `TestRemovedWebSocketHubSettings/environment_maybe`: `invalid INDEXER_API_WEBSOCKET`
- `TestUsageErrors/removed_hub_flag`: `expected: 2, actual: 1`
- `TestKeyInTheURLIsAcceptedOnOtherPaths`는 다른 경로가 바뀌지 않았음을 지키는 검사다. 구현 전에도 통과해야 한다.

## 확인하지 못한 것

- 앞단 proxy의 접속 로그는 서버 밖이라 확인하지 않았다.
- 실제 브라우저 클라이언트로는 확인하지 않았다.
