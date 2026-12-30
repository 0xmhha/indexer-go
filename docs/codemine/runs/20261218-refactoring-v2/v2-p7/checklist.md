# V2-P7 체크리스트

[plan.md](plan.md)를 따른다. 항목 하나가 커밋 하나 크기다. 구현 서브에이전트는 끝낸 항목을 `progress.md`에 옮겨 적는다.
모든 항목은 RED 테스트를 먼저 쓰고 실패를 확인한 뒤 고친다.

## 착수 전 (모든 하위 작업 공통)

- [ ] 사용자가 [plan.md](plan.md)의 열린 질문 1~8에 답했다.
- [x] MCP 명세 최신 개정을 확인하고 plan.md §6.1의 가정을 갱신했다(2026-12-30, `2026-07-28`).
- [x] MCP SDK 사용 여부가 결정됐다(자체 구현, [roadmap.md](../roadmap.md)). 새 의존성은 사용자 승인 뒤에만 `go.mod`에 들어간다.
- [ ] 설계서 정정 9건이 설계서에 반영됐다(plan.md §3).
- [ ] 선행 Phase(plan.md §7.1)의 진행 상태를 확인했다.

## P7-1 `pkg/anomaly` 코어 (선행 없음)

- [x] RED: `Finding` 생성자가 `chain_id`, `block_number`, `block_hash` 중 하나라도 비면 거부한다.
- [x] RED: 같은 입력의 `ID`가 실행마다 같다. 시각과 순서가 `ID`에 들어가지 않는다.
- [x] `Finding`, `EvidenceRef`, `AnomalyCategory`(typed const), `Severity`, 고정소수점 `Score`.
- [x] `Detector` 인터페이스, `BlockAnalysisView`(읽기 전용 값 타입, DB 핸들 없음).
- [x] `Registry` 인스턴스(전역 등록 없음). 중복 ID는 생성 시 오류.
- [x] 결정성 하네스: 고루틴 수와 맵 순서 시드를 바꿔 두 번 돌려 바이트 비교. Go는 맵 순서의 시드를 정할 수 없어 실행을 41번 반복하는 것으로 대신한다([progress-1.md](progress-1.md)).
- [x] `doc.go`, exported 식별자 doc comment, `goleak` TestMain.

## P7-2 규칙 감지기 A

플래시론 감지기는 아직 어느 작업에도 없다. 풀 집합과 로그에서 읽은 교환 금액이 필요하다.
P7-2를 시작할 때 로그만으로는 부족하다고 정했다. 이유와 필요한 것은 [progress-2.md](progress-2.md) §3에 있다.

- [x] RED: 무제한 `Approval` 다중 피해자 스윕 픽스처가 미탐지다.
- [x] Approval 스윕 감지기와 음성 픽스처(정상 승인).
- [x] 긴급 정지, 대량 Mint, 프록시 `Upgraded`(EIP-1967) 감지기.
- [x] 각 감지기 양성·음성 table-driven 테스트, 오류 경로(잘린 로그, 알 수 없는 토픽).
- [x] 감지기는 입력 로그를 방어적으로 파싱한다(길이 검사 뒤 슬라이싱).

## P7-3 규칙 감지기 B와 통계 기준선

- [x] RED: 4블록 깊이 Reorg와 실패율 90% 블록이 미탐지다.
- [x] Reorg 깊이, 실패 tx 비율, WBFT 참여율 감지기.
- [x] 고정소수점 EWMA와 z-score(`float64` 없음). 0 분산, 빈 윈도우, 오버플로 경계 테스트.
- [x] 기준선을 쓰는 대량 전송 급등 감지기와 양성·음성 테스트.
- [x] 기준선을 높이 N으로 되돌리는 연산과 테스트.
- [x] dev/holdout 픽스처 디렉터리 분리와 보고 도구. 보고는 게이트에 연결하지 않는다.

규칙의 임계값, 빈틈, 픽스처 보고 결과는 [progress-3.md](progress-3.md)에 있다.

## P7-4 저장

