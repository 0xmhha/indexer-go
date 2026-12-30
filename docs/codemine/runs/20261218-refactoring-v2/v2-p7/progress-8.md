# P7-8 진행 기록: `AgentDataFacade`

[plan.md](plan.md) §5.3과 [checklist.md](checklist.md)의 P7-8을 구현했다.
MCP, 저장, 설정 코드는 넣지 않았다. 새 의존성도 없다.

## 바뀐 것

- `pkg/ai`에 `Facade`를 더했다. `Dossier`와 `FundFlow` 두 가지를 답한다.
  - 하위 패키지로 나누지 않았다. `Untrusted`, 예산 절단, 타입 검사를 그대로 쓰기 때문이다.
  - 저장소는 `Store` 인터페이스로 받는다. 나머지 포트는 타입 단언으로 얻는다.
- `AnomalyReader`, `AgentEnricher`는 인터페이스만 있다. 코어는 `AgentEnricher`를 부르지 않는다.
- `budget.go`의 고르는 부분을 `choose`로 분리했다. `Marshal`의 동작은 같다.
- `pkg/app/agent_data_test.go`는 `testchain` 시나리오를 색인한 저장소로 답을 확인한다.

## 계획과 다른 것

- 계획은 `pkg/query` 위에서 동작한다고 했다. 저장소가 `port.RelationalReader`일 때만 그렇게 한다.
  `RelationalReader`는 PostgreSQL에만 있다. Pebble은 포트로 읽는다.
- 주요 토큰은 잔고 목록으로 고르지 않았다. 색인 경로가 토큰 보유자 색인을 채우지 않는다.
  `ProcessERC20TransferForHolders`를 부르는 비테스트 코드가 없다.
  그래서 읽은 구간의 `Transfer` 로그로 고르고, 보유량은 답하지 않는다.

## 도시에

- 주소: 잔액, 활동 요약, 컨트랙트 생성과 검증, 최근 이상, 토큰, 최근 트랜잭션 순이다.
- 활동은 주소 색인의 최근 100건에서 센다. 답의 `window`가 구간과 `more`를 말한다.
  `address.index`가 완전하지 않으면 답하지 않는다.
- 잔액은 `balance.native`가 완전하고 그 주소의 기록이 있을 때만 읽는다.
  기록 없는 주소를 읽으면 0이 나오고, genesis 조회가 노드를 부를 수 있기 때문이다.
  최신 값을 읽는다. 과거 높이 조회는 Pebble에서 이력 전체를 훑는다.
- 생성될 때 값을 받은 컨트랙트는 주소 색인에 그 트랜잭션이 없다.
  생성 기록(`GetContractCreation`)을 읽어 한 번 더 센다. 영수증이 성공일 때만 센다.
  활동 요약은 `includes_creation`으로 이를 말한다. `window`의 건수에는 넣지 않는다.
- 실패한 배포는 `created_contract`를 답하지 않는다.
- 금액이 0인 토큰 전송은 토큰 요약에서 세지 않는다.
- 이름과 심볼은 `Untrusted`로 128바이트, 64바이트에서 자른다.
  긴 이름을 가진 토큰이 다른 항목을 예산에서 밀어내지 못한다.
- 답의 높이보다 위의 이상 기록은 버린다.
- 트랜잭션: 요약, 대상 컨트랙트, 이상, 토큰 전송(최대 100건), 토큰 정보(최대 10개)다.
- 우선순위는 요약, 컨트랙트, 이상, 토큰, 전송, 최근 트랜잭션 순이다.
- 토큰 목록의 출처는 `tokens` 섹션의 `source`가 말한다.
  `RelationalReader`가 있으면 ERC-20과 ERC-721의 보낸 것과 받은 것을 최신 50건씩 읽는다
  (`newest_transfers`). 남이 보낸 트랜잭션으로 받은 토큰도 들어간다.
  없으면 활동 구간의 영수증 로그에서 고른다(`window_receipts`).
  질의가 시간을 넘기면 영수증으로 대신하고 `reason`에 `query_timeout`을 적는다.
- 최근 트랜잭션 목록은 두 저장소 모두 주소 색인에서 읽는다.
- 읽기 상한은 호출 23번, 레코드 523건이다. 이상 조회는 `AnomalyReader` 한 번이 따로 있다.
  영수증은 로그를 모두 담으므로 레코드 수는 바이트 상한이 아니다.
- 바이트 예산은 `items` 목록에 적용한다. 머리 필드는 크기가 고정이다.

## 자금 흐름

- 방향은 `out`(기본), `in`, `both`다.
- 간선은 (보낸 쪽, 받는 쪽, 자산)별 합계다. 자산은 네이티브 값과 ERC-20이다.
  컨트랙트 내부 호출의 값 이동과 ERC-721은 간선이 아니다.
