# V2-P1-c 진행 기록

## 1. 브랜치와 커밋

- 브랜치: `refactor/remove-pending-pool` (기준 `origin/test/v2-safety-nets` 015325dc, PR #303)
- 이 브랜치는 #303이 머지되기 전 기준이다. 머지되면 `git rebase --onto origin/main 015325dc`로 옮긴다.
- 커밋 세 개
  - `refactor: remove unused pending transaction pool`
  - `refactor: remove empty processBlockMetadata step`
  - `refactor: drop unwired redis and kafka event bus settings`
- 푸시와 PR은 하지 않았다.

## 2. 지운 것과 죽은 코드라는 증거

### pending pool

- `pkg/api/jsonrpc/pending_pool.go`와 `pending_pool_test.go`를 지웠다.
- 운영 코드에서 `NewPendingPool`, `NewFilterManagerWithPendingPool`, `SetPendingPool`을 부르는 곳이 없었다. 호출은 테스트뿐이었다.
- `FilterManager.pendingPool`은 운영에서 항상 nil이었다. 그래서 `eth_getFilterChanges`는 이미 빈 배열을 돌려주고 있었다.
- `filter_manager.go`에서 `pendingPool` 필드, 두 생성자·setter, `UpdateLastPendingTxIndex`, `GetPendingPoolSize`를 지웠다. 마지막 둘은 호출처가 pool 경로뿐이었다(`grep`으로 확인).
- `GetPendingTransactionsSinceLastPoll`은 남기고 항상 빈 목록을 돌려주게 줄였다.
- 특성화 테스트 `pending_filter_test.go`를 먼저 추가했다. 운영 구성에서 `eth_newPendingTransactionFilter` 뒤 `eth_getFilterChanges`가 비어 있지만 nil이 아닌 `[]string`을 두 번 돌려준다. 제거 전에 통과했고 제거 뒤에도 통과한다.
- 서빙되는 JSON-RPC 메서드는 바뀌지 않았다. `TestMethodsStayServed`가 통과했고 `testdata`는 바뀌지 않았다.

### processBlockMetadata

- `pkg/fetch/fetcher_processing.go`의 함수와 두 호출(`index_block.go`, `execution.go`)을 지웠다.
- 본문이 `return nil`뿐이었다. 호출 두 곳 말고 참조가 없었다.

### Redis·Kafka 설정

- `EventBusRedisConfig`, `EventBusKafkaConfig`, `TLSConfig`와 그 기본값, `LoadFromEnv`의 `INDEXER_EVENTBUS_REDIS_*`·`KAFKA_*` 읽기, `Validate`의 두 검사를 지웠다.
- 세 구조체는 `internal/config/config.go` 밖에서 참조가 없었다(`grep`). 소비자였던 `internal/eventbus`는 P1-b에서 이미 지웠다.
- 결정 D1에 따라 키는 계속 받는다. `EventBusConfig.Redis`와 `Kafka`는 `*RemovedSection` 자리 표시 타입이다. `UnmarshalYAML`이 내용을 버린다.
  - `*yaml.Node`는 쓰지 못했다. `KnownFields(true)`가 `Node`를 구조체로 보고 `enabled` 같은 키를 거부했다.
- `UnsupportedSettings`가 `eventbus.redis`, `eventbus.kafka` 섹션과 설정된 `INDEXER_EVENTBUS_REDIS_*`·`KAFKA_*` 환경 변수를 경고한다. 환경 변수는 이름만 적고 값은 적지 않는다.
- `docs/CONFIG.md`와 `CLAUDE.md`의 해당 서술을 고쳤다.

## 3. 테스트(RED에서 GREEN)

- `internal/config/eventbus_legacy_test.go`를 먼저 썼다.
- 제거 전 결과: 로딩은 이미 통과했다. 경고 두 테스트(`TestLegacyEventBusKeysLoadAndWarn`, `TestLegacyEventBusEnvIsReported`)는 실패했다.
- 제거 뒤 결과: 세 테스트 모두 통과한다. 로딩 동작은 같고 경고가 새로 생겼다.

## 4. 계획과 다른 점

- `UpdateLastPendingTxIndex`와 `GetPendingPoolSize`를 지웠다. 계획은 `GetPendingPoolSize`만 호출처 확인 뒤 지우라고 했다. 앞의 것은 pool 경로에서만 불렸다.
- `Filter.LastPendingTxIndex` 필드는 리뷰(L3) 뒤에 지웠다. 계획은 "그대로 둔다"였다. 계획의 근거는 `eth_newPendingTransactionFilter`가 쓴다는 것이었는데, 값을 쓰던 곳은 지운 pool 경로뿐이었다. 저장소 전체(`examples/` 포함)에서 코드 사용 0건을 `grep`으로 확인했고, `pkg/`는 호환을 약속하지 않는다.
- 리뷰 L4: `FilterManager.Close`의 낡은 주석("Only close if owned by FilterManager")을 지웠다.
- 리뷰 L2: `docs/CONFIG.md`의 미지원 설정 목록과 `eventbus.type` 설명, `config.go`의 `Type` 주석을 고쳤다. `local`만 연결돼 있고 나머지 값은 검증을 통과하되 경고만 나온다(`Validate`는 그대로, D1).
- 리뷰 L1: 환경 변수 경고에 값이 들어가지 않는다는 단언을 테스트에 더했다. 경고가 `이름=값`을 담도록 임시로 바꾸면 실패하는 것을 확인(RED)하고 되돌렸다.
- 동작이 두 군데 달라진다.
  - `eventbus.redis.enabled: true`인데 주소가 없는 설정은 전에는 `Validate`가 거부했다. 지금은 읽히고 경고만 한다.
  - 잘못된 `INDEXER_EVENTBUS_REDIS_DB` 값은 전에는 로딩 오류였다. 지금은 무시된다.
  - D1(내용을 버린다)의 결과다.
- `EventBusConfig.SubscriberBufferSize` 주석의 "JSON-RPC pending pool"을 지웠다.
- `go.mod`는 바뀌지 않았다. `go mod tidy`는 필요 없었다.

## 5. 게이트

- `go build ./...`, `go vet ./...`: 통과.
- `GOTOOLCHAIN=go1.26.8 make lint`: 0 issues.
- `go test -count=1 ./pkg/api/... ./pkg/fetch/... ./internal/config/...`: 모두 ok.
- `go test -count=1 ./pkg/app/ -run 'TestSchemaSnapshot|TestMethodsStayServed|TestFrontendDocuments|Config'`: ok. `testdata` diff 없음.
- `make test-ci-short`: 아래 6절.

## 6. make test-ci-short

- 패키지 112개가 ok이고 실패는 `x/arc/ingress`의 `TestMaintenanceRecoversEachDurableBoundaryWithoutRestartingRaw` 하나다(`context deadline exceeded`).
- 이 패키지는 이번 변경에 포함되지 않는다(`git diff 015325dc HEAD -- x/` 변경 없음). 다른 에이전트가 같은 호스트에서 무거운 테스트를 돌리는 중이었다. P1-a/b에서도 같은 패키지의 다른 테스트가 같은 방식으로 실패했다.
- 같은 테스트를 `-short`로 단독 실행하면 통과한다(`ok x/arc/ingress 11.380s`).
- 따라서 `make test-ci-short` 전체 통과는 확인하지 못했다. 호스트가 한가할 때 다시 돌려야 한다.
