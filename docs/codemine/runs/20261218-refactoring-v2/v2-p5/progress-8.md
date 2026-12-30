# V2-P5 진행: P5-8 `feature.Service`와 `dex.orderbook` 이전

## 바뀐 것

- `pkg/feature/service.go`에 `Service`, `ServiceDeps`, `ServiceRegistrar`, `ServiceOnly`, `NamedService`, `RegisterServices`를 더했다. `Pipeline.Services()`가 등록된 서비스를 돌려준다. 서비스 이름은 기능 이름이다.
- `dex.orderbook`의 `Register`가 `orderbook.Runner`를 등록한다. 지금까지 App이 하던 시작 절차를 `Runner.Start`가 그대로 한다.
- 전역 `attached` map과 `Attach`, `Lookup`, `detach`를 없앴다.
- GraphQL 확장은 `Extension.Service(name)`으로 서비스를 얻는다. 연결은 `HandlerOptions.Services`, `api.ServerOptions.Services`, `api.ChainServices`로 한다.
- `pkg/app/orderbook.go`를 `services.go`로 바꿨다. bootstrap 단계 이름 `order_book`과 release 단계 이름 `orderbook`은 그대로다.
- `orderbook` 패키지의 책, 조정, actor 코드는 바꾸지 않았다.

## 설계 결정과 이유

| 결정 | 이유 |
| --- | --- |
| `api` 역할은 `ServiceOnly` 기능만 등록한다 | 이 역할은 pipeline을 만들지 않는다. 다른 기능의 `Register`를 부르면 처리기 준비가 읽기 전용 프로세스에서 돈다 |
| `RegisterServices`는 `Requires`를 검사하지 않는다 | 전에도 `api` 프로세스는 `dex.pools`를 켰는지 보지 않았다 |
| `RegisterServices`는 오류를 감싸지 않는다 | `api` 프로세스의 시작 오류 문구를 그대로 둔다 |
| 색인하는 역할은 `Pipeline.Services()`를 쓴다 | 서비스와 처리기를 함께 가진 기능도 등록된다 |
| 서비스 조회는 chain의 App에 묶는다 | 전에는 chain의 저장소로 찾았다. 닫힌 chain의 서비스는 nil이다 |
| 실행 중인 서비스 목록은 mutex로 지킨다 | multichain에서 chain이 닫히는 동안 API 요청이 읽을 수 있다. 전에는 `sync.Map`이 이 일을 했다 |
| `ServiceDeps`는 네 필드다 | 오더북이 지금 쓰는 것만 넣었다 |
| `OnService`는 이름을 받지 않는다 | 다른 기능의 서비스를 이름으로 가릴 수 없고 `/version`에는 기능 이름만 나온다. plan.md §5.6의 `OnService(name, svc)`와 다르다 |
| 기능 하나에 서비스 하나다 | 두 번째 등록은 `Build`와 `RegisterServices`의 오류다 |
| pipeline이 없는 프로세스도 기본값을 읽는다 | 기본으로 켜진 `ServiceOnly` 기능이 `all` 역할과 같이 시작해야 한다. 등록되지 않은 override 이름은 여전히 거부하지 않는다 |

처리기와 서비스를 함께 가진 기능의 서비스는 `api`와 `source.feed` 프로세스에서 시작하지 않는다. 그 프로세스에서는 `Register`를 부르지 않는다.
`Register` 없이는 어느 기능에 서비스가 있는지 알 수 없어서, 등록하지 않은 기능을 알리는 로그는 넣지 않았다.

`api` 프로세스에서는 설정 해석이 저장소 지원 검사보다 먼저다. 두 저장소 드라이버가 모두 DEX를 지원해서 오류 문구가 달라지는 조합은 없다.

## RED

리팩토링이라 동작이 실패하는 RED는 없다. 두 가지를 먼저 했다.

동작을 고정하는 테스트를 변경 전 코드에서 통과시켰다. PostgreSQL에서도 통과했다.

```text
--- PASS: TestOrderBooksOfEachChain
--- PASS: TestOrderBooksInAPIProcess
--- PASS: TestOrderBookStartupErrors
```

