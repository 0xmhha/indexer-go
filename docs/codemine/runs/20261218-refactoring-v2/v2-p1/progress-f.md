# V2-P1-f 진행 기록: AST 경계 게이트

## 1. 브랜치와 커밋

- 브랜치: `test/ast-boundary-gate`. 기준은 `origin/test/v2-safety-nets` 015325dc다(#303, 아직 머지 전).
- 커밋 네 개를 만들었고 푸시는 하지 않았다.
  - `test: split coupling checks for fixtures and cover more neutral packages`
  - `test: match arc, wemix and beacon as whole words in identifier limits`
  - `test: add an import boundary gate over the astgraph import graph`
  - `ci: run the import boundary gate in the lint job`
- 운영 Go 코드 변경은 0건이다. 바뀐 `.go` 파일은 모두 `_test.go`다.
- #303이 머지되면 `git rebase --onto origin/main 015325dc`로 옮긴다.

## 2. 추가한 것

- `pkg/chains/coupling_check_test.go`: 검사 함수 세 개(`neutralProfileViolations`, `chainLinkViolations`, `capabilityViolations`)를 분리했다. 저장소 루트를 인자로 받아 임시 디렉터리 픽스처에도 돌릴 수 있다.
- `pkg/chains/coupling_fixture_test.go`: 위반 픽스처 테스트다. 깨끗한 트리는 통과하고 위반 트리는 건수까지 맞게 잡는지 본다. 목록에 없는 디렉터리와 능력 소스가 없는 저장소는 오류로 끝난다.
- `chainNeutral`에 `execution`, `nodefeed`, `stream`, `declared`, `../execwire`를 더했다. 다섯 경로 모두 디렉터리가 있고, 위반 import도 0건이라 도입 시점에 GREEN이다.
- 식별자 규칙: `arc`, `wemix`, `beacon`을 단어 단위로 센다. 식별자는 camelCase와 snake_case로, 문자열은 영숫자가 아닌 문자로 쪼갠 뒤 비교한다. `search`, `archive`, `march`는 걸리지 않는다. 테스트는 `chain_words_test.go`다.
- `scripts/check_ast_boundaries.py`: 표준 라이브러리만 쓴다. `--graph`, `--baseline`, `--list`, `--unmapped`, `--strict`, `--update-baseline`을 받는다. 종료 코드는 0(통과), 1(새 위반), 2(입력 오류)다.
- `scripts/testdata/ast_boundaries.baseline.json`: 현재 위반을 맥락 쌍마다 한 묶음으로 두고 묶음마다 이유를 적었다. 이유가 비었거나 `unreviewed`면 입력 오류다.
- `scripts/test_check_ast_boundaries.py`: 20개 테스트. 순환, 맥락 위반, 기준선 허용과 초과, 입력 오류, `--list`, `--update-baseline`을 본다.
- `Makefile`의 `check-ast`와 `.github/workflows/ci.yml`의 단계 하나. `lint` 작업에서 `needs.scope.outputs.code == 'true'`일 때만 돈다.
- `docs/CI.md`에 게이트 설명을 더했다.

## 3. 구현한 규칙과 아직 없는 규칙

`--list`의 출력이다.

| 규칙 | 상태 |
| --- | --- |
| `import-cycles` | 구현 |
| `context-dag` | 구현 |
| `no-background-context` | 미구현. 요청 경로 컨텍스트 작업이 소유한다 |
| `no-sql-concatenation` | 미구현. 저장소 질의 작업이 소유한다 |

맥락 매핑은 설계서 4.1절 표를 그대로 옮겼다. 표에 없는 패키지는 검사하지 않는다(`--unmapped`로 79개가 나온다). 테스트 보조 패키지(`pkg/testchain`, `apptest`, `featuretest`, `streamtest`, `porttest`, `internal/testutil`, `observetest`, `e2e`, `examples`)는 제외했다.

## 4. RED 증거

### 4.1 목록 확장

검사 함수를 분리한 뒤, 새 다섯 경로를 뺀 옛 `chainNeutral`로 픽스처 테스트를 돌렸다. 목록에 없으니 위반 import를 놓친다.

```
--- FAIL: TestNewNeutralDirectoriesAreChecked (0.00s)
    --- FAIL: .../execution   "execution" is not in chainNeutral
    --- FAIL: .../nodefeed    "nodefeed" is not in chainNeutral
    --- FAIL: .../stream      "stream" is not in chainNeutral
    --- FAIL: .../declared    "declared" is not in chainNeutral
    --- FAIL: .../../execwire "../execwire" is not in chainNeutral
```

목록을 되돌리자 GREEN이다. 같은 실행에서 `TestChainLinkCheck`와 `TestCapabilityCheck`도 실패했는데, 픽스처에 `internal/` 디렉터리가 없어서였다. 픽스처 헬퍼를 고쳐 해결했다(검사 결함이 아니다).

### 4.2 식별자 규칙

`isChainSpecific("Arc")`, `"ArcConfig"`, `"wemix"`, `"BeaconRoot"`, `"parent_beacon_block_root"` 등 12개가 옛 정규식에서 false였다. 단어 단위 비교를 넣자 모두 통과하고 `search`, `Archive`, `march`, `arcade`는 false로 남는다.

### 4.3 스크립트

- 변형 시험: `find_cycles`와 `context_violations`가 항상 빈 결과를 돌려주게 바꾸자 테스트 7개가 실패했다. 되돌리면 20개가 통과한다.
- 실제 저장소 시험: `pkg/core/model`에 `pkg/window`를 import하는 파일을 임시로 두고 `make check-ast`를 돌렸다. `NEW  context-dag: kernel -> ingestion: pkg/core/model imports pkg/window`와 함께 종료 코드 1이 나왔다. 파일을 지운 뒤 다시 통과했다.

## 5. 기존 코드에서 찾은 위반

운영 코드는 고치지 않았다. 전부 기준선에 이유와 함께 넣었다.

### 5.1 맥락 위반(75개 패키지, 675개 import 간선 중 65개)

| 맥락 쌍 | 개수 | 내용 |
| --- | --- | --- |
| capabilities → ingestion | 38 | `x/arc/*`, `x/stablenet/*`, `pkg/chains`가 `execwire`, `pkg/execution`, `pkg/capture`, `pkg/window`, `pkg/source`를 import한다 |
| persistence → ingestion | 8 | `pkg/storage/postgres`가 `execwire`, `pkg/execution/*`, `pkg/window`를 import한다 |
| capabilities → delivery | 6 | `x/stablenet/*/api`와 `x/arc/preflight`가 `pkg/api/*`, `internal/config`를 import한다 |
| capabilities → derived | 3 | `x/stablenet/features/*`가 `pkg/feature`를 import한다 |
| capabilities → persistence | 3 | `x/stablenet/*`가 `pkg/storage`를 import한다 |
| ingestion → derived | 2 | `pkg/fetch`, `pkg/source/facts`가 `pkg/feature`를 import한다 |
| derived → capabilities | 1 | `pkg/feature` → `pkg/chains` |
| derived → delivery | 1 | `internal/notifications` → `pkg/stream` |
| ingestion → delivery | 1 | `pkg/fetch` → `pkg/stream` |
| ingestion → persistence | 1 | `pkg/fetch` → `pkg/storage` |
| kernel → ingestion | 1 | `pkg/core/port` → `execwire` |

합은 65개다. 커널이 `execwire`를 import하는 한 건(`pkg/core/port`)이 눈에 띈다. P0-1 기준선이 적은 `pkg/core` → `internal/userop` 간선은 `internal/userop`이 매핑 밖이라 이 게이트에서는 보이지 않는다.

### 5.2 순환 import

0건이다. 다만 Go 컴파일러가 순환 import를 거부하고 astgraph는 적재 오류가 있어도 경고만 내고 그래프를 만든다. 순환을 심으면 간선이 빠진 채로 통과할 수 있다(확인: `pkg/core/model`이 `pkg/core/port`를 import하는 임시 파일을 두자 간선이 사라지고 게이트는 통과했다). 순환은 빌드가 먼저 막으므로 이 규칙은 보조 장치다.

### 5.3 식별자 한도 변화

정규식을 넓히자 다음 패키지의 한도가 늘었다. 나머지는 그대로다.

| 패키지 | 이전 | 이후 |
| --- | --- | --- |
| `cmd/indexer` | 3 | 4 |
| `pkg/core/gethconv` | 0 | 4 |
| `pkg/core/model` | 0 | 6 |
| `pkg/execution` | 0 | 1 |

`examples/chainprofile`은 Arc 프로필을 담은 별도 모듈이라 `x/<chain>`처럼 집계에서 뺐다(4건). 이 제외는 계획에 없던 선택이다.

## 6. 계획과 다른 점

- 기준선 형식: 계획은 위반 목록을 숫자로 고정한다고 했다. 간선 단위로 고정해 새 위반이 같은 맥락 쌍 안에서도 잡히게 했다.
- 기준선 파일에서 사라진 항목은 기본으로 실패시키지 않는다. 병렬 PR이 위반을 고치면 기준선 충돌이 나기 때문이다. `--strict`로 켤 수 있다.
- 기준선 위치는 계획의 `scripts/testdata/ast_boundaries.baseline.json`을 따랐다. P0-1의 `baseline.md`는 사람이 읽는 기록이라 형식을 공유하지 않는다.
- `make check-ast`는 그래프를 `build/astgraph`에 쓴다. 처음에 임시 디렉터리를 지우는 `rm -rf`를 넣었다가 안전 검사에 막혀 `build/`(gitignore, `make clean`이 지움)로 바꿨다.
- `x/<chain>/cmd`와 `x/<chain>/bundle`은 조립 코드라 delivery로 매핑했다. 설계서 표에 명시된 것은 `cmd/*`뿐이다.
- 단계 5는 `ci_scope.py`를 읽어 확인했다. `scripts/*.py`는 문서가 아니라 코드로 분류된다. `verification/test_ci_scope.py`에 새 파일 세 개를 사례로 더했다.

## 7. 시간

- `make check-ast`: 따뜻한 로컬에서 4.4초 두 번, 처음 8.2초(스크립트 테스트 2.5초 포함). astgraph 그래프 생성이 약 3.9초다.
- CI 소요 시간은 측정하지 못했다. 러너의 빈 캐시에서 `golang.org/x/tools`를 받는 시간이 더해진다. PR을 올려 첫 실행에서 재야 한다.

## 8. 게이트

- `go build ./...`, `go vet ./...`: 통과.
- `GOTOOLCHAIN=go1.26.8 make lint`: 0 issues.
- `go test -count=1 ./pkg/chains/...`: 통과(`TestAAProcessorsDoNotImportFetch` 유지).
- `make check-ast`: 통과(0 new violations).
- `python3 -B -m unittest scripts/test_check_ast_boundaries.py`: 20개 통과.
- `python3 -B -m unittest discover -s verification -p 'test_ci_*.py'`: 24개 통과(워크플로 정책 포함: 새 단계가 `needs.scope.outputs.code` 조건을 가진다).
- `python3 -B scripts/check_docs.py`: 오류 0.
- `betterleaks git . --pre-commit --staged`: 커밋마다 누출 없음.
- 골든과 스냅샷 파일 변경 없음. `go.mod`, `go.sum` 변경 없음.

## 9. 확인하지 못한 것

- GitHub Actions에서의 실제 실행과 소요 시간.
- 캐시가 빈 러너에서 `tools/astgraph` 의존을 받는 데 걸리는 시간.
- 전체 `go test ./...`와 `make test-ci-short`는 돌리지 않았다. 운영 코드 변경이 없고 `pkg/chains` 테스트만 바뀌었다.

## 10. 검토 반영(review-f.md)

- F1: `standardNames`를 부분 문자열 검사와 단어 검사 양쪽에 적용한다. EIP-4788 이름(`ParentBeaconRoot`, `parentBeaconBlockRoot`, `parent_beacon_block_root`, `BeaconRoots`, `BEACON_ROOTS_ADDRESS`)은 세지 않는다. `beacon`은 `chainWords`에 남겼고 `BeaconSlot`, `beaconBlock` 같은 이름은 센다.
  - RED: `parentBeaconBlockRoot` 등 5개가 true로 나왔다. GREEN: 모두 false, `BeaconSlot`은 true.
  - 한도: `pkg/core/model`(6), `pkg/core/gethconv`(4), `pkg/execution`(1) 행이 사라져 이전 값(0)으로 돌아갔다. `cmd/indexer` 3→4(`"indexer-arc"`)는 그대로다.
- F2: 커널 패키지가 모듈 안의 다른 패키지를 import하면, 대상이 매핑 밖이어도 위반이다(`kernel->unmapped`). `pkg/core/port -> internal/userop` 한 건이 이유와 함께 기준선에 들어갔다. 테스트 보조 패키지(`EXEMPT`)는 제외한다.
  - 매핑 밖 패키지는 기준선에 목록과 개수(69)를 둔다. 새 패키지가 생기면 이름을 적어 실패시킨다. 목록에서 사라진 것(매핑됨)은 알림만 한다.
  - `--unmapped`는 테스트 보조 패키지를 뺀다(전에는 79개, 지금은 69개).
  - RED: 옛 스크립트에 새 테스트를 돌리면 12개가 실패했다. 실제 저장소에서 `pkg/core/model`이 `internal/lru`를 import하면 `NEW context-dag: kernel -> unmapped`, `internal/zzfresh` 패키지를 만들면 `NEW unmapped: 70 packages ... internal/zzfresh`로 종료 코드 1이 나왔다. 임시 파일은 지웠다.
- F3: 기준선 이유 두 건을 고쳤다. `pkg/fetch -> pkg/storage`는 `reorg.go`의 `UndoWindow` 상수만 쓴다. `pkg/source/facts -> pkg/feature`는 인터페이스 구현 단언뿐이다.
- F5: 키가 `<맥락>-><맥락>` 형식이 아니면 오류 메시지와 종료 코드 2로 끝난다. `--update-baseline`은 이유가 비었거나 `unreviewed`인 묶음이 있으면 아무것도 쓰지 않고 종료 코드 2다. 새 묶음의 이유는 `--reason '<묶음>=<이유>'`로 준다. `NEW` 줄을 먼저 출력하고 stdout을 비운 뒤 안내를 stderr에 낸다. 안내 명령에 `--graph`를 넣었다.
- 스크립트 테스트는 20개에서 31개가 됐다.

### 후속 설계 항목(지금 고치지 않는다)

- `pkg/core/port -> execwire`: 커널이 와이어 타입을 import한다(#213). 포트 시그니처를 바꿔야 해서 설계 단계에서 다룬다. `execwire`를 최소 타입 모듈로 보고 커널 예외로 둘지 정해야 한다.
- `x/arc/nativestore -> execwire/cowstore`(#279): 설계서 L2가 의도한 간선인데 4.1절 DAG는 capabilities가 kernel만 import하게 한다. 설계서 안에서 두 문구를 맞춰야 한다.
