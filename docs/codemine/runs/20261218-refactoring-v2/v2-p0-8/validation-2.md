# V2-P0-8 2차 검증

검증자는 구현자와 다른 서브에이전트다. 대상은 `ecb3758`(기준 `origin/main` `d844dd7`)이다.
Go와 git 명령은 샌드박스에서 캐시 lock을 쓸 수 없어 샌드박스 밖에서 실행했다. 로컬 Go는 `go1.26.12`, lint는 `go1.26.8`이다.
네트워크는 쓰지 않았다. 시험은 `httptest`와 직접 호출만 썼다.

## 1. 결론

검증을 통과했다. 게이트는 모두 통과했고, probe에서 상한을 넘는 offset이 저장소나 문서 실행에 닿은 경우는 0건이다.
배선 변이 일곱 개와 검사 변이 세 개를 시험이 모두 잡았다.

---

## 2. 게이트

| 명령 | 결과 |
| --- | --- |
| `go build ./...` | 통과 |
| `go vet ./...` | 통과 |
| `GOTOOLCHAIN=go1.26.8 make lint` | 통과, `0 issues.`(첫 시도에서 통과) |
| `go test -count=1 ./pkg/api/... ./internal/api/... ./internal/config/... ./x/... ./internal/features/...` | 통과(exit 0, `FAIL` 없음) |
| `go test -count=1 ./pkg/app -run 'TestSchemaSnapshot\|TestMethodsStayServed\|TestFrontendDocuments\|Offset\|REST\|Rest\|Multi'` | 통과, 111초 |

표의 `\|`는 표 안에서 `|`를 쓰려고 이스케이프한 것이다. 실제 명령은 `|`다.
게이트는 probe 파일을 지운 뒤의 깨끗한 작업 트리에서 돌렸다.

---

## 3. probe 시험

임시 시험 파일을 세 패키지(`pkg/api/jsonrpc`, `pkg/api/graphql`, `internal/api/rest`)에 만들어 돌리고 지웠다.

### 전수 대입(`encoding/json`과 검사의 일치)

U+0000부터 U+10FFFF까지(서로게이트 제외) 모든 룬을 `offset`의 각 자리에 넣었다. 약 670만 개 키다.
키마다 세 가지를 비교했다. `json.Unmarshal`이 `json:"offset"` 필드에 값을 넣는지, `strings.EqualFold`, 빠른 경로 `mayNameOffset`이다.

- 불일치 0건. `go1.26.12`와 `go1.26.8` 둘 다 같다.
- `encoding/json`이 받는 룬은 ASCII 대소문자와 s 자리의 U+017F뿐이다(`review-2.md` 2장 표).

### JSON-RPC `getBalanceHistory`(상한 10000, 저장소가 받은 `Page.Offset` 기록)

| 변형 | 결과 | 저장소가 받은 offset |
| --- | --- | --- |
| `offset`, `OFFSET`, `Offset`, `oFfSeT` | 거절 | 없음 |
| `offſet`(원문), `OFFſET`(원문) | 거절 | 없음 |
| `off\u017fet`, `off\u017Fet` | 거절 | 없음 |
| 여섯 글자를 모두 `\u` 이스케이프(소문자, 대문자) | 거절 | 없음 |
| 공백과 탭이 섞인 `"OfFsEt"\t:\n10001` | 거절 | 없음 |
| `{"offset":1,"OFFSET":10001}` | 거절 | 없음 |
| `{"OFFSET":10001,"offset":1}` | 거절(과대 차단) | 없음 |
| `{"offset":1,"offset":10001}` | 거절 | 없음 |
| `{"offset":10001,"offset":1}` | 통과 | `[1]` |
| `{"OFFSET":1,"offset":2,"Offset":10001}` | 거절 | 없음 |
| `10001.0`, `1.0001e4`, `1e400` | 거절, `data.offset`은 원문 | 없음 |
| `OFFSET: 99999999999999999999` | 거절, `data.offset`은 원문 | 없음 |
| `1e4`, `"10001"` | 메서드 디코드가 `-32602` | 없음 |
| `-1` | 통과 | `[0]` |
| `{"pagination":{"offset":10001}}` | 거절(과대 차단) | 없음 |
| `[{"offset":10001}]` | 거절(과대 차단) | 없음 |
| `" offset"`, `"offset\u0000"`, `"off\/set"` | 통과(다른 키) | `[0]` |
| `OFFSET: 10000`(상한과 같음) | 통과 | `[10000]` |

