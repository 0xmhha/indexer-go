# V2-P1-c 검증

## 1. 기준

- 브랜치 `refactor/remove-pending-pool`, head `db1cb748`에서 실행했다. 기준 커밋은 `015325dc`다.
- 로컬 Go는 `go1.26.12`다. 린트만 `GOTOOLCHAIN=go1.26.8`로 돌렸다.
- 네트워크는 쓰지 않았다. 새 모듈을 받지 않았다.
- 호스트는 다른 에이전트와 공유했다. 마지막 측정 때 load average는 `9.95 10.87 10.93`이었다.

---

## 2. 게이트 결과

| 명령 | 결과 |
| --- | --- |
| `go build ./...` | 통과 |
| `go vet ./...` | 통과 |
| `GOTOOLCHAIN=go1.26.8 make lint` | `0 issues.` 병렬 실행 대기로 재시도한 일은 없었다 |
| `go test -count=1 ./pkg/api/... ./pkg/fetch/... ./internal/config/...` | 5개 패키지 모두 ok(`pkg/api`, `pkg/api/graphql`, `pkg/api/jsonrpc`, `pkg/fetch`, `internal/config`) |
| `go test -count=1 ./pkg/app/ -run 'TestSchemaSnapshot\|TestMethodsStayServed\|TestFrontendDocuments\|Config\|Golden'` | ok. PASS 22개, SKIP 1개(`TestExecutionIngressOwnerRefusesConfigRemovalBeforeRPCAndAPI`, 기존 조건부 skip). 작업 트리 변경 없음 |
| `go test -count=1 -short ./x/arc/ingress/` | `ok ... 23.730s` |
| `make test-examples` | 종료 코드 0. `examples/chainprofile/pkg/chains/projectarc` ok, `examples/receipts` ok(11.785s) |

`pkg/app` 실행에서 통과한 주요 테스트는 다음과 같다.

```text
--- PASS: TestSchemaSnapshot
--- PASS: TestSchemaSnapshotFullOptions
--- PASS: TestMethodsStayServed
--- PASS: TestFrontendDocuments
--- PASS: TestGoldenKeyspace
--- PASS: TestGoldenKeyspaceStableNet
--- PASS: TestGraphQLGolden
--- PASS: TestMultiChainConfigLoads
--- PASS: TestMultiChainConfigValidation
```

- `git diff 015325dc..HEAD -- pkg/app/testdata`는 비어 있다. `jsonrpc-methods.txt`가 바뀌지 않았다.

---

## 3. 구현자가 본 timeout 재실행

구현자는 `make test-ci-short`에서 `TestMaintenanceRecoversEachDurableBoundaryWithoutRestartingRaw` timeout 하나를 봤다(progress-c.md 6절). 이 테스트만 따로 돌렸다.

```bash
go test -count=1 -short -run '^TestMaintenanceRecoversEachDurableBoundaryWithoutRestartingRaw$' ./x/arc/ingress/
```

| 회차 | 결과 |
| --- | --- |
| 1 | `ok ... 9.468s` |
| 2 | `ok ... 9.416s` |
| 3 | `ok ... 9.677s` |
| 확인(`-v`) | `--- PASS: TestMaintenanceRecoversEachDurableBoundaryWithoutRestartingRaw (9.89s)` |

- 4회 모두 통과했다. `-short`에서 skip되지 않고 실제로 돈다.
- 패키지 전체 `-short` 실행도 통과했다(2절).
- 이 브랜치는 `x/`를 건드리지 않는다. 구현자의 timeout은 호스트 부하 탓으로 본다. 다만 `make test-ci-short` 전체를 다시 돌리지는 않았다.

---

## 4. 기준 커밋 대조

기준 `015325dc`를 `git archive`로 임시 디렉터리에 풀고 새 테스트 두 파일을 복사해 돌렸다.

| 테스트 | 기준 결과 | head 결과 |
| --- | --- | --- |
| `TestPendingTransactionFilterReturnsEmptyList` | PASS | PASS |
| `TestLegacyEventBusKeysLoadAndWarn` | FAIL(경고 없음) | PASS |
| `TestNoLegacyEventBusKeysNoWarning` | PASS | PASS |
| `TestLegacyEventBusEnvIsReported` | FAIL(경고 없음) | PASS |

- 예전 YAML 호환과 값 누출 여부는 임시 테스트로 기준과 head를 비교했다. 결과는 `review-c.md` 3절과 4절에 있다.
- 임시 디렉터리와 임시 테스트는 지웠다.

---

## 5. 변이 실험

| 변이 | 결과 |
| --- | --- |
| M1 `RemovedSection.UnmarshalYAML`이 오류 반환 | FAIL, 잡힘 |
| M2 YAML 섹션 경고 제거 | FAIL, 잡힘 |
| M3 환경 변수 경고 제거 | FAIL, 잡힘 |
| M4 환경 변수 경고에 값 포함 | ok, 살아남음(review-c.md L1) |
| M5a pending 목록 nil 반환 | ok, 살아남음. 응답이 같으므로 정상 |
| M5b pending 목록에 해시 하나 | FAIL, 잡힘 |

- 변이는 하나씩 넣고 바로 `git checkout`으로 되돌렸다. 마지막 `git status --short`는 비어 있었다.

---

## 6. 머지 시험

| 명령 | 결과 |
| --- | --- |
| `git merge-tree --write-tree origin/main HEAD` | 종료 코드 0, 트리 `93686eff62af45214e570d7c5349f79cd8ca4883`, 충돌 없음 |
| 병합 트리 복사본 `go build ./...`, `go vet ./...` | 통과 |
| 병합 트리 복사본 `go test -count=1 ./pkg/api/jsonrpc/ ./internal/config/ ./pkg/fetch/` | 3개 모두 ok |

- `origin/main`은 `402ede5a`(#304)다.

---

## 7. 돌리지 않은 것

- `make test-ci-short` 전체: 돌리지 않았다. 구현자가 돌린 결과(112개 ok, 부하성 timeout 1개)와 3절의 단독 재실행으로 갈음했다.
- `make test-ci-postgres-short`, `make test-chain`, `make test-execwire`: 돌리지 않았다. 이 변경은 저장소, 체인 코드, `execwire`를 건드리지 않는다.
- PR CI: 아직 푸시 전이라 없다.
