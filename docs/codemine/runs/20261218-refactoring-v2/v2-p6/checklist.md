# V2-P6 체크리스트

[plan.md](plan.md)를 따른다. 항목 하나가 커밋 하나 크기다. 구현 서브에이전트는 끝낸 항목을 `progress.md`에 옮겨 적는다.
기능과 결함 수정 항목은 RED 테스트를 먼저 쓰고 실패를 확인한 뒤 고친다. 리팩토링 항목은 Golden/Snapshot/PortTest 기댓값을 바꾸지 않는다.

## 착수 전 (모든 하위 작업 공통)

- [ ] 사용자가 [plan.md](plan.md) 열린 질문 1~11에 답했다.
- [ ] 설계서 정정 12건(plan.md §4)이 설계서와 검증서에 반영됐다(`switch` 60개, 프런트엔드 26건 포함).
- [ ] `v2-p0-1`, `v2-p0-3`, `v2-p0-4`, `v2-p0-6`의 plan.md와 `progress.md`를 열어 plan.md §3의 겹침 표를 실제 상태로 갱신했다. 이미 고쳐진 항목은 해당 하위 작업에서 뺐다.
- [ ] 선행 Phase(plan.md §7.1)의 진행 상태를 확인했다.
- [ ] 새 외부 의존성은 사용자 승인 뒤에만 `go.mod`에 들어간다. 후보와 검토 항목은 plan.md §7.2다.
- [ ] 스키마 스냅샷(`pkg/app/testdata/api/*`)을 바꾸는 PR은 `-update`를 쓰고 사유를 `progress.md`에 쓴다.

## P6-1 JSON-RPC 2.0 적합성 (선행 없음)

- [ ] RED: `id` 없는 요청(알림)에 응답이 나간다.
- [ ] RED: 성공 결과가 nil인 응답에 `result` 키가 있는지 확인하는 테스트. 어떤 핸들러가 nil을 돌려주는지 전수로 센다(결과를 `progress.md`에 기록).
- [ ] RED: 배치 안의 알림이 응답 배열에 들어간다.
- [ ] `Request.ID`를 `json.RawMessage`로 바꾼다. `id: null`과 `id` 없음을 구분한다.
- [ ] 알림은 응답하지 않는다. 모두 알림인 배치는 본문이 없다.
- [ ] 성공 응답은 `result`를 항상 쓴다. `omitempty`를 없앤다(응답 구조체 분리 또는 `MarshalJSON`).
- [ ] 잘못된 파라미터는 `-32602`, 모르는 메서드는 `-32601`, 배치 항목별 오류 격리를 확인하는 테스트.
- [ ] v1 응답 바이트가 바뀌는 곳을 목록으로 만든다. 바뀌면 P6-5에서 옛 모양을 유지할지 결정을 `progress.md`에 쓴다.
- [ ] `go test -race ./pkg/api/jsonrpc/...`. 기존 `TestMethodsStayServed`가 통과한다.

## P6-2 `Spec`과 레지스트리 어댑터

