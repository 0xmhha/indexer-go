# indexer-go 차세대 아키텍처 리팩토링 계획 및 설계서 (v2)

> **문서 성격**: 본 문서는 `indexer-go`의 현재 구현(기준 `main` `208ff6b`, Go 1.26.8, 비테스트 Go 코드 약 168.6k LOC)과 대상 체인 저장소(`go-wemix`, `go-wbft`, `go-stablenet`)를 전수 감사한 결과를 바탕으로, 마틴 파울러(Martin Fowler)의 리팩토링 원칙과 DDD(Domain-Driven Design)·시큐어 코딩·원자적 프로그래밍(Atomic Programming) 관점에서 수립한 **리팩토링 계획 및 마스터 아키텍처 설계 정본**이다.
>
> - **대응 검증 문서**: 모든 단계의 안전망, RED→GREEN 수용 기준, 보안·동시성·성능·멀티체인 검증 매트릭스는 별도 문서 [차세대 리팩토링 검증 전략서](refactoring-v2-verification.md)에 정의한다.
> - **현행 계약 및 운영 경계**: 현재 구현 기준은 [아키텍처](../ARCHITECTURE.md), [세션 상태](../SESSION_STATE.md), [남은 작업](open-items.md)을 따른다. 본 설계서는 운영 HOLD(`OPS-01`~`OPS-06`, `PERF-01`)를 임의 해제하지 않으며, 다른 저장소를 수정하지 않는다.

---

## 목차

