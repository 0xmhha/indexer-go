# V2-P2-e4 E4-4 검증

## 1. 결론

지정한 검증 명령이 모두 통과했다. 실패는 0건이다.

- 대상: 브랜치 `refactor/drop-feature-geth-view`, 기준 main `d844dd7` 위의 `d6d4428`이다.
- 환경: 로컬 Go는 `go1.26.12 darwin/arm64`다. lint만 `GOTOOLCHAIN=go1.26.8`로 돌렸다.
- Go 캐시를 쓰려고 go, make, git 명령은 샌드박스 밖에서 실행했다. 네트워크는 쓰지 않았다.
- 변이 5개를 넣고 되돌렸다. 4개를 테스트가 잡았다. 놓친 하나는 reflect 테스트의 빈틈이다. 해석은 `review-e4-4.md` 5장에 있다.

---

## 2. 실행한 명령과 결과

| 명령 | 결과 | 비고 |
| --- | --- | --- |
| `go build ./...` | 통과 | 출력 없음 |
| `go vet ./...` | 통과 | 출력 없음 |
| `GOTOOLCHAIN=go1.26.8 make lint` | 통과 | `0 issues.` 첫 시도에 끝났다(잠금 대기 없음) |
| `go test -count=1 ./pkg/fetch/... ./pkg/feature/... ./internal/features/... ./pkg/chains/... ./x/... ./pkg/features/...` | 통과 | `ok` 39개 패키지, 테스트 파일 없음 17개, `FAIL` 0줄 |
| `go test -count=1 ./pkg/app -run 'TestGolden\|TestNativeBalances\|TestSchemaSnapshot\|TestMethodsStayServed\|EntryPoints\|TestIndexIsDeterministic\|Backfill\|Declared\|Records'` | 통과 | 189.9초. 아래 29개 테스트가 `PASS`다 |
| `make test-examples` | 통과 | `examples/chainprofile`, `examples/receipts` 모두 `ok` |

`pkg/app` 명령에서 `-v`로 확인한 테스트는 다음과 같다. 건너뛴 테스트는 없다.

```
TestSchemaSnapshot                 TestMethodsStayServed
TestNativeBalancesMatchChainEVM    TestNativeBalancesMatchChainStableNet
TestNativeBalancesSurviveNodeErrors
TestGoldenKeyspace                 TestGoldenKeyspaceStableNet
TestGoldenKeysHaveRegisteredOwners TestIndexIsDeterministic
TestConfiguredEntryPoints          TestConfiguredEntryPointsRejected
TestMultiChainEntryPoints
TestBackfillMatchesFromScratch     TestBackfillResumesAfterCrash
TestBackfillAfterDisable           TestOnlineBackfill
TestOnlineBackfillResumes          TestOnlineBackfillResumesAfterCommittedBlocks
TestManagedFeedBackfillOutsideCoverageRejected
TestDeclaredModeStoresOnlyDeclaredData  TestDeclaredModeRejects
TestDeclaredModeReadsEra1Archives  TestDeclaredBackfillReadsLogsFromTheNode
TestMultiChainDeclaredMode         TestSparseDeclaredIngest
TestRecordsFromDeclaredTables      TestRecordsTableAddedIsBackfilled
TestRecordsTableGainsContract      TestRecordsTableRebuilt
```

돌리지 않은 것은 다음과 같다.

- `make test-postgres`, `TestPostgresMatchesPebble`: `INDEXER_TEST_POSTGRES`가 없다. 저장 코드도 바뀌지 않았다.
- race count200: 새 동시성 코드가 없다.

---

## 3. 골든

| 파일 | `git diff origin/main...HEAD` |
| --- | --- |
| `internal/features/aa/testdata/handle_block.golden` | 0줄 |
| `pkg/app/testdata/**` | 0줄 |

`-update`는 쓰지 않았다. `TestHandleBlockGolden`은 모델만으로 같은 골든과 일치한다.

---

## 4. 변이

변이마다 아래 명령을 돌렸다. 그 뒤 `git checkout -- <파일>`로 되돌렸고 `git status --porcelain`이 비었다.

| ID | 변이 | 돌린 명령 | 결과 |
| --- | --- | --- | --- |
| M1 | `fetched.go:137` `featureBlock()`이 `Receipts`를 넘기지 않는다 | `go test ./pkg/fetch ./internal/features/aa ./pkg/feature`, `go test ./pkg/app -run '^(TestGoldenKeyspace\|TestGoldenKeyspaceStableNet\|TestBackfillMatchesFromScratch\|TestOnlineBackfill)$'` | 단위 셋 `ok`. `TestGoldenKeyspace`, `TestGoldenKeyspaceStableNet` FAIL |
| M2 | `writer.go:353` 백필만 `&feature.Block{Model: fb.block}`를 쓴다 | `go test ./pkg/fetch`, `go test ./pkg/app -run '^(TestGoldenKeyspace\|TestBackfillMatchesFromScratch\|TestBackfillResumesAfterCrash\|TestOnlineBackfill\|TestOnlineBackfillResumes\|TestRecordsTableAddedIsBackfilled\|TestDeclaredBackfillReadsLogsFromTheNode)$'` | `pkg/fetch` `ok`. `TestBackfillMatchesFromScratch`, `TestBackfillResumesAfterCrash`, `TestDeclaredBackfillReadsLogsFromTheNode`, `TestRecordsTableAddedIsBackfilled` FAIL. `TestGoldenKeyspace`, `TestOnlineBackfill`, `TestOnlineBackfillResumes` PASS |
| M3 | `feature.go:204` 해시 대신 인덱스로 쌍을 만든다 | `go test ./pkg/feature ./internal/features/aa ./internal/features/address ./pkg/fetch`, `go test ./pkg/app -run '^(TestGoldenKeyspace\|TestGoldenKeyspaceStableNet)$'` | `TestTransactionsPairByHash`, `TestTransactionsDuplicateHashPairWithLastReceipt`, `TestHandleBlockGolden` FAIL. address, fetch, `pkg/app` 골든 `ok` |
| M4a | `feature.Block`에 비공개 필드 `map[common.Hash]*types.Receipt`를 더한다 | `go test -run TestFeatureBlockHasNoGethView ./pkg/feature` | PASS. 테스트가 놓쳤다 |
| M4b | `feature.Block`에 `View *types.Block`를 더한다 | 같다 | FAIL. `"github.com/ethereum/go-ethereum/core/types" should not contain "go-ethereum"` |

M1과 M2가 요청된 쌍 깨기 변이다. 둘 다 `pkg/app` 테스트가 잡았다.

---

## 5. 위생

- 커밋 제목과 본문은 영어 Conventional Commits 형식이다. 귀속 문구가 없다.
- `git diff origin/main...HEAD`의 추가 줄에서 `[A-Z]{2,}[0-9]*-[0-9]+`와 로컬 경로를 찾았다. Go 코드에는 없다.
- 변이 편집은 작업 트리에서 직접 하고 매번 되돌렸다. 임시 파일은 만들지 않았다. 작업 트리에 남긴 파일은 이 문서와 `review-e4-4.md`뿐이다.
