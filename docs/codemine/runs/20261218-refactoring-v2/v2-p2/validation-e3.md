# V2-P2-e3 검증

## 1. 결론

지정한 검증 명령이 모두 통과했다. 실패는 0건이다.

- 대상: 브랜치 `refactor/wbft-feature-reads-model`, 커밋 `6609dda`, 기준 `origin/main` `e2d565e`.
- 환경: 로컬 Go는 `go1.26.12 darwin/arm64`이다. lint만 `GOTOOLCHAIN=go1.26.8`로 돌렸다.
- Go 캐시를 쓰려고 go와 make 명령은 샌드박스 밖에서 실행했다.
- 골든 파일(`pkg/app/testdata`)은 이 브랜치에서 바뀌지 않았다.

---

## 2. 실행한 명령과 결과

| 명령 | 결과 | 수치 |
| --- | --- | --- |
| `go test -count=1 ./x/stablenet/... ./pkg/chains/...` | EXIT=0 | `ok` 패키지 15개, `FAIL` 0줄, 테스트 없는 패키지 7개 |
| `go test -count=1 -v ./pkg/app -run 'TestGolden\|StableNet\|WBFT\|Wbft\|TestSchemaSnapshot'` | EXIT=0 | PASS 8건, SKIP 3건, FAIL 0건 |
| `go vet ./...` | EXIT=0 | 출력 없음 |
| `GOTOOLCHAIN=go1.26.8 make lint` | EXIT=0 | `0 issues.` |
| `git diff --exit-code origin/main...HEAD -- pkg/app/testdata` | EXIT=0 | 골든 변경 없음 |

`pkg/app`에서 통과한 테스트는 아래 8건이다.

```
--- PASS: TestSchemaSnapshot (0.54s)
--- PASS: TestNativeBalancesMatchChainStableNet (1.12s)
--- PASS: TestStableNetGovernanceEvents (0.80s)
--- PASS: TestExecutionControlRequiresPreparedExactAnchorAndStableNet (0.00s)
--- PASS: TestWBFTFeatureOnNonWBFTChain (1.63s)
--- PASS: TestGoldenKeyspace (0.37s)
--- PASS: TestGoldenKeyspaceStableNet (0.33s)
--- PASS: TestGoldenKeysHaveRegisteredOwners (0.00s)
```

SKIP 3건은 환경 변수가 없어서 건너뛴 기존 조건부 테스트다.

| 테스트 | 건너뛴 이유 |
| --- | --- |
| `TestExecutionAppFrozenWBFTIPCReorgRestartAndLostACK` | `INDEXER_TEST_POSTGRES` 없음 |
| `TestLiveStableNetIdentity` | `INDEXER_LIVE_RPC` 없음 |
| `TestLiveStableNet` | `INDEXER_LIVE_RPC` 없음 |

---

## 3. 뮤턴트 시험

리팩토링이라 실패하는 RED는 없다. 대신 안전망이 실제로 변경을 잡는지 뮤턴트로 확인했다. 원본은 스크래치 디렉터리에 복사해 두고, 시험 뒤 복원했다.

| 뮤턴트 | 실행한 테스트 | 결과 |
| --- | --- | --- |
| M1: `ParseWBFTExtraBytes`에서 `BlockHash: common.Hash{}` | `./x/stablenet/consensus -run TestParseWBFTExtra` | `TestParseWBFTExtraCharacterization` FAIL |
| M1 같은 변경 | `-run TestParseWBFTExtraBytesMatchesHeader` | PASS(이 테스트로는 못 잡음) |
| M2: `ParseWBFTExtra` 위임 줄의 해시를 `common.Hash{}`로 | `./x/stablenet/consensus -run TestParseWBFTExtra` | 특성화 테스트와 `MatchesHeader` 둘 다 FAIL |
| M3: `wbft.go:80`의 해시를 `b.Model.ParentHash`로 | `./x/stablenet/...`, `./pkg/app` 골든 | `x/stablenet` 통과, `TestGoldenKeyspaceStableNet` FAIL |
| M4: `wbft.go:80`의 시각을 `0`으로 | `./x/stablenet/features/...`, `./pkg/app` 골든 | `features` 통과, `TestGoldenKeyspaceStableNet` FAIL |

M1의 실패 출력 일부다.

```
expected: "n=25 hash=0xdcc1088cecefad71dd84d07acfb4909f5c93d04dde89f9123337c87118df8cb8 randao=09 ..."
actual  : "n=25 hash=0x0000000000000000000000000000000000000000000000000000000000000000 randao=09 ..."
```

---

## 4. nil `Number` 동작 비교

`ParseWBFTExtra(&types.Header{})`를 임시 테스트로 두 버전에서 실행했다. 옛 버전은 `origin/main`의 `parser.go`와 특성화 테스트 파일로 잠시 바꿔 돌렸다.

| 버전 | 결과 |
| --- | --- |
| `origin/main` | `err: header extra data is empty` |
| `6609dda` | `runtime error: invalid memory address or nil pointer dereference` |

운영 경로의 호출자는 없다. 자세한 판단은 `review-e3.md` 5장 minor 1에 있다.

---

## 5. 정리 확인

- 임시 테스트 파일 `zz_tmp_review_test.go`는 지웠다.
- 뮤턴트를 넣은 `parser.go`와 `wbft.go`는 원본으로 되돌렸다.
- 시험마다 `git status --short`가 비어 있는 것을 확인했다.
- 실행하지 않은 것: `make test-ci-short`, `make test-chain CHAIN=stablenet`, `make test-race`. 새 동시성 코드가 없어 race 반복은 필요 없다.
