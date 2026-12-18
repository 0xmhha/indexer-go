# V2-P0-7 progress

브랜치 `fix/jsonrpc-filter-caps`, 기준 `e2d565e`. push하지 않았다.

## 커밋

1. `feat: carry the client address in the request context` (`ClientIP`가 주소를 컨텍스트에 싣는다)
2. `fix: cap json-rpc filters per client and bound log filter size`
3. `feat: configure the json-rpc filter cap per client`
4. `docs: document json-rpc filter caps`

## RED 증거(구현 전, 단언 실패)

- 미들웨어: `TestClientIPCarriesAddressInContext` 세 케이스가 `Should be true: the context carries a client address`로 실패했다.
- 필터 상한(빈 구현으로 컴파일만 되게 한 뒤): `TestManagerCapsFiltersPerClient`, `TestManagerExpiryReturnsClientSlot`, `TestManagerFallbackBucket`가 `Expected error with "...too many active filters for this client"`로 실패했다.
  `TestCreateMethodsReturnLimitExceededPerClient`, `TestNoClientAddressUsesOneBucket`는 `Expected value not to be nil`로, `TestTrustedProxyClientsAreSeparate`는 `Should be true` 두 건으로 실패했다.
- 크기 상한: `TestLogFilterSizeCaps`의 `eth_newFilter`와 `eth_getLogs` 각각 토픽 5자리, 값 1,001개, 주소 1,001개 케이스 6건이 `Expected value not to be nil`로 실패했다. 경계값(4, 1,000, 1,000)은 통과한다.
- 설정: `TestAPIJSONRPCFilterCap`이 `default cap = 0, want 64`, `env cap = 8, want 16`, 비숫자 수용, 0과 -1 수용으로 실패했다.
- 전체 경로: `TestJSONRPCFilterCapPerClient`가 `expected -32060, actual 0` 두 건으로 실패했다.
- `pkg/api`의 `TestConfigValidateRequiresPositiveFilterCap`은 `Config` 필드와 검증을 먼저 넣은 뒤 썼으므로 RED를 보이지 않았다.

## 기존 시험 수정

- 전역 4,096개를 한 버킷에 채우는 시험 셋(`filter_manager_id_test.go`)은 클라이언트 상한을 `maxFilters`로 올려서 돌린다. 기댓값은 그대로다.
- 전역 상한을 먼저 검사한다. 두 상한이 같은 값일 때 전역 오류가 나오게 하려는 것이다.
- `internal/config`의 리터럴 `Config`/`APIConfig` 시험 네 곳에 `JSONRPC.MaxFiltersPerClient`를 채웠다. 0은 검증에서 거절하기 때문이다.

## 실행 결과

| 명령 | 결과 |
| --- | --- |
| `go build ./...`, `go vet ./...` | 통과 |
| `GOTOOLCHAIN=go1.26.8 make lint` | 0 issues |
| `go test -count=1 ./pkg/api/... ./internal/api/... ./internal/config/...` | 전부 ok |
| `go test -count=1 ./pkg/app -run 'TestSchemaSnapshot\|TestMethodsStayServed\|TestFrontendDocuments\|Config'` | ok |
| `GOMAXPROCS=1 go test -race -count=200` (새 jsonrpc 시험 8개) | ok 20.1s |
| 기본 GOMAXPROCS `-race -count=200` (같은 시험) | ok 24.5s |
| `-race -count=200` (`TestJSONRPCFilterCapPerClient`, `TestClientIPCarriesAddressInContext`) | ok |
| `go.mod`, `go.sum` 변경 | 0줄 |

## 남은 것과 한계

- 상한은 주소 기준이다. 리버스 프록시 뒤에서 `trusted_proxies`를 비우면 모든 클라이언트가 한 주소다.
- `eth_getLogs`의 크기 검증은 `blockHash` 조회(저장소 읽기) 뒤에 한다. 검증을 앞으로 옮기지 않았다.
- 필터 하나의 총 메모리, 조회 빈도(P0-4 검토 m5)는 범위 밖이다.
- `pkg/app` 전체와 PostgreSQL 시험은 돌리지 않았다.

## 검토 반영 (m1~m3, n1~n4)

`origin/main`(`5677f3b`)에 rebase한 뒤 고쳤다. push하지 않았다.

| 항목 | 조치 | RED 증거 |
| --- | --- | --- |
| m1 | `TestValidateInvalidLogLevel`, `TestValidateInvalidLogFormat` 리터럴에 `MaxFiltersPerClient: 64`를 넣고 오류 메시지가 로그 설정을 가리키는지 단언한다. 필터 상한 시험도 메시지를 단언한다. | 메시지 단언만 먼저 넣자 `"api.jsonrpc.max_filters_per_client must be positive" does not contain "log level"`(`log format`)로 실패했다. |
| m2 | `docs/CONFIG.md`에 주소 하나 기준이라 IPv6 /64처럼 주소가 많은 클라이언트는 전역 4,096개를 채울 수 있다는 문장을 더했다. | 문서 |
| m3 | `TestClientCapSameClientCreateRemoveExpire`(같은 클라이언트 16 고루틴, 중복 제거, 만료 정리 동시 실행, 끝에 두 맵 비어 있음)와 `TestMultichainRPCAppliesFilterCapPerClient`(`/chains/a/rpc`)를 더했다. | 감소 코드를 빼면 `Should be empty, but was map[192.0.2.1:4]`. `chains.go`의 `SetMaxFiltersPerClient` 호출을 빼면 `expected -32060, actual 0`. 둘 다 복구했다. |
| n1 | `TestEthNewFilterAtCapReturnsLimitExceeded`가 클라이언트 64개에 상한 미만(64개)씩 흩어 전역 4,096개를 채우고, 새 클라이언트의 생성이 전역 상한 메시지로 거절되는지 본다. | 전역 검사를 빼면 `Expected value not to be nil`. 복구했다. |
| n2 | `eth_getLogs`가 주소·토픽을 먼저 파싱하고 크기를 검사한 뒤 blockHash 조회와 제네시스 단축 경로로 간다. | `TestGetLogsOversizedFilterWinsOverBlockHashShortcuts`가 unknown은 `-32603`, genesis는 오류 없음으로 실패했다. |
| n3 | `filter_limits.go` 주석을 go-ethereum의 `maxTopics`/`maxSubTopics`와 `ethconfig.LogQueryLimit` 기준으로 고쳤다. | 주석 |
| n4 | 변수 `cap`을 `limit`로 바꿨다. 만료 시험은 `LastPollAt`을 직접 당기고 `cleanup()`을 부르게 해 `time.Sleep`을 없앴다. 운영 API 변경은 없다. | 해당 없음 |

### 실행 결과

| 명령 | 결과 |
| --- | --- |
| `go build ./...`, `go vet ./...` | 통과 |
| `GOTOOLCHAIN=go1.26.8 make lint` | 0 issues |
| `go test -count=1 ./pkg/api/... ./internal/api/... ./internal/config/...` | 전부 ok |
| `go test -count=1 ./pkg/app -run 'TestSchemaSnapshot\|TestMethodsStayServed\|TestFrontendDocuments\|Config'` | ok |
| `GOMAXPROCS=1 go test -race -count=200` (새 동시성 시험 셋) | ok 22.6s |
| 기본 GOMAXPROCS `-race -count=200` (같은 시험 셋) | ok 3.5s |
| `-race -count=200` `TestMultichainRPCAppliesFilterCapPerClient` | ok |