- [ ] 선행: `v2-p0-3`의 스코프 모델이 머지됐다. 아니면 `RequiredScope`는 자리만 두고 검사하지 않는다고 `progress.md`에 쓴다.
- [ ] RED: 등록된 내장 메서드 중 `Spec`이 없는 것의 수가 0이 아니다.
- [ ] `Spec`, `ParamDescriptor`, `ResultDescriptor`, `ErrorDescriptor`, `DeprecationInfo`, 열거형(`ProtocolVersion`, `ParamStructure`, `AccessMode`).
- [ ] 레지스트리는 인스턴스다. `NewServer`가 만든다. 전역 상태를 더하지 않는다.
- [ ] `RegisterSpec`을 더하고 기존 `RegisterMethod`, `RegisterMutationMethod`를 호환 경로로 둔다.
- [ ] 내장 60개 메서드를 어댑터로 등록한다. 손으로 쓴 `Params` 기술자.
- [ ] 디스패치를 `switch`에서 레지스트리 조회로 바꾼다. 동작은 같다(`TestMethodsStayServed`, 기존 핸들러 테스트).
- [ ] 변이 판별을 `Spec.Access`로 모은다(`methods.go:99`의 이름 검사를 없앤다). 스냅샷 면제 대상이 같다.
- [ ] `notification_` 인증 검사를 `RequiredScope` 검사로 옮긴다. 응답 코드 `-32001`이 같다.
- [ ] 어댑터 항목마다 기술자로 만든 최소 유효 요청이 `InvalidParams`가 아님을 확인하는 table-driven 테스트.
- [ ] 메서드 목록 파일(`jsonrpc-methods.txt`)을 레지스트리에서 생성한다. `-update`로 갱신하고 평소에는 비교한다. `notification_checkExpressions`가 추가된다(사유를 기록).
- [ ] 중복 이름 등록은 오류.
- [ ] `go test -race ./pkg/api/jsonrpc/... ./pkg/app -run 'TestMethodsStayServed'`.

## P6-3 OpenRPC 1.3.2

- [ ] 질문 1이 정해졌다. 의존성을 쓰는 경우 공급망 검토가 끝났고 사용자 승인이 있다.
- [ ] RED: `rpc.discover`가 `-32601`, `GET /openrpc.json`이 404.
- [ ] 타입에서 JSON Schema를 뽑는 작은 반사 코드. 지원 타입 table-driven 테스트(구조체, 슬라이스, 맵, 포인터, 기본형, `json.RawMessage`, 주소, 해시, `*big.Int`).
- [ ] 지원하지 않는 타입은 등록 시 오류. 오류 경로 테스트.
- [ ] 문서 생성은 결정적이다. 같은 입력을 두 번 만들어 바이트 비교. 맵 순회는 정렬.
- [ ] 서버 시작 시 한 번 만들어 `atomic.Pointer`에 둔다. 켜진 기능에 따라 메서드 집합이 달라진다.
- [ ] `rpc.discover`, `GET /openrpc.json`, `GET /v{N}/openrpc.json`, `GET /chains/{id}/v{N}/openrpc.json`, `rpc_modules`.
- [ ] 전수 일치: 레지스트리의 모든 메서드가 문서에 있고, 문서의 모든 메서드를 최소 요청으로 호출하면 `-32601`이 아니다.
- [ ] 메타 스키마 파일을 가져온다(출처, 날짜, 해시를 기록). 가져오기는 네트워크 요청이므로 사용자 승인 뒤에 한다.
- [ ] 메타 스키마 검증 테스트(또는 질문 1의 대체 검사).
- [ ] v2 문서의 이전 스냅샷 대비 제거, 타입 변경을 실패로 보는 호환 검사 테스트.
- [ ] 멀티체인에서 체인마다 켜진 기능이 다른 문서를 만든다.

## P6-4 프로토콜 버전 경로와 협상

- [ ] RED: `/v2/rpc`(또는 질문 3에서 정한 경로)가 404.
- [ ] 경로와 헤더 `X-Indexer-Protocol-Version`을 읽는다. 둘이 다르면 `400`.
- [ ] 기본 경로 `/rpc`는 v1이다. 설정으로 v2로 올릴 수 있다.
- [ ] 단일 체인과 멀티체인(`/chains/{id}/...`) 모두 같은 코드로 만든다.
- [ ] 오류 코드 표(`ErrorDescriptor`). 기존 코드(`-32000`, `-32001`, `-32050`)를 옮긴다.
- [ ] v2 응답에 `schemaVersion`, `protocolVersion`.
- [ ] REST `/v1/*` 라우트와 충돌이 없다는 테스트(`RESTPath`를 바꿔도).

## P6-5 v1 번역기

