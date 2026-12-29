# P7-7 진행 기록: `pkg/ai` 격리와 예산

[plan.md](plan.md) §5.3과 [checklist.md](checklist.md)의 P7-7을 구현했다.
감지기, facade, MCP, 저장, 설정 코드는 넣지 않았다. 새 의존성도 없다.

## 바뀐 것

- `pkg/ai`를 새로 만들었다.
  - `Untrusted`, `NewUntrusted`: 체인에서 온 자유 텍스트를 담는다.
  - `Marshal`, `Ranked`: 바이트 예산 안에서 항목 목록을 직렬화한다.
  - `CheckAnswerType`: 테스트가 응답 타입을 훑는 리플렉션 검사다.
- `pkg/chains/coupling_test.go`의 중립 패키지 목록에 `ai`를 더했다.
- `CLAUDE.md` 구조 목록에 한 줄을 더했다.

## 설계 결정과 이유

### 문자 처리

- 남길 것을 정하는 방식을 골랐다. `unicode.IsGraphic`인 문자만 남긴다.
  그래서 Cc, Cf(태그 문자 포함), 사설 영역, 미할당 코드 포인트가 함께 빠진다.
- Cf가 아닌 보이지 않는 문자도 뺀다. 변형 선택자와 `Other_Default_Ignorable_Code_Point`다.
  눈에 안 보이는 데이터를 실어 나를 수 있기 때문이다.
- 탭, 줄바꿈, 줄·문단 구분자는 공백 하나로 바꾼다. 지우면 단어가 붙는다.
  남기면 §9.3의 "제어문자가 없다"를 지킬 수 없다.
- UTF-8이 아닌 바이트 묶음은 `U+FFFD` 하나로 바꾼다.
- 단점: 소스 코드의 줄 구조가 사라진다. ZWJ, ZWNJ를 쓰는 문자와 이모지는 모양이 달라진다.
- 할당 여부는 빌드한 Go 툴체인의 유니코드 버전을 따른다.

### 길이

- 1 KiB는 정리한 뒤의 UTF-8 바이트로 센다. JSON 이스케이프한 길이가 아니다.
- 코드 포인트 경계에서 자르고 `truncated`로 알린다. 문자 제거는 `truncated`가 아니다.
- 상한에 닿으면 남은 입력은 읽지 않는다.

### JSON 읽기

- `UnmarshalJSON`은 항상 거부한다. 지금 읽을 곳이 없다.
  메서드가 없으면 객체를 조용히 빈 값으로 받아들이므로 거부를 명시했다.

### 예산

- `Marshal`의 예산은 4,096에서 16,384로 맞춘다. 범위 밖 값은 가까운 상한을 쓴다.
- 혼자서도 안 들어가는 항목을 먼저 버린다. 우선순위가 높아도 다른 항목을 밀어내지 않는다.
- 그 다음은 낮은 우선순위부터, 같으면 뒤의 것부터 버린다. 버린 뒤 더 작은 항목을 다시 넣지 않는다.
- 남은 항목은 입력 순서를 지킨다.
- 응답 형태는 `items`, `truncated`, `dropped_items` 세 필드다. 고정 머리 필드는 쓰는 곳이 생길 때 정한다.
- 응답 전체 64 KiB 상한은 여기 두지 않는다. P7-10의 전송 계층이 강제해야 한다.
  checklist의 P7-10 쿼터 항목이 이미 다룬다.
- JSON 이스케이프는 항목의 바이트를 최대 6배로 늘린다(`<`는 `\u003c`가 된다).
  그래서 항목 하나가 자기 자신만 탈락할 수 있다. 다른 항목은 밀어내지 않는다.

### 출력

- `Untrusted`는 `fmt.Formatter`를 구현한다. 모든 verb에 `untrusted(N bytes)`만 쓴다.
- 값은 포인터 뒤에 둔다. `fmt`는 다른 struct의 비공개 필드와 `%p`에서는 `Format`을 부르지 않는다.
  그때는 주소만 찍힌다. 그래서 `==`는 같은 글자라도 다르다고 답한다.
