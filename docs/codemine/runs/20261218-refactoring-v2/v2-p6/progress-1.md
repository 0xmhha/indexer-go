# P6-1 진행 기록: JSON-RPC 2.0 적합성

기준 main `507cb745`, 브랜치 `fix/jsonrpc-conformance`.
계획은 [plan.md](plan.md) 2.1절과 6.1절, 항목은 [checklist.md](checklist.md)의 P6-1이다.

기존 `/rpc`와 `/chains/{id}/rpc`는 아래 "옛 응답과 새 응답 비교"에 적은 `id` 표기 말고는 바꾸지 않았다.

## 바꾼 것

- `Request.ID`를 `interface{}`에서 `json.RawMessage`로 바꿨다. `id` 없음(nil)과 `id: null`이 구분된다.
  `pkg/api/jsonrpc`의 공개 타입이라 이 필드를 직접 채우는 Go 코드는 고쳐야 한다. 저장소 안에는 없다.
- 응답의 `id`는 문자열과 숫자면 클라이언트가 보낸 바이트를 그대로 쓴다(`responseID`).
- 단일 요청과 배치가 같은 함수(`Server.answer`)로 요청 하나를 처리한다.
- 비공개 선택 항목 두 개를 더했다. 둘 다 꺼져 있고, 켜는 공개 방법은 아직 없다.
  - `silentNotifications`: `id` 없는 유효한 요청에 응답하지 않는다. 메서드는 실행한다.
    배치의 응답 배열에서도 뺀다. 응답할 것이 없으면 본문 없이 204다.
  - `explicitNullResult`: 값 없이 성공한 응답에 `"result": null`을 쓴다.
- `jsonrpc`나 `method`가 잘못된 객체는 알림이 아니다. `id`가 없어도 지금처럼 `id: null`로 응답한다.
- 새 버전 경로(P6-4)가 두 항목을 켜려면 `pkg/api/jsonrpc`에 설정 방법을 하나 더해야 한다.

계획과 다른 점이 하나 있다. 체크리스트의 "`omitempty`를 없앤다"는 하지 않았다.
nil 결과의 응답은 결정 전까지 그대로 두라는 지시에 따라 선택 항목으로만 구현했다.

## RED와 GREEN

선택 항목 필드만 먼저 더해 컴파일되게 한 뒤 `conformance_test.go`를 실행했다.

| 테스트 | RED | GREEN |
| --- | --- | --- |
| `TestResponseID` | 2^53 초과, int64 초과, `1.0`, `1e3`, `1e400`, `\u00e9`, `\/`, 짝 없는 surrogate, 오류 응답이 실패 | 통과 |
| `TestNotificationAnsweredByDefault` | 통과(현재 동작 고정) | 통과 |
| `TestSilentNotifications` | 단일, 모르는 메서드, 알림만 있는 배치, 섞인 배치가 실패 | 통과 |
| `TestNilResult` | 내장 메서드 5개가 모두 실패 | 통과 |
| `TestGethClientEmptySuccess` | `"result": null` 쪽이 실패 | 통과 |
| `TestBatchErrorIsolation` | 구현 뒤에 더한 고정용 테스트라 RED가 없다 | 통과 |

## `id` 표

"옛"은 `507cb745`의 응답에 실린 `id`다.

| 요청의 `id` | 옛 | 새 | 판단 |
| --- | --- | --- | --- |
| 없음, `null` | `null` | `null` | 같음 |
| `0`, `1`, `-1`, `-0`, `1.5` | 그대로 | 그대로 | 같음 |
| `9007199254740993` | `9007199254740992` | 그대로 | 옛 값이 틀렸다 |
| `1.0` | `1` | `1.0` | 값은 같고 보낸 표기를 따른다 |
| `1e3`, `1E+2`, `1e21` | `1000`, `100`, `1e+21` | 그대로 | 값은 같고 보낸 표기를 따른다 |
| `1e400` | 파싱 오류(-32700), 메서드 실행 안 함 | 그대로, 메서드 실행 | 유효한 JSON 숫자라 더 맞다 |
| `""`, `"x"`, `"é"` | 그대로 | 그대로 | 같음 |
| `"\u00e9"`, `"\u0041"`, `"a\/b"` | `"é"`, `"A"`, `"a/b"` | 그대로 | 값은 같고 보낸 표기를 따른다 |
| `"\ud800"` (짝 없는 surrogate) | U+FFFD | 그대로 | 보낸 값을 보존한다 |
| `<`, `>`, `&`, U+2028 | `\u003c` 등 | `\u003c` 등 | 같음(HTML 이스케이프 유지) |
| UTF-8이 아닌 바이트 | U+FFFD | U+FFFD | 같음(응답이 유효한 JSON이어야 해서 디코드한다) |
| 객체, 배열 | 디코드 후 재인코딩(키 정렬, 숫자는 float64) | 같은 방식 | 같음 |
| `true`, `false` | 그대로 | 그대로 | 같음 |
| float64를 넘는 숫자를 담은 객체, 배열 | 파싱 오류(-32700) | 그대로, 메서드 실행 | 달라졌다(아래 "남은 점") |

