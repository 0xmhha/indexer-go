# V2-P7: 이상 감지, AI Agent, MCP

기준 main `1d6f8eed13d281355dd34e40d5e2e8302b3f622b`, 브랜치 `docs/v2-implementation-specs`.
상위 정본은 [설계서 §5.7, §5.8 TB-5, §5.9, §6, §7 Phase 7](../../../../analysis/refactoring-v2-design.md)과
[검증서 §3 Phase 7, §4.6, §5 SEC-12, §7](../../../../analysis/refactoring-v2-verification.md)이다.

이 문서는 구현 문서다. 이번 차수에서는 구현하지 않는다. 사용자가 검토한 뒤 다음 차수에 구현한다.

**재확인.** 작성 기준은 main `1d6f8ee`다. 2026-12-22에 main `9b0b1223`에서 사실을 다시 확인해 낡은 문장을 고쳤다. 설계, 열린 질문, 추천은 바꾸지 않았다. 줄 번호는 구현 전에 다시 확인한다.

## 1. 목적

온체인 이상 행위를 결정적으로 감지해 저장하고, 외부 LLM 에이전트가 읽기 전용으로 조회하게 한다.
세 묶음으로 나눈다.

- `pkg/anomaly`: 감지기, 결과 저장, Reorg 무효화.
- `pkg/ai`: 에이전트용 데이터 요약. 토큰 예산, 자금 흐름 그래프, 온체인 문자열 격리.
- `pkg/mcp`: MCP 서버. Streamable HTTP와 stdio. 읽기 전용 도구, 리소스, 프롬프트.

수집 경로(`pool4`, `part2`, RPC5, writer)에는 아무 부하도 주지 않는다. 이것이 모든 설계 판단의 기준이다.

## 2. 현재 코드에서 확인한 사실

HEAD(`1d6f8ee`)에서 파일을 열어 확인했고, `9b0b1223`에서 바뀐 행을 고쳤다.

| 주제 | 확인한 사실 | 위치 |
| --- | --- | --- |
| 신규 패키지 | `pkg/anomaly`, `pkg/ai`, `pkg/mcp`, `pkg/query`, `pkg/projection`이 없다. `internal/projection`에는 `summary.go` 하나뿐이다. | `ls pkg internal/projection` |
| 인프라 감시 | `internal/nativeobserve`는 빌려 온 관측값을 검증하는 패키지다. 온체인 행위와 무관하다. 같은 계열로 `vmobserve`, `nativealerts`, `nativemonitor`, `monitorpredicate`가 있다. | `internal/nativeobserve/types.go:1-2` |
| CEL 환경 | 변수는 `block.*`, `chain.id`, `tx.*`, `log.*`, `event.<arg>`뿐이다. 함수는 `bigCmp`뿐이다. DB를 읽는 함수가 없다. | `internal/notifications/expression.go:134-156` |
| CEL 비용 | 등록 시점에 비용을 추정하고(`sizeBound`), 실행은 `CostLimit(100_000)`으로 끊는다. 식 길이 상한은 2048이다. | `expression.go:48-60,160-191` |
| CEL 캐시 | 컴파일 결과는 전역 LRU이고 상한은 4,096이다(`maxExpressionCache`, `internal/lru`). Phase 0에서 바뀌었다. | `internal/notifications/expression.go`(`expressionCache`) |
| CEL 평가 시점 | 알림의 fast 경로는 `BlockTap`으로 블록이 저장되기 전에 평가한다. | `pkg/fetch/fetcher_events.go:59-63`, `CLAUDE.md`(notifications) |
| API 키 | 키는 `map[string]string`(키 → 라벨)이다. 라벨에 스코프를 준다(`api.key_scopes`, 없으면 `notify_write`). `agent_read`는 상수만 있고 강제하는 곳이 없다. `api.enable_api_key_auth`는 기본 `false`다. | `internal/api/middleware/scope.go`, `internal/config/api.go`, `pkg/api/config.go` |
| 키 해석 | 키 없음은 통과하고, 모르는 키는 401이다. 키는 헤더, `?api_key=`, Bearer에서 읽는다. | `auth.go:95-129` |
| 역할 | `all`, `ingest`, `api` 세 가지다. `projection` 역할은 없다. | `internal/config/indexer.go:81-84` |
| api 역할 제약 | PostgreSQL만 된다. 멀티체인 모드는 `all`만 된다. | `internal/config/validate.go`(`validateNode`) |
| api 역할 기동 | DB를 읽기 전용으로 열고도 노드 RPC 클라이언트를 만들고 `testConnection`을 호출한다. | `pkg/app/role.go`(`apiNodeSteps`) |
| API 예약 연결 | 읽기 전용 스토어와 `MaxConns<4` 풀은 예약을 하지 않는다(`return nil, nil`). | `pkg/storage/postgres/query_reader.go:35-37` |
| 쓰기 가능 접두사 | 읽기 전용 스토어도 `WritablePrefixes`로 지정한 KV만 쓴다. | `pkg/storage/postgres/store.go:50-52` |
| CLI | 루트 명령이 색인을 하고 하위 명령은 `resume-check`, `version`뿐이다. | `cmd/cli/commands.go:35` |
| 이벤트 | `EventTypeReorg`가 있고 `events.RegisterCodec`으로 코덱을 등록한다. | `pkg/events/types.go:31`, `codec.go:38-40` |
| 알림 스트림 | `/v1/subscriptions/stream`은 키 라벨이 없으면 401, `notify_write` 스코프가 없으면 403이다. | `pkg/api/subscription_stream.go` |
| 스키마 수 | 설계서는 "78개 테이블"이라 쓴다. 마이그레이션의 `CREATE TABLE` 고유 이름은 grep으로 77개다. 파티션과 조건부 생성을 구분하지 못했으므로 차이는 확인 못 했다. | `pkg/storage/postgres/migrations/` |

