# V2-P2-f1 검증 기록

## 1. 결론

지정한 검증 명령은 모두 통과했다. 실패와 Skip은 없다. 구현 때 `make test-chain CHAIN=arc`에서 실패한 `x/arc/ingress` 테스트 셋도 이 브랜치에서 `-count=3`으로 모두 통과했다.

- 브랜치: `refactor/execwire-cowstore`, main `50fc3bf` 위로 rebase한 뒤 검증했다(충돌 없음).
- 환경: darwin/arm64, 로컬 `go1.26.12`, lint는 `GOTOOLCHAIN=go1.26.8`. 다른 에이전트와 같은 호스트를 나눠 썼다.
- 샌드박스 안에서는 Go 캐시를 쓸 수 없어 go와 make 명령은 샌드박스 밖에서 실행했다.

---

## 2. 실행 결과

| 명령 | 위치 | 결과 |
| --- | --- | --- |
| `go build ./...` | 루트 | 통과 |
| `go vet ./...` | 루트 | 통과 |
| `go build ./...`, `go vet ./...` | `execwire` | 통과 |
| `GOOS=linux go vet ./...` | `execwire` | 통과 |
| `go build ./...`, `go vet ./...` | `x/stablenet/executor` | 통과 |
| `GOOS=linux go vet ./x/arc/nativestore/` | 루트 | 통과 |
| `GOOS=freebsd go build ./cowstore/` | `execwire` | 통과(`_other.go` 컴파일 확인) |
| `GOTOOLCHAIN=go1.26.8 make lint` | 루트 | EXIT=0, `0 issues.` |
| `golangci-lint run ./cowstore/...` | `execwire` | `0 issues.` (CI의 모듈별 lint와 같은 도구, 바뀐 패키지만) |
| `golangci-lint run ./nodestore/...` | `x/stablenet/executor` | `0 issues.` (위와 같다) |
| `gofmt -l` | 바뀐 세 패키지 | 출력 없음 |
| `make test-execwire` | 루트 | EXIT=0, 8개 패키지 `ok`(`cowstore` 포함, `-race`) |
| `make test-executor-stablenet` | 루트 | EXIT=0, 6개 패키지 `ok`(`nodestore` 67.2s, `-race`) |
| `go test -count=1 ./x/arc/nativestore/...` | 루트 | EXIT=0, 테스트 47 통과, 0 실패, 0 Skip, 61.6s |
| `go test -count=1 ./nodestore/...` | `x/stablenet/executor` | EXIT=0, 테스트 17 통과, 0 실패, 0 Skip, 175.2s |
| `go test -count=1 ./cowstore/...` | `execwire` | EXIT=0, 테스트 6 통과, 0 실패, 0 Skip |
| `make test-ci-short` | 루트 | EXIT=0, 555초, 121개 패키지 `ok`, `FAIL` 0 |
| `make test-chain CHAIN=arc` | 루트 | EXIT=0, 71초, 12개 패키지 `ok`, `FAIL` 0 |
| `make test-chain CHAIN=stablenet` | 루트 | EXIT=0, 28초, 10개 패키지 `ok`, `FAIL` 0 |
| `betterleaks git . --log-opts="main..HEAD"` | 루트 | `no leaks found` |

테스트 수는 `go test -json`의 `"Test"` 필드가 있는 `pass`, `fail`, `skip` 행을 센 값이다. 하위 테스트도 한 건으로 센다.

`make test-ci-short` 안의 관련 패키지 시간은 다음과 같다. `x/arc/ingress` 126.7s, `x/arc/nativestore` 48.7s, `execwire/cowstore` 0.6s, `x/stablenet/executor/nodestore` 89.2s.

---

## 3. 구현 때 실패한 `x/arc/ingress` 테스트

### 의존 관계

`go list -deps ./x/arc/ingress`에 `x/arc/nativestore`와 `execwire/cowstore`가 모두 나온다. 그러니 이 브랜치의 변경은 이 테스트들에 영향을 줄 수 있다.

### 옮긴 코드가 경로에 있는지

있다. 세 테스트는 유지보수 조정자(`maintenanceCoordinator.run`)를 실제로 돌린다. 그 경로가 부르는 `nativestore` 함수는 다음과 같다.

