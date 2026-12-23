# 진행 35: 노드 응답의 범위 검사

## 설계

- 노드 응답 목록의 null 원소는 목록 이름을 담은 오류로 처리한다. 지금까지 성공하던 입력은 그대로 성공한다.
- 로그 데이터의 오프셋과 길이는 남은 바이트 수와 비교한다. 값에 더하지 않는다. uint64 범위를 넘는 워드도 맞지 않는 값이다.
- 블록을 읽고, 디코딩하고, 준비하는 고루틴의 panic은 `internal/recovered`가 오류로 바꾼다. stack은 fetcher가 기록한다.

## 바꾼 것

| 대상 | 처리 |
|---|---|
| `transactions`, `withdrawals`, receipts, `logs`의 null | 디코딩 오류 |
| `eth_getLogs` 응답의 null | 읽기 오류 (블록 단위, 범위 단위) |
| `uncles`, `topics`, `accessList`, `authorizationList`의 null | 원래 오류였다. 테스트만 추가했다 |
| `UserOperationRevertReason`의 길이 | 맞지 않으면 reason 없이 저장한다 |
| `ProposalCreated`, `DepositMintProposed`, `BurnExecuted`, `ProposalExecutionSkipped`의 동적 필드 | 맞지 않으면 빈 값으로 저장한다 |

길이 reader는 두 패키지에만 있다. 공통 helper는 만들지 않고 `systemcontracts`에 `dynamicBytes`를 두었다.

panic guard 위치는 `fetchJob`(두 파이프라인 공통), 수집 큐의 크기 계산, sparse 범위 읽기, `PrepareReads`, 병렬 디코딩, receipts 디코딩 고루틴이다.

## 계속 실패하는 블록

읽기 panic은 `MaxRetries`만큼 재시도한다. 준비 panic은 바로 블록 오류가 된다. 두 경우 모두 그 높이 아래까지만 저장한다. 커서는 넘어가지 않고 live loop가 `RetryDelay` 뒤에 다시 시도한다. panic이 날 때마다 stack이 한 번 기록된다.

## 계획과 다른 점

- `check-ast`를 위해 `internal/recovered`를 kernel context에 넣었다(`scripts/check_ast_boundaries.py`).

## RED

새 테스트가 고치기 전 코드에서 실패하는 것을 확인한 뒤 고쳤다.

## 검사

- `gofmt -l`, `go build`, `go vet`, `make lint`(0 issues), `make check-ast`(0 new), `check_docs`, `git diff --check`: 통과
- 바꾼 패키지의 `-race -count=1`: 통과
- 새 panic 테스트의 `-race -count=200`(GOMAXPROCS=1, 기본값): 통과
- `pkg/app` 관련 테스트: 통과. 부하가 있던 첫 실행에서 `TestManagedSourceLookupRestartReorgAndReadonlyAPI`가 한 번 실패했다. 단독 5회와 묶음 재실행은 통과했다. 실패 원인은 확인하지 못했다.

fuzz는 `pkg/chains/evm`과 `x/stablenet`의 block, receipts를 각 20초 실행했다. 첫 실행은 입력 최소화에 시간을 써서 `-fuzzminimizetime 1x`로 다시 실행했다.

## 확인하지 않은 것

- 저장된 블록을 읽는 background backfill에는 guard를 추가하지 않았다. declared 모드의 backfill은 노드를 읽으므로 `readLogBlocks`에서 막는다.
- RLP 디코더(`DecodeBlockRLP`, `DeriveReceipts`)의 fuzz는 추가하지 않았다.
- `eth_getBalance` batch와 nodefeed 응답은 코드로만 확인했다. 원래 nil을 검사한다.
