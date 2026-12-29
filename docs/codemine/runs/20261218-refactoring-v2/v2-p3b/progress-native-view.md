# native 잔액을 보여 주는 토큰

## 배경

Arc의 `0x3600000000000000000000000000000000000000`은 native USDC를 ERC-20 형식으로 보여 주는 컨트랙트다.
`tokenBalances`는 이 컨트랙트의 `Transfer` 로그를 더했고, 그 합은 잔액이 아니었다.
앞선 규칙은 "native coin 컨트랙트이면서 known token"이었다. Arc는 로그를 남기는 emitter와 토큰의 주소가 달라 이 규칙에 들지 않는다.

## 공개 문서의 사실

docs.arc.io의 stablecoin-native-model, usdc-system-events, evm-differences에 따른다.

- `0x3600..`은 native USDC(18 decimals)와 같은 잔액을 6 decimals로 보여 준다. mainnet과 testnet의 주소가 같다.
- `balanceOf`는 아래 12자리를 버린다.
- native 전송은 system emitter에만 로그를 남기고 gas는 로그를 남기지 않는다.

## 결정과 이유

- `chains.KnownToken`에 `NativeView`를 더했다. 로그를 빼는 대상(emitter)과 잔액을 보여 주는 토큰을 나눠 정의할 수 있다.
- StableNet은 `0x..1000`(18 decimals), Arc는 `0x3600..`(6 decimals)에 `NativeView`를 켠다.
- `NativeView` 토큰과 emitter의 로그는 더하지 않는다. 항목의 잔액은 native 잔액을 토큰 decimals로 버린 값이고 0보다 클 때만 낸다.
- 여러 개면 잔액을 한 번 읽고 주소 순서로 목록 끝에 낸다.
- decimals가 0~18을 벗어나면 known token을 넣는 시작 단계에서 컨트랙트 주소를 담은 오류로 멈춘다.
- `0x3600..`의 name과 symbol은 저장소에서 확인할 수 없어 적지 않았다. 저장된 metadata, 노드 순으로 읽는다. decimals는 6, type은 `ERC20`으로 고정한다.
- API schema, 저장소 setter, 색인 데이터는 바꾸지 않았다. 다시 색인할 필요가 없다. 전송 목록은 `0x3600..`의 전송을 그대로 보여 준다.
- `NativeCoinContract`이면서 known token이기만 하고 `NativeView`가 없는 profile은 이제 항목이 없다. 외부 profile은 `NativeView`를 켜야 한다.

## 클라이언트가 보는 차이

| 조건 | 전 | 후 |
| --- | --- | --- |
| Arc, native 잔액이 10^12 이상 | `0x3600..`의 로그 합(0 이하면 항목 없음) | 잔액을 10^12로 나눈 몫 |
| Arc, 잔액이 10^12 미만 | 로그 합 | 항목 없음 |
| Arc, `balance.native`가 꺼졌거나 backfill 중 | 로그 합 | 항목 없음 |
| StableNet | native 잔액 | 같다 |

## 테스트

`NativeView` 필드만 먼저 넣고, 나머지를 바꾸기 전에 실패를 확인했다.

- `history` 단위 테스트: view의 잔액과 name, symbol fallback이 실패했다.
- port 계약(Pebble): view 항목이 없었고, view 자신의 로그 합이 나왔다.
- `x/arc` profile 테스트: known token이 없었다.
- `pkg/app`: 잘못된 decimals를 받아들였고, Arc 시나리오에 USDC 항목이 없었다.

`x/stablenet`의 profile 테스트는 기대값에 `NativeView`를 더했다.
PostgreSQL 실행 모드의 6 decimals 검사는 구현 뒤에 돌렸고 실패를 따로 확인하지 않았다.

## 결과

| 명령 | 결과 |
| --- | --- |
| `go build ./...`, `go vet`와 `golangci-lint` 바꾼 패키지 | 통과, lint 0 issues |
| `go test -p 2`로 history, chains, core/port, storage, x/arc, x/stablenet, api/graphql, api/jsonrpc | 통과. `TestChainIdentifierLimits`는 port 계약의 저장소 준비를 함수 하나로 모아 상한 안에 두었다 |
| `go test -short ./pkg/app` | 통과 |
| `scripts/test-postgres.sh`의 `pkg/storage/postgres`, `pkg/app` 관련 테스트 | 통과 |
| `make test-examples`, `make check-ast`, `scripts/check_docs.py` | 통과 |

## 남은 것

- token holder 기록은 범위 밖이다. production 코드에는 아직 holder를 쓰는 곳이 없다.

## 확인하지 않은 것

- 실제 Arc 노드. `0x3600..`의 `name`, `symbol` 응답과 토큰 표준 감지 결과를 보지 않았다.
- 표준 감지는 bytecode의 selector를 본다. `0x3600..`이 proxy라면 감지하지 못해 name과 symbol이 빌 수 있다. 추정이며 확인하지 않았다.
