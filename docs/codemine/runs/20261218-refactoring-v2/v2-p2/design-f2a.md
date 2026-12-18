# V2-P2-f2a 설계서: 두 네이티브 저장소 흐름의 의도적 차이

## 1. 결론

결정 D7에 따라 두 `store.go`를 합치지 않는다. 이 문서는 두 흐름의 차이를 단계별로 적고, 어느 쪽이 의도이고 어느 쪽이 우연인지 가른다.

차이는 크게 네 곳이다. 마커 위치, 락 방식, 네이티브 DB 접근 방식, 시작 차단 조건이다. 앞의 세 가지는 DB 종류가 다르고 문서가 요구해서 생긴 의도적 차이다.

결정이 필요한 우연 후보는 둘이다(원본 락 해제 순서, 락 파일 모드). 모두 확인 안 됨이다. 별도로 Arc `Release`의 sync 누락이 있다. 안전을 깨지는 않는다.

- 기준 코드: `refactor/execwire-cowstore` (f1 적용 후). 약칭: Arc는 `x/arc/nativestore/store.go`, SN은 `x/stablenet/executor/nodestore/store.go`.
- 같은 동작을 고정한 특성화 테스트가 두 패키지의 `store_characterization_test.go`에 있다. 이 문서의 "사실" 항목은 그 테스트가 뒷받침한다.
- 이번 변경은 테스트와 문서뿐이다. 운영 코드는 바꾸지 않았다.

---

## 2. 단계별 대조

판정 기호는 같음, 다름(의도), 다름(우연?)이다. "우연?"은 의도를 입증할 근거를 못 찾았다는 뜻이다.

### 2.1 열기: 경로 계산과 검증

| 항목 | Arc | SN | 판정 |
| --- | --- | --- | --- |
| 함수 | `paths` `store.go:57-101` | `paths` `store.go:45-73` | |
| `DataDir` 의미 | 네이티브 DB 디렉터리 자체 | 노드 디렉터리. DB는 `<DataDir>/indexer-stablenet/chaindata`(`:63-68`) | 다름(의도) |
| 예약 이름 | 기준 이름에 `.execution-retention`이 들어 있으면 거부(`:58`) | 검사 없음 | 다름(의도) |
| 권한 | 데이터 디렉터리와 부모 모두 0700, 소유자 확인(`:73,88,77,92`) | 노드 디렉터리 0700과 소유자, 인스턴스 디렉터리 소유자(`:55,59,64`) | 다름(의도) |
| 데이터 경로 부재 허용 | 허용. 첫 rename 뒤 같은 허가로 복구하려면 필요하다(`:64-68`) | 데이터 경로는 보지 않음. 인스턴스 디렉터리가 남아 있다 | 다름(의도) |
| 얼린 저장소 확인 | 없음 | 첫 진입에서 `ancient/chain` 없으면 `ErrUnsafe`(`:147`) | 다름(의도) |
| 어댑터 필수 | `Adapter == nil`이면 `ErrUnsafe`(`:142`) | 어댑터 개념 없음 | 다름(의도) |

- 의도 근거(사실): 마커와 스테이지가 형제 경로이므로 이름 충돌을 막아야 한다. Arc 이름은 `"."+base+".execution-retention"`(`:96-99`)이다. SN 이름은 고정 파일명이라 충돌 검사가 필요 없다(`:26,69-71`).
- 의도 근거(사실): "Pending control files are siblings of the native directory, so they survive replacement."(`docs/EXECUTION_ARC_RETENTION.md:58`). 부모가 소유자 0700이어야 한다는 요구는 같은 문서 `:54`에 있다.

### 2.2 락과 리스

