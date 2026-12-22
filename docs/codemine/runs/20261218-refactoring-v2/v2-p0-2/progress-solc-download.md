# solc 내려받기 제한 진행 기록

계획은 [plan-solc-download.md](plan-solc-download.md)다.

## 1. 파일별 변경

| 파일 | 변경 |
|---|---|
| `internal/compiler/policy.go` | 새 파일. 허용 목록을 적용하는 함수 `allowedBuilds` 하나 |
| `internal/compiler/installed.go` | 새 파일. 파일 이름 해석(`solcFileVersion`)과 설치 버전 찾기. 컴파일, `IsVersionAvailable`, `ListVersions`가 같이 쓴다 |
| `internal/compiler/solc.go` | 찾은 절대 경로로 컴파일한다. 전체 버전 이름으로 설치한다. `list.json`에서 얻은 버전을 검사한다. 목록 캐시(10분, 시계 주입)를 더했다. `downloadMu`를 `sync.Once`로 만드는 크기 1 채널로 바꿨다 |
| `internal/compiler/compiler.go` | `Config.AllowedVersions`와 그 검사, `ErrVersionNotAllowed`, `ErrAmbiguousVersion` |
| `internal/config/indexer.go` | `verifier.allowed_versions` |
| `internal/config/testdata/` 3개 | `AllowedVersions` 필드 5줄만 늘었다 |
| `pkg/app/app_api.go` | `newCompilerConfig`로 값을 넘긴다. 개수를 시작 로그에 적는다. 조건이 맞으면 경고한다 |
| `pkg/app/app_multichain.go` | 체인별 설정의 `Verifier`를 빈 값으로 만든다 |
| `internal/compiler/solc_policy_test.go`, `pkg/app/verifier_wiring_test.go` | 새 시험 |
| `internal/compiler/compiler_test.go` | `TestListVersions`가 전체 버전을 정확히 비교한다 |
| `pkg/app/chain_config_mapping_test.go` | 체인 설정의 `Verifier`가 빈 값인지 확인한다 |
| `docs/CONFIG.md`, `config.example.yaml` | 설정과 동작 설명 |

`internal/api/etherscan`의 시험은 고치지 않았다. 이름이 정확히 같은 대역 파일을 그대로 찾는다.

## 2. RED

동작이 없는 필드와 오류 값만 먼저 두고 시험을 돌렸다.

```text
--- FAIL: TestAllowedVersions (build_entry,_other_build, other_release,_short, other_release,_full)
--- FAIL: TestConfigValidateAllowedVersions
--- FAIL: TestBuildEntryRefusesOtherListedBuild
--- FAIL: TestBuildEntryRefusesFileWithoutCommit
--- FAIL: TestShortAndFullRequestShareOneFile
--- FAIL: TestDownloadRejectsInvalidListedVersion
--- FAIL: TestInstalledVersionResolution (one_build, two_builds, leftovers_ignored, directory)
--- FAIL: TestInstalledSymlinks
--- FAIL: TestListVersionsReturnsFullSortedVersions
--- FAIL: TestBuildListCache
--- FAIL: TestDownloadWaitCanBeCancelled (5.09s)
--- FAIL: TestChainAppConfigSharesWithGlobal        (Config.Verifier.AllowedVersions 공유)
--- FAIL: TestChainAppConfigMapsEveryChainField
--- FAIL: TestVerifierAllowedVersionsReachCompiler
--- FAIL: TestVerifierWarnsOfUnrestrictedDownload   (경고 0건, 틀린 항목에 오류 없음)
```

`TestZeroValueRefusesCancelledDownload`는 처음 형태로는 바꾸기 전에도 통과했다. 설치된 버전을 두고 반복하도록 고쳤고, `TestDownloadWaitCanBeCancelled`는 둘째 호출이 대기에 들어간 뒤 취소하도록 고쳤다. 고친 두 시험의 RED는 다시 확인하지 않았다.

## 3. GREEN과 실행한 검사

| 검사 | 결과 |
|---|---|
| `gofmt -l internal pkg` | 출력 없음 |
| `go vet ./internal/... ./pkg/app`, `go build ./...` | 통과 |
| `go test -race -count=1` compiler, config, verifier, api/etherscan | 통과 |
| `pkg/app`의 설정, 다중 체인, 검증기 배선, 해제 순서 시험 | 통과. 실제 RPC와 PostgreSQL이 필요한 2개는 skip |
| 대기, 취소, 동시 호출 시험 `-race -count=200`, `GOMAXPROCS=1`과 기본값 | 통과 |
| `GOTOOLCHAIN=go1.26.8 make lint` | 0 issues |
| `make check-ast` | 새 위반 0건 |
| `python3 -B scripts/check_docs.py` | 오류 0건 |

