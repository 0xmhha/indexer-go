# P6-33 검토: 체인 핸들러 생성과 확장 GraphQL 타입의 동시성

## 결론

병합할 수 있다. 병합을 막을 코드 결함은 찾지 못했다. 다만 1번은 테스트만 고치면 되므로 병합 전에 고치는 편이 좋다.

## 1. 지적

모두 낮은 등급이다.

1. `pkg/api/chains_build_test.go`의 `TestChainPanickingBuildReleasesWaiters`는 두 번째 요청이 기다리기 시작했는지 보지 않는다. panic 때 `close(b.done)`을 지운 변이가 살아남았다. `release` 앞에 대기 시간을 둔 probe에서는 같은 변이가 요청 정지로 잡혔다.
2. panic한 생성은 실패 보관 대상이 아니다. 기다리던 요청이 차례로 다시 만든다. probe에서 요청 4개에 생성 4번이었다. 생성 횟수는 이전과 같다.
3. `pkg/api/chains.go`의 `mu` 주석은 핸들러를 닫는 동안 잡지 않는다고 말한다. `close`는 `mu`를 잡고 `stop`을 호출한다. `progress-33.md`의 설명도 같다.
4. `TestExtensionTypesUseSharedConstructors`가 못 보는 모양이 있다. `sync.OnceValue` 같은 함수 literal 안의 생성, helper 안 closure의 생성, `*graphql.Extension` 함수가 패키지 변수에 나중에 넣는 생성이다. probe 3개가 모두 통과했다. 검사 경로 밖(`x/<chain>/api` 등)의 새 확장도 보지 않는다.
5. `graphqltest`는 모듈 안에서만 쓴다. `internal` 아래에 두면 공개 표면이 늘지 않는다.

## 2. 확인한 것

| 항목 | 방법 | 결과 |
| --- | --- | --- |
| 생성 상태 전이 | 코드 읽기 | 잃는 wakeup은 없다. 핸들러는 한 곳에서 한 번 닫힌다. `builds.Add`는 `closed` 확인과 같은 잠금 안에 있다 |
| 잠금 순서 | manager, registry, instance 코드 읽기 | `mu` 다음에 registry 읽기 잠금, instance 읽기 잠금을 각각 잠깐 잡는다. factory와 종료 대기 중에는 잡혀 있지 않다. 역방향은 없다 |
| 동시 생성의 전역 상태 | 코드 읽기 | route 생성자, JSON-RPC registry, `initTypes`(`init`에서 실행)에서 새로 경합할 쓰기는 찾지 못했다 |
| 상태 코드와 메시지 | diff | 종류와 문구는 그대로다. 기다리다 context가 끝난 요청은 503이다 |
| ABI | 코드 읽기 | handler 교체로 새로 생기는 유실은 없다. 생성 중에는 그 체인에 응답하는 handler가 없고, 이전 handler는 전에도 캐시에서 빠졌다. 다른 branch의 공유 decoder는 합칠 때 다시 확인해야 한다 |
| 바꾼 고정 테스트 2개 | diff | 실패 보관에 맞는 변경이다. 다시 만드는 검증은 남아 있다 |
| `-race` 테스트 | 바꾼 패키지 7개 | 통과한다 |

## 3. 변이 검사

`go test -overlay`로 했다.

| 변이 | 결과 |
| --- | --- |
| 새 저장소 확인, 공유 생성, context 종료, `builds.Wait`, `closed` 확인 2곳, 실패 보관과 저장소 비교, 이전 handler 정리 | 잡힌다 |
| 생성자를 되돌린 input 1개, object 2개 | race 테스트가 잡는다 |
| enum을 `NewEnum`으로 되돌린다 | 20번 가운데 18번 잡힌다 |
| panic 때 `close(b.done)`을 지운다 | 살아남는다(지적 1) |
| 기다린 생성의 실패 상태를 무시한다, 저장소 비교를 뺀다 | 살아남는다. 1초 보관이 같은 응답을 내서 만료 뒤에만 차이가 난다 |
| 저장소를 `mu` 밖에서 읽는다 | 살아남는다. 순서를 만드는 테스트가 없다 |

## 4. 확인하지 않은 것

- PostgreSQL, `pkg/app`, 전체 test, lint, `check-ast`는 실행하지 않았다.
- 체인 생성 테스트의 `-count=200` 반복은 다시 실행하지 않았다.
- 실제 multichain 재시작 중의 요청은 실행하지 않았다.

## 반영

| 지적 | 처리 |
| --- | --- |
| 1 | 두 번째 요청이 기다리기 시작한 것을 context의 `Done` 호출로 확인한 뒤 panic시킨다 |
| 2 | 그대로 둔다. `progress-33.md`에 적었다 |
| 3 | `mu` 주석과 `progress-33.md`를 고쳤다 |
| 4 | 함수 literal, helper closure, `*graphql.Extension` 함수의 패키지 변수 대입을 잡는다. `x`, `internal`, `pkg`에서 `pkg/api/graphql`을 import하는 패키지를 모두 검사한다. 모양별 테스트를 더했다 |
| 5 | `internal/api/graphqltest`로 옮겼다. `examples/`를 포함해 모듈 밖에서 쓰는 곳은 없다 |

살아남았던 변이 4개(panic 때 `close(b.done)` 삭제, 기다린 실패 무시, 저장소 비교 삭제, `mu` 밖에서 저장소 읽기)는 `-overlay`로 다시 확인해 모두 잡았다. `mu` 안에서 읽는지는 `ChainStore` 호출 중에 `TryLock`이 실패하는지로 본다. 요청이 하나뿐이라 결정적이다.
