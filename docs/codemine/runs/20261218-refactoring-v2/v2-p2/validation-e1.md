# V2-P2-e1 검증

## 1. 결론

`make test-ci-short`를 포함해 지정한 명령이 모두 통과했다. 예외는 `make test-chain CHAIN=arc` 하나다.

- `make test-chain CHAIN=arc`는 EXIT=2였다. `x/arc/collector`와 `x/arc/ingress`가 호스트 부하로 시간 초과했다.
- 두 패키지는 바뀐 패키지(`internal/features/token`, `internal/features/agg`)에 의존하지 않는다(`go list -deps` 0건).
- 따로 다시 돌리자 `x/arc/collector`는 통과했다. `x/arc/ingress`는 다른 타이밍 테스트 하나가 실패했다(2장).
- 같은 두 패키지는 `make test-ci-short`(`-short`)에서는 통과했다.
- 대상: 브랜치 `refactor/token-transfers-model-receipts`를 main `2858a5b` 위로 rebase한 상태다. 코드 커밋은 `55d54d1`, `c931f75`, `f833918`이다.
- 환경: 로컬 Go는 `go1.26.12 darwin/arm64`이다. lint만 `GOTOOLCHAIN=go1.26.8`로 돌렸다. Go 캐시를 쓰려고 go와 make 명령은 샌드박스 밖에서 실행했다. 다른 에이전트와 호스트를 함께 써서 1분 load average가 9~23이었다.

---

## 2. 실행한 명령과 결과

| 명령 | 결과 | 수치 |
| --- | --- | --- |
| `go build ./...` | EXIT=0 | - |
| `go vet ./...` | EXIT=0 | - |
| `GOTOOLCHAIN=go1.26.8 make lint` | EXIT=0 | `0 issues.` (첫 시도에 통과) |
| `go test -count=1 ./internal/features/token/... ./internal/features/agg/...` | EXIT=0 | `ok` 2개, 테스트 없는 패키지 1개 |
| `go test -count=1 -v ./pkg/app -run '^(TestGoldenKeyspace\|TestGoldenKeyspaceStableNet\|TestSchemaSnapshot\|TestMethodsStayServed)$'` | EXIT=0 | PASS 4개 |
| `make test-chain CHAIN=arc` | EXIT=2 | `ok` 10개, FAIL 패키지 2개, 테스트 없는 패키지 8개, `(cached)` 0건 |
| `go test -count=1 ./x/arc/collector` (단독 재실행) | EXIT=0 | `ok` |
| `go test -count=1 -timeout=20m ./x/arc/ingress` (단독 재실행) | EXIT=1 | FAIL 1개 |
| `make test-examples` | EXIT=0 | `ok` 2개(`examples/chainprofile/pkg/chains/projectarc`, `examples/receipts`) |
| `make test-ci-short` | EXIT=0 | `ok` 122개, `FAIL` 0줄, 테스트 없는 패키지 46개 |
| `betterleaks git . --log-opts="main..HEAD"` | EXIT=0 | `no leaks found`, 약 17.82 KB 검사 |

`make test-ci-short`에서 이 변경과 관련된 패키지 결과는 아래와 같다.

```
ok  	github.com/0xmhha/indexer-go/internal/features/agg	4.379s
ok  	github.com/0xmhha/indexer-go/internal/features/token	1.120s
ok  	github.com/0xmhha/indexer-go/pkg/app	547.848s
ok  	github.com/0xmhha/indexer-go/x/arc/collector	13.472s
ok  	github.com/0xmhha/indexer-go/x/arc/ingress	197.433s
```

`pkg/app`은 10분 제한 안에서 통과했다. 그래서 `pkg/app` 단독 재실행은 하지 않았다.

골든과 스냅샷 테스트 출력이다.

```
--- PASS: TestSchemaSnapshot (0.61s)
--- PASS: TestMethodsStayServed (0.58s)
--- PASS: TestGoldenKeyspace (1.43s)
--- PASS: TestGoldenKeyspaceStableNet (1.26s)
ok  	github.com/0xmhha/indexer-go/pkg/app	4.855s
```

