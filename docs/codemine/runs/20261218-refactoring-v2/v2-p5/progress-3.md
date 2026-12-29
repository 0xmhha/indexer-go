# V2-P5 진행: P5-3 `featuretest` 다섯 번째 경로

[plan.md](plan.md)와 [checklist.md](checklist.md)의 P5-3이다. 기준 main은 `63beed35`다.

## 바뀐 것

- `featuretest.Check`에 `Reorg func(*testchain.Chain)` 필드를 더했다. 기본은 nil이고, 이때 기존 네 경로의 순서와 메시지는 그대로다.
- `app.IndexForCheckReorg`를 더했다. head까지 색인한 뒤 live 루프가 도는 중에 체인을 바꾸고 새 head까지 기다린다. `IndexForCheck`는 이 함수를 부른다.
- `IndexForCheck`는 이제 모든 반환 경로에서 fetcher 고루틴이 끝난 뒤에 저장소를 닫는다. 전에는 ctx가 끝나면 고루틴을 기다리지 않았다.
- `dex.pools`, `dex.trades`, `agg.candles`, `agg.timeseries`에 새 경로를 적용했다(`pkg/feature/featuretest/dex_test.go`, `/dex/`, `/agg/`).
- `docs/EXTENDING.md` 6절과 doc comment에서 "reorg는 확인하지 않는다"를 새 설명으로 바꿨다.

## 설계 결정

| 결정 | 이유 |
| --- | --- |
| 필드는 함수 하나다. 갈라진 지점과 깊이는 받지 않는다. | 호출 전후의 블록 hash를 비교하면 알 수 있다. 두 값을 따로 받으면 서로 어긋날 수 있다. 기존 `DEXScenario.Fork`도 그대로 넘긴다. |
| 두 진입점을 모두 확인한다. | 실행 중인 indexer와, 멈췄다가 다시 시작한 indexer를 본다. 한쪽에서만 틀리는 처리기가 있다. 멈췄던 쪽을 시작 복구(`Fetcher.Recover`)가 되돌렸는지 live 루프가 되돌렸는지는 확인하지 않는다. |
| 기준은 새 분기만 색인한 새 DB다. | 되돌리기 전의 기준 DB는 옛 분기를 담고 있어 비교 대상이 아니다. |
| 새 head가 예전 head보다 높아야 한다. | live 루프는 색인한 head 다음 블록의 parent hash로 reorg를 본다. |
| 버린 블록이나 새 블록이 남긴 것이 없으면 거절한다. | 공통 블록까지만 색인한 DB와 비교한다. 같으면 되돌릴 것이나 새로 색인할 것이 없다. |
| 깊이는 `storage.UndoWindow`(128)까지다. | 더 깊으면 indexer가 `ErrReorgTooDeep`으로 멈춘다. 128은 시험으로 통과를 확인했다. |
| finality `finalized`는 거절한다. | 확정 블록은 reorg되지 않고, declared의 범위 색인은 undo를 남기지 않는다. |
| 호출자 체인에는 새 분기를 head까지 보이게 남긴다. | 버린 블록은 되살릴 수 없다. 예전 head로 낮추면 어느 분기도 아닌 상태가 된다. |

orphan(`/orphan/`), outbox(`/meta/outbox/`), undo(`/undo/`)는 되돌린 뒤에도 남는다. 기능이 소유하는 접두사(`/dex/`, `/agg/`, `/rec/`) 밖이라 걸러 내는 코드를 두지 않았다.

## 리뷰 뒤에 고친 것

| 항목 | 고친 내용 |
| --- | --- |
| 문서가 확인 범위를 넓게 적었다. | 트랜잭션 밖 쓰기는 새 분기가 같은 키를 다시 쓰지 않을 때만 걸린다고 적었다. 이벤트, 접두사 밖 상태, PostgreSQL의 되돌리기는 비교하지 않는다고 적었다. |
| 높이로 만든 키가 통과한다. | 새 장치는 만들지 않았다. 버린 높이에 처리기가 아무것도 저장하지 않는 블록을 쌓으라고 적고, 두 경우를 시험으로 고정했다. |
| 실패하면 `context deadline exceeded`만 남았다. | 기다리던 높이와 색인한 높이를 넣었다. 마지막 색인 오류는 fetcher가 내주지 않아 넣지 않았다. |
| 높이만 보고 일찍 돌아올 수 있었다. | `reorganize`가 새 head의 hash도 돌려주고, 저장된 블록의 hash까지 같아야 끝난다. |
| `-short`에서 거절 시험이 길었다. | 거절 경우 넷을 `long:`으로 건너뛴다. |
| `confirmations`의 수를 적지 않았다. | 0으로 돈다고 doc comment와 `docs/EXTENDING.md`에 적었다. |

