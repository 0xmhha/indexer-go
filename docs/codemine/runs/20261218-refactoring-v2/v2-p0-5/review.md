# V2-P0-5 review

검토자는 구현 서브에이전트와 다른 독립 검토 서브에이전트다. 구현 보고(`progress.md`)를 믿지 않고 코드와 실행 결과로 확인했다.

- 대상: 브랜치 `fix/ingest-commitment-integrity`, `main` 57dfb0e 기준 커밋 7개(b96c0d9 ~ 99639f6).
- 기준 문서: [plan.md](plan.md), [checklist.md](checklist.md), [README](../README.md)의 2026-12-18 결정, 검증서 3장 Phase 0 행, 5.1 SEC-08, 6장.
- 범위: README 결정에 따라 커밋먼트 검증(plan 3.1)은 V2-POST-1로 옮겼다. 이 검토는 3.2~3.5 네 항목만 판정한다.

## 1. 판정 요약

| 항목 | plan 절 | 판정 |
| --- | --- | --- |
| systemcontracts 코덱 경계 | 3.5 | OK |
| WBFT extra 해시 조회(PostgreSQL) | 3.3 | OK |
| `BytecodeSize` | 3.4 | OK (문서 주석 1곳 수정 권장, 절차 이탈 1건 기록) |
| 블록 번호 범위 | 3.2 | OK |
| 커밋먼트 검증 코드 잔존 여부 | 3.1 (제외) | 잔존 없음 |

차단 결함은 없다. 고칠 것은 7장의 사소한 문서 주석 하나다. 범위 밖 동일 결함 하나를 8장에 따로 적는다.

## 2. 코덱 경계 (3.5)

구현은 plan과 맞고 최소 변경이다.

- 비공개 커서 `reader`가 `x/stablenet/systemcontracts/codec.go:24-77`에 있다. `fixed`(`:31-42`)는 `n > len(r.data)-r.off`를 먼저 보고 자른다. `lenPrefixed`(`:67-77`)는 길이를 `uint64` 그대로 남은 길이와 비교한 뒤에만 `int`로 바꾼다. 그래서 `1<<63` 이상이 음수 `int`가 되는 경로가 없다.
- `//nolint:gosec`(`:76`)의 근거는 바로 위 비교다. 근거가 맞다.
- 세 디코더가 커서로 다시 쓰였다. `DecodeProposal`(`:268-307`), `DecodeValidatorChangeEvent`(`:444-469`), `DecodeMemberChangeEvent`(`:536-564`)다. 가변 필드 뒤의 고정 필드와 플래그 바이트도 모두 커서를 거친다.
- `CallData`는 길이 검사를 통과한 슬라이스를 `append`로 복사한다. 남은 입력보다 큰 할당이 생기지 않는다.
- plan은 메서드마다 `error`를 돌려주는 모양을 적었다. 구현은 첫 오류를 `r.err`에 담아 두고 끝에서 한 번 확인한다. 오류를 놓치는 경로가 없으므로 같은 효과로 본다. 세 디코더 모두 마지막에 `r.err`를 확인한다(`:303-305`, `:465-467`, `:560-562`).
- 인코딩 형식은 그대로다. 인코더 diff가 없다.
- 행위 변화를 따로 확인했다. 길이 0인 `ProposalID`, `MemberVersion`은 전과 같이 0인 `*big.Int`다(`SetBytes(nil)`). 빈 `CallData`는 전과 같이 `nil`이다. 후행 데이터 허용은 `TestDecodersAcceptTrailingData`로 고정했다.
- 오류 문구는 `invalid proposalID length: N`에서 `invalid length: proposalID length N exceeds remaining M bytes`로 바뀌었다. 문구에 의존하는 호출자는 없다(`store.go:143,659,904,931,975`는 `%w`로 감싸 반환만 한다).
- 같은 패키지의 다른 디코더(`DecodeMintEvent` 등)는 RLP라 해당하지 않는다.

