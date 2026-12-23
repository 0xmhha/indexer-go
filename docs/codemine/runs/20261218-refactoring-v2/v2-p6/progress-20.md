# P6-20 `/ws` 허브 제거

## 설계

`/ws` 허브는 이벤트를 받지 않는다. 패키지 `internal/api/websocket`, 라우트, `pkg/api`의 배선, `constants.DefaultWebSocketPath`를 지운다. `/ws`는 404다. GraphQL 구독(`/graphql/ws`)과 알림 스트림(`/v1/subscriptions/stream`)은 이 패키지를 쓰지 않는다.

설정 키 `api.enable_websocket`, `--websocket`, `INDEXER_API_WEBSOCKET`은 한 릴리스 동안 받는다.

- 아무 일도 하지 않는다. 설정 기본값은 `false`다.
- `true`면 `Config.UnsupportedSettings`가 시작할 때 알린다. `false`와 기본 설정은 알리지 않는다.
- 켜진 API가 이 키뿐이면 `Config.Validate`가 거절하고 `/graphql/ws`를 안내한다. `api.enabled: false`와 `ingest` 역할은 원래 API를 열지 않으므로 거절하지 않는다.
- `enable_websocket_keepalive`는 GraphQL 구독의 설정이라 남긴다.

`pkg/api.Config`의 `EnableWebSocket`, `WebSocketPath` 필드는 지웠다. 남겨 두면 embedder가 값을 넣어도 조용히 무시된다. 컴파일 오류가 낫다. 이 패키지는 호환성을 약속하지 않는다. `DefaultConfig`의 `EnableWebSocket: true`도 함께 없어졌다.

`Server.Stop`의 허브 정지와 `stopHub`도 지웠다. `Config.Validate`(`pkg/api`)의 오류 문구는 `(GraphQL, JSON-RPC or REST)`로 바뀐다.

## 계획과 다른 점

- 계획 문서의 "이 키만 켠 설정은 거절한다"를 `api.enabled: true`이고 `ingest` 역할이 아닐 때로 좁혔다.
- 저장소의 예시 설정, `Dockerfile`의 `--websocket`을 지웠다. `docker-compose.yml`의 `INDEXER_API_WEBSOCKET` 기본값은 `false`로 바꿨다. 변수는 남겼다. 사용자가 `true`를 넘기면 경고가 보인다.
- `scripts/testdata/ast_boundaries.baseline.json`에서 지운 패키지를 뺐다.
- 라우트 표 테스트에서 웹소켓만 켜는 두 경우를 지웠다. 그 조합은 이제 만들 수 없다.
- `docs/analysis`의 과거 분석과 생성된 그래프는 기록이라 두었다.

## RED

```
TestEnableWebSocketIsReported/file_true: "[]" should have 1 item(s), but has 0
TestEnableWebSocketIsReported/environment_true: "[]" should have 1 item(s), but has 0
TestValidateRefusesWebSocketAsTheOnlyAPI: An error is expected but got nil.
TestEventHubPathIsNotServed: expected: 404, actual: 400 (single, multi)
```

## 확인

- `gofmt -l`, `go build ./...`, `go vet ./...` 통과.
- `go test -race -count=1`: `pkg/api`, `internal/config`, `cmd/...`, `pkg/app` 통과. `pkg/api`는 첫 실행에서 `/ws`를 쓰던 라우트 표와 Origin 검사 테스트가 실패했다. 두 테스트를 고친 뒤 통과했다.
- 라우트 표 golden은 `/ws`(사용자 지정 경로 `/events` 포함)와 웹소켓 전용 두 경우가 빠졌고, 한 경우의 이름이 바뀌었다.
- `GOTOOLCHAIN=go1.26.8 make lint` 0 issues. `make check-ast` 새 위반 0건.
- `python3 -B scripts/check_docs.py` 오류 0건. `git diff --check` 통과.
- 새 동시성 테스트는 없다.

## 예시 설정

예시 설정 파일과 testnet 초안은 다르게 다룬다.

- 예시 설정(`config.example.yaml`, `configs/*.yaml`)은 그대로 실행하는 파일이다. `config.example.yaml`과 `configs/config-devnet.yaml`은 설정 필드가 아닌 `storage:` 블록 때문에 거절됐다. 블록을 지웠다. 같은 뜻의 실제 키는 `features.address.index.enabled`다. 기본값이 켜짐이라 devnet에는 쓰지 않았다. example의 `false`는 옮기면 주소 색인이 꺼지므로 주석 예시로만 남겼다.
- testnet 초안(`docs/examples/testnets/*.draft.yaml`)은 `UNCONFIRMED_*` 자리 때문에 그대로는 읽히지 않는다. 의도한 동작이다. DSN도 파일 밖에서 준다.
- `internal/config/samples_test.go`가 모든 예시를 읽고 검증한다. 초안은 자리를 시험용 값으로 채우고 DSN은 환경 변수로 준다. 알 수 없는 키, 검증 오류, 미지원 설정 경고가 없어야 한다. `window-storage.yaml`은 설정 파일이 아니라 `window.ReadLayout`으로 읽는다.
- 거절 테스트는 `api` 역할, multichain, `declared` 모드를 함께 본다. 조건을 `role != all`로 바꾸거나 multichain, declared에서 거절을 건너뛰는 변형 3개가 모두 실패하는 것을 `go test -overlay`로 확인했다.

## 확인하지 않은 것

- `pkg/app` 전체는 PostgreSQL로 돌리지 않았다.
- Docker 이미지와 compose는 띄우지 않았다.

## 끝낸 체크리스트 항목 (P6-20)

- `internal/api/websocket/`와 `/ws` 등록 삭제.
- 설정 키 처리, 기본값 `false`, 경고, 거절.
- `CLAUDE.md`, `docs/API.md`, `docs/CONFIG.md`의 `/ws` 언급 수정.
- `goleak` 대상에서 해당 패키지 제외.
- `/ws`가 없음을 확인하는 라우트 테스트.
