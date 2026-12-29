# V2-P7 진행 기록 1: P7-1 `pkg/anomaly` 코어

[plan.md](plan.md) §5.1, [checklist.md](checklist.md)의 "P7-1"을 구현했다.
감지기, 저장, 워커, 이벤트, 설정은 만들지 않았다.
"착수 전" 항목은 이 작업에서 확인하지 않았고 표시도 바꾸지 않았다.

## 1. 바뀐 것

- `pkg/anomaly`: `Finding`과 생성자, `ID`, `Subject`, `EvidenceRef`, `Category`, `Severity`, `Score`, `Detector`, `BlockAnalysisView`, `Registry`.
- `pkg/anomaly/anomalytest`: 감지기 작성자가 쓰는 결정성 하네스 `RequireDeterministic`.
- `pkg/chains/coupling_test.go`: 체인 중립 디렉터리 목록에 `anomaly`를 더했다.
- `CLAUDE.md`: 구조 목록에 한 줄을 더했다.

## 2. 설계 결정

### 결과와 식별자

- 블록 0은 유효한 블록이다. 그래서 `FindingParams.BlockNumber`는 `*uint64`이고 `nil`만 "없음"이다. 체인 id 0과 0 해시는 "없음"으로 본다.
- `ID`는 각 부분 앞에 길이(8바이트)를 붙여 해시한다. 부분의 경계가 옮겨가도 같은 입력이 되지 않는다. 골든 값은 Python으로 따로 계산해 맞췄다.
- `Finding`의 필드는 비공개다. 생성자를 거치지 않은 결과를 만들 수 없게 하려는 것이다.
- `Subject`는 소문자 16진 문자열이다. 블록 전체에 대한 결과는 빈 값을 쓴다.
- 증거 종류는 `block`, `transaction`, `log`다. 키 형식을 생성자가 검사한다. 조상 관계와 행의 존재는 저장 단계(P7-4)가 검사한다.
- 증거의 `payload`는 넣지 않았다. P7-4에서 저장 형식을 정할 때 필요하면 더한다.
- `Score`는 0 쪽으로 버리는 6자리 고정소수점이다. JSON에는 문자열로 쓴다. EWMA와 z-score는 P7-3 범위다.
- 체크리스트의 `AnomalyCategory`는 패키지 이름과 겹치지 않게 `Category`로 썼다.

### 뷰와 감지기

- 뷰는 입력을 복사해 갖고, 읽을 때도 복사해 돌려준다. 한 감지기가 다른 감지기의 입력을 바꿀 수 없다.
- 뷰에는 뒤 작업의 감지기가 쓸 것만 넣었다. 트랜잭션, 성공 여부, 로그, Reorg 깊이, 합의 참여(라운드, 검증자, 서명자)다.
- 트랜잭션에는 타입 번호와 `Opaque`도 있다. 해석하지 못한 타입은 감지기가 다르게 다뤄야 할 수 있다.
- 참여율 감지기는 DB를 읽을 수 없으므로 합의 참여는 뷰가 미리 채운다. 채우는 쪽은 P7-5의 워커다.
- 설계서의 `AnalyzeBlock`은 `RollingBaseline` 인자를 받는다. 이번에는 뺐다. 상태는 감지기가 갖고, 지켜야 할 조건은 `Detector`의 doc comment에 적었다.
- 높이 N으로 되돌리는 인터페이스는 P7-3이 기준선과 함께 정한다.
- 버전이 `ID`에 들어가므로 `Detector`에 `Version()`을 더했다.

### 레지스트리

- 감지기를 id 순서로 하나씩 실행한다. 하나가 실패하면 그 블록의 결과는 없다.
- 다른 감지기의 id, 버전, 분류를 단 결과와 다른 블록의 결과는 거부한다. 같은 `ID`가 두 번 나와도 거부한다.

### 결정성 하네스

- 한 번 실행한 결과를 기준으로 JSON 바이트를 비교한다. 블록마다 두 번씩 분석하는 실행을 먼저 한다.
- 그다음 새 인스턴스 8개와 32개를 동시에 실행한다. 감지기마다 결과가 하나 이상 있어야 한다.
- Go는 맵 순서의 시드를 정할 수 없다. 반복 실행과 런타임의 무작위 순서에 맡긴다. 키가 2개인 맵처럼 순서가 드물게 바뀌면 놓칠 수 있다.
- 등록 순서를 섞는 일은 하네스에 넣지 않았다. 레지스트리가 id로 정렬하므로 효과가 없다. 순서 무관성은 `TestRegistryOrdersFindings`가 확인한다.

## 3. RED와 GREEN

동작이 없는 뼈대 타입에 테스트를 먼저 돌렸다.

