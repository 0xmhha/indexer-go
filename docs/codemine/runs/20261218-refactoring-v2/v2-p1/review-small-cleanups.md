# 작은 정리 다섯 가지 리뷰

대상은 `d99a81da` 위의 커밋하지 않은 변경이다. 계획은 [plan-small-cleanups.md](plan-small-cleanups.md), 구현 기록은 [progress-small-cleanups.md](progress-small-cleanups.md)다.

## 판정

머지할 수 있다. 운영 동작에서 머지 뒤에 드러날 부작용은 찾지 못했다. 테스트 확인 범위가 줄어든 곳 하나와 문서 문장 하나는 고치면 좋다. 둘 다 낮음이고 머지를 막지 않는다.

## 발견

### F1. 관리자가 받은 체인 설정을 직접 확인하지 않는다 (낮음, 테스트)

- 위치: `pkg/app/chain_config_mapping_test.go:75`, `:107`
- 이전 `managedChains`는 관리자가 가진 설정을 읽었다. 지금은 `newManagerConfig`를 다시 호출해 얻은 값을 읽는다. `TestMultiChainManagerChainConfigs`는 "관리자가 모든 필드로 체인을 시작한다"고 적었지만, `initManager`가 관리자에 넘긴 값은 설정이 바뀌지 않았다는 확인으로만 간접 확인한다.
- `initManager`가 설정을 만든 뒤 `Name`을 바꾸는 변이는 이전 테스트가 잡고 새 테스트는 잡지 못한다.
- `newManagerConfig`를 쓰지 않는 현실적인 회귀(설정의 항목을 그대로 넘기기, 기본값 없이 복사해 넘기기)는 새 테스트도 잡는다.
- 진행 기록의 "나머지 확인 항목은 그대로다"는 확인 대상이 바뀐 점을 빼면 맞다.
- 제안: `TestMultiChainSupervisorWithoutApp`에서 `Start` 뒤에 `s.manager.ListChains()`의 `Name`, `ChainID`, `AdapterType`, `StartHeight`를 비교한다. `unsafe` 없이 관리자가 받은 값을 확인할 수 있다.

### F2. 계약 검증이 동작하는 조건이 더 있다 (낮음, 문서)

- 위치: `docs/CONFIG.md:646`
- "계약 검증은 단일 체인 `all` 역할에서만 동작한다"는 필요조건으로는 맞다.
  - `ingest`: 검증기를 만들지 않고 `/api`를 등록하지 않는다.
  - `api`: 검증기를 만들지 않는다.
  - 멀티체인: 루트 `App`은 노드 클라이언트가 없어 검증기를 만들지 못한다(`pkg/app/app_api.go`의 `initContractVerifier`). 체인 `App`은 `Verifier` 설정이 비고 API가 꺼져 있다. `/chains/{id}/`에는 `/api` 경로가 없다. 설정 점검도 `verifier.enabled`가 효과가 없다고 알린다(`internal/config/validate.go:302`).
- 다만 `all` 역할이면 항상 동작하는 것은 아니다. `api.enabled`가 켜져 있어야 하고, `indexer.mode: declared`에서는 `/api`를 등록하지 않는다(`pkg/api/server.go:345`). 뒤의 것은 이 변경 전부터 그렇다.
- 제안: 문장에 두 조건을 덧붙인다.

## 머지 뒤에 보이는 차이

결함은 아니다.

- `ingest`는 `solc_bin_dir`과 `solc_cache_dir`을 만들지 않는다.
- 예제 설정은 `verifier.enabled: true`다. 이 값을 그대로 쓰는 `ingest` 프로세스는 기동할 때마다 경고를 한 번 낸다.
- 기동 로그에서 RPC 프록시와 검증기 초기화 줄이 없어지고 `rpc_proxy`, `verifier` 필드가 `false`가 된다.

## 실행한 검사

| 검사 | 결과 |
|---|---|
| `gofmt -l .` | 출력 없음 |
| `go vet ./...`(루트, `execwire`, `tools/astgraph`, `examples` 두 모듈, `x/stablenet/executor`), `-tags integration` | 통과 |
| `go test -race -count=1 -run 'Role\|Ingest\|Verifier\|Proxy\|ChainAppConfig\|ChainConfig\|ManagerConfig\|MultiChain\|Shutdown' ./pkg/app` | 통과 |
| `go test -race -count=1 ./internal/multichain ./internal/constants ./pkg/chains/...` | 통과(`internal/constants`는 테스트 없음) |
| `python3 -B scripts/check_docs.py` | 오류 0 |

### `ingest` 이전과 이후 비교

`-overlay`로 기준 코드와 새 코드를 각각 빌드해 같은 설정(Pebble, 알림과 검증기 켬)으로 띄웠다.