10000을 넘는 값이 저장소에 간 경우는 없다.

### GraphQL(상한 10000)

- 1차 검토의 우회 아홉 가지(객체 기본값, `$skip`, 실수 변수, `"1e5"`, 객체 변수 안 문자열, `@include`, 인라인 fragment, 연산 두 개, 알림 필터): 모두 `OFFSET_TOO_LARGE`, `data` 없음.
- 문자열 리터럴 `"10001"`, 실수 리터럴 `10001.0`: 검증 단계가 `invalid value`로 거절.
- 객체 변수 키 `OFFSET`, `Offset`, `offſet`: graphql-go가 `Unknown field`로 거절. 별도 최소 스키마에서도 리졸버가 한 번도 돌지 않았다.

### REST(상한 10000, `/v1/blocks`와 `/v1/addresses/<address>/transactions`)

| 쿼리 | 결과 |
| --- | --- |
| `offset=10001`, `offset=%2B10001`, `offset=010001`, `off%73et=10001` | 400, 문서 실행 안 함 |
| `offset=10001&offset=1` | 400 |
| `offset=10000&offset=10001` | 200, 실행된 offset은 10000 |
| `OFFSET=10001`, `Offset=10001` | 200, 실행 변수에 offset 없음 |
| `offset=1e5`, `offset=0x2711`, `offset=99999999999999999999`, `offset=%2010001` | 400 `want 0 or more` |

경로별 안내 문구: `blocks`는 `numberFrom and numberTo`, `transactions`는 `blockNumberFrom and blockNumberTo`, `address/transactions`는 `after`.

---

## 4. 변이 시험

한 번에 하나씩 바꾸고, 지정 시험을 돌리고, `git checkout --`으로 되돌렸다.
`pkg/api`는 `TestServerRefusesOffsetOverMaxOffset|TestServerOffsetCapFailsClosed`, `pkg/app`은 `TestAPIMaxOffsetIsWiredFromConfig`, `pkg/api/jsonrpc`는 `TestJSONRPCOffset`를 돌렸다.

| 변이 | 결과 |
| --- | --- |
| `pkg/app/app.go:954` 삭제 | **잡힘** |
| `pkg/api/chains.go:246` 삭제 | **잡힘**(`chain_route_rpc`) |
| `pkg/api/server.go:361` 삭제 | **잡힘**(`single_chain_rest`) |
| `pkg/api/server.go:374` 삭제 | **잡힘**(`single_chain_rpc`) |
| `pkg/api/chains.go:235` 삭제 | **잡힘**(`chain_route_rest`) |
| `pkg/api/server.go:161`의 `MaxOffset` 제거 | **잡힘**(graphql, `zero_*`) |
| `pkg/api/config.go:245` 0을 끔으로 | **잡힘**(`zero_*` 여섯 개) |
| `offset_limit.go:58` `EqualFold`를 정확 비교로 | **잡힘**(다섯 하위 시험) |
| `offset_limit.go:97` `0xC5 0xBF` 검사 제거 | **잡힘**(`long_s_raw`) |
| `offset_limit.go:105` `\|0x20` 제거 | **잡힘**(`upper_case`, `title_case`) |

첫 `EqualFold` 변이는 `strings` import가 남지 않아 빌드가 실패했다. `k == offsetParam && strings.EqualFold(...)`로 바꿔 다시 돌린 결과를 표에 적었다.

---

## 5. 정리

- probe 파일 세 개와 변이는 모두 되돌렸다. 변이 스크립트는 저장소 밖 임시 디렉터리에 두었다.
- 이 커밋은 `review-2.md`와 `validation-2.md` 두 파일만 더한다. 생산 코드는 바꾸지 않았다.
