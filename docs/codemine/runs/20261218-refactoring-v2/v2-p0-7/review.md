# V2-P0-7 검토

검토 대상은 브랜치 `fix/jsonrpc-filter-caps`다. 기준은 main `e2d565e`이고 커밋은 `468772d..7c2f012` 5개다.
그 뒤 origin/main은 `0b0e9e4`(#294)로 나아갔다. 바뀐 파일은 실행 기록 문서 4개뿐이고 `git merge-tree`로 충돌이 없음을 확인했다.
구현 문서는 읽기만 했다. 판단은 코드와 직접 돌린 시험으로 했다. 임시 시험은 모두 지웠다.

## 1. 결론

판정은 **머지 가능**이다. blocker와 major는 없다. minor 3건, nit 5건이 나왔다.

- D15 = A의 요구 다섯 가지는 모두 코드에 있다. 클라이언트별 상한(기본 64), 속도 제한과 같은 주소, 토픽 4자리와 자리별 1,000개, 주소 1,000개, 두 메서드가 함께 쓰는 검증 함수다.
- 대체 버킷은 문서에 적었다.
- 클라이언트 주소는 속도 제한기의 키와 같은 함수로 만든다. 신뢰하지 않은 peer가 헤더를 바꿔 새 버킷을 얻는 길은 없다.
- 개수 회계는 한 락 안에서 끝나고, 모든 제거 경로가 슬롯을 돌려준다.
- m1(설정 시험 두 개가 엉뚱한 이유로 통과)은 몇 줄이면 고친다. 머지 전에 고치기를 권한다.

---

## 2. 결함 목록

### m1 (minor) 로그 설정 검증 시험 두 개가 다른 이유로 통과한다

- 대상: `internal/config/config_test.go:527` `TestValidateInvalidLogLevel`, `:553` `TestValidateInvalidLogFormat`.
- 두 시험은 `Config` 리터럴을 만들고 `Validate()`가 오류를 내는지만 본다. 메시지는 보지 않는다.
- `Config.Validate`는 `c.API.validate()`(`internal/config/config.go:1630`)를 로그 검증(`:1651`)보다 먼저 부른다.
  리터럴에는 `JSONRPC.MaxFiltersPerClient`가 없어 0이고, 새 검증이 먼저 거절한다.
- 임시 시험으로 두 리터럴의 오류를 찍었다. 둘 다 `api.jsonrpc.max_filters_per_client must be positive`였다.
  main에서는 0값 `APIConfig`가 검증을 통과하므로 로그 검증까지 갔다(`git show origin/main:internal/config/config.go`의 `APIConfig.validate`).
- 그래서 지금은 로그 수준과 형식 검증을 지워도 두 시험이 통과한다.
- 구현자는 같은 이유로 리터럴 시험 네 곳(`TestConfigValidation` 세 케이스, `TestAPIKeyAuthRequiresKeys`, `TestKeyScopesValidation`)을 고쳤다. 이 두 개는 오류만 기대하므로 실패하지 않아 놓쳤다.
- 제안: 두 리터럴에 `API: APIConfig{JSONRPC: APIJSONRPCConfig{MaxFiltersPerClient: 64}}`를 넣거나, 메시지에 `log level`/`log format`이 있는지 본다.

### m2 (minor) 주소가 여럿인 클라이언트는 여전히 전역 상한을 채울 수 있다

- 상한은 주소마다 64개이므로 주소 64개면 전역 4,096개를 다 채운다.
- IPv6 클라이언트는 보통 /64 하나를 받는다. 주소 64개를 쓰는 데 드는 비용이 거의 없다. 속도 제한도 주소마다 따로이므로 만드는 속도도 늘어난다.
- D15 = A가 "속도 제한기와 같은 주소"를 정했으므로 설계 결정 안의 한계다. 속도 제한에도 같은 한계가 있다.
- M3이 말한 "한 주소가 4,096개를 독점"은 막혔다. "한 사람이 4,096개를 독점"은 주소 수만큼 어려워졌을 뿐이다.
- `docs/CONFIG.md:239-244`는 프록시 뒤의 공유 문제만 적고 이 한계는 적지 않는다.
- 제안: CONFIG.md에 한 문장을 더한다. IPv6 접두사 단위(/64) 묶음은 별도 결정으로 남긴다.

### m3 (minor) 동시성 시험이 같은 클라이언트의 경합과 만료를 다루지 않는다

- `TestClientCapConcurrent`(`pkg/api/jsonrpc/filter_client_cap_test.go:226`)는 클라이언트마다 고루틴 하나만 둔다.
  같은 클라이언트의 검사와 증가 사이 경합은 일어나지 않는다. 만료(`cleanup`)도 함께 돌리지 않는다.
- 체크리스트의 "여러 클라이언트의 동시 생성·제거·만료"와 다르다.
- 코드 자체는 맞다. 검사와 증가가 한 `fm.mu.Lock` 안에 있다(`filter_manager.go:159-193`).
- 임시 시험으로 확인했다. 같은 클라이언트에 고루틴 16개가 10번씩 만들고, 이어서 고루틴 16개가 생성·이중 제거를 200번 하는 동안 `cleanup`을 계속 돌렸다(만료 2ms).
  개수는 0 미만이나 상한 초과가 없었고, 끝에 `filters`와 `perClient` 맵이 모두 비었다. `-race -count=200`을 `GOMAXPROCS=1`과 기본값에서 통과했다.
- 제안: 위 형태의 시험을 하나 남긴다. 다중 체인 경로 `/chains/{id}/rpc`도 시험이 없다. 아래 3.1의 임시 시험 형태로 하나 남기면 좋다.

### nit

- **n1 `TestEthNewFilterAtCapReturnsLimitExceeded`가 전역 검사를 가리지 못한다.** (`filter_manager_id_test.go:111`)
  같은 대체 버킷이 4,096개를 채우므로 클라이언트 상한도 함께 걸린다. 전역 검사를 지운 코드에서도 통과했다(validation.md 2장).
  관리자 수준의 `TestFilterCapRejectsExcess`는 `ErrTooManyFilters`를 직접 보므로 전역 상한 자체는 지켜진다. 마지막 호출을 다른 클라이언트 컨텍스트로 하면 뜻이 분명해진다.
- **n2 `eth_getLogs`의 `blockHash` 조회가 크기 검증보다 먼저다.** (`methods_logs.go:49`, 검증은 `:146`)
  조회는 해시 하나의 점 조회이고, 속도 제한을 받으며, 이 변경 전에도 있었다. 무거운 범위 읽기(`getLogsBounded`)는 검증 뒤에 있다. 그래서 DoS 관점에서는 문제가 아니다.
  다만 제네시스 `blockHash`는 `:58`에서 빈 결과로 먼저 돌아간다. 주소 1,001개 필터에도 `-32602` 대신 `[]`를 준다(임시 시험으로 확인). 검증을 `blockHash` 분기 앞으로 옮기면 둘 다 정리된다.
- **n3 go-ethereum 대응 설명.** `filter_limits.go:9-11`은 go-ethereum의 `maxAddresses`를 든다. v1.16.5 `eth/filters/api.go`에는 `maxTopics`(`:51`)와 `maxSubTopics`(`:53`)만 있다.
  주소 상한은 `ethconfig.LogQueryLimit`(기본 1,000)이고 `GetLogs`에만 적용된다(`api.go:430-441`). 값은 같고 이 서버가 `eth_newFilter`까지 막으므로 더 엄격하다. 주석만 고치면 된다.
  참고로 go-ethereum은 토픽 배열 안의 `null`을 와일드카드로 받지만 이 서버는 `invalid topic format`으로 거절한다. 기존 동작이라 범위 밖이다.
- **n4 시험 문체.** `filter_client_cap_test.go:228`의 `cap`이 내장 함수 이름을 가린다. `:86`의 `time.Sleep(30ms)`는 만료를 기다리는 용도라 동기화 위반은 아니지만, 시계를 주입하면 시간에 기대지 않는다.
- **n5 `api.Config` 리터럴을 쓰는 임베딩 코드.** 새 필드를 빠뜨리면 `Validate`가 `JSON-RPC max filters per client must be positive`로 시작을 거절한다.
  저장소 안의 운영 리터럴은 `pkg/app/app.go:936` 하나이고 값을 채웠다(`:955`). 호환성 약속이 없는 패키지이며 오류 문구가 원인을 말하므로 문제로 보지 않는다.

---

## 3. 항목별 확인

### 3.1 클라이언트 식별

- `ClientIP`는 라우터 전체 미들웨어다(`pkg/api/server.go:214`). 속도 제한(`:225`)보다 앞이고 `/rpc`와 `/chains/{id}/rpc`(`chains.go:130`) 모두 이 뒤에 있다.
- 컨텍스트 주소는 `extractClientIP(r)`(`clientip.go:76-78`)로 만든다. 속도 제한기도 같은 함수로 키를 만든다(`ratelimit.go:135`). 사이의 미들웨어(로거, chi Recoverer)는 `RemoteAddr`를 바꾸지 않는다.
- 임시 시험 13케이스에서 컨텍스트 주소와 속도 제한 키가 모두 같았다.
  - IPv4, IPv6, IPv4-mapped(`[::ffff:192.0.2.7]` → `192.0.2.7`), zone(`fe80::1%en0`), 파싱 안 되는 peer(`pipe`)
  - 신뢰하지 않은 peer의 `X-Forwarded-For`와 `X-Real-IP` 무시
  - 신뢰한 프록시가 전달한 IPv4-mapped, IPv6, `X-Real-IP`
  - 읽을 수 없는 hop(프록시 주소로 돌아감), 여러 hop(오른쪽부터)
- 신뢰하지 않은 peer는 헤더를 바꿔도 같은 버킷이다. `TestTrustedProxyClientsAreSeparate`와 `TestJSONRPCFilterCapPerClient`가 이를 본다.
- 다중 체인: `mountChainRoutes`가 값을 넘기고(`chains.go:118`) 체인 핸들러를 만들 때 적용한다(`:250`).
  임시 시험으로 `/chains/a/rpc`에 상한 1을 걸었다. IPv4-mapped와 일반 IPv4(위조 헤더 포함)가 한 클라이언트로 묶였고, 신뢰한 프록시 뒤 클라이언트가 따로 셌다.
- 배치: 배치 전체가 요청의 `ctx`를 쓴다(`jsonrpc/server.go:133`, `:163`). 상한 2에서 `eth_newBlockFilter` 3개 배치는 세 번째가 `-32060`이었다(임시 시험, IPv6 peer).
- WebSocket: JSON-RPC 서버를 만드는 곳은 `server.go:370`과 `chains.go:246`뿐이다. `/ws` 허브와 GraphQL 구독은 필터 메서드를 받지 않는다.

### 3.2 개수 회계

- 검사 두 개와 증가가 같은 `fm.mu.Lock` 안에 있다(`filter_manager.go:159-193`). 전역을 먼저 본다.
- 증가는 맵에 넣은 뒤 마지막에 한다(`:191-192`). ID 생성이 실패하면(`:169-172`) 증가 전에 돌아가므로 새는 슬롯이 없다.
- 제거 경로는 둘이다. `RemoveFilter`(`:323-333`)와 만료 `cleanup`(`:403-414`) 모두 `deleteLocked`(`:417-423`)로 간다.
  `deleteLocked`는 있는 필터에만 불린다. 같은 ID를 두 번 지우면 두 번째는 `false`이고 줄이지 않는다.
- 0이 되면 맵 항목을 지우므로 `perClient`는 활성 필터 수(최대 4,096)를 넘지 않는다.
- 서버 종료(`Close`)는 필터를 지우지 않는다. 관리자가 함께 버려지므로 문제없다.
- `SetMaxFiltersPerClient`는 1 미만을 무시한다. 설정 두 곳이 먼저 거절하므로 운영 경로에서는 일어나지 않는다.

### 3.3 크기 검증

- 경계: 4자리, 1,000개, 1,000개는 통과하고 5, 1,001, 1,001은 `-32602`다(`TestLogFilterSizeCaps`, 두 메서드).
- 임시 시험으로 더 봤다. 4자리 × 1,000개 동시, 단일 문자열 토픽, 단일 문자열 주소는 통과한다.
  `null` 넷 뒤에 값 하나를 더한 5자리, 중첩 배열, 배열 안의 `null`은 `-32602`다. 뒤 둘은 기존 파서의 `invalid topic format`이다.
- `null` 자리는 자리 수에 들어간다. go-ethereum도 `len(raw.Topics)`로 센다(`api.go:659`).
- 검증 함수는 하나다(`filter_limits.go:22-35`). `eth_newFilter`(`methods_filter.go:130`)와 `eth_getLogs`(`methods_logs.go:146`)가 부른다. `eth_getFilterLogs`는 만들 때 검증한 필터를 쓴다.
- `eth_getLogs`의 순서 판단은 n2에 적었다.

### 3.4 설정

- 기본값 64는 상수 하나에서 온다(`internal/constants/constants.go:44`). `NewConfig`(`config.go:763`), `api.DefaultConfig`(`pkg/api/config.go:162`), 관리자 기본값(`filter_manager.go:98`)이 쓴다.
- YAML `api.jsonrpc.max_filters_per_client`와 `INDEXER_API_JSONRPC_MAX_FILTERS_PER_CLIENT`가 동작한다. 숫자가 아니면 오류다(`TestAPIJSONRPCFilterCap`).
- 0과 음수는 `APIConfig.validate`(`config.go:1783-1785`)와 `api.Config.Validate`(`pkg/api/config.go:203-205`)가 모두 거절한다.
- 운영의 `api.Config` 리터럴은 `app.go:936` 하나다. 단일 체인(`server.go:371`)과 다중 체인(`chains.go:118`, `:250`)에 전달된다.
- `pkg/app`의 설정·다중 체인 시험 27개가 통과했다. `TestControlledRPCMultiChainIsolation`을 포함한다. 다른 리터럴 시험의 문제는 m1이다.

### 3.5 바꾼 기존 시험

- `TestFilterIDsDoNotCollideBeyond256`(`filter_manager_id_test.go:23`): ID 1,000개를 한 버킷에 만든다. 상한을 올려야 돌아가고, 시험하는 것(ID 충돌)은 그대로다.
- `TestFilterCapRejectsExcess`(`:91`): `ErrTooManyFilters`를 직접 본다. 전역 검사를 지우면 실패하므로 여전히 전역 상한을 시험한다.
- `TestEthNewFilterAtCapReturnsLimitExceeded`(`:111`): n1.
- `internal/config`의 리터럴 네 곳은 맞게 고쳤다. 놓친 두 곳은 m1이다.

### 3.6 문서

- `docs/CONFIG.md:170-171`, `:239-246`, `docs/API.md:99-112`, `docs/FRONTEND_MIGRATION.md:39`, `CLAUDE.md`의 API protections 문단이 코드와 맞는다.
  키 이름, 기본값, 환경 변수, `-32060`과 `-32602`, 세 생성 메서드, 반환 경로, 대체 버킷, 프록시 주의가 들어 있다.
- 빠진 것은 m2의 다중 주소 한계뿐이다. `CONFIG.md:245`의 "go-ethereum과 같다"는 값 기준으로 맞다(n3).

### 3.7 위생

- 코드, 주석, 공개 문서, 커밋 메시지에 티켓 ID와 로컬 경로가 없다(diff의 추가 줄을 정규식으로 훑음).
- 내부 단계 이름(`V2-P0-7`, `D15`, `M3`)은 `docs/codemine/runs/` 아래 실행 기록에만 있다. 이 디렉터리의 기존 문서와 같은 관례다.
- `go.mod`, `go.sum` 변경은 0줄이다.

---

## 4. 확인하지 않은 것

- `pkg/app` 전체, PostgreSQL 시험, `make test-ci-short`는 돌리지 않았다. 바뀐 경로는 API 계층뿐이다.
- 실제 리버스 프록시(nginx 등) 뒤에서는 돌려 보지 않았다. httptest로 `RemoteAddr`와 헤더를 정했다.
- m2의 IPv6 /64 공격 비용은 추론이다. 측정하지 않았다.