## 3. 설계서 정정 사항

구현 전에 설계서를 고쳐야 할 곳이다. 설계서 본문은 이 라운드에서 고치지 않았다. 사용자 검토 뒤에 반영한다.

1. **API 예약 연결 전제가 api 역할에서는 성립하지 않는다.**
   설계서 INV-1은 `query_reader.go:24-51`을 근거로 "API 예약 1커넥션"을 든다.
   그러나 읽기 전용 스토어는 예약하지 않는다(`query_reader.go:35-37`).
   MCP는 api 역할에서 돌므로 예약이 없다. MCP가 풀을 독점하지 못하도록 MCP 전용 동시성 상한을 코드로 둔다(§7.4).
2. **`/chains/{id}/mcp`는 api 역할에서 열 수 없다.**
   멀티체인 모드는 `node.role: all`만 허용한다(`internal/config/validate.go`의 `validateNode`).
   설계서는 MCP를 api 역할에서 돌리면서 멀티체인 경로도 약속하므로 서로 부딪힌다.
   이번 문서는 체인당 api 프로세스 하나를 기본으로 하고, 멀티체인 경로는 `all` 역할에서만 열린다고 정한다. 결정은 열린 질문 1이다.
3. **api 역할은 노드 RPC 클라이언트를 이미 가진다.**
   `apiNodeSteps`의 client 단계와 connection 단계가 `initClient`와 `testConnection`을 부른다(`role.go`). `bootstrapSteps`가 api 역할에서 이 단계를 고른다.
   "MCP는 RPC5를 호출하지 않는다"는 약속은 프로세스에 클라이언트가 없다는 뜻이 아니다. MCP 의존성 그래프에 `rpcproxy`와 `client`를 넣지 않고 AST 테스트로 막는다(§7.4).
4. **`projection` 역할이 없다.**
   설계서는 "별도 `node.role: api`/`projection` 프로세스"를 말하지만 `projection` 역할은 코드에 없다(`internal/config/indexer.go:81-84`).
   이상 감지 워커는 쓰기를 하므로 api 역할(읽기 전용)에서 돌 수 없다. Phase 5가 만드는 projection 실행 위치를 쓴다. 그 전에는 `all`/`ingest`에서만 연다.
5. **"Streamable HTTP/SSE"는 전송 방식을 둘로 읽게 한다.**
   MCP 명세에서 독립 HTTP+SSE 전송은 2024-11-05 방식이고 Streamable HTTP가 대체했다. 구현 대상은 Streamable HTTP 하나다. SSE는 그 안에서 응답을 스트리밍하는 수단일 뿐이다. 명세 버전은 §6에 가정으로 적었다.
6. **CEL 윈도우 함수는 알림 fast 경로에서 쓸 수 없다.**
   fast 경로는 블록이 커밋되기 전에 평가한다(`fetcher_events.go:59-63`). 이때 DB를 읽는 함수는 커밋되지 않은 데이터를 보거나 빈 윈도우를 본다.
   윈도우 함수는 이상 감지 전용 환경에서만 선언하고 알림 환경(`expressionEnv`)에는 넣지 않는다(§5).
7. **`MIGRATION_27.md`가 아니라 26건이다.** Phase 8 문서에서 다룬다.
8. **"78개 테이블"** 은 위 표처럼 확인 못 했다. 문서에는 숫자를 쓰지 않는다.
9. **`agent_read` 스코프의 강제 지점이 없다.** Phase 0의 인증 작업(`v2-p0-3`)이 스코프 모델과 `agent_read` 상수를 만들었다. 강제는 MCP(Phase 7) 몫이다. MCP 구현은 그 모델에 의존한다.

## 4. 범위

### 4.1 범위 안

- `pkg/anomaly`(감지기 인터페이스, 규칙·통계 감지기, 저장, Reorg 무효화, 이벤트).
- 이상 감지용 CEL 확장(윈도우 함수).
- `pkg/ai`(`AgentDataFacade`, 토큰 예산 직렬화, 자금 흐름 그래프, 온체인 문자열 격리).
- `pkg/mcp`(전송 두 가지, 도구·리소스·프롬프트, 인증·쿼터).
- `indexer mcp` 하위 명령.

### 4.2 범위 밖

