# V2-P6: 통계 query의 동시 실행 제한

## 결정과 이유

범위나 체인 전체의 블록 또는 기록을 읽는 query는 실행하는 동안 DB 연결 하나를 오래 잡는다. PostgreSQL 연결은 4개뿐이라 이런 query가 몇 개 겹치면 다른 요청이 기다린다. 그래서 체인마다 동시에 실행하는 수를 정한다.

- 설정은 `api.max_concurrent_statistics`, 기본 2다. `0`은 제한 없음, 음수는 설정 오류다. 환경 변수는 `INDEXER_API_MAX_CONCURRENT_STATISTICS`이고 명령줄 플래그는 없다.
- 자리는 GraphQL, REST, JSON-RPC가 함께 쓴다. 체인마다 저장소와 연결 풀이 따로 있으므로 자리도 따로 둔다.
- 자리는 query snapshot을 열기 전에 얻는다. 기다리는 요청은 DB 연결을 잡지 않는다.
- 요청 하나는 필드 수와 상관없이 자리 하나를 쓴다. JSON-RPC 배치는 호출마다 차례로 쓴다.
- 최대 5초 기다린다. 실행 시간 상한이 먼저 끝나면 시간 초과로 답한다.
- 게이트는 다른 API 보호 장치가 있는 `internal/api/middleware`에 있다. 체인 핸들러를 조립하는 `pkg/api`가 게이트를 만든다.

## 클라이언트가 보는 것

- GraphQL: `data` 없이 오류 1개, `extensions.code: RETRY_LATER`, `retryAfterMs: 2000`
- REST: 503, `Retry-After: 2`. 캐시하지 않는다.
- JSON-RPC: `-32062`(`ServerBusy`), `data.code: RETRY_LATER`, `data.retryAfterMs`. OpenRPC 문서에는 이 항목만 늘었다.
- GraphQL schema는 바뀌지 않았다.

## 대상 필드

| 필드 | 읽는 양 |
| --- | --- |
| `gasStats`, `addressGasStats`, `topAddressesByGasUsed`, `topAddressesByTxCount` | 범위의 모든 블록 |
| `topMiners` | 범위의 모든 높이 |
| `networkMetrics` | 시간 범위의 모든 블록 |
| `tokenBalances` | 처음부터 최신까지의 모든 블록 |
| `addressStats` | 주소의 트랜잭션 전체 |
| `feeDelegationStats`, `topFeePayers`, `feePayerStats` | 범위의 모든 블록 |
| `validatorStats`, `allValidatorStats`, `validatorSigningStats`, `allValidatorsSigningStats`, `validatorSigningActivity`, `validatorParticipation` | 서명 기록. 이름에 `Signing`이 있는 통계 둘은 제안 블록 수도 센다 |
| `epochs` | 모든 epoch 기록 |
| JSON-RPC `getValidatorSigningStats`, `getAllValidatorsSigningStats`, `getValidatorSigningActivity` | 위의 같은 값 |

행 수만 세는 `contracts`, `tokens`의 `totalCount`와 `tokenCount`, `userOperationCount`, `setCodeTransactionCount`, `moduleEventCount`, `transactionCount`는 넣지 않았다. 넣으면 긴 통계가 실행되는 동안 평범한 목록 화면까지 거절된다. 새 query 필드와 메서드는 `x/stablenet/bundle/statistics_test.go`의 목록에 넣어야 테스트가 통과한다.

## 단점과 남은 것

- 화면 하나가 통계 요청을 여러 개 동시에 보내면 일부가 5초 뒤 거절될 수 있다.
- GraphQL 실행기는 시간 상한에서 먼저 답한다. 리졸버가 아직 실행 중이어도 자리는 그때 풀린다.
- REST는 같은 요청을 하나로 합쳐 실행하므로 거절도 함께 받는다.
- 실행 시간 상한이 없으면 JSON-RPC 배치는 통계 호출마다 5초까지 기다릴 수 있다.
- 자리를 클라이언트별로 나누지 않는다. 한 클라이언트가 자리를 모두 쓰면 다른 클라이언트의 통계 query가 거절된다. 실행 시간 상한이 자리를 돌려받는 시간을 정한다.
- REST 요청은 클라이언트가 연결을 끊어도 자리를 기다렸다가 실행된다. 같은 요청을 합쳐 실행하기 때문이다.
- 통계 필드와 노드에 묻는 필드를 한 query에 함께 고르면 노드의 응답을 기다리는 동안에도 자리를 쓴다.
- `gasTipHistory`, `depositMintProposals`, `authorizedAccounts`는 시스템 컨트랙트 이벤트를 모두 읽지만 넣지 않았다. 거버넌스 이벤트라 수가 적다고 보았고 측정하지는 않았다.
- 체인이 다시 뜨면 게이트를 새로 만든다. 이전 요청이 남아 있으면 잠깐 상한을 넘을 수 있다.
- 표시하지 않았지만 큰 목록을 읽을 수 있는 것이 있다. 행 수를 세는 필드(PostgreSQL은 `count(*)`), `search`, `searchTokens`, 필터가 있는 `logs`, `transactionsByAddressFiltered`다.
- 메트릭은 추가하지 않았다. 거절은 Debug 로그로만 남는다.

## 테스트

새 테스트는 저장소가 진입을 알리고 풀어 줄 때까지 기다리는 방식이다. `sleep`으로 순서를 맞추지 않는다.

- `internal/api/middleware/statistics_test.go`
- `pkg/api/statistics_test.go`, `pkg/api/graphql/statistics_test.go`, `pkg/api/jsonrpc/statistics_test.go`
- `pkg/app/api_statistics_wiring_test.go`, `internal/config/statistics_test.go`
- `x/stablenet/bundle/statistics_test.go` (분류)

구현 전에는 게이트를 비워 둔 상태에서 새 테스트가 실패하는 것을 확인했다. 제한이 없을 때를 보는 테스트 2개는 이전 코드에서도 통과하므로 변경을 증명하지 않는다.

## 검증 결과

| 검사 | 결과 |
| --- | --- |
| `go build ./...`, `go vet`, `golangci-lint` | 통과, lint 0건 |
| `go test ./pkg/api/... ./internal/api/... ./internal/config ./cmd/... ./x/stablenet/... ./pkg/chains` | 통과 |
| `go test -short ./pkg/app` | 통과 |
| PostgreSQL `./pkg/app` (`ExecutionTime\|Snapshot\|JSONRPC\|Statistic\|TokenBalances`) | 통과 |
| 게이트 테스트 `-race -count=200` (`GOMAXPROCS=1`과 기본값) | 통과 |
| `make check-ast`, `scripts/check_docs.py` | 통과 |

## 확인하지 않은 것

- 실제 부하에서 기본값 2가 적절한지는 측정하지 않았다.
- StableNet 통계를 큰 체인에서 실행해 비용을 측정하지 않았다.
