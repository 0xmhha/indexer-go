# V2-P2-e4 진행: E4-4

## 브랜치와 커밋

브랜치는 `refactor/drop-feature-geth-view`이고 기준은 `d844dd7`(#296)이다. push는 하지 않았다. 커밋은 아래 한 개다.

- refactor: drop the go-ethereum view from feature blocks (E4-4, D13)

## 한 일

- `pkg/feature/feature.go`: `Block.Geth`, `Block.GethReceipts`, `TxWithReceipt.GethTx`, `TxWithReceipt.GethReceipt`를 지웠다. `pairTransactions`의 뷰 처리와 `core/types` import도 지웠다.
- `pkg/fetch/fetched.go`, `pkg/fetch/writer.go`: `feature.Block`을 채우는 두 곳에서 뷰 인자를 뺐다. 백필 경로는 `fb.featureBlock()`을 쓴다.
- 테스트: `internal/features/address/creation_test.go`의 뷰 채우기를 지웠다. `pair_test.go`에서 `TestTransactionsKeepGethViewWhenPresent`를 지웠다. aa 테스트는 뷰 변형을 지우고 `TestHandleBlockGoldenModelOnly`를 `TestHandleBlockGolden`에 합쳤다(골든은 모델만으로 만든다).
- `TestGethViewDiffersFromModel`은 `gethconv`를 직접 부르는 특성화 테스트라서 남겼다.

## RED

`pkg/feature`에 `TestBlockCarriesNoGethView`를 먼저 썼다(reflect로 `Block`, `TxWithReceipt` 필드의 이름과 패키지 경로를 본다). 옛 코드에서 실패했다.

```
--- FAIL: TestFeatureBlockHasNoGethView
    Messages: Block.Geth is a go-ethereum view field
FAIL	github.com/0xmhha/indexer-go/pkg/feature
```

필드를 지운 뒤 통과한다.

## 남은 읽기

운영 코드에서 `feature.Block`의 뷰를 읽는 곳은 0건이다. `grep -rn '\.Geth\b\|GethReceipts\|GethTx\|GethReceipt'`는 `pkg/feature/model_only_test.go`의 문자열만 잡는다.

`pkg/fetch`의 내부 `fetchedBlock.geth`, `gethReceipts`와 `fb.transactions()`는 남겼다. 트랜잭션 이벤트, 로그 이벤트, 블록 이벤트(`fetcher_events.go`, `index_block.go`)가 go-ethereum 값으로 만들어지기 때문이다. 설계 문서대로 e5에서 다룬다. 그래서 블록마다 `gethconv.BlockToGeth` 변환은 아직 남는다. 뺄 수 있는 변환은 없다.

## 보고할 것

- `x/stablenet/consensus.ParseWBFTExtra(*types.Header)`는 지금 테스트만 호출한다. 공개 API라서 지우지 않았다.
- D14(프로세서를 `pkg/features/aa`로 옮기기)는 하지 않았다.

## 검증

| 명령 | 결과 |
|---|---|
| `go build ./...`, `go vet ./...` | 통과 |
| `GOTOOLCHAIN=go1.26.8 make lint` | 0 issues |
| `go test -count=1 ./pkg/fetch/... ./pkg/feature/... ./internal/features/... ./pkg/chains/... ./x/... ./pkg/features/...` | 통과 |
| `go test -count=1 ./pkg/app -run 'TestGolden\|TestNativeBalances\|TestSchemaSnapshot\|TestMethodsStayServed\|EntryPoints\|TestIndexIsDeterministic\|TestPostgresMatchesPebble'` | 통과. 단 `TestPostgresMatchesPebble`은 `INDEXER_TEST_POSTGRES`가 없어 건너뛰었다 |
| `make test-examples` | 통과 |

## 골든

`internal/features/aa/testdata/handle_block.golden`과 `pkg/app/testdata/**`는 바뀌지 않았다(`-update` 안 씀).

## 리뷰 반영

- F1: `TestBlockCarriesNoGethView`(옛 이름 `TestFeatureBlockHasNoGethView`)가 필드 타입을 재귀로 돈다. 포인터, 슬라이스, 배열, 맵(키와 값), 채널, 함수 인자와 반환, 중첩 구조체를 따라가고 방문 집합으로 순환을 막는다. `core/types` 패키지의 타입만 실패로 본다. 임시 필드로 확인했다. `map[common.Hash]*types.Receipt`는 옛 테스트를 통과하고 새 테스트에서 `[types.Receipt types.Bloom types.Log]`로 실패한다. `common.Hash` 필드는 새 테스트를 통과한다. 임시 필드는 지웠다.
- F2: 위 검증 표에서 `TestPostgresMatchesPebble`을 건너뛴 것으로 바로잡았다. 설계 문서의 선행 조건은 e3가 #295로 머지된 것으로 고쳤다. PostgreSQL 비교는 돌리지 않았다.
- F6: `pair_test.go` 주석의 오타를 고쳤다.