| 항목 | Arc | SN | 판정 |
| --- | --- | --- | --- |
| 락 파일 위치 | 부모의 `.<base>.execution-retention-lock`(`capacity_unix.go:14`) | 노드 디렉터리 안 `.execution-retention-lock`(`capacity_unix.go:12`) | 다름(의도) |
| 락 모드 | 유지보수는 `LOCK_EX`, 실행은 `LOCK_SH`(`capacity_unix.go:11-12`) | `LOCK_EX` 하나(`capacity_unix.go:22`) | 다름(의도) |
| 파일 검사 | `PrivateFile`: 정확히 0600(`capacity_unix.go:20`) | `regular`: 일반 파일, 소유자, 링크 수만 본다. 모드는 안 본다(`capacity_unix.go:18`) | 다름(우연?) |
| 실행 소유자 둘 | 공유 가능. 읽기 전용 수집기와 공존한다 | 두 번째가 `ErrPending` | 다름(의도) |
| 경로 검증 후 락 | `acquireRun`이 부모 identity와 `&0022` 검사 뒤 락(`store.go:464-473`) | `AcquireRun`은 바로 락(`store.go:493-497`) | 다름(의도) |
| 락 후 시작 검사 | `CheckStart`(`store.go:478`) | `CheckStart`(`store.go:498`) | 같음 |
| 실패 시 오류 | `ErrPending`(`capacity_unix.go:26`) | `ErrPending`(`capacity_unix.go:24`) | 같음 |

- 의도 근거(사실): 문서는 "managed run lease excludes managed readers"와 "Existing unmanaged RO clients retain their shared run lease"라고 쓴다(`docs/EXECUTION_ARC_RETENTION.md:56,58`). Arc의 공유 락은 이 요구에서 나왔다. 테스트 `exclusive_test.go`가 같은 동작을 확인한다.
- SN이 공유 락이 필요 없는 이유는 코드에 적혀 있다. "Both native stores are locked; no eth.New, downloader, blockchain repair or peer runs."(`database.go:21-22`) SN 쪽 읽기 클라이언트는 이 저장소에 없다. 다만 이를 설계 결정으로 명시한 문서는 찾지 못했다(확인 안 됨).
- 락 파일 모드 차이는 근거를 못 찾았다. Arc 문서는 "persistent 0600 lease file"을 요구한다(`:54`). SN에는 같은 문장이 없다. 우연일 가능성이 있다(확인 안 됨).

### 2.3 마커 위치와 시작 차단

| 항목 | Arc | SN | 판정 |
| --- | --- | --- | --- |
| 마커 | 부모의 `.<base>.execution-retention`(`store.go:96-97`) | `<DataDir>/.execution-retention`(`store.go:26,69`) | 다름(의도) |
| 스테이지/백업 | 마커 이름에 `-new`, `-old`를 붙인 형제(`store.go:98-99`) | 인스턴스 디렉터리의 `.execution-retention-new/-old`(`store.go:70-71`) | 다름(의도) |
| `CheckStart` | 데이터 안 `.execution-retention-pending`과 부모 마커를 모두 본다(`store.go:105-117`) | 노드 디렉터리 마커만 본다(`store.go:75-82`) | 다름(의도) |
| `Status` | 같은 구조(`store.go:119-130`) | 같은 구조(`store.go:102-113`) | 같음 |
| `Inspect` | 없음 | 마커 확인 후 읽기 전용 점검(`store.go:84-101`) | 다름(의도) |

- 의도 근거(사실): Arc의 보류 의도 검사는 주석이 이유를 적는다. "A detached matched snapshot carries its pending intent inside the copy."(`store.go:103-104`). 문서 `:227`도 같은 마커를 설명한다. 백업과 복원이 Arc에만 있다(`backup.go`).
- 마커가 SN에서는 데이터 디렉터리 밖이지만 노드 디렉터리 안이다. 노드 디렉터리 자체는 교체되지 않으므로 형제로 둘 이유가 없다. 이 해석은 코드에서 읽은 추정이다(확인 안 됨).

### 2.4 복사와 컴팩션 (`compact`)

두 흐름의 단계는 같다. 마커 쓰기, 스테이지 복사, 정리, 후보 검증, 교체, 백업 삭제 순이다. 단계 이름과 훅 이름도 같다(`intent`, `copy`, `candidate`, `swap_intent`, `old_rename`, `new_rename`, `cleanup_intent`, `cleanup`, `done`).

