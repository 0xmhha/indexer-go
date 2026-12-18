# V2-P0-5 validation

독립 검증 서브에이전트가 검증서 3장 Phase 0 행, 5.1 SEC-08, 6장과 `CONTRIBUTING.md`의 PR 검사 기준으로 실행했다. 판정과 코드 검토는 [review.md](review.md)에 있다.

## 1. 검증한 소스

- 브랜치: `fix/ingest-commitment-integrity`
- 커밋: `99639f6` (검증 실행 시 HEAD, 작업 트리 깨끗함). 기준 `main` 57dfb0e.
- 범위: plan 3.2~3.5. 커밋먼트 검증(3.1, SEC-08의 위조 로그 거부)은 사용자 결정으로 V2-POST-1로 옮겨 검증하지 않았다.
- 환경: macOS arm64, 로컬 Go `go1.26.12`. `GOTOOLCHAIN=go1.26.8 go version`은 `go1.26.8`을 보고했다. `make lint`의 golangci-lint 바이너리는 go1.26.12 pkgset의 것이다. Go 캐시와 Docker 때문에 모든 go/make/docker 명령은 샌드박스 밖에서 실행했다.

## 2. 실행 결과

| 명령 | 결과 | 시간 |
| --- | --- | --- |
| `go build ./...` | 통과 | 16s |
| `go vet ./...` | 통과 | 3s |
| `GOTOOLCHAIN=go1.26.8 make lint` | `0 issues.` | 2s (캐시) |
| `make test-ci-short` | 통과. `ok` 120개, `no test files` 47개, FAIL 0 (root, `execwire`, `x/stablenet/executor` 세 모듈 합계) | 296s |
| `make test-chain CHAIN=stablenet` | 통과. `ok` 10개, FAIL 0, 캐시 0, `indexer-stablenet` 빌드 성공 | 16s |
| `make test-chain CHAIN=arc` | 통과. `ok` 12개, FAIL 0, 캐시 0, `indexer-arc` 빌드 성공 | 40s |
| `make test-examples` | 통과. `examples/chainprofile`, `examples/receipts` 모두 `ok` | 16s |
| `make test-ci-postgres-short` | 통과. `durable core smoke: 11 actual named passes; no skipped cases` | 9s |
| `scripts/test-postgres.sh -v -run '^(TestGolden.*\|TestPostgresMatchesPebble\|TestWBFTExtraByHashMatchesNumber)$' ./pkg/app ./x/stablenet/bundle` | 통과. 아래 2.1 | 8s |
| `go test -count=1 -v -run '^(TestGoldenKeyspace\|TestGoldenKeyspaceStableNet\|TestGoldenKeysHaveRegisteredOwners)$' ./pkg/app` (Pebble) | PASS 3, Skip 0 | 1s |
| `go test -count=1 -v -run '^TestWBFTExtraByHashMatchesNumber$' ./x/stablenet/bundle` (Pebble) | PASS 1 | 1s |
| `go test -race -count=1 ./x/stablenet/systemcontracts ./x/stablenet/consensus ./pkg/chains/evm ./internal/features/address` | 4개 패키지 `ok` | 8s |
| `go test -run '^$' -fuzz '^FuzzDecodeSystemContractCodec$' -fuzztime 30s ./x/stablenet/systemcontracts` | PASS. 305,921회 실행, 새 interesting 7개, 실패 0 | 55s |

`make test-ci-short`는 `-short`라 개별 Skip 수를 `-v` 없이 세지 못했다. FAIL 줄이 없고 종료 코드가 0인 것만 확인했다.

### 2.1 PostgreSQL 범위 실행

`scripts/test-postgres.sh`는 인자를 그대로 `go test`에 넘긴다. 그래서 `-run`으로 범위를 좁혔다. 스크립트가 이름과 레이블이 붙은 일회용 컨테이너와 볼륨을 만들고 지웠다. 실행 뒤 `indexer-test-postgres` 컨테이너는 0개였고, 테스트 레이블 볼륨 목록은 실행 전과 같았다.

| 시험 | PostgreSQL 결과 |
| --- | --- |
| `TestPostgresMatchesPebble/evm` | PASS, 702 reads compared |
| `TestPostgresMatchesPebble/stablenet` | PASS, 575 reads compared |
| `TestWBFTExtraByHashMatchesNumber` | PASS (0.69s, Skip 아님) |
| `TestGoldenKeyspace`, `TestGoldenKeyspaceStableNet`, `TestGoldenKeysHaveRegisteredOwners` | SKIP 3건. 사유: `checks the Pebble store itself` (`pebbleOnly`) |

골든 파일은 Pebble 전용이다. PostgreSQL 쪽은 `TestPostgresMatchesPebble`이 `GetContractCreation`을 포함한 읽기 포트 결과를 Pebble과 비교한다. 바뀐 `BytecodeSize`가 두 드라이버에서 같게 저장됨을 이 시험이 보인다.

## 3. RED → GREEN 증거

