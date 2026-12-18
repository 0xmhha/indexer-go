# V2-P2-e4 E4-0 진행 기록

브랜치는 `test/aa-feature-golden`이다. 처음에는 `875939b` 위에 설계 문서를 cherry-pick해 시작했다. 설계 문서가 main(#280)에 들어가 rebase 때 그 커밋은 빠졌고, 아래 커밋 해시는 rebase 전 값이다. 이 단계는 테스트만 더한다. 운영 코드는 바꾸지 않았다.

## 1. 새 테스트가 고정하는 것

| 테스트 | 파일 | 고정하는 것 |
| --- | --- | --- |
| `TestHandleBlockGolden` | `internal/features/aa/handler_test.go` | 세 기능이 한 블록에서 쓰는 aa 키와 값 전부 |
| `TestGethViewDiffersFromModel` | 같은 파일 | geth 뷰가 모델과 다른 곳과 같은 곳 |
| `checkTx` 확장 | `pkg/chains/evm/evm_test.go` | 체인 디코더의 `AuthList` 원소별 값 |

### 골든

`feature.Build`로 `aa.eip7702`, `aa.erc4337`, `aa.erc7579`를 만들고 `Pipeline.HandleBlock`을 한 번 부른다. 뷰는 `gethconv.BlockToGeth`와 `gethconv.ReceiptsToGeth`로 채운다. 블록은 먼저 `SetBlock`으로 저장하므로 블록 시각이 벽시계로 떨어지지 않는다. 저장소는 Pebble이다. 덤프는 aa 접두사 열 개만 대상으로 하고 `testdata/handle_block.golden`에 쓴다. `-update`로만 다시 쓴다.

블록은 번호 100, 시각 1,700,000,000이다. 모델 해시는 go-ethereum 해시와 다르고 `Extra`는 97바이트다.

| 번호 | 트랜잭션 | 영수증 | 확인되는 동작 |
| --- | --- | --- | --- |
| 0 | 유형 4, 인가 넷 | 성공 | 위임 설정, `chainId` 0 인가의 위임 해제, 서명 없는 인가의 `recovery_failed`, 논스 2^64-1의 `nonce_overflow` |
| 1 | 유형 4, 인가 하나 | 실패 | 기록은 남고 `Applied=false`, 위임 상태는 바뀌지 않는다 |
| 2 | `0x16` 모델(go-ethereum이 디코드하지 못함) | 성공 | EntryPoint v0.7 로그. 번들러는 모델 `From`이다. 팩토리와 페이마스터, 리버트 사유, 잘못된 로그와 다른 주소 로그 무시 |
| 3 | 레거시 | 성공 | 알려지지 않은 주소의 `UserOperationEvent`는 색인하지 않는다 |
| 4 | 레거시 | 성공 | 모듈 설치 둘, 잘못된 설치 로그 건너뛰기, 해제, 설치 기록 없는 해제 건너뛰기 |
| 5 | 레거시 | 실패 | 모듈은 건너뛰고 UserOperation은 색인한다(지금 동작 그대로) |
| 6 | 유형 4 | 없음 | 쌍이 없으므로 SetCode 기록이 생기지 않는다 |
| 영수증만 | 블록에 없는 `TxHash` | 성공 | 모듈은 쌍이 아니라 영수증 전부를 돈다 |

테스트는 `b.Transactions()`가 6쌍인 것도 확인한다(영수증 없는 6번이 빠진다).

### 뷰 손실

`TestGethViewDiffersFromModel`은 `gethconv.BlockToGeth`를 직접 부른다. 다음을 단언한다.

- 뷰 블록 해시가 모델 해시와 다르다. 번호와 시각은 같다.
- `0x16`의 뷰 트랜잭션은 `DynamicFeeTxType`이고 해시가 모델과 다르다.
- 유형 4의 뷰 해시는 모델과 같다. 뷰의 `SetCodeAuthorizations()`는 모델 `AuthList`를 `gethconv.AuthToGeth`로 바꾼 값과 원소마다 같다. 모델 `ChainID`, `R`, `S`는 nil이 아니다.
- 영수증 변환은 상태, `TxHash`, 로그의 `Index`, `Topics`, `Data`, `TxHash`를 그대로 둔다.

### 디코더 비교

`pkg/chains/evm/evm_test.go`의 `checkTx`는 `AuthList`의 길이만 봤다. 이제 원소마다 `ChainID`, `Address`, `Nonce`, `V`, `R`, `S`를 go-ethereum 값과 비교한다. JSON 경로와 바이너리 경로가 같은 함수를 쓴다.

## 2. RED 증거

운영 코드를 임시로 한 줄 바꿔 테스트가 실패하는 것을 확인했다. 매번 `git checkout`으로 되돌렸고 `git status`에 운영 파일이 없다.

| 임시 변경 | 실패한 테스트 |
| --- | --- |
| `pkg/fetch/setcode.go`: `YParity: auth.V + 1` | `TestHandleBlockGolden` (`Not equal`, 골든 diff) |
| `pkg/core/gethconv/gethconv.go` `ConvertTx`: 모델 `AuthList` 논스에 `+1` | `TestGethViewDiffersFromModel/set_code_keeps_its_hash_and_authorizations` (`authorization 0`), `pkg/chains/evm` `TestDecodeMatchesGoEthereum` (`authorization 0 nonce`) |
| `gethconv.go` `BlockToGeth`: `Time: m.Time + 1` | `TestHandleBlockGolden`(모듈 시각), `TestGethViewDiffersFromModel` |

## 3. 게이트

게이트 결과는 아래 표와 같다. 로그는 작업 폴더 밖 스크래치에 남겼다.

| 게이트 | 결과 |
| --- | --- |
| `go build ./...` | 통과 |
| `go vet` (`internal/features/aa`, `pkg/chains/evm`) | 통과 |
| `GOTOOLCHAIN=go1.26.8 make lint` | 0 issues |
| `go test -count=1` aa, evm, `pkg/feature`, `pkg/fetch` | 통과 |
| 새 테스트 `-count=3` | 통과(골든이 세 번 같다) |
| `pkg/app -run TestGolden` | 통과 |
| `make test-ci-short` 첫 실행 | EXIT=2. `pkg/app`이 10분 제한에 걸렸고 `x/arc/ingress`, `x/arc/nativeops`가 실패했다. 호스트 부하 때문이다 |
| 위 셋을 `-short`로 단독 재실행 | `x/arc/ingress` 196s, `x/arc/nativeops` 54s, `pkg/app` 537s 모두 통과 |
| `execwire`, `x/stablenet/executor` 서브모듈 `-short` | 통과(첫 실행은 앞 단계 실패로 도달하지 못해 따로 돌렸다) |

`pkg/app`은 단독으로도 537초가 걸려 10분 제한에 가깝다. 이번 변경과 무관한 호스트 부하 문제로 본다. 확인한 근거는 단독 재실행 통과뿐이고 원인 분석은 하지 않았다.

## 4. 설계와 다른 점

- 6번 트랜잭션을 설계의 "레거시"가 아니라 영수증 없는 유형 4로 했다. 쌍이 없을 때 SetCode가 실제로 건너뛰는지 확인하려는 것이다.
- 설계는 골든 값을 16진수로 적으라고 했다. 이 골든은 값이 JSON이면 JSON 그대로, 아니면 16진수로 적고 키는 `%q`로 적는다. 사람이 리뷰할 수 있게 한 것이다.
- PostgreSQL에서는 건너뛴다. 이 패키지에는 PostgreSQL 테스트 DB 도우미가 없다. `INDEXER_TEST_DRIVER=postgres`이면 이유를 적고 `Skip`한다. 저장소 동치는 `pkg/app`의 `TestPostgresMatchesPebble`이 본다.
- 기능 쪽 `updateStats`의 맵 순회가 값에 영향을 주지 않는다는 설계의 판단을 `-count=3`으로 확인했다. 세 번 모두 같은 골든을 만들었다.

## 리뷰 뒤 보강

- 블록에 없는 영수증에 v0.7 EntryPoint의 `UserOperationEvent`를 더했다(리뷰 F1). 골든은 바뀌지 않는다. UserOperation이 쌍이 아닌 영수증까지 읽는 회귀를 이제 골든이 잡는다.
