# V2-P1-g3 검증: bootstrapStep 목록과 모드 runtime

## 1. 기준

- 브랜치 `refactor/bootstrap-runtimes`, head `c1cc9195`에서 실행했다. 기준은 `4a8b35fe`(#320)다.
- 로컬 Go는 `go1.26.12 darwin/arm64`다. lint만 `GOTOOLCHAIN=go1.26.8`로 돌렸다.
- 네트워크를 쓰지 않았다. 그래서 `git fetch origin`을 하지 않았다. 로컬 `origin/main`은 `4a8b35fe`(2026-12-21 15:41)다.
- 변이는 작업 트리가 아니라 그 복사본에서 넣었다. 변이마다 원본 파일을 다시 복사하고 `cmp`로 같은지 확인했다.
- 작업 트리는 검증 내내 `git status --short`가 비어 있었다.

---

## 2. 게이트 실행 결과

| 명령 | 결과 |
| --- | --- |
| `go build ./...` | 통과 |
| `go vet ./...` | 통과 |
| `GOTOOLCHAIN=go1.26.8 make lint` | `0 issues.`, 종료 코드 0 |
| `go test -count=1 -short ./pkg/app/` | `ok`, 197.0초 |
| `go test -count=1 ./pkg/app -run 'Priority\|Bootstrap\|Runtime\|Role\|ReleaseSteps\|Shutdown\|Golden'` | `ok`, 20.1초. PASS 84건(최상위 28건), SKIP 4건, FAIL 0건 |
| `scripts/test-postgres.sh ./pkg/app -v -run 'TestBootstrapSteps\|TestRunRolePriority\|TestAPIProcess\|TestRuntime\|TestSelectRuntime\|Role\|TestReleaseSteps\|Shutdown'` | `ok`, 17.9초. PASS 75건, SKIP 0건, FAIL 0건 |
| `git merge-tree --write-tree origin/main HEAD` | 트리 `3561ace4`, 충돌 없음, 종료 코드 0 |

- Pebble 실행의 SKIP 4건이다.
  - `TestBootstrapStepsAPIRole/serves`: PostgreSQL이 필요하다.
  - `TestObservationAppMultiChainOwnedPostgresShutdown`: PostgreSQL이 필요하다.
  - `TestSeedPriority3E6OptInIndexerIPC`, `TestCheckpointBootstrapToolThenExecutionPublication`: 이름이 `-run` 패턴에 걸린 opt-in 테스트다.
- API 프로세스의 전체 단계 목록은 PostgreSQL 실행에서 확인했다. `TestBootstrapStepsAPIRole/serves`가 통과했다.
- PostgreSQL 실행은 스크립트가 만든 컨테이너와 볼륨을 썼다. 끝난 뒤 `indexer-test-postgres` 컨테이너 0개, 테스트 라벨 볼륨 0개를 확인했다. 이미지는 로컬에 있던 `postgres:16-alpine`이다.
- merge-tree의 기준은 로컬 `origin/main`이다. 이 값이 브랜치의 기준과 같으므로 충돌이 없는 것은 당연하다. 원격의 최신 main과는 비교하지 못했다.

---

## 3. 변이 시험

`go test`를 각 변이마다 돌렸다. 모두 되돌렸다.

| 변이 | 위치 | 결과 |
| --- | --- | --- |
| M1. 알림 시작 조건에 `&& a.fetcher == nil`을 더한다(색인 프로세스에서만 알림 시작을 뺀다) | `app_run.go:57` | 잡힘. `-run 'Notification\|Priority\|Runtime' -short`에서 `TestMultiChainNotifications`만 실패 |
| M2a. API 노드 조건의 피연산자 순서를 바꾼다 | `app_run.go:85` | 살아남음. 두 식이 순수해서 의미가 같다 |
| M2b. API 노드 조건의 `\|\|`를 `&&`로 바꾼다 | `app_run.go:85` | 잡힘. `TestRunRolePriority`가 fetcher 없는 ingest에서 nil 역참조로 멈춘다 |
| M3. `attach_progress`를 `records` 앞으로 옮긴다 | `app_bootstrap_steps.go:144-155` | 잡힘. `TestBootstrapStepsIngestRole/ingest`, `/all` |
| M4. 이름은 두고 `client`와 `notification_chain`의 함수만 맞바꾼다 | `app_bootstrap_steps.go:131-132` | 잡힘. `-short` 전체에서 `TestBootstrapStepsIngestRole` 하나만 실패. 기능 테스트는 모두 통과 |
| M5. 부트스트랩의 `MultiChainMode` 경우와 `RoleAPI` 경우를 맞바꾼다 | `app_bootstrap_steps.go:74-81` | 살아남음. `-run 'Bootstrap\|Role\|MultiChain' -short` 통과 |
| M6. API 노드 runtime이 릴레이를 버린다(`newAPINodeRuntime(nil, ...)`만 돌려준다) | `app_run.go:86-88` | 잡힘. `TestSelectRuntimeReturnsTheModesService`, `TestRunRolePriority` 하위 4건 |
| M7. ingest runtime에 갭 복구 값을 `false`로 넘긴다 | `app_run.go:99` | 잡힘. `TestRunRolePriority`가 nil 소스 fetcher에서 패닉으로 멈춘다 |

- 살아남은 둘 중 M2a는 의미가 같은 변이다.
- M5는 검증된 설정에서는 닿지 않는다. `validate.go:258`이 멀티체인에서 `api` 역할을 거부한다(review-g3.md R3).
- M4는 단계 테스트가 이름만 보기 때문에 실패 경우의 기록으로만 잡혔다(review-g3.md R4).
- M2b와 M7은 실패 메시지가 아니라 패닉으로 잡혔다. 잡힌 것은 맞지만 어느 행이 틀렸는지는 보이지 않는다.
- 구현자의 변이 7건(`progress-g3.md` 8절)은 다시 돌리지 않았다.

---

## 4. 확인하지 않은 것

- 원격 `origin/main`과의 병합은 확인하지 못했다. 네트워크를 쓰지 않았다.
- `make test-race`와 `-race -count=200`은 다시 돌리지 않았다. 이 단계는 새 동시성 코드를 더하지 않았다. 구현자 기록에는 27개 테스트 × 200회, `DATA RACE` 0건이 있다.
- `go test -count=1 ./pkg/app/`(`-short` 없는 전체)는 다시 돌리지 않았다. 구현자 기록에는 `ok`, 333.9초가 있다.
- `TestLiveHeadLatency`는 실제 RPC가 필요해 돌리지 않았다.
- 실제 노드와 운영 설정으로는 돌리지 않았다.
