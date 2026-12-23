# P6-9 리뷰: GraphQL 인자 검증 도우미

## 판정

**고친 뒤 머지.** 코드 동작은 `HEAD`와 같았다. 고칠 것은 사용자 문서의 사실과 다른 문장이다(1번). 나머지는 낮은 순위다.

## 발견

### 1. [중] `docs/API.md`의 새 절이 사실보다 넓게 말한다

위치는 `docs/API.md`의 "GraphQL 인자 오류" 절(127행 부근)이다.

- "주소·해시·정수 인자를 거절하면 `extensions`가 붙는다"는 모든 조회에 해당하지 않는다. `contractVerification(address)`와 `verifyContract`의 `invalid address format`에는 붙지 않는다(`resolvers_contract_verification.go:56`, `:189`). `executionAccount`, `executionCode`, `executionStorage`의 거절에도 붙지 않는다. 앞의 다섯은 HTTP 요청으로 확인했다.
- "40자리 16진수만 받는 인자는 `tokenBalances(address)`와 `contractCall(address)`이다"도 틀렸다. `contractVerification`, `verifyContract`, 알림 필터의 `addresses`·`participants`(`internal/notifications/filter_event.go:129`)도 엄격하다. 구독 인자에도 `IsHexAddress` 검사가 있다(`subscription.go:1411`).
- `CLAUDE.md`의 "Resolvers read address, hash and integer arguments with the helpers"도 같은 범위 제한이 필요하다.

제안: 대상에서 빠진 조회를 한 문장으로 적는다. "40자리" 문장은 "일반 조회 가운데"로 좁히거나 목록을 채운다.

### 2. [하] `transactions`의 블록 범위 거절을 보는 시험이 없다

`resolvers.go`의 `resolveTransactions` 범위 거절을 `fmt.Errorf`로 되돌려도 패키지 시험이 모두 통과한다. `argumentCases()`에 `logsBlockRange`는 있고 `transactions`는 없다. 사례 하나를 더하면 된다.

### 3. [하] 알림 설정 수정의 필터 경로를 보는 시험이 없다

`applyNotificationSettingUpdates`에서 `parseNotifyFilter`의 오류를 무시해도 통과한다(`resolvers_notification.go:586` 부근). 이번에 생긴 공백은 아니다. `updateNotificationSetting`은 `id`와 `input`만 시험한다. 기록용 서비스의 `GetSetting`이 오류를 돌려줘 필터까지 가지 못한다.

### 4. [하] 손으로 해석하는 곳이 하나 남았다

`notification_expressions.go:80`의 `inputUint`는 `strconv.ParseUint`를 직접 부른다. 빈 문자열을 0으로 받는데 이름에 드러나지 않는다. `argUintLenient`를 쓰거나 주석을 달면 된다. 그 밖의 직접 해석은 `resolvers_contract_verification.go`, `subscription.go`, `offset_limit.go`다. 앞의 둘은 대상 밖이다.

### 5. [하] `argBigInt`의 이름이 관대함을 드러내지 않는다

부호, 음수, 64비트를 넘는 값을 받는다(`arguments.go:114`). 주석에는 "may have a sign"만 있다. 음수를 받는다고 명시하면 좋다. 다른 도우미의 이름은 동작과 맞다. 지워진 도우미나 쓰이지 않는 도우미는 없다.

### 6. [참고] 문서에 없는 `argument` 규칙

범위 순서 거절은 아래쪽 경계를 이름으로 쓴다. `blocks`에서 `numberTo`가 숫자가 아니라 무시되면 원인은 `numberTo`인데 `filter.numberFrom`으로 나온다. 이 규칙은 `progress-9.md`에만 있다. `API.md`에도 적는 편이 낫다.

### 7. [참고] REST는 입력 오류에 500을 준다

`/v1/blocks?numberFrom=5&numberTo=1`은 500이고 본문에 `INVALID_ARGUMENT`가 있다. 상태 코드는 기존 동작이다(`rest.go`의 `failed`). 후속 항목으로 남길 만하다.

## 확인한 것

### 차분 시험(직접 작성)

`HEAD` 사본과 작업 트리 사본에 같은 요청을 HTTP 핸들러로 보냈다.

