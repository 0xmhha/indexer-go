# 3B 사실 확인 D: 3B를 쓰는 곳과 지금의 목록 조회

- 기준: `f42c6509`. 줄 번호는 이 트리의 것이다.
- SQL 문장 수는 임시 overlay 테스트(pgx tracer)를 일회용 PostgreSQL에서 실행해 셌다. 테스트는 지웠다.
- 시드: 블록 0~50, 블록 1~50에 거래 4건씩(합 200건), 거래마다 로그 1건. 주소 색인은 한 송신 주소, 최신 높이 50.

## 1. 뒤 단계가 3B에서 필요로 하는 것

`R` = `docs/codemine/runs/20261218-refactoring-v2`

| 소비자 | 필요한 것 | 3B의 부분 | 근거 |
| --- | --- | --- | --- |
| P4 `cl_*` 표와 EL-CL 결합 | 네임스페이스 마이그레이션 | 원장 | `R/v2-p4/plan.md:13,332,455` |
| P4 결합 키 | `blocks.hash`(이미 있다), `parent_beacon_root` | 승격 컬럼 1개 가능성(추정) | `R/v2-p4/plan.md:318-319` |
| P5 선언 표 DDL(P5-10) | `schema_migrations`가 흡수 | 원장 | `R/v2-p5/plan.md:239,310,338` |
| P5 카탈로그 훅(P5-12) | `SchemaCatalog` | pkg/query | `R/v2-p5/plan.md:256,310` |
| P5 Tier 2 조인·범위 질의 | 블록·거래 표와 SQL 조인 | pkg/query(추정). 승격 컬럼 명시 없음 | `R/v2-p5/plan.md:359` |
| P6 다조건 조회, v1 번역기(P6-5), 남은 이름(P6-7) | 목록 조회 교체 | pkg/query, 푸시다운 | `R/v2-p6/plan.md:383,453`, `R/v2-p6/closing-validation.md:175` |
| P7-6, P7-8, P7-10 일부 | `QueryEngine`, `QuerySpec` | pkg/query | `R/v2-p7/plan.md:161,168,197,245` |
| P7-4 이상 탐지 표 | 원장(없으면 번호 마이그레이션 뒤 흡수) | 원장 | `R/v2-p7/plan.md:263` |
| P8 스펙·스니펫 | 3B 뒤 최종 갱신 | 없음(후행) | `R/v2-p8/plan.md:197` |

- `docs/API.md`에는 3B나 `pkg/query`를 요구하는 문장을 찾지 못했다. 목록 상한과 `scannedThrough` 계약만 있다(`docs/API.md:100,126,136,315,320`).
- `method-names-v2.md`의 핵심 밖 `idx_list*` 이름은 3B 뒤 또는 필요할 때다. 그중 계수·목록 일부는 3B 없이도 만들 수 있는지 확인 못 함.

### 뒤 단계가 요구하지 않는 3B 부분

P4~P8 계획과 `docs/API.md`에서 소비자를 찾지 못한 것이다. 설계서 자체의 목표라는 뜻일 수 있다.

- 범위 파티셔닝(4.7)
- 코어 승격 컬럼 대부분(4.3). `parent_beacon_root` 말고는 이름을 든 소비자가 없다
- 기존 JSON-in-`bytea` 표의 `jsonb` 전환(4.5). P5의 `jsonb`는 자기 선언 표의 것이다(`R/v2-p5/plan.md:204`)
- 내장 배열 제거(4.4)
- `undo_by_height` 확대(4.6)
- Capability 표(4.8). P4는 원장만 쓰고 StableNet 표는 요구하지 않는다

## 2. 지금 PostgreSQL 목록 조회의 SQL 문장 수

