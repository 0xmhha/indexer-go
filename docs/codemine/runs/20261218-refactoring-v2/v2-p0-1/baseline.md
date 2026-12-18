# astgraph 결합도 기준선

측정한 커밋은 `e2d565e50b0459e23a9793df2736a332eec3e11c`(main, #293)다. 사람이 읽는 기록이다.
자동 게이트는 Phase 1의 `scripts/check_ast_boundaries.py`가 맡는다.

## 명령

```bash
(cd tools/astgraph && go run . -dir ../.. -out "$TMPDIR/astgraph")
python3 tools/astgraph/metrics.py "$TMPDIR/astgraph/graph.json"
python3 tools/astgraph/coupling.py "$TMPDIR/astgraph/graph.json"
```

그래프 파일은 커밋하지 않는다. 같은 커밋에서 두 번 만들어 아래 숫자가 모두 같음을 확인했다.

- `go run`의 출력은 `module=github.com/0xmhha/indexer-go packages=153 nodes=8778 edges=44709`다.
- `metrics.py`는 앞의 두 줄(NODES, EDGES)만 출력하고 `KeyError: 'github.com/0xmhha/indexer-go/execwire'`로 멈춘다.
  `execwire`와 `x/stablenet/nativecfg`가 별도 모듈(자체 `go.mod`)이라 그래프에 노드가 없는데, import 간선은 그 모듈을 가리키기 때문이다.
  도구는 고치지 않았다. 아래 숫자는 같은 그래프 파일을 읽는 별도 스크립트로 셌다(임시 파일, 저장소에 넣지 않았다).
- `coupling.py`는 Storage 인터페이스 소비자 한 줄(`pkg/app | GenesisBalanceConfigurer, Storage | concrete: PebbleStorage`)과 mermaid 그림을 낸다.

## 규모

| 항목 | 값 |
| --- | --- |
| 패키지 | 153 |
| 노드 | 8,778 (func 2,221, method 3,280, type 1,363, interface 258, iface_method 1,503, package 153) |
| 간선 | 44,709 |

간선 종류별 개수는 아래와 같다.

| 종류 | 개수 |
| --- | --- |
| ref | 23,899 |
| call | 9,094 |
| contains | 8,625 |
| iface_call | 1,647 |
| import | 670 |
| implements | 583 |
| ext_import | 191 |

## import 순환

순환 import(강연결 요소 크기 2 이상)는 0개다.

## 패키지별 fan-in 상위 10

import 간선을 받는 수다. `execwire`와 `execwire/configfile`은 별도 모듈이다.

| 순위 | 패키지 | fan-in |
| --- | --- | --- |
| 1 | `pkg/core/port` | 62 |
| 2 | `pkg/core/model` | 57 |
| 3 | `pkg/chains` | 46 |
| 4 | `execwire` | 33 |
| 5 | `pkg/events` | 18 |
| 6 | `pkg/capture` | 16 |
| 7 | `internal/constants` | 15 |
| 8 | `pkg/feature` | 14 |
| 9 | `execwire/configfile` | 12 |
| 9 | `pkg/source` | 12 |

## 묶음 사이 import 간선

패키지 쌍 단위로 센 수다. 같은 묶음 안의 간선은 세지 않았다. 묶음은 `pkg/chains`(하위 포함), `pkg/core`(하위 포함), `x/<체인>`, `internal`이다.

| 시작 | 도착 | 간선 |
| --- | --- | --- |
| internal | pkg/chains | 11 |
| internal | pkg/core | 35 |
| pkg/chains | pkg/core | 4 |
| pkg/core | internal | 2 |
| x/arc | internal | 8 |
| x/arc | pkg/chains | 3 |
| x/arc | pkg/core | 8 |
| x/stablenet | internal | 13 |
| x/stablenet | pkg/chains | 11 |
| x/stablenet | pkg/core | 12 |

`x/arc`와 `x/stablenet` 사이, `pkg/chains`에서 `x/*`로 가는 간선은 0개다(INV-7과 일치).

눈에 띄는 것이 하나 있다. `pkg/core/port`와 `pkg/core/port/porttest`가 `internal/userop`을 import한다(`pkg/core`에서 `internal`로 가는 2개 간선). 이 작업은 고치지 않는다. 이후 Phase가 포트 경계를 다룰 때 참고한다.

## 한계

- 별도 모듈(`execwire/*`, `x/stablenet/nativecfg`)은 노드가 없어 import 간선의 도착점으로만 보인다.
- 숫자는 import 구조에 대한 것이다. 호출 의미나 런타임 결합은 말해 주지 않는다.