- 대상: 인자가 있는 모든 query와 mutation. 스키마에서 자동으로 만들었다.
- 값: 잎 하나씩 바꾸기, 잎 두 개 동시에 틀리기, 3~5개 무작위. 리터럴과 변수 둘 다.
- 요청 수: 각 262,568건.
- 비교: HTTP 상태, 본문, 저장소와 노드에 넘어간 호출과 그 순서.
- 정규화: `INVALID_ARGUMENT` 확장을 지웠다. graphql-go가 무작위 순서로 내는 검증 오류는 정렬했다.
- 결과: **차이 0건.** 확장이 새로 붙은 오류는 27,246건, (필드, 인자) 짝은 43개다.
- 조건: 노드 속도 제한과 서킷 브레이커는 풀었다. 시간에 따라 결과가 달라지기 때문이다.

인자가 둘 다 틀릴 때 먼저 보고되는 인자가 같다. 거절 전후의 저장소 읽기도 같다.

### `extensions` 전달

- HTTP 응답, 별칭으로 묶은 여러 root 필드, non-null root 필드에서 확인했다.
- REST 오류 본문에도 나온다.
- JSON 배열 배치는 `HEAD`부터 지원하지 않는다(`Must provide an operation.`).
- 수정한 해석기는 모두 root 필드다. 중첩 해석기는 해당이 없다.
- graphql-go v0.8.1의 non-null 전파는 `*gqlerrors.Error`를 그대로 넘겨 확장을 잃지 않는다.
- `refuseWith`를 `fmt.Errorf`로 바꾸면 시험이 잡는다.

### 로그

바뀐 zap 필드는 두 곳의 `zap.Any("address", p.Args["address"])`다. 값이 문자열이라 출력은 `zap.String`과 같다. 로그 호출 수와 수준은 그대로다. 코드를 읽어 확인했고 로그 출력을 비교하지는 않았다.

### 변이 시험

20개를 `-overlay`로 넣었다. 18개를 시험이 잡았다. 살아남은 2개가 2번과 3번이다.

### 그 밖의 검사

| 검사 | 결과 |
| --- | --- |
| `go test -race -count=1 ./pkg/api/graphql ./internal/api/rest` | 통과 |
| `go test ./pkg/app`(`Snapshot`, `FrontendDocuments`, `GraphQL`, `Notification`, `REST`) | 통과 |
| `go vet`, `gofmt -l`(graphql 패키지) | 통과 |
| `GOTOOLCHAIN=go1.26.8 make lint` | 0건 |
| `scripts/check_docs.py`, `git diff --check` | 통과 |

## 기록 파일 크기

현재 2,230줄, 369,628바이트다. zlib 압축 크기는 약 17KB라 저장소 비용은 작다. (인자 짝) 132개의 결과 분류는 23종뿐이라 중복이 많다.

**제안**

1. 분류 23종마다 대표 짝 하나에만 입력 전체를 쓴다.
2. 나머지 짝에는 구분용 입력만 쓴다(빠짐, 빈 문자열, 정상값, 짧은 값, `-1`, `+1`, `007`, 64비트 초과).
3. 정상 주소와 해시는 `<A>`, `<H>`로 줄여 쓴다.

계산상 약 1,024줄, 144KB(압축 9KB)가 된다. **잃는 것:** 해석기 하나만 바뀌고 그 차이가 뺀 입력에서만 드러나면 놓친다. 이 축소안으로 변이 시험을 다시 돌리지는 않았다.

3번만 하면 잃는 것 없이 약 320KB가 된다. 짝마다 해시 한 줄을 두면 10KB 안팎이지만 무엇이 바뀌었는지 diff로 읽을 수 없다. 권하지 않는다.

추천: 지금 파일을 그대로 둔다. 압축 17KB를 위해 검출력을 줄일 이유가 작다.

## 확인하지 않은 것

- 차분 시험의 저장소는 대부분의 읽기에 오류를 돌려준다. 성공 응답의 변환은 비교하지 않았다. 그 코드는 diff에 없다. 일부 요청(238건)은 기록용 저장소의 미구현 메서드에서 panic이 났고 양쪽이 같았다.
- 실제 Pebble 데이터와 PostgreSQL.
- `x/<chain>`과 `internal/features/*/api`의 확장 해석기.
- `make check-ast`, 전체 `go test ./...`, 긴 fuzz.
