# V2-P2-e5 리뷰

## 1. 결론

머지할 수 있다. 막는 결함은 없다.

- 대상은 브랜치 `refactor/model-block-events`의 `baead306`이다. 기준은 origin/main `b3b29587`(#327)이다. `git fetch` 뒤에도 origin/main은 그대로다.
- 블록, 트랜잭션, 로그 이벤트가 모델에서 만들어진다. `fetchedBlock.geth`, `gethReceipts`와 해시 덮어쓰기 두 곳이 없어졌다(5장).
- 이벤트 골든은 `0bcece10` 뒤로 테스트와 기대 파일이 한 줄도 바뀌지 않았다. 리뷰어가 `0bcece10` 트리와 `HEAD`에서 각각 돌려 둘 다 통과했다. 그래서 고정된 바이트는 옛 코드와 새 코드가 같다(2장).
- 골든이 고정하지 않는 경로는 버리는 비교 테스트로 따로 봤다. 블록 42개에서 옛 생성과 새 생성의 바이트와 필드가 모두 같았다(2장).
- `Transaction()`과 `MarshalJSON`은 캐시하지 않고 이벤트에 쓰지 않는다. 그래서 데이터 레이스가 없다(3장).
- 낮은 심각도 지적이 하나, 정보성 지적이 여섯 있다. 머지 전후 어느 때 처리해도 된다.

| ID | 심각도 | 판정 | 내용 |
| --- | --- | --- | --- |
| F1 | 낮음 | 수정 권장 | `Transaction()`에 지연 캐시를 넣어도 기존 테스트가 `-race`로 잡지 못한다. 동시 호출 테스트가 없다 |
| F2 | 정보 | 기존 성질 | 블록 해시를 헤더 보기에서 가져오는 변이는 기록 블록 33 시나리오만 잡는다 |
| F3 | 정보 | 설계 선택 | 보기 변환이 호출마다 일어난다. 기본 설정에서는 오히려 줄었다 |
| F4 | 정보 | 불변식 | 빠른 경로가 모델 트랜잭션과 receipt를 비동기로 읽는다. 모델이 디코드 뒤 바뀌지 않는다는 가정에 기댄다 |
| F5 | 정보 | 공백 | 알림 단위 테스트는 모델 기반 트랜잭션 이벤트를 만들지 않는다. 이 경로는 `pkg/app` 골든만 덮는다 |
| F6 | 정보 | 기존 | `gethconv.ReceiptsFromGeth`는 이 변경 전부터 호출자가 없다 |
| F7 | 정보 | 위치 | `TestGethViewDiffersFromModel`이 더는 보기를 쓰지 않는 `aa` 패키지에 있다 |

---

## 2. 바이트 동치

판정: OK. 고정된 소비자는 옛 코드와 바이트가 같다. 고정되지 않은 소비자도 같은 함수를 지나며, 버리는 비교에서 같았다.

### 골든이 옛 코드에서도 통과하는가

- `git diff --stat 0bcece10..HEAD -- pkg/app/`는 0줄이다. 골든 테스트와 기대 파일 세 개가 첫 커밋 뒤로 그대로다.
- 리뷰어가 `git archive 0bcece10`을 스크래치 폴더에 풀어 `go test -count=1 -run TestGoldenEventEncodings ./pkg/app`를 돌렸다. `ok`(5.7초)였다. `0bcece10`은 기준 코드에 테스트만 더한 커밋이다.
- `HEAD`에서도 같은 명령이 통과했다. PostgreSQL에서도 통과했다(`validation-e5.md` 2장).

### 소비자별 덮개

| 소비자 | 바이트 고정 | 근거 |
| --- | --- | --- |
| 아웃박스 저장 바이트(Pebble `/outbox/<seq>`) | 고정 | 골든 `outbox` 줄 |
| 아웃박스 저장 바이트(PostgreSQL) | 고정 | 같은 골든을 `scripts/test-postgres.sh`로 돌렸다 |
| relay, `stream.OutboxBus`, 구독 엔진 | 고정 | 아웃박스 모드의 `graphql` 줄은 relay와 엔진을 지난다. 이 이벤트는 아웃박스 바이트를 디코드한 것이다 |
| `fromSequence` 재동기화 | 고정 | 아웃박스 모드 구독이 `fromSequence: 1`로 붙는다 |
| GraphQL `/graphql/ws`(`outbox: false`) | 고정 | `direct` 구역의 `graphql` 줄. 페이로드는 `subscriptionValue`의 맵 전체다. `newPendingTransactions`의 `nonce`, `gas`, `type`, 수수료 필드가 들어 있다 |
| `api.subscription_engine: false` | 미고정 | 같은 `subscriptionValue`를 쓴다. 엔진 유무와 관계없이 값이 같다 |
| 알림 지속 경로(아웃박스) | 고정 | `durable` 줄(`createPayload`의 `json.Marshal`) |
| 알림 지속 경로(`outbox: false`) | 고정 | `published` 줄 |
| 알림 빠른 경로(BlockTap) | 고정 | `fast` 줄 |
| 스트림 설정, 웹훅, Slack, 이메일 | 간접 고정 | 모두 `EventPayload.Data`(위 `json.Marshal` 바이트)를 쓴다. `slack.go:228`, `email.go:305`, `webhook.go:98` |
| CEL 입력 `tx.*`, `log.*`, `block.*` | 간접 고정 | `expression.go:295-360`이 읽는 필드(`Hash`, `From`, `To`, `Value`, `BlockNumber`, `BlockHash`, `Log.*`)는 모두 위 JSON에 있다. `Tx`와 `Receipt`는 읽지 않는다 |
| 재조직 `removed: true` 로그 | 고정 | `evm` 시나리오. 이 로그는 `outbox.go:200-210`이 저장된 모델로 만든다. 이번 변경이 건드리지 않았다 |
| `dex.trades`의 `OnRollback` 재발행 | 해당 없음 | `TradeEvent`만 낸다(`internal/features/dex/trades.go:102`). 블록, 트랜잭션, 로그 이벤트를 쓰지 않는다 |
| dex, agg 기능 | 해당 없음 | 블록 처리기로 모델을 읽는다. 이 이벤트를 구독하지 않는다. 주문장은 `dexMarket`, `reorg` 이벤트만 본다 |
| 실행 경로(`execution.go:84-119`) | 미고정, 비교함 | 라이브와 같은 `fetchedFromModel`, `blockEvent`, `publishBlockEvents`를 쓴다 |
| 선언 모드(`sparse.go:120`) | 미고정, 비교함 | 같은 함수를 쓴다. 헤더만 있는 블록과 로그로 다시 만든 receipt 모양으로 비교했다 |
| 멀티체인 지표(`instance.go:394-420`) | 해당 없음 | 이벤트 타입만 센다 |
| `/ws` 이벤트 허브 | 해당 없음 | 이벤트를 받지 않는다 |
| JSON-RPC 필터 | 해당 없음 | 버스를 구독하지 않는다. 제거 로그는 `filter_manager.go:286`이 따로 만든다 |

### 고정되지 않은 경로의 비교

리뷰어가 `pkg/app`에 버리는 테스트를 잠시 두고 돌린 뒤 지웠다. 커밋하지 않았다.

- 입력: `testchain.BuildDefault`, `testchain.BuildStableNet`의 모든 블록을 테스트 체인 서버에서 받아 프로필로 디코드했다. 여기에 `live_vectors.json`의 기록 블록 5개를 더했다. 모두 42개 블록이다.
- 트랜잭션 종류: 레거시 35개, 동적 수수료 4개, SetCode 1개, fee delegation(`0x16`) 1개다. `0x1`, `0x3`은 없다.
- 옛 생성은 기준 코드를 그대로 옮겼다. `BlockToGeth`, `ReceiptsToGeth`, `NewTransactionEvent`, 해시 덮어쓰기다.
- 비교한 것: 이벤트마다 `MarshalEvent` 바이트, `json.Marshal` 바이트, 헤더 RLP, `Block.Hash()`, `Transaction()`의 해시·nonce·gas·타입·수수료 셋, `From`, `To`, `Value`, `Index`, 로그 `DeepEqual`이다.
- 같은 블록을 선언 모드 모양으로도 비교했다. 트랜잭션을 빼고 `readLogBlocks`처럼 로그에서 receipt를 다시 만들었다.
- 결과: 트랜잭션 이벤트 41개, 로그 이벤트 34개, 선언 모드 로그 이벤트 34개가 모두 같았다.

---

## 3. `Transaction()`과 레이스

판정: OK. 캐시가 없다. 이벤트에 쓰는 코드가 없어서 레이스가 생기지 않는다.

- `pkg/events/types.go:211-220` `Transaction()`은 `e.Tx`와 `e.tx`를 읽고 `gethconv.TxToGeth(e.tx)`의 결과를 돌려준다. 이벤트 필드에 쓰지 않는다.
- `types.go:226-233` `MarshalJSON`은 `fields(*e)`로 값을 복사해 그 복사본만 고친다. 복사는 `Stream.StreamSeq`도 읽는다. 이 값은 relay와 resume이 디코드한 새 이벤트에만 쓴다(`pkg/stream/relay.go:75`, `resume.go:165`). 원래 이벤트를 버스에 낸 뒤 바꾸는 곳은 없다.
- `TxToGeth`는 모델을 읽기만 한다. `types.NewTx`가 내부 값을 깊게 복사한다. `ReceiptToGeth`도 새 값을 만든다.
- 빠른 경로는 `offerBlock`에서 `blockEvents(fb)`를 따로 호출한다(`fetcher_events.go:69-72`). 그래서 writer가 기록하는 이벤트와 빠른 경로 이벤트는 다른 객체다.
- `-race -count=50`을 `GOMAXPROCS=1`과 기본값에서 돌렸다. 레이스 0건이다(`validation-e5.md` 3장).

### F1: 지연 캐시를 막는 테스트가 없다

- 변이 M5로 `Transaction()`이 결과를 `e.Tx`에 저장하게 했다. 골든 `-race -count=5`, `pkg/events`, `internal/notifications`, `pkg/api/graphql` 구독 테스트 `-race -count=5`가 모두 통과했다. 레이스를 보지 못했다.
- 이유: 기존 테스트는 같은 트랜잭션 이벤트에서 `Transaction()`이나 `MarshalJSON`을 여러 고루틴이 동시에 부르지 않는다.
- 버리는 테스트로 확인했다. 고루틴 8개가 같은 이벤트에 `Transaction()`과 `json.Marshal`을 부른다. `HEAD`에서는 `-race -count=20`이 통과했다. M5를 넣으면 `WARNING: DATA RACE` 39건으로 실패했다.
- 권장: `pkg/events`에 이 동시 호출 테스트를 남긴다. 지금 코드는 맞다. 나중에 누가 캐시를 넣을 때를 막는 장치다.

### F3: 변환 비용

호출마다 변환한다. 대신 블록마다 하던 변환이 없어졌다. 큰 회귀는 없다고 판단한다.

- 전: 모든 블록에서 `BlockToGeth`와 `ReceiptsToGeth`를 불렀다. 백필, 선언 모드, 실행 경로도 같았다. 소비자가 없어도 불렀다.
- 후: 변환은 두 곳에서만 일어난다.
  - GraphQL `newPendingTransactions`: 엔진은 주제마다 이벤트를 한 번 인코딩한다(`pkg/stream/engine.go:19-20`). 구독자 1,000명이어도 이벤트당 한 번이다. 엔진을 끄면 구독마다 한 번이다. 아웃박스를 켜면 디코드한 이벤트에 모델이 없어서 변환하지 않는다.
  - 알림 `createPayload`(`service.go:770`): 일치한 설정과 이벤트마다 `TxToGeth`와 `ReceiptToGeth`를 한 번 한다. 빠른 경로는 항상 해당한다. 지속 경로는 `outbox: false`일 때만 해당한다. 이 비용은 같은 자리의 `json.Marshal`과 같은 차수다.
- 기본 설정(아웃박스와 엔진 켬)에서 빠른 경로 설정이 없으면 변환이 0번이다.
- SLO 시험의 구독자 1,000명은 `dexTrade`를 구독한다. 이 경로는 `Transaction()`을 부르지 않는다. SLO 시험은 돌리지 않았다(HOLD).

---

## 4. 해시

판정: OK. 공개되는 해시는 모두 모델 해시다. 옛 덮어쓰기가 보장하던 것과 같다.

- 블록 이벤트 `Hash`: `NewBlockEvent`가 `b.Hash`를 쓴다(`types.go:139-147`).
- 트랜잭션 이벤트 `Hash`, `BlockHash`, `From`: `tx.Hash`, 넘겨받은 `fb.block.Hash`, `tx.From`이다(`types.go:182-204`, `fetcher_events.go:41`).
- 로그 이벤트: `LogToGeth`가 모델 로그의 `BlockHash`, `TxHash`, `TxIndex`를 그대로 옮긴다. 옛 코드도 `ReceiptsToGeth` 안에서 같은 `LogToGeth`를 불렀다.
- 아웃박스 블록 이벤트의 안쪽 `header.hash`는 go-ethereum 규칙의 해시다. 기록 블록 33에서 바깥 `hash`는 `0x8895…50fe`, 안쪽은 `0xf039…b92e`다. 골든이 옛 코드에서 통과했으므로 전에도 같았다.
- `0x16` 트랜잭션: 이벤트 `Hash`는 기록된 `0xd63d…d638`이다. `published` 줄의 `Tx.hash`(보기)는 `0x271f…84e9`이고 `Tx.type`은 `0x2`다. 이것도 옛 동작 그대로다.
- `TestGethViewDiffersFromModel`(`internal/features/aa/handler_test.go:332`)은 아직 뜻이 있다. `BlockToGeth`는 `pkg/source/facts/client.go:20`이 쓴다. `TxToGeth`와 `ReceiptToGeth`는 `Transaction()`과 `MarshalJSON`이 쓴다. 이 테스트가 그 보기의 손실을 기록한다.
- F7: 다만 `aa`는 이제 보기를 쓰지 않는다. 나중에 `pkg/core/gethconv` 테스트로 옮기는 편이 자연스럽다.

### F2: 블록 해시 변이를 잡는 시나리오가 하나다

- 변이 M1(로그 이벤트의 `BlockHash`를 헤더 보기의 `Hash()`로)은 `stablenet-fee-delegation`만 잡았다.
- 합성 체인 두 개는 헤더 보기 해시가 모델 해시와 같다. 진행 기록 8장도 같은 한계를 적었다.
- 기록 블록 33 시나리오가 있는 한 덮개는 충분하다. 이 시나리오를 지우지 않아야 한다.

---

## 5. 남은 것

판정: OK. 지운 보기를 쓰는 곳이 없다. 새로 죽은 공개 함수도 없다.

- `grep -rnE '\.geth\b|gethReceipts|gethTx\b|gethReceipt\b|GethTx|GethReceipts?\b|\.Geth\b' --include='*.go' .`: 걸린 것은 `pkg/core/model/call_trace.go:48`의 문자열 상수 `"evm.call-traces.geth.v1"`뿐이다. 관계없다.
- `gethconv` 공개 함수 16개의 호출자를 셌다. 이번 변경 뒤에도 `BlockToGeth`, `ReceiptsToGeth`는 `pkg/source/facts/client.go`가 쓴다. `HeaderToGeth`는 `pkg/events`가 쓴다.
- F6: `ReceiptsFromGeth`는 운영 코드와 테스트 모두에서 호출자가 0개다. 기준 `b3b29587`에서도 0개였다. `BlockFromGeth`는 테스트만 쓴다. 이번 변경과 관계없다.
- `pkg/events` 공개 API 변경은 `progress-e5.md` 6장에 있다. `docs/EXTENDING.md:147`은 `pkg/events`를 확장 지점으로 들지만 생성자 시그니처를 약속하지 않는다. 호환성 약속도 없다.
- 일곱 모듈(루트, `execwire`, `tools/astgraph`, `examples/*` 둘, `x/stablenet/executor`, `x/stablenet/nativecfg`)에서 `events.New*Event` 호출자를 찾았다. `examples/*`, `x/*`, `cmd`, `tools`에는 0건이다.
- 낡은 설계 기록 두 곳(`docs/analysis/feature-registry-design.md:66`, `chain-profile-design.md:290`)은 진행 기록 11장이 이미 적었다.

### F4: 빠른 경로가 모델을 비동기로 읽는다

- 전에는 빠른 경로 이벤트가 보기(새 객체)를 들었다. 이제는 `fb.block.Transactions[i]`와 `fb.receipts[ri]`를 가리킨다. 알림 고루틴이 커밋 전에 이 값을 읽는다.
- 그동안 writer는 같은 `fb`로 기능과 저장을 처리한다. 둘 다 읽기만 하면 문제가 없다.
- `pkg/fetch`, `pkg/feature`, `internal/features`, `x/*/features`, `pkg/storage`에서 모델 트랜잭션과 receipt 필드에 대입하는 곳을 찾았다. `offerBlock` 뒤에 쓰는 곳은 없었다. `sparse.go:121`은 `offerBlock` 전에 쓴다.
- 전에도 로그의 `Topics`, `Data`와 receipt의 `EffectiveGasPrice` 포인터는 모델과 공유했다. 공유 범위가 넓어졌을 뿐 새 종류의 위험은 아니다.
- 모델이 디코드 뒤 바뀌지 않는다는 규칙이 이제 더 중요해졌다. 코드 주석이나 `fetchedBlock` 문서에 한 줄 남기면 좋다.

### F5: 알림 단위 테스트의 공백

- `internal/notifications`의 테스트는 모두 `events.NewTransactionEvent`(대기 트랜잭션 모양)로 이벤트를 만든다.
- 모델 기반 트랜잭션 이벤트가 알림으로 가는 경로는 `pkg/app`의 `TestGoldenEventEncodings` `fast`, `published` 줄만 덮는다. 바이트는 고정돼 있으므로 공백은 작다.

---

## 6. 범위

판정: OK.

- `git diff --stat b3b29587..HEAD`: 28개 파일이다. 운영 코드는 `pkg/events/types.go`, `pkg/core/gethconv/gethconv.go`, `pkg/api/graphql/subscription.go`, `pkg/fetch`의 여섯 파일이다. 나머지는 테스트, 골든 셋, 문서 둘이다.
- 바뀌지 않았다: 기존 골든(`keyspace*.txt` 등 `pkg/app/testdata`의 다른 파일), `go.mod`, `go.sum`, `pkg/chains/testdata/chain-identifiers.txt`, `pkg/app/app_shutdown.go`, `pkg/storage/postgres`. 각 경로의 `git diff --stat`이 0줄이다.
- `pkg/events`가 이제 `pkg/core/gethconv`와 `pkg/core/model`을 import한다. 순환은 없다(`go build` 통과). 진행 기록에 따르면 `make check-ast`의 새 위반도 0건이다. 리뷰어는 `check-ast`를 다시 돌리지 않았다.

---

## 7. 변이

변이마다 파일 하나를 고치고 테스트를 돌린 뒤 `git checkout`으로 되돌렸다. 매번 `git diff --quiet`가 0을 돌려줬다.

| ID | 변이 | 결과 |
| --- | --- | --- |
| M1 | `fetcher_events.go` 로그 이벤트의 `BlockHash`를 `HeaderToGeth(fb.block).Hash()`로 | 잡힘: 골든 `stablenet-fee-delegation`. `pkg/fetch`는 통과 |
| M2 | `outbox.go:207` 재조직 로그의 `Removed: true`를 `false`로 | 잡힘: 골든 `evm`. `pkg/fetch`는 통과 |
| M3 | `fetched.go` `transactions()`가 다음 인덱스의 receipt와 짝짓는다 | 잡힘: 골든 세 시나리오. `pkg/app -short` 전체에서 실패는 이 골든뿐이다 |
| M4 | `NewBlockEvent`가 본문을 가진 `BlockToGeth` 블록을 담는다 | 골든 통과(바이트가 같다). `TestModelEventsCarryModelHashes`가 잡음 |
| M5 | `Transaction()`이 결과를 `e.Tx`에 캐시한다 | 기존 테스트는 `-race`로도 놓침. 버리는 동시 호출 테스트는 잡음(F1) |

M3은 이 브랜치 전에는 어떤 테스트도 잡지 못했을 변이다. `transactions()`는 이제 이벤트만 쓴다. 새 골든이 이 빈틈을 메웠다.

M4는 바이트를 바꾸지 않는다. `MarshalEvent`는 헤더만 쓰고, `types.Block`의 JSON에는 `ReceivedAt`, `ReceivedFrom`만 나온다. 메모리만 다르다. 단위 테스트가 잡으므로 충분하다.

## 후속 처리 (머지 전)

- F1: `pkg/events/model_events_test.go`에 `TestBlockTransactionEventSharedReaders`를 넣었다. 고루틴 8개가 같은 이벤트에 `Transaction()`과 `json.Marshal`을 부른다. `-race -count=200`이 `GOMAXPROCS=1`과 기본값에서 통과했다. M5(`Transaction()`이 `e.Tx`에 캐시)를 다시 넣으면 `-race -count=20`에서 실패했다.
- F4: `pkg/fetch/fetcher_events.go`의 `BlockTap` 주석에 불변식을 적었다. 탭에 넘긴 뒤에는 디코드한 모델을 바꾸지 않는다.
- F2, F3, F5, F6, F7은 정보성으로 남긴다.