- [ ] RED: v1 호출에 `Deprecation` 헤더가 없다.
- [ ] v1 이름(`getBlock` 등)을 v2 `Spec`에 이어 준다. 응답 바이트가 번역기 도입 전과 같다(Phase 0 이후 기준).
- [ ] v1은 이름 있는 객체만 받는다. 배열은 `-32602`.
- [ ] `Deprecation: true`, `Sunset`(`Spec`의 날짜가 있을 때만), 메트릭 `api_deprecated_method_calls_total{method}`.
- [ ] 같은 데이터에 대한 v1과 v2의 의미 동치 매트릭스 테스트.
- [ ] 없는 블록이 v1에서는 오류(`block not found`), v2에서는 `null`임을 고정한다.
- [ ] 메트릭 레이블 카디널리티는 등록된 메서드 이름으로 한정한다(모르는 이름은 `unknown`).

## P6-6 `GET /version`

- [ ] RED: 응답에 `protocolVersions` 키가 없다.
- [ ] `api.Options`로 빌드 버전과 커밋을 주입한다(`cmd/cli`가 넘긴다). `pkg/api`가 `cmd`를 import하지 않는다.
- [ ] 키 `version`, `name`은 유지한다. `buildVersion`, `gitCommit`, `protocolVersions`, `defaultProtocolVersion`, `openrpcVersion`, `graphqlSchemaHash`, `chainProfile`, `enabledFeatures`를 더한다.
- [ ] `graphqlSchemaHash`는 핸들러 생성 시점에 한 번 계산한다. 스냅샷과 같은 정규화. 같은 스키마는 같은 해시.
- [ ] 멀티체인은 `/chains/{id}/version`.
- [ ] 비밀, 경로, 호스트 이름이 응답에 없다.

## P6-7 v2 메서드와 표준 `eth_*`

- [ ] 선행: 질문 2, 4가 정해졌다.
- [ ] RED: `eth_chainId` 등이 `-32601`.
- [ ] 이름 표 초안을 `progress.md`에 쓰고 사용자 검토를 받는다.
- [ ] 메서드마다 인라인 구조체를 이름 있는 `Req` 타입으로 꺼내 타입 핸들러로 옮긴다(기계적 변환, 메서드당 한 커밋 또는 묶음 커밋).
- [ ] `eth_chainId`, `eth_blockNumber`, `eth_getBlockByNumber`, `eth_getBlockByHash`, `eth_getTransactionByHash`, `eth_getTransactionReceipt`, `net_version`, `web3_clientVersion`.
- [ ] 블록 태그 처리. 못 받는 태그는 `-32602`와 이유.
- [ ] 16진 수량과 해시 형식 검증(앞의 0, 길이). 오류 경로 table-driven.
- [ ] `eth_getBalance`는 `balance.native`가 켜진 경우만. 없으면 0이 아니라 오류.
- [ ] 기존 `eth_*` 7개의 동작이 바뀌지 않는다.
- [ ] 메서드 이전마다 v1과 v2 동치 테스트.

## P6-8 GraphQL 분해와 `TypeRegistry`

- [ ] 선행: Phase 1이 머지됐다(`gqlgen`, `schema.graphql` 제거).
- [ ] 기존 `types_*.go` 이름과 겹치지 않는 분해 계획을 `progress.md`에 쓴다.
- [ ] `types.go`를 도메인 파일로 나눈다(이동만, 내용 변경 없음). 스냅샷 변경 0.
- [ ] 전역 `*graphql.Object`를 `TypeRegistry` 인스턴스로 옮긴다. 스키마 빌더마다 만든다.
- [ ] `BigIntType`, `HashType` 등 확장용 노출(`extension.go:149-153`)을 레지스트리 접근자로 바꾼다. 확장 패키지(`x/stablenet/*/api`, `internal/features/*/api`)를 같이 고친다.
- [ ] RED→GREEN: 한 프로세스에서 스키마를 둘 만들어도 서로 영향이 없다(멀티체인 시나리오).
- [ ] `AddTypeField` 추가. 중복은 패닉. 다른 스키마에 새지 않는다.
- [ ] `TestSchemaSnapshot`, `TestSchemaSnapshotFullOptions`, `TestFrontendDocuments`가 기댓값 변경 없이 통과한다.

