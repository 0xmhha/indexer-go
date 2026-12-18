# Refactoring v2 구현 작업 보드

기준 main `1d6f8eed13d281355dd34e40d5e2e8302b3f622b`. 상위 정본은
[설계서](../../../analysis/refactoring-v2-design.md)와
[검증서](../../../analysis/refactoring-v2-verification.md)다.

사용자가 정한 이번 범위는 다음과 같다(2026-12-18).

- 모든 Phase(0~8)의 구현 문서를 쓴다.
- 구현과 검증은 Phase 0, 1, 2, 3A까지만 한다.
- Phase 3B와 4~8은 문서를 사용자에게 검토받은 뒤 다음 차수에 구현한다.

## 작업 ID와 상태

| ID | 내용 | 문서 | 상태 |
| --- | --- | --- | --- |
| V2-P0-1 | 안전망 보강(goleak 8패키지, 전체 옵션 스키마 스냅샷, astgraph 기준선) | [v2-p0-1](v2-p0-1/plan.md) | READY |
| V2-P0-2 | Verifier/Compiler 보안 | [v2-p0-2](v2-p0-2/plan.md) | READY |
| V2-P0-3 | 인증·RBAC·SMTP·SSRF·로그 마스킹 | [v2-p0-3](v2-p0-3/plan.md) | READY |
| V2-P0-4 | GraphQL·JSON-RPC·WS DoS 가드 | [v2-p0-4](v2-p0-4/plan.md) | READY |
| V2-P0-5 | 수집 무결성·데이터 정합성 | [v2-p0-5](v2-p0-5/plan.md) | READY |
| V2-P0-6 | 동시성·종료·설정 버그 | [v2-p0-6](v2-p0-6/plan.md) | READY |
| V2-P1 | 데드코드 제거, App/Config 분해, AST 경계 게이트 | [v2-p1](v2-p1/plan.md) | READY |
| V2-P2 | Chain capability 추출, 멀티체인 격리 | [v2-p2](v2-p2/plan.md) | READY |
| V2-P3A | PostgreSQL Store 분해, 배치 조회(행위 보존) | [v2-p3a](v2-p3a/plan.md) | READY |
| V2-P3B | PostgreSQL 정규화, `pkg/query` (계약 변경) | [v2-p3b](v2-p3b/plan.md) | DOC (사용자 검토 대기, 구현은 다음 차수) |
| V2-P4 | 전파 우선 P2P, Go CL, `x/wbft`, `x/wemix` | [v2-p4](v2-p4/plan.md) | DOC (사용자 검토 대기, 구현은 다음 차수) |
| V2-P5 | Derived 3-Tier 파이프라인 | [v2-p5](v2-p5/plan.md) | DOC (사용자 검토 대기, 구현은 다음 차수) |
| V2-P6 | OpenRPC, 버전 API, DataLoader, 통합 WS | [v2-p6](v2-p6/plan.md) | DOC (사용자 검토 대기, 구현은 다음 차수) |
| V2-P7 | 이상 감지, AI Agent, MCP | [v2-p7](v2-p7/plan.md) | DOC (사용자 검토 대기, 구현은 다음 차수) |
| V2-P8 | Frontend 가이드, 종합 자격 | [v2-p8](v2-p8/plan.md) | DOC (사용자 검토 대기, 구현은 다음 차수) |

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

- 이 저장소(`indexer-go`)만 고친다. `~/Work/github/chain/*`은 읽기만 한다.
- `CLAUDE.md`, `AGENTS.md`, `CONTRIBUTING.md`의 계약을 지킨다. pool4·part2·API 예약1·일곱 logical writer, RPC5, 두 번의 EVM 실행, final canonical → generation fence → COMMIT → exact ACK, SQL 바인딩, HOLD(실제 노드·피어·배포·운영 GC·추가 성능 측정)를 바꾸지 않는다.
- 버그·보안 수정과 기능은 RED 테스트를 먼저 쓰고 실제로 실패하는 것을 확인한 뒤 고친다. 리팩토링은 Golden/Snapshot/PortTest 기댓값을 바꾸지 않는다.
- 새 동시성 코드는 새 케이스만 `-run`으로 지정한 `GOMAXPROCS=1 go test -race -count=200` 한 번을 통과한다. 패키지 전체 200회는 돌리지 않는다.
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
| V2-P0-3 | 스코프 없는 키의 기본 권한, 새 설정 키 `api.key_scopes`와 `api.enable_api_key_auth` | v2-p0-3/plan.md |
| V2-P0-5 | 커밋먼트 검증을 실제 노드 없이 머지할지, live RPC 시험을 사용자가 돌릴지 | v2-p0-5/plan.md |
| V2-P1 | D1 eventbus 설정 키, D2 App 필드 이동, D3 ChainConfig 정본, D4 안내문 | v2-p1/plan.md |
| V2-P2 | D5 KnownToken 키, D6 `fetchedBlock.geth`, D7 store 통합, D8 nativecfg, D9 영수증 형식, D10 StableNet effectiveGasPrice | v2-p2/plan.md |

## 실행 환경 제약

샌드박스 안에서는 Go 빌드 캐시와 모듈 캐시 lock에 쓸 수 없다. 문서 단계의 file:line은 코드 읽기로만 확인했고, RED 실패는 구현 단계에서 처음 증명한다.
