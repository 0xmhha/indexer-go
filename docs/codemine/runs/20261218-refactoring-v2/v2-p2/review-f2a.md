# V2-P2-f2a 검토 기록

## 1. 결론

머지 가능하다. 운영 코드는 바뀌지 않았고, 새 테스트는 두 흐름의 내구 경계를 파일, 마커 단계, 오류 값으로 고정한다. 구현자가 적은 세 변이는 모두 다시 실패시켰다.

다만 아래 네 가지는 고쳐야 한다. 모두 테스트 주석과 문서 수준이며 안전을 깨지 않는다.

- 우연으로 분류한 차이를 고정한 단언 넷에 "결정 대기" 표시가 없다. 표시가 없으면 나중의 통합 PR이 안전한 쪽으로 맞춰도 이유 없이 막힌다(3.2).
- 비공개 함수 `paths`를 직접 부르는 단언 둘은 통합 때 시그니처가 바뀌면 같이 깨진다(3.1).
- 설계서는 Arc `AcquireRun`의 부모 검사를 "우연?"으로 적었지만 근거 문서가 있다(4.4).
- 설계서 2.7은 StableNet에서도 아홉 훅 모두 `Release`까지 확인했다고 적었지만 테스트는 다섯 훅만 끊는다(6).

Arc `Release`의 sync 누락은 실제로 있다. 계측 테스트로 부모 디렉터리를 fsync하지 않는 것을 확인했다. 실패는 안전한 방향(`ErrPending`)이지만 운영 코드 수정이라 이 작업의 범위 밖이다. 별도 후속으로 올린다(5).

- 대상: 브랜치 `test/native-store-characterization`, 커밋 `76f0f14`(main `b29b71f` 위).
- 약칭: Arc는 `x/arc/nativestore`, SN은 `x/stablenet/executor/nodestore`. 줄 번호는 위 커밋 기준이다.

---

## 2. 판정 요약

| 번호 | 항목 | 판정 | 심각도 |
| --- | --- | --- | --- |
| 3.1 | 비공개 `paths` 직접 호출 | 수정 필요 | 낮음 |
| 3.2 | 우연 차이를 고정한 단언 넷 | 수정 필요 | 낮음 |
| 3.3 | 나머지 단언(경로 이름, 단계, 오류, 훅 이름) | OK | |
| 4.1 | 원본 락 해제 순서 비교 | OK | |
| 4.2 | 락 파일 모드 비교 | OK(보충 있음) | |
| 4.3 | Arc `Release` sync 비교 | OK(표현 보강 권고) | |
| 4.4 | Arc `AcquireRun` 부모 검사 비교 | 수정 필요 | 낮음 |
| 5 | Arc `Release` sync 누락 자체 | 범위 밖(후속) | 낮음~중간 |
| 6 | SN 다섯 훅만 중단 | 수정 필요(문서) | 낮음 |
| 7 | sleep, 임시 디렉터리, 고루틴 | OK | |
| 8 | 변이 재현 | OK | |
| 9 | progress 문서의 테스트 수 | 수정 필요 | 사소함 |

---

## 3. 테스트가 무엇을 고정하는가

### 3.1 비공개 `paths` 직접 호출 — 수정 필요

- Arc `store_characterization_test.go:241-247`은 `paths(o)`의 다섯 반환값을 받는다.
- SN `store_characterization_test.go:239-249`도 `paths(o)`를 직접 부른다.
- 설계서 5절은 통합 때 경로 계산을 `Layout`으로 뺀다고 적었다. 그러면 `paths`는 이름과 반환 형태가 바뀐다. 이 두 단언은 동작이 같아도 컴파일부터 깨진다.
- 고정하려는 동작은 "예약 이름이면 거부한다"와 "SN은 허용한다"다. 공개 함수로도 관찰할 수 있다. Arc는 `Status(o)`가 `ErrUnsafe`를 돌려주는지 보면 된다. SN은 `Compact`가 성공하는지, 또는 `Status`가 `os.ErrNotExist`를 돌려주는지 보면 된다.

