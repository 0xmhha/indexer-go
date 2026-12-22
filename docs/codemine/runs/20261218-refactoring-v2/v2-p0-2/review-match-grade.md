# 검증 일치 등급 검토

대상은 커밋 `feef3ad0`(기준 `9b0b1223`)이고 계획은 [plan-match-grade.md](plan-match-grade.md)다.

## 1. 결론

병합을 막을 결함은 찾지 못했다. 다를 수 있는 소스나 설정이 `exact`를 받은 경우는 실행한 조합에 없었다. 낮은 심각도의 항목이 다섯 개 있다. F1은 병합 전에 문서에 적는 것이 좋다.

## 2. 발견

### F1. 0.5.17에서 계획 5절에 없는 새 거절이 있다 (낮음)

`internal/verifier/verifier.go:479`

- 조건: 여러 파일로 배포했고, `pragma experimental ABIEncoderV2`가 가져온 파일에만 있다. 검증은 한 파일로 합친 소스로 한다. 대상 컨트랙트의 코드는 두 형태가 같다(빈 컨트랙트, fallback만 있는 컨트랙트).
- 결과: 수정 전에는 통과했고, 지금은 `experimental flag differs from the deployed metadata`로 거절한다.
- 코드가 달라지는 컨트랙트(값을 돌려주는 함수가 있는 경우)는 수정 전에도 거절했다. 0.6.12의 같은 구성은 지금도 통과한다(`partial`).
- 계획 2절의 표대로 동작한 것이다. 다만 계획 5절의 "바뀌는 동작"은 컴파일러 버전만 적는다. 진행 기록의 비교에도 이 구성은 없었다.
- 제안: 동작은 두고 계획 5절에 `experimental` 거절을 더한다.

### F2. 정식 릴리스가 아닌 빌드는 `exact`를 받지 못한다 (낮음)

`internal/verifier/verifier.go:410`, `:603`

- 메타데이터의 문자열 버전이 23자를 넘으면 읽지 못한다. nightly나 develop 빌드의 버전 문자열은 커밋 표기까지 붙어 23자를 넘는다.
- 39자 버전을 넣은 꼬리를 배포 쪽과 컴파일 쪽에 똑같이 주면 `partial`이다.
- 통과와 거절은 수정 전과 같다(코드 전체 비교). 등급만 실제보다 낮다.
- `match_grade_test.go:91`의 문자열 버전은 23자보다 짧아 이 경우를 지나가지 않는다.
- 실제 nightly 바이너리로는 확인하지 않았다. 긴 문자열의 인코딩은 손으로 만든 값이다.

### F3. `docs/CONFIG.md:457`의 설명이 0.5.8 이하에는 맞지 않는다 (낮음, 문서)

"요청한 컴파일러 버전이 배포 메타데이터의 버전과 다르면 코드가 같아도 거절한다"고 적었다. 0.5.8까지의 메타데이터에는 `solc` 항목이 없어 그 범위의 버전끼리는 이 비교로 거절하지 않는다. 코드를 읽어 확인했다.

### F4. 주석이 지금 동작과 다르다 (낮음)

`internal/verifier/verifier.go:103`의 "it always ignores the metadata the compiler appended"는 이제 맞지 않는다. `Verify`는 `solc`와 `experimental` 항목을 비교한다.

### F5. 시험이 잡지 못하는 변이가 둘 있다 (낮음)

| 변이 | 위치 |
|---|---|
| `Verify`가 비교 결과 대신 항상 `exact`를 돌려준다 | `verifier.go:209` |
| `matchGradeValue`가 `IsVerified`를 보지 않는다 | `resolvers_contract_verification.go:305` |

`TestVerifyReportsGradeAndEVMVersion`에 `partial` 사례를 더하고, GraphQL 시험에 `IsVerified`가 거짓인 저장 기록을 더하면 둘 다 잡힌다.

## 3. 확인 결과

### 등급

실제 solc 0.4.26, 0.5.17, 0.6.12, 0.8.18, 0.8.20, 0.8.30으로 배포 코드를 만들고 `Verify`를 호출했다. 노드는 프로세스 안의 가짜 RPC다. 같은 요청을 기준 커밋에도 실행했다.

