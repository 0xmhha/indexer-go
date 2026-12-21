# V2-P2-e5 검증

## 1. 결론

지정한 검증 명령이 모두 통과했다. 실패는 0건이고 레이스도 0건이다.

- 대상: 브랜치 `refactor/model-block-events`의 `baead306`이다. 기준은 origin/main `b3b29587`이다.
- 환경: 로컬 Go는 `go1.26.12 darwin/arm64`다. lint만 `GOTOOLCHAIN=go1.26.8`로 돌렸다.
- Go 캐시와 Docker를 쓰려고 go, make, git, docker 명령은 샌드박스 밖에서 실행했다. 네트워크는 loopback과 `git fetch`만 썼다.
- 변이 5개를 넣고 되돌렸다. 해석은 `review-e5.md` 7장에 있다.
- 버리는 테스트 두 개를 잠시 두고 지웠다. 커밋하지 않았다.

---

## 2. 게이트

| 명령 | 결과 | 비고 |
| --- | --- | --- |
| `go build ./...` | 통과 | 출력 없음 |
| `go vet ./...` | 통과 | 출력 없음 |
| `GOTOOLCHAIN=go1.26.8 make lint` | 통과 | `0 issues.` |
| `go test -count=1 -short ./pkg/fetch/... ./pkg/events/... ./pkg/stream/... ./pkg/api/... ./internal/notifications/... ./internal/features/... ./pkg/app` | 통과 | `ok` 16개, 테스트 파일 없음 2개, `FAIL` 0줄. `pkg/app` 192.9초 |
| `scripts/test-postgres.sh ./pkg/app -v -run 'TestGoldenEventEncodings\|TestPostgresMatchesPebble\|Outbox\|Notification\|Subscription'` | 통과 | 37.8초. 최상위 PASS 17개, SKIP 2개, FAIL 0개 |
| `git fetch origin`, `git merge-tree --write-tree origin/main HEAD` | 충돌 없음 | origin/main은 `b3b29587` 그대로다. 트리 `d33b7f33…`, 종료 코드 0 |

PostgreSQL 실행에서 통과한 최상위 테스트는 다음과 같다.

```
TestGoldenEventEncodings (하위 3개 PASS)   TestPostgresMatchesPebble (stablenet, evm)
TestOutboxDeliversTheSameEvents            TestOutboxSequenceSurvivesCrashAndRestart
TestReindexContinuesOutboxSequence         TestNotificationsFollowTheChangeStream
TestFastNotificationsArriveBeforeTheCommit TestNotificationStream
TestNotificationOfOneDecodedEvent          TestNotificationChannels
TestNotificationExpressions                TestNotificationExpressionDryRun
TestNotificationSettingsAreSeparatedByKey  TestNotificationAPINeedsAKeyAndRefusesInternalWebhooks
TestAPIProcessManagesNotifications         TestMultiChainNotifications
TestDEXReorgWithoutOutbox
```

건너뛴 둘은 `TestNotificationLatency`, `TestLiveNotificationLatency`다. `INDEXER_LOAD_SLO`가 없어서 건너뛴다. SLO 시험은 지시대로 돌리지 않았다.

스크립트는 이름과 라벨이 붙은 컨테이너와 볼륨을 만들고 끝에 지운다. 실행 뒤 `docker ps -a`와 `docker volume ls`를 라벨 `com.0xmhha.indexer.test=postgres`로 걸렀다. 남은 것이 없었다.

---

## 3. 레이스

모두 `-race -count=50`이다. `GOMAXPROCS=1`과 기본값에서 각각 돌렸다. `-timeout 60m`을 줬다.

| 대상 | `-run` | `GOMAXPROCS=1` | 기본값 |
| --- | --- | --- | --- |
| `./pkg/events` | `TestModelEvents\|TestBlockTransactionEvent\|Encoding\|Marshal\|Bus\|Filter` | ok 104.4초 | ok 103.8초 |
| `./pkg/api/graphql` | `Subscription\|WebSocket` | ok 57.5초 | ok 56.6초 |
| `./pkg/stream` | `Engine\|Resume\|Relay`, `-skip TestEngineLoad` | ok 199.4초 | ok 179.6초 |
| `./internal/notifications` | `Fast\|Stream\|Expression\|Reorg\|ContractCreation\|Channels\|OneSetting\|TestSetting\|Settings`, `-skip 'LoseNothing\|Survive\|Redelivered'` | ok 86.8초 | ok 83.5초 |
| `./pkg/app` | `TestGoldenEventEncodings` | ok 297.3초 | ok 281.6초 |

모든 실행에서 `DATA RACE`는 0줄이다.

범위를 좁힌 이유를 적는다.

- 처음에 `pkg/stream`을 기본 제한 시간 10분으로 돌렸다. `GOMAXPROCS=1`에서 601초에 시간 초과로 끝났다. 레이스 줄은 0이었다. `TestEngineLoad` 하나가 실행마다 약 27초 걸린다. 이 부하 시험을 빼고 다시 돌렸다.
- `internal/notifications`도 같은 이유로 빼고 돌렸다. `TestNotificationsLoseNothingWithFullQueue`(28초)와 `TestNotificationsSurviveRestart`(26초), `TestNotificationsRedeliveredBatchCreatesNoDuplicates`(4초)다. 세 테스트는 저장 재시도를 본다. 이벤트 생성과는 관계없다. 패키지 전체는 `-short` 게이트에서 한 번 통과했다.
- 알림 패키지의 테스트는 모두 `events.NewTransactionEvent`로 이벤트를 만든다. 모델 기반 트랜잭션 이벤트의 알림 경로는 `pkg/app` 골든의 레이스 실행이 덮는다.