`TestGoldenKeyspace`의 골든에는 `erc20` 키 28개, `erc721` 키 10개가 있다. 실제 수집 경로의 토큰 전송 저장 바이트가 바뀌지 않았다는 증거다.

### Arc 실패 내용

`make test-chain CHAIN=arc`(`go test ./x/arc/...`, `-short` 없음)의 실패는 모두 시간 초과다.

| 패키지 | 테스트 | 메시지 |
| --- | --- | --- |
| `x/arc/collector` | `TestArcCollectorProductionStartFiltersInheritedPrivateEnvironment` | `arc native startup identity: context deadline exceeded` |
| `x/arc/collector` | `TestArcCollectorOwnedAdapterAndAuthenticatedSocketJoin` | `arc native startup identity: context deadline exceeded` |
| `x/arc/ingress` | `TestMaintenanceRecoversEachDurableBoundaryWithoutRestartingRaw` (하위 3개) | `arc native verify: context deadline exceeded` |
| `x/arc/ingress` | `TestMaintenanceLiveRunDrainsAndResumesBothOwnedWorkers` | `context deadline exceeded` |

단독 재실행 결과다.

- `x/arc/collector`: 통과(8.895s).
- `x/arc/ingress`: 앞의 두 테스트는 통과했다. 대신 `TestNativeDrainFinishesActiveImportThenWaitsForItsPublication`이 `drain_test.go:87`의 `require.Eventually(..., time.Second, ...)`에서 `Condition never satisfied`로 실패했다. 1초 대기 조건이라 부하에 민감하다.

두 패키지의 의존 목록에 `internal/features/token`과 `internal/features/agg`는 없다. 그래서 이 실패는 이 변경과 관계가 없다고 판단한다. 이 판단은 의존 관계에 근거한 것이다. 부하가 없는 호스트에서 `x/arc/ingress` 전체를 다시 돌려 확인하지는 않았다. 구현자도 `progress-e1.md`에 같은 패키지의 시간 초과를 적었다.

---

## 3. 특성화 증거(RED 동치)

리팩토링이므로 실패하는 RED는 없다. 대신 골든이 옛 코드의 출력이라는 것을 다시 확인했다. `$TMPDIR` 아래에 `55d54d1` 임시 worktree를 만들어 `go test -count=1 -run '^TestHandleBlockGolden$' ./internal/features/token/`을 돌렸다. 끝난 뒤 `git worktree remove --force`와 `git worktree prune`으로 지웠고 `git worktree list`에 남지 않은 것을 확인했다.

| 조합 | 핸들러 | 테스트 | 결과 |
| --- | --- | --- | --- |
| A | `55d54d1`(`b.GethReceipts`) | `55d54d1`(`gethconv.ReceiptsToGeth`로 geth 영수증 채움) | PASS |
| B | `55d54d1`(`b.GethReceipts`) | HEAD(모델 영수증만) | FAIL. 저장 키가 `/meta/schema` 하나뿐 |
| C | HEAD(`b.Receipts`) | HEAD(모델 영수증만) | PASS |

C는 2장의 `go test ./internal/features/token/...`와 `make test-ci-short`에 들어 있다.

---

## 4. 검증하지 않은 것

- `make test-race`, `make test-postgres`, `make test-chain CHAIN=stablenet`은 돌리지 않았다. 작업 지시 범위 밖이다. 이 변경은 동시성 코드를 더하지 않았고 저장 형식도 바꾸지 않았다.
- PostgreSQL 드라이버로 골든을 돌리지 않았다. 핸들러가 쓰는 저장 포트 호출(`SaveERC20Transfer`, `SaveERC721Transfer`)의 인자는 바뀌지 않았다.
- `-short` 없이 도는 긴 테스트는 `make test-ci-short`에서 건너뛰었다. Skip 수는 `-v` 없이 돌려 세지 않았다.
- 부하가 없는 호스트에서 `x/arc/ingress` 전체(`-short` 없음)가 통과하는지는 확인하지 않았다.
- 실제 노드에서 인덱싱해 보지는 않았다. 노드 실행은 HOLD 범위다.
