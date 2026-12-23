# P6-12 `ContractVerifier` 연결 진행 기록

브랜치 `refactor/verification-service`.

## 1. 설계

- `internal/verification.Service`는 체인 저장소 하나의 검증을 맡는다. 주소당 대기 1건, 대기 256건, 동시 컴파일 2건, 검증된 컨트랙트 거절(컴파일 전과 후), 컨트랙트 이름 정리, 저장, 종료를 가진다. etherscan 처리기에 있던 코드를 옮겼다.
- etherscan 처리기는 잡 id, 상태, 만료, 보관 상한, 응답 문구와 HTTP 코드만 가진다.
- 서버 하나가 서비스 하나를 만들어 GraphQL과 etherscan에 함께 준다. 작업 보드의 "V2-P6 연결 조건"(같은 대기 집합)은 이것으로 지킨다.
- `verifyContract`는 결과를 기다린다. 시간 한도는 `30초 + verifier.max_compilation_time`이고 한 요청의 여러 필드가 함께 쓴다. 검증을 실제로 시작하는 요청만 `http.ResponseController`로 write 마감을 한도 뒤 10초로 옮긴다. 로그 미들웨어의 writer에 `Unwrap`을 더했다. 응답 writer를 감싸는 다른 HTTP 미들웨어는 없다. 압축 미들웨어는 쓰지 않는다. WebSocket용 `corkWriter`는 연결을 hijack하므로 해당이 없다.
- `Server.Stop`은 HTTP 종료를 기다리기 전에 검증을 취소한다. 나머지 순서는 같다.

## 2. 계획과 다른 점

- 계획 §6.9와 checklist는 `HandlerOptions`에 검증기를 넣고 `SetVerifier`를 부르라고 했다. 검증기 대신 서비스를 넣었고 `SetVerifier`는 지웠다. 검증기를 직접 쓰면 상한을 함께 셀 수 없다.
- `make check-ast`가 새 패키지를 미분류로 세었다. `scripts/check_ast_boundaries.py`의 `derived`에 `internal/verification`을 더했다.
- `VERIFICATION_TIMEOUT` 코드를 더했다.

## 3. 클라이언트가 보는 변화

- 검증기가 있는 단일 체인에서 `verifyContract`가 동작한다.
- GraphQL 경로도 etherscan처럼 컴파일러 버전의 앞 `v`를 떼고 `file.sol:Name`은 `Name`만 저장한다.
- etherscan 응답은 바뀌지 않았다.
- 스키마는 바뀌지 않았다.

## 4. solc 내려받기

내려받기는 요청의 context를 받는다. GraphQL 경로에서 내려받기가 한도를 넘으면 `VERIFICATION_TIMEOUT`으로 끝나고 설치 파일은 남지 않는다. 다시 불러도 처음부터 받는다. etherscan 경로에는 전체 한도가 없다. `docs/API.md`에 적었다.

## 5. RED

서버에 검증기를 주고 `verifyContract`를 불렀다.

```text
--- FAIL: TestVerifyContractMutationUsesTheServerVerifier
    "{\"data\":null,\"errors\":[{\"message\":\"contract verifier is not configured\",...}]}" should not contain "errors"
```

## 6. 확인

| 확인 | 결과 |
| --- | --- |
| `gofmt -l`, `go build ./...`, `go vet ./...` | 통과 |
| `go test -race -count=1` (`internal/verification`, `internal/api/etherscan`, `internal/api/middleware`, `pkg/api`, `pkg/api/graphql`) | 통과 |
| `go test ./pkg/app -run 'Role\|Snapshot\|Frontend\|Verif\|Golden\|MultiChain\|Shutdown'` | 통과, snapshot과 golden은 `-update` 없이 그대로다 |
| `make lint` (go1.26.8) | 0 issues |
| `make check-ast` | 위 §2의 분류를 더한 뒤 신규 위반 0 |
| `check_docs.py`, `git diff --check` | 통과 |
| `internal/verification`, `internal/api/etherscan` `-race -count=200` (`GOMAXPROCS=1`, 기본) | 통과 |
| `pkg/api` 검증 시험 `-race -count=200` (`GOMAXPROCS=1`, 기본) | 아래 참고 |

