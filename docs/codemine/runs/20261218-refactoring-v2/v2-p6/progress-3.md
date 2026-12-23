# P6-3 진행 기록: OpenRPC 1.3.2 문서

브랜치 `feat/openrpc-document`, 기준 `0fed5b59`.
계획은 [plan.md](plan.md) 6.3절, 항목은 [checklist.md](checklist.md)의 P6-3이다.

## 설계

- `openrpc.go`가 레지스트리의 `Spec`에서 문서를 만든다. 메서드는 이름순이다. `NewHandler`가 한 번 만들고 바꾸지 않는다.
- `rpc.discover`는 내장 메서드다. snapshot을 쓰지 않는다. 내장 메서드는 61개가 됐다.
- `GET /openrpc.json`, `GET /chains/{id}/openrpc.json`은 `/rpc`와 같은 조건에서 mount한다. 같은 middleware를 지나므로 인증과 속도 제한이 같다. `ETag`, `Cache-Control: no-cache`, 304를 지원한다. `http.ServeContent`를 썼다. REST의 캐시 코드는 비공개라 다시 쓰지 않았다.
- `info.version`은 `1.0.0` 상수다.
- 확장 필드는 `x-access`, `x-scope`, `x-undocumented`다. `Summary`, `ParamStructure`, `Params`가 모두 빈 등록이 `x-undocumented`다.
- `ParamsNone`은 `paramStructure`를 적지 않고 `params`를 빈 목록으로 둔다. OpenRPC의 `paramStructure`에는 `none`이 없다.
- `rpc.`로 시작하는 이름은 `RegisterSpec`, `RegisterMethod`, `RegisterMutationMethod`에서 panic이다.
- 중단 예정(`Deprecation`) 메서드는 `deprecated: true`와 `description` 문장으로 싣는다.

## 계획과 다른 점

| 계획 | 한 것 | 이유 |
| --- | --- | --- |
| 타입에서 JSON Schema를 뽑는 반사 코드 | 하지 않았다. 결과는 모두 `{"name":"result","schema":{}}`이고 설명이 모양을 아직 적지 않았다고 말한다 | 결과가 타입 없는 map이다. 타입 있는 메서드가 생길 때 한다 |
| `/v{N}/openrpc.json`, `rpc_modules` | 하지 않았다 | 버전 URL 형식이 아직 정해지지 않았다 |
| `atomic.Pointer` | 핸들러의 불변 필드 | 만든 뒤 바꾸지 않는다 |
| 체인마다 켜진 기능이 다른 문서 | 체인마다 같은 문서 | 메서드 집합이 기능 설정에 따라 달라지지 않는다 |
| v2 스냅샷 호환 검사 | 하지 않았다 | v2가 아직 없다 |

`ParamDescriptor`에는 지시받은 `Items` 말고 `Pattern`, `MinItems`, `Nullable`을 더했다.

- `Pattern`: 문자열 형식은 핸들러마다 다르다. 타입만으로는 정할 수 없다.
- `MinItems`: `notification_createSetting`은 빈 `eventTypes`를 `-32602`로 거절한다.
- `Nullable`: `topics`의 원소는 `null`을 받는다.

## 설명과 핸들러를 맞추며 정한 것

- 주소와 해시의 `pattern`은 핸들러가 엄격한 곳에만 둔다. 실행 상태, 실행 호출, ABI, 알림 필터가 그렇다. 나머지는 다른 문자열도 받으므로 `pattern`이 없다.
- 필수 문자열, 주소, 해시에는 `minLength: 1`을 둔다.
- 호출 시험에서 고친 것은 `eventTypes`의 최소 길이 하나다. 기존 파라미터 이름과 필수 여부는 바꾸지 않았다.

## 예외

- `by-name` 메서드에 `params`를 아예 빼면 `-32602`다. `notification_getSettings`, `notification_list`만 받는다. 문서가 말하는 최소 요청은 빈 객체이고 [API.md](../../../../API.md)에 적었다.
- 중첩 필수 필드 가운데 `decodeLog`, `getContractABI`의 주소와 topics가 없으면 `-32602`가 아니라 `-32603`이다. 기존 동작이며 `spec_test.go`가 이미 예외로 둔다. 최상위 필수 파라미터에는 예외가 없다.

## RED

구현 전 실패다.

```
--- FAIL: TestRed
    Expected nil, but got: &jsonrpc.Error{Code:-32601, Message:"method 'rpc.discover' not found"}
--- FAIL: TestOpenRPCDocumentIsServed
    expected: 200  actual: 404  (404 page not found)
--- FAIL: TestOpenRPCDocumentOfEachChain
    expected: 200  actual: 404
--- FAIL: TestOpenRPCDocumentNeedsTheKeyRPCNeeds
    expected: 200  actual: 404
```

## 바뀐 고정 파일

