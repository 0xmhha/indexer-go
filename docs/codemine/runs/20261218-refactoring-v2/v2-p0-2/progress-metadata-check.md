# 메타데이터와 불변 변수 위치 검사 진행 기록

계획은 [plan-metadata-check](plan-metadata-check.md)다. 기준 커밋은 `ec471e48`, 브랜치는 `fix/verifier-metadata-check`다.

## 파일별 변경

| 파일 | 변경 |
|---|---|
| `internal/verifier/verifier.go` | 키별 값 규칙 표 `metadataRules`를 두고 `validSolcMetadata`가 이 표를 따른다. 값 읽기는 `cborReadValue`로 나눴다. `cborMapMaxEntries`를 3으로 바꿨다. 오류 `ErrInvalidImmutableReference`를 추가했다. `maskImmutablePositions`는 모든 위치를 검사한 뒤 가리고 `(string, error)`를 돌려준다. `CompareBytecodeWithImmutables`는 홀수 길이와 길이 차이를 먼저 불일치로 처리한다. `AllowMetadataVariance` 주석을 고쳤다 |
| `internal/verifier/metadata_test.go` | 새 파일. 값 규칙 표 시험, 실제 solc 메타데이터 꼬리, CBOR 없는 코드 |
| `internal/verifier/immutable_test.go` | 새 파일. 잘못된 위치, 경계와 길이, `Verify`에서 `allow_metadata_variance` 값에 따른 결과 |
| `internal/verifier/fuzz_test.go` | 새 파일. fuzz 시험 세 개 |
| `internal/verifier/verifier_test.go` | 아래 "바뀐 단언" |

## RED

오류 변수 `ErrInvalidImmutableReference` 선언만 넣고 새 시험을 먼저 실행했다. 아래는 출력을 줄이고 원인을 덧붙인 것이다.

```
--- FAIL: TestCompareBytecodeWithImmutablesRejectsBadPositions
    --- FAIL: .../negative_start          panic
    --- FAIL: .../hex_offset_overflows    panic
    --- FAIL: .../start_past_the_code     (오류 없이 불일치)
--- FAIL: TestCompareBytecodeWithImmutablesPositionLimits
    --- FAIL: .../inside_the_metadata
    --- FAIL: .../different_length_and_bad_position   panic
    --- FAIL: .../both_odd
--- FAIL: TestVerifyIgnoresMetadataVarianceSetting
--- FAIL: TestValidSolcMetadataValueRules
    --- FAIL: .../ipfs_one_short
    --- FAIL: .../duplicate_hash_key
    --- FAIL: .../four_entries
FAIL
```

실제 solc 꼬리 시험은 RED에서도 통과했다. 정상 출력의 결과는 바뀌지 않아야 하므로 예상한 결과다.

## GREEN

```
ok  github.com/0xmhha/indexer-go/internal/verifier
```

## 바뀐 단언

`verifier_test.go`에서만 바꿨다. 지운 시험은 없다. `verifier_exact_test.go`는 그대로다.

| 시험 | 이전 | 이후 |
|---|---|---|
| `TestMaskImmutablePositions_OutOfBounds` | 결과가 `608060` 그대로 | `ErrInvalidImmutableReference` |
| `TestMaskImmutablePositions_PartialOutOfBounds` | 결과가 `608060XXXX` | `ErrInvalidImmutableReference` |
| `TestMaskImmutablePositions_NoRefs`, `_WithRefs`, `_MultipleRefs` | 결과 비교 | 기대값은 같다. 반환값이 늘어 `require.NoError`를 더했다 |

## 실행한 검사

| 검사 | 결과 |
|---|---|
| `gofmt -l .` | 출력 없음 |
| `go vet ./internal/...` | 통과 |
| `go build ./...` | 통과 |
| `go test -race -count=1` (`internal/verifier`, `internal/api/etherscan`, `pkg/api/graphql`) | 세 패키지 통과 |
| `GOTOOLCHAIN=go1.26.8 make lint` | 0 issues |
| `make check-ast` | 새 위반 0건 |
| `python3 -B scripts/check_docs.py` | 4개 파일, 링크 126개, 오류 0건 |
| `FuzzValidSolcMetadata` 30초 | 약 300만 회, 실패 없음 |
| `FuzzStripMetadata` 30초 | 약 283만 회, 실패 없음 |
| `FuzzImmutableReferences` 30초 | 약 278만 회, 실패 없음 |

fuzz가 `testdata/fuzz`에 남긴 파일은 없다.

## 계획과 다른 점

계획과 어긋난 구현은 없다. 계획에 적히지 않아 정한 것은 다음과 같다.

- 두 코드가 완전히 같으면 위치를 검사하지 않고 일치로 본다. 기존 동작이며, 위치 검사는 "가리기 전"에만 한다.
- 불변 변수 위치가 없을 때의 경로는 바꾸지 않았다.
- 오류에 담는 위치가 실행마다 달라지지 않도록 AST ID를 정렬해 검사한다.

## 확인하지 않은 것

- 실제 solc로 컴파일해 배포한 컨트랙트를 `Verify`로 검증하는 시험은 하지 않았다. 고정한 꼬리와 모의 컴파일러를 썼다.
- `immutableReferences`를 내는 실제 solc 출력으로는 확인하지 않았다.
- 위치가 서로 겹치는지는 검사하지 않는다. 계획에 없는 조건이다.
- `make test-ci-short`와 `make test-postgres`는 지시에 따라 실행하지 않았다.

## 리뷰 뒤 고친 것

[review-metadata-check](review-metadata-check.md)의 지적을 다음과 같이 처리했다.

- R1: 해시 길이와 같은 34자, 32자 텍스트를 거절하는 사례를 더했다. 형식 검사만 지운 변이는 여전히 살아남는다. 파서가 읽는 텍스트는 23자까지라 34바이트나 32바이트 값은 바이트 문자열뿐이다. 동작이 같은 변이이며, 표의 뜻을 드러내려고 검사는 둔다.
- R2: 24자 텍스트와, 길이 바이트를 따로 둔 23자 텍스트를 거절하는 사례를 더했다. 상한을 31로 바꾼 변이가 잡힌다.
- R3: fuzz가 떼어 낸 부분이 메타데이터 하나와 길이 필드인지, 가린 결과가 지정한 범위만 바뀌었는지 확인한다. 세 개를 25초씩 돌려 실패가 없었다.
- R4: 오류 조건과 위치를 검사하지 않는 경우를 주석에 바로 적었다.
- AST ID 정렬: 같은 입력이 늘 같은 위치를 보고하는지 보는 시험을 더했다. 정렬을 뺀 변이가 잡힌다.
