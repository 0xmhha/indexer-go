# V2-P1-c 독립 검토

## 1. 대상과 결론

- 브랜치 `refactor/remove-pending-pool`, head `db1cb748`을 검토했다. 기준은 `origin/test/v2-safety-nets` `015325dc`(PR #303, 아직 머지 전)다.
- 검토 범위는 `015325dc..HEAD`의 커밋 네 개다(`9b83b89f`, `d3978f3a`, `d6fdc0e5`, `db1cb748`).
- 구현자의 기록을 그대로 믿지 않았다. `git grep`, 기준 커밋 소스, 기준 커밋 복사본에서 새 테스트 실행, 변이 실험으로 다시 확인했다.
- 판정은 **머지 가능**이다. 높음·중간 등급 항목은 없다. 낮은 등급 항목 넷은 이 PR에서 고치면 좋지만 머지를 막지는 않는다.
- 게이트 결과는 `validation-c.md`에 있다.

---

## 2. 정말 죽은 코드인가

### pending pool

기준 커밋 `015325dc`에서 다음을 확인했다.

- `NewPendingPool`의 호출은 `pkg/api/jsonrpc/pending_pool_test.go`(18행부터 189행까지 10곳)뿐이다.
- `NewFilterManagerWithPendingPool`의 호출은 `pending_pool_test.go:192` 하나다. `SetPendingPool`은 호출이 없다.
- `FilterManager.pendingPool`은 비공개 필드다. 값을 넣는 곳은 위 두 함수뿐이다.
- 운영 코드는 `pkg/api/jsonrpc/methods.go:41`에서 `NewFilterManager`로만 만든다. `filterManager` 필드에 값을 넣는 곳도 여기 하나다.
- 그래서 운영에서 `pendingPool`은 항상 nil이었다. 기준 `filter_manager.go:573-576`은 nil이면 `[]common.Hash{}`를 돌려준다.
- 핸들러(`methods_filter.go:315-330`)는 이 목록을 `make([]string, len(...))`로 바꾼다. 결과는 빈 `[]string`이다.
- 새 특성화 테스트 `pending_filter_test.go`를 기준 커밋 복사본에 넣어 돌렸다. 통과했다. 제거 전후 동작이 같다.
- 판정: 동작 변경이 아니다. 데드코드 제거가 맞다.

저장소 전체 검색 결과는 다음과 같다. 대상은 `x/`, `examples/`, `tools/`, `cmd/`, 테스트, `docs/`를 모두 포함한다.

- `PendingPool`, `NewPendingPool`, `NewFilterManagerWithPendingPool`, `SetPendingPool`, `UpdateLastPendingTxIndex`, `GetPendingPoolSize`, `GetTransactionsSince`: 코드 일치 0건이다. 남은 일치는 `docs/codemine`의 계획·진행 기록뿐이다.
- `pending_pool`: 코드 일치 0건이다. `docs/analysis/graph/analysis.txt:162`에 한 줄이 남는다. 이 파일은 생성된 과거 스냅샷이다. P1-b에서 지운 `pkg/api/health.go`도 아직 적혀 있다. 테스트가 읽지 않는다. 범위 밖이다.
- `UpdateLastPendingTxIndex`는 `GetPendingTransactionsSinceLastPoll`의 pool 경로(기준 582행)에서만 불렸다. 계획보다 하나 더 지웠지만 근거가 맞다.

### `processBlockMetadata`

- 기준 `pkg/fetch/fetcher_processing.go:17-22`의 본문은 주석 세 줄과 `return nil`뿐이다.
- 호출은 두 곳이다.
  - `index_block.go:70`: `storeBlock` 다음, `publish` 앞.
  - `execution.go:113`: `PrepareWriters`(`:109`) 다음, `publish`(`:116`) 앞.
- 항상 nil을 돌려주므로 오류 경로가 생기지 않는다. 부수 효과가 없으므로 순서도 바뀌지 않는다.
- 다른 참조는 `docs/analysis`와 `docs/codemine`의 설명뿐이다.
- 판정: OK.

### Redis·Kafka 설정 구조체

- `EventBusRedisConfig`, `EventBusKafkaConfig`, `TLSConfig`: 코드 일치 0건이다.
- `EventBus.Redis`, `EventBus.Kafka`의 남은 코드 참조는 `config.go:1660`, `:1663`의 경고뿐이다.
- `x/`, `examples/`, `cmd/flags`에 Redis·Kafka 플래그나 참조가 없다. `make test-examples`가 통과했다.
- 판정: OK.

---

## 3. 결정 D1 준수

### D1이 정한 것

- `README.md:98`: "Redis·Kafka 설정 키는 받되 내용을 버리고 `UnsupportedSettings`로 경고한다. 기존 설정 파일이 깨지지 않게 한다."
- `v2-p1/plan.md` 후보 1: 환경 변수 `INDEXER_EVENTBUS_REDIS_*`·`KAFKA_*`가 설정돼 있으면 경고만 한다.
- 설계서 `docs/analysis/refactoring-v2-design.md:193`, `:723`은 "미연결 `config.go` 레거시 구조체 정리"만 적는다. D1의 세부는 README와 plan이 정본이다.
- 구현은 내용을 버리고(`RemovedSection.UnmarshalYAML`, `config.go:467`) 경고한다(`config.go:1660-1670`). D1과 같다.
- plan은 `yaml.Node` 보관을 제안했다. 구현은 빈 구조체로 바꿨다. `KnownFields(true)`가 `yaml.Node`의 내부 키를 거부하기 때문이다(progress-c.md 2절). 값을 하나도 남기지 않으므로 D1의 의도에 더 가깝다.

### 예전 YAML이 계속 읽히는가

기준 복사본과 head 복사본에 같은 임시 테스트를 넣어 `Load`로 비교했다. 임시 테스트는 저장소에 남기지 않았다.

| 입력 | 기준 `015325dc` | head `db1cb748` |
| --- | --- | --- |
| 예전 `docs/CONFIG.md` 전체 섹션(redis와 kafka, 둘 다 `tls` 블록, `password`, `sasl_password` 포함) | 읽힘, 경고 0개 | 읽힘, 경고 2개 |
| `redis.enabled: true`, 주소 없음 | `Validate` 오류 | 읽힘, 경고 1개 |
| `redis: ~` | 거부 | 읽힘, 경고 0개 |
| `redis: {}` | 읽힘 | 읽힘, 경고 1개 |
| `redis: "x"`(스칼라) | 거부 | 읽힘, 경고 1개 |
| `redis.password: ~` | 거부 | 읽힘, 경고 1개 |
| `redis.nope: 1`(예전에도 없던 키) | 거부 | 읽힘, 경고 1개 |
| `type: redis` | 읽힘, 경고 1개 | 읽힘, 경고 1개 |

- 기준에서 읽히던 입력은 head에서도 모두 읽힌다. 깨지는 설정 파일이 없다.
- head는 더 많은 입력을 받는다. 섹션 내용을 통째로 버리므로 자연스러운 결과다.
- 멀티체인: `internal/config.ChainConfig`와 `internal/multichain/config.go`에 eventbus 필드가 없다. 체인별 설정에 이 섹션이 나올 자리가 없다.
- `internal/nativepreflight/app.go:12`, `:56`도 같은 `ParseStrictYAML`과 `DecodeStrict`를 쓴다. 같은 결과를 얻는다.
- `strict.go`의 `validYAMLNulls`는 필드가 없는 `RemovedSection` 안으로 내려가지 않는다. 그래서 섹션 안의 null도 거부하지 않는다. 문제없다.

### 두 동작 변경

- `redis.enabled: true`에 주소가 없으면 예전에는 `Validate`가 거부했다. 지금은 읽히고 경고한다.
- 잘못된 `INDEXER_EVENTBUS_REDIS_DB`는 예전에는 로딩 오류였다. 지금은 무시되고 이름만 경고한다(임시 테스트로 확인).
- 둘 다 "내용을 버린다"의 직접 결과다. 검사할 값이 남지 않는다. D1이 허용하는 변경으로 판단한다.
- `docs/CONFIG.md:486`은 "내용은 버려지고, 경고가 나온다", "환경 변수도 무시하고 경고한다"고 적는다. `CLAUDE.md:149`는 "(content discarded)"를 적는다. 두 변경을 포괄한다.
- `Validate`가 더는 거부하지 않는다는 문장은 따로 없다. 필수는 아니다.

---

## 4. 보안: 버린 내용이 새지 않는가

- `RemovedSection`은 필드가 없다. YAML 노드를 받기만 하고 아무것도 저장하지 않는다(`config.go:464-467`).
- YAML 섹션 경고는 고정 문자열이다(`config.go:1661`, `:1664`). 값이 들어갈 자리가 없다.
- 환경 변수 경고는 이름만 모은다(`config.go:1708-1722`). `strings.Cut`의 `value`는 빈 값 여부 판단에만 쓰인다.
- 경고는 `pkg/app/start.go:64-66`에서 `zap.String("detail", msg)`로만 로그에 남는다. `logStartupInfo`(`start.go:129-149`)는 eventbus를 찍지 않는다.
- `Config`를 통째로 `json.Marshal`이나 `yaml.Marshal`하는 운영 코드는 없다(`git grep`).
- `DecodeStrict`의 오류는 `configfile.ErrInput` 하나로 바뀐다. 입력 내용을 오류에 담지 않는다.
- 임시 테스트에서 `password`, `sasl_password`, `INDEXER_EVENTBUS_REDIS_PASSWORD`, `INDEXER_EVENTBUS_KAFKA_SASL_PASSWORD`에 표식 문자열을 넣었다. 경고 어디에도 나오지 않았다.
- 판정: OK. 다만 "값은 찍지 않는다"를 고정하는 테스트가 없다(5절 L1).

---

## 5. 발견 사항

높음·중간 등급은 없다.

| 번호 | 등급 | 위치 | 내용 | 권고 |
| --- | --- | --- | --- | --- |
| L1 | 낮음 | `internal/config/eventbus_legacy_test.go:55-64` | 환경 변수 경고가 값을 담지 않는다는 계약을 테스트가 고정하지 않는다. 경고에 `name=value`를 넣는 변이가 살아남았다(6절 M4). 비밀번호가 들어갈 수 있는 변수라 고정할 가치가 있다 | 같은 테스트에 `require.NotContains(t, strings.Join(cfg.UnsupportedSettings(), "\n"), "redis.invalid")` 한 줄을 더한다 |
| L2 | 낮음 | `docs/CONFIG.md:23`, `:464`, `internal/config/config.go:436` | `CONFIG.md:23`의 "읽지만 반영되지 않는 설정" 목록에 `eventbus.redis`·`kafka` 섹션과 환경 변수가 없다. `CLAUDE.md:149`에는 있다. `CONFIG.md:464`와 `config.go:436` 주석은 아직 `local | redis | kafka | hybrid`를 고를 수 있는 값처럼 적는다. P1-a/b 검토가 "D1 문서화는 P1-c에서 한다"고 넘긴 항목이다(`review-ab.md:108`) | 목록에 두 섹션과 변수를 더하고, 주석을 "local만 연결됨, 나머지는 받고 경고"로 고친다. `Validate`가 `redis`·`kafka`·`hybrid` 타입을 계속 받는 것(`config.go:1525-1532`)은 D1과 맞으므로 그대로 둔다 |
| L3 | 낮음 | `pkg/api/jsonrpc/filter_manager.go:55-56` | `Filter.LastPendingTxIndex`는 이제 읽는 곳도 쓰는 곳도 없다. 공개 타입의 공개 필드라 `unused` 린터가 잡지 않는다(`make lint` 0 issues). plan이 남기라고 한 근거("`eth_newPendingTransactionFilter`가 쓴다")는 사실이 아니게 됐다. 이 필드에 값을 쓰던 곳은 지운 pool 경로(기준 `:188`, `:593`)뿐이었다 | 지우기를 추천한다. 저장소 안에 사용처가 0건이고 `pkg/` 패키지는 호환을 약속하지 않는다(`CLAUDE.md` Testing 절). 이 PR에서 지우거나 P1-d 전에 작은 커밋으로 지운다 |
| L4 | 낮음 | `pkg/api/jsonrpc/filter_manager.go:324` | `Close`에 "// Only close if owned by FilterManager" 주석만 남았다. 짝이던 pool 주석을 지워서 뜻이 없어졌다 | 주석을 지운다 |

참고 사항(조치 불필요):

- `redis: ~`(null)은 포인터가 nil이 되어 경고가 없다(`config.go:457`, `:1660`). 기준은 이 입력을 거부했다. 비밀이 담길 수 없으므로 문제없다.
- 환경 변수가 하나일 때도 경고 문구가 "X are ignored"다(`config.go:1668`). 문법만 어색하다.
- `GetPendingTransactionsSinceLastPoll`의 `ctx`, `store` 인자는 쓰이지 않는다(`filter_manager.go:537`). 기준에서도 쓰이지 않았다. 호출 시그니처를 유지하려는 선택으로 본다.
- 특성화 테스트의 `NotNil` 단언은 핸들러의 `make([]string, ...)` 변환이 늘 보장한다. 그래서 `GetPendingTransactionsSinceLastPoll`이 nil을 돌려줘도 통과한다(M5a). 외부 응답이 같으므로 테스트가 지켜야 할 행위는 지킨다.

---

## 6. 변이 실험

모든 변이는 실행 뒤 `git checkout`으로 되돌렸다. 마지막 `git status`는 깨끗했다.

| 번호 | 변이 | 실행 | 결과 |
| --- | --- | --- | --- |
| M1 | `RemovedSection.UnmarshalYAML`이 오류를 돌려준다 | `go test -run 'Legacy\|NoLegacy' ./internal/config/` | `TestLegacyEventBusKeysLoadAndWarn` FAIL. 잡힘 |
| M2 | `eventbus.redis`, `eventbus.kafka` 경고 두 개를 지운다 | 같음 | `TestLegacyEventBusKeysLoadAndWarn` FAIL. 잡힘 |
| M3 | `LoadFromEnv`의 `c.legacyEventBusEnv = legacyEventBusEnv()`를 지운다(환경 변수 경고 없음) | 같음 | `TestLegacyEventBusEnvIsReported` FAIL. 잡힘 |
| M4 | 환경 변수 경고에 `name=value`를 넣는다 | 같음 | ok. **살아남음**(L1) |
| M5a | `GetPendingTransactionsSinceLastPoll`이 nil을 돌려준다 | `go test -run TestPendingTransactionFilterReturnsEmptyList ./pkg/api/jsonrpc/` | ok. 살아남음. 응답이 같으므로 정상 |
| M5b | 같은 함수가 해시 하나를 돌려준다 | 같음 | FAIL. 잡힘 |

기준 커밋 복사본에 새 테스트를 넣은 결과도 확인했다.

- `TestPendingTransactionFilterReturnsEmptyList`: 통과. 행위 보존을 증명한다.
- `TestLegacyEventBusKeysLoadAndWarn`, `TestLegacyEventBusEnvIsReported`: 실패. 경고가 새 동작임을 보인다(RED).
- `TestNoLegacyEventBusKeysNoWarning`: 통과.

---

## 7. 머지 준비

- `git merge-tree --write-tree origin/main HEAD`: 종료 코드 0, 트리 `93686eff62af45214e570d7c5349f79cd8ca4883`. 충돌 없음.
- `origin/main`은 `402ede5a`(#304)다. merge-base는 `6320556b`다.
- 병합 트리 복사본에서 `go build ./...`, `go vet ./...`, `./pkg/api/jsonrpc/`, `./internal/config/`, `./pkg/fetch/` 테스트가 통과했다.
- 이 브랜치는 #303 위에 있다. #303이 먼저 머지되어야 한다. 머지 뒤 `git rebase --onto origin/main 015325dc`로 옮긴다(progress-c.md 1절).

---

## 8. 종합 판정

- pending pool 제거: OK. 운영에서 pool이 만들어진 적이 없다.
- `processBlockMetadata` 제거: OK.
- Redis·Kafka 설정(D1): OK. 예전 설정 파일이 모두 읽히고 값은 어디에도 남지 않는다.
- 문서: L2를 빼면 OK.
- 머지 판정: **머지 가능**. #303 머지와 rebase 뒤 PR CI의 short job이 통과해야 한다. L1~L4는 같은 PR에서 고치기를 권한다.
