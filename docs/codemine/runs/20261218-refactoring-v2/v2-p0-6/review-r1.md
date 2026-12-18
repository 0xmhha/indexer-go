# V2-P0-6 후속 R1 검토

검토자는 구현자와 다른 서브에이전트다. 구현 기록을 믿지 않고 코드와 실행 결과로 확인했다.

- 브랜치: `fix/multichain-failure-status`
- 검토 전에 로컬 `main`(`2858a5b`)으로 리베이스했다. 커밋 3개가 충돌 없이 올라갔다.
- 리베이스 뒤 커밋: 시험 `5afcff6`, 수정 `b0704ea`, 문서 `e5298c2`. `progress-r1.md`는 리베이스 전 해시(`1e33703`, `7d14ad1`)를 적고 있다.
- 줄 번호는 리베이스 뒤 HEAD 기준이다. `instance.go`는 `internal/multichain/instance.go`다.

---

## 1. 결론

전체 판정은 **머지 가능**이다. R1이 지적한 세 경로(늦은 factory 실패, Stop 뒤 run 실패, Stop 중 run 실패)는 모두 닫혔다. 새 시험 세 개는 수정 전 코드에서 실패하고 수정 뒤 통과한다.

남은 경합이 하나 있다(N1). 이전 세대 run의 늦은 실패가 새 Start의 상태를 `Error`로 덮는다. `main`에도 있는 문제라 퇴행은 아니다. 운영 경로에서 일어나기도 어렵다. 다만 이 PR이 막으려는 결함과 같은 종류이고 고치는 양이 작다. 이 브랜치에 넣기를 권한다.

| 항목 | 판정 | 절 |
| --- | --- | --- |
| A. factory 실패 경로의 판단을 성공 경로와 맞춤 | OK | 3 |
| B. `fail`이 `Stopping`, `Stopped`를 덮지 않고 정책도 부르지 않음 | OK | 3 |
| C. `stopRequested` 삭제 | OK | 3 |
| D. 이전 세대 run 실패가 새 Start 상태를 덮음 (N1) | 수정 필요 (낮음, 머지 비차단, `main`에도 있음) | 4 |
| E. 실패 정책을 락 밖에서 부름, 락 순서 | OK | 5 |
| F. 호출자 ctx 취소 때 `Error` → `Stopped` 변경 | OK (수용). 버린 오류를 로그로 남기고 시험을 더하기를 권함 (낮음) | 6 |
| G. 시험의 결정성과 RED | OK | 7 |
| H. V2-P0-3 브랜치와 텍스트 충돌 | OK (충돌 없음) | 8 |
| I. 주석과 문서 | 수정 필요 (사소, 비차단) | 9 |

---

## 2. 상태 전이표

상태를 쓰는 곳을 모두 찾았다. `status` 필드에 쓰는 함수는 `setStatusLocked`(`instance.go:426-434`)와 `setErrorLocked`(`:477-482`) 두 개뿐이다. 아래 표는 그 호출 지점을 모두 담는다.

