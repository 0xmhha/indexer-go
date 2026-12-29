# V2-P7 진행 기록 3: P7-3 규칙 감지기 B와 통계 기준선

[plan.md](plan.md) §5.1, [checklist.md](checklist.md)의 "P7-3"을 구현했다.
저장, 워커, 이벤트, 설정 파일 키, API는 만들지 않았다.
감지기를 만드는 프로덕션 코드는 아직 없다.

## 1. 바뀐 것

- `pkg/anomaly/baseline`: 새 패키지. 고정소수점 EWMA 평균, 분산, z-score.
- `pkg/anomaly/rules`: 블록 감지기 4개와 `transfer-surge`.
- `pkg/anomaly`: `Rewinder` 인터페이스, `ErrBlockOrder`, `ErrHistory`, `Registry.Rewind`.
- `pkg/anomaly/anomalytest`: `RequireRewindable`.
- `pkg/anomaly/rules/internal/fixtures`: 합성 블록 생성기와 `dev`, `holdout` 묶음.
- `pkg/anomaly/rules/report_test.go`: 픽스처별 탐지 결과를 출력한다.
- `CLAUDE.md`: `pkg/anomaly` 줄을 고쳤다.

이전 작업의 파일은 다음만 고쳤다.

- `rules/doc.go`: "모든 감지기는 상태가 없다"가 더는 맞지 않는다.
- `rules/rules.go`: 블록 전체에 대한 결과를 만드는 함수를 더했다.
- `rules/mint.go`: 금액 합과 큰 로그를 모으는 코드를 `transferAmounts`로 떼어 급등 감지기와 같이 쓴다. 판정은 같다.

## 2. 규칙

결과의 `RuleKey`는 감지기 id이고 버전은 `1`이다. 블록 감지기의 대상(`Subject`)은 비어 있다.

| 감지기 | 규칙 | 기본값 | 분류, 심각도, 점수 | 증거 | 놓치는 것 | 정상인데 보고하는 것 |
| --- | --- | --- | --- | --- | --- | --- |
| `deep-reorg` | `ReorgDepth >= MinDepth` | 4 | network_dos, high, 깊이/`MinDepth` | 블록 | 꺼져 있던 동안의 Reorg, 연속된 얕은 Reorg | 낡은 가지의 노드에서 다른 노드로 옮긴 인덱서 |
| `failed-transactions` | 트랜잭션이 `MinTransactions` 이상이고 실패가 `MinPercent`% 이상 | 20, 90 | network_dos, medium, 실패 비율 | 앞의 실패 트랜잭션 32개 | 작은 블록, 여러 블록에 나눈 스팸, 성공하는 스팸 | 선착순 발행, 차익 거래 경쟁 |
| `low-participation` | 서명한 검증자가 `MinPercent`% 미만 | 67 | consensus, medium, 서명/검증자(낮을수록 나쁨) | 블록 | 합의 기록이 없는 블록, 정족수가 기준보다 높은 체인의 확정 서명 | 검증자의 평범한 중단, 3개 중 2개처럼 정족수가 기준 아래인 작은 집합 |
| `round-change` | 실패한 라운드가 `MinRounds` 이상 | 2 | consensus, medium, 라운드/`MinRounds` | 블록 | 블록마다 한 번씩인 라운드 변경 | 재시작 중인 제안자, 평범한 지연 |
| `transfer-surge` | 토큰의 블록 전송 합이 기준선보다 `MinZScore` 이상 크고 토큰의 최소 금액 이상 | 아래 | defi_exploit, medium, z-score | 센 로그 중 큰 것 32개 | 아래 | 아래 |

`low-participation`은 검증자와 서명자를 한 번씩만 센다. 검증자가 아닌 서명자는 세지 않는다.
합의가 없거나, 검증자가 없거나, 서명자가 0이면 결과가 없다.
서명이 하나도 없는 블록은 기록이 없는 것으로 본다(체인의 첫 블록).
WBFT의 확정 서명은 정족수 이상이므로, 기본값 67은 큰 검증자 집합에서 거의 걸리지 않을 수 있다.
뷰를 채우는 P7-5에서 어떤 서명을 넣을지 정해야 한다.

## 3. 대량 전송 급등

### 무엇을 재는가

블록 하나에서 토큰 하나의 `Transfer` 금액 합을 표본으로 삼는다.
성공한 트랜잭션의, 금액이 0보다 크고 서로 다른 두 계정 사이의 전송만 센다.
발행, 소각, 자기 전송은 세지 않는다. 합이 2^256 이상이면 2^256-1로 한다.
센 전송이 없는 블록은 표본이 아니다.

