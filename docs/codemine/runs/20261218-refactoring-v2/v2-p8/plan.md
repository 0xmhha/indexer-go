# V2-P8: Frontend 가이드, 기계 판독 스펙, 종합 자격

기준 main `1d6f8eed13d281355dd34e40d5e2e8302b3f622b`, 브랜치 `docs/v2-implementation-specs`.
상위 정본은 [설계서 §5.9, §6, §7 Phase 8](../../../../analysis/refactoring-v2-design.md)과
[검증서 §3 Phase 8, §4.7, §7](../../../../analysis/refactoring-v2-verification.md)이다.

이 문서는 구현 문서다. 이번 차수에서는 구현하지 않는다. 사용자가 검토한 뒤 다음 차수에 구현한다.

**재확인.** 작성 기준은 main `1d6f8ee`다. 2026-12-22에 main `9b0b1223`에서 사실을 다시 확인해 낡은 문장을 고쳤다. 설계, 열린 질문, 추천은 바꾸지 않았다. 줄 번호는 구현 전에 다시 확인한다.

## 1. 목적

프론트엔드 개발자가 백엔드 Go 소스를 읽지 않고 연동할 수 있게 한다. 세 가지를 만든다.

- `docs/frontend/` 가이드 묶음(Diátaxis 네 분면).
- `make dump-api-specs`가 만드는 기계 판독 스펙 네 종(OpenRPC JSON, GraphQL SDL, OpenAPI 3.1, AsyncAPI 3.0)과 CI 드리프트 0 검사.
- 깨진 프론트엔드 문서 26건의 1:1 마이그레이션 표와 문서 예제 실행 테스트(`TestFrontendGuideSnippets`).

마지막에 전 계층 종합 자격(`full=true`)을 한 번 실행하고 결과를 기록한다.

## 2. 현재 코드에서 확인한 사실

HEAD(`1d6f8ee`)에서 파일을 열어 확인했고, `9b0b1223`에서 바뀐 행을 고쳤다.

