# P6-11 리뷰: 스냅샷과 외부 RPC 분리

## 판정

**그대로 머지할 수 있다.** 나눈 경로의 답은 `extensions.snapshot`을 빼면 나누지 않은 경로와 같았다. 코드 결함은 찾지 못했다. 아래 1번의 시험 보강을 권한다. 나머지는 낮은 순위다.

## 확인한 방법

worktree의 코드는 바꾸지 않았다. 추가 시험과 변이는 모두 `go test -overlay`로 넣었다.

- 중첩 fragment, 두 부분이 함께 쓰는 fragment, 루트와 안쪽의 directive를 섞은 문서를 생성했다. 노드 상태 3가지마다 유효한 문서 1,500개를 비교했고 모두 같았다.
- 주소마다 다른 값을 내는 가짜 노드로도 같은 비교를 했다.
- 널이 될 수 없는 DB 필드의 실패, 여러 operation, introspection을 따로 비교했고 같았다.
- 무작위 시간 상한을 건 요청 300개를 `-race`로 돌렸다. race는 없었고 열린 snapshot도 남지 않았다.
- `scripts/test-postgres.sh` 시험과 `pkg/app` 전체 시험은 다시 돌리지 않았다.

코드로 확인한 내용은 다음과 같다.

- REST는 노드 proxy가 없는 handler를 따로 쓴다(`pkg/api/chain_api.go`의 `newREST`). 그래서 답이 바뀌지 않는다.
- proxy가 없으면 노드 필드가 schema에 없고 `addressOverview`도 미루지 않는다.
- `extensions.snapshot.height`는 snapshot 안에서 읽는다. 실행 수집의 공개 transaction이 높이 값을 함께 쓴다(`pkg/storage/postgres/exec_publish.go`).
- 확장 필드에는 노드 호출이 없다.

## 발견

### 1. [중] 주소가 섞이는 결함을 시험이 잡지 못한다

`resolvers_address.go`의 `nodeRead`에서 `address`를 빼도 새 시험이 모두 통과한다. 이 변이는 한 요청의 두 주소가 같은 값을 받게 만든다. 가짜 노드(`node_split_test.go`)가 모든 주소에 `0x10`을 답하기 때문이다. 답을 요청 주소에 따라 다르게 하고 두 주소의 overview를 함께 고른 문서를 넣으면 잡힌다. 넣어서 확인했다. 현재 코드는 맞다.

### 2. [하] 그 밖에 살아남은 변이

변이 26개 가운데 10개가 살아남았다. 1번의 것을 빼면 다음과 같다.

| 변이 | 뜻 | 보강 방법 |
|---|---|---|
| `deferred` 판정에서 `rpcProxy != nil` 삭제 | proxy 없는 답에 `extensions`가 붙는다 | proxy 없는 handler로 `currentBalance`를 고른 문서 |
| `database.Data == nil`의 조기 반환 삭제 | 노드 쪽 오류가 답에 더 붙는다 | `blocksByTimeRange(fromTime: "x", ...)`와 실패하는 노드 필드. 넣으면 잡힌다 |
| 높이를 `context.Background()`로 읽기 | 높이가 snapshot 밖에서 나온다 | snapshot context인지 store에서 확인 |
| `fill`의 `ctx.Err` 확인 삭제 | 끝난 요청이 노드에 더 묻는다 | overview 문서에서 잠시 기다린 뒤 노드 요청 수 확인 |
| 두 부분 사이의 `ctx.Err` 확인 삭제 | 위와 같다 | DB 부분이 끝날 때 context를 취소 |
| `resolveDeferrable`의 lock 삭제 | 버려진 해석기와의 race | 시험하기 어렵다. 남겨도 된다 |
| operation 이름 무시 | 다른 operation을 기준으로 나눈다 | operation이 둘인 문서 |

`node.Data == nil` 분기 삭제와 `eachField`의 `seen` 공유는 결과가 같은 변이로 판단했다.

`ctx.Err` 확인이 중요한 이유는 `rpcproxy`의 `load`가 context를 보기 전에 노드 요청을 시작하기 때문이다. 이 점은 코드로 확인했고 실행하지는 않았다.

### 3. [하] DB 필드를 읽지 않는 query도 snapshot을 잡는 경우가 있다

`{ __typename liveBalance(...) }`는 snapshot을 잡고 `extensions.snapshot.height`를 붙인다. `{ latestHeight @include(if: false) liveBalance(...) }`도 같다. 실행으로 확인했다. rewind 중에는 이 query가 전처럼 오류다. 그러므로 회귀는 아니다. 고친다면 `splitNodeFields`에서 `__typename`을 DB 필드로 세지 않는 정도다.

### 4. [하] 높이 읽기 실패는 조용히 지나간다

`executeSplit`은 `GetLatestHeight`의 모든 오류를 버린다. 주석은 높이가 아직 없는 store만 말한다. 저장소 실패 때도 `extensions.snapshot`만 빠지고 로그가 남지 않는다. `port.ErrNotFound`가 아닌 오류는 한 번 기록하면 된다.

### 5. [하] `docs/API.md`가 `tokenBalances`의 예외를 말하지 않는다

새 절은 snapshot을 닫은 뒤에 묻는 필드만 적는다. `tokenBalances`가 snapshot 안에서 token metadata를 노드에 물을 수 있다는 점은 `CLAUDE.md`와 진행 기록에만 있다. 이 동작은 이번 변경 전부터 있었다.

## 반영

1번, 2번, 4번, 5번을 반영했다. 3번은 그대로 두었다. 4번만 동작이 바뀐다. 높이 읽기가 `port.ErrNotFound`가 아닌 오류로 실패하면 경고를 한 번 남긴다. 답은 전과 같다. 끝난 요청의 오류는 남기지 않는다.

| 변이 | 잡는 시험 |
|---|---|
| `nodeRead`의 `address` 삭제 | `TestSplitKeepsAddressesApart`, `TestSplitAnswersAsWithoutTheSplit` |
| `rpcProxy != nil` 삭제 | `TestSplitWithoutProxy` |
| `database.Data == nil` 조기 반환 삭제 | `TestSplitFailedDatabasePartAsksNothing` |
| 높이를 `context.Background()`로 읽기 | `TestSplitAnswerSnapshotHeight`, `TestSplitAnswersAsWithoutTheSplit` |
| `fill`의 `ctx.Err` 확인 삭제 | `TestSplitEndedRequestAsksNoFurtherValue` |
| 두 부분 사이의 확인 삭제 | `TestSplitEndedBetweenThePartsRunsNoNodePart` |
| `resolveDeferrable`의 lock 삭제 | `TestSplitResolversCollectConcurrently`(`-race`) |
| operation 이름 무시 | `TestSplitByTheNamedOperation` |
| 모든 높이 오류를 기록 | `TestSplitLogsAFailedHeightRead` |

살아남은 것은 결과가 같은 변이 2개뿐이다. `ctx.Err` 확인 2개는 `fill`과 `executeSplit`을 직접 호출해 시험한다. proxy는 끝난 요청의 노드 요청을 따로 시작하므로, 노드에 도착한 요청 수를 세는 방식은 결과가 일정하지 않다.

`pkg/api/graphql/...`의 `-race`, `go vet`, `golangci-lint` 0건, `check_docs.py`를 확인했다. 새 동시성 시험은 `-race -count=200`을 `GOMAXPROCS=1`과 기본값에서 통과했다.