횟수가 아니라 금액을 고른 이유는 둘이다.

- 금액 0인 전송은 누구나 남길 수 있다. 횟수는 값이 싸게 부풀릴 수 있다.
- 큰 전송 한 건은 횟수를 바꾸지 않는다.

### 감시 대상

설정에 적은 토큰만 본다(1개 이상 1,024개 이하). 적지 않은 토큰은 보관하지 않는다.
남이 만든 토큰과 로그는 자리를 차지하지 못하고, 감시 토큰에 대한 결과도 만들지 못한다.
그래서 버리는 순서가 필요 없다. "상한까지 아무 토큰이나 보는" 방식은 만들지 않았다.

보유한 쪽이 판정을 끌고 갈 여지는 남는다. 뒤의 "남는 것"에 적었다.

### 판정과 갱신 순서

표본은 먼저 이전 블록들의 기준선으로 판정하고, 그다음 기준선에 들어간다.
먼저 넣으면 급등이 자기를 재는 편차를 키운다.

판정이 시작된 토큰의 모든 표본은 `평균 ± k × 편차`로 잘라 넣는다. `k`는 `LearnZScore`다.
`MinZScore`와는 별개의 설정이다. 편차가 0이면 자를 기준이 없어 그대로 넣는다.

`k × k <= 1/(1-w)`이면 생성자가 거부한다. 블록마다 분산의 변화가 최대 `(1-w)(1+w*k^2)`배이기 때문이다.
그 값이 1 이하이면 분산은 줄기만 한다. 결국 `MinSpread` 바닥에 붙어 잡음이 큰 토큰을 계속 보고한다.
`w`=0.1이면 `k`는 1.054093 이상이어야 한다.

### `k`를 고른 근거

다음 명령으로 다시 측정한다. 다른 설정은 기본값이고, 평소 금액은 1,000,000 단위다.

```
ANOMALY_SURGE_MEASURE=1 go test -run TestSurgeMeasure -v ./pkg/anomaly/rules
```

잡음은 시드를 고정한 합성 데이터다. 값은 10,000블록당 결과 수이고 시드 5개의 평균이다.

| 잡음 | k=1 | k=1.5 | k=2 | k=3 | k=6 |
| --- | --- | --- | --- | --- | --- |
| 균등(0.5~1.5배) | 32.6 | 0.0 | 0.0 | 0.0 | 0.0 |
| 정규 근사(표준편차 0.2) | 18.6 | 1.6 | 0.2 | 0.0 | 0.0 |
| 로그정규(sigma 1) | 3186.4 | 550.0 | 313.6 | 187.8 | 123.4 |
| 로그정규(sigma 2) | 4037.2 | 1334.8 | 852.8 | 506.0 | 291.2 |
| 하루 주기(7,200블록) | 0.0 | 0.0 | 0.0 | 0.0 | 0.0 |

평소 1,000 안팎인 토큰에서 측정한 값은 다음과 같다.

| 항목 | k=1 | k=1.5 | k=2 | k=3 | k=6 |
| --- | --- | --- | --- | --- | --- |
| 3배 새 수준을 배우는 블록 | 65 | 25 | 12 | 6 | 2 |
| 10배 새 수준을 배우는 블록 | 185 | 53 | 25 | 11 | 4 |
| 1번째 블록의 조용한 최대 금액 | 1,634 | 1,634 | 1,634 | 1,634 | 1,634 |
| 10번째 블록 | 1,788 | 1,909 | 2,525 | 6,887 | 356,633 |
| 25번째 블록 | 2,077 | 3,118 | 10,068 | 332,649 | 1.5×10^10 |
| 2배 이동을 가리는 1단위 블록 수 | 200 초과 | 27 | 10 | 4 | 1 |

`k`=1은 생성자가 거부하는 값이다. 측정은 검사를 건너뛰고 했다.

기본값은 2다.

- 1.5는 새 수준을 배우는 데 두 배쯤 걸리고, 꼬리가 두꺼운 잡음의 결과가 1.6~1.8배다.
- 3 이상은 조용한 금액이 25블록 만에 수백 배가 된다. 1단위 블록 몇 개로도 가려진다.
- 2는 그 사이다. 25블록에 약 6배이고, 정상 잡음의 결과는 거의 없다.
- 꼬리가 두꺼운 잡음은 어느 `k`에서도 많이 보고한다. `k`=2에서 블록의 3%와 9%다.
  `k`로 풀 수 없는 규칙의 한계다. 그런 토큰은 `MinZScore`를 올리거나 감시에서 빼야 한다.

