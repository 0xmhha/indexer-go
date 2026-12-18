# V2-P0-2: Verifier와 Compiler 보안

기준 main `1d6f8eed13d281355dd34e40d5e2e8302b3f622b`. 작업 보드는
[README](../README.md)다. 근거는 설계서 2.3의 1번과 2번, 5.8 TB-3과 검증서 5.1의
SEC-01, SEC-02(권한 부분 제외), SEC-03이다.

## 1. 목적과 범위

컨트랙트 검증 경로에서 가짜 검증을 허용하는 결함과, 검증 없이 받은 바이너리를 실행하는 결함을 닫는다.
수정은 다섯 가지다.

1. 바이트코드 93% 유사도 폴백을 없앤다.
2. `solc` 다운로드를 SHA-256으로 검증하고 원자적으로 저장하며 크기를 제한한다.
3. `EVMVersion`을 허용 목록으로 제한한다.
4. `MaxCompilationTime`이 실제로 적용되게 한다.
5. etherscan 검증 작업(`h.jobs`)과 고루틴 수를 제한한다.

범위 밖이다.

- 인증과 권한(`admin_verify` 스코프)은 [P0-3](../v2-p0-3/plan.md)이 맡는다. SEC-02의
  "미인증 호출 거부"는 P0-3의 시험으로 증명한다. 이 작업은 검증기 내부와 작업 큐만 고친다.
- 메타데이터 제거를 CBOR 길이 필드 기준으로 바꾸는 일은 하지 않는다. 현재 `LastIndex` 방식은
  그대로 둔다. 남는 위험으로 8장에 적는다.
- Standard JSON 입력 안의 `settings.evmVersion` 검사는 하지 않는다(3.3의 결정 참고).
- `solc` 외 컴파일러, 컴파일 결과 캐시는 건드리지 않는다.

## 2. 항목별 확인과 수정

### 2.1 93% 유사도 폴백 제거 (SEC-01)

- 확인한 결함:
  - `internal/verifier/verifier.go:243-246`. 불변 변수 참조가 없으면 `compareBytecodeWithoutMetadata`로 넘어간다.
  - `internal/verifier/verifier.go:258-261`. 마스킹 후에도 다르면 `calculateSimilarity`가 `MinBytecodeSimilarityThreshold`(0.93, `constants.go:7`)를 넘는지로 판정한다.
  - `internal/verifier/verifier.go:305-320`(`compareBytecodeWithoutMetadata`)도 같은 방식이다. `CompareBytecode`(`verifier.go:207-222`)도 `AllowMetadataVariance`일 때 이 함수를 부른다.
  - 결과: 배포 바이트코드와 7% 미만으로 다른 코드가 "검증됨"이 된다. 권한 분기(`onlyOwner`)나 수신 주소 상수 몇 바이트가 달라도 통과할 수 있다.
- 수정 방향(최소 변경):
  - 판정은 정확 일치만 허용한다. 순서는 (a) 전체 일치, (b) `AllowMetadataVariance`일 때 메타데이터를 뗀 부분의 일치, (c) 불변 변수 위치를 마스킹한 뒤의 일치다. 하나도 아니면 `false`를 반환한다.
  - `calculateSimilarity`와 `MinBytecodeSimilarityThreshold`를 삭제한다. 쓰는 곳이 시험뿐이면 시험도 정리한다.
  - 불변 변수 참조가 없을 때는 (b)까지만 본다.
  - 마스킹은 컴파일러가 보고한 위치만 가린다. 가린 길이가 바이트코드보다 길어도 범위를 넘지 않게 현재 코드의 경계 검사를 유지한다.
- RED 시험: `internal/verifier/verifier_test.go`에 `TestCompareBytecodeRejectsNearMatch`(신규).
  - 같은 길이의 두 16진 문자열에서 2%를 바꾼 입력으로 `CompareBytecode`, `CompareBytecodeWithImmutables`(참조 있음과 없음 두 경우)를 호출한다. `false`여야 한다.
  - 현재 코드는 `true`를 반환하므로 실패한다.
  - 같은 케이스를 길이가 다른 입력으로 한 번 더 한다.
