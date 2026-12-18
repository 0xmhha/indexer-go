# V2-P2-a validation

검증 대상은 `refactor/feedelegation-capability`이고, 로컬 main `50fc3bf`로 rebase한 뒤 돌렸다(충돌 없음).
HEAD는 `43861ca`다. 로컬 Go는 `go1.26.12`이고 lint는 `GOTOOLCHAIN=go1.26.8`로 돌렸다.
Go 캐시를 샌드박스 안에서 쓸 수 없어 go와 make는 샌드박스 밖에서 실행했다.

## 1. 결과 표

| 명령 | 결과 |
| --- | --- |
| `go build ./...` | EXIT=0 |
| `go vet ./...` | EXIT=0 |
| `GOTOOLCHAIN=go1.26.8 make lint` | `0 issues.`, EXIT=0 |
| Golden·스냅샷 4종 (§2) | 4/4 PASS |
| `make test-chain CHAIN=stablenet` | EXIT=0 (22.5초) |
| `make test-ci-short` | EXIT=2. `ok` 107개, FAIL 1개(`x/arc/ingress`) |
| `go test -short -count=1 ./x/arc/ingress` 재실행 1회 | ok, 69.5초 |
| `git diff --stat main -- '*testdata*'` | 0줄 |
| `betterleaks git . --log-opts="main..HEAD"` | no leaks found, EXIT=0 |
| `go test -count=2 ./pkg/chains/capabilities/feedelegation` | FAIL (`TestRegisterOnce`, §4) |

## 2. Golden·스냅샷

명령은 `go test -count=1 -v -run '^(TestGoldenKeyspace|TestGoldenKeyspaceStableNet|TestSchemaSnapshot|TestMethodsStayServed)$' ./pkg/app ./pkg/api/...`다.

```
--- PASS: TestSchemaSnapshot (0.11s)
--- PASS: TestMethodsStayServed (0.10s)
--- PASS: TestGoldenKeyspace (0.39s)
--- PASS: TestGoldenKeyspaceStableNet (0.31s)
ok  	github.com/0xmhha/indexer-go/pkg/app	1.858s
```

`pkg/api`, `pkg/api/graphql`, `pkg/api/jsonrpc`에는 일치하는 테스트가 없다(`no tests to run`). 네 테스트는 모두 `pkg/app`에 있다.

## 3. `make test-ci-short`의 실패

실패한 패키지는 `x/arc/ingress` 하나다(183.1초). 실패한 테스트는 둘이다.

- `TestMaintenanceRecoversEachDurableBoundaryWithoutRestartingRaw`: 하위 4건(`cow_complete`, `db_complete`, `files_effects`, `complete`)이 `maintenance_test.go:193`에서 실패했다.
- `TestMaintenanceChangedBinaryAndCorruptJournalStayHold`: `maintenance_test.go:223`에서 실패했다.

오류 체인은 모두 `arc native inspect: signal: killed` 와 `context deadline exceeded`다. Rust 네이티브 하위 프로세스가 제한 시간 안에 끝나지 못한 것이다.

이번 브랜치와의 관계를 `go list -deps`로 확인했다.

- `x/arc/ingress`의 의존과 테스트 의존 어디에도 `pkg/chains/capabilities/feedelegation`과 `x/stablenet`이 없다.
- 의존에 `pkg/chains`가 있다. 그러나 이 브랜치가 `pkg/chains`에서 바꾼 파일은 `coupling_test.go` 하나다. 테스트 파일이라 `x/arc/ingress` 빌드에 들어가지 않는다.

같은 패키지만 `go test -short -count=1 ./x/arc/ingress`로 한 번 다시 돌렸다. 69.5초에 통과했다.
같은 run에서 `x/arc/collector`(12.5초)와 `x/arc/nativeops`(53.9초)는 통과했다.
판단: 호스트 부하로 인한 타임아웃이다(사실 기반 의견: 변경 파일과 의존이 겹치지 않고, 단독 재실행이 통과했다). 전체 `make test-ci-short`를 깨끗하게 다시 돌리지는 않았다.

## 4. 추가 확인

- **coupling 위반 주입**: capability에 `x/arc` import, `internal/constants`에 capability import를 임시로 넣었다. `TestCapabilitiesStayChainNeutral`이 `coupling_test.go:133`과 `:162`에서 실패했다. 파일을 지운 뒤 다시 통과했고 `git status`는 깨끗했다.
- **골든과 옛 구현**: main의 `x/stablenet/feedelegation.go`, `binary.go`, `anzeon.go`를 임시로 되돌렸다. 그 상태에서 `TestFeeDelegationStoredForm`, `TestFeeDelegationStoredFormInvalidFlag`, `TestSyntheticFeeDelegation`, `TestDecodeFeeDelegationTxBinaryMarksBadFeePayerSignature`가 통과했다. 새 구현에서도 같은 테스트가 통과한다. 그 뒤 HEAD로 되돌렸다.
- **반복 실행**: `go test -count=2 ./pkg/chains/capabilities/feedelegation`에서 `TestRegisterOnce`가 `register_test.go:34`("a failed Register registers nothing")로 실패했다. `-count=1`은 통과한다. 원인은 `review-a.md` §6에 있다.
- **fee delegation 테스트 재실행**: `go test -count=1 -run 'FeeDelegation|InvalidFeePayer' ./x/stablenet`에서 7개 테스트가 모두 통과했다. `make test-chain`의 `x/stablenet` 결과가 캐시였기 때문에 따로 돌렸다.

## 5. 돌리지 않은 것

- `make test-chain CHAIN=arc`, `make test-examples`: 이번 지시 목록에 없다. 구현자 기록에는 통과로 적혀 있으나 다시 확인하지 않았다.
- `-race -count=200`: `TestRegisterOnce`가 반복 실행에서 실패하므로 지금은 의미가 없다. 테스트를 고친 뒤 돌려야 한다.
- 전체 `make test-ci-short` 재실행.

## 리뷰 뒤 수정

- `TestRegisterOnce`는 이제 실패한 `Register` 전후의 레지스트리 상태를 비교한다. 레지스트리가 프로세스 전역이라 `-count=2`의 두 번째 실행이 첫 실행의 등록을 보기 때문이다.
- `TestRegisterConcurrent`를 더했다. 같은 옵션으로 동시에 8번 등록하면 모두 같은 인스턴스를 받는다.
- `go test -count=2 ./pkg/chains/capabilities/feedelegation`: ok.
- `GOMAXPROCS=1 go test -race -count=200 -run '^(TestRegisterOnce|TestRegisterConcurrent)$'`: ok (1.7초).
- 기본 GOMAXPROCS로 같은 명령: ok (1.2초).
- `go test -count=1 ./pkg/chains/... ./x/stablenet/...`: 실패 없음. `make lint`: 0 issues.
