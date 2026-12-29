# V2-P7 진행 기록 2: P7-2 규칙 감지기 A

[plan.md](plan.md) §5.1, [checklist.md](checklist.md)의 "P7-2"를 구현했다.
저장, 워커, 이벤트, 설정 파일 키, API는 만들지 않았다. P7-3은 시작하지 않았다.
감지기를 만드는 프로덕션 코드는 아직 없다.

## 1. 바뀐 것

- `pkg/anomaly/rules`: 새 패키지. 감지기 4개와 설정, fuzz 테스트.
- `pkg/anomaly`: `FindingParams.OmittedEvidence`와 `Finding.OmittedEvidence()`를 더했다.
- `pkg/anomaly/imports_test.go`: 의존성 검사 대상에 `./rules`를 더했다.
- `CLAUDE.md`: `pkg/anomaly` 줄에 `rules/`를 적었다.

`pkg/anomaly`는 감지기 코드를 갖지 않는다. 그래서 감지기는 하위 패키지에 뒀다.
`check-ast`와 체인 결합 검사는 상위 경로를 따라 이 패키지도 본다.

증거에서 빠진 개수를 담을 자리가 `Finding`에 없었다. `RuleKey`에 넣으면 개수에 따라 `ID`가 바뀐다.
그래서 필드를 더했다. 이 값은 `ID`에 들어가지 않고, 0이면 JSON에도 없다.

## 2. 규칙

공통 조건은 다음과 같다.

- 성공한 트랜잭션의 로그만 읽는다.
- 토픽 수와 데이터 길이가 맞지 않는 로그는 건너뛴다. 주소 토픽은 앞 12바이트가 0이어야 한다.
- 증거는 결과마다 최대 32개(`MaxEvidence`)다. 어떤 로그를 남기는지는 감지기마다 다르다(아래 "남기는 증거").
- 결과는 대상 주소마다 하나이고 주소 순서다. `RuleKey`는 감지기 id다. 버전은 모두 `1`이다.

| 감지기 | 규칙 | 임계값과 기본값 | 심각도, 점수 | 놓치는 것 | 정상인데 보고하는 것 |
| --- | --- | --- | --- | --- | --- |
| `approval-sweep` (defi_exploit) | 한 블록에서 서로 다른 소유자 여럿이 같은 spender에게 무제한 ERC-20 `Approval`을 남긴다 | `MinOwners` 5(최소 2), `MinSweptOwners` 2(1 이상 `MinOwners` 이하), `MinAllowance` 2^96-1, `TrustedSpenders` 없음 | medium, 빼 간 소유자가 `MinSweptOwners` 이상이면 high. 점수는 소유자 수 / `MinOwners` | 여러 블록에 걸친 승인, 뒤 블록의 인출, 생성 트랜잭션 안의 새 컨트랙트 인출, 트랜잭션 대상이 아닌 컨트랙트의 인출, ERC-721/1155 전체 승인, Permit2 승인 | 새 거래소 라우터에 몰린 승인, permit 서명을 대신 보내는 relayer, 승인 감소 때 로그를 남기는 토큰, 뒤에 철회한 승인, 가짜 로그 |
| `emergency-pause` (governance) | 지켜보는 컨트랙트가 설정한 이벤트를 남긴다 | `Events` 기본 `Paused(address)` 두 형태, `Contracts` 없음(전부) | medium, `Contracts`를 지정하면 그 주소만 보고 high. 점수 1 | 다른 시그니처로 멈추는 컨트랙트, 로그 없이 멈추는 컨트랙트 | 계획 점검, 정지 상태 배포, 흉내 낸 로그 |
| `large-mint` (governance) | 한 블록에서 0 주소발 ERC-20 `Transfer`의 합이 토큰 임계값 이상이다 | `Thresholds`(토큰별), `AnyToken`(기본 없음). 임계값이 하나도 없으면 생성 오류 | high. 점수는 합 / 임계값(넘치면 최댓값) | 임계값 없는 토큰, 여러 블록에 나눈 발행, `Transfer` 없는 잔액 증가, ERC-721/1155 | 계획 발행, 첫 공급, 브리지와 wrapped 코인, flash mint, 가짜 로그 |
| `proxy-upgrade` (governance) | EIP-1967 `Upgraded(address indexed)` 로그(토픽 2개, 데이터 없음) | `Contracts` 없음(전부). 수치 임계값 없음 | medium, `Contracts`를 지정하면 high. 점수 1 | 로그 없는 프록시, `BeaconUpgraded`, `AdminChanged`, 다른 프록시 방식 | 프록시 배포, 계획 업그레이드, 업그레이드 가능 beacon, 흉내 낸 로그 |

