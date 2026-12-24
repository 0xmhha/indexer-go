# 검토 38: 공유 실행의 panic 처리와 블록 범위의 끝

## 결론

통과다. 이 커밋을 막을 결함은 찾지 못했다. 정상 응답과 오류 응답, ctx 취소 확인은 그대로다.

## 확인한 것

- 바뀐 반복문은 `from`부터 `to`까지 읽는다. 범위가 한 블록이거나 `from > to`인 경우도 같다. `ctx.Err` 확인은 매 단계에 남아 있다.
- REST의 공유 실행에서 난 panic은 `internal error`가 되고 캐시하지 않는다. 직접 실행 경로는 전과 같이 요청 고루틴의 `Recoverer`가 처리한다.
- 작업자에서 난 panic은 재시도하지 않고 실패로 한 번 센다.
- `responseBlock`의 `guard`는 복구만 한다. circuit breaker, rate limit, 메트릭 계산은 바뀌지 않는다.
- 수정을 하나씩 되돌리면 해당 시험이 실패한다(8건 중 8건).

## 남긴 것 (낮음)

- `internal/rpcproxy/worker.go`: 처리기가 nil 응답을 돌려주는 경우는 전과 같이 다루지 않는다.
- `range_end_test.go`에서 반복문까지 가지 않던 경우 하나는 리뷰 뒤에 뺐다.
- REST 시험은 요청들이 실행 하나를 함께 썼는지는 단언하지 않는다.

## 검사

- `internal/api/rest`, `internal/rpcproxy`, `pkg/api`, `pkg/api/graphql`, `pkg/storage`의 시험이 통과했다.
- 새 시험 중 `rest`, `rpcproxy`, `graphql`의 것은 `-race -count=100`을 `GOMAXPROCS=1`과 기본값으로 통과했다.
- lint, `make check-ast`, `pkg/app`, PostgreSQL 시험은 실행하지 않았다.
