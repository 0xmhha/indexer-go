# V2-P2-f1 검토 기록

## 1. 결론

판정은 **머지 가능**이다. 옮긴 함수의 본문은 두 원본과 줄 단위로 같다. 바뀐 것은 이름, 수신자(`Files`), 센티넬을 필드로 받는 방식뿐이다.

동작을 바꾸는 차이는 찾지 못했다. 다만 새 공개 타입 `cowstore.Files`의 영값은 위험한 입력을 통과시킨다(3.1). 지금 호출자 둘은 영향을 받지 않는다. 후속 작업으로 막기를 권한다.

- 대상 브랜치: `refactor/execwire-cowstore`, main `50fc3bf` 위로 rebase했다(충돌 없음).
- 검토 커밋: `2935bc3`, `8028fbe`, `d27753f`(코드), `2c00020`, `ee15199`(문서).
- 확인 방법: `git show main:<path>`로 옛 본문을 꺼내 이름만 기계적으로 바꾼 뒤 `diff -b`로 새 코드와 비교했다.

---

## 2. 함수별 대조

옛 Arc `files.go`의 `ErrUnsafe`, `identity(`, `regular(`, `syncDir(`, `treeBytes(`, `contextReader`를 새 이름으로 치환하고 `execwire/cowstore/files.go`와 비교했다. 남은 차이는 선언 줄, 수신자, doc comment뿐이다. Arc와 StableNet의 옛 `files.go` 사이 차이는 `copyTree`의 소유자 파일 분기 하나였다.

| 함수 | 새 위치 | 대조 결과 | 판정 |
| --- | --- | --- | --- |
| `sameDir` | `execwire/cowstore/files.go:27` | 같다 | OK |
| `syncDir` | `files.go:33` | 같다. `os.Open` 뒤 `Sync`, `defer Close` 순서 그대로다 | OK |
| `readJSON` | `files.go:48` | 같다. `regular` 검사, `MaxArtifact+1` 상한, digest, 정규 JSON 재인코딩 비교 둘 모두 그대로다 | OK |
| `writeJSON` | `files.go:80` | 같다. 임시 파일 쓰기 → `f.Sync` → `Close` → 대상 `Lstat`·`regular` → `Rename` → 디렉터리 `Sync` 순서가 같다. 임시 파일 접두사 `.retention-`도 같다 | OK |
| `treeBytes` | `files.go:121` | 같다. 항목마다 `ctx.Err()`를 보고, `1<<20` 상한과 합계 오버플로 검사가 그대로다 | OK |
| `contextReader` | `files.go:156` `ContextReader` | 필드 이름만 공개로 바꿨다. 읽기 전에 `Ctx.Err()`를 보는 동작은 같다 | OK |
| `copyTree` | `files.go:170` `CopyTree` | 같다. 디렉터리는 `identity` 확인 뒤 `os.Mkdir(..., 0700)`, 파일은 `regular` 확인 뒤 `O_CREATE|O_EXCL|O_WRONLY, 0600`, `Sync`와 `Close` 오류를 `errors.Join`한다 | OK |
| `removeTree` | `files.go:215` | 같다. `treeBytes`가 링크와 남의 소유 파일을 거부한 뒤에만 `RemoveAll`한다 | OK |
| `syncTree` | `files.go:223` | 같다. 깊은 디렉터리부터 `Sync`한다 | OK |
| `identity`, `regular` | `ownership_unix.go:11,24` | 같다. `Lstat`로 링크를 따라가지 않고, euid 소유와 `Nlink == 1`을 확인한다 | OK |
| `PrivateFile` | `ownership_unix.go:37` | Arc 원본과 같다. 권한이 정확히 `0600`이어야 한다 | OK |
| `freeBytes` | `capacity_unix.go:8` | 같다. `Bsize <= 0`과 `Bavail*Bsize` 오버플로를 같은 조건으로 거부한다 | OK |
| 비 Unix 대체 구현 | `ownership_other.go`, `capacity_other.go` | 옛 파일처럼 모두 센티넬을 돌려준다. 빌드 태그 `!darwin && !linux`가 같다 | OK |

### 소유자 파일 보존 인자

