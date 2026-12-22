# P6-13 둘째 단계: 핸들러 조립 통합

단일 체인과 멀티체인이 체인 하나의 핸들러를 같은 빌더로 만든다. 동작은 바꾸지 않는 것이 목표다. 조립 고정 테스트(`assembly_*_test.go`)와 `testdata/route-table.txt`는 그대로 통과한다.

## 1. 옮긴 것

| 위치 | 내용 |
|---|---|
| `pkg/api/chain_api.go`(새 파일) | `chainSpec`(체인 하나에 필요한 것), `chainAPI`(핸들러 묶음, `Close` 하나), GraphQL, 구독, 스트림, 등록 라우트, REST, JSON-RPC 생성 |
| `pkg/api/server_chain.go`(새 파일) | 서버 설정에서 spec 만들기, 루트 체인 마운트, Etherscan |
| `pkg/api/server.go` | 루트 전용 라우트, 미들웨어, 수명. 읽기 예약 호출은 `reserveQueryReader`로 모았다 |
| `pkg/api/chains.go` | 지연 생성, 캐시, 재생성, 읽기 예약. 생성 본문은 `open`으로 뺐다 |
| `pkg/api/routes.go` | `Route.key`, `mountRoutes`는 빌더가 만든 핸들러를 마운트한다 |

`Server`의 `gqlSubServer`, `subStreams`, `rpcServer` 필드는 `api *chainAPI` 하나가 됐다. 마운트 경로는 빌더에 넘기지 않는다. 단일 체인은 설정 경로로, 멀티체인은 고정 경로로 각자 마운트한다.

## 2. 함께 쓰는 것과 남은 차이

함께 쓰는 것은 핸들러 생성 전부와 `Close`, 읽기 예약 함수다.

| 차이 | 이유 |
|---|---|
| GraphQL 생성 실패: 단일은 로그만 남기고 계속, 체인은 500 | 현재 동작 유지. 그래서 `newGraphQL`과 `build`를 나눴다 |
| RPC 프록시는 단일 체인만 | 멀티체인에는 연결하지 않는다 |
| `{id}`를 쓰는 등록 라우트는 체인에 만들지 않음(`underID`) | 체인의 `{id}`와 겹친다 |
| 체인은 `Enable*` 설정과 상관없이 GraphQL, 구독을 만든다 | REST가 GraphQL 핸들러를 쓴다. 현재 동작 유지 |
| 이벤트 버스: 단일은 `SetEventBus`, 체인은 생성 때 | 현재 동작 유지 |
| 읽기 예약 시점: 단일은 생성자, 체인은 첫 요청 | 현재 동작 유지 |
| 사용자 지정 경로, Etherscan은 단일 체인만 | 현재 동작 유지 |

REST는 두 모드 모두 GraphQL 핸들러를 함께 쓴다. 다음 두 경우에만 자기 핸들러를 만든다.

- RPC 프록시가 있을 때. 함께 쓰면 `address/overview`가 노드를 호출한다.
- GraphQL이 꺼졌거나 생성에 실패했을 때.

REST는 `Execute`로 고정 문서를 실행한다. 그래서 GraphQL 핸들러의 요청 제한, 알림 필드, outbox는 REST 응답에 영향이 없다.

## 3. 안에서 달라진 것

밖에서 보이는 응답 차이는 없다고 판단한다.

- 직접 구독 모드의 멀티체인은 구독 엔진을 켰다가 바로 끄지 않는다. 버스를 마지막에 붙인다.
- 선언 데이터 전용 체인은 JSON-RPC 서버와 REST 핸들러를 만들지 않는다. 저장된 ABI를 읽지 않고, 그 로그와 필터 정리 고루틴도 없다.
- 프록시가 없는 단일 체인은 GraphQL 스키마를 하나 덜 만든다.
- REST, JSON-RPC의 시작 로그는 핸들러를 모두 만든 뒤에 찍힌다. `Stop`이 루트 핸들러를 닫는 순서도 조금 다르다. 체인의 핸들러를 닫을 때는 읽기 예약을 마지막에 해제한다.

## 4. 검사

| 검사 | 결과 |
|---|---|
| `gofmt -l pkg/api` | 출력 없음 |
| `go vet ./...`, `go build ./...` | 통과 |
| `go test -race -count=1 ./pkg/api/...` | 통과 |
| `go test -count=20 -run TestAssembly ./pkg/api` | 통과 |
| `pkg/app`의 Schema, Frontend, MethodsStay, Multichain, Subscription, Notification, REST 테스트 | 통과 |
| `GOTOOLCHAIN=go1.26.8 make lint` | 0 issues |
| `make check-ast` | 새 위반 0 |
| `python3 -B scripts/check_docs.py` | 오류 0 |

처음 구현은 체인에서도 `{id}` 라우트를 만들었다. `TestAssemblyChainHandlersBuiltOnce`가 잡아서 고쳤다.

`go test -overlay` 변이 18개 중 15개를 잡았다. 남은 3개는 밖에서 구분되지 않는다.

- REST가 항상 자기 GraphQL 핸들러를 만든다.
- 구독 서버를 만들 때 버스를 먼저 붙인다.
- 선언 데이터 전용 체인에도 JSON-RPC와 REST를 만든다.

## 5. 확인하지 않은 것

- PostgreSQL 저장소와 전체 테스트 묶음은 돌리지 않았다.
- 기동 로그의 순서를 비교하는 검사는 없다.
- `readRoute`는 이제 `execution_routes_test.go`만 호출한다. 기존 테스트를 바꾸지 않으려고 남겼다.
- 실패한 생성의 500 본문, 재생성 실패 뒤 남는 닫힌 핸들러, 플레이그라운드 경로는 손대지 않았다.