- 읽는 방식은 저장소에 따라 다르고, 답의 `windows`가 간선 종류별로 말한다.

| 저장소 | 네이티브 | 토큰 | 블록 구간 |
| --- | --- | --- | --- |
| `RelationalReader` 있음 | 조건에 맞는 최신 50건 | 방향마다 최신 50건 | 읽는 위치를 옮긴다 |
| 없음 | 최근 색인 50건(`newest`) | 방향마다 가장 오래된 50건(`oldest`) | 읽은 것을 거른다 |

- 금액이 0인 토큰 전송은 구간을 차지하지 않는다. 질의는 `value >= 1`로 거른다.
  포트는 거르지 못한다. 한 페이지(100건)를 읽어 0이 아닌 것을 50건까지 담는다.
  그 뒤에 남은 것이 있으면 `left_out`의 `reads`에 센다.
- `in`이나 `both`이면 노드마다 생성 기록을 한 번 읽는다.
  생성 때 받은 값은 네이티브 간선이다. 블록 구간과 답의 높이를 지킨다.
- 영수증은 질의 경로에서 수신자가 없는 트랜잭션만 읽는다. 성공 여부는 질의가 이미 걸렀다.

- 네이티브 질의는 `address_transactions`에 `transactions`, `receipts`를 붙인다.
  성공했고 값이 있는 것을 주소 색인 `id` 역순으로 읽는다.
  `address.index`는 블록 순서로만 채우므로 `id` 역순이 최신 순서다.
- `value` 열이 비어 있는 옛 행(마이그레이션 26)은 `value >= 1 또는 value IS NULL`로 남긴다.
  값은 읽은 트랜잭션에서 다시 확인한다.
- 아무것도 걸러내지 않는 구간 경계(0부터, 답의 높이까지)는 질의에 넣지 않는다.
- 토큰 질의는 `erc20_transfers`의 `(from_addr 또는 to_addr, block_number, log_index, tx_hash)`
  색인을 거꾸로 읽는다. 블록 구간이 색인 조건이 된다.
- `port.ErrQueryTimeout`은 답 전체를 실패시키지 않는다. 저장소는 정상이고,
  실패시키면 바쁜 주소는 영영 답을 얻지 못하기 때문이다.
  한 종류의 질의가 하나도 답하지 않았을 때만 그 섹션은 사용할 수 없다.
  일부만 넘기면 사용할 수 있고 `reason`이 `query_timeout`이다. `windows`는 섹션을 따른다.
  읽지 못한 노드는 `left_out`에 센다. 한 종류가 두 번 넘기면 그 종류는 더 묻지 않는다.
- 너비 우선으로 주소 순서대로 읽는다. 한 노드 안에서는 마지막 블록이 늦은 간선을 먼저 담는다.
- 다른 노드가 다시 찾은 간선은 더하지 않는다. 그래서 순환이 끝난다.
  두 끝이 본 합계가 다르면 전송이 더 많은 쪽을 남긴다. 같으면 구간이 온전한 쪽이다.
  합계를 낸 구간 뒤에 이력이 더 있으면 간선에 `partial`을 적는다.
- zero 주소는 노드로 답하지만 root일 때만 펼친다. 발행과 소각이 모두 이 주소를 지나기 때문이다.
- `missing_records`는 포트 경로에서만 나온다. 질의는 영수증 없는 트랜잭션을 목록에 넣지 않는다.
- `FromBlock`이 답의 높이보다 위면 요청을 거절한다. `ToBlock`이 위면 높이로 낮춘다.
- 기록을 읽는 노드는 32개까지다. 레코드는 많아야 11,298건이다.
- `left_out`은 `depth`, `edges`, `reads`, `missing_records`, `query_timeout`을 센다.

## 요청 시간 제한

- `Dossier`와 `FundFlow`는 요청마다 10초(`Options.Timeout`)까지만 읽는다.
- 넘기면 부분 답 없이 `ErrDeadline`을 돌려준다. `context.DeadlineExceeded`이기도 하다.
  저장소마다 어디서 끊기는지가 달라, 부분 답은 저장소에 따라 달라지기 때문이다.
  저장소가 제한 뒤에 답해도 같은 오류다.
- 호출자의 마감이 먼저 오면 호출자의 오류를 그대로 돌려준다.
- 실행 모드에서는 요청 하나가 풀 연결 하나를 끝까지 잡는다.
  서버는 동시 요청 수를 제한해야 한다(P7-10, P7-11).

## 높이와 일관성

- 답은 읽기를 시작할 때의 최신 높이를 적고, 목록은 그 높이에서 자른다.
- 실행 모드에서는 저장소의 읽기 스냅샷 하나를 쓰고 `snapshot: true`다.
- 그 밖에는 스냅샷이 없다. 잔액, 토큰 정보, 검증 기록은 그 뒤의 값일 수 있다.
  읽는 동안 reorg가 나면 그 높이 아래의 블록도 바뀌었을 수 있다.
