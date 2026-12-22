# P6-13 첫 단계 검토: 핸들러 조립 동작 고정 테스트

대상: `pkg/api/assembly_*_test.go`, `pkg/api/testdata/route-table.txt`. 작성자와 다른 사람이 검토했다.

## 결론

병합을 막을 문제는 없다. 프로덕션 코드 변경은 없다.

## 확인한 것

- 라우트 표와 수명 테스트를 `server.go`, `chains.go`와 대조해 읽었다. 고정 포트와 `time.Sleep`은 없다.
- 작성자와 따로 고른 변이 7개를 `go test -overlay`로 실행했다. 모두 새 테스트가 잡았다. REST에 RPC 프록시 연결, 멀티체인 `HealthOnly`에서 체인 라우트 등록, verifier가 없을 때 `POST /api` 생략, `DeclaredOnly` 체인에 JSON-RPC 등록, 체인의 직접 구독 모드 누락, 멈춘 체인에 404 응답, 체인 읽기 예약 미해제다.
- `go test -race -count=3 ./pkg/api`와 `GOMAXPROCS=1 go test -count=5 -run TestAssembly ./pkg/api`: 통과.

## 후속으로 남긴 것

진행 기록 4절의 항목 중 7번(다시 만들기에 실패하면 닫은 핸들러가 캐시에 남는다)과 6번(500 응답의 본문)은 조립을 합칠 때 고친다. 1번(플레이그라운드 경로)은 P6-13의 마지막 PR에서 고친다. 나머지는 현재 동작을 유지한다.