### "빼 간 소유자"의 뜻

승인 뒤에 같은 토큰의 `Transfer`가 0보다 큰 금액을 소유자가 아닌 주소로 옮긴다.
그 트랜잭션은 소유자가 보내지 않았고, spender가 보냈거나 받았다.
소유자가 직접 보낸 스왑은 정상 사용이므로 세지 않는다.

- 0 주소와 spender 자신은 소유자로 세지 않는다.
- 블록 뒤쪽에서 철회하거나 줄인 승인도 센다.
- 해석하지 못한(opaque) 트랜잭션의 `From`은 노드가 알려 준 값이고 서명으로 확인하지 않는다.
  값이 없으면 0 주소다. 소유자가 보냈는지 알 수 없으므로 인출로 세지 않는다.
- 컨트랙트 생성 트랜잭션은 대상이 없다. spender가 보낸 경우만 센다.

악성 토큰은 가짜 승인과 인출 로그를 남길 수 있다. 그러면 아무것도 하지 않은 라우터가 high로 보고된다.
`TrustedSpenders`에는 Permit2와 널리 쓰는 라우터를 넣어야 한다. 기본값은 비어 있다.

### 남기는 증거

| 감지기 | 상한을 넘을 때 남기는 로그 | 밀어낼 수 있는 것 |
| --- | --- | --- |
| `approval-sweep` | 소유자별 첫 승인과 인출. 인출은 최소 16자리, 소유자당 하나를 먼저 채운다 | 블록 앞쪽의 sybil 승인과 sybil 인출이 실제 피해자의 것을 밀어낸다 |
| `large-mint` | 금액이 큰 발행 32개. 같으면 앞선 로그 | 더 크거나 같은 앞선 발행이 다른 발행을 밀어낸다 |
| `proxy-upgrade` | 앞 31개와 마지막 로그. 마지막이 적용 중인 구현을 알려 준다 | 31번째 뒤의 중간 업그레이드는 빠진다 |
| `emergency-pause` | 앞 32개 | 같은 컨트랙트의 뒤 로그는 빠진다 |

빠진 로그 수는 `OmittedEvidence`에 남는다.

### 설정과 `ID` (P7-4의 열린 항목)

설정은 `ID`에 들어가지 않는다. 같은 블록을 다른 설정으로 판정하면 `ID`는 같고 심각도나 점수가 다를 수 있다.
P7-4에서 `ID`로 저장할 때, 설정이 바뀐 뒤 덮어쓸지 무시할지 정해야 한다.

### "대량 발행"의 뜻

로그에는 소수 자릿수도 가격도 없다. 토큰마다 기본 단위가 달라 공통 기본값을 정할 수 없다.
그래서 "대량"은 운영자가 토큰에 정한 기본 단위 수량 이상으로 정했다.
`AnyToken`은 토큰들의 자릿수가 같은 체인에서만 맞는다.

### 체인 전용 컨트랙트

체인 중립 패키지에는 특정 체인의 주소와 이벤트를 적지 않았다.
긴급 정지는 `EventShape`(토픽, 토픽 수, 데이터 길이)와 `Contracts`로 지정한다.
StableNet의 `EmergencyPaused(uint256 indexed)`는 토픽 2개, 데이터 0바이트로 지정할 수 있다.
발행은 `Transfer`만 센다. StableNet 발행이 `Mint`와 함께 0 주소발 `Transfer`를 남기는지는 확인하지 않았다.
남기지 않는다면 `x/stablenet`에 전용 감지기가 필요하다.

## 3. 플래시론 감지기를 만들지 않은 이유

블록 하나의 로그만으로는 쓸 만한 규칙을 세울 수 없다고 판단했다.

- 일부 대출은 로그로 알 수 있다. Aave V3의 `FlashLoan`, Uniswap V3의 `Flash`가 있다.
  Uniswap V2의 flash swap은 `Swap`과 `Sync`만 남긴다.
- 대출 자체는 정상 활동이다. 차익 거래, 청산, 담보 교체가 쓴다. 이 규칙은 대부분 정상을 보고한다.
- 공격을 가르는 것은 다른 계정이나 풀의 손실이다. V2 풀은 `Sync`로 변경 뒤 준비금을 알려 준다.
  풀 전반에 대해서는 로그가 준비금을 주지 않고, 뷰에는 풀 집합도 없다.
- "대출과 여러 풀의 스왑"은 차익 거래의 모양과 같다. 그래서 대신 쓸 수 없다.

필요한 것은 다음과 같다.

