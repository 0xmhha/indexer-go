# V2-P5 진행: P5-10 뒤 절반, PostgreSQL 선언 표

## 만든 것

- `features.records.v2`를 켜면 선언한 표를 `declared_<name>` 테이블에 저장한다. 설정 규칙은 `docs/CONFIG.md`에 있다.
- 선택 포트 `port.DeclaredTableStore`가 생겼다. 메서드는 `SaveDeclaredRow`, `ResetDeclaredTable`, `ListDeclaredRows`다.
- 표마다 확장 네임스페이스 `declared_<name>`을 쓴다. 번호는 1이고 체크섬은 DDL의 것이다.
- `pkg/query`에 `text`, `jsonb` 종류와 `Catalog.Extend`를 더했다. 선택 열 상한은 64에서 69로 올렸다.
- 조회 API(GraphQL, JSON-RPC)는 만들지 않았다. P5-10 계획이 요구하지 않는다.

## 결정과 이유

| 결정 | 이유 |
| --- | --- |
| 같은 로그 위치의 행은 `DO NOTHING`이다 | 백필이 라이브 행을 갱신하면 `undo_height_guard`에 걸린다 |
| v1에서 v2로 바꾸면 v2 테이블을 비우고 백필한다 | 전에 v2로 돌린 적이 있으면 남은 행이나 다른 DDL이 있을 수 있다 |
| v1 레코드 조회는 v2 표를 거절한다 | 빈 목록이나 옛 레코드를 답하지 않는다 |
| reset과 새 상태 기록은 writer의 트랜잭션 하나다 | 커밋 전에 죽으면 옛 테이블, 원장, 상태가 그대로 남는다 |
| 정의가 다르고 행이 없는 테이블은 시작할 때 다시 만든다 | 지울 것이 없다. `--reindex` 뒤나 첫 블록 전에 정의를 바꿔도 시작한다 |
| execution 모드 DB는 확장 테이블을 받지 않는다 | 그 모드의 되감기는 `undo_block`을 쓰지 않는다 |
| Pebble에서 v2는 시작을 거절한다 | 관계형 테이블이 없다 |

결정 노트는 v1에서 v2를 "확장"으로 적었다. 구현은 `PartReplaced`라는 종류를 더해 허가 없이 reset한다.

## 확인한 것

- `pkg/app`: 색인과 조인, 여러 블록 재편성, 늦게 켜기, 뺐다가 다시 넣기, 두 프로세스 동시 시작, api 역할, 상한과 잘못된 값.
- `pkg/app`: declared 모드 두 가지, 커밋 직전 실패를 넣은 rebuild, v1과 v2 왕복, reindex, 조회 거절.
- `porttest.DeclaredTables`와 PostgreSQL의 undo, execution 모드 거절 테스트.
- `pkg/declared`: DDL 문장을 고정하는 테스트. 이 문장이 바뀌면 기존 DB가 시작하지 못한다.

## 남은 것과 한계

- 표 단위 기록 이전의 DB가 `records` 상태를 이어받으면, v2 표도 이미 채운 것으로 본다. 그런 DB는 `--reindex`한다.
- `rebuild`에 적은 표는 정의가 같은데 DDL 생성 코드만 바뀌면 쓰기가 실패한다. DDL 고정 테스트가 이를 막는다.
- 상한과 대용량 데이터에서의 성능은 측정하지 않았다.
