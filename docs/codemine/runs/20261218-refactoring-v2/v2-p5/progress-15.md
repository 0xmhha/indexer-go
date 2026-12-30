# V2-P5 진행: P5-15 깨움 신호

## 만든 것

- `pkg/projection`에 `Signal`과 `Waker`를 더했다. 워커마다 버퍼 1 채널을 갖는다. `Notify`는 막히지 않는다.
- `capture.Store`가 `Commit`과 `Reset`에 성공하면 관찰 함수를 호출한다. 트랜잭션이 끝난 뒤다.
- 그 함수는 `capture.SessionConfig.OnCommit`으로 전달한다. 세션의 저장소와 재편성 복구의 저장소가 같이 쓴다.
- `pkg/app`이 관리 피드마다 `Signal` 하나를 만들고 작업마다 `Waker`를 하나씩 준다.
- summary, lookup, search의 50ms 대기 세 곳이 `Waker.Wait`를 쓴다. 최대 대기는 50ms 그대로다.

출력, 커서, 오류, 재시작 한도 64회, 2분 기한은 바꾸지 않았다.

## 결정과 이유

| 결정 | 이유 |
| --- | --- |
| summary의 generation 대기는 상태를 먼저 읽고 기다린다 | `Reset` 신호를 앞선 대기가 이미 받았을 수 있다. evmlookup의 대기와 같은 순서다 |
| 워커 테스트는 대기 함수를 인자로 받는 비공개 함수를 쓴다 | 최대 대기를 1시간으로 두고, 워커가 대기에 들어간 뒤 커밋한다. 시간 측정에 기대지 않는다 |
| `managed_feed.go`의 `project` 대기는 그대로 둔다 | `select` 안의 ticker라서 한 줄로 바뀌지 않는다 |

## 신호를 보내지 않는 쓰기

`Through`나 generation을 바꾸는 곳은 `Commit`과 `Reset`뿐이다.

- `Initialize`는 상태를 처음 만든다. 올리는 값이 없고, 세션은 워커가 이미 읽는 상태를 다시 쓰지 않는다.
- `control.go`, `gc.go`, `recovery.go`, `policy.go`의 `Finalize`, `required_supplement.go`는 상태의 다른 필드만 쓴다.
- 다른 프로세스의 커밋은 신호가 없다. 폴링이 찾는다.
- 커밋은 됐는데 오류가 돌아온 경우도 신호가 없다. 폴링이 찾는다.

## RED와 GREEN

`Signal`의 RED는 타입이 없어 난 컴파일 실패다. 나머지는 연결하기 전 코드에서 동작으로 실패했다.

- `TestCommitObserver`: 관찰 함수 호출 0회.
- `TestSummaryWorkerWakesOnCommit`, `TestLookupWorkersWakeOnCommit`: 커서가 앞으로 가지 않았다.
- `TestManagedFeedAppCaptureProjectionRestart`: 신호 대기가 `context deadline exceeded`.
- `TestProjectionTasksWakeSeparately`: 작업의 `Waker`가 nil.

`configuredOptions`에서 `OnCommit` 전달만 지워도 관리 피드 테스트가 실패한다.

독립 검토에서 정본이 아닌 블록을 만난 summary 워커의 대기에 테스트가 없다는 지적을 받아 `TestSummaryWorkerWaitsForTheNextGeneration`을 더했다. 대기를 빼면 실패한다.

세션 필드를 모두 비교하는 기존 테스트 두 개에는 `OnCommit`을 비우는 줄을 더했다.

## 깨움 지연

성능 측정은 하지 않았다. 테스트는 최대 대기가 1시간일 때 신호만으로 진행하는 것을 확인한다.

## 확인하지 않은 것

- 재편성 복구 저장소의 신호. 빠져도 폴링으로 완료해 테스트가 잡지 못한다.
- descriptor가 `Waker`를 워커에 넘기는 것. nil을 넘겨도 폴링으로 완료해 테스트가 잡지 못한다.
- 프로세스 둘이 같은 캡처 저장소를 쓰는 구성.
