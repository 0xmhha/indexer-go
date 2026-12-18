# V2-P2-e4 E4-4 리뷰

## 1. 결론

머지할 수 있다. 막는 결함은 없다.

- 대상은 브랜치 `refactor/drop-feature-geth-view`의 `d6d4428`이다. 기준 main은 `d844dd7`(#296)이다.
- `feature.Block`과 `TxWithReceipt`에서 go-ethereum 뷰 필드 넷이 빠졌다. 이 필드를 읽던 기능 코드는 남아 있지 않다(2장).
- 백필은 이제 라이브와 같은 생성자 `fb.featureBlock()`을 쓴다. 그래서 두 경로의 `feature.Block`은 구성이 같다(3장).
- 골든 두 곳은 diff가 0줄이다. 변이 5개 중 4개를 테스트가 잡았다. 잡지 못한 하나는 새 reflect 테스트의 빈틈이다(5장).
- 낮은 심각도의 지적이 둘 있고 정보성 지적이 넷 있다. 머지 전후 어느 때 고쳐도 된다.

| ID | 심각도 | 판정 | 내용 |
| --- | --- | --- | --- |
| F1 | 낮음 | 수정 권장 | `TestFeatureBlockHasNoGethView`가 맵 원소를 벗기지 않는다. 반대로 `common`까지 막아 설계보다 넓다 |
| F2 | 낮음 | 수정 권장 | 진행 기록이 건너뛴 `TestPostgresMatchesPebble`을 통과로 적는다. 설계 문서의 선행 조건 문장이 낡았다 |
| F3 | 정보 | 기존 구조 | 백필과 declared 경로는 쓰지 않는 go-ethereum 변환을 블록마다 계속 한다. e5 몫이다 |
| F4 | 정보 | 공백 아님 | `pkg/fetch` 단위 테스트는 `featureBlock()`의 내용을 고정하지 않는다. `pkg/app` 테스트가 잡는다 |
| F5 | 정보 | 기존 동작 | 블록 하나에 `featureBlock()`을 두 번 만드는 경로가 있다. 쌍도 두 번 계산한다 |
| F6 | 정보 | 오타 | `pair_test.go:35` 주석 끝이 `comes last,.`이다 |

---

## 2. 지운 필드에 기대던 곳

판정: OK. 지운 필드를 읽는 코드는 저장소 어디에도 없다.

- 확인 명령은 `grep -rnE '\.Geth\b|GethReceipts|GethTx|GethReceipt\b|\.geth\b|gethReceipts' --include='*.go' .`이다. 걸린 곳은 `pkg/fetch/fetched.go`의 비공개 필드, `fetcher_events.go:46`, `index_block.go:99`뿐이다. 모두 이벤트 경로다.
- 저장소의 Go 모듈은 일곱 개다. 루트, `execwire`, `tools/astgraph`, `examples/receipts`, `examples/chainprofile`, `x/stablenet/nativecfg`, `x/stablenet/executor`다. 위 `grep`은 모두를 덮는다.
- `pkg/feature` 안에 `go-ethereum/core/types` import가 없다. 테스트 파일도 같다.
- 문서: 저장소 문서(`docs/codemine/runs` 밖)에 지운 필드를 확장 API로 안내하는 곳이 없다. `docs/analysis/refactoring-v2-*.md`가 `b.Geth` 제거를 계획으로 적을 뿐이다.

`feature.Block`을 받는 곳을 하나씩 봤다.

| 위치 | 받는 경로 | 뷰 사용 |
| --- | --- | --- |
| `x/stablenet/features/{wbft,feedelegation,systemcontracts}` | `OnBlock`, `HandleBlock` | 없음. `wbft`는 #295로 `b.Model.Extra`를 읽는다 |
| `examples/receipts/receipts.go:191` | `OnBlock` | 없음 |
| `internal/features/{aa,address,agg,balance,dex,token}` | `Transactions()`, `Model`, `Receipts` | 없음 |
| `pkg/features/records/records.go:148` | `HandleBlock` | 없음 |
| `pkg/startup` | `feature.Block`을 받지 않는다 | 해당 없음 |

`feature.Block`을 만드는 운영 코드는 `fetched.go:137`의 `featureBlock()` 하나다. 이 함수를 부르는 곳은 다섯이다.

| 경로 | 위치 |
| --- | --- |
| 라이브와 갭 복구 | `fetched.go:131`, `:133` (`runFeatures`) |
| state prefetch 준비 | `prepare.go:27` |
| 백필(저장된 블록, declared 모드) | `writer.go:353` |
| 실행 발행 | `execution.go:109`, `:117` |

era1, replay, nodefeed 소스는 모두 `source.BlockWithReceipts`나 `readLogBlocks`를 거쳐 `fetchedFromModel`로 들어온다. 그래서 위 다섯 경로 밖으로 나가는 블록이 없다. 온라인 백필, 기능 reconcile 백필, 파트 재구성은 모두 `Fetcher.Backfill`을 거쳐 `writeBackfillBlock`에 닿는다.

---

## 3. 백필과 라이브의 `feature.Block`

판정: OK. 두 경로는 같은 생성자를 쓴다. 쌍도 같다.

| 항목 | 라이브 | 저장된 블록 백필 |
| --- | --- | --- |
| 블록 읽기 | `fetchOnce` → `src.BlockWithReceipts`(`fetched.go:74`) | `storage.GetBlock`(`backfill.go:31`) |
| 영수증 읽기 | 소스가 준 순서 | 트랜잭션 순서로 `GetReceipt(tx.Hash)`(`backfill.go:36-42`) |
| 감싸기 | `fetchedFromModel(b, rs)`(`fetched.go:78`) | `fetchedFromModel(b, rs)`(`backfill.go:43`) |
| `feature.Block` | `fb.featureBlock()` | `fb.featureBlock()`(`writer.go:353`) |
| 필드 | `Model`, `Receipts` | `Model`, `Receipts` |

- 쌍은 `pairTransactions`(`feature.go:197-211`)가 모델 해시로 만든다. 그래서 영수증 순서가 달라도 같은 쌍이 나온다.
- declared 모드는 라이브(`indexSparse`)와 백필(`backfillFromNode`)이 같은 `readLogBlocks`를 쓴다. 블록을 만드는 곳이 하나다.
- 바뀌기 전의 백필은 `feature.Block{...}` 리터럴을 따로 썼다. 이제 생성자가 하나라서 두 경로가 갈라질 여지가 줄었다.

E4-4 전부터 있던 차이는 둘이다. 이번 변경과 무관하다.

- 라이브는 영수증 없는 트랜잭션을 쌍에서 뺀다. 백필은 `GetReceipt`가 실패하면 백필을 멈춘다.
- 라이브는 `state_prefetch`가 켜지면 `PreparedBlock.HandleBlock`을 쓴다. 백필은 `Pipeline.HandleBlock`을 쓴다.

변이 M2(5장)가 이 경로를 확인한다. 백필에서만 영수증을 빼면 `pkg/app` 백필 테스트 넷이 실패한다.

---

## 4. 이벤트용 뷰와 변환 횟수

판정: OK. `fetchedBlock.geth`와 `gethReceipts`는 이벤트만 읽는다. 변환은 블록마다 한 번이다.

- `fb.geth`를 읽는 곳: `fetched.go:98`(`transactions()`), `index_block.go:99`(`NewBlockEvent`).
- `fb.gethReceipts`를 읽는 곳: `fetched.go:107`, `fetcher_events.go:46`.
- `fb.transactions()`를 부르는 곳은 `fetcher_events.go:41`(`blockEvents`) 하나다.
- `pkg/fetch`에서 `gethconv.BlockToGeth`, `ReceiptsToGeth`를 부르는 곳은 `fetchedFromModel`(`fetched.go:46`, `:50`) 하나다. 그래서 `fetchedBlock` 하나에 변환은 한 번이다.
- `blockEvents`는 fast path(`offerBlock`)와 발행(`publishBlockEvents`)에서 두 번 불릴 수 있다. 이것은 이벤트 조립이고 go-ethereum 변환은 다시 하지 않는다.

F3: 저장된 블록 백필(`backfill.go:43`)과 declared 백필도 `fetchedFromModel`을 거친다. 그래서 `BlockToGeth` 변환을 한다. `writeBackfillBlock`은 블록 이벤트를 발행하지 않으므로 이제 이 변환은 쓰이지 않는다. 동작은 바뀌지 않았다. 같은 블록은 라이브에서도 같은 변환을 통과했다. 설계대로 e5에서 `fb.geth`를 지울 때 함께 사라진다. 따로 고칠 필요는 없다.

---

## 5. 테스트

### `TestFeatureBlockHasNoGethView` (`pkg/feature/model_only_test.go`)

판정: 의미 있다. 지운 필드가 돌아오면 실패한다. 다만 빈틈이 하나 있고 설계보다 넓은 곳이 하나 있다(F1).

- 필드 이름에 `Geth`가 있거나, 포인터와 슬라이스를 벗긴 타입의 패키지 경로에 `go-ethereum`이 있으면 실패한다.
- 진행 기록의 RED 출력과 같은 결과를 변이 M4b로 다시 확인했다. 이름이 `View`인 `*types.Block` 필드를 더하면 패키지 경로로 잡는다.
- 빈틈: 맵, 배열, 채널, 함수 타입은 벗기지 않는다. 변이 M4a로 `map[common.Hash]*types.Receipt` 필드를 더했더니 통과했다. `reflect.Map`, `Array`, `Chan`은 `Elem()`(맵은 `Key()`도)까지 벗기기를 권한다.
- 넓은 곳: 설계(`design-e4.md:337`)는 `go-ethereum/core/types`만 막는다. 이 테스트는 `go-ethereum` 전체를 막는다. 그래서 `common.Hash`나 `common.Address` 필드를 `Block`에 직접 더하면 실패한다. 모델이 이미 `common` 타입을 쓰므로 거짓 양성이 될 수 있다. 경로를 `go-ethereum/core/types`로 좁히기를 권한다.
- 이름이 설계의 `TestBlockCarriesNoGethView`와 다르다. 동작에는 영향이 없다.

### 지우거나 합친 테스트

판정: 모델 경로의 커버리지는 줄지 않았다.

| 바뀐 테스트 | 무엇을 봤나 | 남은 커버리지 |
| --- | --- | --- |
| `TestTransactionsKeepGethViewWhenPresent` (삭제) | 뷰가 있을 때 `GethTx`, `GethReceipt`가 같은 인덱스로 채워지는지 | 뷰가 없으므로 볼 대상이 없다. 모델 쌍은 `TestTransactionsPairByHash`가 본다 |
| `TestTransactionsWithoutGethView` → `TestTransactionsPairByHash` | 영수증 순서를 섞고 하나를 뺀 블록의 쌍 | 단언이 그대로다. 뷰 nil 검사만 빠졌다 |
| `TestHandleBlockGoldenModelOnly` → `TestHandleBlockGolden`에 합침 | 뷰 없이 돌린 aa 결과가 골든과 같은지 | 합친 테스트가 모델만으로 같은 골든을 비교한다. 뷰를 채우던 변형은 운영 경로가 아니게 됐다 |
| `address/creation_test.go` 두 테스트 | 뷰를 같이 채웠다 | 뷰 줄만 지웠다. 단언은 모델 값을 본다 |

`TestGethViewDiffersFromModel`은 남았다. `gethconv`를 직접 부르는 특성화 테스트라서 E4-4와 무관하다.

### 변이

변이는 하나씩 넣고 테스트를 돌린 뒤 `git checkout -- <파일>`로 되돌렸다. 명령과 줄별 결과는 `validation-e4-4.md` 4장에 있다.

| ID | 변이 | 잡은 테스트 | 놓친 테스트 |
| --- | --- | --- | --- |
| M1 | `featureBlock()`에서 `Receipts`를 뺀다(`fetched.go:137`) | `TestGoldenKeyspace`, `TestGoldenKeyspaceStableNet` | `pkg/fetch`, aa, `pkg/feature` 단위 테스트 |
| M2 | 백필에서만 `Receipts`를 뺀다(`writer.go:353`) | `TestBackfillMatchesFromScratch`, `TestBackfillResumesAfterCrash`, `TestDeclaredBackfillReadsLogsFromTheNode`, `TestRecordsTableAddedIsBackfilled` | `pkg/fetch`, `TestOnlineBackfill*` |
| M3 | 해시 대신 인덱스로 쌍을 만든다(`feature.go:204`) | `TestTransactionsPairByHash`, `TestTransactionsDuplicateHashPairWithLastReceipt`, `TestHandleBlockGolden` | `pkg/app` 골든 둘 |
| M4a | `Block`에 `map[common.Hash]*types.Receipt` 필드를 더한다 | 없음 | `TestFeatureBlockHasNoGethView` (F1) |
| M4b | `Block`에 `View *types.Block` 필드를 더한다 | `TestFeatureBlockHasNoGethView` | - |

M1과 M2는 쌍을 깨는 요청된 변이다. 둘 다 테스트가 잡았다.

F4: M1, M2에서 `pkg/fetch` 단위 테스트는 통과했다. `pkg/fetch`에는 `featureBlock()`이 영수증을 넘기는지 보는 단위 테스트가 없다. `pkg/app` 골든과 백필 테스트가 잡으므로 공백은 아니다. `TestOnlineBackfill*`이 M2를 놓친 까닭은 그 테스트 기능(`test.online_marker`)이 영수증을 읽지 않기 때문이다.

M3에서 `pkg/app` 골든이 통과한 까닭은 시나리오의 영수증이 트랜잭션 순서대로 다 있기 때문이다. 단위 테스트와 aa 골든이 이 몫을 맡는다.

---

## 6. 골든

`git diff origin/main...HEAD -- internal/features/aa/testdata pkg/app/testdata`는 0줄이다. `-update`는 쓰지 않았다. 지정한 `pkg/app` 테스트는 골든 셋을 포함해 29개 모두 통과했다.

---

## 7. 문서와 위생

F2: 문서 두 곳이 사실과 맞지 않는다.

- `progress-e4-4.md` 검증 표는 `TestPostgresMatchesPebble`을 포함한 `pkg/app` 명령을 "통과"로 적는다. 이 테스트는 `INDEXER_TEST_POSTGRES`가 없으면 건너뛴다(`pkg/app/postgres_test.go:36-38`). 진행 때 그 변수가 있었는지는 확인 안 됨이다. 없었다면 "건너뜀"으로 적어야 한다.
- `design-e4.md:327`의 선행 조건은 e3를 "아직 머지 전"으로 적는다. e3는 #295(`5677f3b`)로 머지됐고 `checklist.md`도 `[x]`다. 선행 조건의 `grep`은 이번 리뷰에서 다시 돌려 0건임을 확인했다. 문장만 낡았다.

F5: `execution.go:109`와 `:117`은 같은 블록에 `featureBlock()`을 두 번 부른다. `prepare.go:27`과 `fetched.go:131`도 같다. 그래서 `Transactions()`의 쌍이 두 번 계산된다. E4-4 전부터 그랬고 결과는 같다.

F6: `pair_test.go:35` 주석이 `hash that comes last,.`로 끝난다. 옛 문장의 뒷부분을 지우며 쉼표가 남았다.

나머지는 문제없다.

- 커밋 제목은 `refactor: drop the go-ethereum view from feature blocks`다. 본문은 영어 요약 셋이고 귀속 문구가 없다.
- 추가 줄에서 `[A-Z]{2,}[0-9]*-[0-9]+`와 로컬 경로를 찾았다. Go 코드에는 없다. 진행 기록의 작업 식별자는 이 폴더의 관례다.
- `fetched.go:28`은 다른 주석 줄보다 길다. gofmt와 lint는 통과한다.
- 진행 기록이 보고한 두 점(`ParseWBFTExtra(*types.Header)`를 남긴 것, D14를 하지 않은 것)은 설계와 맞다.
