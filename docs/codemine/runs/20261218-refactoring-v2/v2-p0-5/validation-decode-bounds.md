# V2-P0-5 후속: 잔액 스냅샷 디코더 길이 검사 검증

## 1. 대상

- 브랜치는 `fix/storage-decode-bounds`다. `main`(`875939b`) 위로 rebase한 뒤 `bd75098`에서 검증했다.
- 로컬 `go env GOVERSION`은 `go1.26.12`였다. `make lint`만 `GOTOOLCHAIN=go1.26.8`로 돌렸다.
- 호스트는 다른 에이전트 약 12개와 함께 쓰는 중이었다. 시간 값은 그 부하를 포함한다.
- 로그는 `$TMPDIR/decode-bounds-review-*.log`에 있다.

## 2. 결과

| 명령 | 종료 코드 | 결과 |
| --- | --- | --- |
| `go build ./...` | 0 | 71초 |
| `go vet ./...` | 0 | 64초 |
| `GOTOOLCHAIN=go1.26.8 make lint` | 0 | 첫 시도에 `0 issues.`, 병렬 실행 거절 없음 |
| `go test -count=1 ./pkg/storage/` | 1 | 기본 10분 timeout. 그때 `TestPortContractsCatchBrokenStores`가 8분 39초째 실행 중이었다 |
| `go test -count=1 -timeout=30m ./pkg/storage/` (재실행 1회) | 0 | `ok`, 613초 |
| `go test -run '^$' -fuzz FuzzDecodeBalanceSnapshot -fuzztime=30s ./pkg/storage/` | 0 | 984,491회 실행, crasher 없음, 새 흥미로운 입력 1개(총 39개) |
| `go test -count=1 -run '^TestGoldenKeyspace' ./pkg/app` | 0 | `TestGoldenKeyspace`, `TestGoldenKeyspaceStableNet` 통과 |
| `make test-ci-short` | 0 | `ok` 122개, `FAIL` 0개, 850초 |

### storage timeout 판단

첫 실행은 테스트 실패가 아니라 Go 기본 패키지 timeout(10분)에 걸렸다. timeout 때 실행 중이던 시험은 포트 계약 전체를 고장 낸 저장소에 돌리는 `TestPortContractsCatchBrokenStores`다. 이 변경이 건드린 디코더와 직접 관계가 없다.

구현자도 `./pkg/storage/...`에 533초가 걸렸다고 적었다. 이번 실행은 호스트 부하 때문에 10분을 넘었다고 본다. 원인은 확인 안 됨이다. timeout만 30분으로 늘려 한 번 다시 돌렸고 613초에 통과했다. `make test-ci-short`는 `-timeout=10m`과 `-short`로 같은 패키지를 돌렸고 통과했다.

### fuzz 코퍼스

fuzz 뒤 `git status --short`에는 새로 쓴 검토 문서만 보였다. `pkg/storage/testdata`는 생기지 않았다. 지울 코퍼스 파일이 없었다. 총 39개 중 38개는 구현자 실행 때 Go 캐시에 쌓인 입력이다.

## 3. RED → GREEN 증거

수정을 되돌린 실행의 자세한 내용은 `review-decode-bounds.md` 7절에 있다.

| 실행 | 결과 |
| --- | --- |
| main 디코더와 RED 커밋 시험 | 9건 중 4건 실패, 모두 슬라이스 범위 패닉 |
| main 디코더와 최종 시험(임시 sentinel) | 9건 중 9건 실패 |
| 이 브랜치 | 9건 중 9건 통과. 기존 `TestBalanceSnapshot_EncodeDecode` 4건과 오류 시험 3건도 통과 |
| 덧셈 넘침 임시 시험(커밋 안 함) | main은 4건 중 4건 패닉, 이 브랜치는 4건 모두 오류 |

임시 파일을 지우고 원래 파일로 되돌린 뒤 `git diff`는 매번 0줄이었다.

## 4. 검증하지 않은 범위

- 32-bit 빌드와 실행. 32-bit 동작은 코드 읽기로만 판단했다.
- PostgreSQL 시험. 이 디코더는 Pebble에서만 쓴다.
- `make test`, `make test-race` 전체. 동시성 변경이 없어 `-race -count=200` 대상도 아니다.
- `DecodeLog`, `DecodeTxLocation`이 쓰는 go-ethereum `rlp`의 길이 검사.
