# V2-P2-h2 리뷰 (비잔티움 이전 영수증, 결정 D9 축소판)

## 1. 결론

판정은 **머지 가능**이다. 차단 결함은 없다.

- 지원 대상 체인(StableNet, Arc, WEMIX, go-wbft, 비잔티움 이후 일반 EVM)이 만드는 영수증 가운데 새로 거부되는 것은 없다.
- 바이너리 상태 필드 규칙은 go-ethereum `setStatus`와 같아졌다.
- 멈춤 경로는 맞다. 실패 높이 아래 블록은 모두 커밋되고 그 위는 커밋되지 않는다.
- 중간 1건이 있다. Status를 쓰지 않는 경로(declared 모드의 era1 읽기 등)도 함께 멈춘다(6장). 대상 체인에는 영향이 없어 머지를 막지 않는다.
- 낮음 9건과 문서 1건은 10장 표에 모았다.

---

## 2. 범위와 확인 방법

기준 main은 `2858a5b`이고 대상 커밋은 `f3afb0f..8f50495`다. 구현자의 진행 기록은 믿지 않고 코드를 다시 읽었다.

- 비교 기준: go-ethereum v1.16.5 `core/types/receipt.go:226-238`(`setStatus`), `internal/ethapi/api.go:1514-1519`(`root`와 `status` 중 하나만 씀).
- 포크 확인: go-stablenet `core/types/receipt.go:233-245`, go-wbft `core/types/receipt.go:225-237`, go-wemix `core/types/receipt.go:235-247`의 `setStatus`가 geth와 같다. 세 포크의 `internal/ethapi/api.go`도 `root`와 `status` 중 하나만 쓴다.
- 비잔티움 활성화: go-stablenet `params/config.go:50,161`, go-wbft `params/config.go:54,148`, go-wemix `params/config.go:153,184`(1111 메인넷, 테스트넷)가 모두 0이다.
- RED 확인은 8장에 적었다.

---

## 3. 바이너리 상태 필드 디코딩

`defaultBinaryReceiptDecoder`(`pkg/chains/evm/hooks.go:192-216`)의 분기를 입력별로 비교했다. 블록 단위 경로 `DeriveReceipts`(`pkg/chains/evm/binary.go:151-217`)는 같은 훅을 호출한다(`binary.go:179`).

| 상태 필드 | 이전 | 이후 | geth `setStatus` | 판정 |
|---|---|---|---|---|
| 빈 값 | Status 0 | Status 0 (`hooks.go:205-206`) | 실패 | OK |
| 1바이트 `0x01` | Status 1 | Status 1 (`hooks.go:207-208`) | 성공 | OK |
| 1바이트 `0x00` | Status 0 | 일반 오류 (`hooks.go:209-210`) | 오류 | OK |
| 1바이트 그 밖의 값 | Status 0 | 일반 오류 | 오류 | OK |
| 32바이트 루트 | Status 0 | `ErrPreByzantiumReceipt` (`hooks.go:203-204`) | `PostState` | OK |
| 2~31, 33바이트 이상 | Status 0 | 일반 오류 | 오류 | OK |

### 3.1 지원 체인이 만드는 인코딩

geth 계열 포크는 `statusEncoding`으로 빈 값이나 `0x01`만 쓴다. 비잔티움이 0이라 32바이트 루트도 나오지 않는다. 그러니 1바이트 `0x00`이 새로 거부되어도 지원 체인에는 영향이 없다.

Arc는 reth 계열이다. RLP에서 0을 정규 인코딩하면 빈 문자열(`0x80`)이 된다. 영수증 루트가 클라이언트 사이에서 같아야 하므로 `0x00` 한 바이트는 나오지 않는다고 판단한다. alloy 소스는 이 호스트에 없어 직접 확인하지 못했다(사실 기반 의견).

### 3.2 타입 영수증 (EIP-2718)

`binary.go:172-178`이 타입 바이트를 떼고 같은 디코더를 부른다. 이상한 상태 값은 `evm: block N receipt i: receipt status field is ...`로 거부된다. 블록과 인덱스가 붙어 원인을 찾을 수 있다. 판정 OK.

