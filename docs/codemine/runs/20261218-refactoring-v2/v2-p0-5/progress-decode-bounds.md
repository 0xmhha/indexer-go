# V2-P0-5 후속: 저장 디코더 길이 검사 진행 기록

## 1. 범위

`review.md` 8절이 남긴 후속 항목이다. `pkg/storage/encoder.go`의 `DecodeBalanceSnapshot`이 `uint64` 길이를 `int`로 바꾼 뒤 검사해서, 값이 `1<<63` 이상이면 음수가 되어 검사를 통과하고 슬라이스에서 패닉한다.

브랜치는 `fix/storage-decode-bounds`다. 기준은 `main`이다.

## 2. 같은 패턴 점검

길이나 개수를 바이트에서 읽어 `int`로 바꾸고 슬라이스나 할당에 쓰는 디코더를 `pkg/`, `internal/`, `x/`에서 찾았다.

- `DecodeBalanceSnapshot`(`pkg/storage/encoder.go`)만 결함이 있다. 고쳤다.
- `DecodeLog`, `DecodeTxLocation`은 `rlp.DecodeBytes`가 길이를 검사한다.
- `pkg/storage/postgres`에는 같은 인코딩을 읽는 디코더가 없다. 길이 필드를 읽는 코드는 `binary.BigEndian.Uint64`로 고정 크기 값(높이)을 읽는 곳뿐이다.
- `pebble_setcode.go`의 `decodeSetCodeIndexValue`는 `Uint32`를 `int`로 바꾸며 음수가 되지 않는다. 슬라이스 길이로 쓰지 않는다.
- `internal/source/era/file.go`는 개수를 `uint64(size)/8`로 먼저 제한한 뒤 `make`한다. 안전하다.
- `x/stablenet/systemcontracts/codec.go`는 P0-5에서 이미 `reader`로 고쳤다.
- `pkg/window`, `internal/source/nodefeed`의 길이 읽기는 이 작업의 인코딩과 다르다. 점검 범위 밖이라 읽지 않았다.

## 3. RED

`pkg/storage/encoder_bounds_test.go`를 커밋 `279b3f3`에 넣었다.

- `TestDecodeBalanceSnapshotRejectsMalformedLengths`는 길이 필드를 `1<<63`, `^uint64(0)`, `1<<32`, 남은 길이 초과 등으로 바꾼 9개 입력을 넣는다. `recover`로 패닉을 오류로 보고한다.
- `TestDecodeBalanceSnapshotEveryPrefixIsSafe`는 정상 인코딩의 모든 접두를 넣는다.
- 고치기 전 결과는 4개 케이스 실패다. 잔액 길이 `1<<63`과 `^uint64(0)`, 변화량 길이 `1<<63`과 `^uint64(0)`가 모두 슬라이스 범위 패닉이었다.

## 4. 수정

커밋 `67313f7`이다.

- `takeLenPrefixed` 도우미가 길이를 `uint64` 그대로 남은 바이트와 비교한 뒤에야 `int`로 바꾼다.
- 오류는 새 sentinel `ErrMalformedBalanceSnapshot`을 `%w`로 감싼다. 기존에는 sentinel이 없었다.
- 정상 입력의 인코딩과 디코딩 결과는 같다. 기존 왕복 시험과 `TestGoldenKeyspace*`가 그대로 통과한다.
- 길이 0인 잔액과 변화량은 이전과 같이 `0`으로 읽는다.

## 5. Fuzz

`FuzzDecodeBalanceSnapshot`을 같은 커밋에 넣었다. 정상 인코딩 3종과 변조 2종이 시드다. 오류는 sentinel을 감싸야 하고, 성공한 값은 다시 인코딩해서 읽으면 같아야 한다.

- 명령: `go test -run '^$' -fuzz=FuzzDecodeBalanceSnapshot -fuzztime=60s ./pkg/storage/`
- 결과: 60초 동안 2,378,951회 실행했다. 새 흥미로운 입력 33개(총 38개)를 찾았고 crasher는 없다.
- crasher가 없어서 코퍼스 파일은 커밋하지 않았다.
- 다른 디코더는 고치지 않았으므로 fuzz 대상도 이것 하나다.

## 6. 게이트

| 게이트 | 종료 코드 | 비고 |
| --- | --- | --- |
| `go build ./...` | 0 | |
| `go vet ./...` | 0 | |
| `make lint` | 0 | 첫 시도는 다른 에이전트의 golangci-lint와 겹쳐 2로 끝났다. 겹치지 않을 때 다시 돌려 `0 issues` |
| `go test -count=1 ./pkg/storage/...` | 0 | postgres 시험은 DB 없이 skip, 533초 |
| `TestGoldenKeyspace`, `TestGoldenKeyspaceStableNet` | 0 | |
| `make test-ci-short` | 2 | 다른 패키지는 모두 ok. `x/arc/ingress`의 `TestMaintenanceLiveRunDrainsAndResumesBothOwnedWorkers`가 `context deadline exceeded`(9.01초)로 실패했다. 이 변경과 닿지 않는 패키지이고 호스트가 붐볐다 |
| `go test -count=1 ./x/arc/ingress/` (재실행 1회) | 0 | 214초, ok |

로그는 `$TMPDIR/v2-decode-gates.log`, `$TMPDIR/v2-decode-lint.log`, `$TMPDIR/v2-decode-ci.log`에 있다.

## 7. 남은 것

- push와 PR은 오케스트레이터가 한다.
- `pkg/window`, `internal/source/nodefeed`의 길이 읽기는 점검하지 않았다. 필요하면 별도 후속으로 둔다.

## 검토 뒤 정리

- 리뷰 권고에 따라 오프셋과 길이를 더하면 int가 넘치는 경계(`MaxInt64-15`, `MaxInt64-24`) 케이스 2개를 더했다.
- 이 문서의 커밋 해시는 rebase 전 값이다.
