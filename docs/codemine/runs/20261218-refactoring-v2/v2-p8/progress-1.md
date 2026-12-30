# P8-1 진행 기록: frontend 안내 뼈대

`docs/frontend/`에 README, CONCEPTS, CHEATSHEET, ERRORS를 썼다. Go 코드는 바꾸지 않았다.

## 쓴 것

- 새 문서 네 개. `docs/frontend/MIGRATION.md`는 그대로 두고 README의 목록에서 연결했다.
- `docs/API.md`: 코드를 확인하라던 두 문장(REST, JSON-RPC)을 안내 문서와 OpenRPC 문서 링크로 바꿨다.
- `docs/README.md`: 새 안내의 항목을 넣었다. 기존 `FRONTEND_MIGRATION.md` 항목은 이름만 바꿔 남겼다.
- `docs/FRONTEND_MIGRATION.md`: 새 안내 링크를 더했다. 제목은 그대로다.

## 결정과 이유

- 결정표의 "Phase 6 이후" 열은 뺐다. 계획에 적힌 경로가 이미 있거나(`/rpc/v2`, ws-ticket) 없는 이름(`/v2/rpc`)이기 때문이다.
- 열린 질문(추가 파일)은 CONCEPTS, CHEATSHEET, ERRORS를 나눠 두는 쪽으로 정해진 대로 했다.
- 새 문서는 한국어다. 기존 `MIGRATION.md`는 영어라서 README의 목록에 영어라고 적었다.
- 요청과 응답 예제 코드는 넣지 않았다. 실행해 확인한 예제가 없기 때문이다.

## 확인 방법

코드를 읽어 확인했고 서버를 띄워 요청을 보내지는 않았다.

| 서술 | 근거 |
| --- | --- |
| JSON-RPC 코드 | `pkg/api/jsonrpc/error_table.go` `ErrorTable`, `types.go` |
| v1의 not found 코드, `getBlock` 인자 | `pkg/api/jsonrpc/methods.go` |
| v1 결과 형식 | `pkg/api/jsonrpc/methods.go` `blockToJSON`, `transactionToJSON`, `receiptToJSON` |
| v2 결과 형식 | `pkg/core/model/jsonv2` package 설명 |
| GraphQL 값 형식 | `pkg/api/graphql/types.go`, `mappers.go`, 스키마 snapshot |
| GraphQL 코드 | `limits.go`, `request.go`, `execution_snapshot.go`, `arguments.go`, `verify_budget.go`, `resolvers_notification.go` |
| `executionCalls` 코드 | `internal/api/executioncalls/view.go` `Error` |
| 구독 코드와 close | `pkg/api/graphql/subscription.go`, `subscription_batch.go`, `connection_limit.go` |
| 1009 | `subscription.go` `SetReadLimit`, gorilla/websocket v1.5.0 `conn.go` |
| REST 상태 | `internal/api/rest/rest.go` |
| 인증, 티켓, 속도 제한 | `internal/api/middleware`, `docs/API.md` |
| 알림 스트림 | `pkg/api/subscription_stream.go`, `internal/notifications/streams.go` |
| reorg 이벤트 | `pkg/fetch/outbox.go` `reorgEvents`, `pkg/api/jsonrpc/filter_manager.go`, `schema_reorg.go` |
| `scannedThrough` | `pkg/api/graphql/unbounded_queries.go`, `docs/API.md` |
| 멀티체인 | `pkg/api/chains.go`, `docs/API.md` |
| 잔액 `0` | `pkg/api/graphql/resolvers_historical.go`, `pkg/storage/postgres/historical.go` `GetAddressBalance` |

## 숫자의 출처

| 값 | 파일과 기호 |
| --- | --- |
| 속도 제한 100/s, burst 200 | `internal/constants/constants.go` `DefaultRateLimitPerSecond`, `DefaultRateLimitBurst` |
| 깊이 15, 복잡도 5000, 실행 12초 | 같은 파일 `DefaultGraphQLMaxDepth`, `DefaultGraphQLMaxComplexity`, `DefaultGraphQLMaxExecutionTime` |
| `offset` 10,000, `limit` 10·100 | 같은 파일 `DefaultMaxOffset`, `DefaultPaginationLimit`, `DefaultMaxPaginationLimit` |
| `limit` 20·100 (`idx_listTransactions`) | `docs/API.md`의 `idx_*` 표 |
| 본문 1 MiB (GraphQL) | `pkg/api/graphql/request.go` `maxRequestBodyBytes` |
| 본문 2 MiB, 배치 100개 (JSON-RPC) | `pkg/api/jsonrpc/server.go` `maxRequestBodySize`, `maxBatchSize` |
| 스캔 10,000블록 | `pkg/api/graphql/unbounded_queries.go` `maxUnboundedScan` |
| 클라이언트 메시지 4 KiB | `subscription.go` `maxMessageSize`, `subscription_stream.go` `streamReadLimit` |
| 스트림 연결 4개, 대기열 1,024개·16 MiB | `internal/notifications/streams.go` `DefaultMaxStreamsPerOwner`, `streamBuffer`, `streamBufferBytes` |
| 티켓 30초 | `internal/api/middleware/ticket.go` `TicketTTL` |
| REST `max-age=1` | `internal/api/rest/rest.go` `cacheControl`, `DefaultCacheTTL` |
| 되돌리기 128블록 `pkg/storage/undo.go`, `pkg/storage/postgres/store.go` `UndoWindow` |

## 독립 검토

작성에 참여하지 않은 검토자가 문장마다 코드와 대조했다. 틀리거나 오해를 부르는 문장 16건을 고치고 빠진 내용 9건을 더했다. 영향이 컸던 것은 다음과 같다.

- `scannedThrough`를 이어 읽는 순서. 페이지를 다 읽기 전에 범위를 바꾸면 결과를 빠뜨린다(`pkg/api/graphql/resolvers.go` `normalizeBlockRange`).
- `payloadFormat`을 지정하지 않은 구독의 숫자 형식과 `newBlock.timestamp`의 뜻(`subscription.go`).
- `eth_getLogs`와 필터 메서드는 경로에 따라 형식이 다르다(`methods_logs.go`).
- 여러 구독을 재개할 때 구독마다 위치를 따로 기억해야 한다.
- 기록 없는 계정의 `addressBalance`가 genesis 잔액일 수 있다(`internal/storage/history/genesis.go`).

## 검증

- `python3 -B scripts/check_docs.py`: 오류 0건. 이 명령은 변경 범위를 주지 않으면 네 파일만 본다.
- 그래서 `check_docs.check`를 바꾸거나 새로 쓴 문서에 직접 실행했다. 오류 0건이다.
- `go test ./pkg/app -run 'Frontend'`: 통과.

## 확인하지 않은 것

- 실행 중인 서버에 요청을 보내 응답을 확인하지 않았다.
- StableNet과 Arc 확장이 더하는 조회의 오류와 값 형식은 다루지 않았다.
- Etherscan API(`/api`)와 MCP(`/mcp`)는 frontend 결정표에 넣지 않았다.
- v1의 블록·트랜잭션 밖 메서드의 결과 형식은 확인하지 않았다.
- `v2-p8/plan.md`의 P8-2 이후 항목은 다루지 않았다.