| 주제 | 확인한 사실 | 위치 |
| --- | --- | --- |
| `known-invalid.txt` 개수 | 주석을 뺀 항목이 **26건**이다. 설계서와 검증서의 27은 틀렸다. | `pkg/app/testdata/frontend/known-invalid.txt`(`grep -vc '^#'` → 26) |
| 26건의 분포 | `aa.ts` 15, `module.ts` 2, `address-indexing.ts` 2, `rpcProxy.ts` 1, `system-contracts.ts` 6. 합 26. | 같은 파일 |
| 프론트엔드 문서 수 | `documents.json`은 137개 항목(파일과 문서 쌍)이다. 검증서의 "137개 오퍼레이션"은 항목 수이며, 한 문서에 오퍼레이션이 둘 이상일 수 있어 오퍼레이션 수와 같다고 확인하지 못했다. | `pkg/app/testdata/frontend/documents.json` |
| 문서는 고정 사본 | `documents.json`은 다른 저장소(`indexer-frontend`)의 문서를 얼린 사본이다. `-update`로만 갱신하고 경로는 `INDEXER_FRONTEND_DIR`이다. | `pkg/app/frontend_test.go:115-121` |
| 검증 규칙 | 목록에 있는데 동작하면 실패하고, 목록에 없는데 안 되면 실패한다. | `pkg/app/frontend_test.go:25-29`, `known-invalid.txt` 머리말 |
| 기존 이전 안내 | `docs/FRONTEND_MIGRATION.md`가 이미 있다. AA 필드 대응 표 4행, 일반 안내, 요청 상한 안내("Limits a client can hit")가 있고 26건 전수 표는 아니다. | `docs/FRONTEND_MIGRATION.md` |
| API 안내의 코드 참조 | `docs/API.md`가 "인자·반환 형식은 `pkg/api/jsonrpc`와 체인별 method 등록 코드를 확인한다"고 안내한다. | `docs/API.md:97` |
| REST 안내의 코드 참조 | "상세 인자·범위·오류 동작은 ... `internal/api/rest`를 확인한다". | `docs/API.md:87` |
| 스키마 스냅샷 형식 | 스냅샷은 `Type.field(args): Type` 줄 형식이다. GraphQL SDL이 아니다. 모든 옵션을 켠 스키마의 스냅샷(`graphql-schema-full.txt`)도 있다(V2-P0-1). | `pkg/app/testdata/api/graphql-schema.txt:1-3`, `graphql-schema-full.txt` |
| JSON-RPC 스냅샷 | 메서드 이름만 있다. 인자와 반환 스키마가 없다. | `pkg/app/testdata/api/jsonrpc-methods.txt` |
| 스냅샷 빌드 방식 | 이 바이너리의 운영 배선으로 만든다. 체인 패키지가 링크되면 확장을 등록한다. 내성(introspection) 쿼리를 쓴다. | `pkg/app/api_snapshot_test.go:21-30` |
| REST 경로 표 | 경로별 파라미터 표(`param{name, kind, required}`)가 코드에 있다. OpenAPI의 원천으로 쓸 수 있다. | `internal/api/rest/rest.go:93-172` |
| WS 메시지 | 알림 스트림 메시지 타입(`StreamMessage`)이 구조체로 있다. | `internal/notifications/streams.go:30-41` |
| 구독 변수 | `fromSequence`는 필드 인자가 아니라 구독 처리기의 변수다. 스키마에 나타나지 않는다. | `docs/API.md:135`, `pkg/api/graphql/subscription.go:62` |
| OpenRPC | 없다. `rpc.discover`, `/openrpc.json`은 코드에 없다. Phase 6이 만든다. | `grep -ri openrpc pkg internal` 결과 없음 |
| `/v2/...` | 없다. `/v2/rpc`, `/v2/ws/stream`은 Phase 6 산출물이다. 현행은 `/rpc`, `/graphql/ws`, `/v1/subscriptions/stream`, `/ws`다. | `pkg/api/server.go:325`, `docs/API.md` |
| `/ws` | 이벤트를 받지 않는 허브다. 구독 경로로 안내하지 않는다. | `docs/API.md:139`, `CLAUDE.md` |
| 문서 CI 분류 | `docs/` 아래 `.md`, 이미지만 문서 전용이다. `.json` 스펙 파일은 문서 전용이 아니다. 따라서 스펙 파일만 고친 PR도 코드 검사를 돈다. | `scripts/ci_scope.py:19-24` |
| 링크 검사 | `scripts/check_docs.py`가 상대 링크와 앵커를 검사한다. | `scripts/check_docs.py:1-40` |
| 종합 자격 명령 | `make test-race`, `make test-postgres`, `make test-examples`가 있다. 전체 회귀는 `workflow_dispatch`의 `full=true`다. | `Makefile:103,141,145`, `.github/workflows/ci.yml:1-12` |
| 문서 인덱스 | `docs/README.md`가 프론트엔드 연동을 `FRONTEND_MIGRATION.md`로 안내한다. | `docs/README.md:108` |

## 3. 설계서·검증서 정정 사항

설계서와 검증서 본문은 이 라운드에서 고치지 않았다. 사용자 검토 뒤에 반영한다.

1. **27이 아니라 26이다.** `MIGRATION_27.md`, "27개 깨진 쿼리 전수", "27/27", "기존 4/27 누락"은 모두 26 기준으로 고친다. 파일 이름은 `MIGRATION.md`로 한다(숫자를 이름에 넣으면 항목이 바뀔 때 이름이 거짓이 된다). "기존 4/27"의 출처는 `FRONTEND_MIGRATION.md`의 표 4행(AA 필드)으로 짐작하나 확인하지 못했다.
2. **26건은 백엔드가 "해소"할 수 없다.** 검증서 §4.7은 "`known-invalid.txt` 27건 전수 해소"를 게이트로 둔다. 그러나 `documents.json`은 다른 저장소 문서의 얼린 사본이고, 목록의 22건은 프론트엔드가 이름을 잘못 쓰거나 없는 필드를 요구한 것이다(`known-invalid.txt` 머리말). 목록을 비우려면 프론트엔드가 문서를 고치고 `-update`로 사본을 갱신해야 한다. 그 작업은 보류 항목(`open-items.md` EXT-03)이다.
   - 게이트(필수): 26건 모두가 `MIGRATION.md`에 1:1로 있고 빠지거나 남는 줄이 없다.
   - 보고 지표(비게이트): `known-invalid.txt`의 남은 줄 수. 0이 아니어도 실패가 아니다.
   - 백엔드가 바꿀 수 있는 것은 5건뿐이다(동적 컨트랙트 등록 질의·변이 4건과 구독 1건, §5.3). 이는 Phase 6의 `ContractVerifier` 연결 결과를 따른다.