| 단계 | Arc | SN | 판정 |
| --- | --- | --- | --- |
| 진입 | `compact` `:138` | `compact` `:121` | |
| 마커 최초 작성 전 검사 | 스테이지/백업 없음 확인(`:166-171`), 원본 identity, `Adapter.Lock` 열고 닫기(`:178-185`), `writeJSON`(`:186`) | 같은 확인(`:140-145`), `ancient/chain` 확인, `openDisk`+`checkDisk`(`:155-163`), `writeJSON`(`:164`) | 다름(의도) |
| 허가 불일치 | `ErrUnsafe`(`:192`) | `ErrUnsafe`(`:170`) | 같음 |
| 원본 보유 | `Adapter.Lock`을 복사 동안 유지(`:202`) | `openDisk(path, true)`를 유지하고 `checkDisk`(`:180-192`) | 다름(의도) |
| 스테이지 잔재 | 소유 확인 후 삭제(`:212-221`) | 같음(`:193-202`) | 같음 |
| 용량 | `2*size+reserve`, 기본 reserve 1 GiB(`:222-240`) | 같음(`:203-221`) | 같음 |
| 복사 | `Mkdir`, 소유 표식, `copyTree`(`:241-253`) | 같음(`:222-234`) | 같음 |
| 정리 | `Adapter.Prune(stage)`(`:257`) | `openDisk(stage)` 뒤 `pruneHot`, `pruneStateHistory`, `rawWriteTail`, `Compact`, 이어서 `pruneCold`(`:238-258`) | 다름(의도) |
| 바닥 기록 | `writeJSON(floor)`, `verifyCandidate`(`:261-266`) | 같은 순서(`:259-264`) | 같음 |
| 원본 락 해제 시점 | 스왑 마커를 쓰기 전에 `source.Close()`(`:277-285`) | 스왑 마커를 쓴 뒤 `source.Close()`(`:275-283`) | 다름(우연?) |
| 교체 | `Rename` 두 번과 `syncDir`(`:291-323`) | 같음(`:289-321`) | 같음 |
| 교체 후 검증 | `verifyCandidate(path)`(`:330`) | `verifyCandidate(path)`(`:328`) | 같음 |
| 백업 삭제 | 같은 신원 확인 뒤 `removeTree`(`:348-357`) | 같음(`:346-355`) | 같음 |
| 후보 검증의 내용 | 소유 표식, 바닥 기록, 이어서 `Adapter.Verify`(`:396-408`) | 소유 표식, 바닥 기록, `openDisk`, `checkDisk`, `checkPayloadBounds`(`:394-414`) | 다름(의도) |

- 의도 근거(사실): Arc의 정리 단계는 외부 라이브러리를 부르는 어댑터를 거친다. 이유는 Arc 네이티브 DB가 Rust MDBX 저장소이기 때문이다(`docs/EXECUTION_ARC_RETENTION.md:58`, `Adapter` 선언 `store.go:21-25`). SN은 go-ethereum `rawdb`로 직접 연다(`database.go:35-52`).
- 우연일 수 있는 차이: 원본 락 해제와 스왑 마커 쓰기의 순서다. 둘 다 안전하다. Arc는 마커를 쓰기 전에 락 해제가 실패하면 저널이 `copy`에 남고, 복구 때 후보를 지우고 처음부터 복사한다. SN은 `swap`이 이미 기록돼 있어 복구가 교체부터 이어진다. 한쪽이 의도라는 기록은 못 찾았다(확인 안 됨). 테스트 `TestCharacterizeArcSourceCloseFailureKeepsCopyPhase`가 Arc 쪽을 고정한다. SN은 `Close` 오류를 주입할 이음매가 없어 고정하지 못했다.

### 2.5 해제와 제거 (`Release`)

| 항목 | Arc | SN | 판정 |
| --- | --- | --- | --- |
| 입력 검사 | `release.Match`, 어댑터 필수(`:414`) | `release.Match`(`:419`) | 다름(의도) |
| 락 | `takeLease`(EX) 뒤 `BindRunLease`(`:421-434`) | `takeLease`(`:426`) | 다름(의도) |
| 마커 없음 | `verifyCandidate`만(`:436-439`) | 같음(`:432-435`) | 같음 |
| 단계 확인 | `done`과 교체 신원이 아니면 `ErrPending`(`:443`) | 같음(`:439`) | 같음 |
| 마커 삭제 | `os.Remove(marker)`(`:449`) | 같음(`:445`) | 같음 |
| 삭제 뒤 디렉터리 sync | `syncDir(o.DataDir)`(`:452`) | `syncDir(o.DataDir)`(`:448`) | 다름(우연?) |

