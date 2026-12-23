# P6-28 offset의 GraphQL 복잡도 반영

## 설계

- offset을 준 목록 필드는 `ceil(offset / 50)`을 더한다(`offsetRowsPerCost`). 필드가 나올 때마다 더한다. 바깥 목록의 행 수는 곱하고 자기 page 크기는 곱하지 않는다.
- offset은 `offset_limit.go`의 `offsetWalker`로 읽는다. 상한 검사와 비용 계산이 방문 함수만 다르게 쓴다. page 크기의 1,000 절단은 적용하지 않는다. 합은 `MaxInt32`에서 포화한다.
- `pagination.after`가 비어 있지 않고 저장소에 cursor를 넘기는 목록(`cursorLists`)이면 더하지 않는다.
- `blocks`는 offset으로 블록 번호를 계산하므로 더하지 않는다.
- 응답 순서: depth, offset을 뺀 복잡도, offset 상한, offset을 더한 복잡도 순이다. 앞의 셋은 이전 응답과 같다. 앞의 둘에서 거절하면 offset을 읽지 않는다.
- 변수 값은 요청당 한 번 읽는다(`requestVariables`). operation의 기본값만 operation마다 읽는다. 시험은 읽은 값의 수를 센다.
- REST는 `Handler.Execute`를 쓰고 `checkDocumentLimits`를 거치지 않는다. `offset`은 `max_offset`, `limit`은 100까지이고 요청당 목록은 하나다.

## 계획과 다른 점

- 체인 확장의 `feePayerTransactions`는 `after`를 받지만 구현이 offset만큼 걷는다. 그래서 `cursorLists`에 없고 더하는 것이 맞다. `port.Page`의 계약과 다른 점은 이 변경 전부터 있다.
- `dynamicContractEvents`와 범위를 준 `transactions`, `logs`는 메모리에서 자르지만 같은 규칙으로 더한다.
- checklist에는 이 항목이 없어 표시한 항목이 없다.

## RED

구현 전 실패 출력(발췌):

```
--- FAIL: TestQueryCostOffset/not_clamped_to_the_page_cap   expected: 202  actual: 2
--- FAIL: TestQueryCostOffset/saturates                     expected: 2147483647  actual: 4
--- FAIL: TestPaginatedFieldsAreClassified                  classify installedModules
```

## frontend 문서

137개 문서를 offset 10,000, limit 100으로 계산했다. 최댓값은 2,401(`GetTransactionsByAddressRelay`)이다. 5,000을 넘는 문서는 없다. page 번호로 읽는 목록은 200씩 늘고 `GetBlocks`는 그대로다. 유효하지 않다고 알려진 문서도 계산에 포함했다.

## 계수

50개당 1은 블록을 decode하며 건너뛰는 목록(블록 범위가 없는 `transactions`, `logs`)에 맞춘 값이다. 저장소 index만 걷는 목록에는 비싸게 매긴 셈이지만, 목록마다 계수를 따로 두지 않는다.

## 검사 결과

- `gofmt -l`, `go build ./...`, `go vet ./...` 통과
- `go test -race -count=1 ./pkg/api/graphql ./internal/api/rest` 통과
- `go test ./pkg/chains -count=1` 통과
- `go test ./pkg/app -count=1 -run 'Frontend|APISnapshot|Snapshot|REST|Rest|Offset|Limit'` 통과
- `make lint` 0건, `make check-ast` 새 위반 0건, `check_docs.py`, `git diff --check` 통과

## 확인하지 않은 것

- PostgreSQL에서의 시간 측정과 `make test-postgres`
- 새 동시성 코드는 없어 200회 반복 검사는 하지 않았다
- `pkg/app` 전체 테스트
