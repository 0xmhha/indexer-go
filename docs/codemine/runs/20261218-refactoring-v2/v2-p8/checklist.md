# V2-P8 체크리스트

[plan.md](plan.md)를 따른다. 항목 하나가 커밋 하나 크기다. 구현 서브에이전트는 끝낸 항목을 `progress.md`에 옮겨 적는다.
테스트와 출력기는 RED를 먼저 쓰고 실패를 확인한 뒤 고친다. 문서 PR은 Go 코드를 바꾸지 않는다.

## 착수 전

- [ ] 사용자가 [plan.md](plan.md)의 열린 질문 1~8에 답했다.
- [ ] 설계서·검증서 정정 8건이 반영됐다(27 → 26, `MIGRATION_27.md` → `MIGRATION.md` 등).
- [x] `known-invalid.txt` 항목 수를 다시 센다(`grep -vc '^#'`). 26이 아니면 plan.md 숫자를 먼저 고친다.
- [ ] Phase 6 진행 상태를 확인한다(P8-7, P8-9의 선행).

## P8-1 `docs/frontend/` 뼈대

- [x] `README.md`: 10초 프로토콜 결정 트리(현행 경로만. Phase 6 이후 열은 뺐다, progress-1 참고), 인증(공개, API 키), 멀티체인 경로 규칙, 에러와 부분 커버리지 처리 원칙.
- [x] `CONCEPTS.md`: Reorg, 최종성, 불투명 커서, `scannedThrough`, 부분 커버리지(빈 결과와 미수집 구분).
- [x] `CHEATSHEET.md`: `BigInt`, `Hash`, `Address`, 타임스탬프, 커서 규약 한 장.
- [x] `ERRORS.md`: `QUERY_TOO_DEEP`, `QUERY_TOO_COMPLEX`, `UNAUTHENTICATED`, `SLOW_SUBSCRIBER`, `SEQUENCE_TOO_OLD`, `RESUME_UNSUPPORTED`, JSON-RPC `-32001` 등 코드별 원인과 조치. 코드는 소스에서 확인한 것만 쓴다.
- [x] `docs/API.md:87,97`의 "코드를 확인하라" 문장을 `docs/frontend/`와 스펙 링크로 바꾼다.
- [x] `docs/README.md`에 진입 항목 추가. `FRONTEND_MIGRATION.md` 안내를 새 위치로 연결(열린 질문 2 결정에 따름).
- [x] 비밀값, 내부 URL, 티켓 번호가 없다. 예제 키는 자리표시자다.
- [x] `python3 -B scripts/check_docs.py` 오류 0건.

## P8-2 현행 동작 가이드

- [ ] `QUICKSTART_TS.md`: TypeScript, 코드 생성기, GraphQL 쿼리 하나로 블록 목록. 확인하지 못한 라이브러리 버전은 "확인 못 했다"고 쓴다.
- [ ] `GRAPHQL_AGGREGATION.md`: 블록 상세, 주소 개요, 토큰과 잔액과 전송, 체인 확장 프래그먼트, 복잡도 예산(`max_depth` 15, `max_complexity` 5000) 계산법.
- [ ] `WEBSOCKET_STREAMING.md`: `streamSequence` → 스냅샷 → `fromSequence = 위치 + 1` 재개 순서, `SLOW_SUBSCRIBER`와 `SEQUENCE_TOO_OLD` 복구, Reorg 시 UI 되돌림, 알림 스트림 인증.
- [ ] 각 문서의 첫 문장이 문서의 요지다. 한 개념은 한 용어로 쓴다.
- [ ] 문서에 `/ws` 허브를 구독 경로로 안내하지 않는다(`docs/API.md:139`).

## P8-3 마이그레이션 표

- [x] RED: `TestFrontendMigrationTable`이 `MIGRATION.md` 부재로 26건 누락을 보고한다.
- [x] `MIGRATION.md` 26행: 파일, 오퍼레이션, 현행 에러, Before 요약, After 문서, 비고.
- [x] 분류(이름 변경, 인자·응답 변경, 미제공)를 항목마다 에러 메시지와 스키마로 확인해 확정한다. 확정 건수는 2/14/10이고 plan.md를 고쳤다.
- [x] After 문서가 현행 스키마에서 유효하다는 것을 테스트가 확인한다.
- [x] 서비스되지 않는 10건은 사유와 대체 경로 유무를 명시한다. 대체 경로를 추측하지 않는다.
- [x] 표 행과 `known-invalid.txt` 키가 1:1. 누락 0, 중복 0.
- [x] `TestFrontendDocuments` 기댓값과 `known-invalid.txt`를 바꾸지 않는다(남은 줄 수는 보고만).
- [x] `FRONTEND_MIGRATION.md` 정리와 기존 링크 유지.

## P8-4 `TestFrontendGuideSnippets`

