# 검토: solc를 전용 디렉터리에서 실행하는 변경

## 판정

수정 1건을 반영한 뒤 머지하는 것을 권한다. 변경의 목적대로 두 컴파일 경로 모두 전용 디렉터리에서 실행된다. 다만 `TMPDIR`이 상대 경로이면 단일 소스 컴파일이 실패하는 회귀가 있다.

기준 커밋은 `a6b66142`이고, 검토 대상은 커밋 전의 작업 트리다.

## 발견

### 1. 낮음: 상대 경로 `TMPDIR`에서 단일 소스 컴파일이 실패한다 (이번 변경의 회귀)

- 위치: `internal/compiler/solc.go:386`, `internal/compiler/solc.go:437`
- `os.MkdirTemp`는 `TMPDIR`이 상대 경로이면 상대 경로를 돌려준다. 소스 파일 경로도 상대 경로가 된다. solc의 작업 디렉터리를 `tmpDir`로 바꿨으므로 그 경로가 `tmpDir` 아래에서 다시 해석되어 파일을 찾지 못한다.
- `TMPDIR=realtmp`, `TMPDIR=./tmplink`로 확인했다. 변경 전은 성공하고 변경 후는 `ErrCompilationFailed`다. 요청자는 `contract.sol` is not found 형태의 컴파일 실패를 받는다.
- Standard JSON 경로는 성공한다. 절대 경로 `TMPDIR`(심볼릭 링크 포함)은 두 경로 모두 성공한다.
- 제안: `prepareSourceFile`에서 `MkdirTemp` 결과를 `filepath.Abs`로 바꾼 뒤 `sourceFile`을 만든다. 테스트에 상대 경로 `TMPDIR` 경우를 추가한다.

### 2. 낮음: Standard JSON 경로에도 쓰기 가능한 임시 디렉터리가 필요해졌다

- 위치: `internal/compiler/solc.go:172`
- `TMPDIR`이 읽기 전용이거나 없을 때, 변경 전에는 Standard JSON 컴파일이 성공했고 변경 후에는 `failed to create temp directory`로 실패한다. 단일 소스 경로는 변경 전에도 실패했다.
- 저장소의 배포 정의에서는 문제가 없다. `Dockerfile`과 `docker-compose.yml`은 루트 파일 시스템을 읽기 전용으로 두지 않는다. `deployments/testnets/compose.draft.yaml`의 indexer 서비스는 `/tmp`가 tmpfs다. systemd 유닛은 `PrivateTmp=true`다.
- 저장소 밖에서 읽기 전용 루트를 `/tmp` 없이 쓰는 환경은 영향을 받는다.
- 제안: `docs/CONFIG.md`에 쓰기 가능한 임시 디렉터리(`TMPDIR`)가 필요하다고 한 구절을 적는다.

### 3. 참고: 동작이 달라지는 점

- indexer의 작업 디렉터리에 둔 파일을 `import`로 가져다 쓰던 구성은 더 이상 동작하지 않는다. 의도한 변화이고 `docs/CONFIG.md`의 문장이 대신할 방법을 알려 준다. 릴리스 설명에도 적는 편이 좋다.
- `BinDir: "."`는 변경 전에는 실행 파일을 `PATH`에서 찾아 실패했다. 변경 후에는 성공한다(`internal/compiler/solc.go:121`).

### 4. 참고: 이번 변경과 무관한 기존 결함

- 위치: `internal/compiler/solc.go:439`
- 단일 소스 경로는 `CombinedOutput`을 쓴다. 0.6.12, 0.8.20, 0.8.30에서 SPDX 식별자 없는 소스처럼 경고가 나오면 표준 오류가 JSON 앞에 섞여 `failed to parse JSON output`이 된다. 변경 전후가 같다. 별도 수정 대상이다.

## 문서 문장