- 대출자와 풀의 목록(`dex.pools`).
- 트랜잭션 전후의 풀 준비금이나 잔액(`token.transfers`, 상태 조회를 뷰에 미리 채우는 일).
- 검증서의 ">80% 이탈" 같은 손실 비율 임계값.

## 4. RED와 GREEN

생성자가 검사하지 않고 `AnalyzeBlock`이 아무것도 내지 않는 뼈대에서 돌렸다.

```
--- FAIL: TestFindingOmittedEvidence
--- FAIL: TestApprovalSweep/at_the_threshold
--- FAIL: TestEmergencyPause/Paused_of_any_contract
--- FAIL: TestLargeMint/at_the_threshold
--- FAIL: TestProxyUpgrade/upgrade
--- FAIL: TestSettingsRefusals/no_allowance
--- FAIL: TestSettingsAreCopied   (뒤이어 nil 참조 panic)
rules_test.go:519: anomalytest: detector approval-sweep gave no findings; the check would prove nothing about it
--- FAIL: TestDeterministic
--- FAIL: TestFindingIDIsStable
--- FAIL: TestManyLogs
--- FAIL: TestCancelledContext
```

음성 케이스와 fuzz seed는 뼈대에서도 통과했다. 양성 케이스가 함께 있어야 뜻이 있다.

증거 배분은 따로 RED를 확인했다.

```
--- FAIL: TestApprovalSweep/the_limit_keeps_sweeping_transfers
--- FAIL: TestApprovalSweep/many_sweeping_transfers_leave_half_to_approvals
```

둘째 케이스는 테스트가 틀린 부분도 있었다. 인출을 보낸 계정이 소유자 한 명과 같았다. 고쳤다.

### 검토에서 고친 것

독립 검토의 지적을 반영했다. 고치기 전 코드에서 확인한 RED다.

```
--- FAIL: TestApprovalSweep/transfers_of_nothing_sweep_nothing
--- FAIL: TestApprovalSweep/transfers_to_the_owner_sweep_nothing
--- FAIL: TestApprovalSweep/the_spender_is_not_an_owner
--- FAIL: TestApprovalSweep/the_zero_address_is_not_an_owner
--- FAIL: TestApprovalSweep/each_swept_owner_before_repeats
--- FAIL: TestApprovalSweep/an_opaque_transaction_without_a_sender_sweeps_nothing
--- FAIL: TestLargeMint/the_largest_mints_are_kept
--- FAIL: TestProxyUpgrade/the_last_upgrade_is_kept
```

함께 더한 빈틈 테스트는 고치기 전 코드에서도 통과했다.
그래서 코드를 하나씩 바꿔 11가지 모두 해당 테스트가 실패하는 것을 확인하고 되돌렸다.
기존 두 테스트는 바뀐 규칙에 맞게 데이터를 고쳤다. 인출 받는 주소와 소유자 주소가 겹쳤다.

구현 뒤 결과다.

```
ok  github.com/0xmhha/indexer-go/pkg/anomaly          (-race)
ok  github.com/0xmhha/indexer-go/pkg/anomaly/anomalytest
ok  github.com/0xmhha/indexer-go/pkg/anomaly/rules
fuzz: execs: 160447 ... PASS   (FuzzLogs, 15초)
```

`gofmt`, `go vet`, `golangci-lint`(0건), `pkg/chains`, `pkg/core/port`, `make check-ast`, `check_docs.py`도 통과했다.
`TestDeterministic`은 `GOMAXPROCS=1 -race -count=20`을 통과했다.

## 5. 확인하지 않은 것

- 실제 체인의 블록으로 돌리지 않았다. 기본 임계값의 오탐률은 모른다.
- 검증서의 합성 코퍼스를 `testchain` 시퀀스로 재현하지 않았다. 테스트는 뷰를 직접 만든다.
- 전체 테스트와 PostgreSQL 테스트는 돌리지 않았다.
- 새 동시성 코드는 없어 `-count=200`은 돌리지 않았다.
- 감지기마다 `view.Transactions()`가 블록을 한 번 복사한다. 로그 10만 개 테스트는 통과하지만 메모리는 측정하지 않았다.
- 결과 수에는 상한이 없다. 대상 주소 수만큼 나오고, 블록의 로그 수를 넘지 않는다. 지금은 상한을 두지 않는다.
  서로 다른 컨트랙트의 `Upgraded` 로그 10만 개를 한 번 측정했다. 결과 10만 건, 약 0.2초, 할당 227 MB, JSON 46 MB다.
  P7-4에서 블록당 상한이 필요한지 정한다.
