# V2-P0-8 checklist

항목 하나가 커밋 하나 크기다. 커밋은 영어 Conventional Commits로 쓴다.
RED 시험을 먼저 쓰고 실제로 실패하는 출력을 `progress.md`에 붙인 뒤 구현한다.

## 공용 검증기와 설정

- [ ] `port.CheckOffset` 시험(`TestPort_CheckOffset`)을 쓰고 RED를 확인한다.
- [ ] `port.CheckOffset`, `port.OffsetTooLargeError`, `constants.DefaultMaxOffset`을 구현한다.
- [ ] `TestConfig_MaxOffset`(기본값, 0과 음수 거부, YAML, 환경 변수)을 쓰고 RED를 확인한다.
- [ ] `api.max_offset`, `INDEXER_API_MAX_OFFSET`, 검증을 구현한다. (`feat: add api.max_offset config`)
- [ ] `pkg/api.Config.MaxOffset`와 `pkg/app` 배선을 구현한다.

## GraphQL

- [ ] 상한 초과(리터럴, 변수, 객체 변수, fragment), 상한과 같음, 커서 페이지, 저장소 호출 0회 시험을 쓰고 RED를 확인한다.
- [ ] `Limits.MaxOffset`과 문서 검사를 구현한다. (`fix: reject graphql offsets above api.max_offset`)
- [ ] stablenet 확장 목록의 상한 초과 시험을 쓰고 RED, GREEN을 확인한다.

## JSON-RPC

- [ ] 일반 방법, 배치, stablenet 확장 방법의 상한 초과 시험을 쓰고 RED를 확인한다.
- [ ] `Handler.SetMaxOffset`과 `HandleMethod` 검사를 구현하고 `Server`, `pkg/api`에 배선한다. (`fix: reject json-rpc offsets above api.max_offset`)

## REST

- [ ] 상한 초과 시험을 쓰고 RED를 확인한다.
- [ ] `variables`의 `kindOffset` 검사와 `SetMaxOffset` 배선을 구현한다. (`fix: reject rest offsets above api.max_offset`)

## 문서와 마무리

- [ ] `docs/CONFIG.md`, `docs/API.md` 한계표, `docs/FRONTEND_MIGRATION.md`, `CLAUDE.md` 한 구절. (`docs: document api.max_offset`)
- [ ] `go build ./...`, `go vet ./...`, `GOTOOLCHAIN=go1.26.8 make lint`
- [ ] `go test -count=1 ./pkg/api/... ./internal/api/... ./internal/config/... ./x/stablenet/...`
- [ ] `go test -count=1 ./pkg/app -run 'TestSchemaSnapshot|TestMethodsStayServed|TestFrontendDocuments|Config'`
- [ ] `progress.md`를 쓴다.
