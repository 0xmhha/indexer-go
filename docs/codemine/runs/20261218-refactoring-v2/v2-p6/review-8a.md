# P6-8 첫 단계 검토: GraphQL 타입 파일 분리

대상: `pkg/api/graphql/types.go`를 도메인 파일 10개로 나눈 변경. 작성자와 다른 사람이 검토했다.

## 결론

정의가 바뀌지 않은 이동이다. 병합을 막을 문제는 없다.

## 확인한 것

- 옛 `types.go`와 나눈 파일 11개의 줄을 개수까지 세어 비교했다. 빠진 줄은 정렬 공백이 달라진 변수 선언 3줄뿐이다. 더해진 줄은 `package`, `import`, `var` 머리말과 파일마다 한 줄인 주석이다.
- 함수 12개의 본문이 모두 같다. `init()`과 `initTypes()`는 `types.go`에 남아 초기화 순서가 그대로다.
- 분리 뒤에 main에 들어온 `matchGrade` 필드를 `types_verification.go`로 옮겨 넣고 다시 비교했다.
- GraphQL 스키마 스냅샷과 프론트엔드 문서 테스트가 기댓값 변경 없이 통과한다.

## 남은 것

타입은 아직 프로세스 전역이다. `TypeRegistry`와 `AddTypeField`는 P6-8의 다음 PR에서 다룬다.
