# V2-P2-e3 진행 기록

## 변경

- `x/stablenet/consensus/parser.go`에 `ParseWBFTExtraBytes(extra, number, time, hash)`를 추가했다.
- `ParseWBFTExtra(*types.Header)`는 시그니처를 유지하고 새 함수에 위임한다. nil 헤더와 빈 extra의 오류 문구도 그대로다.
- `x/stablenet/features/wbft/wbft.go`는 `b.Model.Extra`, `Number`, `Time`, `Hash`를 넘긴다. `b.Geth` 참조는 0건이다.
- 옛 코드는 geth 헤더로 해시를 다시 계산한 뒤 `b.Model.Hash`로 덮어썼다. 이제 처음부터 모델 해시를 받으므로 덮어쓰기를 지웠다. 결과는 같다.

## 모델 필드 동치

파서가 읽는 헤더 필드는 `Extra`, `Number`, `Time`, 해시다. 모델 `Block`에 모두 있다(`pkg/core/model/model.go`). 모델에 빠진 필드는 없다.

## 증거

- `TestParseWBFTExtraBytesMatchesHeader`: 기존 특성화 표 8건(오류 포함)에서 두 함수의 결과가 같다.
- 기존 `TestParseWBFTExtraCharacterization`와 `x/stablenet/features/wbft` 테스트는 수정 없이 통과한다.
- 골든(`TestGoldenKeyspaceStableNet`, `TestGoldenKeyspace`)은 파일 변경 없이 통과한다.

## 검증

- `go build ./...`, `go vet ./x/stablenet/...`: 통과
- `GOTOOLCHAIN=go1.26.8 make lint`: 0 issues
- `go test ./x/stablenet/... ./pkg/chains/...`: 통과
- `pkg/app -run 'TestGolden|StableNet|Wbft|WBFT|TestSchemaSnapshot'`: 통과(SKIP 2건은 기존 조건부 건너뜀)
- 새 동시성 코드는 없어 race 반복은 돌리지 않았다.
- `make test-ci-short`는 돌리지 않았다.
