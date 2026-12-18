# V2-P2-h2 검증 (비잔티움 이전 영수증, 결정 D9 축소판)

## 1. 결론

요청받은 검증 명령은 모두 종료 코드 0으로 끝났다. RED 테스트 7개는 수정 전 코드에서 실제로 실패했다. 그중 1개는 의도한 단언이 아니라 픽스처 패닉으로 실패했다(4장).

- 브랜치: `fix/pre-byzantium-receipts`, HEAD `8f50495`.
- 기준: main `2858a5b`. 검증 시작 때 main이 움직이지 않아 rebase하지 않았다.
- 도구: 로컬 Go 1.26.12. lint만 `GOTOOLCHAIN=go1.26.8`로 돌렸다.
- 호스트를 다른 에이전트와 함께 썼다. 명령은 한 번에 하나씩 돌렸다. RED 확인용 worktree만 따로 만들었고 끝난 뒤 지웠다.

---

## 2. 실행 결과

| 명령 | 종료 코드 | 결과 |
|---|---|---|
| `go build ./...` | 0 | 출력 없음 |
| `go vet ./...` | 0 | 출력 없음 |
| `GOTOOLCHAIN=go1.26.8 make lint` | 0 | `0 issues.` (재시도 없음) |
| `go test -count=1 ./pkg/chains/... ./pkg/source/... ./pkg/fetch/... ./internal/source/...` | 0 | ok 10개, FAIL 0 |
| `GOMAXPROCS=1 go test -race -count=50 -run '^(TestPreByzantiumReceiptIsNotRetried\|TestRunStopsOnPreByzantiumReceipt)$' ./pkg/fetch` | 0 | `ok pkg/fetch 76.759s`, `DATA RACE` 0건 |
| `go test -count=1 -v -run '<골든·스냅샷 9개>' ./pkg/app` | 0 | PASS 9/9, `ok pkg/app 12.332s` |
| `make test-chain CHAIN=stablenet` | 0 | ok 11개, FAIL 0, `(cached)` 0, 바이너리 빌드 성공 |
| `make test-ci-short` | 0 | ok 122개, FAIL 0, `(cached)` 0, 테스트 없는 패키지 46개 |
| `betterleaks git . --log-opts="main..HEAD"` | 0 | `no leaks found` (문서 커밋 전 5개 커밋) |

### 2.1 단위 테스트 패키지

`pkg/chains`, `pkg/chains/capabilities/feedelegation`, `pkg/chains/evm`, `pkg/source`, `pkg/source/facts`, `pkg/source/rpc`, `pkg/fetch`, `internal/source/era`, `internal/source/nodefeed`, `internal/source/replay`가 통과했다.

### 2.2 골든과 스냅샷

`./pkg/app`에서 아래 9개를 골랐다. 키 공간, API 스냅샷, GraphQL 골든, era1 경로를 덮는다.

| 테스트 | 결과 |
|---|---|
| `TestGoldenKeyspace` | PASS |
| `TestGoldenKeyspaceStableNet` | PASS |
| `TestIndexIsDeterministic` | PASS |
| `TestGoldenKeysHaveRegisteredOwners` | PASS |
| `TestSchemaSnapshot` | PASS |
| `TestMethodsStayServed` | PASS |
| `TestGraphQLGolden` | PASS |
| `TestEraSourceMatchesGolden` | PASS |
| `TestEraSourceRejectsOtherChain` | PASS |

`-update` 없이 통과했으므로 골든 기댓값은 바뀌지 않았다.

### 2.3 test-ci-short의 x/arc

구현자 기록에서 시간 초과가 났던 `x/arc/ingress`는 이번에 168초로 통과했다. 다시 돌린 패키지는 없다. 오래 걸린 패키지는 `pkg/app` 460초, `x/arc/ingress` 168초, `pkg/storage` 146초다. `execwire`와 `x/stablenet/executor` 모듈도 같은 명령 안에서 통과했다.

