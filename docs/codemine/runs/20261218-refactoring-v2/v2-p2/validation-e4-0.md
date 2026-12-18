# V2-P2-e4 E4-0 검증

## 1. 결론

지정한 검증 명령이 모두 통과했다. 실패는 0건이다.

- 대상: 브랜치 `test/aa-feature-golden`, main `b29b71f` 위의 `e76d1a8`(테스트)과 `9943143`(문서)이다.
- 환경: 로컬 Go는 `go1.26.12 darwin/arm64`다. lint만 `GOTOOLCHAIN=go1.26.8`로 돌렸다.
- Go 캐시를 쓰려고 go와 make 명령은 샌드박스 밖에서 실행했다.
- 로그는 `$TMPDIR/v2-p2-e4-0-review-*.log`에 남겼다.

---

## 2. 실행한 명령과 결과

| 명령 | 결과 | 수치 |
| --- | --- | --- |
| `go build ./...` | EXIT=0 | - |
| `go vet ./internal/features/aa/ ./pkg/chains/evm/` | EXIT=0 | 출력 없음 |
| `GOTOOLCHAIN=go1.26.8 make lint` | EXIT=0 | `0 issues.` 첫 시도에 끝났다(잠금 대기 없음) |
| `go test -count=1 ./internal/features/aa/... ./pkg/chains/evm/... ./pkg/fetch/... ./pkg/core/gethconv/...` | EXIT=0 | 아래 표 |
| `go test -count=1 ./pkg/app -run 'TestGolden\|TestSchemaSnapshot\|TestMethodsStayServed'` | EXIT=0 | 통과 5, 실패 0, 건너뜀 0 |
| `go test -count=10 -run 'TestHandleBlockGolden\|TestGethViewDiffersFromModel' ./internal/features/aa/` | EXIT=0 | 각 테스트 10/10 통과, `--- FAIL` 0줄 |
| `go test -count=10 -run TestDecodeMatchesGoEthereum ./pkg/chains/evm/` | EXIT=0 | - |

단위 테스트의 패키지별 수치다. `-json` 출력에서 하위 테스트를 포함해 셌다.

| 패키지 | 통과 | 실패 | 건너뜀 |
| --- | --- | --- | --- |
| `internal/features/aa` | 5 (최상위 2, 하위 3) | 0 | 0 |
| `pkg/chains/evm` | 32 | 0 | 0 |
| `pkg/fetch` | 174 | 0 | 1 |
| `pkg/core/gethconv` | 테스트 파일 없음 | - | - |

`pkg/fetch`의 건너뜀 하나는 `TestProcessBalanceTracking`이다. 이번 변경 전부터 있던 건너뜀이다.

`pkg/app` 결과는 다음과 같다.

```
--- PASS: TestSchemaSnapshot (0.10s)
--- PASS: TestMethodsStayServed (0.05s)
--- PASS: TestGoldenKeyspace (0.36s)
--- PASS: TestGoldenKeyspaceStableNet (0.20s)
--- PASS: TestGoldenKeysHaveRegisteredOwners (0.00s)
ok  	github.com/0xmhha/indexer-go/pkg/app	1.597s
```

---

## 3. RED 증거

E4-0은 특성화 단계다. 새 테스트는 옛 코드에서 통과해야 한다(설계 B조합 없음). 대신 운영 코드를 임시로 바꿔 테스트가 회귀를 잡는지 확인했다. 변이 13개의 표와 해석은 `review-e4-0.md` 4장에 있다.

- 잡힌 변이: 10개(M1~M4, G4~G9).
- 골든이 놓친 변이: 3개(G1, G2, G3). G3은 `pkg/app`의 `TestConfiguredEntryPoints`, `TestMultiChainEntryPoints`가 잡았다.
- 매 변이 뒤 `git checkout -- <파일>`로 되돌렸고 `git status --porcelain`이 비어 있었다.
- 리뷰 F1의 테스트 보강안도 임시로 적용해 확인했다. 골든은 그대로 통과했고, G2를 얹자 실패했다. 확인 뒤 되돌렸다.

---

## 4. 검증하지 않은 범위

- `make test-ci-short`는 지시에 따라 돌리지 않았다. 진행 기록의 실행 결과(`progress-e4-0.md` 3장)를 다시 확인하지 않았다.
- `make test-postgres`와 `TestPostgresMatchesPebble`은 돌리지 않았다. PostgreSQL 컨테이너가 필요하다.
- 새 동시성 코드가 없어 `-race -count=200` 게이트는 해당이 없다.
- `make test-examples`는 돌리지 않았다. 이 단계는 공개 API를 바꾸지 않는다.
