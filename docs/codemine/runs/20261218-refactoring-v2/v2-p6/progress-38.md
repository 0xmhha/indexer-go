# 진행 기록 38: 공유 실행의 panic 처리와 블록 범위의 끝

## 결론

여러 요청이 함께 쓰는 고루틴에서 panic이 나면 그 요청들의 오류로 답한다. 블록 범위의 끝이 가장 큰 높이여도 범위를 한 번만 읽는다. 정상 응답은 바뀌지 않는다.

## 바꾼 것

- REST가 여러 요청을 한 번의 실행으로 합칠 때, 실행 중 panic은 기다리던 모든 요청에 HTTP 500 `internal error`로 답한다. 원인과 stack은 로그에 한 번 남긴다. 결과는 캐시하지 않는다.
- RPC 프록시의 작업자와 최신 블록 번호 조회도 같은 방식으로 바꿨다. panic이 난 작업은 재시도하지 않는다.
- GraphQL `transactions`, `logs`와 Pebble의 블록, 로그 범위 읽기는 끝 높이를 읽은 뒤 멈춘다.
- `blocksRange`의 100블록 상한은 범위의 크기가 아니라 두 높이의 차이로 비교한다. 문서에 적힌 상한 그대로다.

## 살펴보고 바꾸지 않은 것

- `internal/storage/history`와 WBFT 통계의 반복문은 이미 끝 높이에서 멈춘다.
- fee delegation 통계와 `blocksRange`의 반복문은 끝을 최신 블록으로 먼저 줄인다.

## 검사

- 새 시험은 고치기 전 코드에서 panic이 나거나 제한 시간 안에 끝나지 않는다.
- `internal/api/rest`, `internal/rpcproxy`, `pkg/api`, `pkg/api/graphql`의 `-race`가 통과했다.
