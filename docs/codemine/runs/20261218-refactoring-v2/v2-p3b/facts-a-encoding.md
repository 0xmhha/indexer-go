# V2-P3B 사실 확인 A: 코어 인코딩과 D9

기준 HEAD `f42c6509`. 대상은 `plan.md`의 3.2, 4.3, 4.4, 9장, 13장 질문 3과 7, 결정 D9다.

실험은 두 건이다. 둘 다 `go test -overlay`로 돌리고 임시 파일은 지웠다.

- `go test -overlay=... -run ZZFact -v ./pkg/core/model`: PASS
- `bash scripts/test-postgres.sh ./pkg/storage/postgres`(`-run=ZZFact`, `-p=2`): PASS

## 1. `logs` 컬럼으로 `model.Log`를 복원할 수 있는가

복원할 수 있다. `model.Log`의 필드는 9개이고 모두 컬럼이 있다(`pkg/core/model/model.go`의 `Log`, `migrations/0001_core.sql`, `logs.go:54`, `logs.go:162`).

| 필드 | 컬럼 | 비고 |
| --- | --- | --- |
| `Address`, `Data` | `address`, `data` | nil `Data`는 빈 바이트로 저장한다 |
| `Topics` | `topics` | 전체를 32바이트씩 이어 저장한다. 4개 초과도 보존한다 |
| `BlockNumber`, `BlockHash`, `TxHash` | 같은 이름 | |
| `TxIndex`, `Index` | `tx_index`, `log_index` | `integer`다 |
| `Removed` | `removed` | |

`Log`에는 `BlockTime`과 `Ext`가 없다. `exec_visible_logs`는 `SELECT l.*`라서 같은 컬럼을 준다(`0014_execution.sql:203`).

실험에서 토픽 0개, 6개, nil `Data`, `Removed=true`인 로그가 `receipts.data` 디코딩 결과와 구조체까지 같았다. RLP 디코딩도 빈 토픽과 빈 데이터를 non-nil로 준다.

조립할 때 주의할 점이 있다.

- `SetReceipt`만 부르면 `logs` 행이 0개다(실험). 지금은 수집 경로가 `IndexLogs`를 따로 부른다(`fetcher_processing.go:20-30`). 로그를 `data`에서 빼면 `SetReceipt`가 로그도 써야 한다. 그러지 않으면 포트 계약이 달라진다.
- `logs`의 PK는 `(block_number, tx_index, log_index)`다. 영수증 조립은 `tx_hash`와 `block_hash`도 조건에 넣어야 한다. 롤백 없이 같은 높이를 다시 쓰면 남은 행이 섞일 수 있다(추정).
- 한 영수증 안에 같은 `Index`를 가진 로그가 오면 행이 합쳐진다. 일반 수집 경로에서 `Index`의 유일성을 검사하는지는 확인 못 함. 실행 모드는 검사한다(`exec_core.go`의 `validateExecutionCore`).

## 2. 영수증과 블록의 `data`에 남는 것

`Logs`를 빼면 `receipts.data`에는 `receiptRecord`의 나머지 필드가 남는다. `Type`, `Status`, gas 두 개, 가격 두 개, `BlobGasUsed`, `ContractAddress`, `Bloom`, 위치 네 개, `Ext`다(`codec.go`의 `receiptRecord`). `Ext`와 `Bloom`은 컬럼이 없으므로 `data`에 남겨야 한다.

`Transactions`를 빼면 `blocks.data`에는 헤더 필드 전부와 `Uncles`, `Withdrawals`, `Ext`가 남는다(`codec.go`의 `blockRecord`). 계획의 승격 컬럼만으로는 블록을 복원할 수 없다.

블록 조립에는 조건이 필요하다.

- `transactions`는 `block_number`와 `block_hash`로 읽어야 한다. `SetBlock`은 같은 높이의 옛 거래 행을 지우지 않는다(`blocks.go:62-104`). `DeleteBlock`도 거래를 남긴다(`blocks.go`의 `DeleteBlock` 주석).
- 헤더와 거래를 두 문장으로 읽으면 그 사이에 커밋이 낄 수 있다(추정, READ COMMITTED). 지금은 한 행이라 원자적이다. 한 문장 JOIN이나 `tx_count` 대조가 필요하다.
- 거래를 읽어야 하는 곳은 `GetBlock`만이 아니다. `history`의 통계와 `NetworkMetrics`가 `block.Transactions`를 쓴다(`history.go:363` 등, `historical.go:117`). 블록 창(`block_window.go:20-31`)과 시간 조회(`historical.go:84`)도 `data`를 직접 디코딩한다.

