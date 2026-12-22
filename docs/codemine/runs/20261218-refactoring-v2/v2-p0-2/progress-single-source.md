# 단일 소스 검증 수정 진행 기록

계획은 [plan-single-source](plan-single-source.md)다. 기준 커밋은 `b5ec6654`, 브랜치는 `fix/single-source-verification`이다.

## 파일별 변경

| 파일 | 변경 |
|---|---|
| `internal/compiler/solc.go` | 단일 소스를 Standard JSON으로 감싼다. 컨트랙트 고르기는 `selectContract` 하나가 한다. `NormalizeEVMVersion`을 추가했다. 단일 소스일 때만 EVM 버전과 음수 `runs`를 검사한다. `buildSolcArgs`, `executeSolcCommand`, `parseCompilationOutput`, `prepareSourceFile`을 지웠다. `newWorkDir`은 주석만 고쳤다 |
| `internal/compiler/compiler.go` | `ErrContractNotFound`, `ErrAmbiguousContract`, `ErrInvalidOptimizationRuns`를 추가했다 |
| `internal/api/etherscan/handler.go` | 폼의 `evmversion`을 정리해 `VerificationRequest.EVMVersion`에 넣는다. 작업 하나를 지울 때는 정렬하지 않는다 |
| `docs/CONFIG.md` | 계획 2.5의 네 가지와 단일 소스에 적용하는 설정을 적었다 |
| `solc_single_source_test.go`, `handler_evm_test.go`, `handler_evict_test.go` | 새 시험 |
| `compiler_test.go`, `evmversion_test.go`, `solc_workdir_test.go`, `solc_timeout_test.go`, `handler_test.go` | 아래 목록대로 옮기거나 고쳤다 |

### 옮기거나 지운 시험

| 이전 | 이후 |
|---|---|
| `TestParseCompilationOutput` | `TestCompileSingleSourceWithWarningOnStderr` (코드, ABI, 메타데이터) |
| `TestParseCompilationOutput_NoContractName` | `TestCompileSelectsContract`의 `single: empty name, one with runtime code` |
| `TestParseCompilationOutput_ContractNotFound` | `TestCompileSelectsContract`의 `single: missing name` |
| `TestParseCompilationOutput_EmptyContracts` | `TestParseStandardJsonOutput_EmptyContracts` |
| `TestParseCompilationOutput_InvalidJSON` | `TestParseStandardJsonOutput_InvalidJSON` |
| `TestSolcFindsSourceWithRelativeTempDir` | `TestSolcRunsWithRelativeTempDir`. 소스 파일이 없으므로 상대 `TMPDIR` 아래에서 실행되고 디렉터리가 절대 경로이며 지워지는지 본다 |
| `TestSolcRunsInItsOwnDirectory` | 단일 소스의 기대값을 `contract.sol`에서 빈 디렉터리로 바꿨다. `nonEmptyLines`는 지웠다 |
| `TestCompileEnforcesMaxCompilationTime`의 `combined json` 사례 | 이름만 `single source`로 바꿨다 |

`handler_test.go`의 `processVerification` 호출 5곳에는 빈 `evmVersion` 인자를 더했다.

## RED

구현 전에 새 동작 시험을 먼저 돌렸다.

- `internal/compiler`: `TestCompileWrapsSingleSourceInStandardJson` 4건, `TestCompileSingleSourceWithWarningOnStderr`, `TestCompileSetsCompilerVersion/standard_json`, `TestCompileSingleSourceImmutableReferences`, `TestCompileSelectsContract` 10건, 음수 `runs` 거절, `error_in_output,_single_source`가 실패했다.
- `NormalizeEVMVersion` 시험을 더한 뒤에는 `undefined: NormalizeEVMVersion`으로 빌드가 실패했다.
- `internal/api/etherscan`: `TestVerifySourceCodePassesEVMVersionToCompiler` 4건은 `Fail - Unable to verify`였다. `TestVerifySourceCodeUnknownEVMVersion`은 `invalid evm version` 대신 `bytecode mismatch`였고 solc가 실행됐다.
- `TestEvictFinishedOrder`는 구현 전에도 통과했다. 동작을 바꾸지 않는 수정의 보호 시험이다.