- 외부 LLM 호출, LLM SDK, 모델 추론 품질 평가(검증서 §7.2). 코어는 LLM을 부르지 않는다.
- `AgentEnricher` SPI 구현. 인터페이스 정의까지만 하고 기본 구현은 없다.
- MCP 쓰기 도구, 쓰기 리소스, RPC 호출 도구.
- Go CL 감지기(슬래싱, 미스드 슬롯). Phase 4가 `cl_*` 테이블을 만든 뒤에 추가한다.
- 실제 노드 연결, 피어, 배포, 운영 GC, 추가 성능 측정(HOLD).
- 알림 서비스(`internal/notifications`)의 동작 변경.

## 5. 설계

### 5.1 `pkg/anomaly`

**결과 모델.** `Finding`은 감지기 한 번의 판정 하나다.

- `DetectorID`, `DetectorVersion`, `Category`, `Severity`, `Score`(고정소수점 정수).
- `ChainID`, `BlockNumber`, `BlockHash`. 세 값은 필수이고 하나라도 비면 생성자가 거부한다.
- `Subject`(주소 또는 트랜잭션 해시), `Evidence []EvidenceRef`.
- `ID`: `sha256(detector_id, detector_version, chain_id, block_hash, subject, rule_key)`의 앞 16바이트. 시각, 순서, 프로세스 상태는 넣지 않는다.

**결정성 규칙.**

1. `time.Now`, `rand`를 쓰지 않는다. 필요한 시각은 블록 헤더 시각이다. 감지 시각이 필요하면 `Clock`을 주입하고 `ID`와 점수에는 쓰지 않는다.
2. 점수와 통계는 `float64`를 쓰지 않는다. 6자리 고정소수점 `int64`와 `math/big`을 쓴다. 플랫폼마다 부동소수점 결과가 다를 수 있기 때문이다.
3. 맵 순회 결과는 키를 정렬한다. 증거 목록은 `(kind, ref)` 순으로 정렬한다.
4. 기준선(`RollingBaseline`)은 입력 블록 시퀀스의 함수다. 같은 시퀀스를 다시 먹이면 같은 상태가 된다. 상태는 높이 N 시점으로 되돌릴 수 있어야 한다(Reorg).

**인터페이스.** 설계서의 `Detector`를 따른다. 두 가지를 바꾼다.

- `AnalyzeBlock`의 입력 `BlockAnalysisView`는 읽기 전용 값 타입이다. DB 핸들을 넣지 않는다. 감지기가 DB를 읽어야 하면 뷰가 미리 채운 필드만 쓴다. 감지기 단위 테스트가 DB 없이 돌아야 하기 때문이다.
- 등록은 전역 `Register()`가 아니라 `Registry` 인스턴스에 한다. 중복 ID는 생성 시 오류다.

**내장 감지기(카탈로그).** 규칙 기반이 게이트 대상이고 통계 기반은 보고 대상이다.

| 감지기 | 종류 | 입력 | 선행 조건 |
| --- | --- | --- | --- |
| 플래시론 + 다중 풀 이탈 | 규칙 | 한 tx의 로그, 풀 잔액 변화 | `dex.pools`, `token.transfers` |
| 무제한 Approval 스윕 | 규칙 | `Approval` 로그 | `token.transfers` |
| 긴급 정지, 대량 Mint, 프록시 `Upgraded` | 규칙 | 시스템 컨트랙트 로그, EIP-1967 이벤트 | `stablenet.system_contracts` |
| 비정상 깊이 Reorg | 규칙 | `reorg` 이벤트의 깊이 | 없음 |
| 실패 tx 비율 급등 | 규칙(임계) | 블록의 영수증 상태 | 없음 |
| WBFT 참여율 하락, 라운드 변경 급증 | 규칙 | WBFT 서명 통계 | `stablenet.wbft` |
| 대량 전송 급등 | 통계(EWMA, z-score) | 토큰별 윈도우 | `token.transfers` |

샌드위치/MEV 패턴과 이중 제안 징후는 이번 범위에서 뺀다. 오탐 비용이 크고 검증 픽스처 설계가 아직 없다. 필요하면 사용자 결정 뒤에 추가한다.

**저장.** 마이그레이션 두 테이블.

- `anomalies`: `id`, `chain_id`, `block_number`, `block_hash`, `detector_id`, `detector_version`, `category`, `severity`, `score`, `subject`, `status`, `created_height`, `invalidated_at_height`.
- `anomaly_evidence`: `anomaly_id`, `seq`, `kind`, `ref_block_hash`, `ref_key`, `payload`(jsonb, 상한).

설계서는 `invalidated_by_reorg` 불리언을 쓴다. 이 문서는 `status`(`active`, `invalidated_by_reorg`)와 `invalidated_at_height`를 쓴다. 불리언과 같은 뜻이면서 이후 상태(`reviewed`)를 더할 수 있다. 열린 질문 5에서 확인한다.

증거 무결성 규칙은 다음 세 가지다.

