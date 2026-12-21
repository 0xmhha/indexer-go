# V2-P1-g4 검증: shutdownCoordinator

## 1. 기준

- 브랜치 `refactor/shutdown-closers`, head `3f54bdbc`에서 실행했다. 기준은 `d40188b2`(#322)다.
- 로컬 Go는 `go1.26.12 darwin/arm64`다. lint만 `GOTOOLCHAIN=go1.26.8`로 돌렸다.
- 네트워크는 `git fetch origin`과 루프백만 썼다.
- 변이는 작업 트리에서 넣었다. 변이마다 테스트 직후 `git checkout --`으로 되돌리고 `git diff --quiet`로 깨끗한지 확인했다.
- 검증이 끝난 뒤 `git status --short`는 비어 있었다(이 문서와 `review-g4.md`를 쓰기 전).

---

## 2. 게이트 실행 결과

| 명령 | 결과 |
| --- | --- |
| `go build ./...` | 통과 |
| `go vet ./...` | 통과 |
| `GOTOOLCHAIN=go1.26.8 make lint` | `0 issues.` |
| `go test -count=1 -short ./pkg/app/` | `ok`, 190.1초 |
| `go test -count=1 -v ./pkg/app -run 'Shutdown\|Release\|FailedStart\|Operations\|Observation\|ManagedFeedApp\|Runtime'` | `ok`, 26.7초. PASS 54건(최상위 25건), SKIP 5건, FAIL 0건 |
| `scripts/test-postgres.sh ./pkg/app -v -run 'Shutdown\|Release\|FailedStart\|Observation'` | `ok`, 19.5초. PASS 34건(최상위 16건), SKIP 0건, FAIL 0건 |
| `GOMAXPROCS=1 go test -race -count=3 ./pkg/app -run 'TestShutdownReleaseOrderByMode\|TestFailedStartReleaseOrder\|TestReleaseSteps'` | `ok`, 12.9초. PASS 60건, `DATA RACE` 0건 |
| `git fetch origin` 뒤 `git merge-tree --write-tree origin/main HEAD` | 트리 `673d06a3`, 충돌 없음, 종료 코드 0 |

- Pebble 실행의 SKIP 5건은 모두 PostgreSQL이 필요한 것이다.
  - `TestObservationAppMultiChainOwnedPostgresShutdown`
  - `TestObservationAppOwnedPostgresRunCancellation`
  - `TestShutdownReleaseOrderByMode/api`
  - `TestShutdownReleaseOrderByMode/execution_feed`
  - `TestFailedStartReleasesAPIProcess`
- 이 다섯은 PostgreSQL 실행에서 모두 통과했다.
- PostgreSQL 실행은 스크립트를 먼저 읽고 돌렸다. 스크립트는 이름과 라벨을 붙인 컨테이너와 볼륨을 만들고, 끝날 때 둘 다 지운다. 실행 뒤 `indexer-test-postgres` 컨테이너 0개, 테스트 라벨 볼륨 0개를 확인했다. 이미지는 로컬에 있던 `postgres:16-alpine`이다.
- `origin/main`은 `c8a8c867`(#324)다. 기준 뒤의 #323은 `pkg/storage/postgres`만, #324는 문서만 바꿨다. `pkg/app`과 겹치는 파일은 없다. 병합한 트리를 빌드하지는 않았다.

---

## 3. 변이 시험

검토자가 직접 넣은 변이다. 대상 테스트는 다음 패턴이다.
`TestShutdownReleaseOrderByMode|TestFailedStartReleaseOrder|TestFailedStartReleasesAPIProcess|TestReleaseSteps|TestOperationsShutdown|TestObservationApp|TestFailedStartReleasesRPCProxy|TestManagedFeedAppShutdownJoinsBeforeDBClose`

| 변이 | 위치 | 결과 |
| --- | --- | --- |
| X1. `client` 칸의 `opened`를 항상 참으로 | `app_shutdown.go:148` | 잡힘. 패닉(nil `client.Close`). 표만 돌리면 `TestShutdownReleaseOrderByMode/multichain`에서 패닉 |
| X2. `closeOrderBook`이 닫은 뒤 nil로 두지 않음 | `orderbook.go:59` | 잡힘. `TestShutdownReleaseOrderByMode/order_books`(두 번째 `Shutdown` 비교) |
| X3. `operations` 칸과 `detach` 칸을 맞바꿈 | `app_shutdown.go:126-132` | 잡힘. `TestReleaseStepsOrderMatchesShutdownContract`, `TestShutdownReleaseOrderByMode/recording_with_operations` |
| X4. X2에 더해 두 번째 `Shutdown` 단언을 지움 | `release_order_test.go:78-79` | 살아남음. 기대한 결과다 |
| X5. `operations` 칸의 `opened`에서 `ownObservation` 항을 지움 | `app_shutdown.go:127` | 살아남음. Pebble과 PostgreSQL(`'Shutdown\|Release\|FailedStart\|Observation\|Operations'`) 모두 통과 |
| X6. `Shutdown`이 목록을 돌기 전에 `orderBook`을 nil로 둠 | `app_shutdown.go:159` 앞 | 잡힘. `TestShutdownReleaseOrderByMode/order_books`(첫 `Shutdown` 비교) |

- X4는 닫은 뒤 nil로 두는 동작을 고정하는 것이 두 번째 `Shutdown` 단언뿐임을 보인다. 그 단언은 실제로 일한다.
- X5는 `review-g4.md` R2의 근거다. 관측만 켠 실패 시작을 고정하는 테스트가 없다.
- X1은 단언이 아니라 패닉으로 잡혔다. 표의 비교에 닿기 전에 nil 역참조가 먼저 난다.
- 구현자의 변이 4건(`progress-g4.md` 9절)은 다시 돌리지 않았다.

---

## 4. 확인하지 않은 것

- `go test -count=1 ./pkg/app/`(`-short` 없는 전체)는 다시 돌리지 않았다. 구현자 기록에는 `ok`, 322.7초가 있다.
- `-race -count=200`은 다시 돌리지 않았다. 이 단계는 새 동시성 코드를 더하지 않았다. 대신 새 테스트를 `-race -count=3`으로 돌렸다. 구현자 기록에는 세 묶음 × 200회, `DATA RACE` 0건이 있다.
- `node_feed` 칸이 열린 모드는 고정되지 않았다. 칸의 코드는 읽어서 확인했다.
- 멀티체인 자식 App의 종료 순서는 추적되지 않는다. 기존 `TestObservationAppMultiChainOwnedPostgresShutdown`이 PostgreSQL에서 자식 종료를 확인하고 통과했다.
- `origin/main`과 병합한 트리는 빌드하지 않았다. 겹치는 Go 파일이 없다.
- 실제 노드와 운영 설정으로는 돌리지 않았다.
