# V2-P3A 진행 기록 (P3A-3)

브랜치 `refactor/postgres-store-p3a-3`, 기준 main `e2d565e`. 범위는 `pkg/storage/postgres`와 이 문서뿐이다. P3A-0~2는 #284로 머지됐고 `progress.md`가 기록한다. P3A-4 이후는 시작하지 않았다.

## 한 일

- `Pool4Coordinator`를 만들고 `Store`가 `*Pool4Coordinator`를 임베딩한다. 필드(`pool`, `schema`, `readOnly`, `writable`, `executionMode`, `queryMu`, `queryReader`, `queryClosing`, `orphanRetention`, `logger`, `tokenFetcher`, `genesisMu`, `genesisSource`, `genesisTried`)를 옮겼다. 풀은 여전히 `newStore`가 받은 하나뿐이다.
- 수신자만 `*Pool4Coordinator`로 바꾼 메서드: `Close`, `q`, `boundTx`, `write`, `writeKey`, `inTx`, `BeginBlock`, `ReserveQueryReader`, `execLater`, `loadExecutionMode`, `executionReadBound`, `ExecutionSnapshotsEnabled`, `SetLogger`, `Compact`, `SetTokenMetadataFetcher`, `SetGenesisBalanceResolver`, `publishGenesisTried`, `resetGenesisTried`, `exists`, `count`, `metaUint`, `setMetaUint`, `Migrate`, `checkVersion`. 본문은 바꾸지 않았다.
- `owner`를 `*Store`에서 `*Pool4Coordinator`로 바꿨다(`blockTx`, `rawDeletionScope`, `executionReadView`, `reservedQueryReader`). 비교와 대입은 `s.Pool4Coordinator`로 한다. 3.4 표의 모든 지점이다.
- `TestRepositoriesDoNotTouchPool`(`coordinator_gate_test.go`)을 추가했다. Coordinator 메서드 밖에서 `.pool`을 읽는 곳을 파일별 개수로 고정한다(19개 파일). `query_reader.go`는 API 예약이라 Coordinator 쪽으로 보고 센다.

## 계획과 다른 점

- `genesisBalance`는 Coordinator로 옮기지 않았다. `HasBalanceRecord`, `SetBalance`를 부르는데 이 둘은 `*Store`의 메서드(AddressRepo 몫)라 Coordinator에서 컴파일되지 않는다. P3A-7에서 `AddressRepo`와 함께 옮긴다.
- `ClearChainData`, `describeToken`, `PrefetchBalances`도 `*Store`에 남겼다. 같은 이유로 후속 단계에서 옮긴다.
- `MaxConns != 4` 검사 6곳은 줄을 바꾸지 않았다(`s.pool`은 임베딩으로 승격된다).
- `TestStoreMethodSetUnchanged`와 `testdata/store-methods.txt`는 수정 없이 통과한다(공개 메서드 259개 그대로).

## 게이트

명령은 모두 샌드박스 밖에서 실행했다. PostgreSQL 테스트는 `scripts/test-postgres.sh`의 일회용 컨테이너(Docker 사용 가능)에서 돌렸다.

| 명령 | 결과 |
| --- | --- |
| `go build ./...`, `go vet ./...` | 통과 |
| `GOTOOLCHAIN=go1.26.8 make lint` | 0 issues |
| `go test -count=1 ./pkg/storage/...` | ok (`pkg/storage` 176초, `pkg/storage/postgres`는 PG 없이 돌 수 있는 테스트만) |
| `./scripts/test-postgres.sh ./pkg/storage/postgres/... -timeout=45m` | ok, 639초 |
| 같은 스크립트, `GOMAXPROCS=1 ... -race -count=200 -run '^(TestReservedQueryIOCancellation\|TestExecutionReadSnapshotReservedSlotParallelCancelAndRewind\|TestGenesisLookup)$'` | ok, 946초 |
| 같은 명령, 기본 GOMAXPROCS | ok, 1470초 |
| `betterleaks git . --pre-commit --staged` | no leaks found |

## 돌리지 않은 것

- `TestPostgresMatchesPebble`, 골든 3종, `porttest.Run`은 이 단계에서 돌리지 않았다. 변경이 `pkg/storage/postgres` 안의 수신자와 필드 위치뿐이고, 같은 패키지 PG 스위트(`porttest.Run`을 포함한다)가 통과했다. 머지 전 CI의 PG 스모크가 `pkg/app`을 덮는다.
- `-v`로 통과·Skip 건수를 세지 않았다. 패키지 단위 `ok`만 확인했다.
- P3A-4 이후는 하지 않았다. 다음 단계는 `genesisBalance` 계열을 `AddressRepo`와 함께 옮기는 일을 포함한다.
