# V2-P0-1: 안전망 보강

기준 main `1d6f8eed13d281355dd34e40d5e2e8302b3f622b`. 작업 보드는
[README](../README.md)다. 근거는 설계서 2.3, 4.2(5번), 7장 Phase 0과 검증서
1.2, 3장 Phase 0 행, 6.1이다.

## 1. 목적과 범위

리팩토링 전에 회귀를 잡는 장치 세 가지를 추가한다. 제품 코드는 고치지 않는다.
시험 파일과 기준선 기록만 만든다.

- 고루틴 누수 검사(`goleak.VerifyTestMain`)를 8개 패키지에 넣는다.
- 모든 선택 서비스를 연결한 GraphQL 스키마 스냅샷(`TestSchemaSnapshotFullOptions`)을 새로 고정한다.
- `tools/astgraph` 결합도 기준선을 문서로 기록한다.

범위 밖이다.

- `scripts/check_ast_boundaries.py`와 CI 연결은 Phase 1이 맡는다.
- `TestGoldenPostgresSnapshot`은 검증서 1.2에 있지만 Phase 3이 맡는다. 이 작업에 넣지 않는다.
- 기존 스냅샷(`pkg/app/testdata/api/graphql-schema.txt`)과 골든 기댓값은 바꾸지 않는다.
- 누수를 일으키는 제품 코드는 고치지 않는다. 그 수정은 P0-2(etherscan)와 P0-6(multichain, API 구독 서버)이 맡는다.

## 2. 확인한 현행 상태

현재 HEAD에서 직접 열어 확인했다. 이 샌드박스에서는 Go 모듈 캐시를 쓸 수 없어
`go test`를 돌리지 못했다. 아래는 모두 소스를 읽어 확인한 내용이다.

| 항목 | 확인한 내용 |
| --- | --- |
| goleak 누락 8개 | `pkg/app`(시험 파일 119개), `internal/multichain`(11), `pkg/storage`(36), `pkg/storage/postgres`(54), `pkg/chainfeed/ethpeer`(2), `internal/opsguard`(5), `pkg/api/jsonrpc`(16), `internal/api/etherscan`(2) 어디에도 `TestMain`과 `goleak` 참조가 없다. 8개 모두 내부 시험 패키지(`package app` 등)다. |
| 기존 패턴 | `pkg/fetch/goleak_test.go`, `internal/notifications/goleak_test.go` 등 `func TestMain(m *testing.M) { goleak.VerifyTestMain(m) }` 한 줄짜리 파일이다. |
| 스냅샷 사각지대 | `pkg/app/api_snapshot_test.go:69`가 `graphql.NewHandler(st, zap.NewNop())`를 호출한다. 이 호출은 옵션이 nil이라 `schemaModules`(`pkg/api/graphql/module.go:43-62`)의 `rpcproxy`, `notifications`, `dynamic contracts` 모듈이 빠진다. `HandlerOptions.Stream`도 비어 있다. |
| astgraph | `tools/astgraph`는 CI(`.github/workflows/ci.yml:88-93`)에서 lint만 돈다. 기준선 파일이 없다. `tools/astgraph/out/`은 `.gitignore`에 있다. |

Not confirmed 없음. 세 항목 모두 설계서 주장과 일치한다.

## 3. 항목별 작업

### 3.1 goleak 8개 패키지

- 결함: 위 표와 같다. 고루틴을 시작하는 패키지가 누수 검사 밖에 있다.
- 수정 방향: 패키지마다 `goleak_test.go`를 하나씩 추가한다. 내용은 기존 패턴과 같다.
  주석에 "refactoring plan R0-7"을 쓰지 않는다. 한 줄로 이유만 쓴다.
