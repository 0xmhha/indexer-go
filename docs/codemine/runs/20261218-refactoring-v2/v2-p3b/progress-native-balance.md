# tokenBalances의 native coin 잔액

## 배경

`history.TokenBalances`는 native coin 컨트랙트의 `Transfer` 로그도 더했다. StableNet의 `0x..1000`과 Arc의 `0xff..fe`가 대상이다.
이 합에는 gas, 수수료 수입, genesis 할당, mint와 burn이 빠진다. 그래서 잔액이 아니었다.

## 결정

- native coin 컨트랙트의 로그는 어느 체인에서도 더하지 않는다. 합이 잔액이 아니기 때문이다.
- 체인이 그 컨트랙트를 토큰으로 정의할 때만 항목을 낸다(`KnownTokens`). StableNet은 정의하고 Arc는 정의하지 않는다.
- 금액은 `addressBalance`와 같은 `GetAddressBalance(addr, 0)`이다. 스캔 높이로 읽으면 genesis 할당만 가진 계정이 빠질 수 있다.
- `balance.native`가 모든 색인 블록을 덮지 않으면 항목이 없다. 오류도 노드 호출도 없다.
- 실행 모드에서는 account journal을 읽고 feature 상태를 보지 않는다. journal이 다루지 않는 주소는 항목이 없다.

## 바꾼 것

- 규칙은 `internal/storage/history/native_coin.go`에 두고 두 driver가 함께 쓴다.
- `KnownTokensConfigurer`에 `SetNativeCoinContract`를 더했다. 앱이 known token과 같은 단계에서 넣는다.
- `port.FeatureState.Complete`를 더해 주소 색인과 같은 판정을 한곳에 두었다.

- `node.role: api` 프로세스는 체인 profile을 정하지 못하면 시작하지 않는다. 전에는 profile 없이 시작했다. 그러면 저장소가 native coin 컨트랙트를 몰라 로그를 다시 더하고, 바이너리와 체인이 맞는지도 확인하지 못한다. 색인 프로세스는 전부터 시작을 거절했다.

## 클라이언트가 보는 차이

| 조건 | 전 | 후 |
|---|---|---|
| StableNet, 잔액이 있다 | 로그 합 | `addressBalance`와 같은 값, 목록의 끝 |
| StableNet, genesis 할당만 있다 | 항목 없음 | 노드 조회가 가능하면 `addressBalance`와 같은 값 |
| StableNet, `balance.native`가 꺼졌거나 backfill 중 | 로그 합 | 항목 없음 |
| Arc | 로그 합 | 항목 없음 |

API schema는 바뀌지 않는다. 다시 색인할 필요도 없다.
잔액이 없는 주소를 물으면 `addressBalance`처럼 genesis 조회가 노드를 한 번 호출할 수 있다.

## 테스트

구현 전에 실패를 확인했다.

- `pkg/app`: StableNet 계정의 항목이 없었고, 토큰이 아닌 emitter가 목록에 있었다. 코드를 바꾸기 전에 돌렸다.
- `history` 단위 테스트와 port 계약: 타입과 setter만 먼저 넣고 돌렸다. `ERC721`, `ERC1155` 경우는 전에도 통과했다.

`TestStableNetNativeCoinTokenMetadata`는 검사는 그대로 두고 주석과 메시지만 고쳤다. 로그 합이 아니라 잔액을 내기 때문이다.

## 결과

| 명령 | 결과 |
|---|---|
| `go test -p 2`로 history, storage, core/port, feature, api/graphql, api/jsonrpc, x/stablenet, x/arc | 통과 |
| `go test -p 2 ./pkg/chains/...` | 통과(상한을 고친 뒤) |
| `go test -short -p 2 ./pkg/app ./pkg/api` | 통과, golden 변화 없음 |
| `scripts/test-postgres.sh`의 `./pkg/app` 관련 테스트 | 통과 |
| `scripts/test-postgres.sh`의 `./pkg/storage/postgres` 관련 테스트 | 통과(메서드 목록을 고친 뒤) |
| `golangci-lint` 바꾼 패키지 | 0 issues |
| `make check-ast`, `scripts/check_docs.py` | 새 위반 0건, 오류 0건 |

## 기준 파일

두 기준 파일을 함께 바꿨다.

- `chain-identifiers.txt`: `NativeCoin`이 들어간 이름은 체인 고유 이름으로 세어진다. 이 개념은 `pkg/chains`의 `NativeCoinProfile`로 이미 있고 여러 체인이 쓰므로, 이름을 바꾸지 않고 다섯 패키지의 상한을 새 개수로 올렸다.

| 패키지 | 전 | 후 |
|---|---|---|
| `pkg/storage` | 0 | 6 |
| `pkg/storage/postgres` | 0 | 7 |
| `internal/storage/history` | 3 | 9 |
| `pkg/core/port/porttest` | 4 | 14 |
| `pkg/app` | 1 | 5 |

- `store-methods.txt`: `SetNativeCoinContract` 한 줄을 더했다.
