# P6-8b 리뷰: GraphQL `TypeRegistry`와 `AddTypeField`

대상은 `537042c5` 위에 스테이징된 변경이고, 비교 기준은 `537042c5`다.

## 판정

병합할 수 있다. 제공 스키마는 바뀌지 않았고, 스키마 사이에 core 타입이 공유되지 않는다. 아래 지적은 모두 낮음 이하이며, 1~3은 병합 전이나 후속 작업에서 고치면 된다.

## 지적

1. **낮음: 동시성 시험이 공유 타입 채우기 회귀를 대부분 잡지 못한다** (`pkg/api/graphql/type_registry_test.go:204`)
   - 같은 프로세스에서 앞선 시험이 공유 타입을 이미 채운다. 객체 채우기를 뺀 변이(m08, m14)는 `-race` 10회(패키지 전체 1회, 관련 시험만 9회)에서 살아남았고, 이 시험만 새 프로세스로 돌려야 20번 중 6~7번 실패한다.
   - introspection 조회에 `kind`가 없어 `__TypeKind` 채우기를 뺀 변이(m09, m10)는 단독 실행 20번에서도 실패하지 않는다. `kind`를 고르는 조회를 쓴 리뷰용 시험에서는 15번 중 6번 race가 났다.
   - enum 값을 출력하는 조회가 없어 `Serialize` 채우기를 뺀 변이(m07)는 어느 실행에서도 잡히지 않았다.
2. **낮음: `TestNoPackageLevelObjectTypes`가 이전 코드의 형태를 놓친다** (`type_registry_test.go:167`)
   - 선언의 `NewObject`만 본다. `var x *graphql.Object`를 선언하고 `init()`에서 대입하는 형태(m12)와 `var x = sharedObject(...)`는 통과한다. 앞의 것이 바로 옮기기 전의 방식이다.
3. **낮음: `Build` 뒤의 `AddTypeField`가 조용히 받아들여진다** (`pkg/api/graphql/extension.go:91`, `type_registry.go:148`)
   - 확장이 `*Extension`을 보관했다가 호출하면 제공 중인 타입이 바뀐다. `AddFieldConfig`가 필드 목록을 다시 만들게 하므로 동시 조회와 race가 날 수 있다(코드에서 추론, 재현하지 않음). 빌드가 끝난 뒤에는 panic하는 편이 낫다.
4. **낮음, 기존 문제: 확장의 enum은 첫 조회가 겹치면 race가 난다** (`x/stablenet/systemcontracts/api/types.go:36`)
   - 스키마를 한 번 만든 뒤 `ProposalStatus`를 쓰는 조회를 동시에 보내면 `-race`가 20번 중 20번 보고한다. 지연 초기화 자체는 이 변경 전에도 같다. `progress-8b.md`의 "한 번 만든 뒤에는 나지 않았다"는 빌드에만 해당한다. core enum의 같은 race는 이 변경으로 없어졌다.
5. **참고: introspection 객체 채우기는 중복이다** (`pkg/api/graphql/types.go:22`)
   - `graphql-go`의 `init()`이 객체 6개에 `ensureCache()`를 이미 호출한다. 필요한 것은 enum 2개뿐이고, 주석의 설명은 객체에는 맞지 않는다.
6. **참고: `AddTypeField`의 한계**
   - 확장은 core 타입을 얻을 방법이 없어, 더한 필드의 타입으로 `Transaction` 등을 쓸 수 없다. 같은 이름의 새 객체를 만들면 `Build`가 실패한다.
   - 페이지 인자 없는 리스트 필드는 크기와 관계없이 1행으로 계산된다. 기존 규칙과 같다(`limits.go`).
   - `pageDefaults`는 필드 이름만 본다. `tokens`, `reorgs` 같은 이름을 더하면 그 기본값을 물려받는다.

## 확인 결과

