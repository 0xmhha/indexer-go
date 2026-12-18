# V2-P2-e4 E4-0 리뷰

## 1. 결론

머지할 수 있다. 다만 아래 F1을 이 브랜치에서 먼저 고치기를 권한다. 늦어도 E4-2를 시작하기 전에는 넣어야 한다.

- 변경은 테스트, 테스트 데이터, 문서뿐이다. 운영 코드는 바뀌지 않았다.
- 골든은 결정적이다. 새 테스트 두 개를 `-count=10`으로 돌렸고 20번 모두 같은 골든과 일치했다.
- 진행 기록의 변이 세 개를 다시 돌렸다. 모두 기록대로 실패했다.
- 내 변이 열 개를 더 돌렸다. 일곱 개는 잡혔다. 세 개는 잡히지 않았다(4장).
- 잡히지 않은 셋 중 하나(F1)는 E4가 실제로 만들 수 있는 회귀다. 나머지 둘은 E4의 변경 범위 밖이거나 `pkg/app` 테스트가 잡는다.

| ID | 심각도 | 판정 | 내용 |
| --- | --- | --- | --- |
| F1 | 중간 | 수정 필요 | 블록에 없는 영수증에 EntryPoint 로그가 없다. UserOperation이 쌍이 아닌 영수증을 읽게 되는 회귀를 놓친다 |
| F2 | 낮음 | 수정 필요 | `progress-e4-0.md:3`의 기준 main과 첫 커밋 설명이 rebase 전 상태다 |
| F3 | 낮음 | 범위 밖 | 번들러가 수수료 대납자로 바뀌는 회귀를 놓친다. 테스트에 대납 체계가 등록되지 않았다 |
| F4 | 낮음 | 범위 밖 | 모델 인가의 nil `ChainID`, `R`, `S` 입력과 값 공유는 골든이 볼 수 없다. E4-2의 단위 테스트 몫이다 |

---

## 2. 변경 범위

판정: OK.

`git diff --stat main...HEAD`는 네 파일이다.

| 파일 | 종류 |
| --- | --- |
| `internal/features/aa/handler_test.go` | 테스트(새 파일, 380줄) |
| `internal/features/aa/testdata/handle_block.golden` | 테스트 데이터(81줄) |
| `pkg/chains/evm/evm_test.go` | 테스트(`checkTx` 확장, `:122-135`) |
| `docs/.../v2-p2/progress-e4-0.md` | 문서 |

커밋은 두 개다. `e76d1a8 test: pin account abstraction feature outputs`, `9943143 docs: record v2-p2-e4-0 progress`. 기준은 main `b29b71f`다. 커밋 메시지와 새 테스트에 티켓 번호 같은 내부 식별자는 없다(`grep -E '[A-Z]{2,}[0-9]*-[0-9]+'`, `evm_test.go:52`의 기존 `CP-1`만 나온다).

설계(`design-e4.md:221`)의 커밋 제목은 `feature storage`인데 실제는 `feature outputs`다. 의미 차이는 없다.

---

## 3. 회귀별 검사

각 항목은 E4-2~E4-4가 낼 수 있는 회귀를 골든이 잡는지 본다. "변이"는 운영 코드를 임시로 바꾼 실험이다. 번호는 4장 표와 같다.

### SetCode 권한자 복원

판정: OK.

- 골든은 인가 다섯 개의 `authorityAddress`, `r`, `s`, `yParity`를 모두 고정한다(`handle_block.golden:2-6`).
- 권한자는 서명 해시에서 복원한다(`setcode.go:179`). `ChainID`, `Nonce`, `Address`, `R`, `S`, `V` 중 하나만 달라져도 주소가 바뀐다. 그래서 E4-2가 `AuthToGeth`를 잘못 쓰면 골든이 깨진다.
- 변이 M1(`YParity` +1)은 골든에서 실패했다.
- 잡지 못하는 것: 모델 `AuthList`와 `Raw`가 서로 다른 입력. 시나리오의 유형 4는 `RecoverTx`로 만들어 둘이 늘 같다(`handler_test.go:86`). 이는 Q1(A)의 전제라 의도된 공백이다. 변이 M2(`ConvertTx`의 `AuthList` 논스 +1)는 지금 골든을 통과한다. 지금 프로세서는 뷰의 `Raw`를 읽기 때문이다. 대신 `TestGethViewDiffersFromModel`과 `TestDecodeMatchesGoEthereum`이 잡는다. E4-2 뒤에는 프로세서가 `AuthList`를 읽으므로 골든도 잡게 된다(코드 읽기로 판단, 실행 안 함).

