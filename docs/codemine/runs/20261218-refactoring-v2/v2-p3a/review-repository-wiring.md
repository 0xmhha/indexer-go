# V2-P3A 후속 리뷰: 저장소 배선 정리

대상: 브랜치 `refactor/postgres-repository-wiring`, 기준 `a6b66142`, 커밋 전 작업 트리. 구현자가 아닌 리뷰어가 읽고 돌려 본 결과다.

## 결론

병합해도 된다. "동작이 바뀌지 않는다"는 주장을 깨는 근거를 찾지 못했다. 차단할 문제는 없고, 낮은 등급 3건이 있다.

## 1. 발견 사항

### 낮음 1. 잠금을 쥔 채 호출하는 회귀는 기본 CI에서 잡히지 않는다

- 위치: `pkg/storage/postgres/assembly_test.go:239`, `scripts/ci_postgres_smoke.py`의 사례 목록.
- `TestTokenLockNotHeldWhileFetching`은 `newTestStore(t)`를 써서 PostgreSQL이 없으면 건너뛴다. 잠금을 쥐도록 바꾼 변이를 PostgreSQL 없이 돌리면 `SKIP`이고 패키지는 `ok`다.
- 기본 PR CI의 PostgreSQL 스모크는 정해진 사례만 돌리며 이 테스트는 거기에 없다. 전체 PostgreSQL 실행에서만 잡힌다.
- 선택: 스모크 사례에 더하거나, 지금대로 두고 수동 전체 실행에 맡긴다.

### 낮음 2. 게이트는 `Store` 값 복사를 직접 잡지 않는다

- 위치: `pkg/storage/postgres/wiring_gate_test.go`의 `walk`(`*Store` 타입만 비교)와 `lateWiredFields`.
- `Store`는 모든 저장소를 포인터로 embed하므로 값 `*s`도 `port.BlockReader`를 만족한다. `s.ContractRepo.blocks = *s`로 바꾼 변이는 실패하지만, 메시지가 `fields newStore did not wire: ContractRepo.blocks.TokenRepo.fetcher`다. `*Store`를 잡았다는 실패가 아니라 예외 목록의 경로가 달라져 우연히 걸린 것이다.
- 예외 목록이 처음 방문한 경로 문자열에 의존한다. `Store`에서 `TokenRepo`보다 앞에 선언된 저장소가 `*TokenRepo`를 들게 되면 거짓 실패가 난다. 실패하는 쪽이라 위험하지는 않다.
- 고치려면 `reflect.Struct`에서 타입이 `Store`인 경우도 `toStore`에 넣고, 예외는 타입과 필드 이름으로 판정한다.

### 낮음 3. 진행 기록이 계획의 확인 범위를 다 적지 않았다

- 위치: `progress-repository-wiring.md`의 "확인 결과"와 "확인하지 않은 것".
- 계획 4절은 동시성 테스트를 `-race -count=200`으로 돌린다고 했다. 기록에는 `TestTokenSettersDuringDescribe`만 있다. 리뷰에서 `TestTokenLockNotHeldWhileFetching`도 두 설정으로 돌려 통과했다.
- "변이로 확인하지 않았다"는 항목은 아래 2절 결과로 해소됐다. 커밋 전에 갱신하면 좋다.

## 2. 반박을 시도한 내용

### 호출 경로

- `AddressRepo.blocks`, `ContractRepo.blocks`는 이전에도 `Store`에서 승격된 메서드를 썼다. 그 메서드의 주인은 `BlockRepo` 아니면 `TxReceiptLogRepo`다. 다른 저장소에 같은 이름이 있었다면 `Store`에서 모호해져 이전 코드가 컴파일되지 않았다. 새 `blockReads`도 두 인터페이스를 컴파일 시점에 만족해야 한다. 그래서 같은 본문이 같은 수신자로 실행된다.
- `AddressRepo.execution`의 두 메서드는 `ExecutionRepo`의 것이 그대로 호출된다.
- 코디네이터 포인터는 모두 같다. 블록 트랜잭션과 예약 연결의 `owner` 비교는 코디네이터를 쓰므로 영향이 없다.
- `internal/storage/history`와 `port.RunSearch`에는 받은 값을 타입 단언하는 곳이 없다. `Store`였다가 `blockReads`가 되어 빠지는 선택 인터페이스가 없다.

### 타입 단언과 setter

- `*postgres.Store`에 대한 단언은 `pkg/app`의 `storage.Storage`, `KnownTokensConfigurer`, `GenesisBalanceConfigurer`, `port.*` 계열이다. `Store`의 메서드 집합이 같으므로 그대로 성립한다(`TestStoreMethodSetUnchanged` 통과).
- `SetKnownTokens`, `SetTokenMetadataFetcher`를 코디네이터나 다른 저장소로 호출하는 곳은 없다. 호출자는 `pkg/app/app_bootstrap.go:263`, `pkg/app/app_api.go:160`이며 둘 다 `Store`를 거친다. 태그를 포함한 `go vet`도 통과했다.

