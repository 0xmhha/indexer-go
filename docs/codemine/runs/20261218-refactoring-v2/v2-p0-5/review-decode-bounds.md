# V2-P0-5 후속: 잔액 스냅샷 디코더 길이 검사 검토

## 1. 범위와 기준

이 문서는 `fix/storage-decode-bounds` 브랜치를 독립 검토한 기록이다. 구현 보고를 믿지 않고 코드와 실행 결과로 확인했다.

- 기준 main은 `875939b`다. 검토 전에 `git rebase main`을 했고 충돌 없이 끝났다.
- rebase 뒤 커밋은 `ac4782f`(RED 시험), `6017299`(수정), `bd75098`(진행 문서)다.
- 읽은 문서는 보드 `README.md`, `v2-p0-5/plan.md`, `v2-p0-5/review.md` 8절, `v2-p0-5/progress-decode-bounds.md`다.
- 보드 `README.md` 작업 표에는 이 후속 항목 행이 없다. 후속 항목의 근거는 `v2-p0-5/review.md:110`이다.
- 아래 줄 번호는 rebase 뒤 `pkg/storage/encoder.go` 기준이다. "main"을 붙인 줄 번호는 `main:pkg/storage/encoder.go` 기준이다.

## 2. 판정 요약

판정은 **머지 가능**이다. 수정 필요 항목은 없다. 머지를 막지 않는 사소 권고가 3건이고, 범위 밖 관찰이 3건이다.

| 항목 | 판정 |
| --- | --- |
| 길이·개수 읽기의 오버플로, 음수, 덧셈 넘침, 할당 증폭 | OK |
| 정상 입력의 인코딩과 수용 범위 보존 | OK |
| 호출자의 오류 처리 | OK |
| 다른 디코더가 안전하다는 주장(2곳 표본) | OK, 32-bit 단서 1건 |
| RED 진위 | OK |
| 시험이 덧셈 넘침 경로를 고정하지 않음 | 사소 권고 |
| genesis 경로에서 오류를 Debug로 삼킴 | 범위 밖 |

## 3. 길이·개수 읽기 점검

디코더가 입력에서 읽는 값은 여섯 가지다. 모두 남은 길이와 먼저 비교한 뒤에 자른다.

| 읽기 | 위치 | 검사 | 판정 |
| --- | --- | --- | --- |
| 최소 길이 57바이트 | `encoder.go:205` | `len(data) < 8+8+1+8+32` | OK |
| 블록 번호 | `encoder.go:209` | 최소 길이 안의 고정 위치 | OK |
| 잔액 길이와 본문 | `encoder.go:212`, `:189-198` | `uint64` 비교 뒤 `int` 변환 | OK |
| 변화량 부호 | `encoder.go:218` | `offset >= len(data)` | OK |
| 변화량 길이와 본문 | `encoder.go:224`, `:189-198` | `uint64` 비교 뒤 `int` 변환 | OK |
| 트랜잭션 해시 | `encoder.go:233` | `len(data)-offset < 32` | OK |

### 64-bit 음수 변환

`takeLenPrefixed`는 길이 `n`을 `uint64`로 남은 바이트와 비교한다(`:194`). `int` 변환은 그 뒤에 한다(`:197`). 이때 `n`은 `len(data)-offset` 이하라서 음수가 될 수 없다.

예전 코드는 `int(balanceLen)`을 먼저 했다(main `:198`, `:224`). `1<<63` 이상이면 음수가 되어 검사를 통과하고 슬라이스에서 패닉했다.

### 32-bit 변환

같은 이유로 32-bit에서도 `int(n)`은 `len(data)`를 넘지 않는다. 예전 코드는 32-bit에서 `int(1<<32)`가 `0`으로 잘린다. 그래서 길이 필드를 `0`으로 읽고 다음 필드를 잘못 해석했을 것이다(main `:198-202`). 새 코드는 이 입력을 거부한다. 32-bit 빌드는 실행하지 않았고 코드 읽기로만 판단했다.

### 덧셈 넘침

`end := offset + int(n)`(`:197`)은 `len(data)` 이하다. 넘칠 수 없다.

예전 코드는 길이가 양수 `int`여도 `offset`을 더하면 넘쳤다. 예를 들어 잔액 길이 `math.MaxInt64-15`는 `16+길이`가 음수가 된다. 임시 시험(커밋하지 않음)으로 확인했다.

- 예전 디코더: 4개 입력 모두 패닉했다. 메시지는 `slice bounds out of range [:-9223372036854775808]` 등이다.
- 새 디코더: 4개 입력 모두 패닉 없이 오류를 돌려줬다.
- 입력은 잔액 길이 `MaxInt64-15`, `MaxInt64`와 변화량 길이 `MaxInt64-24`, `MaxInt64`다.

