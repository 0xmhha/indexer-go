# V2-P5 진행: reorg 뒤의 기능 상태와 늦은 backfill

## 바뀐 것

- 블록을 되돌리는 트랜잭션이 기능 상태도 함께 낮춘다. 꺼진 기능의 `through`는 남은 블록까지다.
- background backfill의 빈 구간은 남은 블록에서 끝난다. 남을 블록이 없으면 구간을 없앤다.
- background backfill은 매 단계 저장된 구간을 다시 읽는다. 구간 밖의 블록은 쓰지 않는다.
- backfill은 저장된 첫 블록부터 읽는다. 노드 상태 검사도 같은 블록을 본다.
- 색인한 DB에서 노드 상태 검사가 실패하면 `--reindex`를 안내한다. 시작 높이만 바꿔서는 backfill 시작이 옮겨지지 않는다.

## 설계 결정과 이유

| 결정 | 이유 |
| --- | --- |
| 상태 낮추기를 `pkg/fetch`의 rollback hook에 둔다 | 두 저장소와 실행 모드 rewind가 같은 hook을 쓴다. port와 Store 메서드는 늘지 않는다 |
| 블록마다 `h-1`로 낮춘다 | rollback이 중간에 실패해도 상태가 남은 블록과 맞는다 |
| Pebble의 첫 블록은 블록 키에서 찾는다 | 이전 릴리스가 저장한 블록에는 시각 색인이 없다. `port.FirstBlockReader`를 Pebble만 구현한다 |
| PostgreSQL의 첫 블록은 시각으로 찾는다 | 모든 블록 행에 시각이 있다. Store 메서드를 늘리지 않는다 |
| 첫 블록은 background backfill을 시작하기 전에 한 번만 찾는다 | 그 뒤에 아래로 저장되는 블록은 수집이 처리한다. rollback은 저장된 블록에서 멈춘다 |
| 읽을 블록이 없는 구간은 오류로 멈춘다 | 구간을 지우면 빠진 것이 가려진다. 상태에 남겨 둔다 |
| declared 모드의 시작 높이 처리는 그대로 둔다 | 블록을 저장소가 아니라 노드에서 읽는다 |

`through`가 0인 상태는 블록 0까지 처리했다는 뜻이다. 되돌리기는 genesis 위만 지우므로 이 값은 더 낮아지지 않는다.

## 검증

- 블록을 읽은 뒤 writer에 넘기기 전에 rollback을 넣는 시험을 `pkg/fetch`에 둔다. 소켓을 쓰지 않는다.
- 시각 색인 항목을 지운 Pebble DB에서 늦게 켠 기능이 새 색인과 같은지 `pkg/app`에서 본다.

## 남은 것

- declared 모드의 background backfill은 노드가 먼저 reorg한 순간에 새 가지의 로그를 읽을 수 있다. 이번 변경 전과 같다.
