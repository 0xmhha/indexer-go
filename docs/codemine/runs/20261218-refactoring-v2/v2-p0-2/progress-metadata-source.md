# 메타데이터가 붙은 코드에서만 메타데이터를 떼기: 진행 기록

계획은 [plan-metadata-source](plan-metadata-source.md)다. 기준 커밋은 `511dee2f`다.

## 파일별 변경

| 파일 | 내용 |
|---|---|
| `internal/compiler/metadata.go` (새 파일) | `metadataAppended`: 붙였는지를 정하는 한 곳. `withMetadataSelected`: `outputSelection`에 `metadata`를 더한다 |
| `internal/compiler/compiler.go` | `CompilationResult.MetadataAppended` |
| `internal/compiler/solc.go` | Standard JSON 입력에 `withMetadataSelected`를 적용하고 결과에 `MetadataAppended`를 채운다 |
| `internal/verifier/verifier.go` | `CompareBytecodeWithImmutables(deployed, *compiler.CompilationResult)`. 붙인 코드만 메타데이터를 뗀다. `CompareBytecode`는 동작은 두고 주석만 고친다 |
| `internal/compiler/solc_metadata_test.go`, `solc_output_selection_test.go`, `testdata/metadata-*.json` (새 파일) | 판정 표와 출력 선택 시험. JSON 5개는 `contract A {}`를 실제 solc로 컴파일해 얻은 `metadata`다 |
| `internal/verifier/metadata_source_test.go` (새 파일) | 비교 시험과 `Compile`부터 `Verify`까지의 시험(셸 스크립트 대역) |
| 기존 verifier 시험 4개 | 새 서명에 맞춘다 |
| `docs/CONFIG.md` | 바이트코드 비교 설명 |

`internal/api/etherscan`과 `pkg/api/graphql`은 고칠 것이 없었다.

## RED

동작으로 실패한 것(새 필드를 쓰지 않아 옛 코드에서 컴파일된다).

```
--- FAIL: TestVerifyFollowsCompilerMetadata
    --- FAIL: .../turned_off,_other_ending
    --- FAIL: .../no_metadata,_other_ending
        Expected error with "bytecode mismatch" in chain but got nil.
--- FAIL: TestCompileSelectsMetadataOfStandardJson
    --- FAIL: .../absent_from_the_list, several_files_and_contracts, file_level_list, empty_list
--- FAIL: TestCompileSelectingMetadataKeepsOtherValues
```

새 필드와 서명이 필요한 시험은 컴파일 오류로 실패했다.

```
solc_metadata_test.go:51: result.MetadataAppended undefined
metadata_source_test.go:81: unknown field MetadataAppended
fuzz_test.go:71: not enough arguments in call to v.CompareBytecodeWithImmutables
```

`TestCompileKeepsStandardJsonInput`은 옛 코드에서도 통과한다. 바꾸지 않아야 하는 경우라 예상한 결과다.

## GREEN

```
ok  github.com/0xmhha/indexer-go/internal/compiler
ok  github.com/0xmhha/indexer-go/internal/verifier
ok  github.com/0xmhha/indexer-go/internal/api/etherscan
ok  github.com/0xmhha/indexer-go/pkg/api/graphql
```

## 바뀐 단언

기대값이 바뀌거나 지운 단언은 없다. 바뀐 것은 다음뿐이다.

- `CompareBytecodeWithImmutables` 호출 18곳을 `appended(code, refs)`로 감쌌다. 메타데이터를 붙인 컴파일을 뜻한다.
- `TestVerifyIgnoresMetadataVarianceSetting`의 컴파일러 대역 결과에 `MetadataAppended: true`를 더했다. 주석의 "the metadata"는 "appended metadata"로 고쳤다.
- `FuzzImmutableReferences`는 붙인 경우와 안 붙인 경우를 모두 돌린다.

## 수정 전후 비교

`git archive`로 만든 기준 트리와 작업 트리에서 같은 임시 시험을 `go test -overlay`로 돌렸다. 저장소에는 남기지 않았다. 컴파일러는 solc 0.4.26, 0.5.17, 0.6.12, 0.8.20, 0.8.30이다. 배포 코드는 solc를 직접 실행해 만들고 불변 변수 자리는 `0x42`로 채웠다.

- 소스: 일반, 불변 변수, 끝에 메타데이터 모양 데이터가 있는 Solidity와 Yul, 일반 Yul
- 설정: 최적화 끔/켬(runs 1, 200), viaIR, `bytecodeHash` ipfs/none/bzzr1, `appendCBOR: false`
- 요청: 같음, 다른 경로, 다른 주석, 다른 코드, 다른 데이터 값, `metadata`를 고른 것과 안 고른 것, 단일 소스, JSON 안에 주석이 있는 입력, 고르지 않은 컨트랙트가 있는 입력

`appendCBOR: false`와 최적화를 함께 쓴 Solidity(0.8.20, 0.8.30의 `nocbor-opt`, `nocbor-viair`)와 Yul `data`는 배포 코드가 실제로 메타데이터 모양 값으로 끝났다.

| | 통과 | 불일치 | 컴파일 오류 | 합계 |
|---|---|---|---|---|
| 기준 | 1416 | 492 | 2 | 1910 |
| 새 코드 | 1233 | 675 | 2 | 1910 |