3. **OpenRPC는 Phase 6 없이는 만들 수 없다.** 현재는 메서드 이름 목록뿐이고 인자·반환 스키마가 없다(`jsonrpc-methods.txt`). 가짜 스키마를 손으로 쓰면 드리프트 검사의 의미가 없다. OpenRPC 산출은 Phase 6의 `MethodSpec`에 의존한다.
4. **스냅샷은 SDL이 아니다.** GraphQL SDL은 새 출력기가 필요하다. 기존 스냅샷을 대체하지 않는다. 둘 다 둔다.
5. **`/v2/...` 경로는 Phase 6 이후의 이름이다.** 가이드는 현행 경로를 쓰고 `/v2` 절은 Phase 6가 끝난 뒤 쓴다. 설계서 §5.9의 의사결정 트리는 현행 경로 기준과 v2 기준을 나눠 적는다.
6. **`FRONTEND_MIGRATION.md`와 겹친다.** 설계서는 이 파일을 언급하지 않는다. 새 `docs/frontend/`가 생기면 안내가 둘이 된다. `FRONTEND_MIGRATION.md`는 `docs/frontend/README.md`와 `MIGRATION.md`로 안내하는 짧은 문서로 줄이고 내용을 옮긴다(열린 질문 2).
7. **`docs/frontend/specs/` 위치.** 설계서는 스펙 위치를 말하지 않는다. 이 문서는 `docs/frontend/specs/`로 정한다(§5.2).
8. **종합 자격에는 `make test-slo`가 빠져 있다.** 검증서 Phase 8 행의 명령에 SLO가 없다. 설계서 §7은 "SLO·동시성200"을 말한다. `make test-slo`를 포함할지 정해야 한다(열린 질문 5).

## 4. 범위

### 4.1 범위 안

- `docs/frontend/` 문서 묶음과 인덱스·링크 정리.
- `make dump-api-specs`, 스펙 출력기 네 종, 체크인 스펙, 드리프트 검사.
- `MIGRATION.md`와 대응 검사.
- `TestFrontendGuideSnippets`.
- 종합 자격 실행과 `validation.md`.

### 4.2 범위 밖

- `indexer-frontend` 저장소 수정(보류, EXT-03). 이 저장소의 사본만 다룬다.
- 새 API 기능. 문서와 스펙은 Phase 6까지 구현된 동작만 기술한다.
- 실제 노드 접속, 배포, 추가 성능 측정(HOLD). 종합 자격은 오프라인 `testchain`과 일회용 PostgreSQL만 쓴다.
- 브라우저 UI 테스트, 외부 사이트 게시.

## 5. 설계

### 5.1 `docs/frontend/` 구성 (Diátaxis)

네 분면을 파일에 대응시킨다. 설계서의 여섯 파일을 유지하되 분면을 명시한다.

| 분면 | 파일 | 독자가 할 일 |
| --- | --- | --- |
| Tutorial | `QUICKSTART_TS.md` | 5분 안에 블록 목록을 화면에 띄운다. |
| How-to | `GRAPHQL_AGGREGATION.md`, `WEBSOCKET_STREAMING.md`, `JSONRPC_AND_OPENRPC.md` | 탐색기 화면 하나를 만든다. 끊긴 스트림을 복구한다. |
| Reference | `specs/*`(자동 생성), `ERRORS.md`, `CHEATSHEET.md` | 필드, 에러 코드, 스칼라 규약을 찾는다. |
| Explanation | `README.md`(프로토콜 선택), `CONCEPTS.md`(Reorg, 최종성, 커서, 부분 커버리지) | 왜 이렇게 동작하는지 이해한다. |
| 전환 | `MIGRATION.md` | 깨진 쿼리 26건을 고친다. |

`ERRORS.md`, `CHEATSHEET.md`, `CONCEPTS.md`는 설계서에 없는 추가 파일이다. 설계서가 `README.md`에 몰아 넣은 에러 코드와 스칼라 규약을 Reference로 분리한 것이다. 사용자가 원하지 않으면 `README.md`에 합친다(열린 질문 3).

**작성 원칙(설계서 §5.9).**

