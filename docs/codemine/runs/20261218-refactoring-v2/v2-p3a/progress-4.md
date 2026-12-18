# V2-P3A 진행 기록 (P3A-4)

브랜치 `refactor/postgres-store-p3a-4`, 기준 main `04a12859`(P3A-3, #301 스쿼시 머지). 범위는 `pkg/storage/postgres`와 이 문서뿐이다. P3A-5 이후는 시작하지 않았다.

## 한 일

- `DexAggRepo`를 만들었다. `*Pool4Coordinator`만 임베딩하고 자기 필드는 없다. 선언은 `dex.go`에 둔다.
- `dex.go`, `agg.go`, `records.go`의 `*Store` 메서드 27개 수신자를 `*DexAggRepo`로 바꿨다. 공개 26개와 비공개 `saveDex` 1개다. 본문 변경은 0줄이다.
- `Store`가 `*DexAggRepo`를 임베딩한다. `newStore`는 코디네이터 하나를 만들어 `Store`와 `DexAggRepo`가 같은 포인터를 쓰게 한다. 풀은 여전히 하나다.
- 세 파일의 메서드는 모두 `s.q`, `s.write`, `s.execLater`, `saveDex`만 호출한다. 다른 저장소 메서드를 부르지 않아 전부 옮길 수 있었다.

## 계획과 다른 점

- 없다. 옮기지 못한 메서드도 없다.
- `var _ port.DexReader = (*Store)(nil)` 단언은 그대로 둔다. 임베딩 승격으로 계속 성립한다.
- `TestRepositoriesDoNotTouchPool` 표는 바꾸지 않았다. 세 파일에 `.pool` 직접 사용이 없었고 개수가 그대로 30곳이다.
- `TestStoreMethodSetUnchanged`와 `testdata/store-methods.txt`는 수정 없이 통과한다(공개 메서드 259개).

## 게이트

변경 전(기준 `556f8e03`, 트리는 `04a12859`와 같다)과 변경 후 모두 일회용 컨테이너(`scripts/test-postgres.sh`)에서 돌렸다.

| 명령 | 변경 전 | 변경 후 |
| --- | --- | --- |
| `test-postgres.sh ./pkg/storage/postgres ./pkg/app -run '^(TestPortContracts\|TestPostgresMatchesPebble)$' -v` | PASS. `TestPortContracts/Dex`, `Aggregates`, `Records` 통과, `TestPostgresMatchesPebble` 통과 | PASS. Dex, Aggregates, Records 통과(3.0초, 1.5초, 3.1초), `TestPostgresMatchesPebble` 통과(4.3초) |
| `go build ./...`, `go vet ./...` | | 통과 |
| `GOTOOLCHAIN=go1.26.8 make lint` | | 0 issues |
| `go test -count=1 ./pkg/storage/...` | | ok (`pkg/storage` 126초) |
| `test-postgres.sh ./pkg/storage/postgres/... -timeout=45m` | | ok, 181초 |
| `betterleaks git . --pre-commit --staged` | | no leaks found |

## 돌리지 않은 것

- 골든 파일과 `scripts/ci_postgres_smoke.py`는 돌리지 않았다. 변경이 수신자와 임베딩뿐이고 `TestPostgresMatchesPebble`이 읽기 포트를 비교한다. 머지 전 CI가 스모크를 덮는다.
- 동시성 코드를 바꾸지 않아 race 게이트는 돌리지 않았다.
- 변경 후 `-v`로 통과·Skip 건수를 세지는 않았다. 위 하위 테스트 통과 줄만 확인했다.
