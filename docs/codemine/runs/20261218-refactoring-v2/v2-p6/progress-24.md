# V2-P6 작업 24: 불변 변수 값을 기록하고 보여 준다

## 설계

- 검증에 성공하면 `internal/verifier/immutables.go`가 배포 코드에서 불변 변수 값을 읽는다.
- 항목은 solc의 id, 값(`0x` hex), 위치(`start`, `length`)다. 첫 위치 순서이고, 같으면 id 순서다.
- `port.ContractVerification.Immutables`에 담아 저장한다. 두 드라이버 모두 구조체 전체를 JSON으로 저장하므로 마이그레이션과 어댑터 변경이 없다.
- JSON 태그는 `omitzero`다. `nil`은 필드를 쓰지 않고 빈 목록은 `[]`로 남는다. 그래서 둘이 구분되고, 값이 없는 기존 기록의 바이트와 keyspace golden이 그대로다.
- 이전 빌드는 모르는 JSON 필드를 무시하므로 새 기록을 읽는다. 이전 빌드가 그 기록을 다시 쓰면 값은 사라진다.
- GraphQL은 `ContractVerification.immutables: [ImmutableValue!]` 하나를 더했다. 새 타입은 `ImmutableValue`, `ImmutablePosition`이다.
- `verifyContract`와 `verifysourcecode`는 같은 `verification.Service`를 거치므로 둘 다 기록한다.

## 정한 것

- 컴파일러 출력에 `immutableReferences`가 없으면 `null`이다. `{}`만 `[]`다. JSON 해석에서 앞은 `nil` map, 뒤는 빈 map으로 남는다.
- solc 0.6.5 미만은 불변 변수 자체가 없지만 `null`로 둔다. 요청이 준 버전 문자열에 기대지 않고 "출력에 없으면 모른다"는 규칙 하나로 정한다. `null`은 거짓을 말하지 않는다.
- 상한은 변수 256개, 위치 합계 1024개, 값 32바이트, id 64자다. 제출한 소스가 항목 수를 정하기 때문에 둔다.
- 상한을 넘거나 위치가 코드 밖이거나 값이 서로 다르면 값을 아예 기록하지 않는다(`null`). 잘라서 남기면 전부인 것처럼 읽힌다. 검증 결과는 바뀌지 않는다.
- IR 코드 생성의 라이브러리 자기 주소는 solc가 `library_deploy_address`라는 id로 보고한다. 그대로 담는다.

## 계획과 다른 것

- 변수 이름과 타입은 넣지 않았다. 지금 요청하는 출력은 `abi`, `metadata`, `evm.deployedBytecode`다. 이름을 얻으려면 AST를 더 요청해야 해서 출력이 커진다.
- `addressOverview.verificationInfo.immutables`는 항상 `null`이다. 이 맵을 만드는 `resolvers_address.go`는 다른 작업이 고치는 파일이라 건드리지 않았다.

## RED

구현 전 결과다. 모두 컴파일 실패였다.

- `internal/verifier`: `undefined: port.ImmutableValue`, `result.Immutables undefined`, `undefined: maxImmutablePositions`.
- `pkg/api/graphql`: `unknown field Immutables in struct literal of type port.ContractVerification`.
- `internal/api/etherscan`: `record.Immutables undefined`.
- `pkg/core/port/porttest`: `want.Immutables undefined`.

구현 중에 잡은 것이다. graphql-go는 `nil` 슬라이스를 `[]`로 답했다(`record without values` 실패). 필드에 해석기를 두어 `null`로 답한다.

## 검토 반영 (review-24)

- 참조가 없는 출력을 `[]`로 답하던 것을 `null`로 고쳤다. RED: `TestVerifyWithoutReferencesRecordsNothing`이 `Expected nil, but got: []port.ImmutableValue{}`로 실패했다.
- 실제 solc 0.5.17, 0.6.12, 0.7.5, 0.8.0, 0.8.30의 출력을 확인했다. 0.5.17은 키가 없다. 0.6.12와 0.7.5는 `object`만 골라도 키를 낸다. 0.8.0과 0.8.30은 요청하지 않으면 키가 없다. Yul은 0.6.12~0.8.0에서 키가 없고 0.8.30에서 `{}`를 낸다.
- 살아남은 변이를 잡는 테스트를 더했다. 값 없는 기록의 바이트, 값 순서(변수 40개), id 동률, id 길이 경계, 음수 위치, 서로 다른 값이다.
- 문서와 필드 설명을 고쳤다. 스키마 스냅샷은 설명을 담지 않아 바뀌지 않았다.

## 검사

- `gofmt -l internal pkg`, `go build ./...`, `go vet ./...`: 통과.
- `go test -race -count=1`: `internal/verifier`, `internal/verification`, `pkg/api/graphql`, `internal/api/etherscan`, `pkg/core/port/...`, `pkg/storage` 통과.
- `go test ./pkg/app -run 'Golden|TestSchemaSnapshot|TestMethodsStayServed|TestFrontendDocuments|Verif'`: 통과.
- 스키마 스냅샷 두 개를 `-update`로 갱신했다. diff는 필드 하나와 타입 두 개의 추가뿐이다.
- `GOTOOLCHAIN=go1.26.8 make lint`: 0 issues. `make check-ast`: 새 위반 0.
- `python3 -B scripts/check_docs.py`, `git diff --check`: 통과.
- `./scripts/test-postgres.sh -run TestPortContracts/ContractVerification ./pkg/storage/postgres/`: 통과(`Immutables` 포함). 패키지 전체 실행은 20분 timeout에 걸려 끝나지 않았다.
- 시험 입력과 출력은 solc 0.8.30의 실제 출력이다(`internal/verifier/testdata`).

## 확인하지 않은 것

- 전체 테스트와 `pkg/app`의 PostgreSQL 실행은 하지 않았다.
- 실제 solc를 거치는 `verifyContract` 전 구간은 실행하지 않았다.
- 새 동시성 코드가 없어 count=200 반복은 하지 않았다.