검토자가 HEAD 트리에서 수정 하나만 되돌려 실패를 다시 냈다. 매번 `git checkout HEAD -- <file>`로 복원했고 마지막 `git status --short`는 비어 있었다.

| 항목 | 되돌린 것 | RED 출력 | GREEN |
| --- | --- | --- | --- |
| 3.4 `BytecodeSize` | `internal/features/address/address.go`를 `main` 것으로 | `TestCreationRecordsInputLengthAsBytecodeSize`: `expected: 4096 actual: 20` | 복원 뒤 `make test-ci-short` 안에서 통과 |
| 3.4 골든 귀속 | 같은 상태에서 골든 `-update` | 골든 시험이 바뀐 세 줄만 다르다고 실패. 다시 쓴 골든과 `main`의 diff 0줄 | 복원 뒤 Pebble 골든 PASS 3 |
| 3.3 단위 | `x/stablenet/consensus/store.go`를 `main` 것으로 | `TestGetWBFTBlockExtraByHashUsesBlockReader`: `Received unexpected error: not found` | 복원 뒤 통과 |
| 3.3 PostgreSQL | 같은 `store.go`로 `scripts/test-postgres.sh -v -run '^TestWBFTExtraByHashMatchesNumber$' ./x/stablenet/bundle` | `not found`, `block 1 by hash`, `FAIL` | 2.1의 PASS |
| 3.5 | `x/stablenet/systemcontracts/codec.go`를 `main` 것으로 | `TestDecodersNeverPanicOnTruncation/proposal`, `TestDecodersRejectHugeLengthFields`가 `should not panic`. 패닉 값 `slice bounds out of range [0:67]` | 복원 뒤 `-race` 포함 통과 |
| 3.2 | `DecodeBlock`, `DecodeBlockRLP`의 `headerNumber` 호출만 제거 | `TestDecodeBlockRejectsOversizedNumber`(해시 검사 켬, 끔), `TestDecodeBlockRLPRejectsOversizedNumber` FAIL | 복원 뒤 통과 |
| 3.2 회귀 | 같은 상태 | `TestDecodeBlockRejectsMissingNumber`는 수정 없이도 PASS | 회귀 시험으로 분류. nil 패닉 주장은 확인되지 않음 |

## 4. 해당하지 않은 게이트

- `GOMAXPROCS=1 go test -race -count=200`: 이 작업은 동시성 코드와 공유 상태를 바꾸지 않았다. 검증서 6.1 조건에 해당하지 않는다. 대신 바뀐 네 패키지를 `-race` 한 번 돌렸다.
- `goleak` 신규 패키지, `TestSchemaSnapshotFullOptions`: 다른 P0 작업(V2-P0-1)의 몫이다.
- 경량 보안 회귀 `-run TestSec`, `check_ast_boundaries.py`: 아직 저장소에 없다(다른 작업이 만든다).

## 5. 검증하지 않은 범위

- 커밋먼트 검증(TxRoot, ReceiptRoot, Bloom, GasUsed)과 SEC-08의 "위조 `Transfer` 로그 거부". V2-POST-1로 옮겨 코드가 없다. 현재 브랜치는 위조 영수증을 막지 못한다.
- SEC-08의 미지원 `txType: 0x77` 경고, 메트릭, `strict_decoding`. 범위 밖이다.
- opt-in live RPC 시험(`TestLiveRPCFramework`, `TestLiveRPCStorageParity`, `TestLiveRPCMultiChainIsolation`). HOLD이고 돌리지 않았다. 실제 노드가 보내는 큰 블록 번호나 시스템 컨트랙트 값은 확인하지 않았다.
- 전체 `make test-postgres`(`./pkg/storage/postgres/...`, `./pkg/app`, `./pkg/api` 전체). 변경 코드와 골든 비교를 덮는 범위로 좁혔다. 전체 실행은 Tier 3 몫이다.
- 전체 `make test-race`, Arc 네이티브 스모크. 이 작업은 `x/arc/executor`와 동시성 코드를 바꾸지 않았다.
- 이미 색인된 운영 DB의 `bytecodeSize` 값 교정. 재색인이 필요하며 마이그레이션은 만들지 않았다(디스크 포맷과 운영 DB는 HOLD).
- 운영 HOLD 항목(OPS-01~06, PERF-01)은 이 검증과 무관하며 승인하지 않는다.

## 6. 비밀값 스캔

- `betterleaks git . --pre-commit --staged`(betterleaks 1.7.3): 이 문서 두 개를 스테이징한 상태에서 `no leaks found`.
- `betterleaks git .`(히스토리): 2건. 둘 다 `main`에 이미 있는 커밋 449c317의 `verification/seed-contract.json` 70, 85번 줄 `generic-api-key` 규칙이다. 키 이름은 `semantic_ac_key`이고 수용 기준 식별자로 보인다. 자격 증명인지는 이 작업 범위에서 판단하지 않았다. 이 브랜치의 커밋은 해당하지 않는다.