배치에서는 옛 코드가 `1e400` 하나 때문에 배치 전체를 파싱 오류로 답했다. 새 코드는 항목별로 처리한다.

## nil 결과를 돌려주는 메서드

값 없이 성공하면 지금 응답에는 `result`도 `error`도 없다. 핸들러를 모두 읽고 빈 Pebble 저장소로 전 메서드를 호출해 셌다.

| 메서드 | 위치 | 확인 |
| --- | --- | --- |
| `getContractCreation` | 내장 | 테스트 |
| `getERC20Transfer` | 내장 | 테스트 |
| `getERC721Transfer` | 내장 | 테스트 |
| `getERC721Owner` | 내장 | 테스트 |
| `getSetCodeAuthorization` | 내장 | 테스트 |
| `getWBFTBlockExtra` | `x/stablenet` 확장 | 빈 저장소 호출 |
| `getWBFTBlockExtraByHash` | `x/stablenet` 확장 | 빈 저장소 호출 |
| `getEpochInfo` | `x/stablenet` 확장 | 빈 저장소 호출 |
| `getLatestEpochInfo` | `x/stablenet` 확장 | 빈 저장소 호출 |

- 실제로 `result`가 빠지는 메서드는 위 9개다.
- `getValidatorSigningStats`와 `getBlockSigners`에도 `return nil, nil` 분기가 있다.
  지금 저장소 구현은 0 통계와 빈 목록을 돌려줘서 그 분기에 닿지 않는다.
- `notification_getSetting`, `notification_get`, `notification_getHistory`는 타입이 있는 nil을 돌려줄 수 있다.
  이때는 지금도 `"result":null`이 나간다(코드로 확인, 호출하지 않았다).
- `eth_getLogs`와 `eth_getFilterLogs`는 빈 배열을 쓴다.

## go-ethereum 클라이언트가 두 모양을 받는 방식

go-ethereum v1.16.5의 `rpc.Client`를 `httptest` 서버에 연결해 확인했다.

| 호출 대상 | `result` 키 없음(지금) | `"result": null` |
| --- | --- | --- |
| 포인터를 가리키는 `Call` | `ErrNoResult`, 값 그대로 | 오류 없음, 포인터가 nil |
| `json.RawMessage` | `ErrNoResult` | 오류 없음, `null` |
| 구조체 값 | `ErrNoResult` | 오류 없음, 값 그대로 |
| 결과 인자 `nil` | `ErrNoResult` | 오류 없음 |
| `BatchCall`의 항목 | 항목 오류가 `ErrNoResult` | 항목 오류 없음 |

- 이 클라이언트는 파라미터를 항상 위치 배열로 보낸다. 위 9개 메서드는 객체만 받아서 -32602로 답한다.
  그러므로 손대지 않은 go-ethereum 클라이언트는 지금 이 메서드들의 nil 결과를 받을 수 없다.
  테스트는 `[x]`를 `x`로 바꾸는 `RoundTripper`를 끼워 확인했다.
- `ErrNoResult`를 "없음"으로 처리하는 클라이언트는 `"result": null`로 바꾸면 그 분기를 타지 않는다.

알림(`Client.Notify`)은 HTTP에서 이렇게 동작한다. 2초 컨텍스트를 주고 5초 기다리는 임시 테스트로 확인했다.

- 지금 서버(알림에도 응답)에서는 `Notify`가 돌아오지 않는다. 컨텍스트가 끝나도 막혀 있다.
  `http.go`의 `sendHTTP`가 응답을 해석한 뒤 nil 채널에 보내기 때문이다.