- [ ] RED: 존재하지 않는 `block_hash`를 가리키는 증거 저장이 성공한다.
- [ ] 마이그레이션 `anomalies`, `anomaly_evidence`(번호 방식은 열린 질문 6). `TestEveryTableIsUndoTracked`를 통과한다.
- [ ] `port` 인터페이스(읽기와 쓰기를 분리), PostgreSQL 구현. Pebble은 미지원 오류를 돌려준다.
- [ ] 증거 무결성 검사(조상 관계, 행 존재). 증거는 추가만 된다.
- [ ] 포트 계약 테스트 추가. 의도적으로 망가뜨린 스토어가 계약을 실패시키는 것도 확인한다.
- [ ] 모든 SQL 파라미터 바인딩. 정적 SQL 가드 테스트 통과.

## P7-5 워커와 Reorg 무효화 (Phase 5 선행)

- [ ] RED: Reorg로 사라진 블록의 이상이 `active`로 남는다.
- [ ] projection 체크포인트와 커밋 신호를 쓰는 워커. 자체 커서 없음.
- [ ] `reorg` 이벤트 처리와 주기 조정. 두 번 실행해도 같은 결과(멱등).
- [ ] 무효화와 같은 트랜잭션에서 `anomaly.reorg_invalidated` outbox 기록. 코덱 등록.
- [ ] `visible_height` 이하만 읽고 노출한다.
- [ ] 새 동시성 케이스만 `GOMAXPROCS=1 go test -race -count=200 -run`.
- [ ] `ingest`/`all`에 새 연결을 더하지 않았음을 풀 상한 테스트로 확인.

## P7-6 CEL 윈도우 함수 (Phase 3B 선행)

- [x] RED: `windowAvg`를 쓰는 식이 현재 환경에서 컴파일되지 않는다.
- [x] `anomalyEnv` 분리. `expressionEnv`와 알림 동작 스냅샷은 바뀌지 않는다.
- [x] `windowAvg`, `zScore`, `txCountInWindow`. 지표 허용 목록 열거형.
- [x] 윈도우 크기를 비용 추정에 반영. 상한 1,000 블록. 초과 식 등록 거부.
- [x] 읽기 높이를 평가 블록 높이로 고정(같은 입력 같은 결과).
- [x] 전용 LRU 컴파일 캐시. `indexer_dry_run_cel`용 무캐시 평가기. 도구 연결은 P7-11이 한다([progress-6.md](progress-6.md)).
- [x] 알림 fast 경로에서 윈도우 함수를 쓰는 식이 등록 시 거부된다.

## P7-7 `pkg/ai` 격리와 예산 (선행 없음)

- [x] RED: 제어문자와 2 KiB 문자열이 그대로 응답에 들어간다.
- [x] `Untrusted` 타입: C0/C1, 양방향 제어, 제로폭 문자 제거, UTF-8 경계 절단(1 KiB).
- [x] JSON 래퍼 `untrusted_onchain_data`, `truncated`.
- [x] 응답 타입을 훑어 `string` 필드를 거부하는 리플렉션 테스트.
- [x] 예산 직렬화: 우선순위 절단, 같은 입력 같은 결과, `truncated`와 버린 개수.
- [x] fuzz: 임의 바이트 입력에서 패닉 없음, 출력은 유효한 UTF-8과 JSON.

## P7-8 `AgentDataFacade` (Phase 3B 선행)

- [x] RED: 깊이 4 요청이 그대로 실행된다.
- [x] 자금 흐름 그래프: `maxDepth<=3`, `maxEdges<=100`, 정렬된 노드와 간선, 순환 처리.
- [x] 도시에: 잔액, 활동, 주요 토큰, 최근 이상. 10,000 tx 주소에서 64 KiB 이내. 주요 토큰은 보유량이 아니라 읽은 구간의 전송으로 고른다([progress-8.md](progress-8.md)).
- [x] `AgentEnricher` 인터페이스만 정의(구현 호출 없음).

## P7-9 MCP 코어와 stdio

2026-12-30에 명세 개정(`2026-07-28`)에 맞춰 항목을 고쳤다. 기록은 [progress-9.md](progress-9.md)에 있다.

