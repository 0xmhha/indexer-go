# 리뷰 7d: v2의 로그와 필터, 배치 응답 크기

## 결론

막아야 할 결함은 찾지 못했다. 문서와 설명, 시험에 낮은 등급의 항목이 있다. 대상은 `eth_newFilter`의 `toBlock` 범위 변경까지 포함한 작업 트리다.

## 지적 (모두 낮음)

1. `docs/CONFIG.md:295-296`: 역순 범위는 `-32000`이라고만 쓴다. v2는 한쪽이 `latest`이면 빈 배열이다.
2. `progress-7d.md:19`: 뒤집힌 범위 처리가 go-ethereum v1.16.5와 같다고 쓴다. `toBlock`이 0이나 `earliest`이면 다르다. geth는 `api.go:463`의 조건에 걸리지 않고 빈 결과를 낸다. v2는 `-32000`이다. 같은 줄은 `earliest`도 빠뜨렸다.
3. `docs/API.md:172`: 빈 배열의 이유를 "최신 높이가 `fromBlock`보다 낮은 경우"로만 쓴다. `fromBlock`이 `latest`이고 `toBlock`이 그보다 낮은 숫자여도 빈 배열이다.
4. `docs/API.md:255` 부근: 상한 뒤의 v2 notification은 실행하지 않고 답도 없다. 문서에 이 설명이 없다.
5. `methods_logs_v2.go:269-289`: `null`인 키를 받지만 v2 OpenRPC 스키마는 `null`을 허용하지 않는다.
6. `methods_filter_v2.go:74`: `eth_newFilter`는 `toBlock`의 `earliest`, `0x0`을 거절한다. 설명은 받는 값으로 적는다.
7. 시험이 없어 해당 줄을 바꿔도 통과한다.
   - `server.go:229`: 상한과 정확히 같은 크기 (`>`를 `>=`로 바꿔도 통과)
   - `server.go:259`: 실행하지 않은 호출의 메트릭
   - `methods_logs_v2.go:261`: 읽는 중에 교체된 블록의 `blockHash` 거르기
   - v2 필터 조회의 재구성 `removed: true` (시험 코드에 해당 경우가 없다)

## 확인한 것

- v1 비교: `HEAD`와 작업 트리에 같은 요청 74건과 필터 조회를 보냈다. 본문, 상태, 헤더가 같다(필터 id만 치환). 단일, 배치, notification, 객체가 아닌 항목, HTML 문자, v1 `rpc.discover`, head가 움직이는 v1 필터를 포함한다.
- 상한 경계: 합이 32 MiB이면 남고 1바이트를 넘으면 오류가 된다.
- 엄격한 읽기: `0X`, 64비트 초과, 중첩 배열, escape로 쓴 중복 키, 긴 키의 64바이트 절단을 확인했다.
- 변형 시험 17건 중 14건은 시험이 잡았고 3건은 통과했다(7번의 앞 세 항목).
- `go test -race ./pkg/api/jsonrpc`, `pkg/app`의 `Snapshot|OpenRPC|Filter|Discover`, `go vet`(jsonrpc), `gofmt -l pkg/api`, `check_docs.py`, `git diff --check`: 통과.

## 확인하지 않은 것

lint, `check-ast`, `pkg/app` 전체, PostgreSQL, 메모리 측정. 메모리, 쓰기 오류, 취소는 코드를 읽어 판단했다.
