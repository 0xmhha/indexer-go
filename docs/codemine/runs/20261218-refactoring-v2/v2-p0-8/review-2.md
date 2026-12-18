# V2-P0-8 2차 검토

검토자는 구현자와 1차 검토자와 다른 서브에이전트다. 구현 보고(`progress.md`의 "review fixes")를 믿지 않고 코드를 직접 읽고 시험을 돌렸다.
대상은 `origin/main`(`d844dd7`) 위로 rebase한 브랜치 `fix/api-offset-cap`의 수정 커밋 네 개다(`89fa948`, `2556681`, `0f37f3c`, `ecb3758`). 줄 번호는 `ecb3758` 기준이다.
기준은 1차 검토(`review.md`)의 B1, M1, m3, m4와 결정 D16 = A다.

## 1. 결론

머지할 수 있다. 1차 검토의 B1과 M1은 고쳐졌고, 새로 찾은 결함은 없다.

- B1: JSON-RPC 검사가 이제 `encoding/json`이 `offset` 필드에 묶는 키를 모두 잡는다. 전체 유니코드 범위를 대입해 확인했고, 어긋난 경우는 0건이다.
- M1: `api.Config.MaxOffset`의 0은 기본값 10000이 되었다. 배선 일곱 곳 중 내가 직접 지운 여섯 곳과 기본값 해석 한 곳 모두 시험이 실패했다.
- m3, m4도 고쳐졌다. 정해진 게이트는 모두 통과했다.

남은 것은 정보성 지적 세 가지다(4장). 머지를 막지 않는다.

---

## 2. B1: JSON-RPC 키 대소문자

### 기준이 되는 `encoding/json` 동작

빌드에 쓰는 툴체인은 `go1.26.12`(로컬, `GOTOOLCHAIN=auto`)이고 lint는 `go1.26.8`이다. 두 툴체인의 `encoding/json/fold.go`, `decode.go`, `encode.go`와 `unicode/tables.go`는 같다(`diff` 결과 차이 없음). `GOEXPERIMENT`는 비어 있으므로 v1 구현(`//go:build !goexperiment.jsonv2`)이 쓰인다.

- `decode.go:699-701`은 먼저 `byExactName`에서 찾고, 없으면 `byFoldedName[foldName(key)]`에서 찾는다. 키는 이스케이프를 푼 뒤의 문자열이다.
- `fold.go`의 `appendFoldedName`은 ASCII 소문자를 대문자로 바꾸고, 그 밖의 룬은 `foldRune`으로 바꾼다. `foldRune`은 `unicode.SimpleFold` 궤도에서 가장 작은 룬을 고른다.
- 그러니 두 키가 같은 필드에 묶이는 조건은 "룬마다 같은 SimpleFold 궤도에 있다"는 것이다. `strings.EqualFold`도 같은 궤도를 쓴다.

`offset`의 글자별 궤도를 전수로 구했다. 0부터 U+10FFFF까지(서로게이트 제외) 모든 룬을 각 자리에 넣어 `json.Unmarshal`이 `json:"offset"` 필드에 값을 넣는지 보았다.

| 자리 | 글자 | `encoding/json`이 받아들이는 룬 |
| --- | --- | --- |
| 0 | o | U+004F, U+006F |
| 1 | f | U+0046, U+0066 |
| 2 | f | U+0046, U+0066 |
| 3 | s | U+0053, U+0073, U+017F |
| 4 | e | U+0045, U+0065 |
| 5 | t | U+0054, U+0074 |

켈빈 기호 K(U+212A)는 k로 접히지만 `offset`에는 k가 없어 해당하지 않는다. ASCII가 아닌 대체는 `ſ`(U+017F) 하나뿐이다.

### 판정

- `pkg/api/jsonrpc/offset_limit.go:58`의 `strings.EqualFold(k, offsetParam)`는 위 집합과 정확히 일치한다. 전수 대입에서 `json 일치 ≠ EqualFold`인 경우가 0건이었다.
- 빠른 경로 `mayNameOffset`(`:96-115`)도 안전하다. 키가 `offset`으로 묶이려면 원문 바이트에 세 형태 중 하나가 있어야 한다.
  - ASCII 여섯 글자. `|0x20` 비교가 대소문자를 모두 잡는다.
  - `ſ`의 UTF-8 바이트 `0xC5 0xBF`. `:97`이 잡는다.
  - `\u` 이스케이프. 백슬래시 하나만 있어도 디코드한다(`:97`).

  전수 대입에서 `json 일치인데 빠른 경로가 건너뜀`도 0건이었다.
