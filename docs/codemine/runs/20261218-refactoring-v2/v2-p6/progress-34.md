# 진행 34: 체인별 ABI decoder 공유

## 문제

JSON-RPC 핸들러와 GraphQL schema가 `abi.Decoder`를 각자 만들었다. ABI 설정과 삭제는 저장소와 JSON-RPC decoder만 바꿨다. GraphQL은 프로세스를 다시 시작할 때까지 처음 읽은 ABI로 decode했다.

## 설계

- 한 체인의 핸들러는 decoder 하나를 쓴다. `pkg/api/chain_api.go`의 `build`가 GraphQL 핸들러의 decoder를 JSON-RPC에 넘긴다. GraphQL 핸들러가 없으면 여기서 하나를 만든다. 체인끼리는 나누지 않는다.
- REST용 GraphQL 핸들러를 따로 만들 때(RPC proxy가 있거나 GraphQL이 꺼진 때)도 같은 decoder를 받는다.
- 저장된 ABI는 체인마다 한 번 읽는다. 두 곳에 있던 로더를 `internal/abi.NewStoredDecoder` 하나로 합쳤다.
- 공개 생성자의 시그니처는 그대로다. `graphql.HandlerOptions.ABIDecoder`, `jsonrpc.Options`, `NewHandlerWithOptions`, `NewServerWithOptions`를 더했다. decoder를 받지 않은 핸들러는 전처럼 자기 것을 만든다.
- 설정과 삭제는 `Decoder.LockChanges`를 잡고 저장소 쓰기와 decoder 갱신을 한 쌍으로 처리한다. 동시에 들어온 두 변경이 저장소와 decoder를 다르게 남기지 않는다. decode는 이 lock을 기다리지 않는다.
- 저장소 쓰기가 실패하면 decoder를 바꾸지 않고 `-32603`을 답한다. 저장소가 commit하고도 오류를 돌려주는 경우에는 다음 변경이나 재시작까지 둘이 다를 수 있다.
- decode 중 ABI 교체는 안전하다. ABI 항목은 교체만 하고 고치지 않으며 map은 `RWMutex`가 지킨다(`TestDecoderConcurrentUse`).

## 계획과 다른 점

- 지정 파일 밖의 `pkg/api/chain_api.go`를 고쳤다. 체인 핸들러를 조립하는 곳이 여기다. `server_chain.go`와 `chains.go`는 고치지 않았다.
- 새 파일 `internal/abi/stored.go`를 더했다.
- ABI를 읽은 뒤의 info 로그 문구가 GraphQL과 JSON-RPC 두 가지에서 하나가 됐다.
- REST의 고정 문서에는 decode한 로그를 담는 경로가 없다. 그래서 REST 응답 확인 대신 적재 횟수를 확인했다.

## RED

- `TestABIChangeReachesGraphQL`, `TestABIChainsStaySeparate`: 설정 뒤 GraphQL 답이 `"decoded": null`이었다. 기대값은 `"eventName": "Pinged"`다.
- `TestABILoadedOncePerChain`: 적재 횟수가 1이 아니라 2였고, RPC proxy가 있으면 3이었다.
- `TestABIConcurrentChanges`: `round 1`에서 저장소는 `E0`, decoder는 `E1`이었다.

## 확인

- `go test -race -count=200 -run 'TestABIConcurrentChanges|TestDecoderConcurrentUse'`: `GOMAXPROCS=1`과 기본값 모두 통과
- `go test -race -count=1 ./internal/abi ./pkg/api/...` 통과
- `go test ./pkg/app -count=1 -run 'API|Golden|Multi|Frontend|ABI|Role|Declared'` 통과
- `gofmt -l`, `go build ./...`, `go vet ./...`, `make lint`(0 issues), `make check-ast`(0 new violations), `check_docs.py`, `git diff --check` 통과

## 확인하지 않은 것

- PostgreSQL 드라이버로는 돌리지 않았다. 저장소 port의 동작은 바꾸지 않았다.
- `pkg/app`의 나머지 테스트와 전체 테스트는 돌리지 않았다.
- 다른 프로세스가 바꾼 ABI는 반영하지 않는다. `docs/API.md`에 적었다.
- checklist에는 이 작업의 항목이 없어 표시하지 않았다.

## 리뷰 반영

[review-34.md](review-34.md)의 살아남은 변이 4개를 잡는 테스트를 더했다. `TestRefusedABIChangeLeavesTheDecoder`는 저장소가 거절한 설정과 삭제가 decoder를 바꾸지 않는 것과 혼자 만든 핸들러가 저장된 ABI를 읽는 것을 본다. `TestNewStoredDecoderLeavesOutWhatItCannotLoad`는 읽지 못한 ABI 뒤의 ABI도 읽는 것을 본다.

그대로 둔 것은 두 가지다. ABI 목록을 한 번만 읽으므로 그 읽기가 실패하면 GraphQL과 JSON-RPC가 함께 빈 상태로 시작한다. 전에도 각자 같은 방식으로 실패했고 경고를 남긴다. `LockChanges`는 요청의 context를 보지 않으므로 저장소 쓰기가 멈추면 다른 ABI 변경이 기다린다. decode는 기다리지 않는다.
