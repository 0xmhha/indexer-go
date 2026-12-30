# V2-P6 체크리스트

[plan.md](plan.md)를 따른다. 항목 하나가 커밋 하나 크기다. 구현 서브에이전트는 끝낸 항목을 `progress.md`에 옮겨 적는다.
끝나지 않은 항목은 `(미룸)`으로, 하지 않기로 한 항목은 체크하고 `(하지 않음)`으로 적는다.
기능과 결함 수정 항목은 RED 테스트를 먼저 쓰고 실패를 확인한 뒤 고친다. 리팩토링 항목은 Golden/Snapshot/PortTest 기댓값을 바꾸지 않는다.

## 착수 전 (모든 하위 작업 공통)

- [x] [plan.md](plan.md)의 열린 질문을 모두 정했다(D27, D29).
- [x] 설계서 정정 12건(plan.md §4)이 설계서와 검증서에 반영됐다(`switch` 60개, 프런트엔드 26건 포함).
- [x] plan.md §3의 겹침 표를 main `9b0b1223`의 상태로 갱신했다.
- [x] plan.md §3.1의 모든 항목에 맡은 하위 작업이 있다.
- [x] 선행 Phase(plan.md §7.1)는 머지됐다(0, 1, 2, 3A).
- [x] (하지 않음) 새 외부 의존성을 더하지 않았다. 새 외부 의존성은 사용자 승인 뒤에만 `go.mod`에 들어간다. 후보와 검토 항목은 plan.md §7.2다.
- [x] 스키마 스냅샷(`pkg/app/testdata/api/*`)을 바꾸는 PR은 `-update`를 쓰고 사유를 `progress.md`에 쓴다.

## P6-1 JSON-RPC 2.0 적합성 (선행 없음)

- [x] RED: `id` 없는 요청(알림)에 응답하지 않는 처리가 없다. 기존 `/rpc`가 지금처럼 응답하는 것도 테스트로 고정한다(D27).
- [x] RED: 성공 결과가 nil인 응답에 `result` 키가 있는지 확인하는 테스트. 어떤 핸들러가 nil을 돌려주는지 전수로 센다(결과를 `progress.md`에 기록).
- [x] RED: 알림 무응답을 켠 처리에서 배치 안의 알림이 응답 배열에 들어간다.
- [x] `Request.ID`를 `json.RawMessage`로 바꾼다. `id: null`과 `id` 없음을 구분한다.
- [x] 알림 무응답을 선택 항목으로 만든다. 켜면 알림에 응답하지 않고, 모두 알림인 배치는 본문이 없다. 새 버전 경로에서만 켠다(P6-4).
- [x] `"result": null`을 쓰는 선택 항목을 만들었다. 기존 경로는 지금 응답을 유지하고 새 버전 경로에서 켠다(P6-4). 이유는 `progress-1.md`의 "결정"에 있다.
- [x] 잘못된 파라미터는 `-32602`, 모르는 메서드는 `-32601`, 배치 항목별 오류 격리를 확인하는 테스트.
- [x] v1 응답 바이트가 바뀌는 곳을 목록으로 만든다. 바뀌면 P6-5에서 옛 모양을 유지할지 결정을 `progress.md`에 쓴다.
- [x] `go test -race ./pkg/api/jsonrpc/...`. 기존 `TestMethodsStayServed`가 통과한다.

## P6-2 `Spec`과 레지스트리 어댑터