## P6-9 인자 검증 도우미

- [ ] 현행 해석기들이 받던 입력 형식을 모은다(대소문자, `0x` 접두 등). `progress.md`에 표로 쓴다.
- [ ] RED: 잘못된 주소, 해시, 정수, 바이트가 해석기마다 다른 오류를 낸다.
- [ ] `argAddress`, `argHash`, `argBigInt`, `argBytes`. 오류는 `extensions.code = "INVALID_ARGUMENT"`와 인자 이름.
- [ ] 현행이 받던 입력은 계속 받는다. 현행이 거부하던 입력만 거부한다.
- [ ] 해석기를 도우미로 옮긴다(파일 단위 커밋).
- [ ] 잘못된 입력 table-driven 테스트와 퍼즈(임의 문자열이 패닉을 만들지 않는다).
- [ ] 스키마 타입은 `String` 그대로다. 스냅샷 변경 0.

## P6-10 DataLoader와 `Transaction.receipt`

- [ ] 첫 항목: graphql-go v0.8.1이 해석기의 지연 반환(thunk)을 지원하는지 작은 실험 테스트로 확인한다. 결과와 선택한 방식(thunk 또는 선행 로딩)을 `progress.md`에 쓴다.
- [ ] RED: 블록 20개와 트랜잭션, 영수증 조회의 SQL 수가 4회를 넘는다(`pgx.QueryTracer`). 이 게이트는 Phase 3A 머지 뒤에만 건다. 그 전에는 호출 횟수(포트 래퍼)로 센다.
- [ ] RED: `Transaction.receipt`가 일부 경로에서 `null`이다(GraphQL 목록, REST 주소 트랜잭션 경로 포함).
- [ ] `v2-p0-6`이 넣은 최소 resolver가 있으면 그 위에 로더를 얹는다. 없으면 resolver를 먼저 넣는 커밋을 따로 둔다.
- [ ] 요청 범위 로더를 컨텍스트에 둔다. 요청 사이 공유 없음.
- [ ] `ReceiptByTxHash`, `ReceiptsByBlock`, `TxByHash`, `TokenMetadataByAddr` 로더.
- [ ] 없는 영수증은 `null`. 일부만 없는 배치에서 항목별 없음이 구분된다.
- [ ] 변환 함수의 `"receipt": nil` 기본값을 없앤다. 모든 경로의 응답이 같다.
- [ ] `addressOverview`를 필드 해석기로 분해한다. `address { balance }`만 요청하면 `transactions`, `tokenBalances`, `rpcProxy` I/O가 0회(호출 횟수 목 카운터).
- [ ] 응답 모양은 그대로다. 스냅샷 변경 0.
- [ ] 체인 전용 로더(`FeeDelegationByTx`, `WBFTByBlock`)는 `x/<chain>`이 `AddTypeField`와 로더로 등록한다. 체인 중립 패키지가 `x/`를 import하지 않는다(`TestOnlyProductsImportChains`, `coupling_test.go`).
- [ ] `go test -race ./pkg/api/graphql/...`, `make test-postgres`.

## P6-11 스냅샷과 외부 RPC 분리

- [ ] 선행: P6-10이 `addressOverview`를 필드로 분해했다.
- [ ] RED: 실행 모드에서 `rpcProxy`를 500ms 지연시키는 동안 활성 `WithQuerySnapshot` 수가 0이 아니다.
- [ ] 해석기에 "외부 RPC 필요" 표시를 단다. 표시가 없으면 순수 DB.
- [ ] `executeParsed`가 최상위 필드를 분류해 DB 부분은 짧은 스냅샷에서, RPC 부분은 밖에서 실행한다.
- [ ] 결과를 한 응답으로 합친다. 필드 순서와 오류 위치(`path`)가 현행과 같다.
- [ ] DB 부분의 높이를 `extensions.snapshot.height`에 쓴다(`v2-p0-6`이 이미 비슷한 것을 넣었으면 재사용).
- [ ] RPC 부분도 `rpcproxy`의 캐시, 서킷브레이커, RPC5 예산을 거친다.
- [ ] 비실행 모드의 동작이 같다(스냅샷이 없는 경로).
- [ ] 변이는 스냅샷을 쓰지 않는다는 기존 규칙(`selectedReadOperation`)이 그대로다.

