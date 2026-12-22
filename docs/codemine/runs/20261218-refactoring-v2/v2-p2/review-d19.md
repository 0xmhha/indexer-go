# V2-P2 D19 리뷰: 쓰지 않는 aa 도우미 삭제

기준 커밋: `08111d36`. 대상: 커밋하지 않은 변경 전체.

## 판정

반박하지 못했다. 운영 동작은 바뀌지 않았고 살아 있는 동작의 검증도 잃지 않았다. 머지를 막을 문제는 없다. 문서 문장 하나가 사실과 다르므로 고치는 것을 권한다.

## 지적 사항

### 1. 낮음: 타입 검사를 확인한다는 문장이 사실과 다르다

- 위치: `v2-p2/progress-d19.md:17`, `pkg/features/aa/aa_model_test.go:71-78`, `pkg/features/aa/setcode.go:54`
- 문서는 "SetCode가 아닌 트랜잭션을 무시하는 동작은 `TestSetCodeIgnoresOtherTypesAndEmptyAuthList`가 확인한다"고 적었다.
- `ProcessSetCodeTransactionAt`에서 `tx.Type != setCodeTxType` 검사를 지워도 `pkg/features/aa`와 `internal/features/aa` 테스트가 모두 통과한다. 테스트의 `legacyTx()`는 `AuthList`가 비어 있어 다음 검사(`len(authList) == 0`)에서 끝나기 때문이다.
- 기준 커밋에서도 같은 변이가 통과한다. 이번 삭제로 생긴 공백은 아니다.
- 고치는 방법은 둘 중 하나다. `AuthList`를 채운 비 SetCode 트랜잭션 사례를 더한다. 또는 문장을 "빈 `AuthList`와 함께 확인한다"로 낮춘다.

### 2. 참고: D19 근거 중 "밖에서 쓸 여지도 작다"는 약하다

- 위치: `README.md:118`
- 다른 모듈은 `internal/userop` 타입을 이름으로 쓸 수 없어 `UserOpIndexer`를 직접 구현하기 어렵다. 이 부분은 맞다.
- 하지만 엔진의 저장소를 `UserOpIndexer`로 타입 단언해 프로세서를 쓰는 길은 남는다. `internal/features/aa`가 `feature.Deps.Storage`에 그렇게 한다.
- 이 근거는 `ProcessUserOpsFromBlock`에만 해당한다. SetCode 순수 함수들은 밖에서 그대로 쓸 수 있었다.
- 저장소 밖 사용을 확인하지 못했다고 문서가 이미 밝히고 있어 결정을 바꿀 정도는 아니다.

### 3. 참고: 커밋할 때 인덱스 상태

`helpers.go`, `helpers_test.go` 삭제만 스테이징되어 있고 나머지는 스테이징 전이다. 인덱스만 커밋하면 빌드가 깨진다.

## 확인한 항목

1. **남은 운영 함수**: `setcode.go`, `userop.go`, `module.go`, `doc.go`를 기준 커밋과 비교했다. 더해진 비주석 줄이 없고, 남은 함수의 본문은 모두 같다. 바뀐 것은 `ProcessSetCodeTransactionAt`의 문서 주석, 삭제한 함수, `encoding/hex` import와 `var _` 줄뿐이다. `module.go`는 차이가 없다.
2. **남은 참조**: 모듈 일곱 개를 포함한 저장소 전체를 식별자 단위로 검색했다. 빌드 태그 파일, `docs/EXTENDING.md`, `docs/*.md`, `CLAUDE.md`, README를 포함해 `docs/codemine/runs` 밖에는 참조가 없다.
3. **삭제한 테스트**: 살아 있는 동작을 확인하던 단언은 잃지 않았다.
   - `TestSetCodeHelpersReadTheModel`의 `AuthIndex`, `TargetAddress`, `Nonce` 단언은 삭제한 `ExtractSetCodeAuthorizationsFromTx`의 결과를 본 것이다. 운영 경로에서 이 세 값을 각각 0으로 바꾸면 `internal/features/aa`의 골든 테스트가 실패한다. `pkg/features/aa` 테스트만으로는 잡지 못하며, 이 점은 전과 같다.
   - 배치 테스트의 저장 오류 전파는 `TestSetCodeStorageErrorFailsTheBlock`이 확인한다.
   - 옛 UserOp 테스트의 nil 영수증 건너뛰기는 삭제한 함수의 동작이다. 운영 경로는 `feature.Block.Transactions()`가 짝을 짓는다.
   - 기준 커밋에서 실행되던 남은 코드 블록 중 새로 실행되지 않게 된 블록은 0개다.
