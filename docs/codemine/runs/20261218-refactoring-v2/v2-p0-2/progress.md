# V2-P0-2 progress

## 기준

- 기준 main `57dfb0e`, 브랜치 `fix/verifier-compiler-hardening`.
- 시작 시 `go build ./...` 통과를 확인했다.
- push와 PR은 하지 않았다.

## 커밋

| 해시 | 내용 |
| --- | --- |
| `2e96814` | fix: remove fuzzy bytecode match from contract verification |
| `5626f43` | fix: restrict solc evm version to a known list |
| `25467fc` | fix: enforce solc compilation deadline over caller context |
| `a877566` | refactor: make solc download base url injectable |
| `0f0a3a0` | fix: verify solc download checksum and install atomically |
| `2fe16db` | fix: bound etherscan verification jobs and workers |
| `683dc37` | fix: close etherscan handler on server stop |
| `c50cae6` | docs: describe exact bytecode match and solc download checks |

## 끝낸 항목과 증거

### 2.1 유사도 폴백 제거

- RED: `TestCompareBytecodeRejectsNearMatch` (`internal/verifier/verifier_exact_test.go`).
  `verifier_exact_test.go:32: Should be false ... CompareBytecode near match, variance=true`. 불변 변수 참조가 있는 경우와 없는 경우, 길이가 다른 경우도 같은 이유로 실패했다.
- GREEN: `calculateSimilarity`, `MinBytecodeSimilarityThreshold`(`constants.go` 파일째), 쓰는 곳이 없어진 `max`를 지웠다. 세 비교 함수는 정확 일치만 `true`를 낸다.
- 바꾼 기존 시험:
  - 삭제: `TestConstants`, `TestCalculateSimilarity_*` 6개, `TestMax`.
  - `TestCompareBytecodeWithoutMetadata_HighSimilarity`를 `..._HighSimilarityRejected`로 바꾸고 `false`를 기대한다.
  - `TestSimilarityThreshold_BoundaryValues`를 `TestNoSimilarityThreshold_AnyDifferenceRejected`로 바꾸고 1%, 5%, 7% 모두 `false`를 기대한다.
  - `TestCompareBytecodeWithImmutables_NoRefs_FallsBackToSimilarity`는 이름만 `..._NoRefs_MetadataOnlyDiff`로 바꿨다(기대는 그대로 `true`).
- 정확 일치 세 경우(전체, 메타데이터만 다름, 불변 변수만 다름)의 기존 시험은 그대로 통과한다.

### 2.3 EVMVersion 허용 목록

- RED: `TestCompileRejectsUnknownEVMVersion`. 여섯 하위 케이스(`;id`, `--allow-paths`, `london;`, 공백, `london paris`, `London`)가 `Target error should be in err chain`으로 실패했다. 새 sentinel `ErrInvalidEVMVersion`은 시험이 컴파일되도록 먼저 넣었다.
- GREEN: `allowedEVMVersions`와 `validateEVMVersion`을 `validateCompilationOptions` 끝에 연결했다. `Compile` 진입에서 solc 실행 전에 걸린다.

### 2.4 MaxCompilationTime

- RED: `TestCompileEnforcesMaxCompilationTime`. 마감 없는 컨텍스트 두 케이스(combined json, standard json)가 `"30.76s" is not less than "3s"`로 실패했다. 호출자가 더 짧은 마감을 준 세 번째 케이스는 현재 코드에서도 통과했다(특성 확인용).
- GREEN: `createCompilationContext`가 `opts.Timeout`(없으면 `ctx`)을 부모로 `MaxCompilationTime` 마감을 항상 건다. 반환 `cancel`은 항상 non-nil이다. 두 경로 모두 이 함수를 거친다. `cmd.WaitDelay`를 1초로 걸어 손자 프로세스가 파이프를 잡아도 타임아웃 오류가 늦지 않게 했다.
- 가짜 solc는 `exec sleep 30`을 실행하는 셸 스크립트다. `windows`에서는 `t.Skip`한다. 다른 OS에서는 건너뛰지 않는다.

### 2.2 solc 다운로드 검증

- 리팩토링 커밋 `a877566`에서 기준 주소, HTTP 클라이언트, 크기 상한, 다운로드 뮤텍스를 `SolcCompiler` 필드로 뺐다. 동작은 그대로다.
- RED: `solc_download_test.go`. `RejectsChecksumMismatch`(`Expected error with "compiler checksum mismatch" in chain but got nil`), `RejectsOversizeBody`, `CancelledLeavesNoFile`(`Should be empty, but was [solc-0.8.20+commit.a1b2c3d4]`), `RejectsUnknownVersion`, `ConcurrentCallsShareOneFetch`가 실패했다. `AtomicInstall`은 기존 코드에서도 통과했다(특성 확인용).
- GREEN: `list.json` 조회(8 MiB 상한, https만), SHA-256 대조, `.solc-<버전>.tmp-*` 임시 파일(0600), 128 MiB 상한, `Sync`, `chmod 0755`, `rename`을 구현했다. 실패하면 임시 파일을 지운다. 새 sentinel은 `ErrChecksumMismatch`, `ErrDownloadTooLarge`, `ErrVersionNotListed`다.
- 동시 호출은 새 패키지 없이 `sync.Mutex` 하나로 직렬화하고, 잠금 안에서 설치 여부를 다시 보므로 두 번째 호출은 받지 않는다.
- 새 동시성 시험 `TestDownloadVersionConcurrentCallsShareOneFetch`를 `GOMAXPROCS=1 go test -race -count=200`으로 통과했다.

### 2.5 etherscan 잡 제한