| 조회 | 행 | 문장 | 구성 |
| --- | --- | --- | --- |
| GraphQL `blocks`(필터 없음) | 50 | 1 | 최신 창 CTE. `totalCount` +1, receipt +1 |
| GraphQL `blocksRange` | 50 | 51 | 높이 1 + 블록 50. receipt를 고르면 52 |
| GraphQL `transactions`(필터 없음) | 50 | 15 | 블록 13 + meta 2 |
| 같음, `from`(주소 색인) | 50 | 17 | 블록 13 + 색인·거래·상태·meta |
| 같음, 블록 범위 1~50 | 50 | 52 | 블록 50 + meta 2 |
| GraphQL `transactionsByAddress` | 50 | 64 | 거래 50건 개별 + 블록 13 + 색인 1 |
| GraphQL `transactionsByAddressFiltered` | 50 | 116 | 후보 51 x (거래, receipt) + 블록 13 + 색인 1 |
| GraphQL `logs` 주소, 범위 없음 | 50 | 2 | meta + 창 1개 |
| 같음, topic | 50 | 5 | meta + topic 위치 4개 |
| 같음, 조건 없음 | 50 | 15 | meta + 블록당 1 |
| 같음, 주소 + 범위 1~50 | 50 | 51 | meta + 블록당 1 |
| `blocksByTimeRange`, `receiptsByBlock`, `blockByTimestamp` | - | 1 | |
| `idx_getBlock`(full) / 시각 지정 | 1 | 2 / 1 | |
| `idx_getTransaction`, `idx_getReceipt` | 1 | 2 | |
| `idx_listTransactions` | 50 | 4 | 행 수와 무관한 구성 |
| `eth_getLogs` 1~50 | 200 | 2 | 1,000블록마다 2(`methods_logs.go:180`) |
| `getBlocksByTimeRange` | 50 | 1 | |
| `getTransactionsByAddressFiltered` | 50 | 103 | 후보당 2 + 색인 1 |
| `GetAddressStats` | 거래 200 | 601 | 거래당 3 + 색인 1 |
| `GetTopMiners` | 블록 50 | 101 | 블록당 2 + meta |
| `GetGasStats*`, `GetTopAddresses*` | 블록 50 | 100 | 블록당 2 |
| `GetTokenBalances` | 최신 50 | 52 | 0부터 블록당 1 + meta |
| `GetNetworkMetrics` | 블록 50 | 1 | Go에서 블록을 디코딩해 집계 |
| 수수료 위임 통계 | 블록 50 | 51 | 블록당 1 + meta. `kv`를 읽지 않는다 |

### `blocksRange`의 원인과 가장 작은 수정

- 원인: `resolveBlocksRange`가 높이마다 `GetBlock`을 호출한다(`pkg/api/graphql/resolvers.go:280`).
- 수정: 이미 있는 `GetBlocks(start,end)`를 쓴다(`pkg/storage/postgres/blocks.go:128`, `number BETWEEN` 한 문장). 스키마 변경이 없다. 결과는 높이 1 + 블록 1 + receipt 1 = 3문장이다(추정).
- 차이: 지금 루프는 읽지 못한 블록을 건너뛴다. `GetBlocks`는 디코딩 실패 때 전체가 실패한다. 빠진 높이는 둘 다 결과에서 빠진다.
- 같은 방식이 `transactions` 범위 조회(`resolvers.go:371`)에도 통한다. `logs` 범위는 `GetLogs` 포트가 있다(`resolvers.go:679`가 블록당 receipt를 읽는다). 로그 필터 의미(topic 위치 무관)가 달라 그대로 바꿀 수는 없다(`resolver_helpers.go:280-305`).
- `transactionsByAddress`는 `GetTransactions` 묶음 조회로 거래 50문장이 1문장이 된다(`resolvers.go:532`, 추정).

## 3. Go에서 걸러내는 필터와 필요한 컬럼

| 필터 | 지금 | 이미 있는 컬럼으로 1문장 | 새로 필요한 것 |
| --- | --- | --- | --- |
| `blocks`의 `miner`, 시각 | 페이지 창 안에서만 Go 필터(`resolvers.go:125-135`, `resolver_helpers.go:153-178`) | `time`, `miner` | `miner` 색인 |
| `transactions`의 `from`, `to` + 범위 | 블록 순회 | `block_number`, `from_addr`, `to_addr` | 범위 없을 때는 색인 또는 `address_transactions` |
| `transactions`의 `type` | 블록 순회(`resolvers.go:444`) | 없음 | `tx_type` |
| `logs`의 주소, topic | 범위 있으면 블록 순회 | `address`, `topic0~3`(OR 4개) | 없음 |
| `…AddressFiltered`의 방향, 성공, 범위 | 후보마다 읽고 Go 판정(`pkg/core/port/historical.go:345`) | `from_addr`, `to_addr`, `receipts.status` | 없음 |
| 같음: 금액, 메서드, gas 사용량 | 같음 | 없음 | `value`, `method_selector`, `receipts.gas_used` |
| 같음: 수수료 위임 여부 | 모델의 확장 필드 | 없음 | `tx_type` 또는 Capability 표 |

