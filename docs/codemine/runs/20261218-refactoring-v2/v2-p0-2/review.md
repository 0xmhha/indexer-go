# V2-P0-2 review

검토 대상은 브랜치 `fix/verifier-compiler-hardening`이다. 기준 main은 `57dfb0e`, 검토한 HEAD는 `a3d9145`다.
구현 보고(`progress.md`)는 믿지 않고 `git diff main...HEAD` 전체와 해당 코드를 직접 읽었다.
줄 번호는 HEAD `a3d9145` 기준이다.

## 1. 결론

| 항목 | 판정 |
| --- | --- |
| 2.1 93% 유사도 폴백 제거 | OK. 문서 한 줄은 수정 필요(3.1의 N1) |
| 2.2 solc 다운로드 검증 | OK. 시험 보강 권장 |
| 2.3 EVMVersion 허용 목록 | OK |
| 2.4 MaxCompilationTime 강제 | OK. 시험 보강 권장 |
| 2.5 etherscan 잡·워커 상한 | 수정 필요(D1 `wg.Add` 경쟁, D2 끝난 잡 무제한) |
| 서버 종료 연결(`stopBackground`) | OK |
| `chain-identifiers.txt` 한 줄 추가 | 동작은 맞다. 시험 규칙으로 고치기를 권장(5장) |
| 검증된 컨트랙트 덮어쓰기 방지 | **이 브랜치에 없다.** 계획에도 없다. 수정 필요(D0) |

가장 큰 문제는 덮어쓰기 방지가 빠졌다는 점이다.
사용자 결정(README "사용자 결정 기록", V2-P0-3)은 소스 검증을 키 없이 공개로 두고, 남용은 "P0-2의 덮어쓰기 방지"로 막는다고 적었다.
그러나 P0-2 계획(plan.md 1장)은 SEC-02 전체를 P0-3 인증으로 넘겼고, 이 브랜치에도 덮어쓰기 검사가 없다.
결정이 기대는 방어가 코드에 없다.

---

## 2. D0: 검증된 컨트랙트 덮어쓰기 (계획 누락)

### 확인한 사실

- `internal/api/etherscan/handler.go:371`의 `processVerification`은 검증이 성공하면 `SetContractVerification`을 조건 없이 호출한다. 이미 검증된 주소인지 보지 않는다.
- `handleVerifySourceCode`(`handler.go:167-251`)도 요청을 받을 때 `IsContractVerified`를 보지 않는다.
- GraphQL `storeVerificationResult`(`pkg/api/graphql/resolvers_contract_verification.go:222-250`)도 같다. 다만 `Schema.SetVerifier`(`pkg/api/graphql/schema.go:144`)를 부르는 곳이 없어서 지금은 이 경로에 닿지 않는다. P6가 검증기를 연결하면 열린다.
- 덮어쓰려면 바이트코드가 정확히 맞아야 한다. 그래도 바꿀 수 있는 값이 남는다.
  - 소스의 주석, NatSpec, 식별자 이름처럼 메타데이터에만 반영되는 부분. 검증 경로는 메타데이터를 항상 떼고 비교한다(3.1의 N1).
  - `ConstructorArguments`, `LicenseType`, 저장 이름. 이 값들은 체인과 대조하지 않는다(`handler.go:357-369`).
  - 메타데이터 표식 뒤의 임의 꼬리(3.1의 N2).

### 판정

수정 필요. 공개 검증 결정이 유지되는 한 이 방어가 먼저 들어가야 한다.

### 정확한 수정

1. `handleVerifySourceCode`에서 `admitJob` 전에 `h.storage.IsContractVerified(r.Context(), address)`를 확인한다. 참이면 잡을 만들지 않고 `status "0"`, `result "Contract source code already verified"`(Etherscan 문구)로 답한다. 컴파일 비용도 들지 않는다.
2. `admitJob`이 같은 주소의 대기 잡이 이미 있으면 거부한다(`jobsMu` 아래의 주소 집합). 첫 검증 두 개가 동시에 들어와 둘 다 저장하는 경쟁을 막는다.
3. `processVerification`이 `SetContractVerification` 직전에 `IsContractVerified`를 한 번 더 본다. 포트에 조건부 저장이 없으므로 프로세스가 둘인 경우(`node.role: api`와 `all`)의 경쟁은 남는다. 완전히 막으려면 포트에 set-if-absent 메서드가 필요하다. 이것은 별도 판단이다.
4. GraphQL `storeVerificationResult`에도 같은 검사를 넣는다. P6가 검증기를 연결하기 전에 들어가야 한다.
5. RED 시험: `TestVerifySourceCodeRefusesVerifiedContract`. `mockStorage`에 검증 기록이 있는 주소로 요청한다. 응답이 "already verified"이고, 가짜 검증기의 `Verify`가 호출되지 않고, 저장된 기록이 바뀌지 않아야 한다. 현재 코드는 잡을 만들고 기록을 덮어쓰므로 실패한다.

재검증이 정말 필요한 경우(운영자 정정)는 스코프가 있는 삭제 API를 거치게 한다. 이 경로 설계는 P0-3 범위다.

---

## 3. 항목별 검토

### 3.1 93% 유사도 폴백 제거 (SEC-01)