### offset 범위

잔액을 읽을 때 `offset`은 `8`이고 `len(data)`는 57 이상이다(`:205`, `:210`). 변화량을 읽을 때는 `:218`이 `offset < len(data)`를 보장하고 `:222`에서 1을 더한다. 그래서 `len(data)-offset`은 음수가 되지 않는다. 음수라 해도 `:189`의 `< 8` 검사가 막는다.

### 할당 증폭

디코더에 `make`가 없다. `big.Int.SetBytes`(`:216`, `:228`)는 이미 입력에 있는 바이트만큼만 할당한다. 공격자가 정한 개수로 먼저 할당하는 경로가 없다.

## 4. 정상 입력 동작 보존

정상 입력에서 결과는 바뀌지 않는다. 판정은 OK다.

- **인코더 무변경**: diff에 `EncodeBalanceSnapshot`(`:121-178`) 변경이 없다. 저장 바이트는 같다.
- **수용 조건 동일**: 예전 코드가 패닉하지 않던 입력에서 수용과 거부 조건이 같다. 잔액 길이(main `:198` ↔ `:194`), 변화량 길이 필드(main `:215` ↔ `:189`), 변화량 본문(main `:224` ↔ `:194`), 해시(main `:237` ↔ `:233`)가 각각 같은 부등식이다.
- **길이 0**: 예전 코드는 `big.NewInt(0)`(main `:204`, `:233`)을 썼다. 새 코드는 빈 바이트의 `SetBytes`로 0을 만든다. 값이 같다.
- **음수 부호와 길이 0**: 예전 코드는 0을 돌려줬다. 새 코드는 `Neg(0)`이고 결과는 0이다(`:229-231`).
- **부호 바이트 0, 1 외의 값**: 둘 다 양수로 읽는다.
- **뒤에 남는 바이트**: 둘 다 해시 뒤 바이트를 보지 않는다. 수용 범위가 그대로다.
- **오류 문구**: 모든 오류에 `malformed balance snapshot: ` 접두가 붙는다. 문구를 비교하는 코드는 저장소에 없다(`grep`으로 확인).

왕복 시험과 Golden keyspace 결과는 `validation-decode-bounds.md`에 있다.

## 5. 호출자와 오류 처리

호출자는 모두 오류를 감싸 반환한다. 예전에 패닉으로 끝나던 입력이 이제 같은 오류 경로로 간다. 판정은 OK다.

### 직접 호출

- `pkg/storage/pebble_historical.go:197`: 블록을 지정한 잔액 조회(`getAddressBalance`). `%w`로 감싸 반환한다.
- `pkg/storage/pebble_historical.go:231`: `GetBalanceHistory`. `%w`로 감싸 반환한다.
- PostgreSQL 드라이버는 이 인코딩을 쓰지 않는다. `pkg/storage/postgres/historical.go`에 이 디코더 호출이 없다.

### 상위 경로

- **API**: GraphQL `resolvers_historical.go:210`, `:257`, JSON-RPC `methods_historical.go:266`, `:353`이 위 함수를 부른다. 예전 패닉은 `internal/api/middleware/recovery.go:16`이 500 응답으로 바꿨다. 이제 일반 오류로 응답한다. GraphQL 라이브러리 안에서도 recover하는지는 확인 안 됨.
- **writer**: `internal/features/balance/execution.go:44`, `balance.go:274`가 부른다. 예전 패닉은 `pkg/fetch/writer.go:78-84`의 recover가 `writer command ... panicked` 오류로 바꿨다. 이제 같은 자리에 일반 오류가 온다. 블록 처리가 실패한다는 결과는 같다. 스택 로그만 남지 않는다.
- **genesis 지연 조회**: `pkg/storage/genesis_balance.go:58-61`은 `GetBalanceHistory` 오류를 Debug 로그로 남기고 저장된 잔액을 돌려준다. 큰 길이 값은 예전에 이 경로에서 패닉으로 올라갔다. 이제는 다른 디코딩 오류처럼 삼켜진다. 오류를 삼키는 설계는 이 변경 전부터 있었다. 9절에 범위 밖으로 둔다.

### 데이터 출처

값을 쓰는 곳은 `pkg/storage/pebble_historical.go:390`의 `EncodeBalanceSnapshot` 하나다. 외부 입력이 아니라 자기 DB 값이다. 결함은 DB가 손상되거나 누가 직접 고친 경우에만 드러난다. 위협 수준은 로컬 DoS다.

## 6. 다른 디코더 주장 점검

구현 보고(`progress-decode-bounds.md` 2절)의 안전 주장 중 두 곳을 표본으로 확인했다.

### `pebble_setcode.go`