`orphaned_blocks`는 별도 `block`, `receipts` 컬럼에 전체 인코딩을 둔다(`reorg.go:155-190`). 계획 4.4의 대상이 아니면 그대로 둔다.

## 3. 실행 모드: 바이트에 묶인 것

part digest, manifest, ACK는 모델 인코딩 바이트에 묶여 있지 않다.

- part digest는 wire payload의 SHA-256이다(`pkg/execution/prepare.go:79`).
- 게시된 블록의 재확인은 정규화한 `execwire` 결과의 SHA-256을 비교한다(`exec_confirm.go`, `MarshalResult` 뒤 `sha256`).
- 게시 단계는 `blocks.data`를 디코딩해 해시, 부모, 상태 루트만 비교한다(`exec_publish.go:105-115`).

바이트를 직접 비교하는 곳은 불변 가드 세 곳이다.

| 곳 | 비교 | 4.4의 영향 |
| --- | --- | --- |
| `blocks.go:50` | `blocks.data` | 헤더 전용이면 거래 목록이 비교에서 빠진다 |
| `blocks.go:85` | `transactions.data` | 4.4는 영향 없다. 거래 인코딩을 바꾸면 영향이 있다 |
| `exec_core.go:105-116` | `receipts.data` 전체 | 로그가 비교에서 빠진다. 로그는 logs writer가 필드로 비교한다(`exec_core.go:133`) |

이미 기록한 part는 `apply`를 다시 부르지 않고 `exec_parts`를 비교해 끝낸다(`exec_parts.go`의 `old != p` 분기). part 행과 코어 행은 한 트랜잭션이다. rewind는 목표 높이 위의 코어 행을 지운다(`exec_rewind.go`의 `core_purge`). 그래서 옛 빌드의 바이트와 새 빌드의 바이트를 가드가 비교하는 경로는 찾지 못했다. bootstrap 직후 같은 특수 상태까지 모두 따지지는 않았다.

따라서 4.4는 실행 모드 digest를 깨지 않는다. 조건은 다음과 같다.

- 새 디코더가 버전 1 행도 읽는다. 옛 빌드가 쓴 `blocks` 행을 새 빌드가 게시 단계에서 읽을 수 있다.
- 가드가 약해지는 부분(거래 목록, 로그 목록)은 다른 writer의 가드와 part digest가 덮는다고 추정한다. 조립 때 남은 행이 보이지 않는지 테스트가 필요하다.

## 4. 모델 인코딩을 읽고 쓰는 다른 곳

| 곳 | 근거 | 4.4(PG 전용 새 함수)의 영향 |
| --- | --- | --- |
| Pebble 블록, 거래, 영수증 | `pebble_model.go:32,56,89` | 없음 |
| Pebble orphan | `orphan.go:131,139` | 없음 |
| PG orphan | `reorg.go:166,176` | 없음 |
| capture 정규화 행 | `evmdata/data.go:180-205` | 없음 |
| `indexingstatus` 검색 | `search.go:246` | 없음 |
| acquisition queue | `acquisition.go:246,252` | 크기 계산만 한다 |

outbox는 이 codec을 쓰지 않는다. 이벤트는 JSON이고 블록 이벤트는 geth 헤더만 담는다(`pkg/events/encoding.go:86-95`). replay는 JSON-RPC 원문을 기록한다(CLAUDE.md의 Sources). records 표의 `data`는 모델 codec 호출이 없다. `undo_log`는 코어 4개 표를 담지 않는다(`0012_undo_by_height.sql`).

`Encode*` 자체를 바꾸면 영향이 크다.

- Pebble 골든 키스페이스가 값의 길이와 해시를 고정한다(`testdata/golden/keyspace.txt`).
- capture의 `RowManifest`가 행 바이트의 SHA-256을 가진다(`capture/rows.go:115`). 같은 블록을 다시 capture하면 저장본과 비교해 `ErrConflict`가 난다(`capture/store.go:205-222`, 코드로 추정).
- capture API는 codec 이름을 `model.block.v1` 등으로 알린다(`capture/rows.go:18-33`).

## 5. 버전 바이트 검사

