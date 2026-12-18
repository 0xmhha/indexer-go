# V2-P2-g 검토

대상 브랜치는 `refactor/stablenet-nativecfg-module`이다. 결정 D8(후보 B)대로 `execwire/nativecfg`를 표준 라이브러리 전용 새 모듈 `x/stablenet/nativecfg`로 옮겼는지 확인했다. 구현 기록(`progress-g.md`)을 믿지 않고 코드와 실행 결과로 다시 확인했다. 코드는 고치지 않았다.

## 1. 기준과 리베이스

- 검토 전에 `git rebase main`을 실행했다. main은 `875939b`다. 충돌 없이 끝났다.
- 리베이스 뒤 커밋은 `a963e33`(이동), `4794d50`(CI), `47779ad`(문서) 셋이다.
- 검토 기준은 `git diff -M main...HEAD`다. 파일 17개가 바뀌었다.

## 2. 판정 요약

판정: **수정 필요**. CI의 `gofmt` 단계가 실패한다. 나머지 항목은 맞다.

| 번호 | 심각도 | 항목 | 판정 |
| --- | --- | --- | --- |
| G1 | 높음 | import 정렬이 깨져 CI `gofmt` 단계가 실패한다 | 수정 필요 |
| G2 | 낮음 | `docs/CI.md` 설명이 짧은 경로의 실제 단계와 다르다 | 수정 필요 |
| G3 | 낮음 | 초안 Dockerfile의 새 `COPY` 줄을 지키는 테스트가 없다 | 수정 권장 |
| G4 | 정보 | `progress-g.md`의 루트 `go mod tidy -diff` 기록이 리베이스 뒤 맞지 않는다 | 수정 권장 |
| G5 | 정보 | 루트 `Dockerfile`은 main에서도 `go mod download`가 실패한다 | 범위 밖 |
| G6 | 정보 | 설계서와 과거 로그에 옛 경로가 남아 있다 | 범위 밖 |

## 3. 발견한 문제

### G1. import 정렬 (높음, 수정 필요)

import 경로만 바꾸고 줄 위치를 그대로 두었다. `gofmt`는 한 import 묶음 안을 사전순으로 정렬한다. 그래서 세 파일이 `gofmt`를 통과하지 못한다.

- `x/stablenet/executor/nodebackend/runtime.go:10`: `x/stablenet/nativecfg`가 `x/stablenet/executor/exporter`(`:11`)보다 앞에 있다.
- `x/stablenet/preflight/product.go:8`: `x/stablenet/nativecfg`가 `internal/nativepreflight`(`:9`)보다 앞에 있다.
- `x/stablenet/preflight/product_test.go:13`: `x/stablenet/nativecfg`가 `internal/config`(`:14`)보다 앞에 있다.

CI는 `.github/workflows/ci.yml:65-69`에서 `gofmt -l $(git ls-files '*.go')`를 실행하고 결과가 있으면 실패한다. go1.26.8의 `gofmt -l`로 같은 명령을 돌렸더니 위 세 파일만 나왔다. main의 같은 세 파일은 깨끗하다. `golangci-lint`는 저장소에 설정 파일이 없어 포매터를 켜지 않으므로 `make lint`로는 잡히지 않는다.

고치는 방법은 세 파일에 `gofmt -w`를 실행하는 것이다. 동작은 바뀌지 않는다.

### G2. `docs/CI.md` 설명 (낮음, 수정 필요)

`docs/CI.md:22-25`는 코드 변경이면 "vet/lint 단계와 `make test-nativecfg-stablenet`"이 돈다고 적는다. 실제로는 다르다.

- 짧은 경로(PR 기본)는 lint 잡의 새 단계(`ci.yml:82-87`)와 `make test-ci-short`의 새 줄(`Makefile:90`)을 실행한다.
- `make test-nativecfg-stablenet`은 `full=true`일 때만 돈다(`ci.yml:161-169`, `if: needs.scope.outputs.full == 'true'`).

