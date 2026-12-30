# V2-P5 진행: P5-10 앞 절반, 확장 원장

## 만든 것

- 코어 migration 27이 `schema_extension_migrations`를 만든다.
- `postgres.Options`에 `Extensions`, `OwnedPrefixes`, `Logger`를 더했다. 원장 검사와 적용은 `pkg/storage/postgres/extensions.go`에 있다.
- 아직 확장을 등록하는 운영 코드는 없다. 원장은 비어 있다. 선언 표와 새 포트도 없다.
- 저장소의 공개 메서드 목록과 다른 게이트의 예외 목록은 그대로다.

## 동작

1. 등록이 잘못되면 DB에 연결하기 전에 거절한다.
2. 코어 migration을 먼저 커밋한다. 읽기 전용은 버전만 본다.
3. 등록한 네임스페이스와 기록된 네임스페이스를 모두 검사한다. 하나라도 거절이면 어느 확장도 적용하지 않는다.
4. 네임스페이스와 번호 순서로 적용한다. 하나가 트랜잭션 하나다. 락을 다시 잡고 원장을 다시 읽어 같은 검사를 반복한다.

## 결정과 이유

| 결정 | 이유 |
| --- | --- |
| 체크섬은 문장마다 길이를 앞에 붙인 SHA-256이다 | 서로 다른 문장 목록이 같은 바이트가 되지 않는다 |
| 원장에 번호가 비어 있으면 거절한다 | 뒤 번호가 적용된 DB에 앞 번호를 넣지 않는다 |
| 읽기 전용은 다른 내용을 먼저 알리고 미적용을 나중에 알린다 | 체크섬 차이는 색인 프로세스를 띄워도 풀리지 않는다 |
| 적용 트랜잭션은 `read committed`로 고정한다 | DB 기본값이 더 높으면 락을 기다리기 전의 원장을 본다 |
| 코어 표 이름은 migration 본문에서 읽는다 | DB 없이 거절해야 한다. 실제 schema의 표와 view가 모두 거절되는지 테스트한다 |
| 네임스페이스의 표는 `<ns>`와 `<ns>_`로 시작하는 이름이다 | `ext_a`가 `ext_ab`를 갖지 않는다 |
| 적용 뒤에 표의 목록과 undo 추적만 검사한다 | 값싸고 확실한 것만 본다. 아래 한계를 둔다 |
| 코어 표의 파티션은 검사에서 뺀다 | 실행 중인 writer가 파티션을 더한다. 그 커밋이 검사에 보인다 |
| 지운 표의 `undo_by_height`, `undo_log` 기록이 남으면 거절한다. 같은 이름으로 다시 만들어도 같다 | 남으면 다음 rollback이 실패하거나 옛 행을 새 표에 넣는다 |
| 트랜잭션을 끝내는 문장은 오류로 만든다 | 원장에 기록하지 않는다. 이미 커밋한 것은 남는다 |
| 소유 접두사 `declared_`는 `declared.TablePrefix`다 | `internal/executionops`도 쓰기로 연다. `pkg/app`에만 두면 이 도구가 선언 표가 있는 DB를 거절한다 |
| `pkg/app`의 열기는 `postgresOptions` 한 곳이 접두사를 준다 | 색인, API, MCP, reindex가 같은 값을 쓴다 |

`resume-check`는 저장소를 열지 않는다. `cmd/indexer-inspect`는 읽기 전용이라 모르는 네임스페이스가 있어도 열린다. 로거를 주지 않아 경고는 나오지 않는다. `internal/executionops`도 로거가 없다.

## 검사의 한계

- 다른 표의 행이나 컬럼을 바꾸는 문장은 잡지 못한다.
- view, 함수, 다른 schema의 객체, 세션 설정(`SET`)은 검사하지 않는다.
- 다른 네임스페이스의 이름이 `<ns>_`로 시작하면 두 확장의 표를 구분하지 못한다. 선언 표 `a`와 `a_b`가 그렇다. DDL은 엔진이 만들므로 지금 형태에서는 겹치지 않는다.
- 다른 프로세스가 코어 파티션이 아닌 표를 같은 schema에 만들면 그 migration이 거절된다. 다시 시작하면 된다.

## 다른 목록