## P6-12 `ContractVerifier` 연결

- [ ] 선행: `v2-p0-2`(검증기 보안)와 `v2-p0-3`(인증)이 머지됐다. 아니면 시작하지 않는다.
- [ ] RED: 검증기가 연결된 핸들러에서 `verifyContract`가 "not configured"를 낸다.
- [ ] RED: 인증 없는 `verifyContract` 호출이 거부된다.
- [ ] `HandlerOptions`에 검증기 필드, `NewHandlerWithOptions`에서 `SetVerifier` 호출.
- [ ] 단일 체인과 멀티체인 조립이 모두 넘긴다(멀티체인에 검증기가 없으면 비활성으로 문서화).
- [ ] 스키마 스냅샷 변경 0(필드는 이미 있다).

## P6-13 `ChainRouterBuilder`

- [ ] 선행: Phase 1의 App 분해 위치를 확인했다.
- [ ] 리팩토링 커밋: 체인 하나의 핸들러 묶음을 만드는 빌더 하나로 단일 체인과 멀티체인 조립을 통합한다.
- [ ] 단일 체인 REST가 따로 만드는 핸들러(`server.go:350`)를 없앤다. REST가 같은 GraphQL 핸들러를 쓴다.
- [ ] REST 테스트와 라우트 표(`routes_test.go`)가 기댓값 변경 없이 통과한다. 제한 적용 때문에 달라지는 응답이 있으면 목록으로 `progress.md`에 쓴다.
- [ ] 기능 커밋(따로): 플레이그라운드 HTML의 `endpoint`를 요청 경로에서 계산한다. RED: 멀티체인에서 `'/graphql'`이 나온다.
- [ ] 멀티체인 RPC 프록시 필드가 비활성임을 스키마 설명과 문서에 쓴다(질문 9).
- [ ] `goleak` 통과.

## P6-14 스트림 기반 수정

- [ ] `v2-p0-4`가 `Take`, 연결 상한, `Stop`을 고쳤는지 확인하고 고쳐진 항목은 뺀다.
- [ ] RED: `Take` 뒤 큐의 원소에 이전 프레임 참조가 남는다.
- [ ] `Take`에서 `clear(c.queue)`.
- [ ] RED: 연결 수 상한이 없다. 전역 연결 수와 연결당 구독 수 상한(설정). 초과 시 거절과 `1008`.
- [ ] 상한 설정의 기본값과 범위 검증(strict YAML).
- [ ] `goleak`(`pkg/stream`).

## P6-15 역색인

- [ ] RED: 구독 10,000개, 필터 50,000건에서 이벤트당 `match` 호출 수가 구독 수에 비례한다(호출 카운터).
- [ ] 구독 색인(`kind → address → topic0 → market`). 필터가 없는 구독은 와일드카드 목록.
- [ ] `atomic.Pointer`로 교체(copy-on-write). `Publish`는 락 없이 읽는다.
- [ ] 같은 구독이 여러 경로로 후보가 돼도 한 번만 전달한다. 후보 순서는 등록 순서.
- [ ] 동치 테스트: 색인 경로와 선형 경로의 전달 결과가 모든 구독에서 같다(퍼즈).
- [ ] 구독과 해제가 동시에 일어나는 경쟁 테스트(`-race`).
- [ ] 이벤트당 일치 비용이 일치 구독 수에 비례함을 호출 카운터로 확인한다(시간 측정이 아니다).
- [ ] 새 동시성 케이스만 `GOMAXPROCS=1 go test -race -count=200 -run '^(Test<신규 케이스>)$' ./pkg/stream/...`.

## P6-16 마이크로 배칭과 합치기