- 첫 화면에서 10초 안에 프로토콜을 고르는 의사결정 트리를 둔다. 현행 경로와 Phase 6 이후 경로를 열로 나눈다.
- 점진적 공개: 빠른 시작, 레시피, 엣지 케이스(Reorg, 역압), 레퍼런스 순서.
- 한 문서에서 한 개념은 한 용어로 쓴다(`BigInt`, `Hash`, `Address`, 커서).
- 모든 코드 스니펫은 실행해서 확인한 것만 넣는다(§5.4).
- 확인하지 못한 것은 "확인 못 했다"고 쓴다. 예: 특정 프론트엔드 라이브러리 버전 호환성.
- 내부 티켓 번호, 사내 URL, 비밀값을 쓰지 않는다. 예제 키는 `YOUR_API_KEY` 같은 자리표시자다.
- 가이드는 `docs/API.md:97`, `docs/API.md:87`의 "코드를 확인하라" 문장을 스펙 링크로 바꾼다.

**현행 동작만 쓰는 항목(Phase 6 전에 쓸 수 있는 것).** GraphQL 집계, `/graphql/ws` 재개(`streamSequence` → `fromSequence`), `SLOW_SUBSCRIBER`와 `SEQUENCE_TOO_OLD` 복구, REST ETag, 알림 스트림, 멀티체인 경로(`/chains/{id}/...`), `scannedThrough` 해석. 이 절은 Phase 6을 기다리지 않는다.

**Phase 6 뒤에 쓰는 항목.** `rpc.discover`, `/v2/rpc`, `/v2/ws/stream`, v1→v2 전환, 브라우저 WS 티켓 인증, OpenRPC 타입 생성. 파일 안에 "Phase 6 이후" 절로 비워 두고 체크리스트에서 따로 추적한다.

### 5.2 스펙 산출 (`make dump-api-specs`)

**방식.** 기존 골든 패턴을 따른다. `pkg/app`의 테스트가 스펙을 만들고 `-update`가 있으면 파일을 쓴다. `make dump-api-specs`는 `go test ./pkg/app -run TestAPISpecs -update`를 감싼다. `-update` 없이 돌리면 체크인 파일과 비교한다. 이 비교가 곧 CI 드리프트 검사다. 기존 `make test-ci-short`(`Makefile:87-90`)가 이미 `pkg/app`을 돌리므로 별도 CI 단계가 필요 없다. 이 테스트는 10초 미만이어야 하며 `-short`에서 건너뛰지 않는다.

장점은 새 CI 단계와 새 도구 모듈이 없다는 것이다. 단점은 `-update`를 잊으면 CI에서 처음 알게 된다는 것이다. `make dump-api-specs`와 PR 안내에 적는다. 대안인 별도 `cmd/dump-api-specs`는 단계와 코드가 늘어 채택하지 않았다.

**위치와 파일.** `docs/frontend/specs/<profile>/`. 프로필은 바이너리별 배선이 다르므로(스냅샷이 "이 바이너리의 운영 배선"으로 만든다, `api_snapshot_test.go:21`) 일반 EVM, StableNet, Arc 세 벌이다. 세 벌이 너무 크면 일반 EVM 한 벌과 체인 확장 차이만 두는 방식을 쓴다(열린 질문 4).

| 파일 | 원천 | 비고 |
| --- | --- | --- |
| `graphql.sdl` | 내성 쿼리 결과를 SDL로 출력 | 새 출력기. 스칼라, 인자 기본값, enum, 설명을 포함. 정렬된 순서. |
| `openapi.json` | `internal/api/rest/rest.go:93-172`의 경로·파라미터 표 | OpenAPI 3.1. 응답은 `data`/`errors` 래퍼와 ETag/Cache-Control 헤더. |
| `asyncapi.json` | `/graphql/ws`(graphql-transport-ws 메시지), `/v1/subscriptions/stream`(`StreamMessage`) | AsyncAPI 3.0. 오류 코드와 close 코드(1008) 포함. |
| `openrpc.json` | Phase 6의 `MethodSpec` / `rpc.discover` 결과 | Phase 6 전에는 만들지 않는다. |

**형식.** JSON(들여쓰기 2칸, 키 정렬)으로 쓴다. YAML을 쓰면 직렬화 순서와 줄 바꿈이 도구마다 달라져 드리프트가 생긴다. 새 외부 패키지를 더하지 않는다. 필요한 JSON 조립은 표준 라이브러리로 한다.

