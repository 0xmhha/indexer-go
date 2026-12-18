# V2-P1-f 검증: AST 경계 게이트

## 1. 기준

- 브랜치 `test/ast-boundary-gate`, head `6a48f1e7`에서 실행했다. 기준은 `015325dc`(#303)다.
- 네트워크를 쓰지 않았다. 모듈은 로컬 캐시에 있던 것만 썼다.
- 변형은 실행 직후 모두 되돌렸다. 각 변형 뒤 `git status --short`가 비어 있었다.
- 원격 기준은 로컬 `origin/main` `402ede5a`(#304 머지, 2026-12-18 21:02)다. 새로 fetch하지 않았다.

---

## 2. 게이트 실행 결과

| 명령 | 결과 |
| --- | --- |
| `go build ./...` | 통과 |
| `go vet ./...` | 통과 |
| `GOTOOLCHAIN=go1.26.8 make lint` | `0 issues.`, 종료 코드 0 |
| `go test -count=1 ./pkg/chains/...` | 4개 패키지 모두 `ok` |
| `make check-ast` | 스크립트 테스트 20개 OK, `154 packages, 75 in a context, 675 import edges: 0 new violations, 0 baseline entries gone`, 3.2초 |
| `python3 -B -m unittest scripts/test_check_ast_boundaries.py` | 20개 OK |
| `python3 -B -m unittest discover -s verification -p 'test_ci_*.py'` | 24개 OK |
| `python3 -B scripts/check_docs.py` | `4 selected files, 126 relative links, 0 errors` |

---

## 3. 변형 시험

### 3.1 중립 패키지의 금지 import

새로 목록에 넣은 디렉터리에 위반 파일을 두고 `go test -run 'TestChainNeutralPackagesDoNotImportProfiles|TestOnlyProductsImportChains' ./pkg/chains/`를 돌렸다.

| 변형 | 결과 |
| --- | --- |
| `pkg/stream/zz_mut1.go`가 `pkg/chains/evm` import | FAIL. `pkg/stream/zz_mut1.go imports chain profile github.com/0xmhha/indexer-go/pkg/chains/evm` |
| `pkg/execution/zz_mut1b.go`가 `x/stablenet/consensus` import | FAIL. `... imports .../x/stablenet/consensus: only x/<chain> code and tests link chains in` |
| `execwire/zzmut/zz.go`가 `pkg/chains/evm` import | FAIL. `execwire/zzmut/zz.go imports chain profile ...` |
| 같은 파일이 `x/stablenet/consensus` import | 잡히지 않음(review-f.md F4) |

`execwire` 루트 패키지에 직접 넣으면 `pkg/chains`와 순환이 생겨 테스트 빌드가 먼저 실패했다. 그래서 import되지 않는 하위 디렉터리를 썼다.

### 3.2 맥락 DAG 위반

| 변형 | 결과 |
| --- | --- |
| `pkg/declared/zz_mut2.go`가 `pkg/window` import (새 맥락 쌍 derived → ingestion) | `NEW  context-dag: derived -> ingestion: pkg/declared imports pkg/window` |
| `pkg/storage/postgres/zz_mut2b.go`가 `pkg/capture` import (기준선에 있는 쌍의 새 간선) | `NEW  context-dag: persistence -> ingestion: pkg/storage/postgres imports pkg/capture` |

두 변형을 함께 두고 `make check-ast`를 돌렸다. `2 new violations`와 함께 `make: *** [check-ast] Error 1`로 끝났다. 같은 맥락 쌍 안의 새 간선도 잡힌다.

### 3.3 한도에 걸린 패키지의 식별자

| 변형 | 결과 |
| --- | --- |
| `pkg/core/model/zz_mut3.go`에 `var ArcExtra = 1` (한도 6) | FAIL. `pkg/core/model: 7 chain-specific names, limit 6: move chain-specific code into x/<chain>/` |
| `pkg/fetch/zz_mut3b.go`에 `"parentBeaconBlockRoot"` 문자열 (한도 0) | FAIL. `pkg/fetch: 1 chain-specific names, limit 0: ...` 표준 EIP-4788 필드라 오탐이다(review-f.md F1) |

### 3.4 기준선 변경

기준선 사본을 임시 디렉터리에 만들어 `--baseline`으로 넘겼다. 그래프는 깨끗한 트리에서 다시 만든 것이다.

| 사본 | 결과 | 종료 코드 |
| --- | --- | --- |
| `kernel->ingestion`의 간선 `pkg/core/port -> execwire`를 지움 | `NEW  context-dag: kernel -> ingestion: pkg/core/port imports execwire` | 1 |
| 없는 간선 `pkg/fetch -> pkg/storage/postgres`를 더함 | `GONE context-dag: ingestion->persistence: pkg/fetch no longer imports pkg/storage/postgres` | 0 |
| 같은 사본에 `--strict` | 위와 같음 | 1 |
| 이유를 `unreviewed`로 바꿈 | `error: baseline group 'kernel->ingestion' needs a reason` | 2 |
| 키를 `kernel->ingestion->delivery`로 더함 | `ValueError` 트레이스백 | 1 (review-f.md F5) |
| `--graph /nonexistent.json` | `error: cannot read graph ...` | 2 |
| `--graph` 없음 | `--graph is required` | 2 |

---

## 4. 식별자 한도 상승분 확인

`grep`으로 새 단어가 걸린 줄을 찾았다.

| 패키지 | 상승 | 걸린 이름 |
| --- | --- | --- |
| `pkg/core/model` | 0 → 6 | `ParentBeaconRoot` 6회(`codec.go:124,426,474`, `model.go:41`) |
| `pkg/core/gethconv` | 0 → 4 | `ParentBeaconRoot` 4회(`:51`, `:229`) |
| `pkg/execution` | 0 → 1 | `ParentBeaconRoot`(`blob_supply.go:101`) |
| `cmd/indexer` | 3 → 4 | `"indexer-arc"`(`main.go:24`) |

11건 중 10건이 EIP-4788 표준 필드다.

---

## 5. 맥락 매핑 밖 간선

- `--unmapped`는 79개 패키지를 낸다.
- 매핑된 패키지에서 매핑 밖 모듈 내부 패키지로 가는 간선은 158개다.
- 커널에서 나가는 것은 `pkg/core/port -> internal/userop` 1개다. 게이트는 이 간선을 보지 않는다.

---

## 6. 머지 가능성

| 명령 | 결과 |
| --- | --- |
| `git merge-tree --write-tree origin/test/v2-safety-nets HEAD` | 트리 `6fecb9df`, 충돌 없음 |
| `git merge-tree --write-tree origin/main HEAD` | 트리 `4ea4b525`, 충돌 없음 |

- #303(`015325dc`)은 아직 `origin/main`에 없다.
- `origin/main`과 합친 트리(`4ea4b525`)를 `git archive`로 임시 디렉터리에 풀어 다시 돌렸다.
  - `make check-ast`: `675 import edges: 0 new violations, 0 baseline entries gone`.
  - `go test -count=1 ./pkg/chains/`: `ok`.
  - #304를 합쳐도 기준선과 한도가 그대로 맞는다.

---

## 7. 확인하지 못한 것

- GitHub Actions에서의 실제 실행과 단계 소요 시간.
- 캐시가 빈 러너에서의 시간. 앞 단계가 같은 모듈을 받으므로 추가 다운로드는 없다고 판단했지만 실측하지 않았다.
- 전체 `make test-ci-short`. 운영 코드 변경이 없어 돌리지 않았다.
