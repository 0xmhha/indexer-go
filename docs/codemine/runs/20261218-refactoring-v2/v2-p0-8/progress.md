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
