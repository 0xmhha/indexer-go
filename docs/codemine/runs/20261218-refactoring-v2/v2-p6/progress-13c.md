# P6-13 셋째 단계: 조립의 동작 수정

둘째 단계(`progress-13b.md`)에서 그대로 둔 동작을 고친다.

## 1. 바꾼 것

- 체인이 새 저장소로 다시 뜨면 이전 핸들러를 캐시에서 먼저 빼고 닫은 뒤 새로 만든다. 만들기가 실패하거나 panic해도 닫힌 핸들러가 남지 않는다.
- `chainSpec.build`는 도중에 panic하면 먼저 만든 핸들러를 닫고 panic을 그대로 넘긴다.
- 체인 라우트의 오류 문구를 상수로 모으고 500에 맞는 문구를 따로 뒀다. 원인은 기존처럼 로그에만 남긴다.
- `graphql.Handler.PlaygroundHandlerAt(endpoint)`를 추가하고 `html/template`로 그린다. 단일 체인은 설정한 GraphQL 경로, 체인은 `/chains/{id}/graphql`을 준다. `PlaygroundHandler()`는 기본 경로를 쓰는 형태로 남긴다.
- `Server.Stop`은 이벤트 허브만 한 번 멈춘다. 나머지 정리는 두 번 불러도 되는 것들이다. 호출마다 자기 context 안에서 HTTP 서버 종료를 기다린다.
- `docs/API.md`에 멀티체인에서 RPC 프록시 필드가 비활성임을 썼다.

## 2. 클라이언트에 보이는 차이

| 상황 | 이전 | 이후 |
|---|---|---|
| 체인 핸들러를 만들 수 없음(500)의 본문 | `{"error":"chain not found"}` | `{"error":"chain API is unavailable"}` |
| 다시 만들기 실패 뒤 체인이 이전 저장소로 돌아옴 | 닫힌 핸들러 사용, 구독은 503 | 새로 만든 핸들러 |
| `/chains/{id}/playground`의 endpoint | `'/graphql'` | `"/chains/{id}/graphql"` |
| 사용자 지정 GraphQL 경로의 playground | `'/graphql'` | 설정한 경로 |

playground의 endpoint 문자열은 이제 큰따옴표로 나온다. 알 수 없는 체인의 404, 실행 중이 아닌 체인의 503, panic 응답(본문 없는 500)은 그대로다. 스키마 스냅샷은 바뀌지 않았다.

## 3. 테스트

새 파일 `pkg/api/assembly_failures_test.go`에 실패 동작 테스트를 뒀다. 고정 테스트는 고친 동작에 해당하는 기댓값만 바꿨다.

- `TestAssemblyFailedRebuildKeepsClosedHandlers`는 `TestAssemblyFailedRebuildDropsClosedHandlers`로 바꿨다.
- `TestAssemblyHandlerCannotBeBuilt`의 500 본문.
- `TestAssemblyRoutesAnswer`, `TestAssemblyCustomPaths`의 playground endpoint.

## 4. 검사

| 검사 | 결과 |
|---|---|
| `gofmt -l pkg/api` | 출력 없음 |
| `go vet ./...`, `go build ./...` | 통과 |
| `go test -race -count=1 ./pkg/api/...` | 통과 |
| 새 동시성·수명 테스트 `-race -count=200`, `GOMAXPROCS=1`과 기본값 | 통과 |
| `go test -count=1 ./pkg/app -run 'MultiChain\|Multichain\|API\|Schema\|Playground\|Subscription'` | 통과 |
| `GOTOOLCHAIN=go1.26.8 make lint` | 0 issues |
| `make check-ast` | 새 위반 0 |
| `python3 -B scripts/check_docs.py` | 오류 0 |

`go test -overlay` 변이 12개 중 10개를 잡았다. 남은 2개 중 하나는 유효한 체인 id에서 결과가 같다(`url.PathEscape` 제거). 다른 하나는 나머지 정리를 `Once` 없이 부르는 변이였고, 중복 코드라는 뜻이어서 `Once`를 지웠다.

## 5. 확인하지 않은 것과 남은 것

- PostgreSQL 저장소, 전체 테스트 묶음, SLO 테스트는 돌리지 않았다.
- 브라우저에서 playground를 열어 보지 않았다. playground는 `subscriptionEndpoint`를 주지 않는다. 구독 경로는 `/graphql/ws`라서 playground의 구독이 연결되는지 확인이 필요하다.
- GraphQL 경로에 `Accept: text/html`로 들어오는 별도 화면(`request.go`)은 손대지 않았다. 이 화면의 구독 주소는 `/subscriptions`다.
- 읽기 예약 실패의 503 본문은 여전히 `chain is not running`이다.
- 단일 체인의 생성자가 panic하면 이벤트 허브와 rate limiter의 고루틴은 정리하지 않는다. 기동이 실패하는 경로다.
- `pkg/api` 전체에 `goleak.VerifyTestMain`을 걸면 서버를 멈추지 않는 기존 테스트 때문에 실패한다. 걸지 않았다.

## 6. 리뷰 뒤에 바꾼 것

`review-13c.md`의 지적 가운데 N1, N2, N3, E1을 고쳤다.

- 서버를 멈춘 뒤에 온 체인 요청은 핸들러를 만들지 않고 503으로 답한다. 전에는 핸들러를 새로 만들었고 아무도 닫지 않았다(`TestStoppedServerBuildsNoChainHandlers`).
- playground 테스트가 이스케이프한 endpoint를 직접 비교한다.
- playground 템플릿은 한 번만 파싱한다. 응답 쓰기 실패는 debug 로그로 남긴다.
- `docs/API.md`에 503이 나는 경우를 덧붙이고, `Stop`의 주석을 실제 동작에 맞췄다.

E2부터 E5는 전부터 있던 동작이고 이번 범위가 아니다.