- `New`는 nil 포인터를 담은 저장소와 `AnomalyReader`를 거절한다.

## RED

제한도 예산도 없는 임시 구현에서 새 테스트를 돌렸다.

```
--- FAIL: TestDossierOfABusyAddress
    "1490109" is not less than or equal to "65536"
    "20000" is not less than or equal to "400"
--- FAIL: TestDossierKeepsToTheBudget
    "29847" is not less than or equal to "4096"
--- FAIL: TestFundFlowCutsDepth
    expected: []string{"0>1 10", "1>2 10", "2>3 10"}
    actual  : []string{"0>1 10", "1>2 10", "2>3 10", "3>4 10"}
    Messages: asked 4
```

`pkg/app`의 종단 테스트는 구현 뒤에 썼고 처음부터 통과했다. RED를 거치지 않았다.

구조화 질의를 넣기 전 코드에서는 다음이 실패했다.

```
--- FAIL: TestFundFlowBlockRangeMovesTheWindow
    expected: []string{"0>3 10", "0>13 10 token 900"}
    actual  : []string{}
```

리뷰 지적을 고치기 전 코드에 새 테스트를 돌렸다. 새 이름만 빈 껍데기로 더했다.

```
--- FAIL: TestFundFlowMatchesTheModel (small, wide, past_the_windows, past_the_scan)
--- FAIL: TestFundFlowPartialKinds/one_side_of_both
--- FAIL: TestContractCreationValue
    expected: []string{"0>1 5"}
    actual  : []string{}
--- FAIL: TestFundFlowDoesNotExpandTheZeroAddress
--- FAIL: TestRequestDeadline
--- FAIL: TestZeroTransfersTakeNoPlaceOfTheWindow
--- FAIL: TestAnswersKeepToTheirHeight
--- FAIL: TestDossierCutsNames
--- FAIL: TestQueriedFlowReadsFewReceipts
```

`TestDossierTokenCounts`와 `TestMissingReceipts`는 이전 코드에서도 통과했다.
빠져 있던 검사를 더한 것이다. 코드를 일부러 바꾼 변형으로 새 검사가 잡는지 확인했다.

`TestFundFlowMatchesTheModel`은 가짜 저장소의 전체 이력에서 답을 따로 계산해 비교한다.
세 방향, 깊이 1~3, 구간에 들어가는 이력과 넘치는 이력을 두 읽기 경로로 확인한다.

두 번째 리뷰의 낮은 지적 두 건도 RED를 거쳐 고쳤다. 생성 트랜잭션은 최근 목록에서 블록 순서에 놓는다.
`ErrDeadline`은 facade의 제한이 끝났을 때만 붙이고 저장소의 원인 오류를 함께 담는다.
살아남던 변형을 잡는 테스트도 더했다. 이 테스트들은 이전 코드에서도 통과한다.

## GREEN

```
ok  	github.com/0xmhha/indexer-go/pkg/ai
ok  	github.com/0xmhha/indexer-go/pkg/app	(TestAgentData*, Pebble)
ok  	github.com/0xmhha/indexer-go/pkg/app	(TestAgentData*, PostgreSQL)
go test -race ./pkg/ai: ok
FuzzFundFlow 30s: execs 99673, PASS
```

## 남은 한계

- 네이티브 질의에 블록 구간이 있으면 그 주소의 색인 전체를 읽을 수 있다.
  `address_transactions`에 블록 번호가 없어 구간이 색인 조건이 되지 못한다.
  합성 데이터(트랜잭션 20만 건, 그중 주소의 것 2만 건)의 `EXPLAIN`에서 확인했다.
  결과는 맞지만 비용은 구간이 아니라 주소의 이력에 비례한다. 2초를 넘기면 `query_timeout`이다.
  고치려면 마이그레이션이 필요하다. 주소 색인에 블록 번호를 더하거나,
  `transactions`에 `(from_addr, block_number)`와 `(to_addr, block_number)` 색인을 더한다.
- 지금은 색인도 마이그레이션도 더하지 않는다. 블록 구간을 준 요청이 실제 데이터에서
  `query_timeout`을 답하거나, P7-11 도구의 응답 시간 목표를 넘기면 다시 연다.

## 확인하지 않은 것

- PostgreSQL에서는 새 종단 테스트만 돌렸다.
- 실행 모드의 실제 저장소에서는 돌리지 않았다. 가짜 저장소로만 확인했다.
- 고루틴을 시작하지 않아 `-race`는 `pkg/ai`를 한 번만 돌렸다.
- 큰 이력에서 응답 시간은 측정하지 않았다.
