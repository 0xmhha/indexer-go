# 단일 소스 검증 수정 (V2-P0-2 후속)

작업 보드는 [README](../README.md)다. V2-P0-2의 [plan](plan.md)이 범위 밖으로 둔 단일 소스 컴파일 경로를 고친다.

## 1. 문제

단일 소스(Standard JSON이 아닌 Solidity 원문)로 보낸 검증은 올바른 소스여도 성공하지 못한다.

| 번호 | 결함 | 위치 |
|---|---|---|
| 1 | solc의 `bin`(생성 코드)을 `eth_getCode`의 실행 코드와 비교한다. 둘은 같을 수 없다 | `parseCompilationOutput` |
| 2 | 표준 오류를 표준 출력과 합쳐 읽는다. 경고가 하나라도 있으면 JSON을 읽지 못한다 | `executeSolcCommand` |
| 3 | `--optimize`를 항상 넣는다. 최적화를 끄고 배포한 컨트랙트는 코드가 달라진다 | `buildSolcArgs` |
| 4 | 불변 변수 위치를 읽지 않는다. `immutable`이 있으면 불일치가 된다 | `parseCompilationOutput` |
| 5 | 이름을 부분 문자열로 찾는다. `Token`을 찾다가 `MyToken`을 고를 수 있고, 맵 순서라 결과가 실행마다 다르다 | `parseCompilationOutput` |

Standard JSON 경로에도 결함이 두 가지 있다.

| 번호 | 결함 | 위치 |
|---|---|---|
| 6 | 요청한 이름이 없으면 아무 컨트랙트나 돌려준다. 이름이 비면 맵 순서로 고른다 | `parseStandardJsonOutput` |
| 7 | `CompilerVersion`을 채우지 않는다 | `compileWithStandardJson` |

Etherscan 호환 API는 폼의 `evmversion`을 읽지 않는다(결함 8). 요청자가 EVM 버전을 지정해도 solc 기본값으로 컴파일한다.

## 2. 설계

### 2.1 단일 소스를 Standard JSON으로 감싼다

`Compile`은 단일 소스를 아래 입력으로 바꿔 `compileWithStandardJson`에 넘긴다. 컴파일 경로가 하나가 되어 결함 1부터 5까지 함께 없어진다.

```json
{
  "language": "Solidity",
  "sources": {"contract.sol": {"content": "<원문>"}},
  "settings": {
    "optimizer": {"enabled": true, "runs": 200},
    "evmVersion": "paris",
    "outputSelection": {"*": {"*": ["abi", "metadata", "evm.deployedBytecode"]}}
  }
}
```

- `evmVersion` 키는 값이 있을 때만 넣는다.
- `runs`는 최적화를 켰을 때만 넣는다. 껐을 때는 `{"enabled": false}`만 보낸다. 지금은 최적화를 끈 요청의 `runs`를 쓰지 않으므로, 음수가 와도 실패하지 않게 유지한다. 최적화를 켰는데 `runs`가 음수면 solc를 실행하기 전에 거절한다. solc도 음수를 거절한다(5개 버전에서 확인).
- 출력은 `evm.deployedBytecode` 전체를 요청한다. 0.6.12부터 `immutableReferences`가 함께 나온다. 0.4.26과 0.5.17도 오류 없이 실행 코드를 돌려준다.
- `buildSolcArgs`, `executeSolcCommand`, `parseCompilationOutput`, `prepareSourceFile`은 쓰는 곳이 없어지므로 지운다. 이들을 직접 부르는 테스트는 `Compile`이나 `parseStandardJsonOutput`의 테스트로 옮긴다.
- 입력은 구조체를 `json.Marshal`해 만든다. 문자열을 이어 붙이지 않는다.

### 2.2 컨트랙트 고르기

함수 하나가 두 입력 형식의 이름을 처리한다.

| 요청한 이름 | 단일 소스 | Standard JSON |
|---|---|---|
| `Name` | 이름이 정확히 같은 것 | 이름이 정확히 같은 것. 여러 파일에 있으면 실행 코드가 있는 것 중 파일 이름순으로 첫 번째 |
| `file.sol:Name` | 파일 부분은 무시한다. 서버가 붙인 파일 이름을 요청자는 모른다 | 파일과 이름이 모두 같은 것 |
| 빈 값 | 실행 코드가 있는 컨트랙트가 하나면 그것. 둘 이상이면 이름을 지정하라는 오류 | 왼쪽과 같다 |
| 없는 이름, 실행 코드가 없는 컨트랙트 | 오류 | 오류 (바뀌는 동작) |

이름순으로 첫 번째를 고르는 안은 버렸다. 한 파일로 합친 소스에는 `Context`, `IERC20` 같은 추상 컨트랙트와 인터페이스가 함께 있고, 이들은 실행 코드가 비어 있으면서 이름순으로 앞에 온다. 오류 문구에는 고를 수 있는 이름을 정렬해 적는다.

### 2.3 EVM 버전

