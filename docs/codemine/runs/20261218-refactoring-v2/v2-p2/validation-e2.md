# V2-P2-e2 검증

## 1. 결론

지정한 검증 명령이 모두 통과했다. 실패는 0건이다.

- 대상: 브랜치 `refactor/systemcontracts-model-receipts`를 main `50fc3bf` 위로 rebase한 상태다. 코드 커밋은 `0984c7e`, `0ecea91`이다.
- 환경: 로컬 Go는 `go1.26.12 darwin/arm64`이다. lint만 `GOTOOLCHAIN=go1.26.8`로 돌렸다.
- Go 캐시를 쓰려고 go와 make 명령은 샌드박스 밖에서 실행했다.

---

## 2. 실행한 명령과 결과

| 명령 | 결과 | 수치 |
| --- | --- | --- |
| `go build ./...` | EXIT=0 | - |
| `go vet ./...` | EXIT=0 | - |
| `GOTOOLCHAIN=go1.26.8 make lint` | EXIT=0 | `0 issues.` |
| `make test-ci-short` | EXIT=0 | `ok` 패키지 121개, `FAIL` 0줄, 테스트 없는 패키지 46개 |
| `make test-chain CHAIN=stablenet` | EXIT=0 | `ok` 패키지 11개, `FAIL` 0줄, 테스트 없는 패키지 7개, `(cached)` 0건, 바이너리 빌드 통과 |
| `go test -count=1 -run '^(TestGoldenKeyspace\|TestGoldenKeyspaceStableNet)$' ./pkg/app -v` | EXIT=0 | 아래 출력 |
| `betterleaks git . --log-opts="main..HEAD"` | EXIT=0 | `no leaks found`, 약 19.87 KB 검사 |

`make test-ci-short`는 `go test -short -count=1 -timeout=10m ./...`를 실행한다. 이 변경과 관련된 패키지 결과는 아래와 같다.

```
ok  	github.com/0xmhha/indexer-go/pkg/app	335.018s
ok  	github.com/0xmhha/indexer-go/x/stablenet/features/systemcontracts	1.083s
ok  	github.com/0xmhha/indexer-go/x/stablenet/systemcontracts	11.502s
ok  	github.com/0xmhha/indexer-go/x/stablenet/systemcontracts/api	1.483s
```

골든 키 공간 테스트 출력이다.

```
=== RUN   TestGoldenKeyspace
--- PASS: TestGoldenKeyspace (1.13s)
=== RUN   TestGoldenKeyspaceStableNet
--- PASS: TestGoldenKeyspaceStableNet (1.07s)
PASS
ok  	github.com/0xmhha/indexer-go/pkg/app	2.915s
```

`make test-chain CHAIN=stablenet`에는 `x/stablenet/bundle`(e2e 포함)이 들어 있고 통과했다.

---

## 3. 특성화 증거(RED 동치)

리팩토링이므로 실패하는 RED는 없다. 대신 골든이 옛 코드의 출력이라는 것을 다시 확인했다. 각 조합은 `go test -count=1 -run '^TestHandleBlockGolden$' ./x/stablenet/features/systemcontracts/ -v`로 돌렸다.

| 조합 | 핸들러 | 테스트 | 결과 |
| --- | --- | --- | --- |
| A | `0984c7e`(`b.GethReceipts`) | `0984c7e`(geth 영수증 채움) | PASS |
| B | `0984c7e`(`b.GethReceipts`) | HEAD(모델 영수증만) | FAIL |
| C | HEAD(`b.Receipts`) | HEAD(모델 영수증만) | PASS |

조합 A와 B는 `git checkout 0984c7e -- <파일 4개>`로 만들었다. 끝난 뒤 `git checkout HEAD -- <파일 4개>`로 되돌렸고 `git status --short`가 비어 있는 것을 확인했다.

---

## 4. 검증하지 않은 것

- `make test-race`, `make test-postgres`, `make test-examples`, `make test-chain CHAIN=arc`는 돌리지 않았다. 작업 지시 범위 밖이다. 이 변경은 동시성 코드를 더하지 않았고 저장 형식도 바꾸지 않았다.
- `-short` 없이 도는 긴 테스트는 `make test-ci-short`에서 건너뛰었다. Skip 수는 `-v` 없이 돌려 세지 않았다.
- `TestGoldenKeyspaceStableNet` 시나리오에 WBFT 헤더나 `0x16` 트랜잭션이 시스템 컨트랙트 로그를 내는지는 확인하지 않았다.
- 실제 StableNet 노드에서 인덱싱해 보지는 않았다. 노드 실행은 HOLD 범위다.
