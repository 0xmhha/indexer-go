# V2-P0-8 검증

검증자는 구현자와 다른 서브에이전트다. 기준은 [plan.md](plan.md) 4장과 5장, 그리고 결정 D16 = A다.
브랜치 `fix/api-offset-cap`의 `f2d5d9e`를 그대로 검증했다(기준 `origin/main` `0b0e9e4`).
Go와 git 명령은 샌드박스에서 캐시 lock을 쓸 수 없어 샌드박스 밖에서 실행했다. 로컬 Go는 `go1.26.12`다.
네트워크는 쓰지 않았다. 시험은 `httptest`와 직접 호출만 썼다.

## 1. 결론

정해진 게이트는 모두 통과했다. 그러나 검증은 통과하지 못했다.

- JSON-RPC 검사를 키 대소문자로 우회할 수 있다. probe 시험으로 재현했다(3장, `review.md` B1).
- 배선 변이 세 개(app, 단일 체인 서버, multichain)가 어느 시험에도 걸리지 않는다(4장, `review.md` M1).

검사 본체(GraphQL, JSON-RPC, REST)의 변이는 모두 시험이 잡았다.

---

## 2. 게이트

| 명령 | 결과 |
| --- | --- |
| `go build ./...` | 통과 |
| `go vet ./...` | 통과 |
| `GOTOOLCHAIN=go1.26.8 make lint` | 통과, `0 issues.`(첫 시도는 "parallel golangci-lint is running"으로 멈춰 다시 실행) |
| `go test -count=1 ./pkg/api/... ./internal/api/... ./internal/config/... ./x/... ./internal/features/...` | 통과(exit 0, `FAIL` 없음) |
| `go test -count=1 ./pkg/app -run 'TestSchemaSnapshot\|TestMethodsStayServed\|TestFrontendDocuments\|Config\|Multi\|REST\|Rest'` | 통과, 115초 |
| `git merge-tree --write-tree HEAD origin/main`(`5677f3b`) | 충돌 없음 |
| `git merge-tree --write-tree HEAD fix/jsonrpc-filter-caps`(로컬, `a1a67f9`) | 충돌 6개 파일(`review.md` 8장) |

표의 `\|`는 표 안에서 `|`를 쓰려고 이스케이프한 것이다. 실제 명령은 `|`다.

---

## 3. probe 시험

임시 시험 파일을 패키지 안에 만들어 돌리고 지웠다. 저장소에는 남기지 않았다.

### JSON-RPC 키 대소문자

`getBalanceHistory`에 상한 10000을 두고, 저장소 대역이 받은 `Page.Offset`을 기록했다.

| params의 키(값 10001) | 거절 | 저장소가 받은 offset |
| --- | --- | --- |
| `offset` | 예 | 읽지 않음 |
| `OFFSET` | 아니오 | `[10001]` |
| `Offset` | 아니오 | `[10001]` |
| `offſet`(U+017F) | 아니오 | `[10001]` |
| `offset`, 값 `"0x2711"` | 예(메서드 디코드가 거절) | 읽지 않음 |

같은 동작을 표준 라이브러리만으로도 확인했다. `json.Unmarshal`은 위 세 키를 모두 `json:"offset"` 필드에 넣는다. `{"offset":1,"OFFSET":99999}`는 99999가 된다.

### GraphQL

상한 10000, 11가지 요청이다. 9가지는 `OFFSET_TOO_LARGE`로 막혔다. 나머지 2가지(문자열 리터럴, 실수 리터럴)는 검증 단계가 `Argument "pagination" has invalid value`로 거절했다.
목록은 `review.md` 5장에 있다.

### JSON-RPC 검사 비용

`go test -bench`로 `checkParamsOffset`만 측정했다.

| 입력 | ns/op | B/op | allocs/op |
| --- | --- | --- | --- |
| `eth_getLogs` 보통 params | 43.63 | 0 | 0 |
| 1.9 MB, `offset` 없음 | 42,937 | 0 | 0 |
| 1.9 MB, `offset` 있음 | 14,865,363 | 20,019,188 | 188,022 |
| 같은 params를 메서드 구조체로 디코드(비교용) | 8,442,236 | 304 | 9 |

---

## 4. 변이 시험

한 번에 하나씩 바꾸고, 시험을 돌리고, `git checkout --`으로 되돌렸다. 끝난 뒤 `git status`는 깨끗했다.

| 변이 | 바꾼 곳 | 돌린 시험 | 결과 |
| --- | --- | --- | --- |
| GraphQL 검사 제거 | `limits.go:424`의 상한을 0으로 | `./pkg/api/graphql ./x/stablenet/...` | **잡힘**. `TestHandlerRejectsOffsetOverCap`, `TestStablenetExtensionOffsetOverCap` 실패 |
| JSON-RPC 검사 제거 | `methods.go:102`의 상한을 0으로 | `./pkg/api/jsonrpc ./x/stablenet/...` | **잡힘**. `TestJSONRPCOffsetOverCap`, `TestJSONRPCOffsetOverCapOverHTTP`, `TestStablenetExtensionOffsetOverCap` 실패 |
| REST 검사 제거 | `rest.go:445`의 상한을 0으로 | `./internal/api/rest` | **잡힘**. `TestOffsetOverCap` 실패 |
| multichain 배선 제거 | `chains.go:209`의 GraphQL `MaxOffset`을 0으로, `:235`, `:246` 삭제 | `./pkg/api`, `./pkg/app -run 'Multi\|REST\|Rest\|Offset'` | **안 잡힘**. 둘 다 통과 |
| app 배선 제거(추가) | `app.go:954` 삭제 | `./pkg/app`의 게이트 정규식 + `Offset` | **안 잡힘**. 통과(110초) |
| 단일 체인 서버 배선 제거(추가) | `server.go:161`의 `MaxOffset`, `:361`, `:374` 삭제 | `./pkg/api` | **안 잡힘**. 통과 |

multichain 배선을 지워도 REST와 JSON-RPC는 생성자 기본값(10000)으로 막힌다. 그래서 기본값만 쓰는 시험으로는 이 배선을 확인할 수 없다.
app 배선을 지우면 `api.Config.MaxOffset`이 0이 되어 세 API의 상한이 모두 꺼진다.

---

## 5. 오류와 설정 확인

구현 시험의 단언과 probe 출력으로 확인했다.

- GraphQL: `extensions.code = OFFSET_TOO_LARGE`, `extensions.offset`, `extensions.limit`, HTTP 200. 메시지에 `after`가 있다.
- JSON-RPC: `-32602`, `data.code = OFFSET_TOO_LARGE`, `data.offset`, `data.limit`. 배치에서 거절된 항목이 다른 항목을 막지 않는다.
- REST: HTTP 400, 본문에 `offset`과 `10000`. 문서는 실행되지 않는다.
- 상한과 같은 10000은 세 API 모두 통과한다. GraphQL 음수 `-3`은 통과한다(이전과 같음).
- 설정: 기본 10000, YAML 500, `INDEXER_API_MAX_OFFSET=250`, 숫자가 아닌 값은 오류, 0과 -1은 `validate`가 거부한다(`TestConfig_MaxOffset`).

---

## 6. 정리

- probe 시험 파일 두 개와 변이는 모두 되돌렸다.
- 측정 출력은 저장소 밖 임시 디렉터리에 두었고 끝난 뒤 지웠다.
- 이 커밋은 `review.md`와 `validation.md` 두 파일만 더한다. 생산 코드는 바꾸지 않았다.
