# V2-P2-h2 진행 기록 (축소판, 결정 D9)

범위는 비잔티움 이전 영수증(32바이트 상태 루트)을 틀린 `Status`로 저장하지 않고 명확한 오류로 멈추는 것이다. `PostState` 모델 필드와 블롭 가스 가격은 하지 않는다(Phase 3B).

기반은 `refactor/evm-profile-hooks`(V2-P2-d)이고 브랜치는 `fix/pre-byzantium-receipts`다.

## 1. 영수증 status/root를 읽는 경로

| 경로 | 위치 | 비잔티움 이전 입력의 기존 결과 |
|---|---|---|
| 바이너리 RLP | `pkg/chains/evm/hooks.go` `defaultBinaryReceiptDecoder` | 32바이트 루트를 `Status` 0(실패)으로 저장 |
| 블록 단위 RLP | `pkg/chains/evm/binary.go` `DeriveReceipts` (위 훅 호출) | 같음 |
| era1 | `internal/source/era/source.go`가 `DeriveReceipts` 호출 | 같음 |
| JSON | `defaultReceiptDecoder`의 geth `UnmarshalJSON` | `root`만 있고 `status`가 없으면 `Status` 0 |

`pkg/source/rpc`, `pkg/chainfeed/evmdata`, replay 소스는 같은 프로필 훅을 거치므로 별도 디코더가 없다. 확인: `grep`으로 `DecodeReceipts`, `DeriveReceipts` 호출처를 모두 봤다.

## 2. RED 출력 (커밋 `test: add failing pre-Byzantium receipt tests`)

바이너리와 블록 단위 (`go test ./pkg/chains/evm`):

```
Error:    Expected error with "chains: pre-Byzantium receipt (post-state root instead of status)" in chain but got nil.
Messages: got Status=0
--- FAIL: TestPreByzantiumBinaryReceiptFails
--- FAIL: TestPreByzantiumDeriveReceiptsFails
```

JSON:

```
Error:    Expected error with "chains: pre-Byzantium receipt ..." in chain but got nil.
Messages: got 1 receipts
--- FAIL: TestPreByzantiumJSONReceiptFails
```

era1 (`go test ./internal/source/era`):

```
Error:    Expected error with "chains: pre-Byzantium receipt ..." in chain but got nil.
--- FAIL: TestPreByzantiumEraReceiptFails
```

fetch (`go test ./pkg/fetch`):

```
TestPreByzantiumReceiptIsNotRetried: expected: int(1) actual: int32(4)   (읽기 횟수)
TestRunStopsOnPreByzantiumReceipt/live:        Run kept retrying the block
TestRunStopsOnPreByzantiumReceipt/acquisition: Run kept retrying the block
```

## 3. 수정

- 센티널은 `chains.ErrPreByzantiumReceipt`이고 `evm.ErrPreByzantiumReceipt`로 다시 내보낸다.
- 바이너리: 상태 필드가 32바이트면 센티널을 감싸 반환한다. 빈 값은 실패, `0x01`은 성공이고 그 밖의 길이는 일반 오류다.
- JSON: `status`가 없고 `root`가 있으면 센티널, 둘 다 없으면 일반 오류다. `root: "0x"`와 `status`가 함께 오는 노드는 그대로 통과한다.
- era1: 센티널이면 `ErrInconsistentReceipts`로 감싸지 않는다. 영수증 개수는 맞고 모델이 담지 못하는 것이라서 거짓 분류를 피한다.
- fetch: `fetchJob`은 센티널이면 재시도하지 않는다(같은 읽기는 같은 결과). 라이브 루프와 acquisition 루프는 오류를 한 번 로그하고 `Run`에서 반환한다. 건너뛰지 않고 그 높이에서 멈춘다. 높이 아래 블록은 인덱싱된다.
- 대상 체인은 제네시스부터 비잔티움이라 골든은 바뀌지 않는다.

## 4. 한계