1. [요약 및 목표 아키텍처 비전](#1-요약-및-목표-아키텍처-비전)
2. [현행 시스템 전수 감사 결과 및 요구사항 갭 분석](#2-현행-시스템-전수-감사-결과-및-요구사항-갭-분석)
3. [마틴 파울러 코드 스멜 카탈로그 및 리팩토링 전략](#3-마틴-파울러-코드-스멜-카탈로그-및-리팩토링-전략)
4. [DDD Bounded Context 및 원자적 계층 아키텍처](#4-ddd-bounded-context-및-원자적-계층-아키텍처)
5. [핵심 서브시스템 아키텍처 설계](#5-핵심-서브시스템-아키텍처-설계)
   - [5.1 노드 블록 동기화 내재화 및 스토리지 바운딩](#51-노드-블록-동기화-내재화-및-스토리지-바운딩)
   - [5.2 멀티 EVM 체인 및 Go Consensus Layer 재사용 구조](#52-멀티-evm-체인-및-go-consensus-layer-재사용-구조)
   - [5.3 PostgreSQL 중심 관계형 스키마 및 모듈형 JOIN 쿼리 엔진](#53-postgresql-중심-관계형-스키마-및-모듈형-join-쿼리-엔진)
   - [5.4 블록 외 확장 가공(Derived Data) 3-Tier 파이프라인](#54-블록-외-확장-가공derived-data-3-tier-파이프라인)
   - [5.5 규격화 API·프로토콜 버전 호환·OpenRPC 1.3.2](#55-규격화-api프로토콜-버전-호환openrpc-132)
   - [5.6 Frontend 최적화 WebSocket 및 GraphQL 집계 엔진](#56-frontend-최적화-websocket-및-graphql-집계-엔진)
   - [5.7 AI Agent 확장 계층·온체인 이상 현상 감지·MCP 서버](#57-ai-agent-확장-계층온체인-이상-현상-감지mcp-서버)
   - [5.8 CISO 관점 시큐어 코딩 및 데이터 오염·조작 방어 가드](#58-ciso-관점-시큐어-코딩-및-데이터-오염조작-방어-가드)
   - [5.9 인지 심리학·UX 기반 Frontend 개발자 가이드 설계](#59-인지-심리학ux-기반-frontend-개발자-가이드-설계)
6. [불변 아키텍처 계약 (Non-Negotiable Invariants)](#6-불변-아키텍처-계약-non-negotiable-invariants)
7. [단계별 리팩토링 실행 로드맵 (Strangler Fig / Branch by Abstraction)](#7-단계별-리팩토링-실행-로드맵-strangler-fig--branch-by-abstraction)
8. [설계-검증 추적 매트릭스](#8-설계-검증-추적-매트릭스)

---

## 1. 요약 및 목표 아키텍처 비전

`indexer-go`는 1차 리팩토링([R0~R6 계획](refactoring-plan.md))과 실행 수집(E1~E6, Arc N0~N6, MON-01~03)을 거치며 단일 writer 원자적 커밋, 128블록 reorg undo, transactional outbox, PostgreSQL 어댑터, ETH/68 window/capture 파이프라인이라는 탄탄한 기반을 확보했다.

그러나 **탐색기(Explorer/Scan)용 고성능 멀티체인·관계형·실시간·AI-Ready 인덱서**라는 차세대 요구사항을 기준으로 코드베이스를 정밀 감사한 결과, 네 가지 구조적 한계가 확인되었다.

1. **수집 계층의 Pull 한계와 체인 파편화**: `pkg/chainfeed/ethpeer`는 정적 순차 폴러(`Amount=1`, `PollInterval=100ms`, `MaxMessage=10 MiB`)다. 전파 메시지(`NewBlock`/`NewBlockHashes`)는 "검증되지 않은 페이로드를 받지 않는다"는 의도로 버린다(`peer.go:276-281` 주석). 이 동작은 결함이 아니라, "전파 시점 수신" 요구에 비해 빠진 기능이다. 또한 이 폴러는 헤더 해시를 Ethereum `keccak256`으로 고정해 WBFT(`go-stablenet`, `go-wbft`)와 WEMIX(`go-wemix`, 프로토콜 `"mir"`, `15 MiB` 상한)를 수신할 수 없다. Go 기반 Ethereum Consensus Layer(Beacon/SSZ/BlobSidecar/LightClient)는 전무하다.
2. **PostgreSQL의 "원격 PebbleDB화" 및 이원화(Split-Brain)**: 마이그레이션 `0001`~`0012`는 핵심 블록·트랜잭션·영수증 수치를 RLP `bytea`에, 14개 이상 기능 테이블을 JSON `bytea`에, 모든 StableNet 고유 데이터(WBFT·FeeDelegation·SystemContracts)를 `kv(key, value)` 테이블에 가두어 SQL `JOIN`/집계를 막고 있다. 반면 `0014`~`0025`(E1 실행 수집)는 파티션·FK·`CHECK`를 갖춘 정규화 스키마로 이원화되어 있으며, 조회 계층은 10,000블록 메모리 스캔과 N+1 루프에 묶여 있다.
3. **API/스트리밍/확장 계층의 파편화와 AI·MCP 부재**: OpenRPC(`rpc.discover`)와 API 버전 관리가 전무하고, JSON-RPC는 3가지 충돌하는 파라미터 규약을 혼용하며, GraphQL은 DataLoader 부재·`Transaction.receipt` 미구현·DB 스냅샷 점유 중 외부 RPC 호출·프론트엔드 27/137건 불일치 문제를 안고 있다. WebSocket은 3개 경로(`/graphql/ws`, `/v1/subscriptions/stream`, 좀비 `/ws`)로 분열되어 있고, LLM AI Agent·이상 감지·MCP는 0% 구현 상태다.
4. **즉시 조치가 필요한 치명적 보안·정합성·동시성 결함**: 93% 유사도 퍼지 바이트코드 검증 우회, 무결성 해시 없는 `solc` 바이너리 자동 다운로드, 미인증 `setContractABI`/`verifyContract`, SMTP CRLF 헤더 인젝션, GraphQL Fragment DAG 지수 CPU DoS($2^{30}$), 무제한 `eth_getLogs` OOM 및 8비트 필터 ID 충돌, JSON-RPC 수집 시 헤더 commitment(`TxRoot`/`ReceiptRoot`/`Bloom`) 미검증, `GetWBFTBlockExtraByHash`의 PostgreSQL 상시 실패, `App` 종료 레이스 등이 실제 코드에서 확인되었다.

본 설계는 마틴 파울러의 **Two Hats 원칙(리팩토링과 기능 추가의 엄격한 분리)**, **안전망 우선(Characterization Test First)**, **Strangler Fig / Branch by Abstraction** 패턴을 적용하여, 기존 불변 계약(`pool4`/`part2`/`API 예약1`/`7 logical writers`/`RPC5`/`canonical→generation fence→COMMIT→exact ACK`)을 지키면서 시스템을 단계(Phase 0~Phase 8, Phase 3은 3A/3B로 분리)별로 진화시킨다.

단계는 성격에 따라 셋으로 나눈다([§7](#7-단계별-리팩토링-실행-로드맵-strangler-fig--branch-by-abstraction)).

- **결함 수정**: Phase 0. 각 항목을 RED→GREEN으로 고친다.
- **행위 보존 리팩토링**: Phase 1, 2, 3A. 외부 관찰 동작과 저장 형식을 바꾸지 않는다.
- **계약 변경·신규 기능**: Phase 3B, 4~8. 저장 형식, 기본 동작, 공개 API를 바꾸거나 새 기능을 더한다. 이 문서는 이 단계들의 마스터 로드맵이며 상세 설계가 아니다. 착수 전에 기능별 상세 설계서(plan + checklist)를 따로 작성해 합의한다.

```mermaid
flowchart TD
    subgraph Ingest["1. Embedded Sync and Ingestion Context"]
        P2P["Propagation-First P2P Sync (eth/68-69, mir)"]
        CL["Go Consensus Layer Sync (Beacon API, SSE, GossipSub, SSZ)"]
        RPC["Budgeted RPC5 Fallback and Replay"]
        WIN["Bounded Raw Window (24h Quota, DB-Fenced GC)"]
        EXEC["Bounded Execution Replay (Max 2 EVMs, EXR1)"]
    end

    subgraph Cap["2. Composable Chain Capabilities Context"]
        FD["Capability: FeeDelegation (0x16)"]
        WBFT["Capability: WBFT (BLS, Epoch, Seal)"]
        WEMIX["Capability: WemixHeader (4 RLP Fields)"]
        CLCAP["Capability: ConsensusLayer (Slot, BlobSidecar)"]
        GOV["Capability: Declarative Governance"]
    end

    subgraph Core["3. Relational Storage and Query Context (PostgreSQL-First)"]
        UOW["Single Writer UoW and 7 Execution Writers (Pool4/Part2)"]
        PG["Normalized Partitioned Core + Capability Extension Tables"]
        QENG["Safe Relational Query AST and Composable JOIN Engine"]
    end

    subgraph Derived["4. Derived Processing and Intelligence Context"]
        T1["Tier 1: In-Tx Deterministic Features (ArtifactBag)"]
        T2["Tier 2: Typed Relational Declared Tables"]
        T3["Tier 3: Async Projections (Outbox Signal / Opt-in LISTEN)"]
        ANOM["On-Chain Anomaly Engine (Rules, EWMA/Z-Score, Evidence)"]
    end

    subgraph Delivery["5. API, Streaming and Agent Delivery Context"]
        ORPC["Versioned JSON-RPC (v1/v2) + OpenRPC 1.3.2"]
        GQL["GraphQL Aggregator + Per-Request DataLoader"]
        WS["Unified Streaming Engine (Inverted Index, Batch, Resync)"]
        MCP["Read-Only AI Agent Plane and MCP Server (HTTP/SSE, stdio)"]
    end

    P2P --> WIN
    CL --> WIN
    RPC --> UOW
    WIN --> EXEC
    EXEC --> UOW
    Cap --> P2P
    Cap --> CL
    Cap --> UOW
    UOW --> T1
    T1 --> PG
    T2 --> PG
    PG --> T3
    T3 --> ANOM
    ANOM --> PG
    PG --> QENG
    QENG --> ORPC
    QENG --> GQL
    QENG --> MCP
    PG --> WS
```

---

## 2. 현행 시스템 전수 감사 결과 및 요구사항 갭 분석

### 2.1 대상 체인 프로토콜·데이터 구조 비교 (실측 기준)

`indexer-go`와 로컬 대상 체인 저장소(`go-wemix`, `go-wbft`, `go-stablenet`) 및 표준 `go-ethereum`/Go CL의 실제 구조를 직접 대조한 결과는 다음과 같다.

| 차원 | `go-wemix` | `go-wbft` | `go-stablenet` | `go-ethereum` + Go CL | 현행 `indexer-go` 지원 현황 |
|---|---|---|---|---|---|
| **P2P 프로토콜** | `"mir"` (alias `"eth"`), v65/66/68 (len 23/23/17), **15 MiB** | `"eth"` v68 (len 17), **15 MiB** | `"eth"` v68 (len 17), **15 MiB** | `"eth"` v68/69 + CL libp2p/Beacon REST/SSE | `"eth"` v68 고정, **10 MiB** 상한(`ethpeer/peer.go:32`), `"mir"`·v69·CL 미지원 |
| **블록 전파 수신** | `NewBlock(7)` / `NewBlockHashes(1)` | `NewBlock(7)` / `NewBlockHashes(1)` | `NewBlock(7)` / `NewBlockHashes(1)` | `NewBlock` + CL `head`/`blob_sidecar` SSE | `peer.go:276-281`에서 전파 메시지 전량 `Discard()` (미검증 페이로드를 받지 않는 의도된 설계, 전파 수신 요구 대비 갭) |
| **Header 확장 필드** | `BaseFee` 이후 `Fees`, `Rewards`, `MinerNodeId`, `MinerNodeSig` (4개) | **WEMIX 4개 + Cancun 4개** (`WithdrawalsHash`, `BlobGasUsed`, `ExcessBlobGas`, `ParentBeaconRoot`) | Cancun 4개 (WEMIX 4개 없음) + WBFT `Extra` (Anzeon `gasTip`) | Cancun/Prague/Fulu + EIP-7843/7928 | StableNet·Generic EVM만 존재. WEMIX 4개 필드·하이브리드 헤더 미지원 |
| **Header Hash 규칙** | 표준 RLP Keccak256 | WPoA→WBFT 전환 (WBFT 구간 seal 제외 해시) | WBFT seal 제외 해시 (`x/stablenet/header.go:34-47`) | 표준 RLP Keccak256 (EIP-7843/7928 포함) | `ethpeer/peer.go:391,429`가 `crypto.Keccak256Hash` 하드코딩 → WBFT P2P 불가 |
| **Tx 타입** | Legacy(0), 2930(1), 1559(2), **FeeDelegate `0x16`** | 0, 1, 2, Blob(3), SetCode(4), **FeeDelegate `0x16`** | 0, 1, 2, Blob(3), SetCode(4), **FeeDelegate `0x16`** | 0, 1, 2, 3, 4 | `0x16`이 `x/stablenet` 내부에 격리. 세 체인의 `0x16` 와이어 RLP와 fee payer 서명 해시는 동일(아래 주). 같은 타입을 두 번 등록하면 panic(`pkg/chains/feedelegation.go:46-49`)하지만 공유 패키지가 한 번 등록하면 충돌하지 않음 |
| **State Account 확장** | 표준 4필드 | 표준 4필드 | **`state_account_extra.go` (`Extra`)** | 표준 4필드 | `0014_execution.sql:46`에 `extra` 존재 |
| **합의 계층** | SPoA (`wemix/`, `clique`) | **`wpoa`/`wemix` → `wbft` 마이그레이션** (BLS `WBFTAggregatedSeal`) | `wbft` (BLS `WBFTAggregatedSeal`, `Diligence`) | PoS Beacon Chain (Slot/Epoch/Attestation/SyncCommittee/BlobSidecar) | WBFT가 `x/stablenet`에 종속 (`coupling_test.go:89`로 교차 import 금지). CL 전무 |
| **시스템/거버넌스 컨트랙트** | `wemix/governance-contract` | `wemixgov/` (`governance-contract`, `governance-wbft`) | `systemcontracts/` (`coin_adapter`, `gov_*`) | EIP-4788/2935/7002/7251 시스템 컨트랙트 | StableNet 전용 수기 파서·RLP 코덱·`kv` 저장 (`x/stablenet/systemcontracts/`, 5,400+ LOC) |

**`0x16` FeeDelegation 비교 (확인 기준 `go-wemix d49aebda8`, `go-wbft 65663d65f`, `go-stablenet 996e7901b`)**:

- 세 저장소 모두 `FeeDelegateDynamicFeeTx{SenderTx DynamicFeeTx; FeePayer *common.Address; FV, FR, FS *big.Int}`로 필드 순서가 같다(`go-wemix core/types/feedelegate_dynamic_fee_tx.go:25-31`, `go-wbft`/`go-stablenet core/types/tx_fee_delegation.go:27-33`).
- fee payer 서명 해시는 세 저장소 모두 `prefixedRlpHash(0x16, [[chainId, nonce, tipCap, feeCap, gas, to, value, data, accessList, V, R, S], feePayer])`다(`go-wemix transaction_signing.go:282-302`, `go-wbft`/`go-stablenet tx_fee_delegation.go:159-179`).
- `effectiveGasPrice`(`tx_fee_delegation.go:135`)는 `baseFee == nil`일 때 `go-wbft`가 `GasFeeCap`, `go-stablenet`이 `min(tipCap, feeCap)`을 돌려준다. 그러나 2026-12-18에 정정한다. StableNet 노드(4d17eea018c8)는 Anzeon 영수증에서 이 함수를 쓰지 않는다. 메시지 가격은 `baseFee == nil`이면 `gasPrice()`, 곧 `GasFeeCap`이다(`core/types/tx_fee_delegation.go:124`, `core/state_transition.go:177`, `:190-192`, `core/state_processor.go:157-158`, `core/types/receipt.go:406-409`). `min` 규칙은 비 Anzeon 분기에서만 쓰인다(`receipt.go:396-397`). 그래서 두 체인의 결과는 같고, 인덱서의 `GasFeeCap` 규칙이 맞다.

### 2.2 요구사항 대비 현행 갭(Gap) 매트릭스

| 요구사항 영역 | 현행 상태 (코드 근거) | 심각도 | 리팩토링 목표 |
|---|---|---|---|
| **전파 시점 동기화 & 스토리지 바운딩** | `ethpeer`는 100ms 순차 1블록 풀러(`peer.go:527-578`), `MaxMessage=10 MiB`, 전파 메시지는 의도적으로 폐기(미검증 페이로드 비수용). `pkg/window`·`nativestore`는 바운딩 기반 확보 | **치명** | 전파 우선(`NewBlock`/`NewBlockHashes`) + 배치 풀러 + 체인별 `HeaderHasher`/프로토콜 어댑터 + 바운딩된 window/COW 통합 |
| **멀티 EVM + Go CL 재사용** | `TestOnlyProductsImportChains`로 `x/stablenet`의 WBFT/`0x16` 재사용 불가. `known_tokens.go`가 주소만 키로 써서 멀티체인 간 메타데이터가 섞일 수 있음. Go CL 전무 | **치명** | `pkg/chains/capabilities/{feedelegation,wbft,wemixheader,consensuslayer,governance}` 추출(공유 `0x16`은 단일 등록), KnownToken `(ChainID, Address)` 격리, 희소 슬롯(Sparse Slot) 모델 도입 |
| **PostgreSQL 관계형화 & JOIN 모듈** | `0001`~`0012` RLP/JSON `bytea` + `kv` 덤프, `0014`~`0025`와 이중 스키마. `GetTransactions` N+1(`postgres/blocks.go:250`), 10,000블록 Go 스캔(`unbounded_queries.go`), 체인 마이그레이션 훅 없음 | **치명** | 코어 정규화 + 네임스페이스 마이그레이션 레지스트리 + 체인 Capability 확장 테이블(FK) + 타입 안전 `pkg/query` JOIN AST 엔진 |
| **규격화 API · 버전 호환 · OpenRPC** | OpenRPC 0건, 표준 `eth_*` 7/77개, 파라미터 규약 3종 혼재, 버전 협상 부재, `GET /version` `"1.0.0"` 하드코딩 | **높음** | 메타데이터 기반 `MethodSpec[Req,Res]` 레지스트리, 자동 생성 OpenRPC 1.3.2(`rpc.discover`), v1 호환 어댑터 + v2 표준 프로토콜 |
| **블록 외 확장 가공(Derived)** | 3개 비통합 파이프라인(`feature`, `declared` EAV, `projection` 50ms 폴링), `agg`의 mid-tx DB 재조회, `BytecodeSize=20` 버그, `token_holders` 미연결 | **높음** | 3-Tier 통합(인메모리 `ArtifactBag` + 실테이블 `declared` v2 + Outbox 커밋 신호/opt-in `LISTEN` 비동기 프로젝션) |
| **AI Agent · 이상 감지 · MCP** | 0% 구현 (`mcp`/`llm`/`agent` 0건). `internal/notifications`는 단건 무상태 CEL만 지원 | **높음** | 읽기 전용 AI/분석 플레인(`pkg/anomaly`, `pkg/ai`, `pkg/mcp`), 스트림/윈도우 이상 감지기, MCP HTTP/SSE·stdio 서버, 프롬프트 인젝션 격리 |
| **Frontend WebSocket · GraphQL** | WS 3중 분열(좀비 `/ws`, 문자열 검색 `/graphql/ws`, readLimit 누락 `/v1/subscriptions/stream`), O(N) 선형 매칭, GraphQL DataLoader 부재, `Transaction.receipt` null, 26/137 프론트 불일치 | **높음** | `/ws` 폐기, 역색인·마이크로배칭·커밋 신호(인메모리/폴링/opt-in `LISTEN`)·AST 구독 통합 WS, 요청 스코프 DataLoader, DB 스냅샷 밖 RPC 분리, 27건 호환 해소 |
| **시큐어 코딩 & 데이터 오염 방어** | 93% 퍼지 검증, 무해시 `solc` 다운로드, 미인증 ABI/검증 쓰기, SMTP CRLF, GraphQL $2^{30}$ Fragment Bomb, `eth_getLogs` OOM, RPC 영수증/로그 commitment 미검증 등 13건 | **치명** | P0 보안 핫픽스 + RBAC 스코프 + 전 수집 경로 암호학적 commitment 검증 + 정적 SQLi AST 가드 + 웹소켓 티켓 인증 |
| **원자적 모듈화 & 동시성 안전** | `App`(1,570L), `Config`(1,827L), `postgres.Store`(306메서드/62파일), `graphql/types.go`(1,704L), `eventbus`(4,878L dead), `start.go` 종료 레이스, `multichain` 데이터 레이스 | **높음** | God Object 해체, 4.9k+ 데드코드 제거, 블로킹 전송 중 락 보유·데이터 레이스 제거, 전 패키지 `goleak` + `astgraph` CI 게이트 |
| **Frontend 개발자 가이드** | 한/영 혼재, Go 소스 직접 열람 강요, REST/RPC/WS 스키마 누락, 26건 중 4건만 안내, WS `?api_key=` 모순 | **중간** | Diátaxis 4분면 가이드 + OpenRPC/GraphQL SDL/OpenAPI/AsyncAPI 자동 산출 + TypeScript 재동기화/Reorg 레시피 |

### 2.3 감사 중 발견된 즉시 수정 대상 실버그 (Phase 0 대상)

리팩토링 착수 전 Characterization Test로 고정하고 우선 수정해야 할 실제 코드 결함이다.

1. **[보안-치명]** `internal/verifier/verifier.go:258-261,305-320`: 93% 바이트코드 유사도 폴백 및 미인증 `verifyContract` 덮어쓰기.
2. **[보안-치명]** `internal/compiler/solc.go:465-524`: SHA-256 검증/원자적 rename/크기 제한 없는 `solc` 자동 다운로드; `verifier.go:164`의 `MaxCompilationTime` 우회; `etherscan/handler.go:175-194`의 무제한 `h.jobs` 누수.
3. **[보안-치명]** `pkg/api/jsonrpc/methods.go:99,115-119,194-199`: `setContractABI`/`deleteContractABI` 및 GraphQL `registerContract`/`unregisterContract` 미인증 쓰기; `api.Config.EnableAPIKeyAuth` 설정 미연결.
4. **[보안-치명]** `internal/notifications/email.go:131-142,282-305,329-340`: SMTP CRLF 헤더/MIME 인젝션 및 타임아웃 없는 `tls.Dial`.
5. **[보안-높음]** `pkg/api/graphql/limits.go:70-102` & `request.go:88-100`: 비메모이제이션 Fragment DAG $2^{30}$ CPU DoS, `/graphql` 바디 크기 제한(`MaxBytesReader`) 부재, 기본 `pageSize=1` 복잡도 과소계산.
6. **[보안-높음]** `pkg/api/jsonrpc/methods_logs.go:68-145`, `server.go:105-161`, `filter_manager.go:283-289`: `eth_getLogs` 무제한 스캔 OOM, 배치 100배 rate-limit 우회, 8비트 `byte(id)` 필터 충돌 및 하이재킹.
7. **[정합성-높음]** `x/stablenet/consensus/store.go:99-112`: `GetWBFTBlockExtraByHash`가 PebbleDB 내부 키 `storage.BlockHashIndexKey`를 조회해 PostgreSQL에서 상시 `ErrNotFound` 반환.
8. **[정합성-높음]** `internal/features/address/address.go:81`: `BytecodeSize: len(contract.Bytes())`가 컨트랙트 바이트코드 대신 주소 길이 `20`을 영구 기록.
9. **[정합성-높음]** `pkg/chains/evm/evm.go:157-295,307` & `pkg/source/rpc/rpc.go:240-250`: JSON-RPC 수집 시 `TxRoot`/`ReceiptRoot`/`Bloom`/`GasUsed` 미검증 및 `h.Number == nil` 패닉.
10. **[정합성-높음]** `x/stablenet/systemcontracts/codec.go:226-297,467,587`: 가변 길이 필드 이후 잔여 길이 미검사 슬라이스 경계 패닉·`uint64→int` 오버플로.
11. **[동시성-높음]** `pkg/app/start.go:87-101` (`Shutdown` vs `Run` 레이스), `pkg/app/app.go:1478-1483` (`closeAfterFailedStart` 역순 종료 및 리소스 누수), `internal/multichain/instance.go:79,86,122,234,300` (`cancelFunc` 데이터 레이스·`Start`/`Stop` TOCTOU 좀비·`trackMetrics` 비추적 고루틴), `pkg/fetch/writer.go:85-103` (큐가 가득 차면 `w.mu`를 잡은 채 전송을 기다려 동시 `do()`/`close()`가 지연됨. `ctx.Done()`과 `inWriterKey` 재진입 방지가 있어 영구 교착 경로는 없음), `pkg/api/jsonrpc/filter_manager.go:133-142` (`*Filter` 데이터 레이스), `pkg/api/server.go:477-517` (`gqlSubServer.stopEngine()` 미호출).
12. **[동작-중간]** `pkg/app/app.go:965-971` + `pkg/api/config.go:182` (`RoleIngest` `HealthOnly` 시 `Validate` 실패), `cmd/cli/commands.go:129-134` (기본 JSON 로그 포맷에서 `log.level` 무시), `internal/config/config.go:1805-1808` (`UnsupportedSettings`에서 `source.node_feed_socket` 누락), `internal/multichain/config.go:104-107` (값 복사 루프로 기본값 변이 유실), `pkg/api/graphql/types.go:330-332` (`Transaction.receipt` resolver 누락), `pkg/api/graphql/execution_snapshot.go:45-59` (DB 스냅샷 점유 중 외부 RPC 호출).

---

## 3. 마틴 파울러 코드 스멜 카탈로그 및 리팩토링 전략

마틴 파울러의 *Refactoring (2nd Edition)* 원칙에 따라, **코드 스멜(Smell) → 카탈로그 기법(Refactoring) → 대상 위치 → 안전성 보존 메커니즘**을 1:1로 매핑한다.

### 3.1 핵심 원칙 (Martin Fowler's Rules of Engagement)

1. **Two Hats (두 개의 모자)**: 리팩토링 PR/커밋은 외부 관찰 가능 동작을 절대 바꾸지 않는다. 새 기능(OpenRPC, MCP, Go CL, 이상 감지)은 구조 리팩토링으로 **확장 이음매(Seam)**를 만든 뒤 별도 PR/커밋에서 얹는다.
2. **Make the Change Easy, Then Make the Easy Change**: 예컨대 `go-wbft`와 `go-wemix`를 바로 추가하지 않고, 먼저 `x/stablenet`에서 WBFT·FeeDelegation을 `pkg/chains/capabilities`로 추출(행위 보존)한 뒤 새 체인 프로필을 플러그인처럼 추가한다.
3. **Self-Testing Code & Small Steps**: 모든 리팩토링 전에 Characterization Test·Golden Snapshot·Port Contract로 안전망을 고정하고, 매 마이크로 스텝마다 컴파일 + 단위/계약 테스트를 통과시킨다.
4. **Branch by Abstraction & Strangler Fig**: `postgres.Store`(306메서드), `graphql/types.go`(1,704L), `ethpeer`(752L), `config.go`(1,827L) 같은 대형 컴포넌트를 빅뱅 재작성하지 않고, 추상 인터페이스 뒤에 신구 구현을 공존시키며 소비자를 하나씩 전환한 뒤 구 구현을 제거한다.

### 3.2 코드 스멜 → 리팩토링 기법 매핑표

| 코드 스멜 (Fowler) | 실측 증거 (`file:line` / 규모) | 적용할 파울러 리팩토링 기법 | 목표 구조 |
|---|---|---|---|
| **Large Class (God Object)** | `postgres.Store`(306메서드/62파일), `PebbleStorage`(261메서드/41파일), `pkg/app/app.go`(1,570L, 30+필드), `internal/config/config.go`(1,827L), `pkg/api/graphql/types.go`(1,704L), `subscription.go`(1,356L), `notifications/service.go`(1,252L) | **Extract Class**, **Split Phase**, **Extract Subclass / Strategy** | Aggregate별 Repository 분리(`TxManager` 공유), 토폴로지별 `AppRuntime` 조합(`IngestRuntime`/`APIRuntime`/`MultiChainRuntime`), 도메인별 Config/GraphQL 모듈 분할 |
| **Long Function** | `LoadFromEnv`(487L), `buildRPCProxyQueries`(260L), `compact`(254L/239L), `initManagedFeed`(223L), `resolveAddressOverview`(219L), `PipelineTasks`(216L), `indexAcquired`(199L), `serveConn`(188L), `handleSubscribe`(185L) | **Extract Function**, **Replace Temp with Query**, **Decompose Conditional**, **Split Loop** | 함수 50라인 이하 목표, 선언적 env 바인딩 테이블, 단계별 순수 파이프라인 함수 분해 |
| **Duplicated Code** | `x/arc/nativestore`(1,622L) vs `x/stablenet/executor/nodestore`(1,183L); WBFT RLP 4중 복제; RLP list splitter 3중 복제; `systemcontracts/codec.go`(676L); `methods_logs.go` vs `methods_filter.go`; GraphQL vs JSON-RPC 매퍼·ABI 로더 | **Pull Up Method / Extract Module**, **Slide Statements**, **Parameterize Function**, **Form Template Method** | `execwire/cowstore`, `pkg/chains/capabilities/{wbft,feedelegation,governance}`, 공용 `pkg/api/dto` 매퍼 및 단일 `ABIRegistry` |
| **Divergent Change** | `postgres/store.go`·`historical.go`가 `executionMode` 분기로 오염; `pkg/app/app.go`가 5개 실행 모드를 한 구조체에서 분기 | **Split Phase**, **Move Function**, **Replace Conditional with Polymorphism** | 실행 모드별 `ModeStrategy` / `StateAuthority` 전략 분리, 공통 `App`은 수명주기 오케스트레이터 역할만 유지 |
| **Shotgun Surgery** | 도메인 추가 시 8~10개 파일 동시 수정(`port`→`schema`→`pebble`→`migrations`→`postgres`→`feature`→`graphql`→`jsonrpc`→`server`/`chains.go`) | **Move Function / Move Field**, **Combine Functions into Class**, **Inline Class** | 수직 슬라이스 도메인 모듈(스키마 마이그레이션 + 리포지토리 + QueryCatalog + API/OpenRPC 디스크립터 자가 등록) |
| **Switch Statements** | `jsonrpc/methods.go:120-253`(60 분기), `graphql/subscription.go:610-649,802-917`, `projection/summary.go:24-48` | **Replace Conditional with Polymorphism**, **Introduce Strategy Registry** | 메타데이터 내장 `MethodSpec` 레지스트리, 토픽 코덱 레지스트리, 확장 가능한 `ProjectionRegistry` |
| **Feature Envy & Insider Trading** | `x/stablenet/consensus/store.go:100`(`BlockHashIndexKey` 직접 참조), `postgres/records.go:55`(`s.saveDex`), `graphql/unbounded_queries.go:102`(feature state 직접 검사), `records.go:188`(`attached sync.Map`) | **Move Function**, **Hide Delegate**, **Remove Middle Man**, **Encapsulate Variable** | 포트 메서드로 캡슐화, QueryPlanner를 저장 계층으로 이동, 명시적 생성자 DI(전역 `sync.Map` 제거) |
| **Primitive Obsession** | 18개 테이블의 JSON-in-`bytea`, `meta` 8바이트 big-endian 카운터, 초/나노초 혼재 `bigint` 타임스탬프, GraphQL 스칼라 4종=`String`, `subscription.go` `containsHelper` 문자열 검색, `string`/`uint64`/`*big.Int` 혼용 `ChainID` | **Replace Primitive with Object**, **Replace Type Code with Subclasses** | 정규화 컬럼+`jsonb`, 통일된 `timestamptz`, 값 객체(`ChainID`, `BlockHeight`, `Slot`, `Cursor`, `HexQuantity`), 실제 GraphQL AST 파싱 |
| **Refused Bequest** | `postgres.Store.Compact`(빈 no-op), `postgres.Store.SetBlockTimestamp`(no-op), `dex.orderbook`(핸들러 없는 `Feature`), `CommitWorker`의 블랙리스트 | **Push Down Method**, **Replace Subclass with Delegate**, **Interface Segregation** | Pebble 전용 `Compactor` 분리, `Feature`와 `APIService` 계약 분리 |
| **Dead Code & Speculative Generality** | `internal/eventbus`(4,878L), `pkg/api/health.go`(`HealthChecker`), `internal/api/websocket`(`/ws` hub), `jsonrpc/pending_pool.go`, `schema.graphql`(3,772L), `gqlgen`, `config.go` 미연결 설정 250L, `processBlockMetadata` | **Remove Dead Code**, **Collapse Hierarchy** | 미사용 의존성(`go-redis`, `kafka-go`, `gqlgen`) 및 9,000+ LOC 데드코드 안전 제거 |
| **Data Clumps** | `(fromBlock, toBlock, limit, offset)`, `(height, generation, hash, parent, digest)`, `config.ChainConfig` ↔ `multichain.ChainConfig` 20필드 복사 | **Introduce Parameter Object**, **Preserve Whole Object** | `BlockRange`, `PageSpec`, `BlockCommitRef`, 단일 정규 `ChainSpec` |

---

## 4. DDD Bounded Context 및 원자적 계층 아키텍처

### 4.1 6개 Bounded Context와 의존성 규칙

모든 패키지는 6개의 명시적 Bounded Context와 **단방향 의존 DAG**를 따른다. 위반 시 CI의 `tools/astgraph` 정책 검사 및 `coupling_test.go`가 빌드를 실패시킨다.

| Bounded Context | 핵심 Aggregate / 책임 | 패키지 경계 | 허용 의존 방향 |
|---|---|---|---|
| **1. Core Domain Kernel** | 체인 중립 엔티티(`Block`, `Tx`, `Receipt`, `Log`, `Slot`, `BlobSidecar`), 값 객체(`ChainID`, `Cursor`, `BlockRange`), 최소화된 도메인 포트 | `pkg/core/model`, `pkg/core/value`, `pkg/core/port` | 표준 라이브러리 + 최소 암호/해시 타입만 (구현체 import 0건) |
| **2. Chain Capabilities & Profiles** | 재사용 가능한 체인 능력(`feedelegation`, `wbft`, `wemixheader`, `consensuslayer`, `governance`)과 체인별 조립 프로필(`x/{ethereum,stablenet,wbft,wemix,arc}`) | `pkg/chains`, `pkg/chains/capabilities/*`, `x/<chain>` | Context 1만 의존 (`x/<chain>` 간 상호 import 금지, 공유 능력은 `capabilities/`에 위치) |
| **3. Ingestion & Sync** | 전파 우선 P2P 동기화, Go CL 동기화, 바운딩된 Raw Window/Capture/GC, 단일 Writer 파이프라인, Execution Replay 수신 | `pkg/syncnet`, `pkg/source`, `pkg/window`, `pkg/capture`, `pkg/fetch`, `pkg/execution`, `execwire` | Context 1, 2(인터페이스) 의존 |
| **4. Relational Persistence & Query** | PostgreSQL 정규화 스키마, 네임스페이스 마이그레이션, `Pool4Coordinator`/`TxManager`, Aggregate Repository, 타입 안전 `QuerySpec` JOIN 엔진, (보조) Pebble 어댑터 | `pkg/storage/postgres`, `pkg/query`, `pkg/storage/pebble` | Context 1, 2(확장 메타데이터) 의존 |
| **5. Derived Processing & Intelligence** | Tier-1 인트랜잭션 Feature(`ArtifactBag`), Tier-2 실테이블 `declared`, Tier-3 비동기 `projection`, 온체인 이상 감지(`anomaly`), 알림(`notifications`) | `pkg/feature`, `pkg/declared`, `pkg/projection`, `pkg/anomaly`, `internal/notifications` | Context 1, 4(포트/QuerySpec) 의존 |
| **6. Delivery, Streaming & App Assembly** | OpenRPC/JSON-RPC(v1/v2), GraphQL+DataLoader, 통합 WebSocket 스트림, REST, Read-Only AI/MCP 서버, 역할별 `AppRuntime`, Config, OpsGuard | `pkg/api/*`, `pkg/stream`, `pkg/mcp`, `pkg/ai`, `pkg/app`, `internal/config`, `internal/opsguard`, `cmd/*` | 하위 Context 조합 (`cmd/*`와 `pkg/app`만 구현 어댑터 조립) |

### 4.2 원자적 프로그래밍(Atomic Programming) 구현 패턴 규약

코드의 가독성, 유지보수성, 동시성 안전성을 보장하기 위해 전 모듈에 아래 6대 원자적 프로그래밍 패턴을 강제한다.

1. **원자적 함수 단위 (Atomic Pure Units)**: 디코딩·검증·회계 계산·쿼리 AST 컴파일·이상 점수 계산은 부수효과 없는 순수 함수로 분리한다. 파일당 300~400라인, 함수당 50라인은 코드 리뷰 권장 가이드라인이며 머지 게이트가 아니다. 줄 수는 응집도나 행위를 보장하지 않기 때문이다. `golangci-lint`의 `funlen`/`cyclop`을 신규·리팩토링 패키지에 점진 적용한다.
2. **단일 소유권 액터 & 락-프리 읽기(RCU)**:
   - 상태 변이는 단일 고루틴 액터(`pkg/fetch/writer.go`, `pkg/stream/Engine`, `orderbook.Actor`)가 독점 소유한다.
   - 락을 잡은 상태에서 블로킹 채널 전송·네트워크 I/O·SQL 실행을 **절대 금지**한다(`writer.go:85-103`의 락 보유 지연 수정 포함).
   - 고빈도 읽기 구조(구독 역색인, 호가창 스냅샷, 활성 체인 라우트, OpenRPC 문서)는 `atomic.Pointer[ImmutableSnapshot]` RCU(Read-Copy-Update)로 락 경합을 0으로 만든다.
3. **명시적 Unit-of-Work & 컨텍스트 전파**:
   - 모든 요청 경로(API 매퍼, 필터 파서, 알림 평가)에서 `context.Background()` 호출을 정적 린트로 금지한다.
   - DB 트랜잭션 경계(`TxManager.WithinBlockTx`, `TxManager.WithinReadSnapshot`)와 외부 네트워크 호출 경계(`RPC5` / `RPCProxy`)를 타입 수준으로 분리해 **DB 스냅샷 점유 중 외부 RPC 호출**을 구조적으로 차단한다.
4. **불변 값 객체 & Fail-Closed 검증**:
   - `ChainID`, `BlockRef`, `SlotRef`, `APIKeyPrincipal`, `QuerySpec`은 생성 시점에 불변성을 검증하고, 검증 실패 시 즉시 거부(Fail-Closed)한다.
5. **구조적 동시성 (Structured Concurrency)**:
   - 모든 백그라운드 고루틴은 `errgroup.Group` 또는 소유자의 `WaitGroup`에 등록되어 `ctx` 취소 시 결정적 순서(**Producers/Fetchers → Writer/Relay → EventBus/Streams → Storage/Pool**)로 Join한다.
   - 고루틴을 생성하는 **모든 패키지**에 `goleak.VerifyTestMain`을 의무화한다.
6. **Composition over Global Mutable State**:
   - `pkg/chains/feedelegation.go`, `pkg/chains/known_tokens.go`, `pkg/features/records/records.go`(`attached sync.Map`), `pkg/api/graphql/types.go`(50+ 전역 `*graphql.Object`) 등 가변 전역 상태를 단계적으로 제거하고 **인스턴스 스코프 레지스트리/DI 컨테이너**로 전환한다.

---

## 5. 핵심 서브시스템 아키텍처 설계

### 5.1 노드 블록 동기화 내재화 및 스토리지 바운딩

#### 문제 정의
- 노드 RPC 폴링은 JSON 직렬화·HTTP 왕복·노드 내부 상태 경합으로 지연이 발생하며, 별도 풀노드 상시 운영은 ancient/state 스토리지의 무한 증가를 유발한다.
- 현행 `pkg/chainfeed/ethpeer/peer.go`는 RLPx 기반을 이미 보유했으나, (1) 전파 메시지(`NewBlock(7)`, `NewBlockHashes(1)`) 폐기(미검증 페이로드를 받지 않으려는 의도된 설계이며, 전파 시점 수신 요구 대비 갭), (2) 100ms 순차 1블록 풀링, (3) `10 MiB` 메시지 제한(WEMIX/WBFT/StableNet 105M 가스는 최대 `14.5 MiB`), (4) `keccak256` 해시 하드코딩, (5) `"eth"` v68 고정(WEMIX `"mir"`·Ethereum `eth/69` 미지원), (6) 정확한 `ForkID` 일치 강제로 프로덕션 범용 동기화 엔진으로 사용할 수 없다.

#### 목표 설계: `pkg/syncnet` (Embedded Propagation-First Sync Engine)

```mermaid
sequenceDiagram
    participant Peer as P2P Peer (EL/CL)
    participant Wire as Protocol Adapter (eth68-69 / mir / beacon)
    participant Guard as Bounded RLP/SSZ Validator
    participant Win as Bounded Raw Window (24h/Quota)
    participant Exec as Receipt/State Completer
    participant Writer as Ordered Single Writer
    participant PG as PostgreSQL

    Peer->>Wire: NewBlock(7) / NewBlockHashes(1) / Beacon SSE
    Wire->>Guard: Bounded Decode + Chain HeaderHasher + TxRoot/Uncle/Sig Verify
    Guard->>Win: Append Raw Header+Body (fsync, Quota-checked)
    Guard-->>Writer: Fast Pre-Exec Header/Tx Event (optional fast tap)
    par Receipt and State Completion
        Win->>Exec: Option A: P2P GetReceipts(15) + ReceiptRoot/Bloom Verify
        Win->>Exec: Option B: Pinned Pruned/Stateless Replay (EXR1, <=2 EVMs)
    end
    Exec->>Writer: Verified Complete Block Bundle (Height-Ordered)
    Writer->>PG: Atomic Tx + Canonical Check + Generation Fence + COMMIT
    PG-->>Win: Exact Durable ACK (Unlocks DB-Fenced Raw GC)
```

1. **전파 우선(Propagation-First) + 파이프라인 배치 캐치업(Catch-Up)**:
   - **실시간 전파 경로**: `NewBlock(7)` 수신 즉시 바운딩된 RLP 디코딩 및 체인별 `HeaderHasher`·`TxRoot`·`UncleHash`·`WithdrawalsRoot`·서명 검증을 수행한다. 검증을 통과한 블록만 `window.Store`에 미확정 후보로 적재한다(아래 "전파 블록의 신뢰 경로"). `NewBlockHashes(1)` 수신 시 즉시 해당 피어에 `GetBlockHeaders`/`GetBlockBodies`를 비동기 파이프라인으로 요청한다.
   - **영수증·상태 완성의 암호학적 정확성 보장**: EVM `NewBlock`은 영수증(`Receipts`)을 포함하지 않으므로 두 가지 검증된 완성 모드를 선택·조합한다.
     - **Mode A (Zero-Node Lightweight P2P Receipt Mode)**: 블록 전파 직후 연결 피어에 `GetReceipts(15)`를 파이프라인 요청(피어당 다중 인플라이트 토큰, 기본 4~8)하고, 수신된 영수증 목록의 `ReceiptRoot`·누적 가스(`CumulativeGasUsed == Header.GasUsed`)·`LogsBloom`을 이미 수신한 헤더와 **암호학적으로 대조 검증**한다. 별도 풀노드/EVM 실행 없이 스토리지 증가를 원천 차단한다. 전파 직후 수십 ms 내 DB 적재는 목표치이며, `PERF-01` 해제 전까지 머지 게이트로 쓰지 않는다.
     - **Mode B (Execution-Verified Mode, 기존 E1/Arc/StableNet 유지)**: 내부 호출(`call_traces`)·정확한 상태 저널(`state_account_changes`/`state_storage_changes`)이 필요한 체인에서는 기존 2-EVM 제한(`native_writer` + read-only `collector` EXR1)과 바운딩된 오프라인 COW 유지보수를 그대로 유지한다.
   - **배치 캐치업 & 피어 페일오버**: 팁 대비 뒤처진 구간은 `GetBlockHeaders(Amount=64..128)` → 다중 피어 병렬 `GetBlockBodies`/`GetReceipts` 파이프라인으로 동기화한다. 특정 피어가 프루닝(`ErrHistoryGap`) 응답 시 치명 오류로 중단하지 않고 피어 점수(Peer Scoring)를 낮춘 뒤 다른 정상 피어로 자동 전환한다.
   - **전파 블록의 신뢰 경로 (Zero Trust)**: 전파 우선 수신은 블록을 더 빨리 발견하고 전달하는 운반 최적화일 뿐이다. canonical 확정 권한을 주지 않으며, 인증된 시작점(`OPS-02`) 요구를 생략하지 않는다.
     1. **부트스트랩 앵커 필수**: 인증 체크포인트, genesis, EIP-2124 `ForkID`, 허용 피어 정책이 먼저 서야 한다. 앵커가 없으면 전파 블록을 거부한다.
     2. **부모 해시 사슬과 내부 commitment 검증**: `ParentHash`가 검증된 조상 체인에 이어지고, `HeaderHasher`·`TxRoot`·`UncleHash`·`WithdrawalsRoot`·트랜잭션 서명(WBFT는 인증된 검증자 집합의 2/3+ BLS 집계 서명)이 통과해야 후보가 된다. 통과한 블록만 `window`에 미확정 후보로 fsync 적재한다. 실패하면 즉시 버리고 피어 점수를 낮춘다. 검증 전 바이트는 `window`에 넣지 않으며, 미검증 페이로드는 재전파하지 않는다(현행 주석 정책 유지).
     3. **확정은 INV-4**: 영수증·실행 완성 후 단일 writer가 `final NEW uncached canonical check`(또는 별도 합의된 WBFT BLS / Go CL Light Client 인증 정책) → `generation fence` → `COMMIT` → `exact ACK`를 통과해야 공개 가시성으로 승격된다. 비정본(fork/orphan)으로 판명된 `window` 원본은 공개 데이터를 오염시키지 않으며, `window` GC는 기존 `Finalized.Number` + `WithDeletePermit` 게이트를 유지한다.
   - 다이어그램의 `Fast Pre-Exec Header/Tx Event`는 기존 알림의 opt-in `delivery: fast`와 같은 **미확정 고속 알림 전용**이다. durable outbox나 DB 가시성과 무관하다.
2. **체인·프로토콜 어댑터 주입 (`ProtocolProfile`)**:
   - `ethpeer.Config`의 하드코딩을 `ProtocolProfile` 전략으로 추상화한다:
     - `ProtocolName`: `"eth"` (기본) 또는 `"mir"` + alias `"eth"` (`go-wemix`)
     - `Versions`: `[]uint{69, 68, 66, 65}` 협상 지원 (`eth/69` `BlockRangeUpdate` 및 bloom 없는 영수증 포맷 포함)
     - `MaxMessageBytes`: 체인별 설정 가능 (기본 `10 MiB`, 105M 가스 체인 `go-wemix`/`go-wbft`/`go-stablenet`은 `15 MiB`, RLPx 프레임 한계 `16 MiB` 미만 강제)
     - `ForkFilter`: EIP-2124 표준 포크 필터(`forkid.Filter`) 적용 (하드포크 시 무중단 피어링 유지, 정적 allowlist + 신뢰 체크포인트 정책 유지)
     - `HeaderHasher`: `chains.HeaderCodec` 주입 (WBFT seal-filtered 해시와 WEMIX 4필드 RLP 해시 완전 지원)
   - `stream.Close()` 시 `subscribed` 래치를 안전히 해제하여 재연결·reorg 에포크 전환 시 `p2p.Server` 전체 재기동을 제거한다.
3. **스토리지 무한 증가 원천 해결 (3-Layer Bounded Storage)**:
   - **L1 — Bounded Raw Window (`pkg/window`)**: 정적 볼륨 쿼터(`.indexer-budget.json`) + 24시간 보존 바닥 + 읽기 리스 + DB 펜스 기반 GC(`WithDeletePermit` → `GC.completed.json`)를 유지하여 원본 원시 바이트가 디스크를 초과하지 않게 강제한다.
   - **L2 — Execution Node COW Compaction (`execwire/cowstore`)**: `x/arc/nativestore`와 `x/stablenet/executor/nodestore`의 중복 코드를 단일 `execwire/cowstore`로 통합해 실행 DB 비대화를 방지한다(운영 활성화는 기존 E3 HOLD 정책 준수).
   - **L3 — PostgreSQL Range Partition Lifecycle**: 대용량 원천 테이블(`blocks`, `transactions`, `receipts`, `logs`, `state_*_changes`)의 높이 기반 `PARTITION BY RANGE(height)`를 표준화하여, 향후 보존 정책 합의 시 `VACUUM` 부하 없이 파티션 `DETACH`/아카이브가 가능한 구조를 갖춘다.

---

### 5.2 멀티 EVM 체인 및 Go Consensus Layer 재사용 구조

#### 핵심 리팩토링: Capability Composition Matrix (중복 제로)

현행 `TestOnlyProductsImportChains`(`pkg/chains/coupling_test.go:58-99`)는 `x/<chain>` 간 상호 import를 금지한다. 이는 체인 간 결합을 막는 훌륭한 규칙이지만, 공유 가능한 블록체인 기능(WBFT, `0x16` Fee Delegation, WEMIX 헤더, 거버넌스 이벤트)까지 `x/stablenet` 안에 갇히게 만들었다. 이를 **공유 능력 패키지(`pkg/chains/capabilities/`)**로 승격한다.

| Capability 패키지 | 제공하는 재사용 컴포넌트 | 사용하는 체인 프로필 |
|---|---|---|
| `pkg/chains/capabilities/feedelegation` | `0x16` JSON/RLP 디코더(세 체인 와이어 형식 동일, §2.1 주), 송신자+대납자 이중 ECDSA 복원 검증, 체인별 차이 주입 옵션(`baseFee == nil` 시 `effectiveGasPrice` 규칙, StableNet v1.0.0 invalid feePayer 허용), 가스 대납 회계 훅, `tx_fee_delegation` PostgreSQL 확장 마이그레이션·리포지토리·API/OpenRPC 등록 | `go-wemix`, `go-wbft`, `go-stablenet` |
| `pkg/chains/capabilities/wbft` | 파라미터화된 WBFT `Extra` RLP 코덱(일반 WBFT vs Anzeon `gasTip` 확장), seal 제외 `HeaderHasher`, BLS12-381 집계 서명·Diligence 검증기, EpochTracker, `block_wbft`/`wbft_epochs`/`wbft_validator_activity` PG 스키마·API | `go-wbft`, `go-stablenet` |
| `pkg/chains/capabilities/wemixheader` | WEMIX 4필드(`Fees`, `Rewards`, `MinerNodeId`, `MinerNodeSig`) JSON/RLP 코덱(Cancun 4필드와 조합 가능), `block_wemix` PG 스키마·API | `go-wemix`, `go-wbft` |
| `pkg/chains/capabilities/governance` | ABI 선언 기반 거버넌스·시스템 컨트랙트 파서·정규화 PG 테이블·API 생성기(기존 5,400L 수기 파서/RLP/리졸버 대체) | `go-stablenet` (`systemcontracts`), `go-wbft` (`wemixgov`), `go-wemix` (`governance-contract`) |
| `pkg/chains/capabilities/consensuslayer` | Go CL(Beacon Standard API + SSE + 선택적 Prysm gRPC/libp2p GossipSub) 어댑터, `fastssz` 검증, 희소 슬롯 모델, Altair+ Light Client 최종성 검증, Deneb/Electra `BlobSidecar` KZG+Merkle 포함 증명, Fulu PeerDAS `DataColumnSidecar`, `cl_*` PG 스키마·API | `go-ethereum` + Go CL (Prysm 등) |

#### 체인별 고유(Chain-Specific) 영역의 소유 경계와 `x/<chain>/` 관리 구조

체인마다 서로 다른 기능·규칙·컨트랙트·클라이언트 의존성은 **3계층 소유권 모델**로 배치 경계를 명확히 분리하며, 체인 프로젝트별 고유 로직은 모두 **`x/<chain>/`** (`x/wemix/`, `x/wbft/`, `x/stablenet/` 및 외부 프로젝트 모듈의 `x/<chain>/`)가 독점 관리한다.

1. **3계층 배치 및 승격 기준 (Rule of Two)**:
   - **L1 — 체인 중립 코어 (`pkg/core/*`, `pkg/chains`, `pkg/chains/evm`, `pkg/syncnet`, `pkg/fetch`, `pkg/query`, `pkg/api/*`)**: 표준 EVM과 추상 인터페이스·엔진만 소유한다. 특정 체인 ID 분기와 `x/<chain>` import를 컴파일/테스트 수준에서 금지한다(`TestChainNeutralPackagesDoNotImportProfiles`).
   - **L2 — 공유 체인 능력 (`pkg/chains/capabilities/<cap>`)**: **2개 이상의 체인이 동일한 와이어·암호·합의 구조를 공유**할 때만 승격한다(예: `0x16` FeeDelegation, WBFT BLS 봉인, WEMIX 4필드 헤더, ABI 선언형 거버넌스 엔진). 체인별 세부 변형(예: Anzeon `gasTip` 유무, 포크 높이, 컨트랙트 주소)은 하드코딩하지 않고 **생성 옵션/파라미터**로 주입받는다.
   - **L3 — 체인 고유 모듈 (`x/<chain>/`)**: **단일 체인에만 존재하는 고유 정책·조합·회계·거버넌스 정의·고유 DB 스키마·고유 API·실행기·바이너리**를 독점 소유한다. `TestOnlyProductsImportChains`(`pkg/chains/coupling_test.go:58-99`)에 의해 `x/wemix`, `x/wbft`, `x/stablenet` 간 상호 import는 원천 차단된다.

2. **체인 프로젝트별 고유 관리 대상 (`x/wemix/` vs `x/wbft/` vs `x/stablenet/` vs `x/arc/`)**:

| 관리 영역 | `x/wemix/` (`go-wemix`) | `x/wbft/` (`go-wbft`) | `x/stablenet/` (`go-stablenet`) | `x/arc/` (Arc, 현행 지원 체인) |
|---|---|---|---|---|
| **프로필·감지·P2P 규약** (`profile.go`) | ChainID(1111/1112), 프로토콜 **`"mir"`** (alias `"eth"`, v65/66/68, 15 MiB), WEMIX 포크 ID | `"eth"` v68 (15 MiB), **WPoA/Wemix → WBFT 포크 전환점** 설정 | ChainID(8283 등), `"eth"` v68 (15 MiB), StableNet 포크/체크포인트 | ChainID 5042/5042002 감지, 표준 EVM 헤더·트랜잭션(`evm.Profile` 위에 조합, L2 capability 미사용). `x/arc/feed`·`ingress`·`collector`의 체인 ID 하드코딩을 프로필 설정으로 정리 |
| **헤더·합의 고유 규칙** | `wemixheader` 4필드 조합 + **SPoA(`wemix`/`clique`)** 합의 규칙 | **`wemixheader` 4필드 + Cancun 4필드 하이브리드 헤더**, 포크 전후 `HybridHeaderHasher`, 일반 WBFT `Extra` 레이아웃 | Cancun 4필드 + **Anzeon `gasTip` 확장 WBFT `Extra`**, `state_account_extra`(`Extra`) | 표준 EVM 헤더 검증 유지, 양수 blob 거부 `BlobCapability`(`blobs.go`) |
| **Native 회계** (`accounting.go`) | **Brioche 반감기 블록 보상·수수료 배분/소각** + `feedelegation` 가스 대납 | WEMIX/WBFT 회계 규칙 + `feedelegation` 가스 대납 | **Anzeon 유효 가스 팁(`anzeon.go`)** + `feedelegation` 가스 대납 | 시스템 emitter의 18-decimal native USDC 이동(`profile.go:13`), Zero5 이전 legacy authority 이벤트, 실행 가스 수수료 전액 miner 귀속 |
| **거버넌스·시스템 컨트랙트** | `wemix/governance-contract` 전용 컨트랙트 주소·ABI·정책 (L2 `governance` 엔진에 선언 주입) | `wemixgov/` (`governance-contract`, `governance-wbft`) 전용 정의·정책 | `systemcontracts/` (`coin_adapter`, `gov_council`, `gov_minter`, `gov_validator` 등) 전용 정의·정책 | 해당 없음 |
| **고유 DB 스키마** (`migrations/`) | 네임스페이스 `chain.wemix` (공유 `tx_fee_delegation`, `block_wemix` 외 WEMIX 전용 테이블) | 네임스페이스 `chain.wbft` (공유 `block_wbft`, `block_wemix`, `tx_fee_delegation` 외 `wemixgov` 전용 테이블) | 네임스페이스 `chain.stablenet` (공유 `block_wbft`, `tx_fee_delegation` 외 Anzeon 전용 테이블) | 체인 고유 네임스페이스 없음. 실행 수집 공용 스키마(`0014`~`0025`) 사용 |
| **고유 API·OpenRPC·GraphQL** (`api/`) | `wemix_*` RPC 메서드, GraphQL 확장, `SchemaCatalog` 조인 엣지 등록 | `wbft_*` / `wemixgov_*` 확장 등록 | `stablenet_*` / Anzeon 확장 등록 | 현행 체인 고유 API 확장 없음 |
| **독립 실행기 모듈** (`executor/go.mod`) | `x/wemix/executor/` (`go-ethereum` → `go-wemix` replace) | `x/wbft/executor/` (`go-ethereum` → `go-wbft` replace) | `x/stablenet/executor/` (`go-ethereum` → `go-stablenet` replace, 기존 구조 유지) | Rust 크레이트 `x/arc/executor`(공식 Arc EVM replay), `x/arc/nodefeed`(Reth ExEx). Go 모듈이 아님 |
| **조립점·바이너리** (`bundle/`, `cmd/`) | `x/wemix/bundle` → `indexer-wemix` (또는 멀티체인 바이너리에 blank-import) | `x/wbft/bundle` → `indexer-wbft` (또는 멀티체인 바이너리에 blank-import) | `x/stablenet/bundle` → `indexer-stablenet` (기존 구조 유지) | `x/arc/bundle` → `indexer-arc` (기존 구조 유지), `x/arc/ingress`·`collector`·`cmd/execution-*` 고유 소유 |

3. **`x/<chain>/` 표준 디렉터리 레이아웃 및 Go 모듈 격리 근거**:
   - `go-wemix`, `go-wbft`, `go-stablenet` 세 저장소 모두 `go.mod`의 모듈 경로가 **`module github.com/ethereum/go-ethereum`**으로 동일하므로, 단일 Go 모듈 안에서 둘 이상을 동시에 `replace`할 수 없다.
   - 따라서 인덱서의 **프로필·코덱·회계·고유 스키마·API**는 순수 모델/Capability 조합으로 루트 `indexer-go` 모듈의 `x/<chain>/`에 두어 체인별 바이너리(`indexer-<chain>`)와 **멀티체인 통합 바이너리 양쪽에서 충돌 없이 링크**되게 하고, 실제 노드 EVM/합의 라이브러리를 직접 import해야 하는 **실행기(`x/<chain>/executor/`)만 별도 `go.mod`**로 격리해 `execwire` IPC 경계로 연결한다(현행 [x/stablenet/executor/go.mod](../../x/stablenet/executor/go.mod) 패턴의 표준화).

```text
x/<chain>/
├── profile.go            # Detect, ProtocolProfile, Capability 조합, 포크/헤더/Tx 훅
├── accounting.go         # 체인 고유 Native 회계 (Brioche, Anzeon 등)
├── governance/           # 체인 고유 거버넌스/시스템 컨트랙트 ABI·주소·정책 선언
├── migrations/           # 체인 고유 PostgreSQL 네임스페이스 마이그레이션 (chain.<id>)
├── features/             # 체인 고유 선택 Feature 등록
├── api/                  # 체인 고유 OpenRPC MethodSpec, GraphQL Extension, SchemaCatalog 엣지
├── bundle/               # 위 패키지를 blank-import하는 단일 조립점
├── cmd/indexer-<chain>/  # 체인 전용 바이너리 (cli.WithChain)
└── executor/             # [독립 go.mod] 대상 클라이언트 replace + EXR1 IPC replay 전용 모듈
```

#### 체인 프로필 조립 (중복 없는 선언적 조합)

```go
// 예: x/wbft/profile.go — 코드 중복 없이 3개 Capability + 하이브리드 합의 전환을 조합
profile := evm.New("wbft",
    evm.WithProtocolProfile(wbftProtocolProfile),            // "eth" v68, 15 MiB, EIP-2124
    evm.WithHeaderDecoder(wemixheader.WithCancunHeader()),   // WEMIX 4필드 + Cancun 4필드
    evm.WithHeaderHasher(wbft.HybridHeaderHasher(wbftFork)), // WPoA/Wemix -> WBFT 자동 분기
    evm.WithTxDecoder(feedelegation.TxType, feedelegation.NewDecoder()),
    evm.WithBinaryTxDecoder(feedelegation.TxType, feedelegation.NewBinaryDecoder()),
    evm.WithNativeAccounting(wbft.NewAccounting()),
    evm.WithCapabilities(feedelegation.Cap(), wbft.Cap(wbftLayout), wemixheader.Cap(), governance.Cap("wemixgov")),
)
```

#### 체인 레이어 필수 구조 개선
1. **`0x16` 공유 등록과 KnownToken 격리 (`pkg/chains/feedelegation.go`, `known_tokens.go`)**:
   - `go-wemix`, `go-wbft`, `go-stablenet`의 `0x16` FeeDelegation은 와이어 RLP 구조와 `feePayer` 서명 해시가 같다(§2.1 주). 따라서 공유 패키지 `pkg/chains/capabilities/feedelegation`이 디코더와 서명 복원을 **한 번만 등록**하면, 세 체인을 단일 멀티체인 바이너리에 함께 링크해도 `0x16` 중복 등록 panic(`feedelegation.go:46-49`)이 나지 않는다.
   - 체인별 차이(`baseFee == nil` 시 `effectiveGasPrice` 규칙, StableNet v1.0.0 invalid feePayer 허용 `x/stablenet/feedelegation.go:39-44`)는 capability 생성 옵션과 체인 회계/`WithEffectiveGasPrice` 훅으로 주입한다.
   - `fdTypes`를 프로필 스코프(`Profile.TxCapabilities()`)로 옮기는 일은 와이어 형식이 다른 `0x16` 체인을 지원할 때 적용하는 선택 확장이다.
   - `chains.RegisterKnownToken` 키를 `(ChainID, Address)` 복합 키 또는 `Profile.KnownTokens()`로 격리해 멀티체인 간 메타데이터 오염을 원천 차단한다.
2. **`evm.Profile` 누락 훅 보강 및 Binary 회계 버그 수정**:
   - `WithHeaderDecoder`, `WithBodyDecoder`, `WithReceiptDecoder`, `WithBinaryReceiptDecoder`, `WithBlobSchedule` 훅 추가.
   - `pkg/chains/evm/binary.go` 수정: 포크별 Blob Schedule 기반 `BlobGasPrice` 계산(Cancun/Prague/Osaka), Pre-Byzantium 32바이트 state-root 영수증 오판 수정, EIP-2718 경계 타입 `0x7f` 허용(`<= 0x7f`), `blob_supply.go`의 Cancun-only 하드코딩 제거(Prague `requestsHash`·>6 blobs 및 Fulu `engine_getBlobsV2` 지원).
3. **Go Consensus Layer 희소 슬롯(Sparse Slot) 아키텍처**:
   - EL의 조밀한 높이(`Height: N, N+1, ...`) 모델에 CL을 억지로 끼워 맞추지 않고, `pkg/core/model/consensus_layer.go`에 **슬롯 기반 희소 체인 모델(`BeaconSlot`, `BeaconBlock`, `Attestation`, `SyncCommitteeUpdate`, `BlobSidecar`, `FinalityCheckpoint`)**을 분리 정의한다.
   - missed slot(빈 슬롯)은 `status = 'missed'` 레코드 또는 `parent_root` 링크로 정확히 표현하며, EL 블록과는 `cl_beacon_blocks.execution_block_hash = blocks.hash` 및 `blocks.parent_beacon_root`로 관계형 JOIN한다.
   - Go 기반 CL(Prysm 등)은 1단계로 **표준 Beacon REST API + `/eth/v1/events` SSE(`head`, `finalized_checkpoint`, `chain_reorg`, `blob_sidecar`) + SSZ 바이트 검증**, 2단계로 선택적 **libp2p GossipSub / Prysm Go 클라이언트 직접 내재화** 어댑터를 동일 `ConsensusSource` 포트 뒤에 구현한다.
4. **Lossy `b.Geth` / `b.GethReceipts` 제거** (Phase 2에서 끝남):
   - `internal/features/token/transfers.go`, `internal/features/aa/aa.go`, `x/stablenet/features/systemcontracts`, `x/stablenet/features/wbft`를 `b.Model`·`b.Receipts` 직접 소비로 전환하고, `pkg/fetch/fetched.go`의 매 블록 `gethconv.BlockToGeth` 변환을 제거한다.
5. **Coupling 테스트 사각지대 해소**:
   - `pkg/chains/coupling_test.go`에 `pkg/execution`, `pkg/nodefeed`, `pkg/stream`, `pkg/declared`, `execwire/`를 스캔 대상에 포함하고, `execwire/nativecfg/stablenet.go`를 `x/stablenet`로 이동한다. `chain-identifiers.txt` 검사 정규식에 `arc`, `wemix`, `wbft`, `beacon` 식별자를 추가한다.

---

### 5.3 PostgreSQL 중심 관계형 스키마 및 모듈형 JOIN 쿼리 엔진

#### 핵심 원칙: PostgreSQL-First Relational Normalization + Pool4 불변 유지

1. **네임스페이스 기반 모듈형 마이그레이션 레지스트리 (`pkg/storage/postgres/migrate.go`)**:
   - 기존의 단일 연속 정수 `1..N` 하드코딩을 `schema_migrations(namespace text, version int, checksum bytea, applied_at timestamptz, PRIMARY KEY(namespace, version))`으로 확장한다(기존 `schema_version` 테이블에서 무손실 자동 마이그레이션).
   - 각 Capability(`cap.feedelegation`, `cap.wbft`, `cap.wemixheader`, `cap.consensuslayer`), 내장 도메인(`core`, `execution`, `anomaly`), 선언형 테이블(`declared.<table>`)이 자기 네임스페이스 마이그레이션을 등록한다.
   - 모든 마이그레이션은 기존과 동일하게 `undo_track` 또는 `undo_by_height_track` 등록을 자동 검증(`TestEveryTableIsUndoTracked`)한다.

> **Phase 구분 (행위 보존 vs 계약 변경)**: 이 절의 항목 3 중 기존 도메인의 Store 분해, `ANY($1)` 배치화, `queueExec` 통일은 **Phase 3A(행위 보존)**다. 항목 1(`schema_migrations`), 항목 2(코어 컬럼 승격, `blocks.data`·`receipts.data`의 내장 배열 제거, JSON-in-`bytea`→`jsonb`, 파티셔닝), 항목 4(`pkg/query` 쿼리 엔진과 `history`·`unbounded_queries.go` SQL 푸시다운)는 **Phase 3B(계약 변경)**다. 항목 4는 정규화 컬럼과 확장 테이블에 기대므로 3B에 둔다. 3B는 착수 전 별도 상세 설계에서 데이터가 적재된 기존 DB의 업그레이드 경로, 롤백 방법, 예상 소요 시간을 명시한다.

2. **코어 스키마 정규화 및 Stratum 1/2 통합**:

```mermaid
erDiagram
    blocks ||--o{ transactions : "block_number"
    blocks ||--o| block_wbft : "block_number (WBFT Cap)"
    blocks ||--o| block_wemix : "block_number (WEMIX Cap)"
    cl_beacon_blocks ||--o| blocks : "execution_block_hash"
    cl_beacon_blocks ||--o{ cl_blob_sidecars : "slot"
    transactions ||--o| receipts : "tx_hash"
    transactions ||--o| tx_fee_delegation : "tx_hash (FD Cap)"
    transactions ||--o{ logs : "tx_hash"
    transactions ||--o{ erc20_transfers : "tx_hash"
    transactions ||--o{ internal_calls : "tx_hash"
    erc20_transfers }o--o| token_metadata : "contract"
    blocks ||--o{ anomalies : "block_number"
    anomalies ||--o{ anomaly_evidence : "anomaly_id"
```

- **코어 테이블 컬럼 승격(RLP/JSON `bytea` 탈피)**:
  - `blocks`: `gas_limit bigint`, `gas_used bigint`, `base_fee_per_gas numeric(78,0)`, `state_root bytea`, `tx_count int`, `blob_gas_used bigint`, `excess_blob_gas bigint`, `parent_beacon_root bytea`, `block_time timestamptz` 추가. `blocks.data`에서 중복 내장된 전체 트랜잭션 배열 제거(헤더 확장 RLP만 선택 보관).
  - `transactions`: `nonce bigint`, `value numeric(78,0)`, `gas_limit bigint`, `gas_price numeric(78,0)`, `max_fee_per_gas numeric(78,0)`, `max_priority_fee_per_gas numeric(78,0)`, `tx_type smallint`, `method_selector bytea`, `input_size int` 추가.
  - `receipts`: `gas_used bigint`, `cumulative_gas_used bigint`, `effective_gas_price numeric(78,0)`, `blob_gas_used bigint`, `blob_gas_price numeric(78,0)`, `logs_count int` 추가. `receipts.data`에서 중복 내장된 전체 로그 배열 제거.
  - JSON-in-`bytea` 테이블(`dex_*`, `agg_*`, `user_operations`, `setcode_*`, `exec_call_frames`, `records`)을 정규화 컬럼 + `jsonb`로 전환해 `convert_from(data,'UTF8')::jsonb` 런타임 풀스캔 제거.
  - **append-only 테이블 전면 `undo_by_height` 전환 + 범위 파티셔닝**: `0012`의 패턴을 확장하여 `undo_record()` per-row JSONB 트리거 대상 테이블을 가변 상태 테이블로 최소화하고, 대용량 테이블에 `PARTITION BY RANGE(height)` + `BRIN(block_time)` 인덱스를 표준화한다.
  - **Stratum 1/2 가시성 일원화 (실행 수집 모드 한정)**: `visible_height`는 `exec_control` 행이 있는 실행 수집 모드에만 존재한다(`0014_execution.sql:192-209`, `exec_visible_state.go`). 실행 수집 모드에서는 `exec_control.visible_height` 펜스가 코어 4개 테이블뿐 아니라 모든 파생 테이블(`address_transactions`, `erc20_transfers`, `tx_fee_delegation`, `block_wbft`, `declared_*`) 조회 시에도 일관 적용되도록 `QueryEngine`이 읽기 스냅샷의 `visible_height` 조건을 자동 주입한다. 일반 RPC 수집 모드에서는 블록 트랜잭션 `COMMIT`이 가시성 경계이므로 추가 필터를 넣지 않는다.

3. **306-메서드 `*postgres.Store` God Object 분해 (Aggregate Repositories + `Pool4Coordinator`)**:
   - `pkg/storage/postgres/store.go`의 62개 파일·306메서드를 단일 `Pool4Coordinator`(기존 `MaxConns=4`, `part2`, `API reservation1`, `TxManager`, `PendingBatcher` 소유) 위의 독립 리포지토리로 분해한다:
     - **Phase 3A (기존 도메인 분해, 행위 보존)**: `BlockRepo`, `TxReceiptLogRepo`, `AddressRepo`, `TokenRepo`, `AARepo`, `DexAggRepo`, `ExecutionRepo`, `OutboxRepo`.
     - **Phase 3B~7 (후속 단계에서 점진 추가)**: `QueryEngine`(3B), `CapabilityRepo`(3B/4: WBFT/FD/WEMIX/CL), `DeclaredRepo`(5), `AnomalyRepo`(7).
   - 기존 `port.QueryStore` / `storage.Storage`는 Strangler Fig 기간 동안 얇은 Facade로 유지하여 호출부를 점진 이관한 뒤, 86개 포트 인터페이스와 118개 `.(port.X)` 런타임 타입 단언을 명확한 도메인 서비스 포트로 정리한다.
   - `GetTransactions`/`GetReceipts`를 `WHERE hash = ANY($1)` 배치 쿼리로 즉시 교체하고, `postgres/userop.go`, `setcode.go`, `tokens.go`, `address.go`의 배치 플러시 유발 단건 `Exec`을 `queueExec`으로 통일한다.

4. **모듈형 관계형 JOIN·조건 쿼리 엔진 (`pkg/query/`)**:
   - RPC 노드 API 대비 압도적 조회 성능을 달성하면서도 SQL 인젝션과 풀 고갈을 구조적으로 차단하는 **선언적 `QuerySpec` 컴파일러**를 도입한다.
   - **구조**:
     - `SchemaCatalog`: 코어·활성 Capability·`declared` 테이블이 자신의 `EntityDef`(허용 테이블, 허용 컬럼 및 타입, 허용 인덱스, 허용 `JoinEdge` 방향/조건, 최대 행 수, 기본 정렬)를 등록한다.
     - `QuerySpec`: 호출자(GraphQL, OpenRPC, REST, MCP, Anomaly)는 원시 SQL 문자열이 아닌 타입화된 AST(`Root`, `Select[]`, `Joins[]`, `Filters[]`, `OrderBy`, `Cursor`, `Limit`, `MaxCost`)를 제출한다.
     - `SQLCompiler`: `SchemaCatalog` 화이트리스트 검증 → 허용된 `JoinEdge`만 컴파일(카테시안 곱 금지, 최대 조인 깊이 기본 3) → `pgx.Identifier.Sanitize()` 식별자 인용 + 100% `$1..$N` 파라미터 바인딩 → 키셋 커서(`(block_number, tx_index)` 등) 조건 생성 → 실행 수집 모드(`exec_control` 활성) 시 `visible_height` 자동 바인딩 → `SET LOCAL statement_timeout` 적용.
   - **기존 Go 메모리 스캔 전면 SQL 푸시다운**:
     - `internal/storage/history/history.go`의 `GasStatsByBlockRange`, `TopMiners`, `TopAddressesByGasUsed`, `TopAddressesByTxCount`, `AddressStats`, `TokenBalances`를 PostgreSQL 집계 SQL / 머티리얼라이즈드 뷰로 대체(PebbleDB 백엔드에서만 기존 `history` 폴백 유지).
     - `pkg/api/graphql/unbounded_queries.go`의 10,000블록 Go 루프를 `QueryEngine` 복합 인덱스 쿼리로 대체.
   - **Pool4 비고갈 격리 원칙 (프로세스별 커넥션 예산)**:
     - **`ingest`/`all` 프로세스**: `pool4`(`MaxConns=4`)는 `part2` + writer/publish 1 + API 예약 1로 이미 4/4다. 이 프로세스에는 새 DB 풀(Read Replica 풀 포함)을 추가하지 않고, `pool4` 안에서 `LISTEN` 전용 커넥션도 열지 않는다.
     - 짧은 단일 포인트/페이지 탐색 쿼리(`statement_timeout <= 500ms`)는 기존 `pool4`의 예약 1커넥션(`query_reader.go`)에서 처리한다. `all` 모드의 다중 JOIN 분석·집계·AI/MCP 쿼리도 별도 풀 없이 같은 예약 커넥션을 쓰되 `statement_timeout <= 2s`, `LIMIT <= 200`, 동시성 1 세마포어를 강제한다.
     - **Read Replica는 배포 분리**: "분석 쿼리를 Read Replica로 보낸다"는 `ingest` 프로세스에 두 번째 풀을 다는 것이 아니다. 별도 `node.role: api` 프로세스(`pkg/app/role.go`)의 단일 `database.postgres.dsn`을 Replica로 지정한다. 프로세스당 풀은 하나이며, 크기는 `OPS-03` 서버 전체 연결 예산 안에서 `database.postgres.max_conns`로 정한다.

5. **Pebble 드라이버의 위치 (Tiered Driver Scope)**:
   - **폐기하지 않고 Embedded Core / Dev Tier로 유지**: 로컬 Quickstart(`anvil`), 단일 프로세스 경량 실행(`node.role: all|ingest`), 기존 `pkg/core/port` 공통 포트, `porttest.Run`, 공통 포트 범위의 `TestPostgresMatchesPebble`, 기존 Pebble 골든 키스페이스 회귀, 그리고 하위 호환용 `declared` v1(EAV) 및 `internal/storage/history` 폴백은 그대로 유지한다.
   - **관계형 전용 기능은 PostgreSQL 한정 (Fail-Closed)**: `pkg/query` SQL JOIN 엔진, 실테이블 `declared` v2, Capability 확장 테이블 간 교차 JOIN, Tier-3 비동기 프로젝션, 읽기 전용 `node.role: api`, MCP/AI 분석 플레인은 PostgreSQL 전용이다. KV 위에 SQL을 흉내 내지 않고, 현행 `pkg/app/store.go:47-49`(`readOnly` 시 `a read-only process needs database.driver postgres`)와 동일하게 Pebble에서 해당 기능을 활성화하면 **시작 시 명시적 설정 오류로 거부**한다.
   - 기본 드라이버(`database.driver`: `pebble` → `postgres`) 전환 여부는 별도 제품 결정 사항이며, 리팩토링 과정에서 `configs/config-anvil.yaml`의 로컬 무의존 실행을 임의로 깨지 않는다.

---

### 5.4 블록 외 확장 가공(Derived Data) 3-Tier 파이프라인

현행 3개 비통합 가공 경로(`pkg/feature`, `pkg/declared` EAV, `pkg/capture`/`internal/projection` 50ms 폴링)를 명확한 책임의 **3-Tier Derived Pipeline**으로 통합한다.

| 계층 | 실행 시점 & 트랜잭션 | 데이터 소유 & Reorg | 핵심 개선 사항 |
|---|---|---|---|
| **Tier 1: In-Block Deterministic Features** (`pkg/feature`) | 단일 Writer의 블록 트랜잭션 내부(동기) | 블록과 원자적 Commit & 128블록 Undo + `OnRollback` | • **`BlockArtifactBag` 도입**: `dex.trades` 등이 생성한 도메인 산출물을 메모리에 기록하고, 후행 `agg.candles`/`agg.timeseries`(`Follower.After()`)가 DB 재조회(`pgx.Batch` 플러시) 없이 즉시 소비.<br>• `b.Model`/`b.Receipts` 전용화(`b.Geth` 제거), `BytecodeSize` 버그 수정, 미연결 `token.holders` 및 `internal_transactions` 정식 연결.<br>• `dex.orderbook`을 가짜 `Feature`에서 `APIService` 계약으로 분리. |
| **Tier 2: Typed Relational Declared Tables** (`pkg/declared` v2) | 블록 트랜잭션 내부(로그 기반, `declared` 모드 포함) | 테이블별 `OnPart` 독립 backfill + `undo_by_height` | • EAV `records`/`record_keys`(해시 등가조회 전용)를 **실제 PostgreSQL 테이블(`declared_<name>`)**로 컴파일(타입 컬럼, 복합 B-tree 인덱스, 범위·정렬·JOIN 지원).<br>• 생성된 테이블을 `pkg/query.SchemaCatalog`·GraphQL·OpenRPC·MCP에 자동 노출.<br>• 전역 `attached sync.Map` 제거(DI 주입). |
| **Tier 3: Async Materialized Projections** (`pkg/projection`) | 블록 Commit 이후 Outbox 소비(비동기). 같은 프로세스(`all`)는 커넥션 없는 인메모리 신호(`OutboxBus.Notify()`), 별도 프로세스는 폴링 또는 Primary 연결 시 opt-in `LISTEN/NOTIFY`(§5.6) | 독립 `projection_cursors`, 독립 트랜잭션, Reorg 보상/재계산 | • `internal/projection/summary.go`의 하드코딩 3-worker switch와 50ms 폴링을 **확장 가능한 `ProjectionRegistry` + 커밋 신호 깨움**으로 교체(같은 프로세스는 인메모리 신호, 별도 프로세스는 폴링 또는 opt-in `LISTEN/NOTIFY`).<br>• `capture_records` JSON KV 대신 정규화 프로젝션 테이블 사용.<br>• 온체인 이상 감지(`pkg/anomaly`), 주소 리스크 프로파일, 교차 컨트랙트 플로우 집계, MEV/유동성 분석을 이 계층의 1급 플러그인으로 실행(수집 쓰기 지연 영향 0ms). |

---

### 5.5 규격화 API·프로토콜 버전 호환·OpenRPC 1.3.2

#### 1. 단일 진실 원천(SSOT) 기반 `MethodSpec` & OpenRPC 1.3.2 자동 생성

> **구현하며 바뀐 것 (Phase 6).** 아래와 다르면 [V2-P6 계획](../codemine/runs/20261218-refactoring-v2/v2-p6/plan.md)의 §4, §11과 `docs/API.md`를 따른다.
>
> - 프로토콜 버전은 경로로만 정한다. `/rpc`와 `/rpc/v1`이 v1이고 `/rpc/v2`가 v2다. `/v1/rpc`와 버전 헤더는 없다.
> - v1은 이름 있는 객체만 받는다. `[obj]`는 받지 않는다. v1 번역기와 `Deprecation`, `Sunset` 헤더는 만들지 않았고 Phase 3B 뒤에 다시 정한다.
> - WS `eth_subscribe`와 `eth_getBalance`는 넣지 않았다. 표준 메서드는 색인한 데이터로 답하는 읽기 일부다.
> - 구독 문서는 이미 쓰는 `graphql/language/parser`로 읽는다. `gqlparser`는 의존성이 아니다.
> - 현행 GraphQL 스키마의 입력은 `String` 그대로 두고 인자를 해석기 경계에서 검증한다. 이름 있는 입력 스칼라는 계약 변경이다.
> - `Transaction.feeDelegation`, `Block.wbft`, `Block.beaconSlot`, `ERC20Transfer.token`은 새 필드라서 넣지 않았다. 로더는 `Transaction.receipt`가 쓰는 하나뿐이다. `AnomaliesByTx`는 Phase 7의 것이다.
> - 스냅샷이 노드 호출 동안 열려 있던 문제는 실행 모드에만 있었다.
> - `graphqlSchemaHash`는 스키마 텍스트의 해시이고 핸들러를 만들 때 한 번 계산한다.
> - 플레이그라운드는 체인마다 자기 엔드포인트를 쓴다.

현행 `pkg/api/jsonrpc/methods.go:120-253`의 60 분기 `switch`와 비타입 `MethodFunc`를 제거하고, 모든 JSON-RPC 메서드(표준 `eth_*` + 인덱서 `idx_*` + 체인 확장 `wbft_*`/`wemix_*`/`stablenet_*`/`beacon_*` + `notify_*`)를 **단일 `MethodSpec[Req, Res]` 레지스트리**로 통합한다.

```go
type MethodSpec[Req any, Res any] struct {
    Name           string         // 예: "eth_getBlockByNumber", "idx_queryTransactions"
    Aliases        []string       // v1 하위 호환 별칭 (예: "getBlock")
    Namespace      string         // "eth" | "idx" | "wbft" | "wemix" | "stablenet" | "beacon" | "notify"
    MinVersion     ProtocolVer    // V1 | V2
    MaxVersion     ProtocolVer    // 0 = current
    ParamStructure ParamStructure // "by-position" | "by-name" | "either"
    Access         AccessMode     // ReadOnly | Mutation
    RequiredScope  AuthScope      // ScopePublicRead | ScopeAgentRead | ScopeNotifyWrite | ScopeAdminABI
    Summary        string
    Deprecated     *DeprecationInfo // ReplacedBy, SunsetDate
    Errors         []ErrorDescriptor
    Handler        func(ctx context.Context, deps MethodDeps, req Req) (Res, *Error)
}
```

- **OpenRPC 1.3.2 스펙 준수 (`rpc.discover` & `GET /openrpc.json`)**:
  - 서버 기동 시 링크된 체인 프로필 + 활성 Feature + 요청된 프로토콜 버전에 따라 `MethodSpec`의 Go 타입(`Req`/`Res` 구조체 태그)에서 JSON Schema와 OpenRPC 1.3.2 문서를 **결정적으로 자동 생성**해 `atomic.Pointer`에 캐시한다.
  - `rpc.discover` 메서드 및 `GET /v{N}/openrpc.json`, `GET /chains/{id}/v{N}/openrpc.json`으로 즉시 제공하며, 표준 `rpc_modules` 메서드도 지원한다.
  - 기존 수동 관리 리스트(`pkg/app/testdata/api/jsonrpc-methods.txt`)의 드리프트(`notification_checkExpressions` 누락 등)가 원천 불가능해진다.

#### 2. 표준 규격 준수 및 내부 프로토콜 버전 하위 호환 규칙

| 계층 | 규격 및 버전 정책 | 하위 호환 보장 메커니즘 |
|---|---|---|
| **표준 Ethereum JSON-RPC** | `eth_chainId`, `eth_blockNumber`, `eth_getBlockByNumber/Hash`, `eth_getTransactionByHash`, `eth_getTransactionReceipt`, `eth_getBalance`, `eth_getLogs`, `eth_new*Filter`/`eth_getFilter*`, `net_version`, `web3_clientVersion`, `rpc_modules`, WS `eth_subscribe` 완비. JSON-RPC 2.0 엄격 준수(미존재 시 `null`, notification 무응답, hex 수량). | 기존 7개 `eth_*` 메서드 동작 유지하되 `eth_getLogs` 범위/행 상한 및 안전한 필터 ID 적용 |
| **내부 프로토콜 v1 (`v1`, Legacy)** | 경로 `/v1/rpc` 또는 헤더 `X-Indexer-Protocol-Version: 1` (기본 `/rpc`는 마이그레이션 유예 기간 동안 v1 별칭 허용). 기존 `getLatestHeight`, `getBlock`, `getTxResult`, `getTxReceipt` 및 named-object / `[obj]` 파라미터 수용. | **Anti-Corruption Translator Layer**: v1 요청을 v2 내부 핸들러로 번역하고, 응답에 RFC 8594 `Deprecation: true`·`Sunset` 헤더와 프로메테우스 `api_deprecated_method_calls_total` 지표 기록 |
| **내부 프로토콜 v2 (`v2`, Canonical)** | 경로 `/v2/rpc` 또는 헤더 `X-Indexer-Protocol-Version: 2`. 통일된 네임스페이스(`idx_*`, `wbft_*`, `wemix_*`, `beacon_*`), 통일된 `by-name` 파라미터, 통일된 키셋 커서(`after`/`nextCursor`), 표준화된 에러 코드 테이블, `schemaVersion`/`protocolVersion` 응답 메타데이터. | **Breaking Change 금지 원칙**: v2 내 필드 추가/선택 인자 추가만 허용; 제거·타입 변경 시 반드시 v3 신설 + 최소 2개 릴리스 Deprecation 유예 |
| **버전 메타데이터 (`GET /version`)** | 하드코딩 `"1.0.0"` 제거 → `buildVersion`, `gitCommit`, `protocolVersions: ["1","2"]`, `defaultProtocolVersion`, `openrpcVersion: "1.3.2"`, `graphqlSchemaHash`, `chainProfile`, `enabledFeatures` 반환 | 기존 `version`/`name` JSON 키 보존 |

---

### 5.6 Frontend 최적화 WebSocket 및 GraphQL 집계 엔진

#### 1. 대량·고빈도 지속 전달을 위한 통합 WebSocket 스트리밍 엔진 (`pkg/stream` v2)

현행 3개 분열된 WebSocket 경로(`/graphql/ws`, `/v1/subscriptions/stream`, 미연결 좀비 `/ws`)를 정리하고, **`pkg/stream` v2** 단일 고성능 엔진 위로 통합한다.

- **좀비 `/ws` 허브 폐기**: `internal/api/websocket/`(생산자 0건, send-on-closed-channel 패닉, `\n` 프레임 결합, `HealthOnly` 가드 우회)을 Phase 0에서 `HealthOnly` 가드 뒤로 격리하고, Phase 6에서 폐기·제거한다.
- **역색인(Inverted Subscription Index) 기반 O(matched) 라우팅**:
  - `pkg/stream/Engine.Publish`의 단일 고루틴 O(N_subs) 선형 스캔을 `atomic.Pointer[SubscriptionIndex]` 기반 역색인(`kind -> address -> topic0 -> market -> []*Sub`)으로 교체한다. 구독자 10,000명·필터 50,000건에서도 이벤트당 매칭 비용을 O(일치 구독자 수)로 줄인다.
- **대량 스트림 최적화 (High-Volume Frontend Delivery)**:
  - **적응형 마이크로 배칭 & 코얼레싱(Adaptive Micro-Batching)**: 고TPS 체인에서 프레임당 렌더링 폭주를 막기 위해 클라이언트 협상 옵션(`batchIntervalMs: 0..250`, `maxBatchSize: 1..200`, `coalesce: "latest"|"none"`)을 지원한다.
  - **선택적 압축 및 바이너리 프레이밍**: `permessage-deflate`(RFC 7692, 압축 폭탄 방어 크기 제한 포함) 및 대량 스캔/호가창용 `/v2/ws/stream` JSON-Array / CBOR 엔벨로프를 지원한다.
  - **재연결 폭풍(Reconnect Storm) 방어**: `failAll` 동시 절단 대신 개별 큐 격리를 유지하고, `SubscribeFrom(fromSequence)` 캐치업 시 **동시 캐치업 세마포어 + 공유 시퀀스 링캐시(Singleflight Outbox Read)**로 DB 쿼리 폭주를 차단한다.
  - **크로스 프로세스 저지연 (`LISTEN/NOTIFY`, opt-in)**: 현행 `node.role: api` 프로세스는 `Indexer.PollInterval`(설정 시) 간격으로 outbox를 폴링하고, 설정이 없을 때만 `stream.DefaultPoll`(1초)을 쓴다(`pkg/app/role.go:69-74`, `pkg/stream/outboxbus.go:18`). Primary에 연결된 별도 `api`/`projection` 프로세스는 opt-in으로 `LISTEN indexer_outbox` 알림을 받아 폴링 대기를 줄일 수 있다(폴링은 안전 폴백으로 유지). 이때 `LISTEN` 전용 1커넥션을 그 프로세스의 `max_conns` 예산에 명시 산입한다(예: 쿼리 3 + `LISTEN` 1 = 4). PostgreSQL Streaming Replication Standby에서는 `LISTEN/NOTIFY`가 Primary로부터 전파되지 않으므로, Replica에 붙은 `api` 프로세스는 `LISTEN`을 쓰지 않고 폴링을 유지한다. `ingest`/`all` 프로세스의 `pool4`에서는 `LISTEN`을 열지 않는다(§5.3).
  - **메모리·안전성 수정**: `Conn.Take()`에 `clear(c.queue)` 적용, `/v1/subscriptions/stream`에 `SetReadLimit(64 KiB)` 적용, 전역 연결 수(`MaxConnections`) 및 연결당 구독 수(`MaxSubsPerConn`) 상한 적용, `api.Server.Stop()`에서 `gqlSubServer.stopEngine()` + `CloseGoingAway` 정상 종료 수행.
- **AST 기반 GraphQL Subscriptions 정합화**:
  - `subscription.go`의 수기 `containsHelper` 문자열 검색을 **실제 GraphQL AST 파서(`gqlparser` 또는 `graphql/language/parser`)**로 교체한다.
  - 선택 필드(Selection Set) 프로젝션과 쿼리와 100% 동일한 스칼라 타입(BigInt/Hex를 JSON Number가 아닌 String으로 일관 직렬화)을 강제한다.
  - 스키마에 `fromSequence`, `filter`, `chainConfig`, `validatorSet`를 공식 선언하고, `Sec-WebSocket-Protocol`에서 미구현 `graphql-ws` 광고를 제거하거나 정식 어댑터를 연결한다.
- **브라우저 안전 WebSocket 인증 (WS Ticket Exchange)**:
  - 브라우저 `WebSocket` API는 커스텀 `X-API-Key` 헤더를 보낼 수 없다. `?api_key=` URL 누출을 제거하기 위해 `POST /v1/auth/ws-ticket`(헤더 `X-API-Key` 인증 → 30초 유효 1회용 불투명 티켓 발급 → `ws://.../v1/subscriptions/stream?ticket=<one-time-token>` 또는 `graphql-transport-ws`의 `connection_init.payload.authToken`) 패턴을 도입한다.

#### 2. 다중 RPC 단일 집계 GraphQL 엔진 (Zero N+1 & Snapshot Isolation)

프론트엔드가 블록·트랜잭션·영수증·토큰·수수료 대납·WBFT 합의·이상 징후를 여러 번의 RPC 호출 없이 **단 한 번의 GraphQL 쿼리**로 가져가도록 구조를 혁신한다.

1. **요청 스코프 DataLoader 계층 (`pkg/api/graphql/dataloader`)**:
   - 모든 GraphQL 요청 컨텍스트에 지연 배치 로더(`BlockByNumber`, `TxByHash`, `ReceiptByTxHash`, `ReceiptsByBlock`, `TokenMetadataByAddr`, `FeeDelegationByTx`, `WBFTByBlock`, `ContractVerificationByAddr`, `AnomaliesByTx`)를 주입한다.
   - `Transaction.receipt`, `Transaction.feeDelegation`, `Block.wbft`, `Block.beaconSlot`, `ERC20Transfer.token` 필드에 정식 `Resolve` 함수를 연결해 모든 쿼리 경로(REST `/v1/addresses/{addr}/transactions` 포함)에서 `receipt` 누락 버그를 해결하고 N+1 쿼리를 단일 `ANY($1)` SQL 배치로 통합한다.
2. **Selection-Set 인지형 지연 집계 & DB 스냅샷 분리**:
   - `resolveAddressOverview`(219L, 16+ 순차 I/O)를 분해해 `Address` 객체의 각 필드(`balance`, `txCount`, `recentTransactions`, `tokenBalances`, `verification`, `eip7702`, `riskSummary`)가 **클라이언트가 실제로 요청한 필드만** 평가하도록 전환한다.
   - **핵심 경합 해소 (DB Snapshot vs External RPC 분리)**: `executeParsed`가 모든 GraphQL 쿼리에 무조건 DB 스냅샷을 점유한 채 `rpcProxy`(`eth_call`, `debug_traceTransaction`)를 호출하던 치명적 병목을 해결한다. 쿼리 실행 전 AST를 분류하여 **순수 DB 필드는 짧은 `WithQuerySnapshot`에서 일괄 로드**하고, **외부 노드 RPC 필드는 DB 트랜잭션 반환 후** 별도 `RPC5` 예산 내에서 실행한다.
3. **스키마 단일 진실 원천화 & 프론트엔드 26건 불일치 해소**:
   - 미사용 `gqlgen`(`go.mod:8`)과 3,772라인 드리프트 파일 `pkg/api/graphql/schema.graphql`을 제거한다.
   - `types.go`(1,704L)를 도메인별 파일(`types_core.go`, `types_tx.go`, `types_token.go`, `types_aa.go`, `types_stats.go` 등)로 분해하고, 전역 가변 `*graphql.Object` 대신 `TypeRegistry` 인스턴스 빌더를 사용한다.
   - `Address`, `Hash`, `BigInt`, `Bytes` 커스텀 스칼라에 실제 형식 검증(`ParseValue`/`ParseLiteral`)을 적용한다.
   - `known-invalid.txt`의 26개 프론트엔드 쿼리 중 AA/모듈/주소/RPCProxy 필드는 **v1 `@deprecated` 호환 별칭** 또는 `docs/FRONTEND_MIGRATION.md`의 26/26 완전 마이그레이션 가이드로 해소하고, `ContractVerifier`를 `HandlerOptions`에 정식 연결해 `verifyContract` mutation 불능 버그를 수정한다.
   - `pkg/api/server.go`(단일 체인)와 `pkg/api/chains.go`(멀티체인)의 중복 라우트/미들웨어 조립을 단일 `ChainRouterBuilder`로 통합하여 멀티체인에서 `Playground` 경로(`/chains/{id}/graphql`), `RPCProxy`, `REST` 일관성을 확보한다.

---

### 5.7 AI Agent 확장 계층·온체인 이상 현상 감지·MCP 서버

#### 설계 철학: Strict Read-Only Isolation & Defense-in-Depth

AI Agent와 MCP는 운영 인덱서 쓰기 경로(`pool4` 인제스트, RPC5 예산, 변이 API)에 **어떠한 쓰기 권한이나 부하 전파도 허용하지 않는 격리된 읽기·분석 플레인**으로 설계한다.

```mermaid
flowchart LR
    subgraph Sources["Committed Indexed Data (Read-Only)"]
        PG["PostgreSQL Read Replica / Bounded Snapshot"]
        OUT["Durable Outbox (In-Mem Signal / Poll / Opt-in LISTEN)"]
    end

    subgraph Anomaly["On-Chain Anomaly Engine (pkg/anomaly)"]
        DET["Deterministic + Statistical Detectors (Tier-3 Projection)"]
        SCORE["Risk Scoring and Evidence Graph Builder"]
        ATBL["anomalies + anomaly_evidence Tables (Reorg-Aware)"]
    end

    subgraph AgentPlane["AI Agent and MCP Delivery (pkg/ai, pkg/mcp)"]
        PACK["Token-Budgeted Context Packager"]
        GUARD["Prompt-Injection Sanitizer + RBAC + Cost Quota"]
        MCPHTTP["MCP Streamable HTTP/SSE (/mcp, /chains/{id}/mcp)"]
        MCPSTDIO["MCP stdio CLI (indexer mcp)"]
    end

    LLM["External LLM Agents / Security Copilot"]

    OUT --> DET
    PG --> DET
    DET --> SCORE
    SCORE --> ATBL
    PG --> PACK
    ATBL --> PACK
    PACK --> GUARD
    GUARD --> MCPHTTP
    GUARD --> MCPSTDIO
    MCPHTTP <--> LLM
    MCPSTDIO <--> LLM
```

#### 1. 온체인 이상 현상 감지 엔진 (`pkg/anomaly/`)
- **실행 계층**: Tier-3 비동기 프로젝션 워커(`anomaly.detector.v1`)로 동작하며, 기존 `internal/nativeobserve`(디스크/WAL 인프라 감시)와 완전히 분리된 **온체인 보안·행동 이상 감지 도메인**을 소유한다.
- **플러그인형 감지기 인터페이스 (`Detector`)**:
  ```go
  type Detector interface {
      ID() string
      Category() AnomalyCategory // "defi_exploit" | "consensus" | "governance" | "account_behavior" | "network_dos"
      AnalyzeBlock(ctx context.Context, view BlockAnalysisView, baseline RollingBaseline) ([]AnomalyFinding, error)
  }
  ```
- **내장 감지기 카탈로그 (결정적 규칙 + 통계적 기준선 결합)**:
  1. **DeFi·자산 이상**: 단일 트랜잭션 내 플래시론 + 다중 풀 급격한 잔액/유동성 이탈(Rug-pull/Exploit 휴리스틱), 비정상 대량 전송(주소/토큰별 EWMA/Z-Score 급등), 비정상 대량 ERC-20 `Approval`/`Permit` 스윕 패턴, 반복적 샌드위치/MEV 패턴.
  2. **거버넌스·시스템 컨트랙트 이상**: `go-stablenet`/`go-wbft`/`go-wemix`의 긴급 정지(`EmergencyPause`), 대규모 민팅/소각 급증, 블랙리스트 대량 변경, 검증자/민터 권한 급변, EIP-1967 프록시 구현체 변경(`Upgraded`).
  3. **합의·네트워크 이상**: WBFT 라운드 체인지 급증·서명 참여율 급락·동일 높이 이중 제안 징후, 비정상 깊이 Reorg(예: >3블록), 가스 사용률/실패 트랜잭션 비율 급등(스팸/DoS), Go CL 슬래싱(`ProposerSlashing`/`AttesterSlashing`)·미스드 슬롯 급증.
  4. **사용자 정의 CEL 이상 규칙 확장**: 기존 `internal/notifications/expression.go`의 CEL 엔진에 안전한 **읽기 전용 집계 함수(`windowAvg`, `zScore`, `txCountInWindow`)**를 선택 확장해 운영자가 코드 수정 없이 새 이상 패턴을 선언할 수 있게 한다.
- **Reorg 정합성**: 모든 `anomalies` 레코드는 `(chain_id, block_number, block_hash)`에 바인딩되며, Reorg 발생 시 `invalidated_by_reorg = true`로 마킹하고 `anomaly.reorg_invalidated` 이벤트를 발행한다(사후 감사 추적을 위해 하드 삭제 대신 상태 전이).

#### 2. AI Agent 확장 계층 (`pkg/ai/`)
- **DB 직접 접근 추상화 (`AgentDataFacade`)**: AI Agent가 복잡한 SQL이나 78개 테이블을 직접 알 필요 없이, `pkg/query.QueryEngine` 위에서 **의미론적 엔티티 요약(Entity Dossier)**과 **구조화된 자금 흐름 서브그래프(Bounded Fund-Flow Graph, 최대 depth=3 / nodes=100)**를 토큰 예산(예: 4K~16K chars) 내에 맞춰 결정적으로 직렬화해 반환한다.
- **LLM 외부 연동 훅 (Human-in-the-Loop)**:
  - 인덱서 코어에 특정 상용 LLM SDK를 하드코딩하지 않는다. 대신 **표준 MCP 서버 + Webhook/Outbox 스트림(`anomaly.detected`) + 선택적 `AgentEnricher` SPI**를 제공하여, 외부 LLM 에이전트(보안 트리아지 봇, 탐지 분석기)가 이상 징후를 수신→MCP로 추가 온체인 증거 조회→트리아지 리포트/권고안을 외부 시스템에 기록하거나 인간 승인 후 CEL 알림 규칙으로 반영할 수 있게 한다.

#### 3. Native MCP (Model Context Protocol) 서버 (`pkg/mcp/`)
- **전송 계층**:
  - **Streamable HTTP / SSE**: `/mcp` 및 멀티체인 `/chains/{id}/mcp` (기본 **비활성**, `mcp.enabled: true` opt-in).
  - **`stdio` CLI 모드**: `indexer mcp --config config.yaml` (`node.role: api` 읽기 전용 DB 연결로 로컬 IDE/보안 에이전트 연동).
- **MCP Primitives 카탈로그**:
  - **Tools (100% Read-Only, JSON Schema 검증)**:
    - `indexer_get_status`: 체인 프로필, 색인 높이, 최종성, 지연(lag), 활성 기능/테이블.
    - `indexer_get_block`: 정규화 블록 + WBFT/WEMIX/CL 메타데이터 요약.
    - `indexer_get_tx_bundle`: 단일 호출로 트랜잭션 + 영수증 + 디코딩된 로그 + 내부 호출(가용 시) + 수수료 대납 + 관련 이상 징후 통합 반환.
    - `indexer_query_relational`: 화이트리스트 `QuerySpec` 기반 안전 JOIN/필터/페이지 조회(원시 SQL 입력 원천 불가).
    - `indexer_get_address_dossier`: 잔액, 활동 요약, 주요 토큰, 배포/호출 컨트랙트, 최근 이상 이력.
    - `indexer_trace_fund_flow`: 특정 주소/트랜잭션 기준 바운딩된 자금 이동 그래프(ERC-20 + Native, `maxDepth<=3`, `maxEdges<=100`).
    - `indexer_list_anomalies` / `indexer_get_anomaly_evidence`: 감지된 이상 현상 목록·증거 체인 조회.
    - `indexer_search_contracts`: 컨트랙트/토큰 메타데이터 및 검증된 ABI 조회.
    - `indexer_dry_run_cel`: 이상/알림 CEL 조건식 안전 시뮬레이션(캐시 오염 없는 ephemeral evaluator).
  - **Resources**: `indexer://chains`, `indexer://chain/{id}/schema/relational`, `indexer://chain/{id}/schema/openrpc`, `indexer://chain/{id}/schema/graphql`, `indexer://chain/{id}/anomalies/recent`, `indexer://chain/{id}/contract/{addr}/abi`.
  - **Prompts**: `triage_anomaly`, `investigate_exploit_tx`, `audit_address_risk`, `propose_cel_guard`.

---

### 5.8 CISO 관점 시큐어 코딩 및 데이터 오염·조작 방어 가드

웹3 CISO·시큐어 코딩 관점에서 인덱서의 위협 모델을 **5개 공격 표면(Trust Boundaries)**으로 분해하고 구체적 코드 가드를 설계한다.

| 공격 표면 | 식별된 위협 (현행 실측 취약점 포함) | 시큐어 코딩 가드 및 구조적 해결책 |
|---|---|---|
| **TB-1. 수집/P2P/RPC 입력 (데이터 오염·조작)** | • JSON-RPC/nodefeed에서 `TxRoot`/`ReceiptRoot`/`Bloom`/`GasUsed` 미검증 → 악의적 RPC의 가짜 `Transfer` 로그 주입 가능<br>• `DecodeOpaque`의 무검증 해시·송신자 수용<br>• `ethpeer` 10 MiB 한계·reorg 캐시 삭제 버그·`serve` `LimitReader` 누락<br>• `evm.go:307` nil `h.Number` 패닉, `systemcontracts/codec.go` 슬라이스 패닉 | • **전 수집 경로 암호학적 Commitment 검증 의무화**: RPC·P2P·nodefeed·era1 모두 `evmdata.VerifyBlockCommitments`(TxRoot, UncleHash, WithdrawalsRoot, ReceiptRoot, 누적 가스, LogsBloom) 통과 필수.<br>• 미지원 트랜잭션 타입의 `DecodeOpaque` 수용은 문서화된 현행 기본 동작이다(`evm.go:231-235,266-295`, `docs/CHAIN_CUSTOMIZATION.md`). 이를 거부하는 `strict_decoding`(코드에 아직 없음)은 버그 수정이 아니라 기본 동작 변경이므로 Phase 0에서 분리한 별도 계약 변경 항목으로 둔다. 처음에는 기본 `false`로 도입하고 `Opaque` 수용 시 경고와 메트릭을 남긴다. 기본값 전환은 이행 기간 후 별도로 결정한다. V2-POST-1부터 `stablenet`과 `arc` profile은 설정 없이 모르는 유형의 블록을 거부한다. 거부를 켜지 않은 profile(`evm`과 외부 profile)은 `Opaque`로 받고 거래 루트와 영수증 루트를 건너뛴다.<br>• 모든 RLP/바이너리 코덱에 사전 크기·카디널리티 상한 + 잔여 바이트 검증 + Go Fuzzing(`go test -fuzz`) 의무화.<br>• P2P 정적/인증 피어 정책·EIP-2124 포크 필터·피어 오동작 감점·격리 유지. |
| **TB-2. 저장소 & 동적 SQL 쿼리 (SQLi / 풀 고갈)** | • 동적 JOIN 추가 시 `ORDER BY`/컬럼/테이블 SQL 인젝션 위험<br>• `exec_call_range.go` 등의 `bytea→jsonb` 풀스캔<br>• 분석 쿼리의 `pool4` 예약 슬롯 점유 | • `pkg/query.SchemaCatalog` 화이트리스트 기반 AST 컴파일러(호출자 원시 SQL 0%).<br>• **CI 정적 AST SQLi 가드 (`sql_static_security_test.go`)**: `pkg/storage/postgres`와 `pkg/query`에서 문자열 결합(`+`, `fmt.Sprintf`) SQL 쿼리 생성을 허용 목록 외 전면 차단.<br>• 모든 쿼리에 `SET LOCAL statement_timeout`, `LIMIT` 상한, `QueryExecModeExec`(서버 파라미터 바인딩) 유지. |
| **TB-3. 공개 API (DoS / 인증 우회 / 데이터 위변조)** | • **93% 퍼지 바이트코드 검증** + 미인증 `verifyContract` 덮어쓰기<br>• **무해시 `solc` 다운로드 RCE** + 타임아웃 우회 + `h.jobs` 누수<br>• 미인증 `setContractABI`/`deleteContractABI`/`registerContract`<br>• GraphQL **$2^{30}$ Fragment DAG Bomb** + 바디 크기 무제한 + `pageSize=1` 우회<br>• `eth_getLogs` OOM + 배치 100배 rate-limit 우회 + 8비트 필터 ID 충돌<br>• `ratelimit.limiters`·`expressionCache` 무제한 맵 OOM<br>• 기본 CORS `*` + 스킴 미검사 Origin + `?api_key=` URL 누출 | • **검증기 보안**: 93% 유사도 폴백 **완전 제거**(메타데이터 스트립+immutable 마스킹 정확 일치만 허용), `solc` 공식 `list.json` SHA-256 핀 검증 + temp-file 원자적 rename + `EVMVersion` 화이트리스트 + `MaxCompilationTime` 강제 + bounded 워커 풀 & TTL.<br>• **RBAC API Key 모델**: `api.keys`에 `scopes` 도입(`public_read`, `agent_read`, `notify_write`, `admin_abi`, `admin_verify`, `ops_admin`) 및 `EnableAPIKeyAuth` 설정 정식 연결; 모든 쓰기/ABI/검증/알림 API 인증·인가 필수.<br>• **GraphQL/RPC/WS DoS 가드**: `costWalker` 프래그먼트 메모이제이션, `/graphql` `MaxBytesReader(1 MiB)`, 기본 페이지 크기 반영, `eth_getLogs` 최대 블록 범위(10,000)·최대 행(10,000) 강제, 배치 요청 항목별 rate-limit 차감 + `ctx.Err()` 체크, `crypto/rand` 128비트 필터 ID, LRU 상한 맵(rate limiter 65,536 / CEL cache 4,096), `SetReadLimit` 전 WS 적용.<br>• **HTTP 보안 헤더 & CORS**: 기본 `AllowedOrigins` 안전화(명시적 설정 권고), `Scheme+Host` Origin 검증, `X-Content-Type-Options: nosniff`, `X-Frame-Options: DENY`, `Referrer-Policy: no-referrer`, Playground 비활성화 옵션 및 SRI 고정, 로그 URL 자격증명 전면 마스킹(`redactURL`). |
| **TB-4. 외부 송신 (SSRF / SMTP Injection)** | • **SMTP CRLF 헤더 인젝션** (`email.go:131-142,282-305`) + 타임아웃 없는 `tls.Dial`<br>• IPv6 `2002::/16`(6to4)·`2001::/32`(Teredo)·`::ffff:0:0:0/96` SSRF 누락, `WebhookHeaders` 시스템 헤더 덮어쓰기 | • `net/mail.ParseAddress` + 모든 이메일 헤더 `\r`/`\n` 원천 거부 + `tls.Dialer` ctx/타임아웃 강제.<br>• IPv6 특수 대역 차단 추가, `AllowedHosts` 포트 분리 및 대소문자 정규화, 예약 헤더(`Content-Type`, `X-Webhook-*`) 덮어쓰기 금지. |
| **TB-5. AI Agent & MCP (Prompt Injection / 권한 상승)** | • 온체인 토큰명·로그 문자열·검증된 소스코드에 심어진 **간접 프롬프트 인젝션(Indirect Prompt Injection)**<br>• 에이전트 재시도 루프에 의한 DB/RPC 자원 고갈<br>• 에이전트 토큰의 변이 API 오남용 | • **구조화 데이터 격리(Data-vs-Instruction Boundary)**: 모든 온체인 자유 텍스트 필드를 제어문자 제거·길이 절단(예: 1 KiB)·`untrusted_onchain_data: true` 메타데이터가 포함된 JSON 래퍼로 봉인.<br>• **Strict Read-Only + DB-Only**: MCP 도구에 쓰기/변이 기능과 `RPC5` 외부 노드 호출을 노출하지 않음.<br>• **에이전트 전용 쿼터**: 키별 분당 호출 수·동시성(기본 2)·응답 바이트(64 KiB)·SQL 타임아웃(2s) 하드 상한. |

---

### 5.9 인지 심리학·UX 기반 Frontend 개발자 가이드 설계

프론트엔드 개발자(탐색기/스캔/대시보드 팀)가 백엔드 Go 소스를 한 줄도 읽지 않고도 정확하고 고성능으로 연동할 수 있도록, **인지 부하 이론(Cognitive Load Theory)**과 **Diátaxis 4분면 문서 프레임워크**를 적용한 문서 체계를 설계한다.

1. **인지 심리학적 설계 원칙**:
   - **외재적 인지 부하 제거 (Zero Source-Code Diving)**: 현재 `docs/API.md`의 "상세는 `pkg/api/jsonrpc` 코드를 확인하라"는 지시를 전면 폐기하고, 런타임에서 자동 생성되는 **기계 판독 스펙 4종**(OpenRPC JSON, GraphQL SDL, REST OpenAPI 3.1, WebSocket AsyncAPI 3.0)을 단일 진실 원천으로 제공한다.
   - **명확한 멘탈 모델 (Decision Tree)**: 첫 화면에서 프로토콜 선택 기준을 10초 내 파악할 수 있는 의사결정 트리를 제공한다.
     - *다중 엔티티를 1회 요청으로 조합* → **GraphQL (`/graphql`)**
     - *고빈도 실시간 피드(신규 블록·트랜잭션·체결·이상 경보)* → **WebSocket (`/graphql/ws`, `/v2/ws/stream`, `/v1/subscriptions/stream`)**
     - *캐시 가능한 고정 대시보드·목록 폴링* → **REST (`/v1/...`, ETag/Cache-Control)**
     - *지갑·Web3 SDK(`viem`/`ethers`) 표준 연동 또는 스펙 기반 RPC* → **JSON-RPC (`/v2/rpc`, `rpc.discover`)**
   - **점진적 공개 (Progressive Disclosure)**: 5분 빠른 시작 → 프로토콜별 레시피 → Reorg/Backpressure 엣지 케이스 → 전체 레퍼런스 순으로 계층화한다.
   - **타입·일관성 놀람 최소화 (Principle of Least Astonishment)**: 쿼리와 구독 간 스칼라 타입 불일치(기존 Number vs String)와 `Transaction.receipt` null 함정을 코드 수준에서 먼저 제거하고, 큰 정수(`BigInt`), 16진수(`Hash`/`Address`), 타임스탬프(ISO-8601/Unix), 커서 불투명성 규약을 한 장의 치트시트로 고정한다.

2. **프론트엔드 개발자 가이드 문서 구성 (`docs/frontend/` 신설 계획)**:
   - `docs/frontend/README.md`: 10초 프로토콜 선택 의사결정 트리, 인증(공개/API Key/WS Ticket), 멀티체인 경로 규칙(`/chains/{id}/...`), 에러 코드 및 `scannedThrough`/부분 커버리지 UI 처리 원칙.
   - `docs/frontend/QUICKSTART_TS.md`: TypeScript + `graphql-codegen` + OpenRPC 타입 생성 + `viem` 연동 5분 예제.
   - `docs/frontend/GRAPHQL_AGGREGATION.md`: 다중 RPC를 단일 GraphQL 쿼리로 집계하는 탐색기 실전 쿼리 패턴(블록 상세, 주소 오버뷰, 토큰+잔액+전송, WBFT/FeeDelegation/Beacon 확장 프래그먼트, 복잡도 예산 계산).
   - `docs/frontend/WEBSOCKET_STREAMING.md`: 대량 스트림 수신 패턴(스냅샷 `streamSequence` → `fromSequence` 무손실 재개 상태 머신, `SLOW_SUBSCRIBER`/`SEQUENCE_TOO_OLD` 복구 UX, 마이크로 배칭 설정, Reorg 시 UI 롤백/배지 표시 패턴, 브라우저 WS 티켓 인증).
   - `docs/frontend/JSONRPC_AND_OPENRPC.md`: `rpc.discover` 활용, v1→v2 프로토콜 버전 전환 가이드, 표준 `eth_*` 및 체인 확장 메서드 레퍼런스.
   - `docs/frontend/MIGRATION.md`: `pkg/app/testdata/frontend/known-invalid.txt`의 **26개 깨진 쿼리 전수**에 대한 Before/After 1:1 마이그레이션 표(기존 4/26 누락 완전 해소).

---

## 6. 불변 아키텍처 계약 (Non-Negotiable Invariants)

본 리팩토링의 모든 단계에서 아래 기존 핵심 계약은 **절대 위반할 수 없는 하드 제약**으로 유지한다.

| ID | 불변 계약 | 코드/문서 근거 |
|---|---|---|
| **INV-1** | 체인/프로세스당 단일 PostgreSQL `pool4`(`MaxConns=4`), 최대 동시 파트 트랜잭션 `part2`(`semaphore(2)`), API 예약 1커넥션(`query_reader.go`), 7개 논리 실행 writer(`blocks/transactions/receipts/logs/accounts/storage/contracts`). 새 DB 풀 임의 증설 금지. `ingest`/`all` 프로세스에는 Read Replica 풀과 `LISTEN` 전용 커넥션도 추가하지 않는다. Replica 조회와 opt-in `LISTEN`은 별도 `node.role: api`/`projection` 프로세스가 자기 단일 풀 예산 안에서 맡는다(§5.3, §5.6). | `AGENTS.md`, `exec_parts.go:24`, `scheduler.go:75-80`, `query_reader.go:24-51` |
| **INV-2** | 체인당 물리 HTTP 요청 상한 `RPC5`(5 attempts/s) — 재시도·페일오버·배치 폴백·canonical 체크·보충 조회 모두 단일 `rpcpool.Pool` 경유. | `AGENTS.md`, `managed_feed.go:71`, `rpcpool/pool.go:112-203` |
| **INV-3** | 정상 EVM 실행 최대 2회(`native_writer` + read-only `collector`), 실행 계정 저널의 잔액 단일 정본성(중복 잔액 투영 금지). | `AGENTS.md`, `CLAUDE.md:209`, `exec_balance.go` |
| **INV-4** | `final NEW uncached canonical → 응답 후 generation fence → COMMIT → exact ACK` 순서 절대 불변. 미공개 파트·`Hello`·오프라인 진단은 어떠한 완료/ACK/GC 권한도 부여하지 않음. | `AGENTS.md`, `exec_publish.go:93-163`, `receiver.go:125-135`, `facts/source.go:181-225` |
| **INV-5** | 단일 `pkg/fetch/writer.go`의 `BeginBlock` 독점 호출(AST 테스트 강제), 블록 단위 원자적 Commit + 128블록 Undo + Outbox 원자성 + `visible_height` 기준 상태 조회 + Rewind 읽기 펜스. | `writer_test.go:70-83`, `reorg.go`, `exec_visible_state.go` |
| **INV-6** | 파라미터 바인딩 SQL + 검증/인용된 식별자, 원본 bootstrap/anchor 불변성, 구분된 raw/native/read epoch vs generation, E2 full-baseline 루트 검증, E3 lease/permit/GC 펜스(TTL 해제 금지), `allow_pruned_state: false` 기본 strict 정책. | `AGENTS.md`, `sql_security_test.go`, `window/gc.go`, `capture/gc.go` |
| **INV-7** | 체인 중립 코어는 특정 체인 프로필·`x/<chain>`을 import하지 않으며, `x/<chain>` 간 상호 import 금지(공유 기능은 `pkg/chains/capabilities/`로 승격). | `pkg/chains/coupling_test.go`, `pkg/storage/assembly_test.go` |
| **INV-8** | 디스크 포맷/프로비저닝, 실제 노드/피어/배포, 운영 GC/복원, 추가 성능 벤치마크는 명시적 범위 변경 전까지 HOLD 유지. 다른 프로젝트·공유 캐시·컨테이너 무변경. | `AGENTS.md`, `docs/analysis/open-items.md` |

---

## 7. 단계별 리팩토링 실행 로드맵 (Strangler Fig / Branch by Abstraction)

각 Phase는 **독립적으로 PR·CI 검증·squash merge 가능한 안전한 증분 단위**이며, 리팩토링 PR과 신규 기능 PR을 엄격히 분리(Two Hats)한다. 한 Phase도 PR 하나가 아니라 위험·도메인 경계별 소형 PR로 나눈다(예: Phase 0은 안전망, Verifier/Compiler, 인증·SMTP·SSRF, API DoS, 수집 무결성, 동시성·설정의 6개 안팎).

| 성격 | Phase | 진행 조건 |
|---|---|---|
| **결함 수정** | Phase 0 | 항목별 RED→GREEN. 바로 착수 가능 |
| **행위 보존 리팩토링** | Phase 1, Phase 2, Phase 3A | 외부 관찰 동작과 저장 형식 불변. Golden/Snapshot/PortTest 기댓값을 바꾸지 않음 |
| **계약 변경·신규 기능** | Phase 3B, Phase 4~8 | 이 문서는 로드맵일 뿐이다. 착수 전 기능별 상세 설계서(plan + checklist)를 따로 작성·합의한다. Phase 4의 실제 피어 접속은 `OPS-02`/`OPS-05` HOLD를 따른다 |

```mermaid
flowchart LR
    P0["Phase 0: Safety Net + P0 Security/Bug Fixes"]
    P1["Phase 1: Dead Code Removal + App/Config/Concurrency Decomp"]
    P2["Phase 2: Chain Capabilities Extraction + Multi-Chain Isolation"]
    P3["Phase 3A: Repo Split + Batched Reads (behavior-preserving) / 3B: PostgreSQL Normalization + QuerySpec Engine (contract change)"]
    P4["Phase 4: Propagation-First P2P Sync + Go CL Adapter + New Chains"]
    P5["Phase 5: Derived 3-Tier Pipeline (ArtifactBag, Declared v2, Projection)"]
    P6["Phase 6: OpenRPC 1.3.2 + Versioned RPC + GraphQL DataLoader + Unified WS"]
    P7["Phase 7: On-Chain Anomaly Engine + AI Agent Plane + MCP Server"]
    P8["Phase 8: Frontend DX Guides + Full Qualification"]

    P0 --> P1
    P1 --> P2
    P1 --> P3
    P2 --> P4
    P3 --> P5
    P3 --> P6
    P4 --> P5
    P5 --> P7
    P6 --> P7
    P6 --> P8
    P7 --> P8
```

### Phase 0: 안전망 강화 및 치명적 보안·정합성·동시성 핫픽스 (선행 필수)
- **목적**: 리팩토링 전 Characterization Test를 보강하고, 감사에서 발견된 실존 CRITICAL/HIGH 취약점과 데이터 손상·레이스 버그를 선제 차단한다.
- **주요 작업**:
  - **안전망 보강**: `TestSchemaSnapshot`의 nil-options 사각지대 해소(전체 모듈 스냅샷 추가), 누락 8개 패키지(`pkg/app`, `internal/multichain`, `pkg/storage`, `pkg/storage/postgres`, `pkg/chainfeed/ethpeer`, `internal/opsguard`, `pkg/api/jsonrpc`, `internal/api/etherscan`)에 `goleak.VerifyTestMain` 추가, `tools/astgraph` 결합도 베이스라인 고정.
  - **P0 보안 핫픽스**: 93% 퍼지 바이트코드 검증 제거, `solc` SHA-256 검증/원자적 rename/`EVMVersion` 화이트리스트/타임아웃 복구/`h.jobs` 바운딩, RBAC 스코프 및 `EnableAPIKeyAuth` 연결(`setContractABI`/`verifyContract`/`registerContract` 인증 강제), SMTP CRLF 차단+타임아웃, GraphQL Fragment DAG 메모이제이션+`MaxBytesReader`+`pageSize` 보정, `eth_getLogs` 범위/행 상한+배치 rate-limit+128비트 필터 ID, JSON-RPC 헤더 commitment 검증+nil `h.Number` 방어, 로그 URL 마스킹, `/v1/subscriptions/stream` `SetReadLimit`, LRU 맵 상한(`ratelimit`, `expressionCache`).
  - **P0 실버그·동시성 수정**: `GetWBFTBlockExtraByHash` PostgreSQL 버그 수정, `address.go:81` `BytecodeSize` 수정, `systemcontracts/codec.go` 경계 패닉 수정, `start.go` 종료 레이스·`closeAfterFailedStart` 역순 종료 수정, `multichain/instance.go` 데이터 레이스·TOCTOU·`trackMetrics` 수정, `writer.go` 블로킹 전송 중 락 보유(`do()`/`close()` 지연) 수정, `filter_manager.go` 데이터 레이스 수정, `RoleIngest` `HealthOnly` 검증 충돌 수정, `log.level` JSON 포맷 무시 수정, `UnsupportedSettings` 및 `multichain/config.go` 복사 버그 수정.

### Phase 1: 데드코드 제거 및 App·Config·MultiChain 원자적 분해 (순수 리팩토링)
- **목적**: 구조 리팩토링 전 노이즈(9,000+ LOC 데드코드)를 제거하고 God Object(`App`, `Config`)를 분해해 이후 변경 비용을 급감시킨다.
- **주요 작업**:
  - **Remove Dead Code**: `internal/eventbus/`(4,878L) 및 미사용 `go-redis`/`kafka-go` 제거, `pkg/api/health.go` `HealthChecker`, `pkg/api/graphql/schema.graphql`(3,772L) 및 `gqlgen`, `jsonrpc/pending_pool.go`, 미연결 `config.go` 레거시 구조체·`processBlockMetadata` 정리. `gqlgen` 제거 PR은 연결된 `Makefile`(`generate`/`tools` 타깃), `tools/tools.go`, `go.mod`/`go.sum`, `CLAUDE.md`를 같은 범위에서 정리해 깨진 Make 타깃과 불일치 문서를 남기지 않는다.
  - **App 분해**: `pkg/app/app.go`(1,570L)를 `BootstrapPipeline`, `IngestRuntime`, `APINodeRuntime`, `MultiChainSupervisor`, `ManagedFeedAssembler`, `ShutdownCoordinator`로 분해(단일 종료 순서 보장, `chainAppConfig` 깊은 복사).
  - **Config 분해**: `internal/config/config.go`(1,827L)를 도메인별 파일(`rpc.go`, `database.go`, `indexer.go`, `api.go`, `notifications.go`, `multichain.go`, `env.go`, `validate.go`)로 분리하고 `app.validateConfig` 중복 제거 + `ChainConfig` 단일화.
  - **AST 결합 게이트 강화**: `coupling_test.go`에 누락 패키지·`execwire/` 포함 및 `tools/astgraph` CI 검사 연동.

### Phase 2: Chain Capability 추출 및 멀티체인 격리 (순수 리팩토링 → 기반 마련)
- **목적**: `go-wemix`, `go-wbft`, `go-stablenet`, `go-ethereum`, Go CL이 코드 중복 없이 공유할 Capability 아키텍처를 확립한다.
- **주요 작업**:
  - `pkg/chains/capabilities/feedelegation` 추출(디코더·서명 복원 단일 등록, 체인별 `effectiveGasPrice`·예외 정책은 옵션 주입) + `knownTokens`를 `(ChainID, Address)`로 격리. `fdTypes` 프로필 스코프 이관은 와이어 형식이 다른 `0x16` 체인이 생길 때 적용.
  - `pkg/chains/capabilities/wbft` 추출(Anzeon 확장 파라미터화, 4중 중복 WBFT RLP 통합).
  - `pkg/chains/capabilities/wemixheader` 설계 및 `evm.Profile`에 `WithHeaderDecoder`/`WithBodyDecoder`/`WithReceiptDecoder`/`WithBinaryReceiptDecoder`/`WithBlobSchedule` 훅 추가.
  - `execwire/cowstore`로 `x/arc/nativestore`·`x/stablenet/executor/nodestore` 중복 코드 통합, `execwire/nativecfg/stablenet.go`를 `x/stablenet`로 이동.
  - `token.transfers`, `aa.*`, `systemcontracts`, `wbft`의 `b.Geth`/`b.GethReceipts` 의존 제거 및 `evm/binary.go` 회계/경계 버그 수정.

### Phase 3: PostgreSQL Store 분해(3A) 및 관계형 정규화·`pkg/query` JOIN 엔진(3B)
- **목적**: PostgreSQL을 관계형 쿼리 백엔드로 격상하고 306-메서드 God Object를 해체한다(불변 계약 `pool4`/`part2`/`API 예약1`/`7 writers` 100% 보존).
- **Phase 3A (행위 보존 리팩토링)**:
  - `*postgres.Store`를 `Pool4Coordinator` + Aggregate Repository들로 분해(Branch by Abstraction Facade 경유).
  - `GetTransactions`/`GetReceipts` `ANY($1)` 배치화 및 `queueExec` 통일(반환 결과 불변, 쿼리 수만 감소).
- **Phase 3B (계약 변경, 착수 전 별도 상세 설계 필수)**:
  - 네임스페이스 마이그레이션 레지스트리(`schema_migrations`) 도입.
  - 코어 정규화 마이그레이션(`blocks`/`transactions`/`receipts` 쿼리 컬럼 승격, JSON-in-`bytea` → `jsonb`/정규화 컬럼, append-only `undo_by_height` 확대, 범위 파티셔닝 표준화).
  - Capability 확장 테이블(`tx_fee_delegation`, `block_wbft`, `wbft_*`, `block_wemix`) 신설 및 `x/stablenet`의 `kv` 의존 제거.
  - `pkg/query`(`SchemaCatalog`, 타입 안전 `QuerySpec` AST, `SQLCompiler`, 정적 AST SQLi 가드) 구현 및 `internal/storage/history`·`unbounded_queries.go` SQL 푸시다운.
  - 상세 설계서에 데이터가 적재된 기존 DB의 업그레이드 경로, 롤백 방법, 예상 소요 시간, 저장 형식 호환성(`CONTRIBUTING.md`의 호환·복구 계약)을 명시한다.

### Phase 4: 전파 우선 P2P 동기화 내재화, Go CL 어댑터 및 `go-wbft`/`go-wemix` 지원
- **목적**: 노드 RPC 한계를 극복하는 전파 시점 동기화 엔진과 4개 EVM 체인 + Go CL 지원을 완성한다.
- **주요 작업**:
  - `pkg/chainfeed/ethpeer`를 `pkg/syncnet`으로 리팩토링: `NewBlock`/`NewBlockHashes` 전파 수신 + 파이프라인 배치 `GetBlockHeaders`/`GetBlockBodies`/`GetReceipts` + `ProtocolProfile` (`"eth"` v68/69, `"mir"` v65/66/68, 15 MiB 상한, EIP-2124 포크 필터, 주입형 `HeaderHasher`) + 다중 피어 점수/페일오버 + 재사용 가능한 stream 수명주기.
  - `pkg/chains/capabilities/consensuslayer` 구현: 희소 슬롯 모델, Beacon REST/SSE + `fastssz` 검증, Altair+ Light Client 최종성 검증, Deneb/Electra `BlobSidecar` KZG+Merkle 포함 증명, Fulu PeerDAS, `cl_*` 관계형 테이블 + EL-CL JOIN 키.
  - `x/wbft` 및 `x/wemix` 프로필·번들·격리된 실행기 모듈(`x/wbft/executor`, `x/wemix/executor`) 추가(Capability 조합만으로 구현, 코어 수정 0줄).

### Phase 5: 확장 가공(Derived Data) 3-Tier 파이프라인 통합
- **목적**: 블록 외 가공 데이터 생성·관리를 단일하고 일관된 모델로 통합한다.
- **주요 작업**:
  - Tier 1: `BlockArtifactBag` 도입(`agg.*`의 mid-tx DB 재조회 제거), `token.holders`·`internal_transactions` 정식 연결, `dex.orderbook`을 `APIService`로 분리.
  - Tier 2: `pkg/declared` v2 실테이블 컴파일러(`declared_<name>` 자동 마이그레이션 + `undo_by_height` + `SchemaCatalog` 자동 등록) 및 `capabilities/governance`로 `x/stablenet/systemcontracts`(5,400L) 점진 축소.
  - Tier 3: `pkg/projection` `ProjectionRegistry` + 커밋 신호 깨움(같은 프로세스 인메모리 `OutboxBus.Notify()`, 별도 프로세스 폴링 또는 Primary 연결 시 opt-in `LISTEN/NOTIFY`) + 정규화 프로젝션 출력 테이블(하드코딩 50ms 폴링 루프 및 `capture_records` KV 대체).

### Phase 6: 규격화 API·OpenRPC 1.3.2·GraphQL DataLoader·통합 WebSocket
- **목적**: 프론트엔드와 외부 클라이언트를 위한 규격화·버전 관리·고성능 집계·대량 스트리밍 제공 계층을 완성한다.
- **주요 작업**:
  - `pkg/api/rpcmeta` + `MethodSpec[Req,Res]` 전환, `rpc.discover` / `/openrpc.json` OpenRPC 1.3.2 자동 생성, 표준 `eth_*` 완비, v1 호환 번역기 + v2 표준 프로토콜 분리, `GET /version` 실메타데이터 연결.
  - `pkg/api/graphql` 분해(`types.go` 도메인 분리 + `TypeRegistry` + 실 스칼라 검증), 요청 스코프 `DataLoader` 도입(`Transaction.receipt` 전역 수정 + N+1 제거), `WithQuerySnapshot`에서 외부 `rpcProxy` 분리, `ContractVerifier` 연결, 단일/멀티체인 `ChainRouterBuilder` 통합.
  - `pkg/stream` v2: 역색인 매처, 적응형 마이크로 배칭·압축, Singleflight 캐치업 제한, 크로스 프로세스 깨움(폴링 유지 + Primary 별도 프로세스 opt-in `LISTEN/NOTIFY`), AST 기반 GraphQL 구독(스칼라 타입 일관화), 브라우저 WS 티켓 인증(`POST /v1/auth/ws-ticket`), 좀비 `/ws` 허브 제거.

### Phase 7: 온체인 이상 현상 감지·AI Agent 확장 계층·MCP 서버
- **목적**: LLM 기반 AI Agent가 안전하게 DB 데이터를 탐색·분석하고 온체인 이상 현상을 감지·트리아지할 수 있는 확장 계층을 구축한다.
- **주요 작업**:
  - `pkg/anomaly`: Tier-3 프로젝션 기반 이상 감지 프레임워크(DeFi·거버넌스·합의·네트워크 감지기 + `anomalies`/`anomaly_evidence` Reorg 인지 테이블 + 확장 CEL 윈도우 함수).
  - `pkg/ai`: `AgentDataFacade`(토큰 예산 내 엔티티 도시에·바운딩 자금 흐름 그래프·프롬프트 인젝션 방어 래퍼).
  - `pkg/mcp`: Streamable HTTP/SSE(`/mcp`, `/chains/{id}/mcp`) + `stdio`(`indexer mcp`) 서버, Read-Only 10종 Tools + Resources + Prompts, `scope: agent_read` RBAC·쿼터·DB-Only 가드.

### Phase 8: Frontend 개발자 가이드 완비 및 종합 자격 검증
- **목적**: 프론트엔드 팀의 인지 부하를 최소화하는 문서·자동 스펙·마이그레이션 가이드를 완비하고 전 계층 통합 자격을 검증한다.
- **주요 작업**:
  - `docs/frontend/` 6종 가이드 작성 + 27/27 `known-invalid.txt` 해소 및 마이그레이션 표 완비.
  - OpenRPC JSON / GraphQL SDL / OpenAPI 3.1 / AsyncAPI 3.0 자동 산출 타깃(`make dump-api-specs`) 및 CI 드리프트 검사 연동.
  - 전체 회귀·보안·퍼징·SLO·동시성200 자격 검증 완료(별도 검증 문서 기준).

---

## 8. 설계-검증 추적 매트릭스

모든 설계 영역은 [차세대 리팩토링 검증 전략서](refactoring-v2-verification.md)의 대응 검증 절과 1:1로 연결된다.

| 설계 절 | 핵심 산출물 | 대응 검증 절 (`refactoring-v2-verification.md`) |
|---|---|---|
| [5.1 노드 동기화 내재화·바운딩](#51-노드-블록-동기화-내재화-및-스토리지-바운딩) | `pkg/syncnet`, `ProtocolProfile`, `execwire/cowstore`, Raw Window GC | [§4.1 P2P 전파·배치 동기화 및 바운딩 검증](refactoring-v2-verification.md#41-p2p-전파배치-동기화-및-스토리지-바운딩-검증) |
| [5.2 멀티 EVM·Go CL 재사용](#52-멀티-evm-체인-및-go-consensus-layer-재사용-구조) | `pkg/chains/capabilities/*`, `x/wbft`, `x/wemix`, 희소 슬롯 모델 | [§4.2 멀티 EVM 및 Go CL 차등 검증](refactoring-v2-verification.md#42-멀티-evm-go-wemix-go-wbft-go-stablenet-go-ethereum-및-go-cl-차등-검증) |
| [5.3 PostgreSQL 정규화·JOIN 엔진](#53-postgresql-중심-관계형-스키마-및-모듈형-join-쿼리-엔진) | `schema_migrations`, 확장 테이블, Aggregate Repos, `pkg/query` | [§4.3 PostgreSQL 스키마·JOIN 엔진·Pool4 비고갈 검증](refactoring-v2-verification.md#43-postgresql-정규화-스키마-마이그레이션-및-join-쿼리-엔진-검증) |
| [5.4 확장 가공 3-Tier 파이프라인](#54-블록-외-확장-가공derived-data-3-tier-파이프라인) | `ArtifactBag`, `declared` v2 실테이블, `ProjectionRegistry` | [§4.4 확장 가공 3-Tier 결정성·Reorg 검증](refactoring-v2-verification.md#44-확장-가공-3-tier-파이프라인-결정성-및-reorg-검증) |
| [5.5 OpenRPC·버전 호환 API](#55-규격화-api프로토콜-버전-호환openrpc-132) | `MethodSpec`, `rpc.discover`, v1/v2 호환 계층 | [§4.5 OpenRPC·버전 호환·GraphQL·WebSocket 검증](refactoring-v2-verification.md#45-openrpc-132프로토콜-버전graphql-집계-및-대량-websocket-검증) |
| [5.6 Frontend WebSocket·GraphQL](#56-frontend-최적화-websocket-및-graphql-집계-엔진) | `pkg/stream` v2 역색인·배칭, DataLoader, Snapshot 분리 | [§4.5 OpenRPC·버전 호환·GraphQL·WebSocket 검증](refactoring-v2-verification.md#45-openrpc-132프로토콜-버전graphql-집계-및-대량-websocket-검증) |
| [5.7 AI Agent·이상 감지·MCP](#57-ai-agent-확장-계층온체인-이상-현상-감지mcp-서버) | `pkg/anomaly`, `pkg/ai`, `pkg/mcp` | [§4.6 온체인 이상 감지·AI Agent·MCP 검증](refactoring-v2-verification.md#46-온체인-이상-감지ai-agentmcp-검증) |
| [5.8 CISO 시큐어 코딩 가드](#58-ciso-관점-시큐어-코딩-및-데이터-오염조작-방어-가드) | TB-1~TB-5 방어 가드, RBAC, Commitment 검증, 정적 SQLi 가드 | [§5 보안·적대적·퍼징·카오스 검증 스위트](refactoring-v2-verification.md#5-보안적대적퍼징카오스-검증-스위트) |
| [5.9 Frontend DX 가이드](#59-인지-심리학ux-기반-frontend-개발자-가이드-설계) | `docs/frontend/*`, 자동 스펙 4종, 27/27 마이그레이션 | [§4.7 Frontend DX 문서 및 계약 일치 검증](refactoring-v2-verification.md#47-frontend-dx-문서-및-클라이언트-계약-일치-검증) |
| [§6 불변 계약](#6-불변-아키텍처-계약-non-negotiable-invariants) & [§7 Phase 0~8](#7-단계별-리팩토링-실행-로드맵-strangler-fig--branch-by-abstraction) | INV-1~INV-8, Phase 0~8 게이트 | [§2 불변 계약 검증 매트릭스](refactoring-v2-verification.md#2-불변-계약-inv-1inv-8-회귀-검증-매트릭스), [§3 Phase별 게이트](refactoring-v2-verification.md#3-phase별-redgreen-수용-기준-및-실행-게이트) |