타입 영수증에 32바이트 루트가 오면 `ErrPreByzantiumReceipt`가 된다. 타입 영수증은 비잔티움 뒤에 생겼으므로 이 분류 이름은 맞지 않는다. geth는 이 경우를 `PostState`로 받는다. 지원 체인에서는 나오지 않는다. 판정 OK(낮음 L1).

### 3.3 오류 문구

1바이트 `0x00`이면 문구가 `receipt status field is 1 bytes, want 0, 1 or 32`가 된다(`hooks.go:210`). 1이 허용 목록에 있어 모순처럼 읽힌다. 값을 함께 찍으면 분명해진다. 낮음 L2.

---

## 4. JSON 영수증

`defaultReceiptDecoder`(`pkg/chains/evm/hooks.go:169-187`)는 geth `UnmarshalJSON` 뒤에 `status` 키만 한 번 더 읽는다. geth의 `gen_receipt_json.go`는 `root`와 `status`를 둘 다 선택 필드로 받는다.

| 입력 | 이전 | 이후 | 확인 | 판정 |
|---|---|---|---|---|
| `status` + `root: "0x"` | Status 그대로 | 통과 | 테스트 `TestJSONReceiptWithEmptyRootAndStatus` | OK |
| `status` + `root: null` | Status 그대로 | 통과 | 코드 읽기만 (`hooks.go:180`) | OK |
| `status` 없음 + 32바이트 `root` | Status 0 | 센티널 | 테스트 `TestPreByzantiumJSONReceiptFails` | OK |
| `status` 없음 + `root: null` 또는 `"0x"` | Status 0 | 일반 오류 `receipt has neither status nor root` | 코드 읽기만 (`hooks.go:184`) | OK |
| 둘 다 없음 | Status 0 | 일반 오류 | 코드 읽기만 | OK |

geth 계열과 reth는 비잔티움 이후 영수증에 항상 `status`를 쓴다. 따라서 일반 오류가 되는 입력은 지원 노드에서 나오지 않는다.

### 4.1 남은 차이

- `status`가 없고 `root`가 32바이트가 아닌 값(예: `"0x01"`)이면 센티널로 분류된다(`hooks.go:181`). 바이너리 경로는 정확히 32바이트만 센티널로 본다. 기준이 다르다. 낮음 L3.
- JSON `status: "0x2"`는 여전히 받아들인다. 바이너리 경로는 같은 값을 거부한다. 기존 동작이고 D9 범위 밖이다. 범위 밖.

### 4.2 두 번째 파싱 비용

`hooks.go:174-179`의 `json.Unmarshal`은 영수증마다 객체 전체를 한 번 더 훑는다. 로그가 큰 영수증일수록 비용이 늘어난다. 측정하지 않았다(추가 성능 측정은 HOLD다).

`r.Status == 1`이면 `status`가 있었다는 뜻이므로 두 번째 파싱을 건너뛸 수 있다. 대부분의 영수증이 성공이라 비용 대부분이 사라진다. 낮음 L4.

---

## 5. era1 경로와 `ErrInconsistentReceipts`

`internal/source/era/source.go:108-110`은 센티널이면 `ErrInconsistentReceipts`로 감싸지 않는다. 영수증 개수는 맞고 모델이 루트를 담지 못하는 것이므로 분류가 맞다.

`ErrInconsistentReceipts`로 분기하는 프로덕션 코드는 없다. 정의는 `pkg/source/source.go:24`, 별칭은 `pkg/source/rpc/rpc.go:26`이다. 생성처는 `rpc.go:242,246,282`와 `era/source.go:112`다. `errors.Is`로 검사하는 곳은 테스트 `pkg/source/rpc/rpc_test.go:184`뿐이다. 판정 OK.

오류 문구에 블록 번호가 두 번 나온다(`era: block N: evm: block N receipt i: ...`). 읽는 데 문제는 없다. 판정 OK.

다른 `DeriveReceipts` 호출처도 센티널을 보존한다.

- `internal/source/nodefeed/source.go:188-192`는 오류를 그대로 반환한다.
- `pkg/chainfeed/evmdata/data.go:354-357`도 그대로 반환한다.
- RPC 경로는 `pkg/source/rpc/rpc.go:207-209,231-234`에서 `%w`로 감싼다.

---

## 6. Status를 쓰지 않는 경로도 멈춘다 (중간 M1)

