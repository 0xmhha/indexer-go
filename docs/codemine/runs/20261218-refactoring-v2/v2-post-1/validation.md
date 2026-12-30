# V2-POST-1 검증: T3b, T4, T5

[plan.md](plan.md)와 [checklist.md](checklist.md)의 결과다. T1부터 T3까지의 RED와 GREEN은 [progress-1](progress-1.md), [progress-2](progress-2.md)에 있다.

## T3b 위치 값

### RED

구현 전 코드에서 `go test ./pkg/source/rpc/`를 돌렸다.

```
--- FAIL: TestPositionValuesComeFromTheVerifiedBlock
    --- FAIL: .../block_receipts/receipt_blockNumber/missing
    --- FAIL: .../block_receipts/log_logIndex/duplicate
    --- FAIL: .../per_transaction_receipts/log_transactionIndex/huge
--- FAIL: TestPositionValuesOfSkippedRoots
--- FAIL: TestRemovedLogIsRefused
    Error: Expected error with "source: receipts do not match block transactions" in chain but got nil.
--- FAIL: TestNilReceiptOrLogFromDecoderIsRefused/block_receipts/nil_receipt/checked
panic: runtime error: invalid memory address or nil pointer dereference
--- FAIL: TestDeclaredRemovedLogIsRefused/block
--- FAIL: TestDeclaredRemovedLogIsRefused/range
```

일곱 값의 missing, wrong, duplicate, huge 사례가 두 영수증 경로에서 실패했다. 위 목록은 일부다.
로그 `transactionHash`의 missing은 전에도 디코딩이 거부하므로 그대로 통과했다.

다음 셋은 구현 전에도 통과했다. 바뀌면 안 되는 동작을 지키는 테스트다.
각각 구현을 고장 낸 overlay에서 실패하는지 확인했다.

| 테스트 | 고장 낸 것 |
| --- | --- |
| `TestPositionValuesAreKeptWithoutTheCheck` | 검증을 꺼도 값을 바꾼다 |
| `TestRefusedBlockCountsNoPosition` | 검증 전에 값을 바꾼다 |
| `TestPositionWarningOnceConcurrently` | 한 번 조건을 없앤다 |

`TestHonestPositionsEqualDerivedOnes`도 구현 전후에 통과한다. testchain, Arc, StableNet 기록 블록의 위치 값이 `evm.DeriveReceipts`의 값과 같다. 이때 메트릭은 늘지 않는다.

### GREEN

```
ok  	github.com/0xmhha/indexer-go/pkg/source/rpc
ok  	github.com/0xmhha/indexer-go/pkg/chains/evm
GOMAXPROCS=1 go test ./pkg/source/rpc -race -count=200 -run TestPositionWarningOnceConcurrently   ok
go test ./pkg/source/rpc -race -count=200 -run TestPositionWarningOnceConcurrently                ok
```

## T4 앱 테스트

### RED

검증을 끈 overlay(`rpc.New`가 profile을 읽은 뒤 `s.verify`를 `false`로 바꾼다)로 돌렸다.

```
--- FAIL: TestAlteredBlockIsNotStoredAndRetried/ordered
    expected: 0x2
    actual  : 0x3
    Messages: the altered block 3 is not stored
--- FAIL: TestAlteredBlockIsNotStoredAndRetried/acquisition_queue
--- FAIL: TestRefusedBlockSendsNoFastNotification/ordered
    Error: Condition satisfied
    Messages: nothing of the refused block or after it is sent
--- FAIL: TestRefusedBlockSendsNoFastNotification/acquisition_queue
```

### GREEN

두 테스트가 Pebble과 PostgreSQL에서, 순차 수집과 acquisition queue로 통과했다.

```
go test ./pkg/app -run 'TestAlteredBlockIsNot|TestRefusedBlockSends'                              ok
bash scripts/test-postgres.sh -count=1 -v -run 'TestAlteredBlockIsNot|TestRefusedBlockSends' ./pkg/app   ok
```

Golden keyspace와 API snapshot 파일은 바꾸지 않았다.

## T5 벤치마크

`go test ./pkg/source/rpc -run '^$' -bench BenchmarkVerifyCommitments -benchmem -count=5`.
Apple M4 10코어, 24 GiB, darwin/arm64, go1.26.12. load average는 11에서 14 사이였다. 다른 작업이 함께 돌았다.
거래마다 topic 3개의 로그 하나가 있다. 값은 다섯 번의 중앙값이다.

| 거래 수 | 검증 | 영수증 디코딩 | 검증의 할당 |
| --- | --- | --- | --- |
| 0 | 1.6 µs | 0.14 µs | 4.3 KB, 26회 |
| 100 | 249 µs | 1.82 ms | 154 KB, 777회 |
| 1,000 | 2.65 ms | 12.9 ms | 1.44 MB, 7,087회 |

검증은 한 goroutine에서 돈다. 영수증 32건 이상의 디코딩은 여러 코어를 쓴다. 목표 수치는 두지 않는다.
위치 값을 바꾸는 반복문은 이 벤치마크에 없다.

## 확인하지 않은 것

- 실제 노드의 블록. 특히 로그 번호를 누적 순번으로 매기지 않는 체인.
- 전체 테스트, `pkg/app` 전체, `make test-postgres` 전체.
- 부하가 없는 상태의 벤치마크.

## 독립 검토

심각한 문제는 나오지 않았다. 검토자는 코드를 바꿔 가며 테스트가 실패하는지 확인했고, 두 곳이 비어 있었다.
첫 번째가 아닌 로그의 `removed`와, 두 필드가 함께 다를 때의 경고다. 두 테스트를 고쳐 같은 변경에서 실패하는 것을 확인했다.
