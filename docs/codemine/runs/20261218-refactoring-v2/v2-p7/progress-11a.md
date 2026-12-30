# P7-11 A 진행 기록: 첫 도구, 리소스, 프롬프트

2026-12-30에 [plan.md](plan.md) §5.3, §5.4와 [checklist.md](checklist.md)의 P7-11 가운데 첫 부분을 구현했다.
두 전송이 읽기 전용 도구 5개, 리소스 2개, 프롬프트 2개를 서빙한다. 새 의존성은 없다.
사용법은 [API 안내](../../../../API.md#7-mcp)에 있다.

## 바뀐 것

- `pkg/mcp/tools`(새 패키지): 도구, 리소스, 프롬프트. 저장소 포트와 `pkg/ai`만 쓴다.
- `pkg/app/mcp.go`: `addMCPTools` 한 곳에서 등록한다. stdio와 HTTP가 같이 쓴다.
- `pkg/ai`: 조회별 2초 제한, 다른 블록의 receipt 제외, 빈 DB의 높이 0, `Flow.Fit`, `CutUntrusted`
- `pkg/mcp`: 프롬프트가 인자 값을 거절하는 `ErrInvalidArguments`(`-32602`)

## 설계 결정과 이유

- 객체 하나는 24 KiB가 아니라 20 KiB까지다. 결과는 객체와 글로 두 번 실리고 글은 다시 이스케이프한다.
  따옴표가 많으면 객체 1바이트가 응답에서 3바이트까지 된다. 24 KiB는 64 KiB를 넘는다.
- 응답 상한이 낮으면 객체 상한은 (상한 - 2 KiB)의 3분의 1이다.
- 목록은 앞에서부터 남기고 뺀 개수를 적는다. 이진 탐색으로 들어가는 가장 긴 앞부분을 고른다.
- bundle의 로그와 호출은 번갈아 채운다. 한쪽이 많아도 다른 쪽이 사라지지 않는다.
- 자금 흐름은 `Flow.Fit`이 깊은 간선부터 자른다. 남은 간선이 닿지 않는 노드도 빼고 `left_out`에 `answer_size`로 적는다.
- dossier는 항목 예산이 4096바이트 아래가 되면 이유를 말하고 거절한다.
- 호출은 64개까지 읽는다. 실행 모드가 아니거나 수집하지 않은 블록이면 `not_collected`다.
- 모르는 개수는 0으로 적지 않고 필드를 뺀다(`log_count`, `calls.total`, `tx_count`).
- `indexer.mode: declared`에서는 두 전송 모두 시작하지 않는다. 그런 DB에는 블록의 트랜잭션이 없기 때문이다.
  API 프로세스의 설정에 그 값이 없으면 알 수 없으므로, 가스를 쓴 빈 블록은 `transactions_state: not_collected`로 답한다.
- `mcp.max_answer_bytes`의 최솟값을 1024에서 4096으로 올렸다. 그 아래에서는 bundle의 고정 부분이 들어가지 않는다.
- snapshot 없이는 높이보다 위의 블록과 트랜잭션을 `found: false`로 답한다.
  receipt의 블록 해시가 트랜잭션과 다르면 `receipt_state: not_recorded`로 답한다.
- ABI 리소스는 등록한 ABI를 먼저 읽고, 없으면 검증 결과의 ABI를 읽는다.
  항목마다 JSON 글을 `untrusted` 값으로 감싼다. JSON 목록이 아니거나 1 MiB를 넘으면 앞부분만 보인다.
- 프롬프트의 지시문은 고정이다. 인자는 형식을 확인한 뒤 프로그램이 다시 쓴 값을 JSON으로만 싣는다.

## 검증

- 구현 전 코드에서 `tools/list`가 비어 PostgreSQL 프로세스 테스트가 실패했다.
  receipt 섞임, 빈 DB, 프롬프트 거절 테스트도 실패를 먼저 확인했다.
- `TestMCPToolsOfAnAPIProcess`는 API 프로세스를 띄워 도구, 리소스, 프롬프트를 `POST /mcp`로 호출한다.
  노드 앞의 계수 프록시가 호출 동안 요청 0건을 확인한다.
- `TestAnswersFitAtTheWorst`는 따옴표만 있는 글로 두 시대의 응답 크기를 확인한다.
- `testdata/specs.json`이 게시하는 도구, 리소스, 프롬프트 명세를 고정한다.

## 검토에서 고친 것

- 선언형으로 색인한 DB에서 트랜잭션이 있는 블록을 0건으로 답했다. 위의 두 방법으로 막았다.
- 조회 시간 제한을 읽기마다 확인하는 `TestEveryReadIsBounded`와, 체인 코인 컨트랙트가 도구까지 전달되는지 보는
  `TestMCPToolsKnowTheCoinContract`를 더했다.
- PostgreSQL이 답하지 않는 상태 `outside_coverage`를 뺐다.

## 남은 것

- 도구 5개와 리소스 4개, 프롬프트 2개는 P7-11의 뒤 작업이다.
- 실행 모드의 DB에서 호출을 읽는 경로의 저장소 테스트는 가짜 저장소로 한다. 검토에서 PostgreSQL로 한 번 확인했다.