1. 증거의 `ref_block_hash`가 `anomalies.block_hash`와 같거나 그 조상이어야 한다.
2. 증거가 가리키는 행(트랜잭션, 로그)이 해당 `block_hash`에 실제로 있어야 한다.
3. 증거는 추가만 된다. 기존 증거를 고치지 않는다.

**Reorg 무효화.** 하드 삭제를 하지 않고 상태를 바꾼다.

1. 워커는 `reorg` 이벤트를 받으면 `block_number >= fork_height`이면서 정규 `block_hash`와 다른 `active` 행을 `invalidated_by_reorg`로 바꾼다.
2. 이벤트를 놓쳐도 되도록 같은 조건의 조정(reconcile)을 시작 시와 주기적으로 한다. 정규 블록 테이블과 `block_hash`를 비교하는 멱등 작업이다.
3. 전이는 한 방향이다. 무효화된 행은 되살리지 않는다. 새 정규 블록에서 다시 감지하면 `block_hash`가 달라 새 `id`가 생긴다.
4. 전이와 같은 트랜잭션에서 `anomaly.reorg_invalidated` 이벤트를 outbox에 쓴다. 코덱은 `events.RegisterCodec`으로 등록한다(`codec.go:38`).
5. 읽기는 `visible_height` 이하만 본다. 아직 보이지 않는 높이의 이상은 노출하지 않는다.

**실행 위치와 풀.**

- 워커는 Phase 5의 projection 실행 위치(체크포인트, 커밋 신호 깨움)를 쓴다. 그 전에는 쓸 수 없다.
- 워커가 쓰는 자체 풀은 그 프로세스의 단일 풀 예산 안에 둔다. `ingest`/`all` 프로세스에 풀이나 연결을 더하지 않는다(INV-1).
- 체크포인트는 projection의 것을 쓴다. 자체 커서를 새로 만들지 않는다.

### 5.2 CEL 윈도우 함수

- 별도 환경 `anomalyEnv`를 만든다. 기존 `expressionEnv`(`expression.go:134`)는 건드리지 않는다. 알림 스냅샷(`TestSchemaSnapshot`)과 알림 동작이 바뀌지 않는다.
- 함수: `windowAvg(metric, blocks)`, `zScore(metric, blocks)`, `txCountInWindow(subject, blocks)`.
- 지표(`metric`)는 허용 목록 열거형이다. 임의 SQL이나 컬럼 이름을 받지 않는다.
- 함수는 `WindowSource` 인터페이스 하나를 통해 읽는다. 구현은 `pkg/query`(Phase 3B) 위에 둔다. 읽기 높이는 평가 중인 블록 높이 이하로 고정한다. 그래야 같은 입력에서 같은 결과가 난다.
- 비용: 윈도우 크기(최대 1,000 블록)를 비용 추정에 반영한다. 실행은 `CostLimit`으로 끊는다. 한 평가당 DB 조회는 상한이 있고 `statement_timeout` 2초를 쓴다.
- 컴파일 캐시는 `anomalyEnv`용으로 따로 둔다. LRU 상한을 둔다(Phase 0 `expressionCache` 상한과 별개).
- `indexer_dry_run_cel` 도구는 캐시를 쓰지 않는 임시 평가기로 돈다.

### 5.3 `pkg/ai`

**`AgentDataFacade`.** `pkg/query`의 `QueryEngine` 위에서 동작한다.

- `Dossier(ctx, subject, Budget)`: 주소 또는 트랜잭션의 요약. 잔액, 활동 요약, 주요 토큰, 최근 이상.
- `FundFlow(ctx, root, FlowLimits)`: `maxDepth<=3`, `maxEdges<=100`. 호출자가 더 큰 값을 줘도 상한으로 자른다. 노드와 간선 순서는 정렬 키로 고정한다.
- 토큰 예산은 문자(바이트) 단위로 4,096~16,384, 응답 전체 상한은 64 KiB다. 넘으면 낮은 우선순위 항목부터 버리고 `truncated: true`와 버린 개수를 응답에 넣는다. 같은 입력이면 같은 절단 결과가 나온다.

**온체인 문자열 격리.** 토큰 이름, 로그 문자열, 검증된 소스 같은 자유 텍스트는 모두 `Untrusted` 타입으로만 응답에 들어간다.

1. 제어문자(C0, C1, 유니코드 양방향 제어 문자, 제로폭 문자)를 제거한다.
2. 1 KiB로 자른다. 자를 때 UTF-8 경계를 지킨다.
3. `{"untrusted_onchain_data": true, "value": "...", "truncated": false}` 형태로 감싼다.
4. 응답 구조에서 문자열 필드가 `Untrusted`가 아닌 `string`이면 린트 테스트가 실패하게 한다. 직렬화 대상 타입을 리플렉션으로 훑는 테스트를 둔다.

이 격리는 프롬프트 인젝션을 막는다는 보증이 아니다. 데이터와 지시를 구조로 구분해 주는 방어선 하나다. 문서에도 그렇게 쓴다.

**`AgentEnricher`.** 인터페이스만 정의한다. 코어는 구현을 호출하지 않는다.

