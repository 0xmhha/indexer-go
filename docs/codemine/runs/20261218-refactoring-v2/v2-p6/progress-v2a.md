# 진행 기록 v2a: 결과 스키마와 v2 공통 도우미

## 결론

v2 OpenRPC 문서가 모든 메서드의 결과를 설명한다. 새 메서드와 저장소 변경은 없고 v1 문서는 그대로다(D36).

## 바꾼 것

- `Spec.Result`에 JSON Schema의 작은 부분집합으로 결과를 적는다. 잘못된 설명은 `RegisterSpec`이 거절한다.
- 함께 쓰는 모양은 v2 문서의 `components.schemas`에 둔다. 체인이 더하는 필드는 확장 코덱(`model.ExtJSON.Members`)이 선언한다.
- 문서 호환 검사가 결과와 `components.schemas`를 `$ref`까지 따라 비교한다. 필드 추가만 허용한다.
- `pkg/api/jsonrpc/schematest`가 실제 답을 문서와 양방향으로 대조한다.
- `-32054` `IndexIncomplete`와 기능 상태 검사 `RequireFeature`를 더했다.
- 이름 파라미터를 읽고 값을 쓰는 도우미를 `named_params.go`에 모았다. `idx_*`의 응답 바이트는 같다.

## 설계에서 고른 것

- 결과 스키마는 v2 문서에만 싣는다. 두 버전이 함께 쓰는 메서드도 v1 문서는 바꾸지 않았다.
- 문서에 `additionalProperties: false`를 쓰지 않는다. 설명에 없는 필드는 시험 검사기가 거절한다.
- 호환 검사는 `anyOf` 형태를 더하거나 빼는 것을 모두 깨짐으로 본다.

## 남은 것

- `-32054`를 답하는 메서드는 아직 없다. `idx_*`와 `eth_getBalance`를 만드는 묶음에서 쓴다.
- 실행 수집 모드의 `port.ErrExecutionCoverage`를 `-32054`로 바꾸는 것도 그 묶음의 일이다.
