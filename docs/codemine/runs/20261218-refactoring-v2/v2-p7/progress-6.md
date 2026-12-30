# V2-P7-6 진행 기록: CEL 윈도우 함수

[plan.md](plan.md) §5.2와 [checklist.md](checklist.md)의 P7-6을 구현했다.
운영 경로에서 이 규칙을 평가하는 곳은 아직 없다. P7-4와 P7-11이 쓴다.

## 1. 만든 것

새 패키지 `pkg/anomaly/celrule`이다.

| 파일 | 내용 |
| --- | --- |
| `rule.go` | 이상 규칙 전용 CEL 환경, `Compiler`(LRU 캐시와 무캐시 컴파일), 비용 모델, 평가 |
| `source.go` | `WindowSource` 인터페이스, 지표 열거형, 오류 |
| `relational.go` | `port.RelationalReader`와 `pkg/query`로 읽는 구현 |
| `math.go` | 평균과 z-score의 정수 연산 |

알림 환경(`expressionEnv`)은 바꾸지 않았다. 알림 쪽에는 설정이 세 함수를 거부하는 테스트만 더했다.
`pkg/query`의 카탈로그도 바꾸지 않았다. `pkg/anomaly/imports_test.go`의 검사 목록에는 `./celrule`을 더했다.

## 2. 결정과 이유

### 위치

`pkg/anomaly` 아래에 두었다. 저장 구현 없이 `pkg/core/port`의 인터페이스만 쓰므로 import 규칙을 지킨다.
`internal/publicerror`는 import하지 않는다. 이 패키지가 geth의 `rpc`를 끌어와 import 규칙에 걸린다.
대신 오류 타입에 `FixedText()`를 두어 `publicerror.Text`가 문구를 그대로 쓰게 했다.

`bigCmp`는 알림 쪽을 옮겨 쓰지 않고 짧게 다시 썼다. 두 환경이 따로 바뀔 수 있게 하기 위해서다.
LRU는 이미 공용인 `internal/lru`를 인스턴스만 따로 만들어 쓴다. 기본 크기는 1,024개다.

### 윈도우

윈도우 `n`은 평가 블록 앞의 `n`개 블록이다. 평가 블록은 넣지 않는다.
`baseline`이 표본을 넣기 전에 판정하는 것과 같다. 세 함수가 모두 같은 규칙을 따른다.

| 상황 | 답 |
| --- | --- |
| 윈도우가 첫 저장 블록 앞에서 시작한다 | 있는 블록만 본다 |
| 윈도우가 비었다 | `windowAvg`는 `"0"`, `txCountInWindow`는 0 |
| `zScore`의 윈도우가 `n`개를 못 채운다 | 0 |
| 윈도우의 값이 모두 같다(편차 0) | `zScore`는 0 |
| 저장된 블록 사이가 빠졌다 | `ErrMissingBlocks` |
| 평가 블록이 없거나 해시가 다르다 | `ErrBlockChanged` |
| 읽는 값이 NULL이다 | `ErrMissingValue` |

롤백하고 아직 다시 색인하지 않은 높이는 오래 가는 빈틈이 아니다. 그래서 평가 블록을 먼저 본다.
`windowAvg`는 평가 블록의 값을 쓰지 않는다. 그 블록의 NULL은 `zScore`만 실패시킨다.
두 함수가 읽기 하나를 나눠 쓰므로 평가 블록의 행도 함께 읽는다.

편차가 0이면 조용하던 구간 뒤의 급증은 `zScore`로 잡히지 않는다.

### 지표

| 지표 | 읽는 곳 |
| --- | --- |
| `tx_count` | `transactions`의 행 수 |
| `failed_tx_count` | `receipts`에서 `status = 0`인 행 수 |
| `gas_used` | `receipts.gas_used`의 합 |
| `native_value` | 성공한 트랜잭션의 `transactions.value` 합 |

네 지표는 블록 번호 인덱스가 있는 테이블의 컬럼으로 답할 수 있다.
`blocks`의 가스 사용량은 인코딩된 `data` 안에 있어 컬럼으로 읽지 못한다.
`gas_used`와 `value`는 마이그레이션 0026 이전 행에서 채우기가 끝나기 전까지 NULL이다. 그때는 평가가 실패한다.

