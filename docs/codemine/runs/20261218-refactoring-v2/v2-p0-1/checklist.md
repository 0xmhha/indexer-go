# V2-P0-1 checklist

항목 하나가 커밋 하나 크기다. 커밋은 영어 Conventional Commits로 쓴다.

- [ ] 기준 main과 브랜치를 `progress.md`에 적는다. `git status`가 깨끗한지 확인한다.
- [ ] 8개 패키지에서 `go test`를 먼저 돌려 goleak 없이 통과하는 것을 기록한다.
- [ ] `pkg/chainfeed/ethpeer`, `internal/opsguard`, `pkg/storage`에 `goleak_test.go`를 넣는다. (`test: add goroutine leak check to storage and peer packages`)
- [ ] `pkg/storage/postgres`에 `goleak_test.go`를 넣고 `make test-postgres`로 확인한다.
- [ ] `pkg/api/jsonrpc`에 `goleak_test.go`를 넣는다. 누수가 나오면 담당 작업(P0-6의 filter manager)을 `progress.md`에 적는다.
- [ ] `internal/api/etherscan`에 `goleak_test.go`를 넣는다. P0-2의 `h.jobs` 수정이 머지된 뒤에 넣는다.
- [ ] `internal/multichain`에 `goleak_test.go`를 넣는다. P0-6의 `trackMetrics` 수정이 머지된 뒤에 넣는다.
- [ ] `pkg/app`에 `goleak_test.go`를 넣는다. P0-6의 `Shutdown`과 구독 서버 수정이 머지된 뒤에 넣는다.
- [ ] 무시 항목(`IgnoreTopFunction`)마다 이유 주석이 있는지 확인한다. 패키지 전체 무시가 없어야 한다.
- [ ] `api_snapshot_test.go`에서 스키마 직렬화를 함수로 뽑는다. 기존 `TestSchemaSnapshot`의 결과가 같음을 확인한다. (`test: share schema snapshot serialization`)
- [ ] `TestSchemaSnapshotFullOptions`를 쓰고, 스냅샷이 없을 때 실패하는 것(RED)을 확인한다.
- [ ] `-update`로 `graphql-schema-full.txt`를 만든다. 기존 스냅샷이 새 파일의 부분집합인지 `comm -23`으로 확인한다.
- [ ] 필드를 일부러 빼서 새 시험이 실패하는 것을 한 번 확인하고 되돌린다.
- [ ] astgraph를 `$TMPDIR`에 생성해 `baseline.md`를 쓴다. 같은 커밋에서 두 번 돌려 숫자가 같음을 확인한다. (`docs: record astgraph coupling baseline for refactoring v2`)
- [ ] `go build ./... && go vet ./... && make test-ci-short`를 돌려 결과를 `progress.md`에 적는다.
- [ ] 제품 코드 diff가 0줄임을 `git diff --stat`로 확인한다.
- [ ] 스테이징 전에 `betterleaks git . --pre-commit --staged`를 돌린다. 파일은 경로를 지정해 추가한다.