| 전이 | 쓰는 곳 | `main` | 이 브랜치 |
| --- | --- | --- | --- |
| `Registered`/`Stopped`/`Error` → `Starting` | Start (`:72-77`) | 같음 | 같음 |
| 그 밖의 상태에서 Start | Start (`:73-76`) | `ErrChainAlreadyRunning` | 같음 |
| `Starting` → `Error` (factory 없음) | Start → `fail` (`:80-83`) | 무조건 `Error` | Stop이 끼었으면 `Stopping`/`Stopped` 유지 |
| `Starting` → `Error` (factory 실패, 취소 없음) | Start (`:115-120`) | `fail`로 `Error` 뒤 정책 | 판단과 기록을 한 락에서 한 뒤 정책 |
| factory 실패, Stop 진행 중(`Stopping`) | Start (`:104-113`) | 유지, `ErrChainStopped` | 같음 |
| factory 실패, Stop이 시간 초과로 끝남(`Stopped`) | Start (`:104-113`) | **`Error` 덮음, 정책 호출** | 유지, `ErrChainStopped`, 정책 없음 |
| factory 실패, 새 Start가 `Starting`/`Syncing` | Start (`:104-113`) | **새 Start 상태를 `Error`로 덮음** | 유지(`ci.starting != starting`) |
| factory 실패, 호출자 ctx만 취소 | Start (`:108-110`) | `Error`, 정책 호출 | **`Stopped`**, `ErrChainStopped`, 정책 없음 (6절) |
| factory 성공, 취소됨 | Start (`:124-136`) | 자기 `Starting`이면 `Stopped`, 아니면 유지 | 같음 (R1이 바꾸지 않음) |
| `Starting` → `Syncing` | Start (`:137-143`) | 같음 | 같음 |
| `Syncing` → `Active` | trackMetrics (`:400-406`) | `Syncing`일 때만 | 같음 |
| `Syncing`/`Active` → `Error` (run 실패) | run → `fail` (`:379-382`, `:439-448`) | 무조건 `Error` | `Stopping`/`Stopped`면 버림 |
| run 실패, Stop이 `Stopping`으로 잡음 | `fail` (`:441-444`) | **`Error` 덮음, 정책 호출** | 유지, 정책 없음 |
| run 실패, Stop이 시간 초과로 끝남 | `fail` (`:441-444`) | **`Error` 덮음, 정책 호출** | 유지, 정책 없음 |
| 이전 세대 run 실패, 새 Start가 진행 중 | `fail` (`:439-448`) | `Error` 덮음, 정책 호출 | **같음 (N1, 4절)** |
| `Stopped`/`Stopping` 외 → `Stopping` | Stop (`:165-170`) | 같음 | 같음 |
| `Stopping` → `Stopped` (시작 대기 시간 초과) | Stop (`:186-190`) | 같음 | 같음 |
| `Stopping` → `Stopped` (정상, 실행 대기 시간 초과) | Stop (`:220`) | 같음 | 같음 |

상태별로 다시 보면 이렇다.

- `Stopping`에서 나가는 곳은 Stop의 `:189`, `:220`뿐이다. 이 브랜치에서는 실패 경로가 `Stopping`을 바꾸지 않는다.
- `Stopped`에서 나가는 곳은 Start의 `:77`뿐이다. 실패 경로는 `Stopped`를 바꾸지 않는다. 예외는 Start가 이미 `Starting`으로 바꾼 뒤의 N1이다.
- `Error`에서 나가는 곳은 Start(`:77`)와 Stop(`:170`)이다. 바뀌지 않았다.
- `Starting`에서 나가는 곳은 같은 Start(`:109`, `:116`, `:131`, `:140`), Stop(`:170`), 그리고 N1의 이전 세대 `fail`이다.
- `Syncing`, `Active`에서 나가는 곳은 trackMetrics(`:404`), Stop(`:170`), `fail`(`:445`)이다. 이전 세대 `fail`이 여기도 덮는다(N1).

---

## 3. 수정 항목 (A, B, C)

### A. factory 실패 경로 (OK)

- 실패 경로가 성공 경로와 같은 판단을 한다. 조건은 `runCtx.Err() != nil || ci.status != StatusStarting || ci.starting != starting`이다(`instance.go:104`).
- 성공 경로(`:124`)는 `ci.status == StatusStopping`만 본다. 두 조건은 글자가 다르지만 성공 경로에서 덮지 않는 이유가 같다. 성공 경로는 `Stopped`나 새 세대를 만나도 `runCtx.Err()`가 먼저 참이다. Stop은 `Stopped`를 쓰기 전에 항상 `cancel()`을 부르기 때문이다(`:177-179`).
- 실패 경로가 `Stopped`로 바꾸는 것은 자기 `Starting`일 때뿐이다(`:108-110`). Stop이 진행 중이면 상태가 `Stopping`이라 건너뛴다. 그래서 진행 중인 Stop의 뒤에 새 Start가 끼지 않는다. D1 수정의 규칙과 같다.
- 판단과 기록이 한 락 안에 있다(`:103`, `:116-117`). `main`은 `stopRequested()`로 읽은 뒤 락을 풀고 `fail`에서 다시 잡았다. 그 사이에 Stop이 끼는 창이 이제 없다.
- 반환값: 정지된 시작은 `ErrChainStopped`(`:113`, `finishStoppedStart` `:155-161`)다. 진짜 실패는 `ErrSourceInitFailed`로 감싼 오류(`:102`, `:120`)다.

