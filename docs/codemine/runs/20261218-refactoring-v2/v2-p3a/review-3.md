# V2-P3A 검토 (P3A-3 Coordinator 추출)

검토 대상은 브랜치 `refactor/postgres-store-p3a-3`의 커밋 `ec8a7f71`, `bdf7c543`이다. 기준은 `git merge-base HEAD origin/main`(`e2d565e`)이다. 줄 번호는 HEAD 기준이다. 구현자의 기록(`progress-3.md`)은 믿지 않고 코드와 실행으로 다시 확인했다. 실행 결과는 [validation-3.md](validation-3.md)에 있다.

## 1. 판정 요약

| 항목 | 판정 |
| --- | --- |
| A. 동작을 바꾸지 않는 이동 | OK |
| B. 풀 불변식 | OK |
| C. owner 비교 | OK |
| D. `TestRepositoriesDoNotTouchPool` | OK (빈틈 하나는 낮음 등급으로 기록) |
| E. 계획과 다른 점 | 수정 필요 (낮음, 문서만) |
| F. 최신 main과 병합 | OK |

막는 결함은 없다. 머지 가능으로 판정한다. 낮음 등급 두 건은 문서와 테스트 보강이고 동작에 영향이 없다.

---

## 2. 동작을 바꾸지 않는 이동

### 2.1 본문 비교

기준과 HEAD의 `pkg/storage/postgres/*.go`를 각각 풀었다. 두 쪽 모두 `gofmt -r 'a.Pool4Coordinator -> a'`로 `s.Pool4Coordinator`를 `s`로 되돌렸다. 이어서 `*Pool4Coordinator`를 `*Store`로 바꾼 뒤 파일별로 `diff`했다. 남은 차이는 셋뿐이다.

- `store.go`: `Store` 구조체를 `Pool4Coordinator`로 나누고 `Store`가 `*Pool4Coordinator`를 임베딩한다. 문서 주석이 늘었다.
- `store.go:98`: `newStore`가 `&Store{Pool4Coordinator: &Pool4Coordinator{...}}`를 만든다. 넣는 필드 값은 같다.
- `assembly.go:32-34`: `SetTokenMetadataFetcher` 한 줄 본문을 세 줄로 접었다. 수신자 이름이 길어져 한 줄이 120자를 넘기 때문이다. 문장은 같다.

메서드 본문의 변경은 0줄이다. 수신자를 바꾼 메서드는 24개다. `progress-3.md`가 적은 목록과 같다.

### 2.2 메서드 집합

- `TestStoreMethodSetUnchanged`가 통과한다. `testdata/store-methods.txt`(259줄)는 이 브랜치에서 바뀌지 않았다(`git diff --stat` 0).
- `*Store`와 `*Pool4Coordinator`에 같은 이름의 메서드는 없다. `func (s *Pool4Coordinator)` 24개와 `func (… *Store)` 이름을 정렬해 `comm -12`로 비교했고 0건이다. 그래서 승격이 호출 대상을 바꾸는 경우가 없다.
- `Store`에 남은 메서드가 Coordinator 필드 이름(`schema`, `pool`, `logger` 등)과 겹치지 않는다. 겹치면 `s.schema` 같은 필드 접근이 메서드를 가리켜 컴파일이 깨진다. `go vet ./...`가 통과하므로 겹침이 없다.

### 2.3 공개 표면 (정보)

`Pool4Coordinator`가 공개 타입이고, 임베딩한 필드 `Store.Pool4Coordinator`도 공개다. 다른 패키지가 `st.Pool4Coordinator`로 Coordinator를 꺼내 메서드를 부를 수 있다. 계획 3.1이 고른 이름이고, 지금 이 필드를 쓰는 외부 코드는 없다(`pkg/storage/postgres` 밖에서 `Pool4Coordinator` 검색 0건). `TestStoreMethodSetUnchanged`는 필드를 세지 않으므로 이 표면은 리뷰로 지켜야 한다.

---

## 3. 풀 불변식

- 풀은 여전히 하나다. `pgxpool.NewWithConfig`는 `store.go:129` 한 곳이다. `Open`의 스키마 생성용 `pgx.ConnectConfig`(`store.go:110`)는 기준에도 있던 단일 연결이다. `TestOnlyOnePoolIsCreated`가 통과한다.
- `MaxConns != 4` 검사 6곳(`exec_parts.go`, `exec_state.go`, `exec_control.go`, `exec_confirm.go`, `exec_publish.go`, `exec_rewind.go`)은 줄 번호까지 같다. 기준과 HEAD에서 `git grep -n "MaxConns != 4"` 출력의 md5가 같다.
- 새 풀이나 새 연결 경로는 없다. 바뀐 것은 수신자와 필드 위치뿐이다.
- API 예약은 같은 풀에서 나온다. `ReserveQueryReader`(`query_reader.go:24`)는 Coordinator의 `s.pool`에서 연결을 잡는다. 예약 읽기의 빌림(`query_reader.go:151`, `query_reader.go:199`)은 `r.owner.pool`을 쓴다. `owner`가 그 Coordinator라서 같은 풀이다. `executionReadConnection`(`exec_read.go:82-91`)은 예약이 자기 것이면 예약을 쓰고, 아니면 `s.pool`에서 잡는다. 역시 같은 풀이다.