- `calculateSimilarity`, `MinBytecodeSimilarityThreshold`(`constants.go` 삭제), 패키지 수준 `max`가 지워졌다. `verifier.go:258-260`과 `:310-314`는 정확 일치가 아니면 `false`를 돌려준다.
- 판정 순서는 전체 일치(`:235`), 메타데이터를 뗀 일치(`:244-246`), 불변 변수 마스킹 뒤 일치(`:250-256`)다. 마스킹 경계 검사(`:281-287`)는 그대로 남았다.
- RED가 진짜인지 확인했다. `verifier.go`와 `constants.go`를 main으로 되돌리고 `TestCompareBytecodeRejectsNearMatch`를 돌렸다. 단언 10개 가운데 8개가 `Should be false`로 실패했다. `AllowMetadataVariance=false`일 때의 `CompareBytecode` 두 단언은 main에서도 통과한다. 그 경로에는 원래 폴백이 없었기 때문이다. 복원 뒤 같은 시험이 통과했다.
- 기존 시험 정리는 계획대로다. 유사도 기대 시험은 삭제되거나 `false` 기대로 바뀌었다.

판정: OK. 다만 아래 둘을 적는다.

- **N1 (수정 필요, 문서 한 줄)**: `CompareBytecodeWithImmutables`는 `AllowMetadataVariance`를 보지 않고 항상 메타데이터를 뗀다(`verifier.go:240-246`). `Verify`는 이 함수만 쓴다(`:178`). 그래서 `allow_metadata_variance: false`(기본)여도 검증 경로는 메타데이터 차이를 허용한다. 임시 시험으로 확인했다. 플래그가 `false`일 때 `CompareBytecode`는 `false`, `CompareBytecodeWithImmutables`는 `true`를 돌려줬다. 이 동작은 main부터 있었다. 계획 2.1의 "(b) `AllowMetadataVariance`일 때"와 다르다. 이번 변경의 `docs/CONFIG.md:396`은 "`true`여도 메타데이터 해시와 불변 변수 위치만 다를 수 있다"고 써서 `false`가 더 엄격한 것처럼 읽힌다. 정확한 수정은 그 문장을 "검증 경로는 이 설정과 관계없이 메타데이터 해시를 떼고 비교한다"로 바꾸는 것이다. 플래그로 막는 동작 변경은 기본값 사용자에게 영향이 커서 이 작업에서 하지 않는 편이 맞다.
- **N2 (범위 밖, 계획 8장의 남는 위험)**: `stripMetadata`(`verifier.go:318-335`)는 마지막 표식 위치에서 자른다. 표식 뒤 길이는 보지 않는다. 임시 시험으로 확인했다. 컴파일 결과 뒤에 같은 표식과 임의 500바이트를 붙인 배포 코드가 `CompareBytecodeWithImmutables`에서 `true`가 됐다. 소스가 `codecopy`로 자기 꼬리를 읽어 쓰면 검증된 소스에 드러나지 않는 값을 숨길 수 있다. 공개 검증 결정 뒤에는 이 위험의 무게가 커졌다. CBOR 길이(마지막 2바이트) 기준 절단과 두 코드의 길이 일치 요구를 다음 작업으로 올리기를 권한다.
- 사소한 것: `verifier_test.go:433`에 대상이 사라진 주석 `// --- max function test ---`가 남았다.

### 3.2 solc 다운로드 검증 (SEC-03 앞부분)

- 기준 주소는 https만 받는다(`solc.go:553`). 임시 시험으로 `http://` 주소가 거부되는 것을 확인했다.
- `list.json`은 8 MiB 상한으로 읽는다(`getBounded`, `:646-652`). 해당 경로의 `sha256`이 32바이트 16진이 아니면 거부한다(`:628-631`). 목록에 없으면 `ErrVersionNotListed`다(`:635`).
- 바이너리는 `Content-Length`가 상한을 넘으면 바로 거부하고(`:683`), 본문을 `io.LimitReader(limit+1)`로 읽으며 해시를 함께 계산한다(`:701-706`). 커밋된 크기 초과 시험은 `Content-Length` 분기만 탄다. 그래서 chunked 응답으로 스트리밍 분기를 따로 확인했다(임시 시험, 통과, 임시 파일 없음).
- 해시 비교(`:708`)는 `Sync`, `Close`, `Chmod`, `Rename`(`:712-723`)보다 먼저다.
- 임시 파일은 이름 있는 반환값 `err`와 `defer`(`:693-698`)로 지운다. 임시 파일을 만든 뒤의 모든 실패 경로(복사 오류, 크기 초과, 해시 불일치, Sync, Close, Chmod, Rename)가 `err`에 값을 남긴다. `:=` 재선언은 같은 블록이라 이름 있는 `err`를 가리지 않는다.
- 버전 문자열은 `validateVersion`(`:27`의 정규식)을 먼저 통과해야 한다. 경로 구분자가 들어갈 수 없다. `os.CreateTemp`도 패턴의 구분자를 거부한다.
- 뮤텍스(`:557`)는 버전 구분 없이 하나다. 잠금 안에서 설치 여부를 다시 보므로 같은 버전은 한 번만 받는다. 잠금은 HTTP 요청 두 번(각 120초 상한) 동안 유지된다. 기다리는 호출자는 자기 ctx가 끝나도 잠금을 놓고 나가지 못한다. P0 범위에서는 받아들일 만하다.
- `+commit.` 없는 짧은 버전의 조회(`:619-623`)는 커밋된 시험에 없다. 임시 시험으로 성공 경로를 확인했다.

