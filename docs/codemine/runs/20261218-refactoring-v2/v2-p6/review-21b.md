# 리뷰 21b: 시스템 컨트랙트 조회의 생략한 필터

## 판정: 고친 뒤 머지

요청한 결함은 고쳐졌다. 상한과 페이지 크기는 그대로다. 다만 `proposer` 필터의 page 문제가 새 경로로 드러난다. 이것과 테스트 빈틈 2건을 고친 뒤 머지하는 것을 권한다.

경로는 `x/stablenet/systemcontracts/` 기준이다.

## 발견

### 1. 중간: `proposer`만 준 `proposals`가 일부만 돌려주고 끝났다고 알린다

- 위치: `api/resolvers.go:263`, `api/resolvers.go:273`
- page를 자른 뒤 `proposer`를 거른다. `hasNextPage`는 거른 뒤의 행 수로 정한다.
- HEAD는 `status`를 생략하면 빈 결과였다. 지금은 일부가 나온다.
- 확인한 자료: 일치 6건이다. `limit: 2`는 1건, 기본 page는 4건을 돌려주고 `hasNextPage: false`다. client는 여기서 멈춘다.
- `status`를 준 요청에는 전부터 있던 동작이다. 회귀는 아니다.
- 제안: `hasNextPage`를 거르기 전 `len(proposals)`로 정한다. 또는 저장소에서 거른다.

### 2. 낮음: 생략하지 않은 요청도 결과가 달라진다 (zero 컨트랙트)

- 위치: `store.go:874`, `api/resolvers.go:286`
- `contract`에 zero 주소를 주고 `status`도 준 요청이 해당한다. HEAD는 `[]`였다. 지금은 모든 컨트랙트의 것을 돌려준다.
- GraphQL과 JSON-RPC `getProposals`가 같다. GraphQL의 `contract: ""`도 같다.
- 의도한 설계로 보인다. JSON-RPC는 `contract`가 필수라 zero 주소가 "모두"를 고르는 유일한 방법이 된다.
- `docs/API.md`에는 생략만 적혀 있다. zero 주소의 뜻을 적어야 한다.

### 3. 낮음: `toBlock: "18446744073709551615"`를 명시한 요청도 달라진다

- 위치: `api/block_range.go:37` 아래 clamp
- `mintEvents`, `burnEvents`, `burnHistory`, `gasTipHistory`, JSON-RPC `getMintEvents`, `getBurnEvents`가 해당한다. HEAD는 `[]`였다. 지금은 전체(상한 있는 조회는 page)를 돌려준다.
- `toBlock+1`이 0이 되던 결함을 고친 것이다. 진행 문서의 변화 목록에는 없다.
- `"18446744073709551616"`은 전과 같다. 위 조회는 빈 결과이고 `depositMintProposals`, `minterConfigHistory`는 전체다.

### 4. 낮음: 테스트가 잡지 못하는 mutation 2건

- `api/resolvers.go:286`의 `address != (common.Address{})` 조건을 지워도 통과한다. 이 조건이 없으면 `"0xabc"` 같은 짧은 값의 기존 응답이 달라진다.
- `store.go:953`의 offset 건너뛰기를 status 검사 앞으로 옮겨도 통과한다. `status`를 주고 `offset`을 주는 scan 경로(모든 컨트랙트) 사례가 없다.

### 5. 참고: 비용

| 조회 | 행 상한 | 생략 시 |
|---|---|---|
| `mintEvents`, `burnEvents`, `burnHistory` | 100 | 상한 그대로 |
| `proposals`, `getProposals` | GraphQL 최대 page, JSON-RPC 100 | 상한 그대로 |
| `gasTipHistory` | 없음 | 전체 범위를 읽고 전부 돌려준다 |
| `minterConfigHistory`, `depositMintProposals` | 없음 | 전부 돌려준다. 읽는 양은 HEAD도 전체였다 |

- 생략한 요청의 결과는 `toBlock`에 큰 값을 준 요청과 같다. 1,024개 조합에서 불일치 0건이다.
- logs와 transactions의 10,000 블록 제한은 이 조회들에 원래 없다. 행 수 상한이 없는 3개는 HEAD에서도 큰 범위를 주면 같았다. 이번 범위 밖의 후속 과제로 둘 수 있다.
- `proposals`를 `status`만으로 고르면 page가 찰 때까지 모든 proposal을 decode한다. 일치가 드물면 전부 읽는다. PostgreSQL cursor는 256행씩 읽는다. 시간은 측정하지 않았다.

