# V2-P2-e1 리뷰

## 1. 결론

머지 가능하다. 차단 항목은 없다.

- `token.transfers` 핸들러는 `b.GethReceipts` 대신 `b.Receipts`를 읽는다(`internal/features/token/transfers.go:98`).
- 판독 함수는 입력 타입만 `*types.Log`에서 `*model.Log`로 바뀌었다. 본문은 한 줄도 바뀌지 않았다(`transfers.go:73-94`).
- agg는 `gethconv.LogToGeth`를 거치지 않고 `token.ReadModelTransfer`를 직접 호출한다(`internal/features/agg/timeseries.go:160`).
- 운영 경로에서 geth 로그는 모델 로그를 필드 그대로 복사한 값이다. 그래서 저장 바이트와 이벤트가 바뀔 수 없다.
- 특성화 골든은 옛 코드에서 먼저 만들어졌다. 옛 코드에서 통과하고, 옛 핸들러에 모델 영수증만 주면 실패하는 것을 다시 확인했다.
- 낮은 등급의 문서 수정 2건이 있다(7장). 오래된 함수 이름이 주석과 `CLAUDE.md`에 남아 있다. 동작과 무관하다.

검토 기준: 브랜치 `refactor/token-transfers-model-receipts`를 main `2858a5b` 위로 rebase한 뒤 `git diff main...HEAD`를 봤다. rebase는 충돌 없이 끝났다. rebase 뒤 커밋은 아래와 같다. `progress-e1.md`에 적힌 해시는 rebase 전 값이다.

| 커밋 | 제목 |
| --- | --- |
| `55d54d1` | test: pin token transfers handler output |
| `c931f75` | refactor: read model receipts in token transfers feature |
| `aef7191` | docs: record v2-p2-e1 progress |
| `f833918` | refactor: read model logs in token transfer aggregation |
| `285b132` | docs: record v2-p2-e1 agg follow-up |

코드 변경은 `internal/features/token`과 `internal/features/agg/timeseries.go`뿐이다. `pkg/`, `x/`, `cmd/`, `examples/`, `tools/`의 diff는 0줄이다.

---

## 2. 필드 동치

판독 함수와 핸들러가 로그에서 읽는 필드는 `Address`, `Topics`, `Data`, `TxHash`, `BlockNumber`, `Index`의 6개다(`transfers.go:74-91`, `:110-112`, `:124-126`). 시간은 `b.Model.Time`이며 바뀌기 전에도 같았다(`:113`, `:127`). agg는 판독 함수의 결과(`Token`, `ERC721`, `Value`)만 쓴다(`timeseries.go:146-151`).

운영 경로에서 geth 영수증은 이렇게 만들어진다.

- `pkg/fetch/fetched.go:44-49`의 `fetchedFromModel`이 같은 `rs`로 `gethconv.ReceiptsToGeth(rs)`를 만든다.
- `ReceiptsToGeth`는 순서를 지켜 한 개씩 옮긴다(`pkg/core/gethconv/gethconv.go:312-318`).
- `ReceiptToGeth`는 `Logs: LogsToGeth(m.Logs)`로 로그를 옮긴다(`gethconv.go:280-300`).
- `LogToGeth`는 9개 필드를 그대로 복사한다. 다시 계산하는 필드는 없다(`gethconv.go:131-137`).
- `feature.Block`은 같은 `fb.receipts`와 `fb.gethReceipts`를 받는다(`pkg/fetch/fetched.go:136`, `pkg/fetch/writer.go:353-354`).
- `fetchedBlock`을 만드는 곳은 `fetchedFromModel` 하나다(`fetched.go:77`, `backfill.go:43`, `execution.go:84`, `sparse.go:123`). 변환 뒤에 로그를 고치는 대입은 `pkg/fetch`와 `pkg/feature`에 없다.