### chainId 0

판정: OK.

- 인가 (b)가 `"chainId":0`, `applied:true`로 고정된다(`handle_block.golden:4`). 위임 해제도 고정된다(`:8`).
- 변이 G4(0인 `ChainID`를 nil로 저장)는 골든에서 실패했다. diff는 `"chainId":0` → `"chainId":null`이다. 설계 규칙 1의 함정을 잡는다.
- 잡지 못하는 것: 기록이 모델의 `*big.Int`를 그대로 가리키는 경우. 직렬화 값이 같아서 골든은 모른다. 모델 `ChainID`가 처음부터 nil인 입력도 없다. `RecoverTx`는 항상 nil이 아닌 값을 만든다(`gethconv.go:197`). 둘 다 E4-2의 `TestSetCodeRecordCopiesBigInts` 몫이다(F4).

### 논스 오버플로

판정: OK.

- 인가 (d)가 `nonce_overflow`, `applied:false`로 고정된다(`handle_block.golden:6`). 권한자 통계는 늘어난다(`:13`). 이 동작도 함께 고정된다.
- 잡지 못하는 것: 실패한 트랜잭션 안의 오버플로 인가. 검사 순서가 바뀌어 실패 트랜잭션의 `Error`가 `""`로 바뀌는 회귀는 놓친다(`setcode.go:218-231`, 코드 읽기로 판단).

### 서명 없음

판정: OK.

- 인가 (c)가 `recovery_failed`, 권한자 0 주소, `"r":0,"s":0`으로 고정된다(`handle_block.golden:5`). 권한자 통계를 건너뛰는 것도 고정된다(0 주소 통계의 `asAuthorityCount`가 0, `:9`).
- 변이 G5(0인 `R`, `S`를 nil로 저장)는 골든에서 실패했다.
- 잡지 못하는 것: `invalid_signature` 분기(`setcode.go:223`). 설계 규칙 2대로 지금 도달할 수 없다. 모델 `R`, `S`가 nil인 입력도 없다. 규칙 2의 `x == nil` 검사를 빠뜨리면 nil 역참조가 나지만 골든으로는 재현되지 않는다(F4).

### 실패한 영수증

판정: OK.

- 트랜잭션 1(실패, 유형 4)은 `applied:false`, `error:""`이고 위임 키가 없다(`handle_block.golden:2`).
- 트랜잭션 5(실패)의 모듈 설치는 빠지고 UserOperation `0x0333`은 색인된다(`:56`).
- 변이 G7(UserOperation이 실패 영수증을 건너뜀)과 G8(모듈이 실패 영수증을 건너뛰지 않음)은 둘 다 골든에서 실패했다.
- 잡지 못하는 것: nil 영수증. 운영 쌍에는 항상 영수증이 있어 위험은 낮다.

### go-ethereum이 디코드하지 못하는 `0x16`

판정: OK.

- 트랜잭션 2는 손으로 만든 `0x16` 모델이다. `Raw`는 디코드되지 않는 다섯 바이트다(`handler_test.go:173-179`).
- `TestGethViewDiffersFromModel`이 뷰의 유형이 `DynamicFeeTxType`이고 해시가 다르다는 것을 고정한다(`:343-348`).
- 골든은 UserOperation의 `transactionHash`가 모델 해시 `0x1616...`임을 고정한다(`handle_block.golden:54-55`). 뷰 해시로 바뀌면 깨진다.
- 잡지 못하는 것: 실제 StableNet 디코더가 만드는 모델. 수수료 대납 확장도 없다. 디코더 위치는 P2-a 몫이므로 이 단계에서는 문제가 아니다.

