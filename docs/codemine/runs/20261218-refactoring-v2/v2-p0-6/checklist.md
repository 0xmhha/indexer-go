# V2-P0-6 checklist

항목 하나가 커밋 하나 크기다. 커밋은 영어 Conventional Commits로 쓴다.
RED 시험을 먼저 쓰고 실제로 실패하는 출력(레이스는 `-race` 보고)을 `progress.md`에 붙인 뒤 수정한다.
시험이 컴파일되지 않아 실패한 것은 RED로 세지 않는다.

## 설정과 로그 (동시성 없음, 먼저 처리)

- [ ] `TestUnsupportedSettingsNamesNodeFeedSocketInMultiChain`와 "맵의 모든 이름이 경고에 나온다" 시험을 쓰고 RED를 확인한다.
- [ ] `UnsupportedSettings`의 맵과 이름 목록을 순서 있는 한 목록으로 합친다. 출력 순서가 같은지 확인한다. (`fix: warn about source.node_feed_socket in multichain mode`)
- [ ] `TestManagerConfigValidateAppliesChainDefaults`를 쓰고 RED를 확인한다.
- [ ] `ManagerConfig.Validate`의 순회를 인덱스 기반으로 바꾼다. 기본 `AdapterType`이 비었을 때 이후 코드의 해석을 확인해 `progress.md`에 적는다. (`fix: keep chain defaults applied during manager config validation`)
- [ ] `TestNewLoggerHonorsLevelForJSON` 세 시험을 쓰고 RED를 확인한다.
- [ ] JSON 로거가 `log.level`을 쓰게 고친다. 샘플링 유무 결정과 이유를 `progress.md`에 적는다. (`fix: honor log level with the json log format`)
- [ ] `TestConfigValidateAllowsHealthOnlyWithoutAPIs`와 `TestIngestRoleStartsHealthOnlyAPIServer`를 쓰고 RED를 확인한다.
- [ ] `api.Config.Validate`가 `HealthOnly`이면 API 켜짐 검사를 건너뛰게 고친다. (`fix: allow health-only api config for ingest role`)

## 종료 경로

- [ ] `runUntilDone` 시험 네 개를 쓰고 RED를 확인한다. 현행 순서를 재현한 임시 시험은 커밋하지 않는다.
- [ ] `runUntilDone`을 추출하고 `Start`가 쓰게 한다. 유예 시간은 `constants.DefaultShutdownTimeout`이다. (`fix: wait for run to return before shutting the app down`)
- [ ] `releaseSteps` 순서 시험과 `TestFailedStartReleasesRPCProxy`를 쓰고 RED를 확인한다. 실패 구성이 `API.Port` 기반인지 확인한다.
- [ ] `releaseSteps()`를 만들고 `Shutdown`과 `closeAfterFailedStart`가 쓰게 한다. `Shutdown`의 로그 문구와 30초 제한은 그대로다. (`fix: release app resources in shutdown order after a failed start`)
- [ ] 기존 `Shutdown`, 실패 후 재시도 시험과 `role_test.go`가 통과하는지 확인한다.

## multichain 인스턴스

- [ ] `TestStopDuringStartLeavesNoZombie`, `TestConcurrentStartStopHasNoRace`, `TestStopJoinsMetricsTracker`를 쓰고 RED를 확인한다.
- [ ] `cancelFunc`를 `statusMu`로 보호하고 `Starting` 중 `Stop` 처리(`starting` 채널, 취소 확인, `idx.Close()`)를 구현한다. (`fix: stop a chain instance that is still starting`)
- [ ] `trackMetrics`를 `runningWg`에 등록하고 `Close` 전에 join한다. (`fix: join the metrics tracker before closing a chain indexer`)
- [ ] `restart_test.go`, `failure_policy_test.go`, `health_test.go`가 그대로 통과하는지 확인한다.

## writer

- [ ] writer 시험 네 개를 쓰고 `TestWriterDoAfterCloseBeganReturnsClosedImmediately`의 RED를 확인한다.
- [ ] `do`가 락 밖에서 전송하고 `close`가 `senders`를 기다린 뒤 채널을 닫게 고친다. (`fix: do not hold the writer lock while waiting to send`)
- [ ] `writer_test.go`의 `BeginBlock` 단독 호출 AST 시험과 `pkg/fetch` goleak이 통과하는지 확인한다.

## JSON-RPC 필터와 구독 엔진

- [ ] `TestGetFilterReturnsSnapshot`, `TestConcurrentPollAndSetPollPointHasNoRace`를 쓰고 RED(`-race`)를 확인한다.
- [ ] `GetFilter`가 사본을 반환하게 고치고 `Filter` doc comment에 불변 전제를 적는다. (`fix: return a snapshot from the filter manager`)
- [ ] 구독 서버 종료 시험 셋을 쓰고 RED를 확인한다.
- [ ] `SubscriptionServer.Close()`를 추가하고 `Server.stopBackground`와 `chainHandlers.stop`에서 호출한다. (`fix: stop the graphql subscription engine with the api server`)
- [ ] 직접 구독(`direct`) 연결이 닫히는지 확인하고 남으면 `progress.md`에 후속 항목으로 적는다.

## 동시성 게이트와 마무리

- [ ] 계획 3장의 `-count=200` 명령 다섯 개를 각각 한 번에 통과시킨다. 예산 초과 시 부분 분할 합산을 하지 말고 보고한다.
- [ ] `go build ./... && go vet ./... && GOTOOLCHAIN=go1.26.8 make lint && make test-ci-short && make test-ci-postgres-short`를 돌린다.
- [ ] 골든과 스냅샷 diff가 0인지 확인한다.
- [ ] `Transaction.receipt`와 스냅샷 점유 중 RPC가 Phase 6 항목임을 `progress.md`의 "넘긴 항목"에 적는다.
- [ ] `go.mod`, `go.sum` diff가 0줄인지 확인한다.
- [ ] 스테이징 전에 `betterleaks git . --pre-commit --staged`를 돌린다. 파일은 경로를 지정해 추가한다.