- 결과의 `scannedThrough`와 10,000블록 계약(`unbounded_queries.go:17,23,27`)은 SQL로 바꿔도 유지해야 한다(plan 4.10).
- `blocks` 필터는 SQL로 바꾸면 결과가 달라진다. 지금은 창 밖의 일치 블록이 나오지 않는다. 계약 변경 여부를 정해야 한다.
- 4.3의 컬럼 목록은 위에서 필요한 컬럼을 모두 담고 있다. 새 `miner` 색인만 목록 밖이다.

## 4. 체인 패키지의 `port.KV` 키

모두 PostgreSQL `kv` 표(`0001_core.sql:83-86`)에 들어간다. `kv` 커서는 256행씩 읽는다(`pkg/storage/postgres/kv.go`의 `kvBatch`).

### consensus (`consensus/keys.go:13-19`), 값은 JSON

| 접두사 | 키 뒤 | 읽기 | 뒤 블록의 덮어쓰기 |
| --- | --- | --- | --- |
| `/data/wbft/extra/` | 블록 | 점 | 없음(추정) |
| `/data/wbft/epoch/` | epoch | 점, 전체 스캔 뒤 Go 페이지(`store.go:326`) | 없음(추정) |
| `/data/wbft/validator/stats/` | 검증자/from_to | 점 | 쓰는 코드를 찾지 못했다. 그래서 `GetValidatorSigningStats`(`store.go:156`)는 저장값을 만나지 않는다 |
| `/data/wbft/validator/activity/` | 검증자/블록 | 접두사 스캔, Go 필터(`store.go:199,271`) | 블록 N에서 N-1의 행을 쓴다(`features/wbft/wbft.go:208`) |
| `/index/wbft/signers/{prepare,commit}/` | 블록/검증자 | 접두사 스캔(`store.go:313`) | 같음(추정). 값은 1바이트 |
| `/meta/wbft/latest_epoch` | - | 점 | epoch마다 덮어쓴다. 값 8바이트 |

`undo_by_height_track`은 다른 블록 높이의 행을 바꾸는 것을 거부한다. N-1 행은 "블록 N이 삽입"이면 문제가 없고, 갱신이면 걸린다. 표 설계 때 확인한다.

### feedelegation (`meta.go:19-22`)

| 접두사 | 값 | 읽기 | 덮어쓰기 |
| --- | --- | --- | --- |
| `/data/feedelegation/{tx}` | JSON | 점(`meta.go:102`) | 없음(추정) |
| `/index/feedelegation/payer/{payer}/{블록 16진}/{tx}` | tx 해시 | 커서 페이지(`meta.go:126`) | 없음(추정) |

### systemcontracts (`keys.go:15-38`)

| 접두사(`/data/syscontracts/`) | 키 뒤 | 읽기 |
| --- | --- | --- |
| `mint/`, `burn/` | 블록/tx/로그 | 범위 커서, Go에서 offset(`store.go:387,460`) |
| `minterconfig/` | minter/블록/로그 | 주소 접두사, 범위 질의는 전체 스캔(`store.go:571,674`) |
| `validator/`, `blacklist/`, `member/`, `emergency/`, `maxproposals/`, `proposalskipped/`, `authorizedaccounts/` | 주소/블록/로그 | 주소 접두사 전체(`store.go:649,705,793,833,1024,1079,1104`) |
| `gastip/` | 블록/로그 | 범위(`store.go:621`) |
| `proposal/` | 컨트랙트/ID(0 채움 없음) | 점, 접두사 스캔 뒤 Go 필터(`store.go:871,941,980`) |
| `vote/` | 컨트랙트/ID/투표자 | 접두사(`store.go:999`) |
| `depositmint/` | ID | 전체 스캔 뒤 Go 필터(`store.go:730`) |

| 색인(`/index/syscontracts/`) | 값 | 덮어쓰기 |
| --- | --- | --- |
| `mint_minter/`, `burn_burner/` | 이벤트 키 | 없음(추정) |
| `proposal_status/{컨트랙트}/{상태}/{ID}` | 1바이트 | 삭제 후 삽입 |
| `blacklist_active/`, `validator_active/` | 1바이트 | put 또는 delete(`store.go:331,350`) |
| `minter_active/` | allowance | put 또는 delete(`store.go:311`) |
| `total_supply` | 정수 | 읽고 다시 쓴다(`store.go:285`) |

