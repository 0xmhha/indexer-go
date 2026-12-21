# V2-P1-d 독립 검토: Config 분할

## 1. 대상과 결론

- 브랜치 `refactor/split-config`, head `25ea7ece`를 검토했다. 기준은 `origin/main` `d492863c`(#309)다.
- 검토 범위는 `d492863c..25ea7ece`의 커밋 다섯 개다.
  - `62bd1fb1` 안전망 테스트와 골든
  - `c067785e` 파일 이동
  - `9cc7c847` `LoadFromEnv` 분해
  - `106aa360` `Validate` 분해
  - `25ea7ece` 진행 기록
- 구현자 기록(`progress-d.md`)을 그대로 믿지 않았다. 이동 증명을 직접 다시 만들고, 분할 전 코드에서 테스트를 돌리고, 변이 시험을 했다.
- 판정은 **머지 가능**이다. 높음·중간 등급 항목은 없다.
- 운영 코드의 동작은 기준과 같다. 낮음 등급 넷과 참고 셋은 모두 테스트와 기록의 보강 사항이다.
- 게이트와 변이 결과는 `validation-d.md`에 있다.

---

## 2. 커밋 2는 이동만 했다

### 줄 다중집합

- `d492863c`의 `config.go`와 `c067785e`의 비테스트 파일 열두 개를 비교했다.
- `execution.go`와 `strict.go`는 커밋 2에서 바뀌지 않았다. 그래서 비교에서 뺐다.
- `import` 블록, `package` 줄, 빈 줄을 빼고 정렬했다.
- 양쪽 모두 1,631줄이고 `diff` 결과가 비어 있다. 구현자 주장과 같다.

### 최상위 선언

- `go/parser`로 양쪽의 최상위 선언을 모았다. 선언마다 이름을 키로 잡았다.
  - 함수는 수신자 타입과 이름이다.
  - `type`, `const`, `var`는 종류와 이름 목록이다.
- 값은 doc comment 시작부터 선언 끝까지 원문 바이트의 SHA-256이다. 그래서 doc comment가 바뀌어도 잡힌다.
- 결과: 기준 57개, 분할 후 57개, 차이 0건이다.
- 선언에 붙지 않은 주석은 양쪽 모두 0개다.

### 공개 표면과 테스트

- `go doc -all ./internal/config` 출력이 기준과 head에서 같다(641줄, `diff` 비어 있음).
- 커밋 2는 `_test.go`와 `testdata/`를 하나도 바꾸지 않았다.
- 커밋 1도 운영 코드를 바꾸지 않았다. 바꾼 것은 새 테스트 두 파일과 골든 네 개뿐이다.
- 골든과 테스트 두 파일은 `62bd1fb1` 이후 head까지 그대로다.

---

## 3. 순서와 문구가 같다

### `LoadFromEnv` (커밋 3)

- `git diff -U0 c067785e 9cc7c847`에서 지운 줄은 빈 줄 하나뿐이다.
- 더한 줄은 함수 경계(`return nil`, `}`, doc comment, `func` 머리)와 디스패처 루프뿐이다. 이것을 기계적으로 걸러 확인했다.
- 디스패처의 로더 열세 개 순서가 파일 안 정의 순서와 같다. 원래 본문을 자른 순서와도 같다.
- 원래 본문의 최상위 문장은 모두 `if x := os.Getenv(...)` 꼴이다. 예외는 `c.legacyEventBusEnv = legacyEventBusEnv()` 하나다. 이 문장은 `loadEventBusEnv` 끝에 그대로 있다.
- 로더 사이에 공유하는 지역 변수가 없다. 그래서 자른 자리에서 스코프가 바뀌지 않는다.
- 원래 본문의 `return`은 마지막 `return nil`과 `return fmt.Errorf` 43개뿐이다. 중간에 끝나는 경로가 없다.
- 디스패처는 첫 오류를 그대로 돌려준다. 원래도 첫 오류에서 끝났다. `errors.Join`은 기준과 head 어디에도 없다.

### `Validate` (커밋 4)

- 지운 줄은 `validateMultiChain` 호출 3줄, `API.validate` 호출 3줄, 빈 줄 하나다.
- 두 호출은 디스패처의 같은 자리로 옮겨졌다. 더한 줄은 경계와 디스패처의 `if err := ...; err != nil { return err }`뿐이다.
- 디스패처 순서는 다음과 같다. 원래 검사 순서와 같다.
  - `validateExecution`, `validateOperations`, `validateNodeFeed`, `validateRPCEndpoint`, `validateMultiChain`
  - `validateRPC`, `validateIngestPolicy`, `validateDatabase`, `API.validate`
  - `validateNotifications`, `validateLog`, `validateIndexer`, `validateEventBus`, `validateNode`
- 원래 본문의 `return`은 마지막 `return nil` 하나와 오류 반환뿐이다. `switch`의 빈 `case`는 원래 다음 검사로 넘어갔다. 지금은 `return nil`로 디스패처에 돌아가 다음 검사로 간다. 결과가 같다.

### 오류 문구

- 기준 `config.go`와 head의 비테스트 파일에서 `Errorf(` 이후 원문을 모아 정렬했다. 104개로 같고 `diff`가 비어 있다.
- 그래서 문구와 `%w`/`%v` 사용이 한 글자도 바뀌지 않았다.

---

## 4. 발견 사항

### D1 (낮음): 표 완전성 검사가 `config.go`와 `env.go`만 읽는다

- 위치: `internal/config/characterization_test.go:190`, `:203`.
- 검사는 두 파일에서 `Getenv("INDEXER_` 문자열만 찾는다.
- 변이로 확인했다.
  - `env.go`에 `os.Getenv("INDEXER_NEW_TEST_VAR")`를 더하면 실패한다.
  - `api.go`에 같은 읽기를 더하면 통과한다.
  - `env.go`에 `os.LookupEnv("INDEXER_NEW_TEST_VAR")`를 더해도 통과한다.
- 분할 뒤에는 도메인 파일이 열 개가 넘는다. 다음 사람이 도메인 파일에서 변수를 읽으면 표와 골든이 그것을 모른다.
- 제안: 패키지의 비테스트 `.go` 파일을 모두 읽고 `Getenv(`와 `LookupEnv(`를 함께 찾는다. 이 PR에서 고치기 쉽지만 머지를 막지는 않는다.

### D2 (낮음): 순서 쌍 61개 중 21개는 아무것도 고정하지 않는다

- 위치: `internal/config/validate_messages_test.go:40-52`(`execBroken`), `:65-69`(`chainWith`), `:280-295`(`TestValidateCheckOrder`).
- 임시 테스트로 쌍마다 확인했다. 두 번째 깨뜨림을 먼저 적용한 뒤 첫 번째를 적용한 설정이 첫 번째만 적용한 설정과 같으면 무의미한 쌍이다.
- 결과는 61쌍 중 21쌍이다. 임시 테스트는 지웠다.
  - `execBroken`이 실행 관련 필드를 픽스처로 다시 덮는다. 실행 검사 쌍 8개가 여기에 해당한다.
  - `chainWith`가 `MultiChain.Chains`를 통째로 바꾼다. 멀티체인 쌍 7개가 여기에 해당한다.
  - 같은 필드를 쓰는 쌍이 4개다(`confirmations`와 `finality`, `postgres conns`와 `driver`, API 키 둘, 역할 둘).
  - `atomic block`과 `profile source`는 문구가 같다.
- 변이로도 확인했다. `validateExecution` 안의 두 검사를 바꾸거나 `validateMultiChain` 안의 두 검사를 바꾸면 테스트가 통과한다.
- 이 PR이 새로 만든 함수 경계는 13곳이다. 그중 12곳은 유효한 쌍으로 고정된다.
- 남은 한 곳은 `validateRPCEndpoint`와 `validateMultiChain` 사이다. 두 검사는 `MultiChainMode()`로 서로 배타적이라 순서가 관찰되지 않는다. 바꿔도 동작이 같다.
- 그래서 이 PR의 안전망으로는 충분하다. 다만 "61쌍을 고정한다"는 기록은 실제보다 크다. `validateExecution`과 `validateMultiChain` 내부 순서는 아직 고정되지 않았다.
- 제안: 기록을 "유효 40쌍"으로 고친다. 이후 두 함수를 손댈 때 깨뜨림을 누적하는 방식으로 쌍을 다시 만든다.

### D3 (낮음): 실행 ingress의 `start_height` 문구가 어디에도 고정되지 않았다

- 위치: `internal/config/execution.go:73-75`.
- 문구는 `source.execution.ingress start_height must equal the original anchor height + 1`이다.
- 표에도 없고 저장소의 다른 테스트에도 없다. `git grep`으로 확인했다.
- `Validate` 문구 쪽에는 소스 대비 완전성 검사가 없다. 그래서 빠진 문구를 테스트가 알려 주지 않는다.
- 이 PR에서는 받아들일 수 있다. `validateExecution`은 `execution.go`에 그대로 있고 바뀌지 않았다. `validateExecution`과 `validateOperations` 사이 경계는 `execution ingress before window storage` 쌍이 고정한다.
- 다만 `progress-d.md`는 이 생략을 적지 않았다. 표가 모든 경로를 덮는다고 읽힌다.
- 제안: 진행 기록에 생략을 적는다. 유효한 ingress 설정을 만들 수 있으면 다음 단계에서 행 하나를 더한다.

### D4 (낮음): `env-all.golden`은 `LoadUnvalidated`가 아니라 `LoadFromEnv`의 결과다

- 위치: `internal/config/characterization_test.go:242-247`.
- plan은 `LoadUnvalidated` 결과를 고정하라고 했다. 실제 테스트는 `NewConfig().LoadFromEnv()`를 직렬화한다.
- `LoadUnvalidated`는 그 뒤에 `SetDefaults`를 한 번 더 부른다. 이 조합은 골든에 없다.
- `LoadUnvalidated` 본문은 커밋 2에서 글자 그대로 옮겨졌고 다른 커밋은 손대지 않았다. 그래서 이 PR의 위험은 없다.
- 제안: plan과 다른 점으로 `progress-d.md` 6절에 적는다.

### 참고

- **실패 출력이 길다**: `characterization_test.go:199`의 `require.Contains(t, text, ...)`는 실패하면 소스 전체를 출력한다. 변수 읽기를 지운 변이에서 수백 줄이 나왔다. `strings.Contains`와 `t.Errorf`가 읽기 쉽다.
- **오류 래핑은 문구로만 고정된다**: `%w`를 `%v`로 바꾼 변이는 통과했다. 이 PR은 래핑을 바꾸지 않았다(3절). `errors.Is`로 원인을 확인하는 호출처가 생기면 그때 테스트를 더한다.
- **체크리스트 문구**: `checklist.md`는 "78개 환경 변수"에 체크했다. 실제는 68개다. `progress-d.md`가 이유를 적었으므로 체크리스트 문구만 맞추면 된다.

---

## 5. 위생

- **가짜 값**: 테스트 값은 `*.test` 호스트, `fake-*` 자격 증명, `/fake/...` 경로다.
  - 신뢰 프록시 행의 `10.0.0.0/8`과 `192.0.2.1`은 CIDR 파싱용 일반 예시다. `192.0.2.1`은 문서용 주소다. 사내 주소가 아니다.
  - `betterleaks git . --log-opts=d492863c..HEAD`는 `no leaks found`였다.
- **네트워크**: 이 패키지 테스트는 이름 해석이나 연결을 하지 않는다. URL 검사는 접두사 비교이고 프록시 검사는 `netip` 파싱이다. 패키지에 `net.Lookup*`, `Dial`, `http.Get` 호출이 없다.
- **결정성**: 골든은 `encoding/json`으로 만든다. 맵 키가 정렬된다. 바뀐 필드 목록도 정렬한다. 키 순서에 기대는 API 키 중복 문구는 두 순서를 모두 허용하는 별도 테스트로 뺐다. `-count=3`에서 통과했다.
- **doc comment**: 2절의 선언 해시가 doc comment를 포함하므로 모두 보존됐다. 새로 만든 비공개 로더와 검사 함수에도 한 줄 doc comment가 있다.
- **파일 이름**: plan의 열한 개 이름과 배치가 같다. `indexer.go`, `multichain.go`, `api.go`, `eventbus.go`, `validate.go`, `env.go`의 구성원도 plan 목록과 맞는다.
- **`removed.go`**: `WatchlistConfig`, `ResilienceConfig`, `RemovedSection`만 담는다. 세 타입 모두 제거된 기능의 설정을 받아 보고하거나 버리는 용도다. plan에 자리가 없었고 어느 도메인에도 속하지 않는다. 따로 모은 것이 맞다.

---

## 6. 머지 준비

- 로컬 `origin/main`은 검토 중에 `c5168e92`(#310)로 나아갔다. #310은 `internal/config`를 건드리지 않는다.
- `git merge-tree --write-tree origin/main HEAD`는 종료 코드 0, 트리 `578c1dcb`다. 충돌이 없다.
- 그 트리를 따로 풀어 `go build ./...`, `go vet ./internal/config/ ./pkg/app/`, `go test ./internal/config/...`를 돌렸다. 모두 통과했다.