**결정성.** 맵 순회는 키를 정렬한다. 시각, 버전 문자열, 절대 경로, 호스트 이름을 넣지 않는다. `info.version`은 스펙 스키마 버전이고 빌드 버전이 아니다(빌드 버전을 넣으면 커밋마다 diff가 난다).

**스펙 자체의 유효성.** 출력기가 만든 파일이 해당 규격에 맞는지는 외부 검증기 없이 확인해야 한다. 최소한 (a) JSON으로 파싱된다, (b) 필수 최상위 키가 있다, (c) GraphQL SDL은 `graphql-go`의 파서로 파싱된다(`pkg/app/frontend_test.go:13-14`가 같은 파서를 이미 쓴다), (d) `$ref`가 모두 해석된다. 규격 전체 검증은 하지 못한다. 외부 검증기를 쓰려면 새 의존성이 필요하므로 열린 질문 6이다.

**원천과 문서의 일치.**

- `openapi.json`의 경로·파라미터가 라우터 등록과 같음을 테스트한다. 라우터에 있는데 표에 없거나 그 반대면 실패한다.
- `asyncapi.json`의 메시지 타입이 코드의 상수와 같음을 테스트한다(예: `StreamNotification`, `StreamLagging`).
- GraphQL SDL의 타입·필드 집합이 기존 `graphql-schema.txt`와 같음을 테스트한다. 두 산출물이 같은 내성 결과에서 나오므로 어긋나면 출력기 버그다.

### 5.3 `MIGRATION.md` 26건

현행 26건은 세 종류다.

| 종류 | 건수 | 내용 | 해결 방법 |
| --- | --- | --- | --- |
| 이름이 바뀐 필드 | 16 | AA 15건과 `rpcProxy.ts` 1건의 필드 이름 | 프론트엔드가 현행 이름으로 바꾼다. 대응은 `FRONTEND_MIGRATION.md`와 스키마에서 찾는다. |
| 인자·응답 형태가 다른 것 | 5 | `GetDepositMintProposals`, `GetERC20Transfer`, `GetERC721Transfer`, `GetListModuleStats`, `GetModuleEventCount` | 인자와 필드를 바꾼다. 경우에 따라 필드가 없어 대체 질의가 필요하다. |
| 서비스되지 않는 것 | 5 | 동적 컨트랙트 등록 질의·변이 4건(`RegisterContract`, `UnregisterContract`, `GetRegisteredContracts`, `GetRegisteredContract`)과 구독 `DynamicContractEvents` 1건 | 현행 백엔드는 등록 서비스를 배선하지 않는다. 대체 경로가 있는지 구현 때 확인하고 없으면 "미제공"으로 쓴다. |

위 분류의 건수 16/5/5는 이 라운드에서 `known-invalid.txt` 주석을 읽고 나눈 초안이다. 정확한 분류(특히 인자와 필드가 함께 바뀐 항목의 경계)는 구현 때 실제 에러 메시지와 스키마로 항목마다 확인해 확정한다. 합계 26은 확인한 값이다. 분류 건수의 합은 16+5+5=26이다.

**표 형식.** 항목마다 한 행: 파일, 오퍼레이션 이름, 현행 에러 메시지, Before 문서(요약), After 문서, 비고(응답 필드 변화, 페이지네이션 방식 차이, 서비스 불가 사유). After 문서는 스키마에 대해 실제로 유효성 검증을 통과해야 한다(§5.4의 테스트가 확인).

**대응 검사(`TestFrontendMigrationTable`).** 세 가지를 확인한다.

1. `known-invalid.txt`의 모든 `파일 오퍼레이션` 키가 `MIGRATION.md` 표에 정확히 한 번 있다.
2. 표에 있는데 `known-invalid.txt`에 없는 행은 "해소됨"으로 표시됐을 때만 허용한다.
3. 표의 After 문서가 현행 스키마에서 유효하다(서비스 불가 항목은 제외하고 사유를 표시).

### 5.4 `TestFrontendGuideSnippets`

문서의 코드 블록을 추출해 테스트 서버에서 실행한다.

