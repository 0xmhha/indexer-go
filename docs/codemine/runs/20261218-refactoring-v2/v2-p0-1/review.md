# V2-P0-1 review

검토 대상은 브랜치 `test/v2-safety-nets`다. 검토한 HEAD는 `fecd0b6c`이고, 병합 기준은 `b41c856c`다.
`origin/main`은 `7a5f64ab`(#300)다. 줄 번호는 HEAD 기준이다.
구현 보고(`progress.md`)는 믿지 않았다. `git diff b41c856c...HEAD` 전체와 관련 코드를 직접 읽었다.
실행 결과와 명령은 [validation.md](validation.md)에 있다.

## 1. 결론

판정은 **수정 필요**다. 고칠 것은 시험 파일 하나(`pkg/app/goleak_test.go`)다.

| 항목 | 판정 |
| --- | --- |
| 제품 코드 diff | OK. 0줄이다. 시험 전용 도우미도 `_test.go` 안에 있다 |
| 무시 옵션 | OK. 이 브랜치가 넣은 `Ignore*` 옵션은 0개다 |
| 정리 코드(cleanup)의 대상 | OK. 모두 시험이 직접 만든 객체를 닫는다. 두 번 닫아도 안전하다 |
| 정리 코드가 제품 누수를 가리는지 | OK. 제품 경로는 스스로 닫는다(3장). 다만 L2 참고 |
| goleveldb 고루틴 | **수정 필요(M1)**. 라이브러리 동작이다. 시험 하나가 아니라 피어 서버를 쓰는 시험 전부에서 `-run`으로 골라 돌리면 거짓 실패가 난다 |
| 전체 옵션 스키마 스냅샷 | OK. 결정적이고, 기존 스냅샷의 상위 집합이다 |
| `pkg/storage -count=3` panic | 기존 결함이다. `origin/main`에서도 같다 |
| `origin/main`과 병합 | 충돌 없음. 병합 트리에서 8개 패키지 시험이 통과한다(validation.md 5장) |

---

## 2. 발견 사항

### M1. 피어 서버를 쓰는 시험을 골라 돌리면 goleak이 거짓으로 실패한다

구현자는 `TestManagedRequiredStateCheckpointRestart` 하나의 문제로 적었다. 실제로는 범위가 더 넓다.

- 시험용 피어 서버(`testchain.NewEthPeerServer`)를 쓰는 `pkg/app` 시험은 37개다. 정규식으로 호출 관계를 따라 센 값이다.
- 세 개를 하나씩 돌려 모두 같은 고루틴으로 실패하는 것을 확인했다.
  `TestManagedRequiredStateCheckpointRestart`, `TestStateProofConfigStrictAndPreflight`, `TestManagedFeedAppCaptureProjectionRestart`다.
- `TestStateProofConfigStrictAndPreflight`는 App을 돌리지 않고 설정만 검사한다. 그래도 실패한다. 시험 쪽 피어 서버만으로 생긴다는 뜻이다.
- `TestManagedFeedAppCaptureProjectionRestart`에서는 같은 고루틴이 두 개 남는다. 시험 피어 서버와 App의 피어 클라이언트가 하나씩 남긴다.

원인과 분류는 4장에 있다. 요약하면 라이브러리가 `Close` 뒤 최대 1초 동안 고루틴을 남긴다.
goleak의 기본 재시도는 약 0.43초만 기다린다. 피어 서버를 닫은 시험이 패키지의 마지막 시험이면 실패한다.

지금 CI는 깨지지 않는다(5장). 그래도 수정이 필요한 이유는 두 가지다.

1. 저장소 규칙은 새 동시성 코드에 대상 시험만 `-run`으로 골라 `-race -count=200`을 돌리게 한다. feed 시험이 대상이면 이 게이트가 항상 실패한다.
2. PR 기본 경로인 짧은 모드에서 마지막 피어 서버 시험과 패키지 끝 사이는 1.12초였다(병합 트리, 부하가 적을 때). 필요한 여유 0.57초의 약 두 배뿐이다. 뒤 파일의 시험을 옮기거나 지우면 더 줄어든다.

권장 수정은 `pkg/app/goleak_test.go`의 `TestMain`을 바꾸는 것이다. 무시 옵션 없이 정해진 시간만 더 기다린다.

```go
// leakSettle bounds the wait for goroutines that end shortly after their
// owner closed them: goleveldb's mpoolDrain (go-ethereum's in-memory p2p node
// database) waits up to one second after Close.
const leakSettle = 2 * time.Second

// TestMain fails the package's tests when a goroutine outlives them.
func TestMain(m *testing.M) {
	code := m.Run()
	if code == 0 {
		deadline := time.Now().Add(leakSettle)
		err := goleak.Find()
		for err != nil && time.Now().Before(deadline) {
			time.Sleep(100 * time.Millisecond)
			err = goleak.Find()
		}
		if err != nil {
			fmt.Fprintf(os.Stderr, "goleak: %v\n", err)
			code = 1
		}
	}
	os.Exit(code)
}
```

이 코드를 임시로 넣어 확인했다(validation.md 4장). 위 세 시험이 하나씩 돌아도 통과한다.
`rest_test.go`의 정리 코드를 지우면 여전히 `FilterManager.cleanupLoop`과 `websocket.(*Hub).Run`을 잡아 실패한다.

단점도 있다.

- 실제 누수가 있으면 실패하기까지 최대 2초가 더 걸린다. 통과하는 실행에는 비용이 없다.
- 한 줄짜리 공통 패턴에서 벗어난다. 이유를 주석에 남겨야 한다.
- 다른 방법은 `goleak.IgnoreTopFunction("github.com/syndtr/goleveldb/leveldb.(*DB).mpoolDrain")`이다. 한 줄이지만 "무시 옵션 0개" 원칙을 깬다.
  닫지 않은 노드 DB는 `mpoolDrain` 말고도 `tCompaction`, `mCompaction`, p2p 루프를 남기므로 잡히기는 한다. 그래도 위 방법을 권한다.

### L1. jsonrpc에 중복 정리 코드가 15곳 있다

84곳 중 15곳은 바로 옆 줄에 이미 `defer x.Close()`나 `t.Cleanup(fm.Close)`가 있었다. 누수를 고친 곳이 아니라 같은 객체를 두 번 닫는 줄이다.

- `pkg/api/jsonrpc/execution_snapshot_test.go:38`, `:66`
- `pkg/api/jsonrpc/filter_manager_id_test.go:21`
- `pkg/api/jsonrpc/filter_manager_race_test.go:23`, `:42`
- `pkg/api/jsonrpc/filter_race_test.go:65`
- `pkg/api/jsonrpc/methods_extended_test.go:936`, `:955`, `:971`, `:985`
- `pkg/api/jsonrpc/pending_pool_test.go:193`, `:247`
- `pkg/api/jsonrpc/server_batch_test.go:47`, `:90`, `:104`

두 번 닫아도 안전하다(3.1). `server_batch_test.go:47`을 지워도 goleak이 통과하는 것을 확인했다. 지우기를 권한다. 머지를 막지는 않는다.

### L2. `newLifecycleIndexer`의 정리 코드가 앞으로의 제품 누수를 가릴 수 있다

`internal/multichain/instance_lifecycle_test.go:44`가 모든 시험 인덱서의 이벤트 버스를 시험 끝에 멈춘다.

- 이 줄을 빼고 돌리면 지금은 `TestStartDuringCancelledStartTailIsRefused` 하나만 버스 고루틴 1개를 남긴다.
  남는 것은 `second`다. 이 시험은 팩토리 호출이 한 번뿐임을 단언한다(`:169`). 그러니 `second`는 제품 코드에 넘어간 적이 없다. 시험 누수가 맞다.
- 그러나 정리 코드가 모든 인덱서에 걸려 있다. 나중에 `ChainInstance.Stop`이 인덱서를 닫지 않게 바뀌어도 goleak은 잡지 못한다.
  `closes` 수를 단언하는 시험만 잡는다.
- 권장: 정리를 `second`처럼 제품에 넘기지 않는 인덱서에만 건다. 또는 정리에서 `closes`가 0이면 `Stop`만 하고 기록을 남긴다.

### L3. progress.md의 기록이 현재 HEAD와 다르다

- multichain 처음 결과를 "고루틴 3개"로 적었다. 현재 HEAD에서 정리 줄을 빼면 1개다. 리베이스 전 상태였을 수 있다. 확인하지 못했다.
- goleveldb 절은 "근본 원인을 확인하지 못했다"고 적었다. 4장의 원인으로 바꾸고, 영향 범위를 시험 하나가 아니라 피어 서버 시험 전체로 고쳐야 한다.
- plan 3.1 GREEN은 `-race` 실행 한 번을 요구한다. progress.md에 `-race` 기록이 없다. 이번 검증에서 빠른 6개 패키지만 `-race`로 돌렸다.
- checklist.md의 항목이 모두 `[ ]`로 남아 있다.

### I1. 참고 사항

- 무시 옵션이 없다는 것을 지키는 장치가 없다. lint, vet, 시험 모두 무시 옵션을 넣어도 통과한다(validation.md 3장의 세 번째 변형). Phase 1의 경계 검사에 넣을지 판단이 필요하다.
- `pkg/storage/postgres`의 goleak은 DSN이 없으면 18개 시험만 덮는다. 152개는 Skip이다. `make test-postgres`는 이번에 돌리지 않았다.
- 전체 옵션 스냅샷은 기존 스냅샷의 1,259줄을 모두 다시 담는다. 핵심 스키마가 바뀌면 두 파일을 함께 갱신해야 한다. `-update` 한 번으로 둘 다 바뀌므로 비용은 작다.

---

## 3. 정리 코드 검토

### 3.1 닫는 대상과 두 번 닫기

| 대상 | 닫는 함수 | 두 번 닫아도 되는가 |
| --- | --- | --- |
| `jsonrpc.Server` | `Close`(`pkg/api/jsonrpc/server.go:33`)가 `Handler.Close`를 부른다 | 된다 |
| `jsonrpc.Handler` | `Close`(`methods.go:91-95`)가 `FilterManager.Close`를 부른다 | 된다 |
| `jsonrpc.FilterManager` | `Close`(`filter_manager.go:342-348`)는 `cancel()` 뒤 `<-cleanupDone`을 기다린다 | 된다. `cleanupLoop`이 끝날 때 `cleanupDone`을 닫으므로 두 번째 호출은 바로 돌아온다 |
| `events.EventBus` | `Stop`(`pkg/events/bus.go:369-374`)은 `cancel()` 뒤 `<-eb.done`을 기다린다 | 된다. `Run`이 돌고 있어야 한다. `newLifecycleIndexer`가 `go bus.Run()`을 먼저 부른다 |
| `api.Server` | `Stop`(`pkg/api/server.go:496-514`) | `rest_test.go:91`에서 한 번만 부른다 |

jsonrpc의 84곳은 모두 시험이 `NewServer`, `NewHandler`, `NewFilterManager`로 직접 만든 객체다.
`t.Cleanup(x.Close)`은 등록할 때 수신자를 묶는다. 변수를 다시 대입해도 원래 객체를 닫는다.

### 3.2 제품 경로가 스스로 닫는가

- `api.Server`는 JSON-RPC 서버를 `pkg/api/server.go:370`에서 만든다. `stopBackground`(`:520-542`)가 `rpcServer.Close()`(`:524-526`)와 `chainRoutes.close()`(`:527-529`)를 부른다.
- 체인별 핸들러는 `pkg/api/chains.go:246`에서 JSON-RPC 서버를 만든다. 저장소가 바뀌면 옛 핸들러를 `old.stop()`(`:191`)으로 닫는다. 종료 때 `close`(`:268-275`)가 모두 닫는다. `stop`(`:93-104`)이 `h.rpc.Close()`를 부른다.
- 제품 코드에서 `NewFilterManager`를 부르는 곳은 `NewHandler`(`methods.go:39`)뿐이다. `NewServer`를 부르는 곳은 위 두 곳뿐이다.
- multichain은 `Manager.Stop`(`internal/multichain/manager.go:119-160`)이 체인마다 `instance.Stop`을 부른다. `ChainInstance.Stop`(`instance.go:169-226`)이 인덱서를 닫는다. 시간이 넘으면 파이프라인이 끝난 뒤 닫는다(`:221`).
- App은 종료 단계에서 이벤트 버스를 멈춘다(`pkg/app/app.go:1308-1312`의 `stepEventBus`).
- opsguard 변경은 시험 탐침만 바꿨다. 제품 `Monitor`는 막힌 탐침을 기다리지 않도록 설계돼 있다(`internal/opsguard/monitor.go:120-121`, `:150-153`). 결과 채널이 버퍼 1이라 끝난 탐침은 빠져나간다(`:176`). 시험 탐침이 빈 채널에서 영원히 기다린 것이 원인이었다. 시험 쪽 수정이 맞다.

---

## 4. goleveldb 고루틴의 원인과 분류

분류는 **라이브러리 동작**이다. 제품 누수도, 시험 누수도 아니다. 노드 DB는 제대로 닫힌다.
닫힌 뒤 `mpoolDrain` 고루틴이 최대 1초 남는다. goleak이 그보다 짧게 기다려서 걸린다.

### 누가 열고 누가 닫는가

1. go-ethereum `p2p.Server.Start`가 노드 DB를 연다. `NodeDatabase`가 비어 있으면 메모리 leveldb다.
   `p2p/server.go:428`의 `enode.OpenDB`가 `p2p/enode/nodedb.go:89-95`의 `leveldb.Open(storage.NewMemStorage(), nil)`을 부른다.
2. 이 저장소에서 `p2p.Server`를 시작하는 곳은 둘이다.
   - 시험 피어 서버: `pkg/testchain/eth_peer.go:41`. `pkg/app/managed_feed_test.go:36-37`이 만들고 `t.Cleanup(peer.Close)`로 닫는다. `Close`는 `Server.Stop`이다(`eth_peer.go:48`).
   - 제품 피어 클라이언트: `pkg/chainfeed/ethpeer/peer.go:163-168`이 `New` 안에서 시작한다. `Close`(`:171`)가 `srv.Stop()`을 부른다.
     App에서는 `x/arc/feed/feed.go:55`가 만들고 `:59`의 `defer`로 닫는다. `managedFeed.Stop`(`pkg/app/managed_feed.go:475-490`)이 `Run`이 끝나기를 기다린다.
3. `p2p.Server.Stop`(`p2p/server.go:317-331`)은 `loopWG.Wait()`(`:330`)로 메인 루프를 기다린다. 메인 루프는 끝날 때 `defer srv.nodedb.Close()`(`:632`)를 실행한다.
   `enode.DB.Close`(`nodedb.go:498-505`)가 `leveldb.DB.Close`를 부른다.

닫는 책임은 이미 맞는 곳에 있다. 시험은 피어 서버를, 제품은 `arcfeed.Run`의 `defer`로 클라이언트를 닫는다. 고칠 제품 코드는 없다.

### 왜 닫힌 뒤에도 남는가

- `leveldb/db.go:149`가 `go db.mpoolDrain()`을 시작한다. 바로 위 주석이 "wait group에 넣지 않는다"고 적는다(`:147`). 그래서 `Close`(`:1142-1205`)는 `closeW.Wait()`(`:1175`)에서 이 고루틴을 기다리지 않는다.
- `mpoolDrain`(`leveldb/db_state.go:98-118`)은 `closeC`를 받은 뒤 `select`(`:110`)에서 `memPool`이나 `time.After(time.Second)`(`:112`)를 기다린다.
  메모리 노드 DB는 memdb를 돌려 쓰지 않으므로 `memPool`이 비어 있다. 그래서 1초를 다 채운다.
- 실패 출력의 고루틴은 `db_state.go:110`에 있다. `closeC`를 받은 뒤의 `select`다. 즉 `Close`가 이미 불린 상태다.
- 닫지 않은 p2p 서버였다면 `tCompaction`, `mCompaction`, p2p 루프 고루틴도 남았을 것이다. 출력에는 `mpoolDrain`만 있다.

### goleak이 기다리는 시간

goleak v1.3.0은 20번 재시도한다(`options.go:38`). 대기는 1µs부터 두 배씩 늘고 100ms에서 멈춘다(`:125`, `:148-158`).
합은 약 0.13초 + 0.3초, 즉 0.43초 정도다. 1초보다 짧다.

### 실험으로 확인한 것

- 시험 하나만 돌리면 실패한다(32초 실행, `db_state.go:110`).
- 같은 시험 맨 앞에 1.2초를 기다리는 `t.Cleanup`을 임시로 넣으면 통과한다. 정리는 역순이라 이 대기가 마지막에 돈다. 확인 뒤 되돌렸다.

---

## 5. CI에서 흔들릴 위험

이번 측정에서는 실패하지 않았다. 그러나 PR 기본 경로(짧은 모드)의 여유가 작다.

| 경로 | 이 시험이 도는가 | 근거 |
| --- | --- | --- |
| PR 기본 `make test-ci-short` | 이 시험은 아니다 | `-short`로 돈다(`Makefile:87`). 이 시험은 `testing.Short()`에서 건너뛴다(`required_state_test.go:19-21`). 다른 피어 서버 시험 26개는 짧은 모드에서도 돈다 |
| PR 기본 PostgreSQL smoke | 아니다 | `pkg/storage/postgres`의 지정 시험만 돈다(`scripts/ci_postgres_smoke.py:37`) |
| full=true `go test ./...` | 돈다 | `.github/workflows/ci.yml:117` |
| full=true `-run '^TestExecutionRuntime' ./pkg/app` | 아니다 | 대상 6개 시험은 피어 서버를 쓰지 않는다. `-race -count=1`로 통과를 확인했다 |
| 수동 `make test`, `make test-race`, `make test-postgres` | 돈다 | `Makefile:78`, `:104`, `scripts/test-postgres.sh:57` |

이 시험이 도는 경로에서 실패하려면 피어 서버 시험이 패키지에서 가장 늦게 끝나야 한다. 측정 결과다(validation.md 6장).

- 비짧은 모드: 병렬 시험 중 `TestUnboundedQueriesUseTheIndexes`(약 121초)와 `TestKillAtRandomPointsRecovers`(약 75초)가 가장 늦게 끝났다. 마지막 피어 서버 시험은 패키지 끝보다 81초 먼저 끝났다.
- 짧은 모드: 병렬 시험은 모두 건너뛴다. 마지막 피어 서버 시험(`TestStateProofConfigStrictAndPreflight`)은 패키지 끝보다 1.92초(HEAD, 부하 있음), 1.12초(병합 트리, 부하 적음) 먼저 끝났다. 필요한 여유는 약 0.57초다.
- 비짧은 모드 병합 트리에서는 32.57초 먼저 끝났다.

PostgreSQL 드라이버로 도는 `make test-postgres`의 순서는 측정하지 않았다.

---

## 6. 스냅샷 검토

- `checkSchemaSnapshot`(`pkg/app/api_snapshot_test.go:105-152`)은 기존 직렬화 코드를 그대로 옮겼다. 바뀐 것은 경로 인자뿐이다(`:146`, `:149`).
  기존 `graphql-schema.txt`는 diff가 0이고 `TestSchemaSnapshot`이 통과한다.
- `TestSchemaSnapshotFullOptions`(`:89-101`)는 `RPCProxy`, `NotificationService`, `ContractRegistrationService`, `Stream`을 채운다. 빈 구조체 두 개(`:81-83`)는 nil 인터페이스를 품는다. 스키마 빌더가 저장만 하므로 호출되지 않는다. 시험이 통과하므로 맞다.
- `-update`로 세 번 다시 만들었다. 세 번 모두 커밋된 파일과 바이트가 같다.
- `comm -23`으로 기존 줄 중 새 파일에 없는 줄은 0줄이다. 늘어난 247줄은 Notification, RPCProxy, RegisteredContract, DynamicContractEvent 계열과 `Query`, `Mutation`의 해당 필드다.
- 병합 트리에서도 두 스냅샷 시험이 통과한다. #300의 aa 이동은 스키마를 바꾸지 않았다.

---

## 7. 범위 밖 확인

- `pkg/storage -count=2`의 panic은 `origin/main` 내보내기에서도 같은 메시지로 난다.
  `pkg/storage/known_tokens_test.go:18`이 전역 레지스트리에 등록하고, `pkg/chains/known_tokens.go:29`가 두 번째 등록에서 panic한다. 이 브랜치는 `pkg/storage`에 `goleak_test.go`만 더했다.
- astgraph 기준선(`baseline.md`)은 다시 측정하지 않았다. 문서만 읽었다.
