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
