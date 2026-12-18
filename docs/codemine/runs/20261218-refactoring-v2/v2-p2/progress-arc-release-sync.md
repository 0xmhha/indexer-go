# Arc Release 마커 디렉터리 sync 수정 기록

## 1. 결론

`Release`가 마커를 지운 뒤 마커가 있던 부모 디렉터리를 sync하도록 고쳤다. 다른 unlink와 rename 사이트는 이미 맞게 sync하고 있어 더 고칠 곳은 없었다.

- 브랜치: `fix/arc-release-marker-sync` (main 위)
- 근거: 검토 기록 `review-f2a.md` 5절(브랜치 `test/native-store-characterization`), `docs/EXECUTION_ARC_RETENTION.md:58`

## 2. 결함

- 마커는 `DataDir`의 부모에 있다(`store.go:96-99`의 `paths`).
- `Release`는 마커를 지우고 `syncDir(o.DataDir)`를 불렀다. 이 호출은 자식 디렉터리를 sync한다.
- 그래서 전원이 나가면 마커가 되살아날 수 있다. 그러면 `CheckStart`가 `ErrPending`을 낸다. 시작이 거부되므로 안전한 방향으로 실패한다.
- 관리 경로(`x/arc/ingress/maintenance_steps.go:440-449`)는 이미 저널을 `complete`로 저장한 뒤라 자동으로 다시 해제하지 않는다. 운영자가 CLI 해제를 다시 실행해야 한다.
- StableNet(`x/stablenet/executor/nodestore/store.go:445-448`)은 마커가 `DataDir` 안이라 같은 호출이 맞는 디렉터리를 sync한다.

## 3. 수정

- `hooks`에 `syncDir` 필드와 `sync` 메서드를 더했다. 기존 `compact`의 `hooks` 이음매와 같은 방식이다. 전역 변수는 없다.
- `Release`는 `releaseRetention(..., hooks{})`를 부르는 얇은 래퍼가 됐다. 동작과 공개 시그니처는 그대로다.
- 마지막 줄을 `h.sync(filepath.Dir(marker))`로 바꿨다.

## 4. 점검한 사이트

`x/arc/nativestore` 안의 모든 unlink, rename, 마커 쓰기다.

| 위치 | 동작 | 판정 |
| --- | --- | --- |
| `store.go:449`(수정 전) | `Release`가 마커 삭제 | 결함. 수정함 |
| `store.go:186,283,334,365` | `writeJSON(marker)` 마커 쓰기 | 맞음. `WriteJSON`이 rename 뒤 그 디렉터리를 sync한다(`execwire/cowstore/files.go`, `WriteJSON`) |
| `store.go:301-304` | `Rename(path, backup)` | 맞음. `syncDir(Dir(path))` |
| `store.go:315-318` | `Rename(stage, path)` | 맞음. `syncDir(Dir(path))` |
| `store.go:352-358` | `removeTree(backup)` | 맞음. 이어서 `syncDir(Dir(path))` |
| `store.go:216` | 남은 `stage` 정리 | 이 줄에서는 sync하지 않는다. 지워진 항목이 되살아나도 다음 실행이 소유 검사 뒤 다시 지운다. 이후 `:304`, `:318`의 부모 sync가 덮는다. 고치지 않음 |
| `backup.go:286` | 백업 `root` 정리 | 이 줄에서는 sync하지 않는다. 이후 `:359`의 `syncDir(parent)`가 덮고 `.intent` 기록으로 복구된다. 고치지 않음 |
| `backup.go:405-408` | 임시 매니페스트 `Remove` 뒤 | 맞음. `syncDir(parent)` |
| `backup.go:397` | 지연된 임시 파일 `Remove` | 해당 없음. 링크가 성공한 뒤의 정리이고 실패 경로는 내용 없는 임시 파일이다 |

## 5. 사실과 한계

- 확인한 것: 수정 전 테스트는 sync 목록이 `[<parent>/native]` 하나여서 실패했다. 수정 뒤 통과했다.
- 확인 못 한 것: 실제 전원 손실에서 마커가 되살아나는지는 재현하지 않았다. 디렉터리 sync 목록으로만 확인했다.
- 범위 밖으로 남긴 것: `os.Mkdir(stage)`(`store.go:241`)의 부모 항목은 `swap` 마커를 쓰는 `:283`까지 sync되지 않는다. 그 전에 전원이 나가면 `stage`가 사라지고 복구가 `ErrUnsafe`를 낸다. 안전한 쪽으로 실패하지만 별도 후속 후보다. 이번 작업은 unlink와 rename만 다뤘다.

## 6. RED와 GREEN

- 테스트: `TestReleaseSyncsTheDirectoryThatHeldTheMarker`(`store_test.go`)
- RED(수정 전): `release unlinked <parent>/.native.execution-retention but never synced its directory <parent>; synced [<parent>/native]`
- GREEN: 수정 뒤 통과

## 7. 게이트

| 게이트 | 결과 |
| --- | --- |
| `go build ./...`, `go vet ./...` | 통과 |
| `GOTOOLCHAIN=go1.26.8 make lint` | 0 issues |
| `go test -count=1 ./x/arc/nativestore/... ./x/arc/nativeops/... ./x/arc/ingress/...` | 세 패키지 모두 통과(ingress 45s, 재실행 없음) |
| `GOMAXPROCS=1 go test -race -count=200 -run <새 테스트>` | 통과(52s) |
| 기본 GOMAXPROCS, 같은 조건 | 통과(66s) |
