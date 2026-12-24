# P3B-B2 진행 기록: 질의 실행기

브랜치 `feat/query-executor`, 기준 main `da70652f`. 대상은 [계획](plan.md) 5장의 실행기와 실행 규칙이다. 소비자(B3)는 만들지 않았다.

## 설계

### 포트

- `port.RelationalReader`는 선택 포트다. 메서드는 `QueryRows(ctx, query.Spec) (rows, next, err)` 하나다.
- 행은 `[]port.RelationalValue`이고 순서는 `Spec.Select`를 따른다. 값은 `Null`, `Int`, `Bytes`, `Numeric`(`*big.Int`), `Bool` 필드로 읽는다. 어느 필드가 유효한지는 카탈로그의 컬럼 타입이 정한다.
- `port.ErrQueryTimeout`을 더했다. 표준 `errors.New` 값이라 `publicerror`가 문구를 그대로 둔다.
- `port`가 `pkg/query`를 import한다. `TestPortsImportNoImplementation`의 허용 목록에 `pkg/query`만 더했고, `TestQueryPackageUsesOnlyStandardLibrary`가 그 패키지가 표준 라이브러리만 쓰는지 확인한다. `check_ast_boundaries.py`는 `pkg/query`를 persistence에서 kernel로 옮겼다. kernel은 다른 패키지를 import할 수 없으므로 규칙은 더 엄격해진다.
- 카탈로그는 `postgres.Options.Catalog`로 받는다. 비어 있으면 `Open`이 `query.CoreCatalog()`를 새로 만든다. `pkg/app`은 고치지 않았다.

### 실행

| 상황 | 동작 |
| --- | --- |
| 스냅샷 밖 | 슬롯, 연결, 읽기 전용 트랜잭션, `set_config`, 질의, 롤백 순서다 |
| 스냅샷 안 | 스냅샷의 gate, 이전 시간 제한 읽기, savepoint, 질의, 복원, release 순서다 |
| 블록 트랜잭션 안 | `port.ErrInvalidData`로 거절한다. 쓰기가 큐에 남아 있고, 느린 목록이 writer를 붙잡는다 |
| 실행 모드, 스냅샷 밖 | `REPEATABLE READ`로 열고 `ReadSnapshot`과 같은 되감기 검사(`admitExecutionRead`)를 거친다 |

- 시간 제한은 `min(2s, 남은 시간 - 50ms, 이미 걸린 제한)`이다. 운영자가 더 짧게 정한 값은 늘리지 않는다. 질의 직전에 계산한다. 10ms보다 작으면 문장을 보내지 않고 `context.DeadlineExceeded`를 답한다.
- 57014는 제한 시간만큼 실행한 문장일 때만 `port.ErrQueryTimeout`이다. 그보다 이른 57014는 관리자의 취소이므로 저장소 오류로 남는다. 오류 문구는 `lc_messages`에 따라 달라져 쓰지 않았다. 타임아웃 오류에는 드라이버 오류를 붙이지 않는다. 그래서 `opsguard.Classify`가 분류할 SQLSTATE가 없다.
- 컨텍스트가 끝났으면 원인이 무엇이든 컨텍스트 오류를 답한다.
- 스냅샷 밖의 조회는 API의 예약 연결을 쓰지 않는다. 최대 2초짜리 질의가 짧은 읽기용 연결을 차지하면 안 된다. 스냅샷은 예약 연결을 먼저 쓰므로, 스냅샷 안의 조회는 그 연결을 최대 2초 쥘 수 있다.
- savepoint는 시간 초과와 질의 오류에서 스냅샷을 지킨다. 문장을 실행하는 중에 컨텍스트가 끝나면 pgx가 연결을 닫으므로 스냅샷도 끝난다. 스냅샷의 다른 읽기도 같다.

### 역할

스토어는 `Options.ReadOnly`로 역할을 안다. `pkg/app`이 `node.role: api`일 때만 읽기 전용으로 연다. 읽기 전용이면 `max(1, min(max_conns/2, 4))`개, 아니면 1개다.

### 세마포어와 연결의 순서

`relationalGate`는 관계형 조회가 풀에서 가져가는 연결 수를 제한한다. 연결이 새로 필요한 조회만 거친다. 슬롯을 먼저 얻고 연결을 얻는다.