판정: OK.

권장(필수 아님):

- chunked 크기 초과 시험과 짧은 버전 시험을 `solc_download_test.go`에 넣는다. 위 두 임시 시험을 그대로 쓰면 된다.
- `list.json`의 `path` 값은 문자 검사 없이 URL에 들어간다(`:574`의 `binaryURL`). 같은 https 출처이고 해시를 검사하므로 위험은 작다. `filepath.Base(p) == p`와 접두사 검사를 더하면 깔끔하다.
- 운영 문서에 한 줄을 더한다. 이전 버전이 받은 `solc_bin_dir`의 바이너리는 해시 검증을 거치지 않았다. `IsVersionAvailable`(`:495-505`)은 파일이 있으면 그대로 쓴다. 업그레이드 때 디렉터리를 비우라고 적는다.

### 3.3 EVMVersion 허용 목록 (SEC-03 중간)

- `allowedEVMVersions`(`solc.go:49-64`)는 `homestead`부터 `osaka`까지 14개다. `validateEVMVersion`(`:310-318`)은 `validateCompilationOptions` 끝(`:306`)에서 호출되고, `Compile`의 첫 단계(`:111`)다. 그래서 solc 실행과 다운로드보다 먼저다. 대소문자를 구분한다.
- 목록은 내가 아는 solc의 `--evm-version` 이름과 맞는다. solc 소스와 직접 대조하지는 않았다(네트워크 없음). 이후 solc가 새 이름을 더하면 코드 변경이 필요하다. 그때까지는 거부되므로 안전한 쪽으로 실패한다.
- Standard JSON의 `settings.evmVersion`은 계획대로 검사하지 않는다.

판정: OK.

### 3.4 MaxCompilationTime 강제 (SEC-03 중간)

- `createCompilationContext`(`solc.go:412-420`)는 `opts.Timeout`(없으면 `ctx`)을 부모로 두고 항상 `MaxCompilationTime` 마감을 건다. `cancel`은 항상 반환되고 두 호출처가 `defer cancel()`한다(`:137-138`, `:168-169`).
- 두 경로(`executeSolcCommand`, `compileWithStandardJson`) 모두 이 컨텍스트를 쓰고 `cmd.WaitDelay = 1s`를 건다(`:173`, `:424`).
- RED가 진짜인지 확인했다. 함수만 옛 동작(`opts.Timeout`을 그대로 반환)으로 바꾸자 마감 없는 두 케이스가 `"30.15s" is not less than "3s"`, `"30.17s" is not less than "3s"`로 실패했다. 짧은 호출자 마감 케이스는 원래 통과한다. 복원 뒤 통과했다.
- 프로세스 정리: `exec.CommandContext`는 직계 프로세스만 죽인다. 실제 solc는 단일 프로세스라 문제가 없다. 임시 시험으로 마감 뒤 가짜 solc(`exec sleep`)가 남지 않는 것을 `pgrep`으로 확인했다. 셸이 `exec` 없이 자식을 띄우는 경우는 손자가 남는다. 프로세스 그룹 종료는 이번 범위가 아니다.

판정: OK.

권장: 계획의 통과 조건 "자식 프로세스가 남지 않음"을 커밋된 시험이 단언하지 않는다. 가짜 solc가 `echo $$ > pidfile; exec sleep 30`을 하고, 시험이 `syscall.Kill(pid, 0)`이 `ESRCH`인지 보게 하면 된다.

### 3.5 etherscan 잡·워커 상한 (SEC-03 뒷부분)

- `admitJob`(`handler.go:266-298`)은 `jobsMu` 아래에서 닫힘 여부, 대기 잡 수, 만료 정리를 한 번에 한다. 대기 잡이 `maxJobs`(256)면 429, 닫혔으면 503이다(`:223-233`). 거부된 요청은 잡을 남기지 않는다.
- 세마포어는 버퍼 채널 `sem`(2)이다(`:240`). 잡 고루틴은 `wg`와 `h.ctx`로 종료된다. `Close`(`:107-113`)는 `closed` 설정, 취소, 대기 순서이고 두 번 불러도 안전하다.
- 만료는 새 요청이 올 때 정리하고, `checkverifystatus`도 만료 잡을 없는 것으로 본다(`:407`). 시계는 `h.now`로 주입한다. TTL 정리용 별도 고루틴이 없으므로 그 고루틴의 종료 경로를 따질 일도 없다.
- `processVerification`은 `h.ctx`를 쓴다(`:309`). 3.4의 수정과 합쳐 컴파일은 `MaxCompilationTime`에 묶인다.
- RED가 진짜인지 확인했다. 상한 검사(`:285`)만 끄자 `TestVerifyJobsAreBounded`가 `expected: 429 actual: 200`, `should have 3 item(s), but has 4`로 실패했다. 복원 뒤 통과했다.