### 번들러는 모델 `From`

판정: OK. 공백 하나는 F3로 적는다.

- 번들러 `0x6813...`(트랜잭션 2)와 `0x1eff...`(트랜잭션 5)가 레코드, 색인, 통계에 고정된다(`handle_block.golden:54-56`, `:61-63`, `:73-74`).
- 변이 G9(번들러를 뷰 트랜잭션의 서명자로 복원)는 골든에서 실패했다.
- 잡지 못하는 것: 대납자를 번들러로 쓰는 회귀. 변이 G1은 골든을 통과했다. 이 테스트 바이너리에는 대납 체계가 등록되지 않아 `feature.DelegatedFeePayer`가 늘 거짓이다(`pkg/chains/feedelegation.go:59-68`). E4는 `Sender`를 바꾸지 않으므로(`aa.go:132`) 범위 밖이다.

### EntryPoint 버전

판정: OK.

- 세 레코드 모두 `"entryPointVersion":"v0.7"`이다(`handle_block.golden:54-56`).
- 내 변이 M4(`userop.go:264`의 버전을 `v0.6`으로 고정)는 골든에서 실패했다.
- 잡지 못하는 것은 셋이다. v0.6 주소, 설정으로 더한 EntryPoint, 한 영수증의 두 EntryPoint다. 변이 G3(설정을 무시하고 알려진 주소만 봄)은 골든을 통과했다. 하지만 `pkg/app`의 `TestConfiguredEntryPoints`와 `TestMultiChainEntryPoints`가 같은 변이에서 실패했다. 두 테스트는 E4-2의 GREEN 명령에 들어 있다(`design-e4.md:300`). 그래서 OK로 본다.

### 모듈 설치와 해제의 짝

판정: OK.

- 트랜잭션 4가 설치 M1, 잘못된 로그, 설치 M5, 해제 M1, 기록 없는 해제 M2를 담는다(`handler_test.go:222-228`).
- 골든은 M1의 `active:false`, `removedAt`, 통계 `activeInstalls:0`을 고정한다. M2는 키도 통계도 없다(`handle_block.golden:37-42`).
- 로그 순서를 뒤집으면 해제가 `ErrNotFound`로 건너뛰어져 M1이 활성으로 남는다. 골든이 깨질 것이다(코드 읽기로 판단, 실행 안 함).
- 잡지 못하는 것: 다른 블록의 해제, 해제 뒤 재설치, 설치와 해제의 모듈 유형이 다른 경우. 이 로직은 저장 코드에 있고 E4가 건드리지 않는다.

### 블록에 없는 트랜잭션의 영수증

판정: 수정 필요(F1).

- 모듈 쪽은 OK다. 마지막 영수증의 M4 설치가 고정된다(`handle_block.golden:39`). 변이 G6(모듈이 쌍의 영수증만 읽음)은 골든에서 실패했다.
- SetCode 쪽은 해당이 없다. 트랜잭션이 없으면 처리할 인가가 없다. 영수증 없는 트랜잭션 6이 반대 방향을 고정한다(`handler_test.go:296`).
- UserOperation 쪽에 공백이 있다. 그 영수증에는 모듈 로그만 있다(`handler_test.go:240-241`). 변이 G2(UserOperation이 쌍이 아닌 영수증도 읽음)는 골든을 통과했다. E4-2가 모듈처럼 `b.Receipts`를 넘기도록 "정리"하면 이 회귀가 생긴다. 설계 규칙 5(`design-e4.md:181`)가 막으려는 바로 그 동작이다.

고치는 방법: 그 영수증에 알려진 EntryPoint v0.7의 `UserOperationEvent`를 하나 더한다. 지금 코드는 이 로그를 읽지 않으므로 골든은 바뀌지 않는다. 직접 확인했다. 아래 변경으로 골든이 `-update` 없이 통과했고, 같은 상태에 G2를 얹자 골든이 실패했다. 확인 뒤 되돌렸다.

