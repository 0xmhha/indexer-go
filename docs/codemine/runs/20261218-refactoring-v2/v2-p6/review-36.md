# 리뷰 36: 알림 stream의 `?api_key=` 경고

## 결론

병합해도 된다. 동작 결함은 찾지 못했다. 고쳐야 할 지적은 없다.

## 참고

| 심각도 | 위치 | 내용 |
|---|---|---|
| 낮음 | `internal/api/middleware/query_key.go:37` | 경고는 key를 받아들인 upgrade 요청에 남는다. 뒤에서 403(스코프, Origin), 429, 503으로 거절되는 요청과 모르는 체인 경로도 경고하고 그 라벨의 한 번을 쓴다. `docs/API.md`는 "열면"이라고 적는다. 고친다면 "열려고 하면"으로 바꾸는 정도다. |
| 낮음 | `pkg/api/stream_query_key_test.go` | `?ticket=`과 `?api_key=`를 함께 보내는 경우의 test가 없다. 코드에서는 `TicketAuth`가 400으로 먼저 끝내므로 경고가 남지 않는다. |

## 확인한 것

- **middleware 순서**(코드): `TicketAuth`, API key middleware, `WarnQueryKey` 순서다. 티켓으로 인증한 요청에는 query의 key가 있을 수 없다. key를 요구하는 모드와 선택하는 모드 모두 라벨은 key middleware가 넣는다. key를 설정하지 않으면 라벨이 없어 경고하지 않고 stream은 401이다.
- **stream 경로에 닿는 길**(코드): 단일 체인의 root 경로와 `/chains/{id}/` 경로뿐이다. `WarnQueryKey`를 거는 조건(`tickets != nil`)은 두 경로를 등록하는 조건을 포함한다. 판정은 router가 쓰는 문자열(`RawPath`, 없으면 `Path`)을 쓴다.
- **경고 조건과 실제 인증**(코드): `requestAPIKey`의 순서는 헤더, query, Bearer다. 조건은 "`X-API-Key`가 비어 있고 query 값이 있다"여서 실제로 쓴 key와 같다. query와 Bearer를 함께 보내면 query의 key를 쓰고 경고한다.
- **key 노출**(코드, test): 접속, 인증, rate limit, recovery 로그는 경로만 쓴다. 경고에는 라벨과 endpoint만 있다. 응답 본문에 key를 넣는 곳은 없다. 자식 프로세스의 전체 출력을 보는 test가 통과한다.
- **응답**: 새 middleware는 요청을 그대로 넘긴다.
- **동시성**(코드): 라벨 집합은 mutex가 지킨다. 크기는 설정한 라벨 수를 넘지 않는다.
- **문서**: `docs/API.md`와 `docs/CONFIG.md`는 코드와 맞는다.
- **test**: `-race`로 `internal/api/middleware` 전체, `pkg/api`의 stream과 티켓 test가 통과했다.

## 확인하지 않은 것

- 변이 검사, `-race` 반복, lint, `check-ast`, `check_docs`, `pkg/app` test
- 앞단 proxy의 접속 로그, 실제 브라우저