`txCountInWindow`는 `address_transactions`를 쓰지 않는다. 블록 번호가 없어 주소의 전체 이력을 읽게 될 수 있다.
블록 범위의 `transactions`에서 `from_addr`나 `to_addr`가 주소인 행을 센다. 토큰 전송의 상대방은 세지 않는다.

### 숫자

부동소수점을 쓰지 않는다. 합과 제곱합은 `math/big`이다.
`windowAvg`는 내림한 정수의 10진 문자열이고 `bigCmp`로 비교한다. 평균이 1보다 작으면 `"0"`이 된다.
`zScore`는 백만분의 1 단위의 `int`(`anomaly.Score`)다. 0 방향으로 절사하고 `int64` 끝에서 멈춘다.
편차 `D`와 분산 `V`에서 `D²·10¹²/V`의 정수 제곱근에 `D`의 부호를 붙인다. 유리수 계산과 같은 값이다.
`baseline.ZScore`는 지수 가중 평균이라 "블록 n개의 윈도우"와 뜻이 달라 쓰지 않았다. 평균과 모표준편차를 쓴다.

### 비용과 읽기 상한

- 상수 윈도우가 1,000을 넘거나 0 이하면 컴파일에서 거부한다. `zScore`는 2 이상이다.
- 상수가 아닌 값은 평가할 때 검사한다. 비용 추정에서는 1,000으로 본다.
- 함수 하나의 비용은 `1000 + 20 × 블록 수`이고 상한은 100,000이다. 가장 큰 윈도우는 네 번까지 들어간다.
- 한 평가는 서로 다른 윈도우를 8개까지 읽는다. 같은 호출은 한 번만 읽는다.
- 읽기 하나는 트랜잭션 테이블을 100페이지(20,000행)까지 읽는다. 넘으면 `ErrReadLimit`이고 일부만으로 답하지 않는다.
- 블록 1,000개 윈도우는 블록마다 조건에 맞는 트랜잭션이 평균 20개를 넘으면 `ErrReadLimit`으로 끝난다.

### 계산량 상한

식의 추정 비용만으로는 실행 시간이 묶이지 않는다. 그래서 한 단계가 하는 일을 식의 길이로 묶었다.

| 장치 | 내용 |
| --- | --- |
| 뺀 함수 | 문자열, 바이트, 목록의 `+`, `map`, `filter`, `matches`, `dyn`, `timestamp`, `duration` |
| 뺀 값 | 맵, 메시지, 다른 목록을 담은 목록 |
| `bigCmp` | 128자를 넘는 문자열은 읽기 전에 거부하고, 비용은 길이를 따른다 |
| 문맥 확인 | 매크로가 100번 돌 때마다 `ctx`를 본다 |

`+`를 없애면 어떤 함수도 식에 적힌 것보다 긴 문자열이나 목록을 만들지 못한다.
중첩 목록은 비교 한 번의 비용으로 모든 경로를 걷게 되어 함께 막았다.
`cel-go`의 실행 비용은 그대로 두고 `bigCmp`와 윈도우 함수의 비용만 따로 준다.

### 실패

읽기가 실패하면 `||`나 `&&`가 값을 필요로 하지 않아도 평가 전체가 오류다. `false`로 답하지 않는다.
저장소와 드라이버의 문구는 `ErrRead` 뒤에 숨기고, 원인은 `Unwrap`으로 남긴다.
평가 자체의 실패는 고정 문구를 쓰고 `errors.Is`로 구분한다.

| 오류 | 뜻 |
| --- | --- |
| `ErrDivisionByZero` | 0으로 나눴다 |
| `ErrCostLimit` | 실행 비용이 상한을 넘었다 |
| `ErrArgument` | 함수 인자가 잘못됐다. `bigCmp`의 정수가 아닌 값도 여기에 든다 |
| `ErrEval` | 그 밖의 실패. 라이브러리 문구는 로그용 원인으로만 남긴다 |

### 평가마다 함수 연결

컴파일 결과(AST)만 캐시하고, 평가할 때마다 환경을 확장해 함수 구현을 붙인다.
함수가 평가의 `ctx`와 읽기 결과를 알아야 하기 때문이다. 폐기 예정인 `cel.Functions`는 쓰지 않았다.
Apple M4에서 읽기를 뺀 평가 한 번은 약 36µs, 할당 40KB였다.