```go
mkLog(orphanTx, 99, entryPoint, func() []common.Hash {
	ts, _ := userOpEvent(common.Hash{0x04, 0x44}, smartAccount2, common.Address{}, 2, 1, 1, 1)
	return ts
}(), concat(word(2), word(1), word(7), word(6))),
```

---

## 4. 변이 실험

각 변이는 파일을 그 자리에서 고치고 테스트를 돌린 뒤 `git checkout -- <파일>`로 되돌렸다. 매번 `git status --porcelain`이 비어 있었다.

| ID | 바꾼 곳 | 결과 | 실패한 테스트 |
| --- | --- | --- | --- |
| M1 | `pkg/fetch/setcode.go:172` `YParity: auth.V + 1` | 잡힘 | `TestHandleBlockGolden` |
| M2 | `pkg/core/gethconv/gethconv.go:197` 모델 `AuthList` 논스 +1 | 잡힘 | `TestGethViewDiffersFromModel` (`authorization 0`), `TestDecodeMatchesGoEthereum` (`authorization 0 nonce`) |
| M3 | `gethconv.go:221` `Time: m.Time + 1` | 잡힘 | `TestHandleBlockGolden`, `TestGethViewDiffersFromModel` |
| M4 | `pkg/fetch/userop.go:264` 버전을 `v0.6`으로 고정 | 잡힘 | `TestHandleBlockGolden` |
| G1 | `internal/features/aa/aa.go:132` 대납자가 있으면 번들러로 | 놓침 | 없음 (F3) |
| G2 | `aa.go:134` 앞에서 쌍이 아닌 영수증도 UserOperation에 넘김 | 놓침 | 없음 (F1) |
| G3 | `userop.go:145` 설정 대신 `userop.KnownEntryPoints` | aa 골든은 놓침 | `pkg/app`의 `TestConfiguredEntryPoints`, `TestMultiChainEntryPoints`가 잡음 |
| G4 | `setcode.go:170` 0인 `ChainID`를 nil로 | 잡힘 | `TestHandleBlockGolden` (`"chainId":null`) |
| G5 | `setcode.go:173-174` 0인 `R`, `S`를 nil로 | 잡힘 | `TestHandleBlockGolden` |
| G6 | `aa.go:154` 모듈에 쌍의 영수증만 넘김 | 잡힘 | `TestHandleBlockGolden` |
| G7 | `aa.go:131` UserOperation이 실패 영수증을 건너뜀 | 잡힘 | `TestHandleBlockGolden` |
| G8 | `pkg/fetch/module.go:55` 실패 영수증도 처리 | 잡힘 | `TestHandleBlockGolden` |
| G9 | `aa.go:132` 번들러를 뷰 트랜잭션 서명자로 | 잡힘 | `TestHandleBlockGolden` |

M1~M3은 `progress-e4-0.md` 2장의 세 변이다. 결과가 기록과 같다. 요청받은 내 변이는 M4(EntryPoint 버전)와 G9(번들러)다. 나머지는 공백을 찾으려고 더 돌렸다.

---

## 5. 골든 형식과 결정성

판정: OK.