RED 재현: `main`의 `codec.go`로 되돌리고 돌렸다. `TestDecodersNeverPanicOnTruncation/proposal`과 `TestDecodersRejectHugeLengthFields`가 `should not panic`으로 실패했다. 후자의 패닉 값은 `slice bounds out of range [0:67]`이다. 복원 뒤 통과한다.

- 참고: 절단 시험의 RED는 `proposal` 하위 시험에서만 났다. 옛 validator, member 디코더는 자른 입력에는 이미 길이를 검사했고, 거대 길이 입력에서만 패닉했다. 시험 설계에는 문제가 없다.

## 3. WBFT extra 해시 조회 (3.3)

구현은 plan과 맞다.

- `x/stablenet/consensus/store.go:98-110`이 `s.db.GetBlockByHash`로 블록을 찾고 그 `Number`로 `GetWBFTBlockExtra`를 부른다. `Backend`(`:22-25`)가 이미 `port.BlockReader`를 포함하므로 인터페이스 변경이 없다.
- `ErrNotFound`는 `port.ErrNotFound`로 그대로 돌려주고, 그 밖의 오류는 `%w`로 감싼다(`:103-107`).
- 이 함수에서 Pebble 내부 키 `storage.BlockHashIndexKey` 사용이 사라졌다. `storage` import는 남는다. 같은 파일의 `:130`, `:353`이 자기 키 값 인코딩에 `storage.DecodeUint64`/`EncodeUint64`를 쓰기 때문이다. 이 둘은 `port.KV`에 쓰는 자기 값이라 PostgreSQL에서도 동작한다.
- 다른 호출 지점을 찾았다. `GetWBFTBlockExtraByHash` 구현은 이 하나뿐이고, 호출자는 GraphQL(`api/resolvers_wbft.go:66`)과 JSON-RPC(`api/jsonrpc.go:89`)다. `x/`, `internal/features`, `pkg/features`에서 `storage.*Key(` 직접 사용은 더 없다.
- 행위 차이: Pebble에서는 해시 인덱스 대신 블록 전체를 디코딩해 읽는다. API 조회 한 건당 비용이 조금 늘지만 정합성 영향은 없다. reorg 때 Pebble은 해시 인덱스를 지우고(`pkg/storage/pebble_blocks.go:80`) PostgreSQL은 블록 행을 되돌리므로, 고아 블록 해시는 두 드라이버 모두 `ErrNotFound`다.
- 시험: 단위 `store_byhash_test.go`가 PostgreSQL 모양의 가짜 `Backend`를 쓴다. e2e `x/stablenet/bundle/e2e_test.go:81-106`은 두 드라이버에서 높이 1부터 head-1까지 번호 조회와 해시 조회가 같은지, 모르는 해시가 `port.ErrNotFound`인지 본다.

RED 재현: `main`의 `store.go`로 되돌리자 `TestGetWBFTBlockExtraByHashUsesBlockReader`가 `Received unexpected error: not found`로 실패했다. 복원 뒤 통과한다. PostgreSQL 위 e2e는 validation.md에서 HEAD로 실행했다. 옛 코드로 PostgreSQL e2e RED를 다시 내지는 않았다(구현 보고만 있다).

## 4. BytecodeSize (3.4)

코드 수정은 맞고 최소다.

- `internal/features/address/address.go:81`이 `len(tx.Input)`을 쓴다. 이 줄은 `tx.To == nil`이고 영수증이 성공이며 `ContractAddress`가 0이 아닐 때만 실행된다(`:73`). 그래서 init code 길이가 맞는 값이다.
- `port.ContractCreation.BytecodeSize` 주석이 바뀌었다(`pkg/core/port/address_index.go:17`). JSON 이름과 타입은 그대로다.
- 다른 계산 지점이 없다. 저장소 전체에서 `BytecodeSize`를 만드는 곳은 이 한 줄이고, 나머지는 저장(`pkg/storage/postgres/address.go:58,73`), 노출(`resolvers_address.go:790`, `methods_address.go:530`), `porttest` 고정값이다.
- `docs/API.md:121`에 의미와 재색인 필요를 적었다. plan 3.4 요구와 맞다.
- PostgreSQL 열은 `integer`다(`migrations/0002_address_tokens.sql:11`). 트랜잭션 입력이 2 GiB를 넘을 수 없으므로 좁힘 문제는 없다.