- 기존 시험 정리: `verifier_test.go:366-420`, `:610-640` 근처의 "97% similar (above threshold)", "7% different - boundary" 같은 유사도 기대 시험은 제거하거나 `false` 기대로 바꾼다. 요구사항이 바뀐 것이므로 허용된다. 바꾼 시험 이름을 `progress.md`에 적는다.
- GREEN 기준: 위 시험이 통과한다. 정확 일치(전체, 메타데이터만 다름, 불변 변수만 다름)는 계속 `true`다. 이 세 경우를 확인하는 기존 시험이 통과한다.

### 2.2 `solc` 다운로드 검증 (SEC-03 앞부분)

- 확인한 결함: `internal/compiler/solc.go:465-524`(`DownloadVersion`).
  - 응답 본문을 해시 검증 없이 `solcPath`에 직접 쓰고(`os.OpenFile(... O_TRUNC, 0755)`), 그 파일을 나중에 실행한다.
  - 크기 제한이 없다. `io.Copy`가 응답 전체를 받는다.
  - 쓰는 도중 실패하면 잘린 실행 파일이 `0755`로 남는다. 같은 버전을 동시에 받으면 서로 덮어쓴다.
  - `solc.go:297`에서 `Compile`이 `AutoDownload`일 때 이 함수를 부른다. 즉 요청에서 온 버전 문자열이 외부 다운로드와 실행으로 이어진다. 버전 문자열은 `versionRegex`(`solc.go:19`)로 검사하므로 경로 주입은 막혀 있다.
- 수정 방향:
  1. 다운로드 기준 주소를 설정 필드로 뺀다(`Config`에 비공개 필드 또는 옵션 함수). 기본값은 현재 `https://binaries.soliditylang.org`다. 시험에서 `httptest` 서버로 바꾸기 위해서다. 새 외부 패키지는 쓰지 않는다.
  2. 같은 플랫폼 디렉터리의 `list.json`을 받아 해당 버전의 `sha256`을 얻는다. `list.json`은 크기를 제한하고(예: 8 MiB) HTTPS에서만 받는다. 버전이 목록에 없으면 거부한다.
  3. 바이너리는 `BinDir` 안의 임시 파일(`solc-<version>.tmp-*`, 권한 `0700`)로 받는다. `io.LimitReader`로 크기 상한(예: 128 MiB)을 건다. 상한을 넘으면 즉시 중단하고 임시 파일을 지운다.
  4. 받는 동안 SHA-256을 계산한다. `list.json`의 값과 다르면 임시 파일을 지우고 `ErrChecksumMismatch`(신규 sentinel)를 반환한다.
  5. 파일을 닫고 `Sync`한 뒤 `os.Rename`으로 `solcPath`에 옮긴다. 실행 권한은 rename 전에 `0755`로 맞춘다. 실패하면 임시 파일을 지운다.
  6. 같은 버전의 동시 다운로드는 `singleflight` 대신 버전별 뮤텍스 맵 또는 `golang.org/x/sync/singleflight`가 이미 의존성에 있으면 그것을 쓴다. 없으면 `sync.Mutex` 하나로 직렬화한다(새 패키지 금지).
- 한계(문서에 적는다): `list.json`과 바이너리가 같은 출처다. TLS가 출처를 보장하지만, 출처 자체가 침해되면 이 검증은 막지 못한다. 운영자가 해시를 직접 고정하는 옵션은 이 작업에 넣지 않는다. 필요하면 별도 설정 변경으로 다룬다.
- RED 시험: `internal/compiler/solc_download_test.go`(신규).
  - `TestDownloadVersionRejectsChecksumMismatch`: 목 서버가 `list.json`에 해시 A를 알리고 본문은 다른 내용을 준다. 현재 코드는 파일을 저장하고 `nil`을 반환하므로 실패한다. 통과 조건은 오류 반환, 최종 경로에 파일 없음, `BinDir`에 임시 파일 없음이다.
  - `TestDownloadVersionRejectsOversizeBody`: 상한 + 1바이트 본문. 오류와 임시 파일 삭제를 확인한다. 상한은 시험에서 작게 주입한다.
  - `TestDownloadVersionAtomicInstall`: 정상 본문. 최종 파일의 해시와 권한 `0755`를 확인한다. 도중에 요청 컨텍스트를 취소한 경우 최종 파일이 생기지 않는다.
  - `TestDownloadVersionRejectsUnknownVersion`: `list.json`에 없는 버전.