- [x] RED: `indexer mcp` 명령이 없다. 핸드셰이크도 버전도 없는 `tools/call`은 거부된다.
- [x] JSON-RPC 2.0 코어(배치 거부, 잘못된 id, 알 수 없는 메서드 오류 코드).
- [x] 개정을 모르는 dispatcher와 시대별 adapter(`2026-07-28`, `2025-11-25`, `2025-06-18`).
- [x] 도구·리소스·템플릿·프롬프트 레지스트리, 입력 스키마 검증, `readOnlyHint`.
- [x] stdio 전송: 줄 단위 프레이밍, 로그는 stderr만, 취소, EOF에서 종료, 크기 상한.
- [x] `indexer mcp --config` 하위 명령(`cmd/cli`). 도움말 스냅샷(`testdata/help.txt`)을 갱신한다.
- [x] stdio 모드가 읽기 전용 DB 연결만 열고 노드 클라이언트를 만들지 않는다(API 프로세스와 달리).
- [x] 고루틴 종료 경로, `goleak`.

## P7-10 Streamable HTTP, 인증, 쿼터

- [x] RED: 키 없는 `/mcp` 요청이 통과한다.
- [x] POST만 받고 `application/json`만 쓴다. SSE와 `Mcp-Session-Id`는 없다(2026-12-30).
- [x] `MCP-Protocol-Version`, `Mcp-Method`, `Mcp-Name` 헤더를 본문과 대조한다. 어긋나면 `-32020`.
- [x] `Origin` 검증. 허용 목록 없는 Origin은 거부.
- [x] `agent_read` 스코프 필수. 스코프 없는 키 403, 모르는 키 401, 키 없음 401. `?api_key=` 거부.
- [x] 키별 쿼터: 분당 호출, 동시 2, 응답 64 KiB. 하드 상한은 설정으로 못 올린다. SQL 2초는 `pkg/query`에 이미 있고 도구가 붙는 P7-11에서 확인한다.
- [x] 키별 상태 맵 LRU 상한.
- [x] 새 동시성 케이스 `GOMAXPROCS=1 go test -race -count=200 -run`.

## P7-11 도구, 리소스, 프롬프트, 설정

- [ ] 도구 10종 연결. `indexer_query_relational`은 `QuerySpec`만 받는다. 7종은 연결했다([progress-11a.md](progress-11a.md), [progress-11b.md](progress-11b.md)).
- [x] 도구의 구조화 결과는 본문 텍스트에도 실린다. 64 KiB 안에 두 벌이 들어가게 예산을 잡는다.
- [ ] 리소스 6종, 프롬프트 4종. 프롬프트는 온체인 문자열을 직접 보간하지 않는다. 리소스 3종과 프롬프트 3종은 연결했다([progress-11a.md](progress-11a.md), [progress-11b.md](progress-11b.md)).
- [x] `mcp.*` 설정. `mcp.enabled` 기본 `false`. `ingest` 역할에서 `enabled: true`면 시작을 거부한다.
- [x] MCP 전체 동시 쿼리 상한 `max(1, MaxConns/2)`.
- [x] AST 테스트: `pkg/mcp`, `pkg/ai`가 `internal/rpcproxy`, `internal/client`, `pkg/rpcpool`을 import하지 않는다.
- [x] `docs/CONFIG.md`, `docs/API.md`에 MCP 절 추가. 링크 검사 통과.

## P7-12 검증

- [ ] 두 전송에서 현행 개정과 이전 개정의 MCP 표준 시퀀스 통과(2026-12-30).
- [ ] SEC-12: 악성 토큰명, 래퍼 구조, 쓰기 도구 0건.
- [ ] 변이 요청 403, 응답 상한, SQL 2초 취소.
- [ ] MCP 호출 중 노드 목 서버 RPC 요청 수 0.
- [ ] 결정성, Reorg 무효화, 증거 무결성, 규칙 감지기 테스트 통과.
- [ ] holdout 보고서(정밀도, 재현율, 오탐률)를 `validation.md`에 기록했다. 게이트가 아님을 명시.
- [ ] `go test -race ./pkg/anomaly/... ./pkg/ai/... ./pkg/mcp/...`, `make test-ci-postgres-short`.
- [ ] `validation.md`에 검증하지 않은 범위를 적었다(LLM 추론 품질, 실제 노드, 운영 부하).