## GREEN

`internal/compiler`, `internal/api/etherscan`, `internal/verifier`가 모두 통과했다.

## 공식 solc 수동 확인

저장소 밖의 임시 시험을 `go test -overlay`로 넣어 확인했다. `Compile`의 코드와 `solc --bin-runtime`의 코드를 끝의 메타데이터를 떼고 비교했다. 모든 실행에서 `--bin-runtime` 쪽 표준 오류에 경고가 있었다.

| 버전 | 소스 | evmVersion | 최적화 끔 (바이트, 불변 위치) | 최적화 켬 (바이트, 불변 위치) | 일치 |
|---|---|---|---|---|---|
| 0.4.26 | 일반 | 기본 | 189, 0 | 154, 0 | 2/2 |
| 0.5.17 | 일반 | 기본 | 155, 0 | 125, 0 | 2/2 |
| 0.6.12 | 일반 | 기본 | 155, 0 | 125, 0 | 2/2 |
| 0.6.12 | 불변 변수 | 기본 | 150, 2 | 108, 1 | 2/2 |
| 0.6.12 | 일반 | istanbul | 155, 0 | 125, 0 | 2/2 |
| 0.8.20 | 일반 | 기본 | 457, 0 | 199, 0 | 2/2 |
| 0.8.20 | 불변 변수 | 기본 | 305, 2 | 151, 1 | 2/2 |
| 0.8.20 | 일반 | paris | 475, 0 | 209, 0 | 2/2 |
| 0.8.30 | 일반 | 기본 | 457, 0 | 199, 0 | 2/2 |
| 0.8.30 | 불변 변수 | 기본 | 305, 2 | 151, 1 | 2/2 |
| 0.8.30 | 일반 | paris | 475, 0 | 209, 0 | 2/2 |

같은 5개 버전에서 이름을 비운 경우도 확인했다.

- 인터페이스, 추상 컨트랙트, 컨트랙트 하나를 함께 둔 소스는 그 컨트랙트를 골랐다.
- 여기에 `internal` 함수만 있는 라이브러리를 더하면 `specify one of A, L` 오류가 났다. 라이브러리에는 실행 코드가 있다.
- 문법 오류는 `compilation failed: Expected identifier but got '}'`였다.

## 실행한 검사

| 검사 | 결과 |
|---|---|
| `gofmt -l cmd internal pkg x` | 출력 없음 |
| `go vet ./internal/...`, `go build ./...` | 통과 |
| `go test -race -count=1` (`internal/compiler`, `internal/verifier`, `internal/api/etherscan`, `pkg/api/graphql`) | 통과 |
| 작업 시험 `-race -count=200`, `GOMAXPROCS=1`과 기본값 | 통과 |
| `GOTOOLCHAIN=go1.26.8 make lint` | 0 issues |
| `make check-ast` | 새 위반 0 |
| `python3 -B scripts/check_docs.py` | 오류 0 |

작업 시험은 `handler_jobs_test.go`와 `handler_evict_test.go`의 시험이다. solc 대역을 실행하는 `handler_evm_test.go`는 200회 반복에서 뺐다.

## 계획과 다른 점

- 오류 값 세 개를 `compiler.go`에 추가했다. 계획에는 이름이 없다.
- 없는 이름의 오류에도 고를 수 있는 이름을 적는다. 출력에 파일이 여러 개면 `file.sol:Name`으로 적는다.
- `runs`와 EVM 버전 검사는 `validateCompilationOptions`에 있어 solc를 내려받기 전에 거절한다.
- `processVerification`에 `evmVersion` 인자를 더했다.
- `NormalizeEVMVersion`은 모르는 값도 앞뒤 공백은 없애서 돌려준다. 공백만 있는 값은 빈 값이 된다.

## 확인하지 않은 것

- `make test-ci-short`, `make test-postgres`
- Windows와 Linux에서의 실행
- 실제 노드와 실제 solc를 이은 `verifysourcecode` 전 구간, GraphQL `verifyContract` 전 구간
- UTF-8이 아닌 바이트가 든 단일 소스. `json.Marshal`은 그 바이트를 U+FFFD로 바꾼다. 전에는 파일에 그대로 썼다
