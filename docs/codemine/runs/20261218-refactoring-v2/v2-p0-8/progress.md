# V2-P0-8 progress

브랜치 `fix/api-offset-cap`(origin/main `0b0e9e4`에서 분기). 푸시하지 않았다.

## 커밋

| 해시 | 제목 |
| --- | --- |
| `b6ac4f4` | docs: add v2-p0-8 offset cap plan and checklist |
| `4463d17` | feat: add api.max_offset config and port.CheckOffset |
| `9a2f946` | fix: reject graphql offsets above api.max_offset |
| `f327826` | fix: reject rest offsets above api.max_offset |
| `cf19f42` | fix: reject json-rpc offsets above api.max_offset |
| 마지막 | docs: document api.max_offset |

## 끝낸 항목

checklist의 모든 항목. 계획과 달라진 점은 둘이다.

- `pkg/api.Config.Validate`는 `MaxOffset`이 음수일 때만 거부한다(0은 끔). 사용자 설정(`internal/config`)은 0 이하를 거부한다. 기존 `GraphQLMaxDepth`와 같은 구조다.
- JSON-RPC와 REST 생성자는 `constants.DefaultMaxOffset`을 기본값으로 갖는다. `SetMaxOffset(0)`으로 끈다.

## RED 출력 (구현 전, 상한 검사 없는 빈 구현)

- `TestPort_CheckOffset`: `one_above`, `far_above`, `beyond_int32` 실패(`CheckOffset`가 nil 반환).
- GraphQL `TestHandlerRejectsOffsetOverCap`: 8개 하위 케이스 모두 `expected: "OFFSET_TOO_LARGE" actual: ""`. 통과한 것은 `TestHandlerAcceptsOffsetAtCap`(4), `TestHandlerCursorPageAtDepthStillWorks`, `TestHandlerOffsetCapOff`뿐이다(회귀 방지용이라 처음부터 초록이어야 한다).
- JSON-RPC `TestJSONRPCOffsetOverCap`: `number`, `huge`, `beyond_int64`, `escaped_key` 실패(`Expected value not to be nil`), `TestJSONRPCOffsetOverCapOverHTTP` 실패.
- REST `TestOffsetOverCap`: 세 경로 모두 200과 문서 실행(`Should be empty, but was query(...)`).
- stablenet 확장 `TestStablenetExtensionOffsetOverCap`: `graphql`(`Should NOT be empty, but was []`), `jsonrpc`(`Expected value not to be nil`) 실패.
- `TestConfig_MaxOffset`: `default`, `environment`, `bad_environment`, `rejects_0`, `rejects_-1` 실패(`yaml`만 통과: 필드가 있어 읽힌다).

원문은 구현 에이전트의 `$TMPDIR/v2p08/red-*.txt`에 있었다(저장소 밖).

## GREEN과 게이트

| 게이트 | 결과 |
| --- | --- |
| `go build ./...` | 통과 |
| `go vet ./...` | 통과 |
| `GOTOOLCHAIN=go1.26.8 make lint` | 0 issues |
| `go test -count=1 ./pkg/api/... ./internal/api/... ./internal/config/... ./x/stablenet/...` | 전부 ok |
| `go test -count=1 ./pkg/app -run 'TestSchemaSnapshot\|TestMethodsStayServed\|TestFrontendDocuments\|Config'` | ok |
| `go test -count=1 -short ./cmd/... ./internal/multichain/... ./pkg/core/...` | 전부 ok |

기존 시험 수정: `internal/config/config_test.go`의 부분 `Config{}` 리터럴 5곳에 `MaxOffset: constants.DefaultMaxOffset`을 더했다(검증이 0을 거부하므로).

## 실행하지 않은 것

- `make test-ci-short`, `-race`, PostgreSQL 시험은 돌리지 않았다. 새 동시성 코드가 없고(시작할 때 한 번 정하는 정수뿐) 저장소 계층을 바꾸지 않았다.
- 큰 데이터로 offset 비용을 측정하지 않았다.

## review fixes

검토(`review.md`)의 판정은 "수정 필요"였다. 아래 순서로 고쳤다. 기준은 rebase 뒤의 origin/main `d844dd7`이다.