판정: 수정 필요. 아래 둘 때문이다.

- **D1 (`wg.Add`와 `Close`의 경쟁, 낮음)**: `admitJob`이 잠금을 놓은 뒤 `h.wg.Add(1)`(`:236`)을 부른다. 그 사이에 `Close`가 끝까지 돌 수 있다. 순서는 이렇다. 요청이 `closed == false`를 보고 잡을 등록한다. `Close`가 `closed`를 세우고, 취소하고, 카운터 0인 `wg.Wait()`에서 바로 돌아온다. 그 뒤 요청이 `wg.Add(1)`과 고루틴 시작을 한다. `Close`가 돌아온 뒤에도 고루틴이 돈다. 고루틴의 `select`(`:239-245`)는 `sem`과 `ctx.Done()`이 둘 다 준비되면 무작위로 고르므로, 취소된 ctx로 `processVerification`까지 갈 수 있다. 이것은 `sync.WaitGroup`의 "카운터 0에서의 Add는 Wait보다 먼저 일어나야 한다"는 규칙 위반이기도 하다. `Shutdown`이 시간 초과로 끝나 요청이 아직 돌고 있을 때 생기는 창이다. 이 순서는 코드를 읽고 확인했다. 실행으로 재현하지는 않았다. P0-1의 goleak이 이 패키지에 들어가면 드물게 흔들릴 수 있다.
  - 정확한 수정: `h.wg.Add(1)`을 `admitJob` 안의 `h.jobs[guid] = job` 직후로 옮겨 `jobsMu` 아래에서 부른다. `Close`가 `closed`를 같은 잠금 아래에서 세우므로, 모든 `Add`는 `Wait`보다 먼저 일어나거나 거부된다. 고루틴 첫 줄에서 `h.ctx.Err() != nil`이면 바로 실패로 끝내 무작위 선택도 없앤다.
- **D2 (끝난 잡의 총량 무제한, 중간)**: `maxJobs`는 대기 잡만 센다(`:276-286`). 끝난 잡은 TTL 1시간 동안 남는다. 빨리 실패하는 요청(코드가 없는 주소의 `ErrNoDeployedCode`, `auto_download: false`의 없는 버전)은 워커 두 개로도 초당 수백 건을 끝낼 수 있다. 주소당 속도 제한(기본 100/s)이 있어도 주소 하나가 한 시간에 최대 36만 건을 쌓는다. 맵 메모리가 늘고, 요청마다 `jobsMu` 쓰기 잠금 아래에서 맵 전체를 도는 비용(`:277`)도 같이 는다. 공개 검증 결정 뒤에는 누구나 이 경로를 쓴다. `progress.md`는 "처리량이 작업자 수로 묶여 있다"고 했지만 빨리 실패하는 잡에는 맞지 않는다. 실행으로 재현하지는 않았다.
  - 정확한 수정: 보관 잡 총량 상수(예: `maxRetainedJobs = 4096`)를 둔다. `admitJob`에서 총량이 넘으면 가장 오래 전에 끝난 잡부터 지운다. 남은 것이 모두 대기 잡이면 429를 돌려준다. 맵 순회 비용도 이 상수로 묶인다. 시험은 주입한 시계와 즉시 실패하는 가짜 검증기로 `maxRetainedJobs + 1`번째 제출 뒤 `len(h.jobs) <= maxRetainedJobs`를 단언한다.

범위 밖 관찰(이 작업에서 고치지 않아도 되지만 공개 경로라 적는다):

- `/api`에는 요청 본문 상한이 없다(`MaxBytesReader`는 `pkg/api/jsonrpc/server.go:41`에만 있다). urlencoded 폼은 `net/http` 기본 10 MiB까지 받는다. 대기 잡 256개가 각각 소스를 붙잡으면 수 GiB가 될 수 있다. `verifysourcecode`에 본문 상한을 두는 일은 P0-4나 후속 작업에서 다루기를 권한다.
- `auto_download: true`(문서 기본값, `docs/CONFIG.md:392`)이면 공개 요청이 정규식에 맞는 아무 버전이나 지정해 외부 호스트에서 `list.json`을 받게 하고, 목록에 있는 버전은 받아 영구히 디스크에 둔다. 버전 수만큼 디스크를 쓴다. 공개 경로에서는 허용 버전 목록이나 `list.json` 캐시를 고려할 만하다.
- etherscan 경로는 폼의 `evmversion`을 `VerificationRequest`에 넘기지 않는다(`handler.go:318-327`). 기능 결함이며 보안 문제는 아니다.

### 3.6 서버 종료 연결

- `Server.etherscan` 필드(`pkg/api/server.go:55`)에 핸들러를 담고(`:379`), `stopBackground`(`:519-521`)에서 `Close`를 부른다. `Stop`은 `defer s.stopBackground()`(`:492`)로 부른다.
- `NewHandler`를 부르는 곳은 이 한 곳뿐이다.
- 사소한 것: `Close`가 `queryReader.Close()` 뒤에 있다. 검증 고루틴은 요청 컨텍스트가 아니라 `h.ctx`를 쓰므로 지금은 영향이 없다.

판정: OK.

---

## 4. 시험과 규칙 준수