- GREEN 기준: 위 시험이 통과한다. `go vet`과 `make lint`(gosec G304, G302 포함)가 통과한다.
  실제 외부 네트워크에는 접속하지 않는다(시험은 `httptest`만 쓴다).

### 2.3 `EVMVersion` 허용 목록 (SEC-03 중간)

- 확인한 결함: `internal/compiler/solc.go:335-337`. `opts.EVMVersion`이 비어 있지 않으면 검사 없이 `--evm-version <값>` 인자로 `solc`에 전달한다. `exec.CommandContext`에 인자 배열로 주므로 셸 주입은 아니다. 그러나 임의 문자열(예: `";id"` 또는 `--allow-paths`처럼 옵션처럼 보이는 값)이 `solc`의 옵션 해석에 들어간다. 이 부분은 읽어서 확인했고 실제 solc 동작은 돌려 보지 않았다.
- 수정 방향: `internal/compiler`에 허용 목록(`homestead`부터 현재 solc가 아는 값, 예: `byzantium`, `constantinople`, `petersburg`, `istanbul`, `berlin`, `london`, `paris`, `shanghai`, `cancun`, `prague`, `osaka`)을 상수로 둔다. 목록 밖이면 `ErrInvalidEVMVersion`(신규)을 반환한다. 검사는 `Compile` 진입 시 한 번 한다. 빈 값은 통과한다.
  - 허용 목록을 solc 버전별로 나누지는 않는다. 버전이 지원하지 않는 값은 solc가 스스로 거부한다.
  - Standard JSON 입력의 `settings.evmVersion`은 solc가 JSON으로 받는 필드이고 인자 해석에 들어가지 않으므로 이번에는 검사하지 않는다.
- RED 시험: `internal/compiler/compiler_test.go`에 `TestCompileRejectsUnknownEVMVersion`(신규, 표 기반). `";id"`, `"--allow-paths"`, `"london;"`, 공백, 대문자 `"London"`은 거부, `"london"`, `"paris"`, 빈 값은 허용. 현재 코드는 모두 인자로 넘기므로 실패한다. 검사는 solc 실행 전에 일어나므로 시험에 solc 바이너리가 필요 없다.
- GREEN 기준: 위 시험이 통과한다. 기존 컴파일 시험이 그대로 통과한다.

### 2.4 `MaxCompilationTime` 복구 (SEC-03 중간)

- 확인한 결함:
  - `internal/verifier/verifier.go:164`가 `Timeout: ctx`를 넘긴다.
  - `internal/compiler/solc.go:345-351`(`createCompilationContext`)는 `opts.Timeout != nil`이면 그 컨텍스트를 그대로 쓰고 `MaxCompilationTime`을 적용하지 않는다.
  - etherscan 경로는 `context.Background()`를 쓴다(`internal/api/etherscan/handler.go:194`). 그래서 마감 시간이 없는 컨텍스트가 `Timeout`으로 들어가 컴파일이 무기한 돈다.
- 수정 방향:
  - `createCompilationContext`가 `opts.Timeout`을 부모로 쓰되 항상 `MaxCompilationTime` 마감을 겹쳐 건다. 즉 `context.WithTimeout(parent, MaxCompilationTime)`을 만들고, 호출자가 더 짧은 마감을 줬으면 그쪽이 먼저 걸린다. `cancel`은 항상 반환해 호출자가 부른다.
  - `opts.Timeout`이 nil이면 인자로 받은 `ctx`를 부모로 쓴다(현재와 같다).
  - `CompilationOptions.Timeout`의 필드 이름과 타입은 바꾸지 않는다(포트 호환).
  - `executeSolcCommand`(`solc.go:355-364`)와 표준 JSON 경로(`compileWithStandardJson`)가 같은 컨텍스트를 쓰는지 확인한다. 둘 다 이 함수를 거쳐야 한다.
