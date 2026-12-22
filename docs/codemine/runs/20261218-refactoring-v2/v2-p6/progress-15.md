# P6-15 구독 색인 진행 기록

브랜치 `feat/subscription-index`.

## 1. 설계

`Engine.Publish`는 이벤트 타입의 모든 구독에 `match`를 호출했다. 이제 맞을 수 있는 구독에만 호출한다. 받는 대상과 순서는 같다.

- `Conn.Subscribe`와 `Conn.SubscribeFrom`은 함수 대신 `Selector{Keys, Match}`를 받는다.
- 이벤트의 키는 `Engine.SetKeys(eventType, KeyFunc)`로 정한다. `pkg/stream`은 키의 뜻을 모른다.
- 색인은 후보를 좁히기만 한다. 받을지는 `Match`가 정한다. 따라서 `Keys`는 `Match`가 참이 되기 위한 필요조건이어야 한다.
- 키가 16개(`maxKeys`)를 넘는 구독은 키 없는 구독으로 다룬다. 등록과 해제 비용의 상한이다.
- 키가 없는 구독과 키 함수가 없는 타입의 구독은 전처럼 모든 이벤트를 본다. 키 함수가 모르는 이벤트면 그 타입의 구독을 전부 본다.
- 구독마다 등록 순번을 준다. 버킷은 순번 순이므로 병합하면서 중복을 없앤다.
- `Stats().Subscriptions`는 구독을 한 번씩 센다. 키로 색인한 수는 `Stats().Keyed`다.

### 1.1 종류별 키

구독 하나는 조건 절 하나에서만 키를 만든다. 절끼리는 모두 참이어야 하므로 하나면 충분하다.

| 구독 | 키 |
| --- | --- |
| `logs` | 주소, 없으면 처음으로 비어 있지 않은 토픽 위치의 값(위치 포함) |
| `newTransaction` | `from`, 없으면 `to`, 없으면 `addresses`(보낸 쪽 또는 받는 쪽) |
| `dexTrade`, `systemContractEvents` | 컨트랙트 주소, 없으면 이벤트 이름 |
| 그 밖 | 없음 |

블록 범위와 금액 범위는 키로 쓰지 않는다. `removed` 로그와 거래는 주소와 토픽이 같으므로 따로 다루지 않는다.

### 1.2 lock-free 맵 대신 잠금을 쓴 이유

checklist는 `Publish`가 잠금 없이 읽는 구조를 적었다. 여기서는 다르게 했다.

- 키별 맵을 통째로 복사해 바꾸면 구독을 하나씩 더할 때 비용이 구독 수의 제곱이 된다. 1만 건이면 맵 항목을 약 5천만 번 옮긴다.
- 타입마다 `sync.RWMutex`를 두고, 이미 읽힌 원소는 고치지 않는다. 더할 때는 가장 최신 슬라이스의 끝에만 쓰고, 뺄 때는 새로 만든다. `Publish`는 버킷을 모으는 동안만 읽기 잠금을 잡는다. 비교, 인코딩, 전달은 잠금 밖에서 한다.
- `Publish`는 `pubMu`로 이미 한 번에 하나씩 돈다. 읽기 잠금끼리 다툴 일이 없다.
- 단점: 구독을 더하거나 뺄 때 같은 타입의 `Publish`가 잠깐 기다릴 수 있다.

잠금 순서는 `Engine.pubMu`, `Engine.mu`, `typeIndex.mu`다. `Conn.mu`는 `typeIndex.mu`를 잡은 채로는 잡지 않는다.

### 1.3 함께 고친 것

`SubscribeFrom`은 연결이 그사이에 닫혀도 구독을 색인에 넣을 수 있었다. 그러면 그 구독이 남는다. 이제 `Subscribe`와 같이, 아직 유효할 때만 넣는다.

## 2. 비용

- 구독을 빼는 비용은 그 구독이 든 버킷의 크기에 비례한다. 키가 없는 구독은 전처럼 목록 크기에 비례한다.
- 구독을 더하는 비용은 키 수에 비례한다. 버킷 크기와는 무관하다(용량이 찰 때만 복사한다).
- 이벤트에 걸린 버킷이 둘 이상이면 이벤트마다 병합한다.

## 3. 시험

