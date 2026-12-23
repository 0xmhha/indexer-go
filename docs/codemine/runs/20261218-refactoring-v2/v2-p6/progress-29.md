# V2-P6 29: 저장소 실패 문구 고정 (2부, JSON-RPC)

## 목표

JSON-RPC도 GraphQL, REST처럼 서버 쪽 실패에 고정 문구로 답한다. `code`와 `message`는 바꾸지 않는다. 직접 쓴 문구도 바꾸지 않는다.

## 설계

### 공개한 함수는 하나다

`jsonrpc.InternalFailure(ctx, logger, message, err, fields...)`를 더했다. `x/` 패키지의 메서드도 이 함수를 쓴다. `MethodDeps`는 바꾸지 않았다.

- `data`는 `publicerror.Text(err)`다. 형식은 전처럼 문자열이다.
- 로그는 함수가 남긴다. 메서드 이름은 `HandleMethod`가 context에 넣는다.
- 실패는 error 수준이다. 취소, 호출자 입력, 정상 상태(not found, execution rewinding, stale, coverage)만 debug 수준이다. 답할 수 있는 문구인지와는 무관하다.
- 원래 있던 호출 지점의 로그는 지웠다. 필드는 함수 인자로 옮겼다. 그래서 원인은 한 번만 남는다.

### 함께 바꾼 곳

| 곳 | 처리 |
| --- | --- |
| `-32603`과 `err.Error()` 82곳 | `InternalFailure` |
| `-32050` 조회 snapshot의 `data.reason` | `publicerror.Text`. sentinel 문구는 그대로다. |
| `eth_getLogs`, `eth_newFilter`의 `-32602` | 블록 번호 `latest`, `pending`은 저장소를 읽는다. `publicerror.Text`를 쓴다. |
| `getExecutionCalls`의 `-32050` | 답은 전과 같다. 버리던 원인을 로그에 남긴다(`ContractError.Cause`). |
| 요청 본문 읽기 실패 `-32700` | 크기 초과 문구는 그대로다. 그 밖의 네트워크 오류는 `internal error`다. |
| `decodeLog`, 블록 번호 해석 | 입력이 만드는 오류다. `inputError`로 표시한다. 문구를 답하고 debug로 남긴다. |

`ContractError`에는 `Unwrap`을 두지 않았다. GraphQL의 판정이 바뀌지 않게 하기 위해서다.

### 바꾸지 않은 곳

- 그 밖의 `-32602`, `-32700`은 입력 해석 오류다. 문구가 그대로다.
- 알림 메서드는 첫 번째 작업(26)의 표시와 문구를 그대로 쓴다.
- Etherscan은 조회별 고정 문구를 답한다. 검증 실패 이유는 `verification.PublicCause`의 허용 목록을 거친다. 코드를 바꾸지 않았다.
- `/health`는 상태와 EventBus 수치만 답한다. `/chains`는 `lastError`를 싣지 않는다. panic은 본문 없는 500이다.
- OpenRPC 문서는 `data`를 설명하지 않는다.

## 테스트

| 테스트 | 확인하는 것 |
| --- | --- |
| `x/stablenet/bundle`의 `TestJSONRPCStoreFailuresAnswerFixedMessage` | 읽기가 실패하는 Pebble에서 등록된 모든 메서드를 호출한다. 만들어 둔 filter 조회도 포함한다. 답에 드라이버 문구가 없고 원인이 한 번 기록된다. |
| `TestFailuresOutsideMethodsAnswerFixedMessage` | snapshot, 실행 호출 조회, 본문 읽기 |
| `TestServerCausesAreNotWrittenToClients` | JSON-RPC, `x/*/api`, Etherscan의 소스를 읽는다. 오류 문구를 답에 넣는 호출을 막는다. |

첫 테스트는 `pkg/api/store_failure_test.go`의 도우미 대신 표(table) 파일을 덮어쓴 Pebble을 쓴다. 기존 도우미는 메서드 두 개만 실패시키기 때문이다. `x/`의 메서드까지 부르려고 `x/stablenet/bundle`에 두었다.

## RED

세 테스트 모두 변경 전 코드에서 실패한다.

## 문구가 바뀌지 않았는지 확인

`publicerror.Text`가 거절한 오류를 기록하는 사본에서 `pkg/api/...`, `x/stablenet/...`, `pkg/app`의 관련 테스트를 돌렸다. 거절 71건은 모두 테스트가 일부러 만든 실패였다.

## 지시와 다르게 한 것

- `internal/api/executioncalls/view.go`를 고쳤다. 26에서 만든 파일은 `CLAUDE.md`와 `docs/API.md`만 고쳤다.

## 리뷰 반영 ([review-29](review-29.md))

| 발견 | 처리 |
| --- | --- |
| 1 | `eth_getLogs`, `eth_newFilter`의 `fromBlock`, `toBlock` 네 곳을 동작 테스트가 확인한다. |
| 2 | 소스 검사를 모양 기준으로 좁혔다. 검토에서 나온 모양은 `TestSourceCheckFindsErrorTexts`가 확인한다. 타입 검사는 하지 않는다. |
| 3 | 로그 수준을 위 규칙으로 바꿨다. 알림 메서드에서 인덱서가 직접 쓴 거절 문구는 debug다(`notificationFailure`). |
| 4 | 둘째 줄은 `internal/notifications`의 `service.go`, `email.go`, `webhook_verify.go`가 남긴다. 26에서 고친 파일이라 바꾸지 않았다. |
| 6 | 메서드 이름, 호출자 필드, 로그 수준, 입력 오류 표시를 테스트한다. |
| 7 | `CLAUDE.md`와 `docs/API.md`의 문장을 고쳤다. |

5번과 저장 값 해석 문구는 첫 번째 작업의 범위다.

## 검증

| 검사 | 결과 |
| --- | --- |
| `gofmt -l`, `go build ./...`, `go vet ./...` | 통과 |
| `go test -race -count=1`: `pkg/api/jsonrpc`, `pkg/api/graphql`, `pkg/api`, `x/stablenet/bundle`, consensus와 systemcontracts의 `api` | 통과 |
| `pkg/app` 중 API, RPC, golden, 알림, 구독 | 통과 |
| `make lint` (go1.26.8) | 0 issues |
| `make check-ast` | 새 위반 0건 |
| `scripts/check_docs.py`, `git diff --check` | 통과 |

새 동시성 로직은 없어 200회 반복은 돌리지 않았다. checklist에는 이 작업의 항목이 없다.

## 확인하지 않은 것

- PostgreSQL에서는 JSON-RPC 테스트를 돌리지 않았다. 표시 지점은 26에서 확인했다.
- 알림 메서드의 저장소 실패는 Pebble 저장소로만 확인했다.