| 항목 | 처리 | 시험 |
| --- | --- | --- |
| B1 JSON-RPC 키 대소문자 | 키를 `strings.EqualFold`로 비교한다. 빠른 경로는 대소문자 구분 없이 `offset`을 찾고, 백슬래시나 U+017F(`0xC5 0xBF`)가 있으면 디코드한다. | `TestJSONRPCOffsetOverCap`에 `OFFSET`, `Offset`, `offſet`(이스케이프와 원문), 이스케이프한 혼합 대소문자. 저장소 읽기 0회 |
| B1 GraphQL, REST 확인 | GraphQL 인자와 필드 이름은 대소문자를 구분하고 실행기가 모르는 이름을 거절한다. REST는 쿼리 키 `offset`만 읽는다. 둘 다 우회 없음. | `TestHandlerOffsetNameIsCaseSensitive`(`OFFSET: 10001`은 검증 오류, `data` 없음) |
| M1 fail-open | `pkg/api.Config.MaxOffset` 0은 기본값 10000, 음수는 끔. 사용자 설정 검증(0 이하 거부)은 그대로. `Limits.MaxOffset`은 `graphqlLimits()`가 이미 해석한 값을 받으므로 0은 "끔"으로 둔다(생성자를 쓰는 시험이 많다). JSON-RPC와 REST 핸들러의 `SetMaxOffset(0)`도 끔이다. | `TestServerRefusesOffsetOverMaxOffset`(캡 5, 단일 체인과 `/chains/a/`의 graphql, rpc, `/v1/blocks`), `TestServerOffsetCapFailsClosed`(0은 10000, 음수는 끔), `TestAPIMaxOffsetIsWiredFromConfig`(App) |
| m2 문서 | `docs/CONFIG.md`에 API별 음수 동작(GraphQL과 대부분의 JSON-RPC는 0, REST 400, stablenet systemcontracts JSON-RPC는 그대로 전달), `errOffsetTooDeep`는 상한을 올려도 그대로라는 점, `Config.MaxOffset`의 0과 음수 의미를 적었다. 동작은 바꾸지 않았다. | |
| m3 오버플로 값 | `port.OffsetOverflow(raw, max)`와 `OffsetTooLargeError.Raw/Given()`. 메시지와 `extensions.offset`/`data.offset`에 클라이언트가 보낸 수를 문자열로 낸다. | `TestPort_OffsetOverflow`, `TestHandlerOffsetOverflowIsReportedAsGiven`, `TestJSONRPCOffsetOverflowIsReportedAsGiven` |
| m4 REST 안내 | `after`가 있는 경로(`addresses/<address>/transactions`)만 `after`를 권하고, `blocks`와 `transactions`는 블록 범위 매개변수를 권한다. | `TestOffsetMessageNamesWhatThePathSupports` |
| i2 위치 | 새 타입을 `pkg/core/port/offset.go`로 옮겼다. `page.go`는 origin/main과 같다. | |

### RED (고치기 전)

- B1: `TestJSONRPCOffsetOverCap`의 `upper_case`, `title_case`, `long_s`, `long_s_raw`, `escaped_mixed_case` 다섯 개가 `Expected value not to be nil`로 실패했다.
- m3: JSON-RPC 메시지에 `offset 9223372036854775807`이 나왔고 `99999999999999999999`는 없었다. GraphQL도 `99999999999`가 없었다(number, string 두 하위 케이스). `TestPort_OffsetOverflow`는 nil 반환으로 실패했다.
- m4: REST 메시지가 `blocks`와 `transactions`에서도 `after`를 권했고 `numberFrom`/`blockNumberFrom`이 없었다.
- M1: `TestServerOffsetCapFailsClosed`의 `zero ...` 여섯 개가 실패했다(0이 상한을 끔).
- 배선 시험 자체(`TestServerRefusesOffsetOverMaxOffset`, App 시험)는 배선이 맞아서 처음부터 통과한다. 의미는 아래 변이 시험이 보인다.

### 배선 변이 시험 (한 줄씩 지우고 지정 시험을 돌림)

| 지운 줄 | 결과 |
| --- | --- |
| `pkg/app/app.go` `MaxOffset:` | `TestAPIMaxOffsetIsWiredFromConfig` 실패 |
| `pkg/api/server.go` `graphqlLimits`의 `MaxOffset` | `TestServerRefusesOffsetOverMaxOffset`, `TestServerOffsetCapFailsClosed`, App 시험 실패 |
| `pkg/api/server.go` REST `SetMaxOffset` | 같은 세 시험 실패 |
| `pkg/api/server.go` JSON-RPC `SetMaxOffset` | 같은 세 시험 실패 |
| `pkg/api/chains.go` `limits: s.graphqlLimits()` | `pkg/api` 두 시험 실패 |
| `pkg/api/chains.go` REST `SetMaxOffset` | `pkg/api` 두 시험 실패 |
| `pkg/api/chains.go` JSON-RPC `SetMaxOffset` | `pkg/api` 두 시험 실패 |

일곱 곳 모두 실패하는 시험이 있다. 변이 뒤 파일은 원래대로 되돌렸다(작업 트리에 변이 흔적 없음).

### 게이트

`go build ./...`, `go vet ./...`, `GOTOOLCHAIN=go1.26.8 make lint`(0 issues), `go test -count=1 ./pkg/api/... ./internal/api/... ./internal/config/... ./x/... ./internal/features/...` 전부 ok, `go test -count=1 ./pkg/app -run 'TestSchemaSnapshot|TestMethodsStayServed|TestFrontendDocuments|Config|Multi|REST|Rest|Offset'` ok(121 s). rebase 뒤 모든 커밋이 빌드되는 것을 확인했다(첫 수정 커밋에 `page.go` 정리가 빠져 있던 것은 fixup으로 합쳤다).
