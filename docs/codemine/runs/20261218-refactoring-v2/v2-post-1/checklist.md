# V2-POST-1 체크리스트

[plan.md](plan.md)를 따른다. 항목 하나가 커밋 하나 크기다.
기능 항목은 RED 테스트를 먼저 쓰고 실패 출력을 남긴 뒤 고친다. 리팩토링 항목은 기존 기댓값을 바꾸지 않는다.

## 착수 전

- [x] plan.md의 파일:줄이 착수 시점의 main과 맞는지 확인했다.

## T1 공유 규칙

- [x] `pkg/chains/commitment.go`: `ListRoot`, `CheckTxRoot`, `CheckReceiptRoot`, `CheckGasUsed`, `CheckBloom`, `CheckLogsBloom`, `EncodeReceipt`, `VerifyCommitments`, `CommitmentError`, `UnsupportedTxTypeError`, `CommitmentRules`.
- [x] `ErrDecreasingGas`와 `ErrGasUsedTotal`을 나눈다. 둘 다 `ErrCommitmentMismatch`다.
- [x] `EncodeReceipt`가 타입 `0x80` 이상, nil 영수증, nil 로그, 256이 아닌 bloom, 0과 1이 아닌 status를 거부한다.
- [x] 항목별 불일치 테스트.
- [x] `EncodeReceipt`가 타입 0, 1, 2, 3, 4, 0x16에서 원본 인코딩과 같다.
- [x] Arc 5블록과 StableNet 33번 블록이 통과한다.
- [x] 거래 없는 0번 블록은 `gas_used`를 비교하지 않는다.
- [x] `go test ./pkg/chains/...`, coupling 테스트, `make check-ast` 통과.

## T2 `evmdata` 이전 (동작 보존)

- [x] 거부 사례 테스트를 먼저 더하고 현행 코드에서 통과를 확인했다.
- [x] `ListRoot`, `CheckGasUsed`, `CheckBloom`으로 바꿨다. 결함이 하나인 입력의 오류 문자열이 같다.
- [x] 감소와 총합 오류를 `errors.Is`로 골라 기존 두 문자열을 낸다.
- [x] `pkg/chainfeed/...`, `pkg/source/facts`, `pkg/execution`, `x/arc` 테스트 통과.

## T3 RPC 소스

- [x] `pkg/testchain/tamper.go` proxy(단일 호출과 배치).
- [x] RED: `TestSourceRefusesAlteredBlock`의 다섯 사례가 두 영수증 경로에서 오류 없이 통과한다.
- [x] 배치 경로, `decodeReceipts`, 빈 블록의 두 조기 반환에서 검증한다. `decodeBlock`에는 넣지 않는다.
- [x] `chains.CommitmentProfile`, `evm.WithCommitmentCheck`. 꺼진 profile은 시작할 때 경고한다.
- [x] `chains.KnownTxTypesProfile`, `evm.WithUnknownTxTypesRefused`. `stablenet`과 `arc`만 켠다. 기본값은 건너뛰기다.
- [x] `examples/chainprofile`에 인터페이스 확인 줄을 더하고 `make test-examples`를 통과했다.
- [x] 빈 블록, 영수증 타입 변경, `null` 영수증 재읽기, 모르는 유형의 거부와 건너뛰기 테스트.
- [x] `indexer_block_commitment_mismatches_total`, `indexer_block_commitment_unverified_total`, `indexer_block_commitment_unsupported_tx_types_total`.
- [x] `SetLogger`와 유형별 한 번 경고(`sync.Map`). declared 모드 시작 로그.
- [x] GREEN: 8.1의 테스트 전부. declared 모드 테스트의 기댓값은 그대로다.

## T3b 위치 값 (T5보다 먼저)

- [x] 로그 번호가 블록 안의 누적 순번이 아닌 체인을 어떻게 다룰지 정했다(plan.md 7절의 5번). 검증하는 profile은 순번을 쓰고, 다른 체인은 검증을 끈다.
- [x] RED: 노드가 영수증과 로그의 위치 값을 바꿔 답하면 그 값이 저장된다.
- [x] 영수증의 블록 번호와 거래 index, 로그의 블록 번호와 hash, 거래 hash와 index, 로그 번호를 검증한 블록에서 가져온다. `removed: true`는 거부한다.
- [x] GREEN: golden keyspace가 바뀌지 않는다.

## T4 앱 테스트

- [x] RED: `TestAlteredBlockIsNotStoredAndRetried`가 현행 코드에서 N을 저장한다.
- [x] GREEN: Pebble과 PostgreSQL(`scripts/test-postgres.sh`, 새 테스트 둘만), acquisition queue 사례 포함.
- [x] 거부한 블록의 알림이 fast path로 나가지 않는다.
- [x] Golden keyspace와 API snapshot이 바뀌지 않는다.
- [x] `TestUnknownTypeWarnedOnceConcurrently`를 `GOMAXPROCS=1 go test -race -count=200`으로 확인했다.

## T5 벤치마크

- [x] `BenchmarkVerifyCommitments`(거래 0, 100, 1,000건). 결과를 `validation.md`에 적었다. 목표 수치는 두지 않는다.

## T6 문서

- [x] `docs/CHAIN_CUSTOMIZATION.md` 3절: 검증 규칙, `Raw`와 영수증 디코더의 조건, 끄는 방법, 건너뛰는 경우.
- [x] `docs/CONFIG.md`: 메트릭 네 개와 불일치, 모르는 유형 때의 동작.
- [x] 설계서 5.8과 검증서 SEC-08에 `stablenet`, `arc`는 설정 없이 거부한다고 적었다.
- [x] `docs/UPGRADE.md`: 수집이 멈출 수 있다는 것(새 거래 유형의 hard fork 포함), 저장된 블록은 다시 검증하지 않는다는 것. 외부 profile은 헤더 해시 검사를 껐어도 기본으로 비교한다는 것과 끄는 방법.
- [x] `CLAUDE.md`의 Sources 항목.
- [x] `python3 -B scripts/check_docs.py`, `git diff --check`.

## 마감

- [x] 독립 검토가 plan.md 8.3을 확인했다.
- [x] `validation.md`에 RED와 GREEN 출력, 확인하지 않은 범위를 적었다.
- [x] README 보드와 roadmap을 갱신했다.
