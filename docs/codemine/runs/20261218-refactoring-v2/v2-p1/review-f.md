# V2-P1-f 독립 검토: AST 경계 게이트

## 1. 대상과 결론

- 브랜치 `test/ast-boundary-gate`, head `6a48f1e7`이다. 기준은 `origin/test/v2-safety-nets` `015325dc`(#303, 아직 머지 전)다.
- 검토 범위는 `015325dc..HEAD`다. 바뀐 `.go` 파일은 모두 `_test.go`이고 운영 코드 변경은 0건이다.
- 구현자 기록(`progress-f.md`)을 믿지 않고 코드, 그래프, 변형 시험으로 다시 확인했다.
- 판정은 **수정 필요**다. 필수 수정은 한 건이다. 식별자 규칙이 표준 EVM 필드(EIP-4788 `ParentBeaconRoot`)를 체인 고유 이름으로 센다(F1).
- 수정 범위는 테스트 파일과 한도 파일뿐이다. 운영 코드는 바뀌지 않는다.
- 게이트 자체는 동작한다. 세 가지 변형(체인 import, 맥락 위반, 식별자 초과)을 모두 분명한 메시지로 잡았다(validation-f.md 3절).

---

## 2. 발견 사항

### F1 (필수 수정): `beacon`이 표준 EVM 필드를 센다

- 위치: `pkg/chains/chain_identifiers_test.go:41`(`chainWords`), `:49-52`(단어 비교), `pkg/chains/testdata/chain-identifiers.txt`.
- 새로 오른 한도 11건 중 10건이 EIP-4788 필드 `ParentBeaconRoot`다. 체인 고유 이름이 아니다.
  - `pkg/core/model` 6건: `codec.go:124`, `:426`(2건), `:474`(2건), `model.go:41`.
  - `pkg/core/gethconv` 4건: `:51`(2건), `:229`(2건).
  - `pkg/execution` 1건: `blob_supply.go:101`.
  - 나머지 1건은 `cmd/indexer/main.go:24`의 `"indexer-arc"`다. 이것은 실제 체인 이름이고 한도 상승이 맞다.
- 결과로 한도 파일이 표준 필드를 "체인 고유 부채"로 기록한다.
- 같은 이름을 새 패키지에서 쓰면 게이트가 실패한다. `pkg/fetch`에 `"parentBeaconBlockRoot"` 문자열 하나를 넣자 `pkg/fetch: 1 chain-specific names, limit 0: move chain-specific code into x/<chain>/`로 실패했다. 표준 필드를 `x/<chain>`으로 옮기라는 안내는 틀렸다.
- 기존 예외 장치 `standardNames`(`:35`)는 정규식 경로에만 적용된다. 새 단어 경로(`:49`)는 이 예외를 거치지 않는다.
- 설계서도 이 규칙과 어긋난다.
  - 설계서 "체인 레이어 필수 구조 개선" 5항(`refactoring-v2-design.md:378`)은 `beacon`을 정규식에 넣으라고 한다. plan도 같다.
  - 그러나 같은 설계서 3항(`:372`)은 CL 모델(`BeaconSlot`, `BeaconBlock`)을 `pkg/core/model/consensus_layer.go`, 즉 커널에 둔다. 4.1절 표도 CL을 `consensuslayer` 공용 능력으로 둔다. Beacon은 특정 체인이 아니다.
  - 그대로 두면 Phase 4가 커널에 CL 모델을 넣을 때마다 커널 한도가 오른다.
- 권고: 단어 비교 전에 EIP-4788 이름(`ParentBeacon(Block)?Root`, `parent_beacon_block_root`, `parentBeaconBlockRoot`)을 지운다. `standardNames`를 단어 경로에도 적용하면 된다. 그 뒤 `-update`로 한도를 다시 만든다. `pkg/core/model`, `pkg/core/gethconv`, `pkg/execution`의 행은 사라져야 한다.
- 대안: `beacon`을 `chainWords`에서 빼고 설계서 378행을 고친다. CL은 체인이 아니라 공용 능력이기 때문이다. 이 선택은 설계 문구를 바꾸므로 사용자 확인이 필요하다.
- `wbft`는 설계서 378행에 있지만 plan에는 없다. 기존 정규식(`:30`)에 이미 들어 있어 누락이 아니다.

### F2 (권장): 매핑 밖 패키지 79개가 검사되지 않는다

- 위치: `scripts/check_ast_boundaries.py:32-48`(`CONTEXTS`), `:187-195`(`context_violations`의 `a is None or b is None`).
- 출발이나 도착 중 하나라도 매핑 밖이면 간선을 건너뛴다. 매핑된 패키지에서 매핑 밖 모듈 내부 패키지로 가는 간선이 158개 있다.
- 가장 큰 구멍은 커널이다. `pkg/core/port -> internal/userop` 간선이 있지만 보이지 않는다. P0-1 `baseline.md:82`가 이미 적은 간선이다. 설계서 4.1절은 커널을 "구현체 import 0건"으로 정한다.
- 새 패키지를 만들면 자동으로 매핑 밖이 된다. 그 패키지를 거치면 DAG 규칙을 우회할 수 있다.
- 설계서 근거: 4.1절은 "모든 패키지는 6개 Bounded Context를 따른다"고 쓴다. 표의 경로는 예시 수준이다. plan은 "매핑은 스크립트 상단 표로 둔다"고만 했다. 그러니 79개를 남긴 것은 plan 위반은 아니지만 설계 의도보다 좁다.
- 권고(작은 수정): 커널은 모듈 내부의 비커널 패키지를 어디든 import하면 위반으로 본다. 그러면 `kernel -> (unmapped)` 묶음에 `pkg/core/port -> internal/userop`이 이유와 함께 들어간다.
- 후속: 매핑 밖 패키지 수를 기준선에 적고 늘면 실패하게 한다. `internal/api/*`, `internal/source/*`, `internal/features/*`, `pkg/features/*`, `pkg/chainfeed/*`는 설계 표의 이웃 경로와 같은 맥락으로 매핑할 후보다.

### F3 (낮음): 기준선 이유 두 건이 실제 사용과 다르다

- `scripts/testdata/ast_boundaries.baseline.json:271` `ingestion->persistence`: 이유는 "fetch writer가 Pebble 저장소에서 블록 트랜잭션을 연다"이다. 실제 import는 `pkg/fetch/reorg.go:14`의 `storagepkg` 하나이고 `storagepkg.UndoWindow` 상수(`:105-106`)만 쓴다.
- 같은 파일 `:262` `ingestion->derived`: `pkg/source/facts -> pkg/feature`는 핸들러 호출이 아니다. `facts/state.go:52-54`가 `feature.ContractReader` 등의 인터페이스를 구현한다고 단언할 뿐이다.
- 이유는 묶음(맥락 쌍) 단위로 하나다. 간선 단위가 아니다. 그래서 한 묶음 안의 서로 다른 간선을 한 문장이 다 설명하지 못한다.

### F4 (낮음): `execwire`에서 `x/`로 가는 import는 Go 테스트가 잡지 않는다

- 위치: `pkg/chains/coupling_check_test.go:83`. `chainLinkViolations`는 `pkg`, `internal`, `cmd`, `x`만 걷는다.
- `execwire/zzmut/zz.go`에 `x/stablenet/consensus` import를 넣자 테스트는 통과했다. 같은 파일의 `pkg/chains/evm` import는 잡혔다.
- 실제 위험은 작다. `execwire/go.mod`는 루트 모듈을 요구하지 않으므로 CI의 `execwire` 모듈 `go vet` 단계가 해석 실패로 막는다. plan도 `execwire` 검사의 의미를 "파일 수준 고정"으로 한정했다.

### F5 (낮음): 스크립트 경계 처리

- `check_ast_boundaries.py:240`: 기준선 키가 `a->b->c`이면 `ValueError` 트레이스백과 종료 코드 1로 끝난다. 입력 오류 코드 2가 아니다. `load_baseline`(`:211`)이 `split("->")` 결과 길이를 확인하지 않는다.
- `:299-302`: `--update-baseline`은 이유가 `unreviewed`인 묶음을 써도 종료 코드 0이다. 다음 검사는 그 파일 때문에 종료 코드 2로 실패한다.
- `:317`, `:320`: 안내 문구가 stderr라서 CI 로그에서 `NEW` 줄보다 먼저 찍힌다. `:320`의 `--update-baseline` 안내에는 필요한 `--graph` 인자가 빠졌다. `docs/CI.md`에는 전체 명령이 있다.

### F6 (기록): CI 소요 시간이 아직 측정되지 않았다

- plan GREEN 기준은 "CI에서 해당 단계가 1분 안에 끝난다(측정값 기록)"이다. 체크리스트는 이 항목을 체크했지만 측정값은 로컬 값뿐이다.
- PR 첫 실행에서 `Import cycles and bounded contexts` 단계 시간을 재 `progress-f.md`에 적어야 한다.

---

## 3. plan 충실도와 이탈

| 항목 | 상태 | 설계 근거 |
| --- | --- | --- |
| 검사 함수 분리, 위반 픽스처 | 완료. `coupling_check_test.go`, `coupling_fixture_test.go` | plan 단계 1 |
| `chainNeutral` 다섯 경로 추가 | 완료. 다섯 디렉터리 모두 존재 | 설계서 378행 |
| 식별자 단어 경계 규칙 | 완료. 단 F1 | 설계서 378행, plan 단계 2 |
| 스크립트, 기준선, 스크립트 테스트 20개 | 완료 | 검증서 6.2절 |
| `import-cycles`, `context-dag` 구현, 나머지 둘은 `--list`에 미구현 표시 | 완료 | plan 단계 3 |
| `make check-ast`, CI 단계 하나 | 완료. 시간은 F6 | plan 단계 4 |
| `ci_scope.py` 분류 확인 | 완료. 세 파일 모두 코드로 분류 | plan 단계 5 |

이탈 네 건을 따로 판단했다.

- **간선 단위 기준선(숫자 대신)**: 정당하다. plan은 "숫자로 고정"이라 했지만 목적은 "신규 위반 0건"이다. 숫자 고정은 같은 맥락 쌍 안에서 간선 하나를 지우고 하나를 더하면 놓친다. 간선 단위가 더 엄격하다. 이유는 간선이 아니라 묶음마다 하나다(F3).
- **`examples/chainprofile` 집계 제외**: 정당하다. 별도 `go.mod`를 가진 Arc 프로필 모듈이다. 설계서 3계층 소유권 모델(`:310`)은 "외부 프로젝트 모듈의 `x/<chain>/`"을 체인 고유 코드로 본다. 이 예제는 그 외부 프로젝트를 흉내 낸다. 제외 전 기준에서 이 디렉터리의 한도 행은 없었다.
- **`x/*/cmd`, `x/*/bundle`을 delivery로 매핑**: 정당하다. 설계서 4.1절 표는 `x/<chain>`을 Context 2로 두지만, "체인별 고유 영역" 표(`:328`)는 `bundle/`, `cmd/`를 "조립점·바이너리"로 따로 적는다. Context 6은 "`cmd/*`와 `pkg/app`만 조립"이라 한다. 바이너리가 `pkg/app`을 import하는 것을 위반으로 세지 않으려면 이 매핑이 필요하다.
- **매핑 밖 79개**: 부분적으로만 정당하다(F2). plan은 막지 않았지만 설계서 "모든 패키지" 문구보다 좁다. 커널 구멍은 이번에 막는 것이 좋다.

---

## 4. 기준선 표본 10개

`git log -S`로 각 간선이 처음 생긴 커밋을 찾았다.

| 간선 | 처음 생긴 커밋 | 이유 정확성 |
| --- | --- | --- |
| `pkg/core/port -> execwire` | #213 (2026-10-24) | 맞다. `execution_calls.go:12,21,26`이 `execwire.CallFrame`, `Result`, `Hash`를 쓴다 |
| `pkg/fetch -> pkg/storage` | 346833a8 (2026-01-24) | 틀리다(F3). 상수 `UndoWindow`만 쓴다 |
| `pkg/feature -> pkg/chains` | 2c0daafa (2026-10-06) | 맞다. `Profile chains.Profile`, `chains.FeeDelegationOf` |
| `internal/notifications -> pkg/stream` | #199 (2026-10-21) | 맞다. `stream.Bus` 구독 |
| `pkg/source/facts -> pkg/feature` | #179 (2026-10-19) | 부정확(F3). 인터페이스 구현 단언 |
| `x/stablenet/consensus -> pkg/storage` | #193 (2026-10-21) | 대체로 맞다. 실제로는 `storage.RegisterKeyspace` 등록이다 |
| `x/arc/preflight -> internal/config` | #232 (2026-10-28) | 맞다. `managedApp(c *config.Config, ...)` |
| `pkg/storage/postgres -> pkg/window` | #252 (2026-10-30) | 맞다. 원본 보존 범위와 삭제 |
| `x/arc/feed -> pkg/capture` | #193 (2026-10-21) | 맞다 |
| `pkg/chains -> execwire` | #229 (2026-10-27) | 맞다. `consensus.go:21,29,44`의 `execwire.Hash`, `execwire.Chain` |

- 65개 간선 전체에서 가장 최근 것은 `x/arc/nativestore -> execwire/cowstore`(#279, 2026-12-18)다. 이것은 설계서 L2(`execwire/cowstore` 통합)가 의도한 간선이다. 즉 설계서 4.1절 DAG(capabilities는 kernel만)와 L2 계획이 서로 어긋난다. 고칠 위반이 아니라 설계서가 정리할 항목이다.
- 그다음은 #257(2026-10-31)이다. 최근 PR(#297~#304)이 들인 간선은 없다. 지금 고쳐야 할 신규 위반은 없다.
- `kernel -> ingestion`(`pkg/core/port -> execwire`)은 기존 후속 목록에 없다. `open-items.md`, v2 plan, P0-1 `baseline.md`를 찾았다. P0-1은 `pkg/core/port -> internal/userop`만 적었다. 이 PR이 처음 드러낸 항목이다.
  - 지금 고치지 않는 것이 맞다. 운영 코드에서 포트 시그니처를 바꿔야 하고, `execwire`는 표준 라이브러리만 쓰는 와이어 타입 모듈이라 "최소 타입" 예외로 볼 여지도 있다.
  - `open-items.md`나 Phase 2/3 계획에 후속으로 적어야 한다.

---

## 5. CI와 스크립트 품질

- **정책**: 단계는 `lint` 작업에 하나뿐이고 `needs.scope.outputs.code == 'true'`일 때만 돈다(`ci.yml:100-102`). 문서만 바뀐 PR은 건너뛴다. `-race`나 반복 실행이 없다. `docs/CI.md`의 짧은 PR 경로 정책과 맞다.
- **모듈 다운로드**: 바로 앞 단계 `golangci-lint (tools/astgraph)`가 같은 모듈에서 `go vet ./...`을 돌린다. 그래서 `golang.org/x/tools`는 이미 받아져 있다. 루트 모듈 의존도 앞의 `go vet ./...`이 받는다. 새 다운로드가 생기지 않고, `setup-go`의 모듈·빌드 캐시를 같이 쓴다.
- **`ci_scope.py`**: 새 파일 세 개(`scripts/check_ast_boundaries.py`, 테스트, 기준선 JSON)가 코드로 분류된다. `verification/test_ci_scope.py`에 사례가 추가됐고 24개 테스트가 통과한다. 워크플로 정책 테스트도 통과한다.
- **표준 라이브러리만**: `argparse`, `json`, `re`, `sys`, `collections`, `pathlib`. 네트워크, 하위 프로세스, 셸 호출이 없다. 셸 주입 경로도 없다.
- **쓰기**: `--update-baseline`일 때만 기준선 파일에 쓴다. 명시적 플래그이고 의도된 동작이다. `make check-ast`는 그래프를 `build/astgraph`(gitignore)에만 쓴다.
- **결정성**: 간선, 순환, `--unmapped` 출력이 정렬된다. 기준선은 `sort_keys=True`로 쓴다.
- **종료 코드**: 0 통과, 1 새 위반, 2 입력 오류가 대부분 지켜진다. 예외는 F5다.
- **순환 규칙의 한계**: astgraph는 적재 오류가 있어도 경고만 내고 그래프를 만든다. 순환을 심으면 간선이 빠진 채로 통과한다. 구현자가 이미 기록했고 빌드가 먼저 막으므로 보조 장치로 받아들인다.

---

## 6. 머지 전에 할 일

1. F1을 고친다. 단어 경로에도 EIP-4788 예외를 적용하고 한도를 다시 만든다. `pkg/core/model`, `pkg/core/gethconv`, `pkg/execution` 행이 사라지는지 확인한다.
2. F2의 커널 구멍을 막는다. 커널에서 모듈 내부 비커널 패키지로 가는 간선을 위반으로 세고 `pkg/core/port -> internal/userop`을 기준선에 이유와 함께 넣는다. 이번 PR이 무거우면 후속으로 넘기되 open-items에 적는다.
3. `kernel -> ingestion`과 `execwire/cowstore` 간선을 설계서 정리 후속으로 기록한다.
4. F3 이유 두 줄을 고친다.
5. PR 첫 실행에서 CI 단계 시간을 잰다(F6).
6. F4, F5는 후속으로 둬도 된다.
