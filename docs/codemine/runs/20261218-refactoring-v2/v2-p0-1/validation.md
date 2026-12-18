# V2-P0-1 validation

검증서 7.1의 다섯 요소(대상, 명령, 결과 수, RED→GREEN, 검증하지 않은 범위)를 적는다.
결함 판정은 [review.md](review.md)에 있다. 이 문서는 실행 결과만 다룬다.

## 1. 대상

- 브랜치 `test/v2-safety-nets`, worktree `.claude/worktrees/agent-a0853c96c256a81a3`.
- HEAD `fecd0b6c`. 병합 기준 `b41c856c`. `origin/main`은 `7a5f64ab`(#300)다.
- 병합 트리는 `git merge-tree --write-tree origin/main HEAD`가 만든 `b36c3e3a`다.
- 로컬 Go는 `go1.26.12 darwin/arm64`다. lint만 `GOTOOLCHAIN=go1.26.8`로 돌렸다.
- Go 캐시를 쓰려고 go, git, betterleaks 명령은 샌드박스 밖에서 실행했다. 설정은 바꾸지 않았다.
- 변형 시험과 병합 트리 시험은 worktree가 아니라 `git archive`로 푼 임시 사본에서 돌렸다. worktree는 손대지 않았다.
- 네트워크는 쓰지 않았다. 피어 서버는 `127.0.0.1:0`에서만 열린다.
- 실행 날짜는 2026-12-18이다.

---

## 2. HEAD 게이트

| 명령 | 결과 | 소요 |
| --- | --- | --- |
| `go build ./...` | 통과 | 11.3초 |
| `go vet ./...` | 통과 | 1.5초 |
| `GOTOOLCHAIN=go1.26.8 make lint` | `0 issues.` | - |
| `go test -count=1` 8개 패키지 | 8개 모두 `ok` | 6분 31초 |
| `go test -count=1 ./pkg/app -run 'TestSchemaSnapshot\|TestMethodsStayServed\|TestFrontendDocuments'` | 4개 시험 PASS, 두 번 실행 | 각 1.2초, 1.7초 |
| `go test -race -count=1` 빠른 6개 패키지 | 6개 모두 `ok` | 21.6초 |
| `GOMAXPROCS=1 go test -race -count=1 -run '^TestExecutionRuntime' ./pkg/app` | `ok`, 6개 시험 PASS | 34초 |
| `git diff origin/main...HEAD -- ':!*_test.go' ':!docs' ':!**/testdata/**'` | 0줄 | - |
| `git diff b41c856c...HEAD`에서 `Ignore` 옵션 추가 | 0곳 | - |

8개 패키지별 시간이다.

| 패키지 | 결과 | 시간 |
| --- | --- | --- |
| `internal/api/etherscan` | ok | 0.6초 |
| `internal/multichain` | ok | 4.4초 |
| `internal/opsguard` | ok | 1.6초 |
| `pkg/api/jsonrpc` | ok | 2.6초 |
| `pkg/chainfeed/ethpeer` | ok | 1.6초 |
| `pkg/storage` | ok | 163.5초 |
| `pkg/storage/postgres` | ok | 2.9초 |
| `pkg/app` | ok | 387.3초 |

`-race` 6개 패키지는 `internal/api/etherscan`, `internal/multichain`, `internal/opsguard`, `pkg/api/jsonrpc`, `pkg/chainfeed/ethpeer`, `pkg/storage/postgres`다.
`pkg/storage`와 `pkg/app`은 `-race`로 돌리지 않았다.

`pkg/storage/postgres`는 DSN 없이 돌렸다. `-v`로 세면 PASS 18개, SKIP 152개다.

---

## 3. 변형 시험

모두 임시 사본에서 했다. 각 변형 뒤 파일을 되돌리고 `git show HEAD:<파일>`과 `cmp`로 같음을 확인했다.

| 변형 | 기대 | 결과 |
| --- | --- | --- |
| `pkg/api/jsonrpc/methods_scope_test.go:29`의 `t.Cleanup(server.Close)` 삭제 | goleak 실패 | 실패. `FilterManager.cleanupLoop` 고루틴을 보고한다 |
| (추가) `pkg/api/jsonrpc/server_batch_test.go:47`의 중복 정리 삭제 | 바로 아래 `defer server.Close()`가 있으니 통과 | 통과. 중복 정리라는 review.md L1의 근거다 |
| `graphql-schema-full.txt`의 `RPCProxyMetrics.activeWorkers(): Int!` 한 줄 삭제 | `TestSchemaSnapshotFullOptions` 실패 | 실패. diff에 `+RPCProxyMetrics.activeWorkers(): Int!`가 나온다 |
| `pkg/api/jsonrpc/goleak_test.go`에 `goleak.IgnoreAnyFunction(".../jsonrpc.(*FilterManager).cleanupLoop")` 추가 | 막는 장치가 있는지 확인 | 아무것도 막지 않는다. `go vet` 통과, 패키지 시험 `ok`, `golangci-lint run ./pkg/api/jsonrpc/...` `0 issues.` |

`scripts`, `.github`, `Makefile`, `tools`에서 `goleak`, `VerifyTestMain`, `Ignore*`를 찾았다. 검사하는 곳이 없다.

---

## 4. goleveldb 고루틴 확인

| 실행 | 결과 |
| --- | --- |
| `go test -count=1 ./pkg/app -run '^TestManagedRequiredStateCheckpointRestart$'` | 실패. `leveldb.(*DB).mpoolDrain`, `db_state.go:110`, `created by leveldb.openDB` (`db.go:149`) |
| 같은 시험 맨 앞에 `t.Cleanup(func() { time.Sleep(1200 * time.Millisecond) })`를 임시로 넣음 | 통과(32.4초). 되돌림 |
| `-run '^TestStateProofConfigStrictAndPreflight$'` | 실패. 같은 고루틴 1개. App을 돌리지 않는 설정 시험이다 |
| `-run '^TestManagedFeedAppCaptureProjectionRestart$'` | 실패. 같은 고루틴 2개 |
| `pkg/chainfeed/ethpeer` 시험 2개를 하나씩 | 둘 다 통과. 이 패키지 시험은 `p2p.Server`를 시작하지 않는다 |
| review.md M1의 `TestMain`을 임시로 넣고 위 두 시험을 하나씩 | 둘 다 통과(1.8초, 10.6초) |
| 같은 `TestMain`에서 `rest_test.go:91`의 정리를 지우고 `-run '^TestRESTMatchesFrontendQueries$'` | 실패. `FilterManager.cleanupLoop`, `websocket.(*Hub).Run`을 잡는다. 둘 다 되돌림 |

피어 서버를 쓰는 `pkg/app` 시험 37개는 시험 파일을 정규식으로 읽어 셌다. 호출 관계를 따라 `NewEthPeerServer`에 닿는 `Test` 함수다. 하나씩 모두 돌리지는 않았다.

---

## 5. 병합 트리

`git merge-tree --write-tree --name-only origin/main HEAD`는 종료 코드 0, 충돌 없이 `b36c3e3a`를 냈다.
`origin/main`이 8개 패키지에서 바꾼 시험 파일은 `pkg/api/jsonrpc/offset_limit_test.go`와 `pkg/app/api_offset_wiring_test.go`다.

- `offset_limit_test.go:34-36`은 `NewServer` 뒤에 `t.Cleanup(server.Close)`를 이미 건다.
- `api_offset_wiring_test.go`는 `newAuthTestApp`으로 App을 띄운다. 이 도우미가 정리한다.

| 명령(병합 트리) | 결과 |
| --- | --- |
| `go build ./...`, `go vet ./...` | 통과 |
| `go test -count=1` etherscan, multichain, opsguard, jsonrpc, ethpeer, postgres | 6개 모두 `ok` |
| `go test -count=1 ./pkg/storage` | `ok` 219.5초 |
| `go test -count=1 -v ./pkg/app -run '^(TestAPIMaxOffsetIsWiredFromConfig\|TestSchemaSnapshot\|TestSchemaSnapshotFullOptions\|TestMethodsStayServed\|TestFrontendDocuments)$'` | 5개 PASS |
| `go test -count=1 -json ./pkg/app` | `ok` 354.4초, PASS 220, SKIP 44, FAIL 0 |
| `go test -short -count=1 -json ./pkg/app` | `ok` 191.1초, PASS 204, SKIP 60, FAIL 0 |

---

## 6. 끝나는 순서 측정

`-json` 출력의 시각으로, 피어 서버 시험이 끝난 때와 패키지가 끝난 때의 차이를 측정했다. 필요한 여유는 약 0.57초다(1초 − goleak 재시도 약 0.43초).

| 실행 | 패키지 시간 | PASS / SKIP | 마지막 피어 서버 시험 | 패키지 끝까지 |
| --- | --- | --- | --- | --- |
| HEAD, 비짧은 모드 | 406.3초 | 219 / 44 | `TestManagedRequiredStateCheckpointRestart` | 81.35초 |
| HEAD, 짧은 모드 | 274.8초 | 203 / 60 | `TestStateProofConfigStrictAndPreflight` | 1.92초 |
| 병합 트리, 비짧은 모드 | 354.4초 | 220 / 44 | `TestManagedRequiredStateCheckpointRestart` | 32.57초 |
| 병합 트리, 짧은 모드 | 191.1초 | 204 / 60 | `TestManagedStateProofFailureDoesNotComplete`, `TestStateProofConfigStrictAndPreflight` | 1.12초 |

- 비짧은 모드에서 가장 늦게 끝난 시험은 `TestUnboundedQueriesUseTheIndexes`(120.7초), `TestKillAtRandomPointsRecovers`(74.7초)다. 둘 다 피어 서버를 쓰지 않는다.
- 짧은 모드에서 마지막 1.9초는 `testnet_drafts`, `token_metadata`, `userop_entrypoints`, `validate`, `window_config` 파일의 시험이 채운다.
- HEAD 측정 두 번은 다른 무거운 시험과 같은 시간에 돌았다. 병합 트리 측정은 부하가 적을 때 돌았다.
- 부하가 적은 짧은 모드에서 간격은 1.12초로 줄었다. 필요한 여유 0.57초의 약 두 배다.

---

## 7. 기존 결함 확인

| 명령 | 트리 | 결과 |
| --- | --- | --- |
| `go test -count=2 -run '^TestKnownTokenMetadataApplies$' ./pkg/storage` | `origin/main` | `panic: chains: known token 0x...0c0dE1 registered twice` |
| 같은 명령 | HEAD | 같은 panic |

---

## 8. 검증하지 않은 범위

- `make test-postgres`는 돌리지 않았다. Docker 컨테이너를 만들지 않았다. 그래서 PostgreSQL 드라이버에서 `pkg/app`이 끝나는 순서와 `pkg/storage/postgres`의 DSN 시험 152개는 이번에 확인하지 않았다.
- `make test-ci-short` 전체는 돌리지 않았다. 해당 패키지(`pkg/app`)만 `-short`로 돌렸다.
- `pkg/storage`, `pkg/app`의 `-race` 실행은 하지 않았다.
- astgraph 기준선은 다시 측정하지 않았다.
- 피어 서버 시험 37개를 하나씩 모두 돌리지는 않았다. 세 개만 돌렸다.