검사 규칙은 그대로다. `EncodingVersion`은 1이고(`codec.go:16`), `decode`는 다른 값이면 `ErrEncodingVersion`을 낸다(`codec.go:217`). 달라진 점은 `Decode*`가 모든 실패를 `*model.DecodeError`로 감싼다는 것이다(`codec.go:27`). `errors.Is(err, ErrEncodingVersion)`은 `Unwrap`으로 동작한다. 공개 오류 문구는 `publicerror.go:106`이 내부 오류로 바꾸고, 알림은 본문을 null로 둔다(`notifications/body.go:175`).

4.4에서 `EncodingVersion` 상수를 2로 올리면 Pebble, orphan, capture까지 바뀐다. PG 헤더 인코딩에만 별도 버전 값을 써야 한다.

## 6. D9: `PostState`와 블롭 가스 가격

### 확인한 사실

- D9는 비잔티움 이전 영수증을 오류로 멈추고 `PostState`와 블롭 가스 가격을 3B에서 함께 설계한다(README:106). D10은 유효 가스 가격 규칙이고 저장 형식과 무관하다(README:108).
- `model.Receipt`에 `PostState`가 없다. 거부는 `hooks.go:186-189`(JSON)와 `hooks.go:214-215`(binary)다.
- RPC 경로의 `BlobGasPrice`는 노드 JSON에서 온다(`hooks.go`의 `ReceiptFromGeth`, `gethconv.go:95`).
- binary 경로(era, capture, node feed)는 `WithBlobSchedule`이 있어야 채운다(`binary.go:204-216`). 이 옵션을 쓰는 프로필은 `pkg`, `x`, `examples`에 없다.
- `BlobGasPrice` 필드는 모델, codec, jsonv2에 이미 있다(`codec.go`의 `receiptRecord`, `jsonv2/encode.go:248`). 없는 것은 스케줄 공급뿐이다. 저장 형식 변경이 아니다.
- 영수증 루트 검사는 원문 바이트로 한다(`evmdata/data.go:350`, `nodefeed/source.go:185`). 모델 필드가 필요 없다.
- jsonv2의 예약 이름에 `root`가 이미 있다(`extension_json.go:23`).
- `rlp:"optional"` 꼬리 필드 실험: 값이 없으면 바이트가 같고, 새 코드는 옛 바이트를 읽는다. 옛 코드는 값 있는 새 바이트를 `too many elements`로 거부한다.
- `Status != 1`을 실패로 보는 코드가 있다. 잔액 회계(`accounting.go:110`, `x/arc/accounting.go:45`), 컨트랙트 생성(`address.go:73`), AA(`setcode.go:69`), 통계(`history.go:524`)다. `PostState`를 저장해도 성공 여부는 알 수 없다.

### `PostState` 선택지

| 선택지 | 내용 | 장점 | 단점 |
| --- | --- | --- | --- |
| P1 | `Receipt.PostState []byte`, codec 꼬리에 `rlp:"optional"` | 옛 데이터와 골든이 그대로다. 백필이 없다 | 옛 빌드의 거부 문구가 버전 오류가 아니다 |
| P2 | 영수증 버전 바이트 2 | 옛 빌드가 분명히 거부한다 | 모든 영수증을 2로 쓰면 골든, capture digest, 불변 가드가 바뀐다. 값 있을 때만 2로 쓰면 디코더가 둘이다 |
| P3 | 모델 밖 `Ext`에 담는다 | codec 구조가 그대로다 | 표준 필드가 확장에 들어간다. `root`는 예약 이름이라 jsonv2 형태를 따로 처리해야 한다 |
| P4 | 지금처럼 거부한다 | 변경이 없다. 대상 체인은 영향이 없다 | 비잔티움 이전 블록을 못 읽는다 |

P1에서 P3까지 함께 정할 것은 다음과 같다.

- 상태 의미: `Status`를 0으로 두면 실패로 계산한다. 성공 여부를 모를 때 값 이동을 어떻게 계산할지 먼저 정해야 한다(`balance.native` 거부, trace 사용 등).
- PG: `post_state bytea NULL`은 조회가 필요할 때만 둔다. `status bigint NOT NULL`은 유지하거나 NULL을 허용한다.
- jsonv2: `root`를 쓰고 `status`를 뺀다. 지금은 `status`를 항상 쓴다(`jsonv2/encode.go`의 `Receipt`).
- GraphQL: `status`가 `Int!`다(`types_core.go:151`). 그대로 두고 nullable `root`를 더하거나, `status`를 nullable로 바꾼다. 뒤는 호환이 깨진다.
- v1 JSON-RPC와 GraphQL은 `gethconv.ReceiptToGeth`를 지난다(`gethconv.go:290`). `PostState` 복사를 더해야 한다.

