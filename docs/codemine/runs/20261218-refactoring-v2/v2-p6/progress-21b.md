# 진행 21b: 시스템 컨트랙트 조회의 생략한 필터

## 문제

`depositMintProposals`를 실행해 세 가지 결함을 확인했다.

- 스키마의 `DepositMintProposal.to`는 non-null인데 resolver가 채우지 않았다. 결과가 있으면 질의가 실패했다.
- `status`를 생략하면 `NONE`으로 읽어 아무것도 찾지 못했다.
- `toBlock`을 생략하면 0으로 읽었다.

패키지의 질의 24개를 저장한 자료 위에서 모든 필드를 골라 실행했다. 같은 결함이 더 있었다.

- `mintEvents`, `burnEvents`, `burnHistory`, `gasTipHistory`, `minterConfigHistory`: `toBlock` 생략이 0이다.
- `proposals`: `status`와 `contract`를 생략하면 결과가 없다. 저장소의 상태 색인은 컨트랙트와 상태 하나씩만 읽는다.
- JSON-RPC `getMintEvents`, `getBurnEvents`의 `toBlock`과 `getProposals`의 `status`도 같다.

`to` 외에 채우지 않는 non-null 필드는 없었다.

## 설계

- 블록 범위는 `block_range.go` 한 곳에서 정한다. 생략한 `toBlock`은 `MaxUint64-1`이다. 저장소가 `toBlock+1` 앞까지 읽기 때문이다.
- 생략한 `status`는 `ProposalStatusAll`이다.
- `to`는 수령자(`beneficiary`)다. 스키마 필드는 늘리지 않았다.
- `Store.GetProposals`는 `ProposalFilter`를 받는다. `Contract`가 nil일 때만 모든 컨트랙트다. 모든 컨트랙트나 모든 상태는 proposal 본문을 훑고, 둘 다 정해지면 색인을 읽는다.
- `proposer`는 저장소에서 `limit`, `offset`보다 먼저 거른다. resolver는 한 행을 더 읽어 `hasNextPage`를 정한다.
- 주어진 `contract`는 `""`나 읽히지 않는 값이어도 해석한 주소의 것만 찾는다. 이전과 같은 응답이다.
- JSON-RPC `status`는 pointer로 받는다. 생략하거나 null이면 모든 상태이고 `""`는 이전처럼 `NONE`이다.
- `toBlock: "18446744073709551615"`를 명시한 조회는 이제 빈 결과 대신 자료를 돌려준다. 리뷰에서 확인했고 그대로 둔다.

## 지시와 다른 점

- `proposals`의 `contract` 생략도 고쳤다. 스키마 설명이 모든 컨트랙트라고 하고, 고치지 않으면 필터 없는 조회가 계속 비어 있다.
- JSON-RPC 세 곳도 같이 고쳤다.

## 고치지 않은 숫자·값 해석 실패

- `filterBlockRange`: `fromBlock`, `toBlock`이 숫자가 아니면 0, 범위를 넘으면 `MaxUint64`로 읽는다.
- `resolveProposalExecutionSkippedEvents`: `proposalId`의 `SetString` 결과를 검사하지 않는다.
- GraphQL과 JSON-RPC의 주소 인자는 `HexToAddress`로 읽는다. `proposal`, `proposalVotes`, `minterAllowance`, 이력 조회, `mintEvents`·`burnEvents`의 주소 필터가 해당한다. 이벤트 조회에서는 읽히지 않는 주소가 필터 없음이 된다.
- JSON-RPC `parseProposalStatus`: 모르는 상태 문자열은 `NONE`이다.

## RED

```
Cannot return null for non-nullable field DepositMintProposal.to.
--- FAIL: TestEveryQueryReturnsStoredData/pebble/depositMintProposals
--- FAIL: TestBlockRangeBounds/pebble/depositMintProposals/toBlock_only
    expected: []string{"10", "20"}
    actual  : []string{}
--- FAIL: TestProposalStatusFilter/pebble/proposals,_no_filter
--- FAIL: TestJSONRPCOmittedFilters
```

PostgreSQL에서도 같은 항목이 실패했다.

## 리뷰 뒤 RED

```
--- FAIL: TestProposalPagesWithFilters/pebble/proposer,_first_page
--- FAIL: TestProposalPagesWithFilters/pebble/indexed,_middle
--- FAIL: TestProposalStatusFilter/pebble/proposals,_zero_contract_and_status
--- FAIL: TestJSONRPCOmittedFilters  {"contract":"0x…","status":""}
```

## 확인

- `go test -race ./x/stablenet/...`: 통과. `systemcontracts`와 그 `api`는 PostgreSQL 16 임시 컨테이너를 포함해 돌렸다.
- `go build ./...`, `go vet`, `gofmt -l`: 통과.
- `pkg/app`의 snapshot, schema, frontend, golden, StableNet 관련 테스트: 통과.
- `make lint` 0건, `make check-ast` 새 위반 0건, `check_docs.py`, `git diff --check`.
- 리뷰 전에 `pkg/app`을 `Chain` 패턴까지 넓혀 돌렸을 때 `TestManagedFeedFourChainIsolation`이 한 번 실패했다. 단독 실행은 통과했다.

## 확인하지 않은 것

- `pkg/app` 전체와 전체 `make test`.
- PostgreSQL 테스트는 `INDEXER_TEST_POSTGRES`를 줄 때만 돈다. `scripts/test-postgres.sh`의 패키지 목록에는 넣지 않았다.

## 남은 문제

- `depositMintProposals`의 `status`는 생성 event 뒤에 갱신되지 않는다(리뷰 발견 6).
- `proposals`, `mintEvents`, `burnEvents`의 `totalCount`는 전체 수가 아니라 page의 행 수다.
- 여러 컨트랙트나 모든 상태를 고르는 `proposals`와 `proposer`를 준 조회는 page가 찰 때까지 proposal을 차례로 읽는다.
