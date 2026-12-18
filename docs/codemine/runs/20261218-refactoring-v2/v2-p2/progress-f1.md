# V2-P2-f1 진행 기록

## 브랜치와 커밋
- 브랜치: `refactor/execwire-cowstore` (기준 main 5a986be)
- `refactor: add execwire/cowstore shared offline file helpers`
- `refactor: use cowstore in arc nativestore and stablenet nodestore`
- `refactor: drop unused regular wrapper in arc nativestore`
- 이 기록 파일은 마지막 문서 커밋에 들어 있다.

## 동일성 근거
- `diff arc/nativestore/files.go nodestore/files.go`: 패키지명을 빼면 `copyTree`만 다르다. Arc는 `copyTreeWithOwner(preserveOwner)`로 소유자 파일 보존 여부를 고른다. StableNet은 항상 건너뛴다. `CopyTree(..., ownerName, preserveOwner)` 하나로 합쳤다.
- `capacity_unix.go`: `freeBytes`는 두 파일이 같다. 락 함수(`takeLease`/`takeRunLease`)는 경로와 잠금 모드가 달라 옮기지 않았다.
- `ownership_unix.go`: `identity`와 `regular`는 같다. `PrivateFile`은 Arc에만 있어 `Files.PrivateFile`로 옮기고 Arc에 공개 래퍼를 남겼다.
- `inspection.go`: 경로 구성이 달라 옮기지 않았다.

## 설계
- `cowstore.Files{Unsafe error}`가 각 패키지의 `ErrUnsafe`를 받는다. 오류 값과 문구는 그대로다.
- 소비 패키지는 한 줄 래퍼(`readJSON`, `writeJSON` 등)를 남겨 호출부를 바꾸지 않았다.
- `x/sys/unix`는 쓰지 않고 `syscall.Statfs`를 쓴다. execwire/go.mod는 그대로다.
- 옮기지 않은 것: `store.go` 핵심 흐름(P2-f2, 결정 D7 보류), 락 함수, `inspection.go`.

## 검증
- `go build ./...`, `go vet ./...`: 루트, execwire, x/stablenet/executor 모두 통과.
- `GOOS=linux go vet ./execwire/cowstore` 통과. `GOOS=windows`는 기존 `execwire/configfile`의 `O_NOFOLLOW` 때문에 execwire 전체가 원래 빌드되지 않는다(이번 변경과 무관).
- `GOTOOLCHAIN=go1.26.8 make lint`: 0 issues (첫 실행에서 Arc의 미사용 `regular` 래퍼가 걸려 지웠다).
- `make test-ci-short`: EXIT=0.
- `make test-chain CHAIN=stablenet`: 통과.
- `make test-chain CHAIN=arc`: `x/arc/ingress`의 3개 테스트가 `context deadline exceeded`와 `signal: killed`로 실패했다. 공유 호스트 부하로 보인다. 같은 3개를 단독 재실행하면 통과했다(38초). `x/arc/nativestore`는 통과했다.
- 소비 패키지의 기존 테스트는 수정하지 않았다.
- `-race`는 돌리지 않았다. 동시성 함수는 옮기지 않았다.

## 줄 수
- 두 소비 패키지 변경: 약 35줄 추가, 537줄 삭제(파일 삭제 4개 포함).
- 새 `cowstore` 비테스트 파일은 약 270줄이다.