### 3.2 우연 차이를 고정한 단언 — 수정 필요

설계서 4절이 "우연?"으로 분류한 차이를 그대로 고정한 단언이 넷 있다. 통합 PR이 두 흐름을 더 엄격한 쪽으로 맞추면 안전은 오히려 나아진다. 그런데도 이 단언들이 실패한다.

| 단언 | 위치 | 고정한 동작 | 통합 때 바뀔 이유 |
| --- | --- | --- | --- |
| 원본 락 해제가 스왑 마커보다 먼저 | Arc `:338-356` | `Close` 실패 시 저널 `copy` | SN 순서로 맞추면 `swap`이 된다. 둘 다 안전하다(4.1) |
| SN 락 파일 모드 무관 | SN `:320-324` | 0644여도 `AcquireRun` 성공 | Arc의 `PrivateFile`로 맞추면 `ErrUnsafe`가 된다. 더 엄격하다 |
| SN 예약 이름 허용 | SN `:239-249` | `x.execution-retention-y`를 받는다 | Arc 검사로 맞추면 거부한다. 더 엄격하다 |
| SN 보류 의도 파일 무시 | SN `:284-291` | `.execution-retention-pending`이 있어도 시작 허용 | Arc 검사로 맞추면 `ErrPending`이 된다. 실패해도 닫히는 쪽이다 |

- 파일 머리 주석은 "현재 동작을 적을 뿐 지지하지 않는다"고 쓴다(Arc `:14-17`, SN `:12-15`). 하지만 어느 단언이 안전 불변식이고 어느 것이 결정 대기인지 가르지 않는다.
- 변이 2가 이 점을 보여 준다. 순서를 바꾸면 패키지 전체에서 이 특성화 테스트 하나만 실패한다(8). 통합 PR 작성자는 이 실패가 안전 신호인지 알 수 없다.
- 권고: 네 단언 옆에 "design-f2a 4절 N번, 결정 전 동작"이라고 적는다. 또는 이 넷을 `store_divergence_test.go` 같은 별도 파일로 모은다. 그러면 통합 PR이 결정을 기록하면서 그 파일만 고친다.
- SN `:292-301`의 후반부(`Inspect`가 저널 아래에서 `ErrPending`)는 안전 동작이다. 그대로 둔다.

### 3.3 나머지 단언 — OK

- 마커, 스테이지, 백업, 락 파일의 경로 이름(Arc `:44-56,103-117`, SN `:46-56,103-113`)은 디스크에 남는 계약이다. 진행 중인 저널을 새 바이너리가 이어받아야 하므로 이름이 바뀌면 안 된다. 고정이 맞다.
- 소유 표식 `ownerName`, 바닥 기록 `floorName`도 같은 이유로 맞다.
- 훅 이름과 `compact(..., hooks{...})`는 비공개 이음매다. 하지만 기존 테스트(`store_test.go`)도 같은 이음매를 쓴다. 설계서 2.4는 두 흐름의 훅 이름이 같다고 적었다. 통합이 이 이음매를 지우면 기존 테스트도 함께 고쳐야 하므로 이 작업만의 부담이 아니다.
- 저널 단계(`copy`, `swap`, `cleanup`, `done`), 센티넬(`ErrPending`, `ErrUnsafe`, `ErrCapacity`), 위험한 배치에서 저널을 쓰지 않는 것은 설계서 6절의 불변식과 같다.
- Arc 락 파일 0600 요구(Arc `:111-114,307-315`)는 `docs/EXECUTION_ARC_RETENTION.md:54`의 "persistent0600 lease file" 요구에 근거가 있다. 고정이 맞다.
- Arc `DataExpired`, `StageExpire`는 테스트 어댑터의 `Prune` 결과다. 어댑터가 그대로면 통합과 무관하다.

---

## 4. 의도와 우연 구분의 정확성

### 4.1 원본 락 해제 순서 — OK

