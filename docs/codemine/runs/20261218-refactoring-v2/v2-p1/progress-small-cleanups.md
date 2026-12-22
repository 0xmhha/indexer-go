# 작은 정리 다섯 가지 진행

브랜치 `refactor/small-cleanups`, 기준 `d99a81da`. 커밋하지 않았다. 계획은 [plan-small-cleanups.md](plan-small-cleanups.md)다.

## 파일별 변경

| 파일 | 변경 |
| --- | --- |
| `pkg/app/app_api.go` | `ingest`에서 RPC 프록시와 계약 검증기를 만들지 않는다. |
| `pkg/app/app_bootstrap_steps.go` | `ingest`에서 `verifier.enabled`가 참이면 `mode` 단계에서 경고를 한 번 남긴다. |
| `pkg/app/role_services_test.go` (새 파일) | 역할별 생성 여부, 경고 횟수, 종료 단계 순서, 고루틴 누수를 확인한다. |
| `docs/CONFIG.md` | 역할 표와 설명에 `ingest`가 검증기를 무시한다는 내용을 넣었다. |
| `pkg/app/app_multichain.go` | 순수 함수 `newManagerConfig`를 뺐다. |
| `pkg/app/chain_config_mapping_test.go` | `managedChains`가 `newManagerConfig`와 `Validate`를 쓴다. `TestNewManagerConfig`를 더했다. `unsafe`를 지웠다. |
| `pkg/app/multichain_supervisor_test.go` | `managedChains` 호출 인자를 설정으로 바꿨다. |
| `pkg/chains/capabilities/wbft/rlp.go`, `extra.go` | 주석만 고쳤다. |
| `internal/constants/chain.go` | 쓰지 않는 타입, 상수, 함수를 지웠다. |
| `internal/constants/constants.go` | 지운 이름을 가리키던 주석을 고쳤다. |
| `pkg/chains/testdata/chain-identifiers.txt` | `-update`로 `internal/constants 2` 줄을 없앴다. |
| `v2-p7/plan.md` | `initAPINode`를 현재 함수 이름으로 고치고 `role.go` 줄 번호 두 곳을 맞췄다. |
| `README.md`(실행 폴더) | 후속 항목 다섯 개에 처리 표시를 달았다. |

## RED와 GREEN

### ingest

구현 전에 `TestRoleBuildsOnlyServedServices`를 돌렸다. `ingest`의 세 경우가 실패했다. 두 경우는 `RPC proxy`가 `expected: false, actual: true`였고, API 서버가 없는 경우는 경고 횟수가 `expected: 1, actual: 0`이었다. `all` 경우는 통과했다. 검증기 생성 여부의 확인은 프록시 확인에서 먼저 멈춰 RED를 따로 보지 못했다. 구현 뒤에는 모두 통과했다.

### ManagerConfig

순수 리팩토링이라 행위 RED는 없다. 구현 전에는 `undefined: newManagerConfig`로 빌드가 실패했고, 구현 뒤에 통과했다.

### 가스 팁 주석

저장소에 남기지 않은 임시 테스트를 `-overlay`로 돌려 확인했다.

- 팁 `0x80`: `ExtraRLP.GasTip`은 nil이 아닌 0이고 `wbft.GasTip`은 nil이다.
- 팁 `0xc0`: `ExtraRLP` 디코드가 `expected input string or byte for *big.Int`로 실패하고 `wbft.GasTip`은 nil이다.
- seal과 epoch 정보: 빈 목록은 nil로 디코드되고, 빈 문자열은 `wrong kind of empty value` 오류다.

## 이름 삭제의 근거

`git grep -nwF <이름> -- ':!docs' ':!internal/constants/chain.go'`로 모든 모듈, 테스트, 빌드 태그, `examples/`, `tools/`를 찾았다.

