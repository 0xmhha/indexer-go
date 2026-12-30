# V2-P5 진행: P5-11, P5-12, P5-13

P5-10 뒤 절반이 재빌드와 Pebble 거부를 이미 만들었다. 이번에는 남은 테스트를 쓰고 전역 상태를 없앴다. 항목별 테스트 이름은 [체크리스트](checklist.md)에 있다.

## 재빌드 방식

`ResetDeclaredTable`은 테이블을 `DROP`하고 새 DDL로 다시 만든다. `TRUNCATE`는 열 구성을 바꾸지 못한다.
테이블, 원장 행, 새 상태는 writer의 트랜잭션 하나에서 바뀐다. 읽는 트랜잭션은 5초까지만 기다린다.

## 주입

- `records.Tables`가 한 체인의 계획을 담는다. `App.service("records")`가 이것을 돌려준다.
- GraphQL 확장은 `Extension.Service`로 받는다. 단일 체인과 멀티체인이 이미 쓰는 경로다.
- `App.services`에는 넣지 않았다. 넣으면 `/version`의 기능 목록과 종료 단계가 달라진다.
- `LookupRecords`는 계획을 인자로 받는다. 예제의 HTTP 경로는 설정을 받지 못해 `port.RecordReader`로 직접 읽는다.

## 확인한 것

새 테스트는 현재 코드의 동작을 고정하는 것이라 처음부터 통과한다. 다음처럼 코드를 잠깐 바꿔 실패하는 것을 확인했다.

| 바꾼 것 | 실패한 테스트 |
| --- | --- |
| 확장을 "변화 없음"으로 판정 | `TestDeclaredTablesGainContract` |
| 백필 진행 기록이 정의를 잃음 | `TestRecordsRebuildResumes`, `TestDeclaredTablesReadDuringRebuild` |
| 계획을 주입하지 않음 | `TestRecordsServedByAPIRole`, `TestMultiChainDeclaredMode`, `TestRecordsFromDeclaredTables` |

## 남은 한계

- 다시 채우는 동안 조회는 일부만 돌려준다. 조회 결과에는 완료 표시가 없고 기능 상태의 gap으로만 안다. v2 조회 API를 만들 때 gap을 확인해야 한다.
- 표 단위 상태가 없던 DB를 v2로 바로 시작하면 v2 표를 이미 채운 것으로 본다. 백필이 생기지 않는다.
  - 릴리스한 버전에는 이런 DB가 없다. `records`와 표 단위 상태는 모두 v0.2.0에 처음 들어갔다. 그래서 고치지 않는다.
  - `ReconcileUnits`에 `records` 상태만 넣으면 job이 없고 active로 기록되는 것을 확인했다.
  - 고친다면 상태를 이어받을 때 저장된 정의를 빈 값으로 `EvolvePart`에 묻는다. v2 표면 `PartReplaced`를 답해 처음부터 채운다.
  - 지금의 우회: v2 없이 한 번 시작한 뒤 켜거나 `--reindex`한다.
