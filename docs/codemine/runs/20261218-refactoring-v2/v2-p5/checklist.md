# V2-P5 체크리스트

[plan.md](plan.md)를 따른다. 항목 하나가 커밋 하나 크기다. 구현 서브에이전트는 끝낸 항목을 `progress.md`에 옮겨 적는다.
모든 기능 항목은 RED 테스트를 먼저 쓰고 실패를 확인한 뒤 고친다. 리팩토링 항목은 Golden/Snapshot/PortTest 기댓값을 바꾸지 않는다.

## 착수 전 (모든 하위 작업 공통)

- [ ] 사용자가 [plan.md](plan.md) 열린 질문 1~9에 답했다.
- [ ] 설계서 정정 11건(plan.md §3)이 설계서에 반영됐다.
- [ ] 선행 Phase(plan.md §6.1)의 진행 상태를 확인했다.
- [ ] `v2-p0-5`가 `BytecodeSize`를 고쳤는지 확인했다(`internal/features/address/address.go:81`). 안 고쳤으면 멈추고 보고한다.
- [ ] 새 외부 의존성이 필요해지면 멈추고 보고한다(현재 계획은 의존성 없음).

## P5-1 `ArtifactBag` 코어 (선행 없음)

- [x] RED: 같은 키 `Put` 뒤 `Get`이 값을 돌려주는 테스트가 컴파일되지 않는다(타입이 없다).
- [x] `ArtifactKey[T]`, `NewArtifactKey`, `PutArtifact`, `GetArtifact`. `Block`에 비공개 필드.
- [x] 같은 키 두 번 `Put`은 오류(패닉 아님).
- [x] `Put`하지 않은 키의 `Get`은 `ok=false`. 빈 슬라이스를 `Put`하면 `ok=true`.
- [x] 키 타입이 다르면 컴파일 오류(제네릭). 같은 이름 다른 타입 키를 쓰면 `Get`이 `ok=false`.
- [x] 한 `Block`이 한 고루틴에서만 쓰인다는 doc comment. `BlockPreparer`가 가방을 쓰지 않음을 테스트로 고정. 준비 단계에서 넣은 값이 처리기에 닿지 않음을 고정했다([progress-1.md](progress-1.md)).
- [x] 새 `Block`은 빈 가방이다(트랜잭션 재시도는 `featureBlock()`을 다시 부른다, `fetched.go:135`).
- [x] `go test -race ./pkg/feature/...`.

## P5-2 `dex.trades` Put, `agg.*` Get

- [x] RED: `agg.candles` 블록 처리 중 `ListDexTradesInBlock`이 1회 이상 불린다(호출 횟수를 세는 저장소 래퍼).
- [x] RED: 거래 0건 블록에서 `agg`가 읽지 않는다(빈 목록과 "없음"의 구분).
- [x] `dex.TradesKey`와 `dex.trades`의 `PutArtifact`(거래 없어도 빈 목록).
- [x] `agg.candles`: `GetArtifact`가 `ok`이면 사용, 아니면 `ListDexTradesInBlock`.
- [x] `agg.timeseries`의 `dex` 시리즈도 같은 규칙.
- [x] 두 경로의 거래 목록이 같음(순서 포함)을 확인하는 테스트(Pebble, PostgreSQL).
- [x] 백필(`Only(name)`)에서 가방이 없어도 결과가 같다.
- [x] `Requires`, `After`는 그대로.
- [x] `RecomputeCandles`, `RecomputeSeries`와 동치 테스트가 그대로 통과한다.
- [x] 블록당 대기열 비움 횟수를 전후로 측정해 `progress-1.md`에 기록한다(측정 결과 줄지 않았다)(`pending.go` flush 카운터 또는 `pgx.QueryTracer`, 게이트 아님).

## P5-3 `featuretest` 다섯 번째 경로