### 골든 변경

바뀐 골든은 세 줄뿐이고, 원인은 `address.go` 하나다. 다음처럼 확인했다.

1. `git diff main...HEAD -- pkg/app/testdata/golden`은 `keyspace.txt` 2줄, `keyspace-stablenet.txt` 1줄이다. 모두 `/data/contract/creation/<addr>`이고 값 길이가 263에서 262로 줄었다.
2. HEAD 트리에서 `address.go`만 `main` 것으로 되돌리고 `TestGoldenKeyspace`, `TestGoldenKeyspaceStableNet`을 돌렸다. 정확히 그 세 줄만 다르다고 실패했다.
3. 같은 상태에서 `-update`로 골든을 다시 쓰자 `git diff main -- pkg/app/testdata/golden`이 0줄이었다. 즉 다른 커밋(코덱, WBFT, 블록 번호)은 골든에 영향이 없다. 확인 뒤 두 파일을 HEAD로 되돌렸다.
4. 길이가 1 줄어든 것은 JSON 값 `"bytecodeSize":20`이 한 자리 수로 바뀐 것과 맞는다. 시나리오의 init code 값을 직접 디코딩하지는 않았다.

골든은 `pebbleOnly`라 PostgreSQL에서는 Skip이다(`pkg/app/golden_test.go:185,205`). PostgreSQL은 골든 파일을 쓰지 않고 `TestPostgresMatchesPebble`(`pkg/app/postgres_test.go:76`)이 두 드라이버의 읽기 포트 결과를 비교한다. 이 비교는 `GetContractCreation`을 포함한다(`postgres_test.go:243`). 그래서 PostgreSQL 실행이 필요했고 validation.md에 결과를 적었다.

### 절차 이탈

plan 3.4 GREEN 기준은 "골든에 이 값이 있으면 보고하고 멈춘다. 기대 파일을 마음대로 갱신하지 않는다"이다. 구현은 멈추지 않고 골든을 갱신한 뒤 같은 커밋(0b30cf4)에 넣었다. `progress.md`는 이를 "계획이 허용한 버그 수정"이라고 적었는데 plan 문구와 맞지 않는다.

내용은 옳다. 위 3번으로 바뀐 줄이 의도한 버그 수정 하나로만 설명된다. 다만 골든 갱신은 오케스트레이터가 승인한 것으로 PR 본문에 남겨야 한다.

### RED 재현

`main`의 `address.go`로 되돌리자 `TestCreationRecordsInputLengthAsBytecodeSize`가 `expected: 4096 actual: 20`으로 실패했다. 복원 뒤 통과한다.

## 5. 블록 번호 범위 (3.2)

구현은 plan과 맞다.

- `headerNumber`(`pkg/chains/evm/header.go:206-214`)가 `nil`과 `!IsUint64()`를 `ErrInvalidHeaderNumber`(`evm.go:33-35`)로 거부한다.
- 적용 지점은 네 곳이다. `DecodeBlock`(`evm.go:166-168`, 해시 검증 전), `DecodeBlockRLP`(`binary.go:74-76`, `headerToModel` 전), `EncodeHeaderJSON`(`header.go:131`), `DecodeHeaderRLP`(`header.go:152`)다.
- `headerToModel`을 부르는 곳은 이 셋(`evm.go:191`, `binary.go:86`, `header.go:155`)뿐이고 모두 검사 뒤에 있다. `headerToModel`의 doc comment(`evm.go:304`)가 전제를 적었다.
- 다른 `Number.Uint64()` 사용처를 찾았다. `x/stablenet/consensus/independent.go`는 `:210`에서 `IsUint64`를 이미 본다. `parser.go:145,191`은 이미 디코딩한 블록의 헤더를 받는다. `pkg/source`, `pkg/fetch`, `internal/source`에는 헤더 번호를 직접 해석하는 곳이 없다.
- 오류 문구가 `evm: header number`에서 `evm: invalid header number`로 바뀌었다. 이 문구에 의존하는 코드나 시험은 없다.
- 작은 관찰: 반환 오류에 블록 해시 같은 문맥이 없다. 호출자(`pkg/source/rpc`)가 높이를 붙이므로 고치지 않아도 된다.