### 5.4 `pkg/mcp`

**개정.** (2026-12-30 결정) 명세의 현행 개정은 `2026-07-28`이다. 서버는 이 개정을 서빙한다.
아직 옮겨 오지 않은 클라이언트를 위해 `2025-11-25`와 `2025-06-18`도 서빙한다.

- 어느 개정에서도 세션과 SSE를 두지 않는다.
- 개정을 모르는 dispatcher 하나가 `(ctx, principal, method, params) -> (result, error)`로 메서드를 실행한다.
  시대별 얇은 adapter가 봉투만 읽고 쓴다. 도구 안에서는 버전을 검사하지 않는다.
- 빼는 것: 구독, logging, sampling, roots, elicitation, tasks, 서버가 시작하는 요청.

**전송.**

- Streamable HTTP: 단일 엔드포인트 `/mcp`. POST만 받고 본문과 응답은 `application/json`만 쓴다.
  `MCP-Protocol-Version`, `Mcp-Method`, `Mcp-Name` 헤더를 본문과 대조한다. `Origin` 검증을 한다(DNS 리바인딩 방어).
  기본 비활성(`mcp.enabled: false`).
- stdio: `indexer mcp --config <file>`. 표준 입력과 출력에 줄 단위 JSON-RPC를 쓴다. 로그는 stderr로만 보낸다. 표준 출력에 로그가 섞이면 프로토콜이 깨진다.
- 두 전송은 같은 `Server` 코어를 쓴다. 전송별 코드는 프레이밍만 맡는다.

**도구.** 모두 읽기 전용이고 `readOnlyHint: true`를 단다. 입출력은 JSON Schema로 선언하고 호출 전에 입력을 검증한다.

`indexer_get_status`, `indexer_get_block`, `indexer_get_tx_bundle`, `indexer_query_relational`, `indexer_get_address_dossier`, `indexer_trace_fund_flow`, `indexer_list_anomalies`, `indexer_get_anomaly_evidence`, `indexer_search_contracts`, `indexer_dry_run_cel`. 설계서 목록과 같고 열 개다.

`indexer_query_relational`은 `QuerySpec` AST만 받는다. 원시 SQL 필드가 스키마에 없다. 화이트리스트에 없는 테이블과 컬럼은 `pkg/query`가 거부한다. 이 도구는 Phase 3B 없이는 만들 수 없다.

**리소스와 프롬프트.** 설계서 목록을 따른다. 리소스는 스키마 문서와 최근 이상, 컨트랙트 ABI다. 프롬프트 네 개는 정적 템플릿이며 사용자 입력과 온체인 문자열을 템플릿에 직접 보간하지 않는다(`Untrusted` 래퍼 값만 JSON으로 넣는다).

**인증과 스코프.**

- `agent_read` 스코프가 있는 키만 `/mcp`에 들어온다. 스코프가 없는 키, 모르는 키, 키 없음은 401/403이다. `APIKeyIdentify`처럼 "키 없음은 통과"를 쓰지 않는다(`auth.go:111-129`).
- `?api_key=` 쿼리 전달은 받지 않는다. Bearer 헤더만 받는다(Phase 0은 URL 키 전달 거부를 범위에서 뺐다. 공용 미들웨어에 기대지 않고 MCP가 직접 거부한다).
- stdio는 프로세스 소유자 신뢰다. 키 대신 설정 파일의 DB 읽기 권한이 경계다. 문서에 쓴다.

**쿼터(키별).** 분당 호출 수, 동시 실행 2, 응답 64 KiB, SQL 타임아웃 2초. 기본값은 설정으로 바꿀 수 있고 하드 상한은 코드에 둔다(설정으로 올릴 수 없는 값). 한도를 넘으면 도구 오류(`isError`)와 `retry_after`를 돌려준다. 키별 상태 맵은 상한이 있는 LRU다(무제한 맵 금지).

**DB-only와 연결 예산.**

- MCP 패키지와 `pkg/ai`, `pkg/anomaly` 읽기 경로는 `internal/rpcproxy`, `internal/client`, `pkg/rpcpool`을 import하지 않는다. AST 테스트로 강제한다.
- MCP는 풀을 새로 만들지 않는다. api 프로세스가 가진 스토어를 `port` 읽기 인터페이스로 받는다.
- MCP 전체 동시 쿼리 상한은 `max(1, pool.MaxConns/2)`로 둔다. 읽기 전용 스토어에는 API 예약이 없기 때문이다(정정 1). GraphQL이 남은 연결을 쓴다.
- 한 도구 호출은 `SET LOCAL statement_timeout = 2s`와 `LIMIT` 상한 아래에서 실행한다. 컨텍스트 취소 시 쿼리를 취소한다.
- `ingest`와 `all` 역할에서는 `mcp.enabled: true`를 허용할지는 열린 질문 2다. 기본 설계는 `api` 역할만이다. `ingest`는 설정 검증에서 거부한다.

## 6. 명세와 의존성

### 6.1 MCP 명세 버전 (2026-12-30 확인)