| 필드 | 읽는가 | 모델과 geth 값 | 판정 |
| --- | --- | --- | --- |
| `Address` | 예 | 복사 | OK |
| `Topics` | 예 | 같은 슬라이스를 공유 | OK |
| `Data` | 예 | 같은 슬라이스를 공유 | OK |
| `TxHash` | 예 | 복사 | OK |
| `BlockNumber` | 예 | 복사(`uint64`) | OK |
| `Index` | 예 | 복사(`uint`) | OK |
| `TxIndex` | 아니오 | 복사 | OK |
| `BlockHash` | 아니오 | 복사 | OK |
| `Removed` | 아니오 | 복사 | OK |

### 검사 순서와 분기

`git show main:internal/features/token/transfers.go`의 `ReadTransfer` 본문과 HEAD의 `ReadModelTransfer` 본문을 줄 단위로 비교했다. 시그니처 줄 말고는 같다.

- 첫 토픽이 Transfer 시그니처가 아니면 거른다(`transfers.go:74`).
- 제외 컨트랙트의 로그는 거른다(`:77`). 제외 주소는 `ExcludedContract`가 `chains.NativeCoinContract`로 정한다(`:52-57`). Arc는 `x/arc/profile.go:21`의 `NativeEmitter`, StableNet은 `x/stablenet/profile.go:41`의 네이티브 코인 어댑터다. 이 경로는 바뀌지 않았다.
- 토픽이 3개도 4개도 아니면 거른다(`:80`). 5개 토픽인 로그도 여기서 걸러진다.
- 토픽 3개(ERC-20)는 데이터가 32바이트보다 짧으면 거른다(`:86`). 값은 `Data` 전체를 정수로 읽는다(`:89`).
- 토픽 4개(ERC-721)는 4번째 토픽을 토큰 ID로 읽고 데이터 길이는 보지 않는다(`:91`).

판정: OK.

### 제거된 로그

옛 경로도 새 경로도 `Removed`를 읽지 않는다. 핸들러가 걸러 내지도 않는다. 그래서 제거 표시된 로그도 바뀌기 전처럼 저장된다. 골든의 log=9 ERC-20(값 77)이 저장된 것이 그 증거다(`handler_test.go:48-49`, `testdata/handle_block.golden` 3번째 `/data/erc20/transfer` 줄).

제거된 로그를 저장하는 것이 옳은지는 이 작업의 범위가 아니다. reorg는 롤백 경로가 따로 처리한다. 노드가 준 영수증에 `removed: true`가 실제로 오는지는 확인하지 않았다.

판정: OK(동작 보존).

### nil 로그

`ReadModelTransfer(nil)`은 `false`를 돌려준다(`transfers.go:74`). 옛 agg 경로의 `gethconv.LogToGeth(nil)`은 nil을 역참조해 패닉한다. 그러나 운영 경로는 여전히 `fetchedFromModel`에서 같은 로그를 `LogsToGeth`로 변환한다. 그래서 nil 로그가 있으면 기능에 닿기 전에 패닉하고, 이 차이는 운영에서 드러나지 않는다. 테스트 재계산 경로(`pkg/app/agg_test.go:115`)에서만 다르다.

판정: OK(운영 동작 차이 없음).

---

## 3. 영수증과 트랜잭션 짝

핸들러는 영수증을 순서대로, 영수증 안의 로그를 순서대로 돈다(`transfers.go:98-99`). 읽는 것은 로그뿐이다.

- `b.Model.Transactions`를 읽지 않는다. 그래서 트랜잭션과 영수증의 짝, 영수증이 빠진 트랜잭션에 기대지 않는다.
- `receipt.TxHash`, `receipt.TxIndex`도 읽지 않는다. 트랜잭션 해시는 로그의 `TxHash`다(`:110`, `:124`).
- 순서는 ERC-721 현재 소유자 갱신에서만 의미가 있다(`transfers.go:27-29`). `ReceiptsToGeth`와 `LogsToGeth`가 순서를 지키므로 두 쪽의 순서는 같다.

판정: OK.

---

## 4. 특성화 골든

### 만든 순서

`testdata/handle_block.golden`은 `55d54d1` 한 커밋에서만 바뀌었다(`git log main..HEAD -- internal/features/token/testdata/`). 이 커밋의 핸들러는 아직 `b.GethReceipts`를 읽는다. 테스트는 `withGethView`가 `gethconv.ReceiptsToGeth`로 geth 영수증을 채운 뒤 비교했다. e2와 달리 운영 변환 함수를 직접 거친다.

