# V2-P3A 진행 기록 (P3A-6)

브랜치 `refactor/postgres-store-p3a-6`. 범위는 `pkg/storage/postgres`와 이 문서뿐이다. P3A-7 이후는 시작하지 않았다.

## 한 일

- `AARepo`를 만들었다. `*Pool4Coordinator`만 임베딩하고 자기 필드는 없다. 선언은 `userop.go` 끝에 둔다.
- `ContractRepo`를 만들었다. 같은 모양이다. 선언은 `contracts.go` 끝에 둔다.
- `userop.go`, `setcode.go`, `module.go`의 `*Store` 메서드를 `*AARepo`로 바꿨다.
- `contracts.go`의 메서드를 `*ContractRepo`로 바꿨다. 예외는 아래 `Search` 하나다.
- `Store`가 두 저장소를 임베딩한다. `newStore`는 코디네이터 하나를 만들어 모든 저장소에 같은 포인터를 준다.
- `count`는 이미 `*Pool4Coordinator`에 있었다(P3A-3 이전부터). 호출문을 고칠 필요가 없었다.

## 남긴 것

`Search`는 `*Store`에 남겼다. 본문이 `port.RunSearch(ctx, s, ...)`를 부르는데, `port.SearchSource`는 `GetBlock` 같은 다른 저장소의 메서드를 요구한다. 수신자를 `*ContractRepo`로 바꾸면 컴파일이 실패한다.

```
contracts.go:174:29: cannot use s (variable of type *ContractRepo) as port.SearchSource value in argument to port.RunSearch: *ContractRepo does not implement port.SearchSource (missing method GetBlock)
```

본문을 바꾸지 않으려고 그대로 뒀다. 블록 저장소가 분리되는 단계에서 소비 쪽 인터페이스로 옮긴다. `Search`가 쓰는 `CountAddressTransactions`는 `*ContractRepo`로 옮겼고, 임베딩 승격으로 `Store`에서 그대로 보인다.

## 본문 변경

메서드 본문 변경은 0줄이다. 선언부에서 바뀐 것은 아래 한 곳이다.

```diff
-func getRecordOr[T any](ctx context.Context, s *Store, table string, ...
+func getRecordOr[T any](ctx context.Context, s *AARepo, table string, ...
-func listRecords[T any](ctx context.Context, s *Store, table string, ...
+func listRecords[T any](ctx context.Context, s *AARepo, table string, ...
```

두 도우미는 `userop.go`의 AA 메서드만 부르고 `s.q`와 `s.pool` 계열만 쓴다.

## 계획과 다른 점

- 같은 이름의 메서드가 저장소 사이에 없어 모호한 선택자는 생기지 않았다. `TestStoreMethodSetUnchanged`가 수정 없이 통과한다.
- `TestRepositoriesDoNotTouchPool` 표는 바꾸지 않았다. `.pool` 직접 사용 개수가 그대로다.

## 게이트

변경 전과 후 모두 일회용 컨테이너(`scripts/test-postgres.sh`)에서 돌렸다.

| 명령 | 변경 전 | 변경 후 |
| --- | --- | --- |
| `test-postgres.sh ./pkg/storage/postgres ./pkg/app -run '^(TestPortContracts\|TestPostgresMatchesPebble)$' -v` | PASS 386개 | PASS 386개, FAIL 0 |

`TestPortContracts`의 UserOpIndex, SetCodeIndex, ModuleIndex, ABI, Search, ContractVerification 하위 테스트와 `TestPostgresMatchesPebble`(evm, stablenet)이 모두 포함된다.

| 명령 | 결과 |
| --- | --- |
| `go build ./...`, `go vet ./pkg/storage/...` | 통과 |
| `GOTOOLCHAIN=go1.26.8 make lint` | 0 issues |
| `TestStoreMethodSetUnchanged`, `TestRepositoriesDoNotTouchPool` | 수정 없이 통과 |

## 돌리지 않은 것

- 동시성 코드를 바꾸지 않아 race 게이트는 돌리지 않았다. 머지 전 CI에서 확인해야 한다.
- 골든 파일과 `scripts/ci_postgres_smoke.py`는 돌리지 않았다.