### B. `fail` (OK)

- `fail`은 락 안에서 상태를 보고 `Stopping`, `Stopped`면 아무것도 쓰지 않고 돌아간다(`:440-444`).
- 아니면 같은 락 안에서 `lastError`, `lastErrorAt`, `Error`를 쓴다(`:445`). 락을 푼 뒤 `notifyFailure`가 정책을 부른다(`:446-447`, `:452-460`).
- 운영 중 진짜 실패를 잃지 않는지 확인했다. 실행 중인 체인의 상태는 `Syncing`이나 `Active`다. 이 상태를 `Stopping`, `Stopped`로 바꾸는 것은 Stop뿐이다. 그래서 Stop이 없으면 run 실패는 항상 기록되고 정책이 불린다. `TestFailurePolicySeesRunFailures`(`failure_policy_test.go:76`)가 이 경로를 확인한다.
- Stop과 경합하는 진짜 실패는 버린다. 버리는 창은 Stop이 `Stopping`을 쓴 뒤(`:170`) `cancel()`(`:178`) 전까지 늘었다. `cancel()` 뒤의 실패는 `main`에서도 run의 `ctx.Err()` 검사(`:379`)가 버렸다. 그러니 "Stop이 이긴다"는 규칙이 이제 한 가지로 맞는다.
  이 창에서 용량이나 저장소 실패가 나면 halt 잠금(`pkg/app/operations.go:130-140`)을 쓰지 않는다. 운영에서 실행 중인 체인을 멈추는 것은 프로세스 종료의 `Manager.Stop`(`manager.go:117-144`)뿐이다. 같은 실패는 다음 시작에서 다시 나고 그때 잠금이 쓰인다. 수용한다.
- run이 버린 실패도 `"indexer error"` 로그(`:380`)는 남는다. 원인을 잃지 않는다.

### C. `stopRequested` 삭제 (OK)

- `stopRequested`를 쓰던 곳은 factory 실패 경로 한 곳이었다. 이제 쓰는 곳이 없다. `grep`으로 확인했다.
- `setError`(`:470-474`)는 이제 시험(`manager_test.go:490`, `:530`, `restart_test.go:28`, `instance_test.go:415`, `:439`)만 쓴다. `make lint`가 0건이라 `unused`에는 걸리지 않는다. 범위 밖이다.

---

## 4. N1: 이전 세대 run의 늦은 실패가 새 Start의 상태를 덮는다

**판정: 수정 필요 (낮음, 머지 비차단, `main`에도 있음).**

### 경로

1. run A가 자기 오류로 끝난다. `ctx.Err() == nil`을 통과하고 `"indexer error"`를 로그한다(`instance.go:379-380`). 아직 `fail`의 락을 잡지 않았다.
2. Stop의 ctx가 이미 끝나 있다. Stop은 `Stopping`, `cancel()`, 실행 대기 시간 초과를 거쳐 `Stopped`를 쓴다(`:170`, `:178`, `:213-220`).
3. 새 Start B가 들어와 `Starting`을 거쳐 `Syncing`이 된다(`:77`, `:140`).
4. run A가 `fail`의 락을 잡는다. 상태가 `Syncing`이라 `Stopping`/`Stopped` 검사(`:441`)를 통과한다. B의 상태를 `Error`로 덮고 정책을 부른다(`:445-447`).

