# 진행 6: `GET /version`

## 설계

- `pkg/api/version.go`가 응답을 만든다. `version`("1.0.0")과 `name`은 그대로 두고 `buildVersion`, `gitCommit`, `protocolVersions`, `defaultProtocolVersion`, `openrpcVersion`, `graphqlSchemaHash`, `chainProfile`, `enabledFeatures`를 더했다.
- 값이 없는 키는 뺀다. `"unknown"`은 쓰지 않는다. 켜진 기능이 없는 것은 `[]`, 모르는 것은 키 없음으로 구분한다.
- 빌드 정보는 이미 있던 `app.StartOptions.Build`를 `api.ServerOptions.Build`로 넘긴다. `cmd/cli`는 고치지 않았다. 빌드에 커밋이 없을 때의 값 `none`은 뺀다. `dev`는 그대로 답한다.
- 프로토콜 목록은 `pkg/api/jsonrpc/versions.go`의 `Protocols()` 한 곳에 있다. `/rpc/v2`를 더할 때 여기에 넣는다.
- `openrpcVersion`은 문서의 `openrpc` 값(1.3.2)이다. `info.version`(1.0.0)이 아니다.
- 스키마 출력기를 `pkg/app/api_snapshot_test.go`에서 `internal/api/schematext`로 옮겼다. 스냅샷 시험과 해시가 같은 코드를 쓴다. introspection은 스키마만 대상으로 실행하며 저장소 snapshot을 잡지 않는다.
- 해시는 체인의 GraphQL 핸들러를 만들 때 한 번 계산한다. REST 전용 핸들러는 계산하지 않는다.
- 체인 설명은 `api.ChainDescriptions`로 받는다. `pkg/app`의 `chainStores`가 구현한다.
- `node.role: api`는 저장된 기능 상태 중 `Active`인 것의 기능 이름을 읽는다. `records/<table>`은 `records` 하나로 모은다. 기록이 없으면 키를 뺀다.
- 읽기에 실패하면 200으로 답하고 키만 뺀다. 원인은 읽기마다 한 번 경고 로그에 남긴다.
- 응답 헤더는 `Content-Type: application/json`, `Cache-Control: no-store`다. 기능은 색인 프로세스를 다시 시작하면 바뀐다.

## 리뷰 반영 (review-6.md)

- `api` 역할의 읽기는 `pkg/app/feature_answer.go`의 `featureCache`가 맡는다. 답을 5초(`featureAnswerTTL`) 보관하고 실패도 보관한다. 읽기는 한 번에 하나다. 읽는 동안 다른 요청은 이전 답을 받고, 첫 답 전에는 그 읽기를 기다린다. 읽기 제한은 2초이며 요청의 취소와 무관하다. 시계는 주입한다.
- 예약 reader는 쓰지 않았다. `ReserveQueryReader`는 `role: all`에서만 켜지고, 기능 상태는 `QueryReader`로 읽을 수 없다. 제한한 단일 읽기로 충분하다. pool 연결은 많아야 1개다.
- `enabledFeatures`는 `Pipeline.Enabled()`(해석이 끝난 전체 집합)를 쓴다. `api` 역할은 저장 기록에 자기 order book을 더한다.
- 스키마 출력에 기본값, deprecation, `implements`, union 구성원을 더했다. 스냅샷 diff는 15줄이고 기존 줄 뒤에 덧붙인 것뿐이라 형식을 하나로 유지했다.
- 문서와 주석을 고쳤다. GraphQL을 끈 멀티체인의 해시 시험을 더했다.

## 계획과 다른 점

- `protocolVersions` 계열은 JSON-RPC를 제공할 때만 답한다(`ingest`, declared, `enable_jsonrpc: false`에는 없다).
- 지시에 없던 파일 `pkg/app/role_test.go`에 `api` 역할 시험을 더했다.
- `scripts/check_ast_boundaries.py`에 새 패키지 `internal/api/schematext`를 delivery context로 등록했다.
- `pkg/api/testdata/route-table.txt`에 `/chains/{id}/version` 8줄이 늘었다.

## RED

- `TestVersionNamesProtocols`: `expected: []interface {}{"v1"}`, `actual: <nil>`.
- `TestAPIProcessReusesItsRead`: `expected: 1`, `actual: 3`.
- `TestVersionNamesAFeatureWithoutABlockHandler`: 목록에 `dex.orderbook`이 없다(`does not contain "dex.orderbook"`).
- `TestOfNamesWhatClientsRelyOn`: `Query.items(..., limit: Int = 20, ...)` 등 기대한 줄이 없다.
- `TestVersionRequestsHoldOneConnection`(PostgreSQL, 보관을 뺀 상태): 대기 연결 `expected: 1`, `actual: 4`.
- `TestChainVersionWithoutGraphQL`(`if true`로 바꾼 상태): `should not contain "graphqlSchemaHash"`.

## 확인

- 해시 계산 시간(Apple M4): 기본 스키마는 약 5ms(`BenchmarkSchemaHash`, 8.7MB 할당). 모든 확장을 링크한 `pkg/app`에서는 약 9~10ms다. 같은 곳에서 스키마 조립은 1ms 미만이었다. 체인 핸들러를 만들 때 한 번만 든다.
- `gofmt -l`, `go build ./...`, `go vet ./...` 통과.
- `go test -race -count=1`: `internal/api/schematext`, `pkg/api`, `pkg/api/graphql`, `pkg/api/jsonrpc`, `pkg/feature/...` 통과.
- `-race -count=200 -run TestFeatureCache ./pkg/app`: `GOMAXPROCS=1`과 기본값 모두 통과.
- `go test -count=1 ./pkg/app` 전체 통과(351초).
- PostgreSQL(`scripts/test-postgres.sh`): `-run 'Version|StoredFeatures|FeatureCache|APIProcess|SchemaSnapshot' ./pkg/app` 통과.
- `make lint` 0건, `make check-ast` 신규 위반 0건, `scripts/check_docs.py` 오류 0건, `git diff --check` 통과.

## 확인하지 않은 것

- `pkg/app`의 `-race` 실행.
- PostgreSQL 전체 시험 묶음.

## 관찰

- 멀티체인 시험을 색인이 끝나기 전에 종료하면 PostgreSQL에서 goleak이 pgx 감시 goroutine 하나를 4번 중 1번꼴로 보고했다. 색인이 head에 닿은 뒤 종료하도록 시험을 고친 뒤 8번 모두 통과했다. 원인은 확인하지 않았다.
