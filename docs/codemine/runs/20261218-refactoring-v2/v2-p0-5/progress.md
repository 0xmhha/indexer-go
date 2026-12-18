# V2-P0-5 progress

## 요약

- 브랜치: `fix/ingest-commitment-integrity` (main 57dfb0e 기준, push하지 않았다).
- 커밋먼트 검증(TxRoot, ReceiptRoot, Bloom, GasUsed) 항목은 사용자 결정으로 이 작업에서 뺐다. 리팩토링 뒤에 구조를 정리해 설계하는 별도 작업으로 옮긴다. 코드와 시험은 브랜치에 없다(`git diff main...HEAD`에서 `VerifyReceipts`, `verifyTxRoot`, `WithCommitmentVerification`, `ErrCommitmentMismatch` 0건).
- 이름과 달리 브랜치명은 커밋먼트를 가리키지만 내용에는 없다. 필요하면 PR 전에 바꾼다.

## 커밋

| 커밋 | 내용 |
| --- | --- |
| b96c0d9 | `fix: bound-check variable fields in system contract codec` |
| 47c0d99 | `fix: look up wbft extra by hash through the block reader` |
| c561f36 | `test: cover wbft lookup by hash end to end` |
| 0b30cf4 | `fix: record creation input size as contract bytecode size` (골든 3줄 포함) |
| 4e788d8 | `fix: reject out-of-range block numbers when decoding` |
| 524b663 | `docs: describe contract creation bytecodeSize semantics` |

## 끝낸 항목

### 코덱 경계 (3.5)

- RED: `TestDecodersNeverPanicOnTruncation/proposal`, `panic: runtime error: index out of range [163] with length 158`.
- 수정: 비공개 `reader` 커서(`fixed`, `u8/u32/u64`, `lenPrefixed`)로 세 디코더를 다시 썼다. 길이 필드는 `uint64`로 남은 길이와 비교한 뒤에만 `int`로 바꾼다. 인코딩 형식은 그대로다.
- GREEN: `go test -race ./x/stablenet/systemcontracts` 통과. 접두 절단, 거대 길이(`^0`, `1<<63`, `1<<32`, 남은+1), 정상 왕복, 후행 데이터 허용, fuzz 시드 시험이 들어 있다.
- 거대 길이 시험의 개별 RED 출력은 남기지 못했다. 절단 시험이 먼저 패닉으로 실패해 그 출력만 확인했다.

### WBFT 해시 조회 (3.3)

- RED(단위): `TestGetWBFTBlockExtraByHashUsesBlockReader`, `Received unexpected error: not found`.
- RED(PostgreSQL 실물): 옛 `store.go`로 `scripts/test-postgres.sh -run TestWBFTExtraByHash ./x/stablenet/bundle`를 돌리면 `block 1 by hash` 오류로 실패했다.
- 수정: `GetBlockByHash`로 번호를 구해 `GetWBFTBlockExtra`를 부른다. `storage.BlockHashIndexKey`와 `DecodeUint64` 사용을 이 함수에서 지웠다(`storage` import는 다른 함수가 쓴다).
- GREEN: 단위 통과, Pebble e2e 통과, PostgreSQL e2e `TestWBFTExtraByHashMatchesNumber` PASS(`-v`, 0.73s, Skip 아님).

### BytecodeSize (3.4)

- RED: `TestCreationRecordsInputLengthAsBytecodeSize`, `expected: 4096 actual: 20`.
- 수정: `len(tx.Input)`. `port.ContractCreation.BytecodeSize` 주석을 바로잡았다.
- 골든 변경(계획이 허용한 버그 수정): `pkg/app/testdata/golden/keyspace.txt` 2줄, `keyspace-stablenet.txt` 1줄. 바뀐 것은 `/data/contract/creation/<addr>`의 값 길이(263→262)와 해시뿐이다. 값 안의 `bytecodeSize`가 `20`에서 시나리오 init code 길이(한 자리 수)로 바뀌어 JSON이 한 글자 짧아졌다. 다른 줄은 바뀌지 않았다. API 스키마 스냅샷은 그대로다.
- 문서: `docs/API.md`에 의미와 재색인 필요를 적었다(별도 커밋).

### 블록 번호 (3.2)