스냅샷 안의 조회는 스냅샷의 연결을 쓴다. 연결이 늘지 않으므로 슬롯을 기다리지 않는다. 그래서 연결을 쥔 채 슬롯을 기다리는 호출자가 없고, 세마포어와 풀은 서로를 기다릴 수 없다. 동시에 실행되는 스냅샷 안의 조회는 스냅샷 수, 곧 연결 수를 넘지 못한다.

처음에는 스냅샷 안의 조회도 슬롯을 기다렸다. 그러면 교착하므로 스냅샷에 슬롯을 양보하는 규칙과 고루틴이 필요했고, 스냅샷이 연결을 쥔 채 기다려 다른 읽기가 밀렸다. 얻는 것이 없어 없앴다.

## 계획과 다른 점

| 항목 | 내용 |
| --- | --- |
| 세마포어의 범위 | 스냅샷 안의 조회는 거치지 않는다. 이미 연결을 쥐고 있어서 기다리게 하면 교착과 지연만 생긴다 |
| `pkg/query`의 계층 | persistence에서 kernel로 옮겼다 |
| 기존 파일 | `exec_read.go`의 되감기 검사를 `admitExecutionRead`로 뺐다. `publicationFixture`에서 `publicationBlock`을 뺐다 |

## RED

스냅샷 안의 조회도 순수 세마포어를 기다리게 하면 `TestRelationalReaderSnapshotsHoldEveryConnection`이 교착으로 실패했다.

```text
--- FAIL: TestRelationalReaderSnapshotsHoldEveryConnection (11.19s)
    postgres: relational read: context deadline exceeded   (max_conns 1)
```

저장소 테스트를 먼저 썼을 때의 실패는 컴파일 오류다.

```text
s.QueryRows undefined (type *Store has no field or method QueryRows)
```

## 확인한 한계

실행 모드에서는 API의 질의가 모두 스냅샷 안에서 실행된다. 그래서 세마포어는 그 조회를 제한하지 않는다. 제한해도 스냅샷이 이미 쥔 연결은 돌아오지 않는다.

느린 스냅샷이 연결 수보다 많이 몰리면 다른 읽기가 연결을 기다린다. 스냅샷 읽기 전체의 성질이다. 별도 리뷰에서 기한 없는 느린 스냅샷 50개를 돌렸을 때 writer 일곱 개는 22ms, 게시는 2.02초에 끝났고, 일반 읽기 하나는 85.9초 걸렸다. GraphQL 질의는 12초 제한이 있어 그 전에 끝난다. 관계형 조회는 문장마다 2초 상한이 있다. `TestPool4NonStarvationUnderQueryEngine`은 스냅샷 읽기 2개와 밖의 읽기 48개로 확인한다.

## 검사와 결과

| 검사 | 결과 |
| --- | --- |
| `GOMAXPROCS=1`, 기본값 `-race -count=200 -run RelationalGate` | 통과 |
| PostgreSQL `-race -count=8` (`Relational`, `QueryVisible`, `Pool4NonStarv`) | 통과, 53초 |
| `go test -race` `pkg/core/port`, `pkg/query`, `pkg/storage/postgres`(DB 없이) | 통과 |
| `pkg/chains`, `pkg/app`의 골든과 API 스냅샷 테스트 | 통과 |
| `gofmt`, `go build`, `go vet`, `make lint`(0 issues), `make check-ast`(새 위반 0) | 통과 |
| 경계 검사기의 단위 테스트, `check_docs.py`, `git diff --check` | 통과 |

`testdata/store-methods.txt`에 `QueryRows` 한 줄을 더했다. 의도한 변경이다.

## 확인하지 않은 것

- PostgreSQL 전체 모음과 `pkg/app`의 PostgreSQL 실행은 돌리지 않았다.
- 성능은 측정하지 않았다. 스냅샷 안에서는 문장이 질의 말고 다섯 개 더 오간다.
- 실행 모드에서 뷰가 없는 표(`address_transactions`, 전송 표)를 root로 읽었을 때 게시 전 행이 없는지는 테스트하지 않았다. 게시 트랜잭션에서만 쓴다고 읽었다.

## 리뷰 뒤 고친 것

- 운영자가 정한 더 짧은 `statement_timeout`을 2초로 늘렸다(재현). 이제 짧은 쪽을 쓴다.
- 제한을 트랜잭션을 열기 전에 계산했다. 질의 직전으로 옮겼다.
- 관리자가 취소한 문장은 시간 초과가 아니라 저장소 오류라는 테스트, 색인하는 프로세스가 연결을 하나만 쓴다는 테스트를 더했다.
