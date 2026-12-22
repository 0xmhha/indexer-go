# 작은 정리 다섯 가지

## 목표

리뷰에서 범위 밖으로 남긴 작은 항목을 한 번에 정리한다. 기준 브랜치는 `fix/solc-download-policy`(`d99a81da`)다.

## 바꾸는 것

1. `node.role: ingest`에서는 RPC 프록시와 계약 검증기를 만들지 않는다(`pkg/app/app_api.go`). `verifier.enabled`가 참이면 무시한다는 경고를 한 번 남긴다. 경고는 `api` 역할처럼 `mode` 단계(`pkg/app/app_bootstrap_steps.go`)에서 남긴다. 그러면 `api.enabled`가 꺼져 있어도 한 번 나온다. `docs/CONFIG.md`의 역할 설명을 고친다.
2. `multichain.ManagerConfig`를 만드는 코드를 순수 함수 `newManagerConfig`로 뺀다(`pkg/app/app_multichain.go`). 테스트는 비공개 필드를 `unsafe`로 읽지 않는다.
3. `pkg/chains/capabilities/wbft`의 주석이 빈 가스 팁의 디코드 결과를 정확히 말하게 한다.
4. `internal/constants/chain.go`에서 쓰는 곳이 없는 `ChainType`, `ConsensusType`과 그 상수, `DefaultQuorumNumerator`, `DefaultQuorumDenominator`, `DefaultBlockTime`, `CalculateQuorum`, `HasQuorum`을 지운다. 이 이름을 가리키는 주석도 고친다. `TestChainIdentifierLimits`의 기준선(`pkg/chains/testdata/chain-identifiers.txt`)에서 `internal/constants` 줄이 없어진다.
5. `v2-p7/plan.md`의 옛 함수 이름을 고치고 README 후속 목록에 처리 표시를 단다.

## `ingest`가 두 객체를 필요로 하지 않는 근거

`ingest`의 HTTP 서버는 `api.Config.HealthOnly`라서 `/health`, `/version`, `/metrics`, `/subscribers`만 연다. `RPCProxy`와 `Verifier`는 `api.Config`가 아니라 `api.ServerOptions`의 필드다.

### `a.rpcProxy`의 사용처

| 사용처 | `ingest`에 필요 없는 이유 |
|---|---|
| `ServerOptions.RPCProxy` → GraphQL 핸들러와 스키마 | `setupRoutes`가 `HealthOnly`에서 GraphQL을 만들기 전에 돌아온다. |
| `storage.SetTokenMetadataFetcher(proxyTokenMetadata)` | 가져오는 곳은 `GetTokenBalances`뿐이다. 호출자는 GraphQL 리졸버(REST는 GraphQL을 거친다)뿐이고 `ingest`는 둘 다 열지 않는다. 수집 중의 `token.metadata` 기능은 노드 클라이언트를 직접 쓴다. |
| 종료 단계 `rpc_proxy` | `nil`이면 건너뛴다. |
| 기동 로그의 `rpc_proxy` 필드 | `false`가 된다. |

기능(`pkg/features`), 알림, `/health`, `/subscribers`는 프록시를 참조하지 않는다. `internal/rpcproxy`는 Prometheus 메트릭을 등록하지 않으므로 `/metrics`도 달라지지 않는다. `Server.Stop`도 프록시를 건드리지 않는다.

### `a.contractVerifier`의 사용처

| 사용처 | `ingest`에 필요 없는 이유 |
|---|---|
| `ServerOptions.Verifier` → etherscan 핸들러(`/api`) | `HealthOnly`에서는 `/api`를 등록하지 않는다. |
| 종료 단계 `contract_verifier` | `nil`이면 건너뛴다. |
| 기동 로그의 `verifier` 필드 | `false`가 된다. |

### typed nil

`ServerOptions.RPCProxy`는 구체 포인터다. `a.contractVerifier`는 `verifier.Verifier` 인터페이스이고 만들지 않으면 값을 넣지 않는다. 인터페이스에 nil 포인터가 들어가는 경로는 없다.

## 바꾸지 않는 것

- `all`과 `api` 역할의 동작. 멀티체인 모드(`all`만 허용한다)의 동작.
- 가스 팁을 읽는 두 경로의 동작. 두 해석을 맞출지는 열린 항목으로 남긴다.
- `chain.go`의 다른 이름. 쓰지 않는 것이 더 있으면 보고만 한다.
- `chain_app_config_copy_test.go`의 `unsafe` 사용.

## 부작용

- `ingest`는 solc 디렉터리를 만들지 않는다. 내려받기 제한이 없다는 경고와 검증기 생성 실패 경고도 내지 않는다.
- `ingest`는 프록시 워커 고루틴을 시작하지 않는다.
- `newManagerConfig`는 체인 항목의 복사본을 돌려준다. `NewManager`는 지금처럼 그 복사본에 기본값을 채운다.

## 테스트

- RED: `ingest`에서 두 객체가 없고 검증기를 켠 경우에만 경고가 한 번 나온다. 지금 코드에서는 실패한다.
- `all`은 두 객체를 만들고 경고가 없다(행위 보존).
- 두 역할 모두 종료 단계 순서를 고정하고 `goleak`으로 남는 고루틴이 없는지 본다.
- `newManagerConfig`의 필드를 직접 확인한다. 기존 매핑 테스트의 확인 항목은 그대로 둔다. 순수 리팩토링이라 RED는 없다.