| 시험 | 확인하는 것 |
| --- | --- |
| `pkg/stream/index_test.go` | 1만 구독에서 `match` 호출 수, 등록 순서와 중복 제거, `Stats`, 1만 건 추가와 삭제의 할당량, 끝난 뒤 빈 버킷 없음, `SubscribeFrom`, 동시 구독과 해제와 종료와 발행 |
| `pkg/api/graphql/subscription_index_test.go` | `FuzzSubscriptionIndex`(선형 비교와 대상, 순서 대조), 필터별 키 수, 토픽 위치, 실제 subscribe 메시지의 색인 |
| `internal/features/dex/api`, `x/stablenet/systemcontracts/api` | 실제 필터 빌더와 WebSocket으로 받는 대상과 순서 |

거래 필터의 `addresses` 절은 지금 클라이언트가 만들 수 없다. 퍼즈 시험에서 직접 넣었다.

RED는 색인을 끈 변이로 확인했다. 시험을 구현보다 먼저 쓰지는 않았다.

### 3.1 결과

| 명령 | 결과 |
| --- | --- |
| `gofmt`, `go vet ./...`, `go build ./...` | 통과 |
| `go test -race -count=1 ./pkg/stream/... ./pkg/api/... ./internal/features/dex/... ./x/stablenet/...` | 통과 |
| `go test -count=1 ./pkg/app -run 'Subscription\|Resume\|Stream\|DEX\|Dex\|Notification'` | 통과 |
| 동시성 시험 `-race -count=200`, `GOMAXPROCS=1`과 기본값 | 통과 (`pkg/stream`, `pkg/api/graphql`, 확장 두 곳) |
| `FuzzSubscriptionIndex` 60초 | 통과, 134,849회 실행 |
| `GOTOOLCHAIN=go1.26.8 make lint`, `make check-ast`, `check_docs.py` | 통과 |

lint는 처음에 새 시험의 `errcheck` 3건으로 실패했다. 고친 뒤 lint와 해당 세 패키지 시험을 다시 돌렸다. 퍼즈 시험은 처음에 명령 인자를 잘못 주어 실행되지 않았고, 다시 돌렸다.

### 3.2 변이

`go test -overlay`로 18개를 넣었다. 17개가 잡혔다.

- 남은 것: 버킷 슬라이스를 복사하지 않고 `append`한다. 가장 최신 슬라이스 뒤에만 쓰고, 삭제는 새 배열을 만든다. 그래서 읽는 쪽이 보는 원소는 바뀌지 않아 동작이 같다.
- 처음에 남았다가 시험을 더해 잡은 것: 토픽 위치를 양쪽에서 무시한다. 해제된 구독도 색인에 넣는다.

## 4. 확인하지 않은 것

- 전체 시험 묶음, PostgreSQL 시험, SLO 부하 시험은 돌리지 않았다.
- 실제 트래픽 분포의 발행 지연은 측정하지 않았다.

## 5. 리뷰 뒤에 바꾼 것

`review-15.md`의 지적을 고쳤다.

- 키가 16개를 넘으면 색인하지 않는다.
- 더할 때 버킷을 복사하지 않는다. 3.2에서 동작이 같다고 확인한 변이와 같은 방식이다.
- 후보를 정렬하지 않고 병합한다.
- 시험을 더했다: `TestManyKeysAreNotIndexed`, `TestCandidatesAreStable`(발행이 잡은 후보가 구독 변경에 영향받지 않음), `TestUnexpectedKindsAreNotKeyed`.

옛 코드와 새 코드를 번갈아 3회 측정한 최솟값이다.

| 측정 | 고치기 전 | 고친 뒤 |
| --- | --- | --- |
| 같은 키 1개, 5,000건에서 1건 추가와 해제 | 17.8µs, 98KB | 13.9µs, 41KB |
| 같은 키 16개 | 291µs, 1.6MB | 184µs, 0.7MB |
| 같은 키 90개 | 1,512µs, 8.9MB | 10.8µs, 43KB |
| 버킷 두 개에 나뉜 1만 건의 발행(모두 불일치) | 250µs | 34µs |

고친 뒤 동시성 시험 `-race -count=200`(`GOMAXPROCS=1`과 기본값), 퍼즈 30초(86,355회)가 통과했다.
