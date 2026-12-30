# 진행 기록 v2 notify: 알림 메서드 13개

## 결론

v2에 `notify_*` 13개를 올렸다. 사용법은 `docs/API.md`의 "`notify_*` 메서드"에 있다. v1과 GraphQL의 응답은 그대로다.

## 바꾼 것

- 처리기와 결과 모양은 `pkg/api/jsonrpc`의 `methods_notify_v2.go`, `notify_shapes.go`에 있다.
- `internal/notifications/page.go`가 설정, 알림, 전송 이력을 키셋 커서로 읽는다. 저장소가 이미 가진 `Scan`을 쓴다.
- 설정을 거절하는 오류를 `ErrInvalidSetting`으로 구분한다. 오류 문구는 바뀌지 않는다.
- `TestV2AnswersMatchTheirSchemas`는 key가 필요한 `notify_*`를 건너뛴다. 이 메서드들은 `TestV2Notify`가 확인한다.

## 설계에서 고른 것

출시 뒤에 좁힐 수 없는 것은 좁게 시작한다.

- webhook URL은 `hasWebhookURL`과 `webhookOrigin`만 답한다. 같은 host의 두 설정은 이름과 id로 구분해야 한다.
- `webhookURL`을 바꿀 때 저장한 secret은 함께 지정해야 한다. 헤더가 저장돼 있으면 v2에서는 바꾸지 못한다.
- 알림 목록은 `settingId`가 필수다. 그 설정 하나만 읽어 소유를 확인한다.
- 알림이 꺼져 있으면 `-32054`와 전용 message로 답한다. 오류 표에 `NotificationsDisabled`를 더했다.
- v2에서 만드는 설정의 `payloadVersion` 기본값은 `v2`다. `""`도 `v2`로 읽는다.
- `-32602`는 다른 v2 메서드처럼 message가 `invalid params`이고 이유는 `data`에 있다.
- 커서는 `idx_*`의 목록처럼 메서드와 조건에 묶는다.
- 확인과 호출 사이에 지워진 설정과 알림은 없는 것으로 답한다. `notify_getStats`는 `null`이다.
- 결과의 종류와 상태에는 enum을 두지 않는다. 값이 늘어도 문서가 깨지지 않는다.

## 범위 밖에서 본 것

- 평균 전송 시간을 계산할 때 실패 횟수가 분모에 들어간다.
- 통계의 `totalPending`은 갱신되지 않는다. v2는 답하지 않는다.
- v1 목록은 읽을 수 없는 기록을 건너뛴다.
