# V2-P2-d, V2-P2-h1 검증

## 결론

- 지정한 명령은 모두 통과했다. 하나는 첫 실행에서 실패했고, 다시 돌려서 통과했다.
- `make test-ci-short` 첫 실행이 `x/arc/ingress`의 두 하위 테스트에서 timeout으로 실패했다(EXIT=2). 패키지만 한 번 다시 돌리자 통과했다.
- 그 실패가 이번 변경 때문인지는 확인 안 됨이다. 근거는 3절에 적었다. 호스트 부하 때문일 가능성이 높다고 본다(의견).
- h1의 RED가 실제로 실패하는 것을 다시 확인했다.

## 1. 기준

- 작업 트리: `.claude/worktrees/agent-a11efac82bf7f999c`, 브랜치 `refactor/evm-profile-hooks`.
- 로컬 main `50fc3bf` 위로 rebase했다. 충돌은 없었다. 검증한 HEAD는 `325af74`다(이 문서 커밋 전).
- Go 명령은 샌드박스 밖에서 실행했다. 샌드박스 안에서는 Go 캐시에 쓸 수 없다.
- 로그는 `$TMPDIR/v2-p2-d-*.log`에 있다(`$TMPDIR` = `/var/folders/hg/.../T/`).

---

## 2. 실행 결과

| 명령 | 결과 | 비고 |
| --- | --- | --- |
| `go build ./...` | EXIT=0 | |
| `go vet ./...` | EXIT=0 | |
| `GOTOOLCHAIN=go1.26.8 make lint` | EXIT=0 | `0 issues.` |
| `go test -count=1 ./pkg/chains/...` | EXIT=0 | `pkg/chains` 1.382s, `pkg/chains/evm` 1.447s |
| 골든·스냅샷 4개(`-run '^(TestGoldenKeyspace\|TestGoldenKeyspaceStableNet\|TestSchemaSnapshot\|TestMethodsStayServed)$'`) | EXIT=0 | 아래 PASS 줄 |
| `make test-ci-short` 1차 | **EXIT=2** | `x/arc/ingress` FAIL. 루트 모듈 `ok` 106개. make가 멈춰 `execwire`, `x/stablenet/executor` 단계는 실행되지 않았다 |
| `go test -short -count=1 -timeout=10m -v ./x/arc/ingress` 재실행 | EXIT=0 | 49.114s |
| `cd execwire && go test -short -count=1 -timeout=5m ./...` | EXIT=0 | `ok` 7개. 1차에서 빠진 단계 |
| `cd x/stablenet/executor && go test -short -count=1 -timeout=5m ./...` | EXIT=0 | `ok` 6개. 1차에서 빠진 단계 |
| `make test-chain CHAIN=stablenet` | EXIT=0 | `ok` 10개(그중 캐시 5개), 바이너리 빌드 성공 |
| `make test-chain CHAIN=arc` | EXIT=0 | `ok` 12개(그중 캐시 10개), 바이너리 빌드 성공 |
| `make test-examples` | EXIT=0 | `examples/receipts` 14.848s, `projectarc`는 캐시 |
| `betterleaks git . --log-opts="main..HEAD"` | 누출 없음 | betterleaks 1.7.3 |

골든·스냅샷 PASS 줄:

```
--- PASS: TestSchemaSnapshot (0.32s)
--- PASS: TestMethodsStayServed (0.30s)
--- PASS: TestGoldenKeyspace (1.14s)
--- PASS: TestGoldenKeyspaceStableNet (1.48s)
ok  	github.com/0xmhha/indexer-go/pkg/app	5.243s
```

`pkg/api`, `pkg/api/graphql`, `pkg/api/jsonrpc`는 `[no tests to run]`이다. 지정한 네 테스트는 모두 `pkg/app`에 있다.

`make test-chain`은 `-count=1` 없이 `go test ./x/<chain>/...`을 실행한다(`Makefile:97-99`). 그래서 캐시 결과가 섞였다. 캐시 키는 소스와 플래그가 같을 때만 맞으므로 같은 코드의 통과 결과다. 다시 실행하지는 않았다.