문장을 "짧은 검사는 vet/lint와 `test-ci-short`, full 검사는 `make test-nativecfg-stablenet`"으로 고쳐야 한다.

### G3. 초안 Dockerfile 회귀 테스트 (낮음, 수정 권장)

두 초안의 새 줄은 맞다(4절의 "Dockerfile 초안" 참고). 그러나 `deployments/native/test_diagnostics.py:212-215`는 `COPY execwire/`가 `RUN go mod download`보다 앞에 있는지만 검사한다. 같은 검사가 `COPY x/stablenet/nativecfg/`에는 없다. 누가 이 줄을 지워도 오프라인 CI는 통과한다. 같은 반복문에 새 경로를 더하는 것을 권한다.

### G4. 구현 기록의 tidy 문장 (정보)

`progress-g.md`의 "확인하지 못했거나 남은 것" 첫 항목은 루트 `go mod tidy -diff`에 이전부터 차이가 있다고 적는다. 리베이스 뒤에는 차이가 없다. main이 #278에서 루트 `go mod tidy`를 이미 반영했기 때문이다. 기록을 갱신하는 것을 권한다.

### G5. 루트 `Dockerfile` (범위 밖)

루트 `Dockerfile:11-14`는 `go.mod`와 `go.sum`만 복사하고 `go mod download`를 실행한다. 루트 `go.mod:112`의 `replace ... => ./execwire` 때문에 main에서도 이 단계가 실패한다. 이 작업은 같은 종류의 `replace`(`go.mod:114`)를 하나 더할 뿐이다.

docker는 실행하지 않았다. 대신 빈 폴더에 `go.mod`와 `go.sum`만 두고 `GOPROXY=off go mod download`를 실행했다. main과 이 브랜치 모두 `reading execwire/go.mod: ... no such file or directory`로 실패했다. 기존 결함이며 이 작업에서 고칠 대상이 아니다.

### G6. 옛 경로가 남은 곳 (범위 밖)

- `docs/analysis/refactoring-v2-design.md:378`, `:734`는 "`execwire/nativecfg/stablenet.go`를 `x/stablenet`로 이동"이라고 적는다. 상위 설계의 의도이고 D8이 방식을 정했다. 고치지 않아도 된다.
- `verification/native-preflight/gates.log:273`, `:606`은 과거 실행 로그다. 고치지 않는다.
- `docs/codemine/runs/.../v2-p2/plan.md`의 옛 경로는 계획 당시의 사실이다.

## 4. 맞게 된 것

### 순수 이동

- `git diff -M --summary main...HEAD`는 `rename {execwire => x/stablenet}/nativecfg/stablenet.go (100%)`를 보인다. 내용은 한 바이트도 바뀌지 않았다.
- main의 `execwire/nativecfg`에는 `stablenet.go` 한 파일만 있었다. 빠진 파일이 없다.
- 사용처 넷이 모두 새 경로를 쓴다: `x/stablenet/executor/nodebackend/runtime.go:10`, `capacity.go:5`, `x/stablenet/preflight/product.go:8`, `product_test.go:13`.
- `git grep "execwire/nativecfg"`의 결과는 G6의 문서와 로그, 그리고 이 작업의 계획·기록뿐이다. 코드, 스크립트, CI, Dockerfile, `tools/astgraph`에는 없다. `tools/astgraph/coupling.py:45`의 시드에도 없다.

### `execwire`의 체인 중립

- `execwire` 아래 패키지는 `checkpoint`, `configfile`, `cowstore`, `exporter`, `metadata`, `retention`, `spool`과 루트다. StableNet 이름의 패키지가 없다.
- `git grep -i stablenet -- execwire`의 결과는 README 설명, `cowstore/doc.go:3`의 주석, `retention/native_metadata_test.go`의 프로필 이름뿐이다. 모두 이 작업 전부터 있던 것이고 체인 전용 패키지가 아니다.
- `execwire/README.md:46`이 새 위치를 안내한다.

### 모듈 연결

