# V2-P3A 후속 진행 기록: 저장소 배선 정리

브랜치 `refactor/postgres-repository-wiring`, 기준 main `a6b66142`. 설계는 `plan-repository-wiring.md`를 따랐다. 커밋은 하지 않았다.

## 바꾼 것

- `store.go`: 비공개 `blockReads`(`BlockRepo`와 `TxReceiptLogRepo`를 embed)를 추가했다. `addressBlockSource`와 `port.BlockReader`를 만족하는지 컴파일 시점에 확인한다. `AddressRepo.blocks`와 `ContractRepo.blocks`에는 이 값을, `AddressRepo.execution`에는 `ExecutionRepo`를 넣는다. 사실이 아니게 된 주석을 고쳤다.
- `store.go`, `assembly.go`, `tokens.go`: 토큰 필드 두 개와 `SetKnownTokens`, `SetTokenMetadataFetcher`, `describeToken`을 `TokenRepo`로 옮겼다. 필드는 `sync.RWMutex`로 지킨다. 읽는 쪽은 잠금 안에서 값만 꺼내고, 잠금을 푼 뒤에 DB와 노드를 호출한다. `SetKnownTokens`는 받은 맵을 복사한다.
- `address.go`, `contracts.go`: 바꿀 필요가 없었다.
- `wiring_gate_test.go`(새 파일): `newStore`를 pool 없이 조립하고 저장소 필드를 `reflect`로 재귀 탐색한다. `*Store`가 들어 있는 필드, 연결되지 않은 포인터와 인터페이스, 다른 코디네이터를 가리키는 필드가 있으면 실패한다.
- `assembly_test.go`: `TestTokenSettersDuringDescribe`(setter 두 개와 `describeToken`의 동시 실행, 맵 복사 확인)와 `TestTokenLockNotHeldWhileFetching`(fetch 도중에 setter를 호출해도 끝나는지 확인)을 추가했다.

## RED

배선을 바꾸기 전에 `go test -count=1 -run TestRepositoriesDoNotReachStore ./pkg/storage/postgres`를 실행한 출력이다. 로컬 경로가 든 `Error Trace` 줄은 뺐다.

```
--- FAIL: TestRepositoriesDoNotReachStore (0.00s)
    wiring_gate_test.go:31:
        	Error:      	Should be empty, but was [AddressRepo.blocks AddressRepo.execution ContractRepo.blocks]
        	Test:       	TestRepositoriesDoNotReachStore
        	Messages:   	fields that hold the Store
FAIL
```

## 확인 결과

| 확인 | 결과 |
| --- | --- |
| `go build ./...` | 통과 |
| `go vet ./pkg/storage/postgres ./pkg/app` | 통과 |
| 게이트 네 개와 `TestStoreMethodSetUnchanged` | 통과 |
| `TestTokenSettersDuringDescribe`, `-race -count=200`, `GOMAXPROCS=1` | 통과 |
| 같은 테스트, `-race -count=200`, 기본값 | 통과 |
| `pkg/storage/postgres` 전체, PostgreSQL, `-race` 1회 | 통과 (202초) |
| `pkg/app`의 토큰 이름, 토큰 메타데이터 테스트 4개, `-race`, Pebble과 PostgreSQL | 모두 통과 |
| `make test-postgres` | 4개 패키지 통과. 테스트 컨테이너와 볼륨은 남지 않았다 |
| `GOTOOLCHAIN=go1.26.8 make lint` | 0 issues |
| `make check-ast` | 새 위반 0건 |
| `python3 -B scripts/check_docs.py` | 오류 0건 |
| `make test-ci-short` (단독 실행) | 통과 |

`testdata/store-methods.txt`와 `allowedDirectPoolUses`는 바뀌지 않았다. 처음 실행한 Go 테스트는 샌드박스가 빌드 캐시를 막아 컴파일 전에 실패했고, 샌드박스 밖에서 다시 실행했다.

## 리뷰 뒤 고친 것

- `TestTokenLockNotHeldWhileFetching`이 닫힌 연결 풀을 쓴다. PostgreSQL 없이 돌아 기본 CI에서도 실행된다.
- 게이트가 `*Store`뿐 아니라 `Store` 값 복사도 잡는다.
- 필드 되돌리기, 잠금 제거, 잠금을 쥔 채 호출, 맵 복사 제거를 일부러 넣으면 테스트가 실패한다(`review-repository-wiring.md`).

## 설계와 다른 점

- `storage.KnownTokensConfigurer` 컴파일 시점 확인은 `wiring_gate_test.go`에 두었다. 어댑터가 Pebble 패키지를 import하지 않게 하기 위해서다. 그래서 `go build`가 아니라 테스트 빌드와 `go vet`에서 잡힌다.
- 게이트의 nil 검사는 코디네이터 내부의 실행 중 상태와 `TokenRepo.fetcher`를 제외한다. 둘 다 저장소를 연 뒤에 채워진다.
- 두 setter의 receiver가 `Pool4Coordinator`에서 `TokenRepo`로 바뀌었다. `Store`의 공개 메서드 집합은 같다.

## 확인하지 않은 것

- 게이트는 함수 값(클로저)이 `Store`를 잡고 있는 경우는 따라가지 않는다. 지금 저장소에는 함수 필드가 없다.
- `make test-race` 전체와 GitHub CI는 실행하지 않았다.