- 대상 파일(신규 8개):
  `pkg/app/goleak_test.go`, `internal/multichain/goleak_test.go`,
  `pkg/storage/goleak_test.go`, `pkg/storage/postgres/goleak_test.go`,
  `pkg/chainfeed/ethpeer/goleak_test.go`, `internal/opsguard/goleak_test.go`,
  `pkg/api/jsonrpc/goleak_test.go`, `internal/api/etherscan/goleak_test.go`.
- RED: 검사를 넣으면 실제 누수가 드러날 수 있다. 패키지마다 `go test ./<pkg>`를 돌려
  통과/실패를 기록한다. 실패하면 누수 고루틴의 최상위 함수를 `progress.md`에 적는다.
- 누수 처리 규칙:
  1. 제품 코드의 누수는 이 작업에서 고치지 않는다. 담당 작업이 이미 있으면
     (`internal/api/etherscan`은 P0-2, `internal/multichain`과 `pkg/app`의 API 구독 서버는 P0-6)
     그 작업이 끝난 뒤에 goleak 파일을 넣는다.
  2. 담당 작업이 없는 누수(시험 설정 문제)는 시험 쪽에서 닫는다. 닫을 수 없는 것만
     `goleak.IgnoreTopFunction("<함수>")`를 쓴다. 무시 항목마다 이유를 주석으로 적는다.
  3. 패키지 전체를 무시하는 옵션은 쓰지 않는다.
- GREEN: 8개 패키지 모두 `go test ./<pkg>`가 통과한다(PostgreSQL이 필요한 시험은 DSN이 없으면 Skip되므로
  `pkg/storage/postgres`는 `make test-postgres`에서도 통과해야 한다).
  `-race`를 붙인 실행도 한 번 통과한다.

### 3.2 `TestSchemaSnapshotFullOptions`

- 결함: 3장 표와 같다. 선택 서비스 모듈의 스키마가 바뀌어도 감지되지 않는다.
- 수정 방향: `pkg/app/api_snapshot_test.go`에 시험 하나를 더한다. 기존
  `TestSchemaSnapshot`의 직렬화 로직(`introspection`, `typeRef`, 줄 정렬)을 함수로 뽑아
  두 시험이 공유하게 한다. 이때 기존 시험의 출력이 한 글자도 달라지면 안 된다.
- 연결할 옵션(`graphql.HandlerOptions`): `RPCProxy`, `NotificationService`,
  `ContractRegistrationService`, `Stream`. 검증기는 `Schema.SetVerifier`가 따로 있으므로
  스키마 필드에는 영향이 없다. 영향이 없음을 읽은 결과로 `progress.md`에 적는다.
  각 옵션은 실물이 아니라 스키마를 만들 만큼만 동작하는 최소 구성으로 만든다
  (예: `notifications.Service`는 이미 있는 시험용 구현, `stream.Outbox`는 `OutboxBus` 또는 빈 구현).
  새 외부 패키지는 추가하지 않는다.
- 체인 확장: `pkg/app/chains_test.go`가 StableNet과 Arc 번들을 링크하므로 확장 필드도
  스냅샷에 들어간다. 이는 기존 시험과 같다.
- 스냅샷 파일: `pkg/app/testdata/api/graphql-schema-full.txt`(신규). 생성은
  `go test ./pkg/app -run '^TestSchemaSnapshotFullOptions$' -update`로 한다.
- RED: 스냅샷 파일이 없을 때 시험이 "missing snapshot; run with -update"로 실패하는 것을 확인한다.
  그 다음 `-update`로 만들고, 필드 하나를 일부러 바꿨을 때(예: 임시로 모듈 하나 제외) 실패하는 것도
  한 번 확인한 뒤 되돌린다.
- GREEN: 새 스냅샷이 기존 `graphql-schema.txt`의 상위 집합이다. 확인 방법은
  기존 파일의 모든 줄이 새 파일에 있는지 `comm -23`으로 검사하는 것이다. 차이는
  rpcproxy, notification, dynamic contract 모듈의 필드뿐이어야 한다.
  `git diff --stat`에서 기존 스냅샷 파일 변경이 0이다.

