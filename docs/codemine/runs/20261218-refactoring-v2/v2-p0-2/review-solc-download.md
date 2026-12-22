# solc 내려받기 제한 리뷰

대상은 `ec471e48` 위의 커밋하지 않은 변경이다. 계획은 [plan-solc-download.md](plan-solc-download.md), 구현 기록은 [progress-solc-download.md](progress-solc-download.md)다.

## 1. 판정

병합 전에 1번은 고치고, 2~4번은 문서를 바로잡는 것을 권한다. 허용 목록이 거절할 버전을 통과시키거나, 허용할 요청을 잘못 거절하는 경우는 찾지 못했다. 실제 `list.json`과 solc 바이너리 5개로 만든 바이트코드는 기준 커밋과 같다.

다만 `allowed_versions`를 비워도 동작이 기준과 같지 않다. 기준에서 성공하던 요청이 실패하는 경우가 있다.

## 2. 발견

### 1. 읽기 권한이 없는 `solc_bin_dir`에서 모든 컴파일이 실패한다 (중간)

`internal/compiler/installed.go:44`가 디렉터리 전체를 읽는다. 기준은 파일 하나를 `stat`했다. 디렉터리에 실행 권한만 있고 읽기 권한이 없으면 기준은 설치된 `solc-0.8.20`으로 성공한다. 지금은 `failed to read bin directory: ... permission denied`로 실패한다. `auto_download`와 관계없다.

제안: 요청과 이름이 같은 파일을 먼저 `stat`하고, 없을 때만 디렉터리를 읽는다. 허용 목록 검사는 그 경로에도 적용해야 한다. 이렇게 하면 6번과 7번의 일부도 기준과 같아진다.

### 2. 목록을 비워도 짧은 요청의 결과가 달라진다 (중간)

`internal/compiler/installed.go:74`의 규칙 때문이다.

| `solc_bin_dir`의 상태 (`solc-0.8.20` 없음) | 기준 | 지금 |
|---|---|---|
| `solc-0.8.20+commit.<값>` 하나, 자동 다운로드 켬 | `list.json`의 빌드를 받아 SHA-256을 확인하고 쓴다 | 있는 파일을 그대로 쓴다. 커밋이 공식 빌드와 달라도 같다 |
| 같은 상태, 자동 다운로드 끔 | 실패 | 성공 |
| 같은 릴리스의 긴 이름이 둘, 자동 다운로드 켬 | 받아서 성공 | `ErrAmbiguousVersion`. 운영자가 파일을 치우기 전까지 계속 실패한다 |

계획 3절의 "`allowed_versions`를 비워 두면 컴파일 결과는 그대로다"는 맞지 않는다. 의도한 동작이면 계획과 `docs/CONFIG.md`에 "전에는 새로 받았다"는 점을 적는다.

### 3. 이전 버전으로 되돌릴 때 설정 파일이 거절된다 (낮음~중간)

설정 YAML은 모르는 키를 거절한다(`internal/config/config.go:180`, `KnownFields`). `allowed_versions`를 적은 설정(새 `config.example.yaml`의 빈 목록 포함)으로 이전 버전을 띄우면 시작하지 못한다. `docs/CONFIG.md:466`의 되돌리기 설명은 파일 이름만 다룬다. 이 키를 지워야 한다는 문장을 더한다.

### 4. 거절 시점 설명이 사실과 다르다 (낮음)

`docs/CONFIG.md:458`과 계획 28줄은 거절이 `list.json`을 받거나 파일을 찾기 전이라고 적었다. 커밋까지 적은 항목만 있고 요청이 `0.8.20`이면, 파일을 찾고 `list.json`을 받은 뒤에 거절한다(`internal/compiler/solc.go:577`부터). `docs/CONFIG.md:461`에는 목록의 빌드 커밋이 항목과 다르면 자동 다운로드를 켜도 거절한다는 말이 빠졌다.

### 5. 긴 이름 자리에 디렉터리가 있으면 짧은 요청이 계속 실패한다 (낮음)

`solc-0.8.20+commit.a1b79de6`이 디렉터리이고 자동 다운로드가 켜져 있으면, 기준은 `solc-0.8.20`으로 받아 성공한다. 지금은 요청마다 바이너리를 받은 뒤 `rename ... file exists`로 실패한다. 드문 상태다.

### 6. 따라갈 수 없는 링크를 오류 대신 건너뛴다 (낮음)

순환 링크나 권한이 없는 대상을 가리키는 링크는 기준에서 오류였다. 지금은 없는 것으로 본다(`internal/compiler/installed.go:61`). 자동 다운로드가 켜져 있으면 받는다. 긴 이름의 요청에서 그 링크가 긴 이름이면, 운영자가 만든 링크가 받은 일반 파일로 바뀐다.

### 7. 그 밖에 달라진 점 (참고)

