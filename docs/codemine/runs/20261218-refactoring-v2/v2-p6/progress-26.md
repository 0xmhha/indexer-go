# V2-P6 26: 저장소 실패 문구 고정 (1부, GraphQL과 REST)

## 목표

저장소 실패와 서버 쪽 원인은 GraphQL과 REST에 고정 문구로 답한다. 원인은 서버 로그에 남긴다. 직접 쓴 문구는 바꾸지 않는다.

## 설계

### 표시는 원천에서 한다

`port.StoreError`가 원인을 감싼다. `Error()`는 원문 그대로다. 그래서 로그와 `opsguard.Classify`는 전처럼 동작한다.

| 드라이버 | 표시하는 지점 |
| --- | --- |
| Pebble | `kv(ctx)`의 reader, writer, batch, iterator. snapshot의 `get`과 iterator. block 커밋, `commitBatch`, `Flush`, `Compact`, `DeleteByPrefix` |
| PostgreSQL | pool, transaction, rows, row, batch. 예약한 reader 연결. `conn.BeginTx`로 시작하는 실행 조회 |

표시하지 않는 것은 다음과 같다.

- `pebble.ErrNotFound`, `pgx.ErrNoRows`, `pgx.ErrTxClosed`, context 오류
- port의 sentinel. 닫힌 Pebble 저장소는 `port.ErrClosed`를 돌려주므로 문구가 그대로 나간다.
- 시작할 때 쓰는 연결(schema 생성, pool 생성)
- 메모리 batch의 `Set`과 `Delete`. 커밋에서 표시한다.

### 문구 판정

`internal/publicerror`가 판정한다.

- chain에 `StoreError`나 `model.DecodeError`가 있으면 `internal error`다.
- 그 밖에는 chain의 모든 고리가 허용 목록에 있어야 원문을 답한다. 허용하는 것은 이 모듈, `errors`, `fmt`, `context`, `strconv`, graphql-go, 노드가 답한 `rpc.Error`, `ethereum.NotFound`다.
- `FixedText()`를 가진 타입은 자기 문구를 쓴다. `rpcproxy.NodeError`와 검증 오류가 여기에 든다.
- 호출자의 입력에 관한 라이브러리 오류는 해석하는 자리에서 `publicerror.Input`으로 감싼다.
- 문구를 새로 쓰는 경우는 `publicerror.Described`를 쓴다. 원인은 `Unwrap`으로 남는다.

GraphQL은 `executeParsed` 한 곳에서 적용한다. 구독은 오류를 쓰는 자리에서, REST는 500 본문에서 적용한다. 거절한 오류는 GraphQL path와 함께 한 번 기록한다. 로그의 URL은 `internal/urlredact`로 줄인다.

## 거절된 오류의 분류

`Allowed`가 거절한 chain을 기록하도록 바꾼 사본에서 전체 테스트를 돌렸다. 인자 동작 테스트는 resolver를 직접 호출한다. 그래서 테스트에 판정을 임시로 끼워 따로 돌렸다.

| 종류 | 위치 | 결정 |
| --- | --- | --- |
| `failed to parse provided ABI` (`json.SyntaxError`) | `rpcproxy` 컨트랙트 호출 | 입력이다. `Input`으로 감쌌다. |
| nil pointer panic (graphql-go가 회수한 것) | 저장소나 서비스를 비워 둔 테스트 | 고정 문구를 답한다. |
| 테스트가 일부러 만든 저장소 실패, 다른 라이브러리 오류 | 새 테스트 | 의도한 거절이다. |

인자 동작 테스트에서는 거절이 0건이었다. 기록 파일도 바뀌지 않았다.

테스트가 지나지 않는 경로는 코드를 읽고 감쌌다.

| 경로 | 결정 |
| --- | --- |
| 호출 파라미터 JSON, 변환, `Pack` | `Input` |
| 컨트랙트 등록의 ABI JSON과 parser 등록 | `Input` |
| 알림의 CEL compile, 비용 추정, program 생성 | `Input` |
| webhook과 Slack URL 해석, 목적지 검사의 URL 해석, request 생성 | `Input` |
| webhook과 Slack 전송 실패, webhook 확인 요청 | 설정한 URL의 scheme과 host, 실패 종류만 남긴 문구로 바꿨다. 해석한 주소는 로그에만 남는다. |
| email 전송 실패 | `publicerror.Text`를 쓴다. SMTP 서버의 답은 나가지 않는다. |
| 알림 이력에 저장하는 오류 문구 | `publicerror.Text`를 쓴다. |
| `dexOrderBook`의 `reconciliation.error` | 오류가 아니라 데이터로 나간다. `publicerror.Text`를 적용했다. |

`internal/abi`의 `LoadABI` 오류는 GraphQL 응답에 닿지 않는다. GraphQL에서는 시작할 때만 호출한다. 컨트랙트 검증의 문구는 `internal/verification`의 규칙을 그대로 쓴다.

## 지시와 다르게 한 것

