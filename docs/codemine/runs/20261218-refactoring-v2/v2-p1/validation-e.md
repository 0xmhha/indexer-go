# V2-P1-e 검증: 검증 중복 제거와 ChainConfig 단일화

## 1. 기준

- 브랜치 `refactor/unify-chain-config`, head `9d0879f3`에서 실행했다. 기준 커밋은 `74cf7283`이다.
- 로컬 Go는 `go1.26.12`다. 린트만 `GOTOOLCHAIN=go1.26.8`로 돌렸다.
- 네트워크를 쓰지 않았다. 모듈은 로컬 캐시만 썼다.
- 기준 코드는 `git archive 74cf7283`로 작업 디렉터리 밖에 풀어 썼다. 저장소의 worktree 목록은 건드리지 않았다.
- 변이와 임시 테스트 파일은 실행 직후 모두 되돌렸다. 매번 `git status --short`가 비어 있음을 확인했다.

---

## 2. 게이트 결과

| 명령 | 결과 |
| --- | --- |
| `go build ./...` | 통과 |
| `go vet ./...` | 통과 |
| `GOTOOLCHAIN=go1.26.8 make lint` | `0 issues.` |
| `go test -count=1 ./internal/config/... ./internal/multichain/... ./cmd/... ./pkg/api/... ./internal/api/...` | 테스트가 있는 16개 패키지 모두 ok. 테스트 파일 없는 패키지 4개 |
| `go test -count=1 ./pkg/app/ -run 'Chain\|MultiChain\|Config\|Validate\|Frontend\|Snapshot\|Methods\|Redact'` | ok(18.9초) |
| `make check-ast` | `154 packages, 75 in a context, 674 import edges: 0 new violations, 0 baseline entries gone` |
| `go test ./pkg/chains -run TestChainIdentifierLimits` | ok |
| `betterleaks git . --log-opts=74cf7283..HEAD` | `no leaks found` |
| `git merge-tree --write-tree origin/main HEAD` | 충돌 없음. 트리 `9498d8aa` |
| 합친 트리의 `go build ./...`와 관련 패키지 테스트 | 통과(`internal/config`, `internal/multichain`, `cmd/cli`, `pkg/api`, `pkg/app` 체인·설정 테스트) |