- StableNet은 `x/stablenet/executor/nodestore/files.go:28`에서 `preserveOwner=false`로 부른다. 옛 코드는 `rel == ownerName`이면 항상 건너뛰었으므로 같다. 판정 OK.
- Arc `copyTree`는 `x/arc/nativestore/files.go:27`에서 `false`로 부른다. 옛 코드와 같다. 판정 OK.
- Arc 백업은 `x/arc/nativestore/backup.go:310`에서 `copyTreeWithOwner(..., true)`를 그대로 부른다. 래퍼가 `files.CopyTree(ctx, source, dest, ownerName, preserveOwner)`로 넘긴다(`files.go:29-31`). 판정 OK.
- 두 패키지의 `ownerName`은 같은 값 `.execution-retention-copy`다(`x/arc/nativestore/store.go:39`, `nodestore/store.go:27`).

### 센티넬과 오류 문구

- 각 패키지는 `var files = cowstore.Files{Unsafe: ErrUnsafe}`로 자기 센티넬을 넘긴다(`x/arc/nativestore/files.go:13`, `nodestore/files.go:13`). 새 코드는 `s.Unsafe`를 감싸지 않고 그대로 돌려주므로, 호출자가 받는 값은 옛날과 같은 `ErrUnsafe`다. `errors.Is`와 `==` 비교가 모두 그대로 참이다.
- 오류 문구도 각 패키지의 `errors.New` 그대로다(`arc native store: ...`, `nodestore: ...`).
- 패키지 변수 초기화는 의존 순서를 따르므로 `files`는 `ErrUnsafe`가 정해진 뒤 초기화된다. `ErrUnsafe`에 다시 대입하는 코드는 테스트를 포함해 없다.
- 판정 OK.

---

## 3. 새로 생긴 위험

### 3.1 `Files` 영값은 위험한 입력을 통과시킨다 (수정 필요, 후속 가능)

`Files{}`처럼 `Unsafe`를 비워 두면 모든 거부 분기가 `nil`을 돌려준다.

- `ReadJSON`은 digest가 틀린 파일에도 `nil`을 돌려준다(`files.go:62,66,70,74`). 변조된 영속 기록을 받아들이게 된다.
- `Regular`는 심볼릭 링크와 남의 소유 파일에 `nil`을 돌려준다(`ownership_unix.go:31`). 그러면 `CopyTree`가 링크를 따라 연다(`files.go:198`).
- 비 Unix의 `FreeBytes`는 `0, nil`을 돌려준다(`capacity_other.go:6`). 여유 공간이 0으로 보일 뿐 오류가 되지 않는다.

지금 호출자 둘은 항상 `errors.New`로 만든 값을 넘기므로 동작은 옛날과 같다. 그러나 `cowstore`는 `execwire` 모듈의 공개 패키지라 다른 호출자가 생길 수 있다. 보존·COW 경로에서 실패가 열린 방향(fail-open)이 되는 것은 위험하다.

권하는 수정은 둘 중 하나다. `Unsafe`가 `nil`이면 패키지 기본 센티넬을 돌려주는 내부 함수를 두거나, `New(unsafe error) Files`가 `nil`을 거부하게 하고 필드를 비공개로 한다. 동작 보존 범위 밖의 강화라서 이 PR을 막지는 않는다.

### 3.2 `ContextReader`가 공개 타입이 됐다 (OK, 참고)

옛 `contextReader`는 패키지 안에 숨어 있었다. 지금은 `Ctx` 필드를 가진 공개 구조체다. Go 지침의 "ctx를 구조체 필드에 두지 않는다"와 어긋나지만, 옛 코드도 같은 형태였고 `io.Reader` 어댑터라 다른 방법이 마땅치 않다. `Read` 메서드에는 doc comment가 없다. lint는 통과했다.

### 3.3 이름 가림 (OK, 참고)

`x/arc/nativestore/backup.go:56,164,343`의 지역 변수 `files`가 패키지 변수 `files`를 가린다. 그 함수들은 래퍼 함수(`identity`, `PrivateFile`)만 부르고 래퍼는 패키지 변수를 쓰므로 동작은 같다. 읽을 때 헷갈릴 수 있다.

---

## 4. `syscall`과 `x/sys/unix`

`freeBytes`가 `unix.Statfs`에서 `syscall.Statfs`로 바뀌었다. 두 OS에서 같은 시스템 호출과 같은 구조체를 쓴다.

| 대상 | `syscall` (go1.26.12) | `x/sys/unix` v0.37.0 | 판정 |
| --- | --- | --- | --- |
| darwin/arm64 호출 | libc `statfs` | libc `statfs` | 같다 |
| darwin/amd64 호출 | libc `statfs64` | libc `statfs64` | 같다 |
| darwin `Statfs_t` | `Bsize uint32`, `Bavail uint64`, 필드 배치 같음 | 같다 | 같다 |
| linux/amd64, arm64 | `Bsize int64`, `Bavail uint64`, `SYS_STATFS` | 같다 | 같다 |
| linux/386, arm | `Bsize int32`, `Bavail uint64` | 같다 | 같다 |

