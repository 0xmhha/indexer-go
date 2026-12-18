# V2-P1-a, V2-P1-b 검증

## 1. 기준

- 브랜치 `refactor/remove-gqlgen-and-eventbus`, main `50fc3bf` 위로 rebase한 뒤 `e020943`에서 실행했다.
- Go 명령은 `GOPROXY=off`로 돌렸다. 새 모듈은 받지 않았다.
- 호스트는 다른 에이전트와 공유했다. `make test-ci-short` 시작 때 load average는 `11.61 15.10 13.26`이었다.

---

## 2. 실행 결과

| 명령 | 결과 |
| --- | --- |
| `go build ./...` 루트 | 통과 |
| `go vet ./...` 루트 | 통과 |
| `go build ./...`, `go vet ./...` `execwire` | 둘 다 통과 |
| `go build ./...`, `go vet ./...` `x/stablenet/executor` | 둘 다 통과 |
| `go build ./...`, `go vet ./...` `tools/astgraph` | 둘 다 통과 |
| `go build ./...`, `go vet ./...` `examples/receipts` | 둘 다 통과 |
| `go build ./...`, `go vet ./...` `examples/chainprofile` | 둘 다 통과 |
| `GOTOOLCHAIN=go1.26.8 make lint` | `0 issues.`, 종료 코드 0 |
| `make test-examples` | 종료 코드 0. `examples/chainprofile/pkg/chains/projectarc` ok, `examples/receipts` ok(36.0s) |
| 스냅샷·골든 5개(아래) | 5개 모두 PASS, `-update` 없음, 작업 트리 변경 없음 |
| `make test-ci-short` | **`EXIT=2`**. 루트 `ok` 105개, `FAIL` 패키지 1개(`x/arc/ingress`) |
| `make`가 멈춰 돌지 않은 `test-ci-short`의 나머지 두 줄 | `execwire` ok 7개, `x/stablenet/executor` ok 6개, 둘 다 종료 코드 0 |
| `go test -count=3 -v ./x/arc/ingress` | `ok ... 208.861s`, `EXIT=0`, FAIL 0건 |
| `betterleaks git . --log-opts="main..HEAD"` | `no leaks found` |
| 오프라인 `go mod tidy -diff` 루트, `examples/*`, `tools/astgraph` | 종료 코드 0, diff 없음 |

스냅샷·골든 명령은 다음과 같다.

```bash
go test -count=1 -v -run '^(TestSchemaSnapshot|TestMethodsStayServed|TestFrontendDocuments|TestGoldenKeyspace|TestGoldenKeyspaceStableNet)$' ./pkg/app ./pkg/api/...
```

```text
--- PASS: TestSchemaSnapshot (0.27s)
--- PASS: TestMethodsStayServed (0.31s)
--- PASS: TestFrontendDocuments (0.34s)
--- PASS: TestGoldenKeyspace (0.99s)
--- PASS: TestGoldenKeyspaceStableNet (0.79s)
ok  	github.com/0xmhha/indexer-go/pkg/app	4.554s
```

`pkg/api`, `pkg/api/graphql`, `pkg/api/jsonrpc`는 이 이름의 테스트가 없어 `[no tests to run]`이다.

---

## 3. `make test-ci-short` 실패

### 실패 내용

`make test-ci-short`의 실패는 하나다. 구현자가 본 것과 같은 테스트다.

```text
--- FAIL: TestMaintenanceUnfinishedReleaseBlocksStartupAndResume (8.37s)
    maintenance_test.go:175:
        Error:  Target error should be in err chain:
                expected: "power loss after exact file release"
                in chain: "arc native verify: context deadline exceeded ..."
FAIL	github.com/0xmhha/indexer-go/x/arc/ingress	193.869s
```

`pkg/app`(420.2s), `internal/multichain`, 다른 `x/arc/*` 패키지는 모두 ok였다.

### 이 브랜치가 이 패키지에 닿을 수 있는지

- `go list -deps -test ./x/arc/ingress`에 `eventbus`, `pkg/api`, gqlgen, redis, kafka가 없다.
- main 트리와 브랜치에서 같은 명령의 패키지 목록(483개)을 비교했다. 차이가 없다.
- 이 패키지가 쓰는 외부 모듈 중 버전이 바뀐 것은 x/crypto뿐이다. 쓰는 패키지는 `sha3`, `hkdf`, `curve25519`, `cryptobyte`다.
- 모듈 캐시에서 v0.37.0과 v0.42.0을 비교하면 이 중 다른 곳은 `curve25519.go:39`의 panic 메시지 하나다. 실패 경로와 관계없다.

### 부하 때문이라는 근거

- 이 테스트는 테스트 바이너리를 helper 자식 프로세스로 다시 실행하고, 그 호출에 5초 timeout을 건다(`x/arc/ingress/maintenance_test.go:106`, `:111`, `:116`의 `Timeout: 5 * time.Second`).
- 실패 메시지는 helper 단계(`arc native verify`)의 `context deadline exceeded`다. 테스트 로직의 단언 실패가 아니다.
- 단독 3회 실행에서 세 Maintenance 테스트는 모두 통과했다. 시간은 아래와 같다.

| 테스트 | 1회 | 2회 | 3회 | 전체 실행에서 |
| --- | --- | --- | --- | --- |
| `TestMaintenanceUnfinishedReleaseBlocksStartupAndResume` | 1.16s | 1.40s | 1.91s | 8.37s, FAIL |
| `TestMaintenanceChangedBinaryAndCorruptJournalStayHold` | 1.16s | 1.22s | 3.55s | PASS |
| `TestMaintenanceRecoversEachDurableBoundaryWithoutRestartingRaw` | 20.57s | 34.09s | 26.11s | PASS |

- 전체 실행은 여러 패키지 테스트를 동시에 돌리고, 호스트 load average는 11~15였다. 단독 실행 때는 6~8이었다.
- 구현자의 실행과 다른 브랜치에서도 같은 maintenance 테스트가 같은 방식으로 timeout됐다고 보고됐다(이 내용은 내가 직접 확인하지 못했다).

판단: 실패는 부하에 따른 helper timeout이다. 이 브랜치의 변경이 원인이라는 근거는 없다. 다만 main에서 같은 부하로 대조 실행은 하지 않았다. 그래서 "main에서도 같은 조건이면 실패한다"는 직접 증명은 없다.

---

## 4. 검증하지 않은 범위

- `make test-ci-postgres-short`, `make test-chain CHAIN=stablenet|arc`, `make test-execwire`, `make build-all`은 이번 지시 목록에 없어 돌리지 않았다.
- main의 `go mod tidy -diff`는 gqlgen 소스가 캐시에 없어 오프라인으로 끝나지 않았다. main이 tidy 상태가 아니었다는 판단은 review-ab.md 3절의 코드와 그래프 근거에 기댄다.
- `x/arc/ingress` 실패를 main에서 같은 부하로 재현하는 대조 실행은 하지 않았다.

---

## 5. 결론

- 빌드, vet, lint, examples, 스냅샷·골든, betterleaks는 모두 통과했다.
- 로컬 `make test-ci-short`는 `EXIT=2`다. 실패 하나는 부하에 따른 `x/arc/ingress` helper timeout으로 판단했고, 같은 패키지는 단독 3회 모두 통과했다.
- 머지 판정: **머지 가능**. 단 PR CI의 short 테스트 job이 통과해야 한다. CI에서 같은 테스트가 실패하면 부하 문제로 넘기지 말고 다시 조사한다.
