# V2-P1-g0 진행 기록: app.go 파일 분할

## 1. 결론

- `pkg/app/app.go`를 책임별 파일 일곱 개로 나눴다. 코드는 옮기기만 했다.
- 선언, 본문, 주석, 블록 안의 순서는 그대로다. 바뀐 줄은 package, import, 괄호 줄뿐이다.
- 브랜치는 `refactor/split-app-files`다. 기준은 origin/main b7d58204다.
- `App` 필드는 옮기지 않았다. 필드 이동은 g1부터 한다(결정 D2).

## 2. 새 파일

| 파일 | 줄 수 | 내용 |
| --- | --- | --- |
| `app.go` | 107 | 패키지 문서, 빈 import, `App` 구조체, `NewApp` |
| `app_bootstrap.go` | 621 | `newApp`, `init*` 단계, `initFetcher`, `streamNotifications`, `featureOverrides`, `validateConfig` |
| `app_multichain.go` | 219 | `initMultiChainManager`, `chainAppConfig`, `newChainIndexer`, `chainIndexer`, `chainNotifications` |
| `app_api.go` | 218 | `initAPIServer`, `initRPCProxy`, `initContractVerifier` |
| `app_run.go` | 109 | `Run`, `run`, `followHeads` |
| `app_shutdown.go` | 193 | `releaseStep`, `releaseSteps`, `runReleaseSteps`, `Shutdown`, `closeAfterFailedStart`, `closeEraSource` |
| `app_data.go` | 108 | `clearDataFolder`, `reindexData` |
| `app_archive.go` | 74 | `startRPCArchive`, `stopRPCArchive`, `backfillCommitHook` |

- 계획의 이름을 따랐다. `validateConfig`와 `featureOverrides`는 계획에 없어서 시작 단계 파일에 두었다.
- 합계는 1,649줄이다. 원본은 1,557줄이다. 늘어난 92줄은 파일마다 붙은 package와 import 줄이다.

## 3. 이동만 했다는 증명

- 원본 `app.go`와 새 파일 여덟 개의 비어 있지 않은 줄을 각각 정렬해 `diff`했다.
- 원본에만 있는 줄(`<`)은 0건이다.
- 새 쪽에만 있는 줄(`>`)은 모두 `package app`, `import (`, `)`, import 경로 줄이다. 그 밖의 줄은 0건이다.
- `gofmt -l pkg/app`은 비어 있다.

```
git diff -M --stat
 pkg/app/app.go            | 1450 ----
 pkg/app/app_api.go        |  218 +++
 pkg/app/app_archive.go    |   74 +++
 pkg/app/app_bootstrap.go  |  621 +++
 pkg/app/app_data.go       |  108 +++
 pkg/app/app_multichain.go |  219 +++
 pkg/app/app_run.go        |  109 +++
 pkg/app/app_shutdown.go   |  193 +++
 8 files changed, 1542 insertions(+), 1450 deletions(-)
```

- git이 이동을 이름 변경으로 잡지 못한다. 한 파일이 여럿으로 갈라졌기 때문이다. 위의 정렬 `diff`가 증명이다.

## 4. 고친 참조

- 없다. `app.go:<줄>` 형태로 이동한 코드를 가리키는 테스트, 스크립트, 테스트데이터는 없었다.
- `docs/analysis/refactoring-v2-design.md`와 `subscriptions-design.md`의 `pkg/app/app.go:965-971` 같은 표기는 분할 전 설계 시점의 기록이라 그대로 둔다.
- `pkg/chains/testdata/chain-identifiers.txt`는 패키지 단위 집계라 바뀌지 않았다.

## 5. 검증

| 항목 | 결과 |
| --- | --- |
| `go build ./...`, `go vet ./...` | 통과 |
| `GOTOOLCHAIN=go1.26.8 make lint` | 0 issues |
| `go test -count=1 ./pkg/app/` | ok, 348.8초 |
| `make check-ast` | 새 위반 0건, 사라진 기준선 0건 |
| `TestChainIdentifierLimits` | 통과, 한도 변경 없음 |
| `python3 scripts/check_docs.py` | 오류 0건 |

- 운영 `.go` 변경은 `pkg/app`의 파일 분할뿐이다.