`Reorg` 안에서 마지막 분기보다 긴 분기를 만들면 indexer는 돌아오지 못한다. 이때는 2분 뒤에 높이를 담은 오류로 실패한다.

## RED

리뷰 뒤 시험(`index_reorg_test.go`)을 고치기 전 코드에서 돌렸다.

```
Error "context canceled" does not contain "waiting for block 14, indexed block 8"
An error is expected but got nil.   (indexing returned the longer branch's blocks)
```

`determinism.go`의 `defer stop()`을 지우면 `the fetcher still runs after the storage is closed`로 실패한다.

처음 RED는 아래와 같다.

필드가 없을 때다.

```
pkg/feature/featuretest/reorg_test.go:155:6: c.Reorg undefined (type featuretest.Check has no field or method Reorg)
```

필드만 더하고 동작이 없을 때다. 잘못 만든 시험 기능이 통과했다.

```
--- FAIL: .../stale_is_caught_only_when_reorganized_while_running       the check passed
--- FAIL: .../outside_is_caught_only_when_reorganized_while_running     the check passed
--- FAIL: .../unloaded_is_caught_only_when_reorganized_while_stopped    the check passed
--- FAIL: TestRequireDeterministicRefusesReorg/...                      (7건 모두)
```

## GREEN

`go test ./pkg/feature/featuretest/ -v`가 통과했다. 잘못 만든 기능 셋은 `Reorg` 없이 네 경로를 통과하고, `Reorg`를 켜면 걸린다.

- `stale`: 되돌린 뒤에도 메모리의 누적값을 쓴다. 실행 중 경로에서 걸린다.
- `outside`: 블록 트랜잭션 밖에 쓴다. 실행 중 경로에서 걸린다.
- `unloaded`: 아직 읽지 않은 누적값에서 되돌린 블록을 뺀다. 멈춘 DB 경로에서만 걸린다.

`dex.*`와 `agg.*`는 다섯 경로 모두 키가 같았다. 결함은 찾지 못했다.

## 시간

| 실행 | 시간 |
| --- | --- |
| `featuretest` 전체, 바꾸기 전 | 약 3.5초 |
| `featuretest` 전체 | 약 52초 |
| `featuretest` `-short` | 약 12초 |

- DEX 시험은 약 2초다.
- `-short`에서는 `TestRequireDeterministicAcrossReorg` 전체와 거절 경우 넷을 `long:`으로 건너뛴다. 새 경로는 DEX 시험, `TestIndexForCheckReorgErrors`, 거절 시험이 계속 실행한다.
- `GOMAXPROCS=1 go test -race -run Reorg`가 통과했다(약 65초).
- live 경로(`cached_passes`)와 `TestIndexForCheckReorgErrors`의 세 경우를 `GOMAXPROCS=1`, `-race`, `-count=200`으로 돌려 통과했다(약 875초).

## 확인하지 않은 것

- `featuretest`는 Pebble만 쓴다. PostgreSQL의 되돌리기는 이 경로로 확인하지 않는다.
- 시작 복구를 없애는 변형은 시험이 잡지 못한다. live 루프가 대신 되돌리고, 키만 보는 시험에는 차이가 없다.
- `records`는 full과 declared(head) 모드의 reorg를 임시 시험으로 한 번 통과시켰다. 저장소에는 남기지 않았다.
- `finality: confirmations`와 함께 쓰는 경우는 시험하지 않았다. `Check`는 confirmations 수를 정할 수 없다.
- plan.md 7절의 "가방 동치 검사"는 P5-1, P5-2가 아직 없어 하지 않았다.