거부를 프로필의 `DeriveReceipts`에서 하므로 영수증 Status를 쓰지 않는 소비자도 같은 오류로 멈춘다.

### 6.1 declared 모드와 era1

- `internal/source/era/logs.go:59-79`(`BlockWithReceipts`)와 `:110-120`(`Headers`)는 `src.BlockWithReceipts`를 부른다. `Headers`는 헤더만 필요하지만 영수증 디코딩에서 실패한다.
- declared 모드는 영수증을 저장하지 않는다(`pkg/fetch/index_block.go:79`).
- `records` 기능은 Status를 읽지 않는다(`pkg/features/records`, `pkg/declared`에서 `Status` 검색 결과 없음).
- 그러니 이전에는 비잔티움 이전 era1 블록에서도 헤더와 기록이 맞게 나왔다. 이제는 그 높이에서 멈춘다.
- 같은 declared 모드라도 RPC 경로는 `eth_getLogs`만 읽어 계속 동작한다(`pkg/source/rpc/logs.go:94`). 소스에 따라 결과가 갈린다.
- finalized 범위 읽기(`pkg/fetch/sparse.go:60`)도 `ChainedLogs`를 거쳐 같은 era 경로를 탄다(`pkg/app/declared.go:89`).

### 6.2 실행 공급자

`pkg/chainfeed/evmstate/supplier.go:83`과 `pkg/chainfeed/evmblob/supplier.go:111`은 영수증을 버리지만 `evmdata.Decode`가 먼저 실패한다. 블롭은 Cancun 전용이고 실행 경로는 HOLD라 지금 영향은 없다.

### 6.3 판단

- 영향은 비잔티움 이전 블록이 있는 체인에만 있다. 대상 체인은 모두 제네시스부터 비잔티움이다.
- era1 메인넷은 이 저장소에서 검증된 적이 없다(`docs/analysis/work-log-2026-10.md`의 R05, R06 보류).
- D9의 근거는 "틀린 Status를 저장하지 않는다"다. Status를 저장하지 않는 경로에는 이 근거가 맞지 않는다.
- 판정: 수정 필요, 머지 비차단. 최소 조치는 센티널 주석(`pkg/chains/profile.go:17-20`)과 D9 기록에 "declared 모드와 Status를 쓰지 않는 경로도 멈춘다"를 적는 것이다. 허용할지는 사용자 판단이다.

---

## 7. fetch 동작

### 7.1 재시도 대신 멈춤, 아래 블록 커밋

- `pkg/fetch/scheduler.go:184-189`는 센티널이면 재시도 없이 결과를 반환한다. 같은 읽기는 같은 결과를 주므로 맞다.
- `scheduler.go:117-122`는 오류를 높이 순서로 처리한다. 실패 높이 아래 블록은 모두 `indexBlock`을 지난 뒤에 오류를 반환한다.
- 테스트 `TestPreByzantiumReceiptIsNotRetried`(`pkg/fetch/prebyzantium_test.go:34-44`)가 읽기 1회와 `requireIndexed(0, 2)`를 확인한다. `requireIndexed`는 최신 높이가 2인지도 본다(`pkg/fetch/index_harness_test.go:83-85`).
- acquisition 경로는 오류 결과가 아래 블록 뒤에 처리 대기열로 들어간다(`pkg/fetch/acquisition.go:184-186`). 처리 루프는 그 결과에서 반환한다(`acquisition.go:207-210`). 판정 OK.
- 다만 acquisition 테스트(`prebyzantium_test.go:47-72`)는 `Run`이 센티널을 반환하는지만 본다. 아래 블록 커밋은 확인하지 않는다. 낮음 L5.

### 7.2 오류를 몇 번 알리는가

- `fetchJob`은 센티널을 로그하지 않는다(`scheduler.go:185-186`).
- `Run`(`pkg/fetch/fetcher.go:398-401`)과 `runAcquired`(`acquisition.go:310-313`)가 Error 로그를 한 번 남기고 반환한다.
- 메시지에 높이가 있다. 예: `failed to fetch block N: source: receipts of block N: evm: receipt i: chains: pre-Byzantium receipt ...: root 0x...`.
- 상위가 같은 오류를 다시 로그한다. 단일 체인은 `pkg/app/start.go:106`, 멀티체인은 `internal/multichain/instance.go:374-376`이다. 프로세스가 멈출 때 두 번 남는다.
- `ErrReorgTooDeep`(`fetcher.go:385-388`)도 같은 방식이다. 기존 관례를 따른 것이라 판정 OK.
- 같은 로그 문구가 `fetcher.go:399`와 `acquisition.go:311`에 두 번 있다. 상수 후보다. 낮음 L6.