- 중복 키: 검사는 `map[string]interface{}`로 디코드한 뒤 모든 키를 본다(`:57`). 철자가 다른 키는 맵에 따로 남고, 같은 철자는 마지막 값이 남는다. 구조체가 마지막으로 받는 값은 항상 "그 철자의 마지막 값"이므로 맵에 남아 검사된다. probe로 확인했다(3장).
- 중첩: 검사는 객체와 배열을 재귀로 본다(`:54-75`). 중첩 구조체로 `Offset`을 받는 JSON-RPC 메서드는 없다. `Offset` 필드는 모두 params 최상위 구조체에 있다(`methods_historical.go:24,162,287`, `methods_setcode.go:90,146`, `methods_address.go:57,157,246,293,382,429`, `methods_notification.go:29,279`, `x/stablenet/systemcontracts/api/jsonrpc.go:198,308,364`). `,string` 태그를 단 필드도 없다.
- 확장 메서드도 같은 검사를 거친다. `HandleMethod`(`methods.go:102`)가 분기 전에 검사한다.

변이 시험도 돌렸다. `EqualFold`를 정확 비교로 바꾸면 다섯 하위 시험이, `0xC5 0xBF` 검사를 빼면 `long_s_raw`가, 빠른 경로의 `|0x20`을 빼면 `upper_case`, `title_case`가 실패했다. 구현 시험이 세 갈래를 모두 지킨다.

---

## 3. M1: 배선과 fail-open

### 0과 음수의 의미

- `pkg/api/config.go:242-251`의 `maxOffset()`는 0을 `DefaultMaxOffset`(10000)으로, 음수를 0(끔)으로, 양수를 그대로 돌려준다.
- 사용자 설정은 `internal/config/config.go:1775-1777`이 0 이하를 거부한다. `Validate()`는 `pkg/app/start.go:51`에서 부른다. 설정 파일이나 환경 변수로는 상한을 끌 수 없다.

### 생산 경로에서 0이 들어갈 수 있는가

들어갈 수 없다. 생산 코드에서 이 값을 만드는 곳을 모두 찾았다.

- `graphql.Limits`를 만드는 곳은 `pkg/api/server.go:161`의 `graphqlLimits()` 하나다. multichain은 `chains.go:111`에서 이 값을 `cr.limits`로 받는다.
- `SetMaxOffset` 호출은 네 곳이다. `server.go:361,374`는 `s.config.maxOffset()`, `chains.go:235,246`은 `cr.limits.MaxOffset`을 넘긴다. 둘 다 `maxOffset()`에서 온다.
- 0은 `api.Config.MaxOffset`이 음수일 때만 나온다. 이 값을 만드는 생산 코드는 `pkg/app/app.go:936` 하나이고, 설정 검증을 거친 양수를 넣는다.
- `server.go:356`의 `graphql.NewHandler`는 `Limits`가 0이지만 REST의 실행기로만 쓰인다. `Execute`는 원래 요청 한도를 적용하지 않고, REST가 `rest.go:468`에서 따로 검사한다.

### 배선 변이 시험

과제가 지정한 세 줄과 나머지 네 곳을 한 줄씩 바꾸고 지정 시험을 돌렸다. 매번 `git checkout --`으로 되돌렸다.

| 변이 | 실패한 시험 |
| --- | --- |
| `app.go:954` 삭제 | `TestAPIMaxOffsetIsWiredFromConfig` |
| `chains.go:246` 삭제 | `TestServerRefusesOffsetOverMaxOffset/chain_route_rpc` 외 |
| `server.go:361` 삭제 | `TestServerRefusesOffsetOverMaxOffset/single_chain_rest` 외 |
| `server.go:374` 삭제 | `.../single_chain_rpc` 외 |
| `chains.go:235` 삭제 | `.../chain_route_rest` 외 |
| `server.go:161`에서 `MaxOffset` 제거 | `.../chain_route_graphql`, `zero_*` 여러 개 |
| `config.go:245`의 0을 끔으로 | `TestServerOffsetCapFailsClosed/zero_*` 여섯 개 |