- [x] 선행: `v2-p0-3`의 스코프 모델이 머지됐다(#289, `middleware.Scope`).
- [x] RED: 등록된 내장 메서드 중 `Spec`이 없는 것의 수가 0이 아니다.
- [x] `Spec`, `ParamDescriptor`, `ErrorDescriptor`, `Deprecation`, 열거형(`ParamStructure`, `AccessMode`, `ParamType`). 결과 기술자는 쓰는 곳이 생기는 P6-3에서 넣는다.
- [x] 레지스트리는 인스턴스다. `NewHandler`가 만든다. 전역 상태를 더하지 않는다.
- [x] `RegisterSpec`을 더하고 기존 `RegisterMethod`, `RegisterMutationMethod`를 호환 경로로 둔다.
- [x] 내장 60개 메서드를 어댑터로 등록한다. 손으로 쓴 `Params` 기술자.
- [x] 디스패치를 `switch`에서 레지스트리 조회로 바꾼다. 동작은 같다(`TestMethodsStayServed`, 기존 핸들러 테스트).
- [x] 변이 판별을 `Spec.Access`로 모은다(`methods.go:105`의 이름 검사를 없앤다). 스냅샷 면제 대상이 같다.
- [x] `notification_*`와 ABI 설정, 삭제의 스코프 검사(`methods.go:117-132`)를 `RequiredScope` 검사로 옮긴다. 응답 코드 `-32001`, `-32002`가 같다(`methods_scope_test.go`).
- [x] 어댑터 항목마다 기술자로 만든 최소 유효 요청이 `InvalidParams`가 아님을 확인하는 table-driven 테스트.
- [x] 메서드 목록 파일(`jsonrpc-methods.txt`)을 레지스트리에서 생성한다. `-update`로 갱신하고 평소에는 비교한다. `notification_checkExpressions`가 추가된다(사유를 기록). 서버는 이 메서드를 이미 제공했지만 손으로 적던 목록에 빠져 있었다. 옛 시험은 목록의 이름이 제공되는지만 봐서 알 수 없었다.
- [x] 중복 이름 등록은 오류.
- [x] `go test -race ./pkg/api/jsonrpc/... ./pkg/app -run 'TestMethodsStayServed'`.

## P6-3 OpenRPC 1.3.2

- [x] 질문 1이 정해졌다(D27). 의존성을 쓰지 않고 직접 쓴 구조 검사기를 쓴다.
- [x] RED: `rpc.discover`가 `-32601`, `GET /openrpc.json`이 404.
- [ ] (미룸) 타입에서 JSON Schema를 뽑는 작은 반사 코드. 지원 타입 table-driven 테스트(구조체, 슬라이스, 맵, 포인터, 기본형, `json.RawMessage`, 주소, 해시, `*big.Int`). 하지 않았다. v2 문서의 결과 스키마는 손으로 쓴다(D36, `progress-v2a.md`). v1 문서의 결과 스키마는 `{}`다.
- [ ] (미룸) 지원하지 않는 타입은 등록 시 오류. 오류 경로 테스트. 반사 코드와 함께 뒤로 미뤘다.
- [x] 문서 생성은 결정적이다. 같은 입력을 두 번 만들어 바이트 비교. 맵 순회는 정렬.
- [x] 핸들러를 만들 때 한 번 만든다. 만든 뒤에 바뀌지 않아 `atomic.Pointer`는 쓰지 않는다. 메서드 집합은 기능 설정이 아니라 링크한 확장에 따라 달라진다.
- [x] `rpc.discover`, `GET /openrpc.json`, `GET /rpc/v2/openrpc.json`, 체인별 경로(`/chains/{id}` 아래), `rpc_modules`. v1의 문서는 `/openrpc.json`이다(D29).
- [x] 전수 일치: 레지스트리의 모든 메서드가 문서에 있고, 문서의 모든 메서드를 최소 요청으로 호출하면 `-32601`이 아니다.
- [x] 구조 검사기 테스트(질문 1, D27).
- [x] v2 문서의 이전 스냅샷 대비 제거, 타입 변경을 실패로 보는 호환 검사 테스트. `pkg/app/api_v2_document_test.go`의 `TestV2DocumentOnlyGrows`다. `-update`도 추가만 기록하고, 제거와 좁히기, 접근 권한의 변경은 거절한다. 설명된 결과와 `components.schemas`에는 필드를 더할 수만 있다(D36). 스냅샷 파일이 없으면 새로 만들지 않는다. 스냅샷은 `pkg/app/testdata/api/openrpc-v2.json`이다.
- [ ] (미룸) 멀티체인에서 체인마다 켜진 기능이 다른 문서를 만든다. 하지 않았다. 지금은 모든 체인의 메서드 집합이 같아 문서가 같다. 체인마다 문서를 내는 것까지는 했다.

## P6-4 프로토콜 버전 경로와 협상

- [x] RED: `/rpc/v2`가 404.
- [x] `/rpc/v1`은 `/rpc`와 같은 바이트로 답한다. 버전 헤더는 두지 않는다(D29).
- [x] 기본 경로 `/rpc`는 v1이다. 바꾸는 설정은 두지 않는다(D29).
- [x] 메서드별 호출 메트릭. v1만이 아니라 `protocol` 레이블을 둔 `api_jsonrpc_calls_total`이다. 레이블은 등록된 이름으로 한정하고 모르는 이름은 `unknown`이다.
- [x] 단일 체인과 멀티체인(`/chains/{id}/...`) 모두 같은 코드로 만든다.
- [x] 오류 코드 표. `ErrorDescriptor`(메서드별 문서용)를 재사용하지 않고 `jsonrpc.ErrorTable`을 더했다. 코드의 상수와 리터럴이 표에 있는지 테스트가 확인한다.
- [x] (하지 않음) v2 응답에 `schemaVersion`, `protocolVersion`. 응답에 프로토콜 메타를 두지 않기로 정했다.
- [x] REST `/v1/*` 라우트와 충돌이 없다는 테스트(`RESTPath`를 바꿔도). `Config.Validate`가 충돌하는 설정을 거절한다.

## P6-5 v1 번역기

3B 뒤로 미뤘다(D29). `Sunset`은 날짜를 정하기 전에는 내지 않는다.

- [ ] (미룸) RED: v1 호출에 `Deprecation` 헤더가 없다.
- [ ] (미룸) v1 이름(`getBlock` 등)을 v2 `Spec`에 이어 준다. 응답 바이트가 번역기 도입 전과 같다(Phase 0 이후 기준).
- [ ] (미룸) v1은 이름 있는 객체만 받는다. 배열은 `-32602`.
- [ ] (미룸) `Deprecation: true`, `Sunset`(`Spec`의 날짜가 있을 때만), 메트릭 `api_deprecated_method_calls_total{method}`.
- [ ] (미룸) 같은 데이터에 대한 v1과 v2의 의미 동치 매트릭스 테스트.
- [ ] (미룸) 없는 블록이 v1에서는 오류(`block not found`), v2에서는 `null`임을 고정한다.
- [ ] (미룸) 메트릭 레이블 카디널리티는 등록된 메서드 이름으로 한정한다(모르는 이름은 `unknown`).

## P6-6 `GET /version`

- [x] RED: 응답에 `protocolVersions` 키가 없다.
- [x] `api.ServerOptions`로 빌드 버전과 커밋을 주입한다(`cmd/cli`의 `version`, `commit`을 `pkg/app`이 넘긴다). `pkg/api`가 `cmd`를 import하지 않는다. (`progress-6.md`)
- [x] 키 `version`, `name`은 유지한다. `buildVersion`, `gitCommit`, `protocolVersions`, `defaultProtocolVersion`, `openrpcVersion`, `graphqlSchemaHash`, `chainProfile`, `enabledFeatures`를 더한다.
- [x] `graphqlSchemaHash`는 핸들러 생성 시점에 한 번 계산한다. 스냅샷과 같은 정규화. 같은 스키마는 같은 해시.
- [x] 멀티체인은 `/chains/{id}/version`.
- [x] 비밀, 경로, 호스트 이름이 응답에 없다.

## P6-7 v2 메서드와 표준 `eth_*`

- [x] 선행: 질문 2, 4가 정해졌다(D27, D29).
- [x] RED: `eth_chainId` 등이 `-32601`.
- [x] 이름표를 정했다([method-names-v2.md](method-names-v2.md)).
- [x] 첫 커밋: 블록, 트랜잭션, receipt, 로그의 v2 JSON 인코딩을 `pkg/core/model` 아래 하위 패키지에 둔다. 체인 기준 타입(`0x16`)과 모델 hash를 골든으로 고정한다. `internal/notifications`와 `pkg/api/jsonrpc`가 함께 쓴다. (패키지 `pkg/core/model/jsonv2`와 시험만 만들었다. `progress-7a.md`. JSON-RPC는 P6-7이, 알림은 P6-23이 이어 썼다.)
- [x] 핵심 메서드: `idx_getLatestHeight`, `idx_getBlock`, `idx_getTransaction`, `idx_getReceipt`, `idx_listTransactions`(`after`, `nextCursor`). (v2에만 있다. v1과 동치 테스트는 `pkg/app/rpc_idx_test.go`다. `progress-7c.md`)
- [x] `rpc_modules`. (`progress-7b.md`)
- [x] 색인 데이터 메서드: `idx_countTransactions`, `idx_listBlocks`, `idx_listBalanceHistory`, `idx_getContractCreation`, `idx_listContracts`. (`progress-v2b.md`)
- [x] 실행 데이터 메서드: `idx_listInternalTransactions`, `idx_listExecutionCalls`, `idx_getExecutionAccount`, `idx_getExecutionStorage`, `idx_getExecutionCode`. (`progress-v2b.md`)
- [x] 토큰 전송, set code, ABI 메서드 13개. `idx_countSetCodeTransactions`, `idx_listContractABIs`, `blockNumber` 없는 `idx_listSetCodeTransactions`는 보류한다. (`progress-v2-assets.md`)
- [x] StableNet 메서드: `wbft_*` 4개와 `stablenet_*` 5개. 보류한 이름은 이름표에 있다. (`progress-v2-stablenet.md`)
- [x] `eth_getLogs`와 필터 메서드 6개를 v2에 올리고 배치 응답 크기를 32 MiB로 제한한다(`progress-7d.md`).
- [x] 표준 메서드는 `/rpc`에도 더한다. 읽기 전용 일부만 제공한다는 것을 `docs/API.md`와 OpenRPC 문서에 쓴다. (`progress-7b.md`)
- [ ] (미룸, 이름표의 나머지 메서드와 함께) 메서드마다 인라인 구조체를 이름 있는 `Req` 타입으로 꺼내 타입 핸들러로 옮긴다(기계적 변환, 메서드당 한 커밋 또는 묶음 커밋).
- [x] `eth_chainId`, `eth_blockNumber`, `eth_getBlockByNumber`, `eth_getBlockByHash`, `eth_getTransactionByHash`, `eth_getTransactionReceipt`, `net_version`, `web3_clientVersion`.
- [x] 블록 태그 처리. 못 받는 태그는 `-32602`와 이유.
- [x] 16진 수량과 해시 형식 검증(앞의 0, 길이). 오류 경로 table-driven.
- [x] `eth_getBalance`는 `balance.native`가 켜진 경우만. 없으면 0이 아니라 오류. `idx_getBalance`도 같다. 실행 수집 모드는 실행 상태에서 답한다. (`progress-v2b.md`)
- [x] 기존 `eth_*` 7개의 동작이 바뀌지 않는다.
- [x] RED: v2의 `notify_*`가 `-32601`.
- [x] `notification_*` 13개를 v2의 `notify_*`로 올린다. 결과를 설명하고 목록은 키셋 커서로 읽는다. v1과 GraphQL의 응답은 그대로다. (`progress-v2-notify.md`)
- [ ] (미룸) 메서드 이전마다 v1과 v2 동치 테스트. `idx_*` 5개는 `pkg/app/rpc_idx_test.go`에 있다. 나머지는 이름을 옮길 때 더한다.

## P6-8 GraphQL 분해와 `TypeRegistry`

- [x] 선행: Phase 1이 머지됐다(`gqlgen`, `schema.graphql` 제거, #278).
- [x] 기존 `types_*.go` 이름과 겹치지 않는 분해 계획을 `progress.md`에 쓴다. (`progress-8a.md`)
- [x] `types.go`를 도메인 파일로 나눈다(이동만, 내용 변경 없음). 스냅샷 변경 0.
- [x] 전역 `*graphql.Object`를 `TypeRegistry` 인스턴스로 옮긴다. 스키마 빌더마다 만든다.
- [x] (하지 않기로 함) `PageInfo`, scalar, enum, input 타입은 모든 스키마가 공유하므로 접근자가 필요 없다(`progress-8b.md`). 원래 항목: `BigIntType`, `HashType` 등 확장용 노출(`extension.go:149-153`)을 레지스트리 접근자로 바꾼다. `PaginationInputType`, `PageInfoType`도 전역 타입을 돌려준다. 확장 패키지(`x/stablenet/*/api`, `internal/features/{agg,dex}/api`, `pkg/features/records/api`)를 같이 고친다.
- [x] RED→GREEN: 한 프로세스에서 스키마를 둘 만들어도 서로 영향이 없다(멀티체인 시나리오).
- [x] `AddTypeField` 추가. 스키마를 만든 뒤에 부르면 패닉. 중복은 패닉. 다른 스키마에 새지 않는다.
- [x] `TestSchemaSnapshot`, `TestSchemaSnapshotFullOptions`, `TestFrontendDocuments`가 기댓값 변경 없이 통과한다.

## P6-9 인자 검증 도우미

- [x] 현행 해석기들이 받던 입력 형식을 모은다(대소문자, `0x` 접두 등). `progress-9.md`에 표로 썼다.
- [x] RED: 잘못된 주소, 해시, 정수 인자의 거절에 `extensions`가 없다. 해석기마다 다른 메시지는 호환성 때문에 그대로 두었다. 바이트 인자는 없다.
- [x] (바뀜) `argAddress`, `argAddressLenient`, `argHashLenient`, `argUint`, `argBigInt`. 엄격한 `argHash`와 `argBytes`는 쓰는 곳이 없어 만들지 않았다(`progress-9.md`). 오류는 `extensions.code = "INVALID_ARGUMENT"`와 인자 이름.
- [x] 현행이 받던 입력은 계속 받는다. 현행이 거부하던 입력만 거부한다.
- [ ] (미룸) 해석기를 도우미로 옮긴다. 핵심과 알림 해석기는 옮겼다. 컨트랙트 검증, 실행 조회, 구독, 확장의 해석기는 남았다.
- [x] 잘못된 입력 table-driven 테스트와 퍼즈(임의 문자열이 패닉을 만들지 않는다).
- [x] 스키마 타입은 `String` 그대로다. 스냅샷 변경 0.

## P6-10 DataLoader와 `Transaction.receipt`

- [x] 첫 항목: thunk를 돌려주는 형제 필드가 한 배치로 모이는지 작은 실험 테스트로 확인한다(graphql-go v0.8.1이 thunk를 지원하는 것은 소스로 확인했다). 결과와 선택한 방식(thunk 또는 선행 로딩)을 `progress.md`에 쓴다. 결과는 `progress-10.md`: thunk.
- [x] RED: 블록 20개와 트랜잭션, 영수증 조회의 SQL 수가 4회를 넘는다(`pgx.QueryTracer`). 배치 SQL은 있다(#284). 해석기는 아직 트랜잭션마다 영수증을 읽는다.
- [x] RED: `Transaction.receipt`가 일부 경로에서 `null`이다(GraphQL 목록, REST 주소 트랜잭션 경로 포함).
- [x] resolver를 넣었다(`v2-p0-6`은 넣지 않고 이 Phase로 넘겼다). 커밋은 로더와 나누지 않았다.
- [x] 요청 범위 로더를 컨텍스트에 둔다. 요청 사이 공유 없음.
- [x] (`ReceiptByTxHash` 외에는 하지 않음) `ReceiptByTxHash`, `ReceiptsByBlock`, `TxByHash`, `TokenMetadataByAddr` 로더. (`ReceiptByTxHash`만 만들었다. 나머지를 부모마다 읽는 중첩 필드가 지금 없다.)
- [x] 없는 영수증은 `null`. 일부만 없는 배치에서 항목별 없음이 구분된다.
- [x] 변환 함수의 `"receipt": nil` 기본값을 없앤다. 모든 경로의 응답이 같다.
- [x] `addressOverview`를 필드 해석기로 분해한다. `address { balance }`만 요청하면 `transactions`, `tokenBalances`, `rpcProxy` I/O가 0회(호출 횟수 목 카운터).
- [x] 응답 모양은 그대로다. 스냅샷 변경 0.
- [x] (하지 않음) 체인 전용 로더(`FeeDelegationByTx`, `WBFTByBlock`)는 `x/<chain>`이 `AddTypeField`와 로더로 등록한다. 체인 중립 패키지가 `x/`를 import하지 않는다(`TestOnlyProductsImportChains`, `coupling_test.go`). (만들지 않았다. 그런 중첩 필드가 `x/`에 지금 없다.)
- [x] `go test -race ./pkg/api/graphql/...`, `make test-postgres`. 전체 PostgreSQL 결과는 [마감 검증](closing-validation.md)에 있다.

## P6-11 스냅샷과 외부 RPC 분리

- [x] 선행: P6-10이 `addressOverview`를 필드로 분해했다.
- [x] RED: 실행 모드에서 `rpcProxy`를 500ms 지연시키는 동안 활성 `WithQuerySnapshot` 수가 0이 아니다.
- [x] 바꿔서 함: 500ms 지연 대신, 요청을 받은 가짜 노드가 열린 snapshot 수를 세고 PostgreSQL 시험은 노드 응답을 붙잡아 둔다(`progress-11.md`).
- [x] 해석기에 "외부 RPC 필요" 표시를 단다. 표시가 없으면 순수 DB.
- [x] `executeParsed`가 최상위 필드를 분류해 DB 부분은 짧은 스냅샷에서, RPC 부분은 밖에서 실행한다.
- [x] 결과를 한 응답으로 합친다. 필드 순서와 오류 위치(`path`)가 현행과 같다.
- [x] DB 부분의 높이를 `extensions.snapshot.height`에 쓴다.
- [x] RPC 부분도 `rpcproxy`의 캐시, 서킷브레이커, RPC5 예산을 거친다.
- [x] 비실행 모드의 동작이 같다(스냅샷이 없는 경로).
- [x] 변이는 스냅샷을 쓰지 않는다는 기존 규칙(`selectedReadOperation`)이 그대로다.

## P6-12 `ContractVerifier` 연결

- [x] 선행: `v2-p0-2`(검증기 보안, #272)와 `v2-p0-3`(인증, #289)이 머지됐다.
- [x] RED: 검증기가 연결된 핸들러에서 `verifyContract`가 "not configured"를 낸다.
- [x] 키 없는 `verifyContract` 호출이 etherscan 경로와 같은 결과를 내고 같은 상한과 덮어쓰기 규칙을 지키는 테스트(plan.md §6.9).
- [x] 작업 보드 후속 목록의 "V2-P6 연결 조건"을 지키는 테스트.
- [x] 바꿔서 함: `HandlerOptions`에 검증기 대신 `internal/verification.Service`를 넣고 `SetVerifier`는 지웠다(`progress-12.md` §2).
- [x] 단일 체인과 멀티체인 조립이 모두 넘긴다(멀티체인에 검증기가 없으면 비활성으로 문서화).
- [x] 스키마 스냅샷 변경 0(필드는 이미 있다).

## P6-13 `ChainRouterBuilder`

- [x] 선행: Phase 1의 App 분해 위치를 확인했다(`pkg/app/app_api.go`, 라우트 조립은 `pkg/api`).
- [x] 합치기 전에 두 모드의 조립 동작을 테스트로 고정했다(`progress-13a.md`, #344).
- [x] 리팩토링 커밋(`progress-13b.md`): 체인 하나의 핸들러 묶음을 만드는 빌더 하나로 단일 체인과 멀티체인 조립을 통합한다.
- [x] 단일 체인 REST가 따로 만드는 핸들러를 없앤다. REST가 같은 GraphQL 핸들러를 쓴다. RPC 프록시가 있으면 REST가 노드를 부르지 않도록 따로 만든다.
- [x] REST 테스트와 `routes_test.go`가 기댓값 변경 없이 통과한다.
- [x] 기능 커밋(따로): 플레이그라운드 HTML의 `endpoint`를 요청 경로에서 계산한다. RED: 멀티체인에서 `'/graphql'`이 나온다. 경로는 요청이 아니라 라우트 설정과 체인 id로 만든다(`progress-13c.md`).
- [x] 기능 커밋(따로): 만들다 실패한 핸들러를 정리한다. 다시 만들기에 실패하면 닫힌 핸들러를 캐시에서 빼고, 등록 라우트의 생성 함수가 panic하면 먼저 만든 구독 엔진을 닫는다. 500 응답의 문구를 원인에 맞춘다.
- [x] 이벤트 허브를 켠 서버의 `Stop`을 두 번 불러도 panic하지 않는다.
- [x] 멀티체인 RPC 프록시 필드가 비활성임을 스키마 설명과 문서에 쓴다(질문 9). 체인별 스키마에는 해당 필드가 없어 설명을 붙일 곳이 없다. 스키마는 바꾸지 않고 `docs/API.md`에 썼다.
- [x] `goleak` 통과. 서버를 멈추는 테스트의 `goleak.VerifyNone` 범위다. 패키지 전체 `TestMain` 검사는 두지 않았다.

## P6-14 스트림 기반 수정

- [x] 겹침 확인: `Stop`은 고쳐졌다(#273). `Take`와 연결 상한은 남아 있다.
- [x] RED: `Take` 뒤 큐의 원소에 이전 프레임 참조가 남는다.
- [x] `Take`에서 `clear(c.queue)`.
- [x] RED: 연결 수 상한이 없다. 전역 연결 수와 연결당 구독 수 상한(설정). 연결 초과는 업그레이드 전에 HTTP 429, 구독 초과는 그 id의 `error`로 거절한다(`subscription_stream.go`와 같은 방식).
- [x] 상한 설정의 기본값과 범위 검증(strict YAML).
- [x] `goleak`(`pkg/stream`).

## P6-15 역색인

- [x] 구독 10,000개에서 이벤트당 `match` 호출 수를 호출 카운터로 확인한다. 색인을 끈 변이가 실패함으로 RED를 대신했다. 필터 50,000건은 시험하지 않았다.
- [x] 구독 색인. 키는 종류마다 다르다(`progress-15.md` 1.1). 필터가 없는 구독은 와일드카드 목록.
- [x] `Publish`는 버킷을 모을 때만 읽기 잠금을 잡고 비교와 전달은 잠금 밖에서 한다. 맵 전체 copy-on-write는 구독 추가 비용이 제곱이라 쓰지 않는다(`progress-15.md` 1.2).
- [x] 같은 구독이 여러 경로로 후보가 돼도 한 번만 전달한다. 후보 순서는 등록 순서.
- [x] 동치 테스트: 색인 경로와 선형 경로의 전달 결과가 모든 구독에서 같다(퍼즈).
- [x] 구독과 해제가 동시에 일어나는 경쟁 테스트(`-race`).
- [x] 이벤트당 일치 비용이 일치 구독 수에 비례함을 호출 카운터로 확인한다(시간 측정이 아니다).
- [x] 새 동시성 케이스만 `GOMAXPROCS=1 go test -race -count=200 -run '^(Test<신규 케이스>)$' ./pkg/stream/...`.

## P6-16 마이크로 배칭

- [x] 선행: 질문 6이 정해졌다. 생략 합치기는 넣지 않는다(D27).
- [x] RED: `batchIntervalMs`를 보내도 프레임이 즉시 하나씩 나간다.
- [x] 협상 옵션 파싱과 범위 검증(0~250, 1~200). 범위 밖은 거부(close 4400). `latest`/`none`은 합치기를 빼기로 한 뒤의 결정(D27)에 따라 만들지 않았다(`progress-16.md`).
- [x] 기본값 0은 현행과 같은 즉시 전달이다.
- [x] 배치 타이머는 취소 가능하고 연결 종료 때 정리된다(`goleak`).
- [x] 배칭을 켜도 시퀀스마다 정확히 한 번 전달한다. 이벤트를 생략하는 합치기는 없다(D27).
- [x] 재편성 시 `reorg` 이벤트와 `removed: true` 보상 이벤트의 순서가 배칭에도 유지된다.
- [x] 느린 구독자는 배칭을 켜도 `1008 SLOW_SUBSCRIBER`와 `resumeFrom`으로 끊긴다.
- [x] 새 동시성 케이스만 CPU1/race/count200.

## P6-17 따라잡기 제한과 singleflight

- [x] RED: 500개 구독이 동시에 `fromSequence`로 재개하면 `ReadOutbox` 동시 실행이 444까지 올랐다(`progress-17.md` 3).
- [x] 동시 `catchUp` 전체가 아니라 `ReadOutbox` 동시 실행을 세마포어로 제한한다(`api.subscription_max_catch_up_reads`, 기본 2). 읽기를 10초 넘게 기다리면 그 구독만 `RETRY_LATER`와 `retryAfterMs`.
- [x] 같은 구간 읽기를 하나로 합친다. 읽기가 시작되기 전까지만 합류한다. 끝난 결과를 보관하는 캐시는 두지 않았다.
- [x] 모든 클라이언트가 중복과 누락 없이 시퀀스를 한 번씩 받는다(500개 구독 테스트).
- [x] `SEQUENCE_TOO_OLD`, `RESUME_UNSUPPORTED` 동작이 그대로다(검사 실패는 `Frame.Err`로 오도록 `resume_test.go`의 기대를 바꿨고 client 메시지는 같다). 따라잡는 중의 `SEQUENCE_TOO_OLD`는 연결을 끊지 않고 그 구독만 끝낸다.
- [x] 취소된 클라이언트가 합쳐진 읽기를 취소하지 않는다. 마지막 대기자가 떠나면 읽기가 끝난다.
- [x] 새 연결이나 풀이 없다. 읽기는 기존 경로다(INV-1).
- [x] `complete`한 구독의 따라잡기 고루틴이 바로 끝난다. 연결당 구독 상한이 진행 중인 따라잡기도 센다.
- [x] 클라이언트 주소마다의 구독 연결 몫과 `connection_init` 시한(설정, 기본값은 지금 동작).
- [x] 새 동시성 케이스만 CPU1/race/count200.

## P6-18 AST 구독

- [x] RED: 주석에 `"reorg"`가 있는 `newBlock` 구독이 `reorg`로 오판된다.
- [x] RED: 별칭, 프래그먼트, 변수 인자가 있는 구독이 오판되거나 실패한다.
- [x] 문서를 `graphql-go`의 파서로 한 번 파싱한다. 연산 종류와 루트 필드를 AST에서 읽는다. `operationName`과 루트 프래그먼트를 처리한다.
- [x] `payloadFormat`이 없는 연결은 지금 동작하는 문서를 계속 받는다(D29). `subscription`이 없는 문서와 루트 필드가 여럿인 문서는 연결마다 한 번 경고한다. 파서가 읽지 못하는 문서는 본문의 이름으로 받고 한 번 경고한다. 이름이 없으면 그 id에 오류로 답한다.
- [x] `payloadFormat: "graphql"`인 연결은 스키마로 검증하고 루트 필드 하나를 요구한다. `connection_ack`가 받은 값을 돌려준다. 모르는 값은 4400으로 닫는다.
- [x] `contains`, `containsHelper`, `registeredSubscriptionIn`의 문자열 검색을 없앤다. `subscription_test.go`의 `contains` 테스트를 파서 테스트로 바꾼다.
- [x] `payloadFormat: "graphql"`인 연결만 선택 집합과 별칭으로 페이로드를 투영한다.
- [x] 같은 연결만 숫자 필드를 쿼리와 같은 문자열로 낸다. 다른 연결의 바이트는 그대로다.
- [x] 스키마에 `chainConfig`, `validatorSet`을 선언한다. `fromSequence`, `filter`를 인자로 선언한다. 스냅샷 변경 사유를 기록한다.
- [x] `graphql-ws` 서브프로토콜 광고를 뺀다(D29). `graphql-transport-ws`는 그대로다.
- [x] `fromSequence` 재개, `streamSequence`, `SLOW_SUBSCRIBER` 동작이 그대로다(`subscription_engine_test.go`, `resume_test.go`).
- [x] 퍼즈: 임의 문서가 패닉이나 무한 대기를 만들지 않는다. 문서 길이 상한은 기존 요청 상한을 따른다.

## P6-19 WS 티켓 인증

- [x] 선행: `v2-p0-3`의 키 모델이 머지됐다(#289).
- [x] 티켓으로 연 스트림 연결도 `notify_write` 스코프 검사를 통과한다.
- [x] RED: `POST /v1/auth/ws-ticket`이 404. (실제로는 REST `/v1/*`가 받아 405였다.)
- [x] 티켓 발급: `X-API-Key` 인증, 30초 유효, 1회용, 불투명(추측 불가한 난수, `crypto/rand`).
- [x] 티켓은 시계를 주입받아 만료를 판단한다(테스트가 시간을 조작).
- [x] 한 번 사용하면 폐기. 재사용, 만료, 모르는 티켓은 401.
- [x] 맵 상한: 키당 발급 수, 전체 크기, 만료 청소.
- [x] `/v1/subscriptions/stream?ticket=`에서 티켓을 받는다. (`connection_init.payload`는 하지 않음. 알림 stream에는 `connection_init`이 없고, `/graphql/ws`는 key가 필요한 구독이 없어 티켓을 받지 않는다.)
- [x] 이 경로의 `?api_key=`를 다음 릴리스에서는 키 라벨마다 한 번 경고하며 받는다(D29). 값은 로그에 쓰지 않는다.
- [x] 그다음 릴리스(v0.5.0)에서 이 경로에 한해 거절한다(D29). [진행](progress-announced-removals.md)
- [x] 티켓이 로그에 남지 않는다.
- [x] 프로세스 로컬임을 문서에 쓴다.
- [x] 새 동시성 케이스(동시 사용 경쟁: 한 티켓을 동시에 두 번 쓰면 하나만 성공)만 CPU1/race/count200.

## P6-20 `/ws` 허브 제거

- [x] 선행: 질문 8이 정해졌다(D29).
- [x] `internal/api/websocket/`와 `/ws` 등록을 지운다.
- [x] 설정 키 `api.enable_websocket`, `--websocket`, `INDEXER_API_WEBSOCKET` 처리: 한 릴리스 동안 받고 시작할 때 경고한다. 기본값은 `false`다. 이 키만 켠 설정은 `/graphql/ws`를 안내하며 거절한다. `Config.Validate`의 "하나는 켜져 있어야 한다" 검사를 고친다.
- [x] v0.5.0에서 세 설정과 이 설정의 검사를 없앤다(D29). [진행](progress-announced-removals.md)
- [x] `CLAUDE.md`, `docs`의 `/ws` 언급을 고친다.
- [x] `goleak` 대상에서 해당 패키지가 빠진다.
- [x] `/ws`가 없음을 확인하는 라우트 테스트를 더한다.

## P6-21 프런트엔드 문서 26건 분류

- [x] `known-invalid.txt`의 26건을 이름만 바뀐 것, 모양이 다른 것, 서버가 제공한 적 없는 것으로 분류한다. 4건, 17건, 5건이다([progress-21](progress-21.md)).
- [x] 분류 표를 [progress-21.md](progress-21.md)에 쓴다. 각 건에 새 이름 또는 대체 쿼리를 쓴다. 같은 조회가 없는 건은 우회 방법과 빠지는 것을 적었다.
- [x] (해당 없음) 별칭을 더하기로 한 건만 별칭 PR을 만든다. 같은 PR에서 `known-invalid.txt`의 해당 줄을 지운다. (해당 없음: D27로 별칭을 더하지 않는다.)
- [x] `TestFrontendDocuments`가 통과한다.
- [x] 마이그레이션 표 본문은 Phase 8이 쓴다. 이 항목은 분류까지다. (남김: Phase 8의 일이다.)

## P6-22 압축, CBOR, `LISTEN` (보류)

- [ ] (미룸, D29) 이번 Phase에서 하지 않는다.

## P6-23 알림 페이로드 v2 (D17)

- [x] 질문 12를 정했다(D27): durable 경로의 본문은 저장소에서 읽는다.
- [x] RED: StableNet `0x16` 트랜잭션의 v2 알림이 fast, durable(아웃박스), `outbox: false`에서 같은 바이트이고, 타입 `0x16`과 모델 hash를 싣는다는 테스트가 실패한다.
- [x] v1 페이로드 바이트가 바뀌지 않는다: `go test ./pkg/app -run TestGoldenEventEncodings`(Pebble, PostgreSQL).
- [x] 스트림, webhook, Slack, 이메일이 같은 버전 규칙을 쓴다. `docs/CONFIG.md`의 알림 절에 v1과 v2를 함께 적는다.

## P6-24 불변 변수 값의 기록과 표시 (D24)

- [x] 선행: 같은 불변 변수의 모든 위치가 같은 값인지 확인하는 검사가 머지됐다.
- [x] 검증 기록에 불변 변수별 값과 위치를 남긴다. 이전 기록은 값 없이 읽힌다(Pebble, PostgreSQL). 상한을 넘으면 남기지 않는다.
- [x] GraphQL에 nullable 필드로 더한다. 기존 필드와 Etherscan 응답은 바꾸지 않는다. `addressOverview.verificationInfo`에서는 `null`이다([progress-24](progress-24.md)).
- [x] 값은 배포 코드에서 읽은 그대로이며 검증기가 보증하지 않는다고 필드 설명과 문서에 쓴다.

## 마무리 (모든 하위 작업 공통)

- [x] `gofmt`, `go vet`, `GOTOOLCHAIN=go1.26.8 make lint`.
- [x] `go test -race ./pkg/api/... ./pkg/stream/... ./internal/api/...`.
- [x] 스키마와 메서드 목록 스냅샷: `go test ./pkg/app -run 'TestSchemaSnapshot|TestMethodsStayServed|TestFrontendDocuments'`.
- [x] 영향받은 PostgreSQL 케이스는 `make test-postgres`.
- [x] 스트림 변경은 `INDEXER_LOAD_SLO=1 make test-slo`(기존 하니스). 결과를 `progress.md`에 쓴다. 새 성능 측정이 아니다.
- [x] 새 동시성 케이스만 CPU1/race/count200.
- [x] 비밀값, DSN, 사내 URL, 티켓 번호가 없다.
- [x] 커밋은 영어 Conventional Commits, 명시 경로 스테이징. `progress.md`에 실행한 명령과 결과를 쓴다.
