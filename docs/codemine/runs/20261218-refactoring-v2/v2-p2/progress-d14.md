# V2-P2 진행: D14 aa 프로세서 이동

## 브랜치와 커밋

브랜치는 `refactor/move-aa-processors`이고 기준은 `2fdb5b7`(#298)이다. push는 하지 않았다. 커밋은 아래 다섯 개다(리뷰 기록 커밋 포함).

- refactor: move account abstraction processors to pkg/features/aa
- docs: record the aa processor move (D14)
- docs: correct the import note for pkg/features/aa
- docs: record d14 review and validation
- test: keep pkg/features/aa below pkg/fetch (리뷰 지적 반영, 문서 정정 포함)

## 한 일

- `pkg/fetch`의 `setcode.go`, `userop.go`, `module.go`와 테스트 `setcode_test.go`, `aa_errors_test.go`, `aa_model_test.go`를 `pkg/features/aa`로 옮겼다. 패키지 절만 `package aa`로 바뀌었다.
- `buildReceiptMap`과 `getTransactionSender`는 `userop.go`만 쓰므로(`grep` 확인) `fetcher.go`에서 `helpers.go`로 옮겼다. 두 함수의 테스트와 `legacyTx`는 `helpers_test.go`와 `setcode_test.go`로 갔다.
- `internal/features/aa/aa.go`는 새 패키지를 `aaproc` 별칭으로 가져온다. 같은 이름 `aa`라서 별칭이 필요하다. 패키지 설명 주석의 "아직 pkg/fetch에 있다"를 고쳤다.
- `pkg/features/aa/doc.go`를 더했다. 기존 doc comment는 그대로다.
- `pkg/fetch`에는 aa 코드가 남지 않았다. 별칭이나 래퍼는 없다.

## 옮긴 심볼

- SetCode: `SetCodeIndexer`, `SetCodeProcessor`, `NewSetCodeProcessor`, `ProcessSetCodeTransaction`, `ProcessSetCodeTransactionAt`, `ProcessSetCodeTransactionBatch`, `ExtractSetCodeAuthorizationsFromTx`, `IsSetCodeTransaction`, `GetSetCodeAuthorizationCount`, `CalculateSetCodeIntrinsicGas`, `SetCodeTxStats`, `CalculateSetCodeTxStats`, `SetCodeGasBreakdown`, `GetSetCodeGasBreakdown`, 비공개 `setCodeTxType`, `copyBigInt`, `authorityOf`, `isZero`와 메서드.
- UserOp: `UserOpIndexer`, `UserOpProcessor`, `NewUserOpProcessor`, `SetEntryPoints`, `ProcessUserOpsFromBlock`, `ProcessUserOps`, `UserOpBundle`, 비공개 `accountDeployedInfo`와 메서드.
- 모듈: `ModuleIndexer`, `ModuleProcessor`, `NewModuleProcessor`, `ProcessModuleEventsFromBlock`, 비공개 `errMalformedModuleLog`와 메서드.
- 도우미: `buildReceiptMap`, `getTransactionSender`.

호출처는 `internal/features/aa/aa.go` 하나였다(`grep`으로 `pkg/fetch` 밖과 안 모두 확인). `pkg/fetch`의 다른 파일은 이 심볼을 쓰지 않는다.

## 순수 이동 증거

`git diff --cached -M`의 이름 변경 유사도는 여섯 파일 모두 99%다. 각 파일에서 바뀐 줄은 `package` 한 줄뿐이다.

본문 동일 검사는 이전 커밋의 파일에서 첫 줄을 뺀 것과 새 파일에서 첫 줄을 뺀 것을 `diff`로 견줬다.

| 파일 | 결과 |
| --- | --- |
| `setcode.go`, `userop.go`, `module.go` | diff 0줄 |
| `setcode_test.go`, `aa_errors_test.go`, `aa_model_test.go` | diff 0줄 |
| `buildReceiptMap`, `getTransactionSender` | 이전 `fetcher.go`의 함수 본문과 같다 |
| `TestBuildReceiptMap_*` 3개, `TestGetTransactionSender_*` 2개 | 이전 `fetcher_helpers_test.go`의 함수 본문과 같다 |

패키지 한정자(`fetch.`)를 쓰던 함수는 없었다. 옮긴 코드끼리만 서로 부르므로 한정자 치환이 필요 없었다.

## 테스트 데이터와 경계

- 골든(`internal/features/aa/testdata/handle_block.golden`, `pkg/app/testdata/**`)은 바뀌지 않았다. `-update`는 쓰지 않았다.
- `pkg/chains/testdata/chain-identifiers.txt` 등 이름 수를 고정한 파일도 바꾸지 않았다. 해당 테스트가 통과한다.
- `go list -deps ./pkg/features/aa`에 `pkg/fetch`는 없다. 가져오는 내부 패키지는 `internal/userop`, `internal/module`이다.
- `pkg/chains/coupling_test.go`의 `TestAAProcessorsDoNotImportFetch`가 `go list -deps`로 `pkg/features/aa`가 `pkg/fetch`를 직접·간접으로 가져오지 않음을 확인한다. RED로 `pkg/fetch` import를 임시로 더하자 실패했고(`pkg/features/aa imports .../pkg/fetch`), 지운 뒤 통과했다.

## 알아 둘 것

`pkg/features/aa`는 `internal/userop`, `internal/module`을 가져온다. Go의 internal 규칙은 import하는 패키지 자신의 경로만 검사하므로, 다른 모듈도 이 패키지를 import할 수 있고 내부 패키지는 간접 의존으로 따라온다(별도 모듈 `examples/receipts`가 `go list -deps`에서 내부 패키지 46개를 가지며 빌드된다). 한계는 내부 타입에서 온다. `UserOpIndexer`가 품은 `port.UserOpIndexReader`, `port.UserOpIndexWriter`의 메서드는 `*userop.UserOperation` 등 `internal/userop` 타입을 별칭 없이 쓴다. 그래서 다른 모듈은 `UserOpIndexer`를 직접 구현할 수 없다. `SetEntryPoints`의 인자 타입 `userop.EntryPointVersion`도 내부 타입이라 `nil`만 넘길 수 있고, 그러면 EntryPoint를 하나도 색인하지 않는다. `internal/module`은 구현에만 쓰고 공개 시그니처에는 나오지 않는다. 이 한계는 `pkg/core/port`에서 온 것이고 이동 때문에 생기지 않았다. `docs/EXTENDING.md`에 이 한계를 적었다. 설계가 이 점을 다루지 않아 그대로 진행했다. `pkg/features/records`도 의존 트리에 `internal/userop`이 있어서(`go list -deps`) 선례와 어긋나지 않는다.

## 검증

- `go build ./...`, `go vet ./...`: 통과.
- `GOTOOLCHAIN=go1.26.8 make lint`: 0 issues.
- `go test -count=1 ./pkg/fetch/... ./pkg/feature/... ./pkg/features/... ./internal/features/... ./pkg/chains/... ./x/...`: 모두 ok.
- `go test -count=1 ./pkg/app -run 'TestGolden|TestNativeBalances|TestSchemaSnapshot|TestMethodsStayServed|EntryPoints|TestIndexIsDeterministic'`: ok.
- `make test-examples`: ok.
