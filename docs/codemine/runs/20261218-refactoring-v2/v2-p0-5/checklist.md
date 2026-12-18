# V2-P0-5 checklist

항목 하나가 커밋 하나 크기다. 커밋은 영어 Conventional Commits로 쓴다.
RED 시험을 먼저 쓰고 실제로 실패하는 출력을 `progress.md`에 붙인 뒤 수정한다.
시험이 컴파일되지 않아 실패한 것은 RED로 세지 않는다. 먼저 빈 구현으로 컴파일을 맞춘 뒤 단언 실패를 확인한다.

## 코덱 경계

- [ ] 접두 절단, 거대한 길이 필드, 정상 왕복 시험과 fuzz 시드를 쓰고 패닉 RED를 확인한다.
- [ ] `reader` 커서를 구현하고 `DecodeProposal`, `DecodeValidatorChangeEvent`, `DecodeMemberChangeEvent`를 다시 쓴다. 인코딩 형식은 그대로다. (`fix: bound-check variable fields in system contract codec`)
- [ ] 후행 데이터를 허용하는 현행 동작을 시험으로 고정한다.

## WBFT 해시 조회

- [ ] `Backend` 가짜 구현으로 PostgreSQL 모양을 만들어 RED를 확인한다.
- [ ] `GetWBFTBlockExtraByHash`가 `GetBlockByHash`를 쓰게 고치고 Pebble 내부 키 import를 지운다. (`fix: look up wbft extra by hash through the block reader`)
- [ ] `x/stablenet/bundle/e2e_test.go`에 해시 조회 e2e를 더하고 `make test-postgres`에서 Skip 없이 통과하는지 확인한다.

## BytecodeSize

- [ ] 4,096바이트 입력 시험을 쓰고 RED(20)를 확인한다.
- [ ] `len(tx.Input)`로 고치고 `ContractCreation.BytecodeSize` doc comment를 바로잡는다. (`fix: record creation input size as contract bytecode size`)
- [ ] `TestGolden*`와 `porttest`가 바뀌지 않았는지 확인한다. 값이 골든에 있으면 멈추고 보고한다.
- [ ] API 문서에 의미를 한 줄로 적고, 기존 DB는 재색인이 필요함을 적는다. 문서만 바꾸는 커밋으로 분리한다.

## 블록 번호

- [ ] 큰 번호(JSON과 RLP), 번호 없음 시험을 쓰고 RED 또는 이미 통과함을 기록한다.
- [ ] `headerNumber` 함수로 검사를 모으고 `DecodeBlock`, `DecodeBlockRLP`에 적용한다. (`fix: reject out-of-range block numbers when decoding`)

## 커밋먼트 검증

- [ ] `pkg/chains/evm/commitments_test.go`의 순수 함수 시험 셋을 쓰고 RED를 확인한다.
- [ ] `verifyTxRoot`, `VerifyReceipts`, `ErrCommitmentMismatch`를 구현한다. (`feat: add block commitment checks for decoded rpc data`)
- [ ] `decodeTx`가 표준 유형의 `*types.Transaction`을 반환하게 하고 `DecodeBlock`에서 TxRoot와 빈 블록을 검사한다. 비표준과 `Opaque`는 TxRoot를 건너뛴다.
- [ ] 병렬(32개 이상)과 직렬 디코딩 결과가 같은 시험을 쓰고 `go test -race`로 돌린다.
- [ ] `chains.CommitmentVerifier` 인터페이스와 `evm.Profile` 구현, `WithCommitmentVerification` 옵션을 추가한다.
- [ ] `pkg/source/rpc/commitment_test.go`의 위조 시험 셋(로그 주입, Bloom, GasUsed)을 쓰고 RED를 확인한다.
- [ ] `checkReceipts`에서 선택 인터페이스로 검증한다. 영수증을 받는 호출 두 곳이 같은 함수를 거치는지 확인한다. (`fix: verify receipts against the block header in the rpc source`)
- [ ] `TestSourceAcceptsHonestNode`로 testchain의 모든 시나리오 블록이 통과하는지 확인한다.
- [ ] `TestForgedReceiptBlockIsNotCommitted`로 커서 불변과 DB 오염 0건을 확인한다.
- [ ] `make test-chain CHAIN=stablenet`, `make test-chain CHAIN=arc`, `examples/chainprofile`의 시험이 통과하는지 확인한다(`make test-examples`).

## 마무리

- [ ] `make test-postgres`를 돌려 `TestPostgresMatchesPebble`과 새 e2e가 통과하는지 확인한다. 출력에서 Skip을 센다.
- [ ] `go build ./... && go vet ./... && GOTOOLCHAIN=go1.26.8 make lint && make test-ci-short`를 돌린다.
- [ ] `docs/CHAIN_CUSTOMIZATION.md`에 커밋먼트 검증과 옵션 탈출구를 적는다. 문서만 바꾸는 커밋으로 분리한다.
- [ ] `go.mod`, `go.sum` diff가 0줄인지 확인한다. `strict_decoding`이 코드에 없는지 확인한다.
- [ ] live RPC opt-in 시험을 돌리지 않았다는 사실과, 사용자가 직접 돌릴지 정해야 한다는 점을 `progress.md`에 적는다.
- [ ] 스테이징 전에 `betterleaks git . --pre-commit --staged`를 돌린다. 파일은 경로를 지정해 추가한다.