| 항목 | 기준 | 새 코드 |
|---|---|---|
| RPC 프록시, 검증기 | 만든다 | 만들지 않는다 |
| 고루틴 증가분 | 43 | 22 |
| `/health`, `/version`, `/subscribers`, `/graphql`, `/rpc`, `/api`, `/v1`, `/ws` 등의 GET·POST 상태 코드 | | 같다 |
| `/metrics` 이름 33개 | | 같다 |
| 검증기 경고 | 없음 | 1회(`api.enabled`를 꺼도 1회) |

`all`(API 켬과 끔)과 멀티체인(검증기 켬과 끔)은 두 코드의 결과가 같았고 새 경고가 없었다.

코드로 확인한 내용:

- `rpcProxy`와 `contractVerifier`를 읽는 곳은 API 서버 옵션, 기동 로그, 종료 단계뿐이다. 종료 단계는 `nil`이면 건너뛴다.
- `SetTokenMetadataFetcher`가 쓰이는 `GetTokenBalances`의 호출자는 GraphQL 리졸버뿐이다.
- 기능, 알림, `/health`, `/subscribers`, 운영 감시는 두 객체를 참조하지 않는다. 주문장은 `ingest`에서 시작하지 않고 프록시를 쓰지 않는다(`pkg/app/orderbook.go:20`).
- `ServerOptions.RPCProxy`는 구체 포인터다. 인터페이스인 `contractVerifier`에는 생성에 성공했을 때만 값을 넣는다. typed nil 경로는 없다.
- `api` 역할은 두 조건이 `ingest`에만 달라지므로 코드 경로가 그대로다.

### 변이

`newManagerConfig`는 이전 인라인 코드와 같다. 0인 필드는 공통 값을 받고 0이 아닌 필드는 그대로다.

| 변이 | 새 테스트 | 이전 테스트 |
|---|---|---|
| `newManagerConfig`에서 `HealthCheckInterval`, `MaxUnhealthyDuration`, `AutoRestart`, `AutoRestartDelay`, `Enabled` 중 하나를 뺌, 복사를 없앰 | 잡는다 | 해당 없음 |
| `initManager`가 설정 항목을 그대로 넘김, 기본값 없이 복사해 넘김 | 잡는다 | 잡는다 |
| `initManager`가 `Workers`, `BatchSize`, `RPCTimeout`, `Features`, `ChainID`, `StartHeight`를 바꿈, 첫 체인만 넘김 | 잡는다 | 잡는다 |
| `initManager`가 `Name`을 바꿈 | **잡지 못한다** | 잡는다 |
| `initManager`가 `HealthCheckInterval`, `MaxUnhealthyDuration`, `AutoRestart`, `AutoRestartDelay`를 바꿈 | **잡지 못한다** | 잡지 못한다 |
| `ingest`에서 프록시를 만듦, 검증기를 만듦, 모든 색인 역할에서 경고, 설정과 무관하게 경고 | 잡는다 | 해당 없음 |

### 삭제한 상수와 함수

지운 이름은 모든 모듈, 빌드 태그 파일, `examples`, `tools`, `scripts`에서 참조가 없다. `e2e/anvil`의 `DefaultBlockTime`은 그 패키지의 자체 상수다. `scripts/testdata/ast_boundaries.baseline.json`은 패키지 경로만 적는다. `chain-identifiers.txt`는 `internal/constants 2` 한 줄이 없어졌을 뿐이다.

### WBFT 주석

저장소에 남기지 않은 테스트로 확인했다.

- 팁 `0x80`: `ExtraRLP.GasTip`은 nil이 아닌 0이고 `GasTip` 함수는 nil이다.
- 팁 `0xc0`: `ExtraRLP` 디코드가 실패하고 `GasTip` 함수는 nil이다.
- 0이 아닌 팁 5: 양쪽 모두 5다.
- 없는 seal과 epoch 정보: 빈 목록으로 인코드되고 nil로 디코드된다. 빈 문자열은 오류다.
- 태그가 없으면 빈 seal에서 디코드가 실패한다.
- `rlp`의 디코더 선택은 `*big.Int`를 포인터 태그보다 먼저 본다.

`rlp.go`와 `extra.go`의 diff는 주석뿐이다.

### 실행 폴더 문서

- `/api` 본문 상한은 `e2d565e`(#293)에서 `MaxBytesReader`와 함께 들어왔다.
- `v2-p7/plan.md`의 `role.go:38,49,50`과 `apiNodeSteps` 설명은 코드와 맞다.
- README의 처리 표시 다섯 개는 변경 내용과 맞다.

## 확인하지 않은 것

- `api` 역할의 실행과 PostgreSQL이 필요한 테스트.
- lint, 전체 테스트, Rust.
- `arc_native` 태그 빌드. 삭제한 이름의 참조는 텍스트 검색으로 확인했다.
- 주문장을 켠 상태의 실행.
- go-stablenet의 `WBFTExtra.DecodeRLP`와의 일치.
