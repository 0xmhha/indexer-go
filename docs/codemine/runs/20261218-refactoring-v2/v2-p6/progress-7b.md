# 진행 7b: 표준 `eth_*` 메서드 (P6-7)

## 범위

`eth_chainId`, `eth_blockNumber`, `eth_getBlockByNumber`, `eth_getBlockByHash`, `eth_getTransactionByHash`, `eth_getTransactionReceipt`, `net_version`, `web3_clientVersion`, `rpc_modules`를 v1과 v2에 올렸다. `eth_getBalance`와 `idx_*`는 이 작업에 없다.

## 설계

- `model_read.go`가 블록, 트랜잭션, receipt를 receipt와 함께 읽어 `jsonv2`로 쓴다. 없으면 `null`이다.
- receipt는 `GetReceipts`로 트랜잭션 순서대로 읽는다. receipt가 다른 블록을 가리키면 한 번 더 읽는다. 다시 어긋나면 `-32603`이다. 블록 hash가 비어 있는 receipt는 어긋난 것으로 보지 않는다.
- 트랜잭션을 읽을 때 위치에 있는 트랜잭션의 hash가 요청과 다른 경우도 같은 방식으로 다룬다.
- `eth_getBlockByNumber`의 `latest`는 다시 읽을 때 높이도 다시 읽는다.
- 체인 id는 `jsonrpc.Options.ChainID`(`*uint64`)로 받는다. `api.ChainDescription.ChainID`를 거친다. `GET /version`의 응답은 바꾸지 않았다.
- 빌드 버전은 `jsonrpc.Options.ClientVersion`으로 받는다.
- OpenRPC 문서의 `info.description`에 표준 메서드가 읽기 전용 일부라는 것을 썼다. v1 문서의 바이트도 그만큼 바뀐다.

## 계획과 다른 점, 직접 정한 것

- `pending`, `safe`, `finalized`는 `finality` 설정과 관계없이 거절한다(작업 지시).
- 이름 있는 `Req` 타입은 새 메서드에만 두었다. 기존 메서드는 옮기지 않았다.
- 해시 패턴 상수 `patternHash32`를 `methods_eth.go`에 두었다.
- 기존 시험에서 기대를 고친 곳이 있다. v2에 `rpc.discover`만 있다고 보던 두 검사, 내장 메서드 수, dispatch 표, OpenRPC `info`의 모양, 블록 태그 패턴의 예시 값이다.

## RED

`model_read.go`를 만들기 전 `go test -run ModelRead`:

```
./model_read_test.go:124:56: h.blockResult undefined (type *Handler has no field or method blockResult)
./model_read_test.go:126:13: h.transactionResult undefined (type *Handler has no field or method transactionResult)
./model_read_test.go:170:26: h.latestHeight undefined (type *Handler has no field or method latestHeight)
```

메서드를 만들기 전:

```
./methods_eth_test.go:33:39: unknown field ChainID in struct literal of type Options
./methods_eth_test.go:33:58: unknown field ClientVersion in struct literal of type Options
```

RED는 컴파일 실패로만 확인했다. `-32601` 응답을 따로 재현하지 않아 체크리스트의 RED 항목은 표시하지 않았다.

## 확인

- 단위 시험은 `Server`와 `V2()`의 `ServeHTTP`로 전체 응답을 비교한다. StableNet `0x16`, 빈 저장소, 잘못된 인자, 저장소 실패를 포함한다.
- `TestEthMethodsMatchTheNode`는 테스트 체인의 노드 응답과 블록, 트랜잭션, receipt를 필드마다 비교하고 `ethclient`로 읽는다. `/rpc`와 `/rpc/v2` 모두 `ethclient`가 거절한 것은 없다.
- 노드와 다른 곳은 테스트 체인의 표현 때문이다. 테스트 체인은 없는 값을 `null`, `"0x"`, `"0x0"`으로 쓰고, mined fee market 트랜잭션의 `gasPrice`를 비우고, receipt의 `type`을 쓰지 않는다.
- `TestEthChainIDOfMultiChain`은 체인별 경로의 `eth_chainId`를 비교한다.
- `jsonrpc-methods.txt`는 9개 이름이 늘었다. 줄어든 이름은 없다.

## 확인하지 않은 것

- PostgreSQL(`make test-postgres`)과 `pkg/app` 전체는 돌리지 않았다.
- 실제 노드와 비교하지 않았다. Arc 체인은 따로 시험하지 않았다.
- 새 동시성 코드가 없어 race 200회는 돌리지 않았다.

## 리뷰 반영

- `node.role: api` 프로세스는 체인 id를 모른다고 적었던 것은 틀렸다. 이 역할도 시작할 때 노드에 연결해 체인 id를 읽는다. 문서에서 지우고 `TestVersionOfAnAPIProcess`(PostgreSQL)로 확인한다.
- 빌드 버전이 서버를 거쳐 `web3_clientVersion`까지 전달되는지 확인하는 시험을 더했다.
- 노드와 비교하는 시험이 허용하는 빠진 필드를 `root`와 `blockTimestamp`로 좁혔다.
- `ethclient`가 uncle이 있는 블록에서 부르는 메서드를 `docs/API.md`에 적었다. `docs/EXTENDING.md`에 새 이름을 적었다.
