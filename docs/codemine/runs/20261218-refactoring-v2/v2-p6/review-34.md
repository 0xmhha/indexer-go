# 작업 34 검토: 체인별 ABI decoder 공유

## 결론

병합해도 된다. 동작 결함은 찾지 못했다. 아래 지적은 모두 낮은 등급이다. 1번은 test를 더하면 된다.

## 1. 지적

1. 다음 네 가지를 잘못 바꿔도 test가 통과한다(3장). 특히 저장 실패 때 decoder를 그대로 두는 동작은 `docs/API.md`가 약속하지만 test가 없다. 저장이 실패하는 store로 `pkg/api/jsonrpc/methods_abi.go`의 설정과 삭제를 확인하는 test를 더하는 편이 좋다.
2. 저장된 ABI를 읽는 시도가 체인마다 한 번으로 줄었다(`pkg/api/chain_api.go`의 `abiDecoderOf`). 시작할 때 `ListABIs`가 실패하면 GraphQL과 JSON-RPC가 모두 빈 상태가 된다. 전에는 두 곳이 따로 읽었다. 경고 로그는 남는다.
3. `Decoder.LockChanges`는 context를 보지 않는다. 저장소 쓰기가 멈추면 같은 체인의 다른 ABI 변경도 기다린다. 끝난 요청도 lock을 얻은 뒤 저장을 시도한다. Pebble의 `SetABI`는 context를 확인하지 않는다. `admin_abi` 메서드에만 해당하고 decode는 기다리지 않는다.

## 2. 확인한 것

| 항목 | 방법 | 결과 |
| --- | --- | --- |
| decoder를 만드는 곳 | 저장소 전체 검색 | 서버는 `chain_api.go`로만 조립한다. nil, 체인 간 공유, 중복 적재가 없다. `examples/`는 직접 만들지 않는다 |
| declared mode | 코드 | JSON-RPC와 REST가 없고 GraphQL 핸들러가 자기 decoder를 읽는다 |
| 멀티체인 재시작 | `pkg/api/chains.go` 코드 | 새 store로 핸들러와 decoder를 새로 만든다. 만드는 동안 `cr.mu`를 잡아 새 핸들러로 들어오는 변경이 없다 |
| ABI를 쓰는 다른 경로 | `SetABI`, `DeleteABI` 검색 | JSON-RPC 두 메서드뿐이다 |
| 구독 서버 | 검색 | ABI decoder를 쓰지 않는다 |
| lock을 잡은 채 panic이나 조기 반환 | 코드 | `defer`로 풀린다 |
| decode 중 삭제 | `mappers.go`, `methods_logs.go` | decode 오류는 알려진 서명으로 넘어가거나 무시한다 |
| 공개 생성자 | diff | 시그니처는 그대로다. 필드와 함수만 더했다 |
| test | `go test -p 2 -count=1 ./internal/abi ./pkg/api/...` | 통과한다. `gofmt -l`도 비어 있다 |

## 3. 변이 검사

overlay로 13개를 넣었다. 9개를 test가 잡았고 4개가 살아남았다.

| 살아남은 변이 | 뜻 |
| --- | --- |
| 저장 전에 `LoadABI`를 먼저 부른다 | 저장 실패의 test가 없다 |
| 삭제 전에 `UnloadABI`를 먼저 부른다 | 삭제 실패의 test가 없다 |
| 혼자 만든 JSON-RPC 핸들러가 저장된 ABI를 읽지 않는다 | `NewHandler`의 적재를 보는 test가 없다 |
| `NewStoredDecoder`가 `GetABI` 실패에서 멈춘다 | 일부 ABI를 읽지 못하는 경우의 test가 없다 |

## 4. 확인하지 않은 것

- `-race` 반복, `pkg/app` test, lint, `check-ast`는 다시 실행하지 않았다.
- PostgreSQL 드라이버로는 실행하지 않았다.
- 멀티체인 재시작과 ABI 변경이 겹치는 경우는 실행하지 않았다.