- 표시 규칙: 실행할 블록 앞 줄에 주석 `<!-- snippet: <id> kind=graphql|jsonrpc|rest -->`를 둔다. 표시가 없는 블록은 실행하지 않고 개수만 센다. 설명용 의사 코드가 실행되지 않게 하기 위해서다.
- 서버: `pkg/app/apptest` 하네스로 `pkg/testchain`의 결정적 체인을 색인하고 실제 라우터를 띄운다(`CLAUDE.md`의 End-to-end 절). 외부 네트워크를 쓰지 않는다.
- 변수 치환: 문서의 자리표시자(`<BLOCK_HASH>`, `<ADDRESS>`)는 테스트 체인의 고정 값으로 치환한다. 치환표는 테스트 코드에 한 곳에 둔다.
- 검증: GraphQL은 스키마 유효성에 더해 실제로 실행해 `errors`가 비었는지 본다. JSON-RPC는 응답에 `error`가 없는지 본다. REST는 200과 ETag를 본다.
- 응답 예시가 문서에 있으면 키 구조(필드 이름과 타입)만 비교한다. 값은 비교하지 않는다. 값은 체인마다 다르다.
- 스니펫이 하나도 추출되지 않으면 실패한다(문서가 비어 테스트가 통과하는 일을 막는다).
- 문서 전용 PR에서도 이 테스트가 돌아야 가이드와 서버가 어긋나지 않는다. 그러나 문서 전용 PR은 Go 검사를 건너뛴다(`ci_scope.py`). 따라서 `docs/frontend/*.md`가 바뀌면 이 테스트만 돌리는 좁은 단계를 CI에 더할지 정해야 한다(열린 질문 7).

### 5.5 CI와 링크

- `scripts/check_docs.py`의 대상에 `docs/frontend/`가 이미 포함되는지 구현 때 확인한다. 상대 링크와 앵커 오류 0건.
- `docs/README.md`에 `docs/frontend/` 진입 항목을 더하고 `FRONTEND_MIGRATION.md`를 새 위치로 안내한다.
- `CLAUDE.md`, `AGENTS.md`의 문서 참조는 이 작업의 범위에서 고치지 않는다. 필요하면 오케스트레이터가 정한다.
- `.json` 스펙 파일은 문서 전용이 아니므로(`ci_scope.py:19-24`) 스펙만 바뀐 PR도 코드 검사를 돈다. 이 동작은 바꾸지 않는다. 드리프트 검사가 거기서 돈다.

### 5.6 종합 자격 (`full=true`)

한 번의 명시적 실행이다. 반복 스트레스는 기본 PR 경로에 넣지 않는다(`CLAUDE.md`).

1. 모든 앞선 Phase가 머지된 main을 기준으로 한다.
2. `workflow_dispatch`에서 `full=true`로 CI를 한 번 돌린다(`ci.yml:1-12`).
3. 로컬 보강: `make test-race`, `make test-postgres`, `make test-examples`. 각 명령의 통과/실패/Skip 수를 기록한다.
4. 문서: `python3 -B scripts/check_docs.py`, `python3 -B -m unittest discover -s verification -p 'test_ci_*.py'`.
5. 불변 계약 INV-1~INV-8 회귀 매트릭스(검증서 §2)를 한 번 확인한다.
6. 포함 여부를 정할 것: `make test-slo`, 동시성 200회 캠페인(§7.1).

`validation.md`에는 검증서 §7.1의 다섯 요소(소스 SHA와 tree SHA, 명령과 환경 변수, 통과/실패/Skip 수와 Skip 사유, RED→GREEN 증거, 증명하지 않은 범위)를 쓴다. 이 자격은 HOLD 항목(`OPS-01`~`OPS-06`, `PERF-01`)과 LLM 추론 품질을 대체하지 않는다(검증서 §7.2).

## 6. 선행 조건과 먼저 할 수 있는 일

| 의존 | 영향 |
| --- | --- |
| Phase 6 (OpenRPC, `/v2`, WS 티켓, DataLoader) | `openrpc.json`, `JSONRPC_AND_OPENRPC.md`의 v2 절, 일부 `WEBSOCKET_STREAMING.md` |
| Phase 7 | `anomaly.*` 이벤트와 MCP 절을 가이드에 더할지 결정(열린 질문 8) |
| Phase 3B | 스키마 변경이 있으면 스펙과 스니펫이 바뀐다. 3B 뒤에 최종 갱신 |