결과는 이렇다. B는 돌고 있는데 상태는 `Error`이고 `lastError`는 A의 오류다. 정책이 A의 실패로 불린다. 정책이 참을 돌려주면 `restartSuppressed`가 B에 남는다.
재시작 모니터는 `AutoRestartDelay` 뒤 B를 `Error` 체인으로 보고 멈췄다 다시 시작한다(`manager.go:313-337`).
4번이 B의 factory 도중이면 `Starting`이 `Error`가 된다. 이때 B의 factory가 성공하면 `:124` 검사를 지나 `Syncing`으로 덮어 상태는 돌아온다. 하지만 `lastError`와 정책 호출은 남는다. B의 factory가 실패하면 `:104`의 `ci.status != StatusStarting` 때문에 B의 진짜 오류를 버리고 `Error`가 남는다.

### 재현

커밋하지 않은 시험으로 확인했다. `$TMPDIR` 아래 임시 worktree(HEAD `e5298c2`)에 넣고 돌린 뒤 worktree를 지웠다. 순서는 `zap.Hooks`와 채널로만 고정했다.

- A의 `"indexer error"` 훅에서 멈춘다 → `ci.Stop(cancelledContext())` → `Stopped` 확인 → `ci.Start` → `Syncing` 확인 → 훅을 푼다 → A의 `"indexer stopped"`를 기다린다.
- 결과(수정 뒤 코드, `-race -count=20`): 20회 모두 실패. `status=error policyCalls=1 lastErrorSet=true`. 데이터 레이스 보고는 0건이다.
- 수정 전 코드에서도 같은 결과로 실패했다. 그래서 퇴행이 아니다.

### 운영에서 일어날 가능성

낮다. 1번과 4번 사이의 창은 로그 한 줄이다. 그 창 안에 Stop이 시간 초과로 끝나고 새 Start가 들어와야 한다.
운영에서 Stop 뒤에 Start를 부르는 것은 재시작 모니터뿐이다(`manager.go:330-337`). 모니터는 `Error` 체인만 다시 시작하고, `Manager.Stop` 뒤에는 `m.ctx`가 취소되어 새 Start가 `Syncing`까지 가지 못한다.
남는 경로는 `Manager.Stop`이 모니터를 join하기 전에 모니터가 `Start(m.ctx)`를 막 시작한 경우다(V2-P0-6 review D1과 같은 경로). 이때 B는 `Starting`에서 A의 실패를 맞고 `Error`로 남으며, `Manager.Stop`이 끝난 뒤에 정책이 불린다.

### 고치는 방법 (제안, 실행해 보지 않음)

- run이 자기 `ctx`를 `fail`에 넘긴다. `fail`은 락 안에서 `ctx.Err() != nil`이면 버린다.
- 근거: 실행 중인 run의 다음 세대 Start는 Stop을 거쳐야만 들어온다. Stop은 `Stopped`를 쓰기 전에 그 run의 `cancel()`을 부른다(`:178`). 그래서 새 세대가 시작된 뒤의 이전 세대 `fail`은 항상 취소된 ctx를 본다.
- factory 없는 경로(`:82`)는 ctx가 없으므로 지금처럼 상태만 본다.
- RED 시험: 위 재현을 시험으로 남긴다. 기대값은 B가 `Syncing`, `lastError` 없음, 정책 호출 0회다.

---

## 5. 실패 정책을 락 밖에서 부름 (E, OK)

- `notifyFailure`는 `statusMu` 없이 정책을 부른다(`instance.go:452-455`). 정책이 참이면 락을 짧게 잡아 `restartSuppressed`만 쓴다(`:456-458`). `fail`(`:446-447`)과 factory 실패 경로(`:117-119`) 모두 락을 푼 뒤 부른다.
- 운영 정책은 `App.chainFailure`다(`pkg/app/app.go:581`, `pkg/app/operations.go:116-126`). `opsguard.Classify`(`internal/opsguard/halt.go:75-98`)는 순수 함수다. `latchFailure`는 파일을 쓴다. `haltProcess`는 `haltMu`를 짧게 잡고 `App.Run`의 ctx를 취소한다(`operations.go:104-111`).
- 락 순서 순환이 없다. `statusMu`를 잡은 채 정책을 부르는 곳이 없고, 정책은 `statusMu`를 잡지 않는다. `haltMu`를 잡은 채 `statusMu`를 기다리는 곳도 없다.
  ctx 취소는 자식 ctx의 내부 락만 잡는다. `context.AfterFunc` 콜백은 새 고루틴에서 돈다.
