# V2-P2-c validation

검증 대상은 `refactor/wbft-capability`다. 검증은 main `875939b` 위의 같은 코드로 돌렸다. 그 뒤 main이 문서만 바꾼 `2858a5b`로 움직여 rebase했다(충돌 없음). rebase 전후 문서 밖 코드 차이는 0줄이라 다시 돌리지 않았다.
HEAD는 `d9d5cd8`이다. 로컬 Go는 `go1.26.12`이고 lint는 `GOTOOLCHAIN=go1.26.8`로 돌렸다.
Go 캐시를 샌드박스 안에서 쓸 수 없어 go와 make는 샌드박스 밖에서 실행했다.
호스트 부하는 load average 약 14였다(공유 호스트).

## 1. 결과 표

| 명령 | 결과 |
| --- | --- |
| `go build ./...` | EXIT=0 |
| `go vet ./...` | EXIT=0 |
| `GOTOOLCHAIN=go1.26.8 make lint` | 첫 시도는 다른 lint 실행 중이라 대기. 재시도 `0 issues.`, EXIT=0 |
| `go test -count=1 ./pkg/chains/... ./x/stablenet/... ./pkg/testchain/...` | EXIT=0, `ok` 16개 |
| Golden·스냅샷 4종 (§2) | 4/4 PASS |
| `make test-chain CHAIN=stablenet` | EXIT=0, `ok` 11개, 바이너리 빌드 성공 |
| `make test-ci-short` | EXIT=2. 루트 모듈 `ok` 108개, FAIL 1개(`x/arc/ingress`, §3) |
| `go test -short -count=1 ./x/arc/ingress` 재실행 1회 | ok, 192.4초 |
| `make test-ci-short`가 멈춰 못 돈 두 단계를 따로 실행 | `execwire` ok 8개, `x/stablenet/executor` ok 6개, 둘 다 EXIT=0 |
| `git diff --stat main...HEAD -- '*testdata*'` | 0줄 |
| `betterleaks git . --log-opts="main..HEAD"` | no leaks found, EXIT=0 |
| 새 테스트 `-count=2` (§4) | EXIT=0 |

## 2. Golden·스냅샷

명령은 `go test -count=1 -v -run '^(TestGoldenKeyspace|TestGoldenKeyspaceStableNet|TestSchemaSnapshot|TestMethodsStayServed)$' ./pkg/app`다.

```
--- PASS: TestSchemaSnapshot (0.38s)
--- PASS: TestMethodsStayServed (0.26s)
--- PASS: TestGoldenKeyspace (1.02s)
--- PASS: TestGoldenKeyspaceStableNet (1.28s)
ok  	github.com/0xmhha/indexer-go/pkg/app	3.699s
```

`testdata` 변경은 없다. 골든 기댓값을 바꾸지 않고 통과했다.

## 3. `make test-ci-short`의 실패

실패한 패키지는 `x/arc/ingress` 하나다(234.1초).
실패한 테스트는 `TestMaintenanceRecoversEachDurableBoundaryWithoutRestartingRaw` 하나다.
하위 5건(`cow_effects`, `cow_complete`, `db_effects`, `db_complete`, `files_effects`)이 `maintenance_test.go:193`에서 실패했다.
오류 체인은 `arc native inspect: signal: killed`, `arc native verify: context deadline exceeded`다. Rust 네이티브 하위 프로세스가 제한 시간 안에 끝나지 못한 것이다.

이번 브랜치와의 관계를 확인했다.

- `go list -deps -test ./x/arc/ingress`와 `./x/arc/...` 어디에도 `pkg/chains/capabilities/wbft`와 `x/stablenet`이 없다.
- 같은 패키지만 `go test -short -count=1 ./x/arc/ingress`로 한 번 다시 돌렸다. 192.4초에 통과했다.
- 같은 run에서 `x/arc/collector`(19.9초)와 `x/arc/nativeops`(78.0초)는 통과했다. `pkg/app`도 527.4초에 통과했다.

판단: 호스트 부하로 인한 타임아웃이다(사실 기반 의견: 의존이 겹치지 않고, 단독 재실행이 통과했다).

`make`는 첫 단계 실패에서 멈췄다. 그래서 target의 둘째와 셋째 단계를 같은 명령으로 따로 돌렸다.

- `cd execwire && go test -short -count=1 -timeout=5m ./...`: EXIT=0, `ok` 8개.
- `cd x/stablenet/executor && go test -short -count=1 -timeout=5m ./...`: EXIT=0, `ok` 6개.

전체 `make test-ci-short`를 처음부터 다시 깨끗하게 돌리지는 않았다.

## 4. 추가 확인

- **이동 전 특성화**: `c82ac38`를 임시 worktree에 체크아웃했다. `TestWBFTExtraCharacterization`, `TestWBFTHashIgnoresSeals`, `TestParseWBFTExtraCharacterization`이 PASS였다. 이 시점에는 capability가 없다.
- **이동 뒤 특성화**: HEAD에서 같은 세 테스트와 `TestExtraConstantsMatchLayout`, `TestHeaderHashMatchesLiveBlocks`, `TestParseWBFTExtraLiveHeaders`, `TestSeedPriority3E6CryptographicConsensus`가 PASS였다.
- **차등 테스트**: 옛 구현을 복사한 임시 테스트로 무작위 입력 200,000건을 옛 함수와 새 함수에 넣었다. 필터 바이트, round 필터, 가스 팁, epoch 원시 값, 헤더 해시, 타입 디코딩 결과가 모두 같았다. 10요소 입력은 23,753건, difficulty 1 헤더는 22,359건이었다. difficulty 경계값 10개도 같았다. 자세한 내용은 `review-c.md` §2다.
- **커플링 위반 주입**: 임시 worktree에서 capability에 `x/stablenet` import를, `pkg/testchain`에 capability import를 넣었다. `TestCapabilitiesStayChainNeutral`이 `coupling_test.go:133`과 `:162`에서 실패했다. 파일을 지웠다.
- **반복 실행**: 새 테스트 11개를 `-count=2`로 돌렸다(`capabilities/wbft`, `x/stablenet`, `x/stablenet/consensus`). 모두 통과했다. 전역 상태에 기대는 테스트가 없다.
- **체인 식별자와 커플링**: `TestChainIdentifierLimits`, `TestCapabilitiesStayChainNeutral`, `TestOnlyProductsImportChains`, `TestChainNeutralPackagesDoNotImportProfiles`가 PASS다.
- **임시 자원**: 임시 worktree는 지웠고 `git worktree list`에 남지 않았다. 남겨 둔 프로세스는 없다.

## 5. 검증하지 않은 범위

- **go-wbft 실제 블록**: Standard 9요소 레이아웃은 go-wbft 소스의 구조체로 만든 합성 벡터로만 검사했다(`extra_test.go:15-17`). 실제 go-wbft 블록으로 검증하지 않았다. 실제 노드 접속은 HOLD다.
- **go-wbft 블록 해시**: go-wbft 헤더의 WEMIX 필드 때문에 capability만으로는 go-wbft 블록 해시를 재현할 수 없다(`review-c.md` §10). 검증하지 않았다.
- **PostgreSQL**: 이번 변경은 저장 경로를 바꾸지 않는다. `make test-postgres`는 돌리지 않았다.
- **race**: 새 동시성 코드가 없어 `-race -count=200`은 돌리지 않았다.
- **전체 `make test-ci-short` 재실행**: 실패한 패키지와 멈춘 두 단계만 따로 돌렸다.

## 6. 로그

로그는 `$TMPDIR/v2-p2-c-review-*.log`에 있다. 커밋하지 않는다.
