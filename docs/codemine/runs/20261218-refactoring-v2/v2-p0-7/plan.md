# V2-P0-7 JSON-RPC 필터 클라이언트별 상한과 크기 상한

기준 main `e2d565e`. 사용자 결정 D15 = A에 따른다. 출처는 V2-P0-4 검토의 M3(`v2-p0-4/review.md`)다.

## 1. 무엇을 왜 바꾸나

활성 필터 상한 `maxFilters = 4096`은 서버 전체에 하나다(`pkg/api/jsonrpc/filter_manager.go:123`, `:312`). 호출자를 구분하지 않는다.

- 한 주소가 4,096개를 독점할 수 있다. 기본 속도 제한(초당 100개, 버스트 200)에서 만드는 데 약 39초 걸린다.
- 필터는 5분 동안 조회가 없을 때만 지워진다. 초당 약 14회 조회하면 계속 살려 둘 수 있다.
- 그동안 다른 모든 클라이언트의 `eth_newFilter`는 `-32060`을 받는다.
- 필터 크기도 제한이 없다. 본문 2 MiB 안에 주소 약 46,000개가 들어가므로 4,096개면 약 3.7 GB다(계산값, 측정하지 않았다).

고치는 방법은 둘이다.

1. 클라이언트 주소별 상한을 전역 상한 옆에 둔다.
2. 필터 하나의 토픽 자리, 자리별 값, 주소 개수에 상한을 둔다.

## 2. 결정 사항(D15 = A)

- 클라이언트 주소는 속도 제한기가 쓰는 값과 같다. 연결의 peer이고, `api.trusted_proxies`의 프록시가 전달한 `X-Forwarded-For`/`X-Real-IP`만 믿는다.
  jsonrpc가 헤더를 다시 읽지 않는다. `ClientIP` 미들웨어가 정한 주소를 요청 컨텍스트에 실어 주고, charger처럼 컨텍스트에서 꺼낸다.
- 상한은 설정할 수 있다. `api.jsonrpc.max_filters_per_client`, 기본 64, 0 이하는 설정 로드에서 거절한다.
- 상한에 닿으면 `eth_newFilter`, `eth_newBlockFilter`, `eth_newPendingTransactionFilter`가 `-32060`(LimitExceeded)과 분명한 메시지로 답한다.
  `eth_uninstallFilter`나 만료가 슬롯을 돌려준다.
- 컨텍스트에 주소가 없으면(내부 호출, 시험) 하나의 대체 버킷을 쓴다. 문서에 적는다.
- 크기 상한은 go-ethereum v1.16.5 `eth/filters/api.go:51,53`을 따른다. 토픽 자리 4개, 자리별 값 1,000개, 주소 1,000개(이름 붙인 상수).
  넘으면 만들 때 `-32602`로 거절한다. `eth_getLogs`도 같은 검증 함수 하나를 쓴다.

## 3. 대상 파일과 줄

| 파일 | 줄 | 바꿀 것 |
| --- | --- | --- |
| `internal/api/middleware/clientip.go` | 45-65(`ClientIP`) | 정한 주소를 컨텍스트에 싣는다. 키와 꺼내는 함수는 새 `clientaddr.go` |
| `pkg/api/jsonrpc/filter_manager.go` | 119-140, 267-275, 301-315, 354-363 | `Filter.Client`, 클라이언트별 개수, `NewFilterForClient`, 제거·만료 때 개수 감소, `ErrTooManyClientFilters` |
| `pkg/api/jsonrpc/methods_filter.go` | 16-145, 397-407 | 컨텍스트의 주소로 필터 생성, 크기 검증 호출, 새 오류 매핑 |
| `pkg/api/jsonrpc/methods_logs.go` | 14-160 | 같은 크기 검증 호출 |
| `pkg/api/jsonrpc/filter_limits.go`(새) | - | 상수와 검증 함수 하나 |
| `pkg/api/jsonrpc/server.go`, `methods.go` | 19-24, 35-40 | `SetMaxFiltersPerClient` |
| `internal/config/config.go` | 311-333, 740-750, 1262-1280, 1735-1760 | `APIConfig.JSONRPC`, 기본값, 환경 변수, 검증 |
| `pkg/api/config.go`, `pkg/api/server.go`, `pkg/api/chains.go`, `pkg/app/app.go` | 각각 Config 필드, 서버 생성부 | 설정값을 단일 체인과 멀티체인 서버에 전달 |
| `docs/CONFIG.md`, `docs/API.md`, `docs/FRONTEND_MIGRATION.md`, `CLAUDE.md` | - | 새 키, 상한 표, 클라이언트 영향, 한 문장 |

## 4. RED 조건

새 시험이 먼저 실패해야 한다. 컴파일 실패가 아니라 단언 실패여야 하므로 시그니처만 있는 빈 구현을 먼저 둔다.

1. 한 클라이언트가 상한까지 만든 뒤 다음 필터가 `-32060`을 받지 못한다.
2. 상한에 닿은 클라이언트가 있어도 다른 클라이언트는 만들 수 있어야 하는데, 지금은 전역 개수만 본다.
3. `eth_uninstallFilter`와 만료 뒤에도 슬롯이 돌아와야 한다.
4. 신뢰한 프록시 뒤의 서로 다른 클라이언트는 따로 센다. 미들웨어가 컨텍스트에 주소를 싣지 않으면 실패한다.
5. 토픽 5자리, 자리별 값 1,001개, 주소 1,001개가 `eth_newFilter`와 `eth_getLogs`에서 `-32602`가 된다.
6. 설정: 기본값 64, 환경 변수 읽기, 0과 음수 거절.

## 5. GREEN 기준

- 위 시험이 모두 통과한다. 기존 필터 시험은 기댓값을 바꾸지 않는다. 전역 4,096개를 채우는 시험 둘만 클라이언트 상한을 올려서 돌린다.
- 새 동시성 시험만 `-run`으로 지정해 `GOMAXPROCS=1`과 기본값에서 `-race -count=200`을 한 번씩 통과한다.
- `go build ./...`, `go vet ./...`, `make lint`, 계획된 패키지 시험, 스키마·메서드 스냅샷 시험이 통과한다. `go.mod` 변경은 0줄이다.

## 6. 클라이언트에 보이는 변화

- 한 주소가 활성 필터를 65개째 만들면 `-32060`을 받는다(기본). 폴링하지 않는 필터는 `eth_uninstallFilter`로 지운다.
- 토픽 자리가 5개 이상이거나 값이 1,000개를 넘는 필터, 주소가 1,000개를 넘는 필터는 `-32602`다. `eth_getLogs`도 같다.
- 리버스 프록시 뒤에서 `trusted_proxies`를 비우면 모든 클라이언트가 프록시 주소 하나로 보여 상한 64개를 함께 쓴다. 속도 제한과 같은 제약이다.

## 7. 범위 밖

- 필터 하나의 메모리 총량 상한, 필터 조회 빈도 제한(m5).
- API 키별 상한. 주소 기준만 한다.
- `eth_subscribe`와 WebSocket 필터.
- 전역 4,096개 값의 변경.
