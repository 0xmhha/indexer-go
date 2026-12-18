# V2-P0-1 진행 기록

## 기준

- 기준 main은 `e2d565e`(#293)다. 브랜치는 `test/v2-safety-nets`다.
- 시작할 때 `git status`는 깨끗했다.
- 제품 코드는 한 줄도 바꾸지 않았다. `git diff e2d565e HEAD`에서 `_test.go`, 문서, 스냅샷을 뺀 변경이 0줄이다.
- 기존 스냅샷(`graphql-schema.txt`)과 골든(`testdata/golden/*`)은 바뀌지 않았다.

## plan.md와 달라진 점

- plan이 쓰인 뒤 P0-2(#272), P0-6(#273)이 머지됐다. `etherscan`과 `multichain`, `pkg/app`의 goleak을 미룰 이유가 없어 8개를 모두 넣었다.
- plan은 goleak을 넣으면 제품 코드 누수가 드러난다고 봤다. 실제로는 제품 코드 누수가 없었다. 드러난 것은 모두 시험이 자원을 닫지 않은 경우였다. 시험 쪽에서 닫았고 `IgnoreTopFunction`은 하나도 쓰지 않았다.
- plan의 file:line 인용을 기준 main에서 다시 확인했다. `pkg/app/api_snapshot_test.go:69`는 `graphql.NewHandler(st, zap.NewNop())` 호출로 맞다. `pkg/api/graphql/module.go`의 선택 모듈(rpcproxy, notifications, contracts.dynamic)은 43행부터 시작해 plan의 43-62와 맞는다.
- plan은 `metrics.py`를 돌린다고 했다. 이 스크립트는 `execwire`(별도 모듈)가 그래프에 노드로 없어 `KeyError`로 멈춘다. 도구는 고치지 않고 같은 그래프 파일을 읽는 별도 스크립트로 `baseline.md`의 숫자를 셌다.
- plan 3.2는 `Stream`이 스키마 필드에 영향이 있을 수 있다고 봤다. `streamSequence` 질의는 `Stream` 옵션과 무관하게 항상 등록된다(`pkg/api/graphql/schema_core.go:15`). 그래서 `Stream`은 스키마를 바꾸지 않는다. 검증기는 `Schema.SetVerifier`가 따로 맡아 스키마 필드에 영향이 없다.

## goleak 결과

처음 넣었을 때 통과 여부(RED)다.

| 패키지 | 처음 결과 | 원인과 처리 |
| --- | --- | --- |
| `pkg/chainfeed/ethpeer` | 통과 | 없음 |
| `pkg/storage` | 통과 | 없음. 이 패키지의 시험은 원래 약 200초 걸린다(새 시험이 아니다) |
| `pkg/storage/postgres` | 통과 | DSN이 없으면 건너뛰는 시험이 많다. `make test-postgres` 결과는 아래 |
| `internal/api/etherscan` | 통과 | P0-2 수정이 머지된 뒤라 누수가 없다 |
| `internal/opsguard` | 실패 | `TestMonitorRunHaltsAndStops`의 탐침 함수가 빈 채널을 `<-free`로 기다려 정지 뒤에도 고루틴 하나가 남았다. 탐침이 채널이 비면 값을 돌려주게 시험을 고쳤다 |
| `internal/multichain` | 실패(고루틴 3개, 처음 넣은 시점 기준) | 제품에 넘기지 않은 `second`(`TestStartDuringCancelledStartTailIsRefused`)와, `Stop`을 이미 끝난 컨텍스트로 부른 시험 두 개(`TestRunFailureAfterStopKeepsStopped`, `TestStaleRunFailureKeepsNewStart`)의 `EventBus`가 남았다. 앞의 것은 시험이 그 버스를 멈추게 했다. 뒤의 둘은 아래 "제품 쪽 좁은 누수"를 보라. 모든 인덱서에 정리를 거는 방식은 `ChainInstance.Stop`이 인덱서를 닫지 않게 바뀌어도 goleak이 못 잡으므로 쓰지 않는다 |
| `pkg/api/jsonrpc` | 실패(고루틴 68개) | 시험이 `NewServer`, `NewHandler`, `NewFilterManager`를 만들고 `Close`하지 않아 `FilterManager.cleanupLoop`이 남았다. 제품 쪽은 `api.Server.Stop`이 `rpcServer.Close()`를 부른다. 시험에 `t.Cleanup(x.Close)`를 더했다(이미 `defer`나 정리가 있던 15곳은 리뷰 뒤에 뺐다. 69곳이 남았다) |
| `pkg/app` | 실패(고루틴 4개) | `rest_test.go`가 `api.NewServer`를 `Stop` 없이 끝내 웹소켓 허브와 필터 매니저가 남았다. `filter_reorg_test.go`와 `TestMethodsStayServed`가 `jsonrpc.NewServer`를 `Close`하지 않았다. 세 곳에 정리를 더했다 |

이후 `pkg/app` 전체가 통과한다.

### `pkg/app`의 goleveldb 고루틴

피어 서버를 쓰는 `pkg/app` 시험(`testchain.NewEthPeerServer`를 쓰는 37개)을 `-run`으로 골라 돌리면 goleak이 거짓으로 실패했다.

```
goroutine ... github.com/syndtr/goleveldb/leveldb.(*DB).mpoolDrain
created by github.com/syndtr/goleveldb/leveldb.openDB
```

- 원인은 라이브러리 동작이다. go-ethereum `p2p.Server`가 메모리 노드 DB를 연다(`p2p/enode/nodedb.go:89-95`). goleveldb는 `mpoolDrain`을 DB의 wait group 밖에서 시작하고(`leveldb/db.go:149`), `Close` 뒤에도 `time.After(time.Second)`를 기다린다(`leveldb/db_state.go:110-112`).
- 노드 DB는 제대로 닫힌다. 제품 누수도 시험 누수도 아니다.
- goleak v1.3.0은 약 0.43초만 다시 확인하고 대기 시간 옵션을 내보내지 않는다(`go doc`로 확인했다. 내보낸 함수는 `Find`, `VerifyNone`, `VerifyTestMain`뿐이다).
- 그래서 `pkg/app/goleak_test.go`의 `TestMain`이 `goleak.Find`를 100ms 간격으로 최대 2초 다시 호출한다. 무시 옵션이 아니므로 끝나지 않는 고루틴은 여전히 실패한다.
- 고치기 전에 `TestManagedRequiredStateCheckpointRestart`(31.9초)와 `TestStateProofConfigStrictAndPreflight`(0.9초)를 하나씩 돌리면 모두 위 고루틴으로 실패했다. 고친 뒤 둘 다 통과한다(32.7초, 1.6초).
- 정리 코드가 필요하다는 게이트가 살아 있는지 확인했다. `rest_test.go`의 `server.Stop` 정리를 임시로 빼면 `FilterManager.cleanupLoop`과 `websocket.(*Hub).Run`으로 실패한다. 되돌렸다.
- `pkg/chainfeed/ethpeer`는 시험 둘을 하나씩 돌려도 통과해서 같은 대기를 넣지 않았다.

### 제품 쪽 좁은 누수(고치지 않음, 보고만)

`ChainInstance.Stop`(`internal/multichain/instance.go:188-196`)은 Start가 아직 `starting`을 쥐고 있을 때 컨텍스트가 이미 끝났으면 `<-ctx.Done()` 분기로 빠져 `setStatus(Stopped)` 뒤 인덱서를 닫지 않고 돌아온다. `starting`은 `Start`가 반환할 때 닫히므로(`:94`), `go ci.run`이 시작된 뒤에도 잠시 열려 있다. 그 사이에 끝난 컨텍스트로 `Stop`을 부르면 인덱서가 닫히지 않는다. 확률이 낮은 경쟁이다. 시험 두 개가 가끔(`-count`를 늘리면 1/4 정도) 이 경로를 밟아 이벤트 버스가 남는다. 제품 코드는 바꾸지 않았고, 두 시험이 `stopIndexerBus`로 자기 버스를 멈추게 하고 이유를 주석에 적었다. 담당 작업에 넘길지는 판단이 필요하다.

## 무시 항목

`IgnoreTopFunction` 등 무시 옵션을 쓴 곳은 0곳이다. 8개 파일이 모두 `goleak.VerifyTestMain(m)` 한 줄이다.

## 스냅샷

- `pkg/app/testdata/api/graphql-schema-full.txt`를 새로 만들었다(1,506줄). 기존 `graphql-schema.txt`는 1,259줄이다.
- `comm -23`으로 기존 파일 줄 중 새 파일에 없는 것은 0줄이다. 새 파일이 기존의 상위 집합이다.
- 늘어난 247줄은 rpcproxy(`RPCProxyMetrics`, `LiveBalanceResult`, `InternalTransactionRPC` 등), notifications(`Notification*` 타입과 입력, 변이), dynamic contracts(`RegisteredContract`, `DynamicContractEvent*`, `RegisterContractInput`)뿐이다.
- 스냅샷이 없을 때 `missing snapshot; run with -update`로 실패하는 것을 확인했다(RED).
- 옵션에서 `RPCProxy`를 일부러 빼면 새 시험이 실패하는 것을 확인하고 되돌렸다.
- 직렬화 로직은 `checkSchemaSnapshot` 함수로 뽑았다. 기존 `TestSchemaSnapshot`은 같은 스냅샷으로 통과한다.
- 옵션에 넣은 서비스는 모두 자리만 채운다. 알림 서비스와 outbox는 nil 인터페이스를 품은 빈 구조체이고 `RPCProxy`, `ContractRegistrationService`는 기존 시험처럼 빈 값이다. 스키마 빌더가 저장만 하고 호출하지 않는다.

## 기준선

`baseline.md`에 있다. 패키지 153개, 노드 8,778개, 간선 44,709개, import 순환 0개다. 같은 커밋에서 두 번 만든 그래프의 숫자가 같다.

## `-race`

plan 3.1 GREEN이 요구한 `-race` 실행이다. 빠른 패키지 6개를 `go test -race -count=1`로 돌렸고 모두 통과했다: `pkg/chainfeed/ethpeer`, `internal/opsguard`, `pkg/api/jsonrpc`, `internal/api/etherscan`, `internal/multichain`(12회 연속), `pkg/storage/postgres`. `pkg/storage`와 `pkg/app`은 오래 걸려 `-race`로 돌리지 않았다.

## 게이트

| 게이트 | 결과 |
| --- | --- |
| `go build ./...`, `go vet ./...` | 통과 |
| `GOTOOLCHAIN=go1.26.8 make lint` | 0 issues |
| `make test-ci-short` | 통과(`ok` 126개, 실패 0) |
| `make test-postgres` | 통과(`pkg/storage/postgres` 489초, `pkg/app` 780초, `pkg/api`, `x/stablenet/bundle`) |
| goleak `-count=3` | `pkg/chainfeed/ethpeer`, `internal/opsguard`, `pkg/api/jsonrpc`, `internal/api/etherscan`, `internal/multichain`, `pkg/storage/postgres` 통과. `pkg/app`은 996초에 통과 |
| `pkg/storage` | `-count=1`이 199초에 통과. `-count=3`은 goleak과 무관한 이유로 실패한다(아래) |
| 제품 코드 diff | 0줄 |

`pkg/storage -count=3` 실패는 기존 시험 때문이다. `TestKnownTokenMetadataApplies`가 전역 레지스트리에 알려진 토큰을 등록해서, 같은 프로세스에서 두 번째 실행 때 `chains: known token ... registered twice`로 panic한다. 이 작업이 만든 변화가 아니다. 고치지 않았다.

새로 생긴 시험 중 10초 이상 걸리는 것은 없다. 새 `TestSchemaSnapshotFullOptions`는 0.05초다.