- [ ] RED: 스니펫 추출 0개일 때 실패하는 테스트를 먼저 쓴다.
- [ ] 표시 규칙 `<!-- snippet: <id> kind=... -->`와 추출기. 표시 없는 블록은 실행하지 않고 개수만 센다.
- [ ] `apptest` 하네스와 `testchain`으로 실제 라우터 기동. 외부 네트워크 없음.
- [ ] 자리표시자 치환표를 한 곳에 둔다.
- [ ] GraphQL: 유효성 검증 후 실행, `errors` 비어 있음. REST: 200과 ETag. JSON-RPC: `error` 없음.
- [ ] 응답 예시는 키 구조만 비교한다.
- [ ] 서버 종료 정리와 `goleak` 통과.
- [ ] 기존 문서의 스니펫에 표시를 단다.

## P8-5 GraphQL SDL과 스펙 골격

- [ ] RED: `TestAPISpecs`가 체크인 파일 없이 실패한다.
- [ ] 내성 결과 → SDL 출력기(정렬, 스칼라, enum, 인자 기본값, 설명).
- [ ] SDL을 `graphql-go` 파서로 파싱해 오류 0건.
- [ ] SDL 타입·필드 집합이 `graphql-schema.txt`와 같다는 일치 테스트.
- [ ] `make dump-api-specs`(= `go test ./pkg/app -run TestAPISpecs -update`).
- [ ] 프로필별 출력 위치 `docs/frontend/specs/<profile>/`(열린 질문 4 결정에 따름). 시각, 빌드 버전, 절대 경로를 넣지 않는다.
- [ ] `-update` 없는 실행이 체크인 파일과 바이트 단위로 같다.
- [ ] 테스트가 10초 미만이고 `-short`에서 건너뛰지 않는다.

## P8-6 OpenAPI 3.1과 AsyncAPI 3.0

- [ ] RED: 라우터에 경로를 더하고 표를 안 고치면 일치 테스트가 실패한다.
- [ ] `internal/api/rest/rest.go:93-172` 경로·파라미터 표에서 `openapi.json` 생성. 응답 래퍼, ETag, `Cache-Control`.
- [ ] `/v1/...` 경로 집합이 라우터 등록과 같다는 테스트.
- [ ] `asyncapi.json`: `/graphql/ws`(graphql-transport-ws 메시지), `/v1/subscriptions/stream`(`StreamMessage` 타입, `lagging`, close 1008).
- [ ] 메시지 타입 상수와 스펙 일치 테스트.
- [ ] 최소 구조 검사: JSON 파싱, 필수 최상위 키, `$ref` 해석(열린 질문 6 결정에 따름).
- [ ] 외부 검증 라이브러리를 `go.mod`에 더하지 않았다.

## P8-7 OpenRPC (Phase 6 선행)

- [ ] Phase 6 `MethodSpec`과 `rpc.discover` 결과를 원천으로 `openrpc.json` 생성.
- [ ] 메서드 이름 집합이 `jsonrpc-methods.txt`와 같다.
- [ ] `JSONRPC_AND_OPENRPC.md`: `rpc.discover`, v1→v2 전환, 표준 `eth_*`와 체인 확장 메서드.
- [ ] `WEBSOCKET_STREAMING.md`와 `README.md`의 Phase 6 이후 절을 채운다(브라우저 WS 티켓, `/v2/rpc`, `/v2/ws/stream`).
- [ ] 새 스니펫에 표시를 달고 `TestFrontendGuideSnippets`가 통과한다.

## P8-8 CI와 연결

- [ ] `check_docs.py`가 `docs/frontend/`를 검사하는지 확인한다.
- [ ] 문서 전용 PR에서 스니펫 테스트를 도는 좁은 단계 여부를 결정대로 구현한다(열린 질문 7). 변경하면 `verification/test_ci_*.py`를 갱신한다.
- [ ] `.json` 스펙만 바뀐 PR이 코드 검사를 도는 것을 `ci_scope` 테스트로 확인한다.
- [ ] PR 템플릿이나 `CONTRIBUTING.md`에 "API 변경 시 `make dump-api-specs`" 안내를 한 줄 더한다.

## P8-9 종합 자격 (모든 앞선 Phase 머지 뒤)

- [ ] 기준 SHA와 tree SHA를 기록한다. 깨끗한 main 동기화를 확인한다.
- [ ] `workflow_dispatch` `full=true`를 한 번 실행하고 run 식별자와 결과를 기록한다.
- [ ] `make test-race`: 통과/실패/Skip 수.
- [ ] `make test-postgres`: 통과/실패/Skip 수.
- [ ] `make test-examples`: 모듈별 결과.
- [ ] `python3 -B scripts/check_docs.py`, `python3 -B -m unittest discover -s verification -p 'test_ci_*.py'`.
- [ ] `make test-slo` 포함 여부를 결정대로 실행(열린 질문 5).
- [ ] INV-1~INV-8 회귀 매트릭스(검증서 §2) 확인.
- [ ] Skip 사유를 모두 적었다.
- [ ] `validation.md`에 검증서 §7.1의 다섯 요소를 썼다.
- [ ] 증명하지 않은 범위를 명시했다: HOLD(`OPS-01`~`OPS-06`, `PERF-01`), LLM 추론 품질, 실제 노드와 피어, 외부 `indexer-frontend` 상태.
