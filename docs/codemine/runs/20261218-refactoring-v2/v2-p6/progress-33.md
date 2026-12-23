# 체인 핸들러 생성과 확장 GraphQL 타입의 동시성

`pkg/api/chains.go`의 체인 핸들러 생성이 다른 체인의 요청을 막지 않게 한다. 확장이 패키지 변수에 두는 GraphQL 타입은 처음부터 완성해 둔다. `plan.md`의 항목이 아니어서 `checklist.md`는 바꾸지 않았다.

## 1. 설계

### 체인 핸들러

- `chainRoutes.mu`는 캐시만 지킨다. 요청은 핸들러를 만들거나 닫는 동안 잡지 않는다. `close`는 캐시의 핸들러를 `mu`를 잡은 채 닫는다.
- 체인마다 `chainSlot`을 둔다. 완성된 핸들러, 진행 중인 생성, 마지막 실패를 담는다.
- 같은 체인의 요청은 진행 중인 생성을 기다린다. 생성이 실패하면 기다린 요청도 같은 상태 코드를 받는다. 요청의 context가 끝나면 기다리기를 그만두고 503을 낸다.
- 실패는 저장소와 함께 1초(`chainBuildRetryAfter`) 동안 보관한다. 저장소가 바뀌면 바로 다시 만든다. 시계는 `chainRoutes.now`로 바꿀 수 있다.
- 저장소는 `mu` 안에서 읽는다. 요청이 더 오래된 저장소의 핸들러로 캐시를 덮지 않는다. `multichain.Manager.ChainStore`는 읽기 잠금만 잡는다.
- 생성 중에 저장소가 바뀌면 만든 것을 닫고 새 저장소로 다시 만든다.
- panic한 생성은 아무것도 남기지 않는다. 기다리던 요청이 다시 만든다. 기다리던 요청이 여럿이면 차례로 한 번씩 만든다. 검토 지적 2이며 그대로 둔다.
- `close`는 진행 중인 생성이 끝나기를 기다린다. 그때 만든 핸들러는 닫고 503을 낸다.

### 확장 타입

graphql-go는 enum의 조회 표와 input, object의 필드 목록을 처음 쓸 때 잠금 없이 채운다. `pkg/api/graphql`의 기존 `sharedEnum`, `sharedInput`, `sharedObject`는 core 타입만 다뤘다. 이 셋을 `SharedEnum`, `SharedInput`, `SharedObject`로 내보냈다(`shared_types.go`). 패키지 전역 상태는 늘지 않는다.

바꾼 파일은 StableNet `consensus`, `systemcontracts`의 `types.go`, `dex/api`의 `api.go`와 `orderbook.go`, `agg/api`, `records/api`다. `feedelegation`은 스키마마다 타입을 만들어서 그대로 뒀다.

object 타입도 같이 바꿨다. 필드 목록을 같은 방식으로 채우기 때문이다.

## 2. 계획과 다른 점

- 지정한 파일 밖에 `pkg/api/graphql/shared_types.go`, 시험 도우미 패키지 `internal/api/graphqltest`, AST 검사 `shared_types_test.go`를 추가했다. `schema.go`는 건드리지 않았다. 도우미는 `examples/`를 포함해 모듈 밖에서 쓰는 곳이 없어 `internal` 아래에 뒀고, `check_ast_boundaries.py`의 시험 지원 예외에 넣었다.
- 실패 직후 다시 만드는 것을 고정하던 테스트 두 개를 바꿨다(`TestAssemblyChainReservationFails`, `TestAssemblyHandlerCannotBeBuilt`). 시계를 앞으로 옮긴 뒤 다시 만드는지 본다.

## 3. RED

고치기 전 `pkg/api`의 새 테스트다.

```
TestChainBuildHoldsUpOnlyItsChain: timed out waiting for the other chain
TestChainConcurrentFirstRequestsShareOneBuild/failed: expected: int(1)  actual: int32(8)
TestChainStoreReplacedDuringBuild: served from the new store  expected: int(1)  actual: int32(0)
TestChainStopDuringBuild: expected: 503  actual: 200
TestChainWaiterLeaves: timed out waiting for the request that left
```

확장 패키지 다섯 곳의 `TestSchemasShareCompleteTypes`는 `-race`에서 모두 실패했다. `DATA RACE`가 패키지마다 19건에서 76건 나왔고, 위치는 graphql-go의 `schema.go`와 `definition.go`다. `TestExtensionTypesUseSharedConstructors`는 여섯 파일에서 실패했다.

경합 테스트는 프로세스의 첫 스키마 생성에서만 의미가 있다. `-count=200`의 두 번째 반복부터는 타입이 이미 채워져 있다. 순서와 무관한 검사는 AST 테스트가 맡는다.

## 4. 클라이언트에 보이는 차이

| 상황 | 이전 | 이후 |
|---|---|---|
| 한 체인의 핸들러를 만드는 중 | 다른 체인의 요청도 기다림 | 그 체인의 요청만 기다림 |
| 생성 실패 뒤 1초 안의 요청 | 다시 만듦 | 같은 500 또는 503 |
| 생성 중에 저장소가 바뀜 | 이전 저장소의 핸들러가 응답할 수 있음 | 새 저장소의 핸들러가 응답 |
| `Stop` 중에 끝난 생성 | 닫힌 핸들러로 넘어갈 수 있음 | 503 |

상태 코드의 종류와 메시지는 그대로다. 등록한 라우트의 `Handler` 생성자와 확장 등록 함수는 서로 다른 체인에서 동시에 실행될 수 있게 됐다. `docs/EXTENDING.md`에 적었다.

## 5. 검사

| 검사 | 결과 |
|---|---|
| `gofmt -l pkg internal x cmd` | 출력 없음 |
| `go build ./...`, `go vet ./...` | 통과 |
| `go test -race -count=1`: `pkg/api`, `pkg/api/graphql`, `x/stablenet/...`, `dex/api`, `agg/api`, `pkg/features/records/...` | 통과 |
| 체인 생성 테스트 `-race -count=200`, `GOMAXPROCS=1`과 기본값 | 통과 |
| `TestSchemasShareCompleteTypes` `-race -count=200`, `GOMAXPROCS=1`과 기본값 | 통과 |
| `go test ./pkg/app`의 MultiChain, API, Schema, Subscription, Frontend, DEX, Record 등 관련 테스트 | 통과 |
| `GOTOOLCHAIN=go1.26.8 make lint` | 0 issues |
| `make check-ast` | 새 위반 0 |
| `python3 -B scripts/check_docs.py`, `git diff --check` | 오류 0 |

## 6. 확인하지 않은 것

- PostgreSQL 저장소와 전체 테스트 묶음, SLO 테스트는 돌리지 않았다.
- 변이 시험은 하지 않았다.
- 1초라는 실패 보관 시간은 정한 값이다. 측정해서 고른 것이 아니다.
- 생성 시간 자체에는 상한이 없다. 멈춘 생성은 그 체인의 요청과 `Stop`을 붙잡는다. 전에는 모든 체인의 요청을 붙잡았다.