- 새 외부 패키지가 없다. `go.mod`, `go.sum` diff는 0줄이다.
- 새 시험은 모두 결정적인 신호(채널, `require.Eventually`)로 기다린다. `TestVerifyWorkersAreBounded`의 50ms 대기는 "일어나지 않음"을 보는 음성 확인이라 고정 sleep 금지에 걸리지 않는다고 본다.
- 동시성 게이트 결과는 `validation.md`에 적는다.

---

## 5. `chain-identifiers.txt`에 `internal/compiler 1`을 더한 것

### 확인한 사실

- `TestChainIdentifierLimits`(`pkg/chains/chain_identifiers_test.go:46-144`)는 `x/`와 `pkg/chains/<profile>/` 밖의 식별자와 문자열 리터럴을 센다. 주석은 세지 않는다.
- `chainSpecific`(`:27`)에 `istanbul`이 들어 있다. WBFT가 Istanbul BFT에서 왔기 때문이다.
- 같은 파일에 `standardNames`(`:31`)가 있다. 주석은 "chainSpecific 단어를 품은 이더리움 이름"을 빼는 용도라고 적는다. 지금은 `gastipcap` 하나다.
- 집계 범위에서 `istanbul`에 걸리는 식별자나 문자열은 `internal/compiler/solc.go:56`의 `"istanbul"` 하나뿐이다. 다른 곳은 모두 주석이다(`grep`으로 확인).
- 이 문자열은 solc `--evm-version`의 이더리움 하드포크 이름이다. StableNet 개념이 아니다.

### 판단

구현자가 넣은 한 줄로 시험은 통과한다. 그러나 이 파일은 "x/<chain>으로 옮겨야 할 체인 전용 이름의 빚"을 적는 곳이다. 시험 메시지도 "move chain-specific code into x/<chain>/"이다. solc 허용 목록을 StableNet 빚으로 적으면 뒤에 오는 사람이 옮길 대상으로 오해한다.

구현자는 "`standardNames`에 `istanbul`을 넣으면 합의 쪽 집계가 달라진다"고 적었다. 집계 범위에는 다른 `istanbul` 식별자가 없으므로 이 근거는 맞지 않는다. 다만 넓게 빼면 앞으로 들어올 `IstanbulExtra` 같은 진짜 StableNet 이름도 놓친다.

추천: `standardNames`에 문자열 전체가 `istanbul`인 경우만 더한다.

1. `standardNames`가 바로 이 용도("이더리움 이름")로 있는 장치다. 사실 기반 의견. 근거는 `chain_identifiers_test.go:29-31`의 주석이다.
2. 전체 일치만 빼면 `IstanbulExtra`, `istanbulExtra`, `istanbul.go` 같은 합성 이름은 계속 센다. 다른 패키지 집계는 바뀌지 않는다. 사실 기반 의견. 근거는 위 `grep` 결과다.
3. `internal/compiler`는 0이 되어 `chain-identifiers.txt`에서 그 줄을 지운다.

예: `var standardNames = regexp.MustCompile(`(?i)gastipcap|^istanbul$`)`와 주석 "Istanbul is also the Ethereum hard fork solc names in --evm-version."

구현자의 방식이 나은 조건도 있다. 시험 규칙을 이 작업에서 건드리지 않는 것을 더 중요하게 보면 지금 한 줄이 가장 작은 변경이다. 이 경우에는 한 줄 위에 이유 주석을 다는 편이 좋다. 다만 이 파일은 `-update`로 다시 쓰여 주석이 지워진다.

판정: 수정 권장(필수 아님).

---

## 6. 정리: 고칠 것

| ID | 무게 | 위치 | 고칠 것 |
| --- | --- | --- | --- |
| D0 | 높음 | `handler.go:223`, `:371`, `resolvers_contract_verification.go:222` | 이미 검증된 주소의 재검증 거부, 같은 주소 동시 대기 거부, 저장 전 재확인 |
| D1 | 낮음 | `handler.go:236` | `wg.Add(1)`을 `admitJob`의 잠금 안으로 옮김 |
| D2 | 중간 | `handler.go:276-286` | 보관 잡 총량 상한과 오래된 완료 잡 제거 |
| N1 | 낮음 | `docs/CONFIG.md:396` | 검증 경로는 플래그와 관계없이 메타데이터를 뗀다고 고쳐 씀 |
| 5장 | 낮음 | `chain_identifiers_test.go:31` | `^istanbul$`를 `standardNames`에 더하고 한 줄 제거 |

D0는 이 작업 계획에 없던 항목이다. 이 브랜치에 넣을지 별도 작업으로 뺄지는 오케스트레이터가 정한다. 공개 검증 결정이 이 방어를 전제하므로 머지 전에 들어가기를 권한다.

---

## 7. 재검토

첫 리뷰 뒤의 수정 커밋을 다시 검토했다. 구현 보고(`progress.md`의 "리뷰 반영")는 믿지 않고 diff와 코드를 직접 읽었다.

### 대상