`decodeSetCodeIndexValue`(`pkg/storage/pebble_setcode.go:616-626`)는 자기 안에서 길이를 검사하지 않고 `value[:32]`를 자른다(`:617`). 호출하는 세 곳이 모두 먼저 `len(value) >= 32`를 확인한다(`:105`, `:147`, `:372`). 그래서 패닉하지 않는다.

`int(binary.BigEndian.Uint32(...))`(`:620`)는 64-bit에서 음수가 되지 않는다. 32-bit에서는 `2^31` 이상이 음수가 된다. 이 값은 키를 만들 때만 쓰고(`:30`) 슬라이스에 쓰지 않는다. 구현 보고의 "음수가 되지 않는다"는 64-bit에서만 맞다. 안전하다는 결론은 맞다.

### `era/file.go`

`internal/source/era/file.go:92`가 블록 수를 `size/8` 이하로 먼저 제한한다. 그 뒤에 곱셈(`:95`), 항목 길이 대조(`:103`), 할당(`:106`, `:110`)을 한다. `index[8+i*8:]`(`:112`)는 `16+count*8` 길이 안에 있다. 할당은 파일 크기에 묶인다. 주장이 맞다.

### 보지 않은 것

`DecodeLog`(`encoder.go:65`)와 `DecodeTxLocation`(`encoder.go:106`)은 `rlp.DecodeBytes`에 맡긴다. go-ethereum 소스는 이번에 읽지 않았다. 확인 안 됨.

## 7. RED 진위

수정을 되돌리면 새 시험이 실제로 실패했다. 판정은 OK다. 로그는 `$TMPDIR/decode-bounds-review-red.log`다.

| 실행 | 디코더 | 시험 | 결과 |
| --- | --- | --- | --- |
| A | main | RED 커밋 `ac4782f`의 시험 | 9건 중 4건 실패, 모두 패닉 |
| B | main | 최종 시험과 임시 sentinel | 9건 중 9건 실패(패닉 4건, sentinel 아님 5건) |
| GREEN | 이 브랜치 | 최종 시험 | 9건 중 9건 통과 |

A의 실패 4건은 잔액 길이 `1<<63`과 `^uint64(0)`, 변화량 길이 `1<<63`과 `^uint64(0)`다. 메시지는 `slice bounds out of range [:-9223372036854775792]`, `[16:15]`, `[:-9223372036854775783]`, `[25:24]`다. 구현 보고 3절과 일치한다.

B는 sentinel 단언이 제 역할을 하는지 보려고 돌렸다. 최종 시험은 main에 없는 `ErrMalformedBalanceSnapshot`을 참조하므로 임시 시험 파일에 같은 이름의 변수를 두었다.

`TestDecodeBalanceSnapshotEveryPrefixIsSafe`는 고치기 전에도 통과했다. 이 시험은 회귀 보호용이고 RED가 아니다. 구현 보고 3절은 두 시험을 함께 RED로 적었지만 실패는 모두 첫 시험에서 나왔다.

임시 파일을 지우고 원래 파일로 되돌린 뒤 `git diff`는 0줄이었다.

## 8. 사소 권고

머지를 막지 않는다.

1. **덧셈 넘침 시험 없음**: `pkg/storage/encoder_bounds_test.go:38-48`의 표는 음수 변환 경로만 고정한다. 잔액 길이 `math.MaxInt64-15`, 변화량 길이 `math.MaxInt64-24`를 넣으면 덧셈 넘침 경로도 고정된다. 나중에 비교를 `int`로 되돌리면 이 케이스가 잡는다. 3절의 임시 시험이 이 입력으로 예전 코드 패닉을 재현했다.
2. **진행 문서의 커밋 해시**: `progress-decode-bounds.md`의 `279b3f3`, `67313f7`은 rebase 전 해시다. rebase 뒤에는 `ac4782f`, `6017299`다.
3. **보드 표에 행 없음**: 보드 `README.md` 작업 표에 이 후속 항목이 없다. 보드는 오케스트레이터가 고친다.

## 9. 범위 밖

- **genesis 경로의 오류 삼킴**: `pkg/storage/genesis_balance.go:58-61`은 손상된 스냅샷 오류를 Debug로만 남기고 0 잔액을 돌려줄 수 있다. 이 변경 전부터 있던 동작이다.
- **32-bit `decodeSetCodeIndexValue`**: `pkg/storage/pebble_setcode.go:620`의 음수 변환은 패닉이 아니라 없는 키 조회로 끝난다.
- **`pkg/window`, `internal/source/nodefeed`**: 구현자도 점검하지 않았다고 밝혔다. 이 검토에서도 읽지 않았다.

## 10. 판정

**머지 가능**. 수정은 계획한 결함을 고쳤고 정상 입력의 동작을 바꾸지 않는다. 검증 결과는 `validation-decode-bounds.md`에 있다.
