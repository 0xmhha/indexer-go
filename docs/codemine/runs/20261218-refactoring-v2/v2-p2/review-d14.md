# V2-P2 D14 리뷰: aa 프로세서 이동

## 1. 결론

머지할 수 있다. 막는 결함은 없다.

- 대상은 브랜치 `refactor/move-aa-processors`의 커밋 셋이다. `4bca904f`(이동), `b87592a1`(문서), `d627ce9e`(문서 정정)이다. 기준 main은 `2fdb5b7`(#298)이다.
- 옮긴 함수, 메서드, 타입, 테스트는 `package` 절 하나를 빼고 바이트 단위로 같다(2장). 구현자의 기록을 쓰지 않고 `git show 2fdb5b7:pkg/fetch/...`와 직접 견줬다.
- `pkg/fetch`에 aa 코드, 별칭, 래퍼가 남지 않았다. 테스트 이름 155개는 이동 전후 집합이 같다(3장, 5장).
- `pkg/features/aa`는 `pkg/fetch`, `pkg/app`, 저장소 구현을 가져오지 않는다(4장).
- 골든은 diff가 0줄이다. 변이 5개를 모두 테스트가 잡았다(6장).
- 낮은 심각도의 지적이 둘 있고, 사소한 지적이 둘, 정보성 지적이 넷 있다. 머지 전후 어느 때 고쳐도 된다.

| ID | 심각도 | 판정 | 내용 |
| --- | --- | --- | --- |
| F1 | 낮음 | 수정 권장 | 설계가 요구한 AST 경계 게이트가 없다. `pkg/features/aa`가 `pkg/fetch`를 가져와도 막는 테스트가 없다 |
| F2 | 낮음 | 수정 권장 | `EXTENDING.md`의 내부 타입 설명이 덜 정확하다. `UserOpIndexer`도 `port`를 거쳐 `internal/userop` 타입을 드러낸다 |
| F3 | 사소 | 수정 권장 | `CLAUDE.md:20`의 설명 열이 한 칸 어긋났다 |
| F4 | 사소 | 수정 권장 | `progress-d14.md:5`가 "커밋은 둘"이라고 적는다. 브랜치 커밋은 셋이다 |
| F5 | 정보 | 결정 대기 | 밖에서 쓰지 않는데 공개된 식별자가 있다. 순수 이동이라 그대로 두었다 |
| F6 | 정보 | 기록 문서 | `docs/analysis`의 과거 기록 두 곳이 옛 위치를 가리킨다 |
| F7 | 정보 | 공백 아님 | 옮긴 테스트가 `pkg/fetch`의 goleak `TestMain` 밖으로 나갔다. 프로세서는 고루틴을 만들지 않는다 |
| F8 | 정보 | 기존 공백 | 모듈 프로세서의 실패 receipt 건너뛰기는 단위 테스트가 없고 골든만 잡는다 |

---

## 2. 순수 이동

판정: OK. 옮긴 코드는 `package` 절 말고 바뀐 바이트가 없다.

### 파일 단위 비교

각 파일에서 첫 줄의 `package fetch`와 `package aa`를 같은 자리표시로 바꾼 뒤 `diff`로 견줬다. 둘째 줄부터의 `shasum`도 따로 견줬다.

| 파일 | 줄 수 | 결과 |
| --- | --- | --- |
| `setcode.go` | 501 | 같다(`a8303bce2cc5`) |
| `userop.go` | 395 | 같다(`e43debd4c6ec`) |
| `module.go` | 222 | 같다(`258bb8a31150`) |
| `setcode_test.go` | 174 | 같다(`fd6b11c79e82`) |
| `aa_errors_test.go` | 136 | 같다(`40eb4c930434`) |
| `aa_model_test.go` | 161 | 같다(`c97afde257b0`) |

파일이 통째로 같으므로 import 블록도 같다. `fetch.` 한정자를 쓰던 곳은 원래 없었다.

### 도우미 두 개

`buildReceiptMap`(11줄)과 `getTransactionSender`(7줄)는 doc comment부터 닫는 괄호까지 잘라 `cmp`로 견줬다. 둘 다 같다. 이전 `pkg/fetch/fetcher_helpers_test.go`의 `TestBuildReceiptMap_*` 3개와 `TestGetTransactionSender_*` 2개도 `helpers_test.go`와 같다. 차이는 내가 잘라 낸 범위 끝의 빈 줄 하나뿐이다.

### 동작에 영향이 있는 다른 것

- 옮긴 파일에 `init()`이 없다. 이동 전에도 없었다.
- 패키지 수준 변수는 `errMalformedModuleLog`(`module.go:111`)와 `var _ = hex.EncodeToString`(`userop.go:395`) 둘이다. 둘 다 이전 파일에 그대로 있었다.
- 등록 경로는 `internal/features/aa/aa.go`다. 바뀐 24줄은 import 한 줄, 패키지 주석 두 줄, `fetch.`를 `aaproc.`로 바꾼 줄이다. 등록 순서, 조건, 호출 인자는 같다.
- `pkg/fetch/fetcher.go`는 도우미 두 개와 `model` import만 잃었다. `fetcher_helpers_test.go`는 옮긴 테스트와 쓰지 않게 된 import만 잃었다.

---

## 3. 완전성

판정: OK. 코드에는 옛 위치가 남지 않았다. 과거 기록 문서는 F6에 적었다.

- 옮긴 식별자 20개를 `git grep -nwE`로 찾았다. `pkg/features/aa` 밖에서 걸리는 코드는 `internal/features/aa/aa.go`의 `aaproc.` 호출뿐이다.
- `fetch\.(식별자)` 꼴은 코드에 0건이다. 문서에서는 `docs/codemine` 기록과 `docs/analysis/graph/analysis.txt:122`만 걸린다.
- `pkg/fetch/(setcode|userop|module|aa_)` 경로를 가리키는 곳은 `docs/analysis/refactoring-plan.md:190`의 과거 감사 표 하나다.
- Go 주석에서 `pkg/fetch`와 aa를 함께 말하는 곳은 `pkg/features/aa/doc.go:9`("does not import pkg/fetch")뿐이다.
- `docs/ARCHITECTURE.md`는 `pkg/feature`, `pkg/features`를 묶어 적어서 고칠 곳이 없다.

---

## 4. 경계

판정: OK. 의존 방향이 맞다. 다만 이를 지키는 테스트가 없다(F1).

### 의존 목록

`go list -deps ./pkg/features/aa`에 나오는 이 모듈의 패키지는 다음과 같다. 테스트 의존(`-test`)도 같다.

```
internal/module  internal/userop  pkg/core/model  pkg/core/gethconv
pkg/core/port    execwire         pkg/features/aa
```

`pkg/fetch`, `pkg/app`, `pkg/storage`가 없다. 이 패키지를 가져오는 곳은 `internal/features/aa` 하나다.

### 경계 테스트

| 테스트 | 결과 | 이 패키지를 덮는가 |
| --- | --- | --- |
| `TestChainNeutralPackagesDoNotImportProfiles` | 통과 | 덮는다. `chainNeutral`에 `features`가 있다 |
| `TestOnlyProductsImportChains` | 통과 | 덮는다. `pkg` 전체를 걷는다 |
| `TestChainIdentifierLimits` | 통과 | 덮는다. 체인 이름 수 파일을 바꾸지 않았다 |
| `TestStorageAssemblyOnly` | 통과 | 덮는다. 저장소 조립 타입을 이름으로 쓰지 않는다 |
| `TestPortsImportNoImplementation` | 통과 | 해당 없음. `port` 쪽 규칙이다 |

### F1: 설계가 요구한 게이트가 없다

`design-e4.md:365`는 증명 방법으로 "새 패키지가 `pkg/fetch`를 거꾸로 가져오지 않는지 AST 경계 게이트(`coupling_test.go`)로 확인한다"를 적었다. 구현은 게이트를 더하지 않고 `go list`로 한 번 확인했다(`progress-d14.md:47`).

지금 `coupling_test.go`는 체인 프로파일 import만 막는다. `pkg/features/aa`가 `pkg/fetch`를 가져와도 import 순환이 생기지 않는다. `pkg/fetch`가 `pkg/features/aa`를 가져오지 않기 때문이다. 그래서 컴파일러도 이 회귀를 막지 않는다. 지금 이를 말해 주는 것은 `doc.go:9`의 문장뿐이다.

권고: 후속 PR에서 `pkg/features/aa`(가능하면 `pkg/features/...` 전체)가 `pkg/fetch`, `pkg/app`, `pkg/storage`를 가져오지 않는다는 AST 테스트를 더한다. 이 리뷰에서는 코드를 바꾸지 않았다.

### 별칭 `aaproc`

명확하다. 두 패키지 이름이 모두 `aa`라서 별칭이 필요하다. 저장소는 이미 "이름+역할" 꼴의 별칭을 쓴다. `tokenmeta`(`internal/token`), `fdmeta`, `statusapi`, `featuretoken`, `modulepkg`가 그 예다. `aaproc`도 같은 꼴이다. 별칭을 강제하는 lint 설정(`importas`)은 저장소에 없다.

---

## 5. 공개 API

판정: 이동 자체는 OK. 공개 표면과 문서에 지적이 있다(F2, F5).

### 공개 식별자 목록

`go doc -all ./pkg/features/aa` 기준 25개다.

- 타입: `SetCodeIndexer`, `SetCodeProcessor`, `SetCodeTxStats`, `SetCodeGasBreakdown`, `UserOpIndexer`, `UserOpProcessor`, `UserOpBundle`, `ModuleIndexer`, `ModuleProcessor`
- 함수: `NewSetCodeProcessor`, `NewUserOpProcessor`, `NewModuleProcessor`, `IsSetCodeTransaction`, `ExtractSetCodeAuthorizationsFromTx`, `GetSetCodeAuthorizationCount`, `CalculateSetCodeIntrinsicGas`, `CalculateSetCodeTxStats`, `GetSetCodeGasBreakdown`
- 메서드: `ProcessSetCodeTransaction`, `ProcessSetCodeTransactionAt`, `ProcessSetCodeTransactionBatch`, `SetEntryPoints`, `ProcessUserOps`, `ProcessUserOpsFromBlock`, `ProcessModuleEventsFromBlock`

### F5: 밖에서 쓰지 않는데 공개된 것

아래는 `pkg/features/aa` 밖의 프로덕션 코드가 쓰지 않는다. 테스트만 쓰거나 아무도 쓰지 않는다. `pkg/fetch`에서 공개였기 때문에 공개로 남았다. 순수 이동 결정(D14)에 따라 보고만 한다.

| 식별자 | 위치 | 쓰는 곳 | 비고 |
| --- | --- | --- | --- |
| `ProcessSetCodeTransactionBatch` | `setcode.go:268` | 테스트만 | 저장 오류를 경고로 남기고 항상 nil을 돌려준다. 공개 확장 API로는 위험하다 |
| `ProcessSetCodeTransaction` | `setcode.go:43` | 테스트만 | `ProcessSetCodeTransactionAt`과 겹친다 |
| `ProcessUserOpsFromBlock` | `userop.go:54` | 테스트만 | 기능 경로는 `ProcessUserOps`를 쓴다 |
| `ExtractSetCodeAuthorizationsFromTx` | `setcode.go:293` | 테스트만 | 주석은 "API 응답용"이라 하지만 API가 쓰지 않는다 |
| `CalculateSetCodeIntrinsicGas`, `GetSetCodeGasBreakdown`, `SetCodeGasBreakdown` | `setcode.go:356`, `:449`, `:459` | 테스트만 | |
| `CalculateSetCodeTxStats`, `SetCodeTxStats` | `setcode.go:406`, `:416` | 테스트만 | `SetCodeTxStats`는 이름으로 쓰는 곳이 없다 |
| `GetSetCodeAuthorizationCount` | `setcode.go:347` | 테스트만 | |

`var _ = hex.EncodeToString`(`userop.go:395`)는 쓰지 않는 import를 붙잡는 잔재다. 공개 패키지에 남을 이유가 없다. 이것도 이동 전부터 있었다.

### F2: 내부 타입 설명

`EXTENDING.md:147`과 `progress-d14.md:51`은 다음을 주장한다. "공개 시그니처 중 내부 타입을 쓰는 것은 `(*UserOpProcessor).SetEntryPoints`의 `userop.EntryPointVersion`뿐이다."

이 패키지가 직접 선언한 시그니처만 보면 맞다. `go doc -all`에서 `userop.`이 나오는 시그니처는 `userop.go:46` 하나다. `internal/module` 타입은 공개 시그니처에 없다.

그러나 실제 한계는 더 넓다.

- `UserOpIndexer`(`userop.go:20`)는 `port.UserOpIndexWriter`와 `port.UserOpIndexReader`를 품는다.
- 이 두 인터페이스의 메서드는 `*userop.UserOperation`, `*userop.BundlerStats`, `*userop.SmartAccount` 등을 받고 돌려준다(`pkg/core/port/userop.go:15-98`).
- `port`는 이 타입에 별칭을 두지 않는다. 그래서 다른 모듈은 `UserOpIndexer`를 직접 구현할 수 없다. 메서드 선언에 그 타입 이름을 써야 하기 때문이다.
- `SetEntryPoints`도 다른 모듈은 `nil`로만 부를 수 있다. 맵 리터럴을 만들려면 타입 이름이 필요하다. `nil`을 넘기면 EntryPoint를 하나도 색인하지 않는다.
- 문서는 `internal/userop`만 가져온다고 적었다. 실제로는 `internal/module`도 가져온다(구현에서만 쓴다).

이 한계는 `port`에서 온 것이고 이번 이동이 만든 것이 아니다. 다만 문서가 "실제 한계는 하나다"라고 쓰면 확장 개발자가 잘못 읽을 수 있다. 권고: `EXTENDING.md`에 "다른 모듈은 `UserOpIndexer`를 구현할 수 없고 엔진 저장소만 넘길 수 있다"를 더한다.

### `doc.go`

내용이 맞다. 처리기 셋, 각자 선언한 저장 인터페이스, 연결하는 기능 패키지, `pkg/fetch`를 가져오지 않는다는 점을 적었다. 세 인터페이스가 "small"이라는 표현은 `UserOpIndexer`(`port` 두 개를 품는다)에는 조금 어색하다. 고칠 필요는 없다.

---

## 6. 테스트와 변이

판정: OK. 테스트가 줄지 않았고 변이를 모두 잡았다.

### 테스트 집합

- 이동 전 `pkg/fetch`의 `func Test*`는 155개다. 이동 후 `pkg/fetch`와 `pkg/features/aa`를 합치면 155개다. 이름 집합이 같다.
- `pkg/features/aa`의 테스트는 26개다. 모두 패키지 안(`package aa`)에 있어서 비공개 도우미를 계속 부를 수 있다.
- `pkg/fetch`의 다른 테스트가 옮긴 코드나 `legacyTx`를 쓰지 않는다. `go vet ./...`가 테스트까지 컴파일해 통과했다.
- 골든 `internal/features/aa/testdata/handle_block.golden`과 `pkg/app/testdata/**`는 `git diff 2fdb5b7..HEAD`에 나오지 않는다.

### F7: goleak

`pkg/fetch`에는 `goleak.VerifyTestMain`이 있다(`goleak_test.go:11`). 옮긴 테스트는 이제 그 밖에서 돈다. 옮긴 코드에는 `go` 문이 없다. 그래서 잃은 검사는 없다.

### 변이

각 변이를 넣고 테스트를 돌린 뒤 `git checkout`으로 되돌렸다. 마지막 `git status`는 깨끗했다.

| ID | 변이 | 잡은 테스트 |
| --- | --- | --- |
| M1 | `IsSetCodeTransaction`의 `==`를 `!=`로 (`setcode.go:342`) | `pkg/features/aa` 3개, `TestHandleBlockGolden` |
| M2 | `aa.go:126`의 `p.SetEntryPoints(eps)`를 `_ = eps`로 | `TestConfiguredEntryPoints`, `TestMultiChainEntryPoints` |
| M3 | `getTransactionSender`가 0 주소를 돌려주게 (`helpers.go:26`) | `TestGetTransactionSender_Valid`, `TestProcessUserOpsFromBlockUsesModelHashAndSender` |
| M4 | `ProcessUserOps`의 `bundler := t.Sender`를 0 주소로 (`userop.go:99`) | `TestProcessUserOpsFromBlockUsesModelHashAndSender`, `TestHandleBlockGolden` |
| M5 | 모듈 프로세서의 실패 receipt 검사 제거 (`module.go:58`) | `TestHandleBlockGolden`만 |

M2는 처음에 줄을 지우기만 했더니 `eps`가 쓰이지 않아 빌드가 깨졌다. 빌드 실패는 의미 있는 검출이 아니어서 `_ = eps`로 다시 돌렸다. `internal/features/aa` 단위 테스트는 이 변이를 잡지 못한다. `pkg/app`의 EntryPoints 테스트가 잡는다.

M3은 기능 경로가 잡지 못한다. 기능은 `aa.go:131`에서 `t.Tx.From`을 직접 넣고, `getTransactionSender`는 `ProcessUserOpsFromBlock`만 쓴다. 이 함수는 F5의 "테스트만 쓰는" 경로다.

### F8: M5

모듈 프로세서가 실패한 receipt를 건너뛰는 동작은 `pkg/features/aa` 단위 테스트가 없다. 골든만 잡는다. 이동 전에도 같았다. 이번 PR 범위 밖이다.

---

## 7. 문서

- F3: `CLAUDE.md:20`의 `pkg/features/aa/` 줄은 설명이 32열에서 시작한다. 주변 줄은 33열이다. 공백 하나를 더하면 된다.
- F4: `progress-d14.md:5`는 "커밋은 둘이다"라고 적는다. 정정 커밋 `d627ce9e`가 뒤에 붙어 셋이 됐다.
- F6: 두 곳이 옛 위치를 가리킨다. 둘 다 과거 기록이라 고치지 않아도 된다.
  - `docs/analysis/feature-registry-design.md:170`은 "처리기 본체는 아직 `pkg/fetch`에 있고"라고 적는다. 문서 머리에 "작성·검토 시점의 기록"이라는 안내가 있다.
  - `docs/analysis/graph/analysis.txt:122`는 `pkg/fetch.UserOpIndexer`를 적는다. 10/21에 만든 그래프 스냅숏이다. 이미 지운 `pkg/adapters`, `pkg/watchlist`도 들어 있다.
- `design-e4.md`의 D14 상태 줄과 README 보드 줄은 구현 결과와 맞다.