- 사실(코드): Arc는 `source.Close()`(`store.go:277-281`) 뒤에 `swap` 마커를 쓴다(`:282-285`). SN은 `swap` 마커를 쓴(`store.go:275-278`) 뒤에 `Close`한다(`:279-283`). 설계서 2.4의 줄 번호와 맞다.
- 사실(코드): 두 흐름 모두 `Close` 뒤부터 이름 바꾸기까지 원본을 쥐지 않는다. 전용 리스(`takeLease`, Arc `:149-153`, SN `:132-136`)는 함수 끝까지 유지한다. 그래서 관리되는 실행 소유자는 이 구간에 들어올 수 없다. 두 순서의 노출 구간은 같다.
- 사실(테스트): Arc에서 `Close`가 실패하면 저널이 `copy`로 남고, 같은 허가로 다시 부르면 후보를 지우고 다시 복사해 끝난다(`TestCharacterizeArcSourceCloseFailureKeepsCopyPhase` 통과).
- 사실 기반 의견: "둘 다 안전하다"는 설계서 판단에 동의한다. 근거는 위 두 사실이다. 어느 쪽이 의도인지 적힌 기록은 나도 찾지 못했다.

### 4.2 락 파일 모드 검사 — OK(보충)

- 사실(코드): Arc `lease`는 `PrivateFile`로 정확히 0600을 요구한다(`capacity_unix.go:20`, `execwire/cowstore/ownership_unix.go:37-49`). SN은 `regular`만 본다(`capacity_unix.go:18`, `ownership_unix.go:24-35`).
- 보충(사실): 두 쪽 모두 `O_CREAT`에 0600을 준다(Arc `capacity_unix.go:15`, SN `:13`). 그래서 모드가 달라지는 경우는 이미 있던 파일이거나 누가 바꾼 파일뿐이다.
- 보충(사실): SN 락 파일은 `DataDir` 안에 있다. `paths`가 `DataDir`을 소유자 0700으로 검사하므로(`store.go:50-62`) 다른 사용자는 그 파일에 닿지 못한다. 다만 SN `AcquireRun`(`:493-503`)은 `DataDir`을 검사하지 않고 호출자(`nodebackend/runtime.go:198-207`)에 맡긴다.
- 사실 기반 의견: SN 쪽 모드 검사는 0700 디렉터리가 이미 대신한다. "우연?" 분류는 맞고, 위험은 낮다.

### 4.3 Arc `Release`가 `DataDir`을 sync — OK(표현 보강)

- 사실(코드): Arc 마커는 부모에 있다(`store.go:96-97`). `Release`는 마커를 지우고(`:449`) `syncDir(o.DataDir)`를 부른다(`:452`). SN은 마커가 `DataDir` 안이라(`store.go:69`) 같은 호출이 맞는 디렉터리를 sync한다(`:445-448`).
- 사실(계측): 5절의 계측 테스트로 Arc `Release`가 sync한 디렉터리 목록을 받았다. 목록은 `<parent>/native` 하나뿐이고, 마커가 있던 `<parent>`는 없다. SN은 마커가 있던 디렉터리를 sync한다.
- 설계서는 이 항목을 "확인 안 됨"으로 적었다(`design-f2a.md:100-102`). fsync 누락 자체는 이제 확인했다. 확인 안 된 것은 전원 손실 때의 실제 결과뿐이다. 문장을 이렇게 나눠 고치기를 권한다.

### 4.4 Arc `AcquireRun`의 부모 identity와 0022 검사 — 수정 필요