`docs/CONFIG.md:457`의 문장은 동작과 맞고 표현도 중립적이다. 임시 디렉터리 삭제는 정상 종료, 컴파일 실패, 타임아웃에서 확인했다. indexer 프로세스가 강제 종료되면 디렉터리가 남을 수 있다. 문장에 빠진 것은 발견 2의 조건이다.

## 실행한 확인

macOS에서 공식 solc 0.4.26, 0.5.17, 0.6.12, 0.8.20, 0.8.30 바이너리를 썼다. 비교용 테스트는 `go test -overlay`로 넣었고 소스는 고치지 않았다.

| 확인 | 결과 |
|---|---|
| 단일 소스와 Standard JSON의 `import` 해석 입력, 버전마다 200개, 변경 전후 비교 | 변경 후에는 모든 버전에서 제출한 입력만 사용했다 |
| 메타데이터를 뗀 바이트코드, 변경 전후, 버전 5종, 두 경로 | 같다 |
| `compilationTarget`의 소스 이름, `ContractName` 선택 | 변경 전후가 같다 |
| `BinDir` 상대, 절대, 심볼릭 링크와 `TMPDIR`, 작업 디렉터리 조합 | 상대 경로 `TMPDIR`(발견 1) 말고는 회귀 없음 |
| 동시 컴파일 24건 | 모두 성공 |
| 타임아웃(두 경로)과 임시 디렉터리 정리 | `ErrTimeout`, 남은 디렉터리 0개 |
| `go vet` (compiler, verifier, etherscan), `GOOS=linux`와 `windows`의 compiler vet | 통과 |
| `gofmt -l internal/` | 출력 없음 |
| `go test -race -count=1` (compiler, verifier, etherscan) | 통과 |
| `GOMAXPROCS=1 go test -race -count=200 -run TestSolcRunsInItsOwnDirectory` | 통과 |

### 새 테스트의 검출력

`TestSolcRunsInItsOwnDirectory`는 변경 전 `solc.go`에서 두 하위 테스트가 모두 실패한다. 아래 변형은 모두 실패로 잡혔고 살아남은 것은 없다.

| 변형 | 실패한 하위 테스트 |
|---|---|
| 단일 소스 경로의 `cmd.Dir` 제거 | single source |
| Standard JSON 경로의 `cmd.Dir` 제거 | standard json |
| `filepath.Abs` 제거 | 둘 다 |
| 단일 소스 경로의 디렉터리 삭제 제거 | single source |
| Standard JSON 경로의 디렉터리 삭제 제거 | standard json |
| 작업 디렉터리를 `os.TempDir()`로 지정(경로별) | 해당 경로 |
| Standard JSON의 작업 디렉터리를 `/`로 지정 | standard json |

상대 경로 `TMPDIR`과 쓸 수 없는 임시 디렉터리는 이 테스트가 다루지 않는다.

## 확인하지 않은 것

- lint와 전체 테스트. 다른 작업이 장비를 쓰고 있어 돌리지 않았다.
- Linux와 Windows에서의 실제 실행. 두 플랫폼은 vet만 했다. Windows의 경로 처리와 디렉터리 삭제는 코드만 읽었다. 새 테스트는 Windows에서 건너뛴다.
- 컨테이너 이미지 빌드와 컨테이너 안에서의 컴파일.
- `auto_download`를 통한 실제 내려받기.

## 검토 뒤 고친 것

- 발견 1: `newWorkDir`가 임시 디렉터리를 절대 경로로 만든다. `TestSolcFindsSourceWithRelativeTempDir`가 고정한다. 고치기 전에는 실패했다.
- 발견 2: `docs/CONFIG.md`에 임시 디렉터리에 쓸 수 있어야 한다고 적었다.
- 발견 4는 소스 검증 수정에서 다룬다.
- 고친 뒤 세 패키지의 `-race` 테스트와 `make lint`가 통과했다. `make test-ci-short`는 이 두 수정 전의 코드에서 통과했고(패키지 `ok` 127개), 머지 전에 CI가 다시 돌린다.
