# V2-P1-e 독립 검토: 검증 중복 제거와 ChainConfig 단일화

## 1. 대상과 결론

- 브랜치 `refactor/unify-chain-config`, head `9d0879f3`를 검토했다. 기준은 `74cf7283`(#312)이다.
- 검토 범위는 커밋 넷이다.
  - `113b2471` 안전망 테스트와 골든
  - `fbe76060` 엔진 쪽 중복 검사 제거(D4)
  - `0014ce09` `ChainConfig` 단일화(D3)
  - `9d0879f3` 진행 기록
- 구현자 기록(`progress-e.md`)을 그대로 믿지 않았다. 기준과 head에서 같은 요청을 직접 보내 응답을 비교했다. 커밋 1의 안전망을 기준 코드에서 다시 돌렸고, 변이 시험을 했다.
- 판정은 **머지 가능**이다. 높음·중간 등급 항목은 없다.
- 운영 코드의 동작 변화는 CLI 안내 한 줄뿐이다. 이 줄은 D4가 요구한 변화다(5절).
- 낮음 등급은 셋이다. 모두 테스트와 방어선 보강 사항이다.
- 게이트와 변이 결과는 `validation-e.md`에 있다.

---

## 2. 발견 사항

| 등급 | 위치 | 내용 |
| --- | --- | --- |
| 낮음 | `internal/config/multichain.go:115` | 매니저 등록 검증(`ChainConfig.Validate`)의 순서와 문구를 고정하는 테스트가 없다. |
| 낮음 | `internal/multichain/config.go:19-29` | `ManagerConfig`에 JSON 태그가 남았다. `ChainConfig`의 `json:"-"`는 사라졌다. |
| 낮음 | `pkg/app/chain_config_mapping_test.go:75-79` | 매핑 테스트가 `reflect`와 `unsafe`로 매니저 내부 필드를 읽는다. |
| 참고 | `cmd/cli/required_test.go` | `resume-check`의 DB 경로 안내 줄은 테스트에 없다. 직접 실행해 확인했다. |
| 참고 | `internal/config/validate.go:148` | PostgreSQL DSN 누락에는 안내 줄이 붙지 않는다. D4 범위 밖이다. |
| 참고 | `internal/multichain/types.go:61` | `ChainInfo`의 JSON 태그를 지웠다. 직접 인코딩하는 곳은 없다. |

### 낮음 1: 매니저 등록 검증에 안전망이 없다

- 코드는 옛 `multichain.ChainConfig.Validate`와 같다. 줄 단위로 비교했다(4절).
- 하지만 이 함수의 문구와 순서를 고정한 테스트가 없다.
  - `internal/multichain/config_test.go:105-200`은 결함 하나짜리 입력만 쓴다.
  - 문구는 `containsString`으로 부분 비교한다.
  - 큐 한도, `state_batch_size`, 잘못된 id 문구는 아예 확인하지 않는다.
- 변이 M2b(`state_batch_size` 문구 변경)와 M3a(name 검사를 id 검사 앞으로)가 살아남았다.
- 구현자의 "순서와 문구를 지켰다"는 주장은 참이다. 다만 앞으로 바뀌어도 막을 장치가 없다.
- 권고: `internal/config`에 `ChainConfig.Validate` 표 테스트를 더한다. `require.EqualError`로 전 문구를 비교하고, 결함 두 개짜리 순서 사례를 넣는다.

### 낮음 2: `ManagerConfig`의 JSON 태그

- 옛 `multichain.ChainConfig`는 `Feed`, `NodeFeedSocket`, `FallbackEndpoints`를 `json:"-"`로 숨겼다.
- 지금 `config.ChainConfig`에는 JSON 태그가 없다. D3대로다.
- 그런데 `ManagerConfig`는 아직 `json:"chains"` 같은 태그를 갖는다.
- 누가 `ManagerConfig`를 JSON으로 인코딩하면 체인 항목이 Go 필드 이름으로 전부 나간다. 대체 노드 URL, 소켓 경로, 기능 설정이 포함된다.
- 지금은 인코딩하는 곳이 없다. `internal/multichain`, `pkg/app`, `cmd`, `internal/config`에서 `json.Marshal`, `json.NewEncoder`, `zap.Any`, `zap.Reflect`를 찾았고 해당 사례는 0건이었다.
- 그래서 현재 노출은 없다. 잠재 위험이다.
- 권고: `ManagerConfig`의 JSON 태그도 지운다. 또는 `TestChainConfigHasNoJSONForm`과 같은 검사를 `ManagerConfig`에 더한다.

### 낮음 3: 매핑 테스트의 `unsafe`

- `managedChains`는 `multichain.Manager`의 비공개 필드 `config`를 `reflect.NewAt`과 `unsafe.Pointer`로 읽는다.
- 운영 코드를 바꾸지 않고 매니저에 실제로 넘어간 값을 보려면 다른 방법이 없다.
  - `Manager`는 체인 설정을 내보내지 않는다.
  - `ListChains`는 `ChainInfo` 일부 필드만 준다.
  - 팩토리는 `a.newChainIndexer`로 고정돼 있다.
- 필드 이름이 바뀌면 테스트가 분명한 메시지로 실패한다. 조용히 통과하지는 않는다.
- 그래서 이번 단계에서는 받아들일 만하다.
- 권고(후속): `initMultiChainManager`에서 `ManagerConfig`를 만드는 부분을 순수 함수로 뽑는다. 그러면 `unsafe` 없이 같은 것을 검사할 수 있다. 운영 코드 변경이라 이번 범위에는 넣지 않는다.

---

## 3. 검증 중복 제거(e1)는 동작을 바꾸지 않았다

### 지운 검사

- 옛 `validateConfig`는 열한 가지를 검사했다. 지금은 `databases(cfg)`와 `ReadOnly` 둘만 남았다.
- 지운 아홉 가지를 `Config.Validate`와 하나씩 비교했다.

| 옛 `validateConfig` 조건 | `Config.Validate` 위치 | 조건 |
| --- | --- | --- |
| 큐 한도 | `validateIndexer` | 같음(상수 `maxQueueBlocks` = 65536) |
| `acquisition_queue` 와 `state_prefetch` | `validateIndexer` | 같음 |
| `state_batch_size` 0~64 | `validateIndexer` | 같음 |
| `state_workers < 0` | `validateIndexer` | 같음 |
| `state_max_bytes < 0` | `validateIndexer` | 같음 |
| RPC 엔드포인트 누락(멀티체인 제외) | `validateRPCEndpoint` | 같음 |
| DB 경로 누락(PostgreSQL 제외) | `validateDatabase` | 같거나 넓음. 알 수 없는 드라이버도 거부한다 |
| `workers <= 0` | `validateIndexer` | 같음 |
| `chunk_size <= 0` | `validateIndexer` | 같음 |

- `validateConfig`를 부르는 운영 경로는 둘이다.
  - `ValidateConfig`(`pkg/app/start.go:50-55`)
  - `validateExecutionSource`(`pkg/app/execution.go:26-31`)
- 둘 다 `cfg.Validate()`를 먼저 끝까지 돌린다. 그래서 지운 검사는 실패로 도달할 수 없는 코드였다.
- 체인별 App 설정(`chainAppConfig`)은 예전에도 지금도 `validateConfig`를 거치지 않는다. `newApp` 안에 호출이 없다.
- 검사가 두 번 돌거나 빠진 곳은 없다.

### 순서와 문구

- `ValidateConfig`로 보면 순서는 "설정 패키지 전체 → 스키마 충돌 → `ReadOnly`"다. 바뀌기 전과 같다.
- 커밋 1의 표 테스트(`pkg/app/validate_config_test.go`)를 기준 코드에서 돌렸다. 통과했다.
- 같은 파일은 head까지 한 줄도 바뀌지 않았다. head에서도 통과한다.
- `prepared_state_test.go`는 `validateConfig`를 직접 불렀다. 지금은 `ValidateConfig`를 부른다. 확인하던 문구 `requires state_prefetch`가 이제 설정 패키지에서만 나오기 때문이다. 기대값은 `EqualError`로 오히려 엄격해졌다.

### `%w`와 오류 형태

- `MissingSettingError`는 `Validate`가 바로 반환한다. 감싸지 않는다.
- CLI는 `invalid configuration: %w`로 감싼다. `errors.As`가 동작한다.
- `execution.go`의 `source.execution: %w` 경로에서도 `errors.As`가 동작한다.
- `Error()`는 옛 문구를 그대로 만든다. 문자열을 비교하는 곳도 깨지지 않는다.

---

## 4. ChainConfig 단일화(e2)

### 매니저 등록 검증

- 옛 `multichain.ChainConfig.Validate`와 새 `config.ChainConfig.Validate`를 줄 단위로 비교했다.
- 순서는 같다. 큐 한도, `state_batch_size`, id 누락, id 형식, name, `rpc_endpoint`, `chain_id`, `adapter_type` 기본값, 선택 가능 여부, 기본값 채우기 순서다.
- 문구는 글자 그대로 같다.
- 바뀐 것은 이름뿐이다.
  - 큐 한도 식은 `invalidQueueLimits()`로 옮겼다. 식은 같다.
  - id 정규식은 `ValidChainID` 하나로 합쳤다. 정규식 문자열이 같다.
  - 기본값 4, 100, 30초는 상수로 옮겼다. 값이 같다.
  - `DefaultChainConfig`의 `"auto"`는 `chains.DetectName`으로 바꿨다. 값이 `"auto"`다.
- 설정 읽기 검증(`validateMultiChain`)은 헬퍼 두 개를 쓰도록만 바뀌었다. 문구는 그대로다.
- 두 검증이 도는 시점은 바뀌기 전과 같다.
  - 설정 읽기: CLI의 `ValidateConfig`
  - 매니저: `NewManager`의 `ManagerConfig.Validate`, 그리고 `Start`의 `RegisterChain`
- 매니저 쪽이 두 번 도는 것은 원래부터다. 새로 생긴 중복은 없다.

### 의존 방향

- `internal/multichain`이 `internal/config`를 import한다. 반대 방향은 없다.
- `internal/config/multichain.go`가 `pkg/chains`를 새로 import한다. 같은 패키지의 `execution.go`가 이미 `pkg/chains`를 import하고 있었다. 패키지 단위 간선은 새로 생기지 않았다.
- `make check-ast`가 새 위반 0건을 보고했다.

### D3 준수

- `config.ChainConfig`에 JSON 태그가 없다. `TestChainConfigHasNoJSONForm`이 고정한다.
- API는 `chainResponse`와 `chainResponseOf`로 필드를 하나씩 옮겨 담는다(`pkg/api/chains.go:283-311`).
- 그 원천인 `ChainInfo`도 `ChainInstance.Info()`가 필드를 하나씩 고른다. 두 단계 모두 명시적이다.
- 그래서 `ChainConfig`에 새 필드를 더해도 API로 나가지 않는다.
- 응답 골든은 커밋 1에서 기준 코드로 만들었다. 커밋 1과 head 사이에 골든 파일 변경이 없다. `-update` 없이 통과한다.
- `internal/multichain`의 별칭 `type ChainConfig = config.ChainConfig`는 받아들일 만하다.
  - 별칭은 새 타입이 아니다. 정본은 여전히 하나다.
  - plan의 GREEN 조건이 "사라지거나 별칭 하나만 남는다"였다.
  - 패키지 밖에서 `multichain.ChainConfig`를 쓰는 곳은 0건이다.
  - D3 문구("정본은 `internal/config.ChainConfig` 하나")와도 어긋나지 않는다.

---

## 5. D4 준수와 새 CLI 줄

- 오류 타입은 `MissingSettingError{Keys []string}` 하나다. 키만 담는다(`internal/config/errors.go:20`).
- 사람이 읽는 이름(`RPC endpoint`)은 `Error()` 문구용 표에만 있다. 플래그나 환경 변수 이름은 없다.
- CLI는 `cmd/flags`의 `Set.Lookup`으로 플래그와 환경 변수를 찾는다(`cmd/cli/commands.go:134`, `cmd/flags/flags.go:68`).
- Go 코드에서 `"--rpc"`, `"--db"`, `use --`를 찾았다. 운영 코드에서 0건이다.
- 플래그 이름 `rpc`, `db`는 `cmd/flags/config.go`에만 있다.
- 환경 변수 이름은 `cmd/flags/config.go`와 `internal/config/env.go` 두 곳에 있다.
  - 이것은 이번 변경 전부터 그랬다.
  - `TestFlagsMatchEnvironment`가 두 곳이 같은 필드를 바꾸는지 확인한다.
  - D4가 정한 것은 플래그 이름의 정본이다. 환경 변수 이름은 범위 밖이다.

### 명령별 안내 줄

| 명령 | 빠진 설정 | 안내 줄 |
| --- | --- | --- |
| `indexer` | `rpc.endpoint` | `Give rpc.endpoint with --rpc, the INDEXER_RPC_ENDPOINT environment variable or the --config file.` |
| `indexer` | `database.path` | `Give database.path with --db, the INDEXER_DB_PATH environment variable or the --config file.` |
| `indexer resume-check` | `rpc.endpoint` | `Give rpc.endpoint with the INDEXER_RPC_ENDPOINT environment variable or the --config file.` |
| `indexer resume-check` | `database.path` | `Give database.path with the INDEXER_DB_PATH environment variable or the --config file.` |

- 앞의 셋은 `cmd/cli/required_test.go`가 표준 오류 전체를 고정한다.
- 넷째는 테스트에 없다. 빌드한 바이너리로 직접 실행해 위 출력과 종료 코드 1을 확인했다.
- `resume-check`는 `--rpc`, `--db`를 받지 않는다. 그래서 플래그를 빼고 안내한다. 맞는 안내다.
- 체인별 바이너리도 같은 `cmd/cli`를 쓴다. 안내도 같다.

### 출력이 바뀐 정도

- 커밋 1의 `required_test.go`를 head에서 돌렸다. 세 경우 모두 실패했다.
- 차이는 경우마다 `+Give ...` 한 줄뿐이었다. 오류 줄, 나머지 두 줄, 종료 코드는 같다.
- 바꾸기 전에는 `app.go`의 `(use --rpc flag ...)` 안내가 사용자에게 닿지 않았다. `Config.Validate`가 먼저 실패했기 때문이다.
- 판단: D4는 "CLI가 안내를 붙인다"고 정했다. 그래서 줄이 생긴 것은 D4의 의도에 맞는다.
- 다만 사용자가 보는 출력이 바뀐다. 표준 오류를 줄 단위로 읽는 스크립트가 있다면 영향을 받는다. 첫 줄은 같으므로 첫 줄만 보는 스크립트는 괜찮다.
- 이 변화를 사용자가 한 번 확인해 주어야 한다.

---

## 6. `chainFeatureOverrides` 제거

- 지운 함수는 `a.config.MultiChain.Chains`에서 같은 id 항목을 찾아 `Features`를 돌려줬다.
- 지금은 `chainAppConfig`가 `cc.Features`를 바로 읽는다(`pkg/app/app.go:650`).
- `chainAppConfig`의 운영 호출은 `newChainIndexer` 하나다(`pkg/app/app.go:665`).
- `newChainIndexer`까지의 경로를 따라갔다.
  1. YAML의 `multichain.chains[].features`가 `config.ChainConfig.Features`로 읽힌다(`yaml:"features,omitempty"`).
  2. 체인별 환경 변수는 없다. `internal/config/env.go`에 `MultiChain` 처리가 없다.
  3. `initMultiChainManager`가 `slices.Clone`으로 항목 전체를 복사한다. `Features` 맵 참조도 함께 복사된다.
  4. `NewManager`가 `ManagerConfig.Validate`로 복사본에 기본값을 채운다. 필드를 고르지 않는다.
  5. `Start`가 `GetEnabledChains`로 구조체 전체를 값 복사한다.
  6. `RegisterChain`과 `NewChainInstance`가 그 포인터를 `ci.Config`로 보관한다.
  7. 시작과 자동 재시작 모두 `ci.factory(runCtx, ci.Config)`로 같은 포인터를 넘긴다.
- 모든 단계가 항목 전체를 넘긴다. 그래서 체인별 기능 설정이 조용히 빠지는 경로는 없다.
- 결과가 달라질 수 있는 경우는 설정에 없는 `ChainConfig`로 `newChainIndexer`를 부를 때뿐이다. 운영 코드에는 그런 호출이 없다. 테스트(`observation_test.go:76,80`)에서는 두 방식 모두 `nil`을 준다.
- `TestChainFeaturesFromYAML`은 예전에 항목에서 세 필드만 골라 넘겼다. 그래도 id로 다시 찾았기 때문에 통과했다. 지금은 항목 전체를 넘긴다. 운영 경로와 같은 모양이다.
- `TestMultiChainManagerChainConfigs`는 `Features`를 예외로 두던 줄을 지웠다. 이제 `Features`도 매니저까지 가야 통과한다. 검사가 강해졌다.
- 변이 M4b(`cfg.Features` 대입 삭제)는 두 테스트가 잡았다.

---

## 7. 위생

- 추가된 줄에서 `/Users/`, `/home/`, `/var/folders`, `/private/tmp`, `.local`, 호스트 이름을 찾았다.
  - `c.local.Lookup`(코드)과 `progress-e.md`의 검색어 설명 두 줄이 걸렸다. 둘 다 오탐이다.
  - 실제 기계 값은 0건이다.
- 골든과 픽스처 값은 가짜다(`*.invalid`, `fake-*`, `/fake/...`, `127.0.0.1`, `localhost`). 기존 테스트의 `/tmp/arc.sock`은 타입만 바뀐 줄이다.
- 내부 이슈 번호 형식을 추가된 줄에서 찾았다. 0건이다.
- 새 공개 식별자에 doc comment가 있다. `KeyRPCEndpoint`와 `DefaultChain*`은 블록 주석이다. `make lint`가 0건이다.
- `betterleaks git . --log-opts=74cf7283..HEAD`는 `no leaks found`다.

---

## 8. 머지 준비

- `git merge-tree --write-tree origin/main HEAD`는 충돌 없이 트리 `9498d8aa`를 냈다. 기준 `origin/main`은 `01f5ba49`(#313)다.
- #313은 이 브랜치가 바꾼 파일을 건드리지 않는다.
- 합친 트리를 따로 풀어 `go build ./...`와 관련 패키지 테스트를 돌렸다. 모두 통과했다.
- 남은 일은 사용자 확인 하나다. CLI 표준 오류에 안내 줄이 생기는 것을 받아들일지 정해야 한다(5절).
- 낮음 등급 셋은 머지를 막지 않는다. 후속 작업으로 처리해도 된다.
