# P6-28 독립 검토

대상은 `c28e4673` 위의 커밋하지 않은 변경이다. 소스는 고치지 않았다. 시험과 변이는 임시 사본에서 했다.

## 판정

계산 규칙과 cursor 목록은 맞다. 고칠 점이 하나 있었고 고쳤다.

## 고친 것

첫 구현은 필드마다 변수 값을 다시 읽었고, 복잡도로 거절할 요청에도 offset 검사를 실행했다. 이제 변수 값은 요청당 한 번 읽고, offset을 뺀 복잡도가 상한을 넘으면 offset을 읽지 않는다. `TestVariableValuesAreReadOnce`가 읽은 값의 수를 센다.

## 확인한 것

- **우회**: 리터럴, 변수, 변수 기본값, 객체 변수, 객체 기본값, 숫자 문자열, bool, 음수, fragment, inline fragment, directive, 중첩 목록, `after`의 빈 값과 비문자열 값을 확인했다. 목록이 건너뛰는데 더하지 않는 경우는 찾지 못했다. `after`를 두 번 쓴 객체는 validation이 거절한다.
- **cursor 목록**: `cursorLists`의 목록은 Pebble과 PostgreSQL 모두 `after`가 있으면 offset을 적용하지 않는다. 잘못된 cursor는 오류가 되고 목록을 걷지 않는다.
- **더하는 목록**: `blocks`는 두 저장소 모두 위치를 계산한다. `epochs`, `userOperations`의 최근 경로처럼 저장소를 offset만큼 걷지 않는 목록에도 더하지만 offset 10,000에서 200이라 상한에 여유가 있다.
- **frontend 문서**: 137개를 offset 10,000, limit 100으로 계산했다. 최댓값은 2,401이다. REST는 이 검사를 거치지 않고, 구독에는 offset 인자가 없다.
- **응답 순서**: offset이 상한 안이면 `QUERY_TOO_COMPLEX`, 상한을 넘으면 offset을 뺀 복잡도에 따라 이전과 같은 응답이다. depth는 그대로다. `max_complexity`가 0이면 영향이 없다. `max_offset`이 꺼진 상태에서 int64를 넘는 offset 리터럴은 validation 오류 대신 `QUERY_TOO_COMPLEX`가 된다.

## 문서

- `progress-28.md`의 `feePayerTransactions` 설명을 바로잡았다.

## 변이

`limits.go`에 27개를 적용했다. 19개는 시험이 잡았다. 남은 8개는 다음과 같다. 그 뒤에 더한 시험이 아래 네 줄의 변이를 잡는다.

| 변이 | 평가 |
|---|---|
| `int(min(cost, MaxInt32))`의 상한 제거 | 결과가 같다 |
| 마지막 `saturatingAdd`를 `+`로 | 현실 크기에서 결과가 같다 |
| 재계산 조건을 `overOffset`만으로 | 응답이 같다 |
| `after`가 문자열이 아닌 객체 변수를 cursor로 인정 | 시험이 없다. 실행에서는 cursor 오류가 된다 |
| `pagination` 인자 이름 검사 제거 | 시험이 없다. 다른 인자에 변수를 쓰는 cursor 페이지에 더 매길 수 있다 |
| `after` 필드 이름 검사 제거 | 시험이 없다. offset을 변수로 준 cursor 페이지에 더 매길 수 있다 |
| 확장의 `records`, `dexTrades`를 `cursorLists`에서 제거 | 시험이 core schema만 본다. 확장 목록을 고정하는 시험을 권한다 |

## 실행하지 않은 것

PostgreSQL 시험, `-race`, lint, `pkg/app`은 실행하지 않았다.
