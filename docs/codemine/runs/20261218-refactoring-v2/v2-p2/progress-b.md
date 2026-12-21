# V2-P2-b progress

## 브랜치와 커밋

- 브랜치: `refactor/known-tokens-per-profile` (기준 main `e06b2506`, P3A는 #323까지 머지됨)
- `ef70df2c` test: StableNet 네이티브 코인 토큰 메타데이터를 고정한다.
- `3c6c24dc` test: 알려진 토큰이 자기 체인에만 보이는지 요구한다(RED).
- `6ee02b8f` refactor: 프로필이 체인별로 알려진 토큰을 정의한다.
- 이 문서 커밋은 별도다.

## 결정

- 사용자 결정 D5(후보 C)를 따른다. 근거는 [README](../README.md)의 "2026-12-18 V2-P2 D5"다.
- 선택 인터페이스는 `chains.KnownTokenProfile`이다. 메서드는 `KnownTokens(chainID uint64) map[common.Address]KnownToken` 하나다.
- 체인 ID를 `uint64`로 받는다. `chains.NodeInfo.ChainID`와 같은 타입이다.
- 반환 맵은 호출자 소유다. `evm.Profile.KnownTokens`는 `maps.Clone`으로 복사해 준다.
- 조회 도우미 `chains.KnownTokensOf(p, chainID)`는 `chains.NativeCoinContract`와 같은 모양이다.
- `evm.WithKnownTokens(f)` 옵션을 더했다. 패키지 변수가 아니라 프로필의 비공개 필드에 둔다.

## 끝낸 항목

- 특성화: `TestStableNetNativeCoinTokenMetadata`를 더했다. StableNet 시나리오에서 `GetTokenBalances`가 `0x1000`을 WKRC, WKRC, 18, ERC20으로 설명한다. 현행 코드에서 GREEN을 확인하고 먼저 커밋했다.
- RED: `TestMultiChainKnownTokensStayWithTheirChain`을 더했다. 두 테스트 프로필이 같은 ERC-20 주소에 다른 정의를 둔다. 현행 코드에서는 두 체인 모두 저장된 메타데이터("Test Token", "TT", 18)를 돌려줘 6개 단언이 실패했다. 테스트는 구현 커밋에서 고치지 않았다.
- 현행 전역 API로는 같은 주소를 두 번 등록하면 panic한다. 옛 `pkg/storage/known_tokens_test.go`가 `require.Panics`로 이를 고정하고 있었다.
- 전역 맵 `pkg/chains/known_tokens.go`의 `RegisterKnownToken`, `KnownTokenOf`를 지웠다. `KnownToken` 타입은 남겼다.
- `x/stablenet/systemcontracts`의 `init()` 등록, `SystemContractTokenMetadata`, `SystemContractTokenMetadataMap`, `GetSystemContractTokenMetadata`와 그 테스트를 지웠다. 다른 호출처는 없었다.
- StableNet 정의는 `x/stablenet/profile.go`의 `KnownTokens`로 옮겼다. `evm.WithKnownTokens(KnownTokens)`로 프로필에 붙인다.
- `history.DescribeToken`은 주입된 맵을 인자로 받는다. 전역을 읽지 않는다.
- Pebble: 필드 하나, `SetKnownTokens` 하나, `pebble_helpers.go:18` 호출에 인자 하나를 더했다. 선택 인터페이스 `storage.KnownTokensConfigurer`도 같은 파일에 둔다.
- PostgreSQL: `Pool4Coordinator`에 필드 하나와 `SetKnownTokens` 하나를 더했다. `assembly.go`의 `describeToken` 호출에 인자 하나를 더했다.
- `pkg/app`: 새 부트스트랩 단계 `known_tokens`를 `connection` 바로 뒤에 둔다. 인제스트 목록과 API 목록 모두다. `testConnection`이 읽은 체인 ID를 `App.chainID`에 남긴다.
- 프로필이 토큰을 정의했는데 저장소가 받지 못하면 시작을 멈춘다. 조용히 건너뛰지 않는다.
- 멀티체인 모드는 체인마다 자기 `newApp`을 돌리므로 각 체인이 자기 프로필과 체인 ID로 주입받는다.
- 새 테스트: `TestWithKnownTokens`(evm 옵션), `TestProfileDefinesNativeCoinToken`(StableNet 프로필), `TestKnownTokensComeFirst`(PostgreSQL). `pkg/storage/known_tokens_test.go`는 주입 방식으로 바꾸고 다른 저장소가 정의를 보지 못하는지 확인한다.

## 주입 위치

- 인제스트: `... client, notification_chain, connection, known_tokens, storage_complete, fetcher ...`
- API: `... client, connection, known_tokens, genesis_resolver, change_stream ...`
- 프로필은 `client` 단계에서, 체인 ID는 `connection` 단계에서 정해진다.
- `DescribeToken`은 `GetTokenBalances`에서만 불리고, 이 호출은 API 서버에서만 나온다. API 서버는 마지막 `api_server` 단계에서 시작한다.
- 새 단계는 동시 실행을 더하지 않는다. 필드는 API 고루틴이 시작되기 전에 한 번 쓴다.

## 고정 목록 변경

- `pkg/app/bootstrap_steps_test.go`의 `wantIngestSteps`, `wantAPISteps`에 `known_tokens`를 하나씩 더했다. 의도한 유일한 순서 변경이다. 멀티체인 목록은 그대로다.
- `pkg/storage/postgres/testdata/store-methods.txt`에 `SetKnownTokens` 한 줄이 늘었다. `Store` 메서드 집합을 고정하는 파일이다.
- `pkg/app/testdata/**`, `pkg/chains/testdata/**`, `x/**/testdata/**`에는 diff가 없다. `chain-identifiers.txt` 한도는 바꾸지 않았다.
- `.precommit-allow`에 파일명 검사 예외 세 줄을 더했다(`pkg/app/known_tokens_test.go`, `pkg/chains/known_tokens.go`, `pkg/storage/known_tokens_test.go`). 파일명에 `token`이 들어가 커밋 훅이 막았다. 내용 스캔은 그대로 돈다.
- `CLAUDE.md`의 `chains.RegisterKnownToken` 언급 두 곳을 새 방식으로 고쳤다.

## 게이트

| 명령 | 시작 전 | 끝난 뒤 |
|---|---|---|
| `go build ./... && go vet ./...` | 통과 | 통과 |
| `make test-ci-short` | 0 (ok 127, FAIL 0) | 0 (ok 127, FAIL 0) |
| `make test-chain CHAIN=stablenet` | 0 | 0 |
| `make test-chain CHAIN=arc` | 0 | 0 |
| `make test-examples` | 0 | 0 |
| `make test-execwire` | 0 | 0 |
| `make test-executor-stablenet` | 0 | 0 |

- `GOTOOLCHAIN=go1.26.8 make lint`: 0 issues.
- `make check-ast`: 154 packages, 0 new violations.
- `go test ./pkg/chains -run 'TestChainIdentifierLimits|Coupling'`: 통과. coupling 테스트 이름에는 `Coupling`이 없어 이 정규식으로는 돌지 않는다. `pkg/chains` 전체는 `make test-ci-short`에서 통과했다.
- PostgreSQL: `scripts/test-postgres.sh ./pkg/storage/postgres/... ./pkg/app -v -run 'KnownToken|TokenMetadata|PortContracts|PostgresMatchesPebble|MultiChain|Golden'`. 두 패키지 ok, 최상위 PASS 26, SKIP 4, FAIL 0이다. 하위 테스트까지 PASS 414다. SKIP은 Pebble 전용 골든 셋과 opt-in live 테스트 하나다. 컨테이너와 볼륨은 정리됐다.
- race: 새 동시성은 없다. 참고로 새 테스트를 `-race -count=5`로 돌려 통과했다. `GOMAXPROCS=1`과 `count=200`은 돌리지 않았다.
- `go.mod`/`go.sum`에 변경이 없다.

## 계획과 다른 점

- 계획의 RED 예시는 현행 API로 두 번 등록해 panic을 보이는 형태였다. 대신 선택 인터페이스를 구조적으로 구현한 테스트 프로필을 썼다. 현행 코드에서도 컴파일되고, 구현 뒤에도 테스트를 고치지 않는다.
- 체크리스트의 "P3A에 알린다"는 P3A가 이미 머지되어 해당하지 않는다. `assembly.go` 변경은 메서드 하나와 인자 하나다.

## 남은 일

- 없다.
