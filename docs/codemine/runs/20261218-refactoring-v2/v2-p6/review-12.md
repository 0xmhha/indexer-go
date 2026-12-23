# P6-12 `ContractVerifier` 연결 리뷰

대상은 `HEAD` 대비 커밋하지 않은 변경이다. 소스는 고치지 않았다. 실험은 `go test -overlay`와 임시 복사본으로 했다.

## 1. 판정

**고친 뒤 머지한다.** 검증 서비스, etherscan 동작, 상한, 슬롯 해제, write 마감에서는 결함을 찾지 못했다. GraphQL 응답 문구 두 가지(F1, F2)는 고쳐야 한다. 나머지는 낮은 등급이다.

---

## 2. 발견

### F1. 중간. GraphQL이 내부 오류 원문을 그대로 돌려준다

`pkg/api/graphql/resolvers_contract_verification.go:226-253`, `internal/verification/errors.go:22,30,54`

`verificationFailure`는 거절이 아닌 오류를 그대로 반환한다. 저장소 확인 실패와 저장 실패에서 저장소의 오류 원문이 응답에 실린다. etherscan은 같은 경우에 고정 문구만 준다. 검증기 실패에도 컴파일러 밖에서 난 내부 원문이 실린다. 내부 구성 정보가 포함될 수 있다.

고칠 방향: `CheckError`와 `StoreError`는 고정 문구로 바꾼다. 검증기 실패는 컴파일 오류처럼 요청자가 고칠 수 있는 것만 원문을 주고, 그 밖은 고정 문구로 바꾼다. 원문은 로그에 남긴다.

### F2. 중간 이하. 시간 초과 문구의 "nothing was stored"가 틀릴 수 있다

`pkg/api/graphql/verify_budget.go:42`, `docs/API.md:145`

한 요청에 `verifyContract`가 둘이고 첫째가 성공한 뒤 둘째가 시간을 넘기면, 첫째는 저장된다. 응답은 `data: null`이고 문구는 저장한 것이 없다고 말한다. 시험으로 재현했다(첫째 저장됨, 둘째 저장 안 됨).

고칠 방향: 문구를 "이 검증은 저장하지 않았다"로 좁히고 문서도 맞춘다.

### F3. 낮음. 시험이 잡지 못하는 변경

| 바꾼 것 | 결과 |
| --- | --- |
| 필드마다 시간 한도를 다시 시작 | 통과함 |
| `Server.Stop`의 `verification.Close` 제거 | 통과함 |
| `pkg/app`이 넘기는 시간 한도 변경 | 통과함 (`pkg/app`은 이 실행에 넣지 않았다) |
| 핸들러 반환 때 response 분리 제거 | 통과함 |
| 클라이언트가 끊긴 경우의 시간 초과 판정 조건 제거 | 통과함 |
| 저장 직전 `ctx.Err` 확인 제거 | 통과함 |
| `Slot.Start`의 사전 `ctx` 확인 제거 | 통과함 |
| 잡 완료 표시 전 슬롯 해제 제거 | 통과함 |

첫 줄이 가장 중요하다. `TestVerificationMutationTimeLimitStoresNothing`(`pkg/api/verification_test.go:348`)은 두 필드가 한도를 함께 쓰는지 본다고 적었다. 반환 타입이 non-null이라 첫 필드가 실패하면 둘째는 실행되지 않는다. 그래서 공유를 확인하지 못한다. 첫 필드가 성공하고 둘째가 남은 시간만 받는 경우를 시험해야 한다.

### F4. 낮음. 문서의 "둘 다 키 없이 부른다"

`docs/API.md:136`

`api.enable_key_auth`를 켜면 두 경로 모두 키가 필요하다. 기본 설정에 한한다고 적는다.

### F5. 낮음. 두 API의 입력 차이

`pkg/api/graphql/resolvers_contract_verification.go:169-170`

GraphQL은 `optimizationRuns: 0`을 200으로 바꾼다. etherscan은 0을 그대로 쓴다. GraphQL에는 `evmVersion` 인자도 없다. 둘 다 `HEAD`부터 있던 코드지만 이제 실제로 동작한다. 후속 작업으로 남겨도 된다.