`c931f75`는 `withGethView`를 지우고 `runScenario(t, nil)`로 바꿨다. 골든은 고치지 않았다.

### 다시 돌린 결과

`$TMPDIR` 아래 임시 worktree를 `55d54d1`에 만들어 돌렸다. 끝난 뒤 `git worktree remove`로 지웠다. 명령은 `go test -count=1 -run '^TestHandleBlockGolden$' ./internal/features/token/`이다.

| 조합 | 핸들러가 읽는 것 | 테스트가 채우는 것 | 결과 |
| --- | --- | --- | --- |
| A. `55d54d1` 코드와 테스트 | `GethReceipts` | 모델과 geth(`ReceiptsToGeth`) | PASS |
| B. `55d54d1` 코드, HEAD 테스트 | `GethReceipts` | 모델만 | FAIL |
| C. HEAD 코드와 테스트 | `Receipts` | 모델만 | PASS |

B의 실패 출력은 저장 키가 `/meta/schema` 하나뿐이다. 구현자의 주장과 같다. A는 골든이 옛 코드의 출력이라는 것을 보인다. B는 테스트가 핸들러가 무엇을 읽는지 구별한다는 것을 보인다. C는 새 코드가 같은 바이트를 낸다는 것을 보인다.

### 무엇을 고정하는가

- 영수증 4개, 그중 하나는 빈 영수증이다(`handler_test.go:50-67`).
- 저장되는 것: ERC-20 3건(제거 표시 1건 포함), ERC-721 1건(토큰 ID 42).
- 걸러지는 것: 네이티브 코인 컨트랙트 로그, 데이터가 빈 ERC-20, 토픽 2개·1개·0개, ERC-1155 TransferSingle, 토픽 5개.
- Pebble에 저장된 모든 키와 값을 hex로 적는다(`handler_test.go:101-104`). 키 순서는 Pebble 정렬 순서라 결정적이다.
- 키에 `LogIndex`(`/000000`, `/000003`, `/000009`, `/000001`)가, 값 JSON에 `logIndex`, `transactionHash`, `blockNumber`, `timestamp`가 들어 있다. plan의 "`Index` 동치"는 이렇게 충족한다.
- 이 핸들러는 이벤트를 발행하지 않는다. 그래서 이벤트는 고정할 것이 없다.

판정: OK.

### 한계

- 같은 ERC-721 토큰이 한 블록에서 두 번 옮겨지는 경우가 없다. 그래서 영수증 순서가 소유자에 주는 영향은 이 골든이 고정하지 않는다. 3장에서 본 대로 순서는 구성상 같다.
- 실제 경로는 `TestGoldenKeyspace`가 보완한다. `pkg/app/testdata/golden/keyspace.txt`에 `erc20` 키 28개, `erc721` 키 10개가 값 해시와 함께 있고 수정 없이 통과했다. StableNet 골든에는 토큰 전송 키가 0개다. 그래서 네이티브 코인 제외는 운영 경로 골든으로는 고정되지 않고 단위 테스트와 이 골든으로만 고정된다.

판정: 범위 밖(개선 권고, 7장).

---

## 5. agg 변경

`TransferContributions`는 각 로그에 대해 `token.ReadTransfer(gethconv.LogToGeth(l), excluded)` 대신 `token.ReadModelTransfer(l, excluded)`를 호출한다(`timeseries.go:160`). 2장에서 본 대로 `LogToGeth`는 판독 함수가 읽는 필드를 그대로 복사한다. 그래서 같은 로그에 같은 `Transfer`가 나오고, 출력 `Contribution`도 같다. nil 로그만 다르며 운영에서 닿지 않는다(2장).

