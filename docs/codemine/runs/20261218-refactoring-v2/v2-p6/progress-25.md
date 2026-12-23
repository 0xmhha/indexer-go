# V2-P6 작업 25: 노드 읽기 실패에는 고정 메시지로 답한다

## 설계

- `internal/rpcproxy/node_error.go`의 `PublicError`가 노드 호출의 오류를 허용 목록으로 나눈다.
- 그대로 두는 것: 노드가 답한 JSON-RPC 오류(`rpc.Error`), not-found, 끝난 컨텍스트, 프록시의 거절(`ProxyError`: rate limit, circuit breaker 등).
- 나머지는 `NodeError`가 된다. 메시지는 `the node could not be read, retry later`이다. 원인은 `Unwrap`으로 남는다.
- 적용 위치는 프록시의 노드 호출 지점이다. 인자와 ABI 오류는 노드 호출 전에 나므로 이 함수를 거치지 않는다.
- 로그는 `LogError`로 남긴다. 원인의 URL은 `urlredact.Error`가 scheme과 host로 줄인다.
- `urlredact.Error`는 첫 `*url.Error`의 원인 안에 있는 `*url.Error`까지 줄인다. `rpcpool`의 현재 경로에서는 바깥 URL이 이미 scheme과 host뿐이다.
- circuit breaker와 `Call`의 revert 캐시는 분류 전의 원래 오류로 판단한다. worker 재시도와 singleflight는 오류 종류를 보지 않는다. `token_metadata.go`의 `rpc.Error` 검사는 그대로 성립한다.
- `dexOrderBook`의 `reconciliation.error`도 노드 오류를 담는다. `pkg/app/orderbook.go`의 `publicCaller`가 같은 함수를 적용한다.

## 정한 것

- 조회별 머리말(`contract call failed: ` 등)은 유지한다. 고정 문구이고, 유지해야 허용한 오류의 메시지가 바뀌지 않는다.
- 컨텍스트 오류는 값이 정확히 같을 때만 그대로 둔다. 전송 오류가 컨텍스트 오류를 감싸면 자기 메시지를 갖기 때문이다. 호출자의 컨텍스트가 끝난 경우는 `load`가 `ctx.Err()`를 바로 반환한다.

## RED

구현 전 결과다.

- `TestNodeFailuresAnswerFixedMessage`: 6개 하위 테스트(연결 거부, HTTP 500, HTTP 429, 각각 pool 유무) 모두 FAIL. 응답이 고정 메시지가 아니었다.
- `TestErrorRedactsNestedURLs`: FAIL. 안쪽 `*url.Error`의 URL이 줄지 않았다.
- `TestNodeAnswersKeepTheirText`: 구현 전 코드에서 PASS. 성공 응답과 허용한 오류의 메시지를 이 테스트로 고정하고 구현 뒤에도 통과함을 확인했다.

## 검사

- `gofmt -l pkg internal`, `go build ./...`, `go vet ./...`: 통과.
- `go test -race -count=1`: `pkg/api/graphql`, `internal/urlredact`, `internal/rpcproxy`, `internal/features/dex/...`, `pkg/rpcpool` 통과.
- `go test ./pkg/app -run 'OrderBook|Dex|DEX|Token|Proxy|Snapshot|Golden|Multi|Node'`: 통과.

## 확인하지 않은 것

- 전체 테스트와 PostgreSQL 경로는 실행하지 않았다.
- 새 동시성 코드가 없어 count=200 반복은 하지 않았다.
- 저장소 오류가 클라이언트에 닿는 경로는 이 작업에서 바꾸지 않았다. 별도 작업이다.
