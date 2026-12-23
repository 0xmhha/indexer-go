# P6-3 OpenRPC 문서 검토

대상: `feat/openrpc-document`의 커밋 전 변경. 기준은 `0fed5b59`다.

## 판정

고친 뒤 머지한다. 고칠 것은 발견 1번 하나다. 나머지는 낮음이며 문서에 적고 뒤로 미뤄도 된다.

기존 JSON-RPC 동작은 바뀌지 않았다. 내장 메서드로 만든 문서는 유효하다. 내부 정보 노출, 레이스, 비결정성은 찾지 못했다.

## 발견

### 1. 중간: 잘못 적은 확장 설명이 그대로 깨진 문서가 된다

`pkg/api/jsonrpc/registry.go:42` `RegisterSpec`은 `Params`와 `Errors`의 내용을 검사하지 않는다. 아래는 등록도 서버 생성도 panic 없이 지나갔고 문서에 그대로 실렸다.

| 등록 | 문서 | 구조 검사기 |
| --- | --- | --- |
| 파라미터 이름이 빈 값 | `"name":""` | 잡는다 |
| 같은 이름의 파라미터 2개 | 그대로 2개 | 잡는다 |
| 선택 인자 뒤의 필수 인자 | 그대로 | `by-name`이 아니면 잡는다 |
| 컴파일되지 않는 `Pattern` | `"pattern":"("` | 잡는다 |
| 같은 이름의 `Fields` 2개 | `"required":["f","f"]` (draft 7 위반) | 못 잡는다 |
| `Message`가 빈 `ErrorDescriptor` | `"message":""` | 잡는다 |

검사기는 테스트에만 있다. 링크한 확장의 설명은 운영 문서에 그대로 나간다. `docs/EXTENDING.md:90`은 필수 인자를 앞에 두라고 하지만 강제하지 않는다. 다른 배선 오류처럼 등록 시점에 panic으로 막는 것이 맞다. 빈 이름, 중복 이름(`Fields` 포함), 필수 인자 순서, `regexp.Compile` 실패를 검사하면 된다.

알 수 없는 `Type`은 `{}`가 되어 유효하다. `MinItems`가 음수면 빠진다. `ParamsNone`에 `Params`를 적으면 조용히 버린다. 셋은 문서를 깨지 않는다.

### 2. 낮음: 구조 검사기가 놓치는 것

- `pkg/api/jsonrpc/openrpc_check_test.go:104`는 `by-name`이면 필수 인자 순서를 보지 않는다. 내가 아는 OpenRPC 1.3 명세는 `paramStructure`와 무관하게 필수 인자를 앞에 두라고 한다. 지금 내장 메서드는 모두 순서를 지킨다.
- `required`의 중복 항목을 통과시킨다(`:176`).
- `"minLength":1.5`를 통과시킨다(`:151`).

세 가지를 한 문서에 넣어 검사했고 결과는 빈 목록이었다.

### 3. 낮음: 문서는 필수라고 하는데 핸들러는 받는다

아래 요청은 형식 오류(`-32602`)가 아니다.

- `decodeLog`의 `address`, `topics` 생략(`methods_abi.go:271`, `:290`). `-32603`이 온다.
- `getContractABI`의 `address` 생략(`methods_abi.go:271`). `-32603`이 온다.
- `eth_uninstallFilter`, `eth_getFilterChanges`, `eth_getFilterLogs`의 `[""]`(`methods_filter.go:425`). 문서는 `minLength: 1`이다. 답은 `false` 또는 `-32000`이다.

`TestDocumentedParamsAreAccepted`는 최상위 필수 인자만 빼 본다. 그래서 객체 안의 필드는 잡지 못한다. 앞의 두 건은 `progress-3.md`가 이미 적었다.

### 4. 낮음: 문서는 `null`을 막는데 핸들러는 받는다

`getExecutionCalls`를 뺀 거의 모든 선택 인자와 객체 필드가 `null`을 받는다. 예는 `after`, `limit`, `offset`, `isFrom`, `authIndex`, `logIndex`, `blockNumber`, `filter`, `destination`, `eth_getLogs`의 `address`와 `topics`다. 마지막 페이지의 `nextCursor`는 `null`이다. 이를 `after`에 그대로 넣는 클라이언트는 문서 검증에서 걸린다. `params: [null]`도 객체 인자 메서드에서 받는다.

`Nullable`로 적거나, `null` 대신 생략하라고 `docs/API.md`에 적는다.