- [x] RED: 재편성 뒤 재색인 경로를 요구하는 호출이 `Check`에 없다.
- [x] `testchain.Chain.Reorg(keep)`로 블록을 되돌리고 다른 블록으로 다시 쌓은 뒤 색인한다. 깊이는 호출자가 정한다(undo 창 128블록까지). "10블록" 고정은 두지 않았다([progress-3.md](progress-3.md)).
- [x] 같은 체인을 처음부터 색인한 결과와 키 공간이 같은지 비교한다.
- [x] 기존 네 경로의 동작은 바꾸지 않는다. 다섯 번째는 `Check` 필드로 켠다.
- [x] `agg.*`, `dex.trades`에 적용한다. 기존 소비자(`examples/receipts`) 테스트가 그대로 통과한다.
- [x] 문서 주석의 "재편성은 검사하지 않는다"를 고친다(`featuretest.go:55`).

## P5-4 `token.holders`

- [x] RED: 전송 처리 뒤 `GetTokenHolders`가 빈 결과다.
- [x] 기능 이름, `Requires: token.transfers`, 기본 꺼짐(질문 1 결정에 따름), `OrderIndependent` 아님.
- [x] 로그 순서대로 `ProcessERC20TransferForHolders` 호출. 입력은 가방 우선, 없으면 `ReadTransfer`.
- [x] 음수 보정 횟수 계수. 알려진 토큰의 보정은 따로 센다.
- [x] 재시작 뒤 잔액과 보유자 수 드리프트 0(`featuretest`).
- [x] RED→GREEN: 재편성 뒤 값 복원(`token_holders`, `token_holder_stats`의 `undo_track`).
- [x] 늦게 켜서 백필해도 같은 결과(오프라인 순차 백필).
- [x] Pebble과 PostgreSQL 모두 `porttest`와 `TestPostgresMatchesPebble` 통과.
- [x] `docs`에 "이벤트 기반 잔액" 한계를 쓴다.

## P5-5 `internalTransactions` 읽기 경로 (질문 2 결정 뒤)

- [x] RED: 실행 모드에서 호출 프레임이 있는 트랜잭션의 `internalTransactions`가 빈 목록이다.
- [x] `ExecutionCallReader` → `port.InternalTransaction` 변환. `Internal=true`만.
- [x] `Reverted`, `AncestorReverted` 표현. STATICCALL 값은 null. GraphQL의 `value`는 non-null이라 `"0"`을 유지하고 더한 `callValue`가 null이다(`progress-5.md`).
- [ ] 실행 모드가 아니면 v2 JSON-RPC는 `INTERNAL_NOT_COLLECTED` 오류로 답한다. GraphQL과 v1 JSON-RPC는 빈 목록을 유지하고, GraphQL에 수집 여부를 알리는 필드를 더한다(D31). v2에는 내부 거래 메서드가 없어 v2 오류만 남았고 결과 schema를 정할 때 함께 넣는다.
- [x] 기존 `internal_transactions` 테이블과 Pebble 키는 건드리지 않는다.
- [x] `TestSchemaSnapshot`, `TestMethodsStayServed`가 통과한다(스키마 변경이 있으면 `-update`와 사유를 `progress-5.md`에 기록).

## P5-6 `Block.Geth` 제거 a (체인 중립): Phase 2에서 끝남

2026-12-22에 main `14bb1f4a`의 코드로 확인했다. 이 Phase에서 할 일은 없다.