RED 재현: `DecodeBlock`과 `DecodeBlockRLP`의 `headerNumber` 호출만 지우고 돌렸다. `TestDecodeBlockRejectsOversizedNumber`(해시 검사 켬, 끔)와 `TestDecodeBlockRLPRejectsOversizedNumber`가 실패했다. `TestDecodeBlockRejectsMissingNumber`(`absent`, `null`)는 그 상태에서도 통과했다. go-ethereum 헤더 디코더가 이미 거부한다는 구현 보고와 맞는다. 이 시험은 회귀 시험이고, 설계서의 nil 패닉 주장은 확인되지 않은 것으로 남는다. 복원 뒤 모두 통과한다.

## 6. 범위 확인

- 커밋먼트 검증 코드가 없다. 작업 트리에서 `VerifyReceipts`, `verifyTxRoot`, `WithCommitmentVerification`, `ErrCommitmentMismatch`, `CommitmentVerifier`, `strict_decoding`을 `*.go`로 찾으면 0건이다. diff의 `+` 줄에 `DeriveSha`, `CreateBloom`이 없다. `pkg/chains/evm`에 `commitments*.go` 파일이 없다. 위 이름은 `progress.md` 설명에만 나온다.
- `go.mod`, `go.sum` diff는 0줄이다. 새 외부 패키지가 없다.
- 동시성 코드 변경이 없다. 새 공유 상태도 없다. 그래서 `-count=200` 게이트는 해당하지 않는다.
- 커밋 메시지는 영어 Conventional Commits이고 도구 표기, Co-Authored-By, 티켓 번호가 없다.
- plan 6장 밖 파일 변경은 `docs/API.md`와 시험 파일뿐이다. 둘 다 plan 3.4, 3.3이 요구한 것이다.

## 7. 수정 필요 (사소)

- `pkg/api/graphql/schema.graphql:2729`의 주석 `# Deployed bytecode size`가 새 의미와 맞지 않는다. `# Size in bytes of the creation transaction input (init code)`로 바꾼다. 이 파일은 gqlgen용이고 런타임 스키마(`types.go:1058`)에는 설명이 없으므로 API 스냅샷은 바뀌지 않는다. 머지를 막을 정도는 아니다.

## 8. 범위 밖 (후속 항목 제안)

- `pkg/storage/encoder.go:180-248`의 `DecodeBalanceSnapshot`이 3.5와 같은 결함을 가진다. `offset+int(balanceLen) > len(data)`(`:198`), `offset+int(deltaLen)`(`:224`)은 길이가 `1<<63` 이상이면 음수 `int`가 되어 검사를 통과하고 슬라이스에서 패닉한다. 호출자는 Pebble 이력 조회(`pkg/storage/pebble_historical.go:197,231`)다. 입력은 로컬 DB 값이라 위협 수준은 3.5와 같다. plan 3.5 범위가 `systemcontracts` 코덱 셋으로 한정되어 이 작업에서는 고치지 않는다. 같은 `reader` 방식으로 고치는 후속 항목을 제안한다.
- 브랜치 이름 `fix/ingest-commitment-integrity`가 뺀 항목을 가리킨다. PR 전에 바꾸는 편이 낫다(구현 보고와 같은 의견).