### 잠금

- `describeToken`은 읽기 잠금 안에서 맵과 fetcher만 꺼내고 푼 뒤에 DB와 노드를 호출한다. 재귀 잠금이 없어 fetcher가 저장소를 다시 호출해도 교착이 없다.
- 맵은 교체만 하고 고치지 않는다. `maps.Clone(nil)`은 `nil`이라 이전과 같다.
- nil과 typed nil fetcher는 `history.DescribeToken`의 `fetcher == nil` 검사에 이전과 같은 인터페이스 값이 들어간다.
- 달라진 점 하나는 의도한 것이다. 호출자가 setter 이후에 맵을 고쳐도 저장소에는 보이지 않는다. 호출자는 `injectKnownTokens` 하나이며 이후 맵을 고치지 않는다.
- Pebble 쪽 setter는 여전히 잠금과 복사가 없다. 이번 범위 밖이다.

### 변이 시험

`go test -overlay`로 복사본을 바꿔 PostgreSQL 컨테이너에서 `-race`로 돌렸다. 바꾸지 않은 기준 실행은 통과했다.

| 변이 | 결과 |
| --- | --- |
| `AddressRepo.blocks`를 `Store`로 | 게이트 실패 |
| `AddressRepo.execution`을 `Store`로 | 게이트 실패 |
| `ContractRepo.blocks`를 `Store`로 | 게이트 실패 |
| `Store`를 감싼 구조체로 | 게이트 실패 |
| `ReorgRepo.blocks`를 `Store`로 | 게이트 실패 |
| `execution`에 nil | 게이트 실패(미연결) |
| 다른 코디네이터 | 게이트 실패 |
| 잠금 전부 제거 | 데이터 레이스로 실패 |
| 읽기 잠금만 제거 | 실패 |
| fetcher setter 잠금만 제거 | 실패 |
| 토큰 맵 setter 잠금만 제거 | 실패 |
| 읽기 잠금을 쥔 채 fetch | 10초 제한으로 실패 |
| 쓰기 잠금을 쥔 채 fetch | 10초 제한으로 실패 |
| 맵 복사 제거 | `-race` 실패, `-race` 없이도 `concurrent map read and map write` |
| fetcher setter가 값을 버림 | 테스트 3개 실패 |
| `ContractRepo.blocks = *s`(값 복사) | 실패하나 우연(낮음 2) |

살아남은 변이는 없다.

### 바뀌지 않아야 하는 것과 P3B

- 바뀐 추적 파일은 Go 파일 4개다. SQL 문, 마이그레이션, `testdata/store-methods.txt`, `allowedDirectPoolUses`는 diff에 없다.
- `v2-p3b/plan.md`와 충돌하는 내용을 찾지 못했다. P3B-3은 `BlockRepo`, `TxReceiptLogRepo`를 고친다. 나중에 두 저장소에 같은 이름의 메서드를 더하면 `blockReads`의 컴파일 확인이 필요한 메서드에 한해 알려 준다.

### 공개 저장소 위생

- 새 문서, 새 테스트, diff의 추가 줄에서 내부 티켓 번호, 로컬 경로, 호스트 이름, 이모지, 도구 표기를 찾지 못했다.

## 3. 실행한 것과 결과

| 실행 | 결과 |
| --- | --- |
| `go vet ./...` | 통과 |
| `go vet -tags 'integration invariants'`(postgres, app), `-tags arc_native ./x/arc/...` | 통과 |
| `TestTokenSettersDuringDescribe`, `-race -count=200`, 기본값과 `GOMAXPROCS=1` | 통과 |
| `TestTokenLockNotHeldWhileFetching`, 같은 두 설정, PostgreSQL | 통과 |
| `scripts/test-postgres.sh ./pkg/storage/postgres -race` | 통과(169초) |
| `pkg/app`의 토큰 관련 테스트 9개, PostgreSQL, `-race` | 통과 |
| `pkg/app -run 'Token|KnownToken'`, Pebble, `-race` | 통과 |
| `python3 -B scripts/check_docs.py` | 오류 0건 |
| `make check-ast` | 새 위반 0건 |
| `git diff --check` | 통과 |

리뷰에서 만든 PostgreSQL 컨테이너와 볼륨은 남지 않았다.

## 4. 확인하지 않은 것

- `make lint`, `make test-ci-short`, `make test-postgres` 전체, `make test-race` 전체, GitHub CI.
- 진행 기록의 RED 출력은 그대로 재현하지 않았다. 필드 하나씩 되돌리는 변이로 같은 필드 이름이 나오는 것만 확인했다.
- 함수 값이 `Store`를 잡는 경우는 게이트가 따라가지 않는다. 지금 저장소 필드에는 함수 타입이 없다.