- RED 시험: `internal/compiler/solc_timeout_test.go`(신규). `MaxCompilationTime`을 1초로 두고, 가짜 `solc`(셸 스크립트가 아니라 시험용 작은 Go 실행 파일 또는 `sleep`을 호출하는 스크립트를 임시 디렉터리에 둔다)를 오래 실행되게 한다. `opts.Timeout`에 `context.Background()`를 넘긴다.
  - 현재 코드는 마감 없이 기다리므로 시험이 시간 초과로 실패한다.
  - 통과 조건은 `ErrTimeout` 반환, 소요 시간 < 3초, 자식 프로세스가 남지 않음이다.
  - 가짜 실행 파일을 쓰는 시험은 `t.Skip` 없이 돌아야 한다. `windows`는 이 저장소의 지원 대상이 아니므로 `runtime.GOOS` 분기로 건너뛰는 것은 허용한다. 건너뛴 사유를 `progress.md`에 적는다.
- GREEN 기준: 시험이 통과한다. 호출자가 더 짧은 마감을 준 경우도 그 시간에 끝난다(두 번째 케이스).

### 2.5 etherscan `h.jobs` 누수와 무제한 고루틴 (SEC-03 뒷부분)

- 확인한 결함: `internal/api/etherscan/handler.go:174-179`와 `:194`.
  - 요청마다 `h.jobs[guid]`에 작업을 넣고(`:175`) 삭제하는 코드가 없다. 맵이 요청 수만큼 계속 커진다.
  - 요청마다 `go h.processVerification(...)`(`:179`)을 띄운다. 동시 실행 상한이 없다. 컴파일은 CPU와 프로세스를 쓰므로 500개 요청이 500개 `solc` 프로세스가 된다.
  - `processVerification`이 `context.Background()`(`:194`)를 쓰므로 서버 종료로 취소되지 않는다.
- 수정 방향:
  - `Handler`에 작업 상한(`maxJobs`, 기본 256)과 동시 컴파일 상한(`maxWorkers`, 기본 `runtime.GOMAXPROCS(0)`을 넘지 않는 작은 값, 예: 2)을 둔다. 세마포어는 버퍼 채널로 구현한다.
  - 완료된 작업(`Pass`/`Fail`)에 TTL(기본 1시간)을 둔다. 만료 정리는 요청 처리 중에 하거나(맵 순회 비용을 상한으로 제한), 소유 고루틴 하나를 두고 `Close()`에서 `WaitGroup`으로 정리한다. 새 고루틴을 도입하면 종료 경로를 함께 구현한다.
  - 진행 중 작업이 `maxJobs`를 채우면 새 요청에 HTTP 429와 etherscan 형식 오류(`status "0"`, 메시지에 "too many pending verifications")를 반환한다. 대기열에 쌓지 않는다.
  - 고루틴은 `Handler`가 소유한 컨텍스트(`Close()`에서 취소)로 실행한다. `Handler`에 `Close()`를 추가하고, 호출처(`pkg/api/server.go`의 `stopBackground`)에서 부르게 한다. `server.go` 수정은 한 줄 호출 추가뿐이며 P0-3, P0-6의 `server.go` 수정과 겹칠 수 있다(6장).
  - 상한값은 상수로 두고 설정 노출은 하지 않는다.
- RED 시험: `internal/api/etherscan/handler_jobs_test.go`(신규).
  - `TestVerifyJobsAreBounded`: 가짜 `verifier.Verifier`가 풀릴 때까지 막히게 한다. `maxJobs + 1`번째 요청이 429와 오류 응답을 받아야 한다. 현재 코드는 모두 수락하므로 실패한다.
  - `TestVerifyWorkersAreBounded`: 동시에 실행 중인 `Verify` 호출 수가 `maxWorkers`를 넘지 않는다(원자 카운터로 최댓값을 기록).
  - `TestFinishedJobsExpire`: 주입한 시계로 TTL을 넘기면 `checkverifystatus`가 "not found"를 준다. 시간은 주입한다(`time.Now` 직접 사용 금지).
  - `TestCloseCancelsRunningVerification`: `Close()` 후 진행 중 작업의 컨텍스트가 취소되고 고루틴이 끝난다(`goleak` 대신 `WaitGroup` 신호로 확인).
- 동시성 게이트: 위 네 시험을 `-run`으로 지정해 한 번에 돌린다(3장).
- GREEN 기준: 네 시험이 통과한다. 정상 요청의 응답 형식(GUID 즉시 반환, `checkverifystatus`)은 기존 시험 그대로 통과한다.

## 3. 동시성 게이트

새 동시성 코드는 2.5뿐이다. push 전에 한 번 돌린다.

