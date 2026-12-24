# P6-23 알림 페이로드 v2

## 설계

설정의 `payloadVersion`이 버전을 정한다. 결정은 [plan.md 6.4a](plan.md)에 적었다. 코드는 `internal/notifications/body.go`에 있다.

- 알림을 만들 때 v2는 `data`를 비워 둔다. 필터와 `condition`을 통과한 알림만 본문을 채운다.
- 본문은 이벤트마다 한 번 인코딩하고 맞은 설정과 채널이 같이 쓴다.
- fast path와 아웃박스를 끈 경로는 저장소를 읽지 않는다. 이를 위해 `pkg/events`에 `TransactionEvent.Model()`과 `BlockEvent.ModelBlock()`을 더했다.
- durable 경로는 `GetTransactions`와 `GetReceipts`를 묶음마다 한 번 부른다. 블록 본문은 hash로 읽는다. 스냅샷과 새 연결은 쓰지 않는다.
- `GetTransactions`는 첫 오류만 돌려준다. Pebble과 PostgreSQL 모두 `ErrNotFound` 뒤의 디코드 실패가 가려질 수 있다. 그래서 `ErrNotFound`나 디코드 실패일 때 빠진 항목만 `GetTransaction`으로 다시 읽는다.
- Pebble은 위치와 트랜잭션을 따로 읽는다. 그사이 reorg가 나면 다른 트랜잭션이 올 수 있어 hash도 비교한다.

declared 모드는 헤더만 읽는 것을 `source/rpc`의 `Logs.Headers`에서 확인했다. 트랜잭션 이벤트가 생기지 않으므로 부분 receipt가 jsonv2에 들어갈 길이 없다. 대신 블록 본문의 `transactions`가 비어 있다. 문서에 적었다.

## 디코드되지 않는 저장 값

처음 구현은 모든 읽기 오류를 돌려줬다. 손상된 record 하나와 v2 설정 하나가 있으면 모든 키의 알림이 멈췄다. 검토에서 결함으로 지적돼 고쳤다.

- 디코드 실패는 `model.DecodeError`로 확인한다. `port.StoreError`가 함께 있으면 일시적 실패로 본다. "StoreError가 아니면 영구 실패"로 판단하지 않는다.
- block, transaction, receipt decoder와 PostgreSQL은 이미 이 타입을 쓴다. Pebble의 `DecodeTxLocation`과 고아 블록의 RLP record만 빠져 있어 붙였다.
- 이 두 곳은 API 응답이 바뀔 수 있다. 전에는 RLP 라이브러리의 문구가 일부 그대로 나갈 수 있었다. 지금은 `publicerror` 규칙에 따라 `internal error`다. 손상된 데이터에서만 그렇다.
- `GetReceipts`는 `ErrNotFound`가 아닌 첫 오류를 돌려주므로 뒤의 일시적 실패가 가려진다. `BodyReader`에 `GetReceipt`를 더해 빠진 항목을 하나씩 읽는다.
- 모르는 확장이나 인코딩 버전도 `DecodeError`다. 이 빌드에서는 다시 해도 같으므로 `null`로 보낸다.

## batch 크기와 메모리

outbox batch는 최대 512개다(`stream.DefaultBatch`). 처음 구현은 batch 전체의 본문과 알림을 함께 들었다. 지금은 알림이 있는 이벤트 64개씩 처리한다.

- 한 번에 드는 본문은 트랜잭션 64건의 transaction과 receipt JSON, 또는 블록 64개다. 설정은 인코딩한 본문을 같이 쓴다.
- 보통 트랜잭션은 수 KiB라 묶음당 1 MiB 안팎이다. 블록 gas를 log와 calldata에 모두 쓰는 큰 트랜잭션은 건당 수 MiB에서 수십 MiB가 될 수 있다. 이 수치는 gas 비용에서 추정한 것이고 측정하지 않았다.
- 바이트 상한은 없다. 상한은 이벤트 수로만 건다.
- 전송 대기열(`notifications.queue.buffer_size`)은 개수로만 제한한다. 대기 중인 알림이 본문을 계속 잡고 있다. 이것은 전부터 있던 제한이다.

## 계획과 다른 점

- 질문 12의 "API 예약 안에서 읽는다"는 따로 하지 않았다. 알림은 수집 프로세스의 소비 goroutine이 순서대로 읽고, 새 연결이나 풀을 만들지 않는다.
- durable 경로의 순서가 바뀌었다. 전에는 알림을 하나씩 만들어 바로 보냈다. 지금은 이벤트 64개씩 알림을 모두 만든 뒤 보낸다. v1 알림도 같다.
- `pkg/api/subscription_stream.go`를 한 줄 고쳤다. 대기열의 바이트를 빼려면 읽는 쪽이 `Stream.Dequeued`를 불러야 한다.
- GraphQL과 JSON-RPC의 입력 이름은 `delivery`와 같은 방식인 `payloadVersion`이다. JSON-RPC 응답은 저장 형식대로 `payload_version`이며 v1 설정의 응답에는 없다.

## RED

설정 필드와 검증만 더한 상태에서 `go test ./pkg/app -run TestNotificationPayloadV2`가 실패했다.

