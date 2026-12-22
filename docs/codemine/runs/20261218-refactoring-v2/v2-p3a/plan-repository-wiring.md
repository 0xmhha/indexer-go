# V2-P3A 후속: 저장소 배선 정리 계획

기준 커밋: main `a6b66142`. 리팩토링만 한다. SQL, 마이그레이션, 공개 메서드는 바뀌지 않는다. Phase 3B 전에 끝낸다.

## 1. 지금 상태

- `newStore`가 `AddressRepo.blocks`, `AddressRepo.execution`, `ContractRepo.blocks`에 조립된 `*Store`를 넣는다. 저장소가 퍼사드를 거쳐 다른 저장소를 호출한다.
- `knownTokens`와 `tokenFetcher` 필드, 두 setter가 `Pool4Coordinator`에 있다. 쓰는 곳은 `TokenRepo.describeToken`뿐이다.
- `TestStoreIsFacadeOnly`는 `Store`의 메서드만 본다. 저장소 필드에 `*Store`가 들어 있어도 통과한다.

## 2. 바꾸는 것

1. **`blockReads`**: `BlockRepo`와 `TxReceiptLogRepo`를 embed하는 비공개 구조체를 둔다. `addressBlockSource`와 `port.BlockReader`를 만족하는지 컴파일 시점에 확인한다. `newStore`가 두 `blocks` 필드에 이 값을 넣는다.
2. **`execution`**: `ExecutionRepo`를 직접 넣는다. `newStore` 주석의 "still methods of Store"는 이제 사실이 아니므로 고친다.
3. **토큰 필드**: 두 필드와 `SetKnownTokens`, `SetTokenMetadataFetcher`를 `TokenRepo`로 옮긴다. setter와 읽기 사이의 경쟁을 막으려고 `sync.RWMutex`로 지키고, `SetKnownTokens`는 받은 맵을 복사한다. 잠금을 쥔 채로 DB나 노드를 호출하지 않는다.
4. **게이트**: `newStore`를 pool 없이 조립하고 `reflect`로 저장소 필드를 재귀 탐색해 `*Store`가 없음을 확인한다. 인터페이스, 포인터, 구조체, 맵, 슬라이스를 따라가고 방문한 포인터는 다시 보지 않는다.

## 3. 부작용과 확인 방법

| 걱정 | 판단과 확인 |
|---|---|
| 두 저장소가 `*Pool4Coordinator`를 함께 embed해 승격된 메서드가 모호해진다 | 코디네이터 메서드만 모호해지고 필요한 메서드는 한쪽에만 있다. 컴파일 시점 확인으로 고정한다 |
| 블록 트랜잭션에 묶인 ctx, 실행 모드 분기, API 예약 연결이 다르게 동작한다 | 모든 저장소가 같은 코디네이터 포인터를 쓴다. 조립 뒤 포인터가 같은지 테스트로 확인하고, PostgreSQL 전체 테스트를 돌린다 |
| `Store`의 공개 메서드가 바뀐다 | `TestStoreMethodSetUnchanged`가 통과하고 `testdata/store-methods.txt`가 그대로여야 한다 |
| `storage.KnownTokensConfigurer` 단언이 실패한다 | 컴파일 시점 확인을 더한다. `pkg/app`의 토큰 이름 테스트도 통과해야 한다 |
| 초기화 순서 때문에 nil이 들어간다 | `ExecutionRepo`를 `AddressRepo`보다 먼저 만든다. 게이트가 nil 필드도 거부한다 |

## 4. 순서와 완료 기준

1. 게이트 테스트를 먼저 넣어 지금 코드에서 위 세 필드가 잡히는지 본다(RED).
2. 배선을 고쳐 통과시킨다(GREEN).
3. 토큰 필드를 옮기고 동시성 테스트를 더한다. `GOMAXPROCS=1`과 기본값에서 각각 `-race -count=200`으로 돌린다.
4. 확인: `make test-postgres`, `make lint`, `make check-ast`, `make test-ci-short`. `allowedDirectPoolUses`는 바꾸지 않는다.

파일은 `store.go`, `assembly.go`, `address.go`, `contracts.go`, `tokens.go`와 해당 테스트만 바꾼다. 다른 파일이 필요하면 이유를 진행 기록에 적는다.