---

## 4. owner 비교

### 4.1 타입이 비교를 막는다

`blockTx`, `rawDeletionScope`, `executionReadView`, `reservedQueryReader`의 `owner`는 모두 `*Pool4Coordinator`다. Go에서 `*Store`와 `*Pool4Coordinator`를 `==`로 비교하면 컴파일 오류다. 그래서 "항상 거짓인 비교"는 생길 수 없다. 인터페이스(`any`)를 거쳐 비교하는 곳도 찾았고 없다.

비교와 대입은 아래와 같다. 모두 같은 Coordinator 포인터를 쓴다.

| 위치 | 수신자 | 형태 |
| --- | --- | --- |
| `store.go:186`, `store.go:189`, `store.go:200` | Coordinator | `view.owner == s`, `reader.owner == s`, `tx.owner == s` |
| `store.go:291` (`BeginBlock`) | Coordinator | `&blockTx{owner: s}` |
| `exec_read.go:30` | Coordinator | `v.owner == s` |
| `exec_read.go:74`, `exec_read.go:83` | Store | `owner: s.Pool4Coordinator`, `reader.owner == s.Pool4Coordinator` |
| `exec_raw_deletion.go:131`, `exec_raw_deletion.go:152` | Store | 대입과 `!=` 비교 |
| `query_reader.go:44` | Coordinator | `owner: s` |
| `exec_bootstrap.go:48`, `exec_confirm.go:36`, `exec_control.go:115`, `exec_parts.go:77`, `exec_publish.go:34`, `exec_retention_release.go:55`, `exec_retention.go:209`, `exec_retention.go:284`, `exec_rewind.go:201`, `exec_state.go:119`, `reorg.go:98` | Store | `&blockTx{owner: s.Pool4Coordinator}` |

계획 3.4의 표에는 `exec_retention.go`, `exec_rewind.go`, `exec_state.go`, `reorg.go`가 빠져 있다. 구현은 이 다섯 곳도 바꿨다. 바꾸지 않았다면 컴파일이 실패했을 것이다(정보).

### 4.2 같음의 범위

예전에는 "같은 `*Store`"였고 지금은 "같은 `*Pool4Coordinator`"다. `Store`를 만드는 곳은 `newStore`(`store.go:98`) 하나다. 이 함수는 Store 하나에 Coordinator 하나를 새로 만든다. 그래서 두 판단은 같은 경우에 참이 된다. Store 값을 복사하는 코드도 없다.

### 4.3 돌연변이

owner 비교를 일부러 깨고 PostgreSQL에서 돌렸다. 결과는 validation-3.md 3장에 있다. 요약은 아래와 같다.

| 돌연변이 | 결과 |
| --- | --- |
| A. `boundTx`의 `tx.owner == s`를 `tx.owner == nil`로(`store.go:200`, 항상 거짓) | `TestQueuedWritesReadTheirOwn`, `TestQueuedWriteErrorsFailTheCommit` 실행이 멈췄고 20분 timeout panic으로 FAIL |
| B. `exec_raw_deletion.go:152`의 `!=`를 `==`로 | 6개 중 3개 FAIL |
| C. `executionReadBound`의 `v.owner == s`를 `v.owner == nil`로(`exec_read.go:30`) | `TestExecutionReadSnapshotUsesReservedFourthSlotAndRejectsWrites` FAIL |

세 경우 모두 테스트가 잡았다. 돌연변이마다 파일을 되돌렸다.

A는 잡히기는 하지만 단언이 아니라 교착으로 잡힌다. 블록 트랜잭션이 잡은 행 잠금을 바깥 쓰기가 기다리기 때문으로 보인다(확인 안 됨, 스택은 보지 않았다). 실패까지 20분이 걸린다. 두 테스트에 자체 deadline이 없어서다(정보).

owner 검사를 빼서 다른 Store의 컨텍스트를 받아들이게 만드는 돌연변이(항상 참)는 돌리지 않았다. 두 Store가 한 컨텍스트를 나누는 테스트를 찾지 못했다(`pkg/storage/postgres/*_test.go`에서 검색). 이 방향은 이 브랜치 전에도 덮이지 않았다(정보).

---

## 5. `TestRepositoriesDoNotTouchPool`

### 5.1 무엇을 잡나

Coordinator 메서드가 아닌 함수 본문에서 `.pool` 선택자를 세고, 파일별 개수를 표(`coordinator_gate_test.go:20-40`)와 `require.Equal`로 비교한다. 지금은 19개 파일, 31곳이다. 수신자 타입으로 판정하므로 P3A-4 이후 메서드가 저장소 타입으로 옮겨 가도 계속 센다. 리포지토리 파일에 새 직접 참조를 넣으면 실패한다. `dex.go`에 `func (s *Store) reviewProbe() { _ = s.pool }`를 넣자 `+ "dex.go": 1` diff로 실패했다. 지우자 다시 통과했다.