- `git rebase main`(main `d4b08d0`, V2-P0-5 머지 뒤)을 충돌 없이 마쳤다. 커밋 17개가 다시 쌓였다.
- 재검토 HEAD는 `0b520ce`다. 첫 리뷰 뒤 커밋은 `aef6c3a`, `675a173`, `0352ecb`, `c54a360`, `2a2d5f9`, `fe48407`, `0b520ce`의 7개다.
- 이 절의 줄 번호는 HEAD `0b520ce` 기준이다.
- README의 결정(V2-P0-3, 소스 검증 공개 유지)과 정정 항목(덮어쓰기 방지, 같은 주소 중복 잡 거부, 메타데이터 꼬리 검사를 넣은 뒤에만 머지)을 머지 조건으로 삼았다.

### 판정

| ID | 판정 | 남은 것 |
| --- | --- | --- |
| D0 덮어쓰기 | 해결 | 없음. P6가 GraphQL 검증기를 연결할 때의 조건을 아래에 적는다 |
| D1 `wg.Add` 경쟁 | 해결 | 없음 |
| D2 끝난 잡 총량 | 해결 | 권장: 상한에 닿은 뒤의 정렬을 선형 선택으로 바꿈 |
| N1 문서 | 해결 | 권장: `CONFIG.md`에 새 거부 응답 세 가지를 적음 |
| N2 메타데이터 꼬리 | 해결 | 권장: 두 블롭의 길이 일치와 키별 값 형태 검사 |
| chain-identifiers | 해결 | 없음 |

**머지 판정: 머지 가능.** 머지 조건 세 가지(덮어쓰기 방지, 같은 주소 중복 잡 거부, 메타데이터 꼬리 검사)가 모두 코드와 RED 시험으로 들어왔다. 실행 결과는 `validation.md`의 "재검증"에 있다.

### D0 덮어쓰기 방지

확인한 사실이다.

- 잡을 만들기 전에 `IsContractVerified`를 본다(`internal/api/etherscan/handler.go:233-244`). 참이면 `status "0"`과 `Contract source code already verified`로 답한다. 잡도 컴파일도 생기지 않는다.
- 같은 주소의 대기 잡이 있으면 `admitJob`이 `errAlreadyPending`을 돌려주고(`handler.go:315-330`), 핸들러는 409로 답한다(`:251-254`). 주소는 `common.Address.Hex()`로 정규화해 비교하므로 대소문자를 바꿔 비켜 갈 수 없다(`:306`, `:322`).
- 저장 직전에 한 번 더 본다(`handler.go:417-428`). 참이면 잡을 `Contract source code already verified`로 실패시키고 저장하지 않는다.
- GraphQL은 검증 전(`pkg/api/graphql/resolvers_contract_verification.go:103`)과 저장 전(`:266`)에 `refuseVerified`(`:232-241`)를 부른다.
- 운영 코드의 `SetContractVerification` 호출처는 세 곳이다. etherscan `handler.go:453`, GraphQL `resolvers_contract_verification.go:270`, StableNet 시작 단계 `x/stablenet/systemcontracts/verification.go:166`이다. 셋째는 공개 경로가 아니고, `:122-129`에서 이미 검증된 주소를 건너뛴다. 검증된 기록을 덮어쓰는 경로는 더 없다.
- RED를 직접 다시 증명했다. `handler.go`의 두 확인을 `false`로 바꾸고 같은 주소 검사를 끄자 세 시험이 실패했다. GraphQL은 `refuseVerified`가 바로 `nil`을 돌려주게 하자 두 시험이 실패했다. 출력은 `validation.md`에 있다.

남는 경쟁이다.

- 같은 프로세스 안: 대기 잡 집합은 etherscan 핸들러에만 있다. GraphQL 경로는 저장 직전 재확인만 한다. 두 경로가 같은 주소를 동시에 검증하면 둘 다 재확인을 통과하고 나중 저장이 이긴다. 지금은 `Schema.SetVerifier`(`pkg/api/graphql/schema.go:144`)를 부르는 곳이 없어 닿지 않는다. P6가 연결할 때는 etherscan과 같은 대기 잡 집합을 쓰거나 조건부 저장 포트를 먼저 넣어야 한다.
- 프로세스 사이: `node.role: api` 프로세스는 PostgreSQL을 read-only로 열고 알림 키만 쓴다(`pkg/app/store.go:28-39`). 그래서 검증 기록을 쓰지 못한다. Pebble은 한 프로세스만 연다. 멀티체인은 체인마다 DB가 따로다. 한 DB에 검증 기록을 쓰는 프로세스는 하나뿐이다.
- 판단: 지금 구성에서 확인과 저장 사이의 경쟁은 받아들일 수 있다. 사실 기반 의견이다. 근거는 위의 read-only 열기와 단일 writer 구성이다. 두 `all` 프로세스가 한 스키마를 쓰면 경쟁이 열리지만, 그 구성은 인덱싱 writer도 둘이 되므로 이미 지원 밖이다.

한계도 적는다. 한 번 검증된 주소는 이 경로로 고칠 수 없다. CREATE2로 같은 주소에 다른 코드가 다시 배포된 경우도 같다. 운영자 정정은 P0-3의 스코프 있는 경로로 해야 한다.

### D1 `wg.Add`와 `Close`

