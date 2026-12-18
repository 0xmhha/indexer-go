# V2-P2 D14 검증: aa 프로세서 이동

## 1. 결론

지정한 검증 명령이 모두 통과했다. 실패는 0건이다.

- 대상: 브랜치 `refactor/move-aa-processors`, 기준 main `2fdb5b7` 위의 `4bca904f`, `b87592a1`, `d627ce9e`다.
- 환경: 로컬 Go는 `go1.26.12 darwin/arm64`다. lint만 `GOTOOLCHAIN=go1.26.8`로 돌렸다.
- Go 캐시를 쓰려고 go, make, git 명령은 샌드박스 밖에서 실행했다. 네트워크는 쓰지 않았다.
- 변이 5개를 넣고 되돌렸다. 5개 모두 테스트가 잡았다. 해석은 `review-d14.md` 6장에 있다.

---

## 2. 실행한 명령과 결과

| 명령 | 결과 | 비고 |
| --- | --- | --- |
| `go build ./...` | 통과 | 출력 없음 |
| `go vet ./...` | 통과 | 출력 없음 |
| `GOTOOLCHAIN=go1.26.8 make lint` | 통과 | `0 issues.` 첫 시도에 끝났다(잠금 대기 없음) |
| `go test -count=1 ./pkg/fetch/... ./pkg/feature/... ./pkg/features/... ./internal/features/... ./pkg/chains/... ./x/...` | 통과 | `ok` 40개 패키지, 테스트 파일 없음 17개, `FAIL` 0줄 |
| `go test -count=1 ./pkg/app -run 'TestGolden\|TestNativeBalances\|TestIndexIsDeterministic\|EntryPoints'` | 통과 | 14.5초. 아래 10개 테스트가 대상이다 |
| `make test-examples` | 통과 | 처음에는 캐시 결과였다. `GOFLAGS=-count=1`로 다시 돌려 둘 다 `ok`였다 |

`pkg/app` 명령의 대상은 `go test -list`로 확인했다.

```
TestNativeBalancesMatchChainEVM      TestNativeBalancesMatchChainStableNet
TestNativeBalancesSurviveNodeErrors  TestGoldenKeyspace
TestGoldenKeyspaceStableNet          TestIndexIsDeterministic
TestGoldenKeysHaveRegisteredOwners   TestConfiguredEntryPoints
TestConfiguredEntryPointsRejected    TestMultiChainEntryPoints
```

관련 패키지의 결과는 다음과 같다.

```
ok  github.com/0xmhha/indexer-go/pkg/fetch               7.914s
ok  github.com/0xmhha/indexer-go/pkg/features/aa         0.841s
ok  github.com/0xmhha/indexer-go/internal/features/aa    1.989s
ok  github.com/0xmhha/indexer-go/pkg/chains              3.603s
```

---

## 3. 경계 테스트

따로 `-v`로 돌려 통과를 확인했다.

| 테스트 | 패키지 | 결과 |
| --- | --- | --- |
| `TestChainIdentifierLimits` | `pkg/chains` | PASS |
| `TestOnlyProductsImportChains` | `pkg/chains` | PASS |
| `TestStorageAssemblyOnly` | `pkg/storage` | PASS |
| `TestPortsImportNoImplementation` | `pkg/core/port` | PASS |

`TestChainNeutralPackagesDoNotImportProfiles`는 위 `pkg/chains` 전체 실행에 들어 있다.

`go list -deps ./pkg/features/aa`에는 `pkg/fetch`, `pkg/app`, `pkg/storage`가 없다.

---

## 4. 순수 이동 비교

구현자의 기록을 쓰지 않고 직접 견줬다.

- 파일 여섯 개: `git show 2fdb5b7:pkg/fetch/<파일>`과 새 파일에서 첫 줄을 같은 자리표시로 바꾼 뒤 `diff`했다. 여섯 개 모두 같다.
- 도우미 두 개: 이전 `fetcher.go`와 새 `helpers.go`에서 doc comment부터 닫는 괄호까지 잘라 `cmp`했다. 둘 다 같다.
- 도우미 테스트 다섯 개: 이전 `fetcher_helpers_test.go`와 새 `helpers_test.go`를 같은 방법으로 견줬다. 같다.
- 테스트 이름: 이동 전 `pkg/fetch` 155개와 이동 후 `pkg/fetch`, `pkg/features/aa` 합계 155개의 집합이 같다.
- 골든: `git diff --stat 2fdb5b7..HEAD -- '*testdata*'`의 출력이 없다.

---

## 5. 변이

각 변이를 넣고 지정 패키지를 `-count=1`로 돌린 뒤 `git checkout -- <파일>`로 되돌렸다.

| ID | 파일 | 돌린 패키지 | 결과 |
| --- | --- | --- | --- |
| M1 | `pkg/features/aa/setcode.go:342` | `pkg/features/aa`, `internal/features/aa` | 둘 다 FAIL |
| M2 | `internal/features/aa/aa.go:126` | `internal/features/aa`, `pkg/app -run EntryPoints` | `pkg/app`만 FAIL(2개) |
| M3 | `pkg/features/aa/helpers.go:26` | `pkg/features/aa`, `internal/features/aa` | `pkg/features/aa`만 FAIL |
| M4 | `pkg/features/aa/userop.go:99` | `pkg/features/aa`, `internal/features/aa` | 둘 다 FAIL |
| M5 | `pkg/features/aa/module.go:58` | `pkg/features/aa`, `internal/features/aa` | `internal/features/aa`만 FAIL(골든) |

M2는 줄만 지우면 빌드가 깨진다. 그래서 `_ = eps`로 바꿔 다시 돌렸다. 위 결과는 두 번째 실행이다.

마지막 `git status --short`는 출력이 없었다.
