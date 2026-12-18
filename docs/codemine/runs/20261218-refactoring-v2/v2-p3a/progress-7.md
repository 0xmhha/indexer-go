# V2-P3A 진행 기록 (P3A-7)

브랜치 `refactor/postgres-store-p3a-7`, 기준 main `c5168e92`(P3A-6, #310 스쿼시 머지). 게이트는 이 위로 rebase한 머리에서 다시 돌렸다. 범위는 `pkg/storage/postgres`와 이 문서뿐이다. P3A-8 이후는 시작하지 않았다.

## 한 일

- `TokenRepo`를 만들었다. `*Pool4Coordinator`만 임베딩하고 필드는 없다. 선언은 `tokens.go` 끝에 둔다.
- `AddressRepo`를 만들었다. 코디네이터와 소비 쪽 인터페이스 필드 세 개를 가진다. 선언은 `address.go` 끝에 둔다.
- `Store`가 두 저장소를 임베딩한다. `newStore`가 코디네이터 하나를 만들어 같은 포인터를 준다. 풀은 하나다.

## 옮긴 것

`grep -c '^func (s \*TokenRepo)'`와 `grep -c '^func (s \*AddressRepo)'`로 파일마다 센 값이다.

| 파일 | 수신자 | 개수 |
| --- | --- | --- |
| `tokens.go` | `*TokenRepo` | 14 |
| `assembly.go` (`describeToken`) | `*TokenRepo` | 1 |
| `address.go` | `*AddressRepo` | 18 |
| `historical.go` | `*AddressRepo` | 20 |
| `pending.go` (`PrefetchBalances`) | `*AddressRepo` | 1 |
| `assembly.go` (`genesisBalance`) | `*AddressRepo` | 1 |

`TokenRepo`는 합 15개, `AddressRepo`는 합 40개다. 계획의 38은 `address.go`와 `historical.go`의 합과 같다. 이 다섯 파일에 `func (s *Store)`는 남지 않았다.

## 소비 쪽 인터페이스

`address.go`에 선언했다. 저장소는 `Store`를 import하지도 필드로 들지도 않는다.

```go
type AddressRepo struct {
	*Pool4Coordinator
	blocks    addressBlockSource
	tokens    tokenDescriber
	execution executionBalances
}

type addressBlockSource interface {
	history.Source
	blockWhere(ctx context.Context, where string, arg any) (*model.Block, error)
}

type tokenDescriber interface {
	describeToken(ctx context.Context, tb *port.TokenBalance)
}

type executionBalances interface {
	executionBalance(ctx context.Context, addr common.Address, height uint64) (*big.Int, error)
	executionBalanceHistory(ctx context.Context, addr common.Address, from, to uint64, page port.Page) ([]port.BalanceSnapshot, string, error)
}
```

조립은 `newStore`다.

```go
tokens := &TokenRepo{Pool4Coordinator: c}
s := &Store{ ..., TokenRepo: tokens}
s.AddressRepo = &AddressRepo{Pool4Coordinator: c, blocks: s, tokens: tokens, execution: s}
```

- `blocks`와 `execution`은 인터페이스 값으로 `*Store`를 받는다. 블록 읽기(P3A-8)와 실행 잔액(ExecutionRepo)이 아직 `Store` 메서드라서다. 이 둘이 옮겨 가면 `s` 대신 그 저장소를 넘긴다.
- `tokens`는 `*TokenRepo`다. `describeToken`이 `TokenRepo`로 옮겨졌기 때문이다.
- `blocks`에 `history.Source`를 쓴 이유는 `historical.go`가 통계 함수(`history.AddressStats`, `TopMiners`, `GasStats*`, `TopAddresses*`, `TokenBalances`, `AddressTransaction`)에 `s`를 `Source`로 넘기기 때문이다. 이 인터페이스는 `GetBlock`, `GetLatestHeight`, `GetReceiptsByBlockNumber` 등을 요구한다.

## `describeToken`과 genesis 도우미

- `describeToken`은 `TokenRepo`로 옮겼다. `history.TokenMetadataStore`를 `TokenRepo`가 구현하므로 본문 변경 없이 컴파일된다. P3A-3에서 남겼던 이유(수신자가 코디네이터면 구현하지 못함)가 풀렸다.
- `genesisBalance`는 `AddressRepo`로 옮겼다. 부르는 `HasBalanceRecord`, `SetBalance`가 `AddressRepo` 메서드가 됐기 때문이다. 본문 변경은 없다. 코디네이터에 남은 `publishGenesisTried`, `resetGenesisTried`, `SetGenesisBalanceResolver`는 그대로다.
- `PrefetchBalances`는 `AddressRepo`로 옮겼다. 본문 변경은 없다.

## 본문 변경

`historical.go`에서 `s`를 `s.blocks`, `s.tokens`, `s.execution`으로 바꾼 호출뿐이다. 다른 줄은 수신자 줄 외에 바뀌지 않았다.

```diff
-	b, err := s.blockWhere(ctx, ...
+	b, err := s.blocks.blockWhere(ctx, ...
-		return s.blockWhere(ctx, ...
+		return s.blocks.blockWhere(ctx, ...
-		m, ok, err := history.AddressTransaction(ctx, s, addr, filter, txHash)
+		m, ok, err := history.AddressTransaction(ctx, s.blocks, addr, filter, txHash)
-	return history.AddressStats(ctx, s, addr, ...
+	return history.AddressStats(ctx, s.blocks, addr, ...
-		return s.executionBalance(ctx, addr, blockNumber)
+		return s.execution.executionBalance(ctx, addr, blockNumber)
-		return s.executionBalanceHistory(ctx, addr, fromBlock, toBlock, page)
+		return s.execution.executionBalanceHistory(ctx, addr, fromBlock, toBlock, page)
-	h, err := s.GetLatestHeight(ctx)
+	h, err := s.blocks.GetLatestHeight(ctx)
-	return history.TopMiners(ctx, s, limit, fromBlock, toBlock)
+	return history.TopMiners(ctx, s.blocks, limit, fromBlock, toBlock)
-	return history.TokenBalances(ctx, s, addr, tokenType, s.describeToken)
+	return history.TokenBalances(ctx, s.blocks, addr, tokenType, s.tokens.describeToken)
```

`GasStatsByBlockRange`, `GasStatsByAddress`, `TopAddressesByGasUsed`, `TopAddressesByTxCount`도 같은 모양으로 `s`가 `s.blocks`가 됐다. 호출되는 구현은 같은 `*Store`라서 동작은 같다.

## 계획과 다른 점

- 계획은 블록 조회 인터페이스를 `GetBlock`, `GetLatestHeight` 둘로 예시했다. 실제로는 `history.Source` 전체와 `blockWhere`가 필요했다.
- 같은 이름의 메서드가 저장소 사이에 없어 모호한 선택자는 생기지 않았다. `TestStoreMethodSetUnchanged`는 수정 없이 통과한다(공개 메서드 259개).
- `TestRepositoriesDoNotTouchPool` 표는 바꾸지 않았다. `.pool` 직접 사용 개수가 그대로다.

## 게이트

변경 전(기준 `18f74f2b` 트리)과 변경 후 모두 `scripts/test-postgres.sh`의 일회용 컨테이너에서 돌렸다. 명령은 `./pkg/storage/postgres ./pkg/app -run '^(TestGenesisLookup|TestTokenMetadataFetched|TestTransactionCount|TestPrefetchBalances|TestPortContracts|TestPostgresMatchesPebble)$' -v`다.

| 항목 | 변경 전 | 변경 후 |
| --- | --- | --- |
| PASS | 390 | 390 |
| FAIL, SKIP | 0, 0 | 0, 0 |
| 통과·실패 이름 집합 | | 변경 전과 같다 |

`TestGenesisLookup`, `TestTokenMetadataFetched`, `TestTransactionCount`, `TestPrefetchBalances`, `TestPostgresMatchesPebble`은 모두 PASS다.

| 명령 | 결과 |
| --- | --- |
| `go build ./...`, `go vet ./...` | 통과 |
| `GOTOOLCHAIN=go1.26.8 make lint` | 0 issues |
| `go test -count=1 ./pkg/storage/...` | ok (`pkg/storage` 92초) |
| `test-postgres.sh ./pkg/storage/postgres/... -timeout=45m` | ok, 182초 |
| `betterleaks git . --pre-commit --staged` | no leaks found |

변경은 수신자뿐이지만 `genesisBalance`(`genesisMu`)와 `PrefetchBalances`를 건드렸으므로 race를 돌렸다. 두 번 모두 `ok`다.

| 명령 | 결과 |
| --- | --- |
| `GOMAXPROCS=1 test-postgres.sh ./pkg/storage/postgres -race -count=200 -run '^(TestGenesisLookup\|TestPrefetchBalances)$'` | ok, 141초 |
| 같은 명령, 기본 GOMAXPROCS | ok, 141초 |

## 돌리지 않은 것

- 골든 파일과 `scripts/ci_postgres_smoke.py`는 돌리지 않았다. 머지 전 CI가 덮는다.
- `-v`로 하위 테스트 수를 세지는 않았다. 위 PASS 수는 게이트 명령 한 번의 `--- PASS` 줄 수다.