### 3.3 astgraph 결합도 기준선

- 결함: 결합도를 숫자로 고정한 기록이 없다.
- 수정 방향: 이 작업 폴더에 `baseline.md`를 만든다. 코드는 바꾸지 않는다.
  생성 절차는 `plan-audit.md`가 쓰는 절차와 같다.

```bash
(cd tools/astgraph && go run . -dir ../.. -out "$TMPDIR/astgraph")
ASTGRAPH="$TMPDIR/astgraph/graph.json" python3 tools/astgraph/metrics.py "$TMPDIR/astgraph/graph.json"
python3 tools/astgraph/coupling.py "$TMPDIR/astgraph/graph.json"
```

- `baseline.md`에 적을 것: 측정한 커밋 SHA, 패키지 수, 노드 수, 간선 수(종류별),
  순환 import 개수(0이어야 한다. 0이 아니면 목록), 패키지별 fan-in 상위 10개,
  `pkg/chains`, `pkg/core`, `x/*`, `internal/*` 사이의 import 간선 수.
  명령과 출력 요약도 적는다.
- 그래프 파일은 커밋하지 않는다(`tools/astgraph/out/`은 무시 대상이다).
  `$TMPDIR` 아래에 만든다.
- GREEN: `baseline.md`가 위 항목을 모두 갖는다. 같은 커밋에서 두 번 돌린 숫자가 같다.
- 한계: 이 기준선은 사람이 읽는 기록이다. 자동 게이트는 Phase 1의
  `scripts/check_ast_boundaries.py`가 맡는다.

## 4. 관련 불변 계약과 건드리면 안 되는 것

- INV-5: `pkg/fetch/writer_test.go`의 `BeginBlock` 호출자 검사를 건드리지 않는다.
- INV-7: `pkg/chains/coupling_test.go`, `pkg/storage/assembly_test.go`를 건드리지 않는다.
- 기존 스냅샷, 골든(`pkg/app/testdata/golden/*`), 포트 계약 시험을 고치지 않는다.
- 제품 코드 파일을 한 줄도 바꾸지 않는다. 바뀌어야 하면 멈추고 보고한다.

## 5. 다른 P0 작업과의 겹침

- 같은 디렉터리의 다른 파일을 P0-2, P0-3, P0-4, P0-6이 고친다. 이 작업은 신규 시험 파일만
  만들어 파일 겹침은 없다. `pkg/app/api_snapshot_test.go`는 이 작업만 고친다.
- 순서 의존이 있다. `internal/api/etherscan`, `internal/multichain`, `pkg/app`의 goleak은
  P0-2와 P0-6이 누수를 고친 뒤에야 통과한다. 병렬로 돌릴 때는 goleak 8개 중 이 세 곳을
  마지막 커밋으로 미루거나, 담당 작업 브랜치가 머지된 뒤 넣는다.
- `docs/CI.md`, 워크플로 파일은 바꾸지 않는다.

## 6. 검증 명령

```bash
go build ./... && go vet ./...
go test -count=1 ./pkg/app -run '^(TestSchemaSnapshot|TestSchemaSnapshotFullOptions|TestMethodsStayServed)$'
go test -count=1 ./internal/multichain ./pkg/storage ./pkg/chainfeed/ethpeer ./internal/opsguard ./pkg/api/jsonrpc ./internal/api/etherscan
make test-ci-short
```

- PostgreSQL: `pkg/storage/postgres`의 goleak 확인에 `make test-postgres`가 필요하다.
  일회용 컨테이너를 쓰는 기존 스크립트를 그대로 쓴다.
- `-count=200`은 이 작업에 해당하지 않는다. 새 동시성 코드가 없다.
- 보고할 증거: 패키지별 goleak 통과 여부, 무시 항목 목록과 이유, 스냅샷 줄 수(기존 대비).
