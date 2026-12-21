# V2-P3A 진행 기록 (P3A-8)

브랜치 `refactor/postgres-store-p3a-8`, 기준 main `74cf7283`(P3A-7, #312). 범위는 `pkg/storage/postgres`와 이 문서뿐이다. P3A-9 이후는 시작하지 않았다.

## 한 일

- 첫 커밋에서 `blocks.go`를 세 파일로 갈랐다. 코드는 옮기기만 했다.
- 둘째 커밋에서 `BlockRepo`와 `TxReceiptLogRepo`를 만들었다. `Store`가 둘 다 임베딩한다.
- `AddTransactionToAddressIndex`, `GetTransactionsByAddress`, `GetTransactionsByAddressNewestFirst`는 `AddressRepo`로 옮겼다.

## 파일을 가른 방식

| 새 파일 | 내용 |
| --- | --- |
| `blocks.go` | 블록 쓰기·읽기, 높이, `HasBlock`, `DeleteBlock`, `metaUint`, `setMetaUint`, `exists` |
| `tx_receipts.go` | 거래·영수증 읽기와 쓰기, 해시 묶음 도우미, `collectHashes`, `sendBatch`, `itoa` |
| `address_index.go` | 주소 인덱스 쓰기와 읽기 4개 |

`defaultPageLimit`은 쓰는 곳인 `page.go`로 옮겼다. `writeBlockRow`와 `writeBlockTransactions`는 `SetBlock`이 부르므로 `blocks.go`에 뒀다.

## 이동만 했다는 증거

첫 커밋(`76c12ef5`)이 증거다. 원본 `blocks.go`와 `page.go`의 빈 줄을 뺀 줄을 정렬해, 새 네 파일(`blocks.go`, `tx_receipts.go`, `address_index.go`, `page.go`)과 비교했다. 차이는 `package`, `import`, 괄호 줄뿐이다. 함수 본문 줄은 하나도 다르지 않다.

## 옮긴 것

`grep -c '^func (s \*BlockRepo)'`처럼 파일마다 센 값이다.

| 파일 | 수신자 | 개수 |
| --- | --- | --- |
| `blocks.go` | `*BlockRepo` | 9 |
| `block_window.go` | `*BlockRepo` | 1 |
| `indexing.go` | `*BlockRepo` | 1 |
| `tx_receipts.go` | `*TxReceiptLogRepo` | 10 |
| `logs.go` | `*TxReceiptLogRepo` | 7 |
| `address_index.go` | `*AddressRepo` | 4 |

`BlockRepo`는 합 11개, `TxReceiptLogRepo`는 합 17개다. `AddressRepo`는 40개에서 44개가 됐다. 이 파일들에 `func (s *Store)`는 남지 않았다. `metaUint`, `setMetaUint`, `exists`는 코디네이터 메서드라서 그대로다.

## 남긴 것과 이유

- **`Search`**: `contracts.go`의 `Store` 메서드로 남는다. `port.SearchSource`가 `port.BlockReader`를 요구하고, 그 안의 `GetBlock`은 `BlockRepo`에, `GetTransaction`과 `GetReceipt`는 `TxReceiptLogRepo`에 있다. 두 저장소를 합친 값은 `Store`뿐이다. `HasABI`와 `CountAddressTransactions`는 `ContractRepo`에 있다.
- **`AddressRepo.blocks`**: 계속 `*Store`를 받는다. `history.Source`가 `GetReceiptsByBlockNumber`(`TxReceiptLogRepo`)를 요구해서 `BlockRepo` 하나로는 채우지 못한다. `blockWhere`는 `BlockRepo`에 있다.
- **`AddressRepo.execution`**: `*Store`를 받는다. 실행 잔액 메서드가 아직 `Store`에 있다(ExecutionRepo 단계에서 옮긴다).

## 소비 쪽 인터페이스

`tx_receipts.go`에 선언했다. `TxReceiptLogRepo`는 `Store`를 들지 않는다.

```go
type TxReceiptLogRepo struct {
	*Pool4Coordinator
	blocks blockReader
}

type blockReader interface {
	GetLatestHeight(ctx context.Context) (uint64, error)
}
```

`GetLogs`가 범위를 가장 높은 높이로 자를 때 쓴다. `BlockRepo`는 필드 없이 코디네이터만 임베딩한다.

## `newStore` 변경

```diff
 	tokens := &TokenRepo{Pool4Coordinator: c}
+	blocks := &BlockRepo{Pool4Coordinator: c}
 	s := &Store{ ...
-		TokenRepo: tokens}
-	// The block reads and the execution balances are still methods of
-	// Store; the address reads take them through their consumer interfaces.
+		TokenRepo: tokens, BlockRepo: blocks, TxReceiptLogRepo: &TxReceiptLogRepo{Pool4Coordinator: c, blocks: blocks}}
+	// The address reads take the block reads (which span BlockRepo and
+	// TxReceiptLogRepo: history.Source needs GetReceiptsByBlockNumber and
+	// port.BlockReader needs GetTransaction) and the execution balances
+	// (still methods of Store) through their consumer interfaces.
 	s.AddressRepo = &AddressRepo{Pool4Coordinator: c, blocks: s, tokens: tokens, execution: s}
```

`Store` 구조체에는 `*BlockRepo`와 `*TxReceiptLogRepo`가 추가됐다.

## 본문 변경

수신자 줄과 `logs.go`의 한 줄뿐이다.

```diff
-	latest, err := s.GetLatestHeight(ctx)
+	latest, err := s.blocks.GetLatestHeight(ctx)
```

`GetLatestBlockWindow`의 `s.GetBlocks`와 `GetReceiptsByBlockHash`의 `s.GetReceiptsByBlockNumber`는 같은 저장소 안의 호출이라 그대로다.

## 계획과 다른 점

- 같은 이름의 메서드가 저장소 사이에 없어 모호한 선택자는 생기지 않았다. `TestStoreMethodSetUnchanged`는 수정 없이 통과한다.
- `TestRepositoriesDoNotTouchPool` 표는 바꾸지 않았다. `.pool`을 직접 쓰는 곳은 `indexing.go`의 한 군데뿐이고, 파일도 개수도 그대로다.
- `blockReader`는 `GetLogs` 하나를 위해서만 필요했다. 거래·영수증 메서드는 블록 조회가 필요 없다.

## 게이트

변경 전(`74cf7283`)과 변경 후 모두 `scripts/test-postgres.sh`의 일회용 컨테이너에서 같은 명령으로 돌렸다. 명령은 `./pkg/storage/postgres ./pkg/app -run '^(TestTransactionCount|TestQueryObservations|TestPortContracts|TestPostgresMatchesPebble)$' -v`다.

| 항목 | 변경 전 | 변경 후 |
| --- | --- | --- |
| PASS (하위 테스트 포함) | 388 | 388 |
| FAIL, SKIP | 0, 0 | 0, 0 |
| 통과 이름 집합 | | 변경 전과 같다 |

| 명령 | 결과 |
| --- | --- |
| `go build ./...`, `go vet ./...` | 통과 |
| `GOTOOLCHAIN=go1.26.8 make lint` | 0 issues |
| `go test -count=1 ./pkg/storage/...` | ok (`pkg/storage` 101초) |
| `test-postgres.sh ./pkg/storage/postgres/... -timeout=45m` | ok, 187초 |
| `betterleaks git . --pre-commit --staged` | no leaks found |

## 돌리지 않은 것

- race 반복은 돌리지 않았다. 블록 창과 인덱싱 경로는 수신자만 바뀌고 동시성 코드는 건드리지 않았다.
- 골든 파일과 `scripts/ci_postgres_smoke.py`는 돌리지 않았다. 머지 전 CI가 덮는다.