- `pkg/app/testdata/api/jsonrpc-methods.txt`: `rpc.discover` 한 줄.
- `pkg/api/testdata/route-table.txt`: `openrpc.json` 경로 14줄 추가. 삭제와 변경은 없다.
- `spec_test.go`: 내장 수 61과 dispatch 표의 `rpc.discover` 행.

## 검증

| 명령 | 결과 |
| --- | --- |
| `gofmt -l pkg x internal` | 출력 없음 |
| `go build ./...`, `go vet ./...` | 통과 |
| `go test -race -count=1 ./pkg/api/...` | 통과 |
| `go test -count=1 ./pkg/app -run 'MethodsStay\|Discover\|Schema\|Notification\|Multichain\|MultiChain\|JSONRPC\|RPC'` | 통과 |
| `GOTOOLCHAIN=go1.26.8 make lint` | 0 issues |
| `make check-ast` | 0 new violations |
| `python3 -B scripts/check_docs.py`, `git diff --check` | 통과 |

## 확인하지 않은 것

- 공식 OpenRPC 메타 스키마로는 검증하지 않았다. 직접 쓴 구조 검사기만 통과했다(D27).
- 외부 OpenRPC 도구로 문서를 읽어 보지 않았다.
- `pkg/app` 전체, `-race` 전체, PostgreSQL 시험은 돌리지 않았다. 저장소 코드는 바꾸지 않았다.
- 새 동시성 코드가 없어 200회 반복 시험은 하지 않았다.

## 검토 반영 (review-3.md)

### 고친 것

- 발견 1: `RegisterSpec`이 `checkDescription`(`spec_check.go`)으로 설명을 검사하고 panic한다. 필수 인자 순서는 모든 `paramStructure`에 적용한다. 명세 해석은 검토자의 것을 따랐고 원문은 대조하지 않았다. 빈 `Type`도 거절한다. `Pattern`은 Go 컴파일에 더해 Go에만 있는 문법을 거절한다. 이름과 핸들러만 있는 등록은 그대로 된다.
- 발견 2: 검사기가 `by-name`의 순서, `required`의 중복, 정수가 아닌 길이를 거절한다.
- 발견 3: filter id에 `MayBeEmpty`를 두어 `minLength`를 뺐다.
- 발견 4: 스키마에 `null`을 더하지 않고 `docs/API.md`에 한 번 적었다. 예외가 있어 생성기의 단일 규칙으로는 정확하지 않다. 예외는 시험(`TestNullIsAnAbsentOptionalParam`)이 고정한다.
- 발견 5: 부호 없는 정수의 `minimum` 0, `limit` 1..256, 토픽 자리 4개와 값 1,000개, 주소 1,000개, 8진수까지 맞춘 숫자 `pattern`, `minValue`와 `maxValue`의 `pattern`, log filter의 블록 번호 `pattern`을 더했다. log filter의 파서는 숫자 뒤의 글자를 무시하므로 `pattern`은 앞부분만 본다. 설정에 따라 다른 상한은 뺐다.

### 요청대로 하지 않은 것

- `decodeLog`의 `address`, `topics`와 `getContractABI`의 `address`는 필수로 두었다. 생략하면 형식 오류는 아니지만 항상 실패한다. `-32603`이라는 것을 설명에 적었다.

### 남긴 것

- 발견 6: batch는 요청 크기(2 MiB)와 항목 수(100개)를 제한한다. 응답 크기의 상한은 어느 메서드에도 없다. 그래서 `rpc.discover`에도 따로 두지 않았다. `HEAD`는 405 그대로다.

### RED

- 등록 거절 21개 경우가 모두 panic하지 않았다.
- `TestSchemaLimits`는 `minimum`, `maximum`, `maxItems`가 없어 실패했다(`expected: float64(0) actual: <nil>`).
- `TestNumberPatterns`와 `TestNullIsAnAbsentOptionalParam`도 실패했다. 뒤의 것은 예외 목록을 채우기 전의 실패다.
- 검사기의 `the_same_by_name`, `required_listed_twice`, `fractional_minLength`, `fractional_maxItems`는 이전 검사 로직에서 실패했다.

### 검증

- `go build ./...`, `go vet ./...` 통과.
- `go test -p 4 -race -count=1 ./pkg/api/...` 통과. 마지막 오류 문구 수정 뒤에는 `./pkg/api/jsonrpc`만 다시 돌렸다.
- `go test -p 4 -count=1 ./pkg/app -run 'MethodsStay|Discover|Schema|Notification|Multichain|MultiChain|JSONRPC|RPC'` 통과.
- `GOTOOLCHAIN=go1.26.8 make lint` 0건, `make check-ast` 새 위반 0건, `check_docs.py` 오류 0건, `git diff --check`, `gofmt -l` 이상 없음.
- 돌리지 않은 것: `pkg/app` 전체, 전체 `-race`, PostgreSQL, 외부 OpenRPC 도구. 새 동시성 코드는 없다.
