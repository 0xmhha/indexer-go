# P3B-B3 진행 기록: 첫 소비자

브랜치 `feat/address-list-query`, 기준 `9ff555bf`(B2 머지 뒤). 대상은 [계획](plan.md) 5장의 첫 소비자다. `pkg/query`는 고치지 않았다. `relational.go`에는 짧게만 기다리는 읽기를 더했다(아래 "동시 요청").

## 설계

- SQL은 후보를 줄이기만 한다. 판정은 지금처럼 `history.AddressTransactionPage`와 `MatchTransaction`이 한다.
- 필터 번역은 `pkg/storage/postgres/address_filter.go`의 `narrowAddressFilter` 한 곳이다. C3은 여기에 조건을 더한다.
- `AddressRepo`는 `port.RelationalReader`를 `newStore`에서 받는다. 그래서 `RelationalRepo`를 먼저 만든다.
- 위치는 `Spec.After`가 아니라 `address_transactions.id >= afterID+1` 필터다. 커서 형식과 목록 이름이 그대로라 두 경로의 커서가 서로 이어진다.
- `transaction_receipt` 조인은 `successOnly`일 때만 한다.
- `bigint`에 담지 못하는 높이 경계는 SQL에서 뺀다. Go가 판정한다.
- 한 질의는 200행까지다. `more`는 다음 커서가 있는지로 정한다.

## 필터별 문장

블록 트랜잭션도 스냅샷도 아닌 요청의 후보 묶음 하나를 기준으로 한다.

| 필터 | 문장 |
| --- | --- |
| 기본값, 금액, 메서드, 가스, 수수료 대납, `MaxInt64`보다 큰 `toBlock` | 목록, 거래, receipt (3) |
| 보냄, 받음, `fromBlock`, `toBlock` | begin, 시간 제한, 좁힌 질의, rollback, 거래, receipt (6) |
| `successOnly` | 위와 같고 질의가 receipt를 조인한다 (6) |

방향이 "전체"인 OR 조건은 다른 조건이 있을 때만 함께 보낸다. 혼자서는 수수료 대납자 항목만 빼므로 지금 경로를 쓴다. `TestAddressFilterStatements`가 이 표와 "보냄"의 SQL을 고정한다.

기존 `TestAddressListReadsUseBatches`의 `transactionsByAddressFiltered`는 4문장에서 7문장이 됐다. 그 필터에 `toBlock`이 있어 좁힌 질의를 쓰기 때문이다.

## 실패와 대체

- 질의가 실패하면, 시간 초과를 포함해, 그 요청은 마지막 위치부터 전체 목록을 읽는다. 뒤 묶음도 질의를 다시 하지 않는다.
- 요청의 컨텍스트가 끝났으면 그 오류를 답한다.
- 대체할 때 경고 로그를 한 번 남긴다. 질의가 계속 실패해도 응답은 같으므로 이 로그로만 알 수 있다.

## 동시 요청

- 색인하는 프로세스는 스냅샷 밖의 관계형 읽기에 슬롯이 하나다. 좁힌 질의를 쓰는 요청들은 묶음마다 이 슬롯을 차례로 기다린다.
- 슬롯은 질의 하나 동안만 잡는다. 거래와 receipt를 읽는 동안에는 잡지 않는다.
- 처음 구현은 슬롯과 연결을 요청의 기한까지 기다렸다. 느린 질의가 겹치거나 풀의 연결이 모두 쓰이면, 전에는 성공하던 요청이 시간 초과로 실패했다. API가 예약한 연결은 이 질의가 쓰지 않기 때문이다. `TestAddressFilterFallsBack/no slot`으로 두 경우를 재현했다.
- 그래서 이 읽기는 슬롯과 연결을 합쳐 100ms까지만 기다린다(`briefRelational`). 그 안에 얻지 못하면 전체 목록 읽기로 넘어간다. 이 경우는 로그를 남기지 않는다.
- 문장의 시간 제한은 요청에 남은 시간의 절반까지다. 나머지는 전체 목록 읽기의 몫이다(`deadline` 테스트).
- 다른 소비자가 쓰는 `QueryRows`는 그대로 기한까지 기다린다.
- 실행 모드의 API 요청은 스냅샷 안이라 슬롯을 거치지 않는다.