구현 보고의 변이 표와 결과가 같다.

---

## 4. m3, m4와 남은 지적

### 고쳐진 것

- **m3.** 오버플로 값은 이제 클라이언트가 보낸 글자 그대로 나온다. JSON-RPC `99999999999999999999`, `1e400`, `10001.0`, `1.0001e4`가 모두 원문으로 `data.offset`에 실렸다. GraphQL도 int64를 넘는 리터럴과 int32를 넘는 변수를 원문으로 낸다(`pkg/api/graphql/offset_limit.go:159,181,185`).
- **m4.** REST 문구가 경로마다 다르다. `blocks`는 `numberFrom and numberTo`, `transactions`는 `blockNumberFrom and blockNumberTo`, `addresses/<address>/transactions`는 `after`를 권한다. `deepPageAdvice`(`rest.go:428`)를 offset을 받는 모든 경로에 돌려 확인했다.

### 정보성 지적(머지를 막지 않는다)

- **i1 과대 차단 몇 가지.** JSON-RPC 검사는 보수적이다. 메서드가 읽지 않는 `{"pagination":{"offset":10001}}`, 위치 params `[{"offset":10001}]`, 앞쪽의 큰 값이 뒤쪽의 작은 값으로 덮이는 `{"OFFSET":10001,"offset":1}`도 거절한다. 모두 정상 클라이언트가 보낼 모양이 아니어서 문제로 보지 않는다.
- **i2 GraphQL 문자열 변수의 보고값.** 변수 `"1e5"`는 `offset 100000`으로 보고된다. 실행기도 이 문자열을 100000으로 읽으므로 틀린 값은 아니다. int32 안에 드는 문자열은 원문이 아니라 해석한 값이 나온다는 점만 적는다.
- **i3 `jsonv2` 실험.** 이 판정은 v1 `encoding/json` 기준이다. `GOEXPERIMENT=jsonv2`로 빌드하면 v1 API가 v2 위에서 돌고 이름 맞추는 규칙이 다를 수 있다. 그 경우는 확인 안 됨이다. 실험을 켜게 되면 전수 대입 probe를 다시 돌려야 한다.

1차 검토의 m1(큰 params를 한 번 더 디코드하는 비용)은 그대로다. 빠른 경로가 대소문자를 무시하게 되어 디코드하는 요청이 조금 늘었을 수 있다. 다시 측정하지는 않았다.

---

## 5. 회귀: 1차 검토의 우회 시도

### GraphQL

1차 검토의 시도를 다시 돌렸다. 구현 시험에 없는 아홉 가지를 probe로 보냈고, 모두 `OFFSET_TOO_LARGE`로 막혔다.
객체 기본값, 이름이 다른 변수 `$skip`, 실수 변수, 문자열 `"1e5"`, 객체 변수 안의 문자열, `@include`, 인라인 fragment, 연산 두 개, 알림 필터다.
문자열 리터럴과 실수 리터럴은 전처럼 검증 단계가 거절했다.

새로 대소문자 경로도 보았다. 객체 변수에 `"OFFSET"`, `"Offset"`, `"offſet"` 키를 넣으면 graphql-go가 `Unknown field`로 거절하고 리졸버는 돌지 않는다. 리터럴 `OFFSET:`도 검증 단계가 거절한다(구현 시험 `TestHandlerOffsetNameIsCaseSensitive`).

### REST

- `OFFSET=10001`, `Offset=10001`: 읽지 않는다. 실행된 문서의 변수에 offset이 없다.
- `offset=%2B10001`, `offset=010001`, `off%73et=10001`: 10001로 읽혀 400.
- `offset=10000&offset=10001`: 검사와 실행이 같은 `q.Get`(첫 값)을 쓴다. 10000으로 실행된다.
- `1e5`, `0x2711`, int64를 넘는 수, 앞 공백: `want 0 or more`로 400.

---

## 6. 위생

- 새 커밋 네 개의 제목은 Conventional Commits 형식이다.
- diff와 커밋 메시지에 티켓 번호, 로컬 절대 경로, 사내 도메인이 없다. 패턴 검색에 걸린 것은 주석의 `UTF-8` 하나였고 오탐이다.
- 생산 코드는 바꾸지 않았다. probe 파일 세 개는 지웠다.