---

## 3. `x/arc/ingress` 실패

1차 실패 내용:

```
--- FAIL: TestMaintenanceRecoversEachDurableBoundaryWithoutRestartingRaw (92.46s)
    --- FAIL: .../db_complete (8.72s)
        maintenance_test.go:193: expected: "owned interruption at db_complete"
                                 in chain: "context deadline exceeded"
    --- FAIL: .../files_effects (8.13s)
        maintenance_test.go:193: expected: "owned interruption at files_effects"
                                 in chain: "context deadline exceeded"
FAIL	github.com/0xmhha/indexer-go/x/arc/ingress	214.173s
```

재실행 결과:

```
--- PASS: TestMaintenanceRecoversEachDurableBoundaryWithoutRestartingRaw (14.63s)
    --- PASS: .../db_complete (1.20s)
    --- PASS: .../files_effects (1.12s)
ok  	github.com/0xmhha/indexer-go/x/arc/ingress	49.114s
```

판단 근거:

- `go list -deps ./x/arc/ingress`에 `pkg/chains/evm`이 있다. 이번 변경의 영향권 안이다. 그래서 지시대로 한 번만 다시 돌렸다.
- `x/arc/ingress`에는 `DecodeBlockRLP`, `DecodeHeaderRLP`, `DeriveReceipts`, `pkg/chains/evm`을 직접 쓰는 파일이 없다(`grep`). 의존은 간접이다.
- 실패 원인은 `context deadline exceeded`다. 유지보수 단계마다 `context.WithTimeout`이 걸려 있다(`maintenance_lifecycle.go:26`, `maintenance_steps.go:255`). 부하에 민감한 구조다.
- 같은 테스트가 1차 92.46s, 재실행 14.63s였다. 같은 하위 테스트가 8.72s에서 1.20s로 줄었다. 재실행 직전 load average는 6.69, 8.86, 10.76이었다(15분 평균 10.76).
- 구현자도 같은 패키지(`x/arc/collector`, `x/arc/ingress`)에서 첫 실행 실패를 보고했다(`progress-d-h1.md`).
- 이번 변경 전 main에서 같은 부하로 돌린 비교는 하지 않았다. 그래서 "변경과 무관하다"는 확인 안 됨이다.

---

## 4. h1 RED → GREEN

- `fda4659`의 `binary.go` 변경만 `git apply -R`로 되돌리고 `-run '^TestBinaryTxDecoderCoversType0x7f$'`를 돌렸다. EXIT=1이었다.

```
--- FAIL: TestBinaryTxDecoderCoversType0x7f (0.00s)
    binary_test.go:145:
        Error:      	Received unexpected error:
                    	evm: unsupported in binary decoding: transaction type 0x7f
FAIL	github.com/0xmhha/indexer-go/pkg/chains/evm	0.493s
```

- `git checkout -- pkg/chains/evm/binary.go`로 되돌린 뒤 PASS했다. 작업 트리에 남은 변경은 없다.

```
--- PASS: TestBinaryTxDecoderCoversType0x7f (0.00s)
ok  	github.com/0xmhha/indexer-go/pkg/chains/evm	0.488s
```

---

## 5. 검증하지 않은 범위

- race 반복(`-race -count=200`)은 돌리지 않았다. 새 고루틴이나 동기화 코드가 없다. 훅은 기존 `parallelFor` 안에서 호출된다.
- `make test-postgres`, `make test-race`, 전체 비-short 스위트는 지시 범위 밖이라 돌리지 않았다.
- 접미 필드(EIP-7928/7843)를 가진 헤더와 블롭 트랜잭션은 테스트 체인에 없다. 그 경로는 기존 단위 테스트(`header_test.go`, `binary_test.go`)로만 확인된다.
- main 기준선에서 `x/arc/ingress`를 같은 부하로 돌린 비교는 하지 않았다.