- `wg.Add(1)`이 `admitJob` 안, `jobsMu`를 쥔 채 잡 등록 직후에 있다(`handler.go:345-346`). `Close`는 같은 잠금 아래에서 `closed`를 세운다(`:121-123`).
- 정확성 추론이다. `admitJob`이 잠금을 먼저 잡으면 `Add`는 `Close`의 잠금 획득보다 먼저 일어나고, 따라서 `Wait`보다 먼저다. `Close`가 먼저 잡으면 `admitJob`은 `closed`를 보고 `errHandlerClosed`를 돌려주며 `Add`를 부르지 않는다(`:311-313`). 두 경우 모두 "카운터 0에서의 `Add`는 `Wait`보다 먼저"라는 규칙을 지킨다. `Close`가 돌아온 뒤 도는 잡 고루틴은 없다.
- 고루틴 첫 줄이 `h.ctx.Err()`를 본다(`:269-272`). 이 확인과 `select`(`:273-279`) 사이에 취소가 끼면 `select`는 여전히 무작위로 고를 수 있다. 그래도 `processVerification`은 취소된 `h.ctx`로 돌아 빨리 끝나고, `Close`는 `wg`로 그 끝을 기다린다. 남는 것은 지연 몇 ms이지 누수가 아니다.
- `defer`는 `wg.Done`이 먼저 등록되어 마지막에 돈다. 슬롯 반환이 `Done`보다 먼저다.
- 결정적인 RED는 없다. 확인 삼아 `Add`만 옛 위치로 되돌리고 `TestCloseRacesWithSubmissions`를 `-race -count=300`으로 돌렸다. 옛 코드도 통과했다. 이 시험은 회귀 방지 신호일 뿐 경쟁을 증명하지 못한다. 판정은 위 추론에 기댄다.

### D2 끝난 잡 총량

- `defaultMaxRetainedJobs = 4096`(`handler.go:38`)이 대기 잡과 끝난 잡을 함께 센다. 상한에 닿으면 `evictFinishedLocked`(`:350-367`)가 `FinishedAt`이 가장 이른 잡부터 필요한 수만 지운다. 끝난 잡이 모자라면 아무것도 지우지 않고 429다(`:334-336`).
- 거부 순서는 닫힘(503), 같은 주소(409), 대기 잡 상한(429), 보관 상한(429)이다. 운영 상수에서는 대기 잡이 256개를 넘지 못하므로 보관 상한에 닿았을 때 끝난 잡이 최소 3840개 있다. 그래서 운영에서는 보관 상한의 429가 나오지 않고 항상 오래된 잡을 지운다.
- 요청마다 쓰기 잠금 아래에서 맵 전체를 한 번 돈다(`:317-327`). 대기 잡 수를 세려면 필요한 순회이고, 이제 4096으로 묶인다.
- 그 이상의 비용이 하나 있다. 상한에 닿은 뒤에는 요청마다 끝난 잡 최대 4096개를 새 슬라이스에 담아 정렬한다(`:353-362`). 지울 수는 거의 항상 1개다. 상수로 묶이므로 막을 이유는 아니다. 권장: `n == 1`이면 한 번의 순회로 가장 오래된 잡을 고르거나, 위 순회에서 함께 찾는다.
- RED는 구현자 기록(`"15" is not less than or equal to "5"`)이 있다. 이번에는 다시 증명하지 않았다. GREEN은 재검증 실행에서 확인했다.

### N1 문서

- `docs/CONFIG.md:396`의 새 문장은 코드와 맞는다. 검증 경로는 `Verify`에서 `CompareBytecodeWithImmutables`만 쓰고(`internal/verifier/verifier.go:178`), 이 함수는 플래그를 보지 않는다(`:231-262`). 플래그를 읽는 곳은 `CompareBytecode`(`:221`)뿐이다.
- 권장: 같은 절의 etherscan 줄(`docs/CONFIG.md:399`)은 대기 256개, 동시 2개, 1시간만 적는다. 이번에 생긴 응답 세 가지(이미 검증된 주소의 `already verified`, 같은 주소 대기 잡의 409, 보관 잡 4096개 상한)가 빠졌다. 클라이언트가 보는 동작이므로 한 줄 더하기를 권한다. 머지를 막지는 않는다.

### N2 메타데이터 꼬리

구현은 마지막 2바이트를 big-endian 길이로 읽고, 그 길이의 구간이 solc 메타데이터 CBOR 맵을 정확히 채울 때만 뗀다(`verifier.go:344-433`). 실제 solc 출력 모양을 임시 시험으로 넣어 봤다. 해시만 다른 두 코드를 비교하고, 같은 코드 뒤에 4바이트를 붙여 다시 비교했다.

| 모양 | 길이 | 떼어짐 | 해시만 다름 | 꼬리 4바이트 |
| --- | --- | --- | --- | --- |
| 0.4.x `bzzr0` | `0029` | 예 | 일치 | 불일치 |
| 0.4.x `bzzr0` + `experimental: true` | `0037` | 예 | 일치 | 불일치 |
| 0.5.x `bzzr1` + `solc` | `0032` | 예 | 일치 | 불일치 |
| 0.7.x `ipfs` + `solc` + `experimental` | `0041` | 예 | 일치 | 불일치 |
| 0.8.x `ipfs` + `solc` | `0033` | 예 | 일치 | 불일치 |
| `--metadata-hash none`(`solc`만) | `000a` | 예 | 해당 없음 | 불일치 |
| 프리릴리스 `solc`(24바이트 넘는 텍스트) | `0052` | 아니오 | 불일치 | 불일치 |

