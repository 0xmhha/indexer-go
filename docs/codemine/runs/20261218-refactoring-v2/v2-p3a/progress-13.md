# V2-P3A 진행 기록 (P3A-13)

브랜치 `refactor/postgres-store-facade`, 기준 main `55ca71a1`(#321). 범위는 `pkg/storage/postgres`, `docs/ARCHITECTURE.md`, 이 문서다. P3A의 마지막 단계다.

## 한 일

- `Search`를 `Store`에서 `ContractRepo`로 옮겼다. 이제 `Store`에 본문 있는 메서드가 0개다.
- `TestStoreIsFacadeOnly`를 추가했다. 별도 `test:` 커밋이다.
- `docs/ARCHITECTURE.md`의 PostgreSQL 설명에 `Store`가 퍼사드라는 점, 코디네이터, 저장소 12개, 소비자 인터페이스를 적었다. `CLAUDE.md`는 건드리지 않았다.

## 커밋

| 커밋 | 내용 |
| --- | --- |
| `6ce4517c` | `test:` `TestStoreIsFacadeOnly`. 이 시점에서는 RED다 |
| `e522cd52` | `refactor:` `Search`를 `ContractRepo`로 이동 |
| `501209e0` | `docs:` 퍼사드와 저장소 설명 |

## Search를 ContractRepo로 옮긴 이유

- `port.RunSearch`가 읽는 것은 블록, 거래, 영수증, ABI 유무, 주소별 거래 수다.
- 이 가운데 `HasABI`와 `CountAddressTransactions`가 이미 `ContractRepo`의 메서드다. `ContractRepo`의 타입 주석에도 "search"가 적혀 있었다.
- 블록 읽기는 `BlockRepo`와 `TxReceiptLogRepo`에 나뉘어 있다. 어느 쪽에도 `Search`를 두면 반대쪽과 `ContractRepo`를 모두 소비자 인터페이스로 받아야 한다.
- 그래서 새 `SearchRepo`를 만들지 않았다. 호출 하나뿐인 저장소가 늘 뿐이라서다.

## newStore와 본문 변경

`newStore`에서 바뀐 것은 한 줄(주석 포함 세 줄)이다.

```go
s.ContractRepo.blocks = s
```

- `AddressRepo`의 `blocks: s`와 같은 방식이다. `ContractRepo`는 `Store`를 타입으로 들지 않고 `port.BlockReader` 인터페이스 값으로 받는다. 값의 실제 타입은 조립된 `*Store`다.
- `Store`를 인터페이스로 거쳐 읽는 점은 `AddressRepo`와 같다. 블록 읽기가 두 저장소에 걸쳐 있어서 `Store`가 아니면 합칠 곳이 없다.

`Search` 본문의 변경은 호출 한 곳이다.

```diff
-	return port.RunSearch(ctx, s, query, resultTypes, limit)
+	return port.RunSearch(ctx, searchSource{BlockReader: s.blocks, ContractRepo: s}, query, resultTypes, limit)
```

- 새 비공개 타입 `searchSource`는 `port.BlockReader`와 `*ContractRepo`를 임베딩한다. `port.SearchSource`를 만족시키려는 어댑터다.
- `ContractRepo`에 필드 `blocks port.BlockReader`가 늘었다.
- 수신자도 `*Store`에서 `*ContractRepo`로 바뀌었다.

## RED에서 GREEN

- `6ce4517c`(테스트만 있고 `Search`는 `Store`에 있음)에서 실행했다.

```
Error:      	Should be empty, but was [contracts.go: Search]
--- FAIL: TestStoreIsFacadeOnly
```

- `e522cd52` 뒤에는 `TestStoreIsFacadeOnly`, `TestStoreMethodSetUnchanged`, `TestRepositoriesDoNotTouchPool`이 모두 PASS다.
- 게이트는 `Open`과 `Close` 예외를 두지 않는다. `Open`은 함수이고 `Close`는 `Pool4Coordinator`의 메서드라서 예외가 필요 없다. 파일 이름도 가리지 않고 패키지의 비테스트 파일 전부를 본다.
- `testdata/store-methods.txt`는 고치지 않았다(259줄 그대로). 임베딩에서 모호한 선택자는 생기지 않았다.

## 범위

`git diff --stat origin/main...HEAD`는 4개 파일이다. `docs/ARCHITECTURE.md`, `pkg/storage/postgres/contracts.go`, `facade_gate_test.go`, `store.go`. `pkg/execution/`, `pkg/fetch/`, `execwire/`, `x/`, `pkg/core/port/`는 없다.

## 게이트

모든 명령은 샌드박스 밖에서 돌렸다.

| 명령 | 결과 |
| --- | --- |
| `go build ./...`, `go vet ./...` | 통과 |
| `GOTOOLCHAIN=go1.26.8 make lint` | 0 issues |
| `scripts/test-postgres.sh ./pkg/storage/postgres/... -timeout=45m -v` | ok 184초. PASS 627, FAIL 0, SKIP 1 |
| 같은 명령 `-race` | ok 186초. PASS 627, FAIL 0, SKIP 1 |
| `TestPortContracts` (PG, 변경 전과 변경 후 같은 명령) | PASS 383, 383. `Search` 하위 12개 PASS, 변경 전과 같다 |
| `TestEveryTableIsUndoTracked`, `TestRollbackRestoresEveryTable` (PG) | PASS |
| `scripts/test-postgres.sh ./pkg/app -run '^TestPostgresMatchesPebble$'` | PASS |
| `go test ./pkg/app -run '^(TestGoldenKeyspace\|TestGoldenKeyspaceStableNet\|TestGoldenKeysHaveRegisteredOwners)$'` (Pebble) | PASS 3 |
| `make test-ci-postgres-short` | 11 actual named passes, skip 없음 |
| `go test -count=1 ./pkg/storage/...` | ok (`pkg/storage` 92초, `pkg/storage/postgres` 0.8초) |
| `make check-ast` | 0 new violations |
| `betterleaks git . --pre-commit --staged` | 커밋 3개 모두 no leaks found |
| 추가된 줄의 경로·호스트명 grep | 0건 |

- SKIP 1건은 `TestMeasureReservedReaderWake`다. 기준 때부터 있던 Skip이다.
- 골든 3종은 `TestGoldenKeyspace`, `TestGoldenKeyspaceStableNet`, `TestGoldenKeysHaveRegisteredOwners`다. PostgreSQL 드라이버에서는 `pebbleOnly`로 Skip되어 건너뛴다. 그래서 Pebble 기본 드라이버로 돌렸다.
- 체크리스트가 나열한 `TestPortContracts` 등은 `pkg/app`이 아니라 `pkg/storage/postgres`에 있어 그쪽에서 돌렸다.

## 돌리지 않은 것

- `-count=200` 반복은 돌리지 않았다. 새 동시성 코드가 없고 `Search`는 읽기 전용이다.
- `pkg/app` 전체 PostgreSQL 스위트는 돌리지 않았다. 지정한 테스트만 돌렸다. 머지 전 CI가 덮는다.
- `ContractRepo.blocks`를 `newStore` 밖에서 쓰는 경로는 없다. `newStore`를 거치지 않고 `ContractRepo`를 직접 만드는 테스트가 있으면 `Search`가 nil 포인터를 만난다. 지금은 그런 곳이 없다(`ContractRepo{`를 `grep`하면 `newStore` 한 곳뿐이다).
