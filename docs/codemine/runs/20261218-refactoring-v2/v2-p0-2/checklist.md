# V2-P0-2 checklist

항목 하나가 커밋 하나 크기다. 커밋은 영어 Conventional Commits로 쓴다.
RED 시험을 먼저 쓰고 실제로 실패하는 출력을 `progress.md`에 붙인 뒤 수정한다.

- [ ] 기준 main과 브랜치를 `progress.md`에 적는다. `go build ./...`가 현재 통과하는지 확인한다.
- [ ] `TestCompareBytecodeRejectsNearMatch`를 쓰고 RED를 확인한다.
- [ ] `calculateSimilarity`와 `MinBytecodeSimilarityThreshold`를 지우고 세 비교 함수를 정확 일치로 바꾼다. (`fix: remove fuzzy bytecode match from contract verification`)
- [ ] 유사도 기대 기존 시험을 지우거나 `false` 기대로 바꾼다. 바뀐 시험 이름을 기록한다.
- [ ] 정확 일치 세 경우(전체, 메타데이터만 다름, 불변 변수만 다름)의 기존 시험이 통과하는지 확인한다.
- [ ] `EVMVersion` 허용 목록 시험(표 기반)을 쓰고 RED를 확인한다.
- [ ] 허용 목록 상수와 `ErrInvalidEVMVersion`을 넣고 `Compile` 진입에서 검사한다. (`fix: restrict solc evm version to a known list`)
- [ ] `MaxCompilationTime` 시험(가짜 solc, 배경 컨텍스트)을 쓰고 RED를 확인한다.
- [ ] `createCompilationContext`가 호출자 컨텍스트 위에 항상 마감을 거는지 고친다. 표준 JSON 경로도 같은 컨텍스트를 쓰는지 확인한다. (`fix: enforce solc compilation deadline over caller context`)
- [ ] 다운로드 기준 주소를 주입할 수 있게 한다. 동작은 바꾸지 않는다. (`refactor: make solc download base url injectable`)
- [ ] 다운로드 시험 네 개(해시 불일치, 크기 초과, 원자적 설치, 모르는 버전)를 쓰고 RED를 확인한다.
- [ ] `list.json` 조회, 크기 제한, 임시 파일, SHA-256 검증, rename을 구현한다. (`fix: verify solc download checksum and install atomically`)
- [ ] 같은 버전 동시 다운로드를 직렬화하고 `TestDownloadVersionConcurrentCallsShareOneFetch`를 통과시킨다.
- [ ] etherscan 잡 시험 네 개를 쓰고 RED를 확인한다.
- [ ] `maxJobs`, `maxWorkers`, TTL, 429 응답, 소유 컨텍스트, `Close()`를 구현한다. (`fix: bound etherscan verification jobs and workers`)
- [ ] `pkg/api/server.go`의 `stopBackground`에서 etherscan 핸들러 `Close()`를 호출한다. 이 한 줄이 P0-3, P0-6 수정과 겹치는지 확인하고 마지막에 리베이스한다.
- [ ] `GOMAXPROCS=1 go test -race -count=200 -run '^(TestVerifyJobsAreBounded|TestVerifyWorkersAreBounded|TestFinishedJobsExpire|TestCloseCancelsRunningVerification)$' ./internal/api/etherscan`를 한 번에 통과시킨다.
- [ ] `go build ./... && go vet ./... && GOTOOLCHAIN=go1.26.8 make lint && make test-ci-short`를 돌린다.
- [ ] `go.mod`, `go.sum` diff가 0줄임을 확인한다. 새 외부 패키지가 없어야 한다.
- [ ] 운영 문서에 정확 일치 동작과 `solc` 다운로드 검증을 한 줄씩 적는다(`docs/CONFIG.md` 또는 해당 절). 문서만 바꾸는 커밋으로 분리한다.
- [ ] 스테이징 전에 `betterleaks git . --pre-commit --staged`를 돌린다. 파일은 경로를 지정해 추가한다.