**Phase 6 없이 지금 할 수 있는 것.**

- P8-1: `docs/frontend/` 뼈대와 현행 동작 문서(`README.md`, `QUICKSTART_TS.md`, `GRAPHQL_AGGREGATION.md`, `WEBSOCKET_STREAMING.md`, `CONCEPTS.md`).
- P8-2: `MIGRATION.md`와 대응 검사. 현행 스키마만 있으면 된다.
- P8-3: GraphQL SDL, OpenAPI, AsyncAPI 출력기와 `make dump-api-specs`.
- P8-4: `TestFrontendGuideSnippets`(GraphQL과 REST 스니펫부터).

Phase 6 뒤에 하는 것은 `openrpc.json`, JSON-RPC 문서의 v2 절, 최종 종합 자격이다.

## 7. 하위 작업 (PR 단위)

| ID | 내용 | 선행 | 규모 |
| --- | --- | --- | --- |
| P8-1 | `docs/frontend/` 뼈대, `README.md`(결정 트리), `CONCEPTS.md`, `CHEATSHEET.md`, `ERRORS.md`, 인덱스·링크 정리 | 없음 | 중 |
| P8-2 | `QUICKSTART_TS.md`, `GRAPHQL_AGGREGATION.md`, `WEBSOCKET_STREAMING.md`(현행 동작) | P8-1 | 중 |
| P8-3 | `MIGRATION.md` 26행, `TestFrontendMigrationTable`, `FRONTEND_MIGRATION.md` 정리 | 없음 | 중 |
| P8-4 | `TestFrontendGuideSnippets` 하네스와 기존 문서 스니펫 표시 | P8-2 | 중 |
| P8-5 | GraphQL SDL 출력기, `TestAPISpecs`, `make dump-api-specs`, 체크인 스펙 | 없음 | 중 |
| P8-6 | OpenAPI 3.1과 AsyncAPI 3.0 출력기, 원천 일치 테스트 | P8-5 | 중 |
| P8-7 | `openrpc.json` 산출과 `JSONRPC_AND_OPENRPC.md`, v2 절 | Phase 6 | 중 |
| P8-8 | CI·`ci_scope.py` 보강(필요 시), `docs/README.md` 연결, 스펙 PR 안내 | P8-5 | 소 |
| P8-9 | 종합 자격 실행과 `validation.md` | 전부, 모든 앞선 Phase | 대(실행) |

P8-1~P8-6은 문서와 테스트, 출력기이므로 서로 다른 PR이다. 가이드 문서 PR은 Go 코드를 바꾸지 않는다.

## 8. RED와 GREEN

### 8.1 게이트

1. `make dump-api-specs` 후 `git diff --exit-code docs/frontend/specs`가 0 diff이고, `-update` 없는 `TestAPISpecs`가 통과한다.
2. `TestFrontendMigrationTable`: `known-invalid.txt` 26건이 표와 1:1이다. 누락 0, 중복 0.
3. `TestFrontendDocuments`는 그대로 통과한다. 항목 수 변화는 보고만 한다.
4. `TestFrontendGuideSnippets`: 표시된 스니펫이 모두 통과한다. 추출 0개면 실패.
5. `python3 -B scripts/check_docs.py` 오류 0건. `verification/test_ci_*.py` 통과.
6. 종합 자격(§5.6)이 모두 통과하고 Skip 사유가 기록돼 있다.

### 8.2 RED

| RED | 현행 동작 |
| --- | --- |
| `TestAPISpecs`가 `docs/frontend/specs/`의 파일을 요구 | 파일 없음으로 실패(컴파일 후 실행 RED) |
| 표에 없는 `known-invalid` 항목 | `MIGRATION.md`가 없어 26건 모두 누락 |
| 스니펫 추출 0개 | `docs/frontend/`가 없어 실패 |
| 라우터에 경로를 하나 더하고 `rest.go` 표는 그대로 | OpenAPI 일치 테스트가 실패해야 함 |
| 스키마에 필드를 하나 더하고 스펙을 안 고침 | 드리프트 테스트가 실패해야 함 |

### 8.3 명령

