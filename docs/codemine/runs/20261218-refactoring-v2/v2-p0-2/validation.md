# V2-P0-2 validation

검증서 7.1의 다섯 요소(대상, 명령, 결과 수, RED→GREEN, 검증하지 않은 범위)를 적는다.
결함 판정은 [review.md](review.md)에 있다. 이 문서는 실행 결과만 다룬다.

## 1. 대상

- 브랜치 `fix/verifier-compiler-hardening`, worktree `.claude/worktrees/agent-aea9d9bd3c5dbac15`.
- 커밋 `a3d91450ea49495dbc27ba38b3ec16e6d572c9ec`, tree `ce50c52881538df847365ced67b92f7381722199`. 기준 main `57dfb0e`.
- 로컬 Go는 `go1.26.12 darwin/arm64`다. lint만 `GOTOOLCHAIN=go1.26.8`로 돌렸다(golangci-lint 2.14.0, go1.26.8로 빌드).
- Go 캐시를 쓰려고 go/make 명령은 샌드박스 밖에서 실행했다. 설정은 바꾸지 않았다.
- 실행 날짜는 2026-12-18이다.

---

## 2. 실행 결과

| 명령 | 결과 | 수 | 소요 |
| --- | --- | --- | --- |
| `go build ./...` | 통과 | - | 12.1초 |
| `go vet ./...` | 통과 | - | 6.0초 |
| `GOTOOLCHAIN=go1.26.8 make lint` | 통과 | `0 issues.` | 2.4초 |
| `make test-ci-short` (루트 모듈) | 통과 | 패키지 ok 107, FAIL 0, 시험 없음 43 | 전체 5분 25초 중 대부분 |
| `make test-ci-short` (`execwire`) | 통과 | ok 7, FAIL 0, 시험 없음 1 | 위에 포함 |
| `make test-ci-short` (`x/stablenet/executor`) | 통과 | ok 6, FAIL 0, 시험 없음 3 | 위에 포함 |
| `go test -count=1 -v ./internal/verifier ./internal/compiler ./internal/api/etherscan` | 통과 | 최상위 시험 PASS 116(41, 36, 39), FAIL 0, SKIP 0 | 약 5초 |
| `make test-examples` | 통과 | `examples/chainprofile` ok 1, `examples/receipts` ok 1, 시험 없음 2 | 16.3초 |
| `GOMAXPROCS=1 go test -race -count=200 -run '^(TestVerifyJobsAreBounded\|TestVerifyWorkersAreBounded\|TestFinishedJobsExpire\|TestCloseCancelsRunningVerification)$' ./internal/api/etherscan` | 통과 | 4개 × 200회, 한 번 호출 | 12.4초 |
| `GOMAXPROCS=1 go test -race -count=200 -run '^TestDownloadVersionConcurrentCallsShareOneFetch$' ./internal/compiler` | 통과 | 1개 × 200회, 한 번 호출 | 7.2초 |
| `git diff main...HEAD -- go.mod go.sum` | 0줄 | - | - |

참고 사항이다.

- `make test-ci-short`는 `-v` 없이 돈다. 그래서 전체 suite의 개별 SKIP 수는 세지 않았다. 바뀐 세 패키지만 `-v`로 다시 돌려 SKIP 0을 확인했다.
- `pkg/app`은 230.2초, `pkg/chains`는 4.6초에 통과했다. 구현자가 처음 실행에서 실패했다고 적은 `TestChainIdentifierLimits`는 이번 실행에서 통과했다.
- 전체 suite가 도는 동안 내가 `internal/verifier`에 임시 시험 파일을 약 3초 두었다(review.md 3.1의 N2 확인용). 그 패키지 결과가 섞였을 수 있어서, 파일을 지운 뒤 위 `-v` 실행으로 `internal/verifier`를 다시 돌렸다. 41개 모두 통과했다.

---

## 3. RED → GREEN 증거

구현자의 RED 기록을 믿지 않고 세 항목을 직접 다시 증명했다. 수정만 되돌리고 시험은 HEAD 그대로 두었다. 확인 뒤 되돌린 파일을 복원하고 `git status`가 깨끗한지 봤다.