## 3. RED와 GREEN

- RED: 알림 환경에서 `windowAvg`를 컴파일하면 `undeclared reference to 'windowAvg'`로 실패했다.
- 이 실패는 "거부된다"를 확인하는 테스트(`expression_window_test.go`)로 남겼다. 이 테스트는 기존 코드에서도 통과한다.
- GREEN: `celrule`의 테스트와 PostgreSQL 테스트 `TestWindowsOnPostgres`가 통과했다.
- 나머지 동작의 테스트는 구현과 함께 썼다. 동작마다 실패를 먼저 확인하지는 않았다.

리뷰에서 나온 항목은 고치기 전 코드에서 먼저 실패를 확인했다.

| 항목 | RED |
| --- | --- |
| 계산량 | 1초 마감의 평가가 7.1초 뒤에 오류 없이 끝났다 |
| 긴 `bigCmp` 인자 | 1,900자 문자열이 그대로 계산됐다 |
| 실패 문구 | 0으로 나누기와 정수가 아닌 인자가 `internal error`였다 |
| 롤백한 높이 | `ErrMissingBlocks`였다 |
| `windowAvg` | 평가 블록의 NULL 때문에 `ErrMissingValue`였다 |

`zScore`의 유리수 비교는 고치기 전 코드도 통과했다. 식을 단순하게 바꾼 것이고 값은 같다.

## 4. 확인하지 않은 것

- 큰 데이터에서의 실행 계획(`EXPLAIN`)과 2초 안에 끝나는지.
- 2초 초과는 가짜 reader가 `port.ErrQueryTimeout`을 돌려주는 방식으로만 확인했다.
- execution 모드와 읽기 도중의 실제 reorg.
- `go test ./...` 전체와 `make test-postgres` 전체.
- 가장 비싼 식의 실행 시간 상한은 측정한 몇 가지 식으로만 확인했다. 모든 식에 대한 증명은 아니다.

## 5. P7-4와 P7-11이 알아야 할 것

- `Compiler`는 인스턴스로 만들어 주입한다. 미리보기 도구는 `CompileUncached`를 쓴다.
- `Eval`에 마감 시간이 있는 `ctx`를 준다. 읽기 8개가 여러 페이지를 읽으면 2초 제한만으로는 전체가 길어진다.
- 오류는 `false`가 아니다. 시작 직후의 `ErrMissingBlocks`와 일시적 오류로 규칙을 끄지 않도록 구분한다.
- `ErrBlockChanged`는 reorg의 결과다. `ErrDivisionByZero`, `ErrCostLimit`, `ErrArgument`는 규칙의 문제다.
- 색인 프로세스의 관계형 읽기는 연결 하나를 나눠 쓴다(`relationalSlots`). API의 목록 읽기와 겹친다.
- 질의마다 트랜잭션이 따로다. 읽은 뒤 평가 블록의 해시를 다시 확인한다.
  그 사이에 reorg가 갔다가 되돌아온 경우는 알아채지 못한다.
- `declared` 모드는 트랜잭션을 저장하지 않아 지표가 0으로 나온다. 이 모드에서는 규칙을 열지 않는다.
- Pebble에는 `port.RelationalReader`가 없다.
- 평가 블록의 현재 값을 규칙에서 직접 읽는 함수는 없다. 현재 값은 `zScore`로만 비교한다.
- 상한 안의 식도 1초쯤 걸릴 수 있다. `&&`와 `||`의 항은 비용이 0이라서 반복 하나에 수백 개를 넣을 수 있다. 마감 시간이 지나면 몇 ms 안에 끝난다.
- `int(windowAvg("gas_used", 10)) > 2 * int(windowAvg("gas_used", 1000))`은 된다. 같은 식을 `native_value`에 쓰면 평균이 2^63-1 wei를 넘을 때 `ErrEval`이다. 금액의 배수 비교가 필요하면 함수를 더한다.
- `bigCmp`의 인자 오류는 CEL의 다른 오류처럼 `||`와 `&&`가 삼킬 수 있다. 읽기와 윈도우 인자의 오류는 삼키지 않는다.
- `block.number`와 `block.time`은 `uint`라서 상수에 `u`를 붙인다(`block.number % 100u == 0u`).
