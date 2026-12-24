# V2-P6 마감 검증

## 1. 결론

- V2-P6은 미룬 항목을 빼면 마감할 수 있다. 직접 돌린 테스트의 실패는 0건이고 확인 중 발견한 동작 결함은 없다. `make test-postgres`와 `make test-slo`는 조정 담당이 실행했고 통과했다(3절).
- [plan.md](plan.md) §9.1의 게이트 10개 가운데 7개를 충족한다. 1개(OpenRPC 적합성)는 결정 D27로 대체했다. 2개(v1/v2 호환, 티켓)는 일부를 D29로 미뤘다. GraphQL 게이트는 검증 때 SQL 총 호출 수의 상한을 고정한 테스트가 없었다. 조정 담당이 단언을 더해 채웠다.
- [검증서](../../../../analysis/refactoring-v2-verification.md) §3 Phase 6 행의 GREEN 기준 3개 가운데 2개(DataLoader, WebSocket)를 충족한다. OpenRPC 기준은 대체와 보류가 섞였다(5절).
- 검증서 §4.5의 "한 번의 GraphQL 조회로 `feeDelegation`, `wbft`, `anomalies`까지 SQL 8회 이하" 항목은 충족하지 않는다. 해당 필드와 테스트가 없다.
- 확인하지 못한 것은 9절에 적었다.

---

## 2. 기준

