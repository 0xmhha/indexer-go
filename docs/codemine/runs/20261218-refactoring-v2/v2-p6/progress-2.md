# P6-2 진행 기록: JSON-RPC 메서드 레지스트리

브랜치 `refactor/jsonrpc-registry`, 기준 `ffbec723`.
계획은 [plan.md](plan.md) 6.2절, 항목은 [checklist.md](checklist.md)의 P6-2다.

## 설계

- `spec.go`의 `Spec`이 메서드 하나를 설명한다. 이름, 요약, 파라미터, `ParamStructure`, `Access`, 스코프와 오류 문구의 주어, `NoSnapshot`, 핸들러, `Errors`, `Deprecation`이다. 결과 기술자는 P6-3에서 더한다.
- `NewHandler`가 레지스트리를 만든다. 내장 60개는 `methods_*.go`마다 있는 `xxxSpecs()` 표에서, 확장은 등록 목록에서 가져온다. 만든 뒤에는 바뀌지 않는다.
- 내장 항목의 핸들러는 메서드 표현식이다. 그래서 표는 `Handler` 없이 만들 수 있고 `GetNotificationMethods`도 표에서 이름을 뽑는다.
- `RegisterSpec`을 더했다. `RegisterMethod`, `RegisterMutationMethod`는 서명을 유지하고 파라미터 설명이 없는 `Spec`이 된다. 새 전역 상태는 없다.
- 처리 순서는 `checkParamsOffset`, 조회, 스코프 검사, snapshot(`mutate`와 `NoSnapshot` 제외), 핸들러다.
- `notification_*` 13개는 읽기 메서드도 `NoSnapshot`이다. 읽기 메서드의 `Access`는 `read`다.
- `notification_` 접두사는 이름만으로 `notify_write`를 요구한다. 모르는 이름과 확장 등록에도 같다.
- 필터 메서드는 메모리의 필터만 바꾸므로 `read`이고 지금처럼 snapshot 안에서 실행한다.
- `Required`는 "핸들러가 없으면 거절한다"는 뜻이다.

## 의도한 차이

| 항목 | 전 | 후 |
| --- | --- | --- |
| 모르는 메서드 | snapshot을 열었다. rewind 중에는 `-32050` | 열지 않는다. 항상 `-32601` |
| 내장 이름을 확장이 등록 | 조용히 무시. `RegisterMutationMethod`면 내장 메서드의 snapshot만 빠졌다 | `NewHandler`에서 panic |
| 서버를 만든 뒤의 등록 | 호출 시점에 찾아 제공 | 제공하지 않는다. 저장소의 등록은 모두 `init`이다 |
| 이름이나 핸들러가 빈 등록 | 호출할 때 실패 | 등록할 때 panic |

## 시험

- `dispatch_test.go`는 옛 코드에서도 통과했다. snapshot 면제 대상, 읽기 메서드의 snapshot, 스코프 오류 바이트와 거절 시 snapshot 미사용, offset 검사 순서를 고정한다.
- `spec_test.go`는 새 코드 전용이다.
  - 내장 60개에 요약과 파라미터 설명이 있다.
  - 설명으로 만든 최소 요청은 `-32601`, `-32602`가 아니다.
  - 필수 파라미터를 빼거나 설명한 이름에 틀린 타입을 넣으면 `-32602`다.
  - 중복 등록은 panic이다. 등록한 `Spec`의 스코프와 snapshot이 그대로 적용된다.
- 설명을 일부러 틀리게 한 4건(파라미터 이름 2건, 중첩 필드 이름 1건, 필수 여부 1건)이 모두 실패하는 것을 확인했다.

## 옛 응답과 새 응답 비교

`go test -overlay`로 기준 커밋의 파일과 새 코드에 같은 HTTP 요청을 보냈다.

- 메서드 84개: 내장 60개, `x/stablenet` 확장, 시험 확장, 모르는 이름 5개.
- 파라미터 9가지: `{}`, `[]`, 없음, `[{}]`, `5`, `"x"`, 최소 유효 요청, 큰 offset의 객체와 배열.
- 키 3가지: 없음, 스코프 없는 키, 있는 키.
- 서버 3가지: 알림 서비스 없음, 빈 알림 서비스, snapshot을 거절하는 저장소.

요청 6,804건의 상태 코드, 헤더(`Date`, `Content-Length` 제외), 본문을 비교했다. 필터 ID는 가렸다.
84건이 다르다. 모두 snapshot을 거절하는 서버에서 `notification_`으로 시작하지 않는 모르는 이름 4개를 부른 것이다(`-32050`에서 `-32601`).

## 검증

| 명령 | 결과 |
| --- | --- |
| `gofmt -l pkg x` | 출력 없음 |
| `go vet ./...`, `go build ./...` | 통과 |
| `go test -race -count=1 ./pkg/api/... ./x/stablenet/...` | 통과 |
| `go test -count=1 ./pkg/app -run 'MethodsStay\|Schema\|Notification\|Multichain\|MultiChain\|JSONRPC\|RPC'` | 통과 |
| `GOTOOLCHAIN=go1.26.8 make lint` | 0 issues |
| `make check-ast` | 0 new violations |
| `python3 -B scripts/check_docs.py` | 통과 |