결과가 바뀐 것은 183건이고 모두 통과에서 불일치로 바뀌었다.

| 구분 | 건수 | 판단 |
|---|---|---|
| 데이터 값이 다른 소스(붙이지 않은 컴파일) | 120 | 의도한 변화다. 값이 같은 요청은 통과한다 |
| JSON 안에 주석이 있고 `metadata`를 고르지 않았고 경로가 다른 올바른 요청 | 63 | 계획에 없는 변화다. 아래 "계획과 어긋나는 점" 1번 |

- 코드가 같은 요청은 1295건 중 1232건이 전후 모두 통과하고 63건이 위 2행이다.
- 소스가 다른 요청 570건은 새 코드에서 모두 거절된다.
- 배포 때와 다른 `bytecodeHash` 81건은 전후 모두 통과한다.
- 고르지 않은 컨트랙트(빈 목록)의 결과는 전후가 같다. 0.8.30은 통과, 0.6.12와 0.8.20은 컴파일 오류다.
- 0.5.17의 Yul은 `deployedBytecode`를 내지 않아 6개 조합을 건너뛰었다.

## 계획과 어긋나는 점

두 가지 모두 코드를 계획대로 두고 여기에 적는다.

1. **solc는 주석이 있는 Standard JSON을 받는다.** 2.3은 읽지 못한 입력의 오류를 solc가 낸다고 본다. 다섯 버전 모두 `/* */` 주석을 받고 컴파일한다. Go는 읽지 못해 입력을 그대로 넘기므로, `metadata`를 고르지 않은 요청은 `MetadataAppended`가 거짓이 된다. 소스 경로나 주석이 배포 때와 다르면 전에는 통과했고 이제는 불일치다. 3절이 허용한 경우가 아니다.
2. **3절의 "`appendCBOR: false`로 검증하면 전에는 통과했다"는 실제와 다르다.** 0.8.20과 0.8.30은 메타데이터를 끄면 그 앞의 `0xfe`도 함께 뺀다. 기준 코드에서도 42건 모두 불일치였고 새 코드도 같다. `docs/CONFIG.md`에는 "통과하지 않는다"와 "같은 설정을 써야 한다"만 적었다.

## 계획에 없어 정한 것

- 빈 목록(`[]`)과 `null`에는 `metadata`를 더하지 않는다. 0.8.30은 빈 목록의 컨트랙트를 컴파일하지 않으며, 더하면 `Stack too deep` 같은 새 오류가 난다. "고르지 않은 컨트랙트를 더하지 않는다"를 따른 것이다.
- 다시 쓸 때 HTML 이스케이프를 끈다. 소스 문자열의 바이트가 바뀌지 않는다.
- 다시 쓰면 키 순서가 정렬되고, `settings` 안쪽 세 단계에서 겹친 키는 마지막 값만 남는다. 0.8.30은 원래 마지막 값을 쓴다. 0.4.26부터 0.8.20까지는 겹친 키를 거절하므로, `metadata`를 더하는 입력에서는 전에 오류였던 것이 컴파일될 수 있다.

## 실행한 검사

| 검사 | 결과 |
|---|---|
| `gofmt -l .` | 출력 없음 |
| `go vet ./...` | 통과 |
| `go build ./...` | 통과 |
| `go test -race -count=1` (`internal/compiler`, `internal/verifier`, `internal/api/etherscan`, `pkg/api/graphql`) | 네 패키지 통과 |
| `GOTOOLCHAIN=go1.26.8 make lint` | 0 issues |
| `make check-ast` | 새 위반 0건 |
| `python3 -B scripts/check_docs.py` | 4개 파일, 링크 126개, 오류 0건 |
| `FuzzImmutableReferences` 20초 | 약 186만 회, 실패 없음 |

## 확인하지 않은 것

- 실제 체인에 배포한 컨트랙트로는 확인하지 않았다. 배포 코드는 solc 출력으로 만들었다.
- 라이브러리 링크가 있는 코드는 비교하지 않았다.
- `make test-ci-short`와 `make test-postgres`는 지시에 따라 실행하지 않았다.

## 구현 뒤 정한 것

- solc 0.8.18과 0.8.19도 `appendCBOR: false`를 `metadata`에 남긴다. `viaIR`와 `bytecodeHash: none`을 함께 쓴 경우도 확인했다.
- 벗어난 점 1(JSON 주석)은 처리하지 않고 계획과 `docs/CONFIG.md`에 적었다.
- 벗어난 점 2(`appendCBOR: false`)는 계획 3절의 문장을 고쳤다.

## 리뷰 뒤 고친 것

[review-metadata-source](review-metadata-source.md)의 지적을 처리했다.

- 새로 거절되는 입력을 "주석"에서 "표준이 아닌 JSON"으로 넓혀 적었다.
- `settings`가 없는 `metadata`는 `MetadataAppended`를 거짓으로 둔다. solc는 이런 값을 내지 않는다.
- 다시 쓴 입력에서는 출력 목록 안의 `null`이 빈 문자열이 된다. 겹친 키처럼 solc가 거절하던 입력이 컴파일될 수 있다. 결과의 비교는 달라지지 않아 그대로 둔다.
- UTF-8이 아닌 파일 이름을 직접 고르고 `metadata`를 뺀 요청은 0.8.20까지 컴파일 결과가 없다. 실제로 쓰지 않는 형태라 그대로 둔다.