- 기준 트리는 main `4624a917`(#397)에 v2 OpenRPC 문서 호환 테스트 커밋(`804208d7`, #398)을 더한 것이다. 설계서, 검증서, 체크리스트의 마감 정리는 커밋하지 않은 작업 트리 상태로 함께 읽었다.
- Phase 6 계획의 기준 main은 `9b0b1223`이다.
- 로컬 Go는 `go1.26.12 darwin/arm64`다.
- 이 문서를 쓰면서 운영 코드, 테스트, 골든, `go.mod`는 고치지 않았다. 확인용 임시 테스트는 `go test -overlay`로만 넣고 지웠다.
- 판정은 테스트와 코드를 직접 읽거나 돌려 내렸다. 진행 기록에서 인용한 값은 "기록"이라고 적었다.

---

## 3. 게이트 실행 결과

| 명령 | 실행한 쪽 | 결과 |
| --- | --- | --- |
| `go test -count=1 -v -run 'Snapshot\|MethodsStayServed\|FrontendDocuments\|V2Document\|DocumentBreaks\|RPCVersion\|Version' ./pkg/app` | 이 검증 | `ok`. FAIL 0, SKIP 2(`TestVersionOfAnAPIProcess`, `TestVersionRequestsHoldOneConnection`. PostgreSQL이 필요하다) |
| `go test -race -count=1 ./pkg/api/jsonrpc ./pkg/api/graphql ./internal/api/...` | 이 검증 | 테스트가 있는 패키지 7개 모두 `ok`(`jsonrpc`, `graphql`, `etherscan`, `indexing`, `middleware`, `rest`, `schematext`) |
| `make check-ast` | 이 검증 | `160 packages, 82 in a context, 715 import edges: 0 new violations, 0 baseline entries gone` |
| `pkg/api`의 버전 경로, 버전 API, 라우트, 티켓, 쿼리 키 테스트(`-run`으로 지정) | 이 검증 | `ok` |
| `pkg/stream`의 따라잡기, 색인, 재개, `Take` 테스트 5개 | 이 검증 | `ok` |
| `TestGoldenEventEncodings`, `TestNotificationPayloadV2SameBytesOnEveryPath`(`pkg/app`), 알림 페이로드 버전 테스트(`internal/notifications`) | 이 검증 | `ok` |
| `TestOnlyOnePoolIsCreated`, `TestOnlyProductsImportChains`, `TestChainIdentifierLimits`, `TestOnlyWriterOpensBlockTransactions` | 이 검증 | `ok` |
| `make test-slo` (main `4624a917`) | 조정 담당 | 종료 코드 0. 아래 값 |
| `make test-postgres` (main `4624a917`) | 조정 담당 | 종료 코드 0. `pkg/storage/postgres`, `pkg/app`, `pkg/api`, `x/stablenet/bundle` 모두 `ok` |
| `go test -race -count=1 ./pkg/api/... ./pkg/stream/... ./internal/api/...` | 조정 담당 | 테스트가 있는 패키지 10개 모두 `ok` |
| `TestGraphQLReadsReceiptsInOneStatement`(총 SQL 단언을 더한 뒤, PostgreSQL) | 조정 담당 | `ok`. `blocks` 50개의 트랜잭션 200개와 영수증 조회가 SQL 2회 |

`make test-slo`의 값은 조정 담당이 실행한 것을 옮겼다.

| 항목 | 측정값 | 게이트 |
| --- | --- | --- |
| end-to-end p99(라운드별) | 141.8, 96.3, 94.8, 87.9ms | 250ms 이하 |
| median p99, 읽는 구독자만 | 118.3ms | - |
| median p99, 읽지 않는 구독자 포함 | 92.1ms | 20% 넘게 나빠지지 않음 |
| 알림 fast stream p99, 노드가 블록을 보인 때부터 | 7ms | 20ms 이하 |
| 알림 fast stream p99, fast path부터 | 1.1ms | 10ms 이하 |

---

## 4. 하위 작업 대조

PR 번호는 [작업 보드](../README.md)의 V2-P6 행을 옮겼다. PR 하나하나의 diff는 다시 검토하지 않았다.

| 하위 작업 | 상태 |
| --- | --- |
| P6-1~P6-4, P6-6, P6-8~P6-21, P6-23, P6-24 | 머지됐다. 체크리스트에 `(미룸)`과 `(하지 않음)`으로 적은 칸은 제외한다 |
| P6-7 | 핵심 메서드만 머지됐다. 이름표의 나머지 메서드는 미뤘다(D29) |
| P6-5(v1 번역기), P6-22(압축, CBOR, `LISTEN`) | 미뤘다(D29) |

리팩토링 PR(#344, #349, #351, #357)은 `pkg/app/testdata`의 GraphQL 스냅샷과 프런트엔드 문서를 바꾸지 않았다(`git log -- <경로>`).

---

## 5. 검증서 §3 Phase 6 행

### 5.1 RED 조건의 현재 상태

| 항목 | 판정 | 증거 |
| --- | --- | --- |
| `rpc.discover`가 `-32601` | 해소 | `TestDocumentDescribesEveryMethod`, `TestDiscoverListsChainMethods`, `TestMethodsStayServed` |
| `Transaction.receipt == null` | 해소 | `TestNestedReceiptsAreReadInOneBatch`(`pkg/api/graphql/loaders_test.go`) |
| `addressOverview`의 스냅샷 점유 중 외부 RPC 호출 | 해소 | `TestNodeCallsHoldNoSnapshot`(`node_split_test.go`), `TestGraphQLNodeCallsHoldNoConnection`(`pkg/storage/postgres`) |
| 주석의 `"reorg"`가 구독을 바꿈 | 해소 | `TestReadPlainSubscription`, `TestSubscriptionKind`, `FuzzReadSubscriptionDocument`. 문서는 `graphql-go` 파서로 읽는다(`subscription_document.go`) |

RED 상태를 옛 코드에서 다시 재현하지는 않았다.

### 5.2 GREEN 수용 기준

| 항목 | 판정 | 증거와 설명 |
| --- | --- | --- |
| `rpc.discover`가 OpenRPC 1.3.2 공식 메타 스키마를 통과하고 v1/v2 계약 회귀가 통과한다 | 대체, 일부 보류 | 공식 메타 스키마 대신 직접 쓴 구조 검사기를 쓴다(D27, `openrpc_check_test.go`의 `TestDocumentCheckerRefuses`). 계약 회귀는 `TestV1PathAnswersAsRPC`, `TestRPCIdxMatchesVersion1`, `TestEthMethodsMatchTheNode`, `TestV2DocumentOnlyGrows`다. v1 번역기는 미뤘다(D29) |
| 블록 20개, 트랜잭션, 영수증 조회의 SQL이 4회 이하이고 RPC 프록시 조회 때 스냅샷 점유가 0이다 | 충족 | `TestGraphQLReadsReceiptsInOneStatement`(블록 50개)가 영수증 SQL 1회와 총 SQL 4회 이하를 고정한다. 총 수의 단언은 검증 뒤에 더했고 실제 값은 2회다. 스냅샷 점유 0은 5.1절의 두 테스트로 충족한다 |
| 1,000명 구독 SLO, 재연결 폭풍의 DB 동시성 상한, `fromSequence` 무손실 재개 | 충족 | SLO는 3절의 조정 담당 실행이다. `TestManyResumesReadTheOutboxWithinTheLimit`은 500개 구독이 순서대로 한 번씩 받고 `ReadOutbox` 동시 실행이 2 이하임을 확인한다. 이 테스트의 outbox는 가짜 구현이다 |

### 5.3 §4.5 세부 항목

| 항목 | 판정 | 증거와 설명 |
| --- | --- | --- |
| 메타 스키마 적합성 | 대체(D27) | 위와 같다. `/rpc/v1/openrpc.json`은 두지 않고 v1 문서는 `/openrpc.json`이다(D29) |
| 레지스트리와 `rpc.discover`의 일치 | 충족 | `TestDocumentDescribesEveryMethod`, `TestDocumentedParamsAreAccepted`, `TestSpecParamsMatchHandlers` |
| JSON-RPC 2.0 규격 | 충족(`/rpc/v2`) | `TestV2RequestObjects`, `TestBatchErrorIsolation`, `TestIdxResults`. `/rpc`와 `/rpc/v1`은 지금 동작을 유지해 `id` 없는 요청에도 응답한다(D27) |
| v1/v2 호환 매트릭스 | 일부 보류(D29) | `Deprecation`, `Sunset` 헤더는 없다. 호출 수는 `api_jsonrpc_calls_total`로 센다(`TestCallsAreCounted`) |
| 한 번의 GraphQL 조회 SQL 8회 이하 | 미충족 | `Transaction.feeDelegation`, `Block.wbft` 필드는 더하지 않았고 `anomalies`는 Phase 7의 것이다. 테스트가 없다 |
| 선택한 필드만 읽기 | 충족 | `TestAddressOverviewReadsOnlySelectedFields`. `{ address balance }`가 노드를 호출하지 않는 것은 임시 테스트로도 확인했다 |
| 스냅샷과 외부 RPC 분리 | 충족 | 5.1절. 500ms 지연 대신 가짜 노드가 호출 시점의 열린 스냅샷 수를 센다 |
| 커스텀 스칼라와 전체 스키마 스냅샷 | 대체(D27), 스냅샷 충족 | 입력 타입은 `String`을 유지하고 해석기에서 거절한다(`TestArgumentRefusalsCarryExtensions`, `FuzzArguments`). `TestSchemaSnapshotFullOptions` PASS |
| AST 구독 정합성 | 충족(D29 범위) | 필드 선택과 문자열 숫자는 `payloadFormat: "graphql"` 연결에만 적용한다(`TestSubscriptionProjection`, `TestSubscriptionFieldsEqualQueryFields`) |
| 대량 부하와 느린 구독자 격리 | 충족 | 3절의 조정 담당 실행, `TestSlowSubscriberIsToldWhereToResume` |
| 재개와 재연결 폭풍 | 충족 | 5.2절 |
| 배칭과 reorg 보상 순서 | 충족 | `TestBatchKeepsReorgOrder`, `TestBatchSlowSubscriber`, `TestReorgAndRemovedLogSubscriptions`. 이벤트를 합치는 `coalesce`는 넣지 않았다(D27) |
| 브라우저 티켓 인증 | 일부 보류(D29) | 발급, 한 번 사용, 재사용 거절, 만료는 `TestStreamTicketOpensTheStreamOnce`, `TestStreamTicketExpires`가 확인한다. `?api_key=`는 거절하지 않고 라벨마다 한 번 경고한다(`TestStreamQueryKeyIsAcceptedAndWarnedOncePerLabel`) |

---

## 6. plan §9.1 게이트

| 번호 | 게이트 | 판정 | 증거 |
| --- | --- | --- | --- |
| 1 | JSON-RPC 적합성 | 충족(`/rpc/v2`, D27) | 5.3절의 규격 행 |
| 2 | 전수 일치 | 충족 | 5.3절, `TestMethodsStayServed` |
| 3 | OpenRPC 적합성 | 대체(D27) | 구조 검사기 통과. 같은 입력이 같은 바이트임은 `openrpc_test.go`와 `openrpc_routes_test.go`가 비교한다 |
| 4 | v1/v2 호환 매트릭스 | 일부 보류(D29) | `/rpc`와 `/rpc/v1`의 상태, 본문, 헤더가 같다. `idx_*`와 v1의 값이 같다. 번역기와 헤더는 없다 |
| 5 | GraphQL | 충족 | 5.2절. 선택 필드, 스냅샷 0, `receipt`도 충족한다 |
| 6 | 스키마 불변 | 충족 | 4절, `TestSchemaSnapshot`, `TestSchemaSnapshotFullOptions`, `TestFrontendDocuments` PASS |
| 7 | 스트림 | 충족 | 5절. 역색인은 `TestPublishTriesOnlySubscriptionsSharingAKey`와 `index_test.go`가 확인한다. 합치기는 D27로 빠졌다 |
| 8 | 티켓 인증 | 일부 보류(D29) | `?api_key=` 거절만 남았다 |
| 9 | 연결 예산 | 충족 | 7절 INV-1. PostgreSQL 전용 확인은 3절의 `make test-postgres`에 포함된다 |
| 10 | 고루틴 누수 | 충족 | `pkg/stream`과 `pkg/api/graphql`은 `goleak.VerifyTestMain`이다. `pkg/api`는 서버를 멈추는 테스트에서 `VerifyNone`을 쓴다 |

5,000명 구독자와 필터 10,000개 측정은 비게이트이고 하지 않았다.

---

## 7. 불변 계약(plan §10)

| 계약 | 판정 | 증거 |
| --- | --- | --- |
| INV-1 풀 | 유지 | `TestOnlyOnePoolIsCreated` PASS. `9b0b1223` 이후 비테스트 코드에 새 `pgxpool.New`나 `LISTEN`이 없다. 늘어난 `Acquire` 한 곳(`failure.go`)은 기존 풀의 `Acquire`를 감싼 것이다 |
| INV-2 RPC5 | 유지 | 비테스트 코드에 새 노드 dial이 없다. 스냅샷 밖의 노드 필드는 기존 RPC 프록시를 쓴다 |
| INV-3 | 해당 없음 | Phase 6은 EVM 실행을 바꾸는 작업이 아니다 |
| INV-4 | 유지 | API 계층에 ACK, 완료, GC 경로를 더하지 않았다. 실행 모드 스냅샷 거절은 `TestGraphQLNodeCallsHoldNoConnection`이 다룬다(PostgreSQL) |
| INV-5 | 유지 | `TestOnlyWriterOpensBlockTransactions` PASS |
| INV-6 | 확인 범위 제한 | 새 SQL을 줄 단위로 검토하지 않았다. PostgreSQL 어댑터의 바인딩 테스트는 `make test-postgres`에 포함된다 |
| INV-7 | 유지 | `TestOnlyProductsImportChains`, `TestChainIdentifierLimits` PASS. `pkg/api`, `pkg/stream`, `internal/api`의 비테스트 코드는 `x/`를 import하지 않는다 |
| INV-8 | 유지 | 이 검증은 실제 노드, 피어, 운영 DB에 접속하지 않았다 |

`git diff 9b0b1223 HEAD -- go.mod go.sum`은 비어 있다. 새 의존성은 없다.

---

## 8. 머지된 표면 확인

| 항목 | 결과 |
| --- | --- |
| `/rpc`와 `/rpc/v1` | 단일 체인과 `/chains/{id}` 모두 상태, 본문, 헤더가 같다(`TestV1PathAnswersAsRPC`) |
| `/rpc/v2`의 메서드 | v2 문서 스냅샷(`openrpc-v2.json`)은 22개다. `eth_*` 읽기 6개, `eth_getLogs`와 필터 메서드 6개, `idx_*` 5개, `net_version`, `web3_clientVersion`, `rpc_modules`, `rpc.discover`다. `TestV2DocumentOnlyGrows`가 서버와 대조한다 |
| v1 이름 | `/rpc/v2`에서 `-32601`이다(`TestV2DoesNotServeV1Names`) |
| `/version` | 200이다. `version`, `name`을 유지하고 `protocolVersions`, `defaultProtocolVersion`, `openrpcVersion`, `graphqlSchemaHash`를 준다. 빌드 정보와 체인 정보는 `TestVersion`, `TestChainVersion`이 확인한다 |
| `/ws` | 404다(임시 테스트). `internal/api/websocket`은 없다 |
| GraphQL 구독 서브프로토콜 | `graphql-transport-ws`만 광고한다(`subscription.go`, `TestSubprotocols`) |
| `payloadFormat` | `TestPayloadFormatNegotiation`, `TestPlainDocumentsStayAccepted` PASS |
| 알림 `payloadVersion` v1 | 기본값이 v1이고 v1 설정과 페이로드에는 `payload_version`이 없다. 이벤트 인코딩은 `TestGoldenEventEncodings`가 그대로임을 확인한다. v1 webhook 본문 전체를 바이트로 고정한 골든은 없다 |

---

## 9. 확인하지 못한 것

| 번호 | 항목 | 이유 |
| --- | --- | --- |
| N1 | PostgreSQL에서의 동작 | 조정 담당의 실행을 옮겼다 |
| N2 | `pkg/api`, `pkg/stream` 전체의 `-race` | 조정 담당의 실행을 옮겼다 |
| N3 | 새 동시성 케이스의 `-count=200` | 다시 돌리지 않았다. 진행 기록에만 있다 |
| N4 | RED 재현 | 옛 코드에서 다시 돌리지 않았다 |
| N5 | lint, PR별 CI | 돌리거나 확인하지 않았다 |
| N6 | SLO 수치 | 조정 담당의 실행을 옮겼다 |
| N7 | 프런트엔드 클라이언트의 실제 동작 | `graphql-ws` 광고 제거가 영향을 주는 클라이언트가 있는지 확인하지 못했다 |

---

## 10. 후속 항목

- (처리함) 검증서 §3 Phase 6 행과 §4.5에 OpenRPC 대체 검사와 SQL 8회 항목의 범위를 적었다.
- (처리함) 블록과 트랜잭션, 영수증 조회의 총 SQL 상한을 `TestGraphQLReadsReceiptsInOneStatement`에 단언으로 더했다.
- `blocksRange`는 블록을 하나씩 읽는다. 50블록에 SQL 52회다. 범위 조회로 바꾸는 일은 Phase 3B의 목록 조회와 함께 한다.
- §4.5의 SQL 8회 항목은 `feeDelegation`, `wbft` 필드를 더할 때 다시 본다.
- v1 번역기, 이름표의 나머지 메서드, `?api_key=` 거절은 [체크리스트](checklist.md)의 `(미룸)` 칸을 따른다.
