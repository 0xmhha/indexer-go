# 단일 소스 검증 수정 리뷰

대상은 [계획](plan-single-source.md)과 [진행 기록](progress-single-source.md)의 변경이다. 기준 커밋은 `b5ec6654`, 브랜치는 `fix/single-source-verification`이며 변경은 커밋 전 상태로 읽었다.

## 1. 판정

머지를 막는 기능 결함은 찾지 못했다. 공식 solc 5개 버전으로 Etherscan 호환 API를 처음부터 끝까지 돌렸고, 올바른 단일 소스는 통과했다. Hardhat과 Foundry 형태의 Standard JSON도 소스 키와 같은 이름이면 통과했다. 머지 전에 고치면 좋은 것은 낮음 2건이다.

## 2. 발견

| 번호 | 심각도 | 위치 | 내용 |
|---|---|---|---|
| F1 | 낮음 | `internal/compiler/solc.go:334` | 같은 이름이 여러 파일에 있으면 실행 코드가 없어도 파일 이름순 첫 번째를 고른다 |
| F2 | 낮음 | `docs/codemine/runs/20261218-refactoring-v2/README.md:127-128` | 이번에 처리한 후속 항목이 열린 항목으로 남아 있다 |
| F3 | 정보 | `internal/compiler/solc.go:338` | 안쪽 이름 정렬을 없앤 변형을 시험이 확률적으로만 잡는다 |
| F4 | 정보 | `internal/compiler/solc_workdir_test.go:25-28` | 고친 주석 문장이 깨졌다 |
| F5 | 정보 | `internal/compiler/solc.go:355` 부근 | 파일 부분이 틀리면 오류의 후보 목록이 빈다 |
| F6 | 정보 | `docs/CONFIG.md:463` | Standard JSON의 `file.sol:Name`이 소스 키와 정확히 같아야 한다는 설명이 없다 |
| F7 | 정보 | `pkg/api/graphql/schema.go:144` | GraphQL `verifyContract`에는 운영 코드에서 검증기가 연결되지 않는다 |

### F1. 같은 이름의 선택

`a.sol`에 `interface Dup`, `b.sol`에 `contract Dup`을 두고 `b.sol`의 코드를 배포한 뒤 이름을 `Dup`으로 보냈다. 4번 모두 `bytecode mismatch`였다. `b.sol:Dup`처럼 파일을 적으면 피할 수 있다. 변경 전에는 맵 순서에 따라 가끔 성공할 수 있었다. 이름만 온 경우에는 실행 코드가 있는 후보를 먼저 고르면 된다. 후보가 하나도 없을 때만 지금처럼 첫 번째를 고른다.

### F2. 후속 목록

README의 127행(`evmversion` 무시)은 처리됐다. 128행 가운데 정렬 비용과 `docs/CONFIG.md` 기록도 처리됐다. 메타데이터 블롭 항목만 남는다.

### F3. 살아남은 변형

`slices.Sorted`를 `slices.Collect`로 바꾼 변형은 첫 실행에서 살아남았다. `-count=60`으로 반복하면 `specify one of Token, MyToken`으로 실패한다. 반복 5회로는 맵 순서가 바뀌지 않는 경우가 많다. 실행 코드가 있는 컨트랙트를 더 늘린 사례를 하나 넣으면 안정적으로 잡을 수 있다.

### F4부터 F7

- F4: `holds nothing but the submitted input gives it`은 문장이 되지 않는다.
- F5: `Token.sol:Token`을 보내면 `contracts with runtime code: `에서 끝난다. 파일이 틀렸을 때는 전체 후보를 적는 편이 낫다.
- F6: `./contracts/Token.sol:Token`과 `Token.sol:Token`은 실패한다. 변경 전에는 다른 컨트랙트로 넘어갔으므로, 컨트랙트가 하나인 입력은 성공했을 것이다(코드로 확인). 계획 3장의 의도된 변화다.
- F7: `SetVerifier`를 부르는 운영 코드가 없다. 따라서 이번 변경의 GraphQL 쪽 동작 변화는 지금 실행에는 나타나지 않는다. 계획 3장은 나타나는 것처럼 읽힌다.

### 그 밖에 확인한 동작

- 라이브러리 자체는 단일 소스로도 Standard JSON으로도 `bytecode mismatch`다. 배포 코드에 자기 주소가 들어가기 때문이며 변경 전과 같다.
- `internal` 라이브러리나 링크한 외부 라이브러리가 있으면 이름 없는 요청은 `specify one of`로 실패한다. 계획대로다.
- 불변 변수가 있는 Standard JSON이 `outputSelection`에 `evm.deployedBytecode.object`만 적으면 `bytecode mismatch`다. 변경 전과 같다. Foundry와 Hardhat 형태에서는 통과했다.
- `runs`만 달라 실행 코드가 메타데이터 앞까지 같은 배포는 `runs=200`으로 보내도 통과하고, 기록에는 보낸 값이 남는다.

## 3. 실행한 검사

