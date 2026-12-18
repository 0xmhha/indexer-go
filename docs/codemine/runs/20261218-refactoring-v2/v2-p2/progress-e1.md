# V2-P2-e1 진행 기록

## 브랜치와 커밋

- 브랜치: `refactor/token-transfers-model-receipts` (기준 `226c714`)
- `5d3f0c8` test: pin token transfers handler output
- `f1c9452` refactor: read model receipts in token transfers feature

## 특성화 증거

- `internal/features/token/handler_test.go`가 한 블록을 인덱싱하고 저장된 모든 키와 값을 hex로 `testdata/handle_block.golden`에 고정한다.
- 이 핸들러는 이벤트를 발행하지 않는다. 그래서 저장 내용만 고정한다.
- 블록에는 ERC-20 Transfer 3건(제거 표시된 1건 포함), ERC-721 Transfer 1건이 있다.
- 걸러져야 할 로그도 넣었다. 네이티브 코인 컨트랙트 로그, 데이터가 짧은 로그, 토픽이 2개·1개·0개인 로그, ERC-1155 TransferSingle, 토픽이 5개인 로그다.
- ERC-1155는 이 기능이 다루지 않는다. 시그니처가 달라 걸러지는 것을 고정했다.
- 골든은 `b.GethReceipts`를 읽는 옛 코드에서 먼저 만들었다(`5d3f0c8`). 이 커밋의 테스트는 `gethconv.ReceiptsToGeth`로 geth 영수증을 채운다.
- 제거 표시된 ERC-20 로그는 걸러지지 않고 저장된다. 옛 동작 그대로다.

## 변경

- `transfers.go`의 `HandleBlock`이 `b.GethReceipts` 대신 `b.Receipts`를 돈다.
- 판독 로직을 `ReadModelTransfer(*model.Log, excluded)`로 옮겼다.
- `ReadTransfer(*types.Log, excluded)`는 `gethconv.LogFromGeth`로 바꿔 `ReadModelTransfer`에 넘긴다. 공개 시그니처는 그대로다.
- 테스트는 모델 영수증만 채운다. 골든은 바뀌지 않았다.

## 필드 동치

핸들러가 로그에서 읽는 필드는 `Address`, `Topics`, `Data`, `TxHash`, `BlockNumber`, `Index`다. 시간은 `b.Model.Time`이고 그대로다. `LogToGeth`(`pkg/core/gethconv/gethconv.go`)는 9개 필드를 그대로 복사한다. 달라지는 필드는 없다.

## 남은 geth 타입

- `transfers.go`는 아직 `core/types`를 import한다. `ReadTransfer`의 공개 시그니처 때문이다.
- `ReadTransfer`의 운영 호출처는 `internal/features/agg/timeseries.go:161` 하나다. 거기서 `gethconv.LogToGeth(l)`로 변환해 넘긴다.
- agg는 이번 범위 밖이다. agg가 `ReadModelTransfer`로 바꾸면 `ReadTransfer`와 `types` import를 지울 수 있다. 후속 작업으로 남긴다.
- `GethReceipts` 참조는 이 패키지에 0건이다.

## 이탈

- 없다. `pkg/fetch`, `pkg/feature`는 건드리지 않았다.

## 검증 결과

- 옛 핸들러에 모델 영수증만 채운 블록을 주면 골든 테스트가 실패한다(저장 키가 스키마 키 1개뿐). 새 핸들러는 통과한다.
- `go build ./...`, `go vet ./...`, `GOTOOLCHAIN=go1.26.8 make lint`(0 issues): 통과
- `go test ./internal/features/token/... ./internal/features/agg/...`: 통과
- `TestGoldenKeyspace`, `TestGoldenKeyspaceStableNet`, `TestSchemaSnapshot`, `TestMethodsStayServed`: 통과
- `make test-chain CHAIN=arc`, `make test-chain CHAIN=stablenet`: EXIT=0
- `make test-ci-short`: EXIT=1. 호스트 부하로 `pkg/app`이 10분 제한을 넘겼고(`TestManagedStateProofFailureDoesNotComplete` 실행 중), `x/arc/ingress`의 `TestMaintenanceLiveRunDrainsAndResumesBothOwnedWorkers`가 `context deadline exceeded`로 실패했다.
- `x/arc/ingress`는 `internal/features/token`을 import하지 않는다(`go list -deps` 0건). 두 패키지만 다시 `-short`로 돌려 모두 통과했다(`pkg/app` 20분 제한, 499초).

## agg 후속 정리

- `internal/features/agg/timeseries.go`가 `token.ReadModelTransfer(l, excluded)`를 직접 호출한다. `gethconv` import는 다른 사용처가 없어 지웠다.
- 운영 호출처가 없어진 `ReadTransfer(*types.Log, ...)`를 지웠다. `TestReadTransfer`는 `model.Log`로 다시 썼고 케이스는 그대로다.
- `internal/features/token`에 `go-ethereum/core/types` import가 0건이다(테스트 포함).
- `go build ./...`, `go vet ./...`: 통과
- `GOTOOLCHAIN=go1.26.8 make lint`: 0 issues. 처음에는 다른 lint가 돌고 있어 실패했고 다시 실행해 통과했다.
- `go test ./internal/features/token/... ./internal/features/agg/...`: 통과
- `TestGoldenKeyspace`, `TestGoldenKeyspaceStableNet`, `TestSchemaSnapshot`, `TestMethodsStayServed`: 통과
- `make test-ci-short`는 이번에 돌리지 않았다.

## 리뷰 뒤 이름 정리

- 리뷰 지적에 따라 `ReadModelTransfer`를 `ReadTransfer(*model.Log, ...)`로 되돌렸다. 옛 함수가 없어져 `Model` 접미사가 구별해 주는 것이 없다. `transfers.go`의 주석과 `CLAUDE.md`의 agg 설명이 다시 맞는 이름을 가리킨다.
- 이 문서의 커밋 해시는 rebase 전 값이다.