- 0.8.x 모양의 끝은 `64736f6c63430008140033`이다. solc 0.8.20 출력의 끝과 같다.
- `--metadata-hash none`도 `solc` 키 하나짜리 맵을 붙인다. 이 경우도 떼어진다. `--no-cbor-metadata`로 맵이 없으면 끝 2바이트가 길이로 맞지 않아 아무것도 떼지 않는다. 같은 코드는 일치, 1바이트라도 다르면 불일치였다.
- 자식 컨트랙트를 품은 코드: 바깥 메타데이터만 끝에서 뗀다. 자식의 메타데이터는 코드 가운데 그대로 남아 비교된다. 자식이 같으면 일치, 자식 메타데이터 해시가 다르면 불일치였다. 옛 `LastIndex` 방식도 마지막 표식만 뗐으므로 동작이 같다.
- 프리릴리스 컴파일러는 `solc` 값이 1바이트 길이 텍스트(`0x78`)라 떼어지지 않는다. 해시만 달라도 불일치다. 옛 코드는 떼었으므로 이 경우만 더 엄격해졌다. 안전한 쪽의 실패이고, 공식 릴리스 목록으로 받는 컴파일러에는 해당하지 않는다.
- 꼬리를 붙인 코드는 모든 모양에서 불일치였다. 커밋된 `TestMetadataTailIsNotTrusted`도 같은 것을 단언한다. RED를 직접 다시 증명했다. `verifier.go`만 `89806b0`으로 되돌리자 세 케이스가 두 플래그 값에서 실패했다(6건).
- 픽스처 변경: `verifier_test.go`의 다섯 곳(`:162`, `:210-211`, `:324-325`, `:474-475`, `:550-551`)이 바뀌었다. 옛 값은 `5822`(34바이트 선언) 뒤에 32바이트만 두었고, 끝이 길이가 아닌 `1400`이거나 `end`였다. 실제 solc가 내지 않는 모양이다. 0.4.x `bzzr0` 픽스처(`TestStripMetadata_OldPattern`)는 실제 모양이라 그대로 두었다. 옛 `verifier.go`로 바뀐 픽스처 시험을 돌리면 모두 통과한다. 그래서 픽스처 변경이 옛 기대를 약하게 만들지 않았다.

남는 위험이다.

- 모양만 맞는 큰 블롭은 뗀다. 임시 시험으로 키 다섯 개에 각각 255바이트 값을 넣은 1323바이트 블롭을 배포 코드에 붙였다. 컴파일 결과는 53바이트 실제 메타데이터였는데 일치로 판정됐다. 같은 키를 다섯 번 쓴 블롭(1313바이트)도 일치였다. 값의 형태를 키마다 보지 않고(`verifier.go:394-418`), 키 중복도 보지 않기 때문이다.
- 메타데이터를 무시하는 설계에서는 해시 자리(32~34바이트)에 원래부터 임의 값을 숨길 수 있다. 큰 블롭은 숨길 수 있는 양을 늘릴 뿐 새 종류의 공격을 열지는 않는다. 그 값을 쓰려면 검증된 소스에 자기 코드를 읽는 `codecopy`가 드러나야 하는 것도 같다. 그래서 머지를 막지 않는다. 사실 기반 의견이다. 근거는 위 임시 시험 결과다.
- 권장(후속): 배포 코드와 컴파일 결과의 메타데이터 길이가 같을 때만 떼고, 키 중복을 거부하고, 키마다 값 형태(`ipfs` 34바이트, `bzzr0`/`bzzr1` 32바이트, `solc` 3바이트 또는 텍스트, `experimental` 불리언)를 고정한다. 같은 컴파일 설정이면 실제 출력은 길이가 같으므로 정상 검증을 깨지 않는다.

### chain-identifiers

- `standardNames`가 `(?i)gastipcap|^istanbul$`가 됐다(`pkg/chains/chain_identifiers_test.go:33`). 검사는 따옴표를 푼 문자열과 식별자 이름 전체에 걸린다(`:37-39`, `:84`). 그래서 문자열 `"istanbul"`만 빠지고 `IstanbulExtra` 같은 합성 이름은 계속 센다. 이름이 정확히 `istanbul`인 식별자도 빠지지만 지금 그런 식별자는 집계 범위에 없다.
- `internal/compiler 1` 줄이 지워졌다(`pkg/chains/testdata/chain-identifiers.txt`). 재검증의 `make test-ci-short`에서 `pkg/chains`가 통과했다.

### 이번에 손대지 않은 것

- 코드는 고치지 않았다. 임시 변경과 임시 시험 파일은 실행 뒤 모두 되돌렸고 `git status`가 깨끗한 것을 봤다.
- 첫 리뷰의 범위 밖 관찰(`/api` 본문 상한, `auto_download` 공개 경로, `evmversion` 무시)은 README 후속 목록에 있다. 다시 다루지 않았다.