키의 대소문자 변형(`Hash`)과 모르는 멤버도 핸들러가 받는다. 문서는 이를 막지 않으므로 문제로 보지 않는다.

### 5. 낮음: 문서는 허용하는데 핸들러는 `-32602`다

| 요청 | 이유 | 위치 |
| --- | --- | --- |
| 시각·블록 번호에 `"09"` | `pattern`이 느슨하다. 0으로 시작하면 8진수로 읽는다 | `openrpc.go:45` |
| `logIndex`, `decodeLog.blockNumber`에 `-1` | 부호 없는 정수인데 `minimum`이 없다 | `methods_address.go:617` |
| `getExecutionCalls`의 `limit` 0, 257 | 범위가 설명에만 있다 | `methods_execution_calls.go:45` |
| `topics` 5칸 | `maxItems`가 없다(최대 4) | `methods_logs.go:358` |
| `fromBlock`에 `""`, `"abc"` | `pattern`이 없다 | `methods_logs.go:354` |
| `filter.minValue`, `maxValue`에 숫자가 아닌 문자열 | `pattern`이 없다 | `methods_historical.go:559` |
| `limit: 1.0` | Go의 정수 디코딩 | 모든 정수 인자 |
| `offset`이 `api.max_offset` 초과 | 서버 설정. 문서에 없다 | 모든 메서드 |

`docs/API.md:120`의 문장("`pattern`은 핸들러가 거절하는 형식만 적는다")과는 어긋나지 않는다. 다만 문서대로 보내도 거절될 수 있다.

### 6. 참고: 응답 크기

문서는 30.7KB다. `rpc.discover` 100개를 담은 batch는 요청 4.9KB에 응답 3.08MB다. 속도 제한은 항목마다 1건을 센다. 호출 1회는 약 150µs, 40KB를 할당한다. 압축은 없다. `HEAD /openrpc.json`은 405다. 머지를 막지 않는다.

## 확인한 것

| 항목 | 방법 | 결과 |
| --- | --- | --- |
| 기존 동작 | 기준 커밋과 변경본에 같은 요청을 보내 응답을 비교. 기준 7,429줄(파라미터 생략, 타입 오류, `null`, batch, id 없는 요청, key 유무) | 차이는 `rpc.discover` 추가뿐이다. 메서드 집합, scope, access, snapshot 사용도 같다. panic 0건 |
| 문서의 진실성 | 내장 메서드마다 값을 바꿔 가며 보내고, 문서 스키마의 허용 여부와 `-32602` 여부를 비교 | 발견 3, 4, 5. 파라미터 이름 누락은 없다 |
| `rpc.discover` | id 생략, 여러 `params`, batch, 멀티체인 | 정상. snapshot을 쓰지 않는다. `params`의 `offset`이 상한을 넘으면 다른 메서드처럼 `-32602`다 |
| HTTP | ETag, 304(weak, 목록 포함), 429, CORS, `X-API-Key`·query·Bearer, 잘못된 key 401, 없는 key, 예약 reader 실패, 정지한 체인, `jsonrpc_path` 변경 | 의도대로다. `/rpc`와 조건이 같다 |
| 비공개 정보 | 문서에서 key와 label 검색. key 유무의 바이트 비교 | 노출 없음. 빌드 버전과 설정이 없다 |
| 결정성과 레이스 | 32개 goroutine의 동시 GET과 batch를 `-race`로 실행 | 통과 |
| 테스트의 변이 검출 | 생성기, 설명, route, 예약 이름을 바꾼 변이 32개 | 32개 모두 실패했다 |
| 기존 테스트 | `go test -race -count=1 ./pkg/api/...`, 관련 `./pkg/app` 테스트 | 통과 |

## 확인하지 않은 것

- 공식 OpenRPC 메타 스키마와 외부 OpenRPC 도구로는 검증하지 않았다. 명세 판단은 내 지식에 따른 것이다.
- 문서의 진실성은 빈 저장소와 가짜 알림 서비스로 봤다. 알림 서비스의 값 검증(`type`, `delivery`, `eventTypes`의 허용 값)은 보지 않았다.
- StableNet 확장 메서드의 실제 인자는 보지 않았다. 설명 없이 등록돼 있다.
- `node.role: ingest`, `declared` 모드의 404는 기존 테스트 통과로만 확인했다.
- `pkg/app` 전체, PostgreSQL, lint, `make check-ast`는 돌리지 않았다.