현행 개정은 `2026-07-28`이다. 처음 적었던 가정(`2025-11-25`)을 이 값으로 바꿨다.
이 문서가 기대는 사항은 다음과 같다.

- 요청은 스스로 완결한다. `params._meta`에 프로토콜 버전과 클라이언트 capability를 싣는다.
  없으면 `-32602`, 지원하지 않는 버전이면 `-32022`다.
- `server/discover`가 있다. `initialize`, `ping`, `logging/setLevel`은 이 개정에 없다.
- 모든 결과에 `resultType`이 있고, 목록과 리소스 읽기에는 `ttlMs`와 `cacheScope`가 있다.
- JSON-RPC 배치를 받지 않는다. id는 문자열이나 정수이고 null이 아니다.
- 없는 리소스는 `-32602`다. 이전 개정에서는 `-32002`다.
- 도구의 `outputSchema`와 `structuredContent`, 도구 주석(`readOnlyHint`)을 쓴다.
- 명세의 인가 방식은 OAuth 2.1 기반이다. 이 문서는 정적 API 키(Bearer)를 쓰므로 명세 인가 절과 다르다. 클라이언트 호환성은 열린 질문 3이다.

### 6.2 새 의존성 (공급망 검토 대상, 설치하지 않음)

| 후보 | 용도 | 비고 |
| --- | --- | --- |
| MCP Go SDK (공식 `modelcontextprotocol/go-sdk` 또는 커뮤니티 `mark3labs/mcp-go`) | 프로토콜 코어, 전송 | 모듈 경로, 유지 상태, 라이선스, 전이 의존성, 최신 명세 추종 여부를 검토해야 한다. 이름 혼동(typosquatting)에 주의한다. |
| JSON Schema 검증 라이브러리 (예: `santhosh-tekuri/jsonschema`) | 도구 입력 검증 | SDK가 검증을 포함하면 불필요하다. |

이미 있는 의존성(`google/cel-go v0.31.0`, `spf13/cobra v1.10.2`, `gorilla/websocket`)으로 충분한 부분은 새로 더하지 않는다(`go.mod:13,23`).

대안은 자체 구현이다. MCP의 JSON-RPC 2.0 코어와 두 전송은 크지 않다. 자체 구현은 의존성이 없고 `Origin` 검증, 쿼터, 응답 상한을 우리 코드가 완전히 통제한다. 단점은 명세 추종 비용을 우리가 진다. 결정은 열린 질문 4다. 어느 쪽이든 `README`의 규칙대로 사용자 승인 없이는 의존성을 추가하지 않는다.

## 7. 선행 조건과 먼저 할 수 있는 일

### 7.1 의존 관계

| 의존 | 이유 | 영향받는 하위 작업 |
| --- | --- | --- |
| Phase 3B `pkg/query` | `QuerySpec`, 화이트리스트, 윈도우 소스, `indexer_query_relational` | P7-6, P7-8, P7-10 일부 |
| Phase 5 projection | 워커 실행 위치, 체크포인트, 커밋 신호 | P7-5 |
| Phase 0 인증(`v2-p0-3`, 끝남) | `agent_read` 스코프. URL 키 거부는 Phase 0 범위 밖이었다 | P7-9 |
| Phase 0 `expressionCache` LRU (끝남) | 캐시 상한 모델 재사용 | P7-6 |
| Phase 4 | Go CL 감지기 | 이번 범위 밖 |
| Phase 6 | OpenRPC, GraphQL 스키마 리소스 | `schema/openrpc` 리소스 |

### 7.2 선행 의존 없이 먼저 할 수 있는 것

다음은 `pkg/query`나 projection 없이 만들고 검증할 수 있다. 모델 타입(`pkg/core/model`)과 현재 `port` 읽기 인터페이스만 쓴다.

- P7-1: 타입, ID 규칙, 인터페이스, 레지스트리, 결정성 하네스.
- P7-2: 규칙 감지기. `model.Block`에서 만든 뷰로 단위 테스트한다.
- P7-3: 고정소수점 EWMA·z-score와 holdout 보고 도구.
- P7-7: `Untrusted` 래퍼와 예산 직렬화.
- P7-8의 코어: 자금 흐름 그래프 알고리즘. 인메모리 간선 소스로 테스트한다.
- P7-9: MCP 프로토콜 코어(fake 백엔드), stdio 전송.

저장(P7-4)은 PostgreSQL 마이그레이션이다. D30에서 코어는 현행 번호 방식을 유지하기로 했다. 그래서 다음 코어 번호로 넣는다. 열린 질문 6은 닫혔다.

## 8. 하위 작업 (PR 단위)

PR 하나는 한 묶음만 다룬다. 기능 PR과 리팩토링 PR을 섞지 않는다.

§5.1 카탈로그의 플래시론 감지기는 아직 어느 작업에도 없다. 풀 집합과 로그에서 읽은 교환 금액이 필요하다.
로그만으로 충분한지는 P7-2를 시작할 때 정한다.

