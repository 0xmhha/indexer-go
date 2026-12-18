# V2-P3A 진행 기록 (P3A-3)

브랜치 `refactor/postgres-store-p3a-3`, 기준 main `e2d565e`. 범위는 `pkg/storage/postgres`와 이 문서뿐이다. P3A-0~2는 #284로 머지됐고 `progress.md`가 기록한다. P3A-4 이후는 시작하지 않았다.

## 한 일

- `Pool4Coordinator`를 만들고 `Store`가 `*Pool4Coordinator`를 임베딩한다. 필드(`pool`, `schema`, `readOnly`, `writable`, `executionMode`, `queryMu`, `queryReader`, `queryClosing`, `orphanRetention`, `logger`, `tokenFetcher`, `genesisMu`, `genesisSource`, `genesisTried`)를 옮겼다. 풀은 여전히 `newStore`가 받은 하나뿐이다.
- 수신자만 `*Pool4Coordinator`로 바꾼 메서드: `Close`, `q`, `boundTx`, `write`, `writeKey`, `inTx`, `BeginBlock`, `ReserveQueryReader`, `execLater`, `loadExecutionMode`, `executionReadBound`, `ExecutionSnapshotsEnabled`, `SetLogger`, `Compact`, `SetTokenMetadataFetcher`, `SetGenesisBalanceResolver`, `publishGenesisTried`, `resetGenesisTried`, `exists`, `count`, `metaUint`, `setMetaUint`, `Migrate`, `checkVersion`, `ClearChainData`. 본문은 바꾸지 않았다.
- `owner`를 `*Store`에서 `*Pool4Coordinator`로 바꿨다(`blockTx`, `rawDeletionScope`, `executionReadView`, `reservedQueryReader`). 비교와 대입은 `s.Pool4Coordinator`로 한다. 3.4 표의 모든 지점이다.
- `TestRepositoriesDoNotTouchPool`(`coordinator_gate_test.go`)을 추가했다. Coordinator 메서드 밖에서 `.pool`을 읽는 곳을 파일별 개수로 고정한다(18개 파일, 30곳). `query_reader.go`는 API 예약이라 Coordinator 쪽으로 보고 센다.

## 계획과 다른 점

- `genesisBalance`는 Coordinator로 옮기지 않았다. `HasBalanceRecord`, `SetBalance`가 `*Store` 메서드(AddressRepo 몫)라 컴파일되지 않는다. P3A-7에서 `AddressRepo`와 함께 옮긴다.
- `describeToken`도 옮기지 않았다. `history.DescribeToken`에 `s`를 `TokenMetadataStore`로 넘기는데, 수신자가 Coordinator가 되면 이 인터페이스를 구현하지 못해 컴파일되지 않는다. P3A-7(TokenRepo)에서 옮긴다.
- `ClearChainData`는 검토에서 Coordinator로 옮겨도 컴파일된다고 확인되어 수신자만 바꿔 옮겼다(본문 변경 0). 계획 3.3의 배정과 같다. 처음에 "컴파일되지 않는다"고 쓴 것은 틀렸다.
- `PrefetchBalances`는 편차가 아니다. 계획 3.3과 P3A-7 체크리스트가 `AddressRepo`에 배정했으므로 `*Store`에 둔다.
- 계획 3.4의 owner 표에 `exec_retention.go:209, 284`, `exec_rewind.go:201`, `exec_state.go:119`, `reorg.go:98`이 빠져 있어 표에 추가했다. 구현은 처음부터 이 지점을 바꿨다.
- `TestRepositoriesDoNotTouchPool`은 파일이 아니라 수신자 타입(`*Pool4Coordinator`, `*reservedQueryReader`, `*queryReaderLease`)으로 제외한다. `query_reader.go`에 `*Store` 메서드가 `.pool`을 쓰면 실패한다. 임시로 `func (s *Store) reviewProbe() { _ = s.pool }`를 넣자 `+ "query_reader.go": 1` diff로 실패했고, 되돌리자 통과했다. `ClearChainData`가 옮겨 가서 `assembly.go` 항목은 표에서 뺐다(총 30곳).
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

## 검토 반영 뒤 재실행 (main `7a5f64ab` 위로 rebase)

`ClearChainData`를 옮겼으므로 race를 해당 테스트(`TestClearChainData`, `TestClearChainDataQuotesCatalogIdentifiers`)까지 넣어 다시 돌렸다. 명령은 모두 샌드박스 밖에서 실행했고, PG는 `scripts/test-postgres.sh`의 일회용 컨테이너를 썼다.

| 명령 | 결과 |
| --- | --- |
| `go build ./...`, `go vet ./...` | 통과 |
| `GOTOOLCHAIN=go1.26.8 make lint` | 0 issues |
| `go test -count=1 ./pkg/storage/...` | ok |
| `./scripts/test-postgres.sh ./pkg/storage/postgres/... -timeout=45m` | ok, 330초 |
| `GOMAXPROCS=1 ... -race -count=200 -run '^(TestReservedQueryIOCancellation\|TestExecutionReadSnapshotReservedSlotParallelCancelAndRewind\|TestGenesisLookup\|TestClearChainData\|TestClearChainDataQuotesCatalogIdentifiers)$'` | ok, 1263초 |
| 같은 명령, 기본 GOMAXPROCS | ok, 801초 |