| 항목 | 되돌린 것 | RED 출력 | 복원 뒤 |
| --- | --- | --- | --- |
| 2.1 유사도 폴백 | `internal/verifier/verifier.go`, `constants.go`를 main으로 | `TestCompareBytecodeRejectsNearMatch`: 단언 10개 중 8개 `Should be false` (`CompareBytecode near match, variance=true` 등) | `ok internal/verifier` |
| 2.4 컴파일 마감 | `createCompilationContext`만 옛 동작(`opts.Timeout` 그대로 반환) | `TestCompileEnforcesMaxCompilationTime`: `"30.15s" is not less than "3s"`, `"30.17s" is not less than "3s"`, 두 케이스 FAIL, 짧은 호출자 마감 케이스 PASS | 같은 시험 통과 |
| 2.5 잡 상한 | `handler.go:285`의 상한 검사만 끔 | `TestVerifyJobsAreBounded`: `expected: 429 actual: 200`, `does not contain "too many pending verifications"`, `should have 3 item(s), but has 4` | `ok internal/api/etherscan` |

2.4에서 짧은 호출자 마감 케이스가 RED 상태에서도 통과한 것은 정상이다. 옛 코드도 호출자 마감은 지켰다. 구현자 기록과 같다.

---

## 4. 추가로 돌린 임시 시험

커밋된 시험이 닿지 않는 경로를 임시 파일로 확인했다. 실행 뒤 파일을 지웠고 커밋하지 않았다.

| 확인한 것 | 결과 |
| --- | --- |
| chunked 응답(`Content-Length` 없음)의 크기 초과가 스트리밍 상한에서 막히는지 | 통과. `ErrDownloadTooLarge`, `BinDir` 비어 있음 |
| `+commit.` 없는 짧은 버전이 `list.json`의 `version`으로 설치되는지 | 통과 |
| `http://` 기준 주소가 거부되는지 | 통과 |
| 마감 뒤 가짜 solc(`exec sleep 37.123`)가 남지 않는지(`pgrep -f`) | 통과. 남은 프로세스 없음 |
| 메타데이터 표식 뒤 임의 500바이트 꼬리 | `CompareBytecodeWithImmutables`가 `variance=false`, `true` 모두에서 `true`. review.md N2의 근거다 |
| `AllowMetadataVariance=false`에서 메타데이터만 다른 코드 | `CompareBytecode`는 `false`, `CompareBytecodeWithImmutables`는 `true`. review.md N1의 근거다 |

---

## 5. 검증서 항목 대응

| 검증서 항목 | 이 브랜치에서 확인한 것 | 상태 |
| --- | --- | --- |
| SEC-01 2% 변조 소스 거부 | `TestCompareBytecodeRejectsNearMatch` RED→GREEN | 통과 |
| SEC-02 덮어쓰기 거부 | 덮어쓰기 검사가 코드에 없다(review.md D0). 인증 부분은 P0-3 범위다 | **미충족** |
| SEC-03 해시 불일치 거부와 임시 파일 삭제 | `TestDownloadVersionRejectsChecksumMismatch`, 임시 파일 없음 단언 | 통과 |
| SEC-03 `--evm-version=";id"` 거부 | `TestCompileRejectsUnknownEVMVersion` | 통과 |
| SEC-03 30초 초과 컴파일 강제 취소 | `TestCompileEnforcesMaxCompilationTime` RED→GREEN | 통과 |
| SEC-03 동시 요청 상한 429 | `TestVerifyJobsAreBounded` RED→GREEN(상한 3으로 축소해 시험) | 통과. 단 끝난 잡 총량은 무제한(review.md D2) |
| 6.1 동시성 게이트 | 위 `-count=200` 두 번 | 통과 |

---

## 6. 검증하지 않은 범위

- 실제 solc 바이너리로 컴파일하지 않았다. solc 실행은 셸 스크립트 가짜로만 확인했다. 실제 solc가 허용 목록의 14개 이름을 모두 받는지도 돌려 보지 않았다.
- 실제 `binaries.soliditylang.org`에 접속하지 않았다. `list.json` 형식은 구현자가 쓴 가짜 서버 형식(`builds[].path/version/prerelease/sha256`)으로만 확인했다. 실제 호스트의 형식과 대조하지 않았다.
- 실제 노드의 `eth_getCode`로 배포 코드를 받는 검증 흐름을 끝까지 돌리지 않았다.
- PostgreSQL 시험(`make test-ci-postgres-short`, `make test-postgres`)은 돌리지 않았다. 이 작업은 저장소 계층을 바꾸지 않는다.
- `make test-race` 전체와 `-count=200`의 패키지 전체 반복은 돌리지 않았다(규칙상 새 케이스만).
- review.md D1(`wg.Add` 경쟁)과 D2(끝난 잡 총량)는 코드를 읽어 확인했고 실행으로 재현하지 않았다.
- Windows는 지원 대상이 아니라 다운로드와 마감 시험이 건너뛰는 분기를 돌리지 않았다.