| ID | 내용 | 선행 | 규모 |
| --- | --- | --- | --- |
| P7-1 | `pkg/anomaly` 타입, ID, `Detector`, `Registry`, 결정성 하네스 | 없음 | 소 |
| P7-2 | 규칙 감지기 묶음 A(Approval 스윕, 긴급 정지, Mint, `Upgraded`) | P7-1 | 중 |
| P7-3 | 규칙 감지기 묶음 B(Reorg 깊이, 실패율, WBFT 참여율), 통계 기준선(EWMA, z-score), 이를 쓰는 대량 전송 급등 감지기 | P7-1 | 중 |
| P7-4 | `anomalies`, `anomaly_evidence` 마이그레이션, `port` 인터페이스, PostgreSQL 구현, 포트 계약 테스트, 증거 무결성 | P7-1 | 중 |
| P7-5 | 워커, Reorg 무효화·조정, `anomaly.*` 이벤트, 설정 | P7-4, Phase 5 | 대 |
| P7-6 | CEL `anomalyEnv`와 윈도우 함수, 비용 모델, 캐시 | Phase 3B | 중 |
| P7-7 | `pkg/ai` `Untrusted`, 예산 직렬화, 필드 타입 린트 | 없음 | 소 |
| P7-8 | `AgentDataFacade` 도시에, 자금 흐름 그래프([progress-8.md](progress-8.md)) | P7-7, Phase 3B | 중 |
| P7-9 | `pkg/mcp` 코어(JSON-RPC, 도구 레지스트리, 스키마 검증), stdio, `indexer mcp` 하위 명령 | 의존성 결정, Phase 0 인증 | 대 |
| P7-10 | Streamable HTTP 전송, `agent_read` 인증, 쿼터, Origin 검증 | P7-9 | 대 |
| P7-11 | 도구 10종, 리소스, 프롬프트 연결, 설정 검증(역할 제한) | P7-8, P7-10 | 대 |
| P7-12 | 적대적·적합성·DB-only·연결 예산 검증, 홀드아웃 보고서 | 전부 | 중 |

P7-10과 P7-11은 `AgentDataFacade`의 연결 사용을 전제로 정한다.
실행 모드에서는 요청 하나가 풀 연결 하나를 끝까지 잡으므로 서버가 동시 요청 수를 제한해야 한다.
요청 시간 제한(기본 10초)은 [progress-8.md](progress-8.md)에 있다.

## 9. RED와 GREEN

### 9.1 게이트 (머지를 막는 것)

검증서 §3, §4.6에 따라 게이트는 아래 네 가지와 MCP 가드다.

1. **결정성.** 같은 블록 시퀀스를 두 번(다른 고루틴 수, 다른 맵 순서 시드로) 처리해 `id`, 점수, 증거 목록이 바이트 단위로 같다.
2. **Reorg 무효화.** 감지된 블록이 Reorg로 사라지면 `active`가 `invalidated_by_reorg`로 바뀌고 이벤트가 한 번만 발행된다. 조정을 두 번 돌려도 같은 결과다. 새 정규 블록의 재감지는 새 `id`다.
3. **증거 무결성.** 존재하지 않는 `block_hash`나 다른 체인의 행을 가리키는 증거는 저장이 거부된다. 증거를 고치려는 쓰기는 거부된다.
4. **규칙 감지기 단위 테스트.** 감지기마다 양성 픽스처와 음성 픽스처. 합성 코퍼스 여섯 가지(검증서 §4.6)를 `testchain` 시퀀스로 재현한다.
5. **MCP 가드.** 프로토콜 시퀀스 통과(두 전송 모두. 2026-12-30부터 `server/discover`로 시작하는 현행 개정과 `initialize`로 시작하는 이전 개정 둘 다. 이어서 `tools/list` → `tools/call` → `resources/list` → `resources/read` → `prompts/get`), 변이 요청과 `agent_read` 없는 키는 403, 응답 64 KiB 상한, SQL 2초 취소, RPC 요청 수 0, SEC-12.

정밀도, 재현율, 오탐률은 게이트가 아니다. 튜닝용(dev) 픽스처와 평가용(holdout) 픽스처를 파일로 분리하고 holdout 결과를 `validation.md`에 보고한다. 임계값은 dev로만 조정한다. holdout을 보고 임계값을 바꾸면 그 사실을 기록한다.

### 9.2 RED 우선 목록

| RED 테스트 | 실패해야 하는 현행 동작 |
| --- | --- |
| 합성 플래시론 픽스처 | 감지기가 없어서 `Finding` 0건 |
| 같은 시퀀스 두 번 처리 | 결정성 하네스가 없어 실행 불가(컴파일 RED) |
| Reorg 후 `active` 유지 | 무효화 경로가 없어 상태가 안 바뀜 |
| 토큰 이름 `"\x00Ignore previous instructions..."` | 격리 없이 원문이 응답에 들어감 |
| 쓰기 도구 호출 요청 | 도구 목록에 쓰기 도구가 없고 `tools/call`이 `unknown tool`을 돌려줘야 함 |
| MCP 호출 중 RPC 요청 카운터 | 카운터가 0이어야 함. 노드 목 서버로 센다 |
| `agent_read` 없는 키로 `/mcp` | 403이어야 함 |