| 구성 | 결과 |
|---|---|
| 같은 입력(Standard JSON, 단일 소스) | `exact` |
| 가져온 파일의 주석, optimizer `runs`, `viaIR`, `revertStrings`, `useLiteralContent`, `bytecodeHash` 차이 | 거절 또는 `partial` |
| 쓰지 않는 소스 파일 추가 | `exact`(알려진 동작) |
| `bytecodeHash: none`, `appendCBOR: false`, Yul | `partial` |
| `bzzr1`, 불변 변수, 라이브러리, 링크한 컨트랙트를 같은 입력으로 | `exact` |
| 링크 주소가 다르거나 링크하지 않음 | 거절 |
| SolidityAST(0.8.30): AST로 배포하고 같은 AST | `exact` |
| SolidityAST: 소스와 AST를 엇갈림, AST의 문서 주석 수정 | `partial` |

- 기준 커밋과 통과, 거절이 달라진 것은 이 묶음에서 없었다. F1의 구성에서만 달라졌다.
- EVMAssembly 입력은 런타임 코드를 고르는 출력이 비어 검증 대상이 되지 않았다.

### EVM 버전

- 여섯 버전 모두 기본값이 저장됐고(byzantium, istanbul, istanbul, paris, shanghai, prague), 저장한 값으로 단일 소스를 다시 검증하면 통과했다.
- 요청에 버전 이름을 준 경우도 그 컴파일러가 받는 값은 그대로 저장됐고 다시 통과했다.
- Standard JSON은 입력의 설정을 저장한 소스가 담고 있어 같은 결과가 난다. Yul에 버전이 없으면 빈 값이고 컴파일러 기본값으로 재현된다.

### 저장 기록

- 필드가 없는 옛 JSON은 빈 값으로 읽힌다(시험 있음).
- 새 JSON을 이전 빌드가 읽어도 모르는 필드는 버려진다. 두 저장소 모두 `json.Unmarshal`이고 엄격 모드를 쓰지 않는다. 이전 빌드가 그 기록을 다시 쓰면 두 필드는 사라지지만, 검증된 주소는 다시 쓰지 않는다.
- PostgreSQL은 `data bytea`에 JSON을 통째로 저장한다. 코드를 읽어 확인했고 마이그레이션은 필요 없다.
- 시스템 컨트랙트는 이미 검증된 주소를 건너뛴다. 기존 데이터베이스의 기록은 `unknown`, 새 데이터베이스는 `system`이다.

### API

- `contractVerification`, `verifyContract`, `addressOverview.verificationInfo`가 같은 함수를 쓴다.
- REST 주소 개요 문서는 `verificationInfo`를 고르지 않고, Etherscan 응답은 필드를 하나씩 만든다. 두 응답의 형식은 그대로다.
- 스키마 골든은 필드 한 줄씩 늘었다.
- `CompareBytecodeWithImmutables`를 부르는 곳은 `Verify`와 시험뿐이다.

### 변이

23개를 `-overlay`로 실행했다. 21개는 시험이 잡았고 남은 2개가 F5다. 잡힌 것은 `solc` 비교 제거, `experimental` 비교 제거, 해시 없이 `exact`, 해시 비교 없이 `exact`, 항상 `partial`, 읽지 못한 메타데이터를 `exact`, 배포 쪽 메타데이터 없음 허용, 같은 코드 무조건 `exact`, 거절 이유 제거, EVM 버전 관련 4개, `unknown` 변환 제거, `system` 등급 제거, 두 API의 저장 누락 4개, 응답의 등급 누락 2개다.

## 4. 실행한 검사

| 검사 | 결과 |
|---|---|
| `gofmt -l`(바뀐 Go 파일) | 출력 없음 |
| `go vet`(compiler, verifier, api, graphql, core/port, storage, systemcontracts) | 통과 |
| `go test -race -count=1`(같은 범위) | 통과 |
| `go test -count=1 -run 'Schema\|Snapshot\|Frontend\|Golden\|Verif' ./pkg/app` | 통과 |

## 5. 확인하지 않은 것

- PostgreSQL 저장소 시험 실행, lint, 전체 시험.
- 0.7 계열, 정식 릴리스가 아닌 solc 바이너리, linux와 windows 바이너리.
- 실제 노드에 배포한 컨트랙트, Hardhat, Foundry, Remix가 만든 입력 파일 그대로.