- `model.DecodeError`를 추가했다. 풀 수 없는 저장 행은 드라이버 오류가 아니라서 표시 지점을 지나지 않는다.
- `publicerror.Described`를 추가했다. 알림 전송 실패 문구에 필요했다.
- `scripts/check_ast_boundaries.py`의 `kernel`에 `internal/publicerror`와 `internal/urlredact`를 넣었다. 새 패키지를 분류해야 검사가 통과한다. baseline은 한 줄 줄었다.
- 닫힌 Pebble은 sentinel을 답한다. 그래서 어댑터 테스트는 `errorfs`로 읽기 실패를 만든다.

## RED

새 테스트는 구현 전에 모두 실패했다. 어댑터 테스트는 표시되지 않은 드라이버 오류를 Pebble 204건, PostgreSQL 340건 찾았다. `pkg/api`의 테스트는 고정 문구를 받지 못했고, GraphQL의 입력 해석 테스트는 `internal error`를 받았다.

## 성능

100행 목록과 단건 조회를 변경 전후로 측정했다. 지연 시간은 같은 머신의 다른 작업 때문에 편차가 커서 비교하지 않는다. 할당은 반복마다 같았다.

| 벤치마크 | 전 | 후 |
| --- | --- | --- |
| Pebble 단건 조회 | 1 allocs, 8 B | 1 allocs, 8 B |
| Pebble 100행 조회 | 822 allocs | 822 allocs |
| PostgreSQL 단건 조회 | 10 allocs, 476 B | 11 allocs, 492 B |
| PostgreSQL 100행 조회 | 1421 allocs | 1422 allocs |

PostgreSQL의 1 alloc은 row를 감싸는 값이다. 첫 구현은 행마다 1 alloc이 늘었다. `errors.As`의 대상 변수가 성공 경로에서도 할당됐기 때문이다. 성공이면 먼저 반환하도록 고쳤다. 벤치마크 코드는 남기지 않았다.

## 검증

| 검사 | 결과 |
| --- | --- |
| `gofmt -l`, `go build ./...`, `go vet ./...` | 통과 |
| 바꾼 패키지의 `go test -race -count=1` (`pkg/storage` 포함) | 통과 |
| 전체 `go test -p 4 ./...` (거절 기록을 켠 사본) | 통과 |
| PostgreSQL: `pkg/storage/postgres`, `pkg/api` | 통과 |
| PostgreSQL: `x/stablenet/bundle` | 통과 |
| PostgreSQL: `pkg/app` 중 API, snapshot, GraphQL, 알림, 구독, `MatchesPebble`, `RuntimeState` | 통과 |
| `make lint` (go1.26.8) | 0 issues |
| `make check-ast` | 새 위반 0건 |
| `scripts/check_docs.py`, `git diff --check` | 통과 |

첫 PostgreSQL 전체 실행은 다른 테스트와 함께 돌려 부하가 컸다. `pkg/storage/postgres`와 `pkg/app`이 20분 제한을 넘었고 `pkg/api` 2건이 migration 시간 초과로 실패했다. 다시 돌린 `postgres`(884초)와 `pkg/api`는 통과했다. `pkg/app`의 PostgreSQL 전체는 끝까지 확인하지 못했다. 새 동시성 로직은 없어 200회 반복은 돌리지 않았다.

## 확인하지 않은 것

- REST의 500 본문 경로는 테스트가 없다. REST의 저장소 실패는 GraphQL 응답 본문으로 확인했다.
- 메일 서버를 띄운 전송 실패는 테스트하지 않았다.
- HEAD 서버를 따로 띄워 응답을 비교하지 않았다. 거절 기록과 golden, 인자 동작 기록으로 대신했다.
- 기존 알림 이력에 저장된 문구는 바꾸지 않는다.

## 검토하며 고친 것

- 한 요청이 남기는 거절 로그는 10건까지다. 넘는 수는 한 줄로 남긴다(`maxLoggedErrors`).

## 리뷰 반영 ([review-26](review-26.md))

| 지적 | 처리 |
| --- | --- |
| 1 | 알림 문구와 로그의 URL은 scheme과 host만 남긴다. |
| 2 | 바꾸지 않았다. resolver의 로그에는 조회 대상 필드가 있다. 두 기록을 하나로 합치는 일은 별도 작업이다. |
| 3 | 전송이 최종 실패하면 warn 로그에 원인을 남긴다. |
| 4 | 저장된 숫자를 풀지 못한 오류를 `model.DecodeError`로 표시한다. |
| 5 | `Allowed`의 주석을 좁혔다. |
| 6 | 인증서를 받아들이지 않은 실패는 `the certificate was not accepted`로 답한다. |
| 7 | 바꾸지 않았다. |

살아남은 변경 가운데 모델 해석, email 문구, 실패 사유의 테스트를 더했다. PostgreSQL의 표시 일부는 테스트가 확인하지 않는다. 표시가 없어도 드라이버의 오류 타입은 허용 목록에 없어 고정 문구가 된다.