- 마지막 줄이 이 문서에서 가장 눈에 띄는 차이다. SN은 마커가 `DataDir` 안에 있으므로 `syncDir(o.DataDir)`가 마커 삭제를 디스크에 내린다. Arc의 마커는 `DataDir`의 부모에 있다. 그런데 `syncDir`은 `DataDir` 자신을 sync한다. 부모 디렉터리에서 일어난 삭제는 이 호출로 내려가지 않는다.
- 이것이 전원 손실 때 문제가 되는지는 확인 안 됨이다. 마커 삭제가 사라지면 마커가 되살아나 `CheckStart`가 `ErrPending`을 돌려준다. 즉 안전한 방향으로 실패한다. 같은 `Release`를 다시 부르면 끝난다(특성화 테스트가 재시도를 고정한다). 안전을 깨는 일은 찾지 못했다.
- fsync를 가로챌 이음매가 없어 테스트로 재현하지 못했다. 따라서 실패하는 재현 테스트도 없다. 보고서에 후속 확인 대상으로만 올린다.

### 2.6 네이티브 접근

| 항목 | Arc | SN |
| --- | --- | --- |
| 열기 | `Adapter.Lock` (`store.go:178,202`) | `openDisk(path, readonly)` (`database.go:35`) |
| 라이브러리가 쥔 락 승계 | `RunLeaseBinder.BindRunLease`가 EX 파일 디스크립터를 받는다(`store.go:27-31,154-162`) | 해당 없음 |
| 정리 | `Adapter.Prune` | `pruneHot`, `pruneStateHistory`, `pruneCold` |
| 검증 | `Adapter.Verify` | `checkDisk`, `checkPayloadBounds` |

판정은 모두 다름(의도)이다. 두 저장소는 DB 엔진이 다르다.

### 2.7 중단 뒤 복구

| 항목 | Arc | SN | 판정 |
| --- | --- | --- | --- |
| 복구 방법 | 같은 허가로 `Compact`를 다시 부른다. 단계는 마커로 이어진다 | 같음 | 같음 |
| 다른 허가 | `ErrUnsafe`, 저널 변경 없음 | 같음 | 같음 |
| 중단 중 시작 | `CheckStart`가 `ErrPending` | 같음 | 같음 |
| 데이터 경로가 없는 구간 | `old_rename` 훅에서 데이터 경로가 비어 있다. `Status`와 `Compact`가 이를 허용한다 | 같은 구간이 있고 `Status`는 `paths`가 데이터 경로를 보지 않아 통과한다 | 같음(방식은 다름) |
| 용량 부족 | 저널 `copy` 유지, 스테이지 없음 | 같음 | 같음 |
| TTL 자동 해제 | 없음 | 없음 | 같음 |

- 사실: Arc 테스트는 아홉 훅마다 중단 → 저널 단계 → 같은 허가 복구 → `done` → `Release` → 시작 허용까지 본다. SN 테스트는 다섯 훅(`copy`, `old_rename`, `new_rename`, `cleanup`, `done`)만 이 순서로 끊는다. SN의 나머지 네 훅(`intent`, `candidate`, `swap_intent`, `cleanup_intent`)은 기존 `TestCompactEveryDurableBoundaryRecoversSamePermit`가 복구까지만 본다. 이 네 훅의 `Release`는 같은 저널 단계의 훅과 같은 경로라고 보지만 직접 확인하지는 않았다.

---

## 3. Arc에만, SN에만 있는 함수

| 구분 | 함수 | 위치 |
| --- | --- | --- |
| Arc만 | `WithRetentionSnapshot` | `store.go:488` |
| Arc만 | `AcquireExclusiveRun` | `exclusive.go:8` |
| Arc만 | `AcquireUnmanagedRun` | `unmanaged_run.go:26` |
| Arc만 | 백업과 복원, 읽기 뷰 | `backup.go`, `view.go` |
| SN만 | `Inspect` | `store.go:84` |
| SN만 | `LookupWindow` | `store.go:454` |
| SN만 | `CheckCapacity` | `store.go:508` |
| SN만 | `checkPayloadBounds` | `store.go:470` |