- 설계서는 이 검사를 "다름(우연?)"으로 분류하고 근거를 못 찾았다고 적었다(`design-f2a.md:44,161`).
- 사실(문서): `docs/EXECUTION_ARC_RETENTION.md:54`는 "Collector/guard startup needs a writable owned parent for its persistent0600 lease file"라고 쓴다. 실행 리스 파일이 부모에 있으므로 실행 시작 때 부모가 소유자 것인지 봐야 한다는 요구다.
- 사실(코드): Arc 리스 파일은 `DataDir`의 부모에 있다(`capacity_unix.go:14`). 실행 경로(`ingress/client.go:64`, `collector/backend.go:156`, `view.go:62`)는 `paths`를 거치지 않는다. 그래서 `acquireRun`(`store.go:460-473`)이 부모를 직접 본다. SN 리스 파일은 `DataDir` 안이라 같은 검사가 필요 없다.
- 사실 기반 의견: 부모가 다른 사용자에게 쓰기 가능하면 그 사용자가 리스 파일을 지우고 새로 만들 수 있다. 그러면 두 프로세스가 서로 다른 inode에 flock을 잡아 배제가 깨진다. 0022 검사는 이것을 막는다. 리스 파일 위치에서 나온 의도적 차이다.
- 권고: 2.2 표와 4절 끝 문장을 "다름(의도), 근거 문서 `:54`, 리스 파일 위치에서 나온 차이"로 고친다. 그러면 통합 때 "결정할 우연 차이"는 셋에서 둘로 준다(락 해제 순서, 락 파일 모드). sync 누락은 결정 대상이 아니라 결함이다(5).

---

## 5. Arc `Release` sync 누락은 실제 결함인가 — 범위 밖(후속)

결론: POSIX 기준으로 실제 내구성 틈이다. 안전은 깨지지 않지만 관리 경로에서는 사람이 다시 해제해야 하는 상황을 만들 수 있다.

### 확인한 방법

`$TMPDIR` 아래 버리는 worktree를 만들었다. 두 패키지의 `files.go`에서 `syncDir`이 받은 경로를 기록하게 바꿨다. 그리고 `Compact`를 끝낸 뒤 `Release`만 실행하는 테스트를 넣었다. 확인 뒤 worktree를 지웠다.

- Arc 결과: 실패. "Release unlinked `<parent>/.native.execution-retention` but never fsynced its directory `<parent>`". sync 목록은 `[<parent>/native]`였다.
- SN 결과: 통과. sync 목록은 마커가 있던 `<node>` 하나였다.
- 같은 worktree에서 마지막 줄을 `syncDir(filepath.Dir(marker))`로 바꾸면 계측 테스트와 Arc 패키지 전체가 통과했다(8.5s).

### 왜 결함인가

- 디렉터리 항목 삭제는 그 디렉터리의 변경이다. 내구성을 보장하려면 그 디렉터리를 fsync해야 한다. 자식 디렉터리를 fsync해도 부모 항목은 내려가지 않는다.
- `Release`가 `nil`을 돌려준 뒤 호출자는 되돌릴 수 없는 다음 단계로 간다. `ingress/maintenance_steps.go:440-449`는 이어서 소스 리스를 풀고(`source.ReleaseRetention`) 관리 저널을 `complete`로 저장한다. `nativeops/retention.go:151-154`도 소스 리스를 푼다.
- 이 사이에 전원이 나가면 소스 쪽과 관리 저널은 끝났는데 네이티브 마커만 되살아날 수 있다. 그러면 `CheckStart`가 계속 `ErrPending`을 돌려준다.

### 왜 안전은 깨지지 않는가

- 되살아난 마커는 시작을 막는 쪽으로만 작동한다. 데이터를 지우거나 잘못된 노드를 여는 경로는 없다.
- 복구할 수 있다. 소스의 `ReleaseRetention`은 `gc` 의도 파일만 지우고 완료 영수증은 남긴다(`execwire/spool/retention.go:416-449`). 그래서 `RetentionCompletion`을 다시 읽을 수 있고, `arc-native-retention -action release`를 같은 허가로 다시 돌리면 `nativestore.Release`가 마커를 지운다. 이 반복 호출은 특성화 테스트가 고정한다(Arc `:174-182`).
- 다만 관리 저널은 이미 `complete`라서 자동으로 다시 해제하지 않는다. 운영자가 원인을 찾아 직접 다시 돌려야 한다(확인 안 됨: 운영 경로에서 이 상황을 알리는 진단이 있는지는 보지 않았다).
- ext4나 XFS처럼 메타데이터 저널을 쓰는 파일 시스템에서는 같은 파일 시스템의 다음 fsync가 이 삭제를 함께 내릴 가능성이 높다. 하지만 POSIX가 보장하지 않고, 소스 스풀이 다른 파일 시스템에 있으면 그것도 없다(의견).

