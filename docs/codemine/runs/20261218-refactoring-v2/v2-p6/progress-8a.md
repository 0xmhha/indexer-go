# P6-8a 진행: GraphQL 타입 파일 분해

`pkg/api/graphql/types.go`(1,704줄)를 도메인별 파일로 나눴다. 순수 이동이다. `TypeRegistry` 전환(계획 6.5의 나머지)은 하지 않았다.

## 파일

| 파일 | 줄 수 | 내용 |
|---|---:|---|
| `types.go` | 58 | 공용 스칼라, `init()`, `initTypes()` |
| `types_core.go` | 353 | `initCoreTypes` |
| `types_connection.go` | 132 | `initConnectionTypes` |
| `types_history.go` | 50 | `initHistoricalDataTypes` |
| `types_input.go` | 168 | `initInputTypes` |
| `types_stats.go` | 278 | `initStatsTypes` |
| `types_address.go` | 174 | `initAddressIndexingTypes` |
| `types_transfer.go` | 180 | `initTokenTypes`와 주소 색인 목록의 connection 변수 |
| `types_verification.go` | 54 | `initMiscTypes` |
| `types_setcode.go` | 184 | `initSetCodeTypes` |
| `types_module.go` | 154 | `initModuleTypes` |

- 변수는 그 변수를 채우는 `init*Types` 함수 옆에 둔다. `contractCreationConnectionType`, `internalTransactionConnectionType`은 `initTokenTypes`가 채우므로 `types_transfer.go`에 있다.
- `initMiscTypes`는 통째로 `types_verification.go`에 있다. 이 함수에 필드(`matchGrade`)를 더하는 다른 변경은 이 파일에 옮겨 적어야 한다.
- 대상 없이 남아 있던 `// System contract types` 주석은 `types_address.go`의 var 블록에 그대로 두었다.
- 새 파일의 var 블록마다 설명 주석 한 줄을 더했다.

## 순수 이동의 증명

커밋하지 않는 `go/ast` 스크립트로 기준(HEAD)과 새 패키지의 비테스트 파일 전체를 다중집합으로 비교했다.

| 비교 대상 | 기준 개수 | 차이 |
|---|---:|---|
| 함수 선언 원문(doc 주석 포함) | 370 | 0 |
| var, const, type spec (공백 정규화) | 163 | 0 |
| var, const, type spec (원문) | 163 | 3건. gofmt가 `types_address.go`의 세 변수 정렬 폭을 줄였다 |
| 초기값 있는 var, const와 소속 파일 | 65 | 0 |
| 주석 | 869 | 새 파일 설명 주석 10건만 추가, 빠진 것 없음 |
| `init()`과 소속 파일 | 1 | 0 |

패키지 초기화 순서는 파일 배치에 새로 의존하지 않는다.

- 옮긴 변수는 모두 초기값이 없다. 초기값 있는 선언은 하나도 파일을 옮기지 않았다.
- 비테스트 파일의 `init()`은 `types.go`의 하나뿐이고 그대로다. `initTypes()`의 호출 순서도 원문 그대로다.

## 검사 결과

| 검사 | 결과 |
|---|---|
| `gofmt -l pkg/api/graphql` | 출력 없음 |
| `go vet ./...`, `go build ./...` | 통과 |
| `go test -race -count=1 ./pkg/api/graphql/...` | 통과 |
| `go test ./pkg/app -run 'TestSchemaSnapshot\|TestFrontendDocuments\|TestGolden'` | 통과, golden 변경 없음 |
| `GOTOOLCHAIN=go1.26.8 make lint` | 0 issues |
| `make check-ast` | 새 위반 0, 사라진 baseline 0 |
| `python3 -B scripts/check_docs.py` | 오류 0 |

## 참조 확인

- 테스트와 스크립트에는 `types.go`의 줄 번호나 파일 목록에 의존하는 곳을 찾지 못했다.
- `docs/analysis/refactoring-v2-design.md`는 분해 전 상태의 `types.go`(줄 수, `types.go:330-332`)를 적고 있다. `docs/analysis/graph/analysis.txt`는 생성 시점의 그래프 출력이다. 둘 다 고치지 않았다.

## 확인하지 않은 것

- `./pkg/app` 전체 테스트, 저장소 전체 테스트, PostgreSQL 테스트는 실행하지 않았다.
- `matchGrade`를 더하는 브랜치와의 rebase는 하지 않았다.