### 남는 것

- 한계 바로 아래 금액을 이어 보내면 한계가 오른다. `w`=0.1, `k`=2에서 장기적으로 블록당 약 12%다.
  20블록쯤에 열 배가 된다. 편차는 블록당 최대 `sqrt((1-w)(1+w*k^2))`=1.1225배다.
- 1단위를 옮기는 블록이 10개 이어지면 평소의 두 배 이동은 보고되지 않는다.
  토큰의 최소 금액은 보고할 금액의 하한일 뿐이고 이것을 막지 않는다.
- 작은 잔액을 한 블록 안에서 주고받으면 합이 얼마든지 된다. 순변화 없는 급등이 보고된다.
- 준비 기간의 표본은 자르지 않는다. 처음 `MinSamples` 안의 큰 금액은 뒤의 급등을 가린다.

### 설정과 기본값

| 설정 | 기본값 | 범위 |
| --- | --- | --- |
| `Tokens`(토큰별 최소 금액) | 없음(생성 오류) | 1~1,024개, 금액 1~2^256-1 |
| `Weight` | 0.1 | 0 초과 1 미만 |
| `MinZScore` | 6 | 0 초과 |
| `LearnZScore` | 2 | `k*k*(1-Weight) > 1` |
| `MinSpread`(평균 대비 최소 편차) | 0.1 | 0 이상 |
| `MinSamples` | 30 | 2 이상 |
| `History` | 128 | 1~1,024 |

기본값은 실제 데이터로 정하지 않았다.

놓치는 것: 적지 않은 토큰, 최소 금액 미만, 여러 블록에 나눈 인출, 발행과 소각, ERC-721/1155, 준비 기간.
정상인데 보고하는 것: 금고와 거래소의 이동, 에어드랍, 브리지 출금, 조용한 뒤의 첫 바쁜 블록.

### 메모리와 시간

토큰마다 기준선 하나를 둔다. 이력의 블록마다는 그 블록에서 움직인 토큰의 이전 기준선을 둔다.
임시 테스트로 힙 증가와 마지막 100블록의 평균 시간을 측정했다(개발 장비 한 대).

| 구성 | 힙 | 블록당 시간 |
| --- | --- | --- |
| 토큰 1,024개, 이력 1,024, 평범한 금액(10^18 단위) | 약 261 MB | 3.3 ms |
| 같은 구성, 1과 2^256-1을 번갈아 | 약 328 MB | 6.0 ms |
| 토큰 1개, 기본 이력, 2,000블록 | 약 41 KB | 3.8 µs |
| 토큰 1개, 기본 이력, 100,000블록 | 약 43 KB | 3.5 µs |

이력이 넘치면 가장 오래된 블록부터 버린다. 블록 수가 늘어도 메모리는 늘지 않았다.

## 4. 기준선의 정의

가중치 `a`(0 초과 1 이하)에서 첫 표본은 평균이고 분산은 0이다. 그다음 표본 `x`는 다음과 같다.

```
d         = x - mean
mean'     = mean + a*d
variance' = (1-a) * (variance + d*(a*d))
deviation = max( isqrt(variance), mean*MinSpread )
z         = (x - mean) / deviation
limit     = ceil( mean + MinZScore*deviation )
```

- 평균은 표본의 1/10^12 단위, 분산은 그 제곱 단위의 `math/big` 정수다.
- 나눗셈은 0 쪽으로 버리고 제곱근은 내림한다. `limit`만 올림한다.
- 표본은 0부터 2^256-1까지다. 벗어나면 `ErrSample`이다. 넘침은 없다.
- z-score는 6자리 `Score`다. `int64`를 넘으면 최댓값이나 최솟값이 된다.
- 편차가 0이면 z-score와 `limit`이 없다. 표본이 없거나, `MinSpread`가 0이고 값이 변하지 않은 경우다.
- 오차 상한은 평균 `1/(a*10^12)` 미만, 분산 `(3r+1)/(a*10^12)` 미만이다. `r`은 최대 표본과 최소 표본의 차이다.

`TestAgainstExactArithmetic`이 `math/big.Rat`로 계산한 값과 비교한다.
가중치 4개, 표본 범위 3개, 표본 150개씩이다.
z-score는 제곱해서 비교한다. 허용 오차는 2/10^6에 값의 10^-5를 더한 것이다.

## 5. 되돌리기 계약

`anomaly.Rewinder`의 doc comment가 정본이다. P7-4와 P7-5가 지킬 것은 다음과 같다.