`pkg/api`의 첫 `GOMAXPROCS=1` 실행에서 `TestVerificationMutationCancelFreesTheSlot`이 한 번 실패했다. 10초 안에 mutation이 컴파일에 들어가지 않았다. 원인은 확인하지 못했다. 그때 시험은 응답을 남기지 않았다. 컴파일 전에 응답이 오면 본문과 오류를 출력하도록 시험을 고쳤다. 고친 뒤 이 시험을 `-cpu 1 -count=1000`으로, 검증 시험 전체를 `GOMAXPROCS=1 -count=200`으로 다시 돌려 모두 통과했다. 기본 `GOMAXPROCS`에서는 검증 시험 전체의 첫 실행이 통과했고, 고친 시험만 `-count=200`으로 다시 돌렸다.

시험이 실제로 잡는지도 확인했다. `Unwrap`을 지우면 write timeout 시험이 실패한다. `Server.Stop`의 취소를 지우면 종료 시험이 실패한다.

## 7. 확인하지 않은 것

- 실제 solc와 노드를 쓴 `verifyContract`는 돌리지 않았다. solc는 내려받지 않았다.
- PostgreSQL 저장소로는 검증 경로를 돌리지 않았다.
- `pkg/app` 전체, `make test-ci-short`, examples는 돌리지 않았다.

## 8. 리뷰 뒤 수정

- 노드와 저장소의 실패는 고정 문구를 답한다. 분류는 `internal/verification/public.go`의 `PublicCause` 한 곳에서 한다. 허용 목록에 있는 요청 관련 실패만 내용을 돌려준다. 그 밖은 `internal error`다. 로그는 `LogError`를 거쳐 URL을 scheme과 host만 남긴다. 분류를 위해 `verifier.NodeError`, `compiler.SourceError`, `compiler.ErrEmptySource`, `ErrEmptyVersion`, `ErrNotInstalled`를 더했다.
- 시간 초과 문구는 "this verification was not stored"로 바꿨다. 저장이 실패한 경우는 시간 초과로 바꾸지 않는다.
- GraphQL `optimizationRuns: 0`은 `verifysourcecode`처럼 0으로 저장한다. 생략하면 200이다.
- `Server.stopBackground`의 `verification.Close`는 지웠다. etherscan 핸들러의 `Close`가 같은 서비스를 닫는다. 그 핸들러가 없는 declared 모드에는 `verifyContract`가 없다.
- `pkg/app`은 시간 한도를 `setVerification`으로 넘기고, 시험이 값을 확인한다.
- 시간 한도 공유 시험은 첫 필드가 성공한 뒤 둘째가 남은 시간만 받게 바꿨다.
- 취소 시험은 조기 응답이면 본문을, 둘 다 없으면 goroutine 목록을 출력한다.
- `docs/API.md`에 `api.enable_key_auth`와 실패 문구 규칙을 적었다.

RED (`TestVerificationFailuresOfNodeAndStoreAnswerFixedMessages`):

```
does not contain "verification failed: the node could not be read, retry later"
does not contain "verification failed: internal error"
does not contain "failed to check contract verification"
```

리뷰의 변경을 하나씩 넣어 시험이 실패하는 것을 확인했다. 필드별 시간 한도, `pkg/app`의 한도, response 분리, 끊긴 클라이언트 조건, 저장 직전 `ctx` 확인, `Slot.Start`의 사전 확인, 완료 전 슬롯 해제다.

수정한 뒤 `main` 위로 옮겨 다시 확인했다.

| 확인 | 결과 |
| --- | --- |
| build, vet, lint, check-ast, docs, diff check | 통과 |
| `internal/verification`, `internal/verifier`, `internal/compiler`, `internal/api/...`, `pkg/api/...` `-race -count=1` | 통과 |
| `pkg/app` 관련 시험 | 통과 |
| `internal/verification`, `pkg/api`와 `pkg/api/graphql`의 검증 시험 `-race -count=200` (`GOMAXPROCS=1`, 기본) | 통과. §6의 한 번 실패는 다시 나오지 않았다 |