- JSON 로그 인코더는 `MarshalJSON`을 부른다. 감싼 형태의 원문이 로그에 남는다.

### 타입 검사

- 신뢰 문자열 타입은 호출자가 테스트에서 나열한다. 이름 있는 string 타입만 받는다.
- 자체 직렬화 타입의 허용 목록은 `Untrusted`, `common.Hash`, `common.Address`, `big.Int`, `time.Time`이다.
- 문자열을 키로 쓰는 맵은 키 타입이 신뢰 타입이어도 보고한다.
- `[]byte`는 base64 문자열이 되므로 보고한다.
- `Untrusted`를 익명으로 embed하면 `MarshalJSON`이 승격되어 형제 필드가 JSON에서 사라진다.
  타입 검사가 바깥 타입을 보고한다.

## 테스트 도구

계획 §9.4는 `goleak.VerifyTestMain`을 쓰라고 한다. 이 패키지는 고루틴을 시작하지 않아 쓰지 않았다.

## RED

단순 버전(원문 그대로 저장, 전부 직렬화, 아무것도 보고하지 않음)에서 `go test ./pkg/ai/`를 돌렸다.

```
--- FAIL: TestNewUntrustedCleans/C0_and_DEL
--- FAIL: TestNewUntrustedCleans/2_KiB
--- FAIL: TestMarshalKeepsToTheBudget/one_byte_over
    "4097" is not less than or equal to "4096"
--- FAIL: TestMarshalManyItems
--- FAIL: TestCheckAnswerType/plain_strings,_each_field
--- FAIL: TestUntrustedIsNotDecoded
--- FAIL: FuzzNewUntrusted/seed#2
FAIL	github.com/0xmhha/indexer-go/pkg/ai
```

의존성 테스트는 단순 버전에서도 통과했다. 그래서 `pkg/rpcpool` import를 잠시 넣어 실패를 확인했다.

```
deps_test.go:33: pkg/ai links github.com/0xmhha/indexer-go/pkg/rpcpool
```

## GREEN

```
ok  	github.com/0xmhha/indexer-go/pkg/ai
fuzz: elapsed: 31s, execs: 289097, new interesting: 90 (total: 96)
PASS
```

처음 GREEN 실행에서 예산 케이스 두 개가 실패했다. 테스트의 기대가 틀렸다.
무언가를 버리면 `true`가 `false`보다 1바이트 짧아 두 항목이 딱 맞게 들어간다.
기대를 고치고 이 경계를 확인하는 케이스를 더했다.

## 리뷰로 바뀐 것

- Zs 공백은 모두 보통 공백 하나로 바꾼다. 빈 모양의 글자 5개를 목록으로 지운다.
- `doc.go`는 보이지 않는 문자를 모두 지운다고 말하지 않는다. 잃는 글자를 적는다.
- `Format`을 더하고 값을 포인터 뒤로 옮겼다.
- 아무도 강제하지 않는 `MaxAnswerBytes`와 `TestAnswerLimit`을 지웠다.
- 테스트를 더했다. 아래 변형 6개를 overlay로 넣어 각각 실패를 확인했다.
  정확히 꽉 차는 항목, 버린 개수, 안정 정렬, 직접 직렬화하는 바이트와 맵 키, embed한 포인터다.

리뷰 뒤의 RED는 다음과 같다. 수정 전 코드에서 새 테스트를 돌렸다.

```
--- FAIL: TestNewUntrustedCleans/every_space_becomes_an_ordinary_one
--- FAIL: TestNewUntrustedCleans/blank_characters_that_are_letters_symbols_or_marks
--- FAIL: TestNewUntrustedOverAllCodePoints
--- FAIL: TestUntrustedPrintsNoText
```

## 확인하지 않은 것

- 실제 응답 타입은 아직 없다. P7-8, P7-11이 `CheckAnswerType`을 붙여야 한다.
- 64 KiB 전체 상한은 전송 계층이 없어 구현하지 않았다.
- LLM이 감싼 텍스트의 지시를 따르는지는 검사 대상이 아니다.
- 큰 입력의 성능은 측정하지 않았다.