---

## 3. RED → GREEN

`$TMPDIR` 아래 임시 worktree를 HEAD에서 만들었다. 수정 커밋 `1c36f1c`, `f9cffe4`를 되돌리고 HEAD의 테스트 파일 세 개를 다시 얹었다. HEAD와의 차이는 프로덕션 파일 5개뿐이었다.

| 테스트 | 수정 전 | HEAD |
|---|---|---|
| `TestPreByzantiumBinaryReceiptFails` | FAIL (오류 대신 nil) | PASS |
| `TestPreByzantiumDeriveReceiptsFails` | FAIL (패닉) | PASS |
| `TestPreByzantiumJSONReceiptFails` | FAIL (오류 대신 nil) | PASS |
| `TestPreByzantiumEraReceiptFails` | FAIL (오류 대신 nil) | PASS |
| `TestPreByzantiumReceiptIsNotRetried` | FAIL (읽기 4회, 기대 1회) | PASS |
| `TestRunStopsOnPreByzantiumReceipt/live` | FAIL (`Run kept retrying the block`) | PASS |
| `TestRunStopsOnPreByzantiumReceipt/acquisition` | FAIL (같음) | PASS |
| `TestBinaryReceiptStatusForms` | PASS | PASS |
| `TestJSONReceiptWithEmptyRootAndStatus` | PASS | PASS |

마지막 두 개는 회귀 고정용이라 수정 전에도 통과하는 것이 맞다. 확인 뒤 임시 worktree를 `git worktree remove`로 지웠다.

---

## 4. RED에서 본 문제

`TestPreByzantiumDeriveReceiptsFails`는 수정 전 코드에서 nil 포인터 패닉으로 실패했다. 스택은 `LondonEffectiveGasPrice`의 `big.Int.Set`(`pkg/chains/evm/binary.go:58`)에서 끝난다. 픽스처 거래에 `GasPrice`가 없어서다(`pkg/chains/evm/prebyzantium_test.go:39`).

이 패닉 때문에 같은 패키지의 `TestPreByzantiumJSONReceiptFails`가 첫 실행에서 돌지 않았다. 그래서 JSON 테스트와 회귀 고정 테스트 두 개를 따로 돌려 결과를 확인했다. 자세한 판단은 `review-h2.md` 8.1에 있다.

---

## 5. 검증하지 않은 범위

- 기본 GOMAXPROCS의 `-race`와 `-count=200` 게이트는 돌리지 않았다. 요청받은 명령은 `GOMAXPROCS=1`, `-count=50`이었다. 이번 변경은 새 고루틴을 만들지 않고 기존 경로에 조기 반환 분기만 더한다.
- `make test-chain CHAIN=arc`, `make test-race`, PostgreSQL 테스트는 요청 범위 밖이라 돌리지 않았다. `x/arc` 패키지는 `make test-ci-short` 안에서 `-short`로 통과했다.
- JSON의 `root: null`, `root`와 `status`가 둘 다 없는 경우, 1바이트 `0x00` 바이너리 입력은 코드로만 확인했다. 이를 실행하는 테스트는 없다.
- Arc(reth)가 0을 빈 문자열로 인코딩한다는 점은 alloy 소스가 이 호스트에 없어 확인하지 못했다.
- JSON 두 번째 파싱의 비용은 측정하지 않았다. 추가 성능 측정은 HOLD다.
- 실제 노드, 비잔티움 이전 체인의 실제 era1 파일, 멀티체인 자동 재시작은 실행하지 않았다. 동작은 코드로만 판단했다.

---

## 6. 로그

로그는 `$TMPDIR/v2-p2-h2-review-<이름>.log`에 남겼다. 이름은 `build`, `vet`, `lint`, `unit`, `race`, `golden`, `stablenet`, `ci-short`, `red`, `red-json`, `leaks`다. 커밋하지 않았다.