| 검사 | 결과 |
|---|---|
| `gofmt -l internal pkg cmd x` | 출력 없음 |
| `go vet` (`internal/compiler`, `internal/verifier`, `internal/api/etherscan`, `pkg/api/graphql`) | 통과 |
| `go test -race -count=1` (같은 4개 패키지) | 통과 |
| `python3 -B scripts/check_docs.py` (이 문서를 쓰기 전) | 오류 0 |

### 전 구간 시험

저장소 밖의 임시 시험을 `go test -overlay`로 넣었다. 가짜 노드의 `eth_getCode`는 solc 생성 코드를 go-ethereum EVM에서 실제로 배포해 얻은 실행 코드를 돌려줬다. 버전은 0.4.26, 0.5.17, 0.6.12, 0.8.20, 0.8.30이다. `verifysourcecode`를 보내고 `checkverifystatus`를 조회했다.

| 구분 | 새 코드의 결과 |
|---|---|
| 올바른 소스, 최적화 끔과 켬, `runs` 1, 200, 1000000 | 통과 |
| 최적화를 끈 요청의 `runs` 999999, -1 | 통과 |
| 불변 변수(0이 아닌 값), SPDX 경고 | 통과 |
| `evmversion` `default`, `Paris`, `london` (0.8.20, 0.8.30) | 통과 |
| 바꾼 상수, 틀린 이름, 다른 컨트랙트, 틀린 최적화 설정 | 거절 |
| 코드가 달라지는 틀린 EVM 버전, 알 수 없는 EVM 버전 | 거절 |
| 라이브러리와 컨트랙트에 이름 없음 | 거절 |
| Hardhat, Foundry 형태(경로 이름, 여러 파일, remappings, 링크한 라이브러리, `viaIR` 끔과 켬) | 통과 |
| 링크하지 않은 라이브러리, `evm.deployedBytecode`를 고르지 않은 입력 | 거절 |

같은 요청 259건을 기준 커밋의 `solc.go`, `compiler.go`, `handler.go`로도 보냈다. 통과는 변경 전 26건, 변경 후 96건이다.

- 거절에서 통과로 바뀐 것은 올바른 단일 소스다. 기본 경우, `file.sol:Name`, `runs`, 불변 변수, 인터페이스와 함께 둔 컨트랙트의 빈 이름, `evmversion` 지정이 여기에 든다.
- 통과에서 거절로 바뀐 것은 1건이다. 링크한 라이브러리가 있는 Standard JSON을 이름 없이 보낸 경우이며, 변경 전의 통과는 맵 순서에 따른 우연이다.

GraphQL은 `resolveVerifyContract`를 실제 검증기와 solc 0.8.30으로 불렀다. 올바른 소스와 `file.sol:Name`은 통과했고, 틀린 최적화 설정, 바꾼 상수, 링크하지 않은 라이브러리는 거절했다.

### 작업 지우기

`n`이 1인 경로와 정렬 경로는 같은 조건(`Status != Pending`, `FinishedAt`이 이른 순)을 쓴다. 지울 것이 없으면 둘 다 `false`다. 끝난 시각이 같으면 둘 다 맵 순서에 따르며 변경 전과 같다. 호출자는 `admitJob` 하나이고 `jobsMu` 쓰기 잠금을 쥔 채 부른다.

### 변형 시험

변형 31개 가운데 30개를 시험이 잡았고 F3의 1개가 살아남았다. 지시에 있던 변형(최적화 끔에도 `runs` 전송, 최적화 항상 켬, 부분 문자열 일치, 없는 이름에 첫 컨트랙트, 표준 오류 합치기, `evmVersion` 미전달, `CompilerVersion` 미설정, 최신 작업이나 진행 중 작업 지우기)은 모두 잡혔다.

지운 `parseCompilationOutput` 시험 5개의 단언은 모두 대체 시험에 있다.

## 4. 확인하지 않은 것

- lint와 전체 테스트(호출자가 따로 돌린다)
- `make test-postgres`, Windows와 Linux 실행
- 실제 노드와 실제 배포 도구(Hardhat, Foundry)가 만든 요청. Standard JSON은 그 형태를 손으로 만들었다
- 0.4.11보다 오래된 solc

## 검토 뒤 고친 것

- F1: 실행 코드가 없는 컨트랙트는 고르지 않는다. 같은 이름이 여러 파일에 있으면 실행 코드가 있는 것 중 첫 번째를 고르고, 이름을 지정한 컨트랙트에 실행 코드가 없으면 오류를 낸다.
- F2: 처리한 후속 항목을 작업 보드에 표시했다.
- F3: 이름 8개로 목록 순서를 확인하는 시험을 더했다.
- F4: 주석 문장을 고쳤다.
- F5: 파일 부분이 틀려도 오류에 전체 후보를 적는다.
- F6: `docs/CONFIG.md`에 파일 부분이 `sources`의 키와 같아야 한다고 적었다.
- F7: 계획 3장에 GraphQL에는 아직 검증기가 연결되지 않았다고 적었다.
