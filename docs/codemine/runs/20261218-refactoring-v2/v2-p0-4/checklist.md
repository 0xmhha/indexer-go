# V2-P0-4 checklist

항목 하나가 커밋 하나 크기다. 커밋은 영어 Conventional Commits로 쓴다.
RED 시험을 먼저 쓰고 실제로 실패하는 출력을 `progress.md`에 붙인 뒤 수정한다.

## 공용 LRU

- [ ] `internal/lru` 시험(제거 순서, 용량 상한, 동시 접근)을 쓰고 RED(패키지 없음이 아니라 빈 구현의 단언 실패)를 확인한다.
- [ ] `lru.Cache`를 구현한다. (`feat: add bounded lru cache`)

## GraphQL

- [ ] `TestQueryCostFragmentDAGIsLinear`와 `TestQueryCostFragmentMemoMatchesNaive`를 쓰고 RED를 확인한다.
- [ ] `costWalker`에 fragment 메모를 넣는다. 순환으로 잘린 결과는 저장하지 않는다. (`fix: memoize fragment cost in graphql query limits`)
- [ ] `TestHandlerRejectsFragmentBombQuickly`가 HTTP 경로에서 10ms 안에 `QUERY_TOO_COMPLEX`를 주는지 확인한다.
- [ ] 본문 크기 시험 셋을 쓰고 RED를 확인한다.
- [ ] `MaxBytesReader`(1 MiB), 읽기 오류 항상 확인, 413 응답을 구현한다. (`fix: limit graphql request body size`)
- [ ] 리졸버 기본 페이지 크기를 `grep`으로 조사해 `pageDefaults` 근거(파일:줄)를 `progress.md`에 적는다.
- [ ] 기본 페이지 크기 시험 셋을 쓰고 RED를 확인한다.
- [ ] `QueryCostForSchema`를 구현하고 `checkDocumentLimits`가 쓰게 한다. `QueryCost`는 그대로 둔다. (`fix: count default page size in graphql complexity`)
- [ ] `TestFrontendDocuments`와 스키마 스냅샷이 그대로 통과하는지 확인한다.

## JSON-RPC

- [ ] `eth_getLogs` 범위와 행 상한 시험 셋을 쓰고 RED를 확인한다.
- [ ] 조각 읽기와 `LimitExceeded`(-32060)를 구현하고 `eth_getFilterLogs`와 공용으로 쓴다. (`fix: bound eth_getLogs block range and result rows`)
- [ ] 배치 차감, 클라이언트 종료 시험을 쓰고 RED를 확인한다.
- [ ] `middleware`의 charger와 `handleBatchRequest` 차감, `ctx.Err()` 확인을 구현한다. (`fix: charge rate limit per batch item`)
- [ ] 필터 ID 시험 셋을 쓰고 RED를 확인한다. P0-6의 `filter_manager.go` 수정이 머지됐는지 먼저 확인한다.
- [ ] 필터 ID를 `crypto/rand` 128비트로 바꾸고 `NewFilter`의 반환과 호출부를 고친다. (`fix: use random 128-bit json-rpc filter ids`)
- [ ] 활성 필터 수 상한을 별도 커밋으로 넣는다. (`fix: cap active json-rpc filters`)

## 메모리와 WebSocket

- [ ] 속도 제한기 LRU 시험을 쓰고 RED를 확인한다. `ratelimit.go`를 `lru.Cache`로 바꾼다. (`fix: bound the rate limiter address map`)
- [ ] CEL 캐시 시험을 쓰고 RED를 확인한다. `expressionCache`를 `lru.Cache`로 바꾼다. (`fix: bound the cel expression cache`)
- [ ] 스트림 읽기 한도 시험을 쓰고 RED를 확인한다. `SetReadLimit`을 넣는다. (`fix: limit client frame size on the notification stream`)

## 마무리

- [ ] `playground.go`가 `html/template`을 쓰는지 확인하고 결과를 `progress.md`에 적는다.
- [ ] 계획 5장의 `-count=200` 명령 다섯 개를 통과시킨다.
- [ ] 스키마와 JSON-RPC 메서드 스냅샷 diff가 0인지 확인한다.
- [ ] `go build ./... && go vet ./... && GOTOOLCHAIN=go1.26.8 make lint && make test-ci-short`를 돌린다.
- [ ] `docs/CONFIG.md`(속도 제한, 복잡도 설명)와 `docs/FRONTEND_MIGRATION.md`에 상한 값과 오류 코드를 적는다. 문서만 바꾸는 커밋으로 분리한다.
- [ ] `go.mod`, `go.sum` diff가 0줄인지 확인한다.
- [ ] 스테이징 전에 `betterleaks git . --pre-commit --staged`를 돌린다. 파일은 경로를 지정해 추가한다.