### 권고

- 이 작업은 테스트와 문서만 바꾸므로 여기서 고치지 않는다.
- 작은 수정 PR을 따로 둔다. `x/arc/nativestore/store.go:452`를 `syncDir(filepath.Dir(marker))`로 바꾼다. `WithRetentionSnapshot`과 `compact`의 다른 sync는 이미 맞는 디렉터리를 쓴다(`:304,318,358`, `writeJSON`은 `cowstore/files.go:93-130`에서 마커의 디렉터리를 sync한다).
- 회귀 테스트에는 `syncDir`을 바꿔 끼울 이음매가 필요하다. 이음매를 넣기 싫으면 계측 없이 "삭제한 경로의 부모를 sync한다"를 코드 리뷰로 확인한다.
- README 후속 목록에 올린다. 통합 결정(D7)보다 먼저 넣는 것이 좋다. 통합 뒤에는 두 흐름이 같은 `Release`를 쓰게 되어 자연히 고쳐지지만, 그때까지 Arc 쪽 틈이 남는다.

---

## 6. 모든 단계 중단 요구의 충족 — 수정 필요(문서)

- SN `charInterruptPhases`는 `copy`, `old_rename`, `new_rename`, `cleanup`, `done` 다섯이다(SN `:23`). 빠진 훅은 `intent`, `candidate`, `swap_intent`, `cleanup_intent` 넷이다.
- 구현자는 기존 `TestCompactEveryDurableBoundaryRecoversSamePermit`가 나머지를 덮는다고 적었다(`progress-f2a.md:20`).
- 사실(코드): 그 기존 테스트(`store_test.go:191-222`)는 아홉 훅 모두에서 중단, `CheckStart`의 `ErrPending`, 다른 허가의 `ErrUnsafe`, 같은 허가 복구, 완료 뒤 재호출을 본다. 고정 장치는 얼린 저장소가 있는 `fixture(t, true)`다.
- 그 테스트가 보지 않는 것: 중단 직후 저널 단계, `AcquireRun` 거부, 조기 `Release`의 `ErrPending`과 저널 불변, 복구 뒤 파일 상태, `Release` 뒤 시작 허용, 반복 `Release`.
- 사실 기반 의견: 빠진 넷은 저널 단계가 이미 덮인 훅과 같다(`intent`, `candidate`는 `copy`, `swap_intent`는 `swap`, `cleanup_intent`는 `cleanup`). `Release`와 `CheckStart`는 단계와 신원만 보므로 단계 수준에서는 다섯으로 덮인다. 중단 직후 단계는 관찰 테스트(SN `:77-102`)가 훅마다 고정한다. 그래서 구현자의 주장은 "복구"에 대해서는 맞고, "해제와 시작 허용"에 대해서는 단계 단위 동치로만 맞다.
- 비용(사실, `validation-f2a.md` 측정): 다섯 훅을 도는 `TestCharacterizeStableNetInterruptionRecoveryAndRelease`는 3.9~7.8초다. 같은 테스트가 호스트 부하에 따라 두 배까지 달라졌다. 하위 테스트 하나는 0.7~1.8초다.
- 사실 기반 의견: 아홉 훅으로 늘리면 7~14초가 된다. 부하가 큰 때는 프로젝트의 10초 기준을 넘는다. 근거는 위 측정값에 9/5를 곱한 값이다.
- 권고: (나)를 추천한다. 설계서 2.7의 "아홉 개 훅마다 ... 두 패키지에서 같은 결과"(`design-f2a.md:126`)를 "Arc는 아홉 훅, SN은 다섯 훅. SN의 나머지 네 훅은 기존 테스트가 복구까지 본다"로 고친다. 지금 문장은 테스트가 증명하는 것보다 많이 말한다.
- (가) 아홉 훅을 모두 돌리려면 추가하는 네 훅에 `testing.Short()` 가드를 붙인다. 그러면 CI 짧은 검사 시간은 그대로이고 전체 검사에서만 돈다.

