# V2-P2-a progress

## 브랜치와 커밋

- 브랜치: `refactor/feedelegation-capability` (기준 main `5a986be`)
- worktree: `.claude/worktrees/agent-a5feb4402dc00b9a8`
- `6757f5a` test: 저장 확장의 바이트 형태를 고정한다(레코드 골든, 확장 이름).
- `fbb6f06` refactor: `pkg/chains/capabilities/feedelegation`을 만들고 `x/stablenet`을 얇은 래퍼로 바꾼다.
- `b64e85d` test: 중립 coupling 테스트를 더한다.
- 이 문서 커밋은 별도다.

## 끝낸 항목

- 특성화 테스트: 레코드 RLP 골든, 확장 이름 `stablenet.fee_delegation`, `Invalid` 선택 필드. 이동 전에 GREEN을 확인했다.
- RED: capability 패키지가 없어 `register_test.go`가 빌드 실패했다. 구현 뒤 GREEN이다.
- capability: `New`(등록 없음), `Register`(한 번만 등록, 같은 옵션이면 같은 값, 다른 옵션이면 `ErrConflictingOptions`).
- 옵션 `WithInvalidFeePayerPolicy`(`AcceptAndMark`/`Reject`)와 `WithNoBaseFeeRule`은 둘 다 필수다. 빠지면 `ErrMissingOption`이다.
- `x/stablenet`은 같은 공개 이름을 별칭과 래퍼로 유지한다. 기존 테스트 파일 수정은 0건이다.
- `x/stablenet/anzeon.go`의 BaseFee 없는 경로는 `NoBaseFeeGasPrice`를 호출한다. 결과는 같다(`GasFeeCap` 규칙, 0x16 가스 가격은 FeeCap).
- coupling: `TestCapabilitiesStayChainNeutral`. capability는 `x/`, `pkg/app`, `cmd/`를 import하지 못하고, `pkg/chains` 밖 패키지는 capability를 import하지 못한다.

## 계획과 다른 점

- 스킴 이름을 `stablenet`에서 `feedelegation`으로 바꿨다(메모리 이름이며 저장되지 않는다). 저장 확장 이름은 그대로다.
- `x/stablenet/binary.go`를 삭제했다(내용이 capability로 이동했다).
- 오류 문구 접두사가 `stablenet:`에서 `feedelegation:`으로 바뀌었다. 테스트가 접두사를 검사하지 않음을 grep으로 확인했다.
- D10은 보존했다. `NoBaseFeeGasFeeCap`을 고른다. `NoBaseFeeMinTipFeeCap`(go-stablenet 규칙)은 선택지로만 노출한다.
- 새 RED를 "다른 옵션으로 두 번 부르면 panic하지 않는다"로 썼다. 현행 `x/stablenet` 코드로는 컴파일되는 RED를 만들 수 없어 빌드 실패를 RED로 삼았다.

## 실행한 명령

게이트 결과는 아래 "게이트"에 적는다.

## 게이트

- `go build ./...`, `go vet ./...`: 통과.
- `GOTOOLCHAIN=go1.26.8 make lint`: 0 issues.
- `make test-ci-short`: EXIT=2. 실패는 `x/arc/collector`, `x/arc/ingress`, `x/arc/nativeops`뿐이다. 원인은 Rust 네이티브 하위 프로세스가 `signal: killed`, `context deadline exceeded`로 끝난 것이다. 여러 에이전트가 쓰는 호스트의 부하로 보인다. 이 패키지는 이번 변경과 import 관계가 없다.
- 위 세 패키지를 단독으로 `go test -short -count=1` 다시 실행했다. 모두 통과했다(collector 8s, nativeops 24s, ingress 58s). 전체 `make test-ci-short`를 깨끗하게 다시 돌리지는 못했다.
- `make test-chain CHAIN=stablenet`: EXIT=0.
- `make test-chain CHAIN=arc`: EXIT=0.
- `make test-examples`: EXIT=0.
- `TestGoldenKeyspaceStableNet`와 `pkg/app` API 스냅샷은 `make test-ci-short`에 포함되어 통과했다. `testdata`에는 변경이 없다.

## 남은 일

- 없다. P2-c는 `x/stablenet/profile.go`를 이어서 바꾼다. 이 브랜치가 먼저 머지되어야 한다.
