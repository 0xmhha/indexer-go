# V2-P2-g 진행 기록

결정 D8(후보 B)에 따라 `execwire/nativecfg`를 표준 라이브러리 전용 새 모듈 `x/stablenet/nativecfg`로 옮겼다.

## 변경 내용

- `execwire/nativecfg/stablenet.go`를 `x/stablenet/nativecfg/stablenet.go`로 `git mv`했다. 내용은 바꾸지 않았다.
- `x/stablenet/nativecfg/go.mod`를 만들었다. 의존성이 없다. `go list -deps`에서 표준 라이브러리 밖의 패키지는 자기 자신뿐이다.
- 루트 모듈과 `x/stablenet/executor` 모듈의 `go.mod`에 `require ... v0.0.0`과 `replace`(각각 `./x/stablenet/nativecfg`, `../nativecfg`)를 더했다.
- import 경로를 바꾼 파일은 `x/stablenet/preflight/product.go`, `product_test.go`, `x/stablenet/executor/nodebackend/runtime.go`, `capacity.go`다. `execwire`, `tools/astgraph`, `examples/*`에는 사용처가 없다.
- `execwire`는 이제 StableNet 이름이 붙은 패키지가 없다.

## 빌드와 CI 변경

- `Makefile`: `test-nativecfg-stablenet` 대상(build, vet, race test)을 더했다. `test-ci-short`와 `test-race`에 새 모듈 줄을 한 줄씩 더했다. 기존 줄은 건드리지 않았다.
- `.github/workflows/ci.yml`: 툴체인 일치 검사 목록에 새 `go.mod`를 넣고, lint 잡에 "StableNet native config module vet and lint" 단계를 더했다. full 잡의 StableNet 단계에서 `make test-nativecfg-stablenet`을 먼저 실행한다.
- 범위 판정(`scripts/ci_scope.py`)은 바꾸지 않았다. 문서가 아닌 경로는 모두 코드로 분류되므로 새 모듈 아래 파일이 바뀌면 위 단계가 돌고, 문서만 바뀐 PR은 지금처럼 Go 잡을 건너뛴다.
- `deployments/native/Dockerfile.draft`, `deployments/testnets/Dockerfile.draft`: `go mod download` 전에 `COPY x/stablenet/nativecfg/`를 더했다. 로컬 `replace` 대상이 먼저 있어야 한다.

## 문서

`CLAUDE.md` 구조 블록, `docs/CI.md`, `execwire/README.md`, `docs/NATIVE_EXECUTION_PREFLIGHT.md`가 새 경로를 가리키게 고쳤다.

## 확인하지 못했거나 남은 것

- 루트 `go mod tidy -diff`는 이 작업 이전부터 차이가 있다(`fastcache` 위치, `x/tools` 직접/간접 표기, `blst`, `go.sum`의 `allegro/bigcache`). 새 줄은 차이에 걸리지 않는다. 고치지 않았다.
- 루트 `Dockerfile`은 원래 `execwire`도 복사하지 않아 `go mod download`가 로컬 replace를 못 찾는다. 같은 문제가 새 모듈에도 적용되며 이 작업에서 손대지 않았다.
- 실행 결과 표는 최종 보고에 있다.
