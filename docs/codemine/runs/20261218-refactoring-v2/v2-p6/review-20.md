# P6-20 `/ws` 허브 제거 리뷰

## 판정

그대로 머지할 수 있다. 막을 결함은 찾지 못했다.

## 지적 사항 (모두 낮음)

1. 거절 조건의 테스트가 좁다(`internal/config/websocket_hub_test.go`). `api` 역할, 멀티체인, `declared` 모드에서 거절하는지 확인하는 경우가 없다. 현재 코드는 세 경우 모두 조건에서 빼지 않는다.
2. `checklist.md`의 P6-20 항목에 표시가 없다. `progress-20.md`는 끝냈다고 적었다.
3. `progress-20.md`의 "확인하지 않은 것"은 testnet 초안과 두 예시 설정을 같은 문제로 묶었다. 원인이 다르다. 아래 절과 같이 고치는 것이 좋다.

## 확인한 것

- 설정 출처: 빌드한 바이너리를 루프백의 닫힌 RPC 포트로 실행했다. YAML, 환경 변수, 플래그의 우선순위대로 경고한다. 뒤의 출처가 끄면 경고가 없고 다시 켜면 경고한다. 이 설정뿐인 구성은 안내 문구와 함께 거절한다. `--websocket=false`로 끄면 거절하지 않는다. `ingest` 역할은 경고만 한다.
- `declared` 모드와 멀티체인의 라우트 표에 `graphql/ws`가 남는다.
- `Server.Stop`은 허브 정지만 빠졌다. 나머지 종료 순서는 같다.
- 남은 참조: `docs/analysis`, `docs/codemine`, `verification`의 기록을 빼면 틀린 `/ws` 언급을 찾지 못했다. 기록 문서는 바뀌지 않았다.
- AST 기준선은 지운 패키지 한 줄과 개수만 바뀌었다. `make check-ast` 새 위반 0건이다.
- `go build ./...`, `examples`, `x/stablenet`의 모듈 `go vet`, `execwire` `go vet`이 통과했다.
- `go test -race`: `internal/config`, `pkg/api`, `cmd/...` 통과. `pkg/app`은 관련 테스트만 race 없이 통과했다.
- `check_docs.py`, `gofmt -l`, `git diff --check` 통과.

## 설정 파일 로드 문제 (이 변경과 무관)

- `config.example.yaml`(40행)과 `configs/config-devnet.yaml`(26행)은 최상위 `storage:` 때문에 로드되지 않는다. `Config`에 없는 필드다. 예전에는 조용히 무시했다. `8fdd0b6e`(2026-10-28)에서 엄격한 디코딩을 넣은 뒤로 거절한다. `storage:` 절을 빼면 두 파일 모두 디코딩된다. 예시를 복사한 사용자가 겪는 별도 결함이다. 오류 문구에 키 이름이 없어 원인을 찾기 어렵다.
- testnet 초안 4개는 `UNCONFIRMED_*` 자리표시자 때문에 로드되지 않는다. 파일 머리말에 적힌 의도된 동작이다. 값을 채우면 디코딩된다. `pkg/app/testnet_drafts_test.go`가 이를 확인한다. 결함이 아니다.
- `config-anvil.yaml`, `config-sepolia.yaml`은 로드와 검증을 통과한다.

## 변이 시험

`go test -overlay`로 `internal/config`, `pkg/api`에 16개를 넣었다. 13개를 잡았다. 살아남은 것은 셋이다.

- 조건 `role == ingest`를 `role != all`로 바꿈
- 멀티체인이면 거절하지 않음
- `declared` 모드면 거절하지 않음

## 확인하지 않은 것

`pkg/app` 전체, PostgreSQL, `make lint`, Docker 이미지와 compose 실행, `indexer-frontend` 저장소의 `/ws` 사용 여부.