### 6. 참고: 전부터 있던 것

- `depositMintProposals`의 `status`는 저장 뒤 갱신되지 않는다. 저장 호출은 `parser.go`의 생성 event 하나뿐이고 값은 `VOTING`이다. `status: APPROVED`나 `EXECUTED`는 실제 색인 자료에서 늘 빈 결과다. 생략 시 전체가 `VOTING`으로 보인다. 별도 과제로 남길 것을 권한다.
- scan 경로의 순서는 컨트랙트, ID 문자열 순이다("10"이 "4"보다 앞). 색인 경로도 ID 문자열 순이다.
- `after`는 무시하고 `endCursor`는 null이다.

## HEAD와 작업 트리 비교

임시 test harness를 `-overlay`와 HEAD 사본에 넣었다. 같은 자료(블록 0부터 12건, 컨트랙트 3개)를 Pebble과 PostgreSQL 16에 저장했다. 이 package의 GraphQL 조회와 JSON-RPC method 10개를 실행했다.

- 조합: `fromBlock`, `toBlock` 각각 생략, null, `"0"`, `""`, 잘못된 값, 음수, 소수, 최댓값, 초과값. `status`, `contract`, `proposer`, pagination도 조합했다.
- 서로 다른 요청 10,681개 중 2,161개가 다르다. Pebble과 PostgreSQL의 결과는 HEAD와 작업 트리 각각에서 완전히 같다.
- 1,774개는 bound, `status`, `contract` 생략이나 `DepositMintProposal.to` 선택으로 설명된다.
- 나머지 387개는 발견 2(227개)와 발견 3(160개)이다.
- 잘못된 값, `"0"`, JSON-RPC 오류 message, 주소 인자 조회는 달라지지 않았다.

기존 client가 의존할 만한 변화:

- HEAD가 비어 있지 않던 답이 달라진 경우는 `toBlock`을 생략해 블록 0의 기록만 받던 조회뿐이다. 실제 chain의 블록 0에는 event log가 없으므로 사실상 빈 결과가 채워지는 변화다.
- 빈 결과를 받던 요청(생략, 발견 2와 3)이 이제 자료를 돌려준다. 이 빈 결과에 의존하는 client는 현실적이지 않다고 본다(의견).

## 호출자, 계약, snapshot

- `GetProposals` 호출자는 GraphQL resolver와 JSON-RPC handler뿐이다. consensus, verification, 다른 extension은 호출하지 않는다.
- `pkg/`, `internal/` 변경은 없다. port 계약과 저장 key, 쓰기 경로가 그대로라 rollback에 영향이 없다.
- `pkg/app`의 golden, snapshot, frontend, StableNet 테스트가 통과한다. snapshot 파일 변경은 없다.

## 실행한 것

| 항목 | 결과 |
|---|---|
| 비교 harness, `scripts/test-postgres.sh`(수정 없이 package 지정) | HEAD, 작업 트리 모두 통과 |
| `go test -race -count=1 ./x/stablenet/systemcontracts/...` | 통과 |
| `go test ./pkg/app -run 'Golden\|Snapshot\|Schema\|Frontend\|Stablenet\|StableNet'` | 통과 |
| `go vet ./x/stablenet/...`, `gofmt -l x/`, `git diff --check`, `check_docs.py` | 문제 없음 |
| mutation 28건(`-overlay`) | 26건 실패로 검출, 2건 생존(발견 4) |

## 확인하지 않은 것

- 작업 트리의 새 테스트(`stored_data_test.go`)는 PostgreSQL에서 따로 돌리지 않았다. 비교 harness만 PostgreSQL에서 돌렸다. mutation도 Pebble만이다.
- `make lint`, `make check-ast`, `make test`, `pkg/app` 전체.
- HTTP server를 띄운 요청, `api.max_offset`과 complexity 제한의 실행 확인.
- 대량 자료의 응답 시간과 memory.
