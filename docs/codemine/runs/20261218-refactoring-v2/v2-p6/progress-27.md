# 진행 기록: 오류 위치 계산

- 대상: `pkg/api/graphql/document.go`(신규), `request.go`, `handler.go`

## 바꾼 것

- graphql-go는 오류마다 요청 원문을 처음부터 읽어 줄과 열을 구한다. 이제 파싱이 끝나면 노드에서 원문을 떼어 내고, 결과를 끝낼 때 줄 색인 하나로 모든 오류의 위치를 채운다.
- 응답은 같다. 메시지, 위치, 경로, 확장 필드를 바꾸지 않는다.
- 라이브러리에서 파싱 뒤에 원문을 읽는 곳은 `location.GetLocation`뿐이다. 문법 오류는 파싱 중에 만들어지므로 원문을 그대로 쓴다.

## 확인한 것

- 줄바꿈 종류, 한글과 이모지, BOM, 노드가 둘인 오류를 라이브러리 결과와 비교했다(`TestErrorLocationsMatchTheLibrary`).
- 임의의 원문에서 라이브러리의 위치 함수와 비교했다(`FuzzPositionMatchesTheLibrary`, 15초).
- 오류 수에 원문 길이를 곱한 만큼 메모리를 쓰지 않는다(`TestErrorCostDoesNotGrowWithTheText`). 바꾸기 전에는 실패한다.
- 빌드, vet, lint, `check-ast`, 문서 검사, `pkg/api`와 `internal/api`의 race 테스트, `pkg/app`의 스냅샷 테스트가 통과했다.

## 검토 뒤 고친 것 (`review-27.md`)

- 어휘 분석기는 ASCII가 아닌 주석 뒤에서 `\r\n`의 `\n`을 노드의 시작으로 줄 수 있다. 이때 라이브러리는 다음 줄의 0열을 답한다. 처음 구현은 달랐다. 이제 모든 오프셋에서 같은 값을 낸다.
- 퍼즈는 원문 앞뒤 한 칸을 포함한 모든 오프셋을 비교한다(30초).
- HTTP 경로의 검증 오류와 실행 오류 위치를 확인하는 테스트를 더했다(`TestServedErrorsAreLocated`).

## 하지 않은 것

- 전체 테스트와 PostgreSQL 테스트. 저장소 코드는 바꾸지 않았다.
