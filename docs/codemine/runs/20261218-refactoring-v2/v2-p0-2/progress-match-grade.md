# 검증 일치 등급 진행 기록

계획은 [plan-match-grade.md](plan-match-grade.md)다. 기준 커밋은 `9b0b1223`이다.

## 1. 파일별 변경

| 파일 | 변경 |
|---|---|
| `pkg/core/port/contract_verification.go` | `MatchGrade` 타입과 상수, `APIValue`(빈 값은 `unknown`), 기록의 `MatchGrade`와 `EVMVersion` |
| `internal/verifier/verifier.go` | `CompareBytecodeWithImmutables`가 `Comparison`(일치, 등급, 이유)을 돌려준다. 메타데이터를 항목별 CBOR 인코딩의 map으로 한 번 읽어 비교한다. `validSolcMetadata`는 `parseSolcMetadata`가 됐고 검사 규칙은 같다. `VerificationResult`에 등급과 EVM 버전 |
| `internal/compiler/metadata.go`, `solc.go`, `compiler.go` | 보고된 메타데이터를 한 번 읽어 `appendCBOR`와 `evmVersion`을 함께 얻는다. `CompilationResult.EVMVersion`은 없으면 요청 값이다 |
| `internal/api/etherscan/handler.go` | 등급과 EVM 버전을 저장한다 |
| `pkg/api/graphql` | `matchGrade` 필드. 검증하지 않은 주소는 `null`. `verifyContract`, `contractVerification`, `addressOverview.verificationInfo`가 같은 함수를 쓴다 |
| `x/stablenet/systemcontracts/verification.go` | 등록 기록은 `system` |
| `pkg/app/testdata/api/graphql-schema*.txt` | `ContractVerification.matchGrade(): String` 한 줄씩 늘었다 |
| `docs/CONFIG.md` | 메타데이터 비교, 등급, 등급이 보증하지 않는 필드 |

저장소 구현은 두 곳 모두 구조체를 JSON으로 저장하므로 고치지 않았다. 기록을 필드별로 옮기는 곳은 위 세 쓰기 경로와 GraphQL의 두 응답 변환뿐이다.

## 2. RED와 GREEN

기존 API만 쓰는 거절 시험을 먼저 실행했다. 네 경우 모두 통과시키고 있었다.

```
--- FAIL: TestVerifyRefusesOtherDeployedMetadata/other_compiler_version
    Error: Expected error with "bytecode mismatch" in chain but got nil.
--- FAIL: TestVerifyRefusesOtherDeployedMetadata/no_compiler_version_deployed
--- FAIL: TestVerifyRefusesOtherDeployedMetadata/other_experimental_flag
--- FAIL: TestVerifyRefusesOtherDeployedMetadata/no_metadata_deployed
```

등급, EVM 버전, 기록 필드의 시험은 구현 전에 컴파일되지 않았다.

```
internal/compiler/evmversion_reported_test.go: result.EVMVersion undefined
internal/verifier/match_grade_test.go: undefined: port.MatchGradeExact, undefined: Comparison
internal/api/etherscan/handler_evm_test.go: stored.MatchGrade undefined
x/stablenet/systemcontracts/verification_test.go: v.MatchGrade undefined
```

구현 뒤에는 모두 통과했다. 새 시험은 `match_grade_test.go`(계획 2절의 모든 행, 불변 변수가 있을 때와 없을 때), `evmversion_reported_test.go`, `contract_verification_test.go`(옛 JSON)다. 저장소 계약의 fixture, Etherscan, GraphQL, 시스템 컨트랙트 시험에는 단언을 더했다.

### 바꾼 기존 시험

기대값을 바꾼 시험은 없다. 아래는 모두 호출 형태만 바꿨다.

- `immutable_test.go`, `metadata_source_test.go`, `verifier_test.go`, `verifier_exact_test.go`, `fuzz_test.go`: 반환이 `bool`에서 `Comparison`이 되어 `.Match`를 본다.
- `metadata_test.go`, `fuzz_test.go`: `validSolcMetadata` 대신 `parseSolcMetadata`의 두 번째 반환값을 본다.
- `resolvers_contract_verification_test.go`: 가짜 검증기가 등급과 EVM 버전도 돌려주고, 가짜 저장소에 `GetContractVerification`을 더했다.

## 3. 수정 전후 비교

저장소에 남기지 않은 시험을 `go test -overlay`로 기준 커밋과 새 코드에 똑같이 실행했다. 실제 solc 일곱 버전(0.4.26, 0.5.17, 0.6.12, 0.8.18, 0.8.19, 0.8.20, 0.8.30)으로 배포 코드를 만들고, `Verify`에 요청을 보냈다. 컨트랙트는 일반, 불변 변수, Yul 셋이다. 설정은 기본, 최적화, viaIR, `bytecodeHash` none/bzzr1/ipfs, `appendCBOR: false`, 다른 경로, 다른 주석, `experimental`이다. 요청은 Standard JSON과 단일 소스다. 불변 변수 값은 참조 자리의 16진 문자를 `1`로 채워 흉내 냈다. 다른 버전 사이의 조합은 기본, 최적화, none 설정만 만들었다.