```bash
GOMAXPROCS=1 go test -race -count=200 \
  -run '^(TestVerifyJobsAreBounded|TestVerifyWorkersAreBounded|TestFinishedJobsExpire|TestCloseCancelsRunningVerification)$' \
  ./internal/api/etherscan
```

2.2의 동시 다운로드 직렬화를 넣으면 `TestDownloadVersionConcurrentCallsShareOneFetch`(신규, 같은 버전 10개 호출이 목 서버를 한 번만 호출)를 같은 방식으로 `./internal/compiler`에서 돌린다.
패키지 전체를 200회 돌리지 않는다.

## 4. Not confirmed

없다. 이 작업의 모든 항목이 현재 HEAD에서 확인됐다. 단서는 둘이다.

- 2.3의 `--evm-version` 값은 인자 배열로 전달되므로 셸 인젝션이 아니다. 검증서의 "인젝션" 표현은 옵션 해석 위험으로 읽는다.
- `solc` 실제 실행과 `go test`는 이 샌드박스에서 돌리지 못했다(모듈 캐시 없음). 시험 결과는 구현 단계에서 처음 확인된다.

## 5. 관련 불변 계약과 건드리면 안 되는 것

- INV-1: PostgreSQL 풀, 파트, writer 수를 바꾸지 않는다. 이 작업은 저장소를 건드리지 않는다.
- INV-2: 이 작업의 외부 호출은 `solc` 다운로드뿐이고 노드 RPC가 아니다. `EthClient.CodeAt`(`verifier.go:184`) 호출 경로는 그대로 둔다.
- INV-8: 새 외부 패키지를 추가하지 않는다. 실제 네트워크 접속을 시험에 넣지 않는다.
- `Verifier`, `Compiler` 인터페이스(`verifier.go:63-76`, `compiler.go:67-85`)의 메서드 시그니처를 바꾸지 않는다. 필드와 sentinel 추가만 허용한다.
- `CompilationOptions.Timeout`의 타입(`context.Context`)을 바꾸지 않는다.

## 6. 다른 P0 작업과의 겹침

| 파일 | 겹치는 작업 | 조정 |
| --- | --- | --- |
| `internal/api/etherscan/handler.go` | P0-3이 `verifysourcecode` 진입에 `admin_verify` 확인을 추가한다. | 같은 함수(`handleVerifySourceCode`)다. P0-3은 함수 맨 위 몇 줄, 이 작업은 잡 등록부(`:170-180`)와 `processVerification`을 고친다. 한 구현자가 순서대로 하거나, 이 작업을 먼저 머지한다. |
| `pkg/api/server.go` | P0-3(인증 연결), P0-6(구독 서버 정리). | 이 작업은 `stopBackground`에 한 줄을 더한다. 다른 작업의 같은 함수 수정과 충돌할 수 있어 마지막에 리베이스한다. |
| `internal/verifier/*`, `internal/compiler/*` | 없음 | 이 작업이 단독 소유한다. |
| goleak(P0-1) | `internal/api/etherscan`의 goleak은 이 작업의 `Close()`와 종료 경로가 머지된 뒤에 통과한다. | P0-1 체크리스트에 순서를 적었다. |

## 7. 검증 명령

```bash
go build ./... && go vet ./...
go test -count=1 ./internal/verifier ./internal/compiler ./internal/api/etherscan
GOTOOLCHAIN=go1.26.8 make lint
make test-ci-short
```

- PostgreSQL은 필요 없다. 이 작업은 저장소 계층을 바꾸지 않는다.
- 증거로 남길 것: RED 단계의 실패 출력(시험 이름과 실패 이유), GREEN 단계의 같은 명령 통과, 3장의 `-count=200` 결과.

## 8. 남는 위험

- `stripMetadata`(`verifier.go:323-341`)는 마지막으로 나온 CBOR 시작 패턴에서 자른다. 바이트 상수에 같은 패턴이 우연히 들어 있어도 마지막 출현이 실제 메타데이터라는 가정에 의존한다. 길이 필드 기준 절단은 다음 개선으로 남긴다.
- 정확 일치로 바뀌면 이전에 통과하던 일부 정상 컨트랙트가 거부될 수 있다(메타데이터 형식이 낯선 컴파일러 등). 이는 의도한 동작 변경이며 운영 문서에 한 줄 알린다.