| 항목 | 결과 |
|---|---|
| introspection 비교 | 확장 조합 5종(없음, StableNet, Arc, agg/dex/records, StableNet+agg/dex/records)과 구성 6종(기본, RPC proxy, 알림, 등록 컨트랙트, 전부, `ExtensionsOnly`)의 30개가 전후 동일. 설명, nullability, 인자, 기본값 포함. 실행 모드 조회는 항상 포함되는 모듈이다 |
| resolver와 enum 값 | StableNet+확장 구성에서 1272줄 비교. 함수 이름의 수신자 표기 1건만 다르다 |
| 스키마 간 공유 | 두 스키마의 공유 객체는 `PageInfo`, introspection 타입, 확장 패키지의 타입뿐이다. 모든 필드 타입이 자기 스키마의 인스턴스다 |
| 타입 비교, `ResolveType`, `IsTypeOf` | 해당 사용 없음. 구독은 스키마를 실행하지 않는다 |
| 초기화 순서 | introspection 동일로 사라진 필드 없음 |
| race, 확장 없음, 새 프로세스 60회 | 전: 동시 빌드 60/60, 빌드 뒤 36/60 실패. 후: 0/60, 0/60 |
| race, StableNet+확장, 60회 | 동시 빌드는 전후 모두 60/60 실패. 빌드 뒤 섞은 조회는 전 26/60, 후 0/60(extension enum 조회만 동시에 보내면 지적 4처럼 실패) |
| 서버의 동시 빌드 | 단일 체인은 `setupRoutes`에서 차례로 두 번(GraphQL, REST), 멀티체인은 `chainRoutes.mu` 안에서 체인당 한 번 만든다. 한 프로세스에 서버 여러 개를 동시에 만드는 경우는 시험뿐이며, 이 경우는 변경 전에도 race가 난다 |
| `AddTypeField` | 없는 타입, 중복(두 확장 간 포함), 빈 이름, nil은 panic. `Type` 없는 필드, 잘못된 이름, 중복 타입 이름은 `Build` 오류. 두 확장이 같은 타입에 다른 필드를 더하면 둘 다 제공 |
| 깊이와 복잡도 | 더한 리스트 필드의 `limit`이 복잡도에 곱해진다(100 x 1000에서 100202) |
| 빌드 비용(확장 없음) | 0.31ms에서 0.49ms, 173KB에서 348KB, 4012회에서 6417회. 스키마당 유지 힙 111KB에서 260KB. 체인 100개면 힙 약 15MB, 빌드 약 20ms가 는다 |

## 변이 시험

14개 중 6개가 잡혔다(중복 필드 검사, 빈 이름과 nil 검사, 전역 레지스트리, input 채우기, enum `ParseValue` 채우기, 초기화 순서 교환).

| 살아남은 변이 | 비고 |
|---|---|
| m03 중복 타입 이름 검사 제거 | 시험 없음 |
| m07 enum `Serialize` 채우기 제거 | 지적 1 |
| m08 공유 객체 채우기 제거 | 단독 실행에서만 6/20 |
| m09 introspection 채우기 전체 제거 | 지적 1 |
| m10 introspection enum 채우기 제거 | 지적 1 |
| m11 `BlockRef`를 레지스트리에 기록하지 않음 | 확장할 수 있는 타입 이름 목록을 고정하는 시험이 없다 |
| m12 `init()`에서 채우는 패키지 변수 객체 타입 | 지적 2 |
| m14 `PageInfo` 채우기 제거 | 단독 실행에서만 7/20 |

## 실행한 검사

| 검사 | 결과 |
|---|---|
| `gofmt -l pkg x internal cmd`, `go vet ./...` | 통과 |
| `go test -race -count=1 ./pkg/api/... ./x/stablenet/... ./internal/features/... ./pkg/features/...` | 통과 |
| `go test -count=1 ./pkg/app -run 'Schema\|Frontend\|Golden\|Snapshot\|Declared'` | 통과 |
| `make test-examples` | 통과(일부 캐시 결과) |

## 확인하지 않은 것

- lint, 저장소 전체 시험, PostgreSQL 시험
- `progress-8b.md`의 `-count=200` 반복, `make check-ast`, 문서 검사
- `main` rebase 뒤의 상태
- 더한 필드의 resolver가 오류를 돌려주거나 `p.Source`가 nil인 경우의 응답