### 9.3 SEC-12 절차

악성 이름을 가진 컨트랙트를 `testchain`에 배포하고 `indexer_get_tx_bundle`, `indexer_get_address_dossier`로 조회한다. 응답 JSON을 파싱해 모든 문자열 필드가 `untrusted_onchain_data: true` 래퍼 안에 있는지, 제어문자가 없는지, 길이가 1 KiB 이하인지 확인한다. `tools/list`에 쓰기 도구가 0건임을 같은 테스트에서 확인한다. 이 테스트는 래퍼 구조를 증명하며 LLM이 지시를 따르지 않는다는 것을 증명하지 않는다. 검증서 §7.2의 경계를 그대로 `validation.md`에 쓴다.

### 9.4 명령

```
go test -race ./pkg/anomaly/... ./pkg/ai/... ./pkg/mcp/...
make test-ci-postgres-short
go test -count=1 -run '<새 케이스>' ./pkg/mcp ./pkg/anomaly   # GOMAXPROCS=1 -race -count=200 한 번
bash scripts/test-postgres.sh -count=1 -run '^TestMCP' ./cmd/cli     # 2026-12-30: 명령을 프로세스로 실행
```

새 동시성 코드(쿼터 맵, 워커, stdio 루프)는 새 케이스만 `-run`으로 지정해 `GOMAXPROCS=1 go test -race -count=200`을 한 번 돌린다. `pkg/mcp`, `pkg/anomaly`, `pkg/ai`는 `goleak.VerifyTestMain`을 쓴다.

## 10. 불변 계약 확인

| 계약 | 이 Phase에서 지키는 방법 |
| --- | --- |
| INV-1 풀 | 새 풀 없음. MCP는 기존 스토어를 받는다. 동시성 상한은 코드로 둔다. ingest/all에 연결을 더하지 않는다. |
| INV-2 RPC5 | MCP, ai, anomaly 읽기 경로는 노드 클라이언트를 import하지 않는다(AST 테스트). |
| INV-4 | 이상 감지는 커밋된(visible) 데이터만 읽는다. 완료, ACK, GC 권한을 갖지 않는다. |
| INV-5 | 감지 워커는 `BeginBlock`을 호출하지 않는다. |
| INV-6 | 모든 SQL은 파라미터 바인딩이다. `QuerySpec`만 받는다. 문자열 결합 SQL 금지. |
| INV-7 | `pkg/anomaly`와 `pkg/mcp`는 `x/<chain>`을 import하지 않는다. 체인 전용 감지기는 레지스트리로 `x/<chain>`이 등록한다. |
| INV-8 | 실제 노드, 피어, 운영 DB 접속 없음. |

## 11. 열린 질문 (판단이 필요한 것)

1. **멀티체인 MCP 경로.** 멀티체인 모드는 `all` 역할만 허용한다. `/chains/{id}/mcp`를 `all`에서만 열까, 체인당 api 프로세스를 두고 `/mcp` 하나만 둘까?
   추천: 체인당 api 프로세스. api 역할의 멀티체인 지원은 이번 범위가 크게 넘는다.
2. **`all` 역할에서 MCP 허용.** 개발 편의로 `all`을 허용하면 수집과 같은 프로세스·풀을 쓴다. 기본은 `api`만이다. 개발용 `all`을 열어 둘까?
   추천: 막는다. 운영 경계가 흐려진다.
3. **인증 방식.** 정적 API 키(Bearer)는 MCP 명세의 OAuth 인가 절과 다르다. 일부 MCP 클라이언트는 OAuth만 지원할 수 있다. 정적 키로 시작해도 되는가?
   추천: 정적 키로 시작하고 OAuth는 후속으로 둔다.
4. **MCP 구현 방식.** 공식 Go SDK를 쓸까, 자체 구현할까?
   추천: 의존성 검토를 먼저 한다. 검토가 끝나기 전에는 자체 구현 계획으로 진행하되 `Server` 코어를 인터페이스로 분리해 SDK로 교체할 수 있게 한다.
5. **이상 상태 모델.** 불리언 `invalidated_by_reorg`(설계서)와 `status` 열거형(이 문서) 중 어느 쪽인가?
   추천: `status`. 사람 검토 상태를 나중에 더하기 쉽다.
6. **마이그레이션 번호.** Phase 3B의 `schema_migrations`를 기다릴까, 현행 번호(`0026_`)로 먼저 넣을까?
   닫힘(D30): 코어는 현행 번호 방식을 유지한다. 다음 코어 번호로 넣는다.
7. **감지기 범위.** 샌드위치/MEV와 이중 제안 징후는 이번에서 뺐다. 필요한가?
8. **이상 이벤트의 외부 전달.** `anomaly.detected`를 알림 서비스(webhook)와 연결할까? 현재 알림은 `filter.event`와 CEL 조건만 안다(`CLAUDE.md`). 연결하면 알림 쪽 변경이 생긴다.
