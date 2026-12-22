# V2-P0-2 후속: 불변 변수 값의 일관성, 진행 기록

계획: [plan-immutable-values](plan-immutable-values.md)

## 바꾼 것

- `internal/verifier/verifier.go`: 가린 코드가 같은 뒤에 `immutablesAgree`로 변수마다 모든 위치의 값을 비교한다. 다르면 이유를 담은 불일치다.
- `docs/CONFIG.md`: 규칙을 한 줄 더했다.

## RED

구현 전에 새 테스트를 실행했다. 마지막 바이트가 다른 경우와 한 자리만 0인 경우가 통과해 실패했다. 나머지 네 경우는 구현 전에도 기대대로였다.

## GREEN

- `go test -race -count=1` `./internal/verifier ./internal/compiler ./internal/api/etherscan ./pkg/api/graphql`: 통과.
- `go vet ./internal/verifier`, `gofmt`, `python3 -B scripts/check_docs.py`: 문제 없음.
- 실제 배포 코드: solc 5개 버전의 15개 조합을 go-ethereum EVM의 생성자 실행으로 배포해 비교했다. 15개 모두 통과했다. 위치가 둘 이상인 변수에서 한 자리의 마지막 바이트를 바꾼 341개는 모두 거절됐다.

## 확인하지 않은 것

- 위 다섯 버전이 아닌 solc.
- 실제 노드에 배포된 컨트랙트.
- PostgreSQL. 저장 형식을 바꾸지 않았다.
