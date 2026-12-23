# 리뷰 21c: 최근 목록의 offset 페이지

## 판정: 머지 가능

결함은 고쳐졌다. 쪽을 이으면 전체 목록과 같다. 1쪽의 차이는 의도한 것뿐이다. 아래 확인은 첫 구현을 대상으로 했다. 발견 1과 2를 고친 뒤의 확인은 `progress-21c.md`에 있다.

## 발견

### 1. 중간, 고침: 건너뛴 레코드를 모두 읽는다

첫 구현은 API가 건너뛸 레코드까지 읽은 뒤 잘랐다. 두 읽기가 `port.Page`를 받도록 바꿨다. 저장소가 index에서 건너뛰거나(Pebble) `OFFSET`을 쓴다(PostgreSQL). 비용은 다른 cursor 목록과 같다.

### 2. 낮음, 고침: 테스트가 잡지 못하는 변형 2건

overflow 방어는 코드가 없어졌다. PostgreSQL 기본 limit 변형은 새 테스트가 잡는다.

### 3. 낮음: 같은 블록의 항목을 지나는 쪽을 검사하는 테스트가 없다

- `pkg/api/recent_paging_test.go`는 블록마다 한 건을 넣는다. 리뷰에서는 블록마다 12건을 넣어 확인했고 문제가 없었다.

### 4. 참고: port 계약이 바뀌었다

두 메서드가 `port.Page`를 받고 다음 cursor를 돌려준다. 저장소 안의 구현은 둘뿐이고 둘 다 따른다.

### 5. 참고: `installedModules`의 같은 블록 순서가 두 드라이버에서 다르다

- Pebble은 checksum 표기 문자열 순서이고 PostgreSQL은 byte 순서다. 각 드라이버 안에서는 전순서이고 읽을 때마다 같다. HEAD부터 있던 차이다.

## 확인한 것

### 요청한 항목

1. **쪽 잇기:** Pebble과 PostgreSQL에서 0, 9, 10, 11, 99, 100, 101, 230건을 넣었다. 블록마다 12건이다. 모든 쪽이 전체 목록의 해당 구간과 같았다. 중복과 누락이 없다.
2. **limit과 offset:** limit 생략, 음수, 0, 최대, 최대 초과와 offset 생략, 음수, 0, 상한, 상한 초과, `Int` 범위 밖을 조합했다. 0 이하의 limit은 10, 음수 offset은 0으로 읽는다. 상한 초과는 `OFFSET_TOO_LARGE`다.
3. **다른 호출자:** `GetRecentUserOps`와 `GetRecentModuleEvents`를 부르는 곳은 두 GraphQL resolver뿐이다. JSON-RPC, REST, 구독, 확장, examples에는 없다.
4. **HEAD와 비교:** 같은 요청 5,984건을 두 tree에 보냈다. offset이 0인 응답의 차이는 목록이 limit에서 끝날 때의 `hasNextPage`뿐이다(108건). 나머지 차이는 offset이 있는 요청이다.
5. **Pebble:** limit으로 미리 할당하지 않는다. iterator는 `defer`로 닫는다. index만 있고 레코드가 없는 항목을 건너뛰는 코드는 바뀌지 않았다(코드로 확인).
6. **golden 6줄:** 저장소에 요청하는 건수가 `limit`에서 `limit + 1`이 됐다. 변경으로 설명된다.

### 변형 검사

| 변형 | 결과 |
| --- | --- |
| window에서 `+1` 제거, `+2`로 변경 | 잡힘 |
| offset 자르기 제거 | 잡힘 |
| `hasNextPage`, `hasPreviousPage` 경계 변경 | 잡힘 |
| Pebble 저장소 2곳에 상한 복원 | 잡힘 |
| PostgreSQL 저장소 2곳에 상한 복원 | 잡힘 |
| overflow 방어 제거 | 통과(발견 2) |
| PostgreSQL 기본 limit 변경 | 통과(발견 2) |

`userOperations`의 PostgreSQL 상한 변형은 `pkg/api`가 잡았다. 같은 실행의 `pkg/storage/postgres`는 시간 초과로 끝났다.

### 검사 실행

- `-race` 통과: `pkg/core/port`, `pkg/api`, `pkg/api/graphql`
- `-race` `pkg/storage`: 통과. 기본 10분 제한으로는 시간 초과였고 늘려서 통과했다.
- `-race` `pkg/storage/postgres`: `TestCapturePublicationLocks` 1건이 migration 시간 초과로 실패했다. 이 테스트만 3회 다시 실행해 통과했다. 나머지는 통과했다. 장비에 다른 테스트가 함께 돌고 있었다.
- 통과: `pkg/app`의 관련 테스트, `go build ./...`, `go vet`(`pkg/api`, `pkg/storage`, `pkg/core`), `gofmt -l`, `git diff --check`
- PostgreSQL은 일회용 container를 썼다.

## 확인하지 않은 것

- `make lint`, `make check-ast`, `check_docs.py`, 전체 `go test ./...`
- client가 연결을 끊은 뒤 실행 중인 읽기가 멈추는지