### 블롭 가스 가격 선택지

| 선택지 | 내용 | 장점 | 단점 |
| --- | --- | --- | --- |
| B1 | 프로필이 `WithBlobSchedule`을 공급한다 | 훅이 이미 있다. 저장 형식이 그대로다 | 체인별 포크 스케줄과 소스 간 동치 증명이 필요하다. 이미 저장한 nil은 다시 수집해야 채운다 |
| B2 | nil을 유지한다 | 변경이 없다 | binary 경로의 blob 영수증 가격이 계속 비고, 잔액 회계가 그 비용을 더하지 않는다(`accounting.go`의 `TxFeeDeltas`) |

PG의 `blob_gas_price` 컬럼(4.3)은 두 선택지 모두 NULL 허용이어야 한다.

## 7. `bigint` 컬럼과 `uint64`

`i64()`는 검사 없이 `int64(v)`다(`store.go:419`). 실험에서 `i64(MaxUint64)`는 `-1`이고 `uint64`로 되돌리면 원값이다. 값은 보존되지만 SQL의 정렬과 범위 비교가 틀어진다. 시간 조회는 `bigintOf`로 상한을 자른다(`historical.go:31`).

| 승격 컬럼 | `int64` 초과가 정상 입력인가 |
| --- | --- |
| `blocks.gas_limit`, `gas_used` | geth 합의 상한이 2^63-1이다(`params.MaxGasLimit`, go-ethereum v1.16.5). 다른 체인은 확인 못 함 |
| `transactions.gas_limit`, `receipts.gas_used`, `cumulative_gas_used` | 블록 gas 상한 아래다(추정) |
| `transactions.nonce` | 형식상 2^64 미만까지 가능하다. 실제 계정 nonce로는 도달하기 어렵다(추정). genesis가 큰 nonce를 주는 사설 체인은 예외일 수 있다(추정) |
| `blocks.blob_gas_used`, `excess_blob_gas`, `receipts.blob_gas_used` | 타입은 `uint64`다. 정상 체인 값은 작다(추정) |

계획에 없는 `uint64` 중 전 범위를 정상으로 쓰는 것은 블록 `Nonce`(PoW)다. 컬럼으로 올리면 `numeric(20,0)`이어야 한다. 실행 상태 표는 nonce에 이미 `numeric(20,0)`을 쓴다(`0014_execution.sql:42`).

## 계획에 반영할 것

1. 1장, 3.2: `codec.go` 참조를 `Transactions:137`, `Logs:66`, `encode:209`, `decode:217-233`으로 고치고 `DecodeError` 감싸기를 적는다.
2. 4.4: `model.Log`는 `logs`로 완전히 복원된다고 확정한다.
3. 4.4: `SetReceipt`가 로그도 쓰도록 바꾸거나 포트 계약 변경을 명시한다.
4. 4.4: 조립 조건(`block_hash`, `tx_hash`, 한 문장 읽기 또는 개수 대조)과 남은 행 테스트를 넣는다.
5. 4.4: `history`, 블록 창, 시간 조회, rewind를 영향 읽기 경로에 더한다.
6. 4.4: PG 전용 버전 값을 쓰고 `EncodingVersion`과 `Encode*`는 바꾸지 않는다. 새 디코더는 버전 1도 읽는다.
7. 4.4, 13장 질문 3: digest와 ACK는 안 깨진다. 질문을 "약해지는 불변 가드를 다른 writer 가드와 digest로 충분하다고 보는가"로 바꾸고, 추천을 다시 정한다.
8. 4.3: `receipts.data`에 `Ext`, `Bloom`이 남고 `blocks.data`에 헤더가 남는다고 적는다.
9. 4.3, 13장 질문 7: `i64()`의 실제 동작을 적는다. 승격 컬럼은 gas 계열은 거부, nonce는 `numeric(20,0)` 안을 선택지에 더한다.
10. 2장, 4장: D9 절을 새로 만든다. `PostState`(P1~P4)와 성공 미상 처리를 사용자 결정으로 올린다.
11. 4장, 13장: 블롭 가스 가격은 저장 형식 변경이 아니라 스케줄 공급 문제(B1, B2)라고 적는다.
12. 11장: `SetReceipt` 로그 왕복, 남은 거래 행, 버전 1 읽기 테스트를 더한다.
