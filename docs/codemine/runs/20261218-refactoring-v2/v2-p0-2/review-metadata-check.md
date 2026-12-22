# 메타데이터와 불변 변수 위치 검사 리뷰

대상은 `fix/verifier-metadata-check`의 커밋 전 변경이다(기준 `ec471e48`). 계획은 [plan-metadata-check](plan-metadata-check.md)다.

## 판정

머지할 수 있다. 실제 solc로 배포하고 `Verify`로 검증한 결과가 기준 코드와 새 코드에서 모두 같았다. 고쳐야 할 결함은 찾지 못했다. 아래 지적은 시험 보강과 주석 정확도에 관한 것이며 머지를 막지 않는다.

## 지적

| 번호 | 심각도 | 위치 | 내용 |
|---|---|---|---|
| R1 | 낮음(시험) | `internal/verifier/metadata_test.go:47` | 해시와 `solc` 값이 바이트 문자열인지 확인하는 조건을 지워도 시험이 통과한다. 텍스트 값 사례의 길이가 4라서 길이 조건에서 먼저 걸린다. 34자, 32자, 3자 텍스트 사례가 필요하다. `solc`는 텍스트를 받으므로 `ipfs`와 `bzzr`에 해당한다 |
| R2 | 낮음(시험) | `internal/verifier/metadata_test.go:61` | 짧은 문자열 상한 `cborShortLenMax`를 31로 바꿔도 통과한다. 23자 허용 사례만 있고 24자 거절 사례가 없다 |
| R3 | 낮음(시험) | `internal/verifier/fuzz_test.go:10-66` | fuzz 세 개의 단언이 약하다. 항목 수 상한, 결과가 접두사인지, 길이 보존만 본다. 모두 구현 구조상 거의 항상 참이라 사실상 panic 검사다. 가린 결과가 지정한 범위 밖에서 원본과 같은지를 단언에 더할 수 있다 |
| R4 | 사소(주석) | `internal/verifier/verifier.go:241-244` | 오류 조건이 "컴파일된 코드 안에 없을 때"로 적혀 있다. 실제로는 메타데이터를 뗀 코드 밖, 길이 0 이하도 오류다. 두 코드가 같거나, 길이가 홀수이거나, 뗀 뒤 길이가 다르면 위치를 검사하지 않는다 |

`docs/CONFIG.md`의 검증 경로 문장은 코드와 맞는다. 새 오류는 문서에 없지만 정상 solc 출력에서는 나오지 않는다.

## 확인한 것

### 실제 solc 대조

solc 0.4.26, 0.5.17, 0.6.12, 0.8.20, 0.8.30으로 컴파일하고 go-ethereum EVM에 배포한 뒤, loopback 가짜 노드를 두고 `Verify`를 호출했다. 임시 시험은 overlay로 넣었다.

- 설정: 최적화 끔, runs 1과 200, `viaIR`, `bytecodeHash` bzzr1과 none, `appendCBOR: false`. 버전이 지원하는 것만 적용했다.
- 소스: 일반, 긴 상수, `ABIEncoderV2`, 다른 컨트랙트를 생성하는 것, 라이브러리, 불변 변수(여러 개, 작은 타입, 0, 상속, 미사용).
- 요청: 단일 소스와 Standard JSON. 같은 소스, 주석이 다른 소스, 경로가 다른 소스, 설정이 다른 요청, 로직을 바꾼 소스.
- 결과 2536행 가운데 기준과 새 코드의 차이는 0건이다. `ErrInvalidImmutableReference`는 한 번도 나오지 않았다.
- 0.8.20의 작은 타입 사례는 `viaIR`와 최적화 끔 조합에서 solc가 stack too deep으로 컴파일하지 못해 2건이 빠졌다.

다음 두 가지는 검증에 실패하지만 기준 코드에도 있는 동작이다. 이번 변경의 회귀가 아니다.

- 기본 코드 생성기로 만든 단독 배포 라이브러리는 같은 소스로도 불일치다. 배포 코드에 자기 주소가 들어간다.
- 다른 컨트랙트의 생성 코드를 담는 컨트랙트는 주석이나 경로만 달라도 불일치다. 안쪽 메타데이터는 떼지 않는다.

### 그 밖의 검사

| 검사 | 결과 |
|---|---|
| `gofmt -l internal pkg cmd` | 출력 없음 |
| `go vet` (`internal/verifier`, `internal/api/etherscan`, `pkg/api/graphql`) | 통과 |
| `go test -race -count=1` (같은 세 패키지) | 통과 |
| fuzz 세 개, 각 30초 | 150만~180만 회, 실패 없음 |
| 새 메타데이터 판정이 기준보다 넓지 않은지 보는 임시 fuzz 30초 | 약 166만 회, 실패 없음 |

`CompareBytecodeWithImmutables`의 호출자는 `Verify` 하나다. `CompareBytecode`는 저장소 안에 시험 말고 호출자가 없다. 새 오류는 Etherscan 호환 API에서 `Verification failed: mask immutable values: invalid immutable reference: ...`로, GraphQL에서 `verification failed: ...`로 보인다. 둘 다 코드 읽기로 확인했고 HTTP로 재현하지는 않았다.

### 변이 시험

`verifier.go` 사본 30개를 overlay로 넣어 `internal/verifier` 시험을 돌렸다. 22개가 잡히고 8개가 살아남았다.

| 살아남은 변이 | 평가 |
|---|---|
| 바이트 값의 형식 검사 제거 | 시험 공백(R1) |
| 짧은 문자열 상한 23을 31로 | 시험 공백(R2) |
| 항목 상한 4, 5 | 동작이 같다. 중복 키와 해시 키 규칙 때문에 3개를 넘을 수 없다 |
| 홀수 길이 검사를 한쪽만 | 동작이 같다. 뒤의 길이 검사가 걸러 낸다 |
| 빈 맵을 위치 경로로 | 동작이 같다 |
| AST ID 정렬 제거 | 오류 문구의 순서만 달라진다. 시험이 없다 |

## 확인하지 않은 것

- lint, 전체 시험, PostgreSQL 시험은 지시에 따라 돌리지 않았다.
- 외부 라이브러리를 링크한 컨트랙트, Yul 입력, constructor 인자를 받는 배포는 대조하지 않았다.
- 진행 기록의 RED 출력, `make lint`, `make check-ast`, 문서 검사 결과는 다시 실행하지 않았다.
