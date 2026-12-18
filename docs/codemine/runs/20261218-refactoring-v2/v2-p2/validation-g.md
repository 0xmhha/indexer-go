# V2-P2-g 검증

대상은 `refactor/stablenet-nativecfg-module`을 main `875939b` 위로 리베이스한 `47779ad`다. 툴체인은 `GOTOOLCHAIN=go1.26.8`로 고정했다. 모듈 캐시만 썼고 네트워크에서 받은 것은 없다(`GOPROXY=off`로 실행한 명령은 표에 적었다). 로그는 `$TMPDIR/v2-p2-g-review-<이름>.log`에 있다.

## 1. 결과 요약

PR CI에서 실패할 항목이 하나 있다. `gofmt` 검사다(review-g.md G1). 이 작업이 바꾼 모듈의 빌드, vet, lint, 테스트는 모두 통과했다. `make test-ci-short`는 이 작업과 관계없는 `x/arc/ingress` 시간 초과로 실패했다.

## 2. 실행 결과

| 명령 | 결과 | 숫자 |
| --- | --- | --- |
| `go build ./...`, `go vet ./...` (루트, `execwire`, `x/stablenet/executor`, `x/stablenet/nativecfg`) | 통과 | 모듈 4개 모두 EXIT 0 |
| `go list -deps ./...` (새 모듈) | 통과 | 표준 라이브러리 밖 1개(자기 자신), 표준 74개 |
| `GOPROXY=off go mod tidy -diff` (위 4개 모듈) | 통과 | 차이 0건 |
| `GOPROXY=off go list -deps -test ./...`, `go mod tidy -diff` (`examples/chainprofile`, `examples/receipts`) | 통과 | 차이 0건, 새 모듈 import 0건 |
| `GOTOOLCHAIN=go1.26.8 make lint` | 통과 | 0 issues |
| `golangci-lint run ./...` (새 모듈, 실행기, `execwire`. CI의 모듈별 단계와 같다) | 통과 | 모듈마다 0 issues |
| `gofmt -l $(git ls-files '*.go')` (CI `gofmt` 단계, go1.26.8의 `gofmt`) | **실패** | 3개 파일. main의 같은 파일은 0개 |
| `make test-execwire` | 통과 | EXIT 0, 84초, 패키지 ok 8개 |
| `make test-nativecfg-stablenet` | 통과 | EXIT 0, 4초, 테스트 파일 없음 1개 |
| `make test-executor-stablenet` | 통과 | EXIT 0, 357초, ok 6개, 테스트 파일 없음 3개 |
| `make test-chain CHAIN=stablenet` | 통과 | EXIT 0, 70초, ok 11개, 테스트 파일 없음 7개. `x/stablenet/preflight` ok |
| `make test-ci-short` | **실패** | EXIT 2, 700초. 루트 줄에서 ok 107개, 테스트 파일 없음 42개, FAIL 1개(`x/arc/ingress`) |
| `go test -short -count=1 ./x/arc/ingress` (한 번 재실행) | **실패** | 180초. 하위 테스트 11개 중 2개 실패 |
| `python3 -B -m unittest discover -s verification -p 'test_ci_*.py'` | 통과 | 24건 OK |
| `python3 -B scripts/check_docs.py --base main --head HEAD` | 통과 | 선택 파일 11개, 상대 링크 165개, 오류 0건 |
| `deployments/native/test_diagnostics.py`의 `test_image_build_targets_and_local_module_inputs` | 통과 | 1건 OK |
| `scripts/ci_scope.py --base main --head HEAD` | 기대대로 | `code: true`, `docs_only: false`, `arc: false` |
| `betterleaks git . --log-opts="main..HEAD"` | 통과 | 약 4.70 KB 검사, 유출 0건 |

`make test-ci-short`는 루트 줄이 실패해 멈췄다. 그래서 그 뒤의 `execwire`, 실행기, 새 모듈 줄은 이 명령 안에서 실행되지 않았다. 세 모듈은 위의 `make test-execwire`, `make test-executor-stablenet`, `make test-nativecfg-stablenet`이 `-race`로 더 넓게 검사했고 모두 통과했다.

## 3. `x/arc/ingress` 실패의 해석

실패한 테스트는 `TestMaintenanceRecoversEachDurableBoundaryWithoutRestartingRaw`다.

- 첫 실행에서는 하위 테스트 6개(`raw_effects`, `cow_effects`, `cow_complete`, `db_effects`, `files_effects`, `complete`)가 실패했다.
- 재실행에서는 2개(`db_effects`, `files_effects`)가 실패했다.
- 오류는 모두 `context deadline exceeded`다. 일부는 `arc native verify: context deadline exceeded`다.
- 이 테스트의 코디네이터와 유지보수 옵션은 5초 시간 제한을 쓴다(`x/arc/ingress/maintenance_test.go:111`, `:116`).
- 실행할 때 호스트 load average는 약 11~12였다.

이 작업이 원인이 아니라고 판단한 근거는 둘이다.

- `go list -deps -test ./x/arc/ingress`에 `nativecfg`나 `x/stablenet` 패키지가 없다.
- `git diff --stat main...HEAD -- x/arc pkg internal cmd`가 비어 있다. 이 브랜치는 그 경로를 바꾸지 않았다.

다만 같은 테스트를 main에서 돌려 비교하지는 않았다. 지시대로 한 번만 재실행했다. 따라서 "부하 때문"이라는 해석은 실패 모양과 의존성에서 끌어낸 판단이고, main 비교로 확인한 사실은 아니다.

## 4. Dockerfile 모의 실행

docker는 실행하지 않았다. 빈 폴더에 파일을 두고 `GOPROXY=off go mod download`만 실행했다.

| 폴더에 둔 것 | 결과 |
| --- | --- |
| main의 `go.mod`, `go.sum` (루트 `Dockerfile`과 같은 상태) | 실패. `reading execwire/go.mod: no such file or directory` |
| 이 브랜치의 `go.mod`, `go.sum` | 같은 이유로 실패 |
| 위 + `execwire/` | 실패. `reading x/stablenet/nativecfg/go.mod: no such file or directory` |
| 위 + `execwire/` + `x/stablenet/nativecfg/` (초안 Dockerfile과 같은 상태) | `replace` 오류가 사라진다. 남은 오류는 `GOPROXY=off`의 다운로드 거부다 |

루트 `Dockerfile`은 main에서도 이 단계에서 실패한다. 초안 두 파일의 새 `COPY` 줄은 필요하고 위치가 맞다.

## 5. 검증하지 않은 범위

- `make test-examples`는 실행하지 않았다. 지시된 목록 밖이다. 대신 예제 두 모듈의 의존성 해석과 `go mod tidy -diff`를 확인했다.
- `make test-chain CHAIN=arc`, `make test-race`, CI의 full 경로(`full=true`)는 실행하지 않았다.
- `x/arc/ingress`의 실패를 main에서 재현하지 않았다.
- docker 이미지 빌드는 하지 않았다(HOLD).
- 실제 노드, 피어, 배포, 운영 GC는 이 작업과 관계없고 검증하지 않았다.