- 재시작 모니터(`manager.go:312-347`)는 `statusMu.RLock`을 읽기에만 쓰고 푼 뒤 Stop과 Start를 부른다. `Manager.mu`는 체인 조작 중에 잡혀 있지 않다(`manager.go:118-124`).
- 정책이 끝나기 전 Stop이 오는 경우:
  - run 경로: Stop은 `runningWg.Wait`에서 정책이 끝나길 기다린다. 정책이 Stop을 기다리지 않으므로 교착이 없다.
  - factory 경로: Stop은 `starting`이 닫히길 기다린다(`:183-191`). `starting`은 Start가 정책을 부르고 돌아갈 때 닫힌다(`:93`). 역시 교착이 없다.
  - `haltProcess`가 `App.Run`을 끝내 `Manager.Stop`이 불려도 순서는 같다. 정책은 취소만 하고 바로 돌아간다.
- 정책 호출 전에 상태를 먼저 쓴다. 재시작 모니터가 그 사이에 `Error`를 봐도 `lastErrorAt`이 같은 락에서 함께 쓰였다. 그래서 `AutoRestartDelay`(`config.go:124-125`에서 0 이하를 30초로 바꿈) 동안 기다린다. 정책이 `restartSuppressed`를 쓰기 전에 모니터가 재시작하는 창은 없다.
- 남는 제약(범위 밖, `main`과 같음): 정책이 그 체인의 `Stop`을 동기로 부르면 교착한다. run 경로는 자기 `runningWg`를, factory 경로는 자기 `starting`을 기다리게 된다. `FailurePolicy` 주석(`manager.go:33-36`)은 "promptly"만 적는다. Stop을 부르지 말라는 한 줄을 더하면 좋다.

---

## 6. 호출자 ctx 취소 때 `Error` → `Stopped` (F)

**판정: OK (수용). 버린 오류의 로그와 시험은 더하기를 권한다 (낮음).**

### 무엇이 바뀌었나

factory가 오류를 낼 때 `runCtx`가 취소되어 있고 Stop이 없으면, `main`은 `Error`를 기록하고 정책을 불렀다. 이 브랜치는 `Stopped`로 바꾸고 `ErrChainStopped`를 돌려준다(`instance.go:104-113`). factory가 성공했을 때의 동작(`:124-136`)과 이제 같다.

`runCtx`는 `Start`가 받은 ctx의 자식이다(`:88`). 취소되는 경우는 Stop의 `cancel()`과 부모 ctx 취소 두 가지다. factory 안에서 만든 자식 ctx의 시간 초과는 `runCtx`를 취소하지 않는다. 그래서 RPC 시간 초과 같은 내부 실패는 그대로 `Error`다.

### 누가 이 차이를 보나

| 관찰자 | 위치 | 차이 |
| --- | --- | --- |
| `GET /chains` | `pkg/api/chains.go:274-284` (`ChainInfo.Status`) | `"error"` → `"stopped"` |
| 체인별 라우트 | `pkg/api/chains.go:168-178` | 없음. 둘 다 인덱서가 없어 503 |
| 헬스 | `instance.go:287-343`, `health.go:68-93` | `Status`가 바뀌고 `LastError`, `LastErrorTime`이 비어 있다. `IsHealthy`는 둘 다 거짓 |
| 메트릭 | `GetMetrics` (`instance.go:346-355`), `ActiveChainCount` (`manager.go:290-292`) | 없음. 상태를 담지 않거나 둘 다 세지 않는다 |
| 재시작 모니터 | `manager.go:313` (`ListByStatus(StatusError)`) | `Stopped`는 다시 시작하지 않는다. 그러나 아래 이유로 실제 결정은 같다 |
| 실패 정책, halt 잠금 | `pkg/app/operations.go:116-140` | 정책을 부르지 않는다 |
| 프로세스 종료 코드 | `pkg/app/app.go:1134-1143`, `:1159-1167` | 없음. `Manager.Start`는 체인별 오류를 로그만 한다(`manager.go:92-97`) |
| 시험 | `TestChainInstanceFactoryError` (`indexer_test.go:99`), `TestChainInstance_StartWithoutFactory` (`instance_test.go:160`) | 없음. 둘 다 취소되지 않은 ctx를 쓴다 |