- `SOLC-0.8.20`처럼 대소문자가 다른 접두사는 대소문자를 구분하지 않는 파일 시스템에서 기준은 썼다. 지금은 쓰지 않는다.
- 디렉터리를 설치된 컴파일러로 보지 않는다. `fork/exec ... permission denied` 대신 `compiler not found`가 되거나 새로 받는다.
- `compiler not found` 뒤에 버전이 붙는다. `bin` 경로가 파일이면 `failed to check version availability` 대신 `failed to read bin directory`다.
- 대문자 커밋 요청은 기준에서 `version not listed`였고 지금은 성공한다.
- 새 오류 `compiler version not allowed`, `several compiler builds are installed`가 API 응답의 `compilation failed:` 뒤에 나온다. 뒤의 것은 파일 이름을 적는다.
- `ListVersions`와 `IsVersionAvailable`의 결과가 달라졌다. 패키지 밖의 호출자는 없다.

### 8. 목록 캐시가 빈 응답도 담는다 (낮음)

HTTP 200의 `{}` 같은 응답은 파싱에 성공하므로 10분 동안 캐시된다. 그동안 모든 새 버전이 `version not listed`다. 기준은 다음 요청에서 다시 받았다. 빌드가 하나도 없으면 캐시하지 않는 것을 제안한다(`internal/compiler/solc.go:674`). 체크섬 불일치도 캐시를 버리지 않는다. 캐시에 없는 새 릴리스가 10분 뒤에 보이는 것은 문서에 적혀 있다.

### 9. 주석 (낮음)

`internal/compiler/solc.go:541`의 "이미 설치돼 있으면 아무것도 하지 않는다"는 빌드가 둘이면 오류이고, 커밋까지 적은 항목이 거절한 파일만 있으면 새로 받는다.

## 3. 문제를 찾지 못한 부분

- **허용 목록**: `v` 접두사, 공백, 개행, 커밋 대소문자, 짧은 요청과 긴 요청, 이미 설치한 파일, `DownloadVersion`, 두 API 진입점을 확인했다. 컴파일 결과 캐시는 없다. `CacheDir`은 만들기만 한다. 시스템 컨트랙트 검증 정보는 컴파일 없이 저장하므로 목록의 영향이 없다.
- **내려받기**: 경로 구분자나 다른 릴리스를 담은 목록 항목은 URL이나 파일 이름에 쓰이지 않는다. 체크섬 검사는 기준과 같다. 순서는 `defer`로 반납하므로 오류와 panic에서 남지 않는다. 고루틴을 새로 만들지 않는다.
- **배선**: 체인별 설정의 `Verifier`를 읽는 곳은 `Enabled`뿐이다. `api` 역할은 검증기를 만들지 않으므로 경고도 없다.

## 4. 변형 시험

`-overlay`로 40개를 만들었다. 32개가 잡혔고 8개가 살아남았다.

| 살아남은 변형 | 판단 |
|---|---|
| 빌드 항목과 설치 파일의 커밋 비교를 대소문자 구분으로 바꿈 | 시험 빠짐. 대문자 커밋 항목에 짧은 요청을 보내는 경우가 없다 |
| 빌드 항목을 모을 때 릴리스를 보지 않음 | 시험 빠짐. 다른 릴리스의 커밋 항목만 있을 때 조회 전에 거절하는지 확인하지 않는다 |
| `list.json` 파싱 실패를 캐시 | 시험 빠짐. HTTP 500만 시험한다 |
| `list.json` 경로 비교를 대소문자 구분으로 바꿈 | 시험 빠짐. 설치된 파일이 없는 상태의 대문자 커밋 요청이 없다 |
| 짧은 요청에서 prerelease 항목을 받음 | 시험 빠짐 |
| 목록 경로의 릴리스가 요청과 같은지 검사하지 않음 | 시험 빠짐 |
| 파일 이름의 접미사를 요구하지 않음 | Windows가 아니면 동작이 같다 |
| 목록 경로의 접두사를 검사하지 않음 | 뒤의 형식 검사가 같은 입력을 거른다 |

## 5. 실행한 검사

| 검사 | 결과 |
|---|---|
| `gofmt -l internal pkg` | 출력 없음 |
| `go vet` compiler, config, verifier, api/etherscan, pkg/app | 통과 |
| `go test -race -count=1` compiler, config, verifier, api/etherscan | 통과 |
| `go test -race -count=1 -run 'Verifier\|ChainAppConfig\|ChainConfig' ./pkg/app` | 통과 |
| 대기, 취소, 동시 내려받기 시험 5개 `-race -count=200`, `GOMAXPROCS=1`과 기본값 | 통과 |
| 기준과 지금의 동작 비교(디렉터리 상태 22종, 요청 3종, 자동 다운로드 켬과 끔) | 2절의 차이 |
| 실제 `list.json`의 정식 릴리스를 짧은 이름과 긴 이름으로 조회 | 214건 모두 성공 |
| 0.4.26, 0.5.17, 0.6.12, 0.8.20, 0.8.30을 loopback 서버에서 받아 컴파일 | 기준과 바이트코드가 같다 |

## 6. 확인하지 않은 것

- Windows와 Linux. macOS에서만 돌렸다. Windows용 실제 `list.json`은 보지 않았다.
- lint, `check-ast`, 전체 시험, PostgreSQL 시험.
- 서버를 띄운 상태의 `verifysourcecode`와 `verifyContract` 호출. 두 진입점은 코드를 읽어 확인했다.
- 구현 기록의 RED 결과.
