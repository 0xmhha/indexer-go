# V2-P2-d, V2-P2-h1 진행 기록

## 기준

- 기준 main `5a986be`. 브랜치 `refactor/evm-profile-hooks`.
- 작업 위치는 에이전트 worktree다. push와 PR은 하지 않았다.

## 커밋

| 해시 | 내용 |
| --- | --- |
| `4313892` | `refactor:` evm 프로필에 디코더 훅 5개 추가 (`hooks.go`, `hooks_test.go`, `binary.go`, `evm.go`, `header.go`) |
| `8e61af6` | `docs:` plan.md에 wemixheader 설계 절 추가 |
| `3a8aa86` | `test:` 타입 `0x7f` 커스텀 바이너리 디코더 RED 테스트 |
| `1aeb0e3` | `fix:` 조회 조건을 `<`에서 `<=`로 수정 |

h1은 위 두 커밋(`3a8aa86`, `1aeb0e3`)만 따로 검토하면 된다.

## P2-d 구현

- 훅: `WithHeaderDecoder`, `WithBodyDecoder`, `WithReceiptDecoder`, `WithBinaryReceiptDecoder`, `WithBlobSchedule`.
- 기본값은 현행 코드를 그대로 옮긴 함수다. `New`가 채우므로 옵션이 없으면 동작이 같다.
- 시그니처는 plan 초안과 다르다. 헤더 훅은 `Block.Hash`까지 채워 돌려준다. 본문 훅은 `Size` 계산 때문에 인코딩된 헤더도 받는다. 표는 plan.md에 적었다.
- `WithBlobSchedule`은 바이너리 영수증의 블롭 트랜잭션에서만 쓴다. 기본값 nil이라 출력이 같다.
- 테스트(`hooks_test.go`): 기본 훅을 명시한 프로필과 미지정 프로필의 동치(블록, 헤더, 영수증, JSON 영수증), 스파이 훅 호출, 훅 오류 전파, 블롭 스케줄 세 경우.

### 편차

- `DecodeBlockRLP`에서 헤더 해시 계산이 본문 구조 검사보다 먼저 일어난다. 두 곳 모두 오류인 입력에서만 보고되는 오류가 달라질 수 있다.
- 헤더 디코딩 오류가 `DecodeBlockRLP`에서 항상 `evm: decode header RLP:`로 감싸진다. `%w`라서 센티넬은 그대로 이어진다.
- 골든과 API 스냅샷은 수정하지 않았다.

## P2-h1

RED 출력(수정 전):

```
--- FAIL: TestBinaryTxDecoderCoversType0x7f (0.00s)
    binary_test.go:145:
        Error:      	Received unexpected error:
                    	evm: unsupported in binary decoding: transaction type 0x7f
FAIL	github.com/0xmhha/indexer-go/pkg/chains/evm
```

- GREEN: `binary.go`의 `enc[0] < 0x7f`를 `<=`로 고쳤다. `pkg/chains/evm` 전체 테스트가 통과한다.
- `0x7f`를 담은 골든 입력은 `pkg/app/testdata`, `pkg/chains/testdata`, `x/*/testdata`에서 `grep`으로 찾지 못했다.

## 실행한 명령과 결과

| 명령 | 결과 |
| --- | --- |
| `go test ./pkg/chains/... ./pkg/source/...` (작업 중, 훅 추가 뒤) | 통과 |
| `go build ./...` | 통과 |
| `go vet ./...` | 통과 |
| `GOTOOLCHAIN=go1.26.8 make lint` | EXIT=0, 0 issues |
| `make test-ci-short` | EXIT=0 |
| `make test-chain CHAIN=stablenet` | EXIT=0 |
| `make test-chain CHAIN=arc` | EXIT=0 |
| `make test-examples` | EXIT=0 |

- 모든 명령은 h1 수정까지 반영한 HEAD(`1aeb0e3`)에서 실행했다.
- 첫 `make test-ci-short`는 `x/arc/collector`와 `x/arc/ingress`에서 실패했다. 로그 파일을 `$TMPDIR/ci.log`로 썼는데 같은 호스트의 다른 에이전트가 같은 경로를 썼다. 내 변경은 `pkg/chains/evm`뿐이라 원인을 로그 혼선으로 보고, 고유 로그 경로로 한 번 더 돌려 EXIT=0을 얻었다. 실패 원인은 직접 확인하지 못했다.
- `make test-execwire`, `make test-executor-stablenet`은 따로 돌리지 않았다. `make test-ci-short`가 `execwire`와 `x/stablenet/executor`를 포함해 통과했다.
- 새 동시성 코드는 없다(훅은 기존 `parallelFor` 안에서 호출된다). race 반복은 돌리지 않았다.
- `go.mod`, `go.sum`, 골든, 스냅샷 변경 없음.

## 남은 것

- h2(결정 D9)와 wemixheader 구현(Phase 4)은 하지 않았다.