## 실행 계획

리뷰에서 거래 100만 건, 한 주소가 그 절반을 가진 데이터로 `EXPLAIN`을 확인했다. 일치하는 거래가 앞에 있으면 상한에서 멈춘다(1ms 미만). 일치하는 거래가 없으면 `transactions`를 순차로 읽는다(50~60ms). 좁은 높이 범위가 목록의 뒤쪽이면 `address_transactions`의 기본 키를 따라 전부 확인한다(약 800ms). 표가 훨씬 크면 이 경우는 2초 제한에 걸리고 전체 목록 읽기로 넘어갈 수 있다. 큰 표에서는 측정하지 않았다.

## 받아들인 차이

- 저장된 행이 디코딩되지 않아도 SQL이 이미 뺀 행이면 페이지가 실패하지 않는다. 전에는 실패했다.
- 좁힌 질의의 저장소 오류는 요청 오류가 되지 않는다. 전체 목록 읽기가 성공하면 그 답을 준다.

## 계획과 다른 점

계획은 "나머지 필터는 지금 경로"라고 읽힌다. 나머지 필터가 방향, 높이, 성공 여부와 섞이면 SQL로 먼저 줄이고 Go가 판정한다.

## RED

`historical.go`를 이전 것으로, `address_filter.go`를 빈 파일로 바꾼 overlay로 `TestAddressFilterStatements`를 실행했다.

```text
--- FAIL: TestAddressFilterStatements/sent
    expected: []string{"begin", "limit", "narrowed", "rollback", "transactions", "receipts"}
    actual  : []string{"list", "transactions", "receipts"}
```

## 변형 검사

조건을 하나씩 바꾼 overlay를 만들고 `TestAddressFilter(MatchesPebble|ManyCandidates|ShowsPublished)`를 실행했다.

| 변형 | 결과 |
| --- | --- |
| 보냄과 받음을 맞바꿈 | 실패 |
| `fromBlock`을 1 올림(`>=`가 `>`) | 처음에는 통과, 높이별 비교를 더한 뒤 실패 |
| `toBlock`을 1 내림(`<=`가 `<`) | 처음에는 통과, 높이별 비교를 더한 뒤 실패 |
| 성공 status를 바꿈 | 실패 |
| 위치를 하나 건너뜀 | 실패 |
| "전체"의 OR에서 `to` 제거 | 실패 |

## 검사와 결과

| 검사 | 결과 |
| --- | --- |
| PostgreSQL `-run 'TestAddressFilter\|TestAddressList\|Contract\|Assembly\|Facade\|TestRepositories\|TestStore\|GraphQL\|Relational\|TestQuery\|Pool4\|Statistics'` | 통과 |
| 같은 묶음에서 `Contract`, `GraphQL`, `TestQuery`, `Pool4`, `Statistics`를 뺀 것을 `-race`로 | 통과 |
| PostgreSQL `TestPostgresMatchesPebble`(필터 조합 7개 추가) | 통과, 800건과 666건 비교 |
| `pkg/app`의 골든과 스냅샷, `pkg/chains`, `pkg/core/port`, `internal/storage/history` | 통과 |
| `gofmt`, `go build`, `go vet`, `make lint`(0 issues), `make check-ast`(새 위반 0), `check_docs.py`, `git diff --check` | 통과 |

## 확인하지 않은 것

- 성능은 측정하지 않았다. 선택도가 낮은 조건은 문장만 늘어난다. 선택도가 높은 조건이 긴 목록에서 2초 안에 끝나는지도 확인하지 않았다.
- PostgreSQL 전체 모음은 돌리지 않았다.
- 새 고루틴이 없어 race 200회는 돌리지 않았다.
- 수수료 대납 필터는 SQL로 옮기지 않았다. 대납 거래가 있는 데이터로는 이 필터를 비교하지 않았다. 무작위 비교는 해석 체계를 연결하지 않은 `false`만 본다.
