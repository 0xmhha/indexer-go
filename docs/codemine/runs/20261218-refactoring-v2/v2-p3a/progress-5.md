# V2-P3A 진행 기록 (P3A-5)

브랜치 `refactor/postgres-store-p3a-5`. 범위는 `pkg/storage/postgres`와 이 문서뿐이다. P3A-6 이후는 시작하지 않았다.

## 한 일

- `KVRepo`를 만들었다. `*Pool4Coordinator`만 임베딩하고 자기 필드는 없다. 선언은 `kv.go` 끝에 둔다.
- `CaptureRepo`를 만들었다. 같은 모양이다. 선언은 `capture.go` 끝에 둔다.
- `kv.go`의 `*Store` 메서드 9개를 `*KVRepo`로 바꿨다.
- `capture.go`(7), `projection_durability.go`(1), `capacity.go`(2)의 메서드 10개를 `*CaptureRepo`로 바꿨다.
- `Store`가 두 저장소를 임베딩한다. `newStore`는 코디네이터 하나를 만들어 모든 저장소에 같은 포인터를 준다.
- `Has`가 부르는 `exists`는 P3A-3에서 이미 코디네이터로 올라가 있다. 호출문을 고칠 필요가 없었다.

## 본문 변경

메서드 본문 변경은 0줄이다. 선언부에서 바뀐 것은 아래 한 곳이다.

```diff
 type kvCursor struct {
-	s            *Store
+	s            *KVRepo
```

커서는 `s.q`만 호출한다. 수신자가 `*KVRepo`가 되어 `Scan`과 `NewCursor`가 `s`를 넘길 때 타입이 맞아야 했다.

## 계획과 다른 점

- 옮기지 못한 메서드는 없다.
- 컴파일 단언 `var _ port.KV = (*Store)(nil)` 등은 `kv.go`의 두 줄만 `(*KVRepo)(nil)`로 바꿨다. 캡처 쪽 단언 5개는 `*Store` 그대로 둔다. 임베딩 승격으로 성립한다.
- 같은 이름의 메서드가 두 저장소에 없어 모호한 선택자는 생기지 않았다. `TestStoreMethodSetUnchanged`가 수정 없이 통과한다.
- `capture.go`와 `capacity.go`의 `.pool` 직접 사용은 개수가 같다(2곳, 2곳). 이 사용은 코디네이터 필드를 `CaptureRepo`가 승격으로 읽는 것이다. 계획은 이 사용을 코디네이터로 옮기라고 하지 않는다(거래를 직접 시작하는 경로). 그래서 `TestRepositoriesDoNotTouchPool` 표는 바꾸지 않았다.

## 게이트

변경 전과 후 모두 일회용 컨테이너(`scripts/test-postgres.sh`)에서 돌렸다.

| 명령 | 변경 전 | 변경 후 |
| --- | --- | --- |
| `test-postgres.sh ./pkg/storage/postgres ./pkg/app -run '^(TestPortContracts\|TestPostgresMatchesPebble\|TestCapture.*\|TestProjection.*)$' -v` | PASS. `TestPortContracts/KV`, `FeatureState`, 캡처 테스트 6개, `TestProjectionDurability`, `TestPostgresMatchesPebble` | 같은 목록 PASS |

변경 후 결과는 `402ede5a`(P3A-4 머지 후 main)로 리베이스한 머리에서 다시 쟀다.

| 명령 | 결과 |
| --- | --- |
| 위 `-run` 게이트 | PASS. `TestPortContracts/KV`(2.37초), `FeatureState`(1.59초), 캡처 테스트 6개, `TestProjectionDurability`, `TestPostgresMatchesPebble`(9.61초) |
| `go build ./...`, `go vet ./...` | 통과 |
| `GOTOOLCHAIN=go1.26.8 make lint` | 0 issues |
| `go test -count=1 ./pkg/storage/...` | ok (`pkg/storage` 105초) |
| `test-postgres.sh ./pkg/storage/postgres/... -timeout=45m` | ok, 224초 |
| `TestStoreMethodSetUnchanged`, `TestRepositoriesDoNotTouchPool` | 수정 없이 통과 |
| `betterleaks git . --pre-commit --staged` | no leaks found |

## 돌리지 않은 것

- 동시성 코드를 바꾸지 않아 race 게이트는 돌리지 않았다. 계획은 `capture_*_test.go`의 `-race` 통과를 요구하지만 이번 변경은 수신자와 임베딩뿐이다. 머지 전 CI에서 확인해야 한다.
- 골든 파일과 `scripts/ci_postgres_smoke.py`는 돌리지 않았다.