### 7.3 App 분류와 재시작

`opsguard.Classify`(`internal/opsguard/halt.go:75-98`)는 센티널을 모른다. 그래서 래치를 쓰지 않는다(`pkg/app/operations.go:130-135`).

- 단일 체인: `runUntilDone`(`pkg/app/start.go:97-107`)이 오류를 반환하고 프로세스가 끝난다. compose 초안은 재시작하지 않는다(`deployments/testnets/compose.draft.yaml:13,68`, `deployments/native/compose.draft.yaml:14`). 판정 OK.
- 관리 피드: `pkg/app/managed_feed.go`의 `project`는 `f.Run` 오류를 그대로 반환하고 다시 시작하지 않는다. 판정 OK.
- 멀티체인: `chainFailure`(`operations.go:116-120`)가 false를 돌려 재시작을 막지 않는다. `AutoRestart` 기본값은 켜짐, 30초다(`internal/multichain/config.go:75-76`). `manager.go:311-347`이 30초마다 체인을 다시 시작한다. 같은 블록에서 다시 멈춘다.

멀티체인 재시작은 촘촘한 루프가 아니다. 30초 간격이고 이전에는 `Run` 안에서 `RetryDelay` 간격으로 끝없이 재시도했다. 그러니 나빠지지 않았다. `ErrReorgTooDeep`도 같다.

다만 센티널 주석(`pkg/chains/profile.go:19-20`)의 "retrying cannot fix it"과 맞추려면 `Classify`나 `FailurePolicy`에서 영구 오류로 다뤄야 한다. 판정: 범위 밖, 후속 권장(낮음 L7).

### 7.4 갭 복구와 백필

- `recoverGaps`(`pkg/fetch/fetcher_gaps.go:215-243`)는 센티널을 따로 보지 않는다. 3라운드(`gapRecoveryRounds`, `:194`)를 돈다.
- 라운드마다 같은 블록을 한 번 읽고 Warn 로그를 남긴다. 상한이 있어 루프는 아니다. 마지막 오류에 높이 범위가 붙는다. 낮음 L8.
- 기능 백필은 저장된 블록에서 한다. 소스 디코더를 거치지 않으므로 영향이 없다. 판정 OK.
- declared 모드 백필은 `LogsInRange`로 읽는다. era 구간이면 6장과 같은 이유로 멈춘다.

---

## 8. 테스트와 RED 진위

`$TMPDIR` 아래 임시 worktree에서 수정 커밋 `1c36f1c`, `f9cffe4`를 되돌렸다. 그 위에 HEAD의 테스트 파일 세 개를 얹었다. 프로덕션 코드만 수정 전 상태다. 확인 뒤 worktree를 지웠다.

| 테스트 | 수정 전 결과 | 원인 |
|---|---|---|
| `TestPreByzantiumBinaryReceiptFails` | FAIL | 단언: 오류 대신 nil |
| `TestPreByzantiumDeriveReceiptsFails` | FAIL (패닉) | `LondonEffectiveGasPrice`의 `big.Int.Set(nil)` (`binary.go:58`, `:201`에서 호출) |
| `TestPreByzantiumJSONReceiptFails` | FAIL | 단언: 오류 대신 nil (패닉 때문에 따로 실행해 확인) |
| `TestBinaryReceiptStatusForms` | PASS | 회귀 고정용이라 수정 전에도 통과가 맞다 |
| `TestJSONReceiptWithEmptyRootAndStatus` | PASS | 같음 |
| `TestPreByzantiumEraReceiptFails` | FAIL | 단언: 오류 대신 nil |
| `TestPreByzantiumReceiptIsNotRetried` | FAIL | 읽기 4회, 기대 1회 |
| `TestRunStopsOnPreByzantiumReceipt/live` | FAIL | `Run kept retrying the block` |
| `TestRunStopsOnPreByzantiumReceipt/acquisition` | FAIL | 같음 |