- `ClearChainData`의 `schemaTables`, 부트스트랩의 빈 schema 검사, `undo_test.go`의 `untracked`, `pkg/app/testdb_test.go`의 `pgDumpSkipped`에 원장을 더했다.
- 이전 schema를 재현하는 테스트 도우미 `restoreExecutionV16`과 migration 26의 되돌리기 테스트는 원장 되돌리기 SQL을 먼저 실행한다.

## RED와 GREEN

- RED: 타입과 빈 함수만 둔 상태에서 새 테스트가 동작으로 실패했다. 예: `An error is expected but got nil`, `Condition never satisfied`, 거절 대신 연결 오류.
- 이때 패키지가 10분 시간 제한에 걸렸다. 실패한 테스트가 블록 트랜잭션을 연 채 끝나 `Close`가 기다렸다. 테스트 도우미를 고쳤다. 부트스트랩과 되돌리기 SQL 테스트는 RED에서 결과가 나오지 않았다.
- `pkg/app`의 접두사 테스트는 접두사를 바꾼 overlay에서 실패했다.
- GREEN: 새 테스트가 모두 통과했다. `pkg/app`은 PostgreSQL에서 관련 테스트를, Pebble에서 `-short` 전체를 통과했다. `cmd/cli`는 PostgreSQL에서 통과했다.
- `pkg/storage/postgres` 전체 실행에서 두 건이 실패했다. 하나는 새 테스트의 잘못이라 고치고 다시 통과시켰다. 다른 하나 `TestQueuedSiteRoundTrips`는 바꾸기 전에도 같게 실패했다. 보유자 기록이 존재 확인 조회를 없애 왕복이 5회에서 3회로 줄었는데 기댓값이 그대로였다. 3회로 고쳤다.

## 코드를 망가뜨려 본 결과

`go test -overlay`로 28가지를 바꿨다. 25가지는 처음부터 테스트가 실패했다. 2가지는 컴파일되지 않아 형태를 바꿔 다시 실행했고 테스트가 실패했다. 살아남은 하나는 네임스페이스가 코어 표를 갖게 하는 변경이다. `capture` 네임스페이스로 `capture_records`를 지우는 테스트를 더해 실패하게 했다.

`internal/executionops`의 소유 접두사를 빼는 변경은 잡을 테스트가 없다.

## 확인하지 않은 것

- 전체 테스트와 `make test-race`는 돌리지 않았다.
- PostgreSQL 15에서는 돌리지 않았다. 16에서 확인했다.
- `cmd/execution-checkpoint`와 retention 도구는 선언 표가 있는 DB에서 실행해 보지 않았다.
- transaction pooler를 거친 적용은 확인하지 않았다.

## 뒤 절반에 넘기는 메모

- `declared.TableSchema.DDL()`의 문자열 하나를 `Statements`에 넣으면 된다. 인자가 없는 문장은 여러 명령을 담을 수 있다.
- 네임스페이스는 표 이름 `declared_<name>`이다. migration 이름과 문장이 바뀌면 시작이 거절된다. DDL을 만드는 코드를 고치면 기존 DB가 열리지 않으므로 출력 고정 테스트가 필요하다.
- 열이 바뀌는 재빌드는 새 번호의 migration이 필요하다. 앞 번호의 문장은 그대로 다시 만들 수 있어야 한다. 설정에서만 DDL을 계산하면 옛 문장을 알 수 없다.
- `reindex`와 `--clear-data`는 확장을 등록하지 않는다. 설정에 있는 선언 표도 dormant 경고에 나온다.
- 확장 표의 조인에는 `Options.Catalog`가 필요하다. 읽기 전용 프로세스도 같은 확장을 등록해야 미적용을 알 수 있다.
- 표를 지우고 다시 만드는 migration은 `undo_log`와 `undo_by_height`의 그 표 행을 먼저 지운다. 남기면 거절된다.
- 실행 모드의 되감기는 `undo_block`을 지나지 않는다. 실행 모드에서 선언 표를 쓰지 않는다는 결정을 코드로 지켜야 한다.

## 독립 검토 뒤에 고친 것

- 지운 표를 같은 이름으로 다시 만들면 남은 undo 기록을 검사하지 않던 것을 고쳤다. 다음 rollback이 실패할 수 있었다. `TestExtensionTableRebuilt`가 rollback까지 확인한다.
- 높이로 되돌리는 표는 `undo_height` 컬럼이 아니라 `undo_height_guard` 트리거로 알아본다.
- 코어 `Migrate`도 `read committed`로 고정했다. `TestMigrateReadsVersionUnderLock`이 확인한다.
