# 진행 7d: v2의 `eth_getLogs`와 필터, 배치 응답 크기 (P6-7)

## 로그와 필터

### 설계

- v2 설명(`Spec`)을 따로 등록한다. v1 설명, 인자 해석, `decode`는 바꾸지 않았다.
- 인자를 받지 않는 `eth_newBlockFilter`는 설명 하나를 두 버전이 함께 쓴다. `eth_newPendingTransactionFilter`는 v2 설명만 따로 둔다. v1 OpenRPC 문서의 문구를 바꾸지 않기 위해서다.
- 로그의 형식은 호출의 프로토콜(`protocolKey`)이 정한다. 필터를 만든 경로는 보지 않는다. filter manager는 바꾸지 않았다.
- v2는 필터 객체를 `checkMemberNames`와 `values.go`의 읽기 함수로 엄격히 읽는다. 저장소 읽기와 상한(`getLogsBounded`, `validateLogFilterSize`)은 v1과 같은 코드다.
- v1의 처리 함수에서 필터 설치, 변경 조회, 전체 조회를 함수로 꺼내 두 버전이 함께 쓴다.

### 직접 정한 것과 v1과 다른 점

- `fromBlock`, `toBlock`을 생략하면 둘 다 `latest`다. 표준 메서드의 뜻을 따랐다. v1 `eth_getLogs`는 `fromBlock` 기본값이 0이라 10,000블록을 넘는 체인에서는 생략하면 실패한다. 공개한 뒤에는 바꿀 수 없으므로 검토가 필요하면 지금 해야 한다.
- 블록 0인 `toBlock`은 "최신까지"로 읽지 않는다. 저장소 port는 `ToBlock` 0을 최신까지로 읽으므로 이 범위는 저장소에 넘기지 않는다.
- `eth_newFilter`의 `toBlock` 0은 `-32602`로 거절한다. 필터에 0을 저장하면 `eth_getFilterLogs`가 최신까지로 읽기 때문이다.
- `eth_newFilter`의 `toBlock`이 `latest`이거나 생략되면 0(끝없음)으로 저장한다. `eth_getFilterLogs`가 조회할 때의 최신 높이까지 읽는다. v1은 만들 때의 높이로 고정한다. antigravity와 논의해 정했다.
- 두 끝을 모두 숫자나 `earliest`로 적은 뒤집힌 범위만 `-32000`이다. 한쪽이 `latest`이면 빈 배열이다. go-ethereum v1.16.5의 `FilterAPI.GetLogs`, `rangeLogs`와 같다. 다만 go-ethereum은 `toBlock`이 0이나 `earliest`이면 빈 배열로 답한다.
- `eth_newFilter`는 `blockHash`를 모르는 키로 거절한다. 무시하면 모든 블록을 감시하는 필터가 되기 때문이다.
- 색인되지 않은 `blockHash`는 `result: null`이다(v1은 `-32603`).
- 값이 `null`인 키는 생략으로 본다. topic 자리의 배열 안 `null`은 v1처럼 거절한다.
- 필터가 없을 때의 코드와 문구는 v1과 같다. v2는 되풀이하는 id를 64바이트에서 자른다. 로그 필터가 아닐 때는 v2 규칙대로 `-32602` "invalid params"에 이유를 `data`로 쓴다.
- pending 트랜잭션 필터는 지금도 조회 결과가 항상 빈 배열이다. 그대로 두고 v2 설명에 적었다.

### 고친 기존 시험

v2에 내장 메서드가 생겨 전제가 달라진 시험이다.

- `TestBuiltinSpecsAreDescribed`: 설명 수 61에서 67.
- `TestBuiltinDispatchTable`: v1 설명만 본다. v2는 `TestV2LogDispatchTable`이 본다.
- `TestSpecProtocols`, `TestV2DoesNotServeV1Names`: 예로 쓰던 `eth_getLogs`를 v1에만 있는 이름으로 바꿨다.
- `TestV2OpenRPCDocument`: 메서드가 하나라는 단언을 `MethodNames`와 같다는 단언으로 바꿨다.

### RED

구현 전에 v2 호출은 모두 다음과 같이 답했다.

```
expected: {"jsonrpc":"2.0","result":[{"address":"0xabcdef...01",...}],"id":1}
actual  : {"jsonrpc":"2.0","error":{"code":-32601,"message":"method 'eth_getLogs' not found"},"id":1}
```

`TestV2GetLogs`, `TestV2LogFilterRefusals`, `TestFilterFormFollowsThePoll`, `TestV2LogsOfAnEmptyStore`, `TestV2LogLimits`, `TestV2LogStoreFailuresKeepTheCause`, `TestV2LogMethodsAreDescribed`가 실패했다.

## 배치 응답 크기

- `maxBatchResponseBytes`는 32 MiB 상수다. 두 프로토콜에 같다.
- 항목의 응답은 메서드가 끝난 직후 한 번 인코딩하고 바이트만 남긴다. 배열은 `[`, 항목, `,`, `]`를 차례로 써서 만든다. 전체를 다시 인코딩하거나 한 버퍼에 모으지 않는다. 메모리는 코드를 읽어 판단했고 benchmark는 돌리지 않았다.
- 상한 아래의 응답은 전과 같은 바이트다.
- 합이 상한을 넘기면 그 항목의 결과를 버리고 `-32060` "response too large"로 답한다. 뒤 항목은 실행하지 않고 같은 오류로 답한다. 뒤에 있는 v2 notification은 실행하지 않고 답도 없다. 실행하지 않은 호출도 메트릭에 센다.
- 넘긴 항목은 이미 실행됐다. 변경 메서드라면 적용된 상태다.
- 인코딩할 수 없는 응답은 그 항목만 `-32603` "failed to encode response"가 된다. 전에는 배치 전체의 본문이 비었다.

### RED

```
TestBatchResponseSizeIsBounded: 상한이 없어 모든 항목이 실행되고 결과를 돌려줬다
TestBatchNotificationAfterTheBound: expected [{... "code":-32060,"message":"response too large" ...}], actual [{... "result":"aaaa...
TestBatchAnswerThatCannotBeEncoded: actual ""
```

## 확인

| 확인 | 결과 |
| --- | --- |
| `gofmt -l`, `go build ./...`, `go vet ./...` | 통과 |
| `go test -race -count=1 ./pkg/api/jsonrpc` | 통과 |
| `go test -count=1 ./pkg/api/...` | 통과 |
| `go test ./pkg/app -run 'Filter\|Discover\|MethodsStayServed\|OpenRPC\|APIOffset\|LiveIdentity'` | 통과 |
| `make lint` (go1.26.8), `make check-ast` | 0 issues, 새 위반 0 |
| `scripts/check_docs.py`, `git diff --check` | 통과 |

golden 파일과 v1 메서드 이름 목록은 바뀌지 않았다.

확인하지 않은 것: `pkg/app` 전체, PostgreSQL 시험, `pkg/app`의 v2 end-to-end 시험(만들지 않았다), 배치 응답의 메모리 benchmark. 새 동시성 코드는 없어 200회 반복 시험은 하지 않았다.

## 리뷰 반영

`review-7d.md`의 7건을 모두 고쳤다. 문서 4곳, OpenRPC의 `null` 표시, `eth_newFilter`의 `toBlock` 설명, 빠진 시험 4가지(상한과 같은 크기, 실행하지 않은 호출의 메트릭, 읽는 사이에 바뀐 블록, `removed: true`)다.