loopback을 여는 시험과 `make check-ast`는 sandbox 밖에서 돌렸다. 실제 solc 다운로드 호스트에는 접속하지 않았다.

## 4. 계획과 다른 점

- **형식이 틀린 항목**: 계획 2.1은 "시작할 때 실패한다"고 적었다. `compiler.Config.Validate`는 실패하지만, `pkg/app/app_api.go`의 기존 코드는 검증기 생성 오류를 경고로 남기고 계속 시작한다. 이 지점은 바꾸지 않았다. 제한 없이 컴파일하는 일은 없고 컨트랙트 검증이 꺼진다. `docs/CONFIG.md`에는 실제 동작을 적었다. 인덱서 시작까지 실패시킬지는 정해야 한다.
- **새 오류 값**: 후보가 둘 이상인 경우에 `ErrAmbiguousVersion`을 더했다.
- **계획에 없는 해석**: `IsVersionAvailable`과 `ListVersions`는 설치 여부만 알려 주고 허용 목록을 보지 않는다. `ListVersions`의 정렬은 문자열 순서다. 그래서 `0.8.10`이 `0.8.9`보다 앞선다.
- **커밋의 대소문자**: 설치 파일 찾기와 `list.json` 경로 비교에도 적용했다. 그러지 않으면 대문자 커밋 요청이 받은 파일을 다시 찾지 못한다.

## 5. 확인하지 않은 것

- Windows의 `.exe` 처리와 Linux 실행은 확인하지 않았다. macOS에서만 돌렸다.
- 실제 `list.json`과 실제 solc 바이너리로는 확인하지 않았다.
- `make test-ci-short`, `make test-postgres`, 전체 `pkg/app` 시험은 돌리지 않았다.

## 구현 뒤 바꾼 것

목록이 허용하지 않는 파일이 있으면 요청을 거절하던 것을, 그 파일을 건너뛰도록 바꿨다. 이름에 커밋이 없는 `solc-0.8.20`이나 다른 커밋의 파일이 남아 있어도, 허용한 커밋의 파일을 쓰거나 내려받는다. `TestBuildEntryPassesOverOtherFiles`가 고정하며 바꾸기 전에는 실패했다. 위에 적은 거절 동작의 설명은 이 내용으로 바뀐다. `usableInstalled`는 `findInstalled`에 합쳤다.

## 리뷰 뒤 고친 것

[review-solc-download](review-solc-download.md)의 지적을 다음과 같이 처리했다. 동작을 바꾼 것은 시험을 먼저 써서 실패를 확인했다.

| 지적 | 처리 |
|---|---|
| 1 | 요청과 이름이 같은 파일을 먼저 `stat`한다. 읽기 권한이 없는 디렉터리에서도 쓴다. 디렉터리를 읽지 못하면 `ErrCompilerNotFound`에 원인을 담고, 자동 다운로드가 켜져 있으면 목록으로 정한다 |
| 2 | 빌드가 여럿이고 자동 다운로드가 켜져 있으면 `list.json`에 적힌 빌드를 쓴다. 긴 이름 하나를 그대로 쓰는 것은 의도한 동작이라 계획과 설정 문서에 적었다 |
| 3, 4 | `docs/CONFIG.md`와 계획의 문장을 고쳤다 |
| 5 | 그대로 둔다. 컴파일러 이름의 디렉터리를 운영자가 직접 만든 경우뿐이고, 오류가 그 경로를 알려 준다 |
| 6 | 요청과 이름이 같은 링크를 따라갈 수 없으면 전처럼 오류다. 대상이 없는 링크는 전처럼 없는 것으로 본다 |
| 7 | 그대로 둔다. 배포한 이름은 모두 소문자 `solc-`다 |
| 8 | 빈 목록은 캐시하지 않고, 내려받기에 실패하면 캐시를 버린다 |
| 9 | 주석을 고쳤다 |
| 변형 시험 | 빠진 시험 6개(커밋 대소문자 두 곳, 릴리스 비교, 파싱 실패 캐시, prerelease, 릴리스 일치)를 더했다 |