- `nativestore.Compact`(`x/arc/ingress/maintenance_steps.go:408`)는 스테이지에 `writeJSON`과 `copyTree`를 쓰고 `identity`로 교체본을 확인한다(`x/arc/nativestore/store.go:248-273`).
- `nativestore.Release`(`maintenance_steps.go:440`)는 트리 삭제와 동기화를 쓴다.
- 저널과 락은 `nativestore.PrivateFile`을 부른다(`maintenance_journal.go:146`, `maintenance_lock_unix.go:17`).

### 기한과 기다리는 것

- 픽스처는 테스트 바이너리 자신을 셸 스크립트로 다시 실행해 네이티브 도우미로 쓴다(`maintenance_test.go:106`).
- 조정자 설정과 유지보수 옵션의 `Timeout`은 둘 다 5초다(`maintenance_test.go:111,116`). 도우미 프로세스 하나가 5초 안에 끝나야 한다.
- `TestMaintenanceLiveRunDrainsAndResumesBothOwnedWorkers`는 재개 뒤 작업자가 5초 안에 준비되기를 기다린다(`maintenance_test.go:384-390`).
- `TestMaintenanceRecoversEachDurableBoundaryWithoutRestartingRaw`는 경계 11곳마다 중단과 복구를 반복하므로 도우미 실행이 가장 많다.

구현 때 나온 `context deadline exceeded`와 `signal: killed`는 이 5초 기한이 도우미 프로세스를 끊을 때 나는 형태와 맞는다. 호스트 부하로 큰 테스트 바이너리를 다시 띄우는 시간이 늘었다는 설명과 어긋나지 않는다. 다만 원인을 직접 관찰하지는 못했다(확인 안 됨).

### 이 브랜치에서 반복 실행

`go test -count=3 -v -run '^(...세 테스트...)$' ./x/arc/ingress`, EXIT=0, 전체 46초.

| 테스트 | 1회 | 2회 | 3회 |
| --- | --- | --- | --- |
| `TestMaintenanceUnfinishedReleaseBlocksStartupAndResume` | 1.70s | 0.88s | 1.14s |
| `TestMaintenanceRecoversEachDurableBoundaryWithoutRestartingRaw` | 14.37s | 12.51s | 10.82s |
| `TestMaintenanceLiveRunDrainsAndResumesBothOwnedWorkers` | 0.85s | 0.93s | 0.97s |

9회 중 9회 통과했다. `make test-ci-short`와 `make test-chain CHAIN=arc`에서도 `x/arc/ingress`가 통과했다. main에서 같은 테스트를 돌려 시간을 비교하지는 않았다(별도 worktree를 만들 수 없었다).

---

## 4. 검증하지 않은 범위

- `GOOS=linux go vet ./nodestore/`(`x/stablenet/executor`)는 `github.com/supranational/blst`가 cgo 없이 교차 컴파일되지 않아 실패했다. 이번 변경과 무관한 환경 문제다. linux 대상의 nodestore 정적 검사는 하지 못했다.
- `GOOS=windows`는 기존 `execwire/configfile/json.go:64`의 `syscall.O_NOFOLLOW` 때문에 `execwire` 전체가 빌드되지 않는다. main에도 있는 문제다.
- 실제 linux에서 테스트를 돌리지 않았다. linux의 `Statfs` 동등성은 표준 라이브러리 소스를 읽어 확인했다(검토 기록 4절).
- `make test-race`와 PostgreSQL 테스트는 돌리지 않았다. 동시성 코드를 옮기지 않았고, 지정 명령에 없다.
- 모듈 전체 golangci-lint(`execwire`, `x/stablenet/executor`의 `./...`)는 돌리지 않고 바뀐 패키지만 돌렸다.

## 리뷰 뒤 수정

- `cowstore.Files`의 영값이 fail-open이었다. `Unsafe`가 nil이면 변조된 봉인 파일을 읽어도 nil을 돌려줬다.
- RED: `TestZeroFilesFailsClosed`가 `tampered read error = <nil>, want ErrUnsafe`로 실패했다.
- 수정: 패키지 센티넬 `ErrUnsafe`를 두고, `Unsafe`가 nil이면 이것을 돌려준다. 호출자 두 곳은 계속 자기 센티넬을 넘기므로 동작이 같다.
- GREEN: `go test ./...`(execwire), `x/arc/nativestore`, `nodestore`(executor 모듈) 통과. `GOOS=linux go vet ./cowstore`, `GOOS=freebsd go build ./cowstore` 통과. `make lint` 0 issues.
