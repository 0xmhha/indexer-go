# P6-4 진행 기록: /rpc/v1과 /rpc/v2

브랜치 `feat/rpc-version-paths`, 기준 `0854f683`.
계획은 [plan.md](plan.md) 6.4절, 항목은 [checklist.md](checklist.md)의 P6-4, v2 이름은 [method-names-v2.md](method-names-v2.md)다.

## 설계

- 경로: `JSONRPCPath`와 `/v1`은 같은 v1 서버다. `/v2`는 `Server.V2()`가 주는 `ProtocolView`다. `/v2/openrpc.json`이 v2 문서다. 루트와 체인별 경로를 `mountJSONRPC` 하나로 만든다.
- 핸들러는 하나다. 필터, 알림, 스코프, 저장소를 두 버전이 함께 쓴다. 레지스트리와 문서만 버전마다 따로다. view에는 `Close`가 없다.
- `Spec.Protocols`: 비우면 v1뿐이다. 모르는 값, 반복, 같은 이름의 버전 겹침은 panic이다. 겹치지 않는 두 `Spec`은 한 이름을 쓸 수 있다.
- v2의 내장 메서드는 `rpc.discover`뿐이다.
- v2 요청 읽기(`strict.go`): 요청 객체는 정확한 키 이름으로 읽는다. 이름 있는 파라미터는 디스패처가 `Spec.Params`로 한 번 검사한다. 오류가 되돌려 주는 이름은 64바이트까지다.
- 호출 순서: 메트릭, (v1은 offset 검사), 메서드 조회, 스코프, (v2는 파라미터 이름 검사와 offset 검사), snapshot. v2에 없는 이름은 params와 무관하게 `-32601`이다. v1 순서는 전과 같다.
- 오류 코드 표는 `jsonrpc.ErrorTable()`이다. `-32050`, `-32051`, `-32052`에 이름 있는 상수를 뒀다. v2 문서의 `components.errors`가 이 표다.
- 메트릭 `api_jsonrpc_calls_total{protocol, method}`는 다른 API 쪽 메트릭처럼 `promauto` 패키지 변수다.
- `Config.Validate`는 JSON-RPC를 제공할 때 `JSONRPCPath`를 검사한다.

## 계획과 다른 점

| 계획 | 한 것 | 이유 |
| --- | --- | --- |
| v1 번역기가 v1 이름을 v2 `Spec`에 잇는다 | 잇지 않는다. v2에 없는 이름은 `-32601`이다 | 번역기는 P6-5이며 미뤘다(D29) |
| v2 응답에 `schemaVersion`, `protocolVersion` | 두지 않는다 | 응답에 프로토콜 메타를 두지 않기로 정했다 |
| `Deprecation`, `api_deprecated_method_calls_total` | 헤더는 없다. 메트릭은 두 버전의 모든 호출을 센다 | 중단 예정인 메서드가 아직 없다 |
| `eth_*`는 `/rpc/v2`에서 같다 | `eth_getLogs`와 필터 메서드는 아직 v2에 없다 | 지금 답은 주소가 대소문자 혼합이라 v2 JSON 형식과 다르다. 다음 작업에서 v2 로그 형식과 함께 올린다 |
| 오류 표를 `ErrorDescriptor`로 | 별도 타입 `ErrorInfo` | 이름과 뜻이 필요하다. `ErrorDescriptor`는 메서드별 문서용이다 |

따로 정한 것:

- v2에서 `notify_` 이름으로 등록한 메서드에도 `notification_`과 같은 스코프 규칙을 적용한다. 없는 이름만 스코프를 묻고 등록한 메서드는 열려 있는 상태를 피한다.
- `ParamsEither` 메서드에 객체를 보내면 이름 검사를 한다.
- v2 요청 객체의 모르는 키는 무시한다.

## RED

구현 전에 시험을 먼저 썼다.

`pkg/api/jsonrpc`는 컴파일에 실패했다.

```
versions_test.go:43:44: undefined: ProtocolV2
versions_test.go:54:40: unknown field Protocols in struct literal of type Spec
error_table_test.go:43:20: undefined: ErrorTable
FAIL	github.com/0xmhha/indexer-go/pkg/api/jsonrpc [build failed]
```

`pkg/api`의 새 경로는 404였다.

```
--- FAIL: TestV1PathAnswersAsRPC
    expected: 200
    actual  : 404
    Messages: {"jsonrpc":"2.0","id":1,"method":"getLatestHeight"}
```

구현 뒤 첫 실행에서 두 건이 더 걸렸다. 기존 `TestServerCausesAreNotWrittenToClients`가 v2 파싱 오류의 작성 모양을 거절해 v1과 같은 모양으로 고쳤다. 구조 검사기 `checkDocument`는 `components`를 몰라 검사 항목을 더했다.

## 바꾼 기존 시험

- `version_test.go`, `pkg/app/role_test.go`: `protocolVersions`의 기대값이 `["v1","v2"]`다.
- `testdata/route-table.txt`: 새 경로 3개를 더해 다시 만들었다.
- `openrpc_check_test.go`: `components.errors`를 검사한다.

## 검사와 결과

- `gofmt -l`, `go build ./...`, `go vet ./...`: 문제 없음.
- `go test -race -count=1 ./pkg/api ./pkg/api/jsonrpc`: 통과.
- `go test ./pkg/chains -count=1`: 통과.
- `go test ./pkg/app -count=1`(API snapshot, version, role, RPC, multichain 등 관련 이름): 통과.
- `go test -fuzz FuzzV2Request -fuzztime 40s`: 통과.
- `go test ./x/... -count=1`: `x/arc/ingress`만 `context deadline exceeded`로 한 번 실패했다. 이 패키지는 `pkg/api`를 import하지 않고, 혼자 다시 돌리면 통과한다. 나머지는 통과했다.
- v1 OpenRPC 문서: 변경 전후에 저장한 바이트가 같다(`cmp`).
- `GOTOOLCHAIN=go1.26.8 make lint`: 0 issues. `make check-ast`: 새 위반 0.
- `python3 -B scripts/check_docs.py`: 오류 0. `git diff --check`: 문제 없음.

## 확인하지 않은 것

- `pkg/app` 전체, PostgreSQL 시험, `make test-examples`는 돌리지 않았다.
- 새 동시성 코드가 없어 `count=200` 반복은 하지 않았다.
- 실제 노드와 외부 클라이언트로는 확인하지 않았다.
