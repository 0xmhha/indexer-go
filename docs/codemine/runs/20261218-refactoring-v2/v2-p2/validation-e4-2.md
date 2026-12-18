# V2-P2-e4 E4-2, E4-3 검증

## 1. 결론

지정한 검증 명령이 모두 통과했다. 실패는 0건이다.

- 대상: 브랜치 `refactor/aa-processors-read-model`, 기준 main `e2d565e` 위의 `2b8832a`, `5cfb22c`, `02afbc1`이다.
- 환경: 로컬 Go는 `go1.26.12 darwin/arm64`다. lint만 `GOTOOLCHAIN=go1.26.8`로 돌렸다.
- Go 캐시를 쓰려고 go, make, git 명령은 샌드박스 밖에서 실행했다. 네트워크는 쓰지 않았다.
- 변이 7개를 넣고 되돌렸다. 7개 모두 테스트가 잡았다. 해석은 `review-e4-2.md` 5장에 있다.

---

## 2. 실행한 명령과 결과

| 명령 | 결과 | 비고 |
| --- | --- | --- |
| `go build ./...` | EXIT=0 | - |
| `go vet ./...` | EXIT=0 | 출력 없음 |
| `GOTOOLCHAIN=go1.26.8 make lint` | EXIT=0 | `0 issues.` 첫 시도에 끝났다(잠금 대기 없음) |
| `go test -count=1 ./pkg/fetch/ ./internal/features/... ./pkg/feature/... ./pkg/chains/... ./x/...` | EXIT=0 | `ok` 38개 패키지, 테스트 파일 없음 16개, `FAIL` 0줄 |
| `go test -count=1 ./pkg/app -run 'TestGolden\|TestNativeBalances\|TestSchemaSnapshot\|TestMethodsStayServed\|EntryPoints\|TestIndexIsDeterministic'` | EXIT=0 | 21.4초. 아래 12개 테스트가 대상이다 |
| `go test -count=5 -run 'TestHandleBlockGolden\|TestTransactions\|TestSetCode\|TestProcessUserOpsFromBlock' ./internal/features/aa ./pkg/feature ./pkg/fetch` | EXIT=0 | 새 테스트와 골든을 다섯 번씩 돌렸다 |

`pkg/app` 명령이 고른 테스트는 `go test -list`로 확인했다.

```
TestSchemaSnapshot
TestMethodsStayServed
TestNativeBalancesMatchChainEVM
TestNativeBalancesMatchChainStableNet
TestNativeBalancesSurviveNodeErrors
TestGoldenKeyspace
TestGoldenKeyspaceStableNet
TestIndexIsDeterministic
TestGoldenKeysHaveRegisteredOwners
TestConfiguredEntryPoints
TestConfiguredEntryPointsRejected
TestMultiChainEntryPoints
```

돌리지 않은 것은 다음과 같다.

- `make test-postgres`: 저장 코드가 바뀌지 않았다. aa 골든은 Pebble만 본다.
- race count200: 새 동시성 코드가 없다.
- `make test-examples`: 진행 기록에는 통과로 적혀 있다. 이번 검증에서는 다시 돌리지 않았다.

---

## 3. 골든

| 파일 | `git diff origin/main...HEAD` |
| --- | --- |
| `internal/features/aa/testdata/handle_block.golden` | 0줄 |
| `pkg/app/testdata/**` | 0줄 |

`-update`는 쓰지 않았다. 모델만 쓰는 변형 `TestHandleBlockGoldenModelOnly`도 같은 골든 파일과 일치한다.

---

## 4. 변이

변이마다 다음 두 명령을 돌렸다. 그 뒤 `git checkout -- <파일>`로 되돌렸고 `git status --porcelain`이 비었다.

```
go test -count=1 ./internal/features/aa ./pkg/fetch ./pkg/feature
go test -count=1 ./pkg/app -run '^TestGoldenKeyspace$'
```

| ID | 변이 | aa | fetch | feature | `TestGoldenKeyspace` |
| --- | --- | --- | --- | --- | --- |
| M1 | `setcode.go:71` 인가를 첫 개만 남긴다 | FAIL(골든 둘) | ok | ok | ok |
| M2 | `aa.go:133` UserOperation 블록 해시를 `ParentHash`로 | FAIL(골든 둘) | ok | ok | FAIL |
| M3 | `gethconv.go:197` `AuthList` 논스 +1 | FAIL(골든 둘, `TestGethViewDiffersFromModel`) | ok | ok | FAIL |
| M4 | `feature.go:222` 쌍에 뷰 조건을 되살린다 | FAIL(`TestHandleBlockGoldenModelOnly`) | ok | FAIL(`TestTransactionsWithoutGethView`) | ok |
| M5 | `copyBigInt`가 원본을 돌려준다 | ok | FAIL(`TestSetCodeRecordCopiesBigInts`) | ok | ok |
| M6 | `module.go:55` 실패 영수증도 처리한다 | FAIL(골든 둘) | ok | ok | ok |
| M7 | `getTransactionSender`가 0 주소를 돌려준다 | ok | FAIL(`TestGetTransactionSender_Valid`, `TestProcessUserOpsFromBlockUsesModelHashAndSender`) | ok | ok |

M4는 처음 넣을 때 같은 문자열이 세 곳에 있어 빌드가 깨졌다. 줄을 `pairTransactions` 안의 222줄로 좁혀 다시 돌렸다. 위 표는 다시 돌린 결과다.

---

## 5. 위생

- `git diff origin/main...HEAD`의 추가 줄에서 `[A-Z]{2,}[0-9]*-[0-9]+`에 걸린 것은 `EIP-7702`와 진행 기록의 작업 식별자뿐이다. Go 코드에는 내부 식별자와 로컬 경로가 없다.
- 검증용 임시 스크립트는 세션 scratchpad에 두었고 끝난 뒤 지웠다. 작업 트리에 남긴 파일은 이 문서와 `review-e4-2.md`뿐이다.
