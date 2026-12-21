# V2-P2 마감 검증

## 1. 결론

- 검증서 §3 Phase 2 행의 항목은 모두 충족한다. 미충족은 0건이다.
- 처음 실행할 때는 결정 D6이 정한 `fetchedBlock.geth` 제거(e5)가 머지되지 않아 하나가 남았다. 그 뒤 e5가 #328(`635154ad`)로 머지되어 D6도 충족한다(6절 D6).
- README의 Phase 2 행은 "남음: b"만 적고 있어 e5가 빠져 있었다. 이 PR이 행을 고친다.
- 게이트는 모두 통과했다. 실패와 재실행은 0건이다.
- 확인하지 못한 것이 있다. 7절에 이유와 함께 적었다.

---

## 2. 기준

- 기준 main은 `b3b29587`(#327)이다. 브랜치 `docs/v2-p2-closing-validation`을 여기서 만들었다. 3절의 게이트는 이 커밋에서 돌렸다.
- e5 머지 뒤 `635154ad`(#328)로 rebase했다. D6 확인(6절)은 이 커밋에서 다시 했다. #328은 자체 CI 6건과 리뷰, 검증 기록(`review-e5.md`, `validation-e5.md`)을 거쳤다.
- 로컬 Go는 `go1.26.12 darwin/arm64`다. lint만 `GOTOOLCHAIN=go1.26.8`로 돌렸다.
- 이 PR은 문서만 바꾼다. 운영 코드와 테스트는 고치지 않았다.
- 네트워크는 쓰지 않았다. Go 모듈은 로컬 캐시에 있던 것을 썼다.
- 명령은 한 번에 하나씩 순서대로 돌렸다. 시간은 벽시계 초다. 호스트는 다른 에이전트와 함께 썼다.
- 기존 단계별 검증서(`validation-*.md`)가 증명한 항목은 다시 돌리지 않고 인용했다.

---

## 3. 마감 게이트 실행 결과

| 명령 | 종료 코드 | 시간 | 결과 |
| --- | --- | --- | --- |
| `go build ./... && go vet ./...` | 0 | 16초 | 출력 없음 |
| `GOTOOLCHAIN=go1.26.8 make lint` | 0 | 13초 | `0 issues.` |
| `make test-ci-short` | 0 | 305초 | 패키지 `ok` 127개, `FAIL` 0개, 테스트 파일 없음 45개 |
| `make test-ci-postgres-short` | 0 | 9초 | 이름 붙은 통과 11건, Skip 0건, 실패 0건 |
| `make test-examples` | 0 | 14초 | `examples/chainprofile`, `examples/receipts` 모두 `ok` |
| `make build-all` | 0 | 5초 | `indexer`, `indexer-arc`, `indexer-stablenet` 생성 |
| `make test-chain CHAIN=stablenet` | 0 | 14초 | `ok` 11개, 실패 0개, 테스트 파일 없음 7개 |
| `make test-chain CHAIN=arc` | 0 | 40초 | `ok` 12개, 실패 0개, 테스트 파일 없음 8개 |
| `make test-execwire` (`-race`) | 0 | 9초 | `ok` 8개, 실패 0개 |
| `make test-nativecfg-stablenet` (`-race`) | 0 | 0초 | build와 vet 통과, 테스트 파일 없음(7절 N3) |
| `make test-executor-stablenet` (`-race`) | 0 | 46초 | `ok` 6개, 실패 0개, 테스트 파일 없음 3개 |
| `make check-ast` | 0 | 3초 | `154 packages, 75 in a context, 674 import edges: 0 new violations, 0 baseline entries gone` |
| `go test -count=1 -v ./pkg/chains -run '<결합·식별자 6종>'` | 0 | 7초 | 6개 모두 `PASS`(아래 목록) |
| `go test -count=1 -short -v ./pkg/app -run '<골든·스냅샷·멀티체인 KnownToken>'` | 0 | 4초 | 7개 `PASS`, Skip 0건 |
| `go test -count=1 -v ./x/stablenet/bundle ./pkg/chains/capabilities/... ./internal/features/aa ./internal/features/token ./x/stablenet/features/... ./pkg/feature` | 0 | 약 10초 | 패키지 `ok` 8개, 최상위 `PASS` 55개, 실패 0개, Skip 0건 |

- `make test-ci-short`는 루트, `execwire`, `x/stablenet/executor`, `x/stablenet/nativecfg` 네 모듈을 모두 돈다. `-v`를 쓰지 않아 테스트 단위 수는 세지 않았다. 패키지 수만 적는다. `pkg/app`은 232초, `pkg/storage`는 59초였다.
- `make test-ci-postgres-short`는 `scripts/ci_postgres_smoke.py`를 거쳐 `scripts/test-postgres.sh`를 부른다. 먼저 스크립트를 읽었다. 이름과 라벨을 붙인 컨테이너와 볼륨을 만들고 끝날 때 둘 다 지운다(`fsync=on`). 실행 뒤 `docker ps -a --filter name=indexer-test-postgres`와 `docker volume ls --filter label=com.0xmhha.indexer.test=postgres`가 모두 비어 있었다. 남은 컨테이너와 볼륨은 없다.
- 결합·식별자 6종은 `TestChainIdentifierLimits`, `TestChainNeutralPackagesDoNotImportProfiles`, `TestOnlyProductsImportChains`, `TestCapabilitiesStayChainNeutral`, `TestAAProcessorsDoNotImportFetch`, `TestFeeDelegationRegistry`다.
- 골든·스냅샷 7종은 `TestGoldenKeyspaceStableNet`, `TestGoldenKeyspace`, `TestSchemaSnapshot`, `TestSchemaSnapshotFullOptions`, `TestMethodsStayServed`, `TestFrontendDocuments`, `TestMultiChainKnownTokensStayWithTheirChain`이다. 모두 `-update` 없이 돌렸다.
- 한도 파일 `pkg/chains/testdata/chain-identifiers.txt`는 Phase 2 단계에서 바뀌지 않았다. 이 파일을 바꾼 마지막 커밋은 #308(`68d04a30`, Phase 1의 경계 게이트)이다. `git log -p`로 `cmd/indexer 3→4`와 줄 순서만 바뀐 것을 확인했다. Phase 2 PR 열다섯 개의 `git show --stat -- '*testdata*'`에서도 이 파일은 나오지 않는다.
- Phase 2 PR들은 기존 골든을 하나도 바꾸지 않았다. 새로 더한 파일만 있다: `x/stablenet/systemcontracts/testdata/handle_block.golden`(#274), `internal/features/token/testdata/handle_block.golden`(#283), `internal/features/aa/testdata/handle_block.golden`(#287), `pkg/storage/postgres/testdata/store-methods.txt`에 한 줄(#327, `SetKnownTokens`). `pkg/app/testdata/golden/keyspace*.txt`의 변경은 Phase 0의 #271이다.
- `go.mod`: Phase 2가 만든 새 모듈은 `x/stablenet/nativecfg` 하나다(#281, D8이 정했다). 루트와 `x/stablenet/executor`의 `go.mod`에는 `replace` 세 줄씩만 늘었다. `execwire/go.mod`는 `goleak`만 요구하고 바뀌지 않았다.

---

## 4. 단계 대조: 계획과 머지

기준은 `plan.md` §3, `checklist.md`, README 결정 기록이다. PR은 `git log --oneline origin/main`으로 찾았다.

| 단계 | 계획 | PR | 커밋 | 판정 |
| --- | --- | --- | --- | --- |
| e2 | `systemcontracts`를 모델 영수증으로 | #274 | `226c714c` | 머지 |
| d, h1 | evm 훅 5개와 `0x7f` 경계 | #276 | `1328a841` | 머지 |
| f1 | `execwire/cowstore` | #279 | `cc32c9d1` | 머지 |
| a | `capabilities/feedelegation` | #275 | `875939b2` | 머지 |
| g | `nativecfg` 모듈 이동(D8) | #281 | `b29b71f7` | 머지 |
| c | `capabilities/wbft` | #282 | `adc9226c` | 머지 |
| e1 | `token.transfers` 모델 영수증 | #283 | `218e2014` | 머지 |
| e4-0 | aa 출력 골든 | #287 | `2a9ba138` | 머지 |
| d10 | `0x16` 가스 가격 `GasFeeCap`과 nil 방어 | #288 | `002fdd91` | 머지 |
| f2a | 두 `store.go` 특성화와 설계(D7) | #291 | `838e1246` | 머지 |
| h2 | 비잔티움 이전 영수증 중단(D9 축소판) | #292 | `fcb77e83` | 머지 |
| e4-2, e4-3 | aa 프로세서와 기능이 모델을 읽음 | #296 | `d844dd7d` | 머지 |
| e4-4 | `feature.Block`에서 geth 뷰 삭제 | #298 | `2fdb5b7a` | 머지 |
| D14 이동 | aa 프로세서를 `pkg/features/aa`로 | #300 | `7a5f64ab` | 머지 |
| b | KnownToken을 프로필이 제공(D5) | #327 | `b3b29587` | 머지 |
| e5 | 이벤트를 모델로 만들고 `fetchedBlock.geth` 제거(D6) | #328 | `635154ad` | 머지 |

요청한 목록에 없지만 머지된 것은 다음과 같다.

| 단계 | PR | 커밋 | 비고 |
| --- | --- | --- | --- |
| e3 | #295 | `5677f3b5` | `ParseWBFTExtraBytes`와 `wbft` 기능이 `b.Model.Extra`를 읽는다. 체크리스트에도 e3만 `[x]`였다 |
| Arc 마커 동기화 | #290 | `21fd02fa` | f2a 검토에서 나온 `Release`의 디렉터리 sync 누락 수정. `progress-arc-release-sync.md` |
| 결정·설계 기록 | #280 | `2858a5b8` | D11~D14와 e4 설계(`design-e4.md`) |

계획에 있고 머지되지 않은 것, 결정으로 없앤 것은 다음과 같다.

| 단계 | 상태 | 근거 |
| --- | --- | --- |
| e4-1 | 결정으로 없앰 | D12가 "E4-1은 없앤다"고 정했다. 번호는 `design-e4.md`가 비워 뒀다. 도우미 변환은 E4-2에 들어갔다 |
| f2 `store.go` 통합 | 결정으로 하지 않음 | D7(후보 C). 특성화와 설계만 했다(f2a). 합칠지는 다음 차수에 정한다 |
| wemixheader 코드 | 계획대로 설계만 | `plan.md` §4 d의 "wemixheader 설계" 절. 코드는 Phase 4다 |
| h2의 `PostState`와 블롭 가스 가격 | 미룸 | D9. Phase 3B 계약 변경에서 설계한다 |
| `blob_supply` Prague/Fulu, `BytecodeSize` | 이번 Phase 밖 | `plan.md` §4 h 끝 절 |

---

## 5. 검증서 §3 Phase 2 행

판정은 충족, 미충족, 미확인 셋이다. 검증서 §2와 §6에는 Phase 2 전용 항목이 없다. 공통 게이트인 `check-ast`와 한도·결합 테스트는 3절에서 돌렸다.

### 5.1 선행 Characterization / RED 조건

| 항목 | 판정 | 증거 |
| --- | --- | --- |
| `TestGoldenKeyspaceStableNet`과 `x/stablenet/bundle/e2e_test.go`가 GREEN이다 | 충족 | 3절. `TestGoldenKeyspaceStableNet` `PASS`, `x/stablenet/bundle` `ok`(`e2e_test.go:43,84,111`의 테스트 포함) |
| RED: 체인마다 `0x16`을 따로 등록하면 panic한다. 공유 capability 단일 등록으로 푼다 | 충족 | `pkg/chains/capabilities/feedelegation/register_test.go`의 `TestRegisterOnce`, `TestRegisterConcurrent`, `TestNewRequiresExplicitOptions`가 `PASS`다. RED 실행 기록은 `validation-a.md`. 이번에는 RED를 다시 돌리지 않았다 |
| RED: 주소만 키로 쓰는 KnownToken이 체인 사이에 섞인다 | 충족 | `pkg/app/known_tokens_test.go:74` `TestMultiChainKnownTokensStayWithTheirChain`이 `PASS`다. RED 기록은 `validation-b.md` |
| RED: `b.Geth` 제거 전 `0x16` 해시 드리프트 | 충족 | `internal/features/aa/handler_test.go:332` `TestGethViewDiffersFromModel`이 뷰의 블록 해시가 모델과 다르고 수수료 위임 트랜잭션이 표준 트랜잭션이 된다는 것을 고정한다. 3절 마지막 묶음에서 `PASS`다. e5 뒤에도 `BlockToGeth`(facts client)와 `TxToGeth`, `ReceiptToGeth`(알림 JSON)가 뷰를 쓰므로 이 테스트는 지금도 의미가 있다 |

### 5.2 GREEN 수용 기준

| 항목 | 판정 | 증거 |
| --- | --- | --- |
| `capabilities/{feedelegation,wbft,wemixheader}`를 추출하고 StableNet·Arc 골든이 바이트 동일하다 | 충족(wemixheader는 설계만) | `pkg/chains/capabilities/`에 `feedelegation`과 `wbft`가 있다. wemixheader는 `plan.md` §4 d가 코드 없이 설계 절만 두기로 했고 그렇게 했다(`plan.md:201`). 검증서 문구는 코드 추출처럼 읽히므로 4절 표(wemixheader 줄)에 적었다. 골든은 3절대로 바뀐 기존 파일이 없고 `make test-chain CHAIN=stablenet/arc`가 통과한다 |
| 공유 `0x16` 단일 등록으로 다중 체인이 공존한다 | 충족 | `x/stablenet/feedelegation.go:34`가 `feedelegation.Register(...)`를 한 번 부른다. 같은 옵션으로 다시 부르면 같은 결과, 다른 옵션이면 `ErrConflictingOptions`다(`register.go:37`). `TestRegisterOnce`와 `TestRegisterConcurrent`가 `PASS`다 |
| 체인별 `effectiveGasPrice`와 예외 옵션을 주입한다 | 충족 | `WithInvalidFeePayerPolicy`, `WithNoBaseFeeRule`이 필수 옵션이고 빠지면 `ErrMissingOption`이다(`options.go:59-84`). StableNet은 `NoBaseFeeGasFeeCap`을 고른다(`x/stablenet/feedelegation.go:36`) |
| 멀티체인 KnownToken이 `(ChainID, Address)`로 격리된다 | 충족(방식은 D5) | 키는 프로필이 `KnownTokens(chainID)`로 주는 맵이다(`pkg/chains/known_tokens.go:17`). 전역 맵과 `init()` 등록은 없다. 격리는 `TestMultiChainKnownTokensStayWithTheirChain`이 증명한다 |
| `execwire/cowstore` 통합 테스트가 통과한다 | 충족 | `make test-execwire`에서 `execwire/cowstore` `ok`(7개 테스트, `files_test.go`). 호출처는 `x/arc/nativestore/files.go`, `backup.go`, `x/stablenet/executor/nodestore/files.go`다 |
| `coupling_test.go` 확장판(`execwire` 포함)이 통과한다 | 충족(`execwire`는 구조로 보장) | `TestCapabilitiesStayChainNeutral`(`coupling_test.go:58`)과 `TestAAProcessorsDoNotImportFetch`(`:72`)가 `PASS`다. `execwire`는 별도 모듈이고 `go.mod`가 `goleak`만 요구해서 루트 패키지나 go-ethereum을 가져올 수 없다. `execwire`를 이름으로 가리키는 결합 테스트는 없다(7절 N4) |

### 5.3 필수 검증 명령

| 명령 | 판정 |
| --- | --- |
| `make test-ci-short` | 충족 (3절) |
| `make test-chain CHAIN=stablenet` | 충족 (3절) |
| `make test-chain CHAIN=arc` | 충족 (3절) |
| `make test-examples` | 충족 (3절) |

### 5.4 계획 문서의 완료 정의(`plan.md` §9)

| 항목 | 판정 | 증거 |
| --- | --- | --- |
| 단계마다 `progress`, `review`, `validation`이 있다 | 충족 | 머지한 단계 열여섯 개(a, b, c, d-h1, d10, d14, e1, e2, e3, e4-0, e4-2, e4-4, f1, f2a, g, h2)에 세 문서가 모두 있다. `ls v2-p2/`로 확인했다 |
| 검증하지 않은 범위를 적는다 | 충족 | 7절 |
| 체인 중립 코드에 체인 ID 분기가 없다 | 충족 | `grep -rnE '\b(5042|5042002|8283|8282)\b' --include='*.go' pkg internal cmd`에서 테스트가 아닌 일치는 둘이다. `cmd/indexer/main.go:25`는 `cli.WithOtherProducts`가 Arc 노드를 거절하는 제품 경계이고, `internal/nativeobserve/observetest/tap.go:17`은 테스트 보조다. `TestChainIdentifierLimits`가 통과한다 |
| 체인 코드가 `x/` 아래에 남는다 | 충족 | `TestOnlyProductsImportChains`와 `TestChainNeutralPackagesDoNotImportProfiles`가 `PASS`다. `nativecfg`는 `x/stablenet/nativecfg`에 있고 `execwire`에는 `nativecfg` 디렉터리가 없다 |

---

## 6. 결정 D5~D16을 코드로 확인

b3b29587의 코드로 확인했다. D15와 D16은 README에서 Phase 2가 아니라 Phase 0의 결정이다(V2-P0-4 D15, V2-P0-8 D16). 이름이 같은 `plan.md:240`의 "D16"은 `wbft.go` 주석이 인용한 옛 번호다.

| 결정 | 판정 | 증거 |
| --- | --- | --- |
| D5. 전역 KnownToken 맵 없음. 프로필이 `chains.KnownTokenProfile`로 제공한다 | 충족 | `pkg/chains/known_tokens.go`에는 인터페이스 `KnownTokenProfile`, `KnownTokensDefiner`와 함수 `DefinesKnownTokens`, `KnownTokensOf`뿐이다. 맵과 `RegisterKnownToken`, `KnownTokenOf`는 저장소 전체 비테스트 코드에 없다(`grep` 0건). `x/stablenet/profile.go:35`가 구현하고, 앱이 `pkg/app/app_bootstrap.go:234`에서 받아 저장소에 `SetKnownTokens`로 넣는다(`pkg/storage/pebble_helpers.go:14`) |
| D6. `fetchedBlock.geth`를 없앤다 | 충족(#328) | 처음 실행 때는 `pkg/fetch/fetched.go`에 `geth`, `gethReceipts` 필드가 있었다. `635154ad`에서 `grep -rnE 'geth \*types\.Block\|gethReceipts' pkg/fetch`의 운영 코드 결과는 0건이다. 운영 코드의 `BlockToGeth` 호출은 `pkg/source/facts/client.go:20` 하나뿐이다. 이벤트는 `events.NewBlockEvent(*model.Block)`로 만든다. 골든 `TestGoldenEventEncodings`가 옛 코드와 같은 바이트를 고정한다 |
| D7. 두 `store.go`를 합치지 않고 특성화가 있다 | 충족 | `x/arc/nativestore/store.go`와 `x/stablenet/executor/nodestore/store.go`가 따로 있다. 두 패키지에 `store_characterization_test.go`와 `store_divergence_test.go`가 있고 `make test-chain CHAIN=arc`, `make test-executor-stablenet`에서 통과한다. 설계는 `design-f2a.md` |
| D8. `x/stablenet/nativecfg`가 표준 라이브러리 전용 새 모듈이다. `execwire`는 체인 중립이다 | 충족 | `x/stablenet/nativecfg/go.mod`에 `require`가 없다. `go list -deps ./...`에서 표준 라이브러리 밖은 자기 자신뿐이다. 쓰는 곳은 `x/stablenet/executor/nodebackend`와 `x/stablenet/preflight`다. `execwire`의 Go 소스에는 go-ethereum, `x/stablenet`, `x/arc` import가 없다. Makefile(`:121-124`, `:90`, `:114`)과 `.github/workflows/ci.yml:61,83,166`, `docs/CI.md:22`에 모듈별 단계가 있다 |
| D9. 비잔티움 이전 영수증은 오류로 멈춘다 | 충족 | `pkg/chains/profile.go:26` `ErrPreByzantiumReceipt`. `pkg/chains/evm/binary.go:31`이 같은 값을 노출하고 `internal/source/era/source.go:108`, `pkg/fetch/prebyzantium_test.go`가 멈춤을 검사한다. `validation-h2.md`에 RED 7개 실행 기록이 있다 |
| D10. `0x16`의 기본 수수료 없음 가스 가격이 `GasFeeCap`이다 | 충족 | `x/stablenet/feedelegation.go:36`이 `NoBaseFeeGasFeeCap`을 고른다. 옵션은 `options.go:42-43`, nil 방어는 `options.go:112`에 있다. RED 재현은 `validation-d10.md` |
| D11. SetCode는 모델 `AuthList`를 쓴다 | 충족 | `pkg/features/aa/setcode.go:71`과 `:304`가 `tx.AuthList`를 읽는다. 같은 파일에 `Raw` 참조가 없다 |
| D12. 도우미가 모델 타입이 되고 공개로 남았다. E4-1은 없다 | 충족 | `pkg/features/aa/setcode.go`의 `ExtractSetCodeAuthorizationsFromTx`, `IsSetCodeTransaction`, `GetSetCodeAuthorizationCount`, `CalculateSetCodeIntrinsicGas`, `GetSetCodeGasBreakdown`이 `*model.Transaction`을 받는 공개 함수다. 비공개 `buildReceiptMap`, `getTransactionSender`도 모델 타입이다(`helpers.go:11,25`). E4-1은 4절대로 없다 |
| D13. `feature.Block`에 geth 뷰 필드가 없다 | 충족 | `pkg/feature/*.go` 비테스트 코드에 `Geth`가 없다. `pkg/feature/model_only_test.go:18` `TestBlockCarriesNoGethView`가 `PASS`다. 저장소 전체에서 `GethTx`, `GethReceipt`, `.Geth` 읽기는 `pkg/fetch/fetched.go`와 `gethconv`를 빼면 0건이다 |
| D14. aa 프로세서가 `pkg/features/aa`에 있다 | 충족 | `pkg/features/aa/`에 `setcode.go`, `userop.go`, `module.go`, `helpers.go`, `doc.go`가 있고 `pkg/fetch`에는 같은 이름의 파일이 없다. 이 패키지는 `core/types`를 가져오지 않는다. `TestAAProcessorsDoNotImportFetch`가 `pkg/fetch` 역방향 import를 막는다 |
| D15, D16 | 해당 없음 | README의 D15(JSON-RPC 필터 상한), D16(목록 `offset` 상한)은 Phase 0 결정이고 #297, #299로 머지됐다. Phase 2 범위가 아니라 검사하지 않았다 |

---

## 7. 확인하지 못한 것

| 번호 | 항목 | 이유 |
| --- | --- | --- |
| N1 | `go-wbft`, `go-wemix`의 실제 블록 | 자료가 없다. `capabilities/wbft`의 `go-wbft` 레이아웃(9필드)은 합성 벡터로만 검증했다(`validation-c.md`). `go-wemix` 프로필은 Phase 4다 |
| N2 | 실제 노드와 공개 RPC | 쓰지 않았다. 운영 HOLD다 |
| N3 | `x/stablenet/nativecfg`의 동작 | 모듈에 테스트 파일이 없다. `make test-nativecfg-stablenet`은 build와 vet만 통과한다. 옮기기 전 동작은 쓰는 쪽 테스트(`x/stablenet/preflight`, 실행기)가 간접으로 덮는다. 직접 테스트는 없다 |
| N4 | `execwire`를 이름으로 가리키는 결합 테스트 | 없다. 별도 모듈 구조가 막을 뿐이다(5.2절) |
| N5 | 각 단계의 RED 재실행 | 이번에 다시 돌리지 않았다. 단계별 검증서(`validation-a.md`, `-b`, `-d-h1`, `-d10`, `-h2`)의 기록을 인용했다 |
| N6 | `make test-race`, 전체 `make test-postgres`, `make test-executor-arc`(Rust) | 돌리지 않았다. Phase 2는 새 동시성 코드가 없다고 계획했고(`plan.md` §1), `Register`의 동시 호출은 `TestRegisterConcurrent`가 맡는다. 이 테스트의 `GOMAXPROCS=1 -race -count=200`은 돌리지 않았다 |
| N7 | Phase 2 단계 검증서의 호스트 부하 실패 | `validation-d-h1.md`, `-e1`, `-f1`, `-g`는 `x/arc/ingress`, `x/arc/collector`의 시간 초과를 적었다. 이번 실행에서는 같은 게이트가 모두 통과해 재현하지 못했다. 원인은 단계 기록대로 호스트 부하라고 본다(의견) |
| N8 | 단계 검증서가 적은 PR 직전 문제 | `validation-g.md`의 `gofmt` 지적(G1)은 `gofmt -l`을 추적된 Go 파일 1764개에 돌려 출력이 없는 것으로 확인했다 |

---

## 8. 후속 항목

- **e5가 남긴 외부 계약 두 가지.** 사용자 결정으로 올린다. 빠른 경로와 `outbox: false` 알림 페이로드는 go-ethereum 형식의 `Tx`, `Receipt`를 담는다. 그래서 `0x16` 트랜잭션이 타입 `0x2`와 다른 해시로 보인다. 아웃박스 블록 이벤트 안쪽 `header.hash`는 go-ethereum 규칙 해시이고, 바깥 `hash`는 모델 해시다. e5는 두 동작을 그대로 두었다.
- **e5 리뷰의 정보성 지적.** `TestGethViewDiffersFromModel`을 `gethconv` 쪽으로 옮긴다(F7). `gethconv.ReceiptsFromGeth`는 호출자가 없다(F6). 알림 단위 테스트에 모델 기반 트랜잭션 이벤트를 더한다(F5).
- **`TokenRepo`로 옮길 것.** #327 리뷰의 I1이다. `knownTokens`와 `tokenFetcher`를 `TokenRepo`가 갖게 한다.
- **`x/stablenet/nativecfg`에 테스트를 더한다.** 파일 스키마의 검증 경로를 모듈 안에서 직접 시험한다(N3).
- **체크리스트의 낡은 글.** e4 항목이 "머지 대기"로 적혀 있다. 이 PR은 칸만 고쳤고 글은 두었다.
- **Phase 3B로 넘기는 것.** `PostState` 모델 필드와 블롭 가스 가격(D9). era1이 블롭 가스 가격을 비워 두는 현재 동작은 `CLAUDE.md`가 설명한다.
- **Phase 4로 넘기는 것.** `wemixheader` 코드와 `go-wemix`·`go-wbft` 실제 블록 차등 검증.
- **다음 차수에 정할 것.** 두 `store.go`를 합칠지(D7). `design-f2a.md`의 우연 후보 둘(원본 락 해제 순서, 락 파일 모드)이 근거다.
- **P3A에 알린 변경.** #327이 `Store`에 `SetKnownTokens`를 더해 `pkg/storage/postgres/testdata/store-methods.txt`가 한 줄 늘었다. `TestStoreMethodSetUnchanged`의 기준이 바뀐 것이므로 P3A 문서가 이 줄을 기준으로 삼아야 한다.
- **설계서 범위 밖으로 둔 것.** `pkg/execution/blob_supply.go`의 Cancun 전용 제한(Prague, Fulu)은 의도된 보안 결정이라 사용자 결정으로 올린다. `BytecodeSize`는 P0-5 소유다.
