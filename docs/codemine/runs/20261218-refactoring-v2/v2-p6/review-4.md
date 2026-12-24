# 리뷰 4: JSON-RPC 프로토콜 버전 경로

## 결론

병합할 수 있다. 병합을 막는 결함은 찾지 못했다. v1의 응답은 `GET /version`의 `protocolVersions`를 빼고 기준 브랜치와 바이트가 같다. 아래 1번부터 3번은 병합 전에 고치는 것을 권한다. 모두 낮은 심각도다.

## 고칠 것

| 번호 | 심각도 | 위치 | 내용 | 고칠 방법 |
|---|---|---|---|---|
| 1 | 낮음 | `pkg/api/jsonrpc/error_table.go:24`, `docs/API.md`의 오류 코드 표 | `-32050`은 `getExecutionCalls`의 `execution_calls_unavailable`, `execution_call_cancelled`에도 쓴다(`methods_execution_calls.go:21`, `internal/api/executioncalls/view.go:81`). 표의 이름과 뜻은 스냅샷 실패만 말한다. v2 문서의 `components.errors`에도 같은 내용이 실린다. | 같은 코드의 행을 하나 더하거나 뜻을 넓힌다. |
| 2 | 낮음 | `pkg/api/jsonrpc/strict.go:58` | v2 요청 객체에서 대소문자가 다른 키는 무시한다. `"Params"`를 보내면 인자 없이 실행한다. `"Id"`를 보내면 notification으로 보고 답하지 않는다. 같은 키를 두 번 쓰면 뒤의 값을 쓴다. `docs/API.md`는 키 이름이 대소문자까지 같아야 한다고 적는다. 지금 영향을 받는 내장 메서드는 `rpc.discover`뿐이다. | 다음 작업에서 메서드가 늘기 전에 정한다. 네 키와 대소문자만 다른 키, 중복 키를 `-32600`으로 거절한다. 거절하지 않으려면 문서를 "무시한다"로 고친다. |
| 3 | 낮음 (테스트 누락) | `pkg/api/jsonrpc/methods.go:147` | v2의 offset 검사를 없애도 `pkg/api`, `pkg/api/jsonrpc` 테스트가 모두 통과한다. 동작 자체는 맞다. | `offset` 인자가 있는 v2 확장 메서드로 상한 초과를 검사하는 테스트를 더한다. |
| 4 | 낮음 | `pkg/api/server_chain.go:78`, `pkg/api/jsonrpc_paths.go:61` | `api.RegisterRoute`로 `POST /rpc/v2`를 등록해도 뒤에 mount하는 JSON-RPC가 덮는다. 오류나 로그가 없다. `/rpc/v1`, `/rpc/v2`는 새로 차지하는 경로다. | 경로 검사에서 등록된 route도 확인해 거절한다. |
| 5 | 낮음 (문서) | `docs/API.md`의 "호출 메트릭" | 빈 배치, 100개를 넘는 배치, HTTP 단계에서 거절한 요청(키, 속도 제한)도 세지 않는다. 문서는 파싱 오류와 속도 제한 배치만 적는다. | 문장에 더한다. |
| 6 | 참고 | `pkg/api/jsonrpc/strict.go:187` | 필드를 설명한 객체 자리에 배열이 오거나, 배열 자리에 객체가 오면 그 안의 이름은 검사하지 않고 핸들러에 넘긴다. 코드 주석상 의도다. `docs/EXTENDING.md`는 설명에 없는 이름을 핸들러 전에 거절한다고만 적는다. | 확장 핸들러가 값의 종류를 검사해야 한다고 문서에 한 문장 더한다. |

## 조치

1. `-32050`에 `ExecutionCallsUnavailable` 행을 더했다.
2. 요청 객체의 네 키를 다른 대소문자로 쓰거나 두 번 쓰면 `-32600`이다. 다른 이름의 키는 무시한다.
3. v2의 offset 검사 시험 `TestV2ChecksTheOffset`을 더했다.
4. `Config.Validate`가 같은 메서드와 경로로 등록한 route를 충돌로 거절한다. 멀티체인의 체인별 경로도 기본 경로를 쓰므로 기본 설정에서는 같은 검사에 걸린다.
5. 세지 않는 요청을 문서에 더했다.
6. 확장 핸들러가 값의 종류를 검사해야 한다고 문서에 적었다.

## 확인한 것

- **v1 동일성**: 기준 브랜치와 이 브랜치의 서버에 같은 요청을 보내 상태, 헤더, 본문을 비교했다. 결과는 약 5,300줄이다. 단일 체인과 멀티체인, 키 없음, 키 설정, 속도 제한 구성을 썼다. 단건, 배치, 깨진 JSON, 2 MiB 초과, notification, 여러 종류의 `id`, 알림 스코프 오류, offset 초과, 없는 메서드, `/openrpc.json`이 들어 있다. 차이는 `/version`의 `protocolVersions`뿐이다.
- **v2 읽기**: `id`의 종류, 중복 키, notification만 있는 배치, 중첩 객체, 공백, 이스케이프한 이름, UTF-8이 아닌 이름, 깊은 중첩, 필드 값 `null`, BOM을 보냈다. 이름 검사와 offset 검사를 다른 형식으로 통과하는 v2 요청은 설명된 인자에서는 찾지 못했다.
- **스코프**: v2가 v1보다 낮은 스코프로 실행하는 경우는 찾지 못했다. 한 이름을 두 `Spec`으로 등록하면 버전마다 스코프가 다를 수 있다. 등록자가 정하는 것이다. 두 버전에 올린 `notify_` 이름은 `Scope`가 비면 v1에서는 키 없이 열리고 v2에서는 `notify_write`가 필요하다.
- **새 경로**: API key, 속도 제한, 본문 상한, `ingest`와 declared 모드의 미제공이 단일 체인과 멀티체인에서 같다. 경로를 보고 동작을 바꾸는 middleware는 없다.
- **메트릭**: `method` 레이블은 레지스트리의 이름이나 `unknown`이다. 항목마다 한 번 센다.
- **동시성**: 레지스트리와 문서는 만든 뒤 바뀌지 않는다. view는 핸들러를 공유하고 `Close`가 없다. 새 가변 상태는 없다.
- **경로 검사**: 기본 설정은 통과한다. 제공하지 않는 경로(`/api`, `/graphql/ws` 등)까지 막는 경우가 있으나 그런 값을 쓸 이유가 적어 결함으로 보지 않는다.
- **테스트**: `pkg/api`, `pkg/api/jsonrpc`의 `-race`가 통과했다. `FuzzV2Request`를 30초씩 돌려 실패가 없었다. `go vet ./pkg/api/...`, `check_docs.py`가 통과했다.
- **mutation**: 12개 중 11개를 테스트가 잡았다. 남은 하나가 3번이다.

## 확인하지 않은 것

- `pkg/app`, PostgreSQL, `make lint`, `make check-ast`, `x/` 테스트
- 실제 네트워크 연결에서의 write deadline과 CORS
- 멀티체인에서 `RegisterRoute` 경로가 겹칠 때(4번은 단일 체인에서만 확인했다)
- OpenRPC 1.3.2 공식 meta-schema로 v2 문서 검증