- `proposal/`은 상태 변경 때 다시 쓴다(`store.go:131`).
- 값 인코딩: mint, burn, minterconfig, vote, gastip, blacklist, emergency, depositmint는 RLP다. proposal, validator, member는 자체 이진 형식이다(`codec.go:171,395,475`). authorizedaccounts, maxproposals, proposalskipped는 JSON이다(`store.go:819,1051,1066`).
- 그래서 `kv`에서 표로 옮기는 backfill은 SQL만으로 안 된다. Go 디코더가 필요하다.

## 5. `history`의 동률·반올림 규칙 (`internal/storage/history/history.go`)

| 함수(줄) | SQL이 맞춰야 할 것 |
| --- | --- |
| `GasStatsByBlockRange`(88) | 평균 gas는 정수 절사. 평균 가격은 `TxGasPrice`(fee cap 우선) 합의 정수 나눗셈, receipt 있고 양수인 거래만 |
| `GasStatsByAddress`(149) | 송신 거래만. 수수료는 gas_used x 실효 가격(`ReceiptGasPrice`, 48). 평균 절사 |
| `TopAddressesByGasUsed`(172) | gas 내림차순. 동률은 map 순회 순서라 비결정(`:205`). 기본 10건 |
| `TopAddressesByTxCount`(214) | 거래 수 내림차순. 동률 비결정(`:247`) |
| `TopMiners`(260) | 블록 수 내림차순, 동률 비결정(`:313`). 비율 float64. 보상은 실효 가격이 아니라 `tx.GasPrice` x gas_used(322) |
| `NetworkMetrics`(346) | 평균 블록 크기 절사. 블록 시간 = 시간차/(n-1). n>1, 시간차>0일 때만 |
| `TokenBalances`(394) | 0~최신 전체. topic 3개 이상, data 32바이트 이상. 양수 잔액만. 순서 비결정 |
| `AddressStats`(503) | 금액은 성공 거래만. gas는 `chains.GasPayer` 기준. 비용은 실효 가격 있을 때만. 호출 수는 `To`와 입력이 있는 거래. 시각 0은 없음 |

- 동률 비결정은 Go에도 있다. 그래서 `dumpPorts`는 결과를 주소순으로 다시 정렬해 비교한다(`pkg/app/postgres_test.go:322-337`). plan 4.10의 "Go 구현의 정렬 규칙을 옮긴다"는 옮길 규칙이 없다. 2차 정렬 키를 새로 정해야 한다.
- `TokenBalances`를 SQL로 하려면 `logs.data`의 uint256을 `numeric`으로 바꿔야 한다. `erc20_transfers.value`(`0002_address_tokens.sql:35-45`)는 `token.transfers` feature에 의존한다.

## 계획에 반영할 것

1. 3.4-1: 시스템 컨트랙트 키를 이 문서 4장으로 채운다. 접두사는 `keys.go:15-38`, `consensus/keys.go:13-19`, `feedelegation/meta.go:19-22`다.
2. 3.4-3: 줄 번호를 88, 149, 172, 214, 260, 346, 394, 503으로 고친다. 함수는 6개가 아니라 8개다(`GasStatsByAddress`, `NetworkMetrics` 빠짐).
3. 4.8 이전: 키 형식 출처에 `systemcontracts/keys.go`를 더한다. 값이 RLP·자체 이진이라 backfill은 Go 디코더를 쓴다.
4. 4.8: 덮어쓰는 키(supply, active 색인, proposal, latest_epoch)와 N-1 블록 행의 `undo_by_height` 적합성을 표 설계 조건으로 넣는다.
5. 4.10: 동률 2차 정렬 키를 새로 정한다고 쓴다.
6. 4.10: `blocks`의 miner·시각 필터가 지금은 페이지 창 안에서만 적용된다고 쓰고, 결과를 유지할지 정한다.
7. 4.10 또는 12: `blocksRange`, `transactions` 범위, `transactionsByAddress`의 N+1 제거는 스키마 변경 없이 먼저 할 수 있는 작업으로 분리한다.
8. 1장/12장: 3B를 원장, `pkg/query`(목록 조회·카탈로그), 나머지로 나눠 순서를 다시 본다. 뒤 단계가 요구하는 것은 앞의 둘이다.
9. 12장 P3B-12(파티셔닝)와 4.4, 4.5: 뒤 단계 소비자가 없다고 표시한다.