- [x] `ReadTransfer`가 `*model.Log`를 받는다. `agg`의 변환 호출이 없다(#283).
- [x] `token.transfers`가 `Receipts`를 쓴다(#283).
- [x] `aa`의 `ProcessSetCodeTransactionAt`, `ProcessModuleEventsFromBlock`, `UserOpBundle`이 모델 타입을 받는다(#296, 패키지 이동 #300).
- [x] 골든 키 공간이 바이트 동일하다(`v2-p2/validation.md`).

## P5-7 `Block.Geth` 제거 b: Phase 2에서 끝남

- [x] StableNet 골든(`TestGoldenKeyspaceStableNet`)이 있고, `capabilities/wbft`가 머지됐다(#282).
- [x] `wbft`는 모델 헤더 값을 `ParseWBFTExtraBytes`에 넘긴다(#295). geth 헤더를 받던 `ParseWBFTExtra`는 지웠다(README D20). `systemcontracts`는 `Receipts`를 쓴다(#274).
- [x] `Block.Geth`, `GethReceipts`, `TxWithReceipt`의 geth 필드를 지웠다(#298).
- [x] `pkg/fetch`의 `featureBlock()`, `writeBackfillBlock`이 geth 값을 넘기지 않는다(#298). `fetchedBlock.geth`도 없다(#328).
- [x] `make test-chain CHAIN=stablenet`, `make test-chain CHAIN=arc`, `make test-examples`가 통과했다(`b3b29587`에서 실행, `v2-p2/validation.md` 3절). 그 뒤의 #328은 자체 CI를 통과했다.
- [x] StableNet 0x16 해시가 달라지지 않는다(`v2-p2/validation.md`).

## P5-8 `feature.Service`와 `dex.orderbook`

- [x] RED: `dex.orderbook`을 켜도 서비스 시작이 `pkg/app/orderbook.go`에만 있어서 `feature` 계약으로 시작할 수 없다.
- [x] `feature.Service`와 `ServiceRegistrar.OnService`. 레지스트라가 구현하지 않으면 등록 오류.
- [x] `dex.orderbook`의 `Register`가 서비스를 등록한다. `ingest` 역할에서는 시작하지 않는다.
- [x] `pkg/app/orderbook.go`의 로직을 시작 훅으로 옮긴다. 이벤트 구독, 시장 로드, 닫기 순서를 그대로 유지한다.
- [x] `orderbook.attached`, `Attach`, `Lookup`을 없애고 GraphQL 확장이 서비스를 주입받게 한다.
- [x] `internal/features/dex/orderbook`의 테스트가 기댓값 변경 없이 통과한다.
- [x] `goleak` 통과(서비스 `Close`가 고루틴을 모두 끝낸다).

## P5-9 `declared` v2 컴파일러 (DB 없음)

- [x] RED: `TableSchema`를 만드는 함수가 없다. 새 코드라 RED는 컴파일 실패뿐이다.
- [x] 타입 매핑 table-driven 테스트(plan.md §5.7.1 표). `uint256` 최댓값이 `numeric(78,0)`에 들어가는 경계 케이스.
- [x] 고정 열 이름과 인자 이름 충돌은 컴파일 오류.
- [x] 식별자: `namePattern`, 63바이트 한도, 인용. 표 이름 한도는 파생 인덱스 이름 때문에 42바이트다([progress-9.md](progress-9.md)).
- [x] 지원하지 않는 타입은 오류(조용한 JSON 변환 없음).
- [x] 키마다 인덱스 정의 생성. 결정적 순서.
- [x] 같은 입력은 같은 DDL 문자열(맵 순회 정렬, 퍼징).
- [x] 퍼즈: 임의 이벤트 서명, 인자 이름이 DDL 인젝션을 만들지 않는다.

## P5-10 PostgreSQL `declared_<name>`

- [x] 선행: 확장 원장(`schema_extension_migrations`)이 있다. 없으면 이 작업이 [3B 계획 7장](../v2-p3b/plan.md)의 표대로 만든다.
- [x] 원장: 체크섬이 다르면 거절, 모르는 네임스페이스는 쓰기만 거절, 중복 등록 거절, reindex와 부트스트랩이 원장을 데이터로 보지 않음, 되돌리는 SQL 테스트.
- [x] RED: 범위 조회와 코어 테이블 JOIN이 불가능하다.
- [x] `port.DeclaredTableStore`(선택 포트)와 PostgreSQL 구현. 값은 모두 바인딩.
- [x] 테이블 생성 직후 `undo_by_height_track`을 호출한다.
- [x] `SaveDeclaredRow`: `ON CONFLICT (block_number, log_index) DO NOTHING`(D35). 처음 저장한 행이 남는다.
- [x] 백필(높이 NULL)이 라이브 행을 다시 써도 행이 바뀌지 않고 가드에 걸리지 않는다(D35).
- [x] 128블록 재편성에서 라이브 행이 지워진다. 백필 행은 남는다(현행과 같음).
- [x] 복합 인덱스 범위, 정렬 조회.
- [x] `blocks`/`transactions`와 SQL JOIN 조회 테스트.
- [x] `string` NUL 입력은 행을 건너뛰고 센다(RED 먼저).
- [x] `bytes`/배열 상한(질문 3 결정).
- [x] `TestEveryTableIsUndoTracked`에 `declared_*`가 포함된다.
- [x] `porttest`에 선택 포트 계약을 추가한다.

## P5-11 v2 진화와 재빌드

- [x] RED: 확장(컨트랙트 추가) 뒤 새 컨트랙트의 과거 로그가 없다. (`TestDeclaredTablesGainContract`)
- [x] 확장: 같은 테이블, 처음부터 백필. 기존 행은 `DO NOTHING`이라 다시 쓰지 않는다(D35). (`TestDeclaredTablesGainContract`)
- [x] 비호환: 시작 거부. `rebuild`에 이름이 있으면 `ResetPart` 뒤 처음부터 백필. (`TestDeclaredTablesRebuilt`, `TestRecordsTableRebuilt`)
- [x] `ResetPart` 방식은 `DROP` 뒤 재생성으로 정했다. 근거는 [progress-11.md](progress-11.md)에 있다. (`TestDeclaredTableOfAnotherDefinition`)
- [x] 재빌드가 첫 범위 뒤에 중단돼도 다시 지우지 않고 재개한다. (`TestRecordsRebuildResumes`, `TestDeclaredTablesReadDuringRebuild`)
- [x] 테이블 교체는 시작할 때 하고 읽는 트랜잭션을 5초까지만 기다린다. 백필 중 읽기는 막히지 않고 일부 행을 받는다. (`TestDeclaredTablesRebuildWaitsForReaders`, `TestDeclaredTablesReadDuringRebuild`)
- [x] 이벤트 인자 변경은 비호환이다. (`TestCompareDefinitions`, `TestDeclaredTablesRebuilt`)
- [x] 재빌드로 DDL이 바뀌면 표, 원장 행, 새 상태를 한 트랜잭션에서 바꾼다. (`TestDeclaredTablesRebuilt`)
- [x] `records` v1의 진화, 재빌드 테스트가 그대로 통과한다. (`TestRecordsTableGainsContract`, `TestRecordsTableRebuilt`, `TestRecordsTableAddedIsBackfilled`)

## P5-12 DI와 카탈로그

- [x] `records.attached`, `Attach`, `Lookup`, `Detach` 제거. 확장이 계획을 주입받는다. (`TestMultiChainDeclaredMode`, `TestRecordsServedByAPIRole`)
- [x] `pkg/app/records.go`의 부착 코드를 주입으로 바꾼다. (`TestRecordsFromDeclaredTables`)
- [x] 코어 표에 `declared_<name>`을 더한 `query.Catalog`를 만들어 `postgres.Options.Catalog`로 넘긴다. 전역 등록 훅은 만들지 않는다. (`TestDeclaredTablesLookupRefused`)
- [x] 스냅샷(`testdata/api/*`)이 바뀌지 않는다.

## P5-13 Pebble fail-closed

- [x] RED: v2를 켠 설정이 Pebble에서 조용히 v1로 동작한다. (`TestDeclaredTablesRefused/pebble`)
- [x] v2 명시 설정 키 `features.records.v2`와 시작 검증. 오류 문구 고정. (`TestDeclaredTablesRefused`)
- [x] v2를 안 켠 설정은 Pebble과 PostgreSQL 모두 v1로 돈다. (`TestRecordsFromDeclaredTables`, `TestDeclaredTablesAPIRole`)
- [x] v1 테이블은 범위, 정렬을 약속하지 않는다는 문서. (`docs/CONFIG.md` "선언형 수집")
- [x] `config` strict YAML이 알 수 없는 키를 거부한다(기존 규칙). (`TestFeatureSettings`)

## P5-14 `pkg/projection` 레지스트리

- [x] 선행: Phase 1의 `ManagedFeedAssembler` 위치를 확인했다(`9b0b1223`에서는 `pkg/app/managed_feed_assembler.go`).
- [x] RED: 알 수 없는 프로젝션 이름이 `Supported`의 하드코딩 때문에 설정 검증을 통과하지 못한다(등록한 이름도).
- [x] `Descriptor`, `Registry`(인스턴스, 전역 없음), `Supported`, `Tasks`.
- [x] summary, lookup, search를 `Descriptor`로 옮긴다. 동작은 바꾸지 않는다.
- [x] `managed_feed.go`의 검증과 `managed_feed_assembler.go`의 `extraTasks`가 레지스트리를 쓴다.
- [x] 중복 이름 등록은 오류.
- [x] 기존 `internal/projection`, `evmlookup`, `pkg/app` 프로젝션 테스트가 기댓값 변경 없이 통과한다.
- [x] `goleak`.

## P5-15 깨움 신호

- [x] RED: 캡처 공개 커밋 뒤 워커가 폴링 간격이 지나야 깨어난다(가짜 시계 또는 대기 시간 측정).
- [x] `Waker.Wait(ctx, max)`: 신호 또는 `max`. 신호는 버퍼 1로 합치고 보내는 쪽은 막히지 않는다.
- [x] 신호를 보내는 곳을 `facts.Source.Head`가 읽는 값과 대조해 정한다. 계획의 한 군데가 아니라 `Commit`과 `Reset`이 성공한 뒤 두 곳이다.
- [x] 50ms 폴링 세 곳을 `Wait`로 바꾼다. 최대 대기는 50ms 그대로다.
- [x] 신호를 끊은 폴백 경로도 완료한다.
- [x] 워커 재시작과 중복 신호에서 출력이 같다. 재편성 보상이 현행과 같다.
- [x] 취소 시 대기가 즉시 끝난다.
- [x] 새 케이스만 `GOMAXPROCS=1 go test -race -count=200 -run '^(Test<신규 케이스>)$' ./pkg/projection/...`.
- [x] 깨움 지연을 `progress-15.md`에 기록한다(게이트 아님, 새 성능 측정 아님: 단위 테스트의 상한만).

## P5-16 opt-in `LISTEN`/`NOTIFY` (보류)

- [ ] 질문 4, 5 결정 전에는 시작하지 않는다.

## P5-17 `systemcontracts` 축소 (보류)

- [ ] Phase 2 뒤, 질문 7 결정 뒤에 별도 계획을 쓴다.

## 마무리 (모든 하위 작업 공통)

- [ ] `gofmt`, `go vet`, `GOTOOLCHAIN=go1.26.8 make lint`.
- [ ] `go test -race ./pkg/feature/... ./pkg/declared/... ./pkg/projection/... ./internal/features/... ./internal/projection/...`.
- [ ] 영향받은 PostgreSQL 케이스는 `make test-postgres`.
- [ ] `make test-examples`.
- [ ] 새 동시성 케이스만 CPU1/race/count200.
- [ ] 비밀값, DSN, 사내 URL, 티켓 번호가 없다.
- [ ] 커밋은 영어 Conventional Commits, 명시 경로 스테이징. `progress.md`에 실행한 명령과 결과를 쓴다.