```
"{\"Block\":{\"ReceivedAt\":\"0001-01-01T00:00:00Z\",\"ReceivedFrom\":null},\"Number\":33,...,\"TxCount\":2}" does not contain "0xd63d9119..."
"map[]" should have 4 item(s), but has 0
--- FAIL: TestNotificationPayloadV2AfterReorganization
```

마지막 시험의 첫 실패는 고른 블록에 트랜잭션이 없어서였다. 시험을 고친 뒤 구현했다. 그 밖의 시험(`body_test.go`)은 구현 뒤에 썼으므로 RED를 거치지 않았다.

디코드 실패 수정의 RED다.

- Pebble 실제 저장소의 바이트를 손상시킨 `TestNotificationPayloadV2UndecodableValues`는 60초 동안 알림이 다 오지 않았다(`new: 55 notifications`).
- `TestOnlyUndecodableValuesAreLeftOut`은 transaction, receipt, block, orphan이 `Received unexpected error`로, 일시적 실패가 섞인 두 경우가 `expected: "broken"`으로 실패했다.
- `TestLargeBatchIsDeliveredInChunks`는 `Expected error with "broken" in chain but got nil`로 실패했다. 보낸 묶음을 건너뛰기 전에는 스트림 메시지가 130건이 아니라 194건이었다.
- 멀티체인 v2 시험은 처음부터 통과했다. 빠져 있던 확인을 더한 것이다.

분류를 바꾼 변이 5가지는 모두 시험이 잡았다. 항상 거짓, `StoreError` 제외 삭제, "StoreError가 아니면 영구", transaction의 일시적 실패 삼키기, receipt의 일시적 실패 삼키기다. Pebble의 두 표식은 하나씩 지우면 실제 저장소 시험이 실패했다.

## 검사와 결과

- `go test -race -count=1`: `internal/notifications`, `pkg/events`, `pkg/api/...`, `pkg/chains` 통과.
- `go test -race ./pkg/app -run 'Notification|Snapshot|MethodsStayServed|FrontendDocuments|TestGolden'` 통과.
- PostgreSQL: `scripts/test-postgres.sh`로 `TestNotificationPayload*`, `TestGoldenEventEncodings`, `TestNotificationsFollow*`, `TestFastNotifications*` 통과.
- `TestStreamByteBoundUnderConcurrency`를 `-race -count=200`으로 GOMAXPROCS=1과 기본값에서 통과.
- `gofmt -l`, `go build ./...`, `go vet ./...`, `make lint`(0 issues), `make check-ast`(새 위반 0), `check_docs.py`, `git diff --check` 통과.
- 스키마 스냅샷 `graphql-schema-full.txt`를 `-update`로 고쳤다. `payloadVersion` 필드 3줄만 더해졌다. 골든 이벤트 파일은 바뀌지 않았다.

디코드 실패를 고친 뒤 다시 돌린 검사다.

- `go test -race -count=1`: `internal/notifications`, `internal/publicerror`, `pkg/storage`, `pkg/events`, `pkg/api/...`, `pkg/chains` 통과.
- `go test -short -count=1 ./pkg/app` 통과(261초).
- PostgreSQL: 위와 같은 알림 시험에 `TestMultiChainNotification*`을 더해 통과.
- `gofmt -l`, `go build ./...`, `go vet ./...`, `make lint`(0 issues), `make check-ast`(새 위반 0), `check_docs.py`, `git diff --check` 통과.

## 리뷰 반영

`review-23.md`의 지적을 이렇게 처리했다.

- 1번: 조건식 결과를 바로 세지 않고, 묶음의 본문을 읽은 뒤 이벤트 순서대로 센다(`settleExpressions`). RED: 읽기가 실패할 때마다 오류가 전달됐고, 앞선 이벤트의 알림보다 `error`가 먼저 갔다. 4번의 순서 차이도 함께 없어졌다. 묶음 안에서 설정이 꺼지면 그 뒤 이벤트는 알리지 않는다.
- 2번: `TestStreamReaderPassesTheByteBound`가 WebSocket으로 16 MiB를 넘게 읽는다.
- 3번: `TestReorganizationBetweenReads`, `TestRefusedStreamMessageGivesItsBytesBack`를 더했다.
- 4번의 나머지와 5번: `docs/CONFIG.md`에 적었다.

반영분을 다시 리뷰한 결과도 고쳤다. 알림을 저장하지 못해 묶음을 다시 보낼 때와 성공한 batch가 다시 올 때 조건식 오류를 또 세던 것을 설정별 마지막 sequence(`settled`)와 `deliveredSeq`로 막았다. fast path는 블록 중간에 꺼진 설정을 더 평가하지 않는다. RED: `TestConditionErrorsCountOnceWhenSendingFails`는 메시지 2건 대신 10건, `TestFastSettingStopsWhenDisabled`는 10건 대신 11건이었다.

리뷰가 살아남았다고 적은 변이와 새로 더한 줄의 변이 9개를 다시 돌렸고 모두 시험이 잡았다.

## 확인하지 않은 것

- 전체 시험(`make test`, `make test-race`)과 `make test-slo`는 돌리지 않았다. 스트림 지연은 측정하지 않았다.
- 손상 값 시험은 Pebble과 PostgreSQL에서 돌렸다. PostgreSQL은 트랜잭션 위치를 열에 두므로 위치 손상은 Pebble만 확인한다.
- 고아 블록 안의 receipt만 손상된 경우는 실제 저장소로 따로 시험하지 않았다.