```
make dump-api-specs
go test -count=1 ./pkg/app -run 'TestAPISpecs|TestFrontendDocuments|TestFrontendMigrationTable|TestFrontendGuideSnippets'
python3 -B scripts/check_docs.py
python3 -B -m unittest discover -s verification -p 'test_ci_*.py'
make test-race && make test-postgres && make test-examples      # P8-9, full=true 실행과 함께
```

새 동시성 코드는 이 Phase에 없다. 스니펫 테스트가 서버를 띄우므로 `goleak`이 켜진 패키지(`pkg/app`)의 종료 정리를 지킨다.

## 9. 불변 계약 확인

| 계약 | 이 Phase에서 지키는 방법 |
| --- | --- |
| INV-1, INV-2 | 코드 변경이 없다. 스펙 출력기는 라우터와 스키마만 읽고 DB와 노드를 만들지 않는다(스니펫 테스트는 `testchain`과 일회용 DB). |
| INV-6 | 문서의 예제 SQL, 키, DSN은 자리표시자다. |
| INV-8 | 외부 저장소 수정, 실제 노드 접속, 추가 성능 측정을 하지 않는다. |
| Golden/Snapshot | `graphql-schema.txt`, `jsonrpc-methods.txt`, `keyspace.txt` 기댓값을 바꾸지 않는다. 새 스펙 파일만 더한다. |

## 10. 열린 질문 (판단이 필요한 것)

1. **26건 "해소"의 정의.** 목록을 비우려면 외부 `indexer-frontend` 문서를 고쳐야 한다(보류 EXT-03). 이번 게이트를 "표 1:1, 누락 0"으로 한정하고 남은 줄 수는 보고만 해도 되는가?
   추천: 그렇게 한다. 백엔드 저장소가 외부 저장소 상태를 보증할 수 없다(`FRONTEND_MIGRATION.md`도 같은 입장이다).
2. **`FRONTEND_MIGRATION.md`의 운명.** 새 `docs/frontend/`로 합치고 짧은 안내 문서로 남길까, 그대로 두고 둘을 상호 링크할까?
   추천: 짧은 안내 문서로 줄이고 링크를 유지한다. 기존 링크가 깨지지 않는다.
3. **추가 파일.** `CONCEPTS.md`, `CHEATSHEET.md`, `ERRORS.md`를 따로 둘까, `README.md` 하나에 합칠까?
   추천: 따로 둔다. 레퍼런스는 찾아보는 문서라 튜토리얼과 섞이면 길어진다. 단점은 파일이 늘고 링크 유지 비용이 생긴다.
4. **스펙 단위.** 프로필(일반 EVM, StableNet, Arc)마다 세 벌을 체크인할까, 일반 한 벌과 확장 차이만 둘까?
   추천: 세 벌. 프론트엔드는 하나의 체인만 쓰는 경우가 많고 diff 규칙이 단순하다. 단점은 파일 크기와 PR diff가 커진다.
5. **종합 자격 범위.** `make test-slo`와 동시성 200회 캠페인을 이 자격에 포함할까?
   추천: `make test-slo`는 포함, 200회 반복은 이번 Phase의 새 동시성 코드가 없으므로 제외. 단 이전 Phase들이 남긴 200회 증거가 있는지 `validation.md`에서 확인만 한다. `test-slo`는 약 4분이 걸린다.
6. **스펙 유효성 검증기.** OpenAPI/AsyncAPI 규격 검증에 외부 라이브러리(새 의존성)를 쓸까, 자체 구조 검사만 할까?
   추천: 자체 구조 검사로 시작. 의존성은 공급망 검토가 필요하고 이 Phase의 가치에 비해 크다. 단점은 규격 위반을 놓칠 수 있다.
7. **문서 전용 PR의 스니펫 검사.** `docs/frontend/*.md` 변경 PR에서 `TestFrontendGuideSnippets`만 도는 좁은 CI 단계를 더할까? 지금 정책은 문서 전용 PR이 Go를 돌리지 않는다.
   추천: 더한다. 가이드가 서버와 어긋나는 것이 이 Phase가 막으려는 문제다. 단점은 CI 설정 변경이 생긴다.
8. **Phase 7 내용을 가이드에 넣을까.** 이상 감지 이벤트와 MCP는 프론트엔드 독자에게 해당하는가?
   추천: 이상 경보 구독만 `WEBSOCKET_STREAMING.md`에 넣고 MCP는 넣지 않는다. MCP는 에이전트 개발자 대상이다.