---

## 4. 의도적 차이와 우연 후보 요약

의도적 차이는 근거를 대고 보존한다.

- 마커와 스테이지를 부모에 두는가, 인스턴스 안에 두는가. 근거: Arc는 교체되는 디렉터리의 밖에 있어야 살아남는다(문서 `:58`).
- 공유 실행 락과 전용 락. 근거: 문서 `:56,58`, `exclusive_test.go`.
- 어댑터와 직접 `rawdb`. 근거: DB 엔진이 다르다.
- Arc의 보류 의도 검사. 근거: `store.go:103-104`.
- 예약 이름 거부. 근거: 이름을 파생하기 때문이다.

결정이 필요한 우연 후보는 둘이고 모두 확인 안 됨이다. 이 둘을 고정한 단언은 각 패키지의 `store_divergence_test.go`에 모았다(그 밖에 SN의 예약 이름 허용과 보류 의도 파일 무시도 같은 파일에 있다).

1. 원본 락 해제와 스왑 마커 쓰기의 순서(`Arc:277-283`, `SN:275-283`). 둘 다 안전하다.
2. 락 파일 검사 강도: Arc는 0600, SN은 모드를 안 본다.

결정 대상이 아닌 결함이 하나 있다. Arc `Release`의 `syncDir(o.DataDir)`는 부모에 있는 마커 삭제를 내리지 않는다. 검토에서 계측으로 확인했다. 안전한 방향(`ErrPending`)으로 실패한다. 별도 PR에서 고친다.

`AcquireRun`의 부모 identity와 `&0022` 검사는 Arc에만 있고 의도다. 리스 파일이 부모에 있어(`capacity_unix.go:14`) 쓰기 가능한 부모에서는 파일을 바꿔치기해 flock 배제를 깰 수 있기 때문이다(`docs/EXECUTION_ARC_RETENTION.md:54`).

---

## 5. 나중에 합치려면 필요한 것

합치려면 아래 틀이 필요하다. 지금 하지 않는다.

- 경로 계산을 `Layout`으로 뺀다. 입력은 마커, 스테이지, 백업, 락 파일 경로다. 두 구현은 값만 다르다.
- 네이티브 접근을 인터페이스 하나로 맞춘다. 예: `Open`(락 확인), `Prune`, `Verify`. Arc는 어댑터를, SN은 `rawdb`를 감싼다.
- 락 모드를 매개변수로 만든다. 공유 실행 락은 Arc만 쓴다.
- 시작 차단 조건을 목록으로 받는다. 보류 의도 파일은 Arc만 둔다.
- 위 "우연?" 두 건을 먼저 결정한다. 결정 전에 합치면 한쪽 동작이 조용히 바뀐다.
- 두 패키지의 특성화 테스트와 기존 테스트가 수정 없이 통과해야 한다.
- 합치는 PR은 훅 순서와 마커 쓰기 순서를 코드 리뷰에서 줄 단위로 대조해야 한다.

## 6. 절대 바뀌면 안 되는 것

- 마커는 스왑 전에 쓰고, 후보 검증이 끝난 뒤에만 `swap`으로 바꾼다. 원본은 `swap` 마커가 내구성 있게 기록된 뒤에만 옮긴다.
- 허가가 다르면 `ErrUnsafe`를 돌려주고 저널을 바꾸지 않는다.
- 마커가 있으면 `CheckStart`가 `ErrPending`을 돌려준다. 시간으로 풀지 않는다.
- 남의 소유 파일이나 링크가 보이면 거부한다. 알 수 없는 스테이지는 지우지 않는다.
- 용량 부족은 원본을 건드리지 않는다. 저널은 남긴다.
- 해제는 `done` 단계와 정확한 영수증에서만 마커를 지운다. 반복 호출은 성공해야 한다.
- 센티넬 오류 값과 문구(`arc native store: ...`, `nodestore: ...`)를 바꾸지 않는다.
- 복사 중 원본을 읽기 전용으로 쥐고 있어야 한다. 실행 락과의 배제를 약하게 하지 않는다.