| 상황 | 동작 |
| --- | --- |
| 첫 블록 | 어느 높이든 받는다. 시작 블록이 다르면 판정이 다를 수 있다 |
| 다음 블록 | 높이가 1 크고 부모가 직전 블록이어야 한다 |
| 같은 블록 다시 | 한 번만 세고 같은 답을 낸다 |
| 빈 높이, 옛 블록, 다른 부모 | `ErrBlockOrder`, 상태는 그대로다 |
| Reorg | `Rewind(분기 높이)` 뒤에 새 가지를 순서대로 준다 |
| 이력보다 오래된 높이 | `ErrHistory`, 상태는 그대로다. 새 인스턴스를 만들어 앞 블록부터 다시 읽는다 |
| 고루틴 | 인스턴스 하나는 한 번에 한 고루틴이 쓴다 |

- `Rewind(h)` 바로 뒤에 `h` 블록을 다시 주는 것은 보장하지 않는다.
- 오류가 난 마지막 블록의 재시도는 그 블록이 빠진 상태일 수 있다. 같은 블록을 다시 주면 된다.
- `Registry.Rewind`가 오류를 돌려주면 일부만 되돌아간 상태다. 레지스트리를 버린다.
- 되돌린 뒤의 판정 상태는 새 가지만 본 감지기와 같다. 더 되돌릴 수 있는 블록 수는 더 적을 수 있다.
- 재시작하면 상태가 없다. P7-5는 몇 블록을 다시 읽어 준비할지 정해야 한다.
  EWMA는 시작 지점의 영향이 줄어들 뿐 비트까지 같아지지는 않는다.
  같은 `ID`의 결과가 점수가 다르거나 한쪽에만 있을 수 있다.

## 6. 픽스처 보고

```
go test -run TestFixtureReport -v ./pkg/anomaly/rules
```

게이트가 아니다. 픽스처를 읽지 못할 때만 실패한다. 감지기는 기본값이고 감시 토큰만 지정했다.

| 묶음 | 기대한 탐지 | 원치 않은 탐지 | 놓침 | 정밀도 | 재현율 |
| --- | --- | --- | --- | --- | --- |
| dev | 9 | 0 | 0 | 1.000000 | 1.000000 |
| holdout | 1 | 4 | 12 | 0.200000 | 0.076923 |

holdout의 내용은 다음과 같다.

| 픽스처 | 결과 |
| --- | --- |
| 잡음이 큰 토큰의 큰 전송 | 탐지 |
| 잡음이 큰 토큰의 중간 크기 인출 | 놓침 1 |
| 여러 블록에 나눈 인출 | 놓침 10 |
| 계획된 금고 이동 | 원치 않은 `transfer-surge` |
| 선착순 발행 | 원치 않은 `failed-transactions` |
| 작은 블록의 스팸(15건) | 놓침 1 |
| 새 거래소 라우터 | 원치 않은 `approval-sweep` |
| 계획 점검 | 원치 않은 `emergency-pause` |
| 깊이 3 Reorg, 검증자 4개 중 1개 중단 | 결과 없음(기대와 같음) |

결과를 보고 임계값이나 규칙을 바꾸지 않았다.
검토 뒤 학습 규칙을 바꾸고 다시 돌렸다. 건수는 같고 점수만 조금 달라졌다.
이 변경은 검토에서 나온 공격 재현과 합성 잡음 측정에 근거했고, holdout으로 정하지 않았다.
두 묶음과 규칙을 같은 작성자가 만들었으므로 holdout은 독립 평가가 아니다.
건수가 적고 놓침 12건 중 10건이 한 픽스처에서 나와, 비율은 품질의 추정치가 아니다.

## 7. RED와 GREEN

생성자가 검사하지 않고 아무 결과도 내지 않는 뼈대에서 돌렸다.

```
--- FAIL: TestRegistryRewind
--- FAIL: TestCompareRewind
--- FAIL: TestByHand
--- FAIL: TestEmptyAndZeroVariance
--- FAIL: TestAddRefusals
--- FAIL: TestExtremes
--- FAIL: TestAgainstExactArithmetic
--- FAIL: TestDeepReorg
--- FAIL: TestFailedTransactions
--- FAIL: TestLowParticipation
--- FAIL: TestRoundChange
--- FAIL: TestBlockRuleSettingsRefusals
--- FAIL: TestBlockRulesDeterministicAndCancelled
--- FAIL: TestTransferSurge/surge
--- FAIL: TestTransferSurgeFinding
--- FAIL: TestTransferSurgeSaturates
--- FAIL: TestTransferSurgeOrder
--- FAIL: TestTransferSurgeCancelled
--- FAIL: TestTransferSurgeHistory
--- FAIL: TestTransferSurgeSettingsRefusals
--- FAIL: TestTransferSurgeHarness
```

