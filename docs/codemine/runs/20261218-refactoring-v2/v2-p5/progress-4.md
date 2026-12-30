# V2-P5 진행: P5-4

[plan.md](plan.md)와 [checklist.md](checklist.md)의 P5-4(`token.holders`)를 구현했다.

## 바뀐 것

- `internal/features/token/holders.go`: 기능 `token.holders`를 더했다. `token.transfers`가 필요하고 기본으로 꺼져 있다.
- `internal/features/token/transfers.go`: `TransfersKey`를 더했다. `token.transfers`는 저장한 ERC-20 전송 목록을 블록에 넘긴다.
- `pkg/core/port/token_holder.go`: `MaxTokenBalance`, `BoundTokenBalance`, `WithHolderCorrections`를 더했다. 포트 메서드는 바꾸지 않았다.
- `pkg/storage`, `pkg/storage/postgres`: holder 저장 함수의 결함을 고쳤다(아래).
- `pkg/feature/feature.go`: `Deps.ChainID`를 더했다. 알려진 토큰을 가릴 때 쓴다.
- `porttest`에 보정 보고, nil 값, 경계값, 메모리 모델 비교, 주소 순서 계약을 더했다.
- GraphQL holder 조회 네 개의 설명에 `token.holders`가 필요하다고 적었다. 스냅샷은 설명 문구를 담지 않아 바뀌지 않았다.
- `docs/CONFIG.md`, `docs/API.md`, `CLAUDE.md`를 갱신했다.

## 고친 저장 함수 결함

호출하는 운영 코드가 없어 드러나지 않았던 것이다.

| 결함 | 고친 동작 |
| --- | --- |
| 값이 nil인 전송에서 Pebble이 panic한다. | 0으로 읽는다. |
| 잔액이 2^256-1을 넘어 Pebble의 잔액순 인덱스가 어긋난다. | 2^256-1로 두고 보정으로 센다. |
| Pebble이 읽지 못한 holder와 통계 기록을 없는 것으로 보고 덮어쓴다. | 오류를 돌려준다. |
| Pebble 인덱스 키가 대소문자 섞인 주소여서 주소순이 PostgreSQL과 다르다. | 인덱스의 주소를 소문자로 쓴다. |
| 전송마다 같은 기록을 두 번 읽는다. | 한 번 읽는다. |

## 설계 결정

| 결정 | 이유 |
| --- | --- |
| 보정 횟수는 context에 담은 함수로 받는다. | 포트 메서드와 PostgreSQL `Store`의 메서드 목록을 바꾸지 않는다. |
| 메트릭 label은 `known_token` 하나다. | 토큰 주소를 label로 두면 값의 수에 상한이 없다. |
| 저장한 것과 다를 수 있는 전송 목록은 넘기지 않는다. | `dex.TradesKey`와 같은 규칙이다. 소비자는 로그를 다시 읽는다. |
| 블록 안에서 잔액을 캐시하거나 묶어 읽지 않는다. | 새 포트가 필요하다. 아래에 측정값만 남긴다. |
| `OrderIndependent`가 아니다. | 잔액을 0에서 자르므로 순서가 결과를 바꾼다. |

## RED

고치기 전 저장 코드에 새 계약을 실행했다.

```
--- FAIL: TestPortContracts/TokenHolderIndex/ProcessERC20TransferNilValue
--- FAIL: TestPortContracts/TokenHolderIndex/ProcessERC20TransferBounds
--- FAIL: TestPortContracts/TokenHolderIndex/ProcessERC20TransferMatchesModel
--- FAIL: TestProcessERC20TransferReportsUnreadableRecords
pkg/core/port/porttest: undefined: port.WithHolderCorrections
```

기능이 없는 코드에서 `pkg/app`의 holder 테스트 세 개는 시작하지 못했다.

```
feature: "token.holders" is configured but not registered
```

`TestTokenHoldersFailedBlock`은 구현 뒤에 더한 확인용 테스트다. 블록 트랜잭션이 보장하는 동작이라 RED가 없다.

## 측정

한 블록에 ERC-20 전송 200건을 넣고 전송 1건당 읽기와 쓰기를 셌다. 임시 계측은 남기지 않았다.

| 드라이버, 수신자 | 고치기 전 | 고친 뒤 |
| --- | --- | --- |
| Pebble 읽기, 기존 holder | 5 | 3 |
| Pebble 읽기, 새 holder | 6 | 4 |
| Pebble 쓰기 | 9 | 9 |
| PostgreSQL 왕복 | 6.01 | 4.01 |
| PostgreSQL 문장, 기존 holder | 7.01 | 5.01 |
| PostgreSQL 문장, 새 holder | 8.01 | 6.01 |

PostgreSQL은 고친 뒤 200건 블록이 약 0.3초였다. 로컬 컨테이너에서 한 번 측정한 값이라 참고만 한다.

## 리뷰 뒤에 고친 것

- native 잔액을 보여 주는 토큰(`NativeView`)은 기록하지 않는다. `HandleBlock`에서 거르므로 backfill도 같다.
- `WithHolderCorrections`에 nil을 주면 아무것도 보고하지 않는다.
- Pebble은 숫자가 아닌 잔액 문자열을 0으로 읽지 않고 오류를 돌려준다.
- managed feed도 `Deps.ChainID`를 채운다. 이 경로를 실행하는 테스트는 더하지 않았다.
- 살아남은 변이를 잡는 테스트를 더했다.

```
--- FAIL: TestHoldersLeaveOutNativeViews
--- FAIL: TestWithHolderCorrectionsNil
--- FAIL: TestTokenHolderUnreadableBalance
```

## 뒤로 미룬 것: 묶어서 읽고 쓰기

PostgreSQL에서 새 holder에게 보내는 전송 1,000건인 블록이 기능 없이 약 0.26초, 켜면 약 3.3초였다.
부하가 있는 장비에서 한 번 측정한 값이다. 전송이 초당 약 300건을 넘으면 색인이 뒤처진다.
블록의 holder를 묶어서 읽고 쓰는 포트는 만들지 않았다.
이 기능을 켠 체인의 전송량이 그 수준에 가깝거나 색인 지연이 관측되면 다시 연다.

## 확인하지 않은 것

- 실행 모드에서 `token.holders`를 켜고 색인하는 경로.
- 멀티체인에서 켠 경우. `Deps.ChainID`가 체인마다 채워지는 것은 코드로만 확인했다.
- PostgreSQL의 `transfer_count`는 32비트 정수다. 토큰 하나의 전송이 약 21억 건을 넘으면 블록이 실패할 수 있다. 고치지 않았다.
- 외부 코드가 `UpdateTokenHolder`로 직접 쓴 Pebble DB. 옛 대소문자 인덱스 키가 남아 있으면 holder가 두 번 보일 수 있다.
