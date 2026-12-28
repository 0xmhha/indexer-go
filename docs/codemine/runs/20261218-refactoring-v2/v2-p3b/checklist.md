# V2-P3B checklist

기준 계획은 [plan.md](plan.md)다. 첫 번째 계획의 항목은 [deferred-designs.md](deferred-designs.md)와 git 이력에 있다. PG 표시는 `scripts/test-postgres.sh`가 필요하다는 뜻이다. 기능과 결함 수정은 RED를 먼저 만든다.

## 착수 전

- [x] V2-P3A와 V2-P6이 끝났다.
- [x] 첫 번째 계획의 "확인하지 않았다" 항목을 닫았다(facts-a~d).
- [x] 13장의 결정이 [작업 보드](../README.md)에 기록됐다.
- [x] 사용자가 구현을 승인했다(2026-12-24).

## P3B-A1 범위 조회

- [x] RED: `blocksRange`, `transactions` 범위의 문장 수 상한(PG).
- [x] 64블록 구간으로 `GetBlocks`를 호출한다. 두 드라이버에 같은 코드다.
- [x] 읽지 못한 블록만 건너뛴다. 실패한 구간은 원인과 관계없이 블록 단위로 다시 읽는다. 컨텍스트가 끝났으면 읽지 않는다.

## P3B-A2 주소별 거래

- [x] RED: `transactionsByAddress`와 필터 있는 조회의 문장 수 상한(PG).
- [x] 후보를 묶어 거래와 receipt를 읽는다. 커서, 순서, 개수는 그대로다. 블록 시각은 선택 포트 `port.BlockTimeReader`로 1문장에 읽는다([progress-A2](progress-A2.md)).

## P3B-A3 통계

- [x] RED: 주소, 가스, 순위 통계의 문장 수 상한(PG).
- [x] 묶음 읽기로 바꾼다. 계산 코드와 결과는 그대로다. 손상된 블록의 주소 통계 시각만 다르다([progress-A3](progress-A3.md)).
- [x] 컨텍스트 종료를 테스트한다. 작업량 상한은 새로 만들지 않았다. 이 통계들의 응답에는 `scannedThrough`가 없어 계획 4장대로 시간 제한만 지킨다.

## P3B-B1 질의 구조와 컴파일러

- [x] RED: SEC-09 (a), (b).
- [x] `Catalog`, `Spec`, 연산자 상수, 컴파일러. 전역 등록과 원시 SQL 필드가 없다.
- [x] 조인 세 표, 유일한 정렬 키, 커서. 퍼즈 테스트.

## P3B-B2 실행기 (PG)

- [x] `port.RelationalReader`(선택 포트)와 읽기 전용 트랜잭션.
- [x] 스냅샷 안에서는 savepoint를 쓴다. 트랜잭션을 겹쳐 열지 않는다.
- [x] `set_config`로 시간 제한. 57014 분류. 만료 뒤 연결 재사용.
- [x] 세마포어(색인하는 프로세스 1, `api` 역할 최대 4). 기다리다 컨텍스트가 끝나는 경우. race 200회(`GOMAXPROCS=1`, 기본값).
- [x] `TestPool4NonStarvationUnderQueryEngine`, `TestQueryVisibleHeight`.
- [x] `api` 역할처럼 예약 연결이 없는 경우.

## P3B-B3 첫 소비자 (PG)

- [x] 방향, 높이, 성공 여부를 SQL로 거른다. 바꾼 점: SQL로 거를 것이 없는 필터만 지금 경로로 답한다. 나머지 필터가 섞여도 SQL은 후보를 줄이고 Go가 판정한다.
- [x] `TestPostgresMatchesPebble`에 필터 조합을 더한다.

## P3B-C1 필터 컬럼 (PG)

- [x] 마이그레이션 26: NULL 허용 컬럼 네 개, 뷰 두 개 재생성.
- [x] 일반 쓰기와 실행 모드 writer가 같은 함수로 채운다. `ON CONFLICT DO UPDATE`도 갱신한다. `MaxUint64`, 4바이트보다 짧은 입력.
- [x] 기존 실행 모드 테스트와 골든이 그대로다.

## P3B-C2 백필 (PG)

- [x] `Fetcher.Exec`로 높이 구간마다 채운다. 진행 높이를 같은 트랜잭션의 `meta`에 적는다. 끝 높이를 고정한다.
- [x] 재개, 멱등, 도중 롤백, 도중 수집, 실행 모드 DB에서 하지 않음.
- [x] 되돌리는 SQL을 `docs`에 두고 테스트한다.

## P3B-C3 남은 필터 (PG)

- [x] 금액, 메서드, 가스 필터와 GraphQL `transactions` 범위 조회의 `type`을 옮긴다.
- [x] 백필이 끝난 DB에서만 SQL로 거른다. 끝나기 전과 후의 응답이 같다.

## P3B-D1 확장 마이그레이션

- [x] 형태를 v2-p4와 v2-p5 계획에 반영한다. 코드는 만들지 않는다. 구현할 때 맞출 곳은 [계획 7장](plan.md)의 표에 있다.

## P3B-E1 blob 요금

- [x] RED: 가격이 없는 blob receipt에서 잔액이 노드와 다르다. 재현되지 않으면 이 항목을 닫고 이유를 적는다.
- [x] 가스를 낸 계정만 `resync`로 맞춘다. 상태가 없을 때 실패, `allow_pruned_state: true`일 때 경고를 테스트한다.

## 마무리

- [x] 게이트마다 근거를 적은 마감 검증. 구현에 참여하지 않은 쪽이 한다([closing-validation](closing-validation.md)).
- [x] 증명하지 않은 것을 적는다: 운영 DB, 대용량 백필 시간, 인덱스 효과.
