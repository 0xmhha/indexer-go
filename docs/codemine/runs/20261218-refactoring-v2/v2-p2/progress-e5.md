# V2-P2-e5 진행: `fetchedBlock`의 go-ethereum 보기 제거

## 1. 기준과 브랜치

브랜치는 `refactor/model-block-events`다. 기준은 origin/main `b3b29587`(#327)이다. push는 하지 않았다.

사용자 결정 D6(후보 B)을 따른다. 골든을 먼저 옛 코드에서 만들고, 이벤트를 모델로 만들게 바꾸고, 보기와 해시 덮어쓰기를 지웠다.

## 2. 커밋

| 커밋 | 내용 |
| --- | --- |
| `0bcece10` test: pin block, transaction and log event encodings | 이벤트 골든 세 개. 옛 코드에서 통과했다 |
| `55511da4` refactor: add a header-only go-ethereum conversion | `gethconv.HeaderToGeth`를 `BlockToGeth`에서 떼어 냈다 |
| `a4569072` refactor: build block, transaction and log events from the model | 이벤트 생성자를 모델로 바꾸고 해시 덮어쓰기를 지웠다 |
| `c7f70e8f` refactor: drop the go-ethereum view of fetched blocks | `fetchedBlock.geth`, `gethReceipts`, `txWithReceipt.gethTx`, `gethReceipt`를 지웠다 |

이 문서와 체크리스트는 마지막 `docs:` 커밋에 넣는다. 골든은 커밋마다 수정 없이 통과했다.

## 3. 골든이 고정하는 것

`pkg/app/events_golden_test.go`의 `TestGoldenEventEncodings`가 세 시나리오를 색인한다. 시나리오마다 아웃박스를 켜고 한 번, 끄고 한 번 돌린다. 파일은 `pkg/app/testdata/golden/events-{evm,stablenet,stablenet-fee-delegation}.txt`다.

- **evm**: 기준 체인과 재조직 하나. 재조직이 낸 `removed: true` 로그 두 개가 아웃박스, 알림, 구독 줄에 모두 나온다(12줄).
- **stablenet**: 합성 StableNet 체인(WBFT extra, NativeCoinAdapter 로그, 거버넌스 이벤트).
- **stablenet-fee-delegation**: `x/stablenet/testdata/live_vectors.json`의 블록 33이다. 실제 WBFT 헤더와 `0x16` 트랜잭션을 가진다. 이 블록은 go-ethereum 규칙으로 블록 해시와 `0x16` 해시가 모두 달라진다.

한 시나리오에서 다음 줄을 남긴다. 벽시계 시각(`created_at`, `CreatedAt`, 구독의 `timestamp`)만 지우고 나머지는 바이트로 비교한다.

| 줄 | 무엇 | 소비자 |
| --- | --- | --- |
| `outbox` | `ReadOutbox`가 돌려준 저장 바이트 | `/outbox/<seq>`, PostgreSQL `outbox.data` |
| `durable` | 아웃박스에서 디코드한 이벤트의 `json.Marshal` | 지속 경로 알림 페이로드(`createPayload`) |
| `encoded` | 아웃박스를 끈 실행에서 버스에 나간 이벤트의 `MarshalEvent` | 같은 인코딩 확인 |
| `published` | 아웃박스를 끈 실행의 이벤트 `json.Marshal` | `eventbus.outbox: false`의 알림 페이로드 |
| `fast` | `BlockTap`이 받은 이벤트의 `json.Marshal` | 빠른 경로 알림 입력과 페이로드 |
| `graphql` | `/graphql/ws`의 `newBlock`, `newTransaction`, `newPendingTransactions`, `logs` 메시지 | GraphQL 구독 |

테스트는 골든 비교와 별도로 해시를 단언한다. 블록 이벤트와 트랜잭션 이벤트의 해시가 저장된 모델 해시와 같아야 한다. fee delegation 시나리오에서는 블록 이벤트 해시가 기록된 블록 해시와 같다. 또 이벤트의 헤더 보기 `Block.Hash()`는 그 해시와 달라야 한다. `0x16` 트랜잭션은 기록된 자기 해시로 나가야 한다.

골든에 그대로 남은 옛 동작이 있다. 바이트를 바꾸지 않으려고 고치지 않았다.

- 아웃박스 블록 이벤트의 `header.hash`는 go-ethereum 규칙의 해시다. 바깥 `hash`는 모델 해시다.
- 빠른 경로와 `outbox: false` 알림 페이로드의 `Tx`는 go-ethereum 보기다. `0x16`은 `"type":"0x2"`이고 해시도 다르다.
- `outbox: false`의 `newPendingTransactions`는 `0x16`을 `"type":"0x2"`로 보낸다.

## 4. RED/GREEN이 아니라 특성화인 이유

이 단계는 동작을 바꾸지 않는 리팩토링이다. 그래서 실패하는 RED가 없다. 골든을 옛 코드에서 먼저 쓰고 통과를 확인했다. Pebble(5.9초)과 PostgreSQL(`scripts/test-postgres.sh`, 7.7초) 모두 통과했다. 그 뒤 세 리팩토링 커밋마다 수정 없이 통과했다.

`pkg/events/model_events_test.go`도 새로 썼다. 모델 해시와 go-ethereum 보기 해시가 다른 블록에서 세 생성자가 모델 해시를 싣는지 본다. 알림 JSON이 보기를 가진 옛 이벤트와 같은 바이트인지도 본다.

## 5. 해시 덮어쓰기

덮어쓰기는 두 곳에 있었다.

- `pkg/fetch/index_block.go` `blockEvent`: `events.NewBlockEvent(fb.geth)` 뒤에 `ev.Hash = fb.block.Hash`.
- `pkg/fetch/fetcher_events.go` `blockEvents`: `NewTransactionEvent(p.gethTx, ...)` 뒤에 `txEvent.Hash = p.tx.Hash`.

두 곳 모두 지웠다. 지금은 `events.NewBlockEvent(fb.block)`, `events.NewBlockTransactionEvent(p.tx, p.receipt, ...)`, `events.NewBlockLogEvent(l)`가 모델 해시를 바로 쓴다.

## 6. 공개 API 변경

`pkg/events`:

- `NewBlockEvent(*types.Block)`가 `NewBlockEvent(*model.Block)`로 바뀌었다. `Block`에는 헤더만 담는다. 아웃박스에서 디코드한 이벤트와 같은 모양이다.
- `NewBlockTransactionEvent(tx *model.Transaction, receipt *model.Receipt, blockNumber uint64, blockHash common.Hash, index uint)`를 더했다. `Tx`와 `Receipt` 필드는 nil로 두고 모델을 비공개 필드에 둔다.
- `NewBlockLogEvent(*model.Log)`를 더했다.
- `(*TransactionEvent).Transaction()`을 더했다. `Tx`가 있으면 그것을, 없으면 모델의 go-ethereum 보기를 돌려준다. GraphQL `newPendingTransactions`가 이것을 쓴다.
- `(*TransactionEvent).MarshalJSON()`을 더했다. 기본 인코딩과 같은 모양으로 `Tx`와 `Receipt`에 보기를 채운다. 알림 페이로드 바이트를 지키려고 둔다.
- `NewTransactionEvent`(대기 트랜잭션)와 `NewLogEvent`는 그대로다.

`pkg/core/gethconv`: `HeaderToGeth(*model.Block) *types.Header`를 더했다. `BlockToGeth`, `ReceiptsToGeth` 등은 다른 호출자(`pkg/source/facts/client.go`, API, 테스트)가 쓰므로 남겼다.

호출자 갱신: `pkg/events` 테스트, `pkg/api/graphql` 구독 테스트, `internal/multichain` 테스트를 고쳤다. `pkg/api/graphql`의 `blockModel` 테스트 도우미는 `testing.TB`를 받게 했다. `examples/*`와 `x/*`에는 호출자가 없다(`grep` 0건).

`pkg/source/facts/client.go`의 `BlockToGeth`는 범위 밖으로 두었다. `fetchedBlock`이 아니라 옛 fetch `Client` 모양을 채우는 코드다.

## 7. 0x16 해시 드리프트 테스트

`internal/features/aa/handler_test.go`의 `TestGethViewDiffersFromModel`은 `gethconv.BlockToGeth`를 직접 부른다. `BlockToGeth`는 `facts` 소스와 API 테스트가 계속 쓴다. 그래서 이 테스트는 여전히 실제 성질을 기록한다. 바꾸지 않고 남겼다. 이벤트가 모델 해시를 싣는다는 것은 `TestGoldenEventEncodings`의 해시 단언과 `TestModelEventsCarryModelHashes`가 보인다.

## 8. 변이 검사

변이마다 `pkg/events/types.go`만 고치고 `TestGoldenEventEncodings`, `pkg/events`의 새 테스트를 돌렸다. 끝나면 `git checkout`으로 되돌리고 `git diff --quiet`로 확인했다.

| 변이 | 결과 |
| --- | --- |
| 블록 이벤트 해시를 헤더 보기의 `Hash()`로 | 잡힘: 골든 `stablenet-fee-delegation`, `TestModelEventsCarryModelHashes` |
| 로그 이벤트의 `TxIndex`를 0으로 | 잡힘: 골든 세 시나리오 모두 |
| 알림 JSON의 receipt `Status`를 항상 성공으로 | 잡힘: 골든 `evm`, `stablenet`(실패한 receipt가 있다) |
| 트랜잭션 이벤트 해시를 go-ethereum 보기의 해시로 | 잡힘: 골든 `stablenet-fee-delegation`, 새 단위 테스트 두 개 |

블록 해시 변이를 `evm`, `stablenet` 시나리오는 잡지 못한다. 합성 체인의 헤더 해시가 모델 해시와 같기 때문이다. 기록된 블록 33 시나리오가 이 빈틈을 맡는다.

## 9. 게이트

마지막 코드 커밋 `c7f70e8f`에서 돌렸다. 그 뒤 커밋은 문서뿐이다.

| 명령 | 결과 |
| --- | --- |
| `go build ./...`, `go vet ./...` | 통과 |
| `GOTOOLCHAIN=go1.26.8 make lint` | 0 issues |
| `make check-ast` | 154 패키지, 새 위반 0건, 사라진 기준선 항목 0건 |
| `make test-ci-short` | 패키지 127개 ok, 실패 0건(`pkg/app` 255초). 재실행 없음 |
| `make test-chain CHAIN=stablenet` | 패키지 11개 ok, 바이너리 빌드 통과 |
| `make test-chain CHAIN=arc` | 패키지 12개 ok, 바이너리 빌드 통과 |
| `make test-examples` | `examples/chainprofile`, `examples/receipts` 통과 |
| `scripts/test-postgres.sh -v -run 'TestGolden\|TestPostgresMatchesPebble\|Outbox\|Stream\|Reorg\|Notification\|Resubscribe\|Subscription\|Event' ./pkg/fetch/... ./pkg/events/... ./pkg/stream/... ./pkg/app` | 네 패키지 ok. 최상위 테스트 PASS 107, SKIP 6, FAIL 0. `TestGoldenEventEncodings`, `TestPostgresMatchesPebble` 통과. SKIP은 Pebble 전용 골든 셋, 부하 비교 하나, 지연 측정 둘이다 |
| `go test -race -count=3 -run TestGoldenEventEncodings ./pkg/app` | 통과 |
| `go test -race -count=3` `pkg/events` 새 테스트와 인코딩 테스트, `pkg/api/graphql` `Subscription` 테스트 | 통과 |

운영 코드에 새 고루틴이나 잠금은 없다. `MarshalJSON`과 `Transaction()`은 상태를 바꾸지 않는다. 그래서 `-count=200` 동시성 게이트는 돌리지 않고 새 테스트만 `-race -count=3`으로 돌렸다.

기존 골든(`keyspace*.txt`, `graphql.json`, `testdata/api/*`, `frontend`)은 바뀌지 않았다. `-update`는 새 이벤트 골든을 옛 코드에서 처음 만들 때만 썼다. `go.mod`, `go.sum`, `pkg/chains/testdata/chain-identifiers.txt`, `pkg/app/app_shutdown.go`, `pkg/storage/postgres`, `examples/*`도 바뀌지 않았다.

## 10. 확인하지 않은 것

- 실제 노드, 메인넷 블록은 쓰지 않았다(HOLD).
- 웹훅, Slack, 이메일 전달 바이트는 직접 보지 않았다. 이들은 `createPayload`의 `json.Marshal` 결과를 쓴다. 그 결과는 골든의 `durable`, `published`, `fast` 줄이 고정한다.
- `/ws` 이벤트 허브는 이벤트를 받지 않으므로 보지 않았다.
- 실행 경로(`execution.go`)와 선언 모드(`sparse.go`)의 이벤트는 기존 테스트로만 확인했다. 이 경로 전용 이벤트 골든은 없다.

## 11. 후속

- 빠른 경로와 `outbox: false` 알림 페이로드의 `Tx`, `Receipt`는 go-ethereum 보기다. `0x16`은 다른 타입과 해시로 보인다. 지속 경로 페이로드에는 두 필드가 `null`이다. 이 필드를 빼거나 모델로 바꾸는 일은 외부 계약 변경이다. 사용자 결정이 필요하다.
- 아웃박스 블록 이벤트의 `header.hash`도 go-ethereum 규칙의 해시다. 바꾸면 아웃박스 바이트가 바뀐다. Phase 6 이벤트 계약 정리 때 함께 다룬다.
- `docs/analysis/feature-registry-design.md:66`, `docs/analysis/chain-profile-design.md:290`은 `fetchedBlock`이 보기를 가진다고 적는다. 설계 기록이라 고치지 않았다.
- `CLAUDE.md`에는 지운 보기를 설명하는 문장이 없어 고치지 않았다.