### 다른 이유로 부모 ctx가 취소된 실패가 `Stopped`로 가려지나

가려질 수 있다. 하지만 수용할 만하다. 근거는 이렇다.

- 운영에서 체인의 부모 ctx는 `App.Run`의 ctx다(`app.go:1114`, `:1162`). 재시작 모니터는 그 자식인 `m.ctx`를 쓴다(`manager.go:73`, `:337`). 이 ctx가 취소되는 경우는 SIGTERM이나 halt(`operations.go:104-111`)다. 즉 프로세스가 끝나는 중이다.
- 같은 취소에서 실행 중인 체인의 run은 `ctx.Err() != nil`이라 `fail`을 부르지 않는다(`instance.go:379`). `main`에서도 그랬다. factory 경로만 `Error`를 쓰던 비대칭이 없어졌다.
- 재시작 모니터도 같은 ctx로 끝난다(`manager.go:303-304`). 모니터가 끝나기 직전에 부른 `Start(m.ctx)`도 취소된 시작이 된다. 그래서 재시작 결정은 실제로 바뀌지 않는다.
- halt가 원인이면 처음 실패한 체인이 이미 잠금을 썼다(`operations.go:121-123`). `main`은 나머지 체인의 factory 실패까지 정책에 넘겼다. 잠금은 첫 원인을 지키므로 결과는 같고, 중복 호출만 사라졌다.

남는 손실은 이렇다.

- 취소와 같은 때에 진짜 factory 오류(예: PostgreSQL 디스크 가득 참)가 나면 그 오류를 어디에도 남기지 않는다. 상태, `lastError`, 정책, 로그 모두에 없다. `finishStoppedStart`(`:159`)는 오류 없이 "chain instance stopped while starting"만 남긴다. `Manager.Start`의 로그(`manager.go:93-96`)도 `ErrChainStopped`만 보인다. `main`에서는 이 로그에 원래 오류가 찍혔다.
  - 제안: 정지된 시작 분기(`:104-113`)에서 버리는 오류를 `zap.Error(err)`로 한 번 남긴다. run 경로가 버리기 전에 `"indexer error"`를 남기는 것(`:380`)과 맞춘다.
- 바뀐 동작을 고정하는 시험이 없다. `TestCallerCancelDuringStartWithoutStopLeavesStopped`(`instance_lifecycle_test.go:250`)는 factory 성공만 본다. factory가 오류를 내는 같은 시나리오를 더하면 좋다. 기대값은 `ErrChainStopped`, `Stopped`, 정책 호출 0회, 다음 Start 성공이다.

---

## 7. 시험의 결정성과 RED (G, OK)

`instance_failure_status_test.go`의 세 시험은 `time.Sleep`이나 `require.Never`를 쓰지 않는다. 순서는 채널, `zap.Hooks`, 이미 취소된 ctx로 고정한다.

