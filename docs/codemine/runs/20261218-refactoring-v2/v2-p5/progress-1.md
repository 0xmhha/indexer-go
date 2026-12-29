# V2-P5 진행: P5-1, P5-2

[plan.md](plan.md) 5.1절, 5.2절과 [checklist.md](checklist.md)의 P5-1, P5-2를 구현했다.

## 바뀐 것

- `pkg/feature/artifact.go`: `ArtifactKey[T]`, `NewArtifactKey`, `PutArtifact`, `GetArtifact`를 더했다. 값은 `Block`의 비공개 필드에 둔다.
- `Pipeline.HandleBlock`, `PreparedBlock.HandleBlock`, `WriterPlan.Apply`는 시작할 때 산출물을 비운다.
- `internal/features/dex`: `TradesKey`와 `BlockTrades`를 더했다. `dex.trades`는 블록의 거래를 넣는다. 거래가 없어도 넣는다.
- `agg.candles`와 `agg.timeseries`는 `dex.BlockTrades`로 거래를 읽는다.
- `docs/EXTENDING.md` 2절에 실행 순서와 산출물 규약을 적었다.
- 포트, 저장 형식, golden, snapshot 파일은 바꾸지 않았다.

## 설계 결정

| 결정 | 이유 |
| --- | --- |
| `PutArtifact`가 `error`를 돌려준다. | 계획의 서명에는 반환값이 없지만 같은 절이 두 번 넣으면 오류라고 정했다. |
| 실행을 시작할 때마다 산출물을 비운다. | 같은 `Block` 값으로 다시 실행해도 두 번째 `Put`이 실패하지 않는다. |
| 키는 이름과 타입의 값이다. | 이름이 같아도 타입이 다르면 다른 키다. |
| 저장소 폴백은 `dex.BlockTrades` 한 곳에 둔다. | 소비자 둘이 같은 규칙을 쓴다. |
| 저장소가 돌려줄 목록과 다를 수 있으면 넣지 않는다. | 저장소는 로그의 블록과 번호를 키로 쓰고 번호순으로 읽는다. 노드 응답이 어긋나면 저장소를 읽는다. |
| 값은 복사하지 않는다. | 계획대로다. `MergeTrade`와 `MergeValues`는 거래의 `big.Int`를 고치지 않는다. |

거래가 없는 블록에서 저장소가 돌려주는 빈 목록은 드라이버마다 다르다. Pebble은 `nil`이고 PostgreSQL은 길이 0인 슬라이스다.
산출물은 `nil`이다. 소비자는 길이만 본다.

## RED

산출물 타입이 없어 `pkg/feature` 테스트가 컴파일되지 않았다.

```
pkg/feature/artifact_pipeline_test.go:14:20: undefined: NewArtifactKey
pkg/feature/artifact_pipeline_test.go:21:11: undefined: PutArtifact
pkg/feature/artifact_pipeline_test.go:24:13: undefined: GetArtifact
FAIL    github.com/0xmhha/indexer-go/pkg/feature [build failed]
```

고치기 전 코드는 블록마다 저장된 거래를 두 번 읽었다. 거래가 없는 블록도 같았다.

```
--- FAIL: TestAggregatesTakeTradesFromTheBlock
    Error:    Should be empty, but was map[0:2 1:2 2:2 3:2 4:2 5:2 6:2 7:2 8:2]
    Messages: reads of stored trades per block
```

동치 테스트는 고치기 전 코드에서 실행할 수 없다. 그래서 일부러 망가뜨린 사본을 `-overlay`로 넣어 실패하는지 확인했다.

| 망가뜨린 것 | 실패한 테스트 |
| --- | --- |
| 폴백이 저장소를 읽지 않는다. | `TestAggregatesSameWithAndWithoutHandOver`, `TestAggregatesReadStoredTradesWithoutHandOver` |
| 산출물에서 마지막 거래를 뺀다. | `TestHandedOverTradesEqualStored`, `TestAggregatesSameWithAndWithoutHandOver` |

## GREEN

| 명령 | 결과 |
| --- | --- |
| `gofmt -l pkg internal`, `go vet`(바뀐 패키지) | 출력 없음 |
| `golangci-lint run`(`pkg/feature`, `internal/features`, `pkg/app`) | `0 issues.` |
| `go test -p 2 ./pkg/feature/... ./pkg/fetch/... ./internal/features/...` | 모두 `ok` |
| `go test -race`(`featuretest`를 뺀 `pkg/feature`, `internal/features`, `pkg/fetch`) | 모두 `ok` |
| `go test -race ./pkg/feature/featuretest -run '^TestRequireDeterministic$'` | `ok` |
| `go test -race ./pkg/app`(새 테스트와 `TestDEXReorg`) | `ok` |
| `go test ./pkg/app -run 'Golden\|Dex\|DEX\|Agg\|Candle\|Snapshot\|HandedOver'` | `ok` |
| `bash scripts/test-postgres.sh`(새 테스트 4개, `TestAggregatesMatchRecompute`, `TestDEXReorg`, `TestDEXReorgWithoutOutbox`, `TestDEXTradesReproduced`) | 모두 `PASS` |
| `make test-examples`, `make check-ast` | `ok`, 새 위반 0건 |

## 측정

PostgreSQL에서 블록을 하나씩 색인하며 셌다. 계측은 `go test -overlay`로만 넣었고 제품 코드에는 남기지 않았다.
기능은 기본 기능에 `dex.pools`, `dex.trades`, `agg.candles`, `agg.timeseries`(series 셋)를 더했다.

| 입력 | 블록 | 대기열 비움(전, 후) | 묶어 보낸 문장(전, 후) | 따로 보낸 문장(전, 후) |
| --- | --- | --- | --- | --- |
| `BuildDEX` | 9 | 68, 68 | 302, 302 | 154, 136 |
| `BuildDEXLoadMixed(6, 12)` | 8 | 132, 132 | 1155, 1155 | 349, 333 |

**대기열 비움 횟수는 줄지 않았다.** 계획 8.1절의 3번은 줄어드는 것을 기대했지만 결과가 다르다.
전에는 목록 조회가 `dex.trades`의 쓰기를 내보냈다. 지금은 바로 다음의 캔들이나 시리즈 점 조회가 같은 쓰기를 내보낸다.
줄어든 것은 블록당 조회 문장 2개다. 곧 `ListDexTradesInBlock` 두 번이다.

## 검토 뒤에 바꾼 것

- 거래는 `dex.trades`의 것이라고 `port.DexWriter`에 적었다. 다른 기능이 `SaveDexTrade`로 쓴 거래는 같은 블록의 집계에 들어가지 않고, backfill이나 재계산에는 들어간다. 저장소에는 그런 기능이 없다.
- 넘기지 않는 조건의 테스트 둘을 더했다. log index가 겹치는 거래와 블록 번호가 다른 거래다.

## 확인하지 않은 것

- `pkg/app` 전체 스위트와 PostgreSQL 전체 스위트는 실행하지 않았다.
- 실행 모드(`WriterPlan`)에서 `dex`와 `agg`를 함께 켠 종단 테스트는 없다. 산출물 전달은 `pkg/feature` 단위 테스트로만 확인했다.
- 지연 시간과 처리량은 측정하지 않았다.
- `featuretest`의 다섯 번째 경로(P5-3)는 이 작업이 아니다.
