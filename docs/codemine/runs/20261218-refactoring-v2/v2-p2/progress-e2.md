# V2-P2-e2 진행 기록

## 브랜치와 커밋

- 브랜치: `refactor/systemcontracts-model-receipts` (기준 `5a986be`)
- `ba1415d` test: pin system contracts handler output
- `e464df7` refactor: read model receipts in system contracts feature

## 특성화 증거

- `x/stablenet/features/systemcontracts/handler_test.go`가 한 블록을 인덱싱한다.
- 블록에는 Mint, MemberAdded, MemberRemoved, 제거된 Burn 로그가 있다.
- 다른 컨트랙트 로그, 토픽 없는 로그, 디코딩 실패 로그, 토픽이 모자란 로그도 넣었다.
- 저장된 모든 키와 값, 발행된 이벤트를 `testdata/handle_block.golden`에 고정했다.
- 골든은 `b.GethReceipts`를 읽는 옛 코드에서 먼저 만들었다(`ba1415d`).
- 전환 뒤에는 모델 영수증만 채운 블록으로 같은 골든을 비교한다. 골든은 바뀌지 않았다.

## 변경

- `x/stablenet/systemcontracts/parser.go`: 입력 타입을 `*types.Log`에서 `*model.Log`로 바꿨다.
- `x/stablenet/systemcontracts/parser_test.go`: 같은 타입 치환만 했다.
- `x/stablenet/features/systemcontracts/systemcontracts.go`: `b.GethReceipts`를 `b.Receipts`로 바꿨다.
- 두 패키지에 `GethReceipts` 참조가 0건이다.
- `Removed` 로그는 이전처럼 걸러 내지 않고 그대로 처리한다(동작 보존).

## 실행한 명령과 결과

- `go test ./x/stablenet/systemcontracts/... ./x/stablenet/features/systemcontracts/`: 통과
- `go build ./...`: 통과
- `go vet ./...`: 통과
- `GOTOOLCHAIN=go1.26.8 make lint`: 0 issues
- `make test-ci-short`: EXIT=0
- `make test-chain CHAIN=stablenet`: EXIT=0

## 이탈

- 없다. `pkg/fetch`와 지정 범위 밖 파일은 건드리지 않았다.
