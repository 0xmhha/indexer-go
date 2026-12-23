# 컨트랙트 호출 캐시 키

`Proxy.ContractCall`의 답은 요청의 ABI에 따라 달라진다. ABI로 인자를 인코딩하고 결과를 디코딩한다. 그러므로 캐시 키와 singleflight 키에 ABI가 들어가야 한다.

## 설계

- 디코딩 결과의 키는 `rpcproxy:contract:<주소>:<블록>:<ABI>:<메서드 길이>:<메서드>:<인자>`다.
  - `<ABI>`는 요청 ABI 문자열의 SHA-256 digest다. 키 크기가 ABI 크기에 따라 늘지 않는다. ABI를 주지 않으면 `stored`다.
  - 메서드와 인자는 요청에서 오며 `:`를 담을 수 있다. 메서드 앞에 길이를 쓰고 인자를 마지막에 둔다.
- `Proxy.Call`의 원본 데이터는 `rpcproxy:ethcall:<주소>:<블록>:<데이터 hex>`를 쓴다. 두 캐시 항목은 값의 타입이 다르므로 종류를 나눈다. 이름이 `eth_call`인 메서드의 `ContractCall`도 별개 키다.
- ABI 문자열이 공백만 달라도 다른 키다. 노드 요청이 한 번 늘 뿐 답은 같다.

## 그대로 둔 것

- ABI를 주지 않은 호출의 키에는 저장된 ABI의 내용이 들어가지 않는다. 컨트랙트 검증이 새로 저장되거나 교체되면 캐시된 답은 TTL까지 남는다. TTL은 기본 30초, 이름에 `balance`가 든 메서드 15초, `name`, `symbol`, `decimals`는 24시간이다. 키에 넣으려면 캐시 적중 때도 저장소를 읽어야 해서 바꾸지 않았다. 검증이 없어 실패한 호출은 캐시하지 않는다.
- `docs/API.md`는 이 캐시를 설명하지 않으므로 고치지 않았다. 체크리스트에 해당 항목이 없어 표시한 것도 없다.

## cache.go의 다른 키

`TransactionStatus`, `InternalTransactions`, `Balance`, `Nonce`, `Code`의 키에는 노드 요청의 입력이 모두 들어 있다. `TokenMetadata`는 호출하는 곳이 없다. 키 누락은 없었다. TTL과 관련해 고치지 않고 적어 두는 것은 두 가지다.

- `GetCode`는 `latest` 답도 24시간(`ImmutableTTL`) 보관한다.
- `GetTransactionStatus`는 `confirmed`와 `failed` 답을 24시간 보관한다. 답의 `confirmations`는 그동안 늘지 않는다.

## RED

구현 전 `go test ./internal/rpcproxy -run ContractCall`의 실패다. `TestContractCallAndCallDoNotShareAnswers`도 실패했다.

```
TestContractCallAnswersFollowTheABI
  expected: bool(true)  actual: string("1")
  expected: 4  actual: 1  (one node request per ABI)
TestConcurrentContractCallsShareRequestsByABI
  Condition never satisfied  (one node request per ABI in flight)
```

`TestCacheKeyPartsCannotCollide`와 `TestCacheKeyBuilder`의 새 항목은 builder 서명이 바뀌어 구현 뒤에 추가했다.

## 검사

| 검사 | 결과 |
| --- | --- |
| `gofmt -l .` | 출력 없음 |
| `go build ./...`, `go vet ./...` | 통과 |
| `go test -race -count=1 ./internal/rpcproxy` | 통과 |
| 새 동시성 테스트 `-race -count=200`, `GOMAXPROCS=1`과 기본값 | 통과 |
| `go test ./pkg/app -run 'Token\|APISnapshot\|Snapshot'`, `go test ./pkg/api/graphql` | 통과 |
| `GOTOOLCHAIN=go1.26.8 make lint` | 0 issues |
| `make check-ast` | 새 위반 0건 |

## 확인하지 않은 것

`pkg/app`의 나머지 테스트, PostgreSQL 테스트, 전체 race 실행은 하지 않았다. 저장 계층은 바뀌지 않았다.

## 리뷰 반영

[review-32.md](review-32.md)의 지적 두 건을 반영했다. 주소, 메서드, 인자, 블록이 다른 요청이 각각 노드에 가는 것을 보는 `TestContractCallsOfDifferentTargetsDoNotShareAnswers`를 더했다. 이 테스트는 살아남았던 변이 5개의 대상을 직접 확인한다. `cache.go`의 주석은 digest의 크기만 말하도록 고쳤다.