4. **D19와 진행 기록의 사실**
   - 삭제 대상은 공개 식별자 열 개, 비공개 도우미 둘이 맞다. 두 도우미는 `ProcessUserOpsFromBlock`만 썼다.
   - go-ethereum v1.16.5 `core.IntrinsicGas`는 인가 하나에 `params.CallNewAccountGas`(25,000)를 더한다(`core/state_transition.go:113-115`). 삭제한 도우미는 12,500을 더했다.
   - 배치 도우미는 저장 오류를 경고로 남기고 nil을 돌려줬다.
   - Phase 3B 이후 계획 폴더와 `refactoring-v2-design.md`에서 삭제한 이름이나 쓸 자리를 찾지 못했다.
   - 커버리지 수치가 맞다. 패키지 68.6%에서 59.5%, `ProcessUserOps` 76.2%에서 81.0%, `detectEntryPointTx` 80.0%에서 100%. 다른 남은 함수는 같다.
   - 변이 세 가지의 결과가 기록과 같다.
   - 틀린 문장은 지적 1번 하나다.
5. **공개 저장소 위생**: 추가된 줄과 새 진행 기록에서 티켓 ID, 로컬 절대 경로, 호스트 이름, 이모지, 도구 표기를 찾지 못했다.

## 실행한 것

| 실행 | 결과 |
|---|---|
| `go build ./...` | 종료 코드 0 (모듈 캐시 stat 기록 거부 경고 한 줄) |
| `go vet` (`pkg/features/aa`, `internal/features/aa`, `pkg/chains`) | 종료 코드 0 |
| `go test -count=1 -race` (같은 세 패키지) | 모두 ok |
| `golangci-lint run` (aa 두 패키지) | 0 issues |
| `check_ast_boundaries` 단위 테스트와 검사(그래프는 임시 폴더에 생성) | 31건 OK, 154 패키지, 새 위반 0 |
| `examples/receipts`, `examples/chainprofile`의 `go vet`, `go test` | 통과 |
| `-overlay` 기준 커밋 커버리지 비교 | 위 4번 항목 |
| 변이: `IsSetCodeTransaction` 항상 거짓 | `TestIsSetCodeTransaction_SetCode` 실패 |
| 변이: bundler 0 주소, 블록 해시 빈 값, `continue`를 `break`로 | 각각 `TestProcessUserOpsRecordsBlockHashAndSender` 실패 |
| 변이: `AuthIndex`, `Nonce`, `TargetAddress`를 0으로 | `pkg/features/aa` 통과, `internal/features/aa` 실패 |
| 변이: SetCode 타입 검사 제거(변경 후, 기준 커밋) | 두 패키지 모두 통과(지적 1번) |

소스와 테스트 파일은 고치지 않았다. lint, 경계 검사, 일부 overlay 테스트는 샌드박스가 Go 캐시 접근을 막아 샌드박스 밖에서 실행했다.

## 확인하지 않은 것

- 전체 테스트, `make lint` 전체, PostgreSQL 테스트, `pkg/app` 종단 테스트.
- `execwire`, `tools/astgraph`, `x/stablenet/nativecfg`, `x/stablenet/executor` 모듈의 테스트. 참조는 검색으로만 확인했다.
- 저장소 밖 프로젝트가 삭제한 함수를 쓰는지.
