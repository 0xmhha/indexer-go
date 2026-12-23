# 리뷰 6: `GET /version`

## 결론

고친 뒤 병합한다. 응답의 모양과 기존 호환성은 괜찮다. `node.role: api`의 DB 읽기와 `enabledFeatures`의 누락을 고쳐야 한다.

## 고칠 것

| 심각도 | 위치 | 내용 |
|---|---|---|
| 높음 | `pkg/app/app_version.go:39`, `pkg/api/version.go:85` | `api` 역할은 요청마다 기능 상태를 DB에서 읽는다. 읽기는 API의 공용 pool을 쓰고 시간 제한이 없다. 인증을 켜도 key 없이 호출된다. |
| 중간 | `pkg/app/app_version.go:35`, `pkg/app/app_version.go:55` | 켜진 `dex.orderbook`이 `enabledFeatures`에 없다. `Pipeline.Features()`는 handler가 있는 기능만 답하는데 이 기능은 handler가 없다(`internal/features/dex/orderbook/service.go:96`). 저장된 상태에도 남지 않는다. |
| 낮음 | `internal/api/schematext/schematext.go:49`(appendType), `docs/API.md` | 해시는 인자 기본값, deprecation, interface 구현 관계가 바뀌어도 같다. union 구성원과 input field 기본값도 출력에 없다. 해시가 같다고 스키마나 동작이 같다고 볼 수 없다는 문장을 문서에 넣는다. |
| 낮음 | `internal/api/schematext/schematext.go`(query 주석) | 주석은 list와 non-null 겹을 6개까지 따라간다고 쓴다. 실제는 4개다. 5개면 `[[?!]!]!`가 된다. 지금 스키마에는 `?`가 없다. |
| 낮음 | `pkg/api/version.go:88` | 읽기에 실패하면 요청마다 Warn을 남긴다. 클라이언트가 연결을 끊어 취소된 경우도 같다. 인증 없는 경로라 로그가 제한 없이 늘 수 있다. |
| 낮음 | `pkg/api/chains.go:368` | 멀티체인에서 GraphQL을 끄면 해시를 빼야 하는데 이를 확인하는 테스트가 없다. |

### 높음 항목의 수정 방향

답을 5초 보관하고, 읽기는 한 번에 하나만 2초 제한으로 한다. 이렇게 하면 `/version`이 잡는 연결은 많아야 1개다.

### `dex.orderbook` 재현

`dex.pools`, `dex.trades`, `dex.orderbook`을 켜고 띄웠다. order book 서비스는 실행 중이었고 `enabledFeatures`에는 앞의 둘만 있었다. `api` 역할은 order book을 실제로 제공하는 프로세스인데도 같은 이유로 빠진다(코드로 확인).

## 참고

- **호환성**: `version`, `name`의 값과 `Content-Type`은 그대로다. chi의 `Get`이라 HEAD와 다른 method의 처리도 그대로다. 본문 전체를 비교하던 클라이언트는 깨진다. 키를 더하는 것이 과제이므로 받아들인다. 저장소의 `deployments/scripts/health-check.sh`는 `version` 키만 본다.
- **체인 설명의 갱신**: 핸들러는 store가 바뀌면 다시 만들어지고 설명도 다시 잡는다. 만드는 중에 체인이 다시 뜨면 `publish`가 버리고 다시 시작한다. `profile`과 `features`는 bootstrap이 끝난 뒤 바뀌지 않는다. `/version`은 요청마다 lease를 잡지 않는다. 문제를 찾지 못했다.
- **핸들러를 못 만드는 체인**: `/chains/{id}/version`도 500(`chain API is unavailable`)이나 503이다. 다른 체인 경로와 같고 문서에는 500이 없다.
- **정보 노출**: 오류 문자열과 저장소 원인은 응답에 나가지 않는다. 새로 보이는 것은 빌드 커밋, profile, 기능 이름이다. 공개 저장소의 빌드라 커밋으로 소스 버전을 특정할 수 있다. 설정값과 주소는 없으므로 문서의 선택은 받아들일 만하다. 다만 key 인증을 켜면 단일 체인의 기능은 key 없이 보이고 멀티체인의 체인별 기능은 key가 필요하다.
- **해시의 결정성**: 줄과 인자를 정렬하므로 프로세스와 실행에 따라 달라지지 않는다. 확장 타입도 포함한다. 스냅샷 파일은 바뀌지 않았고 `SchemaSnapshot` 테스트가 통과했다.

## 종료 때 남는 pgx goroutine

실제 제품의 누수다. 이번 변경과 무관하다. `HEAD`를 그대로 복사한 곳에서 재현했다.

- **재현**: PostgreSQL 멀티체인 App을 띄우고 150~210ms 뒤에 종료하기를 반복했다. 19~27번째에서 goroutine 하나가 3초 뒤에도 남았다.
- **발생 지점**: 체인 writer의 `BlockRepo.SetBlock`이 `blockTx.flush`(`pkg/storage/postgres/pending.go:43`)에서 batch를 보낸다. 그때 종료가 context를 취소한다.
- **원인**: pgx v5.7.5의 `Pipeline.getResults`는 수신에 실패하면 `closed`만 세우고 context watcher를 `Unwatch`하지 않는다(`pgconn/pgconn.go:2309`). 뒤의 `Pipeline.Close`는 `closed`라서 바로 돌아간다. 소스와 생성 시점의 stack으로 확인했다.
- **크기**: 걸릴 때마다 goroutine 하나와 닫힌 연결 객체가 남는다. `Shutdown`은 정상으로 끝났다. 단일 체인은 프로세스가 끝나므로 영향이 없다. 멀티체인에서 체인을 자주 다시 띄우면 쌓인다.
- pgx의 새 버전에서 고쳐졌는지는 확인하지 않았다. 고치지 않았다.

## 확인한 것

- **mutation**: 14개 중 13개를 테스트가 잡았다. 살아남은 것은 "멀티체인에서 GraphQL을 꺼도 해시를 계산한다"이다(`if cr.hashSchema`를 `if true`로).
- **해시 확인**: 임시 스키마로 기본값, deprecation, interface 구현의 변화가 해시 입력에 안 나타나는 것을 확인했다.
- 임시 테스트는 `$TMPDIR`와 `-overlay`를 썼다. 직접 띄운 PostgreSQL 컨테이너는 지웠다.

## 확인하지 않은 것

- lint, `check-ast`, `check_docs`, `gofmt`, `-race`
- `pkg/app` 전체와 PostgreSQL 전체 묶음
- execution mode와 managed feed에서의 `enabledFeatures`
- 느린 DB에서의 `pool.Close` 지연

## 반영

- **높음**: 답과 실패를 5초 보관하고 읽기는 한 번에 하나, 제한 2초로 바꿨다. 예약 reader는 `api` 역할에 없어 쓰지 않았다. PostgreSQL 시험에서 읽기가 막혀도 대기 연결은 1개다.
- **중간**: 해석이 끝난 전체 기능 집합을 답한다. `api` 역할은 자기 order book을 더한다.
- **낮음(해시, 주석)**: 기본값, deprecation, interface, union 구성원을 더하고 주석과 문서를 고쳤다.
- **낮음(로그)**: 읽기마다 한 번 남긴다.
- **낮음(mutation)**: `TestChainVersionWithoutGraphQL`을 더했고 `if true`를 잡는다.
- **pgx goroutine**: 다루지 않았다.