---

## 4. 옛 코드와의 대조

| 확인 | 결과 |
| --- | --- |
| `git diff --stat 0bcece10..HEAD -- pkg/app/` | 0줄. 골든 테스트와 기대 파일이 첫 커밋 뒤로 그대로다 |
| `git archive 0bcece10`을 스크래치 폴더에 풀고 `go test -count=1 -run TestGoldenEventEncodings ./pkg/app` | ok 5.7초. 옛 코드에서 골든이 통과한다 |
| `HEAD`에서 같은 명령(`-v`) | ok 5.4초. 하위 3개 PASS |

버리는 비교 테스트 `TestThrowawayE5OldNewEquivalence`를 `pkg/app`에 잠시 두었다.

- 블록 42개를 프로필로 디코드했다. 테스트 체인 두 개의 모든 블록과 `live_vectors.json`의 기록 블록 5개다.
- 기준 코드의 이벤트 생성을 그대로 옮긴 함수와 새 생성자의 결과를 비교했다.
- 결과: 통과. 트랜잭션 이벤트 41개, 로그 이벤트 34개, 선언 모드 모양의 로그 이벤트 34개다. fee delegation 트랜잭션 1개가 들어 있다.
- 실행 뒤 파일을 지웠다.

---

## 5. 변이

변이마다 파일 하나를 고쳤다. 테스트를 돌린 뒤 `git checkout -- <파일>`로 되돌렸고 `git diff --quiet`가 0을 돌려줬다.

| ID | 변이 | 돌린 명령 | 결과 |
| --- | --- | --- | --- |
| M1 | `pkg/fetch/fetcher_events.go` 로그 이벤트 `BlockHash`를 `gethconv.HeaderToGeth(fb.block).Hash()`로 | `go test -run TestGoldenEventEncodings ./pkg/app`, `go test ./pkg/fetch` | `stablenet-fee-delegation` FAIL. `pkg/fetch` ok |
| M2 | `pkg/fetch/outbox.go:207` `Removed: true`를 `false`로 | 같다 | `evm` FAIL. `pkg/fetch` ok |
| M3 | `pkg/fetch/fetched.go` `transactions()`가 `fb.receipts[(ri+1)%len]`과 짝짓는다 | 골든, `go test -short ./pkg/app ./pkg/fetch` | 골든 세 시나리오 FAIL. `-short` 전체에서 FAIL은 `TestGoldenEventEncodings`뿐. `pkg/fetch` ok |
| M4 | `pkg/events/types.go` `NewBlockEvent`가 `BlockToGeth` 블록 전체를 담는다 | 골든, `go test ./pkg/events` | 골든 ok. `TestModelEventsCarryModelHashes` FAIL |
| M5 | `pkg/events/types.go` `Transaction()`이 결과를 `e.Tx`에 저장한다 | 골든 `-race -count=5`, `pkg/events`·`internal/notifications` `-race -count=5`, `pkg/api/graphql` `Subscription\|WebSocket` `-race -count=5` | 모두 ok. 레이스 0줄 |
| M5' | M5에 버리는 동시 호출 테스트(고루틴 8개가 같은 이벤트에 `Transaction()`과 `json.Marshal`) | `go test -race -count=20 -run TestThrowawayConcurrent ./pkg/events` | `HEAD`: ok. M5: FAIL, `WARNING: DATA RACE` 39줄 |

M5'의 테스트 파일은 실행 뒤 지웠다.

---

## 6. 위생

| 확인 | 결과 |
| --- | --- |
| 범위 | `git diff --stat b3b29587..HEAD` 28개 파일. 운영 코드는 `pkg/events`, `pkg/core/gethconv`, `pkg/api/graphql/subscription.go`, `pkg/fetch`뿐이다 |
| 바뀌지 않아야 할 경로 | `go.mod`, `go.sum`, `pkg/chains/testdata`, `pkg/app/app_shutdown.go`, `pkg/storage/postgres`, 기존 골든과 `pkg/app/testdata/api`: `git diff --stat` 0줄 |
| 보기 잔재 | `grep -rnE '\.geth\b\|gethReceipts\|gethTx\b\|gethReceipt\b\|GethTx\|GethReceipts?\b\|\.Geth\b' --include='*.go' .`: 문자열 상수 하나(`call_trace.go:48`)뿐 |
| 다른 모듈의 호출자 | `examples/*`, `x/*`, `cmd`, `tools`에서 `events.New*Event` 0건 |
| 작업 트리 | 변이와 버리는 테스트를 모두 지운 뒤 깨끗하다. 이 문서 둘만 커밋한다 |

돌리지 않은 것은 다음과 같다.

- `make check-ast`, `make test-examples`, `make test-chain`: 지시된 게이트가 아니다. 진행 기록 9장에 구현자 실행 결과가 있다.
- SLO 시험, 실제 노드: HOLD다.
