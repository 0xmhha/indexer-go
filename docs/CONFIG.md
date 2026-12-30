# Configuration Guide

[문서 목차](README.md) · [빠른 시작](QUICKSTART.md) · [아키텍처](ARCHITECTURE.md)

이 문서는 현재 구현된 설정과 동작의 참조다. 처음 실행하려면 빠른 시작을, source.feed의 전체 조립 예시는 [feed 앱 설정](FEED_APP.md)을 따른다. 아래 선택 기능은 공급 자료·활성 feature·역할에 따라 적용 범위가 다르다.

## 설정 우선순위

설정은 다음 순서로 적용됩니다 (높은 순위가 덮어씀):

1. **기본값** (Built-in)
2. **config.yaml** (권장)
3. **환경변수**
4. **CLI 플래그** (최우선)

CLI 플래그는 명령줄에 실제로 준 것만 적용된다. 플래그의 기본값(예: `--workers`의 100)은 설정 파일 값을 덮지 않는다. bool 플래그는 끄는 쪽으로도 쓸 수 있다(`--api=false`). 설정 검증은 플래그를 적용한 뒤에 하므로, 설정 파일에 없는 필수값(`rpc.endpoint`, `database.path`)을 플래그로 줄 수 있다. `--config`를 주지 않았고 `config.yaml`도 없으면 기본값, 환경 변수, 플래그만으로 시작한다. `--config`로 지정한 파일이 없으면 오류다.

다음 설정은 시작할 때 거부된다.
- `multichain.chains[].id`가 디렉터리 이름으로 쓸 수 없는 값(`/`, 앞의 `.` 등)이거나 중복일 때.
- `database.readonly: true`: 수집기는 써야 한다. API만 하는 프로세스는 `node.role: api`로 DB를 읽기 전용으로 연다.
- `node.role: api`인데 `database.driver`가 postgres가 아닐 때(Pebble은 한 프로세스만 연다), multi-chain 모드에서 `node.role`이 all이 아닐 때.

다음 설정은 읽지만 아직 동작에 반영되지 않는다. 설정되어 있으면 시작 로그에 경고가 남는다: `eventbus.type`(local 외), `eventbus.redis`·`eventbus.kafka` 섹션과 `INDEXER_EVENTBUS_REDIS_*`·`INDEXER_EVENTBUS_KAFKA_*` 환경 변수(내용은 버려지고 이름만 경고한다), `node.priority`, `account_abstraction.entry_point_addresses`(대신 `features.aa.erc4337.entry_points`). `watchlist.enabled`와 `resilience.enabled`는 v0.1.0 이후 해당 기능을 지웠으므로 효과가 없고, 켜져 있으면 경고가 남는다.

### 설정 파일의 규칙

- 모르는 키, 두 번 적은 키, 값이 없는 절(`indexer:`만 적은 줄), 형식이 다른 값이 있으면 시작하지 않는다. `features:`처럼 이름이나 목록을 담는 절은 비어 있어도 된다. 오류는 문제가 있는 줄 번호와 설정 이름을 10개까지 알려 준다. 예: `line 12: api.port: expected a whole number`. 모르는 키는 `line 40: api: unknown setting`처럼 줄 번호와 상위 절만 알려 준다. 위치를 잘못 적은 비밀번호나 API key일 수 있기 때문이다. YAML 문법 오류의 줄 번호는 오류를 담은 절의 시작일 수 있다.
- YAML 별칭(`*name`)과 병합 키(`<<`)는 쓸 수 없다. 파일은 1 MiB까지이고 YAML 문서 하나만 담는다.
- 심볼릭 링크를 따라간다. Kubernetes가 ConfigMap과 Secret을 링크로 연결하기 때문이다. 링크의 끝은 일반 파일이어야 한다. 오프라인 사전 점검 도구는 링크를 거부하므로 실제 파일의 경로를 준다.
- `features.<이름>` 아래의 키는 그 기능이 검사한다.

---

## 원본 윈도우 저장 설정

[네 테스트넷 운영 초안](OPERATIONS_DRAFT.md)은 APFS/DB 경로·체인별 연결4개·raw 용량과 미확정 peer/checkpoint를 구분한다. placeholder를 포함한 별도 예제이며 실제 `config.yaml`이나 실행 중인 구성을 변경하지 않는다.

`window_storage`는 named `volumes`와 `windows`를 읽는 공통 layout이다. volume root/ID·공유 예산·여유 floor, instance별 경로/예산·최소24시간 retention을 검증하고 알 수 없는 nested 필드를 거부한다. 예시는 [standalone window-storage.yaml](examples/window-storage.yaml)이며 앱 설정에서는 그 전체 내용을 `window_storage:` 아래로 들여쓴다. 이 파일의 bytes는 정수이고 기간은 `24h` 같은 duration이다. `source.feed`의 현재 앱 설정은 [feed 실행](FEED_APP.md)을 따른다. 설계 문서의 `feed_storage`와 영구 객체 YAML은 아직 구현되지 않았다.

파싱은 디스크를 초기화하지 않는다. `source.feed`로 등록 모듈과 이 layout의 예약을 명시하면 앱이 capture와 DB facts writer를 함께 실행한다. 현재 Arc ETH/68 테스트넷 header/body/receipt plan만 공급하며 상태 기능은 시작 전에 거부한다. layout만 있고 feed가 없으면 오류다. 최초 초기화·외장 mount·재시작·정책·멀티체인 설정은 [앱 feed 실행](FEED_APP.md), 저수준 세션은 [capture API](CAPTURE_STORAGE.md), 예약/압력은 [window API](WINDOW_STORAGE.md)를 따른다. 공유 RPC 요청 제한과 fresh canonical 검사를 유지한다. 기본값은 비활성이며 실제 peer·checkpoint·외장 저장소를 명시한 구성에서만 활성화한다.

선택 `source.feed.projections: [execution.summary.v1]`와 per-chain `feed.projections`는 DB-only block 요약 worker를 추가한다. 기본값은 비활성이며 같은5 HTTP/s pool의 fresh 검사 비용을 공유한다. [기능별 완료와 coverage API](PROJECTION_PROGRESS.md)에 transaction/epoch/조회 경계와 제한이 있다.

선택 `source.feed.call_traces`와 per-chain `feed.call_traces`는 `name/provider/start_height/poll_interval`의 provider-reported 호출 트리 수집이다. module이 지정한 profile·범위·검증/상한·DB-only API와 지원 조건은 [호출 trace](CALL_TRACES.md)를 따른다. 기존5 HTTP/s·fresh·strict 오류를 유지하며 기본 비활성이다.

선택 `source.feed.telemetry: {receive_interval_target: 450ms}` 또는 per-chain `feed.telemetry`는 제한된 메모리에서 단계별 지연·queue age·공유 RPC 대기를 계측한다. `/indexing/status.pipeline`에 노출하며 source/GC 완료 계약을 바꾸지 않는다. 재시작/별도 API 프로세스에서는 실행 표본이 없음을 표시한다. [계측과 운영 기준](FEED_TELEMETRY.md)을 따른다.

선택 `source.feed.state_proofs`와 per-chain `feed.state_proofs`는 `name`·`start_height`·`accounts[].address/code/slots`를 명시하는 자동 tracked 상태 수집이다. 주소20바이트/슬롯32바이트 hex·최대8주소/총128슬롯·중복/오타를 검사한다. `poll_interval`은 기본50ms(20ms..5s)이며 기존5 HTTP/s pool을 공유한다. name/selection/start/parent/required 모드는 DB에 고정한다. optional 범위를 바꾸려면 새 명시적 이름을 사용한다. `parent_checkpoint: true`는 시작 직전 상태를 보존한다. `required: true`는 부모 checkpoint와 필수 상태 완료/GC 계약을 첫 intake 전에 고정하며, 이후 설정 제거/범위 변경을 거부한다. 이미 수집된 source DB에는 자동 추가하지 않는다. 현재 모듈 capability는 Arc testnet만 선언했다. [실행·상태 API·raw GC와의 경계](STATE_PROOFS.md)를 따른다. 상태 feature의 startup 제한은 유지된다. `project_changes: true`는 parent 모드와 선택 범위의 독립 상태 후처리·undo/event/API를 켠다. 현재값과 변경은 [상태 worker 계약](TRACKED_STATE_PROJECTION.md)을 따른다.

## Full node와 체인 범위

내장 EVM profile은 `evm`, `stablenet`, `arc`다. StableNet은 Tendermint/CometBFT 기반의 Stable과 다른 체인이며 후자는 현재 지원 범위 밖이다. 필요한 과거 상태와 시작 높이는 노드 유형의 이름이 아니라 활성 feature가 요청하는 데이터와 RPC의 실제 보존 범위로 정한다. archive가 없는 RPC에서도 필요한 상태가 남아 있는 구간은 수집할 수 있다.

`balance.native`·`token.metadata` 같은 상태 읽기 기능은 처리할 첫 블록 직전 상태를 검사한다. 필요한 상태가 없으면 시작을 거부한다. `indexer.start_height`를 노드가 상태를 보관하는 최근 높이에 맞추거나 기능을 끄는 방침을 정해야 한다. 색인한 DB에서 늦게 켠 기능은 저장된 첫 블록부터 읽으므로, 시작 높이를 옮기려면 `--reindex`가 필요하다. `features.<name>.allow_pruned_state: true`는 상태를 복원하지 않으며 잔액은 0에서 시작하거나 메타데이터를 latest로 읽어 정확성/결정성이 떨어질 수 있다. 보존 기간을 고정된 블록 수로 가정하지 않는다.

`allow_pruned_state: false`(기본값)는 **시작과 처리 중** 모두 적용된다. `balance.native`의 초기 잔액·잔액 보정 조회가 실패하거나 `token.metadata`에 필요한 과거 상태가 없으면 블록 전체를 취소한다. 블록·거래·영수증·기능 데이터·cursor·outbox를 함께 되돌리며, live loop는 같은 높이를 재시도한다. latest 상태나 0 잔액으로 대체하지 않는다. 계약 자체의 호출 revert는 상태 소실과 구분해 기존 토큰 판별에 사용한다.

blob 거래의 영수증에 blob gas price가 없으면(era1 archive처럼 consensus 데이터에서 영수증을 만드는 경우) `balance.native`는 blob 요금을 계산할 수 없다. 이때 그 거래의 gas를 낸 계정은 노드의 블록 처리 후 잔액으로 다시 맞춘다. 블록마다 계정당 잔액 조회가 1회 늘어나며, 그 블록의 상태가 노드에 있어야 한다. 잔액 기록이 없던 계정이면 블록 처리 전 잔액도 한 번 읽어 첫 기록으로 남긴다. 상태가 없을 때의 동작은 위의 `allow_pruned_state` 규칙을 따른다. 영수증에 price가 있으면 추가 조회는 없다. 같은 블록에서 이 보정보다 앞선 잔액 이력은 blob 요금만큼 큰 값이고, 블록의 마지막 이력이 노드의 잔액이다. 이 규칙이 없던 버전으로 이미 색인한 구간은 고쳐지지 않는다. 그 구간을 바로잡으려면 다시 색인한다.

시작 검사 통과는 처리 중 상태 보존을 보장하지 않으며, 영구히 지워진 상태는 재시도로 복구되지 않는다. 공개 RPC 제한·처리 지연을 측정하고 상태가 남아 있는 동안 필요한 조회를 마쳐야 한다. 실제 보존 범위·허용 중단 시간과 성능 과제는 [남은 작업 R03/R04](analysis/open-items.md)에 있다. `allow_pruned_state: true`를 명시한 경우에만 기존의 경고를 남기는 근사 처리를 허용한다.