`TestTransferSurgeRewind`, `TestTransferSurgeCounts`, fuzz seed는 처음에 뼈대에서도 통과했다.
빈 상태끼리 같았기 때문이다. 비어 있지 않은 상태를 요구하도록 고친 뒤 실패를 확인했다.

```
--- FAIL: TestTransferSurgeCounts
--- FAIL: TestTransferSurgeRewind
--- FAIL: FuzzTransferSurgeSequence/seed#0 (seed#1, seed#2)
```

`TestValue`, `TestSameSamplesSameState`, `TestShared`는 뼈대에서 통과하거나 뼈대 뒤에 더했다.
이 셋은 RED로 증명한 테스트가 아니다. 음성 케이스도 양성 케이스와 함께여야 뜻이 있다.

구현 코드를 하나씩 바꿔 14가지를 확인했다. 13가지는 테스트가 실패했다.
블록 합의 포화를 없앤 것만 살아남았다. 준비 전 블록의 케이스를 더해 실패를 확인했다.

구현 뒤 결과다.

```
ok  github.com/0xmhha/indexer-go/pkg/anomaly               (-race)
ok  github.com/0xmhha/indexer-go/pkg/anomaly/anomalytest
ok  github.com/0xmhha/indexer-go/pkg/anomaly/baseline
ok  github.com/0xmhha/indexer-go/pkg/anomaly/rules
FuzzTransferSurgeSequence  20초, 115,828회, PASS
FuzzLogs                   5초, 43,663회, PASS
```

`gofmt`, `go vet`, `golangci-lint`(0 issues), `pkg/chains`, `pkg/core/port`, `make check-ast`, `check_docs.py`도 통과했다.
`GOMAXPROCS=1 -race`로 공유 값 테스트를 200회, 결정성 테스트를 20회 통과했다.

## 8. 검토에서 고친 것

독립 검토가 급등 규칙을 끌고 갈 수 있음을 보였다. 고치기 전 코드에서 확인한 RED다.

```
--- FAIL: TestTransferSurgeSteeredUp        (10번째 356633, 25번째 15084568543)
--- FAIL: TestTransferSurgeSteeredByDust    (1단위 블록 뒤 2000, 2500이 조용하다)
--- FAIL: TestTransferSurgeAfterSurge       (급등 뒤 두 배가 조용하다)
--- FAIL: TestTransferSurgeLearnZScore
--- FAIL: TestTransferSurgeUpdateError      (갱신 오류가 사라진다)
```

- 학습 표본을 양쪽에서 자른다(`LearnZScore`).
- 기준선 갱신 오류를 `findings`의 반환값이 덮어쓰던 것을 고쳤다.
- `RequireRewindable`의 "가지에서 결과가 있다" 검사는 공통 앞부분의 결과도 세고 있었다.
  조용한 가짜 감지기를 더하자 드러났다. 가지 블록만 세도록 고쳤다.
- 하네스의 검사 다섯 개마다 그 검사만 걸리는 가짜 감지기를 더했다.
- 분기 뒤에 처음 나오는 토큰, 높이가 틀린 블록, 같은 높이로 두 번 되돌리기, 음수 z의 `Limit`을 더했다.
  이 네 가지는 기존 코드에서도 통과한다. 코드를 바꿔 실패하는 것으로 확인했다.
- 첫 블록의 재시도가 실패하면 감지기가 새것이 될 수 있음을 `Rewinder` 주석에 적었다.

고친 코드를 하나씩 바꿔 13가지가 모두 테스트에 걸리는 것을 확인했다.

## 9. 확인하지 않은 것

- 실제 체인의 블록으로 돌리지 않았다. 기본값의 오탐률은 모른다.
- 검증서의 합성 코퍼스를 `testchain` 시퀀스로 재현하지 않았다. 뷰를 직접 만든다.
- `ReorgDepth`와 `Consensus`를 채우는 코드는 없다(P7-5).
- 잡음 측정은 합성 데이터다. 실제 토큰의 금액 분포는 보지 않았다.
- `RequireRewindable`은 결과만 비교한다. 결과에 영향이 없는 상태 차이는 잡지 못한다.
  급등 감지기는 내부 상태를 따로 비교한다.
- 전체 테스트와 PostgreSQL 테스트는 돌리지 않았다.