- `x/stablenet/nativecfg/go.mod`는 `go 1.26.0`, `toolchain go1.26.8`이다. 루트, `execwire`, 실행기, `examples/*`와 같다.
- CI 툴체인 일치 검사 목록(`ci.yml:61`)에 새 `go.mod`가 들어갔다.
- 루트는 `go.mod:36`에 `require`, `:114`에 `replace => ./x/stablenet/nativecfg`를 둔다. 실행기는 `go.mod:9`에 `require`, `:95`에 `replace => ../nativecfg`를 둔다. 두 상대 경로 모두 실제 디렉터리를 가리킨다.
- 새 모듈의 `go list -deps`에서 표준 라이브러리 밖의 패키지는 자기 자신 하나다.
- `GOPROXY=off go mod tidy -diff`가 루트, `execwire`, 실행기, 새 모듈에서 모두 차이 없이 끝났다.
- 예제 모듈 둘(`examples/chainprofile`, `examples/receipts`)은 새 모듈을 import하지 않는다. `replace`를 더하지 않아도 `go list -deps -test ./...`와 `go mod tidy -diff`가 통과했다.

### CI 범위와 단계

- `scripts/ci_scope.py`는 문서가 아닌 경로를 모두 코드로 본다(`:16-32`). 함수 `classify`에 가상 목록을 넣어 확인했다.

| 입력 | `code` | `docs_only` |
| --- | --- | --- |
| `x/stablenet/nativecfg/stablenet.go` | true | false |
| `x/stablenet/nativecfg/go.mod` | true | false |
| `docs/CI.md`, `CLAUDE.md`, `execwire/README.md` | false | true |
| 이 브랜치의 실제 diff(`--base main --head HEAD`) | true | false |

- 짧은 경로는 lint 잡의 새 vet/lint 단계(`ci.yml:82-87`)와 test 잡의 `make test-ci-short`(`ci.yml:113-115`, `Makefile:90`)로 새 모듈을 검사한다.
- full 경로는 StableNet 단계(`ci.yml:161-169`)에서 `make test-nativecfg-stablenet`을 먼저 실행한다.
- 새 lint 단계는 `make lint`가 `golangci-lint`를 설치한 뒤에 온다. 순서가 맞다.
- CI 정책 테스트(`verification/test_ci_*.py`, 24건)와 `scripts/check_docs.py`가 통과했다.

### Dockerfile 초안

- `deployments/native/Dockerfile.draft:7`, `deployments/testnets/Dockerfile.draft:7`이 `go mod download`(`:8`) 전에 새 모듈을 복사한다.
- `deployments/native/Dockerfile.draft.dockerignore:11-12`의 `!x/`, `!x/**`가 새 경로를 빌드 컨텍스트에 남긴다.
- 실행으로도 확인했다. `go.mod`, `go.sum`, `execwire`만 둔 폴더에서는 `x/stablenet/nativecfg/go.mod`를 읽지 못해 실패한다. 새 모듈까지 두면 그 오류가 사라진다. 따라서 새 `COPY` 줄은 필요하고 위치도 맞다.

### Makefile

- 새 대상 `test-nativecfg-stablenet`(`Makefile:114-117`)은 `test-execwire`와 같은 모양이다. build, vet, race test를 차례로 실행한다.
- `test-ci-short`(`:90`)와 `test-race`(`:107`)에 한 줄씩 더했다. 기존 줄은 건드리지 않았다.
- `make test-chain CHAIN=stablenet`의 `./x/stablenet/...`는 중첩 모듈을 포함하지 않는다. 새 모듈은 위 대상들이 따로 검사한다.

## 5. 머지 판정

G1을 고치기 전에는 머지할 수 없다. PR의 lint 잡이 실패하기 때문이다. G1과 G2를 고치면 머지할 수 있다. G3과 G4는 같은 커밋에서 고치기를 권한다.

실행 결과는 [validation-g.md](validation-g.md)에 있다. `make test-ci-short`의 `x/arc/ingress` 실패는 이 작업이 바꾼 패키지에 의존하지 않는 시간 초과다. 판정에 넣지 않았다.