- 알림 무응답을 켠 서버(204)에서는 `EOF` 오류로 바로 돌아온다.
- `BatchCall`은 모든 항목에 `id`를 붙이므로 두 서버에서 같다.

## 오류 응답

- 모르는 메서드는 -32601, 잘못된 파라미터는 -32602, 배치 항목의 오류는 그 항목에만 남고 순서는 요청 순서다.
- 전 메서드에 `5`, `"x"`, 파라미터 없음, `[]`, `{}`를 보냈다. 틀린 오류 코드는 없어 동작을 바꾸지 않았다.
  파라미터를 받지 않거나 모두 선택인 메서드는 성공하고, 키가 필요한 메서드는 -32001이 먼저다.
  체인 확장 메서드는 이 확인에서 뺐다(확장을 연결하지 않아 -32601).

## 옛 응답과 새 응답 비교

`go test -overlay`로 옛 `server.go`, `types.go`와 새 코드에 같은 요청 674건을 보냈다.
상태 코드, `Content-Type`, 본문 바이트를 비교했고 필터 ID만 가렸다.

- 132건이 다르다. 모두 `id` 표의 "그대로"로 바뀐 표기를 담은 요청이다.
- `id` 없는 요청, 평범한 `id`, 잘못된 본문, 101개 배치, 전 메서드 호출은 바이트가 같다.

## 검증

| 명령 | 결과 |
| --- | --- |
| `gofmt -l pkg/` | 출력 없음 |
| `go vet ./...`, `go build ./...` | 통과 |
| `go test -race -count=1 ./pkg/api/...` | `pkg/api`, `graphql`, `jsonrpc` 통과 |
| `go test ./pkg/app -run 'TestMethodsStayServed\|TestSchemaSnapshot\|TestGolden' -count=1` | 통과 |
| `GOTOOLCHAIN=go1.26.8 make lint` | 0 issues |
| `make check-ast` | 0 new violations |
| `python3 -B scripts/check_docs.py` | 통과 |

## 남은 점

- nil 결과의 응답은 정했다(아래 "결정").
- float64를 넘는 숫자를 담은 객체, 배열 `id`는 이제 실행된다. 금지된 타입의 동작을 완전히 같게 두려면 검사를 더해야 한다.
- 배치 항목 하나의 타입이 틀리면(`[1]`, `"method": 5`) 배치 전체가 -32700이다. 규격은 항목별 -32600이다.
  바꾸면 지금은 아무것도 실행되지 않는 배치의 나머지 항목이 실행되므로 손대지 않았다.

## 확인하지 않은 것

- 전체 테스트, PostgreSQL, 멀티체인 `/chains/{id}/rpc`의 HTTP 호출. 같은 `jsonrpc.Server`를 쓰는 것만 코드로 확인했다.
- go-ethereum 말고 다른 클라이언트 라이브러리.
- 데이터를 색인한 저장소에서의 옛, 새 비교. 빈 저장소만 썼다.
- WebSocket 전송. 이 패키지는 HTTP만 처리한다.

## 결정: 기존 경로의 빈 결과

기존 `/rpc`와 `/chains/{id}/rpc`는 빈 결과에 `result`를 쓰지 않는 지금 응답을 유지한다. `"result": null`로 바꾸면 go-ethereum 클라이언트에서 `ErrNoResult`가 사라지고 오류 없이 nil이 된다. 이 오류를 "없음"으로 처리하는 클라이언트의 동작이 바뀐다. 새 버전 경로(P6-4)에서 `silentNotifications`와 함께 켠다.

## 리뷰 뒤에 고친 것

[review-1](review-1.md)의 세 건을 다음과 같이 처리했다.

- 발견 1: `TestNilResult`가 손대지 않은 서버의 응답을 먼저 확인한다. 기본값을 켜면 실패한다.
- 발견 2: 새 동작을 받아들인다. float64 범위를 넘는 숫자도 유효한 JSON이므로 요청을 실행하고 답한다. 정수 자릿수가 아주 긴 `id`와 `id` 키가 겹친 요청도 같다. 이런 항목이 든 배치는 이제 파싱 오류가 아니라서 다른 배치와 같이 항목마다 속도 제한을 센다.
- 발견 3: 주석을 고치고, 범위를 넘는 숫자를 담은 객체를 테스트에 더했다.