- `NormalizeEVMVersion`은 앞뒤 공백을 없애고, 대소문자를 구분하지 않고 찾아 solc가 받는 표기로 바꾼다. solc는 `tangerineWhistle`은 받고 `tangerinewhistle`은 거절한다. `default`는 빈 값이 된다. 모르는 값은 그대로 두어 기존 검사가 거절하게 한다.
- `handler.go`가 폼의 `evmversion`을 이 함수로 바꿔 `VerificationRequest.EVMVersion`에 넣는다.
- Standard JSON 입력은 자기 `settings.evmVersion`을 가진다. 폼 값은 쓰지 않고 검사하지도 않는다. `validateCompilationOptions`는 단일 소스일 때만 EVM 버전을 검사한다.
- EVM 버전을 검증 기록에 저장하지는 않는다. 기록은 JSON이라 필드를 더해도 기존 기록을 읽을 수 있지만, 저장 포트와 API가 함께 바뀌므로 후속으로 둔다.

### 2.4 끝난 작업 지우기

`evictFinishedLocked`는 거의 항상 `n`이 1이다. 이때 정렬하지 않고 한 번 훑어 가장 먼저 끝난 작업을 지운다. `n`이 2 이상이면 지금처럼 정렬한다.

### 2.5 문서

`docs/CONFIG.md`에 아래를 적는다.

- 이미 검증된 주소는 `already verified`로 거절한다.
- 같은 주소의 작업이 진행 중이면 409다.
- 끝난 작업을 보관하는 개수에 상한이 있고, 넘으면 먼저 끝난 것부터 지운다.
- 이름을 지정했는데 없으면 실패한다.

## 3. 바뀌는 동작

- 단일 소스 검증이 성공할 수 있게 된다.
- 최적화를 켜지 않은 단일 소스는 최적화 없이 컴파일한다.
- 이름이 틀린 요청은 실패한다. 지금은 Standard JSON에서 다른 컨트랙트로 비교하며, 우연히 맞으면 성공한다.
- 이름 없이 보낸 요청은 실행 코드가 있는 컨트랙트가 둘 이상이면 실패한다. 지금은 실행할 때마다 다른 것을 고를 수 있다.
- 단일 소스 컴파일 오류의 문구는 solc 출력 전체가 아니라 첫 오류의 `message`다.

이미 저장한 검증 기록은 바뀌지 않는다. GraphQL `verifyContract`도 같은 `Compile`을 쓰므로 2.1과 2.2가 적용된다. EVM 버전 인자는 없으므로 2.3은 적용되지 않는다. 다만 운영 코드가 GraphQL에 검증기를 연결하지 않아서, 연결하기 전에는 실행에 나타나지 않는다.

## 4. 시험

구현 전에 실패하는 시험을 먼저 쓴다. solc 대역은 셸 스크립트이고, 네트워크를 쓰지 않는다.

1. 대역이 받은 표준 입력을 저장한다. 최적화 켬과 끔, `runs`, `evmVersion` 있음과 없음, 따옴표와 줄바꿈이 든 원문을 확인한다.
2. 대역이 표준 오류에 경고를 쓰고 표준 출력에 결과를 쓰면 성공한다.
3. 2.2의 표를 두 입력 형식 모두 표 기반 시험으로 확인한다. 빈 이름은 실행 코드가 빈 인터페이스와 컨트랙트 하나, 컨트랙트 둘의 경우를 본다.
4. 단일 소스에 불변 변수 위치가 있으면 `CompilationResult`에 담긴다.
5. 폼의 `evmversion`이 컴파일러까지 전달된다. `default`, 대소문자, 모르는 값, Standard JSON과 함께 온 값을 확인한다.
6. 최적화를 끄고 `runs`가 0이나 음수면 성공하고 입력에 `runs`가 없다. 최적화를 켜고 음수면 solc를 실행하지 않고 거절한다.
7. 두 입력 형식 모두 `CompilerVersion`이 채워진다.
8. solc가 0이 아닌 코드로 끝날 때와, 0으로 끝나면서 `errors`에 오류를 적을 때 모두 `ErrCompilationFailed`다. 두 경우 모두 임시 디렉터리가 남지 않는다.
9. `evictFinishedLocked`가 `n`이 1일 때와 2 이상일 때 같은 순서로 지운다. 진행 중인 작업은 지우지 않는다.

공식 solc 0.4.26, 0.5.17, 0.6.12, 0.8.20, 0.8.30으로는 수동 확인한다. 최적화 켬과 끔, 불변 변수, 경고가 나는 소스를 컴파일해 실행 코드와 비교한다. 바이너리는 저장소에 넣지 않는다.

## 5. 범위 밖

- solc 내려받기 제한과 `ListVersions` 수정은 다음 작업이다.
- 메타데이터 검사 강화는 그다음 작업이다.
- GraphQL `verifyContract`가 `v0.8.20`처럼 `v`가 붙은 버전을 정리하지 않는 점과, 저장하는 이름에서 `file.sol:`을 떼지 않는 점은 후속으로 둔다.
- 0.4.11보다 오래된 solc에는 `--standard-json`이 없다. 단일 소스 검증은 원래 성공하지 못했으므로 나빠지는 것은 없다. 실제 바이너리로는 확인하지 않았다.
- 라이브러리 링크가 필요한 컨트랙트의 단일 소스 검증은 다루지 않는다. 링크하지 않은 자리표시자가 남아 불일치가 된다. Standard JSON의 `settings.libraries`를 쓴다.