- 기준 `origin/main`은 `01f5ba49`(#313)다.
- 동시성 코드는 바뀌지 않았다. race 게이트는 돌리지 않았다.

---

## 3. 커밋 1 안전망을 기준 코드에서 실행

- 커밋 `113b2471`의 테스트와 골든 일곱 파일을 기준 코드에 넣고 돌렸다.

| 테스트 | 기준 `74cf7283` |
| --- | --- |
| `cmd/cli` `TestMissingRequiredSettingMessage` | ok |
| `pkg/api` `TestChainsResponseJSON` | ok |
| `internal/multichain` JSON 골든 테스트 | ok |
| `pkg/app` `TestValidateConfigMessages` | ok |
| `pkg/app` `TestMultiChainManagerChainConfigs` | ok |
| `pkg/app` `TestChainAppConfigMapsEveryChainField` | ok |

- 즉 골든과 표는 바뀌기 전 동작을 기록한 것이다.

### 커밋 1의 CLI 테스트를 head에서 실행

- 세 경우 모두 실패했다. 차이는 경우마다 아래 한 줄뿐이었다.

```
+Give rpc.endpoint with --rpc, the INDEXER_RPC_ENDPOINT environment variable or the --config file.
+Give database.path with --db, the INDEXER_DB_PATH environment variable or the --config file.
+Give rpc.endpoint with the INDEXER_RPC_ENDPOINT environment variable or the --config file.
```

- 오류 줄, 뒤의 두 줄, 종료 코드 1은 같다.
- 확인 뒤 head의 테스트 파일로 되돌렸다.

### 직접 실행

- head 바이너리를 빈 디렉터리에서 실행했다. 환경 변수 `INDEXER_DB_PATH`는 지웠다.
- `INDEXER_RPC_ENDPOINT=http://127.0.0.1:1 indexer resume-check --log-level error`

```
Error: invalid configuration: database path is required
Give database.path with the INDEXER_DB_PATH environment variable or the --config file.
Settings come from defaults, the --config file, INDEXER_* environment variables and flags, later ones winning.
Run 'indexer resume-check --help' for the flags and the settings they set.
```

- 종료 코드는 1이다. 이 경우는 테스트 표에 없다.
- `--db-driver postgres`로 DSN을 빠뜨리면 안내 줄이 없다. `MissingSettingError`가 아닌 오류라서다.

---

## 4. API 응답 비교

- 같은 테스트 파일 하나를 기준과 head의 `pkg/api`에 넣어 돌렸다. 파일은 실행 뒤 지웠다.
- 입력은 `ChainInfo` 다섯 개다. 두 버전에 같은 타입이 있어서 그대로 쓸 수 있다.
  - 모든 필드를 채운 체인. RPC와 WS URL에 사용자 정보, 경로, 쿼리를 넣었다.
  - 빈 체인. 문자열과 시각이 모두 영값이다.
  - 잘못된 URL을 가진 체인
  - `StartedAt`이 영값 시각을 가리키는 체인
  - id와 이름에 HTML 특수문자와 따옴표가 있는 체인
- chi 라우터로 세 요청을 보냈다. 빈 목록도 따로 확인했다.
  - `GET /chains`
  - `GET /chains/full/graphql`(등록됐지만 저장소가 없음)
  - `GET /chains/missing/graphql`(없는 체인)
- 상태 줄, `Content-Type`, 본문을 한 파일로 모아 `cmp`로 비교했다. **두 출력은 바이트 단위로 같다.**
- 확인한 것
  - 필드 이름과 순서가 같다.
  - `wsEndpoint`, `startedAt`의 `omitempty` 동작이 같다. 빈 체인에서 둘 다 빠진다.
  - `rpcEndpoint`는 스킴과 호스트만 남는다. 해석할 수 없는 URL은 빈 문자열이 된다. 두 버전이 같다.
  - 오류 응답 `{"error":"chain is not running"}`(503), `{"error":"chain not found"}`(404)가 같다.
- GraphQL과 JSON-RPC에는 체인 설정이나 `ChainInfo`를 내보내는 응답이 없다.
  - `pkg/api/graphql`, `pkg/api/jsonrpc`, `internal/api`, `x/`에서 `ListChains`와 `ChainInfo`를 찾았다. 0건이다.
  - `TestSchemaSnapshot`, `TestMethodsStayServed`가 `-update` 없이 통과한다.
- `/chains/{id}/...`의 나머지 경로는 체인의 GraphQL·RPC 처리기로 넘긴다. 체인 설정을 본문에 쓰지 않는다.

---

## 5. 변이 시험

- 변이마다 운영 코드 한 곳을 바꾸고 관련 테스트를 돌린 뒤 `git checkout`으로 되돌렸다.

| 번호 | 변이 | 결과 | 잡은 테스트 |
| --- | --- | --- | --- |
| M1 | `chainResponseOf`에서 `StartHeight` 삭제 | 잡힘 | `TestChainsResponseJSON` |
| M2a | `Config.Validate`의 `worker count must be positive` 문구 변경 | 잡힘 | `TestValidateMessages`, `TestValidateCheckOrder`, `TestValidateConfigMessages` |
| M2b | `ChainConfig.Validate`의 `state_batch_size` 문구 변경 | **살아남음** | 없음 |
| M2c | `ChainConfig.Validate`의 `name is required`를 `name is missing`으로 | 잡힘 | `TestChainConfigValidate` |
| M3a | `ChainConfig.Validate`에서 name 검사를 id 검사 앞으로 | **살아남음** | 없음 |
| M3b | `validateMultiChain`에서 id 형식 검사를 큐 한도 검사 앞으로 | 잡힘 | `TestValidateCheckOrder` |
| M4a | `chainAppConfig`에서 `WSEndpoint` 대입 삭제 | 잡힘 | `TestChainAppConfigMapsEveryChainField` |
| M4b | `chainAppConfig`에서 `Features` 대입 삭제 | 잡힘 | `TestChainAppConfigMapsEveryChainField`, `TestChainFeaturesFromYAML` |
| M4c | `initMultiChainManager`에서 `Workers` 기본값 삭제 | 잡힘 | `TestMultiChainManagerChainConfigs` |
| M5 | CLI `report`에서 안내 줄 출력 삭제 | 잡힘 | `TestMissingRequiredSettingMessage` |

- 10개 중 8개를 잡았다.
- 살아남은 둘은 모두 매니저 등록 검증(`ChainConfig.Validate`)이다.
  - 기존 테스트는 결함 하나짜리 입력만 쓰고, 문구를 부분 비교한다.
  - 큐 한도, `state_batch_size`, 잘못된 id 문구는 확인하지 않는다.
- 코드 자체는 옛 함수와 줄 단위로 같다. 그래서 지금 동작은 지켜졌다. 앞으로의 변경을 막을 안전망이 없을 뿐이다(`review-e.md` 낮음 1).

---

## 6. 위생 검사

- 추가된 줄 검색: `/Users/`, `/home/`, `/var/folders`, `/private/tmp`, `.local`, `hostname` 출력
  - 걸린 두 줄은 `c.local.Lookup`(코드)과 `progress-e.md`의 검색어 설명이다. 오탐이다.
- 추가된 줄의 URL은 `127.0.0.1`, `localhost`, `*.invalid`뿐이다.
- 내부 이슈 번호 형식 검색: 0건