### 8.1 DeriveReceipts 테스트의 RED (낮음 L9, 수정 필요)

`pkg/chains/evm/prebyzantium_test.go:39`의 픽스처 거래에 `GasPrice`가 없다. 수정 전 코드는 단언에 닿기 전에 `effectiveGasPrice`에서 패닉한다. 수정 뒤에는 센티널로 일찍 반환해 이 경로를 지나지 않는다.

RED는 났지만 의도한 이유가 아니다. 또 패닉이 같은 패키지의 다른 테스트를 가린다. 거래에 `GasPrice`를 주면 단언 실패로 RED가 난다.

### 8.2 수정 커밋의 테스트 변경

`1c36f1c`가 테스트 파일도 바꿨다. 실패 메시지 인자(`r.Status`, `len(rs)`)만 지웠다. 수정 뒤 `r`이 nil이라 메시지 인자를 평가할 때 패닉하므로 필요한 변경이다. 단언은 같다. 판정 OK.

### 8.3 빠진 테스트

- 1바이트 `0x00`과 그 밖의 길이가 오류인지(`hooks.go:209-210`) 보는 테스트가 없다.
- JSON `root: null`과 둘 다 없는 경우를 보는 테스트가 없다.
- acquisition 경로의 아래 블록 커밋 확인이 없다(L5).

모두 낮음이다. L5와 함께 하나로 묶었다.

---

## 9. 문서

- `v2-p2/checklist.md:78`의 h2 항목이 "D9 전까지 시작하지 않는다" 그대로다. 갱신이 필요하다. 낮음 D1.
- `docs/CONFIG.md`와 `docs/CHAIN_CUSTOMIZATION.md`에 비잔티움 이전 체인을 지원하지 않는다는 말이 없다. 오류 문구는 분명하다. 낮음 D1.
- `docs/CALL_TRACES.md:13`의 "post-state root 영수증 거부"는 여전히 맞다. 이제 `evmdata.Decode`가 먼저 센티널로 실패한다(`pkg/chainfeed/evmtrace/supplier.go:103-105`가 `:110-135`보다 앞선다). `ErrTrace`로 분기하는 호출처는 없다. 판정 OK.

---

## 10. 판정 요약

| ID | 항목 | 심각도 | 판정 |
|---|---|---|---|
| — | 바이너리 상태 필드 규칙이 geth와 같음 (3장) | — | OK |
| — | JSON `root: "0x"` + `status`, `root: null` 처리 (4장) | — | OK |
| — | era1이 `ErrInconsistentReceipts`로 감싸지 않음, 분기 호출처 없음 (5장) | — | OK |
| — | 멈춤 시 아래 블록 커밋, 위 블록 미커밋 (7.1) | — | OK |
| — | 단일 체인·관리 피드의 종료, 재시작 루프 없음 (7.3) | — | OK |
| M1 | Status를 쓰지 않는 경로(declared+era1, evmstate)도 멈춤 | 중간 | 수정 필요(머지 비차단, 문서 또는 사용자 결정) |
| L1 | 타입 영수증 + 32바이트 루트를 비잔티움 이전으로 분류 | 낮음 | OK |
| L2 | 1바이트 `0x00` 오류 문구가 모순처럼 읽힘 | 낮음 | 수정 권장 |
| L3 | JSON은 길이와 무관하게 `root`를 센티널로 분류 | 낮음 | 수정 권장 |
| L4 | JSON 두 번째 파싱 비용 (측정 안 함) | 낮음 | 수정 권장 |
| L5 | acquisition 테스트가 아래 블록 커밋을 확인하지 않음, 경계 입력 테스트 없음 | 낮음 | 수정 권장 |
| L6 | 같은 로그 문구 두 곳 | 낮음 | 수정 권장 |
| L7 | 멀티체인 자동 재시작이 30초마다 같은 블록을 다시 시도 | 낮음 | 범위 밖(후속) |
| L8 | 갭 복구가 센티널을 3라운드 재시도 | 낮음 | 수정 권장 |
| L9 | DeriveReceipts RED가 픽스처 패닉 | 낮음 | 수정 필요(테스트) |
| D1 | checklist h2 항목 미갱신, 사용자 문서에 미지원 언급 없음 | 낮음 | 수정 권장 |