- `PostState`를 저장하지 않으므로 비잔티움 이전 체인은 지원하지 않고 멈출 뿐이다.
- 상태 필드가 1바이트이면서 `0x01`이 아닌 값은 이제 오류다. 이전에는 실패로 읽었다. 정상 인코딩에서는 나오지 않는다.

## 5. 게이트 결과

| 게이트 | 종료 코드 |
|---|---|
| `go build ./...` | 0 |
| `go vet ./...` | 0 |
| `GOTOOLCHAIN=go1.26.8 make lint` | 0 (0 issues) |
| `go test ./pkg/chains/... ./pkg/source/... ./pkg/fetch/... ./internal/source/...` | 0 |
| 골든/스냅샷 4개 (`./pkg/app`) | 0 |
| `make test-chain CHAIN=stablenet` | 0 |
| `make test-chain CHAIN=arc` | 2 (첫 실행) |
| `make test-ci-short` | 0 |

`x/arc/ingress`가 첫 실행에서 `context deadline exceeded`로 실패했다(`TestMaintenanceRecoversEachDurableBoundaryWithoutRestartingRaw`). 이 패키지는 `pkg/chains`와 `pkg/chains/evm`을 import하지만 실패한 코드는 유지보수 경로이고 영수증 디코딩과 무관하다. 패키지 전체를 다시 돌리자 다른 테스트 두 개가 같은 방식으로 실패했다. `TestMaintenance` 전체를 단독으로 돌리면 이 브랜치와 기반 브랜치 모두 통과했다(각각 약 50초, 101초). 호스트 부하로 보는 것이 맞지만 부하 때문이라는 점은 확인하지 못했고 시간 초과가 원인이라는 것만 로그로 확인했다. 이후 `make test-ci-short`는 전체가 통과했다.

## 6. 리뷰 반영 (rebase 이후)

이 문서의 커밋 해시는 `main`(`b29b71f`)으로 rebase하기 전 것이다. rebase 뒤 해시는 `git log fix/pre-byzantium-receipts`로 본다.

반영한 것:

- L9: `TestPreByzantiumDeriveReceiptsFails` 픽스처 거래에 `GasPrice`, `GasFeeCap`, `GasTipCap`을 줬다. `GasPrice`만으로는 모델이 `GasFeeCap`을 읽어 패닉하므로 셋 다 필요했다. 수정 전 코드(수정 커밋 두 개의 프로덕션 파일만 되돌린 임시 worktree)에서 이제 세 테스트가 모두 단언에서 실패한다.
- L2: 1바이트 상태 값 오류가 `receipt status byte 0x00, want empty or 0x01`로 값을 밝힌다.
- L5: 1바이트 `0x00`, 2바이트, 31바이트, 33바이트 상태와 JSON `root: null`(+`status`, 없이), `root: "0x"`, 둘 다 없음 테스트를 더했다. `Run` 테스트는 live와 acquisition 모두에서 `requireIndexed(0, 2)`로 실패 높이 아래 커밋을 확인한다.
- M1, D1: 센티널 주석, `plan.md`의 D9 기록, `checklist.md`의 h2 항목, `docs/CHAIN_CUSTOMIZATION.md`에 반영했다.

후속으로 남긴 것(리뷰 번호는 `review-h2.md` 10장):

- L3: JSON에서 `status`가 없고 `root`가 32바이트가 아니어도 센티널로 분류한다. 바이너리는 정확히 32바이트만 센티널이다.
- L4: JSON 디코더가 영수증마다 두 번 파싱한다. `Status == 1`이면 두 번째 파싱을 건너뛸 수 있다. 측정하지 않았다.
- L6: 같은 로그 문구가 `fetcher.go`와 `acquisition.go`에 두 번 있다.
- L7: 멀티체인 자동 재시작이 30초마다 같은 블록을 다시 시도한다. `opsguard.Classify`나 `FailurePolicy`가 센티널을 영구 오류로 다뤄야 한다.
- L8: 갭 복구가 센티널을 3라운드 재시도한다.
