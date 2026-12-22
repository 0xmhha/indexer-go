# P6-2 독립 검토: JSON-RPC 메서드 레지스트리

대상은 `refactor/jsonrpc-registry`의 `git diff origin/main`(커밋 1개, 기준 `ea8c2a28`)이다.
작성자의 `progress-2.md`는 주장으로만 보고 다시 확인했다.

## 판정

병합할 수 있다. 내장 60개의 핸들러, 스코프, 오류 문구, snapshot 여부는 옛 코드와 같다.
옛 응답과 새 응답의 차이는 의도한 것뿐이다. 다만 P6-3에서 문서를 생성하기 전에
`decodeLog`의 파라미터 설명(지적 1)은 고쳐야 한다.

## 지적

1. **중.** `decodeLog`의 `address`와 `topics`가 선택으로 적혀 있지만, 빠지면 거절한다
   (`pkg/api/jsonrpc/methods_abi.go`의 `abiSpecs`).
   - `address`가 없으면 `-32603`(0 주소의 ABI 없음)이다. `setContractABI`는 0 주소를
     받지 않으므로 이 RPC로는 성공할 방법이 없다.
   - `topics`가 없으면 `-32603`(`log has no topics`)이다.
   - `data`는 이벤트에 indexed가 아닌 인자가 있으면 필요하다. 조건부라 설명에 적는 것이 맞다.
   - `spec_test.go`는 `[{}]`의 `-32603`을 통과로 보기 때문에 잡지 못한다.
2. **하.** `getContractABI`의 `address`도 선택으로 적혀 있지만, 빠지면 0 주소를 찾아
   `-32603`이 된다. `deleteContractABI`는 빠져도 성공으로 답한다. 작성자가 기록한 대로
   "핸들러가 거절하지 않는다"는 뜻으로는 맞지만, 공개 문서에 선택으로 실리면 오해를 부른다.
3. **하.** 시험이 표의 일부를 고정하지 않는다. 아래 "살아남은 변형"이 모두 통과한다.
   현재 표의 값은 옛 코드에서 기계적으로 뽑은 값과 같음을 확인했다.
4. **정보.** 설명 구조가 담지 못해 문서 생성 때 빠지는 것이 있다.
   - by-name 메서드 대부분은 인자가 모두 선택이어도 `params` 객체가 필요하다
     (`getRecentSetCodeTransactions`는 `params`가 없으면 `-32602`).
   - 배열의 원소 형식이 없다. 알림 `filter.topics`는 문자열 배열의 배열인데 `array`로만 적힌다.
   - `notification_createSetting`의 `destination` 안 값은 `type`에 따라 필수다.
5. **정보.** `RegisterSpec`은 `Access`, `ParamStructure`의 값을 검사하지 않는다. 오타가 난
   `Access`는 조회로 처리되어 snapshot 안에서 실행된다(`pkg/api/jsonrpc/spec.go`의 `usesSnapshot`).

## 살아남은 변형

`-overlay` 사본으로 23개를 넣었다. 17개는 `pkg/api/jsonrpc` 시험이 잡았다. 남은 6개는
`pkg/api`, `x/stablenet/...`, `pkg/app`의 RPC 관련 시험까지 통과했다.

| 변형 | 빠진 시험 |
| --- | --- |
| 주소 색인 메서드 전체를 `AccessMutate`로 | 조회 메서드별 snapshot 여부 |
| SetCode 메서드 전체에 `NoSnapshot` | 위와 같음 |
| `getERC721TransfersByToken`에 ERC-20 핸들러 | 이름과 핸들러의 대응 |
| `getExecutionCode`를 account로 | 위와 같음 |
| `notification_retry`에 cancel 핸들러 | 위와 같음 |
| `public_read` 스코프도 키를 요구 | `public_read`를 단 `RegisterSpec` |

이름, 핸들러, 스코프, snapshot을 한 표로 고정하는 시험 하나면 앞의 5개가 잡힌다.

## 확인한 것과 결과

| 확인 | 결과 |
| --- | --- |
| 옛 switch를 파싱해 새 표와 대조 | 60개 일치. 핸들러, 스코프, 오류 주어, snapshot 차이 없음. execution 3종은 클로저라 코드와 응답 비교로 확인 |
| 옛, 새 HTTP 응답 비교(색인한 StableNet 시험 체인, `x/stablenet` 확장 포함) | 쪽마다 요청 186,390건. 서버 3종(알림 없음, 알림 stub, rewind 중), 키 6종, batch, id 없는 요청 |
| 비교의 차이 | rewind 중 모르는 이름의 `-32050`이 `-32601`로 바뀐 것. 그 밖의 18건은 기존의 map 순회 순서와 시험 stub의 포인터 출력 |
| 이름 변형(대소문자, 공백, NUL, 키릴 문자) | 옛, 새 모두 내장 메서드에 닿지 않음 |
| 검사 순서 | offset, 조회, 스코프, snapshot. 키 없는 호출자가 알 수 있는 메서드 존재 정보는 rewind 중의 차이 말고는 전과 같음 |
| 확장 등록 시점 | `x/stablenet`의 두 패키지는 `init`에서 등록. 저장소의 다른 등록 없음. 이름 충돌 없음 |
| 동시성 | 동시 호출, 동시 `NewHandler`, 동시 등록을 `-race`로 실행. 통과 |
| `dispatch_test.go`를 옛 코드에 실행 | 통과 |
| `gofmt -l pkg x internal`, `go vet ./pkg/api/... ./x/stablenet/...` | 통과 |
| `go test -race -count=1 ./pkg/api/... ./x/stablenet/...` | 통과 |
| `make test-examples` | 통과 |
| `python3 -B scripts/check_docs.py` | 오류 0 |

## 확인하지 않은 것

- lint, 전체 시험, PostgreSQL.
- 실제 알림 서비스를 붙인 옛, 새 비교. 비교에는 stub을 썼고, 실제 서비스는 새 코드의
  파라미터 확인에만 썼다.
- execution 수집 저장소에서의 `getExecution*` 성공 응답.
- `jsonrpc.NewServer`의 중복 이름 panic이 각 바이너리 기동 중 어느 시점에 나는지의 실행 확인.