## 남은 점

- `Errors`, `Deprecation`은 필드만 있고 채운 내장 메서드가 없다.
- `getContractABI`, `deleteContractABI`의 `address`는 핸들러가 빠져도 받으므로(0 주소) 선택으로 적었다. 거절할지는 따로 정한다.
- `notification_getSettings`, `notification_list`는 `params` 자체가 없어도 된다. 다른 by-name 메서드는 인자가 모두 선택이어도 객체가 필요하다. `Spec`은 이 차이를 담지 않는다.
- `x/stablenet` 확장은 아직 설명 없이 등록한다.
- `Spec.Scope`의 타입은 `internal` 패키지에 있다. 다른 모듈은 문자열 상수로만 쓸 수 있다.
- 첫 PR에서는 `jsonrpc-methods.txt`를 바꾸지 않았다. 생성은 아래 "메서드 목록 생성"에서 했다.

## 확인하지 않은 것

- 전체 테스트, PostgreSQL, 예제 모듈(`make test-examples`).
- 데이터를 색인한 저장소에서의 옛, 새 비교. 빈 저장소만 썼다.

## 리뷰 뒤에 바꾼 것

- `decodeLog`의 `address`, `topics`와 `getContractABI`의 `address`를 필수로 적었다. 빠지면 항상 실패하기 때문이다. `Required`의 뜻도 "없으면 요청이 실패한다"로 고쳤다. `decodeLog`의 `data`와 `deleteContractABI`의 `address`는 빠졌을 때의 동작을 설명에 적었다. 응답은 바꾸지 않았다.
- `RegisterSpec`이 모르는 `Access`, `ParamStructure`, `Scope`와, `notification_` 이름에 적은 다른 스코프를 거절한다(panic). 전에는 조용히 다른 뜻으로 처리했다.
- `TestBuiltinDispatchTable`: 60개 메서드의 핸들러, 스코프, snapshot 여부를 표로 고정한다. 기댓값은 이전 switch 소스에서 뽑았다.
- P6-3에서 정할 것: 인자가 모두 선택인 by-name 메서드도 `params` 객체가 필요한 점, 배열 원소의 타입, 다른 필드 값에 따라 필수가 되는 필드를 설명에 담는 방법.

## 메서드 목록 생성

브랜치 `test/jsonrpc-method-list`, 기준 `99ae3f94`.

### 바꾼 것

- `Server.MethodNames()`가 그 서버의 레지스트리 이름을 정렬해 돌려준다. 새 전역 상태는 없다.
- `TestMethodsStayServed`가 `jsonrpc-methods.txt`를 이 이름과 비교한다. `-update`를 주면 파일을 다시 쓴다.
  - 제공하는데 목록에 없는 이름과, 목록에 있는데 제공하지 않는 이름을 따로 알려 준다.
  - 중복 줄과 순서가 틀린 줄도 실패한다. 순서는 대소문자를 무시한 이름순이다. 기존 파일의 순서를 유지하려고 골랐다.
- 목록의 이름을 HTTP로 `{}`, `[]`와 함께 호출해 `-32601`이 아닌지 확인한다. `notify_write` 키를 보낸다. 키가 없으면 `notification_`으로 시작하는 이름은 없는 메서드여도 `-32001`을 받기 때문이다.

### 목록의 변화

- `notification_checkExpressions`를 더했다. 서버는 이미 제공했지만 손으로 적던 목록에 빠져 있었다. 옛 시험은 목록의 이름이 제공되는지만 확인했다.
- 파일 끝에 빈 줄과 함께 덧붙어 있던 `getExecutionCalls`를 제자리로 옮기고 빈 줄을 지웠다.
- 그 밖에 다른 이름은 없었다.

### 검증

| 명령 | 결과 |
| --- | --- |
| 옛 파일로 `go test -count=1 ./pkg/app -run TestMethodsStayServed` | 실패. `served but not listed`: `notification_checkExpressions`, 순서 불일치 |
| `go test -count=1 ./pkg/app -run TestMethodsStayServed -update` | 통과, 파일 갱신 |
| `gofmt -l pkg` | 출력 없음 |
| `go vet ./...`, `go build ./...` | 통과 |
| `go test -race -count=1 ./pkg/api/jsonrpc` | 통과 |
| `go test -count=1 ./pkg/app -run 'Methods\|Schema\|Frontend\|JSONRPC'` | 통과 |
| `GOTOOLCHAIN=go1.26.8 make lint` | 0 issues |
| `make check-ast` | 0 new violations |
| `python3 -B scripts/check_docs.py` | 통과 |

`go test -overlay`로 넣은 변이 4건은 모두 실패했다: 표에서 `getBlockCount` 제거, 표에 메서드 추가, 목록의 중복 줄, 순서가 바뀐 목록.

전체 테스트와 PostgreSQL은 실행하지 않았다.
