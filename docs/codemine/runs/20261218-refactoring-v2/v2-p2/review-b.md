# V2-P2-b review

대상 브랜치는 `refactor/known-tokens-per-profile`다. HEAD는 `85357a83`, 기준은 `e06b2506`(#323)이다.
커밋은 `ef70df2c`(특성화), `3c6c24dc`(RED), `6ee02b8f`(구현), `85357a83`(문서) 네 개다.
구현자의 `progress-b.md`를 그대로 믿지 않았다. `git grep e06b2506`과 새 코드를 대조했다.
production 코드는 고치지 않았다. 변이는 모두 되돌렸다.

## 1. 판정 요약

| 항목 | 판정 |
| --- | --- |
| 단일 체인 동작 보존(StableNet) | OK |
| 일반 EVM과 Arc 동작 보존 | OK |
| 주입 순서(인제스트, API, 멀티체인) | OK |
| `uint64` 체인 ID 처리 | OK (낮음 1건) |
| 동시성 | OK |
| 지운 공개 API의 남은 호출처 | 0건 |
| 오래된 문서 | 낮음 2건 |
| `Store` 공개 표면과 소유자 | OK (낮음 1건, 참고 1건) |
| RED·특성화 테스트의 판별력 | OK |
| API 역할 주입의 행위 테스트 | 중간 1건(테스트 공백) |

머지 판정은 **머지 가능**이다. 동작은 보존됐고 막는 결함은 없다.
API 역할 주입을 지키는 행위 테스트가 없다. 이것은 후속으로 메워도 된다(§8).

---

## 2. 발견 사항

### 중간

- **M1. API 역할 주입을 행위로 확인하는 테스트가 없다.**
  `pkg/app/role.go:51`의 `known_tokens` 단계를 지키는 것은 `wantAPISteps` 이름 목록뿐이다.
  `configureKnownTokens`에 `NodeRole() == RoleAPI`이면 건너뛰는 변이를 넣었다.
  Pebble과 PostgreSQL 모두에서 살아남았다(§7 변이 2).
  `TestAPIProcessesServeTheIndex`는 `BuildDefault`만 쓴다. 알려진 토큰이 있는 프로필을 API 역할로 돌리는 테스트가 없다.
  PostgreSQL API 프로세스는 StableNet에서 `GetTokenBalances`를 실제로 제공하는 경로다.
  제안: StableNet 시나리오를 인제스트 프로세스로 색인하고 API 프로세스에서 `0x1000`이 WKRC로 나오는지 확인한다. 머지를 막지는 않는다.

### 낮음

- **L1. 체인 ID가 64비트를 넘으면 경고만 하고 넘어간다.** (`pkg/app/app_bootstrap.go:239-242`)
  같은 함수는 저장소가 맵을 받지 못하면 시작을 멈춘다(`:249`). 두 규칙의 강도가 다르다.
  StableNet 프로필은 체인 ID와 무관하게 토큰을 정의한다. 그래서 이 분기에 들어가면 WKRC 정의가 조용히 사라진다.
  지금은 도달할 수 없다. StableNet 체인 ID는 64비트 안에 든다. 알림 서비스도 같은 규칙을 쓴다(`:114`).
  제안: 프로필이 `chains.KnownTokenProfile`을 구현할 때만 오류로 바꾼다. 지금 고치지 않아도 된다.
- **L2. API 역할에서 프로필 감지가 실패하면 WKRC 정의를 잃는다.** (`pkg/app/app_bootstrap.go:85-87`, `:236`)
  API 역할은 `profileErr`를 검사하지 않는다. 인제스트만 `initFetcher`에서 멈춘다(`:427-428`).
  옛 코드는 전역 등록이라 감지 실패와 무관하게 WKRC를 돌려줬다. 새 코드는 저장된 메타데이터나 노드 조회로 넘어간다.
  `GetChainID`는 되는데 `sourcerpc.Select`만 실패하는 드문 경우다. 기록만 해 둔다.
- **L3. 저장소가 맵을 받지 못할 때의 오류 경로가 테스트되지 않는다.** (`pkg/app/app_bootstrap.go:247-250`)
  이 반환을 `return nil`로 바꾼 변이가 살아남았다(§7 변이 6). 실제 저장소 두 개가 모두 인터페이스를 구현하므로 지금은 도달하지 않는다.
- **L4. `TestStoreMethodSetUnchanged` 주석이 이제 사실과 다르다.** (`pkg/storage/postgres/store_methods_test.go:20-22`)
  주석은 "분할 전 Store에서 한 번 만들고 이후 고치지 않는다"고 한다. 이 브랜치는 `SetKnownTokens` 한 줄을 의도적으로 더했다.
  P3A는 끝났으므로 추가 자체는 문제가 없다. 주석을 "의도한 변경은 `-update-store-methods`로 다시 만든다"로 바꾸는 편이 맞다.
- **L5. 오래된 문서 두 곳.**
  - `CLAUDE.md:31`은 `pkg/chains`를 "registries (profiles, aliases, accounting, known tokens)"라고 쓴다. 알려진 토큰은 이제 레지스트리가 아니다.
  - `docs/analysis/cli-and-products-design.md:163`, `:175`는 주소만 키로 쓰는 전역 등록 때문에 체인 사이에 known token이 섞인다고 쓴다. 현재 상태가 아니다.
  - `docs/analysis/refactoring-v2-design.md:367`의 `chains.RegisterKnownToken` 언급은 이 단계를 제안한 설계 문장이다. 이력이므로 둔다.

### 참고

- **I1. `Pool4Coordinator`가 `knownTokens`를 갖는다.** (`pkg/storage/postgres/store.go:100-102`, `assembly.go:37-41`)
  읽는 곳은 `TokenRepo.describeToken` 하나다. 같은 성격의 `tokenFetcher`도 코디네이터에 있으므로 선례를 따른 것이다.
  코디네이터 주석(`store.go:75-79`)은 "모든 store 메서드가 공유하는 상태"라고 한다. 두 토큰 필드는 이 설명에 맞지 않는다.
  나중에 두 필드를 함께 `TokenRepo`로 옮기면 더 깔끔하다. 이 PR에서 할 일은 아니다.
- **I2. 테스트 프로필을 전역 레지스트리에 등록한다.** (`pkg/app/known_tokens_test.go:54-62`)
  `sync.OnceFunc`로 한 번만 등록하고 감지는 항상 거부한다. `pkg/app` 테스트 중 `chains.IDs()`를 나열하는 것은 없다. `internal/multichain/config_test.go:27`에 같은 선례가 있다. `-count=2`로 돌려도 통과한다.
- **I3. `.precommit-allow`에 파일명 예외 세 줄이 늘었다.** 오케스트레이터가 사용자와 처리한다. 이 리뷰는 판단하지 않는다.

---

## 3. 동작 보존

### 옛 호출처

`git grep e06b2506`으로 찾은 `KnownTokenOf`의 비테스트 호출처는 `internal/storage/history/history.go:568` 하나다.
`DescribeToken`은 `pkg/storage/pebble_helpers.go:18`과 `pkg/storage/postgres/assembly.go:36`에서만 불린다.
`SystemContractTokenMetadata*`와 `GetSystemContractTokenMetadata`는 정의 파일과 그 테스트 밖에서 쓰이지 않았다.

### 소비자

`GetTokenBalances`를 부르는 비테스트 코드는 `pkg/api/graphql/resolvers_historical.go:400` 하나다.
REST `/v1/.../tokens`는 고정 GraphQL 문서를 실행한다(`internal/api/rest/rest.go:143`). 그래서 GraphQL과 같은 값을 낸다.
Etherscan 경로와 GraphQL `tokenMetadata`는 `GetTokenMetadata`를 직접 읽는다. 옛 코드에서도 알려진 토큰을 쓰지 않았다. 바뀐 것이 없다.

### 값

- 주소: `x/stablenet/accounting.go:34`와 `x/stablenet/systemcontracts/constants.go:12`는 둘 다 `0x…1000`이다.
- 값: 옛 정의와 새 정의 모두 `constants.DefaultNativeTokenName`, `DefaultNativeTokenSymbol`, `DefaultNativeTokenDecimals`를 쓴다.
- `DescribeToken` 본문: 맵 출처만 바뀌었다. Name, Symbol, Decimals만 채우고 TokenType과 Metadata는 건드리지 않고 반환한다. 옛 코드와 같다.
- `TestStableNetNativeCoinTokenMetadata`가 Name, Symbol, Decimals, TokenType, Metadata 다섯 값을 고정한다. 기준 코드(`3c6c24dc`의 production 파일)에서도 통과했다.

### 일반 EVM과 Arc

옛 전역 등록은 `x/stablenet/systemcontracts`의 `init()`에서 일어났다. 이 패키지는 StableNet 번들만 링크한다(`TestOnlyProductsImportChains`).
그래서 `indexer`와 `indexer-arc` 바이너리에서는 옛 코드도 맵이 비어 있었다. 새 코드에서도 두 프로필은 `KnownTokenProfile` 맵이 없다(`TestProfileDefinesNativeCoinToken`이 generic을 확인한다).
StableNet 바이너리는 다른 체인의 노드를 거부한다(`cli.WithChain`). 그래서 운영 바이너리 기준으로 결과가 같다.
달라지는 곳은 두 번들을 함께 링크한 테스트 바이너리뿐이다. 그곳의 Arc 체인이 `0x1000`을 WKRC로 설명하던 섞임이 사라진다. 이것이 이 단계의 목적이다.

---

## 4. 순서 분석

`DescribeToken`은 `GetTokenBalances`에서만 불리고, `GetTokenBalances`는 GraphQL 리졸버에서만 불린다.
그래서 "주입 전에 읽을 수 있는가"는 "주입 전에 API가 요청을 받는가"와 같은 질문이다.

- **인제스트(all, ingest)**: `client`에서 프로필, `connection`에서 체인 ID가 정해진다. 그 다음이 `known_tokens`이고 `api_server`는 맨 끝이다(`app_bootstrap_steps.go:129-133`, `:84-89`).
- **storage_complete, fetcher, 복구, backfill, feature**: 어느 것도 `GetTokenBalances`를 부르지 않는다. 그래서 `known_tokens`가 `storage_complete` 앞이든 뒤든 결과가 같다(§7 변이 4).
- **알림**: `internal/notifications`는 `GetTokenBalances`를 부르지 않는다.
- **API 역할**: `connection` 다음, `genesis_resolver` 앞이다(`role.go:50-51`). `api_server`는 맨 끝이다.
- **멀티체인**: 부모 목록은 `operations, mode, multichain, api_server`다. 체인마다 `newApp`이 자기 인제스트 목록을 끝까지 돈 뒤에 돌아온다(`app_multichain.go:207`). 매니저는 그 뒤에 `statusMu` 아래에서 인덱서를 공개한다(`internal/multichain/instance.go:126-141`). 부모 API는 `ChainStore`로 같은 락을 잡고 읽는다(`instance.go:243-256`).
- **declared 모드**: `api.Config.DeclaredOnly`라 GraphQL 확장만 제공한다. `tokenBalances`가 나가지 않는다.
- **managed·execution feed**: 둘 다 `fetcher` 또는 `storage_complete` 안에서 갈라진다. 둘 다 `known_tokens` 뒤다.
- **record·era**: `rpc_archive`는 `client` 앞이고 era는 `initFetcher` 안이다. 둘 다 토큰 설명을 하지 않는다.
- **PostgreSQL 읽기 전용 API**: `SetKnownTokens`는 메모리 필드만 쓴다. DB를 쓰지 않으므로 읽기 전용과 충돌하지 않는다.
- **저장소 래핑**: `a.storage`는 `app_bootstrap.go:138` 한 곳에서만 대입되고 감싸지지 않는다. 그래서 타입 단언이 실제 저장소에 닿는다.

---

## 5. 동시성

필드는 `newApp` 안에서 한 번 쓴다. 이후 쓰는 곳이 없다.

- 단일 체인: HTTP 서버 고루틴은 `api_server` 단계 안에서 `go` 문으로 시작한다(`pkg/app/app_api.go:121`). 이 단계는 `known_tokens`보다 뒤다. `go` 문이 happens-before를 만든다.
- 멀티체인: 쓰기는 자식 `newApp` 안이고, 공개는 `statusMu` 해제 뒤다. 읽기는 같은 락을 잡은 뒤다.
- Pebble(`pebble_helpers.go:24-26`)과 PostgreSQL(`assembly.go:39-41`) 모두 맵을 바꾸지 않고 읽기만 한다.
- `evm.Profile.KnownTokens`는 `maps.Clone`으로 새 맵을 준다. 값 타입이 struct라 얕은 복사로 충분하다.
- 락이나 `atomic.Pointer`는 필요 없다. 같은 패턴의 `tokenFetcher`도 락 없이 쓴다.
- 새 테스트를 `-race -count=3`으로 돌려 통과했다.

---

## 6. 지운 공개 API와 문서

`git grep HEAD`로 `RegisterKnownToken`, `KnownTokenOf`, `SystemContractTokenMetadata`, `GetSystemContractTokenMetadata`를 찾았다.
`docs/codemine` 밖의 코드 호출처는 0건이다. `examples/*`, `x/stablenet/nativecfg`, `tools/astgraph`도 이 검색에 들어 있다.
남은 언급은 `docs/analysis/refactoring-v2-design.md:367` 하나다(설계 이력, §2 L5).
`docs/CHAIN_CUSTOMIZATION.md`, `docs/EXTENDING.md`, `docs/ARCHITECTURE.md`에는 known token 언급이 없다.

---

## 7. 변이

각 변이를 넣고 관련 테스트를 돌린 뒤 `git checkout`으로 되돌렸다. 마지막 `git status`는 깨끗했다.

| 번호 | 변이 | 결과 | 잡은 테스트 |
| --- | --- | --- | --- |
| 1 | 첫 체인의 맵을 모든 체인에 주입 | 잡힘 | `TestMultiChainKnownTokensStayWithTheirChain` (Beta에 Alpha 값) |
| 2 | API 역할이면 주입을 건너뜀 | **살아남음** | 없음. Pebble, PostgreSQL 둘 다 |
| 3 | `evm.Profile.KnownTokens`가 복사하지 않음 | 잡힘 | `TestWithKnownTokens` ("the caller's map is a copy") |
| 4 | `known_tokens`를 `storage_complete` 뒤로 이동 | 잡힘 | `TestBootstrapStepsIngestRole`만. 행위 테스트는 통과 |
| 5 | `DescribeToken`이 known 맵을 무시 | 잡힘 | `TestMultiChainKnownTokensStayWithTheirChain`, `TestStableNetNativeCoinTokenMetadata`, `TestKnownTokenMetadataApplies` |
| 6 | 저장소가 못 받으면 오류 대신 `nil` | **살아남음** | 없음 |

변이 4는 동작상 무해하다. 이 위치에서는 순서가 결과를 바꾸지 않는다. 고정 목록이 의도대로 막았다.
변이 2는 §2 M1, 변이 6은 §2 L3이다.

### RED 재현

`3c6c24dc` 시점의 `pkg`, `internal`, `x`로 되돌려 새 테스트를 돌렸다.
`TestMultiChainKnownTokensStayWithTheirChain`은 단언 6개가 실패했다. 두 체인 모두 "Test Token", "TT", 18이 나왔다.
`TestStableNetNativeCoinTokenMetadata`는 같은 시점에서 통과했다. 특성화 테스트로서 맞다.

---

## 8. `Store` 표면 판단

`testdata/store-methods.txt`가 259줄에서 260줄이 됐다. 늘어난 것은 `SetKnownTokens` 하나다.
P3A 게이트의 목적은 분할 중에 facade 표면이 우연히 바뀌는 것을 막는 것이었다. P3A는 #323으로 끝났다.
이번 추가는 의도한 것이고, 같은 성격의 `SetTokenMetadataFetcher`, `SetGenesisBalanceResolver`가 이미 목록에 있다. 받아들일 만하다.
`TestStoreIsFacadeOnly`가 통과한다. 메서드가 `*Store`가 아니라 `*Pool4Coordinator`에 있기 때문이다.
`TestRepositoriesDoNotTouchPool`도 통과한다. 새 코드는 `pool` 필드를 읽지 않는다.
소유자는 §2 I1과 같이 선례를 따른 선택이다. 주석 갱신은 §2 L4다.
