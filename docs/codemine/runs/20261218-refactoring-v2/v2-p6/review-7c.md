# 리뷰 7c: `idx_*` 핵심 메서드

## 판정

합격이다. 고쳐야 merge할 수 있는 결함은 찾지 못했다. 아래는 모두 낮음 또는 참고다.

## 발견

| 심각도 | 위치 | 내용 | 근거 |
| --- | --- | --- | --- |
| 낮음 | `pkg/api/jsonrpc/methods_idx.go:133`, `:147` | `limit`, `fullTransactions`는 `null`을 받지만 OpenRPC 설명은 nullable이 아니다. `after`와 선택자만 nullable이다. | 코드, `"limit":null` 호출이 성공한다 |
| 낮음 | `pkg/app/rpc_idx_test.go:169`, `:185` | 목록 비교는 sender 주소만 한다. recipient만인 주소와 v1 `getTransactionsByAddress`는 비교하지 않는다. | 코드 |
| 낮음 | `methods_idx.go:325`, `model_read.go:186`, `:200` | 방어 검사 몇 줄은 지워도 시험이 통과한다. 다른 해시의 트랜잭션, nil 항목, receipt 개수 불일치를 만드는 시험이 없다. | 변이 24건 중 20건 검출 |
| 참고 | `methods_idx.go:276`, `model_read.go:178` | snapshot이 없는 저장소에서 트랜잭션을 읽은 뒤 rollback되면 receipt가 없는 것으로 본다. 되돌려진 트랜잭션을 `gasPrice` 없이 답할 수 있다. 설계의 "없는 receipt" 규칙과 같다. | 코드 |
| 참고 | `methods_idx.go:276` | index가 저장소에 없는 해시를 계속 가리키면 그 페이지는 계속 `-32603`이다. `nextCursor`를 받을 수 없다. GraphQL도 오류를 답한다. | 두 driver에서 확인 |
| 참고 | `pkg/storage/page.go` | Pebble은 같은 주소의 오름차순 cursor를 `after`로 받아 빈 페이지를 답한다. PostgreSQL은 `-32602`다. 이번 변경 전부터의 저장소 동작이다. | 두 driver에서 확인 |

## 확인한 것

- `go test ./pkg/api/jsonrpc`, `go test ./pkg/app -run TestRPCIdx`(시험 0.4초)가 통과했다. PostgreSQL의 `TestRPCIdx`도 통과했다.
- `go test -overlay` 임시 시험으로 두 driver를 확인했다. `limit` 표기, block 0, 64비트를 넘는 값, 최대 timestamp, 빈 PostgreSQL 저장소, 일부가 없는 batch 읽기, 페이지 사이의 index 추가를 봤다. 중복이나 누락은 없었다.
- 일부 receipt가 없어도 두 driver의 `GetReceipts`는 나머지를 준다.
- v1의 메서드 이름 목록과 `rpc.discover` 문서는 HEAD와 해시가 같다.
- `-32053`은 다른 곳에서 쓰지 않는다. 오류 코드 표와 `docs/API.md`에 있다.
- `model_read.go`와 시험은 `rpc-eth`의 파일과 SHA-256이 같다.
- `docs/API.md`, `CLAUDE.md`, `progress-7c.md`는 코드와 맞는다. `check_docs.py`, `git diff --check`, `gofmt -l pkg`가 통과했다.

## 확인하지 않은 것

- `-race`, lint, `check-ast`, 전체 시험은 다시 돌리지 않았다.
- 읽는 중의 실제 rollback은 만들지 않았다. 시험의 가짜 저장소와 코드로 판단했다.
- execution mode, declared mode로 색인한 저장소는 실행으로 확인하지 않았다.
