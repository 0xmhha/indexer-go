# 검토 7b: 표준 `eth_*` 메서드

## 판정

코드 동작에서 막을 결함은 찾지 못했다. 병합 전에 문서의 틀린 설명 1건을 고쳐야 한다. `model_read.go`와 그 시험은 검토하지 않았다.

## 발견

| 번호 | 심각도 | 위치 | 내용 | 근거 |
| --- | --- | --- | --- | --- |
| 1 | 중간 | `docs/API.md:184`, `progress-7b.md` "남은 문제" | `node.role: api`는 노드에 연결하지 않아 `eth_chainId`가 `-32603`이라는 설명이 코드와 다르다. 이 역할도 `client`와 `connection` 단계를 거쳐 체인 id를 읽는다. 연결에 실패하면 시작하지 않는다. | `pkg/app/role.go:49-50`, `pkg/app/app_bootstrap.go:109-116`. 코드 읽기로 확인했다. |
| 2 | 낮음 | `pkg/api/server_chain.go`, `pkg/api/chain_api.go:191` | 빌드 버전 전달 줄을 지워도 시험이 통과한다. 서버를 거친 `web3_clientVersion` 확인이 없다. | overlay 변형 2건에서 `pkg/api/...`와 `pkg/app` 관련 시험이 통과했다. |
| 3 | 낮음 | `pkg/app/eth_methods_test.go` `assertSameAsNode` | 노드 값이 `"0x0"`, `"0x"`, `null`이면 indexer가 필드를 빼도 통과한다. 첫 트랜잭션의 `transactionIndex`, 실패 receipt의 `status`, `value`가 0인 경우가 해당한다. | 코드 읽기. |
| 4 | 낮음 | `docs/EXTENDING.md` | 내장 이름과 겹치면 panic이라는 일반 문장은 있다. 새 이름 9개는 적지 않았다. 이 이름을 등록하던 확장은 이제 시작 때 panic한다. 다중 체인에서는 handler를 만드는 시점이다. | 임시 시험에서 `eth_chainId` 등록이 panic했다. |
| 5 | 낮음 | `docs/API.md` 표준 메서드 | uncle이 있는 블록은 `ethclient`의 `BlockByNumber`가 `eth_getUncleByBlockHashAndIndex`를 추가로 호출하는데 이 메서드가 없다. | go-ethereum `ethclient.go:182-190`. 실행으로 재현하지 않았다. |

## 허용 규칙이 가릴 수 있는 것

| 허용 | 가릴 수 있는 차이 |
| --- | --- |
| 노드에만 있는 필드는 `null`, `"0x"`, `"0x0"`이면 통과 | 발견 3 |
| indexer에만 있는 필드는 `type`만 통과 | `type` 값은 비교하지 않는다 |
| 문자열은 대소문자를 무시 | 주소 checksum 표기 차이 |
| 노드의 `gasPrice`가 없으면 receipt의 `effectiveGasPrice`로 채움 | 테스트 체인의 receipt 값이 틀리면 함께 틀린다 |

## 확인한 것

- 체인 id는 시작 단계에서 한 번 쓴다. 다중 체인에서는 instance를 공개하기 전에 쓰며, store가 바뀌면 handler를 다시 만든다. 경쟁 상태는 찾지 못했다(코드 읽기).
- v1의 기존 메서드는 바뀌지 않았다. OpenRPC는 `info.description`과 새 메서드만 늘었다. `GET /version`과 GraphQL schema hash는 영향이 없다.
- `null` 결과는 v1에도 `"result":null`로 실린다. 빠진 `params`, 생략한 `full`, `null`인 `full`을 받는다. 객체 `params`, 남는 인자, `pending`, `safe`, `finalized`는 `-32602`다.
- snapshot 표시는 맞다. 블록을 읽지 않는 4개만 `NoSnapshot`이다.
- `rpc_modules`는 프로토콜별 registry에서 만든다. `web3_clientVersion`은 `GET /version`의 빌드 버전만 담는다.
- `eth_methods_test.go`의 port는 저장소의 기존 `freeAPIPort` 방식이다. 두 시험은 각각 0.44초, 0.31초 걸렸다. 체인 id 전달 줄을 지우면 해당 시험이 실패한다. 다중 체인 쪽은 실패까지 60초가 걸린다.

## 실행

- `go test -p 2 -count=1 ./pkg/api/...` 통과.
- `pkg/app`의 `TestEthMethodsMatchTheNode`, `TestEthChainIDOfMultiChain`, `TestVersion*`, `TestAPISnapshot` 통과. PostgreSQL이 필요한 2건은 건너뛰었다.
- `x/stablenet/bundle`의 실패 문구 시험 통과.
- 실행하지 않음: PostgreSQL, race, lint, 전체 시험, viem과 ethers 실물.