- [ ] 선행: 질문 6이 정해졌다.
- [ ] RED: `batchIntervalMs`를 보내도 프레임이 즉시 하나씩 나간다.
- [ ] 협상 옵션 파싱과 범위 검증(0~250, 1~200, `latest`/`none`). 범위 밖은 거부.
- [ ] 기본값 0은 현행과 같은 즉시 전달이다.
- [ ] 배치 타이머는 취소 가능하고 연결 종료 때 정리된다(`goleak`).
- [ ] `coalesce: latest`: 질문 6의 결정대로 `seq` 범위를 싣는다(또는 합치기 없음).
- [ ] 재편성 시 `reorg` 이벤트와 `removed: true` 보상 이벤트의 순서가 배칭에도 유지된다.
- [ ] 느린 구독자는 배칭을 켜도 `1008 SLOW_SUBSCRIBER`와 `resumeFrom`으로 끊긴다.
- [ ] 새 동시성 케이스만 CPU1/race/count200.

## P6-17 따라잡기 제한과 singleflight

- [ ] RED: 500명이 동시에 `fromSequence`로 재연결하면 `ReadOutbox` 동시 실행 수가 구독 수만큼 오른다(카운터).
- [ ] 동시 `catchUp` 세마포어(상한은 설정). 대기 시간 상한을 넘으면 `RETRY_LATER`와 재시도 힌트.
- [ ] 같은 구간 읽기를 하나로 합친다(singleflight). 보관하는 캐시가 있으면 크기와 수명 상한.
- [ ] 모든 클라이언트가 중복과 누락 없이 시퀀스를 한 번씩 받는다(500명 테스트).
- [ ] `SEQUENCE_TOO_OLD`, `RESUME_UNSUPPORTED` 동작이 그대로다(`resume_test.go`).
- [ ] 취소된 클라이언트가 합쳐진 읽기를 취소하지 않는다. 마지막 대기자가 떠나면 읽기가 끝난다.
- [ ] 새 연결이나 풀이 없다. 읽기는 기존 경로다(INV-1).
- [ ] 새 동시성 케이스만 CPU1/race/count200.

## P6-18 AST 구독

- [ ] RED: 주석에 `"reorg"`가 있는 `newBlock` 구독이 `reorg`로 오판된다.
- [ ] RED: 별칭, 프래그먼트, 변수 인자가 있는 구독이 오판되거나 실패한다.
- [ ] 문서를 `graphql-go`의 파서로 한 번 파싱한다. 연산 종류와 루트 필드를 AST에서 읽는다. 루트 필드가 둘 이상이면 오류.
- [ ] `contains`, `containsHelper`, `registeredSubscriptionIn`의 문자열 검색을 없앤다. `subscription_test.go`의 `contains` 테스트를 파서 테스트로 바꾼다.
- [ ] 선택 집합으로 페이로드를 투영한다.
- [ ] 큰 정수와 숫자 필드는 쿼리와 같은 문자열로 낸다(`subscription.go:806-808`).
- [ ] 스키마에 `chainConfig`, `validatorSet`을 선언한다. `fromSequence`, `filter`를 인자로 선언한다. 스냅샷 변경 사유를 기록한다.
- [ ] `graphql-ws` 서브프로토콜 광고를 질문 7의 결정대로 처리한다.
- [ ] `fromSequence` 재개, `streamSequence`, `SLOW_SUBSCRIBER` 동작이 그대로다(`subscription_engine_test.go`, `resume_test.go`).
- [ ] 퍼즈: 임의 문서가 패닉이나 무한 대기를 만들지 않는다. 문서 길이 상한은 기존 요청 상한을 따른다.

## P6-19 WS 티켓 인증