- `gethconv` import는 다른 사용처가 없어 지웠다. agg에 `gethconv`, `core/types`, `GethReceipts`는 0건이다.
- 제외 주소는 바뀌지 않았다(`timeseries.go:91`, `:185`).
- 토큰 시계열은 테스트가 다룬다. `internal/features/agg/agg_test.go:225-282`의 `TestHandlersMatchRecompute`가 손으로 계산한 값(`4/20`, NFT는 거래량 없음)을 확인한다. `pkg/app/agg_test.go:115`의 `TestAggregatesMatchRecompute`는 저장된 영수증으로 다시 계산한 값과 비교한다.
- agg 테스트는 제외 주소에 nil만 넘긴다. 제외 경로는 `transfers_test.go:29`, `:40`과 골든이 다룬다.

### 지운 `ReadTransfer`의 다른 호출처

저장소 전체(별도 모듈인 `examples/*`, `tools/astgraph`, `x/*` 포함)에서 `grep -rnw ReadTransfer --include='*.go'`를 돌렸다. 남은 것은 `transfers.go:96`의 주석 한 줄이다. `internal/` 패키지라 다른 모듈은 import할 수도 없다. `make test-examples`도 통과했다(validation-e1.md).

판정: OK.

---

## 6. 남은 geth 타입

`internal/features/token` 전체(테스트 포함)에서 `go-ethereum/core/types`, `GethReceipts`, `GethTx`, `GethReceipt`, `b.Geth`, `gethconv`를 `grep`했다. 0건이다. plan의 GREEN 조건("해당 소비자가 `b.Geth`/`b.GethReceipts`를 읽지 않는다")을 충족한다.

기능 코드에서 `b.GethReceipts`를 읽는 곳은 `internal/features/aa/aa.go:154` 하나가 남았다. e4 범위다.

`TestReadTransfer`의 변경은 `types.Log`를 `model.Log`로, 함수 이름을 바꾼 것뿐이다. 양성 2건, 걸러지는 6건, 제외 주소가 없는 1건의 단언은 그대로다(`transfers_test.go:14-41`).

판정: OK.

---

## 7. 발견 사항

### 낮음, 수정 필요(비차단)

1. `internal/features/token/transfers.go:96`의 주석이 지운 함수를 가리킨다. `// HandleBlock indexes the token transfers of a block (ReadTransfer).`를 `ReadModelTransfer`로 고쳐야 한다. `f833918`이 `ReadTransfer`를 지우면서 놓쳤다.
2. `CLAUDE.md:118`의 Features 설명이 `` `token` (`token.ReadTransfer`) ``라고 적는다. 정본 문서이므로 `token.ReadModelTransfer`로 고쳐야 한다. `docs/analysis/refactoring-plan.md:437`도 같은 이름을 적지만 R5-3 완료 기록이라 그대로 둬도 된다.

### 정보(선택)

3. `ReadTransfer`가 없어졌으니 `ReadModelTransfer`의 `Model`은 구별할 대상이 없다. `ReadTransfer(*model.Log, ...)`로 이름을 되돌리면 1, 2번도 함께 풀린다. 이름 선택의 문제라 판정에 넣지 않는다.
4. `handler_test.go:83`의 `runScenario`는 `mutate` 인자를 받지만 `c931f75` 뒤 호출처가 `nil`만 넘긴다. 지워도 된다. lint는 잡지 않았다.

### 범위 밖(개선 권고)

5. plan의 e1 변경 패키지는 `internal/features/token`뿐이다(`plan.md:47`). agg 변경은 범위를 넓힌 것이지만 3줄이고, `ReadTransfer`의 마지막 운영 호출처를 없애 `core/types` 의존을 끊는 데 필요했다. 받아들여도 된다.
6. plan은 e1의 선행으로 P1-c(`pkg/fetch`)를 든다(`plan.md:47`, `:256`). P1-c는 아직 머지되지 않았다(`pkg/fetch/fetcher_processing.go:17`의 `processBlockMetadata`가 남아 있다). e1은 `pkg/fetch`를 건드리지 않으므로 파일이 겹치지 않는다. 문제없다.
7. ERC-721 소유자 갱신 순서를 고정하는 케이스(같은 토큰 ID를 한 블록에서 두 번 옮김)를 골든에 더하면 e5(D6)에서 이벤트와 저장을 모델로 옮길 때 안전망이 된다.
