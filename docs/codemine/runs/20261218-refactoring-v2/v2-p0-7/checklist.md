# V2-P0-7 checklist

항목 하나가 커밋 하나 크기다. RED 출력은 `progress.md`에 붙인다.

## 미들웨어

- [ ] `ClientIP`가 컨텍스트에 주소를 싣는 시험을 쓰고 RED를 확인한다(peer, 신뢰한 프록시 전달 주소, 신뢰하지 않은 헤더 무시).
- [ ] `WithClientAddr`/`ClientAddrFrom`을 구현하고 `ClientIP`가 싣게 한다. (`feat: carry the client address in the request context`)

## 필터 상한

- [ ] 클라이언트별 상한 시험을 쓰고 RED를 확인한다(상한 도달, 다른 클라이언트 허용, 제거·만료 뒤 슬롯 반환, 대체 버킷, 세 생성 메서드의 `-32060`).
- [ ] `FilterManager`의 클라이언트별 개수와 `SetMaxFiltersPerClient`를 구현하고 핸들러가 컨텍스트 주소를 쓰게 한다. (`fix: cap active json-rpc filters per client`)
- [ ] 크기 상한 시험을 쓰고 RED를 확인한다(토픽 자리 5, 자리별 값 1,001, 주소 1,001; newFilter와 getLogs; 경계값은 통과).
- [ ] 검증 함수 하나를 두 메서드가 쓰게 한다. (`fix: bound json-rpc log filter size`)

## 설정

- [ ] 설정 시험을 쓰고 RED를 확인한다(기본 64, 환경 변수, 0과 음수 거절, YAML 키).
- [ ] 설정, `pkg/api.Config`, 단일 체인과 멀티체인 서버, `app.go`를 연결한다. (`feat: configure the json-rpc filter cap per client`)

## 동시성과 문서

- [ ] 새 동시성 시험(여러 클라이언트의 동시 생성·제거·만료)을 `GOMAXPROCS=1`과 기본값에서 `-race -count=200`으로 돌린다.
- [ ] `docs/CONFIG.md`, `docs/API.md`, `docs/FRONTEND_MIGRATION.md`, `CLAUDE.md`를 고친다. (`docs: document json-rpc filter caps`)
- [ ] `go build`, `go vet`, `make lint`, 계획된 시험 묶음을 돌린다.
- [ ] 스테이징 전에 `betterleaks git . --pre-commit --staged`를 돌린다. 파일은 경로를 지정해 추가한다.
- [ ] `progress.md`를 쓴다.