### 참고

- 컴파일 worker를 두 API가 함께 쓴다. etherscan 대기가 길면 GraphQL은 시간 초과가 된다. 설계의 결과다.
- 검증을 시작하는 요청은 응답 마감이 최대 `한도 + 10초`로 늘어난다.
- `Stop`은 HTTP 종료 전에 검증을 취소한다. 종료 중에 들어온 `verifysourcecode`는 503을 받는다.

---

## 3. 원인 미확인 실패

`TestVerificationMutationCancelFreesTheSlot`이 한 번 10초 안에 컴파일에 들어가지 못한 원인은 **확정하지 못했다.** 재현되지 않았다. 제품 결함이라는 근거는 없다.

- 신호 채널은 버퍼가 8이다. 신호를 잃는 경로가 아니다.
- 서버, 서비스, 검증기는 시험마다 새로 만든다. 앞 시험이 남긴 worker나 대기 주소를 물려받지 않는다.
- 검증 시험 전체를 `GOMAXPROCS=1 -race -count=200`으로 돌려 모두 통과했다. 부하 평균은 약 30이었다. 마지막 goroutine 수는 처음과 같은 2개였다.
- 당시 시험은 응답을 기다리지 않았다. 컴파일 전에 온 오류 응답이나 연결 실패도 "들어가지 못했다"로 보였다. 그래서 그때의 실패가 멈춤인지 이른 응답인지 구분할 수 없다.

지금 시험은 이른 응답을 출력한다. 시간 초과 때 goroutine 덤프도 남기면 다음에는 판정할 수 있다.

---

## 4. 확인한 것

| 확인 | 결과 |
| --- | --- |
| etherscan 차등 시험(`HEAD`와 변경본에 같은 시나리오) | 응답 코드, 본문, 저장 레코드가 같다. 검사 순서, 상한, 409, 429, 503, 취소, 오류 문구를 포함한다 |
| keep-alive 연결에서 긴 검증 뒤의 요청 | 같은 연결을 재사용했고, 느린 일반 질의는 write timeout에 끊겼다. 마감은 복원된다 |
| alias 2,000개 mutation | 첫 실패에서 멈춘다. 저장소 확인 1회, 검증 1회. 2,600개는 complexity 상한이 거절한다 |
| 검증기 panic | 응답에 오류가 오고 슬롯은 해제된다 |
| 두 API의 동시 호출, 공유 상한, 분리된 서비스로 바꾼 변이 | 시험이 잡는다 |
| `internal/verification` `-race -count=200` (`GOMAXPROCS=1`, 기본) | 통과 |
| `pkg/api` 검증 시험 `-race -count=200` (`GOMAXPROCS=1`, 기본) | 통과 |
| 변경 패키지 5개 `-race -count=1` | 통과 |
| `check_docs.py`, `git diff --check`, `gofmt -l internal pkg` | 통과 |

코드를 읽어 확인한 것도 있다.

- 멀티체인, `api` 역할, `ingest` 역할에는 검증기가 없다.
- match grade, 검증 완료 거절, 컴파일러 버전 형식과 허용 목록은 두 API가 같은 코드를 쓴다. GraphQL 본문 상한(1MiB)은 etherscan(2MiB)보다 작다.
- 로그 writer의 `Unwrap`은 `Hijack` 타입 단언과 상태 코드 기록을 바꾸지 않는다. API 서버에 압축 미들웨어는 없다.
- `SetVerifier`를 부르는 코드와 사용자 문서는 없다. 남은 언급은 지난 작업 기록이다.
- `check_ast_boundaries.py`는 `internal/verification`을 `derived`에 넣는다. 규칙이 약해지지 않고 이 패키지에 규칙이 더 적용된다.

---

## 5. 확인하지 않은 것

- 실제 solc와 노드를 쓴 검증. solc는 내려받지 않았다.
- PostgreSQL 저장소의 검증 경로.
- `make lint`, `make check-ast`, `pkg/app` 시험, `go vet ./...`, `make test-ci-short`.
- HTTP/2. API 서버는 TLS를 직접 열지 않는다.
- solc Standard JSON 입력의 내용 제한. 이번 변경이 바꾸지 않은 코드다.
