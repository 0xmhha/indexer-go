# V2-P6 26 독립 검토

대상은 커밋 `d8e89c18`이다. 검토하는 동안 작업 트리에 커밋하지 않은 수정이 생겼다. 그 수정은 검토하지 않았다.

## 판정

어댑터의 동작을 깨는 결함과, main과 달라진 요청 응답은 찾지 못했다. 아래 1번과 2번은 고치는 것을 권한다. 3번부터는 선택이다.

## 지적

1. **알림 문구의 URL.** `unanswered`가 만드는 문구의 URL은 scheme과 host로 줄여야 한다. 작업 트리에서 수정 중이다.
2. **원인이 두 번 기록된다.** `pkg/api/graphql`의 resolver 다수는 `s.logger.Error`로 기록한 뒤 오류를 돌려준다. 거절된 오류는 `publicErrors`가 한 번 더 기록한다. `resolveBlock`이 그 예다. 앞의 기록은 `urlredact`를 거치지 않는다.
3. **debug에만 남는 원인.** webhook과 Slack 전송 실패, webhook 확인 요청, 알림 이력의 원인은 debug 수준으로만 기록한다. 기본 수준에서는 고정 사유만 남는다.
4. **표시하지 않는 저장 값 해석 오류.** `DecodeUint64`의 길이 오류, timestamp index 키 오류, PostgreSQL의 `bigOf`는 `model.DecodeError`가 아니다. 작업 트리에서 수정 중이다.
5. **허용 목록은 타입 기준이다.** 다른 패키지가 `errors.New`나 `%w` 없는 `fmt.Errorf`로 만든 오류, `%v`로 이어 붙인 오류, 문자열 panic은 허용된다. `allowedType`과 `Allowed`의 주석은 다른 패키지의 오류를 거절한다고 적었다. 주석을 좁히거나 검사를 넓힌다. `TestAdaptersKeepErrorCauses`는 `pkg/storage`만 본다.
6. **`no answer`의 범위.** 인증서 검증 실패처럼 목적지 설정의 문제도 `no answer`가 된다. 호출자가 원인을 알 수 없다.
7. **드라이버가 감싼 context 오류.** `failed`는 감싸지 않은 context 오류만 그대로 둔다. 드라이버가 감싼 것은 저장소 실패로 답한다. 보수적인 쪽이라 고치지 않아도 된다.

## 확인한 것

- **어댑터.** `pgx.ErrNoRows`, `pgx.ErrTxClosed`, `pebble.ErrNotFound`는 표시하지 않는다. `errors.Is`, `errors.As`, `pgconn.Timeout`, `opsguard.Classify`는 `Unwrap`으로 원인을 본다. 드라이버 타입으로 단언하는 코드는 없다. 실패한 `Begin`과 `Query`는 nil 인터페이스를 돌려준다. `Query`의 오류를 무시하는 호출자는 없다.
- **승격된 method.** pool의 `Ping`, `CopyFrom`, `AcquireFunc`는 호출하지 않는다. `Acquire`한 연결의 `BeginTx`, `Exec`, `Query`, `QueryRow`는 감싼다. 표시 없이 남은 Pebble의 `batch.Set`은 메모리 batch다.
- **GraphQL 실행 경로.** resolver 오류, thunk, thunk 목록, non-null, 오류 값 panic은 고정 문구가 되고 `path`와 `locations`가 남는다.
- **main과 비교.** 테스트 체인을 색인한 두 서버에 모든 query와 mutation 필드를 잘못된 인자로 보내고, 알림 설정과 컨트랙트 호출 요청을 더했다. 요청 2,551종의 응답 전체가 같았다. 저장소 실패, 검증 서비스, rewind 상태, REST는 이 비교에 없다.
- **비용.** 테스트 체인의 블록 21개에서 main과 호출당 할당 수를 비교했다. Pebble은 `GetLatestHeight`, `GetBlock`, `GetBlockByHash`, `GetBlocks`가 모두 같다. PostgreSQL은 네 호출 모두 1회씩 늘고 행 수에 비례하지 않는다. 블록 색인의 `kv` 경로는 포인터 하나짜리 값을 돌려주므로 할당하지 않는 것을 코드로 확인했다.
- **실행한 검사.** 바꾼 패키지의 `-race`(`pkg/storage` 포함), PostgreSQL의 `pkg/storage/postgres`(827초)와 `pkg/app`(580초)이 통과했다.

## 살아남은 mutation

| 대상 | 살아남은 변경 |
| --- | --- |
| Pebble | iterator `Close`, capture의 `Get`, block 커밋, `commitBatch`의 표시 제거. context 제외 제거 |
| 모델 | `DecodeTransaction`, `DecodeReceipt`의 `DecodeError` 제거 |
| PostgreSQL | `ErrTxClosed` 제외, 중복 표시 방지, 중첩 `Begin`, `Commit`, `CopyFrom`, `Values`, `rows.Err`, `rows.Scan`, batch `Close`, 실행 조회의 `BeginTx`, reader `Exec` |
| 판정 | 깊이 제한, `rpc.Error` 조건 |
| API | 로그에서 gqlerrors 풀기, snapshot 실패 경로, 구독 transaction filter, REST 500, `reconciliation.error` |
| 알림 | 이력 문구, email 문구, 시간 초과와 DNS와 차단 목적지의 사유 |
| 입력 | `convertParams`, `Pack`, parser 등록, Slack URL 검사, CEL compile의 `Input`, `verification.StoreError`의 `FixedText` |

구독 filter와 `convertParams`의 변경은 그 오류가 원래 허용되는 타입이면 동작이 같다. 깊이 제한은 순환 chain에서만 차이가 난다.