| 결과 | 수정 전 | 수정 후 |
|---|---|---|
| 통과 | 1,079 | 1,051 |
| 거절 | 927 | 955 |
| 요청을 컴파일하지 못함 | 200 | 200 |
| 합계 | 2,206 | 2,206 |

- 통과에서 거절로 바뀐 것은 28건이다. 모두 요청한 버전이 배포 버전과 다르고, 이유는 `compiler version differs from the deployed metadata`다. 버전 쌍은 0.8.18↔0.8.19 20건, 0.5.17↔0.6.12 8건이다.
- 거절에서 통과로 바뀐 것은 없다. 같은 버전에서 새로 거절한 것도 없다.
- 수정 후 통과 1,051건의 등급은 `exact` 182건, `partial` 869건이다.

| 컨트랙트 | `exact` | `partial` | 거절 | 컴파일 못함 |
|---|---|---|---|---|
| 일반 | 118 | 294 | 501 | 47 |
| 불변 변수 | 64 | 234 | 362 | 66 |
| Yul | 0 | 341 | 92 | 87 |

- 다른 경로, 다른 주석, `experimental` 요청이 다른 설정의 배포 코드에 `exact`를 받은 경우는 없다.
- 0.4.26은 모르는 설정(viaIR, `bytecodeHash`, `appendCBOR`)을 무시한다. 그래서 요청 설정이 달라 보여도 같은 코드와 메타데이터가 나오고 `exact`가 된다. 컴파일 결과가 같으므로 맞는 등급이다.
- 배포는 `appendCBOR: false`이고 요청은 기본 설정인 경우(0.8.18부터)는 수정 전에도 거절했다. 계획 2절의 "없다" 행 때문에 새로 거절한 정상 요청은 비교에 없었다.
- Yul은 메타데이터가 없어 컴파일러 버전을 확인하지 않는다. 코드가 같으면 다른 버전 요청도 `partial`로 통과한다(16건).

## 4. 실행한 검사

| 검사 | 결과 |
|---|---|
| `gofmt -l` | 출력 없음 |
| `go vet ./...`, `go build ./...` | 통과 |
| `go test -race -count=1` (compiler, verifier, api/etherscan, api/graphql, core/port, storage, systemcontracts) | 통과 |
| `go test -count=1 -run 'Schema\|Snapshot\|Frontend\|Golden\|Verif' ./pkg/app` | 통과 |
| `GOTOOLCHAIN=go1.26.8 make lint` | 0 issues |
| `make check-ast` | 새 위반 0 |
| `python3 -B scripts/check_docs.py` | 오류 0 |

## 5. 계획과 다르게 하거나 정한 것

- Standard JSON 요청에서 메타데이터에 `evmVersion`이 없으면 입력의 `settings.evmVersion`을 저장한다. 폼의 `evmversion`은 Standard JSON에 적용되지 않아, 그 값을 저장하면 실제로 쓴 버전이 아니게 된다.
- 메타데이터 비교를 불변 변수 참조 검사보다 먼저 한다. 버전이 다르면서 참조도 잘못된 출력은 `ErrInvalidImmutableReference`가 아니라 불일치가 된다.
- 배포 코드에 메타데이터가 없어 거절할 때는 이유를 붙이지 않는다. 계획은 버전과 `experimental`에만 이유를 요구한다.
- 문자열 버전과 `experimental: false`는 릴리스 빌드가 만들지 않아 CBOR을 손으로 만들었다. 나머지 꼬리는 실제 solc 출력이다.

## 6. 확인하지 않은 것

- PostgreSQL 저장소 계약. `make test-postgres`는 실행하지 않았다.
- `make test-ci-short`, `pkg/app`의 나머지 시험.
- 실제 노드에 배포한 컨트랙트. 외부 라이브러리를 링크하는 컨트랙트.
- 정식 릴리스가 아닌 실제 solc 빌드, linux와 windows 바이너리.
- 프런트엔드의 `matchGrade` 사용.

## 리뷰 뒤에 고친 것

[review-match-grade](review-match-grade.md)의 낮음 다섯 건을 다음과 같이 처리했다.

- F1: 동작은 두고 계획 5절에 적었다. `experimental` 항목이 다르면 컴파일러에 준 소스 구성이 배포와 다르다.
- F2: 고치지 않았다. 정식 릴리스가 아닌 빌드는 `exact`가 되지 않을 뿐 통과 여부는 같다.
- F3, F4: `docs/CONFIG.md`와 `AllowMetadataVariance`의 주석을 고쳤다.
- F5: `Verify`가 `partial`을 내는 경우와 검증되지 않은 기록의 GraphQL 등급을 테스트에 더했다. 살아남았던 두 변형이 이제 실패한다.
