# V2-P8-3 진행 기록: 마이그레이션 표

[plan.md](plan.md) §5.3과 [checklist.md](checklist.md)의 P8-3을 구현했다. 처음 기준은 main `63beed35`이고, 마지막 절에 적은 수정 위로 옮겼다.

## 바꾼 것

- [docs/frontend/MIGRATION.md](../../../../frontend/MIGRATION.md): 26행의 표와 대체 문서 23개를 새로 썼다.
- `docs/FRONTEND_MIGRATION.md`: 새 위치로 보내는 짧은 문서로 줄였다. 기존 절 제목은 남겼다.
- `docs/README.md`: 진입 항목 한 줄을 더했다.
- `pkg/app/frontend_migration_test.go`: `TestFrontendMigrationTable`과 표 읽기 단위 사례 `TestCheckMigration`이다.
- `pkg/app/frontend_test.go`: 스키마 구성, 목록 읽기, 실패 판정을 함수로 옮겼다. 두 테스트가 함께 쓴다. 기댓값은 그대로다.
- `known-invalid.txt`, `documents.json`, 스키마, resolver는 바꾸지 않았다.

## 결정과 이유

- **표와 문서를 나눴다.** Markdown 표 칸에는 코드 블록을 넣을 수 없다. 표는 id 링크로 아래 절을 가리킨다.
- **표 범위를 주석 두 줄로 표시했다.** 문서의 다른 표와 섞이지 않는다. 잘못된 행은 줄 번호와 함께 실패한다.
- **현행 에러도 검사한다.** 손으로 고치는 문서라 에러 문장이 낡을 수 있다. 순서가 바뀌는 "Did you mean" 제안은 뺀다.
- **목록에 없는 행은 허용하지 않는다.** 처음 계획의 "해소됨" 표시는 만들지 않았다. 항목이 고쳐지면 행을 지운다.
- **대체 문서는 별칭을 쓴다.** 뜻이 같은 필드만 옛 이름으로 돌려 준다. 프론트엔드의 결과 처리 코드를 덜 고쳐도 된다.
- **일반 안내를 `MIGRATION.md` 끝에 옮겼다.** `docs/frontend/README.md`는 P8-1의 일이라 아직 없다. P8-1에서 다시 나눌 수 있다.

## 확정한 분류

| 종류 | 건수 |
| --- | --- |
| `renamed` | 2 |
| `changed` | 14 |
| `not served` | 10 |

초안의 16/5/5와 다르다. 계획서 §5.3을 고쳤다.

## RED

문서가 없는 상태에서 `TestFrontendMigrationTable`이 실패했다. 항목 26건 전부와 표 부재를 보고했다.

```
../../docs/frontend/MIGRATION.md: missing from the table: lib/apollo/queries/aa.ts GetAccountDeployment
... (26건)
../../docs/frontend/MIGRATION.md: the table is not between <!-- migration-table --> and <!-- /migration-table -->
FAIL	github.com/0xmhha/indexer-go/pkg/app
```

`TestCheckMigration`은 읽기 함수와 함께 썼으므로 이 실행에서 이미 통과했다. 옛 코드에 대한 RED 증거는 아니다.

## GREEN

```
--- PASS: TestFrontendMigrationTable
--- PASS: TestCheckMigration
    frontend_test.go:195: 137 documents, 26 known invalid
--- PASS: TestFrontendDocuments
ok  	github.com/0xmhha/indexer-go/pkg/app
```

`gofmt`, `go vet`, `golangci-lint`(`pkg/app`, 0 issues), `check_docs.py`, `git diff --check`가 통과했다.

## 확인하지 않은 것

- 대체 문서는 빈 저장소에서 예제 변수로 한 번 실행했다. 데이터가 있는 체인에서는 실행하지 않았다.
  - `rpcProxyMetrics`는 빈 proxy 값이라 `internal error`였다. 유효성만 확인했다.
  - `transaction(hash:)`는 없는 해시에 `not found` 에러를 낸다.
  - 구독 문서는 유효성만 확인했고 연결은 하지 않았다.
- 테스트 바이너리는 두 체인 bundle을 모두 링크한다. `indexer` 바이너리별 스키마로는 따로 검증하지 않는다.
- JSON-RPC ABI 메서드 안내는 코드를 읽어 썼다. 호출해 보지 않았다.
- `indexer-frontend` 저장소의 현재 상태는 보지 않았다.
- `UserOperationEvent`를 내는 EntryPoint 코드는 보지 않았다. 배치는 색인기의 parser를 따른다.
- `logs`의 cursor 반복과 잘린 범위는 코드를 읽어 썼다. 데이터로 돌려 보지 않았다.
- 전체 테스트와 `-race`는 돌리지 않았다.

## 리뷰에서 바꾼 것

- **설명을 코드에 맞췄다.** `rpcProxyMetrics`의 0 값, `logs`의 `decoded`와 페이지 방식, 잘리는 범위, `Int`와 `BigInt`를 고쳤다.
- **대체 문서를 보탰다.** `gasUsed`를 고르게 했고 블록 로그에 `offset`을 더했다. `UserOperationEvent`의 배치를 적었다.
- **factory 조회.** `user-operations-page`를 함께 가리킨다. `paymaster`와 `blockNumber`가 있다. `smartAccounts`는 가벼운 목록으로 남겼다.
- **표 밖의 행을 막았다.** 표시 주석 밖의 행이 알려진 항목을 적으면 실패한다.
- **행과 문서가 맞는지 본다.** `renamed`와 `changed` 행은 같은 오퍼레이션 이름의 문서를 하나는 가리켜야 한다.
  - ERC-20과 ERC-721 링크를 바꿔 달면 실패한다.
  - 이름은 문서에 이미 있어 따로 적을 목록이 없다. 항목별 분류는 고정하지 않았다.
  - `not served` 행은 대체 문서의 이름이 달라 이 검사를 받지 않는다. 링크가 바뀌어도 잡지 못한다.
- **변수는 타입까지 본다.** `graphql-go`가 문서를 실행할 때 하는 변환을 그대로 쓴다. `Variable "$`로 시작하는 에러만 센다.

새 단위 사례 4건과 기대 문장을 바꾼 1건은 고치기 전 코드에서 모두 실패했다.

`fee per gas`는 `actualGasCost`를 `gasUsed`로 나눈 평균 지불 단가로 적었다. EntryPoint 코드는 이 저장소에 없어 확인하지 못했다.

## 먼저 들어간 수정에 맞춘 것

이 문서를 쓰는 동안 발견한 동작 네 가지가 다른 변경으로 고쳐졌다. 표와 대체 문서를 다시 맞췄다.

- `depositMintProposals`: `requester`, `beneficiary`, `bankReference`와 시각을 돌려준다. 옛 문서에 남은 오류는 `status` 인자 하나다.
- `logs`: `after`로 이어 읽는다. 로그 대체 문서가 `offset` 대신 cursor를 쓴다.
- `rpcProxyMetrics`: 노드에 보낸 요청을 센다. `queueDepth`만 늘 0이다.
- `installedModules`: `account`와 `moduleType`을 함께 적용한다.

## 범위 밖에서 본 것

고치지 않고 기록한다.

- `DepositMintProposal.depositId`는 늘 빈 문자열이다.
- `UserOperation`의 `callData`, gas 한도, 수수료, `signature`는 수집하지 않는데 non-null로 `0`이나 빈 값을 낸다.