- 키는 `%q`로, 값은 `json.Valid`이면 JSON 그대로, 아니면 16진수로 적는다(`handler_test.go:302-308`). 사람이 리뷰할 수 있다.
- 블록과 트랜잭션 키는 덤프하지 않는다. aa 접두사 열 개만 본다(`:41-46`).
- 블록을 먼저 저장해 통계 시각이 벽시계로 떨어지지 않는다(`:291`). 골든의 모든 시각이 `2023-11-14T22:13:20Z`(1,700,000,000)라서 확인된다.
- `updateStats`는 맵 셋을 돈다(`userop.go:300`, `:366`, `:378`). 키마다 따로 읽고 쓰므로 순서가 값에 들어가지 않는다. 번들러 맵에는 키가 둘 있어 순서가 실제로 바뀐다. 페이마스터와 팩토리 맵은 키가 하나라 순서 실험이 되지 않는다. 다만 같은 이유로 결과가 같다(코드 읽기로 판단).
- `-count=10`에서 `TestHandleBlockGolden` 10/10, `TestGethViewDiffersFromModel` 10/10이 통과했다. 매번 같은 골든 파일과 바이트 단위로 비교하므로 출력이 한 번도 바뀌지 않았다는 뜻이다. `TestDecodeMatchesGoEthereum`도 `-count=10`에서 통과했다.
- 참고: 값이 JSON인지 16진수인지는 바이트로 정해진다. 이론적으로 숫자만 담은 바이너리 값은 JSON으로 출력된다. 출력이 바이트의 함수라서 결정성에는 영향이 없다. 고칠 필요는 없다.

---

## 6. PostgreSQL 건너뛰기

판정: OK. 공백은 범위 밖으로 적는다.

- 건너뛰기는 `INDEXER_TEST_DRIVER=postgres`일 때만 일어난다(`handler_test.go:280-282`). `make test-postgres`의 기본 패키지 목록에는 `internal/features/aa`가 없다(`scripts/test-postgres.sh:9`). 그래서 평소에는 걸리지 않는다.
- `TestPostgresMatchesPebble`(`pkg/app/postgres_test.go:76`)의 `evm` 시나리오는 aa 기록을 실제로 만든다. 기본 키 공간에 SetCode(`keyspace.txt:78-81`, `:351-354`), UserOperation(`:22`, `:82`, `:113`, `:411-414`), 모듈(`:50-51`, `:348-350`) 키가 있다. aa 기능은 기본으로 켜져 있다(`aa.go:38`, `:109`, `:143`).
- 포트 덤프는 SetCode 인가와 통계, 위임, UserOperation, 스마트 계정, 모듈과 모듈 통계를 읽는다(`postgres_test.go:188-191`, `:224-237`, `:267-270`).
- `stablenet` 시나리오에는 aa 키가 없다(`keyspace-stablenet.txt` `grep` 0건).
- 이것으로 충분하다고 본다. E4는 저장 코드를 바꾸지 않는다(`design-e4.md:194-197`). 드라이버 사이의 동치는 E4가 건드리는 층 아래에 있다.
- 범위 밖 공백: 포트 덤프는 번들러, 페이마스터, 팩토리 통계를 읽지 않는다. `BuildDefault`에는 `chainId` 0, `recovery_failed`, 논스 오버플로, 실패 영수증이 없다. P3A가 `pkg/storage/postgres`의 aa 파일을 바꿀 때 다룰 일이다.

---

## 7. 문서

### F2 진행 기록의 기준

판정: 수정 필요(낮음).

`progress-e4-0.md:3`은 "기준 main은 `875939b`이고, 첫 커밋은 설계 문서를 cherry-pick한 것"이라고 적는다. 지금 브랜치는 `b29b71f` 위에 있다. 설계 문서는 #280(`2858a5b`)으로 이미 머지됐다. 브랜치에 cherry-pick 커밋은 없다. rebase 뒤 상태로 고쳐야 한다.

### F4 E4-2 단위 테스트에 더할 것

판정: 범위 밖(E4-2).

설계는 `TestSetCodeRecordCopiesBigInts`에 nil `ChainID`와 처리 뒤 모델 `R` 변경을 넣는다(`design-e4.md:292`). nil `R`, `S` 입력도 넣기를 권한다. 규칙 2(`:178`)의 nil 검사를 빠뜨리면 패닉이 나는데, 골든은 이 입력을 만들 수 없다.

---

## 8. 확인하지 않은 것

- `make test-ci-short`와 `make test-postgres`는 돌리지 않았다. 지시에 따른 것이다.
- PostgreSQL에서 aa 골든 시나리오를 돌리지 않았다.
- 3장에서 "코드 읽기로 판단"이라고 적은 항목은 변이로 확인하지 않았다.