- RED: `TestDecodeBlockRejectsOversizedNumber`(해시 검사 켬/끔)와 `TestDecodeBlockRLPRejectsOversizedNumber`, `Expected error ... but got nil`. 해시 검사를 켠 경우는 `ErrHashMismatch`가 먼저 나와 실패했다.
- `TestDecodeBlockRejectsMissingNumber`(번호 없음, null)는 처음부터 통과했다. 회귀 시험으로 분류한다. 설계서의 nil 패닉 주장은 Not confirmed다. go-ethereum 헤더 디코더가 이미 거부한다.
- 수정: `headerNumber`로 검사를 모아 `header.go` 두 곳, `DecodeBlock`, `DecodeBlockRLP`에 적용했다. `ErrInvalidHeaderNumber`를 새로 두었다. `DecodeBlock`은 해시 검증 전에 확인한다.
- GREEN: `go test ./pkg/chains/...` 통과.

## 뺀 항목

- 커밋먼트 검증(체크리스트의 "커밋먼트 검증" 절 전체, 마무리의 `docs/CHAIN_CUSTOMIZATION.md` 항목, `TestForgedReceiptBlockIsNotCommitted`): 사용자 결정으로 제외했다. 작업 중이던 초안(`commitments.go`, `commitments_test.go`)은 커밋하지 않았고 저장소 밖 스크래치 폴더(`/private/tmp/claude-501/s/141492446718/scratchpad/p0-5-commitments-wip/`)로 옮겼다. 후속 설계에서 참고할 수 있다. 초안은 RED 단계(시험이 단언에서 실패)까지만 갔고 구현은 없다.
- 후속 설계 때 알아둘 점(초안 작성 중 확인): 모델이 영수증의 post-state root를 저장하지 않아 Byzantium 이전 영수증의 root는 검증할 수 없다. `decodeTx`/`decodeTxs`는 `decode_bench_test.go`가 두 값 반환으로 호출한다.

## 실행한 명령

| 명령 | 결과 |
| --- | --- |
| `go build ./...` | 통과 |
| `go vet` (chains, x/stablenet, address, core) | 통과 |
| `go test -short ./pkg/chains/... ./x/stablenet/... ./internal/features/address/... ./pkg/core/...` | 모두 ok |
| `go test -race ./x/stablenet/systemcontracts` | ok |
| `go test ./pkg/app -run 'TestGolden\|TestAPISnapshot\|TestSchema\|TestPostgresMatches'` | ok (골든 갱신 뒤) |
| `GOTOOLCHAIN=go1.26.8 make lint` | 0 issues |
| `make test-ci-short` | exit 0, FAIL 없음 |
| `scripts/test-postgres.sh ./x/stablenet/bundle` | ok |

- 샌드박스 안에서는 go 캐시 잠금 때문에 `dangerouslyDisableSandbox`로 실행했다.
- `postgres:16-alpine` 이미지가 로컬에 없어 `docker pull`로 받았다(스크립트가 실행 중 받음). 컨테이너와 볼륨은 스크립트가 지웠다.
- `make test-postgres` 전체(`pkg/app`, `pkg/api` 포함)는 돌리지 않았다. 범위를 `./x/stablenet/bundle`로 좁혔고, `TestPostgresMatchesPebble`은 PostgreSQL 위에서 실행하지 않았다(Pebble 드라이버로 위 `pkg/app` 시험만 돌림).
- `make test-chain CHAIN=stablenet|arc`, `make test-examples`는 따로 돌리지 않았다. `make test-ci-short`가 포함하는 범위만 통과를 확인했다.
- `go.mod`, `go.sum` diff 0줄. live RPC opt-in 시험은 돌리지 않았다. `strict_decoding`은 코드에 없다.
- `betterleaks`는 커밋하는 동안 돌리지 않았다. push 전에 `betterleaks git . --pre-commit --staged`와 히스토리 스캔이 필요하다.

## 열린 문제

- 브랜치명이 뺀 항목을 가리킨다. PR 전에 바꾸는 편이 낫다.
- `TestPostgresMatchesPebble`과 `pkg/app` 전체의 PostgreSQL 실행은 오케스트레이터가 `make test-postgres`로 돌려야 한다. 골든이 PostgreSQL 덤프와 같은 값을 쓰는지 거기서 확인된다.