- `ChainType`, `ChainTypeEVM`, `ChainTypeCosmos`, `ConsensusType`과 상수 네 개, `DefaultQuorumNumerator`, `DefaultQuorumDenominator`, `CalculateQuorum`, `HasQuorum`: 결과가 없다.
- `DefaultBlockTime`: 네 건이다. `e2e/anvil/anvil.go`의 세 건은 그 패키지의 자체 상수다. `internal/constants/constants.go`의 한 건은 주석이고 고쳤다.

같은 파일에서 쓰지 않는 다른 이름은 지우지 않았다. `DefaultMinParticipationRate`, `DefaultConfirmationBlocks`(주석에만 나온다), `CalculateEpochNumber`, `IsEpochBoundary`(같은 이름의 구조체 필드는 별개다)다.

## `/api` 본문 상한 확인

`internal/api/etherscan/handler.go`의 `ServeHTTP`가 POST 본문을 `http.MaxBytesReader`로 2 MiB에 자르고 413으로 답한다. 이 상수는 `e2d565e`(#293)에서 들어왔다.

## 실행한 검사

| 명령 | 결과 |
| --- | --- |
| `gofmt -l .` | 출력 없음 |
| `go vet ./...`, `go build ./...` | 통과 |
| `go test -race -count=1 -run 'Role\|Ingest\|Verifier\|Proxy\|ChainAppConfig\|ChainConfig\|ManagerConfig\|Shutdown' ./pkg/app` | 통과, Skip 4건 |
| `go test -race -count=1 -run 'MultiChain\|ManagerConfig\|FailedStart\|Bootstrap' ./pkg/app` | 통과 |
| `go test -race -count=1 ./internal/multichain ./internal/constants ./pkg/chains/...` | 처음에는 `TestChainIdentifierLimits` 실패, 기준선을 낮춘 뒤 통과. `internal/constants`는 테스트 파일이 없다. |
| `GOTOOLCHAIN=go1.26.8 make lint` | 0 issues |
| `make check-ast` | 새 위반 0 |
| `python3 -B scripts/check_docs.py` | 통과 |

Go 명령은 빌드 캐시에 쓸 수 없어 샌드박스 밖에서 돌렸다.

## 계획과 다른 점

- `RPCProxy`와 `Verifier`는 `api.Config`가 아니라 `api.ServerOptions`의 필드다.
- `chain.go` 삭제에 따라 `TestChainIdentifierLimits` 기준선을 낮췄다.
- `extra.go`의 `GasTip` 주석도 고쳤다. 괄호 안의 근거(`rlp:"nil"`로 디코드한다)가 관측한 동작과 맞지 않았다.
- 기존 매핑 테스트에서 `multichain.Manager has no config field` 확인은 `reflect` 도우미와 함께 없어졌다. 나머지 확인 항목은 그대로다. 관리자가 `newManagerConfig`의 체인을 받는지는 `TestMultiChainSupervisorWithoutApp`이 factory 호출로 확인한다. 이 테스트는 체인 설정과 프로필을 비교하며, `ManagerConfig`의 상태 검사 주기 같은 필드가 관리자에 전달되는지는 따로 확인하지 않는다.

## 확인하지 않은 것

- PostgreSQL이 필요한 테스트(Skip 4건 포함). `make test-postgres`는 돌리지 않았다.
- `pkg/app` 전체 테스트와 `make test-ci-short`.
- go-stablenet의 디코드 동작. 이 저장소의 디코더만 확인했다.

## 리뷰 뒤 고친 것

[review-small-cleanups](review-small-cleanups.md)의 지적을 처리했다.

- F1: `TestMultiChainSupervisorWithoutApp`이 관리자가 실제로 가진 체인의 이름, 체인 ID, 주소, 어댑터, 시작 높이를 확인한다. `initManager`가 이름을 바꾸는 변이가 잡힌다.
- F2: 계약 검증이 동작하는 조건에 `api.enabled`와 `indexer.mode`를 더했다.