### 5.2 한계 (낮음)

- **`query_reader.go` 통째 제외.** 제외 이유는 맞다. 계획 3.3은 `query_reader.go`를 Coordinator 파일로 정했고, 이 파일의 `.pool` 두 곳은 `reservedQueryReader`가 같은 풀에서 빌리는 경로다. 하지만 파일 단위로 빼서 같은 파일에 들어온 `*Store` 메서드도 세지 않는다. `query_reader.go`에 같은 탐침을 넣자 테스트가 통과했다. 파일 대신 수신자 타입(`*reservedQueryReader`, `*queryReaderLease`)으로 빼면 같은 의도를 지키면서 이 틈이 닫힌다.
- **파일별 개수만 본다.** 같은 파일 안에서 한 곳을 지우고 다른 함수에 한 곳을 넣으면 통과한다. 현재 상태를 고정하는 래칫(ratchet)이다. "저장소는 풀을 쓰지 않는다"를 증명하지는 않는다. 그래도 새 직접 참조가 늘어나는 것은 막으므로 이 단계의 목적에는 맞다.
- 주석(`coordinator_gate_test.go:18`)은 "개수는 줄기만 한다"고 쓴다. 실제로는 `require.Equal`이라 줄어도 표를 고쳐야 통과한다. 의도한 동작이지만 주석과 조금 다르다(정보).

`TestOnlyOnePoolIsCreated`는 이미 import 경로로 판정한다(`pool_gate_test.go:18`, `pool_gate_test.go:26`). 지난 검토(review.md 5.2)가 권한 보강은 끝나 있다.

---

## 6. 계획과 다른 점

`genesisBalance`, `ClearChainData`, `describeToken`, `PrefetchBalances`가 `*Store`에 남았다. `progress-3.md:14-15`는 네 개 모두 "`*Store` 메서드를 불러서 Coordinator에서 컴파일되지 않는다"고 쓴다. 수신자를 임시로 바꿔 컴파일해 보았다.

| 메서드 | Coordinator로 옮기면 | 계획의 배정 | 판단 |
| --- | --- | --- | --- |
| `genesisBalance` (`assembly.go:59`) | 실패. `HasBalanceRecord`, `SetBalance`가 `*Store` 메서드다 | `AddressRepo`(3.3, P3A-7) | 이유가 맞다. P3A-7에 적혀 있다 |
| `describeToken` (`assembly.go:37`) | 실패. `history.DescribeToken`에 `s`를 `TokenMetadataStore`로 넘긴다 | 3.3에 이름 없음. `assembly.go`는 P3A-7 | 이유가 맞다. 어느 단계에서 옮길지는 적혀 있지 않다 |
| `ClearChainData` (`assembly.go:147`) | **컴파일된다.** `write`, `pool`, `inTx`, `schema`, `resetGenesisTried`와 패키지 함수만 쓴다 | Coordinator(3.3) | 이유가 틀렸다 |
| `PrefetchBalances` (`pending.go:106`) | **컴파일된다.** `boundTx`와 `blockTx` 필드만 쓴다 | `AddressRepo`(3.3, P3A-7 체크리스트) | `*Store`에 둔 것은 계획대로다. 편차가 아니다 |

조치 (낮음, 수정 필요):

- `progress-3.md:15`의 "같은 이유로"를 고친다. `ClearChainData`는 옮길 수 있었는데 남겼다고 쓰고, 어느 단계에서 옮길지 적는다. 계획대로라면 Coordinator다. `.pool`을 쓰므로 지금 `assembly.go`의 허용 개수 1이 이 메서드다.
- `describeToken`이 옮겨 갈 단계를 적는다. `TokenRepo`(P3A-7)가 자연스럽다.
- `PrefetchBalances`는 계획 3.3과 P3A-7 체크리스트에 이미 있다. 편차 목록에서 빼도 된다.

P3A-13의 `TestStoreIsFacadeOnly`가 `*Store` 본문 메서드 0건을 요구하므로 넷 다 결국 잡힌다. 그래서 동작 위험은 없고 기록 정확성의 문제다.

체크리스트(`checklist.md`의 P3A-3 칸)는 이 브랜치에서 체크되지 않았다. 지난 단계처럼 오케스트레이터가 머지 때 고치면 된다(정보).

---

## 7. 최신 main과 병합

`git merge-tree --write-tree HEAD origin/main`(`d844dd7`)은 충돌 없이 트리 `34af345c`를 냈다. 기준에서 main까지 바뀐 29개 파일 중 `pkg/storage`와 이 작업 문서는 없다. 병합 트리를 임시 디렉터리에 풀어 `go build ./...`, `go vet ./pkg/storage/... ./pkg/app/...`, AST·reflect 게이트 세 개를 돌렸고 모두 통과했다.
