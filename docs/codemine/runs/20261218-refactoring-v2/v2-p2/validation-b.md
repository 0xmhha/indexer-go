# V2-P2-b validation

검증 대상은 `refactor/known-tokens-per-profile`의 HEAD `85357a83`이다. 기준은 `e06b2506`(#323)이다.
로컬 Go는 `go1.26.12`이고 lint는 `GOTOOLCHAIN=go1.26.8`로 돌렸다.
Go 캐시와 Docker를 샌드박스 안에서 쓸 수 없어 go, make, docker, git fetch는 샌드박스 밖에서 실행했다.

## 1. 결과 표

| 명령 | 결과 |
| --- | --- |
| `go build ./...` | EXIT=0 |
| `go vet ./...` | EXIT=0 |
| `GOTOOLCHAIN=go1.26.8 make lint` | `0 issues.` |
| `go test -count=1 -short ./pkg/app/ ./pkg/chains/... ./pkg/storage/... ./internal/storage/... ./x/stablenet/...` | EXIT=0. `ok` 18개, FAIL 0개. `pkg/app` 196.5초 |
| `scripts/test-postgres.sh ./pkg/app -run 'KnownToken\|TokenMetadata\|Bootstrap\|NativeCoin' -v` | EXIT=0. 최상위 PASS 9개, FAIL 0개, SKIP 0개 |
| `scripts/test-postgres.sh ./pkg/storage/postgres -run '...KnownTokensComeFirst...' -v` | PASS 4개 (§3) |
| `go test -race -count=3 ./pkg/app -run '<새 테스트 2개>'` | ok |
| `go test -count=2` 새 테스트 5개(`pkg/app`, `pkg/chains/evm`, `x/stablenet`, `pkg/storage`) | 모두 ok |
| `git fetch origin` 뒤 `git merge-tree --write-tree origin/main HEAD` | EXIT=0, 충돌 없음, 트리 `db893f26` |

## 2. PostgreSQL 앱 테스트

스크립트를 먼저 읽었다. 이름이 고유한 컨테이너와 라벨 붙은 볼륨을 만들고 `trap`으로 지운다. `fsync=on`이다.
통과한 최상위 테스트는 다음 9개다.

```
--- PASS: TestBootstrapStepsIngestRole (2.03s)
--- PASS: TestBootstrapStepsAPIRole (0.81s)
--- PASS: TestBootstrapStepsMultiChainRole (0.07s)
--- PASS: TestCheckpointBootstrapToolThenExecutionPublication (1.78s)
--- PASS: TestMultiChainKnownTokensStayWithTheirChain (1.34s)
--- PASS: TestManagedFeedAppReorgToMissingBootstrap (10.04s)
--- PASS: TestManagedFeedRestartFromBootstrapCursor (5.11s)
--- PASS: TestTokenMetadataWithUnansweredCallsIsNotKept (0.00s)
--- PASS: TestStableNetNativeCoinTokenMetadata (2.64s)
ok  	github.com/0xmhha/indexer-go/pkg/app	26.769s
```

실행 뒤 `docker ps -a`에 `indexer-test-postgres` 컨테이너가 0개였다. 라벨 `com.0xmhha.indexer.test=postgres` 볼륨도 0개였다.

## 3. PostgreSQL 저장소 테스트

```
--- PASS: TestTokenMetadataFetched (2.53s)
--- PASS: TestKnownTokensComeFirst (6.23s)
--- PASS: TestRepositoriesDoNotTouchPool (0.03s)
--- PASS: TestStoreMethodSetUnchanged (0.00s)
ok  	github.com/0xmhha/indexer-go/pkg/storage/postgres	10.220s
```

## 4. RED 재현

`git checkout 3c6c24dc -- pkg internal x`로 구현 전 코드를 놓고 새 테스트를 돌렸다. 끝난 뒤 `git checkout HEAD -- pkg internal x`로 되돌렸다.

- `TestMultiChainKnownTokensStayWithTheirChain`: FAIL. 단언 6개 실패. 두 체인 모두 `"Test Token"`, `"TT"`, `18`이었다.
- `TestStableNetNativeCoinTokenMetadata`: PASS. 구현 전에도 같은 값이므로 특성화 테스트로서 맞다.

## 5. 변이

| 번호 | 변이 | 돌린 테스트 | 결과 |
| --- | --- | --- | --- |
| 1 | 첫 맵을 모든 체인에 주입 | `pkg/app` 알려진 토큰 테스트 | FAIL (잡힘) |
| 2 | API 역할이면 주입 생략 | `pkg/app` 토큰·부트스트랩 테스트(Pebble), `TestAPIProcess*`(PostgreSQL) | PASS (살아남음) |
| 3 | 프로필이 맵을 복사하지 않음 | `TestWithKnownTokens` | FAIL (잡힘) |
| 4 | `known_tokens`를 `storage_complete` 뒤로 | `pkg/app` 토큰·부트스트랩 테스트 | `TestBootstrapStepsIngestRole`만 FAIL |
| 5 | `DescribeToken`이 known 맵 무시 | `pkg/app`, `pkg/storage` | FAIL 3개 (잡힘) |
| 6 | 저장소가 못 받으면 `nil` 반환 | `pkg/app` 토큰·부트스트랩 테스트 | PASS (살아남음) |

변이마다 `git checkout -- <file>`로 되돌렸다. 마지막 `git status --short`는 빈 출력이었다.

## 6. merge-tree

`origin/main`은 `c8a8c867`(#324)이다. 이 브랜치 기준보다 `CLAUDE.md` 1줄과 `docs/codemine` 문서 2개가 더 바뀌었다.
`#324`가 고친 `CLAUDE.md` 줄은 PostgreSQL 항목이다. 이 브랜치가 고친 117, 118줄과 다르다.
`git merge-tree --write-tree origin/main HEAD`는 EXIT=0이고 충돌 표시가 없다.
합친 트리의 `CLAUDE.md`에 `KnownTokenProfile`이 2번 남아 있다.

## 7. 돌리지 않은 것

- `make test-ci-short`, `make test-chain`, `make test-examples`는 다시 돌리지 않았다. 구현자 기록(`progress-b.md`)에 있다.
- `GOMAXPROCS=1`, `-count=200`은 돌리지 않았다. 새 동시성 코드가 없다.
- `make check-ast`는 돌리지 않았다.