[빠른 시작](QUICKSTART.md), [기능 상태 규약](EXTENDING.md#6-결정성-규약), [남은 운영 결정](analysis/open-items.md)을 함께 확인한다.

## RPC 블록 검증

RPC로 읽은 블록은 거래와 영수증을 헤더와 비교한 뒤에 저장한다. 설정 항목은 없다. 규칙과 끄는 방법은 [체인 확장 안내](CHAIN_CUSTOMIZATION.md#3-디코딩과-검증-계약)에 있다.

- **불일치:** 블록을 저장하지 않고 같은 높이를 다시 읽는다. 오류 로그에 높이, 어긋난 항목, 계산값과 헤더값이 남는다. 노드가 올바르게 답하면 재시작 없이 이어 간다.
- **모르는 거래 유형:** `stablenet`과 `arc`는 블록을 거부한다. 새 유형을 더하는 hard fork라면 인덱서를 올려야 이어 간다. `evm`은 블록을 받고 두 루트를 건너뛴다. 유형마다 source에서 한 번 경고한다.
- **위치 값:** 영수증과 로그의 위치가 블록과 다르면 블록의 값을 저장한다. 필드마다 프로세스에서 한 번 경고한다. 경고와 메트릭에 체인 이름이 없으므로, 여러 체인을 색인하면 어느 노드의 값이 달랐는지 구분하지 못한다.
- **removed 로그:** 블록을 저장하지 않고 다시 읽는다.
- **gap recovery:** 같은 높이가 계속 실패하면 프로세스가 끝난다.

| 메트릭 | 라벨 | 세는 것 |
| --- | --- | --- |
| `indexer_block_commitment_mismatches_total` | `commitment` | 불일치로 거부한 읽기. 시도마다 1 |
| `indexer_block_commitment_unsupported_tx_types_total` | `tx_type` | 모르는 유형으로 거부한 읽기. 시도마다 1 |
| `indexer_block_commitment_unverified_total` | `commitment` | 루트를 비교하지 않고 받은 블록 |
| `indexer_block_position_values_replaced_total` | `field` | 위치 값을 바꿔 받은 블록. 블록과 필드마다 1이고 다시 읽으면 다시 센다 |

`field`는 `receipt_block_number`, `receipt_transaction_index`, `log_block_number`, `log_block_hash`, `log_transaction_hash`, `log_transaction_index`, `log_index`다. 거부한 블록은 이 메트릭에 세지 않는다.

## Head 관측과 health 조회

live 처리 루프와 head 알림은 매번 새 RPC 조회를 시작한다. background progress와 syncing 중 블록별 metric 판정은 체인별 최근 1초 이내의 성공 관측 및 진행 중인 조회를 공유한다. background timer는 관측 만료 시각에 맞춰 갱신하므로 처리 실패·긴 batch 대기 중에도 progress를 갱신한다. raw node head와 finalized target은 별도로 관리하며 confirmations target을 raw head로 사용하지 않는다.

명시적/API/주기적 health 검사는 새 조회를 유지한다. 오류는 이전 성공 관측을 무효화하고, 늦게 끝난 이전 요청은 새 요청의 관측값을 덮지 않는다. RPC latency는 cache hit의 실행 시간이 아닌 원래 RPC 측정값이다. 재시작한 pipeline과 다른 체인은 관측을 공유하지 않는다. 기존 RPC rate_limit/timeout은 그대로 적용하며 이 관측 cache는 canonical hash·잔액·토큰 상태를 대체하지 않는다.

큐 모드(`acquisition_queue: true`)는 수집과 background progress가 관측을 공유하며 `max(1s, poll_interval)` 주기를 사용한다. 커밋을 기다리며 별도의 head 조회를 더하지 않는다. 아래의 큐 설정을 참고한다.

## 상태 조회 준비 파이프라인

`indexer.state_prefetch: true`는 full ingest의 수집 worker가 필요한 상태를 준비한 뒤 기존 bounded channel로 넘기게 한다. 기본값은 `false`이며 같은 DB에서 켜고 끌 수 있다. `multichain.chains[].state_prefetch`로 특정 체인만 덮어쓸 수 있다.

```yaml
indexer:
  workers: 2
  state_prefetch: true
  state_workers: 4
  state_batch_size: 1
  state_max_bytes: 16777216
```

`state_workers`(기본 4)는 한 체인의 준비 pipeline에서 잔액·계약 조회 작업이 공유하는 동시 실행 상한이다. 기존 `rpc.rate_limit`·timeout·fallback 설정도 적용된다. 초기 잔액은 부모 block hash, 토큰 메타데이터는 생성 block hash로 조회한다(EIP-1898 지원 RPC 필요). writer는 canonical hash를 다시 확인하고 높이 순서대로 DB 반영·cursor·undo·outbox를 함께 commit한다. 준비 결과는 해당 pipeline·height·hash에만 사용하며, 취소/reorg/실패 시 남은 결과를 폐기하고 고루틴을 모두 기다린다.

`state_batch_size`는 준비 단계에서 한 JSON-RPC batch에 넣는 상태 조회 수다. 기본 1은 개별 조회이며 0도 1로 정규화한다. 2~64로 설정하면 같은 부모 hash의 초기 잔액과 같은 생성 hash의 독립 토큰 속성(name/symbol/decimals/totalSupply)을 묶는다. `multichain.chains[].state_batch_size`로 체인별로 덮어쓸 수 있다. URI의 순차 fallback과 번호 기반 backfill은 기존 경로다. batch 한 건이 공유 permit 하나를 사용한다.

서버가 batch envelope를 거부하거나 응답 전체의 ID를 대응시킬 수 없으면 해당 client는 이후 개별 조회를 사용한다. HTTP 429/5xx, 일부 멤버의 상태 소실·잘못된 hash·미응답은 배치 미지원으로 처리하지 않는다. 필요한 멤버의 오류는 블록 실패·동일 높이 재시도로 이어지며 null 잔액을 0으로 만들지 않는다. 정상 계약 revert는 기존 선택 속성 처리 규칙을 따른다.

배치는 **HTTP 왕복 수**를 줄이며 논리 RPC 수나 노드 계산량을 같은 비율로 줄이지 않는다. `rpc.rate_limit`은 HTTP 요청 기준이고 제공자 quota는 멤버별일 수 있으므로, 공개 RPC에서 켜기 전에 허용 batch 크기와 과금/요청 기준을 확인한다. 준비 중 앞선 블록이 아직 초기화하지 못한 계정의 speculative 조회는 남는다. batch를 켜도 이미 지워진 상태를 복구하지 못한다.

준비 가능한 회계 구현은 `chains.ConcurrentAccounting`에 명시적으로 동의해야 한다. 내장 세 profile은 지원하며 StableNet epoch 조회는 조상 hash 연결도 검증한다. writer가 계정 기록을 다시 확인하므로 앞선 블록에서 이미 초기화된 계정의 불필요한 준비 오류는 사용하지 않는다. 음수 잔액 보정·준비 중 기록이 있었으나 writer에서는 없어진 계정·backfill·준비 API가 없는 확장의 RPC는 writer에 남는다. `allow_pruned_state` 정책은 동일하다. 해시 selector의 invalid-params/method-not-found 오류는 0 대체로 처리하지 않는다.

한 범위에서 최대 `2 × workers` 블록이 진행 중이다. `state_max_bytes`(기본 16 MiB)는 **블록별로 전달하는 준비 payload 계산값**의 상한이며 초과하면 블록을 거부한다. 따라서 workers=2에서 통과한 준비 payload는 최대 64 MiB다. Go heap 전체·기본 블록/영수증 데이터·준비 중 임시 할당을 제한하는 값은 아니다. 영구 상태 cache는 없다.

준비 옵션을 켜거나 `indexer.pipeline_metrics: true`를 명시하면 `Index progress` 로그의 `pipeline`과 `Fetcher.GetPipelineMetrics()`가 수집/디코딩·상태 준비·순차 쓰기의 count/error/누적 ms와 최근 256개 p50/p95/p99, 진행 중 블록 수·준비 payload와 최고값을 제공한다. 기본 설정에서는 새 계측을 실행하지 않는다. 기존/준비 경로를 비교할 때는 양쪽 모두 `pipeline_metrics: true`로 같은 조건을 쓴다. 쓰기 시간은 writer queue·canonical 조회·전체 트랜잭션을 포함하며 DB commit만의 지연이 아니다. RPC 제한 대기는 각 단계에 포함된다.

RPC 왕복이 주된 비용일 때 유리할 수 있지만, canonical 검증과 speculative 조회가 요청 수를 늘린다. 요청 제한이 병목이면 더 느려질 수 있으므로 같은 입력에서 시간과 RPC 수를 함께 비교한다. [통제된 비교](analysis/work-log-2026-10.md#312-1014-상태-준비-고루틴채널-파이프라인)는 운영 SLO나 모든 체인의 개선 보장이 아니다. 필요한 상태가 이미 지워졌다면 이 옵션도 복구하지 못한다.

## 연속 수집과 처리 큐

`acquisition_queue: true`는 최근 블록의 수집·상태 준비를 순차 DB 처리와 분리한다. `state_prefetch: true`가 필요하며 기본값은 꺼짐이다. `multichain.chains[]`에서 같은 옵션을 쓰면 Arc만 켤 수 있다.

```yaml
# 기존 public RPC 제한 유지
rpc:
  rate_limit: 5
multichain:
  chains:
    - id: arc-testnet  # 기존 Arc 항목의 다른 필드는 유지
      acquisition_queue: true
      state_prefetch: true
      queue_blocks: 256
      queue_max_bytes: 268435456
```

첫 단계는 블록·영수증과 나중에 소실될 수 있는 초기 잔액·생성 계약 메타데이터를 확보한다. 처리 큐로 넘기는 즉시 수집 슬롯을 반환하므로 writer의 커밋이나 `chunk_size` 경계가 다음 수집을 막지 않는다. 처리 단계는 높이 순서로 canonical 확인·기능 처리·원자적 커밋을 수행한다. 모든 조회는 기존 체인별 RPC pool과 같은 5 HTTP/s 제한을 공유한다.

`queue_blocks` 기본 256은 쓰는 중인 블록을 포함한다. `queue_max_bytes` 기본 256MiB는 직렬화 모델과 준비 상태 payload를 계산하며 전체 Go heap/RSS의 상한은 아니다. 큐 앞의 작은 수집 창(`2*workers`)은 추가 입력을 보유한다. 개수나 byte 상한에 도달하면 수집을 기다리게 하고, 하나의 입력이 byte 상한을 넘으면 명시적으로 실패한다. 오류·취소·reorg에서는 worker를 종료·join하고 미커밋 큐를 폐기한다. 큐는 메모리에 있으므로 재시작하면 커밋 cursor부터 재수집하며, 이미 소실된 상태를 복구하지 못한다.

10초마다 `Acquisition queue` 로그에서 `target_height`, `acquired_height`, `committed_height`와 큐 크기/바이트를 확인한다. `acquired_height`는 연속한 높이까지 준비가 완료됐다는 의미이며, 불필요해질 수도 있는 speculative 상태 오류를 포함할 수 있다. 커밋된 정확한 데이터와 구분한다. `acquisition_interval`은 실행 중 연속 준비 완료 간격이며 450ms 목표와 비교한다. pipeline 재시작마다 기준 시간이 초기화되므로 전체 retry 대기는 빠진다. 생성/커밋률은 wall clock 높이 차이로 별도 계산한다. 병렬 job 하나의 `acquisition` 시간, `handoff_wait`, `processing_queue_wait`, `ordered_write`, `database_commit`도 별도로 제공한다.

잔액 불일치 보정·준비 API가 없는 custom handler의 후속 상태 RPC는 기존처럼 남아 있고, 필요한 상태가 사라졌으면 블록 전체를 실패시킨다. 큐만으로 지속 생성률보다 낮은 RPC 처리량을 해결하거나 450ms를 보장하지 않는다. [설계와 정확성 범위](analysis/arc-acquisition-queue.md)를 함께 확인한다.

## config.yaml (권장)

### 기본 설정

```yaml
# config.yaml
rpc:
  endpoint: "http://127.0.0.1:8545"    # RPC 엔드포인트 (IPv4 권장)
  timeout: 30s                          # 요청 타임아웃

database:
  driver: "pebble"                      # pebble(기본) | postgres
  path: "./data"                        # PebbleDB 데이터 디렉토리 (driver pebble)
  readonly: false                       # true는 시작 거부. 조회 전용은 node.role: api
  cache_mb: 0                           # Pebble block cache(MB), 0은 128. 범위 조회의 블록이 다 들어가지 않으면 파일에서 다시 읽는다. 멀티체인은 체인마다 이 크기
  postgres:                             # driver postgres일 때
    dsn: ""                             # postgres://user:pass@host:port/db (로그에 남기지 않음)
    schema: ""                          # 테이블을 둘 schema, 비우면 public
    max_conns: 0                        # 연결 풀 상한, 0은 DSN/pgxpool 기본값. facts+writer 병행은 2부터 측정

log:
  level: "info"                         # debug | info | warn | error
  format: "json"                        # json | console

indexer:
  workers: 100                          # 병렬 워커 수 (RPC 부하에 따라 조정)
  chunk_size: 1                         # 배치당 블록 수 (1 = 실시간 모드)
  start_height: 0                       # 예시. full node에서는 필요한 상태가 남은 최근 높이로 정함
  orphan_retention: 1000                # 보관할 reorg 기록 수 (0 = 전부 보관)

api:
  enabled: true
  host: "localhost"                     # 바인딩 호스트 (0.0.0.0 = 외부 접근 허용)
  port: 8080
  enable_graphql: true
  enable_jsonrpc: true
  enable_websocket_keepalive: false     # GraphQL 구독 WebSocket의 keepalive
  enable_rest: true                     # 자주 폴링하는 경로의 REST API (/v1, multi-chain은 /chains/<id>/v1)
  enable_cors: true
  allowed_origins:
    - "*"                               # CORS와 WebSocket Origin 검사의 허용 오리진 (* = 전체 허용)
  trusted_proxies: []                   # X-Forwarded-For/X-Real-IP를 믿을 리버스 프록시 (IP 또는 CIDR)
  keys: {}                              # 키가 필요한 조작(알림 API)의 API key, 라벨: 키 (24자 이상). 없으면 그 조작은 모두 거절
  key_scopes: {}                        # 라벨: [스코프, ...]. 항목이 없는 라벨은 notify_write만 가진다 (아래 "API 키 스코프")
  enable_api_key_auth: false            # true면 /health, /version, /metrics 외 모든 요청이 유효한 키를 요구한다. keys가 있어야 한다. CORS 사전 요청(OPTIONS)은 키 없이 CORS가 먼저 답한다
  max_offset: 10000                     # 목록 offset 상한 (1 이상, 0은 설정 오류). GraphQL, JSON-RPC, REST가 넘는 요청을 저장소를 읽기 전에 거절한다
  rate_limit:
    enabled: true                       # 클라이언트 주소마다 요청 수 제한 (기본 켜짐)
    per_second: 100
    burst: 200
  graphql:
    max_depth: 15                       # 필드 중첩 깊이 상한 (0 = 제한 없음)
    max_complexity: 5000                # 복잡도 상한 (0 = 제한 없음). offset으로 건너뛰는 항목도 센다
    max_execution_time: 12s             # query 한 번의 실행 시간 상한, 연결 대기 포함 (0s = 제한 없음, 음수는 설정 오류). HTTP 쓰기 타임아웃 15s 이상이면 시작할 때 경고한다
    max_subscription_connections: 0     # 서버 전체의 GraphQL 구독 WebSocket 연결 상한 (0 = 제한 없음)
    max_subscriptions_per_connection: 0 # 연결 하나의 구독 수 상한 (0 = 제한 없음)
  jsonrpc:
    max_filters_per_client: 64          # 클라이언트 주소마다 활성 JSON-RPC 필터 상한 (1 이상, 환경 변수 INDEXER_API_JSONRPC_MAX_FILTERS_PER_CLIENT)
    max_execution_time: 12s             # HTTP 요청 하나의 호출 실행 시간 상한, 배치는 함께 쓴다 (0s = 제한 없음, 음수는 설정 오류). HTTP 쓰기 타임아웃 15s 이상이면 시작할 때 경고한다. 데이터를 바꾸는 메서드는 시작했으면 끊지 않는다. 환경 변수 INDEXER_API_JSONRPC_MAX_EXECUTION_TIME, 명령줄 플래그는 없다
    # 경로는 /rpc, /rpc/v1(v1), /rpc/v2(v2)다. 호출 수는 /metrics의 api_jsonrpc_calls_total{protocol,method}다 (API.md).
  max_concurrent_statistics: 2          # 블록 범위나 체인 전체를 읽는 통계 query의 동시 실행 수 (체인마다, GraphQL·REST·JSON-RPC 합산, 0 = 제한 없음, 음수는 설정 오류). 환경 변수 INDEXER_API_MAX_CONCURRENT_STATISTICS, 명령줄 플래그는 없다. 대상 필드는 API.md
  subscription_engine: true             # GraphQL 구독을 구독 엔진으로 전달 (false = 이전 방식)
  subscription_max_catch_up_reads: 2    # fromSequence 재개가 동시에 실행하는 저장된 이벤트 읽기 수 (체인마다, 0 = 기본값 2)
  max_subscription_connections_per_client: 0 # 클라이언트 주소 하나의 구독 연결 상한 (0 = 제한 없음)
  subscription_init_timeout: 0s         # connection_init을 기다리는 시간 (0 = 제한 없음)

  # REST API(refactoring plan R4-4): 클라이언트가 자주 폴링하는 조회를 GET으로 제공한다.
  #   GET /v1/blocks?limit&offset&numberFrom&numberTo&miner
  #   GET /v1/transactions?limit&offset&blockNumberFrom&blockNumberTo&from&to&type
  #   GET /v1/addresses/<address>/balance?blockNumber
  #   GET /v1/addresses/<address>/overview
  #   GET /v1/addresses/<address>/tokens?tokenType
  #   GET /v1/addresses/<address>/transactions?limit&offset&after
  #   GET /v1/stats/miners?limit&fromBlock&toBlock
  #   GET /v1/stats/network?fromTime&toTime        (둘 다 필수, unix 초)
  # 경로마다 고정된 GraphQL 문서를 같은 resolver로 실행하므로, 응답은 그 GraphQL 응답과
  # 같다({"data": ...}, resolver 오류가 있으면 "errors"). 필드는 indexer-frontend가 같은
  # 조회에서 묻는 것이다. limit은 1~100. 숫자는 10진수, 주소는 hex다. 잘못된 인자는 400,
  # 요청한 값 자체를 못 얻으면 500이다. 성공 응답에는 ETag와 Cache-Control:
  # public, max-age=1이 붙고, If-None-Match가 맞으면 본문 없이 304로 답한다. after 커서는
  # 주소별 거래에만 있다(blocks·transactions는 블록 범위로 읽어 offset으로 넘긴다).
  # 서버는 성공한 응답을 Cache-Control과 같은 1초 동안 보관해, 같은 경로와 인자를 묻는
  # 요청에 다시 실행하지 않고 돌려준다. 보관된 응답이 없을 때 함께 도착한 같은 요청들은
  # 한 번의 실행을 나눠 받는다(singleflight, R4-5). 그래서 응답은 최대 1초 늦을 수 있다.

  # 공개 API 보호(refactoring plan R4-3):
  # - 클라이언트 주소: 연결 상대(peer)의 주소다. X-Forwarded-For와 X-Real-IP는 연결이
  #   trusted_proxies에서 왔을 때만 믿는다. 누구나 이 헤더를 쓸 수 있기 때문이다.
  #   X-Forwarded-For는 오른쪽부터 읽어 trusted_proxies가 아닌 첫 주소를 클라이언트로
  #   본다. 그 왼쪽은 클라이언트가 쓴 값이라 믿지 않는다. 리버스 프록시 뒤에서
  #   trusted_proxies를 비워 두면 모든 요청이 프록시 주소 하나로 보여 rate limit을 함께
  #   쓰게 된다. 그런 요청이 처음 오면 경고 로그를 한 번 남긴다.
  # - rate_limit: 클라이언트 주소마다 초당 per_second개, 한 번에 burst개까지 받고,
  #   넘으면 429와 Retry-After: 1로 답한다. /health와 /metrics도 포함된다.
  # - CORS: 허용 오리진에서 온 요청에만 CORS 헤더를 붙인다. "*"이면
  #   Access-Control-Allow-Origin: *로 답하고, 목록이면 그 오리진을 그대로 돌려준다.
  #   Access-Control-Allow-Credentials는 보내지 않는다(API는 쿠키를 쓰지 않는다).
  # - WebSocket(/graphql/ws, /chains/<id>/graphql/ws): 브라우저는 WebSocket에
  #   CORS를 적용하지 않으므로 서버가 Origin을 검사한다. Origin이 없는 클라이언트(브라우저가
  #   아님), 허용 오리진, 서버 자신의 호스트만 받고 나머지는 403으로 거절한다.
  # - graphql: 요청을 실행하기 전에 깊이와 복잡도를 계산한다. 필드는 1이고, 페이지를 묻는
  #   필드(pagination: {limit}, limit, first 인자)의 하위 필드는 행 수만큼 곱한다. 예를 들어
  #   blocks(pagination: {limit: 100}) { number hash }는 1 + 100 × 2 = 201이다. 변수로 준
  #   페이지 크기도 읽는다. 넘으면 실행하지 않고 오류(extensions.code: QUERY_TOO_DEEP 또는
  #   QUERY_TOO_COMPLEX, extensions.limit)로 답한다. 기본값은 GraphQL 도구의 introspection
  #   쿼리(깊이 13)와, indexer-frontend 쿼리 중 가장 비싼 것을 100행 페이지로 물었을 때의
  #   복잡도(약 2,200)를 받아들인다. 페이지 안에 다시 페이지를 묻는 쿼리
  #   (blocks 100개마다 트랜잭션 100개 등)는 거절된다.
  # - graphql 구독 상한: 기본값 0은 제한 없음이다. 음수는 시작할 때 설정 오류다. 엔진
  #   전달과 직접 전달(subscription_engine: false)에 똑같이 적용한다.
  #   - max_subscription_connections: /graphql/ws와 multi-chain의 /chains/<id>/graphql/ws를
  #     모두 합친 서버 전체의 연결 수다. 체인마다 따로 세지 않는다. 넘는 연결은 업그레이드
  #     전에 HTTP 429와 JSON 본문({"code":"SUBSCRIPTION_REFUSED","error":"too many
  #     connections"})으로 거절한다. /v1/subscriptions/stream이 키의 연결 수를 넘긴 요청을
  #     거절하는 방식과 같다. 브라우저의 WebSocket은 상태 코드를 알려 주지 않아 비정상
  #     종료(1006)로 보인다. 연결이 끝나면 자리가 돌아온다.
  #     keepalive를 끈 상태에서 소리 없이 사라진 연결은 TCP keepalive가
  #     알아챌 때까지 자리를 차지한다. /v1/subscriptions/stream은 세지 않는다.
  #     클라이언트를 구분하지 않는 전체 상한이다. 공개 서버에서는 앞단 프록시로 주소마다의
  #     연결 수도 함께 제한한다.
  #   - max_subscriptions_per_connection: 연결 하나에서 동시에 도는 구독 수다. 넘는
  #     subscribe는 그 id에 error 메시지(extensions.code: TOO_MANY_SUBSCRIPTIONS,
  #     extensions.limit)를 보낸다. 연결과 다른 구독은 그대로다. complete를 보내면 자리가
  #     돌아온다. 이미 쓰는 id를 다시 보낸 subscribe는 새 구독으로 세지 않는다.
  # - subscription_max_catch_up_reads: fromSequence로 재개하는 구독이 아웃박스를 동시에
  #   읽는 수다. 따라잡기 전체가 아니라 읽기 한 번만 센다. 느린 클라이언트를 기다리는
  #   동안에는 자리를 잡지 않는다. 가까운 위치(sequence 256개 단위)에서 재개하는 구독은
  #   읽기 하나를 나눠 받는다. 차례를 포함해 읽기를 10초 넘게 기다리면 그 구독만
  #   error(extensions.code: RETRY_LATER, extensions.retryAfterMs)로 끝난다.
  # - max_subscription_connections_per_client: 클라이언트 주소(rate_limit과 같은 주소)마다
  #   /graphql/ws와 /chains/<id>/graphql/ws를 합친 연결 수다. 넘는 연결은 전체 상한과 같이
  #   업그레이드 전에 HTTP 429로 거절한다. NAT 뒤의 사용자들은 주소 하나를 함께 쓴다.
  # - subscription_init_timeout: 이 시간 안에 connection_init을 보내지 않은 구독 연결을
  #   close 4408로 닫는다.
  # - max_offset: 목록의 offset은 저장소가 건너뛸 항목을 하나씩 읽고 버리므로 비용이 offset에
  #   비례한다(커서 after는 깊이와 무관하다). offset이 상한(기본 10,000)을 넘으면 저장소를 읽지
  #   않고 거절한다. GraphQL은 extensions.code: OFFSET_TOO_LARGE(extensions.offset, extensions.limit,
  #   HTTP 200), JSON-RPC는 -32602(data.code: OFFSET_TOO_LARGE), REST /v1은 HTTP 400이다. 체인 확장의
  #   목록도 같다. 상한과 같은 값은 통과한다. JSON-RPC는 offset 키를 encoding/json처럼 대소문자
  #   구분 없이 찾는다("OFFSET", "Offset"도 같다). 상한은 음수를 따지지 않고, 음수가 어떻게 되는지는
  #   이전 동작 그대로 API마다 다르다. GraphQL과 대부분의 JSON-RPC 방법은 0으로 읽고, REST /v1은
  #   HTTP 400이며, stablenet systemcontracts JSON-RPC(getProposals, getMintEvents, getBurnEvents)는
  #   음수를 저장소에 그대로 넘긴다. 깊은 페이지는 after 커서(pageInfo.endCursor, JSON-RPC nextCursor)나
  #   블록 범위로 읽는다. REST는 after를 받는 경로(addresses/<address>/transactions)에서만 after를
  #   권하고 blocks, transactions는 블록 범위(numberFrom/numberTo, blockNumberFrom/blockNumberTo)를
  #   권한다. Etherscan 호환 /api는 page/offset 인자가 없어 해당하지 않는다.
  #   max_offset을 10,000보다 크게 올려도 블록 범위 없는 GraphQL transactions/logs의 10,000 한도는
  #   그대로다. 그 두 질의는 offset이 10,000을 넘으면 따로 오류("offset above 10000 requires a block
  #   range")를 낸다(extensions.code 없음). 프로그램이 만드는 pkg/api Config의 MaxOffset은 0이면
  #   기본값(10,000), 음수이면 상한 없음이다. 설정 파일의 값은 1 이상이어야 한다.

  # 요청 크기와 호출 상한(고정값, 설정으로 바꾸지 않는다):
  # - 복잡도의 offset: offset을 준 목록 필드는 건너뛰는 50개마다 1(올림)을 더한다. 필드가 나올
  #   때마다 더하고, 바깥 목록이 있으면 그 행 수를 곱한다. offset 10,000은 200, 1,000 이하는 20
  #   이하다. 값은 리터럴, 변수, 변수 기본값, pagination 객체 변수, reorgs(offset:), 알림
  #   filter.offset에서 읽는다. pagination.after를 준 페이지는 저장소가 커서부터 읽으므로 더하지
  #   않는다. blocks는 offset으로 블록 번호를 계산하므로 더하지 않는다. transactions, logs,
  #   dynamicContractEvents와 체인 확장의 목록은 after와 함께 주어도 더한다. max_offset을 넘는
  #   offset은 OFFSET_TOO_LARGE다. 다만 offset을 빼고도 max_complexity를 넘는 요청은
  #   QUERY_TOO_COMPLEX가 먼저다. REST와 JSON-RPC는 복잡도를 세지 않는다.
  # - 복잡도: limit를 생략하거나 0 이하로 준 페이지 필드는 그 리졸버가 돌려주는 기본
  #   행 수로 계산한다(대부분 10, tokens·tokenHolders·reorgs 20, dynamicContractEvents 100;
  #   executionCalls는 기본 50행이지만 커버리지 항목 때문에 최소 128행으로 계산한다).
  #   연산 정의의 변수 기본값(query($p: PaginationInput = {limit: 100}))도
  #   요청이 변수를 보내지 않으면 그 값으로 계산한다. 숫자를 문자열로 보낸 변수("1000")도
  #   실행기와 같게 정수로 읽는다. limit를 주지 않으면 비용이 이전보다
  #   커지므로, 행이 적으면 limit를 명시한다. 프래그먼트는 연산마다 이름별로 한 번만 계산한다.
  # - 목록 limit: tokens, tokenHolders, searchTokens, search는 limit 0 이하를 기본 행 수(20, 20, 10, 10)로 읽고
  #   100을 넘으면 100으로 자른다. 이전에는 0 이하가 저장소 전체를 읽었다. offset이 음수이면 0으로 읽는다.
  # - /graphql 본문 1 MiB: 넘으면 HTTP 413, extensions.code: REQUEST_TOO_LARGE.
  # - /api(Etherscan 호환) POST 본문 2 MiB: 넘으면 HTTP 413과 status "0" 응답.
  # - JSON-RPC 본문 2 MiB, 배치 100개. 배치는 항목마다 rate_limit 토큰을 쓴다(첫 항목은
  #   요청이 이미 썼다). 토큰이 모자라면 아무 항목도 실행하지 않고 HTTP 429, Retry-After: 1,
  #   JSON-RPC 오류 -32005로 답한다. 클라이언트가 끊으면 남은 항목은 실행하지 않는다.
  # - JSON-RPC 배치의 응답: 인코딩한 합 32 MiB. 넘긴 항목과 그 뒤 항목은 -32060 "response too large"이고
  #   뒤 항목은 실행하지 않는다. 100개의 큰 결과를 한꺼번에 들고 있지 않기 위해서다. 단일 호출은 예외다.
  # - eth_getLogs, eth_getFilterLogs: 한 번에 최대 10,000블록, 최대 10,000행.
  #   넘으면 JSON-RPC 오류 -32060(LimitExceeded). v1에서는 toBlock이 0이거나 earliest여도 최신 높이까지로
  #   계산한다(v2는 블록 0까지다. API.md "v2의 로그와 필터"). 그래서 체인이 10,000블록을 넘으면 fromBlock 없이 보낸 요청(0부터 최신까지)은
  #   실패하므로 범위를 지정해야 한다. 범위는 호출마다 한 번 정해진다. fromBlock이 toBlock보다
  #   크면 go-ethereum처럼 오류 -32000 "invalid block range params"로 답하고 저장소를 읽지 않는다
  #   (eth_newFilter도 명시한 역순 범위를 거절한다). v2는 한쪽이 latest이면 오류 대신 빈 결과다. 색인된 블록이 없으면 빈 결과다. 제네시스 블록의
  #   blockHash도 빈 결과다(로그가 없다). eth_getFilterChanges는 이 범위 상한을 받지 않는다.
  # - JSON-RPC 필터(eth_newFilter, eth_newBlockFilter, eth_newPendingTransactionFilter): 서버 전체에서
  #   활성 필터 4,096개, 클라이언트 주소마다 api.jsonrpc.max_filters_per_client개(기본 64). 넘으면 -32060.
  #   클라이언트 주소는 rate_limit이 쓰는 값과 같다(연결의 peer, 또는 trusted_proxies의 프록시가 전달한
  #   주소). eth_uninstallFilter나 만료(5분 동안 조회 없음)가 슬롯을 돌려준다. 요청에 주소가 없는
  #   내부 호출은 하나의 대체 버킷을 함께 쓴다. trusted_proxies 없이 리버스 프록시 뒤에 두면 모든
  #   클라이언트가 프록시 주소 하나로 보여 상한을 함께 쓴다.
  #   상한은 주소 하나 기준이므로 주소를 많이 가진 클라이언트(예: IPv6 /64)는 rate_limit과 마찬가지로
  #   서버 전체 4,096개를 채울 수 있다.
  #   필터 하나의 크기도 묶는다. 토픽 자리 4개, 자리마다 값 1,000개, 주소 1,000개(go-ethereum과 같다).
  #   넘으면 eth_newFilter와 eth_getLogs가 -32602로 거절한다.
  #   필터 ID는 128비트 난수(0x + 32자리 hex)다.
  # - rate_limit이 기억하는 클라이언트 주소는 65,536개다. 넘으면 가장 오래 쓰지 않은
  #   주소부터 잊고, 그 주소가 돌아오면 새 버스트를 받는다.
  # - 알림 CEL 표현식 캐시: 4,096개(가장 오래 쓰지 않은 것부터 버린다).
  # - /v1/subscriptions/stream: 클라이언트가 보내는 메시지는 4 KiB까지. 넘으면 서버가 close 1009로 닫는다.

  # 구독 엔진(refactoring plan R3-3): 이벤트 버스에는 엔진 하나만 구독하고, 엔진이
  # 구독 종류(newBlock, logs 등)마다 이벤트를 한 번 직렬화해 조건이 맞는 연결에 같은
  # 바이트를 넣는다. 연결마다 대기열은 eventbus.subscriber_buffer_size개까지이고, 넘치면
  # 그 연결만 끊는다. 끊기 전에 구독마다 오류(extensions.code: SLOW_SUBSCRIBER,
  # extensions.resumeFrom: 그 연결의 어느 구독에든 보내지 못한 가장 작은 sequence)를 보내고
  # close 1008로 닫는다. 소켓까지
  # 막힌 클라이언트는 오류를 받지 못하므로, 마지막으로 받은 sequence 다음부터 다시
  # 구독한다. "next" 메시지에는 extensions.sequence(체인 안의 이벤트 번호)가 붙는다.
  # false는 구독마다 이벤트 버스를 직접 구독하던 이전 방식(가득 차면 버림)으로 되돌린다.
  #
  # 재동기화(R3-4, eventbus.outbox가 켜져 있을 때): 구독 변수 fromSequence: N을 주면
  # outbox에 남은 N 이후 이벤트를 먼저 보내고 실시간 이벤트로 이어 간다. 각 sequence는
  # 한 번씩, 순서대로 온다. 끊긴 클라이언트는 마지막으로 받은 sequence + 1(또는 오류의
  # resumeFrom)로 다시 구독한다. 처음 붙는 클라이언트는 snapshot부터 시작한다:
  # { streamSequence }로 위치 S를 읽고, 필요한 상태를 조회하고, fromSequence: S+1로
  # 구독한다(두 조회 사이에 commit된 변경은 이벤트로 다시 올 수 있으니 블록 번호와 hash로
  # 한 번만 반영한다). N 이후가 이미 지워졌으면(outbox_retention) SEQUENCE_TOO_OLD
  # 오류(extensions.oldest)가 오고, snapshot부터 다시 시작한다. outbox가 꺼져 있으면
  # RESUME_UNSUPPORTED 오류가 오고 streamSequence는 null이다.

```

제거한 `/ws` hub의 설정은 v0.5.0에서 없앴다. 설정 파일에 `api.enable_websocket`이 있으면 모르는 키로 시작하지 않고, `--websocket`은 모르는 플래그다. `INDEXER_API_WEBSOCKET`은 값이 있으면 무시하고 시작할 때 경고한다. 구독은 GraphQL의 `/graphql/ws`를 쓴다.

PostgreSQL의 `max_conns`는 Store 전체 pool 상한이며 멀티체인은 체인별,
추가 프로세스는 별도 예산이다. 운영 초안/native execution의 pool4·part2·API1을
유지하고 별도 write pool을 만들지 않는다. source 검증은 기존 bound transaction의
generation fence를 재사용한다. 일반 facts 경로의 명시적1/2/기본0 예산은 자동
증액하지 않으며0은 DSN/pgxpool 기본값이다. 현재 [facts 연결 계약](SOURCE_FACTS.md#db-연결과-api-예약)을 따른다.

단일 체인 `node.role: all`에서 `database.postgres.max_conns: 4`를 명시하면 root API의 짧은 projection SQL에 최소1개를 예약한다. 같은 pool 안의 사용 가능한 일반 연결도 짧게 빌려 병렬 조회하므로 연결을 추가하지 않고 총4개를 유지한다. source/commit 검증은 원래 Store의 bound transaction을 우선 사용한다. API/ingest 전용 역할과1/2/default0·다른 예산은 자동 변경하지 않는다. read-only Store는 예약하지 않는다. SDK 직접 API 생성은 `api.Config.ReserveQueryReader`(기본 false)로 선택한다. source snapshot/멀티체인 route/무거운 조회와 추가 worker 예산은 별도 측정 대상이다. [계측·수명·측정 범위](SOURCE_FACTS.md#api-진단과-오류-판정)를 따른다.



### 기능을 나중에 켜기

색인한 DB에서 꺼져 있던 기능을 켜면 그 기능이 놓친 블록을 저장된 블록으로 backfill한다. 순서와 무관한 기능은 수집하면서 background로, 그 밖의 기능은 수집 전에 처리한다. declared 모드는 [선언형 수집](#선언형-수집-featuresrecords-indexermode)을 따른다.

- backfill은 저장된 첫 블록부터 시작한다. `indexer.start_height`로 중간부터 색인한 DB도 같고, 그 뒤에 설정값을 바꿔도 같다. 상태를 읽는 기능의 노드 상태 검사도 같은 블록을 본다.
- 저장된 범위 중간에 빈 블록이 있으면 건너뛰지 않는다. 수집 전 backfill은 시작을 멈추고, background backfill은 경고를 남기며 다시 시도한다.
- 기능이 꺼져 있거나 backfill이 끝나기 전에 reorg가 일어나면 되돌린 블록은 처리한 것으로 치지 않는다. 새 블록은 켜 둔 수집 경로나 다음 backfill이 처리한다.
- backfill한 블록은 되돌리기 기록을 지운다. 그래서 늦은 backfill 직후의 reorg가 그 블록까지 닿으면 indexer는 멈춘다(`reorganization deeper than the indexer can roll back`). 이때는 [재인덱싱](#재인덱싱-reindex)한다.

### Account Abstraction (EIP-4337)

`enabled`의 기본값은 true다(키를 생략하면 켜진다). UserOp(ERC-4337)과 모듈(ERC-7579) 색인을 함께 켜고 끈다.

```yaml
account_abstraction:
  enabled: true
features:
  aa.erc4337:
    entry_points:                       # 알려진 EntryPoint(v0.6 0x5FF137D4…, v0.7 0x0000000071727De2…) 외에 색인할 것
      - address: "0xEf6817fe73741A8F10088f9511c64b666a338A14"   # poc-contract EntryPoint (chain 8283 배포 기록)
        version: "v0.9"                 # v0.6, v0.7, v0.8, v0.9 중 하나
```

- UserOp는 색인할 EntryPoint가 낸 `UserOperationEvent`만 읽는다. 알려진 두 주소와 `features.aa.erc4337.entry_points`에 적은 주소가 그 대상이다. 같은 이벤트는 누구나 낼 수 있으므로 서명만으로 찾지 않는다.
- 버전은 저장하는 UserOp의 `entryPointVersion` 이름표다. v0.6~v0.9는 indexer가 읽는 세 이벤트(`UserOperationEvent`, `AccountDeployed`, `UserOperationRevertReason`)가 같아 해석이 바뀌지 않는다. UserOp의 calldata·gas 필드는 이벤트에 없어 어느 버전이든 비워 둔다.
- 주소 형식이 틀리거나, 버전이 목록에 없거나, 같은 주소를 두 번 적거나, 알려진 주소에 다른 버전을 적으면 시작할 때 오류가 난다.
- 멀티체인 모드에서는 체인 항목의 `features`(`multichain.chains[].features.aa.erc4337`)에 체인마다 적는다.
- 이미 색인한 DB에 주소를 더하면 그 뒤 블록부터 색인된다. 앞선 블록의 UserOp까지 필요하면 재색인한다. 다시 채우는 경로를 두지 않은 이유는 bundler·paymaster 통계가 누적 값이라 같은 블록을 두 번 처리하면 두 번 세기 때문이다.
- `account_abstraction.entry_point_addresses`는 지원하지 않는다(시작 로그에 경고). 버전을 적을 수 없고, 프로세스 전체 설정이라 체인마다 다르게 줄 수 없기 때문이다.

### System Contracts (Stable-One)

```yaml
system_contracts:
  enabled: true
  source_path: ""                       # 시스템 컨트랙트 소스 경로
  include_abstracts: false
```

### 토큰 holder (token.holders)

기본으로 꺼져 있고 `token.transfers`가 필요하다. 켜면 블록의 ERC-20 전송으로 holder 잔액, holder 수, 전송 수를 기록한다.
GraphQL `tokenHolders`, `tokenHolderCount`, `tokenBalance`, `tokenHolderStats`가 이 기록으로 답한다. 끄면 답이 비어 있다.

```yaml
features:
  token.holders:
    enabled: true
```

- ERC-721 전송과 체인의 native coin 컨트랙트는 세지 않는다.
- 체인 profile이 native 잔액을 보여 주는 토큰(`NativeView`, Arc의 `0x3600…`)으로 정의한 토큰은 세지 않는다. 그 토큰의 holder 조회는 비어 있다.
- 이미 색인한 DB에 켜면 시작할 때 저장된 블록을 순서대로 다시 읽어 채운다. 그동안 색인은 시작하지 않는다.
- 선언형 수집(`indexer.mode: declared`)에서는 켤 수 없다. 블록 전체가 필요한 기능이다.
- 실행 모드에서는 처음부터 켜야 한다. anchor를 지난 뒤에 켜면 시작하지 않는다.
- 잔액은 이벤트로 계산하므로 컨트랙트의 `balanceOf`와 다를 수 있다. 한계는 [API.md](API.md)의 "토큰 holder 조회"에 적었다.
- 잔액을 범위 안으로 보정한 횟수는 메트릭 `indexer_token_holder_corrections_total{known_token="true|false"}`가 센다.
  `known_token="true"`는 체인 profile이 정의한 토큰이다. 블록을 다시 처리하면(재시도, 재편성) 다시 센다.
  이 메트릭에는 체인 label이 없어서 멀티체인 모드에서는 모든 체인의 합이다.
- 전송 1건마다 holder 기록을 읽고 쓴다. PostgreSQL에서 새 holder에게 보내는 전송 1,000건인 블록이 기능 없이 약 0.26초,
  켜면 약 3.3초였다(부하가 있는 장비에서 한 번 측정한 값). 전송이 초당 약 300건을 넘는 체인에서는 색인이 뒤처진다.

### DEX (dex.pools, dex.trades)

두 기능은 기본으로 꺼져 있다. `dex.pools`가 시장(풀, 페어, 선물 시장)을 등록하고 상태·유동성·주문을 기록하며, `dex.trades`(dex.pools 필요)가 등록된 시장의 체결을 기록하고 `dexTrade` 이벤트를 낸다.

```yaml
features:
  dex.pools:
    enabled: true
    venues:
      - type: uniswap_v3                # PoolCreated를 내는 factory
        factory: "0x077Bb7aA6d918D87692c7E07C97ED197240bb8C4"   # StableNet testnet(8283)
      - type: uniswap_v2                # PairCreated를 내는 factory
        factory: "0x..."
      - type: perp_orderbook            # 무기한 선물 주문장
        engine: "0x..."                 # MarketCreated를 내는 engine
        order_manager: "0x..."          # 주문·체결 이벤트를 내는 order manager
  dex.trades:
    enabled: true
```

- 설정에 적은 factory와 engine이 낸 등록 이벤트만 시장으로 인정한다. 같은 이벤트는 누구나 낼 수 있기 때문이다. 등록되지 않은 컨트랙트의 Swap 등은 무시한다.
- 체결 가격은 quote/base를 1e18배 한 정수다. 토큰 소수 자릿수는 적용하지 않은 원시 단위다. AMM은 token0이 base, token1이 quote이고, 풀에서 base가 나가면 taker의 매수다.
- 선물 `matchOrders`는 `OrderPartiallyFilled` 두 개와 `OrdersMatched`를 낸다. 이를 체결 하나로 기록한다. 운영자를 상대로 한 `fillOrder`와 `MarketOrderExecuted`도 각각 체결이다.
- 색인 시작 높이보다 먼저 만들어진 시장과 주문은 알 수 없으므로, 그 체결은 기록되지 않는다. 시장이 만들어진 높이부터 색인하거나 backfill한다.
- 기능 설정 절에서 `enabled` 외의 키는 그 기능이 읽는다. 기능이 모르는 키를 쓰면 시작할 때 오류가 난다.
- GraphQL: `dexMarkets`, `dexMarket(address, marketId)`, `dexTrades(market, marketId)`, `dexTradesByTrader(trader)`, `dexLiquidityChanges(market)`, `dexOrders(market, marketId)`, `dexOrder(manager, id)`. 목록은 최신순이고 `pagination.after`와 `pageInfo.endCursor`로 넘긴다(전체 개수는 없다). 구독 `dexTrade(markets: [...])`는 체결의 블록이 색인될 때 그 체결을 보낸다. `markets`를 주면 그 시장 주소의 체결만 받는다. reorg로 블록이 되돌려지면 그 블록의 체결을 `removed: true`로 다시 보낸다(`reorg` 이벤트 뒤, 새 체결보다 먼저, 최신 체결부터). 받은 쪽은 같은 블록·log index의 체결을 지운다.
- reorg: 시장, 체결, 주문, tick, 남은 주문 목록, 캔들, 시계열은 모두 블록 트랜잭션 안에 저장되므로 rollback이 함께 되돌린다. 호가창은 `reorg` 이벤트에 모든 시장을 다시 읽는다.

### DEX 호가창 (dex.orderbook)

`dex.orderbook`(dex.pools 필요, 기본 꺼짐)은 등록된 시장마다 호가창을 메모리에 둔다. 데이터를 따로 저장하지 않으므로 켜도 backfill은 없다. 질의를 받는 프로세스(`node.role`이 `all` 또는 `api`)가 호가창을 만든다. 멀티체인 모드에서는 아직 만들지 않는다(`dexOrderBook`이 오류를 돌려준다).

```yaml
features:
  dex.orderbook:
    enabled: true
    step_bps: 10             # 풀·페어 호가의 가격 간격(bp), 1~5000
    levels: 20               # 한쪽 호가 단계 수, 1~200
    reconcile_interval: 1m   # 체인 상태와 대조하는 주기, 0이면 대조하지 않는다
```

- 시장마다 actor 하나가 호가창을 가진다. 블록이 시장을 바꾸면(`dexMarket` 이벤트) 또는 reorg가 나면 저장소에서 상태를 다시 읽어 새 호가창으로 통째로 바꾼다. 읽는 쪽은 잠금 없이 그 시점의 호가창을 본다.
- 선물 주문장: 남아 있는(open, partially_filled) 지정가 주문의 남은 수량을 가격별로 합친다. 스탑·익절 주문은 `OrderTriggered` 전까지 `pending`이라 호가창에 없다.
- Uniswap V3: 현재 가격에서 위(asks)·아래(bids)로 `step_bps`씩 움직일 때 풀이 내주거나 받는 수량이다. 초기화된 tick을 지날 때 그 tick의 net 유동성만큼 유동성이 바뀐다(swap과 같다).
- Uniswap V2: reserve 비율이 가격이고, 가격 p까지 움직일 때 base 수량은 √(k/p)의 변화다(k = reserve0·reserve1).
- 수량은 수수료를 빼기 전, 풀이 실제로 내주거나 받는 양이다. 가격·수량은 체결과 같은 원시 단위(가격은 quote/base×1e18)다.
- 대조: `reconcile_interval`마다 호가창을 다시 읽고, 그 호가창의 블록에서 컨트랙트를 `eth_call`로 읽어 비교한다. V2는 `getReserves`, V3는 `slot0`·`liquidity`·각 tick의 `ticks`와, 색인한 tick과 현재 tick이 든 `tickBitmap` 단어, 선물은 남아 있는 주문마다 `getOrder`(상태, 수량, 체결량, 가격)다. 결과는 GraphQL `reconciliation`과 metric `indexer_dex_orderbook_reconciliations_total{venue,result}`(in_sync, mismatch, error)로 보이고, 다르면 경고 로그를 남긴다. 노드가 그 블록의 상태를 가지고 있어야 한다(보통 최근 128블록).
- 대조가 못 잡는 것: V3에서 색인한 tick과 현재 tick이 든 단어 밖의 tick, 선물에서 색인이 모르는 주문(order manager에는 시장별 주문 목록 조회가 없다). 시장은 등록 이벤트부터 색인하므로 보통 둘 다 생기지 않는다.
- GraphQL: `dexOrderBook(market, marketId, levels, stepBps)`는 `bids`(높은 가격부터), `asks`(낮은 가격부터), `midPrice`, `blockNumber`, `reconciliation`을 돌려준다.
- 0009 이전에 `dex.pools`로 색인한 DB는 V3 tick과 pending 상태가 없다. tick이 필요하면 재색인한다.

### 캔들과 시계열 (agg.candles, agg.timeseries)

두 기능은 기본으로 꺼져 있다. 블록의 저장 트랜잭션 안에서 집계를 갱신하므로, rollback하면 그 블록의 몫이 함께 되돌아간다. 집계는 순서와 무관하게 합쳐지므로(시가·종가는 체결 위치로 정한다) 색인된 DB에서 켜면 저장된 블록으로 background backfill한다.

```yaml
features:
  agg.candles:                 # dex.trades 필요
    enabled: true
    intervals: [1m, 5m, 15m, 1h, 4h, 1d]   # <숫자><s|m|h|d>, 30일 이하
  agg.timeseries:
    enabled: true
    series: [chain, dex, token]            # 기본 [chain]; dex는 dex.trades 필요
```

- 캔들: 시장·주기마다 [start, start+interval) 안의 체결로 open, high, low, close(가격은 quote/base×1e18), base·quote 거래량(원시 단위), 체결 수를 둔다. start는 Unix 0부터 주기의 배수다. 체결이 없는 구간에는 캔들이 없다(채우지 않는다).
- 시계열은 UTC 일, ISO 주(월요일 시작), 월마다 점 하나를 둔다.
  - `chain`: 블록 수, 트랜잭션 수, gasUsed, 수수료(gasUsed × 실제 낸 가격, wei), 첫·마지막 블록.
  - `dex`: 시장별 체결 수, base·quote 거래량. `dex.trades`가 같은 블록에서 먼저 실행된다.
  - `token`: 토큰별 전송 수와 ERC-20 전송량. `token.transfers`와 같은 규칙으로 전송을 판별한다(체인의 native coin 컨트랙트는 제외).
- GraphQL: `dexCandles(market, marketId, interval, from, to)`, `chainActivity(period, from, to)`, `dexVolume(market, marketId, period, from, to)`, `tokenTransferVolume(token, period, from, to)`. `from`·`to`는 구간 시작의 Unix 초이고 둘 다 포함한다. 오래된 것부터 `pagination.after`로 넘긴다.
- 0010 이전에 Pebble로 색인한 DEX 체결은 블록별 색인(`/dex/block/`)이 없어 캔들·DEX 시계열에 잡히지 않는다. 재색인한다.

### 선언형 수집 (features.records, indexer.mode)

프로젝트가 필요한 컨트랙트와 이벤트, 시작 블록, 그 로그를 담을 표를 설정으로 적는다(refactoring plan R6-1). `records` 기능이 선언된 표의 로그를 레코드로 저장하고 선언된 키로 찾게 한다.

```yaml
indexer:
  mode: declared            # full(기본): 체인 전체 저장 / declared: 헤더와 선언한 로그만
  finality: finalized       # 확정된 블록만 읽으려면
features:
  records:
    enabled: true
    sources:
      - name: settlement
        address: "0x..."    # 또는 addresses: [...]
        start_block: 1200   # indexer.start_height가 없으면 declared 모드는 여기서 시작
        events:             # 사람이 읽는 시그니처(인자마다 다른 이름 필수) ...
          - "PaymentSettled(address indexed merchant, bytes32 indexed orderId, address device, uint256 amount)"
      - name: vault
        address: "0x..."
        abi: abis/vault.json   # ... 또는 ABI 파일과 이벤트 이름
        events: [Deposited]
    tables:
      - name: receipts      # 소문자 식별자
        source: settlement
        event: PaymentSettled
        keys:               # 조회 키: 이벤트 인자 목록
          - [merchant, orderId]
    rebuild: []             # 정의가 호환되지 않게 바뀌면 지우고 처음부터 다시 채울 표 이름
    v2: false               # true면 표마다 PostgreSQL 테이블 declared_<name>을 만든다
    max_value_bytes: 65536      # v2 전용: string, bytes 값 하나의 길이 상한
    max_array_elements: 256     # v2 전용: 한 행의 배열 원소 수 상한(중첩 포함)
```

- 레코드는 로그 하나이고 (블록, log index)로 식별한다. 같은 범위를 두 번 색인해도 한 번만 저장된다. 필드는 이벤트 인자이고 주소·bytes는 소문자 0x hex, 정수는 10진수, indexed 동적 타입(string, bytes)은 topic hash다.
- 선언된 컨트랙트·이벤트인데 decode되지 않는 로그(인자 indexed 구성이 다른 같은 이름 이벤트)는 경고를 남기고 건너뛴다.
- GraphQL: `records(table, where: [{field, value}], pagination)`. `where`가 없으면 표 전체, 있으면 그 필드들이 선언된 키 하나와 같아야 한다. 값은 저장할 때와 같은 형식으로 맞춘다(주소 대소문자, 0x 정수). 오래된 것부터 돌려주므로 같은 키의 로그가 둘 이상이면 첫 번째가 가장 이른 로그다. v1 표는 값의 범위 조회나 정렬 조회를 약속하지 않는다. 선언한 키의 값이 같은 레코드를 찾거나 표 전체를 오래된 것부터 읽는다.
- `indexer.mode: declared`(`INDEXER_MODE`): 블록마다 헤더(`eth_getBlockByNumber`, 트랜잭션 없이)와 선언한 컨트랙트·이벤트의 로그(`eth_getLogs`)를 한 batch로 읽는다. `indexer.finality: finalized`와 함께 쓰면 확정된 블록은 reorg가 없으므로 1,000블록 범위를 `eth_getLogs` 한 번으로 읽고, 선언한 로그가 있는 블록의 헤더만 읽어 저장하며, 범위마다 한 트랜잭션으로 cursor를 범위 끝으로 옮긴다(노드가 범위를 거부하면 반으로 나눈다). 로그가 없는 블록은 저장하지 않는다. 기능을 나중에 켜면 declared 모드의 backfill은 저장소가 아니라 노드에서 로그를 범위로 다시 읽는다. `--gap-recovery`는 declared 모드에서 쓸 수 없다. 헤더(reorg 판정용)와 레코드만 저장하고 트랜잭션·영수증·로그는 저장하지 않는다. `LogsOnly` 기능(지금은 `records`)만 실행되고 다른 기능을 켜면 시작하지 않는다. API는 GraphQL 확장과 구독만 제공한다(탐색기 조회, REST, JSON-RPC, Etherscan API 없음). 멀티체인에서도 쓸 수 있다: 체인마다 `multichain.chains[].features.records`로 자기 소스와 표를 선언하고, 체인별 API(`/chains/<id>/graphql`)도 GraphQL 확장만 제공한다. `source.era_dir`를 주면 archive 범위의 블록은 era1 파일에서 선언한 로그만 걸러 읽고(노드를 부르지 않는다) 그 뒤는 노드에서 읽는다. 파일에는 주소·topic 색인이 없어 범위의 블록을 모두 decode하므로, 로그가 드문 컨트랙트는 노드의 `eth_getLogs`보다 느릴 수 있다. 멀티체인에서는 `source.era_dir`를 쓰지 않는다(체인 항목에 era 설정이 없다).
- `full` 모드에서도 `records`를 켤 수 있다. 이때는 체인 전체와 함께 레코드를 저장한다.
- 표마다 진행 상태를 따로 기록한다(`/meta/features/records/<표>`, 표 정의의 hash 포함). 색인된 DB에 표를 추가하면 그 표만 background로 backfill한다(다른 표는 다시 처리하지 않는다. declared 모드면 노드에서 1,000블록씩 로그를 다시 읽고, 시작 블록 아래는 읽지 않는다). 표를 지우면 그 표의 레코드는 지운 높이까지로 남고, 같은 정의로 다시 추가하면 이어서 채운다. 이미 색인한 표의 source에 컨트랙트 주소를 더하면(이벤트와 키는 그대로) 그 표를 처음부터 다시 채운다(online backfill, 이미 있는 레코드는 그대로 다시 쓰이고 더한 컨트랙트의 과거 로그가 들어온다). 그 밖의 정의 변경(이벤트, 인자 이름·타입·indexed, 키, 주소 삭제)은 기존 레코드가 옛 정의의 것이므로 시작하지 않는다. 표 이름을 바꿔 새 표로 색인하거나, 그 표를 `rebuild`에 적거나, `--reindex`한다. `rebuild`에 적은 표는 정의가 그렇게 바뀌었을 때만 레코드와 키 항목을 지우고(새 정의 기록과 같은 트랜잭션) 처음부터 다시 채운다(online backfill, declared 모드면 노드에서 다시 읽는다). 다시 채우는 동안 그 표의 조회는 일부만 돌려준다. 정의가 그대로면 적혀 있어도 아무 일도 하지 않으므로 다시 채운 뒤 지우지 않아도 된다. 같은 source를 쓰는 표는 주소 변경이 함께 적용되므로 함께 적어야 한다. 표 단위 기록 이전에 색인한 DB는 첫 시작 때 `records`의 상태를 각 표가 이어받는다.

#### 선언 표 v2 (`features.records.v2`)

`v2: true`면 선언한 표를 모두 PostgreSQL 테이블 `declared_<name>`에 저장한다. 레코드(v1)는 더 쓰지 않는다. 이미 저장한 v1 레코드는 지우지 않는다. 지금은 조회 API가 없다. GraphQL `records`는 v2 표를 거절하고, 행은 SQL이나 `port.DeclaredTableStore`로 읽는다.

- 열은 `block_number`, `log_index`, `tx_hash`, `address`, `block_time`과 이벤트 인자다. 기본 키는 (`block_number`, `log_index`)이고 선언한 키마다 색인이 있다.
- 정수는 `numeric(78,0)`, 주소와 bytes는 `bytea`, `bool`은 `boolean`, `string`은 `text`, 배열과 tuple은 `jsonb`다. indexed 동적 타입은 topic hash(`bytea`)다.
- `jsonb` 안의 정수는 10진 문자열이고 주소와 bytes는 소문자 0x hex다. tuple은 필드 이름을 키로 하는 object다.
- 표 이름은 42바이트까지다. `block_number`처럼 고정 열과 이름이 같은 인자는 쓸 수 없다.
- PostgreSQL에서만 동작한다. Pebble과 `source.execution`에서는 시작하지 않는다.
- 값이 상한을 넘거나 NUL 문자, 잘못된 UTF-8이 있는 로그는 행 전체를 건너뛴다. 색인은 계속된다. `indexer_declared_rows_skipped_total{table,reason}`가 세고, 표와 이유마다 경고를 한 번 남긴다.
  - `reason`: `bytes_over_limit`, `elements_over_limit`, `nul_character`, `invalid_utf8`
- 테이블은 색인 프로세스가 시작할 때 만든다. `node.role: api` 프로세스는 테이블이 없으면 시작하지 않는다.
- v1에서 v2로 바꾸면 v2 테이블을 비우고 저장된 블록부터 backfill한다. `rebuild`에 적지 않아도 된다.
- 컨트랙트를 더하거나 상한을 올리면 처음부터 다시 backfill한다. 이미 있는 행은 그대로 두고, 전에 건너뛴 로그가 들어온다.
- 상한을 낮추거나, v2에서 v1로 되돌리거나, 그 밖에 정의를 바꾸면 시작하지 않는다. `rebuild`에 적으면 새 정의로 다시 채운다.
  - 테이블 삭제, 재생성, 새 정의 기록은 트랜잭션 하나다. 그 전에 실패하면 옛 테이블이 그대로 남는다.
  - 테이블을 읽는 다른 트랜잭션이 5초 안에 끝나지 않으면 시작이 실패한다. 다시 시작하면 다시 시도한다.
  - 다시 채우는 동안 읽으면 그때까지 저장한 행만 돌아온다. 끝났는지는 `/meta/features/records/<표>` 상태의 gap이 없는 것으로 안다.
  - 옛 정의로 떠 있는 `api` 프로세스는 열이 달라졌으면 조회가 실패한다. 새 설정으로 다시 시작한다.
- 설정에서 뺀 표는 테이블이 남는다. 재편성으로 되돌린 블록의 행은 계속 지워지고, 다시 넣으면 이어서 채운다.
- 정의가 바뀌었는데 테이블에 행이 없으면, 색인 프로세스가 시작할 때 지금 정의로 테이블을 다시 만든다. `--reindex`로 비운 뒤에도 같다.

### Contract Verification

```yaml
verifier:
  enabled: true
  solc_bin_dir: ""                      # solc 바이너리 디렉토리
  solc_cache_dir: ""                    # solc 캐시 디렉토리
  max_compilation_time: 120             # 최대 컴파일 시간 (초)
  auto_download: true                   # solc 자동 다운로드
  allowed_versions: []                  # 쓸 수 있는 solc 버전. 비우면 모두 허용
  allow_metadata_variance: false        # 메타데이터 차이 허용
```

- 바이트코드 비교는 정확 일치만 인정한다. 검증 경로(`verifysourcecode`, GraphQL `verifyContract`)는 `allow_metadata_variance` 값과 관계없이 컴파일러가 메타데이터를 붙인 코드라면 끝의 메타데이터를 떼고 비교하고, 불변 변수 위치도 같은 방식으로 가린다. 붙였는지는 solc 출력의 `metadata`로 판단한다. Yul 소스나 `settings.metadata.appendCBOR: false`처럼 붙이지 않는 컴파일은 아무것도 떼지 않으므로 불변 변수 자리를 뺀 코드 전체가 같아야 한다. 메타데이터를 붙여 배포한 컨트랙트를 `appendCBOR: false`로 검증하면 통과하지 않는다. 배포할 때와 같은 설정을 써야 한다. Standard JSON의 `outputSelection`에 컨트랙트의 `metadata`가 없으면 검증기가 더해서 컴파일한다. 코드는 달라지지 않는다. 표준이 아닌 JSON(주석, 문자열 안의 탭이나 줄바꿈)은 solc가 받더라도 더하지 못하므로, 이때는 `metadata`를 직접 고른다. 떼는 범위는 마지막 2바이트가 가리키는 길이의 solc 메타데이터뿐이다. 메타데이터 뒤에 바이트가 더 붙었거나 길이가 맞지 않으면 불일치다. 이 설정은 `CompareBytecode` 호출에서만 의미가 있다. 그 밖의 차이는 모두 불일치다. 예전의 93% 유사도 판정은 없어졌다.
- 검증 경로는 메타데이터를 뗄 때도 항목별로 비교한다. 컴파일한 코드에 메타데이터가 있으면 배포 코드에도 있어야 하고, `solc`와 `experimental` 항목은 유무와 값이 같아야 한다. 그래서 요청한 컴파일러 버전이 배포 메타데이터의 버전과 다르면 코드가 같아도 거절한다. 0.5.8 이하의 solc는 `solc` 항목을 쓰지 않으므로 그 버전끼리는 메타데이터로 구별하지 못한다. 다를 수 있는 것은 소스 해시(`ipfs`, `bzzr0`, `bzzr1`)뿐이다.
- 불변 변수 하나가 코드의 여러 자리에 있으면 배포 코드의 모든 자리가 같은 값이어야 한다. 다르면 불일치다. 값이 맞는지는 판단하지 않는다.
- 라이브러리의 배포 코드에는 라이브러리 자신의 주소가 들어간다. 컴파일 결과에서는 그 자리가 0이다. 검증기는 그 자리에 검증하는 주소가 있을 때만 일치로 본다. 다른 주소면 불일치다. 0이면(제네시스에 넣은 코드) 일치로 본다. 외부 라이브러리를 쓰는 컨트랙트의 링크 주소와는 다른 자리다.
- 검증 기록에는 일치 등급을 남긴다. GraphQL `ContractVerification.matchGrade`로 볼 수 있고, 검증되지 않은 주소는 `null`이다.
  - `exact`: 코드가 일치하고 메타데이터의 소스 해시까지 같다. 불변 변수 자리의 값이 맞는지는 검증하지 않고 등급에도 넣지 않는다.
  - `partial`: 코드는 일치하지만 소스가 같다고 할 근거가 없다. 소스 해시가 다르거나, `bytecodeHash: none`이나 `appendCBOR: false`처럼 소스 해시가 없는 컴파일이다. 컴파일한 코드의 끝을 메타데이터로 읽지 못해 전체를 비교한 경우도 같다.
  - `system`: 시작할 때 등록하는 StableNet 시스템 컨트랙트 기록이다. 코드를 비교하지 않는다.
  - `unknown`: 등급을 남기기 전에 저장한 기록이다. 다시 쓰지 않는다.
- 이름, 생성자 인자, 라이선스는 요청이 보낸 값을 그대로 저장한다. 등급은 이 값들을 보증하지 않는다.
- `auto_download`는 solc를 받을 때 같은 플랫폼 디렉터리의 `list.json`에 적힌 SHA-256과 바이너리를 대조한다. 해시가 다르거나 크기가 128 MiB를 넘거나 목록에 없는 버전이면 설치하지 않는다. 설치는 임시 파일을 거쳐 한 번에 바꾸므로 중간에 끊겨도 실행 파일이 남지 않는다. 목록과 바이너리가 같은 출처이므로 출처 자체가 침해된 경우는 막지 못한다.
- `allowed_versions`는 컴파일에 쓰고 내려받을 수 있는 solc 버전을 제한한다. 비우면 모두 허용한다. 이미 설치한 버전도 목록에 없으면 쓰지 않는다. 목록에 없는 릴리스와 커밋은 `list.json`을 받거나 파일을 찾기 전에 거절한다.
  - `0.8.20`은 `0.8.20`과 `0.8.20+commit.<값>` 요청을 모두 허용한다.
  - `0.8.20+commit.a1b79de6`은 `0.8.20`과 `0.8.20+commit.a1b79de6` 요청을 허용한다. `0.8.20` 요청은 실제로 고른 파일이나 빌드의 전체 버전이 항목과 같아야 한다. 커밋의 16진수는 대소문자를 구분하지 않는다.
  - 커밋까지 적은 항목만 있으면 이름에 커밋이 없는 `solc-0.8.20` 파일은 커밋을 확인할 수 없어 쓰지 않는다. 허용한 커밋의 파일이 있으면 그것을 쓰고, 없으면 `auto_download`가 켜져 있을 때 받는다. 꺼져 있으면 거절한다. `list.json`에 있는 빌드의 커밋이 항목과 다르면 받지 않고 거절한다.
  - 앞의 `v`는 떼고 읽는다. 형식이 틀린 항목이 있으면 검증기를 만들지 못한다. 인덱서는 경고 로그를 남기고 컨트랙트 검증을 끈 채 시작한다.
  - `auto_download`를 켜고 목록을 비우면 시작할 때 경고 로그를 남긴다.
- 내려받은 파일은 `list.json`의 전체 버전으로 저장한다(`solc-0.8.20+commit.a1b79de6`). 설치된 버전을 찾을 때는 요청과 이름이 같은 파일을 먼저 쓴다. 없고 요청에 커밋이 없으면 `solc-0.8.20+commit.<값>` 파일을 쓴다. 이 이름으로 직접 넣어 둔 파일도 공식 빌드와 대조하지 않고 쓴다. `allowed_versions`가 허용하는 이런 파일이 둘 이상이면, `auto_download`가 켜져 있을 때는 `list.json`에 적힌 빌드를 쓴다. 꺼져 있으면 이름을 적은 오류를 돌려주므로 커밋까지 적어 요청한다. 일반 파일과 일반 파일을 가리키는 심볼릭 링크만 쓴다.
- 읽은 `list.json`은 10분 동안 다시 쓴다. 비어 있거나 읽지 못한 목록은 다시 쓰지 않고, 내려받기에 실패하면 다음에 새로 받는다. 새 릴리스는 늦어도 10분 뒤에 보인다. 내려받기는 한 번에 하나만 한다. 순서를 기다리는 요청은 취소할 수 있다.
- 이전 버전은 `allowed_versions`를 모른다. v0.3.x는 무시하므로 버전 제한이 사라진다. 이전 버전은 긴 이름의 파일도 모르므로 `0.8.20` 요청은 그 파일을 찾지 못한다. `auto_download`가 켜져 있으면 다시 받고, 꺼져 있으면 실패한다.
- solc는 실행할 때마다 새로 만든 임시 디렉터리에서 돌고, 그 디렉터리는 끝나면 지운다. 그래서 임시 디렉터리(`TMPDIR`)에 쓸 수 있어야 한다. 다른 파일을 `import`하는 소스는 Standard JSON의 `sources`에 그 파일을 함께 넣는다.
- `max_compilation_time`은 호출자가 마감을 주지 않아도 항상 적용된다. `evmVersion`은 알려진 이름만 받는다.
- Etherscan 호환 `verifysourcecode`와 GraphQL `verifyContract`는 대기 중인 검증 256개, 동시 컴파일 2개라는 상한을 함께 쓴다. 넘으면 `verifysourcecode`는 HTTP 429, `verifyContract`는 `TOO_MANY_PENDING`을 돌려준다. 끝난 Etherscan 작업은 1시간 뒤 사라진다.
- `verifyContract`는 끝날 때까지 응답하지 않는다. 시간 한도는 30초(worker 대기)에 `max_compilation_time`을 더한 값이며 solc 내려받기도 이 안에 든다. 자세한 동작은 [API의 컨트랙트 소스 검증](API.md#컨트랙트-소스-검증)에 있다.
- 이미 검증된 주소의 `verifysourcecode` 요청은 `already verified`로 거절한다. 같은 주소의 작업이 진행 중이면 HTTP 409를 돌려준다.
- 끝난 작업을 보관하는 개수에는 상한(대기 중인 작업을 합쳐 4,096개)이 있다. 넘으면 1시간이 지나지 않았어도 먼저 끝난 것부터 지운다.
- 단일 소스는 Standard JSON으로 감싸 컴파일한다. `optimizationUsed`, `runs`(최적화를 켠 경우만), `evmversion`(Etherscan 호환 API만)을 적용한다. 소스가 Standard JSON이면 그 `settings`를 쓰고 이 값들은 쓰지 않는다.
- 컨트랙트 이름(`contractname`)은 정확히 같아야 한다. 지정한 이름이 없거나 인터페이스처럼 실행 코드가 없으면 실패한다. Standard JSON에서 `file.sol:Name`의 파일 부분은 `sources`의 키와 정확히 같아야 한다. 단일 소스에서 `file.sol:Name`의 파일 부분은 무시한다. 이름을 비우면 실행 코드가 있는 컨트랙트가 하나일 때만 그것을 고르고, 둘 이상이면 이름을 지정하라는 오류를 돌려준다.

### EventBus

```yaml
eventbus:
  type: "local"                         # local만 연결돼 있다. redis | kafka | hybrid는 검증을 통과하지만 쓰이지 않고 시작 시 경고한다
  publish_buffer_size: 1000
  history_size: 100                     # 이벤트 히스토리 버퍼 크기
  outbox: true                          # 블록 이벤트를 outbox에 기록하고 relay가 sequence 순서로 전달
  outbox_retention: 100000              # 가장 느린 소비 그룹 뒤로 DB에 남기는 이벤트 수, 0이면 모두 남김

  # outbox(refactoring plan R3-1): 블록의 이벤트를 그 블록을 저장하는 트랜잭션에 함께
  # 기록한다(`/outbox/<seq>`). relay가 commit 뒤 sequence 순서로 이벤트 버스에 넘기고,
  # 버스가 차 있으면 버리지 않고 기다린다. 이벤트마다 체인 안에서 1부터 빈칸 없이
  # 증가하는 sequence가 붙고(`events.SequenceOf`), 버스는 이미 받은 sequence를 버린다.
  # reorg 이벤트와 제거된 log 이벤트는 되돌리는 트랜잭션에 함께 기록된다.
  # 재색인은 outbox 항목을 지우지만 sequence는 이어간다. outbox: false는 commit 뒤
  # 직접 발행하던 이전 방식(sequence 없음)으로 되돌린다.
  #
  # 소비 그룹(R3-2): relay는 outbox를 `node.id`라는 소비 그룹으로 읽고, 그룹마다
  # 어디까지 받았는지(`/meta/outbox/cursor/<group>`)를 따로 기록한다. 그래서 노드마다
  # 모든 이벤트를 받고, 재시작하면 마지막으로 받은 batch 뒤부터 이어 받는다. 처음 보는
  # 그룹은 시작 시점 뒤에 commit된 이벤트부터 받는다. node.id가 바뀌면 새 그룹이 되므로
  # 이전 그룹이 받지 못한 이벤트는 넘어간다. 전달이 끝난 항목은 지금 소비 중인 그룹 중
  # 가장 느린 그룹보다 outbox_retention개 넘게 뒤처진 것만 지운다.
```

Redis와 Kafka 이벤트 버스는 제거했다. 예전 설정 파일의 `eventbus.redis`, `eventbus.kafka` 섹션은 계속 읽히지만 내용은 버려지고, 시작할 때 경고가 나온다. `INDEXER_EVENTBUS_REDIS_*`, `INDEXER_EVENTBUS_KAFKA_*` 환경 변수도 무시하고 경고한다. `eventbus.type`은 `local`만 쓰인다.

### Multi-Chain

한 프로세스에는 한 바이너리가 링크한 체인만 넣는다. 멀티체인 모드의 모든 체인은 그 바이너리의 체인 검사를 거친다. 그래서 `indexer`(generic EVM)는 StableNet·Arc 체인을, `indexer-stablenet`은 다른 체인을 거부하고 그 체인만 실패로 남긴다(`TestMultiChainAppliesTheChainCheck`). 서로 다른 체인 계열은 체인별 바이너리를 별도 프로세스로 돌린다([테스트넷 초안](../deployments/testnets/README.md)).

> 체인마다 DB를 따로 둔다: `<database.path>/chains/<id>`(PostgreSQL이면 schema `<schema>_<id>`, schema를 비우면 `chain_<id>`. 소문자로 바꾸고 schema 이름에 쓸 수 없는 문자는 `_`로 바꾸며, 두 체인이 같은 schema가 되면 시작하지 않는다). 각 체인은 자기 수집 루프, 이벤트 버스, 기능으로 돌고 `features.*` 같은 공통 설정을 함께 쓴다. 체인 항목에 `features`를 두면 그 체인에서는 같은 이름의 공통 기능 설정을 통째로 바꾼다(`enabled`를 적지 않으면 공통 값). 체인마다 컨트랙트 주소가 다르므로 `records`(선언형 수집)는 보통 체인 항목에 적는다. 루트의 `rpc.endpoint`는 필요 없고(노드 주소와 대체 노드는 체인 항목의 `rpc_endpoint`, `ws_endpoint`, `fallback_endpoints`에 둔다), `rpc.fallback_endpoints`·`rpc.ws_endpoint`·`rpc.record_dir`·`source.era_dir`·`verifier`는 이 모드에서 쓰이지 않는다(시작 시 경고). `chain_id`는 노드가 알려 주는 값과 같아야 그 체인이 시작된다. `--reindex`는 체인 DB마다 적용된다.
>
> 알림은 공통 notifications 설정을 사용하며 체인별 App·DB·서비스에서 평가한다. 설정 API와 stream도 `/chains/<id>/` 아래 해당 체인의 서비스를 사용한다.
>
> API는 체인별 경로로만 열린다: `/chains/<id>/graphql`, `/chains/<id>/graphql/ws`, `/chains/<id>/playground`, `/chains/<id>/rpc`, 체인 목록 `GET /chains`. 루트의 `/graphql`, `/rpc`, `/api`는 없다.

```yaml
multichain:
  enabled: false
  health_check_interval: 30s
  max_unhealthy_duration: 5m             # 현재 자동 중단 timer에 연결되지 않음
  auto_restart: true
  auto_restart_delay: 10s
  chains:
    - id: "stablenet-testnet"
      name: "StableNet Testnet"
      rpc_endpoint: "https://api.test.stablenet.network"
      ws_endpoint: ""                   # 해당 체인의 WS RPC가 있으면 지정
      fallback_endpoints: []                # 선택: 같은 체인의 다른 HTTP(S) 노드. 단일 체인의 rpc.fallback_endpoints처럼 차례로 failover (API로는 노출하지 않음)
      chain_id: 8283
      adapter_type: "auto"              # 자동 감지 또는 등록된 profile/alias: evm | stablenet | stableone | arc
      start_height: 0                   # 예시. 상태가 남아 있는 최근 시작 높이로 정함
      enabled: true
      workers: 100
      batch_size: 10
```

`adapter_type`는 바이너리가 링크한 profile id나 alias를 받는다. 외부 profile도 기존 registry에 등록하면 같은 설정으로 선택할 수 있다. 빈 값, `auto`, 기존 `anvil` 이름은 자동 감지를 선택한다. 등록되지 않은 다른 이름은 멀티체인 시작 전에 거부한다.

### Notifications

```yaml
notifications:
  enabled: false
  allow_private_destinations: false     # true면 webhook·Slack이 내부 주소로도 보낸다 (개발용)
  operator_labels: []                   # 모든 알림 설정을 보고 관리하는 api.keys 라벨 (소유자 없는 예전 설정 포함)
  max_settings_per_owner: 100           # 운영자가 아닌 키 하나가 가질 수 있는 설정 수 (0 = 제한 없음)
  max_streams_per_owner: 4              # 키 하나가 /v1/subscriptions/stream에 동시에 열 수 있는 연결 수
  destination_rate_limit: 10            # webhook은 host마다, Slack은 incoming webhook URL마다 초당 전달 수 (0 = 제한 없음)
  destination_burst: 20                 # 한 번에 보낼 수 있는 수

  webhook:
    enabled: true
    timeout: 10s
    max_retries: 3
    max_concurrent: 10
    verify_destinations: false          # true: 등록·주소 변경 때 webhook 주소가 challenge에 답해야 받는다

  email:
    enabled: false
    smtp_host: "smtp.example.com"
    smtp_port: 587
    smtp_username: ""
    smtp_password: ""
    from_address: "indexer@example.com"
    use_tls: true

  slack:
    enabled: false
    timeout: 10s
    max_retries: 3

  retry:
    initial_delay: 1s
    max_delay: 5m
    multiplier: 2.0
    max_attempts: 5

  queue:
    buffer_size: 1000
    workers: 5
    batch_size: 10
    flush_interval: 5s

  storage:
    history_retention: 720h             # 30일
    max_settings_per_user: 100
    max_pending_notifications: 10000

  # 이벤트 유입(R3-5, eventbus.outbox가 켜져 있을 때): 알림 서비스는 이벤트 버스를
  # 구독하지 않고 변경 스트림을 자기 소비 그룹(notifications)으로 읽는다. 이벤트마다 알림을
  # 설정 id와 sequence로 만든 고정 id로 먼저 저장한 뒤에 다음 이벤트로 넘어가므로, 대기열이
  # 가득 차거나 재시작해도 알림이 사라지지 않고, 같은 이벤트가 다시 와도 알림이 두 번
  # 만들어지지 않는다. 대기열에 못 들어간 알림은 저장된 채 대기하다 flush_interval마다
  # 재시도 처리기가 보낸다. 처음 켠 서비스는 켠 뒤에 commit된 이벤트부터 알린다.
  # outbox가 꺼져 있으면 이전처럼 이벤트 버스를 구독한다.
```

- 알림 API(GraphQL `notificationSettings`·`createNotificationSetting` 등, JSON-RPC `notification_*`)는 `api.keys`의 키를 `X-API-Key` 헤더(또는 `Authorization: Bearer`)로 보낸 요청만 처리한다. 키가 없으면 GraphQL은 `UNAUTHENTICATED`, JSON-RPC는 `-32001`로 거절한다. 모르는 키를 보낸 요청은 어느 경로든 401이다. 나머지 API는 키 없이 열려 있다. 설정이 webhook 주소와 서명 비밀을 담고, 설정을 만들면 서버가 그 주소로 요청을 보내기 때문이다. 설정은 만든 키의 것이다(설정의 `owner`에 그 키의 라벨). 키는 자기 설정과 그 알림만 보고 바꾸며, 다른 키의 설정은 없는 것처럼 보인다(조회는 null, 변경은 not found). 모든 설정의 통계는 운영자만 본다. 설정의 필터(`filter`)는 `addresses`(트랜잭션은 from/to, 로그는 컨트랙트), `topics`(eth_getLogs와 같은 위치별 목록), `minValue`, `event`(인자 이름이 있는 이벤트 시그니처: 그 이벤트의 로그만 맞고 알림의 `data.decoded`에 인자가 decode되어 온다), `participants`(indexed 인자 중 하나가 이 주소인 로그: 토큰 이동의 from 또는 to)를 받는다. 잘못된 주소·topic·시그니처는 등록을 거절한다. 설정의 `delivery`는 알림을 만드는 시점이다. `durable`(기본)은 블록을 저장한 뒤 변경 스트림에서 만들어 빠지거나 두 번 만들어지지 않는다. `fast`는 블록을 받아 저장하기 전에 만든다(fast path). 저장 commit과 relay를 기다리지 않아 빠르지만 at-least-once다: 블록 처리를 다시 하면 같은 이벤트를 다시 평가하며(알림 id가 같아 두 번 만들지는 않는다), 재시작 직후 이미 보낸 알림이 다시 갈 수 있으니 수신 쪽은 `id`로 거른다. fast path의 대기열(블록 1,024개)이 차면 그 블록은 fast 평가에서 빠지고 경고 로그를 남긴다(수집은 기다리지 않는다). reorg 알림은 두 방식 모두 받는다. 블록 수집이 일어나는 프로세스(`all`, `ingest`)에서만 fast 평가를 한다.
- API 키 스코프: 키가 할 수 있는 일은 `api.key_scopes`(라벨: 스코프 목록)로 정한다. 모르는 스코프나 `api.keys`에 없는 라벨은 시작할 때 거절한다. `key_scopes`에 항목이 없는 라벨은 `notify_write`만 가진다(알림 API는 예전처럼 동작). 나머지 스코프는 명시해야 한다. 항목이 있으면 기본값을 대신한다. 라벨에 `[ops_admin]`만 주면 알림 API를 쓸 수 없고(`notify_write`를 같이 적어야 한다), `[]`는 아무 스코프도 주지 않는다.

  | 스코프 | 허용하는 일 |
  | --- | --- |
  | `notify_write` | 알림 API(GraphQL 알림 필드, JSON-RPC `notification_*`), `/v1/subscriptions/stream` |
  | `admin_abi` | JSON-RPC `setContractABI`·`deleteContractABI`, GraphQL `registerContract`·`unregisterContract`(두 변이는 컨트랙트 등록 서비스가 연결된 서버에만 있다. 현재 `pkg/app`은 연결하지 않는다) |
  | `ops_admin` | `GET /subscribers` |
  | `agent_read` | [`/mcp`](#mcp-mcp) |
  | `public_read`, `admin_verify` | 이름만 예약돼 있다. 강제하는 곳이 없다 |

  키가 없으면 GraphQL은 `UNAUTHENTICATED`, JSON-RPC는 `-32001`, HTTP는 401이다. 키는 있으나 스코프가 없으면 GraphQL은 `FORBIDDEN`, JSON-RPC는 `-32002`, HTTP는 403이다. 알림 스트림(`/v1/subscriptions/stream`)도 같다: 키가 없으면 401, `notify_write`가 없는 키는 403(`FORBIDDEN`)이다. `api.keys`가 비어 있으면 스코프가 필요한 호출은 모두 거절한다(개발용 우회는 없다). 동작이 바뀌는 점: 지금까지 키 없이 부를 수 있던 ABI 설정·삭제, 컨트랙트 등록·해제, `/subscribers`는 해당 스코프를 가진 키가 있어야 한다. 소스 검증(GraphQL `verifyContract`, etherscan `verifysourcecode`)은 키 없이 공개로 둔다. 남용은 이미 검증된 컨트랙트 덮어쓰기 거절, 컴파일과 잡 상한, 요청 속도 제한으로 막는다. 운영자 라벨(`notifications.operator_labels`)은 스코프를 따로 얻지 않는다.
- 스트림 채널: 설정의 `type`이 `stream`(GraphQL `STREAM`, `destination`은 빈 객체)이면 알림을 그 설정을 만든 키의 스트림 연결로 보낸다. 같은 키로 `/v1/subscriptions/stream`에 WebSocket으로 연결한다(키는 `X-API-Key` 헤더 또는 `Authorization: Bearer`. 이 경로는 [`api_key` 질의 인자를 거절한다](API.md#질의-인자의-key-api_key). 브라우저는 [일회용 티켓](API.md#브라우저의-stream-연결)을 쓴다). 키가 없으면 401, 키에 `notify_write` 스코프가 없으면 403, 키의 연결 수가 `max_streams_per_owner`를 넘으면 429다. 메시지는 JSON 텍스트 하나씩이다: `{"type":"notification","notification":{...}}`(webhook과 같은 알림 객체, `id`로 중복을 거른다)와 `{"type":"lagging","from_block":N}`. `lagging`은 fast 설정을 가진 키에게, fast path 대기열이 차서 블록 N부터 fast 평가를 건너뛰었다는 것을 알린다(대기열에 다시 블록이 들어갈 때까지 한 번). 스트림 알림은 저장하지도 재시도하지도 않는다. 연결이 없을 때 만든 알림은 사라지고, 연결의 대기열(메시지 1,024개 또는 16 MiB)이 차면 그 연결을 close 1008 `SLOW_SUBSCRIBER`로 끊는다. 대기열이 비어 있으면 16 MiB보다 큰 메시지 하나도 보낸다. durable 알림은 이벤트 64개씩 잇달아 보내므로, 본문이 큰 v2 설정의 연결은 메시지를 바로 읽어야 한다. 놓치면 안 되는 알림은 webhook을 쓴다. 스트림은 블록을 평가하는 프로세스(`all`)에서만 열린다. `node.role: api` 프로세스에서는 열리지 않는다. `operator_labels`의 키는 모든 설정을 보고 관리하며, 소유자 기록 전에 만든 설정(owner 없음)은 운영자만 볼 수 있다. 운영자가 설정을 고쳐도 owner는 그대로다.
- 여러 채널: 설정의 `channels`(GraphQL `[NotificationType!]`, JSON-RPC 문자열 목록)에 `type` 말고 더 보낼 채널을 적는다. 예: `type: STREAM`, `channels: [WEBHOOK]`, `destination.webhookURL`이면 같은 필터·조건·payload의 알림이 스트림과 webhook에 한 번씩 간다. 채널마다 `type`처럼 검사하고(webhook은 주소, stream은 소유자), 같은 채널을 두 번 적으면 거절한다. 첫 채널의 알림 id는 채널 하나일 때와 같고, 다른 채널의 사본은 그 id와 채널로 정한 id를 가진다. 스트림 채널은 다른 채널을 저장하기 전에 먼저 보낸다. 조회 결과의 `channels`는 `type`을 맨 앞에 둔 전체 목록이다. 설정을 type으로 걸러 조회하면 추가 채널로도 찾는다.
- 멀티체인 모드: 체인마다 알림 서비스가 따로 돈다(`notifications.enabled`가 모든 체인에 적용된다). 알림 설정은 그 체인의 DB에 저장되고 그 체인의 이벤트만 본다. API는 체인 경로 아래에 있다: `/chains/{id}/graphql`, `/chains/{id}/rpc`의 알림 필드·메서드와 `/chains/{id}/v1/subscriptions/stream`. 키·소유·운영자 키는 모든 체인에 같고, `max_settings_per_owner`와 `max_streams_per_owner`는 체인마다 센다. 모르는 체인의 스트림은 404, 멈춘 체인은 503이다.
- 조건식과 보낼 내용 식(CEL, https://cel.dev): 설정의 `condition`이 참인 이벤트만 알리고, `payload` 식의 값을 알림의 `payload.result`로 보낸다. 둘 다 선택이다. 변수는 `block.number`, `block.time`(uint), `block.hash`, `chain.id`(uint), 트랜잭션 이벤트의 `tx.hash`, `tx.from`, `tx.to`, `tx.value`(문자열, 10진수), 로그 이벤트의 `log.address`, `log.txHash`, `log.index`(uint), 그리고 `filter.event`의 인자마다 `event.<인자 이름>`이다. 인자 타입은 uint8~uint64가 uint, int8~int64가 int, bool이 bool이고, 나머지(64비트보다 큰 정수, 주소, bytes, 문자열)는 decode된 문자열이다. 다른 종류의 이벤트에서 읽은 변수는 빈 값(""이나 0)이다. 주소와 hash는 소문자 0x hex다. 64비트를 넘는 정수는 `bigCmp(a, b)`로 비교한다(10진수나 0x 문자열, 또는 int·uint를 받아 -1, 0, 1을 돌려준다. 512자를 넘는 문자열은 실행 오류다). 예: `condition: bigCmp(event.value, "1000000000000000000") >= 0 && event.to == "0x..."`, `payload: {"to": event.to, "value": event.value, "block": block.number}`.
  - 등록할 때 검사한다: 문법, 없는 변수·인자(오타), 타입(`condition`은 bool이어야 한다), 길이(2,048자), 예상 비용(문자열을 4,096자로 보고 최대 비용이 100,000을 넘으면 거절). 실행 중에도 같은 비용 한도에서 멈춘다.
  - 실행 오류(0으로 나누기, 정수가 아닌 값을 `bigCmp`에 넘김 등)가 나면 그 이벤트는 알리지 않는다. 다른 설정과 수집은 영향을 받지 않는다. 오류는 경고 로그와 소유자의 스트림 메시지 `{"type":"error","setting_id","block","error"}`로 알린다. 같은 설정에서 10번 잇달아 오류가 나면 설정을 끄고(`enabled: false`) `disabled: true`를 함께 보낸다. 고친 뒤 다시 켠다. 저장소 오류로 batch를 다시 처리해도 한 이벤트의 오류는 한 번만 센다(프로세스를 다시 시작하면 처음부터 센다).
  - 한 이벤트의 평가는 약 3.5µs다(조건 3개와 필드 3개 payload, `BenchmarkExpressionEvaluate`). 지표: `indexer_notification_expression_evaluations_total{result}`(notify, skip, error), `indexer_notification_expression_seconds`, `indexer_notification_settings_disabled_total`.
  - reorg 알림에는 식을 적용하지 않는다.
  - dry run: 등록하기 전에 식을 시험한다. GraphQL `checkNotificationExpressions(input: {event, condition, payload, log | transaction, block})`, JSON-RPC `notification_checkExpressions`(같은 필드)를 쓴다. 키가 필요하다. 식이 등록될 수 있는지(`valid`, 아니면 `error`)를 돌려준다. 예제 로그(eth_getLogs 형식의 `address`, `topics`, `data`, `index`, `transactionHash`)나 트랜잭션(`hash`, `from`, `to`, `value`)과 그 블록(`number`, `time`, `hash`)을 주면, 그 이벤트가 알림될지(`notify`), payload 값(`result`), decode한 인자(`decoded`)도 돌려준다. 실행 오류와 "예제 로그가 필터 이벤트가 아님"은 `error`로 알린다. 아무것도 저장하거나 보내지 않는다. 형식이 틀린 예제(주소, hex)는 요청 오류다.
- 목적지별 상한: webhook은 같은 host로 가는 전달이, Slack은 같은 incoming webhook URL로 가는 전달이 `destination_rate_limit`(초당, 기본 10)과 `destination_burst`(기본 20)를 나눠 쓴다. 설정 하나로 남의 서버에 요청을 쏟지 못하게 하려는 것이다. 상한을 넘은 전달은 시도하지 않고, 상한이 허락하는 때로 미룬다(시도 횟수에 들지 않는다). 그래서 붐비는 목적지는 자기 알림만 늦어진다. 스트림은 상한이 없다(키별 연결 수와 연결별 대기열이 막는다).
- 목적지 확인(`notifications.webhook.verify_destinations`, 기본 false): 켜면 webhook 설정을 만들 때와 주소를 바꿀 때 그 주소로 `{"type":"url_verification","challenge":"<무작위 값>"}`를 POST한다(헤더 `X-Event-Type: url_verification`, 비밀이 있으면 평소처럼 서명). 주소가 2xx로 그 값을 본문 그대로 또는 `{"challenge":"<값>"}`로 돌려줘야 설정을 받는다. 알림을 원하지 않는 서버는 이 값을 돌려주지 않으므로, 남의 서버를 목적지로 적어 요청을 보내게 할 수 없다. 주소가 그대로인 수정은 다시 묻지 않는다. 켜기 전에 기존 수신 쪽이 이 요청에 답하게 고쳐야 한다(기존 설정은 다시 확인하지 않는다).
- 알림 저장은 디스크 sync를 기다리지 않는다(`storage.PebbleStorage.PutUnsynced`). 프로세스가 죽어도 남고, 시스템이 죽으면 다음 블록 commit의 sync 전 기록이 사라질 수 있다. 이때는 그 이벤트가 outbox에서 다시 오거나(cursor도 sync 전이므로) 블록을 다시 처리하며 같은 id로 다시 만들어지고, 전달 상태는 다시 보낸다(at-least-once). 키마다 fsync를 기다리면 fast webhook 알림이 블록마다 밀려 수 초 늦어졌다(macOS에서 p50 3초).
- fast path는 블록마다 스트림 설정을 먼저 평가한다. 저장해야 하는 설정이 스트림을 늦추지 않게 하려는 것이다.
- 지연(`make test-slo`의 `TestNotificationLatency`, 10/11, macOS 한 대, 시험 체인, 1ms polling으로 newHeads를 대신함, 100ms마다 swap 10개 블록, CEL 조건): fast 스트림은 노드가 블록을 보인 때부터 p50 3.5ms, p99 9.6~12.1ms(4회)이고 그중 fast path에 들어온 뒤로는 p99 1.3~5.1ms다(나머지는 블록 fetch). fast webhook은 p50 12ms, p99 22ms, durable 스트림은 p50 13ms, p99 25ms다. 시험은 fast 스트림 p99를 처음부터 20ms, fast path부터 10ms 이하로 검사한다. 설계의 가설(p99 10ms)은 알림 경로만으로는 맞고, 처음부터 재면 이 기계에서 경계에 있다. 실제 노드(로컬 go-stablenet, `TestLiveNotificationLatency`)에서는 newHeads(`rpc.ws_endpoint`)를 켜면 p50 1.3~1.5ms, p99 6~6.9ms였고, polling만(기본 50ms) 쓰면 p50 30ms, p99 52ms였다. 실시간 알림을 쓰는 배포는 `rpc.ws_endpoint`를 켠다.
- 지표: `indexer_notification_deliveries_total{type,result}`(sent, retry, failed, cancelled), `indexer_notification_delivery_seconds{type}`, `indexer_notification_deferred_total{type}`(상한으로 미룸), `indexer_notification_stream_messages_total{type,result}`(sent, unsent), `indexer_notification_stream_overflows_total`, `indexer_notification_fast_dropped_blocks_total`.
- `filter.event`는 첫 topic과 함께 indexed 인자 수도 맞아야 한다. 시그니처가 같아도 indexed 인자가 다른 이벤트(ERC-20 Transfer 필터에 대한 ERC-721 Transfer)는 맞지 않는다. 전에는 첫 topic만 보아 이런 로그가 `decoded` 없이 알림됐다.
- 알림의 `payload.chain_id`는 연결한 노드의 체인 id다. 전에는 항상 1이었다.
- 페이로드 버전: 설정의 `payloadVersion`(GraphQL과 JSON-RPC 입력, JSON-RPC 응답은 `payload_version`)이 `v1`(기본, 빈 값 포함) 또는 `v2`다. 다른 값은 거절한다. 수정에서 빼면 유지한다. 스트림, webhook, Slack, 이메일, 재시도, 이력이 같은 버전 규칙을 따른다.
  - v1: 트랜잭션 알림의 `payload.data`는 트랜잭션 이벤트의 JSON이다. 체인의 값은 바깥 필드 `Hash`, `From`, `To`, `Value`, `BlockNumber`, `BlockHash`, `Index`에 있다. 수신 쪽은 이 필드를 읽는다. `Tx`와 `Receipt`는 참고용이며 계약이 아니다.
    - fast path와 `eventbus.outbox: false`에서는 `Tx`, `Receipt`가 go-ethereum 형식이다. go-ethereum이 모르는 타입은 가장 가까운 표준 트랜잭션으로 보인다. 예를 들어 StableNet 수수료 위임 트랜잭션(`0x16`)은 `Tx`에서 타입 `0x2`로 보이고, `Tx`의 hash가 체인의 hash와 다르다.
    - 아웃박스를 켠 durable 알림에서는 `Tx`, `Receipt`가 `null`이다. 아웃박스는 트랜잭션 본문을 저장하지 않는다.
  - v2: `payload.payload_version`이 `v2`이고 `payload`의 나머지 필드는 v1과 같다. `payload.data`는 체인 기준의 v2 JSON(`pkg/core/model/jsonv2`)이다. 타입은 체인의 타입(`0x16` 포함), hash는 체인의 hash, 수량은 0x 16진수다. 모든 경로에서 같은 바이트다. 이벤트 종류별 모양은 다음과 같다.

    | 이벤트 | `payload.data` |
    | --- | --- |
    | 트랜잭션, 컨트랙트 생성 | `{"transactionHash","transaction","receipt"}`. 세 키는 항상 있고 `transaction`, `receipt`는 `null`일 수 있다 |
    | 로그, 토큰 이동 | 로그 객체 |
    | 블록 | `{"block"}`. `transactions`는 hash 목록이고 `block`은 `null`일 수 있다 |
    | reorg | `{"seq","forkNumber","forkHash","oldHead","removed":[{"number","hash"}]}` |

    - 아웃박스를 켠 durable 알림은 본문을 저장소에서 읽는다. batch(최대 512개)를 알림이 있는 이벤트 64개씩 나눠 묶음마다 한 번 읽고 보낸다. v2 설정이 맞은 이벤트만 읽고, `condition`으로 걸러진 이벤트는 읽지 않는다. reorg로 지워진 블록의 본문은 고아 저장소에서 읽는다. 어디에도 없으면(`indexer.orphan_retention`이 지난 경우) `null`로 보낸다.
    - 저장된 트랜잭션, receipt, 블록, 고아 블록이 디코드되지 않으면 hash와 함께 로그를 남기고 그 본문만 `null`로 보낸다. 다른 알림은 그대로 나간다. `null`로 저장한 알림은 값을 고쳐도 다시 만들지 않는다.
    - 그 밖의 읽기 실패는 batch를 다시 처리한다. 그 묶음부터는 성공할 때까지 아무것도 보내지 않고 v1 알림도 같이 기다린다. 앞서 보낸 묶음은 다시 보내지 않는다. 다만 그사이 프로세스를 다시 시작하면 batch를 처음부터 처리한다. 저장하는 알림은 id로 걸러지고, 저장하지 않는 스트림 알림은 같은 `id`로 한 번 더 간다.
    - pending 트랜잭션은 `blockHash`, `blockNumber`, `transactionIndex`가 `null`이고 `receipt`가 `null`이다.
    - `indexer.mode: declared`는 헤더와 선언한 로그만 저장한다. 트랜잭션 이벤트가 없고 블록 본문의 `transactions`는 비어 있다.
    - 이메일 기본 본문은 v2의 `data`를 64 KiB까지만 보이고 잘랐다고 적는다. webhook과 스트림은 자르지 않는다.
  - 업그레이드 순서: `node.role`을 나눠 쓰면 `ingest` 프로세스를 먼저 올리고 `api` 프로세스를 올린다. 알림은 `ingest` 쪽에서 만들어진다. 옛 `ingest`는 `payloadVersion`을 모르므로 `v2` 설정에도 v1 본문을 보낸다. 옛 프로세스가 설정을 다시 저장하면(수정, 조건식 오류로 끄기) `payloadVersion`이 사라져 v1이 된다. 그러므로 모든 프로세스를 올린 뒤에 `v2`를 설정한다.
- webhook과 Slack의 주소가 loopback, 사설·link-local 대역(cloud metadata `169.254.169.254` 포함), CGNAT, 문서·예약 대역이거나 `localhost`·`.internal`·`.local`·점 없는 이름이면 등록을 거절하고, 보낼 때도 이름을 푼 실제 주소를 다시 검사한다(등록 뒤 DNS를 바꾸는 우회 방지). redirect는 따라가지 않는다(3xx 응답이 결과가 된다). 같은 망의 수신기로 보내야 하는 개발 환경만 `allow_private_destinations: true`를 쓴다.

### MCP (`mcp`)

API 서버의 `POST /mcp`와 key별 한도다. `indexer mcp`(표준 입출력)는 이 절을 읽지 않는다. 프로토콜과 호출 예는 [API 안내](API.md#http-post-mcp)에 있다.

```yaml
node:
  role: api
api:
  enabled: true
  keys:
    agent: "<24자 이상 키>"
  key_scopes:
    agent: [agent_read]
mcp:
  enabled: true           # 기본 false
  calls_per_minute: 60    # 최대 600
  concurrent_calls: 2     # 최대 8
  max_answer_bytes: 65536 # 4096~65536
```

| 키 | 환경 변수 | 기본 | 뜻 |
| --- | --- | --- | --- |
| `enabled` | `INDEXER_MCP_ENABLED` | `false` | `/mcp`를 서빙한다 |
| `calls_per_minute` | `INDEXER_MCP_CALLS_PER_MINUTE` | 60 (최대 600) | key 하나가 1분에 할 수 있는 `tools/call`, `resources/read`, `prompts/get` 수. 하나씩 다시 차고, 쉰 key는 1분치를 한꺼번에 쓸 수 있다 |
| `concurrent_calls` | `INDEXER_MCP_CONCURRENT_CALLS` | 2 (최대 8) | key 하나가 동시에 실행하거나 대기시킬 수 있는 호출 수 |
| `max_answer_bytes` | `INDEXER_MCP_MAX_ANSWER_BYTES` | 65536 (4096~65536) | 호출 응답의 크기. 도구는 목록을 줄여 이 크기에 맞추고, 그래도 넘는 응답은 오류로 답한다. 20480보다 작으면 dossier 도구를 거절한다 |

- 상한을 넘는 값과 음수는 낮추지 않고 시작할 때 거절한다. 0은 기본값이다.
- `enabled: true`는 `node.role: api`(PostgreSQL, 단일 체인)에서만 받는다. 다른 역할과 멀티체인은 시작할 때 거절한다.
- `indexer.mode: declared`도 거절한다. 도구는 블록 전체를 읽는다. 선언형으로 색인한 DB를 서빙하는 API 프로세스에는 같은 `indexer.mode`를 적는다.
- `api.enabled`가 필요하다. `agent_read`를 가진 key가 `api.keys`에 없어도 시작을 거절한다.
- `/mcp`는 `api.enable_api_key_auth`와 상관없이 항상 key를 요구한다. 인증은 정적 key이며 명세의 OAuth가 아니다.
- TLS는 서버 앞단에서 종료한다. `api.rate_limit`은 `/mcp`에도 적용한다.
- `Origin` header가 있는 요청은 그 origin이 `api.allowed_origins`에 이름으로 적혀 있어야 한다. 서버 자신의 host도 같고, `*`는 세지 않는다.
- 모든 key의 호출을 합친 동시 실행 수는 PostgreSQL 연결 풀의 절반(최소 1)이다.
- key 하나가 그 자리를 모두 차지하지 않게 `concurrent_calls`는 그 수보다 1 작은 값(최소 1)까지만 쓴다. 설정을 낮추면 시작할 때 로그를 한 줄 남긴다.
  그 수가 1이면 남길 자리가 없어, 누가 호출하든 하나씩 차례로 실행한다.
- 메트릭은 `api_mcp_requests_total{method,outcome}`와 `api_mcp_refusals_total{reason}`이다. key 라벨은 없다.

### Node Identity

```yaml
node:
  id: "node-1"                         # 노드 식별자, 기본값은 hostname. 이벤트 스트림의 소비 그룹 이름으로 쓴다
  role: "all"                           # all | ingest | api (writer·reader는 ingest·api의 예전 이름)
  priority: 0
```

실행 역할(리팩터링 계획 R4-1). DB 하나를 색인하는 프로세스 하나(`ingest` 또는 `all`)와 그 DB를 서비스하는 API 프로세스 여러 개(`api`)로 나눠 띄울 수 있다.

| 역할 | 색인 | API | 비고 |
|---|---|---|---|
| `all`(기본) | 한다 | 한다 | 지금까지의 동작 |
| `ingest` | 한다 | `/health`·`/version`·`/metrics`·`/subscribers`만 | 알림 전송처럼 쓰는 일은 여기서 한다. RPC 프록시와 계약 검증기는 만들지 않는다 |
| `api` | 안 한다 | 한다 | `database.driver: postgres` 필요, DB를 읽기 전용으로 연다 |

- `ingest` 프로세스는 검증 API를 서빙하지 않으므로 `verifier.enabled`를 무시하고 경고를 남긴다. `api` 프로세스도 DB에 쓸 수 없어 무시한다. 따라서 계약 검증은 단일 체인 `all` 역할에서만 동작한다. 그때도 `api.enabled`가 켜져 있어야 하고, `/api`가 없는 `indexer.mode: declared`에서는 쓸 수 없다.
- `api` 프로세스는 schema를 만들거나 올리지 않는다. 색인 프로세스가 먼저 migration을 적용해야 시작한다.
- `api` 프로세스도 색인 프로세스처럼 체인 profile을 정하지 못하면 시작하지 않는다. `indexer`와 체인 바이너리는 `--adapter`를 지정해도 노드의 체인을 확인하므로, 노드가 `web3_clientVersion`에 답해야 시작한다.
- `api` 프로세스의 GraphQL 구독은 색인 프로세스가 쓴 outbox를 `indexer.poll_interval`마다 읽어 받는다(소비 그룹 `node.id`, 위치는 메모리에만 둔다). 시작한 뒤의 이벤트부터 받으므로, 그 전 이벤트가 필요한 구독자는 `fromSequence`로 이어 받는다.
- `api` 프로세스에서 계약 검증(`verifier.enabled`)은 무시하고 경고를 남긴다. 알림(`notifications.enabled`)은 API만 서빙한다: 설정·조회·재시도 요청을 처리하고 알림 키(`/data/notification/`, `/index/notification/`)만 DB에 쓸 수 있다(나머지는 읽기 전용). 전송은 ingest 프로세스가 하며, 그쪽 알림 서비스가 설정을 5초마다 다시 읽어 반영한다. 그래서 ingest와 api 양쪽에 `notifications.enabled`와 같은 handler 설정(webhook, email, slack)을 둔다. 재시도 요청은 pending으로 저장되고 ingest가 보낸다. 시험 전송(`testNotificationSetting`)은 api 프로세스가 직접 보낸다. genesis 잔액과 노드에서 가져온 토큰 메타데이터는 응답에는 쓰지만 저장하지 않는다.

---

## CLI Flags

명령행은 cobra로 만든다(`cmd/cli`, `cmd/flags`). 전체 도움말은 `indexer --help`가 보여 주며, 그 내용은 `cmd/cli/testdata/help.txt`에 고정되어 있다.

```text
indexer [flags]              색인하고 API를 서빙한다
indexer mcp [flags]          표준 입출력으로 MCP를 서빙한다(HTTP는 `mcp.enabled`. `node.role: api`, PostgreSQL)
indexer resume-check [flags] 용량 중단 뒤 재개 조건을 확인하고 halt latch를 지운다(색인은 하지 않는다)
indexer version              버전을 출력한다(--version, -v도 같다)
```

- 설정 플래그는 명시했을 때만 설정을 덮는다. 기본값이 파일이나 환경 변수의 값을 바꾸지 않고, `--api=false`처럼 끄는 데도 쓴다.
- 도움말의 각 설정 플래그 옆 괄호에 YAML 키와 환경 변수가 있다(`--rpc`는 `rpc.endpoint`, `$INDEXER_RPC_ENDPOINT`). 플래그와 환경 변수가 같은 필드를 바꾸는지는 `TestFlagsMatchEnvironment`가 확인한다.
- `--config`, `--log-level`, `--log-format`은 모든 명령이 받는다. 나머지는 색인 명령만 받는다.
- 운영 설정도 플래그로 줄 수 있다: `--node-role`, `--db-driver`, `--mode`, `--finality`, `--confirmations`, `--rpc-fallback`(쉼표로 구분), `--rpc-ws`, `--rpc-rate-limit`, `--rpc-timeout`, `--era-dir`. 그 밖의 설정은 파일이나 환경 변수로 준다.
- 비밀 값(PostgreSQL DSN, `api.keys`, 알림 비밀번호)은 플래그로 만들지 않는다. 프로세스 목록과 셸 기록에 남기 때문이다(`TestNoSecretFlags`). `--db-driver postgres`에는 DSN을 파일이나 `INDEXER_DB_POSTGRES_DSN`으로 준다.
- `--chunk-size`는 `indexer.chunk_size`(배치당 블록 수, 1은 실시간 모드)이고 양수여야 한다. 이전의 `--batch-size`는 없앴다.
- `--clear-data`와 `--reindex`는 함께 줄 수 없다.
- `--adapter`는 이 바이너리가 링크한 profile id나 alias만 받는다. 빈 값, `auto`, 옛 `anvil`은 노드에서 감지한다. 다른 이름은 명령행 오류다.
- 바이너리는 체인별로 나뉜다. `indexer`는 generic EVM, `indexer-stablenet`은 StableNet, `indexer-arc`는 Arc용이다(`make build CHAIN=<chain>`). 체인 바이너리는 다른 체인의 노드를 거부하고, `indexer`는 StableNet과 Arc 노드를 거부하며 실행할 바이너리 이름을 알려 준다.
- 플래그는 대시 두 개로 쓴다(`--rpc`). 위치 인자는 받지 않는다. 잘못된 명령행은 무엇이 틀렸는지와 비슷한 플래그·명령을 알려 주고 종료 코드 2로 끝난다. 설정이 잘못되었거나 실행이 실패하면 1이다.

---

## PostgreSQL

`database.driver: postgres`로 색인을 PostgreSQL에 둔다(리팩터링 계획 R4-2). 여러 프로세스가 같은 DB를 볼 수 있어, 수집 프로세스 하나와 API 프로세스 여러 개로 나누는 실행 역할(R4-1)의 바탕이 된다.

- 시작할 때 `migrations/`의 스키마를 적용한다(advisory lock으로 한 번만). 이 빌드보다 새 스키마는 거부한다.
- reorg rollback은 최근 128블록을 되돌린다. 삽입형 표는 `undo_height`로 삭제하고 다른 표의 변경은 trigger 기반 `undo_log`로 복원한다. [undo 설계](analysis/postgres-undo-design.md)를 따른다.
- `--reindex`는 체인 데이터 테이블을 비우고 계약 검증(ABI, 소스), outbox 번호와 소비자 위치는 남긴다. `--clear-data`는 schema 버전만 남기고 모두 지운다. schema 자체는 지우지 않는다.
- DSN에 비밀번호가 들어갈 수 있으므로 로그에는 schema만 남긴다.
- PostgreSQL 15 이상을 쓴다. 테스트는 16에서 한다. 드라이버(pgx v5.14.1)는 14를 더는 지원하지 않는다.

DSN은 libpq와 같은 규칙으로 읽는다. v0.3.2까지의 빌드와 다른 점 가운데 운영에서 만날 만한 것은 다음과 같다. 해당하는 DSN은 올리기 전에 고친다. 전체 목록은 [pgx 변경 기록](https://github.com/jackc/pgx/blob/v5.14.1/CHANGELOG.md)의 5.11.0 이후에 있다.

`postgres://` 형식:

| DSN | 지금의 동작 |
| --- | --- |
| 비밀번호에 `@`가 그대로 있다 | 첫 `@`에서 사용자 정보가 끝난다. 나머지는 호스트 이름으로 읽혀 연결 오류에 남을 수 있으므로 `%40`으로 쓴다 |
| 질의 값의 `+` | 공백이 아니라 `+` 그대로다. 공백은 `%20`으로 쓴다 |
| 같은 질의 이름이 두 번 있다 | 처음 값이 아니라 마지막 값을 쓴다 |
| `h1,h2:5433`처럼 일부 호스트에만 포트가 있다 | 포트가 없는 호스트는 5432를 쓴다 |
| 대괄호 없는 IPv6 주소 | 오류다. `[::1]`로 쓴다 |

`host=... password=...` 형식:

| DSN | 지금의 동작 |
| --- | --- |
| 값에 `\`가 있다 | 다음 문자를 그대로 읽고 `\`는 버린다. `\` 자체는 `\\`로 쓴다 |
| 따옴표 없는 값에 공백이 있다 | 오류다. 값을 `'`로 감싼다 |

두 형식 모두:

- `sslmode=verify-ca`인데 루트 인증서(`sslrootcert`, `PGSSLROOTCERT`, `~/.postgresql/root.crt`)가 없으면 호스트 이름도 확인한다. 이름이 서버 인증서와 다르면 연결이 실패한다. 루트 인증서가 있으면 전과 같다.
- `sslcert`, `sslkey` 파일은 연결할 때마다 다시 읽는다. 시작한 뒤에도 읽을 수 있어야 한다.
- `~/.postgresql/`의 인증서, `~/.pgpass`, `~/.pg_service.conf`는 `$HOME`에서 찾는다. 전에는 계정에 등록된 홈에서 찾았다. `sslmode=require`는 루트 인증서를 찾았을 때만 서버 인증서를 검증하고, 찾지 못하면 오류 없이 검증하지 않는다. 검증이 필요하면 `sslrootcert`에 경로를 직접 쓴다.
- 호스트를 빈 값으로 쓰면(`?host=`, `host=''`) 기본 호스트를 쓴다. `/var/run/postgresql`, `/private/tmp`, `/tmp` 가운데 먼저 있는 디렉터리의 소켓이고, 모두 없으면 `localhost`다. 전에는 이 컴퓨터의 TCP 포트에 연결했다. `PGHOST`는 보지 않는다.

SQL 값은 `$1`, `$2` 등의 placeholder와 별도 인자로 전달한다. 검색어·record table/key 이름·cursor 값·LIMIT/OFFSET도 SQL 문자열에 붙이지 않는다. pgx의 기본 prepared statement cache를 사용하며 명시적 `Prepare`를 쿼리마다 반복할 필요는 없다. DSN의 `default_query_exec_mode=simple_protocol`은 서버 파라미터 바인딩을 사용하는 `exec`로 전환한다. transaction pooler에서 statement cache를 사용할 수 없으면 `default_query_exec_mode=exec`를 지정할 수 있다.

schema/table 식별자는 값 placeholder로 바인딩할 수 없으므로 schema 허용 규칙과 `pgx.Identifier.Sanitize`를 적용한다. 정렬식·방향·연산자는 코드에 정의된 항목만 사용한다. 재색인도 catalog에서 얻은 이름을 schema와 함께 식별자로 처리한다. 여러 명령이 있는 SQL은 배포물에 포함된 migration처럼 신뢰된 정적 코드에만 사용한다. 새 원천 DB도 같은 규칙을 따른다. [OWASP SQL 인젝션 방어](https://cheatsheetseries.owasp.org/cheatsheets/SQL_Injection_Prevention_Cheat_Sheet.html)

### 필터 컬럼 (migration 26)

목록 필터가 비교하는 값을 `data` 옆의 컬럼에도 저장한다. `transactions`의 `tx_type`, `value`, `method_selector`와 `receipts`의 `gas_used`다. `method_selector`는 입력의 앞 4바이트이고 입력이 그보다 짧으면 NULL이다.

- 새로 쓰는 행은 모두 채운다. 표를 다시 쓰지 않고 인덱스를 만들지 않는다. 모든 행이 채워진 DB에서만 조회가 이 컬럼으로 후보를 좁힌다. 주소 거래 목록의 금액, 메서드, 가스 조건과 GraphQL `transactions`의 블록 범위 `type` 조건이 대상이다. 채우기 전이나 채울 수 없는 DB는 전처럼 Go로 거르며 응답은 같다.
- 이 migration 전에 저장한 행은 NULL이다. 그런 행이 있는 DB에는 `meta`의 `filter_columns_pending`에 그 행들의 가장 높은 블록 높이가 남는다. 항목이 없으면 모든 행이 채워져 있다.
- 색인 프로세스가 그 행들을 수집과 함께 채운다. 설정은 없다. 한 단계는 표마다 약 500행이고(그보다 큰 블록은 통째로), 블록 쓰기와 같은 writer에서 실행하며, 단계 사이에 쉰다. 진행은 `filter_columns_filled`에 남아 다시 시작해도 이어진다. 끝나면 두 항목을 지우고 `Filter columns filled` 로그를 한 번 남긴다. 실패한 단계는 로그를 남기고 10초 뒤에 다시 한다.
- declared 모드, 실행 모드 DB, `node.role: api` 프로세스는 채우지 않는다.
- 디코딩할 수 없는 행은 NULL로 두고, 단계마다 표별로 `warn` 로그 한 줄(행 수, 첫 행의 높이와 해시)을 남긴다. 이때는 `filter_columns_pending`이 남는다. 색인과 조회는 그대로다. 그 행을 고친 뒤 다시 채우려면 `DELETE FROM meta WHERE name = 'filter_columns_filled';`를 실행하고 색인 프로세스를 다시 시작한다.
- migration 12보다 이전 빌드가 남긴 거래, 영수증의 갱신·삭제 undo 기록이 있으면 그 기록이 되돌리기 구간(128블록)을 벗어난 뒤에 채운다.
- 올리기 전에 이 DB에 쓰는 이전 빌드의 색인 프로세스를 멈춘다. migration 뒤에도 이전 빌드가 쓰면 그 행은 NULL인데 위 항목으로 알 수 없다. 조회만 하는 API 프로세스도 멈추는 것이 좋다. migration은 표의 잠금을 얻을 때까지 진행 중인 조회를 기다린다.

#### 이전 빌드로 되돌리기

이전 빌드는 migration 26이 적용된 schema를 거부한다. 되돌리려면 이 DB를 쓰는 프로세스(색인, API)를 모두 멈추고 아래 SQL을 실행한다. `<schema>`는 `database.postgres.schema` 값이다(비웠으면 `public`, multi-chain은 체인마다 실행한다). 지워지는 컬럼 값은 `data`에서 다시 만들 수 있는 값이다. view를 다시 만들면 실행한 역할이 view의 소유자가 된다. 그래서 schema를 소유한 역할, 곧 `database.postgres.dsn`의 역할로 실행한다. view에 따로 준 권한은 다시 줘야 한다. 이후의 migration이 있는 빌드를 썼다면 그 migration을 먼저 되돌려야 한다.

<!-- filter-columns-down -->
```sql
-- 먼저: SET search_path TO <schema>;
BEGIN;
DROP VIEW exec_visible_transactions;
DROP VIEW exec_visible_receipts;
ALTER TABLE transactions DROP COLUMN tx_type, DROP COLUMN value, DROP COLUMN method_selector;
ALTER TABLE receipts DROP COLUMN gas_used;
CREATE VIEW exec_visible_transactions AS
 SELECT t.* FROM transactions t WHERE t.block_number <= COALESCE(
  (SELECT visible_height FROM exec_control WHERE id),9223372036854775807);
CREATE VIEW exec_visible_receipts AS
 SELECT r.* FROM receipts r WHERE r.block_number <= COALESCE(
  (SELECT visible_height FROM exec_control WHERE id),9223372036854775807);
DELETE FROM meta WHERE name IN ('filter_columns_pending', 'filter_columns_filled');
DELETE FROM schema_migrations WHERE version = 26;
COMMIT;
```

### 확장 migration 원장 (migration 27)

코어 릴리스와 따로 모양이 바뀌는 표는 소유자가 자기 migration으로 만든다. 적용한 기록은 `schema_extension_migrations`에 네임스페이스와 번호마다 남는다. PostgreSQL에 저장하는 선언 표(`features.records`)가 표마다 한 줄을 남긴다. 그런 표가 없으면 비어 있다.

- 코어 migration 다음에 네임스페이스, 번호 순서로 적용한다. 하나가 트랜잭션 하나다.
- 기록한 migration의 이름이나 문장이 빌드의 것과 다르면 시작을 거절한다. 원장의 번호가 빌드보다 많아도 거절한다.
- `declared_`로 시작하는 네임스페이스는 엔진의 것이다. 설정에서 빠지면 표를 그대로 두고 경고를 한 번 남긴다. 그 밖의 모르는 네임스페이스가 있으면 색인 프로세스는 시작하지 않고, `node.role: api` 프로세스는 경고만 한다.
- 확장 표의 행은 체인 데이터다. `--reindex`와 `--clear-data`가 지운다. 표와 원장은 남는다.

#### 확장 하나를 지우기

이 DB를 쓰는 프로세스를 모두 멈추고 실행한다. `<namespace>`는 지울 네임스페이스다. `<tables>`는 그 네임스페이스의 표 이름을 쉼표로 이은 것이고, `<table list>`는 같은 이름을 `'a', 'b'`처럼 문자열로 쓴 것이다. 표의 행은 함께 지워진다. 설정에 그 확장이 남아 있으면 다음 시작에 표가 다시 만들어진다.

<!-- extension-down -->
```sql
-- 먼저: SET search_path TO <schema>;
BEGIN;
DROP TABLE <tables>;
DELETE FROM undo_by_height WHERE tbl IN (<table list>);
DELETE FROM undo_log WHERE tbl IN (<table list>);
DELETE FROM schema_extension_migrations WHERE namespace = '<namespace>';
COMMIT;
```

#### migration 26으로 되돌리기

확장을 모두 지운 뒤에 실행한다. 남은 기록이 있으면 SQL이 멈춘다. 그때는 `ROLLBACK;`을 실행한다.

<!-- extension-ledger-down -->
```sql
-- 먼저: SET search_path TO <schema>;
BEGIN;
DO $$ BEGIN
    IF EXISTS (SELECT 1 FROM schema_extension_migrations) THEN
        RAISE EXCEPTION 'remove every extension first';
    END IF;
END $$;
DROP TABLE schema_extension_migrations;
DELETE FROM schema_migrations WHERE version = 27;
COMMIT;
```

## Environment Variables

Docker/Kubernetes 배포 시 환경변수를 사용할 수 있습니다:

```bash
INDEXER_RPC_ENDPOINT=http://localhost:8545
INDEXER_RPC_TIMEOUT=30s
INDEXER_DB_PATH=./data
INDEXER_DB_READONLY=false
INDEXER_DB_DRIVER=pebble                 # pebble | postgres
INDEXER_DB_CACHE_MB=0
INDEXER_API_KEYS='ops:<24자 이상 키>,partner:<키>'
INDEXER_DB_POSTGRES_DSN=postgres://indexer:secret@db:5432/indexer
INDEXER_DB_POSTGRES_SCHEMA=
INDEXER_DB_POSTGRES_MAX_CONNS=0
INDEXER_WORKERS=100
INDEXER_CHUNK_SIZE=1
INDEXER_START_HEIGHT=0
INDEXER_ORPHAN_RETENTION=1000
INDEXER_EVENTBUS_OUTBOX=true
INDEXER_EVENTBUS_OUTBOX_RETENTION=100000
INDEXER_API_ENABLED=true
INDEXER_API_HOST=localhost
INDEXER_API_PORT=8080
INDEXER_API_GRAPHQL=true
INDEXER_API_JSONRPC=true
INDEXER_API_REST=true
INDEXER_API_CORS_ALLOWED_ORIGINS=https://explorer.example.com
INDEXER_API_TRUSTED_PROXIES=10.0.0.0/8,127.0.0.1
INDEXER_API_RATE_LIMIT_ENABLED=true
INDEXER_API_RATE_LIMIT_PER_SECOND=100
INDEXER_API_RATE_LIMIT_BURST=200
INDEXER_API_MAX_OFFSET=10000
INDEXER_API_GRAPHQL_MAX_DEPTH=15
INDEXER_API_GRAPHQL_MAX_COMPLEXITY=5000
INDEXER_API_GRAPHQL_MAX_EXECUTION_TIME=12s
INDEXER_API_JSONRPC_MAX_EXECUTION_TIME=12s
INDEXER_API_GRAPHQL_MAX_SUBSCRIPTION_CONNECTIONS=0
INDEXER_API_GRAPHQL_MAX_SUBSCRIPTIONS_PER_CONNECTION=0
INDEXER_API_SUBSCRIPTION_MAX_CATCH_UP_READS=2
INDEXER_API_MAX_SUBSCRIPTION_CONNECTIONS_PER_CLIENT=0
INDEXER_API_SUBSCRIPTION_INIT_TIMEOUT=0s
INDEXER_MCP_ENABLED=false
INDEXER_MCP_CALLS_PER_MINUTE=60
INDEXER_MCP_CONCURRENT_CALLS=2
INDEXER_MCP_MAX_ANSWER_BYTES=65536
INDEXER_LOG_LEVEL=info
INDEXER_LOG_FORMAT=json
```

---

## 환경별 설정 예시

### 로컬 개발 (Anvil)

```yaml
# configs/config-anvil.yaml
rpc:
  endpoint: "http://127.0.0.1:8545"
  timeout: 10s
database:
  path: "./data-anvil"
log:
  level: "debug"
  format: "console"
indexer:
  workers: 10
  chunk_size: 1
api:
  enabled: true
  host: "localhost"
  port: 8080
  enable_graphql: true
  enable_jsonrpc: true
  enable_cors: true
  allowed_origins: ["*"]
```

### 프로덕션

```yaml
rpc:
  endpoint: "http://10.0.1.100:8545"
  timeout: 30s
database:
  path: "/opt/indexer-go/data"
log:
  level: "info"
  format: "json"
indexer:
  workers: 200
  chunk_size: 10
api:
  enabled: true
  host: "0.0.0.0"
  port: 8080
  enable_graphql: true
  enable_jsonrpc: true
  enable_cors: true
  allowed_origins:
    - "https://explorer.example.com"
  trusted_proxies:
    - "10.0.0.0/8"                      # 로드밸런서·리버스 프록시 대역
account_abstraction:
  enabled: true
verifier:
  enabled: true
  auto_download: true
eventbus:
  type: "local"
  publish_buffer_size: 5000
  history_size: 500
```

---

## Data Management

### 재인덱싱 (reindex)

블록체인 데이터만 삭제하고 검증 데이터(ABI, 소스코드)는 보존합니다.

```bash
./indexer --config config.yaml --reindex
```

**보존되는 데이터:**
- `/data/abi/` — 컨트랙트 ABI
- `/data/verification/` — 컨트랙트 소스코드, 검증 메타데이터
- `/index/verification/` — 검증된 컨트랙트 인덱스

**삭제되는 데이터:**
- 블록, 트랜잭션, 영수증, 로그
- 주소 인덱스, 토큰 전송
- SetCode delegation 데이터
- Account Abstraction 데이터 (UserOps, bundler/paymaster 통계)
- 컨센서스 데이터

### 전체 초기화

```bash
./indexer --config config.yaml --clear-data
```

---

## 처리량과 자원 설정

worker·queue·batch 크기는 노드 quota, 필요한 상태 보존과 DB/디스크 예산 안에서
정한다. 크기를 늘리면 빨라진다는 보장은 없다. 현재 계약은 [facts/진단](SOURCE_FACTS.md),
실제 운영 입력과 추가 측정 보류는 [남은 작업](analysis/open-items.md)을 따른다.

### 독립 읽기 RPC의 HTTP 배치 통합

`rpc.coalesce_reads: true`로 같은 HTTP 클라이언트에 동시에 대기하는 읽기 요청을 합칠 수 있다. 멀티체인은 `multichain.chains[].coalesce_reads`로 체인별로 재정의한다. 기본은 `false`이며 다른 체인의 요청이나 인증 헤더가 다른 요청은 합치지 않는다. Arc에만 켜는 예:

```yaml
rpc:
  rate_limit: 5
  coalesce_reads: false
multichain:
  chains:
    - id: arc-testnet
      # 기존 endpoint, chain_id, DB와 시작 높이는 그대로 사용한다.
      coalesce_reads: true
```

dispatcher는 최대 10ms 수집 창과 HTTP 토큰 대기 중 들어온 독립 읽기를 모은다. JSON-RPC 멤버 최대 64개, 대기 envelope 128개, 동시에 전송 중인 그룹 최대 4개다. 통합 대상 원본 envelope는 최대 1MiB이며 초과·64멤버 초과·쓰기·notification·알 수 없는 메서드는 원본 경로로 전송한다. 이는 전체 heap/RSS 상한이 아니다. 기존 블록+receipt 배치와 주소별 상태 배치를 펼친 뒤 고유 ID를 붙여 보내고, 응답은 원본 ID·single/batch 모양으로 돌려준다. 누락·중복·알 수 없는 응답 ID는 성공으로 간주하지 않는다. 일부 멤버의 revert·pruned-state 오류는 그대로 전달한다.

`rate_limit`는 **실제 HTTP envelope 전송 횟수** 기준이다. failover와 미지원 배치의 원본 재시도도 같은 limiter를 거친다. 공급자가 멤버별 quota를 적용한다면 HTTP 배치로 그 quota가 늘어나지 않는다. 명시적인 envelope-level `-32600`/null-ID 응답에서만 원본 envelope로 재시도하고 이후 통합을 중지한다. 원래부터 batch인 호출의 미지원 처리는 기존 호출자의 책임이다. recorder/replay와 비 HTTP 연결에는 이 통합을 적용하지 않는다.

이 기능은 응답 캐시·동일 조회 병합이 아니다. writer의 fresh canonical 조회는 호출할 때마다 실제 멤버로 전송하며, 상태 준비가 끝나기를 기다려 새로운 의존 관계를 만들지 않는다. 배치는 서버의 원자적 스냅샷이 아니므로 블록/receipt 검증, EIP-1898 상태 참조와 writer의 canonical 비교를 유지한다. 한 호출의 취소는 다른 호출을 취소하지 않으며 전부 취소하면 그룹 전송을 중단한다. 클라이언트 종료는 dispatcher와 전송 worker를 취소하고 join한다.

### Node-feed

`source.node_feed_socket` 또는 체인별 `node_feed_socket`을 지정하면 Arc ExEx의 로컬 실행 입력과 native 상태를 사용한다. 기본은 비활성화이며 full ingest·state_prefetch·acquisition_queue가 필요하다. 공개 RPC5와 fresh canonical은 유지한다. producer hook, Docker socket 조건, 커밋 후 ACK·pruning/복구·자원 상한은 [NODE_FEED](NODE_FEED.md)를 따른다.

## StableNet execution ingest

`source.execution` opts into the prepared StableNet PostgreSQL execution path. See [configuration and checkpoint requirements](EXECUTION_INGEST.md#indexer-configuration). It requires pool4, shared RPC5 and head/fresh publication, is mutually exclusive with other sources and defaults to off. An API-only process omits this option and detects the DB read fence automatically. Prepare new schemas with the [offline bootstrap tools](EXECUTION_BOOTSTRAP.md); normal restart does not rerun import. Executor `start_mode` and full/partial coverage are documented there.

Executor offline retention, copy reserve, optional node capacity and resume thresholds are documented in [execution retention](EXECUTION_RETENTION.md). They do not change per-chain pool4, part concurrency2, RPC5 HTTP/s or final fresh. Operational GC remains explicit and off.

## Optional operations observation

`operations.observation` defaults to disabled. Its v1 App adapter grades explicit
whole-database and server-WAL budgets through one shared PostgreSQL sampler and
a separate bounded alert worker; it supports a disabled sink only. Enabled mode
requires pool4, declared resource/series identities and an existing private
checkpoint directory. See [supported fields, defaults and lifecycle](NATIVE_MONITORING_INTEGRATION.md#구현된-opt-in-app-설정과-lifecycle).
This does not enable deployment, peers, disk provisioning, GC or network alerts.
Existing capacity/latch/Resume behavior and physical RPC5/final fresh stay intact.