- [ ] 선행: `v2-p0-3`의 키 모델.
- [ ] RED: `POST /v1/auth/ws-ticket`이 404.
- [ ] 티켓 발급: `X-API-Key` 인증, 30초 유효, 1회용, 불투명(추측 불가한 난수, `crypto/rand`).
- [ ] 티켓은 시계를 주입받아 만료를 판단한다(테스트가 시간을 조작).
- [ ] 한 번 사용하면 폐기. 재사용, 만료, 모르는 티켓은 401.
- [ ] 맵 상한: 키당 발급 수, 전체 크기, 만료 청소.
- [ ] `/v1/subscriptions/stream`과 `connection_init.payload`에서 티켓을 받는다.
- [ ] 이 경로에서 `?api_key=`를 거부한다.
- [ ] 티켓이 로그에 남지 않는다.
- [ ] 프로세스 로컬임을 문서에 쓴다.
- [ ] 새 동시성 케이스(동시 사용 경쟁: 한 티켓을 동시에 두 번 쓰면 하나만 성공)만 CPU1/race/count200.

## P6-20 `/ws` 허브 제거

- [ ] 선행: 질문 8이 정해졌다.
- [ ] `internal/api/websocket/`와 `/ws` 등록을 지운다.
- [ ] 설정 키 처리: 경고 후 무시 또는 제거(질문 8). `Config.Validate`의 "하나는 켜져 있어야 한다" 검사를 고친다.
- [ ] `CLAUDE.md`, `docs`의 `/ws` 언급을 고친다.
- [ ] `goleak` 대상에서 해당 패키지가 빠진다.
- [ ] 라우트 표 테스트가 `/ws`가 없음을 확인한다.

## P6-21 프런트엔드 문서 26건 분류

- [ ] `known-invalid.txt`의 26건을 이름만 바뀐 것, 모양이 다른 것, 서버가 제공한 적 없는 것으로 분류한다.
- [ ] 분류 표를 `progress.md`에 쓴다. 각 건에 새 이름 또는 대체 쿼리를 쓴다.
- [ ] 별칭을 더하기로 한 건만 별칭 PR을 만든다. 같은 PR에서 `known-invalid.txt`의 해당 줄을 지운다.
- [ ] `TestFrontendDocuments`가 통과한다.
- [ ] 마이그레이션 표 본문은 Phase 8이 쓴다. 이 항목은 분류까지다.

## P6-22 압축, CBOR, `LISTEN` (보류)

- [ ] 질문 7 결정 전에는 시작하지 않는다.

## P6-23 알림 페이로드 v2 (D17)

- [ ] 질문 12 결정 전에는 시작하지 않는다.
- [ ] RED: StableNet `0x16` 트랜잭션의 v2 알림이 fast, durable(아웃박스), `outbox: false`에서 같은 바이트이고, 타입 `0x16`과 모델 hash를 싣는다는 테스트가 실패한다.
- [ ] v1 페이로드 바이트가 바뀌지 않는다: `go test ./pkg/app -run TestGoldenEventEncodings`(Pebble, PostgreSQL).
- [ ] 스트림, webhook, Slack, 이메일이 같은 버전 규칙을 쓴다. `docs/CONFIG.md`의 알림 절에 v1과 v2를 함께 적는다.

## 마무리 (모든 하위 작업 공통)

- [ ] `gofmt`, `go vet`, `GOTOOLCHAIN=go1.26.8 make lint`.
- [ ] `go test -race ./pkg/api/... ./pkg/stream/... ./internal/api/...`.
- [ ] 스키마와 메서드 목록 스냅샷: `go test ./pkg/app -run 'TestSchemaSnapshot|TestMethodsStayServed|TestFrontendDocuments'`.
- [ ] 영향받은 PostgreSQL 케이스는 `make test-postgres`.
- [ ] 스트림 변경은 `INDEXER_LOAD_SLO=1 make test-slo`(기존 하니스). 결과를 `progress.md`에 쓴다. 새 성능 측정이 아니다.
- [ ] 새 동시성 케이스만 CPU1/race/count200.
- [ ] 비밀값, DSN, 사내 URL, 티켓 번호가 없다.
- [ ] 커밋은 영어 Conventional Commits, 명시 경로 스테이징. `progress.md`에 실행한 명령과 결과를 쓴다.
