# P6-8b 진행: GraphQL `TypeRegistry`와 `AddTypeField`

core 객체 타입을 프로세스에 한 벌이던 패키지 변수에서 스키마 빌더마다 만드는 `TypeRegistry`로 옮기고, 확장이 core 타입에 필드를 더하는 `Extension.AddTypeField`를 넣었다. 제공하는 스키마와 응답은 바뀌지 않는다.

## 설계

- `NewSchemaBuilder`가 `newTypeRegistry()`를 만든다. core 타입은 그 자리에서 모두 만들어지므로 모듈 구성(`ExtensionsOnly` 포함)이나 확장 등록 순서와 관계없이 `AddTypeField`가 동작한다.
- 타입은 `newObject`로 만들며 이름이 함께 기록된다. `AddTypeField`가 받는 이름은 이 목록이다.
- 없는 타입, 이미 있는 필드, 빈 이름과 nil 필드는 panic한다. 뒤의 둘은 `graphql-go`가 조용히 버리는 입력이다.
- 생성 순서는 기존 `initTypes`와 같고, 패키지 변수 초기값이던 타입(실행 상태, 알림, 식 점검 결과, 등록 컨트랙트)은 뒤에 붙였다.

## 스키마마다 만드는 것과 공유하는 것

| 구분 | 대상 | 이유 |
|---|---|---|
| 스키마마다 | 패키지 변수이던 객체 타입(`PageInfo` 제외) | 필드를 더할 수 있거나 그런 타입을 참조한다 |
| 공유 | `PageInfo`, scalar, enum, input 타입 | 필드를 더하지 않는다. `PageInfo`와 `PaginationInput`은 확장 패키지 6곳의 패키지 수준 타입이 들고 있어, 복제하면 같은 이름의 타입이 둘이 되어 스키마 생성이 실패한다 |

core 객체 타입을 패키지 수준에서 참조하는 확장은 없다. 확장에 내보내는 것은 scalar, `PageInfo`, `PaginationInput`뿐이라 확장 패키지는 고치지 않았다.

RPC proxy, userOps, `executionCalls`의 객체 타입은 원래 빌드마다 함수 안에서 만든다. 스키마 간에 새지 않으며 `AddTypeField` 대상이 아니다. 대상에 넣으면 core 모듈이 없는 스키마에서 알 수 없는 타입이 된다.

## 공유 타입의 지연 초기화

`graphql-go`는 필드 목록, 인터페이스 목록, enum 조회표를 처음 쓸 때 채운다. 두 스키마를 동시에 만들면 공유 타입에서 data race가 난다. 공유 타입은 `sharedObject`, `sharedInput`, `sharedEnum`으로 만들어 생성 시점에 채운다. `graphql-go` 자신의 introspection enum 두 개는 `init()`에서 채운다. introspection 객체 타입은 라이브러리가 스스로 채운다. mutex는 두지 않았다.

패키지 변수에 객체 타입이 다시 생기면 `TestNoPackageLevelObjectTypes`가 실패한다.

## RED와 GREEN

- RED: 새 시험이 `AddTypeField`가 없어 컴파일에 실패했다.
- RED: 공유 타입 채우기를 빼면 `-race`가 `InputObject.Fields`, `Object.Interfaces`의 race를 보고했다.
- RED: 식 점검 결과 타입 하나가 패키지 변수로 남았을 때 시험 프로세스 200번 중 13번이 race로 실패했고, `TestNoPackageLevelObjectTypes`가 그 파일을 지목했다.
- GREEN: 옮긴 뒤 새 프로세스 200번 반복에서 실패가 없다.

## 빌드 비용

`NewSchema`(Pebble, 6회, `-cpu 4`, 장비는 다른 작업과 공유).

| 항목 | 전 | 후 |
|---|---:|---:|
| 시간 | 0.19~0.21ms | 0.36~0.49ms |
| 할당 바이트 | 173KB | 347KB |
| 할당 횟수 | 4,012 | 6,414 |

타입 생성이 프로세스당 한 번에서 스키마당 한 번으로 바뀐 비용이다. 요청 처리 경로는 바뀌지 않는다.

## 검사 결과

| 검사 | 결과 |
|---|---|
| `gofmt`, `go vet ./...`, `go build ./...` | 통과 |
| `go test -race -count=1 ./pkg/api/... ./internal/features/{agg,dex}/... ./pkg/features/records/... ./x/stablenet/...` | 통과 |
| `go test ./pkg/app -run 'Schema\|Frontend\|Golden\|MethodsStay\|Multichain\|MultiChain\|Declared\|Records'` | 통과, golden과 snapshot 변경 없음 |
| `TestSchemasBuildAndServeConcurrently` `-race -count=200`, `GOMAXPROCS=1`과 기본값 | 통과 |
| `make test-examples` | 통과 |
| `GOTOOLCHAIN=go1.26.8 make lint` | 0 issues |
| `make check-ast` | 새 위반 0, 사라진 baseline 0 |
| `python3 -B scripts/check_docs.py` | 오류 0 |

## 남은 것과 확인하지 않은 것

- 확장 패키지(`x/stablenet/*/api`, `internal/features/{agg,dex}/api`, `pkg/features/records/api`)의 패키지 수준 객체 타입은 여전히 공유한다. 확장을 연결한 바이너리에서 첫 스키마 여러 개를 동시에 만들면 race가 난다. 임시 시험에서 확인했다. 한 번 만든 뒤에는 만들기끼리의 race는 없다. 다만 확장의 enum 조회표는 첫 조회 때 채워지므로, 첫 조회 여러 개가 동시에 오면 race가 날 수 있다(`review-8b.md` 4번, 전부터 있던 동작). 따로 고친다. 현재 서버는 스키마를 차례로 만든다(멀티체인은 `chainRoutes`의 lock 안). 그 타입에는 `AddTypeField`를 쓸 수 없다.
- 체크리스트의 "scalar와 `PageInfo` 노출을 레지스트리 접근자로 바꾼다"는 하지 않았다. 공유로 두었기 때문이다.
- 확장은 지금처럼 모든 체인의 스키마에 적용된다. 체인별 거르기는 넣지 않았다.
- 저장소 전체 테스트, `./pkg/app` 전체, PostgreSQL 테스트는 실행하지 않았다.

## 리뷰 뒤에 바꾼 것

- 스키마를 만든 뒤 `AddTypeField`를 부르면 panic한다. 전에는 제공 중인 타입을 조용히 바꿨다.
- 필요 없던 introspection 객체 채우기를 뺐다.
- 공유 타입이 채워졌는지를 race가 나기를 기다리지 않고 직접 확인한다: `TestSharedTypeConstructorsFill`, `TestIntrospectionTypesAreFilled`(`TestMain`이 스키마를 만들기 전에 기록한다).
- enum과 input 타입은 채우는 생성 함수로만 만들고, 패키지 변수에는 `init()`에서 대입하는 경우까지 객체 타입을 두지 못하게 검사한다.
- 레지스트리의 모든 타입이 이름으로 기록되는지 확인한다(`TestRegistryRecordsEveryType`).
- 리뷰에서 남은 변이 8개 가운데 코드에 남아 있는 것은 모두 잡힌다. 디스크의 소스를 읽는 시험은 변이를 넣은 복사본에서 확인했다.