- RED: 네 시험(`handler_jobs_test.go`)을 먼저 쓰고, 컴파일되도록 `newHandlerWithLimits`와 빈 `Close()`만 넣은 상태에서 돌렸다.
  - `TestVerifyJobsAreBounded`: `does not contain "too many pending verifications"`, 잡 4개 존재.
  - `TestVerifyWorkersAreBounded`: `a third verification started while both workers were busy`.
  - `TestFinishedJobsExpire`: `does not contain "Unknown guid"`.
  - `TestCloseCancelsRunningVerification`: `timed out waiting for the verification context to be cancelled`.
- GREEN: `maxJobs`(256, 대기와 실행 중인 잡), 세마포어 `maxWorkers`(2), TTL 1시간(주입 가능한 `now`), 429와 503 응답, `Close()`(컨텍스트 취소와 `WaitGroup`)를 넣었다. 만료 정리는 새 요청이 들어올 때 하고, `checkverifystatus`도 만료된 잡을 없는 것으로 본다. 새 고루틴은 요청마다 하나이고 `wg`와 컨텍스트로 종료된다.
- `pkg/api/server.go`: `Server.etherscan` 필드를 추가하고 `stopBackground`에서 `Close()`를 부른다.
- 동시성 게이트: `GOMAXPROCS=1 go test -race -count=200 -run '^(TestVerifyJobsAreBounded|TestVerifyWorkersAreBounded|TestFinishedJobsExpire|TestCloseCancelsRunningVerification)$' ./internal/api/etherscan` 통과(12.1초).

### 문서

- `docs/CONFIG.md` 검증 절에 정확 일치, solc 다운로드 검증, 마감, 잡 상한을 적었다.

## 계획과 다른 점

- EVM 허용 목록에 solc의 camelCase 이름 `tangerineWhistle`, `spuriousDragon`을 넣었다. 계획의 소문자 나열에는 없었다.
- 임시 파일 이름을 `.solc-<버전>.tmp-*`로 했다(계획은 `solc-<버전>.tmp-*`). 앞의 `solc-`가 있으면 받는 도중 `ListVersions`에 잡히기 때문이다.
- `list.json`에서 `+commit.` 없는 버전은 `version` 필드가 같고 `prerelease`가 비어 있는 첫 빌드로 고른다. 이전 URL 방식(`solc-...-v0.8.20`)은 실제 호스트에 없는 이름이었다.
- 다운로드 뮤텍스는 버전 구분 없이 하나다. 다른 버전의 다운로드도 순서대로 받는다. 설치돼 있으면 `DownloadVersion`은 아무것도 하지 않는다.
- `handler_test.go`의 `mockStorage`에 뮤텍스를 넣었다. 작업자가 둘이 되면서 시험용 맵에 동시 쓰기가 생겨 `-race`가 잡았다.
- 끝난 잡의 총 개수에는 별도 상한이 없다. 대기 잡만 `maxJobs`로 막고, 끝난 잡은 TTL로만 지운다. 처리량이 작업자 수로 묶여 있어 한 시간 안에 쌓이는 양이 제한된다.
- 서버 연결(`stopBackground`) 줄에는 별도 RED 시험을 쓰지 않았다. 기존 `pkg/api` 시험이 통과함을 확인했다.

## 실행한 명령과 결과

- `go build ./...`, `go vet ./...`: 통과.
- `go test -short -count=1 ./internal/verifier ./internal/compiler ./internal/api/etherscan ./pkg/api/...`: 모두 ok.
- `go test -race -count=1 ./internal/compiler`: ok. `go test -race -count=20 ./internal/api/etherscan`: ok.
- `GOTOOLCHAIN=go1.26.8 make lint`: `0 issues.`
- `go.mod`, `go.sum` diff: 0줄.
- `make test-ci-short`: 아래 "전체 시험" 절에 적는다.

## 전체 시험

- 첫 `go test -short -count=1 -timeout=10m ./...`(루트 모듈): 패키지 106개 ok, 실패 1개.
  - 실패: `pkg/chains` `TestChainIdentifierLimits`. `chain_identifiers_test.go:134: internal/compiler: 1 chain-specific names, limit 0`.
  - 원인: EVM 허용 목록의 `"istanbul"`(이더리움 하드포크 이름)이 StableNet 합의 이름 검사에 걸렸다.
  - 조치: `pkg/chains/testdata/chain-identifiers.txt`에 `internal/compiler 1` 한 줄을 넣었다. 계획에 없던 파일이지만 이 시험이 요구하는 기록 방식이다. `standardNames`에 `istanbul`을 넣으면 합의 쪽 집계가 달라져 그렇게 하지 않았다.
  - 조치 뒤 `go test -count=1 ./pkg/chains`: ok.
- 위 한 건을 빼고 나머지 패키지는 모두 통과했다. 조치 뒤 루트 모듈 전체를 다시 돌리지는 않았다(변경이 데이터 한 줄이라 `pkg/chains`만 다시 돌렸다).
- `execwire`와 `x/stablenet/executor` 모듈은 돌리지 않았다. 이 작업이 건드리지 않는 모듈이다.
- `make test-ci-short` 자체는 첫 실행에서 같은 한 건으로 `Error 1`이었다.

## 남은 일과 위험

- `stripMetadata`의 `LastIndex` 방식은 계획대로 그대로 뒀다.
- 정확 일치로 바뀌어 낯선 메타데이터 형식의 컨트랙트가 이전보다 더 자주 거부될 수 있다.
- `list.json`과 바이너리가 같은 출처라 출처 침해는 막지 못한다.
- push 전에 P0-3, P0-6의 `server.go`, `handler.go` 수정과 리베이스 충돌을 확인해야 한다.