```
--- FAIL: TestNewFindingRefusals
--- FAIL: TestFindingIDGolden
--- FAIL: TestNewRegistryRefusals
--- FAIL: TestNewBlockAnalysisViewRefusals
--- FAIL: TestCompare/map_order
--- FAIL: TestCompare/goroutine_timing
--- FAIL: TestCompare/shared_state
```

`TestImportsNoImplementation`은 뼈대에서도 통과했다. 그래서 `pkg/storage`를 import하는 임시 파일을 두고 실패를 확인한 뒤 지웠다.

```
imports_test.go:27: pkg/anomaly depends on github.com/0xmhha/indexer-go/pkg/storage
```

구현 뒤 결과다.

```
ok  github.com/0xmhha/indexer-go/pkg/anomaly
ok  github.com/0xmhha/indexer-go/pkg/anomaly/anomalytest
```

하네스의 동시성 케이스는 `-race -count=200`을 `GOMAXPROCS=1`과 기본값으로 한 번씩 통과했다.
`go vet`, `golangci-lint`, `make check-ast`, `pkg/chains`, `pkg/core/port` 테스트, `scripts/check_docs.py`도 통과했다.

## 4. 검토에서 고친 것

### 재시도와 롤백

- 하네스는 같은 레지스트리에서 블록마다 두 번씩 분석한다. 두 답과 뒤 블록의 결과가 기준과 같아야 한다.
- 호출 횟수를 세는 감지기는 이 검사에서 실패한다. 정상 예제는 블록 해시로 센다.
- 인터페이스에는 아직 롤백 호출이 없다. P7-3이 상태를 갖는 첫 감지기와 함께 더한다.
- 그전까지 여러 블록에 걸친 상태를 갖는 감지기는 운영에 쓰지 않는다. `Detector`의 doc comment에 적었다.

### 입력 검사

- 감지기 id, 버전, `RuleKey`는 NUL이 없는 UTF-8이어야 한다(`ErrInvalidText`).
- 로그는 `Removed`이거나, 0이 아닌 `BlockHash`나 `TxHash`가 다르면 거부한다.
- 로그 인덱스는 블록 전체에서 순증가해야 한다. 빈 번호는 허용한다.
- 저장소, era1, 바이너리 경로는 `Index`, `BlockHash`, `TxHash`를 모두 채운다.
- RPC와 replay의 JSON은 `transactionHash`만 필수다. `blockHash`가 0인 로그는 받는다.
- `logIndex`를 빼는 노드는 여러 로그가 0이 되어 거부된다. 저장 키도 겹치므로 정상 응답이 아니다.
- declared 모드는 트랜잭션 없이 로그만 저장한다. 뷰를 만드는 대상이 아니다.
- 아는 유형의 거래에 `Value`가 없으면 거부한다. 0이라는 뜻으로 `nil`을 주는 경로가 없다.
  모르는 유형(`Opaque`)은 노드가 값을 주지 않을 수 있어 `nil`로 둔다. 그런 거래 하나 때문에 블록 전체를 분석하지 못하는 일을 막는다.

### 그 밖

- 감지기의 panic은 `internal/recovered`를 거쳐 감지기 id와 블록이 붙은 오류가 된다.
- typed nil 감지기는 `NewRegistry`가 거부한다.
- 마지막 감지기 뒤에도 `ctx.Err()`를 확인한다.
- `Finding`을 JSON에서 읽으면 오류다.
- 아직 없는 저장소와 `x/<chain>` 감지기를 있는 것처럼 쓴 doc comment를 고쳤다.
- P7-3에 대량 전송 급등 감지기를 더했다. 플래시론은 배정되지 않았음을 적었다.

RED는 선언만 더한 상태에서 확인했다.

```
--- FAIL: TestNewFindingRefusals/rule_key_with_NUL
--- FAIL: TestFindingIsNotDecoded
--- FAIL: TestRegistryChecksContextAfterLastDetector
--- FAIL: TestNewBlockAnalysisViewRefusals/removed_log
--- FAIL: TestCompare/counts_calls
--- FAIL: TestCompareNeedsFindingsOfEveryDetector
panic: boom  (TestRegistryRecoversPanic)
```

반환 슬라이스와 증거 키 테스트는 기존 코드에서 통과한다. `slices.Clone`을 빼고 키 검사를 느슨하게 바꿔 실패를 확인한 뒤 되돌렸다.
고친 뒤 §3의 검사를 다시 돌려 모두 통과했다.

## 5. 확인하지 않은 것

- 전체 테스트(`make test`)와 PostgreSQL 테스트는 돌리지 않았다. 기존 코드의 동작은 바꾸지 않았다.
- 실제 감지기가 없어 뷰에 넣은 항목이 P7-2와 P7-3에 충분한지는 그때 확인한다.
- 하네스는 `GOMAXPROCS`를 바꾸지 않는다. 그 값으로 일을 나누는 감지기의 차이는 잡지 못한다.
