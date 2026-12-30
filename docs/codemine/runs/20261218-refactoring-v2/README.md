# Refactoring v2 구현 작업 보드

기준 main `1d6f8eed13d281355dd34e40d5e2e8302b3f622b`. 상위 정본은
[설계서](../../../analysis/refactoring-v2-design.md)와
[검증서](../../../analysis/refactoring-v2-verification.md)다.

사용자가 정한 이번 범위는 다음과 같다(2026-12-18).

- 모든 Phase(0~8)의 구현 문서를 쓴다.
- 구현과 검증은 Phase 0, 1, 2, 3A까지만 한다.
- Phase 3B와 4~8은 문서를 사용자에게 검토받은 뒤 다음 차수에 구현한다.

Phase 0, 1, 2, 3A, 3B, 6은 끝났다. 남은 작업의 순서는 [roadmap](roadmap.md)이 정본이다(D31).

## 작업 ID와 상태

| ID | 내용 | 문서 | 상태 |
| --- | --- | --- | --- |
| V2-P0-1 | 안전망 보강(goleak 8패키지, 전체 옵션 스키마 스냅샷, astgraph 기준선) | [v2-p0-1](v2-p0-1/plan.md) | DONE (#303, `84f89ab`) |
| V2-P0-2 | Verifier/Compiler 보안 | [v2-p0-2](v2-p0-2/plan.md) | DONE (#272, `5a986be`) |
| V2-P0-3 | 인증·RBAC·SMTP·SSRF·로그 마스킹 | [v2-p0-3](v2-p0-3/plan.md) | DONE (#289, `4f6a6e4`) |
| V2-P0-4 | GraphQL·JSON-RPC·WS DoS 가드 | [v2-p0-4](v2-p0-4/plan.md) | DONE (#293, `e2d565e`) |
| V2-P0-5 | 수집 무결성·데이터 정합성 (커밋먼트 검증 제외) | [v2-p0-5](v2-p0-5/plan.md) | DONE (#271, `d4b08d0`) |
| V2-P0-6 | 동시성·종료·설정 버그 | [v2-p0-6](v2-p0-6/plan.md) | DONE (#273, `50fc3bf`) |
| V2-P0-7 | JSON-RPC 필터의 클라이언트별 상한(결정 D15) | [v2-p0-7](v2-p0-7/plan.md) | DONE (#297, `b41c856`) |
| V2-P0-8 | 목록 `offset` 상한(결정 D16) | [v2-p0-8](v2-p0-8/plan.md) | DONE (#299, `e011765`) |
| V2-P1 | 데드코드 제거, App/Config 분해, AST 경계 게이트 | [v2-p1](v2-p1/plan.md) | DONE a/b (#278, `b9eba47`), f (#308, `68d04a3`), c (#309, `d492863`), d (#311, `550c5ff`), e (#314, `b7d5820`), g0 (#316, `503dff5`), g1 (#318, `5df333f`), g2 (#320, `4a8b35f`), g3 (#322, `d40188b`), g4 (#325, `edf9d9d`). 마감 검증 통과([validation](v2-p1/validation.md)) |
| V2-P2 | Chain capability 추출, 멀티체인 격리 | [v2-p2](v2-p2/plan.md) | DONE e2 (#274), d/h1 (#276, `1328a84`), f1 (#279, `cc32c9d`), a (#275, `875939b`), g (#281, `b29b71f`), c (#282, `adc9226`), e1 (#283, `218e201`), e4-0 (#287, `2a9ba13`), d10 (#288, `002fdd9`), f2a (#291, `838e124`), h2 (#292, `fcb77e8`), e4-2 (#296, `d844dd7`), e4-4 (#298, `2fdb5b7`), D14 이동 (#300, `7a5f64a`), e3 (#295, `5677f3b`), b (#327, `b3b2958`), e5 (#328, `635154a`). 함께 머지: 결정·e4 설계 기록 (#280, `2858a5b`), Arc 마커 동기화 (#290, `21fd02f`). 마감 검증 통과([validation](v2-p2/validation.md)) |
| V2-P3A | PostgreSQL Store 분해, 배치 조회(행위 보존) | [v2-p3a](v2-p3a/plan.md) | DONE. 0~2 (#284, `5bc0e5d`), 3 (#301, `04a1285`), 4 (#304, `402ede5`), 5 (#306, `1a9004b`), 6 (#310, `c5168e9`), 7 (#312, `74cf728`), 8 (#313, `01f5ba4`), 9 (#315, `fd7d8a4`), 10 (#317, `9a233c3`), 11 (#319, `fbc2364`), 12 (#321, `55ca71a`), 13 (#323, `e06b250`). 마감 검증: 검증서 §3 항목 8개 중 7개 충족. 미충족 1개는 `TestPool4NonStarvationUnderQueryEngine`이며 계획 §9대로 P3B-9에서 만든다([closing-validation](v2-p3a/closing-validation.md)) |
| V2-P3B | 목록 조회, `pkg/query`, 필터 컬럼 (계약 변경) | [v2-p3b](v2-p3b/plan.md) | DONE(D30으로 미룬 항목 제외). E1 (#404), B1 (#405), A1 (#406), C1 (#407), A2 (#408), C2 (#409), B2 (#410), A3 (#411), B3 (#412), C3 (#414), D1은 문서. [마감 검증](v2-p3b/closing-validation.md). 미룬 설계는 [deferred-designs](v2-p3b/deferred-designs.md) |
| V2-P4 | 전파 우선 P2P, Go CL, `x/wbft`, `x/wemix` | [v2-p4](v2-p4/plan.md) | READY. [순서](roadmap.md) 6번 |
| V2-P5 | Derived 3-Tier 파이프라인 | [v2-p5](v2-p5/plan.md) | IMPL. [순서](roadmap.md) 3번 |
| V2-P6 | OpenRPC, 버전 API, DataLoader, 통합 WS | [v2-p6](v2-p6/plan.md) | DONE(미룬 항목 제외). 1 (#345), 2 (#352, #354), 3 (#361), 4 (#390), 6 (#386), 7 핵심 (#385, #394, #395, #397, #398), 8 (#349, #357), 9 (#362), 10 (#366), 11 (#381), 12 (#364), 13 (#344, #351), 14 (#348), 15 (#355), 16 (#374), 17 (#371), 18 (#387), 19 (#359, #388), 20 (#383), 21 (#358, #360, #368), 23 (#396), 24 (#367). 미룬 것: 5(v1 번역기), 7의 나머지 이름, 22. 3B 뒤에 다시 정한다. [마감 검증](v2-p6/closing-validation.md) |
| V2-P7 | 이상 감지, AI Agent, MCP | [v2-p7](v2-p7/plan.md) | IMPL. [순서](roadmap.md) 3번과 5번 |
| V2-FU | 후속: 실패 상태 경합(R1, DONE #286, `633962e`), 저장 디코더 길이 검사(DONE #285, `e0920fc`), solc 취소 뒤 설치(DONE #277, `5e7d2cf`), Arc 보존 해제 때 마커 디렉터리 동기화(DONE #290, `21fd02f`), Pebble 열기 실패 때 디스크 검사 고루틴 정리(DONE #305, `82c256f`), `ChainInstance.Stop` 시간 초과 뒤 인덱서 닫기(DONE #307, `5d99d30`) | 이 README의 후속 목록 | DONE |
| V2-POST-1 | RPC 수집 블록의 커밋먼트 검증(TxRoot, ReceiptRoot, Bloom, GasUsed) | [v2-post-1](v2-post-1/plan.md) | DONE (#445, #452, #461) |
| V2-P8 | Frontend 가이드, 종합 자격 | [v2-p8](v2-p8/plan.md) | IMPL. [순서](roadmap.md) 3번, 5번, 7번 |

문서 PR #280(`docs: record refactoring v2 decisions and e4 design`, `2858a5b`)이 결정 기록과 e4 설계를 머지했다. 위 표는 2026-12-18 기준 main `e2d565e`까지 반영했다.

상태 값: SPEC(문서 작성) → READY(문서 머지, 구현 가능) → IMPL(구현 중) → REVIEW(검토·검증 중) → DONE(PR 머지). DOC는 이번 차수에 구현하지 않는 문서다.

## 작업 폴더 규칙

작업 ID마다 `v2-<id>/` 폴더 하나를 둔다. 다른 작업의 폴더를 고치지 않는다.

| 파일 | 쓰는 사람 | 내용 |
| --- | --- | --- |
| `plan.md` | 문서 서브에이전트 | 무엇을 왜 바꾸는지, 대상 파일:줄, RED 조건, GREEN 기준, 범위 밖 |
| `checklist.md` | 문서 서브에이전트 | 구현 단계별 체크 항목(하나가 커밋 하나 크기) |
| `progress.md` | 구현 서브에이전트 | 브랜치, 커밋, 끝낸 항목, 남은 항목, 막힌 것, 실행한 명령과 결과 |
| `review.md` | 검토 서브에이전트 | plan 대비 누락·오구현, 확인한 file:line, 판정 |
| `validation.md` | 검증 서브에이전트 | 검증서 기준 실행 명령, 통과/실패/Skip 수, RED→GREEN 증거, 검증하지 않은 범위 |

## 모든 서브에이전트가 지킬 것

- 이 저장소(`indexer-go`)만 고친다. 체인 클라이언트 저장소(go-wemix, go-wbft, go-stablenet)는 읽기만 한다.
- `CLAUDE.md`, `AGENTS.md`, `CONTRIBUTING.md`의 계약을 지킨다. pool4·part2·API 예약1·일곱 logical writer, RPC5, 두 번의 EVM 실행, final canonical → generation fence → COMMIT → exact ACK, SQL 바인딩, HOLD(실제 노드·피어·배포·운영 GC·추가 성능 측정)를 바꾸지 않는다.
- 버그·보안 수정과 기능은 RED 테스트를 먼저 쓰고 실제로 실패하는 것을 확인한 뒤 고친다. 리팩토링은 Golden/Snapshot/PortTest 기댓값을 바꾸지 않는다.
- 새 동시성 코드는 새 케이스만 `-run`으로 지정한 `GOMAXPROCS=1 go test -race -count=200` 한 번을 통과한다. 패키지 전체 200회는 돌리지 않는다.
  같은 `-run` 대상으로 기본 GOMAXPROCS의 `-race -count=200`도 한 번 돌린다. V2-P0-6에서 `GOMAXPROCS=1` 게이트가 실제 경합(WaitGroup 재사용)을 놓쳤기 때문이다.
- 여러 서브에이전트가 한 호스트를 함께 쓴다. 로그와 임시 파일은 `$TMPDIR/<작업 ID>-<이름>`처럼 작업 ID를 붙인 경로에 쓴다. `pkill -f`, `killall`처럼 패턴으로 프로세스를 끝내지 않는다. 자기가 시작한 프로세스만 PID로 끝낸다.
- 새 외부 패키지는 추가하지 않는다. 꼭 필요하면 멈추고 보고한다.
- 비밀값, DSN, 사내 URL, 티켓 번호를 코드·주석·문서에 넣지 않는다.
- `git add -A`를 쓰지 않는다. 커밋은 영어 Conventional Commits, 도구 표기와 Co-Authored-By 없이 쓴다. push와 PR은 오케스트레이터가 한다.
- 끝나면 자기 문서 경로와 한 줄 요약을 보고한다.
- 문서 본문은 한국어 `~한다` 체로, 명사를 쌓지 않고 한 문장에 한 가지만 쓴다.

## 이번 차수 실행 순서

각 plan.md의 겹침 절을 모아 정한 순서다. 같은 줄의 작업은 병렬로 돌릴 수 있다.

1. V2-P0-2, V2-P0-5, V2-P0-6 (파일이 겹치지 않는다)
2. V2-P0-3 (P0-2의 `etherscan/handler.go`, P0-6의 `instance.go` 뒤), V2-P0-4 (P0-6의 `filter_manager.go` 뒤)
3. V2-P0-1 (goleak은 누수를 고친 P0-2, P0-6 뒤에 넣어야 통과한다)
4. V2-P1-a, V2-P1-f → V2-P1-b → V2-P1-c → V2-P1-d → V2-P1-e → V2-P1-g0~g4
5. V2-P2-a, V2-P2-d, V2-P2-f1 → V2-P2-c, V2-P2-h1 → V2-P2-b, V2-P2-e1~e4
6. V2-P3A-0 → 1 → 2 → 3 → 4~9 → 10~12 → 13 (Docker PostgreSQL 필요)

P2-b는 `pkg/storage/postgres/assembly.go`를 바꾸므로 P3A와 같은 시기에 돌리지 않는다.

## 구현 전에 사용자 판단을 받을 항목

이번 차수(Phase 0~3A)에 걸리는 것만 적는다. 3B와 4~8의 열린 질문은 각 plan.md 끝에 있다.

| 작업 | 판단할 것 | plan 위치 |
| --- | --- | --- |
| V2-P0-3 | (결정됨) 공개 검증 유지, 나머지 쓰기 API 스코프 요구 | v2-p0-3/plan.md |
| V2-P1 | D1 eventbus 설정 키, D2 App 필드 이동, D3 ChainConfig 정본, D4 안내문 | v2-p1/plan.md |
| V2-P2 | D5 KnownToken 키, D6 `fetchedBlock.geth`, D7 store 통합, D8 nativecfg, D9 영수증 형식, D10 StableNet effectiveGasPrice | v2-p2/plan.md |

## 실행 환경 제약

샌드박스 안에서는 Go 빌드 캐시와 모듈 캐시 lock에 쓸 수 없다. 문서 단계의 file:line은 코드 읽기로만 확인했고, RED 실패는 구현 단계에서 처음 증명한다.

## 사용자 결정 기록

- 2026-12-18 V2-P0-5: 커밋먼트 검증은 P0-5에서 뺀다. 코드도 기본값 꺼짐으로 넣지 않는다. 리팩토링을 마친 뒤 전체 구조를 정리해 사용자 방향으로 설계하고 구현한다(V2-POST-1). `v2-p0-5/plan.md`의 해당 항목은 참고 자료로만 남는다.
- 2026-12-18 V2-P0-3: 소스 검증(`verifyContract`, etherscan `verifysourcecode`)은 키 없이 공개로 둔다. ABI 설정·삭제, 컨트랙트 등록·해제, `/subscribers`는 스코프를 요구한다. 공개 검증의 남용은 P0-2의 덮어쓰기 방지·컴파일 상한과 속도 제한으로 막는다.
- 2026-12-18 V2-P1 D1: Redis·Kafka 설정 키는 받되 내용을 버리고 `UnsupportedSettings`로 경고한다. 기존 설정 파일이 깨지지 않게 한다.
- 2026-12-18 V2-P1 D2: 필드까지 옮긴다(후보 B). P1-g1~g4의 단계마다 그 모듈이 쓰는 `App` 필드와 테스트 참조를 함께 새 타입으로 옮긴다. `App`은 조립과 순서 조정만 맡는다. 단계마다 종료 순서 대조 테스트(`TestReleaseStepsOrderMatchesShutdownContract`)가 통과해야 한다. P1-g는 Phase 0 머지 뒤, P2-b와 P3A 퍼사드 정리 전에 둔다. `v2-p1/plan.md`의 "테스트 참조 수정 0건" 기준은 이 결정으로 폐기한다.
- 2026-12-18 V2-P1 D3: `ChainConfig` 정본은 `internal/config.ChainConfig` 하나로 하고 JSON 태그를 없앤다(후보 C). API는 내보낼 필드만 명시적으로 옮겨 담는 응답 타입과 변환 함수를 쓴다. 새 설정 필드는 기본으로 API에 나가지 않는다. 응답 JSON은 골든 테스트로 먼저 고정하고, 바꾼 뒤에도 `-update` 없이 통과해야 한다.
- 2026-12-18 V2-P1 D4: 필수 설정이 빠진 오류는 설정 패키지가 빠진 키만 담은 오류 타입으로 반환하고, CLI가 `cmd/flags`의 플래그 정의에서 플래그 이름과 환경 변수를 찾아 안내를 붙인다(후보 C). `app.go`의 중복 안내 문구는 지운다. 플래그 이름의 정본은 `cmd/flags` 하나다.
- 2026-12-18 V2-P2 D5: 이미 알려진 토큰은 프로필이 선택 인터페이스 `KnownTokens(chainID)`로 제공한다(후보 C). 앱이 감지된 프로필과 체인 ID로 목록을 받아 저장소에 주입하고, 전역 맵 `pkg/chains/known_tokens.go`와 `init()` 등록은 없앤다. P2-b는 `pkg/storage/postgres/assembly.go`를 건드리므로 P3A의 해당 단계가 머지된 뒤 시작한다.
- 2026-12-18 V2-P2 D6: `fetchedBlock.geth` 변환본을 이번 차수에 없앤다(후보 B). 먼저 아웃박스 이벤트 바이트 골든(EVM, StableNet)을 만들고, 이벤트 생성을 모델 기반으로 바꾼 뒤 변환본과 해시 덮어쓰기를 지운다. 순서는 P2-e1~e4 뒤, P1-c 뒤다. `pkg/events` 시그니처는 바뀌어도 된다.
- 2026-12-18 V2-P2 D7: 두 네이티브 저장소의 `store.go`는 이번 차수에 합치지 않는다(후보 C). P2-f1 뒤에 의도된 차이(마커 위치, 락과 리스, 보류 의도, 네이티브 접근)를 설계 문서로 정리하고 두 `store.go`의 동작을 특성화 테스트로 고정한다(V2-P2-f2a). 합칠지는 이 근거로 다음 차수에 정한다.
- 2026-12-18 V2-P2 D8: `execwire/nativecfg`를 표준 라이브러리 전용 새 모듈 `x/stablenet/nativecfg`로 옮긴다(후보 B). 루트와 실행기 모듈이 `replace`로 쓰고, `Makefile`과 CI에 모듈별 build, vet, lint, test 단계를 더한다. `execwire`는 예외 없이 체인 중립으로 남는다.
- 2026-12-18 V2-P2 D9: 비잔티움 이전 영수증(32바이트 상태 루트)은 틀린 `Status`로 저장하지 않고 명확한 오류로 멈춘다(후보 C, V2-P2-h2 축소판). `PostState` 모델 필드와 블롭 가스 가격은 Phase 3B 계약 변경에서 함께 설계한다. 대상 체인은 제네시스부터 비잔티움이라 동작이 바뀌지 않는다.
- 2026-12-18 정정: V2-P0-3 결정 때 "P0-2가 이미 검증된 컨트랙트 덮어쓰기를 막는다"고 설명했으나, P0-2 계획과 구현에 그 항목이 빠져 있었다(P0-2 review D0). P0-2 브랜치에 덮어쓰기 방지, 같은 주소 중복 잡 거부, 메타데이터 꼬리 검사를 넣은 뒤에만 머지한다.
- 2026-12-18 V2-P2 D10 (정정): 기본 수수료가 없을 때 StableNet `0x16`의 유효 가스 가격은 `GasFeeCap`으로 둔다(규칙 `NoBaseFeeGasFeeCap`). 수수료 위임 코드에 nil 방어를 더한다(#288). 앞서 고른 B안(`min` 규칙)은 되돌린다. 근거로 든 코드가 실행 경로가 아니었기 때문이다. go-stablenet의 Anzeon 영수증은 `baseFee`가 nil이면 `msg.GasPrice`, 곧 `GasFeeCap`을 쓴다.
- 2026-12-18 V2-P2 D11 (A): SetCode 인가의 정본은 모델의 `AuthList`다. `Raw`를 다시 디코드하지 않는다.
- 2026-12-18 V2-P2 D12 (B): `pkg/fetch`에서 운영 호출처가 없는 geth 타입 도우미 열한 개(비공개 둘 포함)를 모델 타입으로 바꾸고 공개로 남긴다. E4-1은 없앤다. 변환은 E4-2에서 한다. 블록 해시는 모델에서 가져온다. 배치 도우미는 경고 후 계속하는 동작을 유지하고 문서에 적는다. (공개로 남긴다는 부분은 D19가 대체했다.)
- 2026-12-18 V2-P2 D13 (A): `feature.Block`의 geth 뷰 필드는 E4 마지막 단계(E4-4)에서 지운다. e3 머지 뒤에 한다.
- 2026-12-18 V2-P2 D14 (D): E4가 끝난 뒤 별도 순수 이동 PR로 aa 프로세서를 `pkg/fetch`에서 새 공개 패키지 `pkg/features/aa`로 옮긴다. `internal`로 옮기지 않으므로 D12가 공개로 남긴 도우미를 밖에서 계속 가져다 쓸 수 있다. (도우미는 D19로 지웠다. 패키지 위치는 그대로다.)
- 2026-12-18 V2-P0-4 D15 (A): JSON-RPC 필터에 클라이언트 주소별 상한을 둔다. 값은 설정으로 바꿀 수 있고 전역 상한 4096과 함께 적용한다. 주소는 속도 제한기와 같은 기준(`trusted_proxies`)으로 정한다. 필터 하나의 크기도 막는다. 토픽은 go-ethereum v1.16.5처럼 4칸 x 칸당 1000값이고, 주소 개수 상한을 더한다. 구현은 V2-P0-7이다.
- 2026-12-18 V2-P0-8 D16 (A): 목록 조회의 `offset`에 설정 가능한 상한(`api.max_offset`, 기본 10,000)을 둔다. 넘는 요청은 저장소를 읽기 전에 거절하고 `after` 커서를 안내한다(GraphQL `OFFSET_TOO_LARGE`, JSON-RPC -32602, REST 400).
- 2026-12-21 V2-P1-g4: 종료의 `closers`는 역순 등록 목록이 아니라 `releaseSteps()`의 고정 칸 17개와 `opened` 검사로 둔다. 생성 순서의 역순은 종료 계약(통계 분리 뒤 저장소 닫기, 저장소 뒤 노드 클라이언트와 아카이브 닫기 등)을 바꾸므로, 순수 구조 변경인 g4에 맞지 않는다. 칸 순서를 바꾸려면 따로 검토한다. `orderBook`은 실행 중인 서비스 핸들이라 `App`에 남긴다.
- 2026-12-21 V2-P2-e5 D17 (A): 알림 `payload.data`의 `Tx`, `Receipt`는 지금 동작을 그대로 두고 문서화한다. 체인의 값은 바깥 필드(`Hash`, `From`, `To`, `Value`)에 있고, `Tx`, `Receipt`는 참고용이다(`docs/CONFIG.md`). fast path와 `outbox: false`는 go-ethereum 형식 보기를 싣고(StableNet `0x16`은 타입 `0x2`, 다른 hash), 아웃박스 durable 경로는 `null`이다. 체인 기준 본문을 싣는 페이로드(후보 C)는 Phase 6 버전 API에서 새 버전으로 설계한다(`v2-p6/plan.md` P6-23). 후보 B(두 필드 제거)는 fast path 웹훅 수신자에게 깨지는 변경이라 고르지 않았다.
- 2026-12-21 V2-P2-e5 D18 (A): 아웃박스 블록 이벤트 안쪽 `header`의 `hash`(go-ethereum 규칙 hash)는 그대로 두고 `pkg/events/encoding.go`에 주석으로 밝힌다. 이 필드를 밖으로 내보내는 경로가 없다. GraphQL `newBlock`은 바깥 `hash`를 쓰고, 블록 알림 JSON에는 안쪽 헤더가 없다. 모델 헤더로 저장하는 안(후보 C)은 Phase 6 스트림 v2에서 아웃박스 형식을 바꿀 때 함께 검토한다(`v2-p6/plan.md` §6.11). 후보 B(안쪽 `hash` 제거)는 외부 영향 없이 저장 형식만 바꿔 고르지 않았다.
- 2026-12-22 V2-P2 D19: `pkg/features/aa`에서 운영 호출처가 없는 공개 식별자 열 개와 그것만 쓰던 비공개 도우미 둘을 지운다. D12와 D14의 "공개로 남긴다" 부분을 대체한다. 패키지 자체는 D14대로 공개로 남는다. 근거: Phase 3B부터 Phase 8까지의 계획에 쓸 자리가 없다. 가스 계산 도우미는 인가 하나에 12,500을 더하지만 go-ethereum v1.16.5의 `IntrinsicGas`는 25,000을 더해 값이 틀렸다. 배치 도우미는 저장 오류를 삼킨다. 저장소 밖에서 쓰는지는 확인하지 못했다. 운영 경로 검증은 `ProcessUserOps`를 직접 부르는 테스트로 옮겼다(`v2-p2/progress-d19.md`).
- 2026-12-22 V2-P2 D20 (A): `x/stablenet/consensus.ParseWBFTExtra(*types.Header)`를 지우고 테스트를 `ParseWBFTExtraBytes`로 옮긴다. 운영 호출처가 없고, StableNet이 보고하는 것과 다른 go-ethereum 해시를 `BlockHash`에 넣으며, `Extra`는 있고 `Number`가 없는 헤더에서 panic이 난다. panic만 고치는 안(후보 B)은 틀린 해시가 남아 고르지 않았다. 저장소 밖에서 쓰는지는 확인하지 못했다. 같은 PR에서 이미 끝난 P5-6과 P5-7의 기록을 고치고 `internal/constants`의 쓰지 않는 `ChainConfig`를 지운다(`v2-p2/progress-d20.md`).
- 2026-12-22 D21: 마감 검증 뒤에 남은 후속을 작업 5개로 나눠 이어서 처리한다. 소스 검증 수정([plan](v2-p0-2/plan-single-source.md)), solc 내려받기 제한([plan](v2-p0-2/plan-solc-download.md)), 메타데이터 검사, PostgreSQL 저장소 연결 정리, 작은 정리다. solc를 전용 디렉터리에서 실행하는 수정은 앞서 끝났다(#335).
- 2026-12-22 D22: 검증은 컴파일러가 메타데이터를 붙인 코드에서만 메타데이터를 떼고 비교한다([plan](v2-p0-2/plan-metadata-source.md)).
- 2026-12-22 D23 (D): 검증 기록에 일치 등급과 EVM 버전을 저장하고, 배포 메타데이터의 컴파일러 버전이 다르면 거절한다([plan](v2-p0-2/plan-match-grade.md)). 등록된 기록의 교체는 V2-P6에서 따로 정한다.
- 2026-12-22 D24 (A): 같은 불변 변수의 모든 위치가 같은 값인지 검증할 때 확인한다. 값을 기록하고 보여 주는 일은 V2-P6에서 한다.
- 2026-12-22 D25: P3A 단계 4~13의 검토와 검증 기록은 소급해 쓰지 않고 [closing-validation](v2-p3a/closing-validation.md)으로 갈음한다. 단계와 PR의 표를 그 문서에 둔다.
- 2026-12-22 D26: 다음 차수는 V2-P6을 V2-P3B보다 먼저 한다. V2-P6은 3B를 쓰지 않고, 3B의 이득과 비용은 성능 측정이 HOLD인 동안 확인할 수 없다. 3B가 필요한 다중 조건 조회 메서드는 3B 뒤로 둔다. 구현 전에 계획 문서를 현재 코드에 맞춘다.
- 2026-12-22 D27: V2-P6 열린 질문 1, 2, 5, 6, 7(c), 9~12를 정했다([plan §11](v2-p6/plan.md)). 구조 검사기로 시작하고, 이벤트 합치기는 넣지 않고, 현행 스키마의 `String` 입력을 유지한다. 기존 `/rpc`는 `id` 없는 요청에 지금처럼 응답한다. 질문 3, 4, 7(a), 7(b), 8, 13은 사용자가 정한다.
- 2026-12-22 D28: V2-P6의 다음 묶음 설계를 정했다. (1) 따라잡기는 구독 수가 아니라 동시 `ReadOutbox` 수를 제한하고(기본 2), 256개 시퀀스 단위로 맞춘 같은 읽기를 합친다. 실패는 그 구독만 끝낸다. (2) 묶음 전송은 `connection_init`에서 협상한 연결만 JSON 배열로 받는다. (3) `verifyContract`는 etherscan 경로와 검증 서비스 하나를 같이 쓴다. HTTP 쓰기 제한(15초)보다 컴파일 제한(30초)이 길어서 이 요청의 응답 제한을 따로 늘린다. (4) 인자 검증은 지금 거절하는 입력에만 오류 코드를 더하고, 지금 받는 입력은 계속 받는다. (5) OpenRPC 문서는 등록표에서 만들고, 응답 스키마는 타입 있는 메서드가 생기는 P6-7에서 채운다. 버전 경로와 `rpc_modules`는 질문 3 뒤로 둔다. (6) WebSocket 티켓은 더하기만 한다. 스트림 경로의 `?api_key=` 거부는 기존 클라이언트를 깨뜨리므로 사용자가 정한다.
- 2026-12-23 D29: V2-P6에 남은 열린 질문을 정했다([plan §11](v2-p6/plan.md)). (1) v2 주소는 `/rpc/v2`이고 `/rpc`와 `/rpc/v1`은 지금 동작이다. 버전 헤더와 기본 버전 설정은 만들지 않는다. (2) v1 종료 날짜는 정하지 않는다. 릴리스 노트에서 v1을 deprecated로 알린 뒤 최소 마이너 릴리스 두 번 동안 유지한다. (3) v2 이름표를 정했고([method-names-v2](v2-p6/method-names-v2.md)), 이번에는 핵심 메서드만 만든다. v1 번역기(P6-5)와 나머지 이름은 3B 뒤로 둔다. (4) `graphql-ws` 서브프로토콜 광고를 뺀다. (5) 구독의 문자열 숫자와 필드 선택은 `connection_init`의 `payloadFormat: "graphql"`을 보낸 연결에만 적용한다. (6) 알림 스트림의 `?api_key=`는 다음 릴리스에서 경고하고 그다음 릴리스에서 거절한다. (7) `/ws` 허브는 지우고, 설정 키는 한 릴리스 동안 경고하며 받는다. (8) 검증 기록의 교체는 V2-P6에서 하지 않는다. (9) 페이지 개수인 `totalCount`와 위치를 보지 않는 `logs`의 `topics`는 그대로 두고 문서에 밝힌다.
- 2026-12-24 D30: V2-P3B의 범위를 다시 나눴다([plan §13](v2-p3b/plan.md)). 뒤 단계가 요구하는 것은 `pkg/query`와 확장 마이그레이션뿐이다. (1) 목록 조회의 묶음 읽기, 작은 `pkg/query`, 필터 컬럼 네 개, 확장 마이그레이션의 형태만 한다. (2) 파티셔닝, `jsonb`, 내장 배열 제거, `undo_by_height` 확대, Capability 표, contract 단계는 조건을 적어 미룬다. (3) 코어의 `schema_migrations`는 그대로 두고 확장 기록만 따로 둔다. (4) `PostState`는 계속 거절한다(D9). (5) 가격이 없는 blob receipt는 가스를 낸 계정을 노드 잔액으로 맞춘다. 범위 (1), (2)는 같은 날 사용자가 확정했고 구현을 승인했다.
- 2026-12-29 D31: 남은 작업 전체의 순서를 정했다([roadmap](roadmap.md)). 결함 수정(v0.4.1) → Phase 5, Phase 7의 앞부분, P8-3을 병렬로 → API v2 마무리(v0.5.0) → Phase 7의 나머지와 Phase 8(v0.6.0) → Phase 4(v0.7.0) → 종합 자격이다. Phase 4, 5, 7, 8의 열린 질문도 같은 문서에서 정했다. V2-POST-1의 방향, 새 외부 패키지, 실행기 저장소 주소, 게이트 한도는 사용자가 정한다.
- 2026-12-29 D32: RPC로 읽은 블록은 저장하기 전에 `TxRoot`, `ReceiptRoot`, `Bloom`, `GasUsed`를 다시 계산해 헤더와 비교한다. 다르면 거부하고 아무것도 저장하지 않으며 같은 높이를 다시 시도한다. 규칙은 원본 인코딩 경로와 공유한다. 다른 노드에 묻는 것은 고르지 않았고 나중에 더할 수 있다. 경고만 남기고 저장하는 것은 고르지 않았다. 모르는 거래 유형이 있는 블록은 `stablenet`과 `arc`에서 거부하고, 일반 `evm` profile에서는 두 루트만 건너뛴다. 끄는 설정은 두지 않는다([plan](v2-post-1/plan.md)).
- 2026-12-30 D33: MCP 서버(P7-9부터 P7-12)는 명세 2026-07-28을 기준으로 만들고, 아직 옮기지 않은 클라이언트를 위해 2025-11-25와 2025-06-18도 받는다. 계획서는 2025-11-25를 현재 판으로 보았으나 그 뒤 판이 나와 세션과 `initialize`가 없어졌다. 어느 판에서도 세션과 SSE를 두지 않는다. 답이 64 KiB 이하라 나눠 보낼 이유가 작다. 핵심은 판을 모르는 분배기 하나이고 판마다 봉투만 바꾼다. 단점은 두 판을 모두 시험해야 한다는 것이다.
- 2026-12-30 D34: RPC로 읽은 영수증과 로그의 위치 값 일곱 개(블록 번호, 거래 순번, 로그 번호 등)는 커밋먼트를 확인한 블록에서 계산해 채운다. 노드의 값이 다르면 메트릭과 경고로 알린다. 거부하지 않는 까닭은 정확히 계산할 수 있는 값 때문에 색인이 멈추기 때문이다. `removed: true`인 로그는 블록이 정본이 아니라는 신호이므로 모든 profile에서 거부하고 다시 읽는다. 로그 번호를 다르게 매기는 체인은 전용 profile에서 검증을 끈다. 새 설정은 두지 않는다. `gasUsed`와 `contractAddress`는 체인마다 규칙이 달라 따로 다룬다.
- 2026-12-30 D35: 선언 표 v2는 PostgreSQL에서만 `declared_<name>`에 저장한다([progress-10b](v2-p5/progress-10b.md)). 표마다 확장 네임스페이스 하나를 쓰고, 같은 로그 위치의 행은 `DO NOTHING`으로 둔다. 정의가 호환되지 않게 바뀌면 `rebuild`에 적은 표만 새 정의 기록과 같은 트랜잭션에서 다시 만든다. 상한을 넘는 값은 행을 건너뛰고 센다. 새 포트의 메서드 세 개는 승인을 받아 저장소 메서드 목록에 넣었다.
- 2026-12-30 D36: JSON-RPC v2의 남은 메서드를 만드는 방식을 정했다. 결과 스키마는 `Spec` 옆에 손으로 쓰고 함께 쓰는 모양은 `components.schemas`에 둔다. 설명한 결과에는 필드를 더할 수만 있다. 목록은 `limit` 1..100과 커서를 쓰고 `totalCount`를 두지 않는다. 저장소에 커서나 정확한 개수가 없는 이름은 만들지 않고 보류한다. 선택 기능이 꺼져 있거나 덜 채워졌으면 `-32054`와 기능 이름으로 답한다. `eth_getBalance`는 저장소가 알 수 없는 값을 0으로 답하지 않는다. 구현은 기반, 핵심 `idx_*`와 `eth_getBalance`, 나머지 묶음의 순서다. 단점은 보류한 이름을 쓰는 클라이언트가 v1에 더 남는다는 것이다([method-names-v2](v2-p6/method-names-v2.md)).
- 2026-12-30 D37: v2의 잔액 조회는 저장한 기록으로만 답한다. 노드에 묻지 않고 genesis 조회도 쓰지 않는다. 기록이 없는 계정은 오류로 답한다. generic EVM에서는 컨트랙트 내부 호출로 옮긴 금액이 기록되지 않으므로, 기록이 없다고 잔액이 그대로라고 볼 수 없다. 오류는 나중에 값으로 바꿀 수 있지만 틀린 값은 되돌리기 어렵다. 단점은 색인 기간에 바뀌지 않은 계정의 잔액을 실행 모드에서만 볼 수 있다는 것이다.
- 2026-12-30 D38: P7-11을 세 PR로 나눴다. 앞의 둘은 상태·블록·트랜잭션·주소·자금 흐름 도구(#473)와 구조화 질의·컨트랙트 검색(#475)이다. 이상 징후 도구와 조건식 시험 도구는 P7-4, P7-5 뒤에 한다. 모든 도구는 저장소만 읽고, 노드에 묻지 않고, 답의 크기를 제한하고 뺀 것을 센다.
- 2026-12-30 D39: v2의 알림 메서드 `notify_*`가 답하고 받는 것을 정했다. 공개한 뒤에는 좁힐 수 없으므로 처음에는 좁게 둔다. webhook 주소는 origin(`scheme://host[:port]`)만 답한다. 저장한 비밀값이 있으면 주소를 바꿀 때 비밀값을 다시 적어야 하고, 저장한 헤더가 있으면 새 설정을 만들어야 한다. `notify_listNotifications`는 `settingId`가 필수다. 재시도는 실패하거나 취소한 알림에만, 취소는 처리가 끝나지 않은 알림에만 된다. 새 설정의 본문 형식은 v2가 기본이다. 알림이 꺼져 있으면 `-32054`다. 단점은 같은 호스트의 설정 둘을 주소로 구별할 수 없고, 여러 설정의 알림을 한 번에 시간순으로 볼 수 없다는 것이다.
- 2026-12-30 D40: 저장한 값이 이름과 다른 두 곳의 처리를 정했다. v0.5.0에서는 `docs/API.md`에 한계를 적고 v2 메서드로는 답하지 않는다. EIP-7702 위임은 판정 규칙만 고치면 맞던 답이 틀리는 경우가 생기고 재색인도 필요하다. 그래서 현재 위임을 노드의 코드에서 읽는 방식을 나중에 만든다. StableNet 총공급량은 mint나 burn이 있는 블록에서 컨트랙트의 `totalSupply()`를 읽어 저장한다. 이 값은 genesis 배정액을 담고, 이미 색인한 데이터베이스도 다음 mint나 burn에서 바로잡힌다. 단점은 두 기능이 노드의 상태에 기대게 된다는 것이다.

## 후속 항목 (리뷰에서 나온 범위 밖 결함)

- (처리됨, #285 `e0920fc`) `pkg/storage/encoder.go:198,224` `DecodeBalanceSnapshot`의 길이 `int` 변환 오버플로 패닉 경로 (P0-5 review).
- (처리됨, #293 `e2d565e`) `/api`(etherscan) 요청 본문 상한 없음. P0-4의 본문 크기 항목에 포함한다 (P0-2 review).
- (처리됨, `v2-p0-2/plan-solc-download.md`의 `verifier.allowed_versions`) `compiler.auto_download`가 켜져 있으면 공개 검증 요청으로 목록의 모든 solc 버전을 받게 할 수 있다 (P0-2 review).
- (처리됨, `v2-p0-2/plan-single-source.md`) etherscan 경로가 폼의 `evmversion`을 무시한다 (P0-2 review).
- V2-P0-2 재검토 권장: (앞의 둘은 처리됨, `v2-p0-2/plan-single-source.md`) 보관 잡 상한 도달 뒤 요청마다 정렬하는 비용을 한 번 순회로 바꾼다. `docs/CONFIG.md`에 새 응답(`already verified`, 409, 보관 상한)을 적는다. (처리됨, `v2-p0-2/plan-metadata-check.md`) 메타데이터 블롭의 키 중복과 키별 값 형태를 검사한다. 두 쪽 길이가 같을 때만 떼는 것은 컴파일 설정에 따라 정상 길이가 달라질 수 있어 하지 않는다.
- V2-P6 연결 조건: GraphQL 검증 경로를 연결할 때 etherscan과 같은 대기 잡 집합이나 조건부 저장 포트를 써야 같은 주소의 동시 검증이 서로 덮어쓰지 않는다.
- V2-P0-6 리뷰 범위 밖: (처리됨) direct 모드 구독 연결은 `SubscriptionServer.Close`가 끊지 않았다. (처리됨, `v2-p1/plan-small-cleanups.md`) ingest 역할이 쓰지 않는 RPC 프록시와 검증기를 만든다.
- (처리됨, #286 `633962e`) V2-P0-6 재검토 R1(낮음, main에도 있음): factory 실패 경로가 정지 여부를 상태 값으로만 판단해, 늦은 실패가 `Stopped`나 새 Start의 상태를 `Error`로 덮는다. run 실패의 `fail`도 `Stopping`을 덮는다. 수정 방법은 `v2-p0-6/review.md` 5.4에 있다. P0-3이 `instance.go`를 고친 뒤 작은 PR로 넣는다.
- (처리됨, #305 `82c256f`) `pkg/storage` goleak 도입 중 발견: `pebble.Open`이 실패하면 Pebble이 만든 디스크 상태 검사 파일시스템의 고루틴이 프로세스가 끝날 때까지 남는다. `NewPebbleStorage`가 래퍼를 직접 만들어 `opts.FS`로 넘기고, Open 실패 때와 `PebbleStorage.Close`에서 닫는다. 멀티체인에서 열기에 실패한 체인을 다시 시작할 때마다 고루틴이 하나씩 늘던 문제다.
- (처리됨, #307 `5d99d30`) `ChainInstance.Stop`이 ctx 만료로 Start의 끝을 기다리다 포기하면, 이미 `Indexer`를 넘겨받은 run 고루틴의 인덱서를 닫지 않았다. 이제 포기한 경로도 `Indexer`를 가져가 run이 끝난 뒤 닫는다. `TestStopTimedOutDuringStartTailClosesIndexer`가 고정하고, #303의 `stopIndexerBus` 우회는 뺐다.

- (처리됨, #440) P1-g1 특성화에서 발견(잠재 위험, 운영 코드에 쓰는 곳 없음): `chainAppConfig`가 설정을 얕게 복사한다(`cfg := *s.config`). `API.AllowedOrigins`, `TrustedProxies`, `Keys`, `KeyScopes`, `Notifications.OperatorLabels` 등은 전역 설정과 다른 체인이 같은 배열과 맵을 쓰고, `RPC.FallbackEndpoints`와 `Source.Feed`는 체인 항목과 같은 것을 쓴다. 한 체인이 이 값을 고치면 다른 체인에도 보인다. 깊은 복사나 읽기 전용 보장을 V2-P0-6의 후속으로 정한다.
- (처리됨, `v2-p1/plan-small-cleanups.md`) P1-e 후속: `ManagerConfig` 매핑 테스트가 `reflect`와 `unsafe`로 비공개 필드를 읽는다. `ManagerConfig`를 만드는 코드를 순수 함수로 빼면 `unsafe` 없이 시험할 수 있다.
- (처리됨, `v2-p3a/plan-repository-wiring.md`) P3A-13 후속: `AddressRepo.blocks`와 `ContractRepo.blocks`에는 조립된 `Store`가 인터페이스 값으로 들어간다. 블록 읽기가 `BlockRepo`와 `TxReceiptLogRepo`에 나뉘어 있어서다. 두 저장소를 묶는 작은 어댑터를 두면 저장소가 퍼사드를 거쳐 다른 저장소를 부르는 일이 없어진다.
- (처리됨, `v2-p3a/plan-repository-wiring.md`) P3A 마감 검증 후속: `knownTokens`와 `tokenFetcher` 필드가 아직 `Pool4Coordinator`에 있다. `TokenRepo`로 옮긴다(#327 리뷰 I1과 같은 항목). `TestStoreIsFacadeOnly`는 저장소 필드가 `*Store`를 들고 있는지 보지 않는다. 위 어댑터 작업과 함께 게이트를 보강한다(의견).
- (처리됨, D25) P3A 마감 검증 후속: 단계 4~13에는 `review-N.md`와 `validation-N.md`가 없다. 소급해 쓸지 `closing-validation.md`로 갈음할지 정한다.
- (처리됨, `v2-p1/plan-small-cleanups.md`) P1-g3 후속: `v2-p7/plan.md:57`이 옛 이름 `initAPINode`를 가리킨다. 지금은 `apiNodeSteps`와 `initChangeStream`이다. P7 구현 전에 고친다.
- (처리됨, `pkg/app/operations.go`의 `operations`) `App`의 운영 감시 필드 묶음(`opsMonitor`, `observation`, `ownObservation`, `rawObserver`, `haltMu`, `haltRun`과 `shutdown.statsDetach`)이 다섯 파일에 흩어져 있다. 다음 분해 후보다 (V2-P1 마감 검증).
- (처리됨, D20) `internal/constants/chain.go`의 `ChainConfig`와 `DefaultChainConfig`는 쓰는 곳이 없다. 지울 대상이다 (V2-P1 마감 검증). (처리됨, `v2-p1/plan-small-cleanups.md`) 같은 파일의 `ChainType`, `ConsensusType`과 그 상수, `DefaultQuorumNumerator`, `DefaultQuorumDenominator`, `DefaultBlockTime`도 패키지 밖에서 쓰는 곳이 없어 지웠다.
- (처리됨, #436. 0으로 맞췄다) WBFT 가스 팁이 빈 값(`0x80`)일 때 두 해석이 다르다. `ParseWBFTExtraBytes`는 `GasTip`을 0으로, `pkg/chains/capabilities/wbft`의 `GasTip`은 nil로 돌려준다. 옛 코드부터 그랬다(`v2-p2/review-c.md`). 의미를 맞출지 정한다.
- (처리됨, `v2-p0-2/progress-library-address.md`) 소스 검증 후속: 외부 라이브러리 자체를 검증하면 소스가 맞아도 불일치였다. 배포 코드에 든 라이브러리 자신의 주소를 컴파일 결과가 모르기 때문이다.
- (두 결함은 처리됨. 응답이 달라지는 변경은 [순서](roadmap.md)의 4번에서 버전 2에만 넣는다) P6-21에서 발견한 GraphQL 조회 결함([progress-21](v2-p6/progress-21.md)): `depositMintProposals`가 non-null `to`를 채우지 않고 필터를 생략하면 빈 목록을 준다. `sender` 없는 `userOperations`의 `offset`이 맞지 않는다. 둘은 고친다. UserOperation, 모듈, bundler, paymaster 목록의 `totalCount`가 페이지 개수인 것과 `logs`의 `topics`가 위치를 보지 않는 것은 응답이 달라지는 변경이라 새 버전에서 다룰지 따로 정한다.

## 겹쳐 쌓은 브랜치의 rebase 기준

아래 작업은 머지 전 브랜치 위에서 시작했다. 릴리스할 때 `git rebase --onto main <옛 기준>`으로 옮긴다.

| 작업 | 브랜치 | 옛 기준 | 기준 작업의 머지 |
| --- | --- | --- | --- |
| V2-P2-c | `refactor/wbft-capability` | `e83e57d` (P2-a, rebase 전) | #275 `875939b` |
| V2-P2-h2 | `fix/pre-byzantium-receipts` | `7459fa0` (P2-d) | #276 `1328a84` |
| V2-P2-f2a | `test/native-store-characterization` | `25ab81a` (P2-f1) | #279 `cc32c9d` |