- 오버플로 검사 `blocks > ^uint64(0)/size`는 `size > 0`이 먼저 보장되므로 0으로 나누지 않는다.
- darwin에서 `Bsize`는 부호 없는 형이라 `<= 0`은 `== 0` 검사다. 옛 코드도 같았다.
- `execwire/go.mod`는 바뀌지 않았다. `x/sys`를 더하지 않았다.
- `x/stablenet/executor/nodestore/capacity_unix.go`와 `x/arc/nativestore/capacity_unix.go`는 락 함수 때문에 여전히 `x/sys/unix`를 쓴다. 이 PR이 옮기지 않은 부분이다.
- 빌드 태그: `capacity_unix.go`, `ownership_unix.go`, `files_test.go`는 `darwin || linux`이고 `_other.go` 둘은 그 여집합이다. `GOOS=freebsd go build ./cowstore/`로 `_other` 파일이 컴파일되는 것을 확인했다.

판정 OK.

---

## 5. 소비 패키지에 남은 것

- 남은 래퍼는 한 줄 위임뿐이다(`x/arc/nativestore/files.go:15-34`, `nodestore/files.go:15-29`). 옛 본문과 다르게 동작할 수 있는 복사본은 남아 있지 않다.
- Arc의 `regular` 래퍼는 호출자가 없어 지웠다(`d27753f`). Arc의 다른 파일은 `PrivateFile`과 `identity`만 쓴다. StableNet은 `takeLease`(`nodestore/capacity_unix.go:18`)가 `regular`를 쓰므로 래퍼를 남겼다.
- 옮기지 않은 것은 진행 기록과 같다. `store.go` 핵심 흐름(결정 D7), 락 함수 `takeLease`/`takeRunLease`/`lease`, `inspection.go`다. 마커 위치와 락 모드가 두 패키지에서 다르므로 옮기지 않은 판단이 맞다.
- `x/arc/nativestore/backup_test.go:134`는 래퍼 `copyTreeWithOwner`를 그대로 쓴다. 소비 패키지 테스트는 고치지 않았다.

판정 OK.

---

## 6. Arc `backup.go` 호출 지점 두 곳

- `backup.go:46` `backupHash`: `contextReader{ctx, f}`를 `cowstore.ContextReader{Ctx: ctx, R: f}`로 바꿨다. `LimitReader(..., backupLimit+1)`와 초과 시 `ErrUnsafe` 반환은 그대로다.
- `backup.go:333` `publishMatchedBackup`: 같은 치환이다. `Sync`와 `Close` 오류를 묶는 `errors.Join`은 그대로다.

두 곳 모두 같은 ctx와 같은 reader를 넘긴다. 취소 지점도 같다. 판정 OK.

---

## 7. 계획 대비

- 계획(`plan.md` P2-f1)은 소유자 보존 특성화 테스트를 소비 패키지에 먼저 쓰라고 했다. 구현은 이 테스트를 `execwire/cowstore/files_test.go:59`에 넣었다. 옛 코드 위에서 먼저 GREEN을 보인 기록은 없다. 본문이 같다는 것은 2절의 기계적 비교로 대신 확인했다. 판정 OK(기록만 남긴다).
- 계획이 적은 새 파일 이름(`copy.go`, `sealed.go`, `regular_*.go`)과 실제 이름(`files.go`, `ownership_*.go`)이 다르다. 내용 범위는 같다. 판정 OK.
- `execwire/README.md`에 `cowstore` 항목을 더했다. 링크 대상 디렉터리가 있다. 판정 OK.
- 진행 기록의 줄 수(비테스트 339줄, 소비 패키지 34줄 추가·537줄 삭제)는 `wc -l`과 `git diff --shortstat`으로 다시 셌을 때 맞다. 진행 기록은 35줄 추가라고 적었고 실제는 34줄이다.
- 진행 기록은 `make lint`만 적었다. CI는 `execwire`와 `x/stablenet/executor` 모듈에서도 golangci-lint를 돌린다(`.github/workflows/ci.yml:76-87`). 검증 기록에서 따로 확인했다.

---

## 8. 후속 항목

1. `cowstore.Files` 영값의 fail-open을 막는다(3.1). 작은 PR 하나로 충분하다.
2. `ContextReader.Read`에 doc comment를 단다(3.2).
3. 결정 D7에 따른 V2-P2-f2a(두 `store.go`의 특성화 테스트와 차이 설계서)는 이 PR과 별개로 남는다.