새 계약을 쓰는 테스트는 변경 전 코드에서 build가 실패했다.

```text
internal/features/dex/orderbook/feature_test.go:49:17: undefined: Runner
pkg/feature/service_test.go:16:50: undefined: feature.ServiceDeps
pkg/app/feature_service_test.go:169:20: app.service undefined
```

## GREEN

```text
ok  pkg/feature, pkg/feature/featuretest, internal/features/dex/..., pkg/api/graphql, internal/multichain, pkg/chains
ok  pkg/app (-run OrderBook|Dex|DEX|Version|Release|Shutdown|Bootstrap|Role|Multichain|Golden|Snapshot|Services)
ok  pkg/app on PostgreSQL (같은 -run에서 Golden, Snapshot을 빼고 APIProcess를 더함)
```

- `TestRunner`와 `TestServiceSetClose`는 `-race -count=200`을 기본 설정과 `GOMAXPROCS=1`에서 각각 통과했다.
- `make check-ast`는 새 위반이 0건이다. `check_docs.py`와 lint도 통과했다.
- 상한 파일, 예외 목록, AST baseline, API snapshot은 바꾸지 않았다.

## 리뷰 뒤 더한 테스트

각 테스트는 해당 코드를 일부러 바꾸면 실패하는 것을 확인했다.

| 바꾼 코드 | 실패한 테스트 |
| --- | --- |
| root 서버가 서비스를 넘기지 않음 | `TestOrderBooksAtTheRoot` |
| 모두 시작한 뒤에야 목록에 넣음 | `TestFailedServiceStart` |
| `enabled: false`를 무시함 | `TestServicesWithoutPipeline` |
| 기본값을 읽지 않음 | `TestServicesWithoutPipeline` |
| 노드 오류를 그대로 넘김 | `TestServiceNodeErrorsArePublic` |
| 시장을 읽은 뒤에 bus를 구독함 | `TestRunnerFollowsBeforeLoading` |
| chain의 서비스 조회를 처음 것으로 고정함 | `TestOrderBooksOfEachChain` |

```text
--- FAIL: TestOrderBooksAtTheRoot
    "order books are not enabled (features.dex.orderbook)"
--- FAIL: TestFailedServiceStart
    expected: []string{"test.probe"}, actual: []string(nil)
--- FAIL: TestServiceNodeErrorsArePublic
    Should be in error chain: *rpcproxy.NodeError
--- FAIL: TestRunnerFollowsBeforeLoading
    Condition never satisfied
```

main `e7d706eb` 위로 옮긴 뒤의 결과는 다음과 같다.

```text
ok  pkg/feature/..., internal/features/dex/..., pkg/api/..., internal/multichain, pkg/chains
ok  pkg/app (-run OrderBook|Dex|DEX|Version|Release|Shutdown|Bootstrap|Role|Multichain|Golden|Snapshot|Service|MCP)
ok  pkg/app on PostgreSQL (-run TestOrderBooksInAPIProcess|TestAPIProcess|Role|TestFailedService|TestService)
```

`TestRunner`와 `TestRunnerFollowsBeforeLoading`은 `-race -count=200`을 통과했다. lint는 0건이고 `make check-ast`의 새 위반은 0건이다.

## 바꾼 기존 테스트

없앤 함수와 App 필드를 쓰던 곳만 바꿨다.

- `orderbook/service_test.go`의 `TestSettings`에서 `Attach`와 `Lookup` 확인을 지웠다. 닫은 뒤에 찾을 수 없다는 기대는 `TestRunner`로 옮겼다.
- `pkg/app`의 네 테스트는 `app.orderBook` 대신 서비스 조회를 쓴다.
- `TestDEXOrderBookMatchesChain`은 `graphql.NewHandler` 대신 `Services`를 넘긴 handler를 만든다. 전역 map이 없어서다.

## 확인하지 않은 것

- 전체 테스트와 전체 race 실행은 하지 않았다.
- 실제 노드로는 확인하지 않았다.
- `source.feed` 프로세스에서 서비스가 시작하는 경로는 실행하지 않았다.
