# P7-9 진행 기록: MCP 프로토콜 코어와 stdio

2026-12-30에 [plan.md](plan.md) §5.4와 [checklist.md](checklist.md)의 P7-9를 구현했다.
도구, 리소스, 프롬프트의 실제 구현과 HTTP 전송, 설정은 넣지 않았다. 새 의존성도 없다.

## 바뀐 것

- `pkg/mcp`를 새로 만들었다. 메시지 읽기, 두 시대의 adapter, dispatcher, 입력 스키마, 레지스트리, stdio다.
- `indexer mcp --config <file>`을 더했다. 연결 코드는 `pkg/app/mcp.go`에 있다.
- `pkg/chains/coupling_test.go`의 중립 패키지 목록에 `mcp`를 더했다.

## 설계 결정과 이유

- 시대는 요청마다 정한다. `params._meta`에 프로토콜 버전이 있으면 현행 개정이다.
  없으면 그 연결이 `initialize`를 마쳤어야 한다. 마치지 않았으면 `-32602`다.
- id를 알 수 없는 오류 응답에는 `id`를 넣지 않는다. 명세의 id에는 null이 없다.
  JSON-RPC 2.0은 null을 쓰라고 하므로 이 점은 다르다.
- 처리 중인 id를 다시 쓴 요청은 `id` 없는 `-32600`으로 거부한다. id를 넣으면 첫 요청의 응답으로 읽힌다.
- 스키마의 정수는 소수점과 지수 없이 써야 한다. JSON Schema보다 엄격하다.
  Go의 정수 필드는 `1.0`을 읽지 못하고, 큰 지수는 읽는 비용이 크다.
- `format`은 쓰지 않는다. 2020-12에서는 주석일 뿐이라 검사와 어긋난다. `pattern`만 쓴다.
- 도구 주석은 서버가 정한다. 도구는 읽기 전용이 아니라고 말할 방법이 없다.
- 64 KiB 상한은 `tools/call`, `resources/read`, `prompts/get`에 적용한다.
  목록은 빌드가 정하므로 제외한다. 넘친 `tools/call`은 `isError`, 나머지는 `-32603`이다.
- 목록은 한 번에 다 준다. cursor를 발급하지 않으므로 받은 cursor는 모두 `-32602`다.
- 시간 상한은 협조 방식이다. 도구는 컨텍스트가 끝나면 돌아와야 한다.
  돌아오지 않는 호출은 버리지 않고 슬롯을 계속 잡는다.
- 입력이 끝나면 시작한 호출을 `ShutdownGrace`(2초)까지 기다려 응답을 쓰고 남은 것은 취소한다.
  파이프로 요청을 넣고 바로 닫아도 응답을 받는다. 컨텍스트 종료와 스트림 실패에는 기다리지 않는다.
- `mcp` 명령은 노드에 묻지 않으므로 DB의 체인을 확인하지 않는다. 체인 바이너리는 경고를 남긴다.
- 색인 명령처럼 halt latch가 있으면 시작하지 않는다.

## RED와 GREEN

RED는 구현 전 코드에서 돌렸다. `pkg/mcp`는 컴파일 실패였고 명령은 `unknown command "mcp"`였다.
컴파일 실패는 동작을 보이지 못하므로 구현 뒤에 코드를 일부러 망가뜨려 테스트가 실패하는지 확인했다.
핸드셰이크 검사, 이전 개정의 `-32002`, 취소 억제, 중복 id, 응답 상한, 중복 이름, 막힌 출력 닫기다.
마지막 것은 처음에 통과해서 테스트를 고쳤다.

GREEN에서 `ping`의 빈 `result`가 빠지는 결함을 테스트가 잡아 고쳤다.

## 리뷰 뒤에 고친 것

- 줄 길이는 끝의 `\n` 하나와 `\r` 하나만 빼고 잰다. 전에는 `\r`만 이어지는 입력을 상한 없이 담았다.
- 입력이 끝난 뒤 시작한 호출의 응답을 쓴다. 전에는 어느 응답이 나올지 일정하지 않았다.
- 요청 id는 JSON으로 256바이트까지 받는다. 넘으면 `id` 없는 `-32600`이다.
- 1024바이트를 넘는 uri는 `error.data`에서 뺀다. 자르면 다른 uri로 읽히므로 통째로 뺐다.
- `mcp` 명령은 `SIGPIPE`를 무시한다. 닫힌 표준 출력은 쓰기 실패가 되어 DB를 닫고 코드 1로 끝난다.
- `2026-07-28`의 모든 결과에 `_meta`의 `serverInfo`를 넣는다. 이전 개정의 응답은 그대로다.
- `supportedVersions`와 `-32022`의 `supported`에는 `2026-07-28`만 넣는다.
  `_meta`에 이전 개정을 적어 보낼 수 없기 때문이다.
- 프롬프트 메시지의 role이 `user`나 `assistant`가 아니면 로그를 남기고 `-32603`으로 답한다.

고치지 않은 것도 있다. 읽지 못한 메시지는 알림이었을 수 있어도 `id` 없이 답한다. BOM은 허용하지 않는다.

## P7-10에 넘기는 것

- 호출 한도(quota) 자리는 만들지 않았다. 한도 거부는 `isError`인 도구 결과로 답한다.
  도구는 `Tool` 래퍼로 할 수 있다. 리소스와 프롬프트는 어떻게 거부할지 그때 정해야 한다.

### 리뷰 수정의 RED와 GREEN

고치기 전 코드에서 새 테스트를 돌렸다. `TestLineLimit`, `TestEndOfInputAnswersStartedCalls`,
`TestOnlyEndOfInputWaits`(쓰기 실패), `TestLongIDAndURIAreNotRepeated`, `TestPromptRole`,
`TestServerInfoOnEveryCurrentResult`, `TestModernSequence`, `TestModernEnvelopeErrors`가 실패했다.
`TestMCPOverStdio`는 `signal: broken pipe`로 실패했다. 고친 뒤 모두 통과한다.
`TestServerInfoKeepsResultMeta`는 새 함수를 부르므로 고친 뒤에 더했다.

기존 동작의 빈틈을 메운 테스트는 고치기 전에도 통과한다. 조건을 하나씩 없애 실패하는지 확인했다.
`drain`의 `ctx.Done` 하나는 없애도 실패하지 않는다. 컨텍스트가 끝나면 호출도 취소되어 결과가 같다.

## 확인하지 않은 것

- 명세 원문을 이 작업에서 직접 읽지 않았다. 지시에 적힌 2026-12-30 확인 내용을 따랐다.
- 실제 MCP 클라이언트를 연결하지 않았다.
- `TestMCPOverStdio`는 `INDEXER_TEST_POSTGRES`가 있어야 돈다.
  `scripts/test-postgres.sh`의 기본 패키지 목록에는 `cmd/cli`가 없다.