- `TestFactoryFailureAfterStopKeepsStopped`(`:53`): factory를 `release` 채널로 막는다. 취소된 ctx의 Stop(`:67`)은 `starting`이 아직 열려 있으므로 반드시 시간 초과 분기(`instance.go:186-190`)로 간다.
- `TestRunFailureAfterStopKeepsStopped`(`:78`): `"indexer error"` 훅(`:86`)이 run 고루틴 안에서 Stop을 부른다. run이 `runningWg.Done`을 하지 않았으므로 Stop은 반드시 시간 초과 분기(`instance.go:213-220`)로 가서 `Stopped`를 쓴다. 그 뒤 run이 `fail`에 들어간다.
- `TestRunFailureDuringStopKeepsStopping`(`:107`): run은 `"indexer error"` 훅에서 Stop의 `"stopping chain instance"` 로그를 기다린다(`:116`, `:120`). 이 로그는 `Stopping`을 쓴 뒤(`instance.go:170`, `:174`)에 나온다. `"indexer stopped"` 훅(`:124`)의 상태 읽기는 `runningWg.Done` 전이라 Stop이 아직 `Stopped`를 쓰지 못했다.
- 훅 안에서 다시 로그를 남겨도 같은 `sync.Once`에 다시 들어가지 않는다. 메시지가 다르기 때문이다. `discardCore`(`instance_lifecycle_test.go:117-120`)는 락이 없는 `io.Discard` 싱크다.

수정 전 코드에서 실패하는지 확인했다. `$TMPDIR` 아래 임시 worktree에서 수정 커밋 `b0704ea`의 패치를 거꾸로 적용했다(`git apply -R`).
그 결과 `instance.go`가 시험 커밋 `5afcff6`의 판과 같아진 것을 `diff`로 확인했다. 확인 뒤 worktree를 지웠다.

| 시험 | 수정 전 결과 | 수정 뒤 결과 |
| --- | --- | --- |
| `TestFactoryFailureAfterStopKeepsStopped` | FAIL `expected: "chain was stopped while starting"`, `in chain: "chain factory-fail: failed to initialize block source: failure racing a stop"` | PASS |
| `TestRunFailureAfterStopKeepsStopped` | FAIL `expected: "stopped"`, `actual: "error"` | PASS |
| `TestRunFailureDuringStopKeepsStopping` | FAIL `expected: "stopping"`, `actual: "error"`, `the failure replaced Stopping` | PASS |

`git revert --no-commit`은 저장소 훅이 막아서 쓰지 않았다. `git apply -R`은 같은 결과를 커밋 없이 만든다.

---

## 8. V2-P0-3 브랜치와의 충돌 (H, OK)

`fix/api-scopes-and-ssrf`는 `internal/multichain/instance.go`에서 두 곳만 바꾼다. import 블록에 `internal/urlredact`를 더하고, `:96`의 `zap.String("rpc", ...)`를 `urlredact.URL(...)`로 감싼다.
이 브랜치의 첫 변경 줄은 `:102`다. 그 사이에 바뀌지 않은 줄이 다섯 줄(`:97-101`) 있다. 그래서 텍스트 충돌이 없다.

`git merge-tree --write-tree fix/api-scopes-and-ssrf fix/multichain-failure-status`가 충돌 없이 종료 코드 0으로 끝났다. 합친 트리의 `instance.go`에는 두 변경이 모두 들어 있다. 두 브랜치의 기준은 같은 `main`(`2858a5b`)이다. 어느 쪽을 먼저 머지해도 나머지는 충돌 없이 리베이스된다.

---

## 9. 주석과 문서 (I, 수정 필요, 사소)

- `FailurePolicy` 주석(`manager.go:33-36`)은 "is told of each chain failure as it happens"라고 쓴다. 이제 Stop과 경합하는 실패와 취소된 시작의 실패는 알리지 않는다. 한 줄로 고치면 정책 작성자가 잠금을 기대하지 않는다.
- `finishStoppedStart` 주석(`instance.go:153-154`)은 "a start that a Stop cancelled"라고 쓴다. 호출자 ctx 취소와 새 Start로 대체된 경우도 이 함수로 끝난다.
- `fail` 주석(`:436-438`)은 Stop이 잡은 체인만 말한다. N1을 고치면 "취소된 세대"도 적어야 한다.
- `progress-r1.md`의 커밋 해시는 리베이스 전 값이다. 머지 직전에 맞추면 된다.
- 범위 밖: `setErrorLocked`(`:477-482`)는 `status`를 직접 써서 `"status changed"` 로그를 남기지 않는다. `main`의 `setError`와 같다.