---

## 7. sleep, 임시 디렉터리, 고루틴 — OK

- 두 파일에 `time.Sleep`, `go func`가 없다(`grep`으로 확인).
- 모든 테스트는 기존 `fixture`를 쓴다. Arc는 `t.TempDir()`(`store_test.go:122`), SN도 `t.TempDir()`(`store_test.go:28`)이다. 0755로 바꾼 디렉터리도 정리에 문제가 없다.
- 락 파일 디스크립터는 테스트 안에서 닫는다. SN `:308-319`는 두 번째 획득 단언이 실패하면 `a`를 닫기 전에 끝나지만, 테스트 실패 때만이고 프로세스 종료로 풀린다.
- SN 패키지는 `goleak.VerifyTestMain`을 쓴다(`native_test.go:26-28`). Arc 패키지는 goleak이 없지만 새 테스트는 고루틴을 만들지 않는다.

---

## 8. 변이 재현 — OK

검토 worktree에서 직접 바꾸고 테스트를 돌린 뒤 `git checkout -- <file>`로 되돌렸다. 매번 `git status --short`가 비어 있었다.

| 변이 | 파일 | 실행한 테스트 | 결과 |
| --- | --- | --- | --- |
| 1. `CheckStart`의 보류 의도 검사 삭제 | Arc `store.go:105-109` | `TestCharacterizeArcCheckStartSeesPendingIntentInsideDataDir` | 실패, `pending intent ignored: <nil>` |
| 2. `source.Close()`와 `swap` 쓰기 순서 교환 | Arc `store.go:277-285` | `TestCharacterizeArcSourceCloseFailureKeepsCopyPhase` | 실패, `Marker:swap`, 기대 `Marker:copy` |
| 3. `takeLease`를 `LOCK_SH`로 | SN `capacity_unix.go:22` | `TestCharacterizeStableNetLeaseIsExclusiveAndModeAgnostic` | 실패, `second run owner admitted: <nil>` |

- 변이 2를 넣고 Arc 패키지 전체를 돌리면 이 특성화 테스트 하나만 실패한다. 기존 테스트는 이 순서를 보지 않는다. 3.2의 표시 권고는 이 결과에 근거한다.
- 변이 결과는 `progress-f2a.md:22-26`의 기록과 같다.

---

## 9. 문서 사소한 것 — 수정 필요

- `progress-f2a.md:9`는 Arc 테스트가 8개라고 적었다. 실제 최상위 테스트는 9개다(`go test -v`의 `--- PASS: TestCharacterizeArc*` 9행).
- `progress-f2a.md:39`는 새 테스트 `-race -count=20`이 Arc 190초, StableNet 1992초 걸렸다고 적었다. 이번 `-race -count=3`은 Arc 6초, StableNet 39초였다(회당 약 2초, 약 13초). 회당 약 10초, 약 100초라는 기록과 크게 다르다. 그때 호스트 부하 때문으로 보지만 확인 안 됨이다.
- `progress-f2a.md:5`와 설계서 1절은 기준을 `refactor/execwire-cowstore`로 적었다. 브랜치는 이미 main 위로 옮겼다(README 겹침 표). 사실과 다르지는 않지만 현재 기준을 함께 적으면 읽기 쉽다.

---

## 10. 검토하지 않은 것

- 전원 손실을 실제로 일으키는 실험은 하지 않았다. 5절은 fsync 호출 목록과 POSIX 의미로만 판단했다.
- linux에서 테스트를 돌리지 않았다. darwin/arm64에서만 실행했다.
- 운영 경로가 되살아난 마커를 어떤 진단으로 알리는지는 확인하지 않았다.
