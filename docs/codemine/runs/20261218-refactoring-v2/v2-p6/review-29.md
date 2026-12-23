# V2-P6 29 리뷰: JSON-RPC 실패 응답

대상은 최상단 커밋 하나다. 아래 커밋의 저장소 표시와 `internal/publicerror`는 범위 밖이다.

## 판정

조건부 통과다. 이 커밋이 바꾼 응답 경로에서는 반박하지 못했다. 테스트, 소스 검사, 로그에는 고칠 곳이 있다.

## 확인한 방법

- `origin/main`과 이 브랜치를 따로 풀어 같은 요청을 보냈다. Pebble 저장소를 썼다.
- 유효한 요청과 잘못된 요청의 오류 응답 5,906건은 모두 같았다. 성공 응답의 차이는 ID가 무작위인 알림 설정 목록의 순서다.
- 알림 전송과 URL 확인 요청도 비교했다. 달라진 것은 서버 쪽 연결 실패의 문구뿐이다. 요청이나 설정에 관한 문구는 같았다.
- 복사본에서 변이와 소스 검사 시험 코드를 돌렸다.
- Etherscan, `/health`, `/chains`가 바뀔 필요가 없다는 설명은 코드와 맞는다.
- 메서드 이름의 context 값은 단건, batch, `HandleMethodDirect`가 모두 `HandleMethod`를 거치므로 채워진다. 다른 호출자는 없다.

## 발견

### 1. `-32602` 저장소 경로 셋을 되돌려도 테스트가 통과한다 (중간)

`eth_newFilter`의 `fromBlock`, `toBlock`과 `eth_getLogs`의 `toBlock`을 `err.Error()`로 되돌려도 통과한다. 소스 검사는 `InvalidParams`를 제외한다. 동작 테스트는 `eth_getLogs`의 `fromBlock`만 본다. 세 경우를 `TestJSONRPCStoreFailuresAnswerFixedMessage`에 더하면 된다.

### 2. 소스 검사를 통과하는 흔한 모양이 있다 (중간)

통과한 모양은 다음과 같다.

- `err.Error()`를 변수에 담아 `message`나 `data`로 넘기기
- `InternalError`가 아닌 코드의 `data`에 error 값을 그대로 넘기기
- 이름이 `err`나 `Err`로 끝나지 않는 error를 `fmt`로 만들기
- `&Error{...}` 리터럴
- 결과 map에 담기
- helper를 거치기

작은 수정 두 가지면 대부분 막힌다.

- 검사 대상 파일의 모든 `.Error()` 호출을 막는다. `NewError(InvalidParams|ParseError, ...)`의 인자만 허용한다. 지금 코드는 이 규칙에 걸리지 않는 것으로 보인다(grep 확인).
- 두 코드가 아닌 `NewError`의 셋째 인자는 `nil`, map 리터럴, `publicerror.Text(...)`만 허용한다.

### 3. 서버 쪽 실패 일부가 debug로만 남는다 (중간)

`Allowed`는 "클라이언트가 읽어도 되는가"를 판정한다. 운영자가 봐야 하는지와는 다르다. 인덱서가 직접 쓴 문구의 저장 값 해석 실패와 deadline 초과가 debug가 된다. 저장 값을 손상시켜 확인했다. 변경 전에는 error였다. 취소와 입력 오류만 debug로 두는 편이 낫다.

### 4. 원인이 두 번 남는 경로가 있다 (낮음)

- `notification_test`: 서비스의 debug와 `InternalFailure`의 debug
- email 전송 실패: handler의 warn과 `InternalFailure`의 error
- webhook URL 확인 실패: 확인 코드의 debug와 `InternalFailure`의 debug

전수 테스트는 알림 서비스에 `zap.NewNop()`을 주므로 이를 보지 못한다.

### 5. 로그의 목적지 URL (중간)

실패 로그에 싣는 문장은 URL을 scheme과 host로 줄여야 한다. 고칠 곳은 첫 번째 작업의 `request_failure.go`다.

### 6. 그 밖에 살아남은 변이 (낮음)

| 변이 | 결과 |
| --- | --- |
| 허용 원인의 로그를 error로 올림 | 생존 |
| context에 메서드 이름을 넣지 않음 | 생존 |
| 호출자의 로그 필드를 버림 | 생존 |
| `decodeLog`의 `publicerror.Input` 제거 | 생존 |
| 거절 원인의 로그를 warn으로 내림 | 검출 |

### 7. 문서 (낮음)

- `CLAUDE.md`의 "code and message as given": 코드는 인자가 아니라 `-32603`으로 고정이다.
- `CLAUDE.md`의 소스 검사 설명은 2번 때문에 실제보다 넓다.
- `docs/API.md`는 원인이 메서드 이름과 함께 남는다고 적는다. 본문 읽기 실패의 로그에는 메서드 이름이 없다.
- `docs/EXTENDING.md`는 코드와 맞는다.

## 확인하지 않은 것

PostgreSQL, lint, race 테스트는 돌리지 않았다. 음수 `limit`, `offset`은 알림 메서드 비교에서 뺐다.
